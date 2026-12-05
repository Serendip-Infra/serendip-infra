package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 030's insights settings (plan decisions 1, 11a and 18): a singleton
// at "/", like AISettings, with defaults while nobody has set it. Writing
// it is Owner-only (insightsRoutes).
//
// The currency is fixed once used: a PUT that changes a set currency is
// 409 while any Expense or Budget exists, as their amounts are in it and
// v1 converts nothing. The check and the write hold insightsWrites, which
// every Expense write and every Budget create hold too (lockedStore), so a
// racing create can't slip in between.

// registerInsights serves the insights settings, expenses and budgets.
// Status is the server's on expenses and budgets: a budget's notifications
// are recorded by serendipd, never by a client.
func registerInsights(mux Mux, db *sql.DB, bus event.Bus, channels store.Store[resource.NotificationChannelSpec, resource.NotificationChannelStatus]) {
	insightsWrites := &sync.Mutex{}
	expenses := sqlite.NewStore[resource.ExpenseSpec, resource.ExpenseStatus](db, resource.KindExpense).SetBus(bus)
	budgets := sqlite.NewStore[resource.BudgetSpec, resource.BudgetStatus](db, resource.KindBudget).SetBus(bus)
	(&insightsHandler{
		settings: sqlite.NewStore[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus](db, resource.KindInsightsSettings).SetBus(bus),
		expenses: expenses,
		budgets:  budgets,
		mu:       insightsWrites,
	}).Register(mux)
	writes := expenseWrites{expenses: expenses, now: time.Now}
	NewResourceHandler[resource.ExpenseSpec, resource.ExpenseStatus](
		lockedStore[resource.ExpenseSpec, resource.ExpenseStatus]{Store: expenses, mu: insightsWrites, check: writes.check}, "expenses").
		WithServerStatus().
		WithPrepare(prepareExpense).Register(mux)
	// A budget's create holds the lock too, so the currency can't change
	// between the settings' check and the budget being stored.
	NewResourceHandler[resource.BudgetSpec, resource.BudgetStatus](
		lockedStore[resource.BudgetSpec, resource.BudgetStatus]{Store: budgets, mu: insightsWrites}, "budgets").
		WithServerStatus().
		WithPrepare(prepareBudget).
		WithAuthorize(resource.KindBudget, recordDeniedIn(db), channelUse{channels: channels}.budget).Register(mux)
}

type insightsHandler struct {
	settings store.Store[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus]
	expenses store.Store[resource.ExpenseSpec, resource.ExpenseStatus]
	budgets  store.Store[resource.BudgetSpec, resource.BudgetStatus]
	// mu is insightsWrites, shared with the Expense and Budget stores.
	mu *sync.Mutex
}

func (h *insightsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/insights/settings", h.getSettings)
	mux.HandleFunc("PUT /v1/insights/settings", h.putSettings)
}

// insightsSettings is the stored settings, or the defaults with no ID.
func insightsSettings(ctx context.Context, st store.Store[resource.InsightsSettingsSpec, resource.InsightsSettingsStatus]) (resource.InsightsSettings, bool, error) {
	list, err := st.List(ctx, store.ListOptions{})
	if err != nil || len(list) == 0 {
		return resource.InsightsSettings{Metadata: resource.Metadata{Kind: resource.KindInsightsSettings}, Spec: resource.DefaultInsightsSettingsSpec()}, false, err
	}
	return list[0], true, nil
}

func (h *insightsHandler) getSettings(w http.ResponseWriter, r *http.Request) {
	s, _, err := insightsSettings(r.Context(), h.settings)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// putSettings replaces the settings. A field left out of the body is its
// default: the body is read over the defaults.
func (h *insightsHandler) putSettings(w http.ResponseWriter, r *http.Request) {
	body := resource.InsightsSettings{Spec: resource.DefaultInsightsSettingsSpec()}
	if !decodeResourceBody(w, r, &body) {
		return
	}
	ctx := r.Context()
	if err := resource.ValidateInsightsSettings(body.Metadata, body.Spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	cur, exists, err := insightsSettings(ctx, h.settings)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if err := h.currencyFixed(ctx, cur.Spec.Currency, body.Spec.Currency); err != nil {
		answerRefusal(w, r, err)
		return
	}
	if !exists {
		created, err := h.settings.Create(ctx, resource.InsightsSettings{
			Metadata: resource.Metadata{Name: "insights", Labels: body.Metadata.Labels}, Spec: body.Spec,
		})
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, created)
		return
	}
	if body.Metadata.ResourceVersion != 0 && body.Metadata.ResourceVersion != cur.Metadata.ResourceVersion {
		writeStoreErr(w, r, store.ErrConflict)
		return
	}
	cur.Spec, cur.Metadata.Labels = body.Spec, body.Metadata.Labels
	got, err := h.settings.Update(ctx, cur)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// currencyFixed refuses changing a set currency while any Expense or
// Budget exists (criterion 34). Setting it for the first time only names
// the currency the amounts were entered in, so it's allowed. The caller
// holds h.mu.
func (h *insightsHandler) currencyFixed(ctx context.Context, from, to string) error {
	if from == "" || from == to {
		return nil
	}
	expenses, err := h.expenses.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	budgets, err := h.budgets.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	if len(expenses) == 0 && len(budgets) == 0 {
		return nil
	}
	return deployRefuse(http.StatusConflict, "currency in use",
		"currency: %d expense(s) and %d budget(s) are entered in %s, and Serendip doesn't convert amounts between currencies, so the currency can't change while any Expense or Budget exists; delete them first, or keep %s",
		len(expenses), len(budgets), from, from)
}

// answerRefusal answers err: a *deployRefusal with its own status and
// reason, anything else as a store error.
func answerRefusal(w http.ResponseWriter, r *http.Request, err error) {
	var rf *deployRefusal
	if errors.As(err, &rf) {
		WriteProblem(w, rf.status, rf.title, rf.detail, audit.RequestIDFrom(r.Context()))
		return
	}
	writeStoreErr(w, r, err)
}

// lockedStore holds mu across each Create and Update, after check (when
// set) has passed against the stored version (nil on create). Spec 030
// uses it so the currency lock and the overlapping-bill check see every
// Expense and Budget write in order.
type lockedStore[S, St any] struct {
	store.Store[S, St]
	mu    *sync.Mutex
	check func(ctx context.Context, r resource.Resource[S, St], current *resource.Resource[S, St]) error
}

func (s lockedStore[S, St]) Create(ctx context.Context, r resource.Resource[S, St]) (resource.Resource[S, St], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.check != nil {
		if err := s.check(ctx, r, nil); err != nil {
			return resource.Resource[S, St]{}, err
		}
	}
	return s.Store.Create(ctx, r)
}

func (s lockedStore[S, St]) Update(ctx context.Context, r resource.Resource[S, St]) (resource.Resource[S, St], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.check != nil {
		current, err := s.Store.Get(ctx, r.Metadata.ID)
		if err != nil {
			return resource.Resource[S, St]{}, err
		}
		if err := s.check(ctx, r, &current); err != nil {
			return resource.Resource[S, St]{}, err
		}
	}
	return s.Store.Update(ctx, r)
}

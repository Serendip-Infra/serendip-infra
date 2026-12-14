package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 036 T011: GET /v1/secrets/{id}/accesslog.

// TestSecretAccessLogRule: the route is decided at the Secret with the logs
// data action (Log Reader has it, Reader doesn't).
func TestSecretAccessLogRule(t *testing.T) {
	ru, ok := routeTable()["GET /v1/secrets/{id}/accesslog"]
	if !ok {
		t.Fatal("no rule for the access log route")
	}
	if ru.action.Name != policy.ActionComponentLogsRead || ru.target != targetResource || ru.kind != resource.KindSecret || ru.authOnly || ru.list {
		t.Errorf("rule = %+v, want %s at the Secret", ru, policy.ActionComponentLogsRead)
	}
}

type noProvider struct {
	reconcile.ObservabilityProvider
}

type accessWorld struct {
	h       *ObservabilityHandler
	gotID   string
	gotLogs reconcile.ObservabilityProvider
	gotQ    reconcile.LogQuery
	page    reconcile.SecretAccessPage
	err     error

	mu       sync.Mutex
	lookups  []string
	wps      map[string]sqlite.WorkloadPrincipal // principal -> workload
	lookErr  map[string]error
	decided  []resource.Scope
	mayRead  map[string]bool // deployment ID -> allowed
	decideEr error
}

func newAccessWorld(t *testing.T) *accessWorld {
	t.Helper()
	w := &accessWorld{wps: map[string]sqlite.WorkloadPrincipal{}, lookErr: map[string]error{}, mayRead: map[string]bool{}}
	w.h = &ObservabilityHandler{
		provider:  noProvider{},
		ready:     func() error { return nil },
		retention: defaultRetention,
		limit:     &streamLimiter{perCaller: maxObsPerCaller, total: maxObsPerServer, open: map[string]int{}},
		now:       time.Now,
		secretAccess: func(_ context.Context, id string, logs reconcile.ObservabilityProvider, q reconcile.LogQuery) (reconcile.SecretAccessPage, error) {
			w.gotID, w.gotLogs, w.gotQ = id, logs, q
			return w.page, w.err
		},
		workload: func(_ context.Context, principalID string) (sqlite.WorkloadPrincipal, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.lookups = append(w.lookups, principalID)
			if err := w.lookErr[principalID]; err != nil {
				return sqlite.WorkloadPrincipal{}, err
			}
			wp, ok := w.wps[principalID]
			if !ok {
				return sqlite.WorkloadPrincipal{}, store.ErrNotFound
			}
			return wp, nil
		},
	}
	return w
}

func (w *accessWorld) serve(query string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/v1/secrets/sec-1/accesslog"+query, nil)
	r.SetPathValue("id", "sec-1")
	ctx := withCaller(r.Context(), policy.Principal{ID: "caller"})
	ctx = context.WithValue(ctx, deciderKey{}, decider(func(_ context.Context, act policy.Action, at resource.Scope) (bool, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if act.Name != "serendip/deployments/read" || at.Kind != resource.KindDeployment {
			return false, fmt.Errorf("unexpected check %s at %+v", act.Name, at)
		}
		w.decided = append(w.decided, at)
		return w.mayRead[at.ID], w.decideEr
	}))
	rec := httptest.NewRecorder()
	w.h.SecretAccessLog(rec, r.WithContext(ctx))
	return rec
}

func wlEntry(principal string) reconcile.SecretAccessEntry {
	return reconcile.SecretAccessEntry{Operation: reconcile.SecretOperationRead, Outcome: "allowed",
		By: reconcile.Accessor{Type: reconcile.AccessorWorkload, PrincipalID: principal}}
}

func TestSecretAccessLog_Answers(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(w *accessWorld)
		query  string
		want   int
		inBody string
	}{
		{"a page of entries, with next and truncated", func(w *accessWorld) {
			w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{{Operation: reconcile.SecretOperationRead, By: reconcile.Accessor{Type: reconcile.AccessorSerendip}}}, Next: "cur", Truncated: true}
		}, "", http.StatusOK, `"next":"cur"`},
		{"no entries is an empty list, not null", func(w *accessWorld) {
			w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{}}
		}, "", http.StatusOK, `"entries":[]`},
		{"the Secret isn't found", func(w *accessWorld) { w.err = store.ErrNotFound }, "", http.StatusNotFound, ""},
		{"the Secret is gone, wrapped", func(w *accessWorld) { w.err = fmt.Errorf("get: %w", store.ErrNotFound) }, "", http.StatusNotFound, ""},
		{"not collected", func(w *accessWorld) { w.err = fmt.Errorf("x: %w", reconcile.ErrNotCollected) }, "", http.StatusConflict, "not available"},
		{"a bad cursor", nil, "?before=nonsense", http.StatusBadRequest, "before"},
		{"a bad limit", nil, "?limit=0", http.StatusBadRequest, "limit"},
		{"a bad time", nil, "?from=yesterday", http.StatusBadRequest, "from"},
		{"the provider isn't ready mid-request, package missing", func(w *accessWorld) {
			w.err = reconcile.ErrProviderNotReady
			w.h.ready = observabilityReadiness(provider.NewRegistry(), nil)
		}, "", http.StatusServiceUnavailable, "isn't installed"},
		{"the provider isn't ready mid-request, package set up", func(w *accessWorld) { w.err = reconcile.ErrProviderNotReady }, "", http.StatusServiceUnavailable, "still being set up"},
		{"an unknown failure is a 502 that doesn't say why", func(w *accessWorld) { w.err = errors.New("dial tcp 10.1.2.3: refused") }, "", http.StatusBadGateway, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newAccessWorld(t)
			if tc.setup != nil {
				tc.setup(w)
			}
			rec := w.serve(tc.query)
			if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.inBody) {
				t.Fatalf("%d %s, want %d containing %q", rec.Code, rec.Body, tc.want, tc.inBody)
			}
			if strings.Contains(rec.Body.String(), "10.1.2.3") {
				t.Errorf("the answer leaked the error: %s", rec.Body)
			}
			if tc.want == http.StatusBadRequest && w.gotID != "" {
				t.Error("the reader was asked despite a bad query")
			}
		})
	}
}

func TestSecretAccessLog_Page(t *testing.T) {
	w := newAccessWorld(t)
	w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{{Operation: reconcile.SecretOperationRead}}, Next: "n", Truncated: true}
	rec := w.serve("")
	var got struct {
		Entries   []map[string]any `json:"entries"`
		Next      string           `json:"next"`
		Truncated bool             `json:"truncated"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
	}
	if len(got.Entries) != 1 || got.Next != "n" || !got.Truncated {
		t.Errorf("body = %+v", got)
	}
	if w.gotID != "sec-1" || w.gotLogs == nil {
		t.Errorf("reader got id %q, logs %v", w.gotID, w.gotLogs)
	}
}

func TestSecretAccessLog_IgnoresQ(t *testing.T) {
	w := newAccessWorld(t)
	cur := reconcile.LogCursor{Time: time.Now().Add(-time.Minute), Seen: 2}.Encode()
	if rec := w.serve("?q=password&limit=5&before=" + cur); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if w.gotQ.Text != "" || w.gotQ.Limit != 5 || w.gotQ.Before != cur {
		t.Errorf("reader's query = %+v, want empty text, limit 5, the cursor", w.gotQ)
	}
	// A q that logQuery refuses is still a 400: it's validated, then dropped.
	if rec := w.serve("?q=a%00b"); rec.Code != http.StatusBadRequest {
		t.Errorf("control character in q: %d, want 400", rec.Code)
	}
}

func TestSecretAccessLog_Unavailable(t *testing.T) {
	t.Run("no Secrets capability", func(t *testing.T) {
		w := newAccessWorld(t)
		w.h.secretAccess = nil
		if rec := w.serve(""); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	})
	t.Run("observability package not installed", func(t *testing.T) {
		w := newAccessWorld(t)
		w.h.ready = observabilityReadiness(provider.NewRegistry(), nil)
		rec := w.serve("")
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "isn't installed") || w.gotID != "" {
			t.Errorf("%d %s (reader asked: %q)", rec.Code, rec.Body, w.gotID)
		}
	})
	t.Run("ready, but no provider given to this server", func(t *testing.T) {
		w := newAccessWorld(t)
		w.h.provider = nil
		if rec := w.serve(""); rec.Code != http.StatusServiceUnavailable || w.gotID != "" {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	})
	t.Run("no caller is 401", func(t *testing.T) {
		w := newAccessWorld(t)
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		rec := httptest.NewRecorder()
		w.h.SecretAccessLog(rec, r)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%d", rec.Code)
		}
	})
}

func TestSecretAccessLog_NamesDeployments(t *testing.T) {
	deployments := func(rec *httptest.ResponseRecorder) []string {
		t.Helper()
		var got struct {
			Entries []struct {
				By struct {
					Type        string `json:"type"`
					PrincipalID string `json:"principalId"`
					Deployment  string `json:"deployment"`
				} `json:"by"`
			} `json:"entries"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
		}
		var out []string
		for _, e := range got.Entries {
			out = append(out, e.By.Type+"/"+e.By.PrincipalID+"/"+e.By.Deployment)
		}
		return out
	}
	t.Run("named only where the caller may read the Deployment", func(t *testing.T) {
		w := newAccessWorld(t)
		w.wps["wp-ok"] = sqlite.WorkloadPrincipal{PrincipalID: "wp-ok", DeploymentID: "dep-ok"}
		w.wps["wp-no"] = sqlite.WorkloadPrincipal{PrincipalID: "wp-no", DeploymentID: "dep-no"}
		w.mayRead["dep-ok"] = true
		w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{wlEntry("wp-ok"), wlEntry("wp-no")}}
		got := deployments(w.serve(""))
		want := []string{"workload/wp-ok/dep-ok", "workload/wp-no/"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("entries = %v, want %v", got, want)
		}
	})
	t.Run("a principal whose Deployment is gone keeps only its ID", func(t *testing.T) {
		w := newAccessWorld(t)
		w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{wlEntry("wp-gone")}}
		got := deployments(w.serve(""))
		if fmt.Sprint(got) != "[workload/wp-gone/]" || len(w.decided) != 0 {
			t.Errorf("entries = %v, decisions = %v", got, w.decided)
		}
	})
	t.Run("a non-workload entry is never looked up", func(t *testing.T) {
		w := newAccessWorld(t)
		w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{
			{By: reconcile.Accessor{Type: reconcile.AccessorSerendip}},
			{By: reconcile.Accessor{Type: reconcile.AccessorOther, PrincipalID: "someone"}},
			{By: reconcile.Accessor{Type: reconcile.AccessorWorkload}},
		}}
		if rec := w.serve(""); rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if len(w.lookups) != 0 {
			t.Errorf("lookups = %v, want none (not a workload, or no principal ID)", w.lookups)
		}
	})
	t.Run("one lookup and one decision per principal per request", func(t *testing.T) {
		w := newAccessWorld(t)
		w.wps["wp-a"] = sqlite.WorkloadPrincipal{PrincipalID: "wp-a", DeploymentID: "dep-a"}
		w.mayRead["dep-a"] = true
		w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{wlEntry("wp-a"), wlEntry("wp-gone"), wlEntry("wp-a"), wlEntry("wp-gone"), wlEntry("wp-a")}}
		got := deployments(w.serve(""))
		if fmt.Sprint(w.lookups) != "[wp-a wp-gone]" || len(w.decided) != 1 {
			t.Errorf("lookups = %v, decisions = %v; want one each per principal", w.lookups, w.decided)
		}
		if want := "[workload/wp-a/dep-a workload/wp-gone/ workload/wp-a/dep-a workload/wp-gone/ workload/wp-a/dep-a]"; fmt.Sprint(got) != want {
			t.Errorf("entries = %v, want %s", got, want)
		}
		// A second request looks up again: nothing is kept between requests.
		w.serve("")
		if len(w.lookups) != 4 {
			t.Errorf("lookups after two requests = %v", w.lookups)
		}
	})
	t.Run("a lookup failure is a 5xx without its text", func(t *testing.T) {
		w := newAccessWorld(t)
		w.lookErr["wp-x"] = errors.New("database is locked 10.9.8.7")
		w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{wlEntry("wp-x")}}
		rec := w.serve("")
		if rec.Code < 500 || strings.Contains(rec.Body.String(), "10.9.8.7") {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	})
	t.Run("a failed permission check is a 5xx", func(t *testing.T) {
		w := newAccessWorld(t)
		w.wps["wp-a"] = sqlite.WorkloadPrincipal{PrincipalID: "wp-a", DeploymentID: "dep-a"}
		w.decideEr = errors.New("engine down")
		w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{wlEntry("wp-a")}}
		if rec := w.serve(""); rec.Code < 500 {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	})
	t.Run("without a deciding context nothing is named", func(t *testing.T) {
		w := newAccessWorld(t)
		w.wps["wp-a"] = sqlite.WorkloadPrincipal{PrincipalID: "wp-a", DeploymentID: "dep-a"}
		entries := []reconcile.SecretAccessEntry{wlEntry("wp-a")}
		if err := w.h.nameDeployments(withCaller(context.Background(), policy.Principal{ID: "c"}), entries); err != nil {
			t.Fatal(err)
		}
		if entries[0].By.Deployment != "" {
			t.Errorf("named %q with no decider (fails open)", entries[0].By.Deployment)
		}
	})
	t.Run("no workload lookup wired names nothing", func(t *testing.T) {
		w := newAccessWorld(t)
		w.h.workload = nil
		w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{wlEntry("wp-a")}}
		if got := deployments(w.serve("")); fmt.Sprint(got) != "[workload/wp-a/]" {
			t.Errorf("entries = %v", got)
		}
	})
}

// The answer says whether the audit records now, read from the settings
// and their WorkloadAuditApplied Condition, so an empty list isn't taken
// for "nobody read it".
func TestAuditStateFrom(t *testing.T) {
	at := time.Date(2026, 12, 13, 14, 50, 4, 0, time.UTC)
	cond := func(status resource.ConditionStatus, reason string) []resource.Condition {
		return []resource.Condition{{Type: "WorkloadAuditApplied", Status: status, Reason: reason, LastTransitionTime: at}}
	}
	for _, tc := range []struct {
		name      string
		noRecord  bool
		on        bool
		conds     []resource.Condition
		want      string
		wantSince bool
	}{
		{name: "never set", noRecord: true, want: "off"},
		{name: "set off, not reconciled yet", on: false, want: "off"},
		{name: "on and applied", on: true, conds: cond(resource.ConditionTrue, "Applied"), want: "on", wantSince: true},
		{name: "on, still pending", on: true, conds: cond(resource.ConditionUnknown, "Pending"), want: "unknown"},
		{name: "on, not reconciled yet", on: true, want: "unknown"},
		{name: "on, failed", on: true, conds: cond(resource.ConditionFalse, "Failed"), want: "unknown"},
		{name: "off and applied", on: false, conds: cond(resource.ConditionTrue, "Applied"), want: "off"},
		{name: "off, still pending", on: false, conds: cond(resource.ConditionUnknown, "Pending"), want: "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "settings.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			if err := sqlite.Migrate(ctx, db); err != nil {
				t.Fatal(err)
			}
			st := sqlite.NewStore[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus](db, resource.KindSecretsSettings)
			if !tc.noRecord {
				s, err := st.Create(ctx, resource.SecretsSettings{Metadata: resource.Metadata{Name: "secrets"}, Spec: resource.SecretsSettingsSpec{WorkloadAudit: tc.on}})
				if err != nil {
					t.Fatal(err)
				}
				if tc.conds != nil {
					s.Status.Conditions = tc.conds
					if _, err := st.Update(ctx, s); err != nil {
						t.Fatal(err)
					}
				}
			}
			got, err := auditStateFrom(st)(ctx)
			if err != nil || got.State != tc.want || (got.Since != nil) != tc.wantSince || (tc.wantSince && !got.Since.Equal(at)) {
				t.Errorf("state %+v, %v; want %s (since %v)", got, err, tc.want, tc.wantSince)
			}
		})
	}
}

// The page carries the audit's state, and "unknown" without a reader.
func TestSecretAccessLog_AuditState(t *testing.T) {
	w := newAccessWorld(t)
	w.page = reconcile.SecretAccessPage{Entries: []reconcile.SecretAccessEntry{}}
	var body struct {
		Audit accessLogAudit `json:"audit"`
	}
	rec := w.serve("")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK || body.Audit.State != "unknown" {
		t.Fatalf("without a reader: %d %s", rec.Code, rec.Body)
	}
	since := time.Date(2026, 12, 13, 14, 50, 4, 0, time.UTC)
	w.h.auditState = func(context.Context) (accessLogAudit, error) { return accessLogAudit{State: "on", Since: &since}, nil }
	rec = w.serve("")
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Audit.State != "on" || body.Audit.Since == nil || !body.Audit.Since.Equal(since) {
		t.Errorf("with a reader: %s", rec.Body)
	}
	w.h.auditState = func(context.Context) (accessLogAudit, error) { return accessLogAudit{}, errors.New("db down") }
	if rec = w.serve(""); rec.Code < 500 || strings.Contains(rec.Body.String(), "db down") {
		t.Errorf("a failed read: %d %s", rec.Code, rec.Body)
	}
}

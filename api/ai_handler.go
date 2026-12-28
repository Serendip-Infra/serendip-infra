package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// AI settings and runners (specs/029-ai-diagnosis plan decisions 6, 8, 14
// and 19): the built-in runner's connection (a singleton at "/"), its test,
// the masking classes (AISettings, another singleton at "/"),
// the watchers' long poll, and GET /v1/ai with the hardware tier and the
// runners seen. Watchers are remembered in memory only.

const (
	// maxWorkWait bounds the long poll, inside the server's write timeout.
	maxWorkWait = 30 * time.Second
	// watcherSeen is how long a watcher counts as connected after its
	// last poll (plan decision 14).
	watcherSeen = 10 * time.Minute
	// maxWatchers bounds the in-memory table; the stalest go first.
	maxWatchers = 64
	// connectionTestTimeout bounds one test completion.
	connectionTestTimeout = 60 * time.Second
	// inferenceCapability is the readiness entry's name.
	inferenceCapability = "inference"
)

// ChatModelFactory builds a chat model for a connection (cmd/serendipd
// passes the OpenAI-compatible provider's). api never names a product.
type ChatModelFactory func(baseURL, apiKey string) ai.ChatModel

// HardwareReader reads the best node's free resources for the tier.
type HardwareReader func(ctx context.Context) (ai.Hardware, error)

// WithChatModels lets POST /v1/ai/connection/test reach the endpoint.
// Without it the test answers 503.
func WithChatModels(f ChatModelFactory) ServerOption {
	return func(o *serverOptions) { o.chatModels = f }
}

// WithAIHardware lets the tier read the cluster's hardware. Without it
// the tier is tooSmall, with the hardware unknown.
func WithAIHardware(f HardwareReader) ServerOption {
	return func(o *serverOptions) { o.aiHardware = f }
}

// watcher is one watcher as last seen.
type watcher struct {
	Name      string    `json:"name"`
	Principal string    `json:"principal"`
	Actor     string    `json:"actor"`
	Version   string    `json:"version,omitempty"`
	Scopes    []string  `json:"scopes,omitempty"`
	LastSeen  time.Time `json:"lastSeen"`
}

// watchers is the in-memory table of watchers seen, keyed by principal
// and name.
type watchers struct {
	mu   sync.Mutex
	seen map[string]watcher
}

func (t *watchers) record(w watcher) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.seen == nil {
		t.seen = map[string]watcher{}
	}
	t.seen[w.Principal+"\x00"+w.Name] = w
	for len(t.seen) > maxWatchers {
		var oldest string
		for k, v := range t.seen {
			if oldest == "" || v.LastSeen.Before(t.seen[oldest].LastSeen) {
				oldest = k
			}
		}
		delete(t.seen, oldest)
	}
}

// seenSince says whether a watcher of actor polled since since.
func (t *watchers) seenSince(actor string, since time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, v := range t.seen {
		if v.Actor == actor && !v.LastSeen.Before(since) {
			return true
		}
	}
	return false
}

// recent are the watchers seen since since, most recent first.
func (t *watchers) recent(since time.Time) []watcher {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := []watcher{}
	for k, v := range t.seen {
		if v.LastSeen.Before(since) {
			delete(t.seen, k)
			continue
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b watcher) int { return b.LastSeen.Compare(a.LastSeen) })
	return out
}

type aiHandler struct {
	conns     store.Store[resource.AIConnectionSpec, resource.AIConnectionStatus]
	settings  store.Store[resource.AISettingsSpec, resource.AISettingsStatus]
	invs      store.Store[resource.InvestigationSpec, resource.InvestigationStatus]
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	secrets   secretValueReader
	models    ChatModelFactory
	hardware  HardwareReader
	bus       event.Bus
	watchers  *watchers
	// turns are the chat answers being written (the run sessions' hub).
	turns *turnHub
	now   func() time.Time

	// readiness keeps the inference entry's since.
	rmu  sync.Mutex
	last provider.Readiness
}

func (h *aiHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/ai", h.status)
	mux.HandleFunc("GET /v1/ai/connection", h.getConnection)
	mux.HandleFunc("PUT /v1/ai/connection", h.putConnection)
	mux.HandleFunc("POST /v1/ai/connection/test", h.testConnection)
	mux.HandleFunc("GET /v1/ai/settings", h.getSettings)
	mux.HandleFunc("PUT /v1/ai/settings", h.putSettings)
	mux.HandleFunc("GET /v1/ai/work", h.work)
}

// aiSettings is the stored settings, or the defaults with no ID.
func aiSettings(ctx context.Context, st store.Store[resource.AISettingsSpec, resource.AISettingsStatus]) (resource.AISettings, bool, error) {
	list, err := st.List(ctx, store.ListOptions{})
	if err != nil || len(list) == 0 {
		return resource.AISettings{Metadata: resource.Metadata{Kind: resource.KindAISettings}, Spec: resource.DefaultAISettingsSpec()}, false, err
	}
	return list[0], true, nil
}

// maskClassesFrom reads the classes a claim masks with (runSecrets.classes).
func maskClassesFrom(st store.Store[resource.AISettingsSpec, resource.AISettingsStatus]) func(context.Context) (resource.AIMaskClasses, error) {
	return func(ctx context.Context) (resource.AIMaskClasses, error) {
		s, _, err := aiSettings(ctx, st)
		return s.Spec.Mask, err
	}
}

func (h *aiHandler) getSettings(w http.ResponseWriter, r *http.Request) {
	s, _, err := aiSettings(r.Context(), h.settings)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// putSettings sets the masking classes (plan decision 19). A class left
// out of the body stays on: the body is read over the defaults.
func (h *aiHandler) putSettings(w http.ResponseWriter, r *http.Request) {
	body := resource.AISettings{Spec: resource.DefaultAISettingsSpec()}
	if !decodeResourceBody(w, r, &body) {
		return
	}
	ctx := r.Context()
	if err := resource.ValidateAISettings(body.Metadata, body.Spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	cur, exists, err := aiSettings(ctx, h.settings)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if !exists {
		created, err := h.settings.Create(ctx, resource.AISettings{
			Metadata: resource.Metadata{Name: "ai", Labels: body.Metadata.Labels}, Spec: body.Spec,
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

// connection is the stored connection, or a disabled one with no ID.
func (h *aiHandler) connection(ctx context.Context) (resource.AIConnection, bool, error) {
	list, err := h.conns.List(ctx, store.ListOptions{})
	if err != nil || len(list) == 0 {
		return resource.AIConnection{Metadata: resource.Metadata{Kind: resource.KindAIConnection}}, false, err
	}
	return list[0], true, nil
}

func (h *aiHandler) getConnection(w http.ResponseWriter, r *http.Request) {
	c, _, err := h.connection(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// putConnection sets the connection. Naming a Secret for the key needs
// read of that Secret's value, since the server reads it for the caller.
// Source package is the local-model package's alone.
func (h *aiHandler) putConnection(w http.ResponseWriter, r *http.Request) {
	var body resource.AIConnection
	if !decodeResourceBody(w, r, &body) {
		return
	}
	ctx, reqID := r.Context(), audit.RequestIDFrom(r.Context())
	cur, exists, err := h.connection(ctx)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	spec := body.Spec
	if spec.Source == "" {
		spec.Source = resource.AISourceManual
	}
	if spec.Source == resource.AISourcePackage && (!exists || cur.Spec.Source != resource.AISourcePackage) {
		writeFieldErrors(w, resource.FieldErrors{{Field: "source", Detail: "package is set by the local-model package; use manual"}}, reqID)
		return
	}
	if err := resource.ValidateAIConnection(resource.Metadata{}, spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	// Another endpoint is given the key too, so changing it needs as much as
	// naming the key.
	if spec.APIKeySecret != "" && (spec.APIKeySecret != cur.Spec.APIKeySecret || spec.BaseURL != cur.Spec.BaseURL) {
		at := resource.Scope{Kind: resource.KindSecret, ID: spec.APIKeySecret}
		ok, err := allowedAt(ctx, secretValueRead, at)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if !ok {
			WriteProblem(w, http.StatusForbidden, "forbidden", "missing "+secretValueRead.Name+" at "+at.String()+": the server reads this Secret's value for you", reqID)
			return
		}
	}
	if !exists {
		created, err := h.conns.Create(ctx, resource.AIConnection{
			Metadata: resource.Metadata{Name: "ai", Labels: body.Metadata.Labels}, Spec: spec,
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
	// A test of another endpoint, model or key no longer says anything.
	if spec.BaseURL != cur.Spec.BaseURL || spec.Model != cur.Spec.Model || spec.APIKeySecret != cur.Spec.APIKeySecret {
		cur.Status.LastTest = nil
	}
	cur.Spec, cur.Metadata.Labels = spec, body.Metadata.Labels
	got, err := h.conns.Update(ctx, cur)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// apiKey reads the connection's key from its Secret: the leaf named
// apiKey (or key, or value), or the Secret's one string.
func (h *aiHandler) apiKey(ctx context.Context, spec resource.AIConnectionSpec) (string, error) {
	if spec.APIKeySecret == "" {
		return "", nil
	}
	if h.secrets == nil {
		return "", errNoSecrets
	}
	val, err := h.secrets.ReadValue(ctx, spec.APIKeySecret)
	if err != nil {
		return "", err
	}
	for _, k := range []string{"apiKey", "key", "value"} {
		if s, ok := val[k].(string); ok && s != "" {
			return s, nil
		}
	}
	if leaves := stringLeaves(val); len(leaves) == 1 {
		return leaves[0], nil
	}
	return "", fmt.Errorf("Secret %s holds no apiKey", spec.APIKeySecret)
}

// pingTool is the test's tool: a model that calls it can call tools.
var pingTool = ai.Tool{Name: "ping", Description: "Answer the connection test.",
	Parameters: []byte(`{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"]}`)}

// testConnection sends one short completion and records how it went
// (plan decision 8).
func (h *aiHandler) testConnection(w http.ResponseWriter, r *http.Request) {
	ctx, reqID := r.Context(), audit.RequestIDFrom(r.Context())
	if h.models == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "no inference provider", "this server has no inference provider wired", reqID)
		return
	}
	c, exists, err := h.connection(ctx)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if !exists || c.Spec.BaseURL == "" {
		WriteProblem(w, http.StatusConflict, "no connection", "set the connection's baseURL and model first (PUT /v1/ai/connection)", reqID)
		return
	}
	test := resource.AIConnectionTest{At: h.now().UTC()}
	key, err := h.apiKey(ctx, c.Spec)
	if err != nil {
		test.Error = "the API key couldn't be read from its Secret"
		if errors.Is(err, errNoSecrets) {
			test.Error = "the Secrets capability isn't ready, so the API key can't be read"
		}
	} else {
		tctx, cancel := context.WithTimeout(ctx, connectionTestTimeout)
		start := time.Now()
		test.ToolCalls, err = h.ping(tctx, h.models(c.Spec.BaseURL, key), c.Spec.Model)
		cancel()
		test.LatencyMS = time.Since(start).Milliseconds()
		if err != nil {
			test.Error = err.Error()
		}
	}
	c.Status.LastTest = &test
	got, err := h.conns.Update(ctx, c)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

// ping asks the model to call the ping tool, and says whether it did.
func (h *aiHandler) ping(ctx context.Context, m ai.ChatModel, model string) (bool, error) {
	s, err := m.Chat(ctx, ai.ChatRequest{
		Model:      model,
		Messages:   []ai.Message{{Role: ai.RoleUser, Content: "This is a connection test. Call the ping tool with ok set to true."}},
		Tools:      []ai.Tool{pingTool},
		ToolChoice: ai.ToolChoiceAuto,
		MaxTokens:  256,
	})
	if err != nil {
		return false, err
	}
	defer s.Close()
	resp, err := ai.Collect(s, nil)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(resp.Message.ToolCalls, func(c ai.ToolCall) bool { return c.Name == pingTool.Name }), nil
}

// workItem is a pending investigation a watcher may claim.
type workItem struct {
	ID          string                        `json:"id"`
	IncidentID  string                        `json:"incidentId"`
	Purpose     resource.InvestigationPurpose `json:"purpose"`
	Trigger     resource.InvestigationTrigger `json:"trigger"`
	Notes       string                        `json:"notes,omitempty"`
	RequestedBy string                        `json:"requestedBy,omitempty"`
	RequestedAt time.Time                     `json:"requestedAt"`
	WindowEnds  time.Time                     `json:"windowEndsAt"`
}

// workMessage is a chat answer the caller's watcher should write: a
// pending one in the caller's own conversation.
type workMessage struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversationId"`
	IncidentID     string    `json:"incidentId"`
	RequestedAt    time.Time `json:"requestedAt"`
}

// workResponse is the long poll's answer.
type workResponse struct {
	Investigations []workItem    `json:"investigations"`
	Messages       []workMessage `json:"messages"`
}

// work is the watchers' long poll (plan decision 6): pending
// investigations the caller may run, automatic ones within its scopes
// ("/" or Project IDs) and on-demand ones its own person asked a watcher
// for. It waits up to wait for one, and records the watcher as seen.
func (h *aiHandler) work(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	var wait time.Duration
	if v := q.Get("wait"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < 0 || d > maxWorkWait {
			badRequest(w, r, "wait: a duration up to 30s, such as 30s")
			return
		}
		wait = d
	}
	name, version, scopes := q.Get("name"), q.Get("version"), q["scope"]
	if len(name) > 128 || len(version) > 64 || len(scopes) > 32 {
		badRequest(w, r, "name is at most 128 characters, version 64, and scope given at most 32 times")
		return
	}
	caller, _ := callerFrom(ctx)
	actor := audit.ActorFrom(ctx)
	if name != "" {
		h.watchers.record(watcher{Name: name, Principal: caller.ID, Actor: actor, Version: version, Scopes: scopes, LastSeen: h.now().UTC()})
	}
	wake := make(chan struct{}, 1)
	if wait > 0 && h.bus != nil {
		poke := func(event.Event) {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
		defer h.bus.Subscribe(resource.KindInvestigation, poke)()
		defer h.bus.Subscribe(resource.KindIncidentMessage, poke)()
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		items, err := h.pending(ctx, actor, scopes)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		msgs, err := h.pendingMessages(ctx, actor)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if len(items) > 0 || len(msgs) > 0 || wait == 0 {
			writeJSON(w, http.StatusOK, workResponse{Investigations: items, Messages: msgs})
			return
		}
		select {
		case <-wake:
		case <-deadline.C:
			wait = 0
		case <-ctx.Done():
			return
		}
	}
}

// pending lists the investigations the caller's watcher may claim.
func (h *aiHandler) pending(ctx context.Context, actor string, scopes []string) ([]workItem, error) {
	list, err := h.invs.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := []workItem{}
	now := h.now().UTC()
	for _, inv := range list {
		if inv.Status.State != resource.InvestigationPending || len(inv.Metadata.OwnerRefs) != 1 || !now.Before(resource.InvestigationWindowEnds(inv)) {
			continue
		}
		incID := inv.Metadata.OwnerRefs[0].ID
		switch inv.Spec.Trigger {
		case resource.TriggerAutomatic:
			in, err := h.inScopes(ctx, incID, scopes)
			if err != nil {
				return nil, err
			}
			if !in {
				continue
			}
		default:
			if inv.Spec.Runner != resource.RunnerWatcher || inv.Status.RequestedBy != actor {
				continue
			}
		}
		ok, err := allowedAt(ctx, policy.Action{Name: policy.ActionInvestigationsRun}, resource.Scope{Kind: resource.KindInvestigation, ID: inv.Metadata.ID})
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		out = append(out, workItem{ID: inv.Metadata.ID, IncidentID: incID, Purpose: inv.Spec.Purpose, Trigger: inv.Spec.Trigger,
			Notes: inv.Spec.Notes, RequestedBy: inv.Status.RequestedBy, RequestedAt: inv.Status.RequestedAt, WindowEnds: resource.InvestigationWindowEnds(inv)})
	}
	slices.SortFunc(out, func(a, b workItem) int { return a.RequestedAt.Compare(b.RequestedAt) })
	return out, nil
}

// pendingMessages are the chat answers waiting for the caller's watcher:
// only in the caller's own conversations (the turn's owner is the
// caller), and only those it may run.
func (h *aiHandler) pendingMessages(ctx context.Context, actor string) ([]workMessage, error) {
	out := []workMessage{}
	if h.turns == nil {
		return out, nil
	}
	for _, t := range h.turns.waiting(actor) {
		ok, err := allowedAt(ctx, policy.Action{Name: policy.ActionInvestigationsRun}, resource.Scope{Kind: resource.KindIncidentMessage, ID: t.message})
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, workMessage{ID: t.message, ConversationID: t.conversation, IncidentID: t.incident, RequestedAt: t.created})
		}
	}
	return out, nil
}

// inScopes says whether the Incident is within a watcher's scopes: "/",
// or the ID of the Project the Incident was opened in.
func (h *aiHandler) inScopes(ctx context.Context, incidentID string, scopes []string) (bool, error) {
	if slices.Contains(scopes, "/") {
		return true, nil
	}
	if len(scopes) == 0 {
		return false, nil
	}
	inc, err := h.incidents.Get(ctx, incidentID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, o := range inc.Metadata.OwnerRefs {
		if slices.Contains(scopes, o.ID) || slices.Contains(scopes, string(o.Kind)+"/"+o.ID) {
			return true, nil
		}
	}
	return false, nil
}

// aiStatus is GET /v1/ai's answer.
type aiStatus struct {
	Tier            ai.Tier      `json:"tier"`
	Hardware        *ai.Hardware `json:"hardware,omitempty"`
	RunnerConnected bool         `json:"runnerConnected"`
	BuiltIn         builtInState `json:"builtIn"`
	Watchers        []watcher    `json:"watchers"`
	// Hint says where to turn when no local model fits.
	Hint string `json:"hint,omitempty"`
}

// builtInState is the built-in runner's connection, as status shows it.
type builtInState struct {
	Enabled  bool                       `json:"enabled"`
	Model    string                     `json:"model,omitempty"`
	Source   string                     `json:"source,omitempty"`
	LastTest *resource.AIConnectionTest `json:"lastTest,omitempty"`
}

// tooSmallHint is what to use when the tier offers no local model.
const tooSmallHint = "No local model is offered on this hardware (it needs a GPU with 6 GiB free). " +
	"Use the Claude Code plugin, run `serendip investigate --watch`, or connect an OpenAI-compatible endpoint on your LAN (PUT /v1/ai/connection)."

func (h *aiHandler) state(ctx context.Context) (aiStatus, error) {
	out := aiStatus{Tier: ai.TierTooSmall, Watchers: h.watchers.recent(h.now().Add(-watcherSeen))}
	if h.hardware != nil {
		if hw, err := h.hardware(ctx); err == nil {
			out.Hardware = &hw
			out.Tier = ai.TierFor(hw)
		}
	}
	c, _, err := h.connection(ctx)
	if err != nil {
		return out, err
	}
	out.BuiltIn = builtInState{Enabled: c.Spec.Enabled, Model: c.Spec.Model, Source: c.Spec.Source, LastTest: c.Status.LastTest}
	out.RunnerConnected = c.Spec.Enabled || len(out.Watchers) > 0
	if out.Tier == ai.TierTooSmall {
		out.Hint = tooSmallHint
	}
	return out, nil
}

func (h *aiHandler) status(w http.ResponseWriter, r *http.Request) {
	st, err := h.state(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// readiness is the inference entry of GET /v1/readiness (plan decision
// 14): ready while a runner is connected, its reason the tier.
func (h *aiHandler) readiness(ctx context.Context) provider.Readiness {
	st, err := h.state(ctx)
	rd := provider.Readiness{Ready: st.RunnerConnected, Reason: "runnerConnected"}
	var msg []string
	msg = append(msg, "tier "+string(st.Tier))
	if st.BuiltIn.Enabled {
		msg = append(msg, "built-in runner connected ("+st.BuiltIn.Model+")")
	}
	if n := len(st.Watchers); n > 0 {
		msg = append(msg, fmt.Sprintf("%d watcher(s) seen in the last 10 minutes", n))
	}
	switch {
	case err != nil:
		rd.Ready, rd.Reason = false, "unknown"
		msg = append(msg, "the connection couldn't be read")
	case !st.RunnerConnected:
		rd.Reason = "noRunner"
		msg = append(msg, "no runner connected; investigations wait for one, then fail as noRunner")
	}
	if st.Hint != "" {
		msg = append(msg, st.Hint)
	}
	rd.Message = strings.Join(msg, "; ")
	h.rmu.Lock()
	defer h.rmu.Unlock()
	rd.Since = h.last.Since
	if h.last.Since.IsZero() || h.last.Ready != rd.Ready || h.last.Reason != rd.Reason {
		rd.Since = h.now().UTC()
	}
	h.last = rd
	return rd
}

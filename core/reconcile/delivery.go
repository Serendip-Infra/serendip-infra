package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/notify"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The delivery loop (specs/024-alerts plan decision 7, cs-tools' separate
// loop): it sends the Alerts' pending deliveries through core/notify,
// retrying with backoff, at most one send a second per channel (and 20 a
// minute to a Telegram group), folding a chat channel's queue into one
// digest, and recording silences and severity routing on the delivery.
// Pending deliveries live on the Alert, so a restart resumes them.

// Delivery settings (decision 7).
const (
	MaxDeliveryAttempts = 5
	deliveryPoll        = 5 * time.Second
	channelGap          = time.Second
	telegramGroupPerMin = 20
	// digestLines bounds the Alerts a digest names.
	digestLines = 5
)

// deliveryBackoff is the wait after each failed attempt: MaxDeliveryAttempts
// attempts need one wait fewer (spec 024 T010 F8).
var deliveryBackoff = []time.Duration{10 * time.Second, 30 * time.Second, time.Minute, 5 * time.Minute}

// Notifier sends one notification (core/notify's Client).
type Notifier interface {
	Deliver(ctx context.Context, t notify.Target, m notify.Message) notify.Result
}

// DeliveryOptions wires the delivery loop.
type DeliveryOptions struct {
	Notifier Notifier
	// Secrets reads a channel's Secrets at send time.
	Secrets notify.SecretReader
	// ConsoleURL answers the console's base URL as people reach it now,
	// for "View in console": with HTTPS on it's the console's domain (spec
	// 034). Nil or "" leaves the link out.
	ConsoleURL func() string
	// Source names the install in a notification's footer.
	Source string
}

// consoleURL is the console's base URL now, without a trailing slash; ""
// leaves links out.
func (d *DeliveryLoop) consoleURL() string {
	if d.o.ConsoleURL == nil {
		return ""
	}
	return strings.TrimRight(d.o.ConsoleURL(), "/")
}

// DeliveryLoop sends pending deliveries.
type DeliveryLoop struct {
	s      AlertStores
	writer *alertWriter
	o      DeliveryOptions
	now    func() time.Time

	mu      sync.Mutex
	queued  map[string]bool
	wake    chan struct{}
	lastRun atomic.Int64

	// Per-channel send history, in memory: a restart may send one more
	// than the rate in its first second, which the receiver's own limit
	// (honoured through Retry-After) covers.
	lastSend   map[string]time.Time
	groupSends map[string][]time.Time

	// incidents writes Incidents' delivery results (spec 028), shared
	// with the correlator; nil when Incidents are off.
	incidents *incidentWriter
	// budgets writes Budgets' delivery results (spec 030), shared with the
	// budget evaluator; nil without one.
	budgets *budgetSource
}

// incidentKey prefixes an Incident's ID in the queue, beside Alerts'.
const incidentKey = "incident/"

// EnqueueIncident marks an Incident as having deliveries to send.
func (d *DeliveryLoop) EnqueueIncident(incidentID string) { d.Enqueue(incidentKey + incidentID) }

// EnqueueBudget marks a Budget as having deliveries to send.
func (d *DeliveryLoop) EnqueueBudget(budgetID string) { d.Enqueue(budgetKey + budgetID) }

func newDeliveryLoop(s AlertStores, w *alertWriter, o DeliveryOptions, now func() time.Time) *DeliveryLoop {
	return &DeliveryLoop{s: s, writer: w, o: o, now: now, queued: map[string]bool{}, wake: make(chan struct{}, 1),
		lastSend: map[string]time.Time{}, groupSends: map[string][]time.Time{}}
}

// Enqueue marks an Alert as having deliveries to send.
func (d *DeliveryLoop) Enqueue(alertID string) {
	d.mu.Lock()
	d.queued[alertID] = true
	d.mu.Unlock()
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// LastRun is when the loop last ran a pass (the heartbeat's health check).
func (d *DeliveryLoop) LastRun() time.Time {
	n := d.lastRun.Load()
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(0, n)
}

// Resume queues every Alert with a pending delivery: after a restart, a
// firing is sent again only if its delivery was still pending.
func (d *DeliveryLoop) Resume(ctx context.Context) error {
	all, err := d.s.Alerts.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	pending := func(x resource.AlertDelivery) bool { return x.State == resource.DeliveryPending }
	for _, a := range all {
		if slices.ContainsFunc(a.Status.Deliveries, pending) {
			d.Enqueue(a.Metadata.ID)
		}
	}
	if d.incidents != nil {
		incs, err := d.s.Incidents.List(ctx, store.ListOptions{})
		if err != nil {
			return err
		}
		for _, i := range incs {
			if slices.ContainsFunc(i.Status.Deliveries, pending) {
				d.EnqueueIncident(i.Metadata.ID)
			}
		}
	}
	if d.budgets != nil {
		budgets, err := d.budgets.writer.budgets.List(ctx, store.ListOptions{})
		if err != nil {
			return err
		}
		for _, b := range budgets {
			if slices.ContainsFunc(b.Status.Deliveries, pending) {
				d.EnqueueBudget(b.Metadata.ID)
			}
		}
	}
	return nil
}

// Run resumes, then runs a pass whenever woken, and at least every few
// seconds, until ctx ends.
func (d *DeliveryLoop) Run(ctx context.Context) {
	ctx = audit.WithInterface(audit.WithActor(ctx, AlertsActor), InterfaceName)
	if err := d.Resume(ctx); err != nil {
		log.Printf("reconcile: alert delivery: resume: %v", err)
	}
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.wake:
		case <-t.C:
		}
		next := d.Pass(ctx)
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
		t.Reset(next)
	}
}

// pendingItem is one pending delivery ready to send: an Alert's, an
// Incident's (incident set) or a Budget's (budget set).
type pendingItem struct {
	alert    resource.Alert
	incident *resource.Incident
	budget   *resource.Budget
	d        resource.AlertDelivery
}

// budgetSeverity is a budget notification's, for a channel's minSeverity:
// a crossing is worth attention, never an outage.
const budgetSeverity = resource.SeverityWarning

// severity is what a channel's minSeverity compares with.
func (it pendingItem) severity() resource.Severity {
	switch {
	case it.incident != nil:
		return it.incident.Spec.Severity.AlertSeverity()
	case it.budget != nil:
		return budgetSeverity
	}
	return it.alert.Spec.Severity
}

// single is an item never folded into a digest: an Incident is already
// one message for many Alerts, and a budget isn't an Alert.
func (it pendingItem) single() bool { return it.incident != nil || it.budget != nil }

// ruleID is the rule whose silence applies: the Alert's, or the one that
// opened the Incident (none for an Incident made by hand).
func (it pendingItem) ruleID() string {
	if it.budget != nil {
		return ""
	}
	if it.incident != nil {
		r, ok := strings.CutPrefix(it.incident.Status.OpenedBy, "rule:")
		if !ok {
			return ""
		}
		return r
	}
	return it.alert.Spec.RuleID
}

// ownerID is the queue key of what the delivery belongs to.
func (it pendingItem) ownerID() string {
	if it.incident != nil {
		return incidentKey + it.incident.Metadata.ID
	}
	if it.budget != nil {
		return budgetKey + it.budget.Metadata.ID
	}
	return it.alert.Metadata.ID
}

// itemResult is what happened to one delivery.
type itemResult struct {
	state, threadRef, lastErr string
	retryAt                   *time.Time
	attempted                 bool
}

// Pass sends what's due once and returns how soon to run again.
func (d *DeliveryLoop) Pass(ctx context.Context) time.Duration {
	now := d.now()
	defer d.lastRun.Store(now.UnixNano())
	d.mu.Lock()
	ids := make([]string, 0, len(d.queued))
	for id := range d.queued {
		ids = append(ids, id)
	}
	d.mu.Unlock()
	slices.Sort(ids)

	next := deliveryPoll
	byChannel := map[string][]pendingItem{}
	var channelOrder []string
	for _, id := range ids {
		var a resource.Alert
		var inc *resource.Incident
		var bud *resource.Budget
		var deliveries []resource.AlertDelivery
		// A resolution waits for these to the same channel, so a receiver
		// never sees "resolved" before them.
		first := []string{resource.DeliveryEventFiring}
		if incID, ok := strings.CutPrefix(id, incidentKey); ok {
			if d.incidents == nil {
				d.dequeue(id)
				continue
			}
			got, err := d.s.Incidents.Get(ctx, incID)
			if errors.Is(err, store.ErrNotFound) {
				d.dequeue(id)
				continue
			}
			if err != nil {
				log.Printf("reconcile: incident delivery: %s: %v", incID, err)
				continue
			}
			inc, deliveries = &got, got.Status.Deliveries
			first = []string{resource.DeliveryEventOpened, resource.DeliveryEventSeverityRaised, resource.DeliveryEventReopened}
		} else if budID, ok := strings.CutPrefix(id, budgetKey); ok {
			if d.budgets == nil {
				d.dequeue(id)
				continue
			}
			got, err := d.budgets.writer.budgets.Get(ctx, budID)
			if errors.Is(err, store.ErrNotFound) {
				d.dequeue(id)
				continue
			}
			if err != nil {
				log.Printf("reconcile: budget delivery: %s: %v", budID, err)
				continue
			}
			bud, deliveries = &got, got.Status.Deliveries
		} else {
			got, err := d.s.Alerts.Get(ctx, id)
			if errors.Is(err, store.ErrNotFound) {
				d.dequeue(id)
				continue
			}
			if err != nil {
				log.Printf("reconcile: alert delivery: %s: %v", id, err)
				continue
			}
			a, deliveries = got, got.Status.Deliveries
		}
		left := false
		for _, x := range deliveries {
			if x.State != resource.DeliveryPending {
				continue
			}
			left = true
			if x.NextAttempt != nil && now.Before(*x.NextAttempt) {
				next = min(next, x.NextAttempt.Sub(now))
				continue
			}
			// A resolution waits for its firing to the same channel, so a
			// receiver never sees "resolved" before "firing".
			if x.Event == resource.DeliveryEventResolved && slices.ContainsFunc(deliveries, func(f resource.AlertDelivery) bool {
				return slices.Contains(first, f.Event) && f.ChannelID == x.ChannelID && f.State == resource.DeliveryPending
			}) {
				continue
			}
			if _, ok := byChannel[x.ChannelID]; !ok {
				channelOrder = append(channelOrder, x.ChannelID)
			}
			byChannel[x.ChannelID] = append(byChannel[x.ChannelID], pendingItem{alert: a, incident: inc, budget: bud, d: x})
		}
		if !left {
			d.dequeue(id)
		}
	}

	rules := map[string]*resource.AlertRule{}
	for _, chID := range channelOrder {
		items := byChannel[chID]
		results := make([]itemResult, len(items))
		ch, err := d.s.Channels.Get(ctx, chID)
		if errors.Is(err, store.ErrNotFound) {
			for i := range results {
				results[i] = itemResult{state: resource.DeliveryFailed, lastErr: "the channel no longer exists", attempted: true}
			}
			d.record(ctx, items, results, now)
			continue
		}
		if err != nil {
			log.Printf("reconcile: alert delivery: channel %s: %v", chID, err)
			continue
		}
		// Silences and severity routing first: they send nothing.
		var send []int
		for i, it := range items {
			var r *resource.AlertRule
			ok := true
			if rid := it.ruleID(); rid != "" {
				r, ok = d.rule(ctx, rules, rid)
			}
			switch {
			case !ok:
				continue
			case r != nil && r.Status.Silence != nil && now.Before(r.Status.Silence.Until):
				results[i] = itemResult{state: resource.DeliverySilenced, attempted: true}
			case notify.Route(it.severity(), notifyEvent(it.d.Event), ch.Spec) != "":
				results[i] = itemResult{state: resource.DeliveryBelowMinSeverity, attempted: true}
			default:
				send = append(send, i)
			}
		}
		if len(send) > 0 {
			if wait := d.rateWait(ch, now); wait > 0 {
				next = min(next, wait)
			} else {
				target, terr := d.target(ctx, ch)
				var res notify.Result
				var group []int
				switch {
				case terr != nil:
					res = notify.Result{Err: &notify.SendError{Host: "channel", Msg: terr.Error()}}
					group = send
				case len(send) > 1 && isChat(ch.Spec) && !slices.ContainsFunc(send, func(i int) bool { return items[i].single() }):
					group = send
					res = d.o.Notifier.Deliver(ctx, target, d.digest(items, send))
				default:
					group = send[:1]
					res = d.o.Notifier.Deliver(ctx, target, d.message(ctx, items[send[0]]))
				}
				// Sends can take seconds: the rate and the backoff run from
				// when this one ended.
				after := d.now()
				d.sent(ch, after)
				for _, i := range group {
					results[i] = outcome(items[i].d, res, after)
				}
				if len(send) > len(group) {
					next = min(next, channelGap)
				}
			}
		}
		d.record(ctx, items, results, now)
	}
	return max(next, 100*time.Millisecond)
}

func (d *DeliveryLoop) dequeue(id string) {
	d.mu.Lock()
	delete(d.queued, id)
	d.mu.Unlock()
}

// rule reads an Alert's rule, for its silence. ok is false when it
// couldn't be read: the item waits rather than be sent past a silence.
func (d *DeliveryLoop) rule(ctx context.Context, cache map[string]*resource.AlertRule, id string) (r *resource.AlertRule, ok bool) {
	if r, hit := cache[id]; hit {
		return r, true
	}
	got, err := d.s.Rules.Get(ctx, id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		cache[id] = nil
		return nil, true
	case err != nil:
		log.Printf("reconcile: alert delivery: rule %s: %v", id, err)
		return nil, false
	}
	cache[id] = &got
	return &got, true
}

// isChat: chat channels fold a queue into a digest; a webhook's receiver
// expects one serendip.alert.v1 body per Alert.
func isChat(ch resource.NotificationChannelSpec) bool {
	return ch.Type == resource.ChannelTelegram || ch.Type == resource.ChannelEmail
}

// rateWait is how long until ch may be sent to again.
func (d *DeliveryLoop) rateWait(ch resource.NotificationChannel, now time.Time) time.Duration {
	id := ch.Metadata.ID
	wait := time.Duration(0)
	if last, ok := d.lastSend[id]; ok {
		wait = max(wait, last.Add(channelGap).Sub(now))
	}
	if isTelegramGroup(ch.Spec) {
		recent := d.groupSends[id][:0]
		for _, t := range d.groupSends[id] {
			if now.Sub(t) < time.Minute {
				recent = append(recent, t)
			}
		}
		d.groupSends[id] = recent
		if len(recent) >= telegramGroupPerMin {
			wait = max(wait, recent[0].Add(time.Minute).Sub(now))
		}
	}
	return wait
}

func (d *DeliveryLoop) sent(ch resource.NotificationChannel, now time.Time) {
	d.lastSend[ch.Metadata.ID] = now
	if isTelegramGroup(ch.Spec) {
		d.groupSends[ch.Metadata.ID] = append(d.groupSends[ch.Metadata.ID], now)
	}
}

// isTelegramGroup: groups and channels have negative chat IDs (or a
// public @username); a person's chat is a positive ID.
func isTelegramGroup(ch resource.NotificationChannelSpec) bool {
	return ch.Telegram != nil && (strings.HasPrefix(ch.Telegram.ChatID, "-") || strings.HasPrefix(ch.Telegram.ChatID, "@"))
}

// target is ch with what it refers to.
func (d *DeliveryLoop) target(ctx context.Context, ch resource.NotificationChannel) (notify.Target, error) {
	t := notify.Target{Channel: ch.Spec, Secrets: d.o.Secrets}
	if ch.Spec.Email != nil {
		srv, err := d.s.SMTP.Get(ctx, ch.Spec.Email.SMTPServerID)
		if err != nil {
			return t, errors.New("the channel's SMTP server couldn't be read")
		}
		t.SMTP = &srv.Spec
	}
	return t, nil
}

// outcome turns a send's result into the delivery's next state.
func outcome(x resource.AlertDelivery, res notify.Result, now time.Time) itemResult {
	if res.Err == nil {
		return itemResult{state: res.State, threadRef: res.ThreadRef, attempted: true}
	}
	attempts := x.Attempts + 1
	if !res.Err.Retryable || attempts >= MaxDeliveryAttempts {
		return itemResult{state: resource.DeliveryFailed, lastErr: res.Err.Error(), attempted: true}
	}
	wait := max(deliveryBackoff[min(attempts-1, len(deliveryBackoff)-1)], res.Err.RetryAfter)
	at := now.Add(wait)
	return itemResult{state: resource.DeliveryPending, lastErr: res.Err.Error(), retryAt: &at, attempted: true}
}

// record writes each delivery's result to its Alert, matching it by
// channel, event and queue time.
func (d *DeliveryLoop) record(ctx context.Context, items []pendingItem, results []itemResult, now time.Time) {
	byAlert := map[string][]int{}
	var order []string
	for i, it := range items {
		if !results[i].attempted {
			continue
		}
		key := it.ownerID()
		if _, ok := byAlert[key]; !ok {
			order = append(order, key)
		}
		byAlert[key] = append(byAlert[key], i)
	}
	// What was sent is recorded even as serendipd stops: a send left
	// unrecorded would be sent again after the restart.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for _, key := range order {
		idx := byAlert[key]
		apply := func(deliveries []resource.AlertDelivery) bool {
			changed := false
			for _, i := range idx {
				x, r := items[i].d, results[i]
				for k := range deliveries {
					cur := &deliveries[k]
					// Ref too: a budget's thresholds crossed in one hour
					// share the channel, event and time.
					if cur.State != resource.DeliveryPending || cur.ChannelID != x.ChannelID || cur.Event != x.Event || !cur.At.Equal(x.At) || cur.Ref != x.Ref {
						continue
					}
					cur.State, cur.NextAttempt = r.state, r.retryAt
					if r.lastErr != "" {
						cur.LastError = r.lastErr
					}
					if r.threadRef != "" {
						cur.ThreadRef = r.threadRef
					}
					if r.state != resource.DeliverySilenced && r.state != resource.DeliveryBelowMinSeverity {
						cur.Attempts++
					}
					changed = true
					break
				}
			}
			return changed
		}
		var err error
		if incID, ok := strings.CutPrefix(key, incidentKey); ok {
			_, err = d.incidents.update(ctx, incID, func(i *resource.Incident) bool { return apply(i.Status.Deliveries) })
		} else if budID, ok := strings.CutPrefix(key, budgetKey); ok {
			_, err = d.budgets.writer.update(ctx, budID, func(b *resource.Budget) bool { return apply(b.Status.Deliveries) })
		} else {
			_, err = d.writer.update(ctx, key, func(a *resource.Alert) bool { return apply(a.Status.Deliveries) })
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			log.Printf("reconcile: delivery: couldn't record %s's deliveries; a sent one may be sent again: %v", key, err)
		}
	}
}

// notifyEvent is the sender's event for a delivery's: an Incident's
// opening and severity rise read as firing (spec 028).
func notifyEvent(event string) string {
	switch event {
	case resource.DeliveryEventOpened, resource.DeliveryEventSeverityRaised, resource.DeliveryEventReopened:
		return resource.DeliveryEventFiring
	}
	return event
}

// message is one Alert's or Incident's notification.
func (d *DeliveryLoop) message(ctx context.Context, it pendingItem) notify.Message {
	if it.incident != nil {
		return d.incidentMessage(ctx, it)
	}
	if it.budget != nil {
		return d.budgetMessage(ctx, it)
	}
	a := it.alert
	m := notify.Message{
		Event: it.d.Event, AlertID: a.Metadata.ID, Rule: a.Metadata.Name, Severity: a.Spec.Severity, State: a.Status.State,
		Summary: a.Spec.Summary, Source: d.o.Source, StartedAt: a.Status.StartedAt, ResolvedAt: a.Status.ResolvedAt,
		Value: a.Status.Value, Threshold: a.Status.Threshold,
	}
	if base := d.consoleURL(); base != "" {
		m.ConsoleURL = base + "/alerts/" + a.Metadata.ID
	}
	d.names(ctx, a, &m)
	lasted := time.Duration(0)
	if a.Status.ResolvedAt != nil {
		lasted = a.Status.ResolvedAt.Sub(a.Status.StartedAt)
	}
	if r, err := d.s.Rules.Get(ctx, a.Spec.RuleID); err == nil {
		m.Detail = conditionDetail(r.Spec.Condition, it.d.Event, a.Status.Value, a.Status.Threshold, lasted)
	}
	// A resolution that didn't clear says why, even with the rule gone.
	if it.d.Event == resource.DeliveryEventResolved {
		if s := resolvedDetail(a.Status.ResolvedReason, a.Status.Value, lasted); s != "" {
			m.Detail = s
		}
	}
	// A Node's Alert names its Node: no Component or Environment does.
	// One whose record is gone is named by its ID.
	if a.Spec.NodeID != "" {
		name := a.Spec.NodeID
		if d.s.Nodes != nil {
			if n, err := d.s.Nodes.Get(ctx, a.Spec.NodeID); err == nil {
				name = n.Metadata.Name
			}
		}
		m.Detail = strings.TrimSuffix("Node "+name+": "+m.Detail, ": ")
	}
	if it.d.Event == resource.DeliveryEventResolved {
		// The resolution replies to the firing in the same thread.
		for _, x := range a.Status.Deliveries {
			if x.ChannelID == it.d.ChannelID && x.Event == resource.DeliveryEventFiring && x.ThreadRef != "" {
				m.ThreadRef = x.ThreadRef
			}
		}
	}
	return m
}

// names fills in the Component, Environment, Application and Project.
func (d *DeliveryLoop) names(ctx context.Context, a resource.Alert, m *notify.Message) {
	if a.Spec.ComponentID != "" {
		if c, err := d.s.Components.Get(ctx, a.Spec.ComponentID); err == nil {
			m.Component = c.Metadata.Name
			for _, o := range c.Metadata.OwnerRefs {
				if o.Kind == resource.KindApplication && d.s.Applications != nil {
					if app, err := d.s.Applications.Get(ctx, o.ID); err == nil {
						m.Application = app.Metadata.Name
					}
				}
			}
		}
	}
	if a.Spec.EnvironmentID != "" {
		if env, err := d.s.Environments.Get(ctx, a.Spec.EnvironmentID); err == nil {
			m.Environment = env.Metadata.Name
		}
	}
	if d.s.Owners != nil && d.s.Projects != nil {
		if p, err := projectOf(ctx, d.s.Owners, graph.ResourceRef{Kind: resource.KindAlertRule, ID: a.Spec.RuleID}); err == nil && p != "" {
			if proj, err := d.s.Projects.Get(ctx, p); err == nil {
				m.Project = proj.Metadata.Name
			}
		}
	}
}

// digest folds a chat channel's queue into one message: "3 alerts
// firing, 1 resolved", naming the first few.
func (d *DeliveryLoop) digest(items []pendingItem, idx []int) notify.Message {
	firing, resolved := 0, 0
	sev := resource.SeverityInfo
	var lines []string
	for _, i := range idx {
		it := items[i]
		if it.d.Event == resource.DeliveryEventFiring {
			firing++
		} else {
			resolved++
		}
		if it.alert.Spec.Severity.Meets(sev) {
			sev = it.alert.Spec.Severity
		}
		if len(lines) < digestLines {
			lines = append(lines, it.d.Event+": "+it.alert.Spec.Summary)
		}
	}
	if more := len(idx) - len(lines); more > 0 {
		lines = append(lines, fmt.Sprintf("and %d more", more))
	}
	event, state := resource.DeliveryEventFiring, resource.AlertFiring
	if firing == 0 {
		event, state = resource.DeliveryEventResolved, resource.AlertResolved
	}
	m := notify.Message{
		Event: event, State: state, Severity: sev, Source: d.o.Source, StartedAt: d.now(),
		Summary: fmt.Sprintf("%d alerts firing, %d resolved", firing, resolved),
		Detail:  strings.Join(lines, "; "),
	}
	if base := d.consoleURL(); base != "" {
		m.ConsoleURL = base + "/alerts"
	}
	return m
}

// incidentMessage is an Incident's notification (spec 028 plan decision
// 5): its number and title, what happened, and how many Alerts it holds,
// in the Alert layouts (an opening and a severity rise as firing).
func (d *DeliveryLoop) incidentMessage(ctx context.Context, it pendingItem) notify.Message {
	i := it.incident
	what := map[string]string{
		resource.DeliveryEventOpened:         "opened",
		resource.DeliveryEventSeverityRaised: "severity raised to " + string(i.Spec.Severity),
		resource.DeliveryEventReopened:       "reopened: an Alert fired again",
		resource.DeliveryEventResolved:       "resolved",
		resource.DeliveryEventInvestigated:   "investigated",
	}[it.d.Event]
	m := notify.Message{
		Event: notifyEvent(it.d.Event), AlertID: i.Metadata.ID, Rule: "Incident " + resource.IncidentName(i.Status.Number),
		Severity: i.Spec.Severity.AlertSeverity(), State: string(i.Spec.Status), Source: d.o.Source,
		Summary:   resource.IncidentName(i.Status.Number) + " " + what + ": " + i.Spec.Title,
		StartedAt: i.Status.OpenedAt, ResolvedAt: i.Status.ResolvedAt,
		Incident: &notify.IncidentInfo{
			Number: i.Status.Number, Title: i.Spec.Title, Severity: string(i.Spec.Severity), Status: string(i.Spec.Status),
			Event: it.d.Event, Alerts: len(i.Status.Alerts), Firing: len(i.Status.Firing()),
		},
	}
	m.Detail = fmt.Sprintf("%d alerts, %d firing", m.Incident.Alerts, m.Incident.Firing)
	if base := d.consoleURL(); base != "" {
		m.ConsoleURL = base + "/incidents/" + i.Metadata.ID
	}
	if it.d.Event == resource.DeliveryEventInvestigated {
		d.investigated(ctx, it.d.Ref, &m)
	}
	if len(i.Status.Alerts) > 0 {
		first := i.Status.Alerts[0]
		d.names(ctx, resource.Alert{Spec: resource.AlertSpec{RuleID: first.RuleID, ComponentID: first.ComponentID, EnvironmentID: first.EnvironmentID}}, &m)
	}
	if it.d.Event == resource.DeliveryEventResolved {
		for _, x := range i.Status.Deliveries {
			if x.ChannelID == it.d.ChannelID && x.Event == resource.DeliveryEventOpened && x.ThreadRef != "" {
				m.ThreadRef = x.ThreadRef
			}
		}
	}
	return m
}

// investigated fills in an investigated notification from the
// Investigation it names (spec 029 plan decision 9): the report's summary
// as the detail. One that's gone, or unreadable, still says the Incident
// was investigated.
func (d *DeliveryLoop) investigated(ctx context.Context, invID string, m *notify.Message) {
	m.Detail = ""
	info := &notify.InvestigationInfo{ID: invID}
	m.Incident.Investigation = info
	if d.s.Investigations == nil || invID == "" {
		return
	}
	inv, err := d.s.Investigations.Get(ctx, invID)
	if err != nil || inv.Status.Report == nil {
		return
	}
	info.Result, info.Summary = inv.Status.Report.Result, inv.Status.Report.Summary
	info.NeedsClusterAccess = inv.Status.NeedsClusterAccess
	m.Detail = info.Summary
	if info.NeedsClusterAccess {
		// First, so the card's cap never cuts it off.
		m.Detail = strings.TrimSpace(notify.NeedsClusterAccessLine + " " + m.Detail)
	}
}

// budgetMessage is a Budget's threshold notification (specs/030 plan
// decision 21): which threshold, what crossed it, the budget and the
// month's data quality. Its delivery's Ref names the crossing.
func (d *DeliveryLoop) budgetMessage(ctx context.Context, it pendingItem) notify.Message {
	b := it.budget
	info := &notify.BudgetInfo{Name: b.Metadata.Name, Amount: b.Spec.Amount, Quality: b.Status.Quality, Spend: b.Status.Spend}
	if f := b.Status.Forecast; f != nil {
		total := f.Total
		info.Forecast = &total
	}
	at := it.d.At
	if parts := strings.SplitN(it.d.Ref, "/", 3); len(parts) == 3 {
		info.Month, info.Type = parts[0], parts[1]
		info.Percent, _ = strconv.ParseFloat(parts[2], 64)
	}
	for _, n := range b.Status.Notified {
		if n.Ref() == it.d.Ref {
			info.Value, at = n.Value, n.At
		}
	}
	// A send retried after the month turned: the status's spend, forecast
	// and quality are the new month's, so say only what crossed.
	if info.Month != b.Status.Month {
		info.Spend, info.Forecast, info.Quality = 0, nil, ""
		if info.Type == resource.ThresholdActual {
			info.Spend = info.Value
		}
	}
	if spec, err := insightsSettings(ctx, d.budgets.settings); err == nil {
		info.Currency = spec.Currency
	}
	m := notify.Message{
		Event: it.d.Event, AlertID: b.Metadata.ID, Rule: "Budget " + b.Metadata.Name, Severity: budgetSeverity,
		Source: d.o.Source, StartedAt: at, Budget: info,
	}
	path := "/costs?tab=budgets"
	if p := ownerOf(b.Metadata, resource.KindProject); p != "" {
		path = "/projects/" + p + "?tab=costs"
		if d.budgets.projects != nil {
			if proj, err := d.budgets.projects.Get(ctx, p); err == nil {
				m.Project = proj.Metadata.Name
			}
		}
	}
	if base := d.consoleURL(); base != "" {
		m.ConsoleURL = base + path
	}
	m.Summary, m.Detail = notify.BudgetLines(*info)
	return m
}

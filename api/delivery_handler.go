package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The delivery routes (spec 030 plan decisions 17–19): decode the scope,
// Environment and period, read the records, run core/delivery, encode.
//
//   - GET /v1/deliveries lists one Application's delivery records.
//   - GET /v1/insights/delivery gives the DORA-aligned insights of one
//     Application, or of a Project's Applications side by side, never
//     blended into one Project figure.
//
// Both are decided at the Application or the Project (targetDeliveryScope).
// Records are read by their Application, never by their stored Project:
// a record filed under a Project its Application had just left (RP-155)
// follows the Application. Builds, Incidents and Environment names are
// shown and counted only when the caller may read them (criterion 29),
// through the route's read filter, which fails closed.

// maxDeliveryDays bounds a period: the 13 months records are kept, and a
// little more.
const maxDeliveryDays = 400

// defaultDeliveryDays is the period when none is given: the last 30 days,
// today included.
const defaultDeliveryDays = 30

// maxDeliveryRecords caps GET /v1/deliveries' answer; past it the answer
// is truncated and says so (RP-161).
const maxDeliveryRecords = 1000

// readyLookback widens the records read before the period, so a deploy
// requested just before it and Ready inside it counts in the deployment
// days and the lead time, which go by readyAt.
const readyLookback = 24 * time.Hour

const (
	rolloutRateLabel = "platform-observed, not a DORA metric"
	countedNote      = "counted deploys are initial, newRelease and promotion; rollbacks and redeploys are shown beside them, not counted"
	evidenceNote     = "only records, Builds and Incidents you may read are counted or listed, so another reader can see different numbers"
)

// deliveryRecords is what the routes read of the delivery store.
type deliveryRecords interface {
	List(ctx context.Context, q store.DeliveryQuery) ([]store.DeliveryRecord, error)
}

// deliveryTree is what the routes read of the ownership graph.
type deliveryTree interface {
	Ancestors(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
	Descendants(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
}

type deliveryHandler struct {
	records   deliveryRecords
	tree      deliveryTree
	projects  store.Store[resource.ProjectSpec, resource.ProjectStatus]
	apps      store.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	envs      store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	comps     store.Store[resource.ComponentSpec, resource.ComponentStatus]
	deploys   store.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	now       func() time.Time
}

func registerDeliveries(mux Mux, db *sql.DB) {
	(&deliveryHandler{
		records:   sqlite.NewDeliveries(db),
		tree:      graph.NewSQLiteGraph(db),
		projects:  sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
		apps:      sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
		envs:      sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment),
		comps:     sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		deploys:   sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment),
		incidents: sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident),
		now:       time.Now,
	}).Register(mux)
}

func (h *deliveryHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/deliveries", h.list)
	mux.HandleFunc("GET /v1/insights/delivery", h.insights)
}

// deliveryScope parses the routes' scope: application=…, or project=…,
// never both.
func deliveryScope(r *http.Request) (resource.Scope, bool) {
	q := r.URL.Query()
	app, project := q.Get("application"), q.Get("project")
	switch {
	case app != "" && project == "":
		return resource.Scope{Kind: resource.KindApplication, ID: app}, true
	case project != "" && app == "":
		return resource.Scope{Kind: resource.KindProject, ID: project}, true
	}
	return resource.Scope{}, false
}

func (h *deliveryHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	failQuery(w, r, err)
}

// period reads from and to, UTC days (to included), defaulting to the
// last 30 days. The end is clamped to now, so the answer's "to" is the
// time it was read when the period reaches today.
func (h *deliveryHandler) period(r *http.Request) (delivery.Period, error) {
	now := h.now().UTC()
	today := delivery.Day(now)
	from, to, err := dayPeriod(r, today, today.AddDate(0, 0, 1-defaultDeliveryDays), maxDeliveryDays)
	if err != nil {
		return delivery.Period{}, err
	}
	if to.After(now) {
		to = now
	}
	return delivery.Period{From: from, To: to}, nil
}

// projectOf is the Project an Application belongs to, or "" for none.
func (h *deliveryHandler) projectOf(ctx context.Context, appID string) (string, error) {
	up, err := h.tree.Ancestors(ctx, graph.ResourceRef{Kind: resource.KindApplication, ID: appID})
	if err != nil {
		return "", err
	}
	for _, o := range up {
		if o.Kind == resource.KindProject {
			return o.ID, nil
		}
	}
	return "", nil
}

// owned lists the IDs of kind beneath ref, at any depth, in the graph's
// order.
func (h *deliveryHandler) owned(ctx context.Context, ref graph.ResourceRef, kind resource.Kind) ([]string, error) {
	all, err := h.tree.Descendants(ctx, ref)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range all {
		if d.Kind == kind {
			out = append(out, d.ID)
		}
	}
	return out, nil
}

// envChoice is the Environment an answer is for.
type envChoice struct {
	// Name is the Environment's name when the caller may read it, else
	// its ID.
	ID, Name string
	// Chosen: the caller named it; otherwise it was defaulted.
	Chosen bool
	// Production: it's marked as such, and the caller may read it.
	Production bool
}

// environment resolves the Environment for a Project's insights: the one
// named, which must be the Project's, or by default the pipeline's last
// stage (resource.Pipeline.Last), or the Project's only Environment.
func (h *deliveryHandler) environment(ctx context.Context, project resource.Project, named string) (envChoice, error) {
	envs, err := h.owned(ctx, graph.ResourceRef{Kind: resource.KindProject, ID: project.Metadata.ID}, resource.KindEnvironment)
	if err != nil {
		return envChoice{}, err
	}
	c := envChoice{ID: named, Chosen: named != ""}
	// What the Project holds (its pipeline, its Environments) is said only
	// to a caller who may read it: anyone else can't tell an Environment
	// that isn't the Project's from one they may not read.
	projectRead, err := mayRead(ctx, resource.KindProject, project.Metadata.ID)
	if err != nil {
		return envChoice{}, err
	}
	noDefault := func(why string, args ...any) error {
		if !projectRead {
			return badQueryf("environment: required: no default Environment could be chosen")
		}
		return badQueryf("environment: required: "+why, args...)
	}
	switch {
	case named != "":
		ok := slices.Contains(envs, named)
		if ok && !projectRead {
			if ok, err = mayRead(ctx, resource.KindEnvironment, named); err != nil {
				return c, err
			}
		}
		if !ok && !projectRead {
			return c, badQueryf("environment: %s isn't an Environment of the Project that you may read", named)
		}
		if !ok {
			return c, badQueryf("environment: %s isn't an Environment of the Project", named)
		}
	case len(project.Spec.Pipeline.Paths) > 0:
		if c.ID = project.Spec.Pipeline.Last(envs); c.ID == "" {
			return c, noDefault("none of the pipeline's last stages exists")
		}
	case len(envs) == 1:
		c.ID = envs[0]
	default:
		return c, noDefault("the Project has no pipeline and %d Environments", len(envs))
	}
	c.Name = c.ID
	ok, err := mayRead(ctx, resource.KindEnvironment, c.ID)
	if err != nil || !ok {
		return c, err
	}
	env, err := h.envs.Get(ctx, c.ID)
	if err != nil {
		return c, err
	}
	c.Name, c.Production = env.Metadata.Name, env.Spec.Production
	return c, nil
}

// mayRead answers through the route's read filter, and fails closed
// without one.
func mayRead(ctx context.Context, kind resource.Kind, id string) (bool, error) {
	f, ok := ctx.Value(readFilterKey{}).(readFilter)
	if !ok || id == "" {
		return false, nil
	}
	return f(ctx, kind, id)
}

// lookups caches one answer's reads: Component names, Deployments'
// placements and read decisions.
type lookups struct {
	h          *deliveryHandler
	names      map[string]string
	placements map[string]*delivery.Placement
	readable   map[resource.Scope]bool
}

func (h *deliveryHandler) lookups() *lookups {
	return &lookups{h: h, names: map[string]string{}, placements: map[string]*delivery.Placement{}, readable: map[resource.Scope]bool{}}
}

// component is a Component's name; one no longer stored reads "deleted".
func (l *lookups) component(ctx context.Context, id string) (string, error) {
	if name, ok := l.names[id]; ok {
		return name, nil
	}
	c, err := l.h.comps.Get(ctx, id)
	name := c.Metadata.Name
	switch {
	case errors.Is(err, store.ErrNotFound):
		name = "deleted"
	case err != nil:
		return "", err
	}
	l.names[id] = name
	return name, nil
}

// placement is where a stored Deployment runs; nil for one not stored.
func (l *lookups) placement(ctx context.Context, id string) (*delivery.Placement, error) {
	if p, ok := l.placements[id]; ok {
		return p, nil
	}
	d, err := l.h.deploys.Get(ctx, id)
	var p *delivery.Placement
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return nil, err
	default:
		p = &delivery.Placement{Component: d.Spec.Component, Environment: owner(d.Metadata, resource.KindEnvironment)}
	}
	l.placements[id] = p
	return p, nil
}

func (l *lookups) mayRead(ctx context.Context, kind resource.Kind, id string) (bool, error) {
	s := resource.Scope{Kind: kind, ID: id}
	if ok, hit := l.readable[s]; hit {
		return ok, nil
	}
	ok, err := mayRead(ctx, kind, id)
	if err == nil {
		l.readable[s] = ok
	}
	return ok, err
}

// ---- GET /v1/deliveries ----

func (h *deliveryHandler) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := deliveryScope(r)
	if !ok || scope.Kind != resource.KindApplication {
		h.fail(w, r, badQueryf("application: required, an Application's ID"))
		return
	}
	p, err := h.period(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	app, err := h.apps.Get(ctx, scope.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := deliveriesAnswer{Application: costRef{app.Metadata.ID, app.Metadata.Name}, From: p.From, To: p.To, Records: []deliveryRecordView{}}
	// One more than is listed, to know there are more.
	q := store.DeliveryQuery{From: p.From, To: p.To, ApplicationID: app.Metadata.ID, Limit: maxDeliveryRecords + 1}
	if named := r.URL.Query().Get("environment"); named != "" {
		project, err := h.applicationProject(ctx, app.Metadata.ID)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		env, err := h.environment(ctx, project, named)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		out.Environment = &costRef{env.ID, env.Name}
		q.EnvironmentID = env.ID
	}
	recs, err := h.records.List(ctx, q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	l := h.lookups()
	plain := make([]delivery.Record, 0, len(recs))
	for _, rec := range recs {
		plain = append(plain, rec.Record)
	}
	out.Limitations = []delivery.Limitation{{Code: "counted", Text: countedNote}, {Code: "evidence", Text: evidenceNote}}
	// The records read are the earliest, and rebuilt ones come before any
	// live one, so the first live record read is the first in the period.
	// When every record read was rebuilt, the live ones (if any) lie past
	// the cut: say nothing rather than "none recorded".
	truncated := len(recs) > maxDeliveryRecords
	if from, partial := delivery.CompleteFrom(plain); !truncated || !from.IsZero() || !partial {
		out.Limitations = append(out.Limitations, completeFrom(from, partial)...)
	}
	if truncated {
		recs, out.Truncated = recs[:maxDeliveryRecords], true
		out.Limitations = append(out.Limitations, delivery.Limitation{Code: "truncated",
			Text: fmt.Sprintf("only the first %d records are listed; ask for a shorter period", maxDeliveryRecords)})
	}
	for _, rec := range recs {
		v, err := h.recordView(ctx, l, rec)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		out.Records = append(out.Records, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// applicationProject is the Project an Application belongs to; one in no
// Project has no Environments to measure (400).
func (h *deliveryHandler) applicationProject(ctx context.Context, appID string) (resource.Project, error) {
	id, err := h.projectOf(ctx, appID)
	if err != nil {
		return resource.Project{}, err
	}
	if id == "" {
		return resource.Project{}, badQueryf("application: the Application belongs to no Project, so it has no Environments")
	}
	return h.projects.Get(ctx, id)
}

// completeFrom is the limitation saying from when the records are
// complete, when some were rebuilt from the audit log.
func completeFrom(from time.Time, partial bool) []delivery.Limitation {
	var out []delivery.Limitation
	for _, l := range delivery.Limitations(delivery.LimitationInput{Partial: partial, CompleteFrom: from}) {
		if l.Code == "completeFrom" {
			out = append(out, l)
		}
	}
	return out
}

// ---- GET /v1/insights/delivery ----

func (h *deliveryHandler) insights(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	scope, ok := deliveryScope(r)
	if !ok {
		h.fail(w, r, badQueryf("application or project: one of them, an ID"))
		return
	}
	p, err := h.period(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	var appIDs []string
	var project resource.Project
	if scope.Kind == resource.KindApplication {
		if _, err := h.apps.Get(ctx, scope.ID); err != nil {
			h.fail(w, r, err)
			return
		}
		appIDs = []string{scope.ID}
		if project, err = h.applicationProject(ctx, scope.ID); err != nil {
			h.fail(w, r, err)
			return
		}
	} else {
		if project, err = h.projects.Get(ctx, scope.ID); err != nil {
			h.fail(w, r, err)
			return
		}
		if appIDs, err = h.owned(ctx, graph.ResourceRef{Kind: resource.KindProject, ID: scope.ID}, resource.KindApplication); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	env, err := h.environment(ctx, project, r.URL.Query().Get("environment"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	incidents, err := h.incidentsIn(ctx, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := insightsAnswer{Scope: scope.String(), From: p.From, To: p.To,
		Environment:  insightsEnvView{ID: env.ID, Name: env.Name, Chosen: env.Chosen},
		Applications: []appInsightView{}}
	l := h.lookups()
	for _, id := range appIDs {
		// A Project's Applications are listed only where the caller may
		// read them; the route already decided the one Application.
		if scope.Kind == resource.KindProject {
			ok, err := l.mayRead(ctx, resource.KindApplication, id)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			if !ok {
				continue
			}
		}
		v, err := h.appInsight(ctx, l, id, env, p, incidents)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		out.Applications = append(out.Applications, v)
	}
	writeJSON(w, http.StatusOK, out)
}

// incidentsIn is every Incident opened in the period, the only ones the
// insights use: Incident resolution counts those opened in it, and a
// deploy's context those opened while its release ran, after its readyAt
// in the period. Read permission is decided later, only for the ones that
// bear on an Application (RP-161). It reads every stored Incident and
// filters here: openedAt is in the status document, not a column, and
// closed Incidents are kept a year (reconcile.IncidentRetention), about
// what a long period reads anyway (RP-161).
func (h *deliveryHandler) incidentsIn(ctx context.Context, p delivery.Period) ([]resource.Incident, error) {
	all, err := h.incidents.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	out := make([]resource.Incident, 0, len(all))
	for _, inc := range all {
		if p.Contains(inc.Status.OpenedAt) {
			out = append(out, inc)
		}
	}
	slices.SortFunc(out, func(a, b resource.Incident) int {
		return cmp.Or(a.Status.OpenedAt.Compare(b.Status.OpenedAt), cmp.Compare(a.Metadata.ID, b.Metadata.ID))
	})
	return out, nil
}

// relevant are the Incidents that bear on the Application's Components in
// the Environment (delivery.Affects) and that the caller may read. One the
// caller can't read, such as a platform Incident for a Project's reader,
// is neither shown nor counted (criterion 29).
func (h *deliveryHandler) relevant(ctx context.Context, l *lookups, incs []resource.Incident, s delivery.Scope) ([]delivery.Incident, error) {
	var placeErr error
	s.Deployment = func(id string) (delivery.Placement, bool) {
		p, err := l.placement(ctx, id)
		if err != nil {
			placeErr = err
		}
		if p == nil {
			return delivery.Placement{}, false
		}
		return *p, true
	}
	var out []delivery.Incident
	for _, inc := range incs {
		comps, ok := delivery.Affects(inc.Status.Affected, s)
		if placeErr != nil {
			return nil, placeErr
		}
		if !ok {
			continue
		}
		if ok, err := l.mayRead(ctx, resource.KindIncident, inc.Metadata.ID); err != nil || !ok {
			if err != nil {
				return nil, err
			}
			continue
		}
		i := delivery.Incident{ID: inc.Metadata.ID, OpenedAt: inc.Status.OpenedAt, Components: comps}
		if inc.Status.ResolvedAt != nil {
			i.ResolvedAt = *inc.Status.ResolvedAt
		}
		out = append(out, i)
	}
	return out, nil
}

func (h *deliveryHandler) appInsight(ctx context.Context, l *lookups, appID string, env envChoice, p delivery.Period, incs []resource.Incident) (appInsightView, error) {
	app, err := h.apps.Get(ctx, appID)
	if err != nil {
		return appInsightView{}, err
	}
	// Records from a day before the period to now: the period's deploys,
	// those Ready inside it, and the later deploys that recovered or
	// rolled them back. No end and no limit: a deploy's outcome can be
	// settled by any later one, and it's one Application in one
	// Environment.
	recs, err := h.records.List(ctx, store.DeliveryQuery{From: p.From.Add(-readyLookback), ApplicationID: appID, EnvironmentID: env.ID})
	if err != nil {
		return appInsightView{}, err
	}
	compIDs, err := h.owned(ctx, graph.ResourceRef{Kind: resource.KindApplication, ID: appID}, resource.KindComponent)
	if err != nil {
		return appInsightView{}, err
	}
	comps := map[string]bool{}
	for _, c := range compIDs {
		comps[c] = true
	}
	all := make([]delivery.Record, 0, len(recs))
	for _, rec := range recs {
		all = append(all, rec.Record)
		comps[rec.Component] = true
	}
	related, err := h.relevant(ctx, l, incs, delivery.Scope{Application: appID, Environment: env.ID, Components: comps})
	if err != nil {
		return appInsightView{}, err
	}

	days := delivery.Days(all, p)
	lead := delivery.Lead(all, p)
	fails := delivery.Measure(all, p)
	rec := delivery.Recover(all, p)
	res := delivery.Resolve(related, p)
	during := delivery.Context(all, related, p)

	v := appInsightView{Application: costRef{app.Metadata.ID, app.Metadata.Name}}
	// Limitations (criterion 28), with this Application's own counts. From
	// when the records are complete reads every record read, up to now.
	from, partial := delivery.CompleteFrom(all)
	v.Limitations = delivery.Limitations(delivery.LimitationInput{Environment: env.Name, Chosen: env.Chosen, Production: env.Production,
		WithoutCommit: len(lead.WithoutCommit), Partial: partial, CompleteFrom: from})
	v.Limitations = append(v.Limitations, delivery.Limitation{Code: "counted", Text: countedNote},
		delivery.Limitation{Code: "evidence", Text: evidenceNote})

	// Deployment frequency: deployment days, with the per-Component counts
	// beside them, never summed into them.
	v.DeploymentFrequency = frequencyView{DeploymentDays: len(days.Days), Days: []string{}, PerWeek: round6(days.PerWeek),
		PerComponent: []componentCountView{}, Records: nonNil(days.Evidence)}
	for _, d := range days.Days {
		v.DeploymentFrequency.Days = append(v.DeploymentFrequency.Days, d.Format(resource.DateLayout))
	}
	if len(days.Days) > 1 {
		s := seconds(days.MedianBetween)
		v.DeploymentFrequency.MedianBetweenSeconds = &s
	}
	perComp := make([]string, 0, len(days.PerComponent))
	for c := range days.PerComponent {
		perComp = append(perComp, c)
	}
	slices.Sort(perComp)
	for _, c := range perComp {
		name, err := l.component(ctx, c)
		if err != nil {
			return v, err
		}
		v.DeploymentFrequency.PerComponent = append(v.DeploymentFrequency.PerComponent,
			componentCountView{Component: costRef{c, name}, Deploys: days.PerComponent[c]})
	}

	// Lead time: the values with fewer than 5, else the median and P90.
	v.LeadTime = leadView{Count: lead.N, Records: nonNil(lead.Evidence), WithoutCommit: nonNil(lead.WithoutCommit)}
	if lead.N < delivery.MinForPercentiles {
		for _, d := range lead.Values {
			v.LeadTime.ValuesSeconds = append(v.LeadTime.ValuesSeconds, seconds(d))
		}
	} else {
		m, p90 := seconds(lead.Median), seconds(lead.P90)
		v.LeadTime.MedianSeconds, v.LeadTime.P90Seconds = &m, &p90
	}

	n, d := fails.RolloutRate()
	v.RolloutFailureRate = rolloutRateView{Failed: n, Settled: d, Rate: rate(n, d), Label: rolloutRateLabel, Failures: []rolloutFailureView{}}
	for _, ro := range fails.Rollout {
		f := rolloutFailureView{Record: ro.ID, FailureAt: ro.Failure, SelfRecovered: ro.SelfRecovered}
		if ro.SelfRecovered {
			s := seconds(ro.ToReady)
			f.ToReadySeconds = &s
		}
		v.RolloutFailureRate.Failures = append(v.RolloutFailureRate.Failures, f)
	}
	n, d = fails.ChangeFailRate()
	v.ChangeFailRate = changeFailView{Failed: n, Settled: d, Rate: rate(n, d), Label: delivery.ChangeFailLabel,
		Records: nonNil(fails.ChangeFailed), Unresolved: nonNil(fails.Unresolved)}
	v.Settled, v.Superseded, v.InProgress = nonNil(fails.Settled), nonNil(fails.Superseded), nonNil(fails.InProgress)

	v.Recovery = recoveryView{Recovered: []recoveryEntryView{}, Open: nonNil(rec.Open), Note: delivery.RecoveryNote}
	if len(rec.Recovered) > 0 {
		s := seconds(rec.Median)
		v.Recovery.MedianSeconds = &s
	}
	for _, e := range rec.Recovered {
		v.Recovery.Recovered = append(v.Recovery.Recovered, recoveryEntryView{Record: e.ID, From: e.From, ReadyAt: e.ReadyAt, Seconds: seconds(e.Duration), By: e.By})
	}

	v.IncidentResolution = resolutionView{Resolved: nonNil(res.Resolved), Open: nonNil(res.Open)}
	if len(res.Resolved) > 0 {
		s := seconds(res.Median)
		v.IncidentResolution.MedianSeconds = &s
	}
	v.Context = contextView{Label: delivery.ContextLabel, Deploys: during}

	// Evidence: every record a number names, and each record requested in
	// the period, with its Build and the Incidents linked.
	shown := map[string]bool{}
	for _, r := range all {
		if p.Contains(r.RequestedAt) {
			shown[r.ID] = true
		}
	}
	for _, ids := range [][]string{days.Evidence, lead.Evidence, lead.WithoutCommit, fails.Settled, fails.ChangeFailed} {
		for _, id := range ids {
			shown[id] = true
		}
	}
	for _, e := range rec.Recovered {
		shown[e.ID], shown[e.By] = true, true
	}
	v.Records = []deliveryRecordView{}
	for _, r := range recs {
		if !shown[r.ID] {
			continue
		}
		rv, err := h.recordView(ctx, l, r)
		if err != nil {
			return v, err
		}
		v.Records = append(v.Records, rv)
	}
	linked := map[string]bool{}
	for _, id := range slices.Concat(res.Resolved, res.Open) {
		linked[id] = true
	}
	for _, list := range during {
		for _, id := range list {
			linked[id] = true
		}
	}
	// incs is in openedAt order, so the links are too.
	v.Incidents = []incidentLinkView{}
	for _, inc := range incs {
		if !linked[inc.Metadata.ID] {
			continue
		}
		v.Incidents = append(v.Incidents, incidentLinkView{ID: inc.Metadata.ID, Number: inc.Status.Number, Title: inc.Spec.Title,
			OpenedAt: inc.Status.OpenedAt, ResolvedAt: inc.Status.ResolvedAt, Link: "/v1/incidents/" + inc.Metadata.ID})
	}
	return v, nil
}

// recordView renders a record with its Component's name, its Build linked
// when the caller may read it, and why it isn't counted when it isn't.
func (h *deliveryHandler) recordView(ctx context.Context, l *lookups, r store.DeliveryRecord) (deliveryRecordView, error) {
	name, err := l.component(ctx, r.Component)
	if err != nil {
		return deliveryRecordView{}, err
	}
	// The Environment is named only where the caller may read it: an
	// Application's reader may not read every Environment of its Project.
	// The Deployment's ID is shown: it places the Application's own
	// Component, and deliveries/read is decided at the Application.
	env := ""
	if ok, err := l.mayRead(ctx, resource.KindEnvironment, r.Environment); err != nil {
		return deliveryRecordView{}, err
	} else if ok {
		env = r.Environment
	}
	v := deliveryRecordView{ID: r.ID, Deployment: r.Deployment, Component: costRef{r.Component, name}, Environment: env,
		Release: r.Release, RequestedRelease: r.RequestedRelease, Kind: r.Kind, Source: r.Source, Via: r.Via,
		Outcome: r.Outcome(), Failed: r.HasFailed(), RequestedAt: r.RequestedAt,
		CommittedAt: timePtr(r.CommittedAt), ReadyAt: timePtr(r.ReadyAt), DeadlineAt: timePtr(r.DeadlineAt),
		FailedAt: timePtr(r.FailedAt), SupersededAt: timePtr(r.SupersededAt), SupersedeCause: r.SupersedeCause,
		RolledBackBy: r.RolledBackBy}
	switch {
	case r.Source == delivery.SourceAudit:
		// Its outcome was never observed: not "progressing".
		v.Outcome = outcomeUnknown
		v.NotCounted = "rebuilt from the audit log: it has no ready time, so it isn't counted"
	case r.Kind == "":
		v.NotCounted = "not classified yet"
	case !r.Kind.Counted():
		v.NotCounted = "a " + string(r.Kind) + ": shown beside the counted deploys, not counted"
	}
	v.Counted = v.NotCounted == ""
	if r.Build != "" {
		ok, err := l.mayRead(ctx, resource.KindBuild, r.Build)
		if err != nil {
			return v, err
		}
		if ok {
			v.Build = &buildLinkView{ID: r.Build, Link: "/v1/builds/" + r.Build}
		}
	}
	return v, nil
}

// outcomeUnknown is a rebuilt record's outcome: the audit log has the
// request only (spec item 8).
const outcomeUnknown delivery.Outcome = "unknown"

func seconds(d time.Duration) int64 { return int64(math.Round(d.Seconds())) }

func rate(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	r := round6(float64(n) / float64(d))
	return &r
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

// ---- The answers' shapes. Durations are whole seconds. ----

type buildLinkView struct {
	ID   string `json:"id"`
	Link string `json:"link"`
}

type deliveryRecordView struct {
	ID         string  `json:"id"`
	Deployment string  `json:"deployment"`
	Component  costRef `json:"component"`
	// Environment is empty when the caller may not read it.
	Environment      string           `json:"environment,omitempty"`
	Release          string           `json:"release,omitempty"`
	RequestedRelease string           `json:"requestedRelease,omitempty"`
	Build            *buildLinkView   `json:"build,omitempty"`
	Kind             delivery.Kind    `json:"kind,omitempty"`
	Source           delivery.Source  `json:"source"`
	Via              delivery.Via     `json:"via,omitempty"`
	Outcome          delivery.Outcome `json:"outcome"`
	// Failed marks a deploy that reached failed or timedOut at any point,
	// even if it then became Ready.
	Failed         bool       `json:"failed,omitempty"`
	RequestedAt    time.Time  `json:"requestedAt"`
	CommittedAt    *time.Time `json:"committedAt,omitempty"`
	ReadyAt        *time.Time `json:"readyAt,omitempty"`
	DeadlineAt     *time.Time `json:"deadlineAt,omitempty"`
	FailedAt       *time.Time `json:"failedAt,omitempty"`
	SupersededAt   *time.Time `json:"supersededAt,omitempty"`
	SupersedeCause string     `json:"supersedeCause,omitempty"`
	RolledBackBy   string     `json:"rolledBackBy,omitempty"`
	Counted        bool       `json:"counted"`
	NotCounted     string     `json:"notCounted,omitempty"`
}

type deliveriesAnswer struct {
	Application costRef              `json:"application"`
	Environment *costRef             `json:"environment,omitempty"`
	From        time.Time            `json:"from"`
	To          time.Time            `json:"to"`
	Records     []deliveryRecordView `json:"records"`
	// Truncated: more records than maxDeliveryRecords were requested in
	// the period; the first ones are listed.
	Truncated   bool                  `json:"truncated,omitempty"`
	Limitations []delivery.Limitation `json:"limitations"`
}

type insightsEnvView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Chosen is false when the Environment was defaulted to the pipeline's
	// last (or the Project's only) one.
	Chosen bool `json:"chosen"`
}

type componentCountView struct {
	Component costRef `json:"component"`
	Deploys   int     `json:"deploys"`
}

type frequencyView struct {
	DeploymentDays       int      `json:"deploymentDays"`
	Days                 []string `json:"days"`
	PerWeek              float64  `json:"perWeek"`
	MedianBetweenSeconds *int64   `json:"medianBetweenSeconds,omitempty"`
	// PerComponent is shown beside the deployment days and never summed
	// into them.
	PerComponent []componentCountView `json:"perComponent"`
	Records      []string             `json:"records"`
}

type leadView struct {
	Count         int    `json:"count"`
	MedianSeconds *int64 `json:"medianSeconds,omitempty"`
	P90Seconds    *int64 `json:"p90Seconds,omitempty"`
	// ValuesSeconds lists the values instead, with fewer than 5 (absent
	// with none: count says so).
	ValuesSeconds []int64  `json:"valuesSeconds,omitempty"`
	Records       []string `json:"records"`
	WithoutCommit []string `json:"withoutCommit"`
}

type rolloutFailureView struct {
	Record         string    `json:"record"`
	FailureAt      time.Time `json:"failureAt"`
	SelfRecovered  bool      `json:"selfRecovered,omitempty"`
	ToReadySeconds *int64    `json:"toReadySeconds,omitempty"`
}

type rolloutRateView struct {
	Failed   int                  `json:"failed"`
	Settled  int                  `json:"settled"`
	Rate     *float64             `json:"rate,omitempty"`
	Label    string               `json:"label"`
	Failures []rolloutFailureView `json:"failures"`
}

type changeFailView struct {
	Failed     int      `json:"failed"`
	Settled    int      `json:"settled"`
	Rate       *float64 `json:"rate,omitempty"`
	Label      string   `json:"label"`
	Records    []string `json:"records"`
	Unresolved []string `json:"unresolved"`
}

type recoveryEntryView struct {
	Record  string    `json:"record"`
	From    time.Time `json:"from"`
	ReadyAt time.Time `json:"readyAt"`
	Seconds int64     `json:"seconds"`
	By      string    `json:"by"`
}

type recoveryView struct {
	MedianSeconds *int64              `json:"medianSeconds,omitempty"`
	Recovered     []recoveryEntryView `json:"recovered"`
	Open          []string            `json:"open"`
	Note          string              `json:"note"`
}

type resolutionView struct {
	MedianSeconds *int64   `json:"medianSeconds,omitempty"`
	Resolved      []string `json:"resolved"`
	Open          []string `json:"open"`
}

type contextView struct {
	Label   string              `json:"label"`
	Deploys map[string][]string `json:"deploys"`
}

type incidentLinkView struct {
	ID         string     `json:"id"`
	Number     int64      `json:"number"`
	Title      string     `json:"title"`
	OpenedAt   time.Time  `json:"openedAt"`
	ResolvedAt *time.Time `json:"resolvedAt,omitempty"`
	Link       string     `json:"link"`
}

type appInsightView struct {
	Application         costRef               `json:"application"`
	Limitations         []delivery.Limitation `json:"limitations"`
	DeploymentFrequency frequencyView         `json:"deploymentFrequency"`
	LeadTime            leadView              `json:"leadTime"`
	RolloutFailureRate  rolloutRateView       `json:"rolloutFailureRate"`
	ChangeFailRate      changeFailView        `json:"changeFailRate"`
	// Settled are the deploys in both rates' denominators; Superseded and
	// InProgress are in neither.
	Settled            []string             `json:"settled"`
	Superseded         []string             `json:"superseded"`
	InProgress         []string             `json:"inProgress"`
	Recovery           recoveryView         `json:"recovery"`
	IncidentResolution resolutionView       `json:"incidentResolution"`
	Context            contextView          `json:"context"`
	Records            []deliveryRecordView `json:"records"`
	Incidents          []incidentLinkView   `json:"incidents"`
}

// insightsAnswer has one entry per Application, and no total: DORA
// measures one application at a time (criterion 28).
type insightsAnswer struct {
	Scope        string           `json:"scope"`
	From         time.Time        `json:"from"`
	To           time.Time        `json:"to"`
	Environment  insightsEnvView  `json:"environment"`
	Applications []appInsightView `json:"applications"`
}

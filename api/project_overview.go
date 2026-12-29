package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// GET /v1/projects/{id}/overview (spec 035 plan decision 3): what runs
// where in one Project, and what needs attention, in one request.
//
// The route is unchecked and filtered here, as a list is: a caller whose
// role sits on one Environment can't read the Project, and still gets that
// Environment's part. Nothing says there is more: what the caller can't
// read is neither named nor counted. A caller who can read none of it gets
// the refusal GET /v1/projects/{id} gives, whether or not it exists.
//
// It reads each kind once, whatever the Project holds.

// maxAttention bounds the Alerts and Incidents listed; the counts are of
// all of them.
const maxAttention = 20

type overviewHandler struct {
	projects  store.Store[resource.ProjectSpec, resource.ProjectStatus]
	envs      store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	apps      store.Store[resource.ApplicationSpec, resource.ApplicationStatus]
	comps     store.Store[resource.ComponentSpec, resource.ComponentStatus]
	deploys   store.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	alerts    store.Store[resource.AlertSpec, resource.AlertStatus]
	incidents store.Store[resource.IncidentSpec, resource.IncidentStatus]
	// numbers are the Components' release numbers, by Component and release.
	numbers func(ctx context.Context, componentIDs []string) (map[string]map[string]int, error)
}

func registerProjectOverview(mux Mux, db *sql.DB) {
	(&overviewHandler{
		projects:  sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject),
		envs:      sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment),
		apps:      sqlite.NewStore[resource.ApplicationSpec, resource.ApplicationStatus](db, resource.KindApplication),
		comps:     sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent),
		deploys:   sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment),
		alerts:    sqlite.NewStore[resource.AlertSpec, resource.AlertStatus](db, resource.KindAlert),
		incidents: sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident),
		numbers:   sqlite.NewReleaseNumbers(db).Of,
	}).Register(mux)
}

func (h *overviewHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/projects/{id}/overview", h.get)
}

type overviewNamed struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type overviewEnvironment struct {
	overviewNamed
	// Production is true when it's marked as production.
	Production bool `json:"production,omitempty"`
}

type overviewComponent struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Application string `json:"application"`
}

type overviewRelease struct {
	Release string `json:"release"`
	Version int    `json:"version,omitempty"`
}

// overviewDeployment is one cell of the board.
type overviewDeployment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Component   string `json:"component"`
	Environment string `json:"environment"`
	// Release is the one running; Version is its number in the Component's
	// history. Neither is there before the first has run.
	Release string `json:"release,omitempty"`
	Version int    `json:"version,omitempty"`
	// ReleasedAt is when that release started running here; absent for one
	// that already ran before Serendip recorded it.
	ReleasedAt *time.Time `json:"releasedAt,omitempty"`
	// RollingOut is the release asked for that hasn't run here yet, whether
	// or not the platform was given it (Ready says why not); its version is
	// there when it ran in another Environment.
	RollingOut *overviewRelease `json:"rollingOut,omitempty"`
	// History is what ran here before, newest first: what it may roll back to.
	History []overviewRelease `json:"history,omitempty"`
	// Ready is the Deployment's own condition, as stored; null before the
	// first reconcile.
	Ready *resource.Condition `json:"ready"`
	// Answering is there, and False, only when it runs with nothing
	// listening on an open port.
	Answering *resource.Condition                `json:"answering,omitempty"`
	Endpoints []resource.ComponentEndpointStatus `json:"endpoints,omitempty"`
}

type overviewAlert struct {
	ID          string            `json:"id"`
	Severity    resource.Severity `json:"severity"`
	Summary     string            `json:"summary"`
	Component   string            `json:"component,omitempty"`
	Environment string            `json:"environment,omitempty"`
	// Incident is the open one it belongs to, when the caller may read it.
	Incident  string    `json:"incident,omitempty"`
	StartedAt time.Time `json:"startedAt"`
}

type overviewIncident struct {
	ID       string                    `json:"id"`
	Number   int64                     `json:"number"`
	Title    string                    `json:"title"`
	Severity resource.IncidentSeverity `json:"severity"`
	Status   resource.IncidentState    `json:"status"`
	OpenedAt time.Time                 `json:"openedAt"`
}

type overviewAttention struct {
	FiringAlerts  int                `json:"firingAlerts"`
	OpenIncidents int                `json:"openIncidents"`
	Alerts        []overviewAlert    `json:"alerts"`
	Incidents     []overviewIncident `json:"incidents"`
}

type projectOverview struct {
	ID string `json:"id"`
	// Name is empty for a caller who may read only something inside.
	Name string `json:"name,omitempty"`
	// Environments are in the order releases move (for who may read the
	// Project), then by name.
	Environments []overviewEnvironment `json:"environments"`
	Applications []overviewNamed       `json:"applications"`
	Components   []overviewComponent   `json:"components"`
	Deployments  []overviewDeployment  `json:"deployments"`
	Attention    overviewAttention     `json:"attention"`
}

func (h *overviewHandler) get(w http.ResponseWriter, r *http.Request) {
	out, err := h.overview(r.Context(), r.PathValue("id"))
	if errors.Is(err, errNothingReadable) {
		WriteProblem(w, http.StatusForbidden, "forbidden", fmt.Sprintf("missing %s at %s", action(resource.KindProject, "read").Name,
			resource.Scope{Kind: resource.KindProject, ID: r.PathValue("id")}), audit.RequestIDFrom(r.Context()))
		return
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

var errNothingReadable = errors.New("api: nothing of the Project is readable")

func (h *overviewHandler) overview(ctx context.Context, id string) (projectOverview, error) {
	at := resource.Scope{Kind: resource.KindProject, ID: id}
	named, err := allowedAt(ctx, action(resource.KindProject, "read"), at)
	if err != nil {
		return projectOverview{}, err
	}
	p, err := h.projects.Get(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) && !named {
			err = errNothingReadable
		}
		return projectOverview{}, err
	}
	inProject := store.ListOptions{OwnerID: id}
	envs, err := visibleIn(ctx, h.envs, inProject, resource.KindEnvironment, at, nil)
	if err != nil {
		return projectOverview{}, err
	}
	// Every Application is in here until its Components are found: a role on
	// one Component alone reads that one, whose owner it names itself.
	inApps := map[string]bool{}
	apps, err := visibleIn(ctx, h.apps, inProject, resource.KindApplication, at, func(a resource.Application) bool {
		inApps[a.Metadata.ID] = true
		return true
	})
	if err != nil {
		return projectOverview{}, err
	}
	comps, err := visibleIn(ctx, h.comps, store.ListOptions{}, resource.KindComponent, at, func(c resource.Component) bool {
		return inApps[owner(c.Metadata, resource.KindApplication)]
	})
	if err != nil {
		return projectOverview{}, err
	}
	if !named && len(envs) == 0 && len(apps) == 0 && len(comps) == 0 {
		return projectOverview{}, errNothingReadable
	}
	out := projectOverview{ID: id, Environments: []overviewEnvironment{}, Applications: []overviewNamed{}, Components: []overviewComponent{}, Deployments: []overviewDeployment{}}
	if named {
		out.Name = p.Metadata.Name
	}

	// The promotion order is the Project's own, so only its readers see it.
	var order []string
	if named {
		order = p.Spec.Pipeline.Environments()
	}
	place := func(id string) int {
		if i := slices.Index(order, id); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortFunc(envs, func(a, b resource.Environment) int {
		return cmp.Or(place(a.Metadata.ID)-place(b.Metadata.ID), strings.Compare(a.Metadata.Name, b.Metadata.Name))
	})
	envSeen, appSeen, compSeen, deploySeen := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, e := range envs {
		envSeen[e.Metadata.ID] = true
		out.Environments = append(out.Environments, overviewEnvironment{overviewNamed{e.Metadata.ID, e.Metadata.Name}, e.Spec.Production})
	}
	slices.SortFunc(apps, func(a, b resource.Application) int { return strings.Compare(a.Metadata.Name, b.Metadata.Name) })
	for _, a := range apps {
		appSeen[a.Metadata.ID] = true
		out.Applications = append(out.Applications, overviewNamed{a.Metadata.ID, a.Metadata.Name})
	}

	slices.SortFunc(comps, func(a, b resource.Component) int { return strings.Compare(a.Metadata.Name, b.Metadata.Name) })
	for _, c := range comps {
		compSeen[c.Metadata.ID] = true
		out.Components = append(out.Components, overviewComponent{c.Metadata.ID, c.Metadata.Name, owner(c.Metadata, resource.KindApplication)})
	}

	deploys, err := visibleIn(ctx, h.deploys, store.ListOptions{}, resource.KindDeployment, at, func(d resource.Deployment) bool {
		return envSeen[owner(d.Metadata, resource.KindEnvironment)]
	})
	if err != nil {
		return projectOverview{}, err
	}
	var running []string
	for _, d := range deploys {
		running = append(running, d.Spec.Component)
	}
	numbers, err := h.numbers(ctx, running)
	if err != nil {
		return projectOverview{}, err
	}
	for _, d := range deploys {
		of := numbers[d.Spec.Component]
		cell := overviewDeployment{ID: d.Metadata.ID, Name: d.Metadata.Name, Component: d.Spec.Component,
			Environment: owner(d.Metadata, resource.KindEnvironment), Release: d.Status.Release,
			Version: of[d.Status.Release], ReleasedAt: d.Status.ReleasedAt, Endpoints: d.Status.Endpoints}
		if r := askedFor(d); r != "" {
			cell.RollingOut = &overviewRelease{r, of[r]}
		}
		for _, r := range d.Status.History {
			cell.History = append(cell.History, overviewRelease{r, of[r]})
		}
		for i, c := range d.Status.Conditions {
			switch c.Type {
			case "Ready":
				cell.Ready = &d.Status.Conditions[i]
			case "Answering":
				cell.Answering = &d.Status.Conditions[i]
			}
		}
		deploySeen[d.Metadata.ID] = true
		out.Deployments = append(out.Deployments, cell)
	}
	out.Attention, err = h.attention(ctx, id, envSeen, appSeen, compSeen, deploySeen)
	return out, err
}

// askedFor is the release d was asked to run that it doesn't yet. One just
// asked for counts before the first reconcile says so; after a rollback to
// what runs already, the one that was on its way no longer does.
func askedFor(d resource.Deployment) string {
	r := cmpOr(d.Spec.Release, d.Status.RollingOut)
	if r == d.Status.Release {
		return ""
	}
	return r
}

// attention is the Project's firing Alerts and open Incidents, the worst
// first and then the newest. Failing Deployments are in the cells.
func (h *overviewHandler) attention(ctx context.Context, project string, envs, apps, comps, deploys map[string]bool) (overviewAttention, error) {
	at := overviewAttention{Alerts: []overviewAlert{}, Incidents: []overviewIncident{}}
	alerts, err := h.alerts.List(ctx, store.ListOptions{})
	if err != nil {
		return at, err
	}
	// Few fire at once, so each is decided on its own.
	alerts, err = filterReadable(ctx, slices.DeleteFunc(alerts, func(a resource.Alert) bool {
		return a.Status.State != resource.AlertFiring || !comps[a.Spec.ComponentID]
	}))
	if err != nil {
		return at, err
	}
	slices.SortFunc(alerts, func(a, b resource.Alert) int {
		return cmp.Or(resource.IncidentSeverityOf(b.Spec.Severity).Rank()-resource.IncidentSeverityOf(a.Spec.Severity).Rank(),
			b.Status.StartedAt.Compare(a.Status.StartedAt))
	})
	at.FiringAlerts = len(alerts)
	for _, a := range alerts[:min(len(alerts), maxAttention)] {
		// Someone with a role on the Component reads its Alerts, though not
		// the Environment: the Alert is shown, without naming where.
		env := a.Spec.EnvironmentID
		if !envs[env] {
			env = ""
		}
		at.Alerts = append(at.Alerts, overviewAlert{a.Metadata.ID, a.Spec.Severity, a.Spec.Summary, a.Spec.ComponentID, env, "", a.Status.StartedAt})
	}

	incidents, err := h.incidents.List(ctx, store.ListOptions{})
	if err != nil {
		return at, err
	}
	about := func(i resource.Incident) bool {
		return owner(i.Metadata, resource.KindProject) == project || slices.ContainsFunc(i.Status.Affected, func(s resource.Scope) bool {
			return s.Kind == resource.KindProject && s.ID == project || envs[s.ID] || apps[s.ID] || comps[s.ID] || deploys[s.ID]
		})
	}
	incidents, err = filterReadable(ctx, slices.DeleteFunc(incidents, func(i resource.Incident) bool {
		return i.Spec.Status == resource.IncidentResolved || i.Spec.Status == resource.IncidentClosed || !about(i)
	}))
	if err != nil {
		return at, err
	}
	slices.SortFunc(incidents, func(a, b resource.Incident) int {
		return cmp.Or(b.Spec.Severity.Rank()-a.Spec.Severity.Rank(), b.Status.OpenedAt.Compare(a.Status.OpenedAt))
	})
	at.OpenIncidents = len(incidents)
	inOne := map[string]string{} // Alert to its open Incident
	for _, a := range alerts {
		if slices.ContainsFunc(incidents, func(i resource.Incident) bool { return i.Metadata.ID == a.Status.IncidentID }) {
			inOne[a.Metadata.ID] = a.Status.IncidentID
		}
	}
	for i := range at.Alerts {
		at.Alerts[i].Incident = inOne[at.Alerts[i].ID]
	}
	for _, i := range incidents[:min(len(incidents), maxAttention)] {
		at.Incidents = append(at.Incidents, overviewIncident{i.Metadata.ID, i.Status.Number, i.Spec.Title, i.Spec.Severity, i.Spec.Status, i.Status.OpenedAt})
	}
	return at, nil
}

// visibleIn lists the kind once and keeps what's in (nil: all) and the
// caller may read. Roles only add and reach down, so read of the kind at
// the Project settles it for everything beneath; otherwise each item is
// decided.
func visibleIn[S, St any](ctx context.Context, st store.Store[S, St], opts store.ListOptions, kind resource.Kind, project resource.Scope,
	in func(resource.Resource[S, St]) bool) ([]resource.Resource[S, St], error) {
	items, err := st.List(ctx, opts)
	if err != nil {
		return nil, err
	}
	if in != nil {
		items = slices.DeleteFunc(items, func(r resource.Resource[S, St]) bool { return !in(r) })
	}
	all, err := allowedAt(ctx, action(kind, "read"), project)
	if err != nil || all {
		return items, err
	}
	return filterReadable(ctx, items)
}

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/template"
)

// templateUse serves using a template: preview and create
// (specs/027-templates-and-scaffolder plan decision 4). Every resource it
// makes passes the admission its own route uses (decision 7), read
// through a pendingView so the batch's resources can name each other, and
// the batch is written in one transaction (decision 8).
type templateUse struct {
	comps   *ComponentHandler
	deploys *DeploymentHandler
	view    workloadView
	atomic  store.Atomic
	apps    store.TxCreator[resource.ApplicationSpec, resource.ApplicationStatus]
	compsTx store.TxCreator[resource.ComponentSpec, resource.ComponentStatus]
	deplTx  store.TxCreator[resource.DeploymentSpec, resource.DeploymentStatus]
	// deliveries opens each Deployment's delivery record in the batch's
	// transaction (spec 030 plan decision 13).
	deliveries store.DeliveryStore
	// packages answers whether a package a body requires is ready: nil,
	// or the refusal saying why not.
	packages map[string]func() error
	// recordDenied audits a create's refusals.
	recordDenied dbForAudit
	// mu is the Component and Deployment handlers' lock (workloadWrites).
	mu  *sync.Mutex
	now func() time.Time
}

// templateUseRequest is the body of preview and create.
type templateUseRequest struct {
	// Version is a version label; empty means the latest.
	Version    string         `json:"version,omitempty"`
	Parameters map[string]any `json:"parameters,omitempty"`
	// Project is where a new Application goes.
	Project string `json:"project,omitempty"`
	// Application names an existing Application, and ApplicationName a
	// new one: exactly one of them.
	Application     string `json:"application,omitempty"`
	ApplicationName string `json:"applicationName,omitempty"`
	// Prefix goes before each Component's template-local name.
	Prefix string `json:"prefix,omitempty"`
	// Environment, when set, deploys each new Component there with the
	// latest release.
	Environment string `json:"environment,omitempty"`
}

// templateResult is what preview would make and create made.
type templateResult struct {
	// Application is set when the request makes a new one.
	Application *resource.Application `json:"application,omitempty"`
	Components  []resource.Component  `json:"components"`
	Deployments []resource.Deployment `json:"deployments"`
}

// templateBatch is a checked request, ready to write: each resource with
// the context its own checks left, so its audit row names its decisions.
type templateBatch struct {
	app       *resource.Application
	appCtx    context.Context
	comps     []resource.Component
	compCtx   []context.Context
	deploys   []resource.Deployment
	deployCtx []context.Context
	// appID and projectID are where the batch's Components go, for their
	// Deployments' delivery records.
	appID, projectID string
}

// newNames names, for a preview, each ID the request would assign.
func (b templateBatch) newNames() map[string]string {
	out := map[string]string{}
	if b.app != nil {
		out[b.app.Metadata.ID] = "new:Application/" + b.app.Metadata.Name
	}
	for _, c := range b.comps {
		out[c.Metadata.ID] = "new:Component/" + c.Metadata.Name
	}
	for _, d := range b.deploys {
		out[d.Metadata.ID] = "new:Deployment/" + d.Metadata.Name
	}
	return out
}

func (b templateBatch) result() templateResult {
	return templateResult{Application: b.app, Components: nonNil(b.comps), Deployments: nonNil(b.deploys)}
}

// componentNameRE is a Component's name made from a template, a DNS
// label as the template-local names are, and prefixRE its prefix.
var (
	componentNameRE = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	prefixRE        = regexp.MustCompile(`^[a-z0-9][-a-z0-9]*$`)
)

// Preview answers what create would make, with the IDs create would
// assign shown as "new:<Kind>/<name>", or every problem with the request.
func (h *TemplateHandler) Preview(w http.ResponseWriter, r *http.Request) { h.useTemplate(w, r, false) }

// CreateFrom creates what the template's version describes, all or
// nothing, and answers 201 with it.
func (h *TemplateHandler) CreateFrom(w http.ResponseWriter, r *http.Request) {
	h.useTemplate(w, r, true)
}

func (h *TemplateHandler) useTemplate(w http.ResponseWriter, r *http.Request, create bool) {
	ctx := r.Context()
	reqID := audit.RequestIDFrom(ctx)
	u := h.use
	if u == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "service unavailable", "creating from templates isn't configured on this server", reqID)
		return
	}
	var raw json.RawMessage
	// Every field is optional, so a client that gives none (the CLI and
	// MCP send no body then) gets the request's field problems, not 400.
	if !decodeOptionalBody(w, r, &raw) {
		return
	}
	var req templateUseRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil && (len(raw) > 0 || !errors.Is(err, io.EOF)) {
		WriteProblem(w, http.StatusBadRequest, "invalid body", "the body must be a JSON object of version, parameters, project, application or applicationName, prefix and environment: "+err.Error(), reqID)
		return
	}
	tid := r.PathValue("id")
	t, versions, _, err := h.lookup(ctx, tid)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	v, ok := pickVersion(versions, req.Version)
	if !ok {
		detail := fmt.Sprintf("template %s has no version %q", tid, req.Version)
		if req.Version == "" {
			detail = fmt.Sprintf("template %s has no versions yet; publish one first", tid)
		}
		writeStoreErr(w, r, fmt.Errorf("%w: %s", store.ErrNotFound, detail))
		return
	}

	// Every problem with the request and its parameters at once
	// (criterion 4).
	errs := req.check()
	rendered, rerrs := template.Render(v.Spec, req.Parameters)
	errs = append(errs, rerrs...)
	for _, c := range rendered.Components {
		if name := req.Prefix + c.Name; len(name) > 63 || !componentNameRE.MatchString(name) {
			errs = append(errs, resource.FieldError{Field: "prefix", Detail: fmt.Sprintf("with it, Component %s would be named %q, which isn't a DNS label of at most 63 characters", c.Name, name)})
		}
	}
	if errs != nil {
		writeFieldErrors(w, errs, reqID)
		return
	}
	b, err := u.run(ctx, t, v, req, rendered, create)
	if err != nil {
		var rf *deployRefusal
		if errors.As(err, &rf) {
			if create && rf.status == http.StatusForbidden && u.recordDenied != nil {
				// A refused create is audited, as the authorizer's own
				// refusals are (criterion 7). A failed audit write is
				// logged and the refusal still answered, as auditRefusal
				// does.
				if aerr := u.recordDenied(ctx, resource.KindTemplate, tid, "deny: "+rf.detail); aerr != nil {
					log.Printf("api: audit a refused template create (request %s): %v", reqID, aerr)
				}
			}
			WriteProblem(w, rf.status, rf.title, rf.detail, reqID)
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	if create {
		writeJSON(w, http.StatusCreated, b.result())
		return
	}
	out, err := renamed(b.result(), b.newNames())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// run admits the batch and, for a create, writes it. A create holds the
// Component and Deployment handlers' lock across both, so nothing it was
// checked against changes before it's written. A preview doesn't take it:
// it writes nothing, and anyone signed in may ask for one of a built-in.
func (u *templateUse) run(ctx context.Context, t resource.Template, v resource.TemplateVersion, req templateUseRequest, rendered template.Rendered, create bool) (templateBatch, error) {
	if !create {
		return u.admit(ctx, t, v, req, rendered)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return templateBatch{}, err
	}
	b, err := u.admit(ctx, t, v, req, rendered)
	if err != nil {
		return b, err
	}
	return b, u.write(ctx, &b)
}

// checkPackages refuses with 409 when a package the body requires isn't
// ready (criterion 1). It runs once the caller has passed the batch's
// first write check: readiness is platform state that
// GET /v1/packages shows only with providerinstances/read at "/", and a
// caller who may write there learns it from a hand-made source
// Component's 422 anyway.
func (u *templateUse) checkPackages(requires []string) error {
	for _, p := range requires {
		ready, known := u.packages[p]
		if !known {
			return deployRefuse(http.StatusConflict, "package needed", "this template needs the %s package, which this server doesn't know", p)
		}
		err := ready()
		var rf *deployRefusal
		if errors.As(err, &rf) {
			return deployRefuse(http.StatusConflict, "package needed", "this template needs the %s package: %s", p, rf.detail)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// check returns the request's own problems, before its parameters.
func (req templateUseRequest) check() resource.FieldErrors {
	var errs resource.FieldErrors
	add := func(field, detail string) { errs = append(errs, resource.FieldError{Field: field, Detail: detail}) }
	switch {
	case req.Application != "" && req.ApplicationName != "":
		add("application", "give either application (an existing one) or applicationName (a new one), not both")
	case req.Application == "" && req.ApplicationName == "":
		add("application", "required: application (an existing one's ID) or applicationName (a new one's name)")
	case req.ApplicationName != "" && req.Project == "":
		add("project", "required: the Project a new Application goes in")
	}
	if req.Prefix != "" && !prefixRE.MatchString(req.Prefix) {
		add("prefix", "lower-case letters, digits and '-', starting with a letter or digit")
	}
	return errs
}

// pickVersion is the version labelled label, or the latest for "".
func pickVersion(vs []resource.TemplateVersion, label string) (resource.TemplateVersion, bool) {
	if label == "" {
		return LatestVersion(vs)
	}
	for _, v := range vs {
		if v.Metadata.Name == label {
			return v, true
		}
	}
	return resource.TemplateVersion{}, false
}

// admit builds the batch and runs every resource's admission, in
// creation order: the Application, the Components (each after those it
// depends on), then the Deployments. A permission is decided before the
// existence of what it's about is checked.
func (u *templateUse) admit(ctx context.Context, t resource.Template, v resource.TemplateVersion, req templateUseRequest, rendered template.Rendered) (templateBatch, error) {
	var b templateBatch
	view := newPendingView(u.view)
	origin := resource.TemplateOrigin{
		Template: t.Metadata.ID, TemplateName: t.Metadata.Name,
		Version: v.Metadata.Name, VersionID: v.Metadata.ID,
		By: audit.ActorFrom(ctx), At: u.now().UTC(),
	}
	appID := req.Application
	if req.ApplicationName != "" {
		at := resource.Scope{Kind: resource.KindProject, ID: req.Project}
		write := action(resource.KindApplication, "write")
		actx, ok, err := allowedNoted(ctx, write, at)
		if err != nil {
			return b, err
		}
		if !ok {
			return b, deployRefuse(http.StatusForbidden, "forbidden", "missing %s at Project/%s: the template makes a new Application there", write.Name, req.Project)
		}
		found, err := view.exists(ctx, resource.KindProject, req.Project)
		if err != nil {
			return b, err
		}
		if !found {
			return b, deployRefuse(http.StatusBadRequest, "validation failed", "project: Project %s not found", req.Project)
		}
		o := origin
		o.Parameters = rendered.Parameters
		app := resource.Application{
			Metadata: resource.Metadata{ID: id.New(), Kind: resource.KindApplication, Name: req.ApplicationName,
				OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: req.Project}}},
			Spec: resource.ApplicationSpec{CreatedFrom: &o},
		}
		if err := resource.Validate(app.Metadata); err != nil {
			return b, err
		}
		appID = app.Metadata.ID
		b.app, b.appCtx = &app, actx
		b.appID, b.projectID = appID, req.Project
		view.addApplication(app)
	} else {
		at := resource.Scope{Kind: resource.KindApplication, ID: appID}
		write := action(resource.KindComponent, "write")
		_, ok, err := allowedNoted(ctx, write, at)
		if err != nil {
			return b, err
		}
		if !ok {
			return b, deployRefuse(http.StatusForbidden, "forbidden", "missing %s at Application/%s", write.Name, appID)
		}
		app, err := view.application(ctx, appID)
		if errors.Is(err, store.ErrNotFound) {
			return b, deployRefuse(http.StatusBadRequest, "validation failed", "application: Application %s not found", appID)
		}
		if err != nil {
			return b, err
		}
		if req.Project != "" && owner(app.Metadata, resource.KindProject) != req.Project {
			return b, deployRefuse(http.StatusBadRequest, "validation failed", "project: Application %s belongs to another Project", appID)
		}
		b.appID, b.projectID = appID, owner(app.Metadata, resource.KindProject)
	}

	if err := u.checkPackages(rendered.Requires); err != nil {
		return b, err
	}

	ids := make(map[string]string, len(rendered.Components))
	for _, rc := range rendered.Components {
		ids[rc.Name] = id.New()
	}
	compWrite := action(resource.KindComponent, "write")
	for _, rc := range rendered.Components {
		spec := rc.Spec
		spec.Dependencies = slices.Clone(spec.Dependencies)
		for i, d := range spec.Dependencies {
			// Render guarantees each names a Component of the batch.
			dep, ok := ids[d.Component]
			if !ok {
				return b, fmt.Errorf("template %s: Component %s depends on %q, which it doesn't render", t.Metadata.ID, rc.Name, d.Component)
			}
			spec.Dependencies[i].Component = dep
		}
		o := origin
		if b.app == nil {
			// Added to an existing Application: each Component keeps the
			// parameters, since no new Application row does.
			o.Parameters = rendered.Parameters
		}
		spec.CreatedFrom = &o
		c := resource.Component{
			Metadata: resource.Metadata{ID: ids[rc.Name], Kind: resource.KindComponent, Name: req.Prefix + rc.Name,
				OwnerRefs: []resource.OwnerRef{{Kind: resource.KindApplication, ID: appID}}},
			Spec: spec,
		}
		// As POST /v1/components decides it: write at the owner.
		cctx, ok, err := allowedNoted(ctx, compWrite, view.scope(resource.Scope{Kind: resource.KindApplication, ID: appID}))
		if err != nil {
			return b, err
		}
		if !ok {
			return b, deployRefuse(http.StatusForbidden, "forbidden", "missing %s at Application/%s: needed for Component %s", compWrite.Name, appID, c.Metadata.Name)
		}
		if cctx, err = u.comps.admit(cctx, view, c, nil); err != nil {
			return b, err
		}
		c.Metadata.Relationships = resource.ComponentRelationships(nil, c.Spec)
		b.comps, b.compCtx = append(b.comps, c), append(b.compCtx, cctx)
		view.addComponent(c)
	}

	if req.Environment == "" {
		return b, nil
	}
	deployWrite := action(resource.KindDeployment, "write")
	for _, c := range b.comps {
		at := resource.Scope{Kind: resource.KindEnvironment, ID: req.Environment}
		dctx, ok, err := allowedNoted(ctx, deployWrite, at)
		if err != nil {
			return b, err
		}
		if !ok {
			return b, deployRefuse(http.StatusForbidden, "forbidden", "missing %s at Environment/%s: the template deploys its Components there", deployWrite.Name, req.Environment)
		}
		d := resource.Deployment{
			Metadata: resource.Metadata{ID: id.New(), Kind: resource.KindDeployment, Name: c.Metadata.Name,
				OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: req.Environment}}},
			Spec: resource.DeploymentSpec{Component: c.Metadata.ID},
		}
		if dctx, err = u.deploys.admit(dctx, view, d, req.Environment, nil); err != nil {
			return b, err
		}
		d.Metadata.Relationships = resource.DeploymentRelationships(d.Spec)
		b.deploys, b.deployCtx = append(b.deploys, d), append(b.deployCtx, dctx)
		view.addDeployment(d)
	}
	return b, nil
}

// write stores the batch in one transaction and replaces it with what
// was stored. Any failure leaves nothing (criterion 3).
func (u *templateUse) write(ctx context.Context, b *templateBatch) error {
	var app *resource.Application
	comps := make([]resource.Component, 0, len(b.comps))
	deploys := make([]resource.Deployment, 0, len(b.deploys))
	err := u.atomic.Atomically(ctx, func(tx store.Tx) error {
		if b.app != nil {
			created, err := u.apps.CreateIn(b.appCtx, tx, *b.app)
			if err != nil {
				return err
			}
			app = &created
		}
		for i, c := range b.comps {
			created, err := u.compsTx.CreateIn(b.compCtx[i], tx, c)
			if err != nil {
				return err
			}
			comps = append(comps, created)
		}
		for i, d := range b.deploys {
			created, err := u.deplTx.CreateIn(b.deployCtx[i], tx, d)
			if err != nil {
				return err
			}
			if _, err := u.deliveries.OpenIn(b.deployCtx[i], tx, deliveryOpening(created, delivery.ViaTemplate, b.appID, b.projectID)); err != nil {
				return err
			}
			deploys = append(deploys, created)
		}
		return nil
	})
	if err != nil {
		return err
	}
	b.app, b.comps, b.deploys = app, comps, deploys
	return nil
}

// renamed is v as JSON, with every string equal to a key of names
// replaced by its value: the IDs a preview would assign, shown by what
// they'd name. It works on the decoded tree, so only whole values change.
func renamed(v any, names map[string]string) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encode the preview: %w", err)
	}
	var tree any
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("decode the preview: %w", err)
	}
	var walk func(any) any
	walk = func(x any) any {
		switch t := x.(type) {
		case map[string]any:
			for k, e := range t {
				t[k] = walk(e)
			}
		case []any:
			for i, e := range t {
				t[i] = walk(e)
			}
		case string:
			if n, ok := names[t]; ok {
				return n
			}
		}
		return x
	}
	return walk(tree), nil
}

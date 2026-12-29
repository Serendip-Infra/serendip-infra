package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

const (
	reviewPath = "/v1/platform/restore"
	resumePath = "/v1/platform/restore/resume"
)

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// Spec 038 T013: while paused, every write route is 409 Paused, for an
// Owner at "/" who may do all of them, and after the resume they're let
// through again.
func TestSpec038_PausedRefusesEveryWrite(t *testing.T) {
	pause := reconcile.NewPause(true)
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-owner", policy.SecretsOfficerRoleID, "/")
	}, api.WithPause(pause))
	// Bodies the authorizer reads before the gate: a route whose target
	// comes from the body is refused as malformed without one.
	bodies := map[string]any{
		"POST /v1/approvals": map[string]any{"action": map[string]any{"verb": "delete",
			"target": map[string]any{"kind": "Component", "id": w.id["web"]}}, "reason": "test"},
	}
	reads := api.PausedReads()
	refused := 0
	for _, p := range api.WritePatterns() {
		method, path, _ := strings.Cut(p, " ")
		path = pathParam.ReplaceAllString(path, w.id["web"])
		body, ok := bodies[p]
		if !ok {
			body = map[string]any{}
		}
		got := w.do("tok-owner", method, path, body)
		paused := got.Code == http.StatusConflict && strings.Contains(got.Body.String(), api.ProblemPaused)
		switch {
		case strings.HasPrefix(path, "/v1/agent/"):
			// Served on the agent channel's listener only, which waits for
			// the resume.
			if got.Code != http.StatusNotFound {
				t.Errorf("%s: %d, want 404 on the API's listener", p, got.Code)
			}
		case strings.HasPrefix(path, "/v1/setup/") && p != "POST /v1/setup/finish" && !reads[p]:
			// Only the setup code's holder may call these (spec 033), so a
			// person is refused before the pause is reached. Finish is a
			// person's, and paused like any write.
			if got.Code != http.StatusForbidden {
				t.Errorf("%s: %d, want 403 for a person", p, got.Code)
			}
		case reads[p]:
			if paused {
				t.Errorf("%s reads, and was refused as paused", p)
			}
		case !paused:
			t.Errorf("%s while paused: %d %s, want 409 Paused", p, got.Code, strings.TrimSpace(got.Body.String()))
		default:
			refused++
		}
	}
	if refused < 100 {
		t.Fatalf("only %d write routes refused; the route table lost them?", refused)
	}
	// Each refusal is audited, as the authorizer's are.
	var rows int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE policy_decision LIKE 'deny: paused%' AND actor = 'person:owner'`).Scan(&rows); err != nil || rows != refused {
		t.Errorf("audited refusals = %d (%v), want %d", rows, err, refused)
	}
	// Reads are answered.
	w.expect("tok-owner", http.MethodGet, "/v1/projects", nil, http.StatusOK)
	org := map[string]any{"metadata": map[string]any{"name": "after"}}
	w.expect("tok-owner", http.MethodPost, "/v1/organizations", org, http.StatusConflict)
	pause.Resume()
	w.expect("tok-owner", http.MethodPost, "/v1/organizations", org, http.StatusCreated)
}

// A caller who may not write is told that first, not that it's paused.
func TestSpec038_PausedAfterAuthorization(t *testing.T) {
	w := newAuthzWorld(t, func(w *authzWorld) { w.grant("tok-reader", policy.ReaderRoleID, "/") }, api.WithPause(reconcile.NewPause(true)))
	w.expect("tok-reader", http.MethodPost, "/v1/organizations", map[string]any{"metadata": map[string]any{"name": "x"}}, http.StatusForbidden)
}

// restoredWorld is a store as a restore leaves it, paused, holding: an
// approved delete that hasn't run, a pending approval, a machine of the
// old cluster, a backup the restore ended, a volume with a good backup and
// one with none, and an app built from source.
type restoredWorld struct {
	*authzWorld
	pause *reconcile.Pause
	ids   map[string]string
	at    time.Time
}

const (
	restoredCommit = "0123456789abcdef0123456789abcdef01234567"
	restoredImage  = "localhost:5000/serendip/cmp-w:0123456789ab"
)

func newRestoredWorld(t *testing.T) *restoredWorld {
	t.Helper()
	pause := reconcile.NewPause(true)
	w := &restoredWorld{pause: pause, ids: map[string]string{}, at: time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)}
	var gone string
	people["tok-rootcontrib"] = identity.Principal{Subject: "sub-rootcontrib", Name: "rootcontrib"}
	people["tok-owner-ai"] = identity.Principal{Subject: "sub-owner", Name: "owner", Via: "serendip-mcp"}
	t.Cleanup(func() { delete(people, "tok-rootcontrib"); delete(people, "tok-owner-ai") })
	w.authzWorld = newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-rootcontrib", policy.ContributorRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "/")
		// An API key the backup had and this machine doesn't configure.
		a, err := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](w.db, resource.KindRoleAssignment).Create(context.Background(),
			resource.RoleAssignment{Metadata: resource.Metadata{Name: "gone"}, Spec: resource.RoleAssignmentSpec{
				Principal: resource.PrincipalRef{Type: resource.PrincipalAPIKey, ID: "gone"}, RoleDefinitionID: policy.ReaderRoleID, Scope: resource.RootScope}})
		if err != nil {
			t.Fatal(err)
		}
		gone = a.Metadata.ID
	}, api.WithPause(pause))
	w.ids["gone"] = gone
	ctx := context.Background()
	must := func(name, id string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		w.ids[name] = id
	}
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](w.db, resource.KindApproval)
	for _, ph := range []resource.ApprovalPhase{resource.ApprovalApproved, resource.ApprovalPending, resource.ApprovalExecuted} {
		a, err := approvals.Create(ctx, resource.Approval{Metadata: resource.Metadata{Name: "a-" + string(ph)},
			Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindComponent, ID: w.id["web"]}}},
			Status: resource.ApprovalStatus{Phase: ph, RequestedAt: w.at.Add(-time.Duration(len(ph)) * time.Minute),
				RequestedBy: resource.ApprovalActor{Actor: "person:owner"}, Settled: ph == resource.ApprovalExecuted}})
		must("approval/"+string(ph), a.Metadata.ID, err)
	}
	lost := []resource.Condition{{Type: "Ready", Status: resource.ConditionFalse, Reason: resource.ReasonLostInRestore, Message: "lost"}}
	n, err := sqlite.NewNodeStores(w.db, nil).Nodes.Create(ctx, resource.Node{Metadata: resource.Metadata{Name: "old-node"},
		Status: resource.NodeStatus{Phase: resource.NodeRemoved, Status: resource.Status{Conditions: lost}}})
	must("node", n.Metadata.ID, err)
	volumes := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](w.db, resource.KindVolume)
	for _, name := range []string{"backed", "bare"} {
		v, err := volumes.Create(ctx, resource.Volume{Metadata: resource.Metadata{Name: name}, Spec: resource.VolumeSpec{Component: w.id["web"], Name: name}})
		must("vol/"+name, v.Metadata.ID, err)
	}
	points := sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](w.db, resource.KindRecoveryPoint)
	for i, name := range []string{"old", "new"} {
		done := w.at.Add(time.Duration(i-2) * time.Hour)
		p, err := points.Create(ctx, resource.RecoveryPoint{Metadata: resource.Metadata{Name: "rp-" + name}, Spec: resource.RecoveryPointSpec{Volume: w.ids["vol/backed"]},
			Status: resource.RecoveryPointStatus{Phase: resource.RecoveryPointSucceeded, Snapshot: "s-" + name, FinishedAt: &done}})
		must("rp/"+name, p.Metadata.ID, err)
	}
	p, err := points.Create(ctx, resource.RecoveryPoint{Metadata: resource.Metadata{Name: "rp-ended"}, Spec: resource.RecoveryPointSpec{Volume: w.ids["vol/backed"]},
		Status: resource.RecoveryPointStatus{Phase: resource.RecoveryPointFailed, Status: resource.Status{Conditions: lost}}})
	must("rp/ended", p.Metadata.ID, err)
	components := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent)
	c, err := components.Get(ctx, w.id["web"])
	if err == nil {
		c.Spec.Source = &resource.ComponentSource{Repository: "https://git.example.com/web.git", Branch: "main"}
		c.Status.Image = restoredImage
		_, err = components.Update(ctx, c)
	}
	must("component", c.Metadata.ID, err)
	// The build that made the image the Component runs.
	builds := sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](w.db, resource.KindBuild)
	b, err := builds.Create(ctx, resource.Build{Metadata: resource.Metadata{Name: "b1", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: w.id["web"]}}}})
	if err == nil {
		b.Status = resource.BuildStatus{Phase: resource.BuildSucceeded, Commit: restoredCommit, Image: restoredImage, FinishedAt: w.at}
		_, err = builds.Update(ctx, b)
	}
	must("build", b.Metadata.ID, err)
	d, err := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](w.db, resource.KindDeployment).Create(ctx,
		resource.Deployment{Metadata: resource.Metadata{Name: "web-prod"}, Spec: resource.DeploymentSpec{Component: w.id["web"]},
			Status: resource.DeploymentStatus{Release: "web-abc123"}})
	must("deployment", d.Metadata.ID, err)
	_, err = sqlite.SavePlatformRestore(ctx, w.db, resource.PlatformRestore{RecoveryPoint: "01prp", BackupAt: w.at, FromInstall: "old", RestoredAt: w.at.Add(time.Hour)})
	must("restore", "", err)
	return w
}

func (w *restoredWorld) review(token string) api.RestoreReview {
	w.t.Helper()
	got := w.do(token, http.MethodGet, reviewPath, nil)
	var v api.RestoreReview
	if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &v) != nil {
		w.t.Fatalf("review: %d %s", got.Code, got.Body)
	}
	return v
}

func TestSpec038_ReviewAndResume(t *testing.T) {
	w := newRestoredWorld(t)
	v := w.review("tok-reader") // a Reader at "/" may read it
	if !v.Paused || v.Version != 1 || v.Restore.RecoveryPoint != "01prp" || !strings.Contains(v.CannotKnow, "2026-12-20 03:00 UTC") || !strings.Contains(v.CannotKnow, "removed or blocked since") {
		t.Fatalf("review: %+v", v)
	}
	if len(v.Approvals) != 2 || v.Approvals[0].ID != w.ids["approval/Approved"] || !v.Approvals[0].Cancellable || v.Approvals[1].Cancellable {
		t.Errorf("approvals: %+v", v.Approvals)
	}
	if len(v.LostNodes) != 1 || v.LostNodes[0].ID != w.ids["node"] {
		t.Errorf("lost nodes: %+v", v.LostNodes)
	}
	if len(v.EndedByRestore) != 1 || v.EndedByRestore[0].ID != w.ids["rp/ended"] {
		t.Errorf("ended by the restore: %+v", v.EndedByRestore)
	}
	if len(v.Rebuild) != 1 || v.Rebuild[0].Deployment != w.ids["deployment"] || v.Rebuild[0].Release != "web-abc123" {
		t.Errorf("rebuild: %+v", v.Rebuild)
	}
	if len(v.Volumes) != 2 || v.Volumes[0].Name != "backed" || v.Volumes[0].LastBackup == nil || v.Volumes[0].LastBackup.ID != w.ids["rp/new"] ||
		v.Volumes[0].Default != resource.VolumeRestoreBackup || v.Volumes[1].LastBackup != nil || v.Volumes[1].Default != "" {
		t.Errorf("volumes: %+v", v.Volumes)
	}

	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](w.db, resource.KindRoleAssignment)
	// A paused start keeps an unconfigured key's assignment: removing it
	// waits for the resume.
	if _, err := assignments.Get(context.Background(), w.ids["gone"]); err != nil {
		t.Fatalf("an unconfigured key's assignment was removed while paused: %v", err)
	}
	backed, bare := w.ids["vol/backed"], w.ids["vol/bare"]
	ok := map[string]any{"version": 1, "volumes": map[string]any{bare: map[string]any{"choice": "empty"}}}
	// Only an Owner at "/", and only a person.
	w.expect("tok-rootcontrib", http.MethodPost, resumePath, ok, http.StatusForbidden)
	w.expect("tok-owner-ai", http.MethodPost, resumePath, ok, http.StatusForbidden)
	w.expect("tok-reader", http.MethodPost, resumePath, ok, http.StatusForbidden)
	cancel := "/v1/platform/restore/approvals/" + w.ids["approval/Approved"] + "/cancel"
	w.expect("tok-owner-ai", http.MethodPost, cancel, nil, http.StatusForbidden)
	// Each wrong choice.
	for name, body := range map[string]map[string]any{
		"no choice for a volume without a backup": {"version": 1},
		"restore with no backup":                  {"version": 1, "volumes": map[string]any{bare: map[string]any{"choice": "restore"}}},
		"unknown choice":                          {"version": 1, "volumes": map[string]any{bare: map[string]any{"choice": "wipe"}}},
		"unknown volume":                          {"version": 1, "volumes": map[string]any{bare: map[string]any{"choice": "later"}, "01nope": map[string]any{"choice": "later"}}},
		"another volume's backup":                 {"version": 1, "volumes": map[string]any{bare: map[string]any{"choice": "restore", "recoveryPoint": w.ids["rp/new"]}}},
		"a failed backup":                         {"version": 1, "volumes": map[string]any{bare: map[string]any{"choice": "empty"}, backed: map[string]any{"choice": "restore", "recoveryPoint": w.ids["rp/ended"]}}},
		"a backup with empty":                     {"version": 1, "volumes": map[string]any{bare: map[string]any{"choice": "empty", "recoveryPoint": w.ids["rp/new"]}}},
	} {
		if got := w.do("tok-owner", http.MethodPost, resumePath, body); got.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", name, got.Code, got.Body)
		}
	}
	if !w.pause.Paused() {
		t.Fatal("a refused resume resumed")
	}

	// A cancel moves the version on: a resume on the older review is refused.
	w.expect("tok-owner", http.MethodPost, "/v1/platform/restore/approvals/"+w.ids["approval/Pending"]+"/cancel", nil, http.StatusConflict)
	w.expect("tok-owner", http.MethodPost, cancel, nil, http.StatusOK)
	w.expect("tok-owner", http.MethodPost, cancel, nil, http.StatusConflict)
	a, err := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](w.db, resource.KindApproval).Get(context.Background(), w.ids["approval/Approved"])
	if err != nil || a.Status.Phase != resource.ApprovalFailed || !a.Status.Settled || a.Status.Conditions[len(a.Status.Conditions)-1].Reason != api.ReasonCancelledInReview {
		t.Fatalf("the cancelled approval: %+v %v", a.Status, err)
	}
	w.expect("tok-owner", http.MethodPost, resumePath, ok, http.StatusConflict)
	v = w.review("tok-owner")
	if v.Version != 2 || len(v.Approvals) != 1 {
		t.Fatalf("after the cancel: version %d, approvals %+v", v.Version, v.Approvals)
	}

	ok["version"] = v.Version
	ok["volumes"].(map[string]any)[backed] = map[string]any{"choice": "restore", "recoveryPoint": w.ids["rp/old"]}
	w.expect("tok-owner", http.MethodPost, resumePath, ok, http.StatusOK)
	if w.pause.Paused() {
		t.Fatal("still paused after the resume")
	}
	if _, err := assignments.Get(context.Background(), w.ids["gone"]); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the unconfigured key's assignment after the resume: %v, want it removed", err)
	}
	v = w.review("tok-owner")
	r := v.Restore
	want := []resource.RestoreVolumeChoice{{Volume: backed, Choice: resource.VolumeRestoreBackup, RecoveryPoint: w.ids["rp/old"]}, {Volume: bare, Choice: resource.VolumeStartEmpty}}
	if v.Paused || r.ResumedAt == nil || r.ResumedBy != "person:owner" || len(r.Volumes) != 2 || r.Volumes[0] != want[0] || r.Volumes[1] != want[1] {
		t.Fatalf("after the resume: %+v", v)
	}
	var rows int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'PlatformRecoveryPoint' AND resource_id = '01prp' AND actor = 'person:owner'
		AND json_extract(after, '$.platformRestore.resumedBy') = 'person:owner'`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("the resume's audit rows: %d %v", rows, err)
	}
	// The choices are in the Volumes, written by the person who resumed,
	// and the image the source Component ran is to be looked for.
	vols := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](w.db, resource.KindVolume)
	bv, err := vols.Get(context.Background(), backed)
	if c := bv.Status.Resume; err != nil || c == nil || c.Choice != resource.VolumeRestoreBackup || c.RecoveryPoint != w.ids["rp/old"] || c.By.Actor != "person:owner" {
		t.Errorf("the backed volume after the resume: %+v %v", bv.Status, err)
	}
	ev, err := vols.Get(context.Background(), bare)
	if c := ev.Status.Resume; err != nil || c == nil || c.Choice != resource.VolumeStartEmpty {
		t.Errorf("the empty volume after the resume: %+v %v", ev.Status, err)
	}
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Volume' AND actor = 'person:owner' AND resource_id IN (?, ?)`, backed, bare).Scan(&rows); err != nil || rows != 2 {
		t.Errorf("the volumes' audit rows: %d %v", rows, err)
	}
	wantImage := resource.RestoreImage{Component: w.id["web"], Image: restoredImage, Commit: restoredCommit, State: resource.ImageChecking, Since: r.ResumedAt.UTC()}
	if len(r.Images) != 1 || !reflect.DeepEqual(r.Images[0], wantImage) {
		t.Errorf("images after the resume: %+v, want %+v", r.Images, wantImage)
	}
	// Once only, and the review's writes end with it.
	ok["version"] = v.Version
	w.expect("tok-owner", http.MethodPost, resumePath, ok, http.StatusConflict)
	w.expect("tok-owner", http.MethodPost, cancel, nil, http.StatusConflict)
	w.expect("tok-owner", http.MethodPost, "/v1/organizations", map[string]any{"metadata": map[string]any{"name": "after"}}, http.StatusCreated)
}

// A volume left out of the resume restores its last good backup.
func TestSpec038_ResumeDefaults(t *testing.T) {
	w := newRestoredWorld(t)
	w.expect("tok-owner", http.MethodPost, resumePath, map[string]any{"version": 1, "volumes": map[string]any{w.ids["vol/bare"]: map[string]any{"choice": "later"}}}, http.StatusOK)
	r := w.review("tok-owner").Restore
	if len(r.Volumes) != 2 || r.Volumes[0].Choice != resource.VolumeRestoreBackup || r.Volumes[0].RecoveryPoint != w.ids["rp/new"] || r.Volumes[1].Choice != resource.VolumeDecideLater {
		t.Fatalf("choices: %+v", r.Volumes)
	}
}

// An install never restored has no review, and nothing to resume.
func TestSpec038_NeverRestored(t *testing.T) {
	w := newAuthzWorld(t, func(w *authzWorld) { w.grant("tok-owner", policy.OwnerRoleID, "/") }, api.WithPause(reconcile.NewPause(false)))
	w.expect("tok-owner", http.MethodGet, reviewPath, nil, http.StatusNotFound)
	w.expect("tok-owner", http.MethodPost, resumePath, map[string]any{"version": 1}, http.StatusNotFound)
}

// The review lists each Deployment pinned to a release the backup doesn't
// hold (spec 038 plan decision 13): it waits after the resume.
func TestSpec038_ReviewListsMissingReleases(t *testing.T) {
	w := newRestoredWorld(t)
	ctx := context.Background()
	// The world's Components were made now: the backup comes after them.
	rs, err := sqlite.PlatformRestore(ctx, w.db)
	if err != nil {
		t.Fatal(err)
	}
	rs.BackupAt = time.Now().Add(time.Minute)
	if *rs, err = sqlite.SavePlatformRestore(ctx, w.db, *rs); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.ExecContext(ctx, `INSERT INTO restored_releases (component, name, created, content) VALUES (?, 'web-kept', '2026-12-01T00:00:00Z', '{}')`, w.id["web"]); err != nil {
		t.Fatal(err)
	}
	deployments := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](w.db, resource.KindDeployment)
	for _, rel := range []string{"web-kept", "web-gone"} {
		d, err := deployments.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "pinned-" + rel},
			Spec: resource.DeploymentSpec{Component: w.id["web"], Release: rel}})
		if err != nil {
			t.Fatal(err)
		}
		w.ids["pinned/"+rel] = d.Metadata.ID
	}
	v := w.review("tok-reader")
	if len(v.MissingReleases) != 1 || v.MissingReleases[0].Deployment != w.ids["pinned/web-gone"] || v.MissingReleases[0].Release != "web-gone" ||
		v.MissingReleases[0].Component != w.id["web"] {
		t.Errorf("missing releases: %+v", v.MissingReleases)
	}
	// A Component made after the backup had no releases in it to miss.
	rs.BackupAt = time.Now().Add(-24 * time.Hour)
	if _, err := sqlite.SavePlatformRestore(ctx, w.db, *rs); err != nil {
		t.Fatal(err)
	}
	if v := w.review("tok-reader"); len(v.MissingReleases) != 0 {
		t.Errorf("missing releases of a Component made after the backup: %+v", v.MissingReleases)
	}
}

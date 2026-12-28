package sqlite_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// oldCluster is what a backed-up store holds of its cluster: one resource
// per phase that plan decision 10 names, by a name to find it after.
type oldCluster struct {
	path, install, point string
	schema               int
	ids                  map[string]string
}

func newOldCluster(t *testing.T) oldCluster {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "serendip.db")
	db, err := sqlite.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	c := oldCluster{path: path, ids: map[string]string{}}
	if c.install, err = sqlite.InstanceID(ctx, db); err != nil {
		t.Fatal(err)
	}
	if c.schema, err = sqlite.LatestSchema(); err != nil {
		t.Fatal(err)
	}
	keep := func(name, id string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		c.ids[name] = id
	}

	ns := sqlite.NewNodeStores(db, nil)
	for _, ph := range []resource.NodePhase{resource.NodeRequested, resource.NodeJoining, resource.NodeJoined, resource.NodeDraining,
		resource.NodeRemoving, resource.NodeFailed, resource.NodeRemoved, resource.NodeRejected} {
		n, err := ns.Nodes.Create(ctx, resource.Node{Metadata: resource.Metadata{Name: "node-" + string(ph)},
			Status: resource.NodeStatus{Phase: ph, Primary: ph == resource.NodeJoined}})
		keep("node/"+string(ph), n.Metadata.ID, err)
		if ph != resource.NodeRemoved && ph != resource.NodeRejected {
			_, err := sqlite.IssueNodeCredential(ctx, db, n.Metadata.ID)
			keep("cred/"+string(ph), n.Metadata.ID, err)
		}
	}
	for i, ph := range []resource.InvitationPhase{resource.InvitationActive, resource.InvitationUsed, resource.InvitationExpired, resource.InvitationRevoked} {
		inv, err := ns.Invitations.Create(ctx, resource.JoinInvitation{Metadata: resource.Metadata{Name: "inv-" + string(ph)},
			Spec:   resource.JoinInvitationSpec{ExpiresAt: time.Now().Add(time.Hour)},
			Status: resource.JoinInvitationStatus{Phase: ph, CodeHash: resource.InvitationCodeHash(string(rune('a' + i)))}})
		keep("inv/"+string(ph), inv.Metadata.ID, err)
	}
	for _, ph := range []resource.NodeOperationPhase{resource.OpPending, resource.OpClaimed, resource.OpSucceeded, resource.OpFailed} {
		op, err := ns.Operations.Create(ctx, resource.NodeOperation{Metadata: resource.Metadata{Name: "op-" + string(ph),
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindNode, ID: c.ids["node/Joined"]}}},
			Status: resource.NodeOperationStatus{Phase: ph}})
		keep("op/"+string(ph), op.Metadata.ID, err)
	}
	for _, ph := range []resource.PlanPhase{resource.PlanProposed, resource.PlanApproved, resource.PlanRunning,
		resource.PlanSucceeded, resource.PlanFailed, resource.PlanSuperseded} {
		pl, err := ns.Plans.Create(ctx, resource.TopologyPlan{Metadata: resource.Metadata{Name: "plan-" + string(ph)},
			Status: resource.TopologyPlanStatus{Phase: ph, Steps: []resource.StepResult{{N: 1, Phase: "Succeeded"}, {N: 2, Phase: "Running"}}}})
		keep("plan/"+string(ph), pl.Metadata.ID, err)
	}
	points := sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint)
	for _, ph := range []resource.RecoveryPointPhase{resource.RecoveryPointQueued, resource.RecoveryPointStopping,
		resource.RecoveryPointRunning, resource.RecoveryPointSucceeded, resource.RecoveryPointFailed} {
		p, err := points.Create(ctx, resource.RecoveryPoint{Metadata: resource.Metadata{Name: "rp-" + string(ph)},
			Status: resource.RecoveryPointStatus{Phase: ph}})
		keep("rp/"+string(ph), p.Metadata.ID, err)
	}
	platform := sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](db, resource.KindPlatformRecoveryPoint)
	for _, name := range []string{"Queued", "Uploading", "Succeeded", "Failed", "own"} {
		ph := resource.PlatformBackupPhase(name)
		if name == "own" { // the backup being restored: its store was copied mid-backup
			ph = resource.PlatformBackupCopying
		}
		p, err := platform.Create(ctx, resource.PlatformRecoveryPoint{Metadata: resource.Metadata{Name: "prp-" + name},
			Status: resource.PlatformRecoveryPointStatus{Phase: ph, Install: c.install}})
		keep("prp/"+name, p.Metadata.ID, err)
	}
	c.point = c.ids["prp/own"]
	volumes := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume)
	for _, ph := range []resource.RestorePhase{"", resource.RestoreQueued, resource.RestoreFilling, resource.RestoreStarting,
		resource.RestoreSucceeded, resource.RestoreFailed} {
		st := resource.VolumeStatus{Claim: "claim-" + string(ph)}
		if ph != "" {
			st.Restore = &resource.VolumeRestore{ID: "r-" + string(ph), Phase: ph, Claim: "new-" + string(ph)}
		}
		v, err := volumes.Create(ctx, resource.Volume{Metadata: resource.Metadata{Name: "vol-" + string(ph)}, Status: st})
		keep("vol/"+string(ph), v.Metadata.ID, err)
	}
	deployments := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
	for name, ready := range map[string]resource.ConditionStatus{"ready": resource.ConditionTrue, "failing": resource.ConditionFalse, "new": ""} {
		st := resource.DeploymentStatus{Release: "rel-" + name}
		if ready != "" {
			st.RollingOut = "next-" + name
			st.Conditions = []resource.Condition{{Type: "Ready", Status: ready, Reason: "Deployed"}, {Type: "VolumesReady", Status: resource.ConditionTrue, Reason: "Mounted"}}
		}
		d, err := deployments.Create(ctx, resource.Deployment{Metadata: resource.Metadata{Name: "dep-" + name}, Status: st})
		keep("dep/"+name, d.Metadata.ID, err)
	}
	packages := sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](db, resource.KindProviderInstance)
	for _, name := range []string{"installed", "new"} {
		st := resource.ProviderInstanceStatus{}
		if name == "installed" {
			st.Applied = "sha256:old"
			st.Conditions = []resource.Condition{{Type: "Ready", Status: resource.ConditionTrue, Reason: "Ready"}}
		}
		i, err := packages.Create(ctx, resource.ProviderInstance{Metadata: resource.Metadata{Name: "pkg-" + name}, Status: st})
		keep("pkg/"+name, i.Metadata.ID, err)
	}
	// HTTPS on, and Ready on the old cluster.
	https := sqlite.NewHTTPS(db)
	set, err := https.PutHTTPS(ctx, resource.HTTPSSpec{Domain: "t034.test", DomainSource: resource.DomainOwn, CertificateSource: resource.CertificateInternalCA}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := https.SetHTTPSStatus(ctx, resource.HTTPSStatus{ObservedGeneration: set.Generation, Issuer: "https://identity.t034.test",
		GatewayAddresses: []string{"192.0.2.10"}, GatewayDomain: "t034.test",
		Status: resource.Status{Conditions: []resource.Condition{{Type: resource.HTTPSReady, Status: resource.ConditionTrue, Reason: "Ready"},
			{Type: resource.HTTPSCertificatesReady, Status: resource.ConditionTrue, Reason: "Applied"}}}}); err != nil {
		t.Fatal(err)
	}
	// Protected on the old cluster.
	if err := sqlite.NewProtection(db).SetProtectionStatus(ctx, resource.ProtectionStatus{ObservedGeneration: 1, InCluster: resource.InClusterEnforce,
		Conditions: []resource.Condition{{Type: resource.ProtectionProtected, Status: resource.ConditionTrue, Reason: "Enforced"}}}); err != nil {
		t.Fatal(err)
	}
	a, err := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).Create(ctx,
		resource.Approval{Metadata: resource.Metadata{Name: "pending"}, Status: resource.ApprovalStatus{Phase: resource.ApprovalPending}})
	keep("approval", a.Metadata.ID, err)
	return c
}

func (c oldCluster) backup(at time.Time) sqlite.RestoredBackup {
	return sqlite.RestoredBackup{
		Restore:  resource.PlatformRestore{RecoveryPoint: c.point, BackupAt: at.Add(-time.Hour), FromInstall: c.install, RestoredAt: at},
		Parts:    []resource.PlatformPartResult{{Part: resource.PartSecrets, Snapshot: "s1"}},
		Versions: resource.PlatformVersions{Format: 1, StoreSchema: c.schema},
	}
}

func restoreCtx() context.Context {
	return audit.WithInterface(audit.WithActor(context.Background(), "restore:tester"), "restore")
}

// dirState is every file beside the store and its SHA-256, so a write that
// went to the write-ahead log shows too. The shared-memory index isn't
// data: a read-only open may make it.
func dirState(t *testing.T, path string) map[string][32]byte {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][32]byte{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), "-shm") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(filepath.Dir(path), e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = sha256.Sum256(b)
	}
	return out
}

func openStore(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sqlite.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// Each row of plan decision 10, and the install, the pause and the audit.
func TestPrepareRestoredStore_DropsTheOldCluster(t *testing.T) {
	c := newOldCluster(t)
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	got, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, c.backup(at))
	if err != nil {
		t.Fatal(err)
	}
	if got.AlreadyDone || got.Install == "" || got.Install == c.install {
		t.Fatalf("prep = %+v, want a new install, not %s", got, c.install)
	}
	wantCounts := map[string]int{"nodes": 6, "nodeCredentials": 6, "invitations": 1, "nodeOperations": 2,
		"topologyPlans": 3, "backups": 3, "platformBackups": 3, "volumeRestores": 3, "deployments": 2, "packages": 1, "https": 1, "protection": 1}
	for k, v := range wantCounts {
		if got.Changed[k] != v {
			t.Errorf("changed %s = %d, want %d (all %v)", k, got.Changed[k], v, got.Changed)
		}
	}

	ctx := context.Background()
	db := openStore(t, c.path)
	if id, err := sqlite.InstanceID(ctx, db); err != nil || id != got.Install {
		t.Errorf("install = %q, %v, want %q", id, err, got.Install)
	}
	r, err := sqlite.PlatformRestore(ctx, db)
	if err != nil || !r.Paused() || r.RecoveryPoint != c.point || r.FromInstall != c.install || !r.RestoredAt.Equal(at) {
		t.Errorf("restore = %+v, %v, want paused, from %s", r, err, c.point)
	}

	ns := sqlite.NewNodeStores(db, nil)
	cond := func(cs []resource.Condition, typ string) resource.Condition {
		i := slices.IndexFunc(cs, func(c resource.Condition) bool { return c.Type == typ })
		if i < 0 {
			return resource.Condition{}
		}
		return cs[i]
	}
	t.Run("nodes", func(t *testing.T) {
		for _, tc := range []struct {
			was  resource.NodePhase
			want resource.NodePhase
			lost bool
		}{
			{resource.NodeRequested, resource.NodeRemoved, true}, {resource.NodeJoining, resource.NodeRemoved, true},
			{resource.NodeJoined, resource.NodeRemoved, true}, {resource.NodeDraining, resource.NodeRemoved, true},
			{resource.NodeRemoving, resource.NodeRemoved, true}, {resource.NodeFailed, resource.NodeRemoved, true},
			{resource.NodeRemoved, resource.NodeRemoved, false}, {resource.NodeRejected, resource.NodeRejected, false},
		} {
			n, err := ns.Nodes.Get(ctx, c.ids["node/"+string(tc.was)])
			if err != nil {
				t.Fatal(err)
			}
			lost := cond(n.Status.Conditions, resource.NodeConditionRemoved).Reason == resource.ReasonLostInRestore
			if n.Status.Phase != tc.want || lost != tc.lost || n.Status.Primary {
				t.Errorf("%s: phase %s, lost %v, primary %v; want %s, lost %v, not primary", tc.was, n.Status.Phase, lost, n.Status.Primary, tc.want, tc.lost)
			}
		}
		var live int
		if err := db.QueryRow(`SELECT count(*) FROM node_credentials WHERE revoked_at IS NULL`).Scan(&live); err != nil || live != 0 {
			t.Errorf("live credentials = %d, %v, want 0", live, err)
		}
	})
	t.Run("invitations", func(t *testing.T) {
		for was, want := range map[resource.InvitationPhase]resource.InvitationPhase{
			resource.InvitationActive: resource.InvitationRevoked, resource.InvitationUsed: resource.InvitationUsed,
			resource.InvitationExpired: resource.InvitationExpired, resource.InvitationRevoked: resource.InvitationRevoked,
		} {
			i, err := ns.Invitations.Get(ctx, c.ids["inv/"+string(was)])
			if err != nil || i.Status.Phase != want {
				t.Errorf("%s: %s, %v, want %s", was, i.Status.Phase, err, want)
			}
		}
	})
	t.Run("node operations", func(t *testing.T) {
		for was, want := range map[resource.NodeOperationPhase]resource.NodeOperationPhase{
			resource.OpPending: resource.OpFailed, resource.OpClaimed: resource.OpFailed,
			resource.OpSucceeded: resource.OpSucceeded, resource.OpFailed: resource.OpFailed,
		} {
			o, err := ns.Operations.Get(ctx, c.ids["op/"+string(was)])
			lost := len(o.Status.Error) > 0
			if err != nil || o.Status.Phase != want || lost != (was == resource.OpPending || was == resource.OpClaimed) {
				t.Errorf("%s: %s %q, %v, want %s", was, o.Status.Phase, o.Status.Error, err, want)
			}
		}
	})
	t.Run("topology plans", func(t *testing.T) {
		for was, want := range map[resource.PlanPhase]resource.PlanPhase{
			resource.PlanProposed: resource.PlanFailed, resource.PlanApproved: resource.PlanFailed, resource.PlanRunning: resource.PlanFailed,
			resource.PlanSucceeded: resource.PlanSucceeded, resource.PlanFailed: resource.PlanFailed, resource.PlanSuperseded: resource.PlanSuperseded,
		} {
			p, err := ns.Plans.Get(ctx, c.ids["plan/"+string(was)])
			if err != nil || p.Status.Phase != want {
				t.Errorf("%s: %s, %v, want %s", was, p.Status.Phase, err, want)
			}
			if changed := want != was; changed && (p.Status.Steps[1].Phase != "Failed" || p.Status.ClusterState == "") {
				t.Errorf("%s: steps %+v, cluster state %q", was, p.Status.Steps, p.Status.ClusterState)
			}
		}
	})
	t.Run("backups", func(t *testing.T) {
		points := sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint)
		for was, want := range map[resource.RecoveryPointPhase]resource.RecoveryPointPhase{
			resource.RecoveryPointQueued: resource.RecoveryPointFailed, resource.RecoveryPointStopping: resource.RecoveryPointFailed,
			resource.RecoveryPointRunning: resource.RecoveryPointFailed, resource.RecoveryPointSucceeded: resource.RecoveryPointSucceeded,
			resource.RecoveryPointFailed: resource.RecoveryPointFailed,
		} {
			p, err := points.Get(ctx, c.ids["rp/"+string(was)])
			if err != nil || p.Status.Phase != want {
				t.Errorf("%s: %s, %v, want %s", was, p.Status.Phase, err, want)
			}
			if lost := cond(p.Status.Conditions, "Ready").Reason == resource.ReasonLostInRestore; lost != !was.Done() || lost && !p.Status.Settled {
				t.Errorf("%s: conditions %+v, settled %v", was, p.Status.Conditions, p.Status.Settled)
			}
		}
	})
	t.Run("platform backups", func(t *testing.T) {
		platform := sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](db, resource.KindPlatformRecoveryPoint)
		for name, want := range map[string]resource.PlatformBackupPhase{
			"Queued": resource.PlatformBackupFailed, "Uploading": resource.PlatformBackupFailed,
			"Succeeded": resource.PlatformBackupSucceeded, "Failed": resource.PlatformBackupFailed, "own": resource.PlatformBackupSucceeded,
		} {
			p, err := platform.Get(ctx, c.ids["prp/"+name])
			if err != nil || p.Status.Phase != want {
				t.Errorf("%s: %s, %v, want %s", name, p.Status.Phase, err, want)
			}
		}
		own, _ := platform.Get(ctx, c.point)
		ready := cond(own.Status.Conditions, "Ready")
		if ready.Status != resource.ConditionTrue || ready.Reason != resource.ReasonRestoredFrom || len(own.Status.Parts) != 1 ||
			own.Status.Versions == nil || own.Status.FinishedAt == nil || !own.Status.FinishedAt.Equal(at.Add(-time.Hour)) || own.Status.Holds(at) {
			t.Errorf("the restored backup's own record: %+v", own.Status)
		}
	})
	t.Run("volumes", func(t *testing.T) {
		volumes := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume)
		for was, want := range map[resource.RestorePhase]resource.RestorePhase{
			"": "", resource.RestoreQueued: resource.RestoreFailed, resource.RestoreFilling: resource.RestoreFailed,
			resource.RestoreStarting: resource.RestoreFailed, resource.RestoreSucceeded: resource.RestoreSucceeded,
			resource.RestoreFailed: resource.RestoreFailed,
		} {
			v, err := volumes.Get(ctx, c.ids["vol/"+string(was)])
			if err != nil {
				t.Fatal(err)
			}
			var got resource.RestorePhase
			if v.Status.Restore != nil {
				got = v.Status.Restore.Phase
			}
			// The storage stays as recorded, so the review finds its data missing.
			if got != want || v.Status.Claim != "claim-"+string(was) {
				t.Errorf("%q: restore %q, claim %q; want %q, claim-%s", was, got, v.Status.Claim, want, was)
			}
		}
	})
	t.Run("deployments", func(t *testing.T) {
		deployments := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](db, resource.KindDeployment)
		for _, name := range []string{"ready", "failing", "new"} {
			d, err := deployments.Get(ctx, c.ids["dep/"+name])
			if err != nil {
				t.Fatal(err)
			}
			ready := cond(d.Status.Conditions, "Ready")
			// Until its reconciler runs after the resume, Ready is unknown; the release and the rest stay.
			if name == "new" {
				if len(d.Status.Conditions) != 0 {
					t.Errorf("%s: conditions %+v, want none", name, d.Status.Conditions)
				}
			} else if ready.Status != resource.ConditionUnknown || ready.Reason != resource.ReasonRestoredFrom || len(d.Status.Conditions) != 2 {
				t.Errorf("%s: conditions %+v, want Ready Unknown (%s) and VolumesReady kept", name, d.Status.Conditions, resource.ReasonRestoredFrom)
			}
			if d.Status.Release != "rel-"+name || d.Status.RollingOut != "" {
				t.Errorf("%s: release %q, rolling out %q; want its release and nothing on its way", name, d.Status.Release, d.Status.RollingOut)
			}
		}
	})
	// Nothing of a package is on this cluster, so it's installed whole, not repaired.
	t.Run("packages", func(t *testing.T) {
		packages := sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](db, resource.KindProviderInstance)
		i, err := packages.Get(ctx, c.ids["pkg/installed"])
		if ready := cond(i.Status.Conditions, "Ready"); err != nil || i.Status.Applied != "" || ready.Status != resource.ConditionUnknown || ready.Reason != resource.ReasonRestoredFrom {
			t.Errorf("installed: %+v, %v; want nothing applied and Ready Unknown", i.Status, err)
		}
		if i, err = packages.Get(ctx, c.ids["pkg/new"]); err != nil || i.Metadata.ResourceVersion != 1 {
			t.Errorf("new: v%d, %v; want it unchanged", i.Metadata.ResourceVersion, err)
		}
	})
	t.Run("protection", func(t *testing.T) {
		s, err := sqlite.NewProtection(db).GetProtection(ctx)
		if err != nil || s.Mode != resource.ProtectionEnforce || s.Status.InCluster != "" || len(s.Status.Conditions) != 1 ||
			s.Status.Conditions[0].Status != resource.ConditionUnknown || s.Status.Conditions[0].Reason != resource.ReasonRestoredFrom {
			t.Errorf("setting = %+v, %v; want the mode kept and this cluster not looked at", s, err)
		}
	})
	t.Run("https", func(t *testing.T) {
		h, err := sqlite.NewHTTPS(db).GetHTTPS(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// Until its reconciler runs after the resume, nothing of it is served here; the setting and the issuer stay.
		for _, c := range h.Status.Conditions {
			if c.Status != resource.ConditionUnknown || c.Reason != resource.ReasonRestoredFrom {
				t.Errorf("condition %+v, want Unknown (%s)", c, resource.ReasonRestoredFrom)
			}
		}
		if len(h.Status.Conditions) != 2 || h.Spec.Domain != "t034.test" || h.Status.Issuer != "https://identity.t034.test" || h.Status.ObservedGeneration != h.Generation {
			t.Errorf("setting = %+v", h)
		}
		// The old machine's addresses aren't this one's (T022's review).
		if len(h.Status.GatewayAddresses) != 0 || h.Status.GatewayDomain != "" {
			t.Errorf("gateway addresses %q for %q kept from the old machine", h.Status.GatewayAddresses, h.Status.GatewayDomain)
		}
	})
	t.Run("approvals unchanged", func(t *testing.T) {
		a, err := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval).Get(ctx, c.ids["approval"])
		if err != nil || a.Status.Phase != resource.ApprovalPending || a.Metadata.ResourceVersion != 1 {
			t.Errorf("approval: %s v%d, %v", a.Status.Phase, a.Metadata.ResourceVersion, err)
		}
	})
	t.Run("audited", func(t *testing.T) {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM audit_log WHERE actor = 'restore:tester' AND interface = 'restore'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		want := 1 // the install and the pause
		for _, v := range wantCounts {
			want += v
		}
		if n != want {
			t.Errorf("audit rows = %d, want %d", n, want)
		}
		var after string
		if err := db.QueryRow(`SELECT after FROM audit_log WHERE kind = 'PlatformRecoveryPoint' AND resource_id = ? AND actor = 'restore:tester'
			AND json_extract(after, '$.install') = ?`, c.point, got.Install).Scan(&after); err != nil {
			t.Errorf("the install's audit row: %v", err)
		}
	})
}

// Run again for the same backup, as a restore cut short does: nothing more
// changes, not even the install ID.
func TestPrepareRestoredStore_Twice(t *testing.T) {
	c := newOldCluster(t)
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	first, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, c.backup(at))
	if err != nil {
		t.Fatal(err)
	}
	before := dumpTables(t, openStore(t, c.path))
	second, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, c.backup(at.Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	if !second.AlreadyDone || second.Install != first.Install || len(second.Changed) != 0 {
		t.Errorf("second = %+v, want already done with install %s", second, first.Install)
	}
	after := dumpTables(t, openStore(t, c.path))
	if !slices.Equal(slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after))) {
		t.Errorf("tables %v, then %v", slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
	}
	for table, rows := range before {
		if !slices.Equal(rows, after[table]) {
			t.Errorf("table %s changed on the second run", table)
		}
	}
}

// Every refusal comes before a write, so the file is as it was.
func TestPrepareRestoredStore_Refusals(t *testing.T) {
	latest, err := sqlite.LatestSchema()
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		before  func(t *testing.T, c *oldCluster, b *sqlite.RestoredBackup)
		newer   bool
		wantErr string
	}{
		{"a newer store schema", func(t *testing.T, c *oldCluster, _ *sqlite.RestoredBackup) {
			db := openStore(t, c.path)
			if _, err := db.Exec(`INSERT INTO schema_migrations (version, applied_at) VALUES (?, 'x')`, latest+1); err != nil {
				t.Fatal(err)
			}
			db.Close()
		}, true, "restore with a newer Serendip"},
		{"a backup made by a newer schema", func(_ *testing.T, _ *oldCluster, b *sqlite.RestoredBackup) {
			b.Versions.StoreSchema = latest + 1
		}, true, "restore with a newer Serendip"},
		{"another install's store", func(_ *testing.T, _ *oldCluster, b *sqlite.RestoredBackup) {
			b.Restore.FromInstall = "someone-else"
		}, false, "not the backup's"},
		{"a file that isn't a store", func(t *testing.T, c *oldCluster, _ *sqlite.RestoredBackup) {
			if err := os.WriteFile(c.path, []byte("not a database, just text that is long enough to look like a file"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, false, "isn't a Serendip store"},
		{"no backup named", func(_ *testing.T, _ *oldCluster, b *sqlite.RestoredBackup) {
			b.Restore.RecoveryPoint = ""
		}, false, "the backup and its install are needed"},
		{"a store older than the backup's", func(t *testing.T, c *oldCluster, _ *sqlite.RestoredBackup) {
			db := openStore(t, c.path)
			if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version = ?`, latest); err != nil {
				t.Fatal(err)
			}
			db.Close()
		}, false, "older than the backup's"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newOldCluster(t)
			b := c.backup(at)
			tc.before(t, &c, &b)
			was := dirState(t, c.path)
			_, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, b)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if errors.Is(err, sqlite.ErrNewerStore) != tc.newer {
				t.Errorf("err = %v, newer %v", err, tc.newer)
			}
			if now := dirState(t, c.path); !maps.Equal(now, was) {
				t.Errorf("the store's files changed: %v, then %v", slices.Sorted(maps.Keys(was)), slices.Sorted(maps.Keys(now)))
			}
		})
	}
	t.Run("no store", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "missing.db")
		if _, err := sqlite.PrepareRestoredStore(restoreCtx(), path, (oldCluster{install: "i", point: "p"}).backup(at)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("err = %v, want the file missing", err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("a store was made: %v", err)
		}
	})
}

// A failure part way through the transaction leaves nothing of it: the old
// install ID, no restore, every resource as it was.
func TestPrepareRestoredStore_AllOrNothing(t *testing.T) {
	c := newOldCluster(t)
	db := openStore(t, c.path)
	// Volumes are changed last, so this one fails after everything else.
	if _, err := db.Exec(`INSERT INTO resources (id, kind, name, status, created_at, updated_at)
		VALUES ('zz-bad', 'Volume', 'bad', '{"restore": 5}', '2999-01-01T00:00:00Z', '2999-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	before := dumpTables(t, db)
	db.Close()
	if _, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, c.backup(time.Now())); err == nil {
		t.Fatal("prepared, want the bad Volume refused")
	}
	db = openStore(t, c.path)
	after := dumpTables(t, db)
	for table, rows := range before {
		if table != "schema_migrations" && !slices.Equal(rows, after[table]) {
			t.Errorf("table %s changed", table)
		}
	}
	if id, err := sqlite.InstanceID(context.Background(), db); err != nil || id != c.install {
		t.Errorf("install = %q, %v, want the old %q", id, err, c.install)
	}
}

// After the first run: another backup's restore is refused, as is the
// same one once a person resumed.
func TestPrepareRestoredStore_AfterTheFirst(t *testing.T) {
	c := newOldCluster(t)
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	if _, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, c.backup(at)); err != nil {
		t.Fatal(err)
	}
	other := c.backup(at)
	other.Restore.RecoveryPoint = c.ids["prp/Succeeded"]
	if _, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, other); err == nil || !strings.Contains(err.Error(), "not the backup's") {
		t.Errorf("another backup: %v, want refused", err)
	}

	ctx := context.Background()
	db := openStore(t, c.path)
	r, err := sqlite.PlatformRestore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	r.ResumedAt, r.ResumedBy = &at, "user:owner"
	if _, err := sqlite.SavePlatformRestore(ctx, db, *r); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if _, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, c.backup(at)); !errors.Is(err, sqlite.ErrAlreadyResumed) {
		t.Errorf("after the resume: %v, want ErrAlreadyResumed", err)
	}
}

// Everything the prepared store holds is in its file: the restore moves
// that file alone.
func TestPrepareRestoredStore_NothingLeftInTheLog(t *testing.T) {
	c := newOldCluster(t)
	if _, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, c.backup(time.Now())); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(c.path + "-wal"); err == nil && fi.Size() > 0 {
		t.Errorf("the write-ahead log holds %d bytes", fi.Size())
	}
}

// The backup's releases are kept for the resume, in place of any an earlier
// restore of the source left; they're read without their content, and
// marked once put back (spec 038 plan decision 13).
func TestPrepareRestoredStore_KeepsTheReleases(t *testing.T) {
	c := newOldCluster(t)
	ctx := context.Background()
	db := openStore(t, c.path)
	if _, err := db.ExecContext(ctx, `INSERT INTO restored_releases (component, name, created, content) VALUES ('old', 'rel-from-before', '2026-01-01T00:00:00Z', '{}')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	b := c.backup(at)
	created := time.Date(2026, 12, 1, 8, 0, 0, 123, time.UTC)
	b.Releases = []resource.SavedRelease{
		{Component: "c1", Name: "cmp-a-2", Created: created.Add(time.Hour), Content: json.RawMessage(`{"n":2}`)},
		{Component: "c1", Name: "cmp-a-1", Created: created, Content: json.RawMessage(`{"n":1}`)},
		{Component: "c2", Name: "cmp-b-1", Created: created, Content: json.RawMessage(`{"n":3}`)},
	}
	prep, err := sqlite.PrepareRestoredStore(restoreCtx(), c.path, b)
	if err != nil {
		t.Fatal(err)
	}
	if prep.Changed["releases kept"] != 3 {
		t.Errorf("changed = %v", prep.Changed)
	}
	db = openStore(t, c.path)
	s := sqlite.RestoredReleases{DB: db}
	backupAt, all, err := s.RestoredReleases(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !backupAt.Equal(b.Restore.BackupAt) || backupAt.IsZero() {
		t.Errorf("backup at %v, want %v", backupAt, b.Restore.BackupAt)
	}
	var names []string
	for _, r := range all {
		names = append(names, r.Component+"/"+r.Name)
		if r.Content != nil || r.Put {
			t.Errorf("listed %+v, want no content and not put", r)
		}
	}
	if !slices.Equal(names, []string{"c1/cmp-a-1", "c1/cmp-a-2", "c2/cmp-b-1"}) {
		t.Errorf("kept %v", names)
	}
	c1, err := s.ReleasesToPut(ctx, "c1")
	if err != nil || len(c1) != 2 || string(c1[0].Content) != `{"n":1}` || !c1[0].Created.Equal(created) {
		t.Fatalf("c1's = %+v, %v", c1, err)
	}
	if err := s.MarkReleasesPut(ctx, "c1", at); err != nil {
		t.Fatal(err)
	}
	_, all, _ = s.RestoredReleases(ctx)
	for _, r := range all {
		if r.Put != (r.Component == "c1") {
			t.Errorf("after marking c1: %+v", r)
		}
	}
	// Put back, their content is let go.
	if c1, _ := s.ReleasesToPut(ctx, "c1"); len(c1) != 2 || len(c1[0].Content) != 0 {
		t.Errorf("c1's after the mark = %+v", c1)
	}
	if c2, _ := s.ReleasesToPut(ctx, "c2"); len(c2) != 1 || string(c2[0].Content) != `{"n":3}` {
		t.Errorf("c2's after c1's mark = %+v", c2)
	}
}

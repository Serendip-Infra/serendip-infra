package sqlite_test

import (
	"context"
	"database/sql"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// spec030Store is a store as spec 030 left it (the L480's shape): an
// Organization, a Project, a hardware-only Node from before spec 031, a
// role assignment, a known principal, cost hours, an attribution snapshot
// and a delivery. Written on a fully migrated database, then 0014 is taken
// back out, as such a database meets it.
func spec030Store(t *testing.T) *sql.DB {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "l480.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	org, err := sqlite.NewStore[resource.OrganizationSpec, resource.OrganizationStatus](db, resource.KindOrganization).
		Create(ctx, resource.Organization{Metadata: resource.Metadata{Name: "default"}})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).
		Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "demo",
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindOrganization, ID: org.Metadata.ID}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.NewStore[resource.NodeSpec, resource.NodeStatus](db, resource.KindNode).
		Create(ctx, resource.Node{Metadata: resource.Metadata{Name: "serendip-l480"},
			Status: resource.NodeStatus{CPUCores: 8, MemoryBytes: 8 << 30, DiskType: "nvme", DiskBytes: 128 << 30, NetworkMbps: 100}}); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).
		Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: "ra"}, Spec: resource.RoleAssignmentSpec{
			Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: "sub-admin"}, RoleDefinitionID: "Owner",
			Scope: resource.Scope{Kind: resource.KindProject, ID: proj.Metadata.ID}}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO principals (type, id, display_name, first_seen, last_seen) VALUES ('person', 'sub-admin', 'admin', '2026-11-28T00:00:00Z', '2026-12-07T00:00:00Z')`,
		`INSERT INTO cost_hour (hour, node_uid, holder, cpu_req, mem_req, cpu_rec, mem_rec, cpu_used) VALUES (493000, 'uid-1', 'platform', 360000, 1073741824, 360000, 1073741824, 120000)`,
		`INSERT INTO cost_hour (hour, node_uid, holder, cpu_req, mem_req, cpu_rec, mem_rec) VALUES (493000, 'uid-1', 'dep-1', 36000, 268435456, 36000, 268435456)`,
		`INSERT INTO cost_hour_node (hour, node_uid, node_name, capacity_cpu, capacity_mem, alloc_cpu, alloc_mem, covered_s, closed) VALUES (493000, 'uid-1', 'serendip-l480', 28800000, 30923764531200, 28800000, 30923764531200, 3600, 1)`,
		`INSERT INTO cost_node_progress (node_uid, node_name, applied_to, first_seen, last_seen) VALUES ('uid-1', 'serendip-l480', 1774800000, 1774000000, 1774800000)`,
		`INSERT INTO cost_holder VALUES ('dep-1', 0, 'c-1', 'nginx', 'a-1', 'web', 'e-1', 'development', '` + proj.Metadata.ID + `', 'demo')`,
		`INSERT INTO delivery (id, deployment_id, component_id, environment_id, source, requested_at, ready_at) VALUES ('d-1', 'dep-1', 'c-1', 'e-1', 'api', 1774800000000, 1774800042000)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, q := range []string{
		`DROP INDEX idx_node_operations_node_phase`,
		`DROP INDEX idx_node_credentials_live`,
		`DROP TABLE node_credentials`,
		`DELETE FROM schema_migrations WHERE version = 14`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestMigration0014_KeepsASpec030Store(t *testing.T) {
	ctx := context.Background()
	db := spec030Store(t)
	before := dumpTables(t, db)
	delete(before, "schema_migrations")

	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() = %v", err)
	}
	after := dumpTables(t, db)
	delete(after, "schema_migrations")
	if creds := after["node_credentials"]; len(creds) != 0 {
		t.Fatalf("node_credentials = %v, want an empty table", creds)
	}
	delete(after, "node_credentials")

	if !slices.Equal(slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after))) {
		t.Fatalf("tables changed: %v -> %v", slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after)))
	}
	for table, rows := range before {
		if !slices.Equal(rows, after[table]) {
			t.Errorf("table %s changed:\nbefore %v\nafter  %v", table, rows, after[table])
		}
	}
	if len(before["resources"]) != 4 || len(before["cost_hour"]) != 2 || len(before["delivery"]) != 1 {
		t.Fatalf("fixture incomplete: %d resources, %d cost hours, %d deliveries",
			len(before["resources"]), len(before["cost_hour"]), len(before["delivery"]))
	}

	// The old Node still reads, and can be given a credential.
	nodes, err := sqlite.NewNodeStores(db, nil).Nodes.List(ctx, store.ListOptions{})
	if err != nil || len(nodes) != 1 || nodes[0].Status.CPUCores != 8 {
		t.Fatalf("nodes after the migration = %+v, %v", nodes, err)
	}
	token, err := sqlite.IssueNodeCredential(ctx, db, nodes[0].Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := sqlite.ResolveNodeCredential(ctx, db, token); err != nil || got != nodes[0].Metadata.ID {
		t.Fatalf("Resolve = %q, %v", got, err)
	}

	// Applying it again is a no-op.
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatalf("second Migrate() = %v", err)
	}
}

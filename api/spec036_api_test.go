package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 036 (workload identity), the API's part, T003: the principal ID in
// the answer, workload role assignments and their edges, secret files
// without a Secrets role, the principals directory and the secrets
// settings.

// identityDeployment creates web's Deployment in dev, with the identity
// on when on is set, as the Owner.
func (w *world026) identityDeployment(t *testing.T, on bool) resource.Deployment {
	t.Helper()
	body := w.deployment(w.dev, "")
	if on {
		body["spec"].(map[string]any)["identity"] = map[string]any{"type": "SystemAssigned"}
	}
	// A client's status is never taken.
	body["status"] = map[string]any{"identity": map[string]any{"principalId": "chosen-by-client"}}
	return decodeDeployment(t, w.call(t, "tok-owner", http.MethodPost, "/v1/deployments", body, http.StatusCreated))
}

func (w *world026) putIdentity(t *testing.T, d resource.Deployment, typ resource.IdentityType, want int) (resource.Deployment, string) {
	t.Helper()
	d.Spec.Identity = &resource.DeploymentIdentity{Type: typ}
	body := w.call(t, "tok-owner", http.MethodPut, "/v1/deployments/"+d.Metadata.ID, d, want)
	if want != http.StatusOK {
		return d, string(body)
	}
	return decodeDeployment(t, body), ""
}

func principalOf(d resource.Deployment) string {
	if d.Status.Identity == nil {
		return ""
	}
	return d.Status.Identity.PrincipalID
}

// accessEdges lists the "has-access-to" edges from Deployment dep, as
// "Kind/id".
func (w *world026) accessEdges(t *testing.T, dep string) []string {
	t.Helper()
	rows, err := w.db.Query(`SELECT to_kind, to_id FROM edges WHERE edge_type = 'has-access-to' AND from_kind = 'Deployment' AND from_id = ? ORDER BY to_kind, to_id`, dep)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k, i string
		if err := rows.Scan(&k, &i); err != nil {
			t.Fatal(err)
		}
		out = append(out, k+"/"+i)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSpec036_PrincipalIDInTheAnswer(t *testing.T) {
	w := newWorld026(t)
	d := w.identityDeployment(t, true)
	first := principalOf(d)
	if first == "" || first == "chosen-by-client" || len(first) != 36 {
		t.Fatalf("principal ID %q: want a new UUID in the create's answer", first)
	}

	// Another write keeps it.
	d.Metadata.Labels = map[string]string{"team": "shop"}
	body := w.call(t, "tok-owner", http.MethodPut, "/v1/deployments/"+d.Metadata.ID, d, http.StatusOK)
	d = decodeDeployment(t, body)
	if principalOf(d) != first {
		t.Fatalf("a label write changed the principal: %q, want %q", principalOf(d), first)
	}

	// Off keeps the ID for the clean-up; on again before it's done is 409.
	d, _ = w.putIdentity(t, d, resource.IdentityNone, http.StatusOK)
	if principalOf(d) != first {
		t.Fatalf("turning it off: principal %q, want %q kept until clean-up", principalOf(d), first)
	}
	if _, msg := w.putIdentity(t, d, resource.IdentitySystemAssigned, http.StatusConflict); !strings.Contains(msg, "still being removed") {
		t.Fatalf("on again before clean-up: %s", msg)
	}

	// The reconciler clears it once everything is removed (T006); then
	// turning it on makes a new principal.
	deps := sqlite.NewStore[resource.DeploymentSpec, resource.DeploymentStatus](w.db, resource.KindDeployment)
	stored, err := deps.Get(context.Background(), d.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	stored.Status.Identity = nil
	if _, err := deps.Update(context.Background(), stored); err != nil {
		t.Fatal(err)
	}
	d = decodeDeployment(t, w.call(t, "tok-owner", http.MethodGet, "/v1/deployments/"+d.Metadata.ID, nil, http.StatusOK))
	d, _ = w.putIdentity(t, d, resource.IdentitySystemAssigned, http.StatusOK)
	if second := principalOf(d); second == "" || second == first {
		t.Fatalf("on again: principal %q, want a new one (was %q)", second, first)
	}

	// A bad type is 400.
	w.putIdentity(t, d, "UserAssigned", http.StatusBadRequest)
}

func TestSpec036_WorkloadAssignments(t *testing.T) {
	w := newWorld026(t)
	d := w.identityDeployment(t, true)
	p := principalOf(d)
	secretAt := resource.Scope{Kind: resource.KindSecret, ID: w.secret}
	org := resource.Scope{Kind: resource.KindOrganization, ID: w.id["org"]}
	path := authzPath + "roleAssignments"

	type tc struct {
		name      string
		token     string
		principal string
		role      string
		at        resource.Scope
		want      int
	}
	for _, c := range []tc{
		{"another role", "tok-owner", p, policy.ReaderRoleID, secretAt, http.StatusBadRequest},
		{"Owner", "tok-owner", p, policy.OwnerRoleID, resource.Scope{Kind: resource.KindProject, ID: w.proj}, http.StatusBadRequest},
		{"no such principal", "tok-owner", id.New(), policy.SecretsUserRoleID, secretAt, http.StatusUnprocessableEntity},
		{"another Project", "tok-owner", p, policy.SecretsUserRoleID, resource.Scope{Kind: resource.KindProject, ID: w.other}, http.StatusUnprocessableEntity},
		{"a Secret in another Project", "tok-owner", p, policy.SecretsUserRoleID, resource.Scope{Kind: resource.KindSecret, ID: w.otherSecret}, http.StatusUnprocessableEntity},
		{"without User Access Administrator", "tok-devops", p, policy.SecretsUserRoleID, secretAt, http.StatusForbidden},
	} {
		t.Run(c.name, func(t *testing.T) {
			w.call(t, c.token, http.MethodPost, path, assignment(resource.PrincipalWorkload, c.principal, c.role, c.at), c.want)
		})
	}
	var denied int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'RoleAssignment' AND policy_decision LIKE 'deny:%'`).Scan(&denied); err != nil {
		t.Fatal(err)
	}
	if denied != 1 {
		t.Fatalf("audited refusals: %d, want 1 (the 403)", denied)
	}
	if got := w.accessEdges(t, d.Metadata.ID); len(got) != 0 {
		t.Fatalf("refused assignments drew edges: %v", got)
	}

	// In reach: the Secret, its Project, the Organization above, and "/".
	var made []string
	for _, at := range []resource.Scope{secretAt, {Kind: resource.KindProject, ID: w.proj}, org, resource.RootScope} {
		var a resource.RoleAssignment
		if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPost, path, assignment(resource.PrincipalWorkload, p, policy.SecretsUserRoleID, at), http.StatusCreated), &a); err != nil {
			t.Fatal(err)
		}
		made = append(made, a.Metadata.ID)
	}
	// Secrets Officer at the Secret as well: one edge per scope.
	w.call(t, "tok-owner", http.MethodPost, path, assignment(resource.PrincipalWorkload, p, policy.SecretsOfficerRoleID, secretAt), http.StatusCreated)
	want := []string{"Organization/" + w.id["org"], "Project/" + w.proj, "Secret/" + w.secret}
	if got := w.accessEdges(t, d.Metadata.ID); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("edges %v, want %v", got, want)
	}

	// The Deployment's own writes keep them.
	d = decodeDeployment(t, w.call(t, "tok-owner", http.MethodGet, "/v1/deployments/"+d.Metadata.ID, nil, http.StatusOK))
	d.Metadata.Labels = map[string]string{"x": "y"}
	w.call(t, "tok-owner", http.MethodPut, "/v1/deployments/"+d.Metadata.ID, d, http.StatusOK)
	if got := w.accessEdges(t, d.Metadata.ID); len(got) != 3 {
		t.Fatalf("a Deployment write dropped access edges: %v", got)
	}

	// Removing the Organization's assignment removes its edge; the
	// Secret's stays while Secrets Officer still covers it.
	w.call(t, "tok-owner", http.MethodDelete, path+"/"+made[2], nil, http.StatusNoContent)
	w.call(t, "tok-owner", http.MethodDelete, path+"/"+made[0], nil, http.StatusNoContent)
	want = []string{"Project/" + w.proj, "Secret/" + w.secret}
	if got := w.accessEdges(t, d.Metadata.ID); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("after deletes: edges %v, want %v", got, want)
	}

	// The graph shows the access edge's source among the Secret's blast
	// radius, never among its dependents (it never blocks a delete).
	deps := w.call(t, "tok-owner", http.MethodGet, "/v1/graph/Secret/"+w.secret+"/dependents", nil, http.StatusOK)
	if strings.Contains(string(deps), d.Metadata.ID) {
		t.Fatalf("an access edge counts as a dependency: %s", deps)
	}

	// With the identity off, the principal isn't live.
	d = decodeDeployment(t, w.call(t, "tok-owner", http.MethodGet, "/v1/deployments/"+d.Metadata.ID, nil, http.StatusOK))
	w.putIdentity(t, d, resource.IdentityNone, http.StatusOK)
	w.call(t, "tok-owner", http.MethodPost, path, assignment(resource.PrincipalWorkload, p, policy.SecretsUserRoleID, org), http.StatusUnprocessableEntity)

	// The clean-up removes every assignment to it, with its edges, and
	// records an Approval decided by policy.
	n, err := sqlite.DeleteAssignmentsToPrincipal(context.Background(), w.db, nil, resource.PrincipalWorkload, p, "Deployment "+d.Metadata.ID+": identity turned off")
	if err != nil || n != 3 {
		t.Fatalf("DeleteAssignmentsToPrincipal: %d, %v; want 3", n, err)
	}
	if got := w.accessEdges(t, d.Metadata.ID); len(got) != 0 {
		t.Fatalf("after clean-up: edges %v", got)
	}
	var left, approvals int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM resources WHERE kind = 'RoleAssignment' AND json_extract(spec, '$.principal.id') = ?`, p).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM resources WHERE kind = 'Approval' AND json_extract(status, '$.phase') = 'Executed' AND json_extract(spec, '$.reason') LIKE 'Clean-up:%'`).Scan(&approvals); err != nil {
		t.Fatal(err)
	}
	if left != 0 || approvals != 1 {
		t.Fatalf("after clean-up: %d assignments left, %d Approvals by policy; want 0 and 1", left, approvals)
	}
}

func TestSpec036_SecretFilesNeedNoSecretsRole(t *testing.T) {
	w := newWorld026(t)
	files := func(secret string) *resource.SecretFiles {
		return &resource.SecretFiles{Files: []resource.SecretFile{{Name: "db.conf", Secret: secret, Key: "password"}}}
	}
	// devops is Contributor at the Project: no Secrets role anywhere.
	c := w.component(t)
	c.Spec.SecretFiles = files(w.secret)
	c, _ = w.putComponent(t, "tok-devops", c, http.StatusOK)
	if c.Spec.SecretFiles == nil {
		t.Fatal("the secret files weren't stored")
	}
	if w.deniedRows(t) != 0 {
		t.Fatal("a secret file was refused for the value-read action")
	}

	for _, bad := range []struct{ name, secret string }{
		{"another Project's Secret", w.otherSecret},
		{"no such Secret", id.New()},
	} {
		t.Run(bad.name, func(t *testing.T) {
			c := w.component(t)
			c.Spec.SecretFiles = files(bad.secret)
			w.putComponent(t, "tok-devops", c, http.StatusUnprocessableEntity)
		})
	}

	// A Deployment's overrides, from the Organization above.
	dep := w.deployment(w.dev, "")
	dep["spec"].(map[string]any)["overrides"] = map[string]any{"secretFiles": files(w.orgSecret)}
	d := decodeDeployment(t, w.call(t, "tok-devops", http.MethodPost, "/v1/deployments", dep, http.StatusCreated))
	if d.Spec.Overrides.SecretFiles == nil {
		t.Fatal("the overrides' secret files weren't stored")
	}
	if got := principalOf(d); got != "" {
		t.Fatalf("no identity: principal %q", got)
	}
	dep = w.deployment(w.staging, "")
	dep["spec"].(map[string]any)["overrides"] = map[string]any{"secretFiles": files(w.otherSecret)}
	w.call(t, "tok-devops", http.MethodPost, "/v1/deployments", dep, http.StatusUnprocessableEntity)

	// The Secret a file names can't be deleted while it's named.
	w.call(t, "tok-owner", http.MethodDelete, "/v1/secrets/"+w.secret, nil, http.StatusConflict)
}

func TestSpec036_PrincipalsDirectory(t *testing.T) {
	w := newWorld026(t)
	d := w.identityDeployment(t, true)

	var list []map[string]any
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodGet, authzPath+"principals?type=workload", nil, http.StatusOK), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0]["type"] != "workload" || list[0]["id"] != principalOf(d) ||
		list[0]["deployment"] != d.Metadata.ID || list[0]["displayName"] != "web in dev" {
		t.Fatalf("workload principals: %v", list)
	}
	// Every type includes them too.
	if all := w.call(t, "tok-owner", http.MethodGet, authzPath+"principals", nil, http.StatusOK); !strings.Contains(string(all), principalOf(d)) {
		t.Fatalf("the full directory leaves the workload out: %s", all)
	}
	// It's a directory: only for those who can assign roles.
	w.call(t, "tok-devops", http.MethodGet, authzPath+"principals?type=workload", nil, http.StatusForbidden)
	// Turned off, it's no longer one to assign roles to.
	w.putIdentity(t, d, resource.IdentityNone, http.StatusOK)
	if got := w.call(t, "tok-owner", http.MethodGet, authzPath+"principals?type=workload", nil, http.StatusOK); strings.TrimSpace(string(got)) != "[]" {
		t.Fatalf("an identity turned off is listed: %s", got)
	}
}

func TestSpec036_SecretsSettings(t *testing.T) {
	w := newWorld026(t)
	grant(t, w.db, resource.PrincipalPerson, "sub-contrib", policy.ContributorRoleID, resource.RootScope)
	grant(t, w.db, resource.PrincipalPerson, "sub-contrib", policy.SecretsOfficerRoleID, resource.RootScope)
	grant(t, w.db, resource.PrincipalPerson, "sub-reader", policy.ReaderRoleID, resource.RootScope)

	var s resource.SecretsSettings
	if err := json.Unmarshal(w.call(t, "tok-reader", http.MethodGet, "/v1/secrets/settings", nil, http.StatusOK), &s); err != nil {
		t.Fatal(err)
	}
	if s.Spec.WorkloadAudit {
		t.Fatal("the workload audit is on by default")
	}

	on := map[string]any{"spec": map[string]any{"workloadAudit": true}}
	w.call(t, "tok-contrib", http.MethodPut, "/v1/secrets/settings", on, http.StatusForbidden)
	var denied int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE policy_decision LIKE 'deny:%serendip/secretssettings/write%'`).Scan(&denied); err != nil {
		t.Fatal(err)
	}
	if denied != 1 {
		t.Fatalf("audited refusals: %d, want 1", denied)
	}

	// A write that changes the setting leaves WorkloadAuditApplied
	// Pending until the reconciler's next pass, so the last pass's
	// Applied never describes the old setting.
	auditCond := func(s resource.SecretsSettings) resource.Condition {
		t.Helper()
		for _, c := range s.Status.Conditions {
			if c.Type == "WorkloadAuditApplied" {
				return c
			}
		}
		t.Fatalf("no WorkloadAuditApplied: %+v", s.Status)
		return resource.Condition{}
	}
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPut, "/v1/secrets/settings", on, http.StatusCreated), &s); err != nil {
		t.Fatal(err)
	}
	if c := auditCond(s); c.Status != resource.ConditionUnknown || c.Reason != "Pending" || c.Message != "turning the secrets store's audit on" {
		t.Fatalf("after turning it on: %+v", c)
	}
	// The reconciler's pass: applied.
	st := sqlite.NewStore[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus](w.db, resource.KindSecretsSettings)
	s.Status.Conditions = []resource.Condition{{Type: "WorkloadAuditApplied", Status: resource.ConditionTrue, Reason: "Applied", Message: "the secrets store's audit is on", LastTransitionTime: time.Now()}}
	if _, err := st.Update(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	// The same setting again keeps what the reconciler said.
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPut, "/v1/secrets/settings", on, http.StatusOK), &s); err != nil {
		t.Fatal(err)
	}
	if c := auditCond(s); c.Reason != "Applied" {
		t.Fatalf("an unchanged setting reset the condition: %+v", c)
	}
	if err := json.Unmarshal(w.call(t, "tok-owner", http.MethodPut, "/v1/secrets/settings", map[string]any{"spec": map[string]any{}}, http.StatusOK), &s); err != nil {
		t.Fatal(err)
	}
	if s.Spec.WorkloadAudit {
		t.Fatal("a field left out isn't off")
	}
	if c := auditCond(s); c.Status != resource.ConditionUnknown || c.Reason != "Pending" || c.Message != "turning the secrets store's audit off" || len(s.Status.Conditions) != 1 {
		t.Fatalf("after turning it off: %+v", s.Status.Conditions)
	}
	var writes int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'SecretsSettings' AND actor = 'person:owner'`).Scan(&writes); err != nil {
		t.Fatal(err)
	}
	if writes != 3 {
		t.Fatalf("audited writes: %d, want 3", writes)
	}
	// Owned by something isn't the singleton.
	w.call(t, "tok-owner", http.MethodPut, "/v1/secrets/settings", map[string]any{
		"metadata": map[string]any{"ownerRefs": []any{map[string]any{"kind": "Project", "id": w.proj}}}, "spec": map[string]any{},
	}, http.StatusBadRequest)
}

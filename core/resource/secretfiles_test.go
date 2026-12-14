package resource_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

const fileSecretID = "0190d1c0-2222-7000-8000-000000000001"

func file(name, secret, key string) resource.SecretFile {
	return resource.SecretFile{Name: name, Secret: secret, Key: key}
}

// Spec 036: a secret-file list's own checks.
func TestValidateSecretFiles(t *testing.T) {
	many := make([]resource.SecretFile, resource.MaxSecretFiles+1)
	for i := range many {
		many[i] = file("f"+strings.Repeat("x", i), fileSecretID, "k")
	}
	tests := []struct {
		name  string
		files *resource.SecretFiles
		bad   string // part of the error, "" when valid
	}{
		{"nil", nil, ""},
		{"default path", &resource.SecretFiles{Files: []resource.SecretFile{file("tls.key", fileSecretID, "key")}}, ""},
		{"own path", &resource.SecretFiles{MountPath: "/app/secrets", Files: []resource.SecretFile{file("db_password", fileSecretID, "password")}}, ""},
		{"path only", &resource.SecretFiles{MountPath: "/app/secrets"}, ""},
		{"relative path", &resource.SecretFiles{MountPath: "app/secrets"}, "mountPath"},
		{"root", &resource.SecretFiles{MountPath: "/"}, "mountPath"},
		{"unclean path", &resource.SecretFiles{MountPath: "/app/../etc"}, "mountPath"},
		{"trailing slash", &resource.SecretFiles{MountPath: "/app/"}, "mountPath"},
		{"platform's tokens", &resource.SecretFiles{MountPath: "/var/run/secrets/serendip"}, "reserved"},
		{"platform's root", &resource.SecretFiles{MountPath: "/var/run/secrets"}, "reserved"},
		{"proc", &resource.SecretFiles{MountPath: "/proc/x"}, "reserved"},
		{"windows path", &resource.SecretFiles{MountPath: `/c:\x`}, "mountPath"},
		{"dotdot name", &resource.SecretFiles{Files: []resource.SecretFile{file("..data", fileSecretID, "k")}}, "name"},
		{"dot name", &resource.SecretFiles{Files: []resource.SecretFile{file(".env", fileSecretID, "k")}}, "name"},
		{"slash in name", &resource.SecretFiles{Files: []resource.SecretFile{file("a/b", fileSecretID, "k")}}, "name"},
		{"empty name", &resource.SecretFiles{Files: []resource.SecretFile{file("", fileSecretID, "k")}}, "name"},
		{"twice", &resource.SecretFiles{Files: []resource.SecretFile{file("a", fileSecretID, "k"), file("a", fileSecretID, "j")}}, "twice"},
		{"no secret", &resource.SecretFiles{Files: []resource.SecretFile{file("a", "", "k")}}, "secret"},
		{"no key", &resource.SecretFiles{Files: []resource.SecretFile{file("a", fileSecretID, "")}}, "key"},
		{"control key", &resource.SecretFiles{Files: []resource.SecretFile{file("a", fileSecretID, "k\n")}}, "key"},
		{"too many", &resource.SecretFiles{Files: many}, "at most"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := resource.ValidateSecretFiles("secretFiles", tc.files)
			if tc.bad == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if !errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), tc.bad) || !strings.Contains(err.Error(), "secretFiles") {
				t.Fatalf("err = %v, want a validation error naming secretFiles and %q", err, tc.bad)
			}
		})
	}
}

// Overrides replace or add files by name and may move the directory.
func TestMergeSecretFiles(t *testing.T) {
	a, b := "0190d1c0-2222-7000-8000-00000000000a", "0190d1c0-2222-7000-8000-00000000000b"
	comp := &resource.SecretFiles{Files: []resource.SecretFile{file("z", a, "k"), file("m", a, "k")}}
	over := &resource.SecretFiles{MountPath: "/app", Files: []resource.SecretFile{file("m", b, "j"), file("n", b, "k")}}

	got := resource.MergeSecretFiles(comp, over)
	if got.MountPath != "/app" {
		t.Errorf("mountPath = %q, want the override's", got.MountPath)
	}
	want := []resource.SecretFile{file("m", b, "j"), file("n", b, "k"), file("z", a, "k")}
	if len(got.Files) != len(want) {
		t.Fatalf("files = %v, want %v", got.Files, want)
	}
	for i := range want {
		if got.Files[i] != want[i] {
			t.Errorf("files[%d] = %v, want %v", i, got.Files[i], want[i])
		}
	}
	if d := resource.MergeSecretFiles(comp, nil); d.MountPath != resource.DefaultSecretFilesPath {
		t.Errorf("no path anywhere: %q, want the default", d.MountPath)
	}
	if d := resource.MergeSecretFiles(&resource.SecretFiles{MountPath: "/c", Files: comp.Files}, &resource.SecretFiles{}); d.MountPath != "/c" {
		t.Errorf("Component's path: %q", d.MountPath)
	}
	if resource.MergeSecretFiles(nil, nil) != nil || resource.MergeSecretFiles(&resource.SecretFiles{MountPath: "/x"}, nil) != nil {
		t.Error("no files should merge to nil")
	}
}

// File references become depends-on edges beside variables', once per
// Secret (spec 036 item 9).
func TestSecretFileEdges(t *testing.T) {
	a, b := "0190d1c0-2222-7000-8000-00000000000a", "0190d1c0-2222-7000-8000-00000000000b"
	spec := resource.DeploymentSpec{Component: "0190d1c0-2222-7000-8000-0000000000cc", Overrides: resource.DeploymentOverrides{
		SecretEnv:   []resource.ComponentSecretEnv{{Env: "A", Secret: a, Key: "k"}},
		SecretFiles: &resource.SecretFiles{Files: []resource.SecretFile{file("x", a, "k"), file("y", b, "k")}},
	}}
	secrets := map[string]int{}
	for _, r := range resource.DeploymentRelationships(spec) {
		if r.TargetKind == resource.KindSecret {
			secrets[r.TargetID]++
		}
	}
	if secrets[a] != 1 || secrets[b] != 1 || len(secrets) != 2 {
		t.Errorf("Secret edges = %v, want one each to a and b", secrets)
	}
	comp := resource.ComponentSpec{SecretFiles: &resource.SecretFiles{Files: []resource.SecretFile{file("y", b, "k")}}}
	found := false
	for _, r := range resource.ComponentRelationships(nil, comp) {
		found = found || (r.TargetKind == resource.KindSecret && r.TargetID == b)
	}
	if !found {
		t.Error("a Component's secret file has no edge to its Secret")
	}
}

func TestValidateDeploymentIdentity(t *testing.T) {
	base := resource.DeploymentSpec{Component: "0190d1c0-2222-7000-8000-0000000000cc"}
	for _, tc := range []struct {
		id   *resource.DeploymentIdentity
		ok   bool
		isOn bool
	}{
		{nil, true, false},
		{&resource.DeploymentIdentity{Type: resource.IdentityNone}, true, false},
		{&resource.DeploymentIdentity{Type: resource.IdentitySystemAssigned}, true, true},
		{&resource.DeploymentIdentity{Type: "UserAssigned"}, false, false},
		{&resource.DeploymentIdentity{Type: ""}, false, false},
	} {
		s := base
		s.Identity = tc.id
		err := resource.ValidateDeploymentSpec(s)
		if (err == nil) != tc.ok {
			t.Errorf("identity %+v: err = %v, want ok=%v", tc.id, err, tc.ok)
		}
		if s.IdentityOn() != tc.isOn {
			t.Errorf("identity %+v: IdentityOn = %v", tc.id, s.IdentityOn())
		}
	}
	s := base
	s.Overrides.SecretFiles = &resource.SecretFiles{MountPath: "relative"}
	if err := resource.ValidateDeploymentSpec(s); err == nil || !strings.Contains(err.Error(), "overrides.secretFiles") {
		t.Errorf("bad override files: err = %v", err)
	}
	c := resource.ComponentSpec{SecretFiles: &resource.SecretFiles{Files: []resource.SecretFile{file("..x", fileSecretID, "k")}}}
	if err := resource.ValidateComponentSecretEnv(c); err == nil || !strings.Contains(err.Error(), "secretFiles") {
		t.Errorf("bad Component files: err = %v", err)
	}
}

func TestWorkloadPrincipal(t *testing.T) {
	ok := resource.RoleAssignmentSpec{
		Principal:        resource.PrincipalRef{Type: resource.PrincipalWorkload, ID: "0190d1c0-1111-7000-8000-000000000001"},
		RoleDefinitionID: "0190d1c0-0000-7000-8000-000000000007",
		Scope:            resource.RootScope,
	}
	if err := resource.ValidateRoleAssignment(ok); err != nil {
		t.Errorf("workload principal: %v", err)
	}
	if !resource.ValidPrincipalType(resource.PrincipalWorkload) {
		t.Error("workload isn't a principal type")
	}
	sponsored := ok
	sponsored.Principal.Sponsor = &resource.PrincipalRef{Type: resource.PrincipalPerson, ID: "sub-alice"}
	if err := resource.ValidateRoleAssignment(sponsored); err == nil {
		t.Error("a workload with a sponsor was accepted")
	}
}

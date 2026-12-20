package resource_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

const gib = int64(1) << 30

func vol(name, path string, size int64) resource.ComponentVolume {
	return resource.ComponentVolume{Name: name, MountPath: path, SizeBytes: size}
}

func checkValidation(t *testing.T, err error, bad string) {
	t.Helper()
	if bad == "" {
		if err != nil {
			t.Fatalf("error = %v, want none", err)
		}
		return
	}
	if !errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), bad) {
		t.Fatalf("error = %v, want a validation error naming %q", err, bad)
	}
}

// Spec 032: a Component's declared volumes.
func TestValidateComponentVolumes(t *testing.T) {
	var most, many []resource.ComponentVolume
	for i := range resource.MaxComponentVolumes + 1 {
		v := vol(fmt.Sprintf("v%d", i), fmt.Sprintf("/v%d", i), gib)
		many = append(many, v)
		if i < resource.MaxComponentVolumes {
			most = append(most, v)
		}
	}
	files := func(path string) *resource.SecretFiles {
		return &resource.SecretFiles{MountPath: path, Files: []resource.SecretFile{file("a", fileSecretID, "k")}}
	}
	tests := []struct {
		name    string
		volumes []resource.ComponentVolume
		files   *resource.SecretFiles
		bad     string
	}{
		{"none", nil, files(""), ""},
		{"one", []resource.ComponentVolume{vol("data", "/data", gib)}, nil, ""},
		{"most allowed", most, nil, ""},
		{"too many", many, nil, "at most"},
		{"smallest", []resource.ComponentVolume{vol("data", "/data", resource.MinVolumeBytes)}, nil, ""},
		{"too small", []resource.ComponentVolume{vol("data", "/data", resource.MinVolumeBytes-1)}, nil, "sizeBytes"},
		{"negative", []resource.ComponentVolume{vol("data", "/data", -1)}, nil, "sizeBytes"},
		{"largest", []resource.ComponentVolume{vol("data", "/data", resource.MaxVolumeBytes)}, nil, ""},
		{"too large", []resource.ComponentVolume{vol("data", "/data", resource.MaxVolumeBytes+1)}, nil, "sizeBytes"},
		{"longest name", []resource.ComponentVolume{vol(strings.Repeat("a", 50), "/data", gib)}, nil, ""},
		{"long name", []resource.ComponentVolume{vol(strings.Repeat("a", 51), "/data", gib)}, nil, "name"},
		{"no name", []resource.ComponentVolume{vol("", "/data", gib)}, nil, "name"},
		{"upper case", []resource.ComponentVolume{vol("Data", "/data", gib)}, nil, "name"},
		{"trailing dash", []resource.ComponentVolume{vol("data-", "/data", gib)}, nil, "name"},
		{"name twice", []resource.ComponentVolume{vol("data", "/a", gib), vol("data", "/b", gib)}, nil, "twice"},
		{"no path", []resource.ComponentVolume{vol("data", "", gib)}, nil, "mountPath"},
		{"root", []resource.ComponentVolume{vol("data", "/", gib)}, nil, "mountPath"},
		{"relative", []resource.ComponentVolume{vol("data", "data", gib)}, nil, "mountPath"},
		{"unclean", []resource.ComponentVolume{vol("data", "/a/../b", gib)}, nil, "mountPath"},
		{"proc", []resource.ComponentVolume{vol("data", "/proc/x", gib)}, nil, "reserved"},
		{"sys", []resource.ComponentVolume{vol("data", "/sys", gib)}, nil, "reserved"},
		{"dev", []resource.ComponentVolume{vol("data", "/dev/shm", gib)}, nil, "reserved"},
		{"platform tokens", []resource.ComponentVolume{vol("data", "/var/run/secrets", gib)}, nil, "reserved"},
		{"same path", []resource.ComponentVolume{vol("a", "/data", gib), vol("b", "/data", gib)}, nil, "overlaps volume a"},
		{"inside", []resource.ComponentVolume{vol("a", "/data", gib), vol("b", "/data/b", gib)}, nil, "overlaps volume a"},
		{"around", []resource.ComponentVolume{vol("a", "/data/a", gib), vol("b", "/data", gib)}, nil, "overlaps volume a"},
		{"shared prefix only", []resource.ComponentVolume{vol("a", "/data", gib), vol("b", "/data2", gib)}, nil, ""},
		{"over the secret files", []resource.ComponentVolume{vol("a", "/etc/serendip", gib)}, files(""), "secret files"},
		{"inside the secret files", []resource.ComponentVolume{vol("a", "/app/s/a", gib)}, files("/app/s"), "secret files"},
		{"beside the secret files", []resource.ComponentVolume{vol("a", "/app/data", gib)}, files("/app/s"), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkValidation(t, resource.ValidateComponentVolumes(resource.ComponentSpec{Volumes: tc.volumes, SecretFiles: tc.files}), tc.bad)
		})
	}
}

// The overrides' own checks, run by ValidateDeploymentSpec.
func TestValidateDeploymentSpec_Volumes(t *testing.T) {
	many := make([]resource.VolumeOverride, resource.MaxComponentVolumes+1)
	tests := []struct {
		name string
		list []resource.VolumeOverride
		bad  string
	}{
		{"none", nil, ""},
		{"one", []resource.VolumeOverride{{Name: "data", SizeBytes: gib}}, ""},
		{"no name", []resource.VolumeOverride{{SizeBytes: gib}}, "name"},
		{"twice", []resource.VolumeOverride{{Name: "data", SizeBytes: gib}, {Name: "data", SizeBytes: gib}}, "twice"},
		{"no size", []resource.VolumeOverride{{Name: "data"}}, "sizeBytes"},
		{"storage alone", []resource.VolumeOverride{{Name: "data", Storage: resource.StorageReplicated}}, ""},
		{"unknown storage", []resource.VolumeOverride{{Name: "data", SizeBytes: gib, Storage: "fast"}}, "storage"},
		{"too many", many, "at most"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkValidation(t, resource.ValidateDeploymentSpec(resource.DeploymentSpec{Component: "c1", Overrides: resource.DeploymentOverrides{Volumes: tc.list}}), tc.bad)
		})
	}
}

// The overrides against their Component.
func TestValidateDeploymentVolumes(t *testing.T) {
	withVolume := resource.ComponentSpec{Volumes: []resource.ComponentVolume{vol("data", "/data", gib)}}
	replicas := func(n any) resource.DeploymentOverrides {
		return resource.DeploymentOverrides{Config: map[string]any{"replicas": n}}
	}
	tests := []struct {
		name string
		o    resource.DeploymentOverrides
		comp resource.ComponentSpec
		bad  string
	}{
		{"declared", resource.DeploymentOverrides{Volumes: []resource.VolumeOverride{{Name: "data", SizeBytes: gib}}}, withVolume, ""},
		{"undeclared", resource.DeploymentOverrides{Volumes: []resource.VolumeOverride{{Name: "logs", SizeBytes: gib}}}, withVolume, "declares no volume"},
		{"undeclared, none at all", resource.DeploymentOverrides{Volumes: []resource.VolumeOverride{{Name: "data", SizeBytes: gib}}}, resource.ComponentSpec{}, "declares no volume"},
		{"one replica", replicas(1.0), withVolume, ""},
		{"stopped", replicas(0), withVolume, ""},
		{"two", replicas(2.0), withVolume, "at most 1 replica"},
		{"two, int", replicas(2), withVolume, "at most 1 replica"},
		{"two, int64", replicas(int64(2)), withVolume, "at most 1 replica"},
		{"two, json number", replicas(json.Number("2")), withVolume, "at most 1 replica"},
		{"huge json number", replicas(json.Number("1e999")), withVolume, "at most 1 replica"},
		{"two without a volume", replicas(2.0), resource.ComponentSpec{}, ""},
		{"secret files moved onto it", resource.DeploymentOverrides{SecretFiles: &resource.SecretFiles{
			MountPath: "/data/s", Files: []resource.SecretFile{file("a", fileSecretID, "k")}}}, withVolume, "secret files"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := resource.ValidateDeploymentVolumes(tc.o, tc.comp)
			if err == nil {
				err = resource.ValidateVolumeReplicas(tc.o, tc.comp)
			}
			checkValidation(t, err, tc.bad)
		})
	}
}

// An Environment may choose the storage, the size, or both.
func TestMergeVolumes_Storage(t *testing.T) {
	declared := []resource.ComponentVolume{vol("data", "/data", gib)}
	got := resource.MergeVolumes(declared, []resource.VolumeOverride{{Name: "data", Storage: resource.StorageReplicated}})
	if got[0].SizeBytes != gib || !got[0].Storage.Replicated() {
		t.Errorf("storage alone = %+v", got[0])
	}
	declared[0].Storage = resource.StorageReplicated
	if got = resource.MergeVolumes(declared, []resource.VolumeOverride{{Name: "data", SizeBytes: 2 * gib}}); got[0].SizeBytes != 2*gib || !got[0].Storage.Replicated() {
		t.Errorf("size alone = %+v", got[0])
	}
	if got = resource.MergeVolumes(declared, []resource.VolumeOverride{{Name: "data", Storage: resource.StorageLocal}}); got[0].Storage.Replicated() {
		t.Errorf("back to local = %+v", got[0])
	}
}

func TestMergeVolumes(t *testing.T) {
	declared := []resource.ComponentVolume{vol("logs", "/logs", gib), vol("data", "/data", gib)}
	got := resource.MergeVolumes(declared, []resource.VolumeOverride{{Name: "data", SizeBytes: 5 * gib}})
	want := []resource.ComponentVolume{vol("data", "/data", 5*gib), vol("logs", "/logs", gib)}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("MergeVolumes = %v, want %v", got, want)
	}
	if declared[0].Name != "logs" || declared[1].SizeBytes != gib {
		t.Errorf("MergeVolumes changed the Component's own list: %v", declared)
	}
}

func TestValidateVolumeSpec(t *testing.T) {
	tests := []struct {
		name string
		spec resource.VolumeSpec
		bad  string
	}{
		{"made on its own, as spec 007", resource.VolumeSpec{SizeBytes: 1}, ""},
		{"a Component's", resource.VolumeSpec{SizeBytes: gib, Component: "c", Environment: "e", Name: "data"}, ""},
		{"no environment", resource.VolumeSpec{SizeBytes: gib, Component: "c", Name: "data"}, "needs its component"},
		{"no component", resource.VolumeSpec{SizeBytes: gib, Environment: "e", Name: "data"}, "needs its component"},
		{"name only", resource.VolumeSpec{SizeBytes: gib, Name: "data"}, "needs its component"},
		{"bad name", resource.VolumeSpec{SizeBytes: gib, Component: "c", Environment: "e", Name: "a/b"}, "needs its component"},
		{"a Component's, no size", resource.VolumeSpec{Component: "c", Environment: "e", Name: "data"}, "sizeBytes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { checkValidation(t, resource.ValidateVolumeSpec(tc.spec), tc.bad) })
	}
}

func TestNewComponentVolume(t *testing.T) {
	v := resource.NewComponentVolume(resource.Metadata{ID: "c1", Name: "web"}, "e1", vol("data", "/data", gib))
	if err := resource.Validate(v.Metadata); err != nil {
		t.Fatal(err)
	}
	if err := resource.ValidateVolumeSpec(v.Spec); err != nil {
		t.Fatal(err)
	}
	if v.Metadata.Name != "web-data" || resource.VolumeKey(v.Spec) != "c1/e1/data" {
		t.Errorf("name %q, key %q; want web-data and c1/e1/data", v.Metadata.Name, resource.VolumeKey(v.Spec))
	}
	if k := resource.VolumeKey(resource.VolumeSpec{SizeBytes: 1}); k != "" {
		t.Errorf("a Volume made on its own has the key %q, want none", k)
	}
}

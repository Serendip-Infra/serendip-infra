package openchoreo

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// The workflow is T001's, so these check the parts that broke or mattered
// in the spike rather than every field.
func TestClusterWorkflow_MatchesTheSpike(t *testing.T) {
	obj := clusterWorkflow()
	if obj.APIVersion != "openchoreo.dev/v1alpha1" || obj.Kind != "ClusterWorkflow" || obj.Metadata.Name != "serendip-dockerfile" || obj.Metadata.Namespace != "" {
		t.Errorf("envelope = %+v", obj)
	}
	spec := string(obj.Spec)
	for _, want := range []string{
		`"workflowPlaneRef":{"kind":"ClusterWorkflowPlane","name":"default"}`,
		`"ttlAfterCompletion":"1h"`,
		`{"name":"git-secret","value":"${metadata.workflowRunName}-git"}`,
		`"secret":{"optional":true,"secretName":"{{workflow.parameters.git-secret}}"}`,
		`"securityContext":{"privileged":true}`,
		`"pushRegistry":{"default":"registry.serendip-builds.svc.cluster.local:5000","type":"string"}`,
		`"pullRegistry":{"default":"localhost:5000","type":"string"}`,
		`"value":"{{steps.checkout.outputs.parameters.commit}}"`,
		`"image":"alpine/git:v2.52.0"`,
		`"image":"ghcr.io/openchoreo/podman-runner:v1.2"`,
	} {
		if !strings.Contains(spec, want) {
			t.Errorf("spec lacks %s", want)
		}
	}
	// No user namespaces on kind (RP-038), and no upstream steps.
	for _, unwanted := range []string{"hostUsers", "generate-workload", "ExternalSecret"} {
		if strings.Contains(spec, unwanted) {
			t.Errorf("spec has %s", unwanted)
		}
	}
}

func TestClusterWorkflow_OutputsAreOnTheirSteps(t *testing.T) {
	var spec struct {
		RunTemplate struct {
			Spec struct {
				Templates []struct {
					Name    string `json:"name"`
					Outputs struct {
						Parameters []struct {
							Name string `json:"name"`
						} `json:"parameters"`
					} `json:"outputs"`
				} `json:"templates"`
			} `json:"spec"`
		} `json:"runTemplate"`
	}
	if err := json.Unmarshal(clusterWorkflow().Spec, &spec); err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{}
	for _, tpl := range spec.RunTemplate.Spec.Templates {
		for _, p := range tpl.Outputs.Parameters {
			outputs[p.Name] = tpl.Name
		}
	}
	if outputs[CommitOutput] != CheckoutStep || outputs[CommittedOutput] != CheckoutStep || outputs[ImageOutput] != BuildPushStep || outputs[PortOutput] != BuildPushStep {
		t.Errorf("outputs = %v", outputs)
	}
}

// Argo would try to expand a literal "{{" in a script (T001 item 3).
func TestScripts_HaveNoArgoBraces(t *testing.T) {
	for name, s := range map[string]string{"checkout": checkoutScript, "build-push": buildPushScript} {
		if strings.Contains(s, "{{") || strings.Contains(s, "${") {
			t.Errorf("%s script has template braces", name)
		}
	}
}

// The console starts its log's "Store the image" at this line.
func TestBuildPushScript_SaysWhenItStores(t *testing.T) {
	if !strings.Contains(buildPushScript, "\necho \"storing the image\"\npodman push ") {
		t.Error("the line before the push changed")
	}
}

// The console reads these words (ui Builds.tsx): when there's no Dockerfile
// where it looked, it offers the folders that have one. The script itself
// runs here, up to where it would build.
func TestBuildPushScript_SaysWhereTheDockerfilesAre(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs the build's shell script")
	}
	for name, tt := range map[string]struct {
		path, dockerfile string
		want             []string
	}{
		"no Dockerfile there": {".", "Dockerfile", []string{"there's no Dockerfile in .", "found one in: api", "found one in: web/app"}},
		"no such folder":      {"wep", "Dockerfile", []string{"there's no folder wep", "found one in: api", "found one in: web/app"}},
		// The folder it's found from, not the one it's in.
		"a Dockerfile elsewhere": {"api", "deploy/Dockerfile", []string{"there's no deploy/Dockerfile in api", "found one in: web"}},
		"at the top":             {"api", "Top.Dockerfile", []string{"there's no Top.Dockerfile in api", "found one in: ."}},
		"nowhere":                {".", "Containerfile", []string{"there's no Containerfile in .", "there's no Containerfile anywhere in the repository"}},
	} {
		t.Run(name, func(t *testing.T) {
			src := t.TempDir()
			for _, f := range []string{
				"api/Dockerfile", "web/app/Dockerfile", "web/deploy/Dockerfile.old", "Top.Dockerfile",
				".git/Dockerfile", "with space/Dockerfile", "@scope/Dockerfile", "-n/Dockerfile", "x\n/etc/Dockerfile", "TopxDockerfile",
			} {
				write(t, filepath.Join(src, f))
			}
			if tt.dockerfile == "deploy/Dockerfile" {
				write(t, filepath.Join(src, "web/deploy/Dockerfile"))
			}
			if err := os.Symlink("/etc", filepath.Join(src, "out")); err != nil {
				t.Fatal(err)
			}
			_, script, ok := strings.Cut(buildPushScript, "SRC=\"$PUSH/$REPO_NAME:$TAG\"\n")
			if !ok {
				t.Fatal("the script's start changed")
			}
			cmd := exec.Command("sh", "-ec", strings.ReplaceAll(script, "/mnt/vol/src", src))
			cmd.Env = append(os.Environ(), "APP_PATH="+tt.path, "DOCKERFILE="+tt.dockerfile, "LC_ALL=C")
			out, err := cmd.CombinedOutput()
			if err == nil {
				t.Error("the step should fail")
			}
			if got := strings.Split(strings.TrimSpace(string(out)), "\n"); !slices.Equal(got, tt.want) {
				t.Errorf("said %q, want %q", got, tt.want)
			}
		})
	}
}

func write(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRegistryObjects(t *testing.T) {
	objs := registryObjects()
	if len(objs) != 3 || objs[0].Kind != "PersistentVolumeClaim" || objs[1].Kind != "Deployment" || objs[2].Kind != "Service" {
		t.Fatalf("objects = %v", objs)
	}
	dep := string(objs[1].Spec)
	for _, want := range []string{`"hostNetwork":true`, `"image":"registry:2.8.3"`, `"type":"Recreate"`, `"claimName":"serendip-registry"`} {
		if !strings.Contains(dep, want) {
			t.Errorf("deployment lacks %s", want)
		}
	}
	if strings.Contains(string(objs[0].Spec), "storageClassName") {
		t.Error("the PVC should take the default storage class")
	}
}

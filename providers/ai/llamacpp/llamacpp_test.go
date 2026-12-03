package llamacpp

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

func node(alloc map[string]string, labels map[string]string) kubernetes.Object {
	st, _ := json.Marshal(map[string]any{"allocatable": alloc})
	return kubernetes.Object{Metadata: kubernetes.ObjectMeta{Labels: labels}, Status: st}
}

func TestNodeHardware(t *testing.T) {
	for _, c := range []struct {
		name string
		obj  kubernetes.Object
		want Node
		tier ai.Tier
	}{
		{"the L480: no GPU", node(map[string]string{"memory": "7901236Ki", "cpu": "8"}, nil),
			Node{Hardware: ai.Hardware{MemoryBytes: 7901236 << 10, CPUMillis: 8000}}, ai.TierTooSmall},
		{"NVIDIA with GFD's memory label", node(map[string]string{"memory": "32Gi", "cpu": "3500m", "nvidia.com/gpu": "1"}, map[string]string{"nvidia.com/gpu.memory": "8192"}),
			Node{Hardware: ai.Hardware{MemoryBytes: 32 << 30, CPUMillis: 3500, GPUs: 1, GPUMemoryBytes: 8192 << 20}, Vendor: VendorNVIDIA}, ai.TierFitsUseful},
		{"NVIDIA, too little memory", node(map[string]string{"nvidia.com/gpu": "1"}, map[string]string{"nvidia.com/gpu.memory": "4096"}),
			Node{Hardware: ai.Hardware{GPUs: 1, GPUMemoryBytes: 4096 << 20}, Vendor: VendorNVIDIA}, ai.TierTooSmall},
		{"NVIDIA without GFD: memory unknown", node(map[string]string{"nvidia.com/gpu": "2"}, nil),
			Node{Hardware: ai.Hardware{GPUs: 2}, Vendor: VendorNVIDIA}, ai.TierTooSmall},
		{"AMD, current label", node(map[string]string{"amd.com/gpu": "1"}, map[string]string{"amd.com/gpu.vram": "16G"}),
			Node{Hardware: ai.Hardware{GPUs: 1, GPUMemoryBytes: 16 << 30}, Vendor: VendorAMD}, ai.TierFitsUseful},
		{"AMD, legacy label", node(map[string]string{"amd.com/gpu": "1"}, map[string]string{"beta.amd.com/gpu.vram.8G": "1"}),
			Node{Hardware: ai.Hardware{GPUs: 1, GPUMemoryBytes: 8 << 30}, Vendor: VendorAMD}, ai.TierFitsUseful},
		{"a GPU resource advertised as zero", node(map[string]string{"nvidia.com/gpu": "0"}, map[string]string{"nvidia.com/gpu.memory": "8192"}),
			Node{}, ai.TierTooSmall},
		{"garbage", node(map[string]string{"memory": "lots", "cpu": "-1", "nvidia.com/gpu": "x"}, nil), Node{}, ai.TierTooSmall},
	} {
		got := nodeHardware(c.obj)
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
		if tier := ai.TierFor(got.Hardware); tier != c.tier {
			t.Errorf("%s: tier %s, want %s", c.name, tier, c.tier)
		}
	}
}

func TestBest(t *testing.T) {
	cpu := Node{Hardware: ai.Hardware{MemoryBytes: 64 << 30}}
	small := Node{Hardware: ai.Hardware{MemoryBytes: 8 << 30, GPUs: 1, GPUMemoryBytes: 4 << 30}, Vendor: VendorNVIDIA}
	big := Node{Hardware: ai.Hardware{MemoryBytes: 8 << 30, GPUs: 1, GPUMemoryBytes: 12 << 30}, Vendor: VendorAMD}
	if got := Best([]Node{cpu, big, small}); got != big {
		t.Errorf("best %+v", got)
	}
	if got := Best([]Node{small, cpu}); got != small {
		t.Errorf("a GPU node wins over memory: %+v", got)
	}
	if got := Best(nil); got != (Node{}) {
		t.Errorf("no nodes: %+v", got)
	}
}

// The Deployment picks the image by vendor, asks for one GPU of it, and
// runs the server with the key from a file and the idle unload.
func TestDeployment(t *testing.T) {
	for _, c := range []struct {
		v     Vendor
		image string
		gpu   string
	}{{VendorNone, imageCPU, ""}, {VendorNVIDIA, imageCUDA, nvidiaResource}, {VendorAMD, imageROCm, amdResource}} {
		d := deployment(c.v, "")
		var spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Image     string   `json:"image"`
						Args      []string `json:"args"`
						Resources struct {
							Limits map[string]string `json:"limits"`
						} `json:"resources"`
					} `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
		}
		if err := json.Unmarshal(d.Spec, &spec); err != nil {
			t.Fatal(err)
		}
		ct := spec.Template.Spec.Containers[0]
		if ct.Image != c.image || !strings.Contains(ct.Image, "@sha256:") {
			t.Errorf("%q: image %s", c.v, ct.Image)
		}
		if c.gpu != "" && ct.Resources.Limits[c.gpu] != "1" {
			t.Errorf("%q: limits %v", c.v, ct.Resources.Limits)
		}
		if c.gpu == "" && (ct.Resources.Limits[nvidiaResource] != "" || ct.Resources.Limits[amdResource] != "") {
			t.Errorf("CPU build asks for a GPU: %v", ct.Resources.Limits)
		}
		for _, want := range []string{"--api-key-file", "--sleep-idle-seconds", "--no-mmproj"} {
			if !slices.Contains(ct.Args, want) {
				t.Errorf("args lack %s: %v", want, ct.Args)
			}
		}
	}
	var rc struct {
		Template struct {
			Spec struct {
				RuntimeClassName string `json:"runtimeClassName"`
			} `json:"spec"`
		} `json:"template"`
	}
	json.Unmarshal(deployment(VendorNVIDIA, "nvidia").Spec, &rc)
	if rc.Template.Spec.RuntimeClassName != "nvidia" {
		t.Errorf("runtime class %q", rc.Template.Spec.RuntimeClassName)
	}
	rc.Template.Spec.RuntimeClassName = ""
	json.Unmarshal(deployment(VendorNVIDIA, "").Spec, &rc)
	if rc.Template.Spec.RuntimeClassName != "" {
		t.Errorf("a missing runtime class named: %q", rc.Template.Spec.RuntimeClassName)
	}
	for _, v := range []Vendor{VendorNone, VendorNVIDIA, VendorAMD} {
		if got, ok := vendorOf(deployment(v, "")); !ok || got != v {
			t.Errorf("vendorOf(%q) = %q, %v", v, got, ok)
		}
	}
	if _, ok := vendorOf(kubernetes.Object{Spec: []byte(`{"template":{"spec":{"containers":[{"image":"someone/else"}]}}}`)}); ok {
		t.Error("a foreign image read as the package's")
	}
	if !strings.HasPrefix(BaseURL, "http://llama-server.serendip-llm.svc:"+strconv.Itoa(Port)+"/") {
		t.Errorf("base URL %s", BaseURL)
	}
}

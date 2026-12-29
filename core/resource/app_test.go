package resource

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateComponentImage(t *testing.T) {
	cases := []struct {
		image string
		ok    bool
	}{
		{"", true},
		{"nginx", true},
		{"nginx:1.27-alpine", true},
		{"registry.local:5000/team/app:v1", true},
		{"[fd00::1]:5000/app:v1", true},
		{"ghcr.io/a/b@sha256:0123abcd", true},
		{"app@sha256+b64u:abc", true},
		{"nginx\nevil", false},
		{"nginx:1 --privileged", false},
		{`{"$param":"x"}`, false},
		{"${name}", false},
		{"-nginx", false},
		{strings.Repeat("a", maxImageLen+1), false},
	}
	for _, tc := range cases {
		err := ValidateComponentImage(ComponentSpec{Image: tc.image})
		if (err == nil) != tc.ok {
			t.Errorf("%q: err = %v, want ok=%v", tc.image, err, tc.ok)
		}
		if err != nil && !errors.Is(err, ErrValidation) {
			t.Errorf("%q: err isn't a validation error", tc.image)
		}
	}
}

func TestValidateComponentPorts(t *testing.T) {
	cases := []struct {
		name  string
		ports []ComponentPort
		want  string
	}{
		{"valid", []ComponentPort{{Name: "http", Port: 80}, {Name: "grpc", Port: 65535}}, ""},
		{"not a DNS label", []ComponentPort{{Name: "HTTP_Main", Port: 80}}, "ports[0].name"},
		{"too long", []ComponentPort{{Name: strings.Repeat("a", 64), Port: 80}}, "ports[0].name"},
		{"zero", []ComponentPort{{Name: "http", Port: 0}}, "ports[0].port"},
		{"too big", []ComponentPort{{Name: "http", Port: 65536}}, "ports[0].port"},
		{"twice", []ComponentPort{{Name: "http", Port: 80}, {Name: "http", Port: 81}}, "ports[1].name"},
	}
	for _, tc := range cases {
		err := ValidateComponentPorts(ComponentSpec{Ports: tc.ports})
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: err = %v, want %s", tc.name, err, tc.want)
		}
	}
}

// Spec 035 T041: one port of a Component built from source may be the
// image's own.
func TestComponentPorts_TheImagesOwn(t *testing.T) {
	zero, eighty := ComponentPort{Name: "http", Expose: true}, ComponentPort{Name: "admin", Port: 80}
	source := &ComponentSource{Repository: "https://github.com/org/app"}
	for name, tc := range map[string]struct {
		spec ComponentSpec
		ok   bool
	}{
		"built from source": {ComponentSpec{Source: source, Ports: []ComponentPort{zero, eighty}}, true},
		"a ready image":     {ComponentSpec{Image: "nginx", Ports: []ComponentPort{zero}}, false},
		"two of them":       {ComponentSpec{Source: source, Ports: []ComponentPort{zero, {Name: "admin"}}}, false},
		"without a name":    {ComponentSpec{Source: source, Ports: []ComponentPort{{}}}, false},
	} {
		if err := ValidateComponentPorts(tc.spec); (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	c := Component{Spec: ComponentSpec{Source: source, Ports: []ComponentPort{zero, eighty}}}
	if got := RunPorts(c); got[0].Port != DefaultImagePort || got[1].Port != 80 {
		t.Errorf("an image that doesn't say: %+v", got)
	}
	c.Status.ImagePort = 3000
	if got := RunPorts(c); got[0].Port != 3000 || got[1].Port != 80 || c.Spec.Ports[0].Port != 0 {
		t.Errorf("an image that says 3000: %+v, and the spec %+v", got, c.Spec.Ports)
	}
}

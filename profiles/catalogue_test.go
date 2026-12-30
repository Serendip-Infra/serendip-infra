package profiles

import (
	"regexp"
	"testing"
)

func TestCatalogue_Valid(t *testing.T) {
	c, err := Catalogue()
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Capabilities) == 0 {
		t.Fatal("no capabilities")
	}
	for _, cc := range c.Capabilities {
		if cc.Title == "" || cc.Recommendation == "" || !cc.Required {
			t.Errorf("%s: needs a title and a recommendation, and is required", cc.Name)
		}
	}
}

func TestProfiles_ForNodes(t *testing.T) {
	ps, err := Profiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		n    int
		want string
	}{{1, "edge-1"}, {2, "edge-1"}, {3, "small-3"}, {4, "small-3"}, {5, "standard-5"}, {9, "standard-5"}} {
		if got := ForNodes(ps, tt.n).Name; got != tt.want {
			t.Errorf("%d machines: %s, want %s", tt.n, got, tt.want)
		}
	}
	for _, p := range ps {
		if len(p.Lacks) == 0 {
			t.Errorf("%s says nothing about what it lacks", p.Name)
		}
	}
}

// The setup wizard and the console show these texts: the numbers of
// Serendip's own documents mean nothing there.
func TestCatalogue_NamesNoInternalDocuments(t *testing.T) {
	if m := regexp.MustCompile(`(?i)\b(spec \d{3}|ADR \d{4}|RP-\d{3})`).Find(catalogueJSON); m != nil {
		t.Errorf("the catalogue names %q", m)
	}
}

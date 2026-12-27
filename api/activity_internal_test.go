package api

import (
	"os"
	"regexp"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// A kind added without deciding who may read its entries is readable only
// with "*" or "*/read" at "/", which is safe, and fails here.
func TestActivityRead_EveryKind(t *testing.T) {
	decl := regexp.MustCompile(`(?m)^\s*(?:const )?Kind\w+\s+Kind\s*=\s*"(\w+)"`)
	files, err := os.ReadDir("../core/resource")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		b, err := os.ReadFile("../core/resource/" + f.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range decl.FindAllSubmatch(b, -1) {
			n++
			kind := resource.Kind(m[1])
			_, path := actionPath(kind)
			_, own := activityReads[kind]
			if !path && !own && !privateKinds[kind] {
				t.Errorf("%s: no read permission for its activity (activityReads)", kind)
			}
		}
	}
	if n < 40 {
		t.Fatalf("found only %d kinds", n)
	}
}

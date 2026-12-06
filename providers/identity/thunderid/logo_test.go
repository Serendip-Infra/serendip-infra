package thunderid

import (
	"encoding/base64"
	"encoding/xml"
	"strings"
	"testing"
)

// ThunderID 1.0.1 takes a logoUrl of at most 2048 characters, and the
// sign-in page's CSP allows data: images (logo.go).
func TestLogoURL(t *testing.T) {
	const prefix = "data:image/svg+xml;base64,"
	if len(LogoURL) > 2048 || !strings.HasPrefix(LogoURL, prefix) {
		t.Fatalf("LogoURL: %d characters, prefix %.30q", len(LogoURL), LogoURL)
	}
	svg, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(LogoURL, prefix))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		XMLName xml.Name `xml:"svg"`
	}
	if err := xml.Unmarshal(svg, &doc); err != nil {
		t.Errorf("not well-formed SVG: %v", err)
	}
	for _, d := range []map[string]any{clientDocument(ConsoleRedirects{}), delegateClientDocument()} {
		if d["logoUrl"] != LogoURL {
			t.Errorf("%s has no logo", d["name"])
		}
	}
}

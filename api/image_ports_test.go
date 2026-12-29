package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/imageinfo"
	"github.com/serendip-infra/serendip-infra/core/policy"
)

// Reading an image's port makes Serendip connect to where its name says, so
// only who may create an app there can ask, and why it failed isn't told.
func TestImagePorts(t *testing.T) {
	var asked []string
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "projA")
		w.grant("tok-contrib", policy.ContributorRoleID, "projA")
	}, api.WithImagePorts(func(_ context.Context, image string) ([]int32, error) {
		asked = append(asked, image)
		switch image {
		case "web:1":
			return []int32{80, 8443}, nil
		case "quiet:1":
			return nil, nil
		case "gone:1":
			return nil, imageinfo.ErrNotFound
		case "Bad Name":
			return nil, imageinfo.ErrInvalid
		}
		return nil, fmt.Errorf("%w: %w", imageinfo.ErrUnreadable, errors.New("dial 10.0.0.7: private address"))
	}))
	path := func(project, image string) string {
		return "/v1/projects/" + w.id[project] + "/imagePorts?image=" + url.QueryEscape(image)
	}
	for _, token := range []string{"tok-reader", "tok-nobody"} {
		w.expect(token, http.MethodGet, path("projA", "web:1"), nil, http.StatusForbidden)
	}
	w.expect("tok-contrib", http.MethodGet, path("projB", "web:1"), nil, http.StatusForbidden)
	if len(asked) != 0 {
		t.Errorf("a refused caller made it ask for %v", asked)
	}
	for image, want := range map[string]string{
		"web:1":     `{"state":"read","ports":[80,8443]}`,
		"quiet:1":   `{"state":"read","ports":[]}`,
		"gone:1":    `{"state":"notFound","ports":[]}`,
		"private:1": `{"state":"unreadable","ports":[]}`,
	} {
		rec := w.do("tok-contrib", http.MethodGet, path("projA", image), nil)
		if got := strings.TrimSpace(rec.Body.String()); rec.Code != http.StatusOK || got != want || !json.Valid(rec.Body.Bytes()) {
			t.Errorf("%s: %d %s, want %s", image, rec.Code, got, want)
		}
	}
	w.expect("tok-contrib", http.MethodGet, path("projA", "Bad Name"), nil, http.StatusBadRequest)
}

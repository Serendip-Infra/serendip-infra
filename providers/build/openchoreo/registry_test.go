package openchoreo

import (
	"context"
	"net/http"
	"testing"
)

// ImageExists asks the registry through the API server's proxy: a tag it
// lists is there, a repository it doesn't know isn't, and a registry that
// doesn't answer is an error, never "gone" (spec 038 T014).
func TestImageExists(t *testing.T) {
	proxy := "/api/v1/namespaces/serendip-builds/services/registry:5000/proxy/v2/"
	up := true
	var asked []string
	client := newTestKubeClient(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch {
		case !up:
			http.Error(w, `{"kind":"Status","code":503}`, http.StatusServiceUnavailable)
		case r.URL.Path == proxy:
			w.Write([]byte(`{}`))
		case r.URL.Path == proxy+"serendip/cmp-a/tags/list":
			w.Write([]byte(`{"name":"serendip/cmp-a","tags":["0123456789ab","other"]}`))
		default:
			http.Error(w, `{"errors":[{"code":"NAME_UNKNOWN"}]}`, http.StatusNotFound)
		}
	})
	p := NewBuilds(client)
	ctx := context.Background()
	for _, c := range []struct {
		image string
		want  bool
	}{
		{"localhost:5000/serendip/cmp-a:0123456789ab", true},
		{"localhost:5000/serendip/cmp-a:fedcba987654", false},
		{"localhost:5000/serendip/cmp-b:0123456789ab", false},
		// Not the registry's: never in the cluster, so never lost.
		{"docker.io/library/nginx:1.27", true},
	} {
		got, err := p.ImageExists(ctx, c.image)
		if err != nil || got != c.want {
			t.Errorf("ImageExists(%s) = %v, %v; want %v", c.image, got, err, c.want)
		}
	}
	if _, err := p.ImageExists(ctx, "localhost:5000/serendip/cmp-a"); err == nil {
		t.Error("an image with no tag was looked for")
	}
	up = false
	if got, err := p.ImageExists(ctx, "localhost:5000/serendip/cmp-a:0123456789ab"); err == nil {
		t.Errorf("an unreachable registry = %v, nil; want an error", got)
	}
}

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/imageinfo"
)

// ImagePortsFunc reads which TCP ports an image says it listens on, from
// its registry, with core/imageinfo's errors.
type ImagePortsFunc func(ctx context.Context, image string) ([]int32, error)

// WithImagePorts lets a new app's port be read from its image (spec 035
// item 48). Without it every image is "unreadable".
func WithImagePorts(f ImagePortsFunc) ServerOption {
	return func(o *serverOptions) { o.imagePorts = f }
}

// GET /v1/projects/{id}/imagePorts?image=: for whoever may create an app
// there, since it makes Serendip ask a registry. Why an image couldn't be
// read isn't told apart: the answer would say what's behind an address.
type imagePortsHandler struct{ read ImagePortsFunc }

func (h *imagePortsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/projects/{id}/imagePorts", h.get)
}

type imagePortsAnswer struct {
	// State is "read", "notFound" or "unreadable".
	State string `json:"state"`
	// Ports are the image's TCP ports, lowest first; empty when it was
	// read and doesn't say, or wasn't read.
	Ports []int32 `json:"ports"`
}

func (h *imagePortsHandler) get(w http.ResponseWriter, r *http.Request) {
	out := imagePortsAnswer{State: "unreadable", Ports: []int32{}}
	if h.read != nil {
		ports, err := h.read(r.Context(), r.URL.Query().Get("image"))
		switch {
		case err == nil:
			out.State, out.Ports = "read", nonNil(ports)
		case errors.Is(err, imageinfo.ErrInvalid):
			WriteProblem(w, http.StatusBadRequest, "validation failed", "image: not an image name", audit.RequestIDFrom(r.Context()))
			return
		case errors.Is(err, imageinfo.ErrNotFound):
			out.State = "notFound"
		}
	}
	writeJSON(w, http.StatusOK, out)
}

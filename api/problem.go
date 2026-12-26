package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Problem is an RFC 7807 (application/problem+json) error response.
type Problem struct {
	Type     string `json:"type,omitempty"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"` // request ID
	// Errors lists every problem found, each naming its field
	// (specs/027-templates-and-scaffolder plan decision 4): an RFC 7807
	// extension member, which clients that don't know it ignore.
	Errors []resource.FieldError `json:"errors,omitempty"`
}

// WriteProblem writes an RFC 7807 problem+json response.
func WriteProblem(w http.ResponseWriter, status int, title, detail, requestID string) {
	writeProblemType(w, "", status, title, detail, requestID)
}

// ProblemNeedsApproval is the problem type of a request a role allows but
// that may only happen through an approval (spec 018: an agent's delete).
// Clients tell it apart from a plain 403 by this type.
const ProblemNeedsApproval = "urn:serendip:problem:needs-approval"

// ProblemNeedsClusterAccess is the problem type of a cluster read refused
// to an AI run for its access level (specs/029-ai-diagnosis plan decision
// 18): only a person can raise the level.
const ProblemNeedsClusterAccess = "urn:serendip:problem:needs-cluster-access"

func writeProblemType(w http.ResponseWriter, typ string, status int, title, detail, requestID string) {
	writeProblem(w, Problem{Type: typ, Title: title, Status: status, Detail: detail, Instance: requestID})
}

// writeFieldErrors writes a 400 listing every problem in errs.
func writeFieldErrors(w http.ResponseWriter, errs resource.FieldErrors, requestID string) {
	writeProblem(w, Problem{Title: "validation failed", Status: http.StatusBadRequest,
		Detail: errs.Error(), Instance: requestID, Errors: errs})
}

func writeProblem(w http.ResponseWriter, p Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// MapStoreError maps a core/store (or core/resource validation) error to
// an HTTP status and title. Checked in order: the three store sentinels,
// then resource.ErrValidation (added in this spec specifically so this
// mapping doesn't have to string-match error messages), then a 500
// default for anything unrecognized.
func MapStoreError(err error) (status int, title string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "resource not found"
	case errors.Is(err, store.ErrConflict):
		return http.StatusConflict, "resource version conflict"
	case errors.Is(err, store.ErrHasChildren):
		return http.StatusConflict, "resource has children"
	case errors.Is(err, store.ErrInUse):
		return http.StatusConflict, "resource in use"
	case errors.Is(err, store.ErrStale):
		return http.StatusConflict, "stale target"
	case errors.Is(err, store.ErrDuplicate):
		return http.StatusConflict, "already exists"
	case errors.Is(err, resource.ErrValidation):
		return http.StatusBadRequest, "validation failed"
	case errors.Is(err, reconcile.ErrForeignMaterial):
		// Something Serendip didn't make is in the way: retrying can't help.
		return http.StatusConflict, "already exists"
	case errors.Is(err, reconcile.ErrProviderNotReady):
		// The capability is still being set up in the background
		// (cmd/serendipd retries it); "try again", not a server fault.
		return http.StatusServiceUnavailable, "capability not ready"
	default:
		return http.StatusInternalServerError, "internal error"
	}
}

package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// AppAddress is the name an open port is reached at: one label under the
// domain the platform publishes apps on (spec 035 T040).
type AppAddress struct {
	Port  string // the ComponentPort's name
	Label string // "development-web-shop"
	// Former are the labels it had before, which still work.
	Former []string
}

// AddressBook keeps which Deployment has which name. A name is one
// Deployment's alone, the ones it had before too.
type AddressBook interface {
	// Of are the names the Deployment has, by port.
	Of(ctx context.Context, deploymentID string) (map[string]store.GivenAddress, error)
	// Take gives port the name label, unless another has it.
	Take(ctx context.Context, deploymentID, port, label string, withPort bool) (taken bool, err error)
	// Move gives the names port from has to port to, which has none.
	Move(ctx context.Context, deploymentID, from, to string) error
	// Free gives up every name the Deployment has.
	Free(ctx context.Context, deploymentID string) error
}

// FreeAddresses frees a removed Deployment's names once undeploy has
// stopped it. Not before: the platform would still serve it at a name
// another app could take.
func FreeAddresses(book AddressBook, undeploy CleanupFunc) CleanupFunc {
	return func(ctx context.Context, ref resource.ApprovalRef) error {
		if err := undeploy(ctx, ref); err != nil {
			return err
		}
		return book.Free(ctx, ref.ID)
	}
}

// UseAddresses gives each open port a name of its own. projects supplies
// the Project's name in it, and reserved says which labels are the
// platform's own form, never an app's.
func (r *DeploymentReconciler) UseAddresses(book AddressBook, projects store.Store[resource.ProjectSpec, resource.ProjectStatus], reserved func(label string) bool) *DeploymentReconciler {
	r.addresses, r.projects, r.reserved = book, projects, reserved
	return r
}

// appAddresses are the names of comp's open ports in env, given now if
// they have none, or if the environment, app or project was renamed since.
// The first open port gets the app's plain name, the others their own in
// it. A renamed port keeps its name: one that has none is given that of a
// port the app no longer has.
func (r *DeploymentReconciler) appAddresses(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment) ([]AppAddress, error) {
	if r.addresses == nil {
		return nil, nil
	}
	has, err := r.addresses.Of(ctx, d.Metadata.ID)
	if err != nil {
		return nil, err
	}
	var gone []string
	for port := range has {
		if !slices.ContainsFunc(comp.Spec.Ports, func(p resource.ComponentPort) bool { return p.Name == port }) {
			gone = append(gone, port)
		}
	}
	slices.Sort(gone)
	var out []AppAddress
	plain := len(has) == len(gone) // no port it still has, open or not, has the plain name
	for _, p := range comp.Spec.Ports {
		if !p.Expose {
			continue
		}
		at := has[p.Name]
		if at.Label == "" && len(gone) > 0 {
			if err := r.addresses.Move(ctx, d.Metadata.ID, gone[0], p.Name); err != nil {
				return nil, err
			}
			at, gone = has[gone[0]], gone[1:]
		}
		if at.Label == "" {
			at.WithPort = !plain
		}
		if at, err = r.nameAddress(ctx, comp.Metadata.Name, env, d.Metadata.ID, p.Name, at); err != nil {
			return nil, err
		}
		plain = false
		out = append(out, AppAddress{Port: p.Name, Label: at.Label, Former: at.Former})
	}
	return out, nil
}

// nameAddress is the port's address under <environment>-<app>-<project>, or,
// when another app has that, the same with letters of its own. A production
// environment isn't named in it, and an app named like its Project doesn't
// say it twice. at is what the port has now, which stays if it's already
// that, and else becomes a former one.
func (r *DeploymentReconciler) nameAddress(ctx context.Context, app string, env resource.Environment, deploymentID, port string, at store.GivenAddress) (store.GivenAddress, error) {
	var parts []string
	if !env.Spec.Production {
		parts = append(parts, env.Metadata.Name)
	}
	parts = append(parts, app)
	if at.WithPort {
		parts = append(parts, port)
	}
	project, err := r.projects.Get(ctx, ownerOf(env.Metadata, resource.KindProject))
	if errors.Is(err, store.ErrNotFound) && at.Label != "" {
		return at, nil // it's going too
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return at, err
	}
	if err == nil && project.Metadata.Name != app {
		parts = append(parts, project.Metadata.Name)
	}
	sum := sha256.Sum256([]byte(deploymentID + "/" + port))
	labels := []string{addressLabel(r.reserved, parts...), addressLabel(r.reserved, append(parts, hex.EncodeToString(sum[:4]))...)}
	if slices.Contains(labels, at.Label) {
		return at, nil
	}
	for _, label := range labels {
		ok, err := r.addresses.Take(ctx, deploymentID, port, label, at.WithPort)
		if err != nil {
			return at, err
		}
		if ok {
			has, err := r.addresses.Of(ctx, deploymentID)
			return has[port], err
		}
	}
	if at.Label != "" {
		return at, nil
	}
	return at, fmt.Errorf("no free address for port %q of Deployment %s", port, deploymentID)
}

const maxLabel = 63

var notInLabel = regexp.MustCompile(`[^a-z0-9]+`)

// addressLabel makes one DNS label of parts: lower case, letters, digits
// and single hyphens (so never an "xn--" name). It always has a hyphen in
// it, which keeps it off the platform's own names under the domain
// ("identity"), and never has a form reserved for the platform. One that's too long is cut and ends in letters of its own.
func addressLabel(reserved func(string) bool, parts ...string) string {
	label := strings.Trim(notInLabel.ReplaceAllString(strings.ToLower(strings.Join(parts, "-")), "-"), "-")
	if label == "" {
		label = "1" // nothing in the names a label may have
	}
	if reserved(label) || !strings.Contains(label, "-") {
		label = "app-" + label
	}
	if len(label) > maxLabel {
		sum := sha256.Sum256([]byte(label))
		label = strings.TrimRight(label[:maxLabel-9], "-") + "-" + hex.EncodeToString(sum[:4])
	}
	return label
}

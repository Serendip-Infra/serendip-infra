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
	Label string // "web-development"
}

// AddressBook keeps which Deployment has which name. A name is one
// Deployment's alone, and a port keeps the one it was given.
type AddressBook interface {
	// Of are the names the Deployment has, by port.
	Of(ctx context.Context, deploymentID string) (map[string]string, error)
	Take(ctx context.Context, deploymentID, port, label string) (taken bool, err error)
	// Move gives the name port from has to port to, which has none.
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
// the word that tells two apps of the same name apart.
func (r *DeploymentReconciler) UseAddresses(book AddressBook, projects store.Store[resource.ProjectSpec, resource.ProjectStatus]) *DeploymentReconciler {
	r.addresses, r.projects = book, projects
	return r
}

// appAddresses are the names of comp's open ports in env, given now if
// they have none. The first open port gets the app's plain name, the
// others their own in it. A renamed port keeps its name: one that has none
// is given that of a port the app no longer has.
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
	first := true
	for _, p := range comp.Spec.Ports {
		if !p.Expose {
			continue
		}
		app := comp.Metadata.Name
		if !first {
			app += "-" + p.Name
		}
		first = false
		label := has[p.Name]
		if label == "" && len(gone) > 0 {
			if err := r.addresses.Move(ctx, d.Metadata.ID, gone[0], p.Name); err != nil {
				return nil, err
			}
			label, gone = has[gone[0]], gone[1:]
		}
		if label == "" {
			if label, err = r.takeAddress(ctx, app, env, d.Metadata.ID, p.Name); err != nil {
				return nil, err
			}
		}
		out = append(out, AppAddress{Port: p.Name, Label: label})
	}
	return out, nil
}

// takeAddress takes the first free of <app>-<environment>, the same with
// the Project's name, and the same with letters of its own.
func (r *DeploymentReconciler) takeAddress(ctx context.Context, app string, env resource.Environment, deploymentID, port string) (string, error) {
	try := func(parts ...string) (string, error) {
		label := addressLabel(parts...)
		ok, err := r.addresses.Take(ctx, deploymentID, port, label)
		if err != nil || !ok {
			return "", err
		}
		return label, nil
	}
	if label, err := try(app, env.Metadata.Name); err != nil || label != "" {
		return label, err
	}
	project, err := r.projects.Get(ctx, ownerOf(env.Metadata, resource.KindProject))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if err == nil {
		if label, err := try(app, env.Metadata.Name, project.Metadata.Name); err != nil || label != "" {
			return label, err
		}
	}
	sum := sha256.Sum256([]byte(deploymentID + "/" + port))
	label, err := try(app, env.Metadata.Name, hex.EncodeToString(sum[:4]))
	if err == nil && label == "" {
		err = fmt.Errorf("no free address for port %q of Deployment %s", port, deploymentID)
	}
	return label, err
}

const maxLabel = 63

var (
	notInLabel = regexp.MustCompile(`[^a-z0-9]+`)
	// platformLabel is the form of the platform's own host names, one per
	// Environment, which every install before spec 035 T040 has in use.
	platformLabel = regexp.MustCompile(`^env-[0-9a-f]{10}-`)
)

// addressLabel makes one DNS label of parts: lower case, letters, digits
// and single hyphens (so never an "xn--" name). It always has a hyphen in
// it, which keeps it off the platform's own names under the domain
// ("identity"). One that's too long is cut and ends in letters of its own.
func addressLabel(parts ...string) string {
	label := strings.Trim(notInLabel.ReplaceAllString(strings.ToLower(strings.Join(parts, "-")), "-"), "-")
	if label == "" {
		label = "1" // nothing in the names a label may have
	}
	if platformLabel.MatchString(label) || !strings.Contains(label, "-") {
		label = "app-" + label
	}
	if len(label) > maxLabel {
		sum := sha256.Sum256([]byte(label))
		label = strings.TrimRight(label[:maxLabel-9], "-") + "-" + hex.EncodeToString(sum[:4])
	}
	return label
}

package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// PackageHandler serves GET /v1/packages: the optional packages this
// server offers (specs/020 plan decision 5), and whether each is
// available in this build. Installing one is creating a ProviderInstance
// that names it; removing it is deleting that, through an Approval.
type PackageHandler struct {
	catalogue reconcile.Catalogue
	// instances says which packages are installed, for their disk use and
	// settings; a settings change is written to the package's instance.
	instances store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus]
	// db reads packages' users (spec 036).
	db *sql.DB
}

// usageTimeout bounds reading one package's disk use. The installer caps
// its own reads (one per 30 s, specs/023-observability plan decision 8).
const usageTimeout = 5 * time.Second

func (h *PackageHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/packages", h.List)
	mux.HandleFunc("GET /v1/packages/{name}", h.Get)
	mux.HandleFunc("PUT /v1/packages/{name}", h.Update)
}

// packageView is a package as GET /v1/packages lists it, with its
// measured cost (requirements, null while it's not measured) and what
// removing it loses (spec 022 plan decisions 4 and 12).
type packageView struct {
	reconcile.Package
	// Available is whether this build has the package's installer.
	Available bool `json:"available"`
	// Installable is whether it can be installed now; NotInstallable says
	// why not, such as its cost not being measured yet.
	Installable    bool   `json:"installable"`
	NotInstallable string `json:"notInstallable,omitempty"`
	// Usage is an installed package's current disk use, for one that
	// keeps data; UsageError says it couldn't be read, without the
	// backend's own words.
	Usage      *reconcile.DiskUsage `json:"usage,omitempty"`
	UsageError string               `json:"usageError,omitempty"`
	// Storage is what a package that keeps apps' volumes can hold, after
	// replication, or would if it were installed (spec 032 plan decision
	// 14). StorageError says it couldn't be read.
	Storage      *reconcile.StorageSpace `json:"storage,omitempty"`
	StorageError string                  `json:"storageError,omitempty"`
	// Users is what uses the package now, for a package whose removal
	// waits for its users (spec 036 plan decision 6: the secret-files
	// package's Deployments with secret files); [] when there are none.
	Users *[]reconcile.PackageUser `json:"users,omitempty"`
	// Settings, for a package that takes settings, are those in effect:
	// the installed package's, with its defaults filled in, or the
	// defaults an install without any gets. PUT /v1/packages/{name}
	// changes them.
	Settings json.RawMessage `json:"settings,omitempty"`
}

func (h *PackageHandler) List(w http.ResponseWriter, r *http.Request) {
	installed, err := h.installed(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	out := []packageView{}
	for _, p := range h.catalogue {
		v, err := h.view(r, p, installed)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b packageView) int { return strings.Compare(a.Provider, b.Provider) })
	writeJSON(w, http.StatusOK, map[string]any{"packages": out})
}

// Get is one package, as List shows it.
func (h *PackageHandler) Get(w http.ResponseWriter, r *http.Request) {
	p, ok := h.catalogue[r.PathValue("name")]
	if !ok {
		noPackage(w, r)
		return
	}
	installed, err := h.installed(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	v, err := h.view(r, p, installed)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// view is p as the list shows it.
func (h *PackageHandler) view(r *http.Request, p reconcile.Package, installed map[string]resource.ProviderInstance) (packageView, error) {
	ctx := r.Context()
	v := packageView{Package: p, Available: p.Installer != nil, Installable: true}
	if err := p.Offered(ctx); err != nil {
		v.Installable, v.NotInstallable = false, err.Error()
	}
	inst, isInstalled := installed[p.Provider]
	if u, ok := p.Installer.(reconcile.PackageUsage); ok && isInstalled {
		v.Usage, v.UsageError = readUsage(r, p.Provider, u)
	}
	if s, ok := p.Installer.(reconcile.PackageSpace); ok {
		v.Storage, v.StorageError = readSpace(r, p.Provider, s)
	}
	if p.Users != nil && h.db != nil {
		users, err := p.Users(ctx, h.db)
		if err != nil {
			return packageView{}, err
		}
		if users == nil {
			users = []reconcile.PackageUser{}
		}
		v.Users = &users
	}
	if p.Installer != nil {
		settings, err := p.EffectiveSettings(inst.Spec.Settings)
		if err != nil {
			// Written past the API: the instance's own Ready condition
			// says so (InvalidSpec); the list still answers.
			log.Printf("api: %s %s: package %s's stored settings are invalid (request %s): %v", r.Method, r.URL.Path, p.Provider, audit.RequestIDFrom(ctx), err)
		}
		v.Settings = settings
	}
	return v, nil
}

// noPackage is the answer for a package this server doesn't offer.
func noPackage(w http.ResponseWriter, r *http.Request) {
	WriteProblem(w, http.StatusNotFound, "resource not found", fmt.Sprintf("no package named %q; GET /v1/packages lists them", r.PathValue("name")), audit.RequestIDFrom(r.Context()))
}

// packageUpdate is PUT /v1/packages/{name}'s body: the package's
// settings, all of them ({} or null for its defaults).
type packageUpdate struct {
	Settings json.RawMessage `json:"settings"`
}

// Update replaces an installed package's settings (spec 036 plan decision
// 6), on its ProviderInstance: the reconciler then applies them again.
// It's a write of that ProviderInstance, so the store audits it, and it's
// authorized as installing a package is.
func (h *PackageHandler) Update(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, ok := h.catalogue[r.PathValue("name")]
	if !ok {
		noPackage(w, r)
		return
	}
	var body packageUpdate
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if !decoded(w, r, dec.Decode(&body)) {
		return
	}
	if body.Settings == nil {
		// Left out, rather than null: a typo mustn't reset everything.
		writeStoreErr(w, r, fmt.Errorf("%w: settings: required; {} restores the defaults", resource.ErrValidation))
		return
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, body.Settings); err != nil {
		decoded(w, r, err)
		return
	}
	switch compact.String() {
	case "null", "{}":
		body.Settings = nil
	default:
		body.Settings = compact.Bytes()
	}
	installed, err := h.installed(ctx)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	inst, ok := installed[p.Provider]
	if !ok {
		conflict(w, r, fmt.Sprintf("package %s isn't installed: install it by creating a ProviderInstance naming it, with its settings in spec.settings", p.Provider))
		return
	}
	unchanged := bytes.Equal(inst.Spec.Settings, body.Settings)
	inst.Spec.Settings = body.Settings
	if err := h.catalogue.Validate(inst.Spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if !unchanged {
		if inst, err = h.instances.Update(ctx, inst); err != nil {
			writeStoreErr(w, r, err)
			return
		}
	}
	installed[p.Provider] = inst
	v, err := h.view(r, p, installed)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// platformWide refuses an owner on a ProviderInstance: a package is
// installed for the whole platform, and an owner would let roles at that
// owner reach it (T016 security review).
func platformWide(m resource.Metadata) error {
	if len(m.OwnerRefs) > 0 {
		return fmt.Errorf("%w: metadata.ownerRefs: a package is installed platform-wide and has no owner", resource.ErrValidation)
	}
	return nil
}

// packageValidator checks a ProviderInstance names a package this server
// offers, and that its capability has no other instance: one package per
// optional capability. Two simultaneous installs could both pass the
// check; the store's unique key then refuses the second with 409
// (RP-033). The check stays for its clearer message.
func packageValidator(c reconcile.Catalogue, s store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus]) func(ctx context.Context, id string, spec resource.ProviderInstanceSpec) error {
	return func(ctx context.Context, id string, spec resource.ProviderInstanceSpec) error {
		if err := c.Validate(spec); err != nil {
			return err
		}
		if id == "" {
			// A new install must fit the hardware; one already installed
			// stays when it stops fitting.
			if err := c[spec.ProviderID].Offered(ctx); err != nil {
				return fmt.Errorf("%w: providerId: %v", resource.ErrValidation, err)
			}
		} else {
			// Which package an instance installs is fixed: changing it
			// would leave the old one installed.
			current, err := s.Get(ctx, id)
			if err != nil {
				return err
			}
			if current.Spec.ProviderID != spec.ProviderID || current.Spec.CapabilityID != spec.CapabilityID {
				return fmt.Errorf("%w: providerId and capabilityId can't change: remove this package and install the other", resource.ErrValidation)
			}
		}
		all, err := s.List(ctx, store.ListOptions{})
		if err != nil {
			return err
		}
		for _, other := range all {
			if other.Metadata.ID != id && other.Spec.CapabilityID == spec.CapabilityID {
				return fmt.Errorf("%w: capabilityId: %s already has a package (ProviderInstance %s); remove it first", store.ErrDuplicate, spec.CapabilityID, other.Metadata.ID)
			}
		}
		return nil
	}
}

// installed is each provider's ProviderInstance: the oldest, should two
// exist (RP-033), as the reconciler installs only that one.
func (h *PackageHandler) installed(ctx context.Context) (map[string]resource.ProviderInstance, error) {
	out := map[string]resource.ProviderInstance{}
	if h.instances == nil {
		return out, nil
	}
	all, err := h.instances.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	for _, i := range all {
		cur, ok := out[i.Spec.ProviderID]
		if !ok || i.Metadata.CreatedAt.Before(cur.Metadata.CreatedAt) ||
			(i.Metadata.CreatedAt.Equal(cur.Metadata.CreatedAt) && i.Metadata.ID < cur.Metadata.ID) {
			out[i.Spec.ProviderID] = i
		}
	}
	return out, nil
}

// readSpace reads what a storage package can hold, like readUsage.
func readSpace(r *http.Request, name string, p reconcile.PackageSpace) (*reconcile.StorageSpace, string) {
	ctx, cancel := context.WithTimeout(r.Context(), usageTimeout)
	defer cancel()
	s, err := p.Space(ctx)
	if err != nil {
		log.Printf("api: %s %s: %s's space (request %s): %v", r.Method, r.URL.Path, name, audit.RequestIDFrom(r.Context()), err)
		return nil, "its space couldn't be read now"
	}
	return &s, ""
}

// readUsage reads one package's disk use. A failure is logged and said in
// general terms: the error can name the backend's internals.
func readUsage(r *http.Request, name string, u reconcile.PackageUsage) (*reconcile.DiskUsage, string) {
	ctx, cancel := context.WithTimeout(r.Context(), usageTimeout)
	defer cancel()
	du, err := u.Usage(ctx)
	if err != nil {
		log.Printf("api: %s %s: %s's disk use (request %s): %v", r.Method, r.URL.Path, name, audit.RequestIDFrom(r.Context()), err)
		return nil, "its disk use couldn't be read now; it may still be starting"
	}
	return &du, ""
}

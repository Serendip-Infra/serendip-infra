package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// After a restore from a platform backup, an image built from source may
// not have come back: it was in the old cluster's registry (spec 038 plan
// decision 11, open question 4). At the resume each source Component that
// runs is listed (PlanRestoredImages). The Component's reconciler then asks
// the build capability whether its image is there, and if it isn't, starts
// a Build of the same commit: the tag is made from the commit, so the
// release is used again. Until the image is there the Component's apps
// aren't started: a pull of a missing image backs off, and T001's app came
// back 240 s after its image did.

// ImageChecker is the optional part of a BuildProvider that says whether a
// built image is in the registry its builds push to. Without it every
// listed image is taken as gone, and built again.
type ImageChecker interface {
	// ImageExists reports whether image is there. An error means it
	// couldn't be asked, such as while the registry starts.
	ImageExists(ctx context.Context, image string) (bool, error)
}

// RestoredImageStore keeps the resumed restore's Images.
type RestoredImageStore interface {
	// RestoredImages answers none before the resume, or for an install
	// never restored.
	RestoredImages(ctx context.Context) ([]resource.RestoreImage, error)
	SaveRestoredImage(ctx context.Context, img resource.RestoreImage) error
}

// Reasons on a source Component's Built Condition after a restore.
const (
	// ReasonRebuildingAfterRestore: its image didn't come back, and is
	// being built again.
	ReasonRebuildingAfterRestore = "RebuildingAfterRestore"
	// ReasonImageLost: its image didn't come back, and couldn't be built
	// again.
	ReasonImageLost = "ImageLostInRestore"
	// ReasonCheckingImage: whether its image came back isn't known yet.
	ReasonCheckingImage = "CheckingImage"
)

// RestoredImages is what the Component and Deployment reconcilers know of
// the images after a restore, read once from the store and kept in memory.
// mu guards it whoever calls; only the Component's reconciler writes. An
// install never restored reads nothing more after the first look.
type RestoredImages struct {
	store RestoredImageStore
	mu    sync.Mutex
	// byComp is nil until read; read, it holds only the unsettled ones.
	byComp map[string]resource.RestoreImage
}

// NewRestoredImages reads s when first asked.
func NewRestoredImages(s RestoredImageStore) *RestoredImages {
	return &RestoredImages{store: s}
}

// entry is comp's unsettled image, if it has one.
func (ri *RestoredImages) entry(ctx context.Context, comp string) (resource.RestoreImage, bool, error) {
	if ri == nil {
		return resource.RestoreImage{}, false, nil
	}
	ri.mu.Lock()
	defer ri.mu.Unlock()
	if err := ri.load(ctx); err != nil {
		return resource.RestoreImage{}, false, err
	}
	img, ok := ri.byComp[comp]
	return img, ok, nil
}

// load reads the store once. Call it holding mu.
func (ri *RestoredImages) load(ctx context.Context) error {
	if ri.byComp != nil {
		return nil
	}
	all, err := ri.store.RestoredImages(ctx)
	if err != nil {
		return fmt.Errorf("read the images to look for after a restore: %w", err)
	}
	ri.byComp = map[string]resource.RestoreImage{}
	for _, img := range all {
		if !img.State.Settled() {
			ri.byComp[img.Component] = img
		}
	}
	return nil
}

// save writes img, then keeps it in memory unless it's settled.
func (ri *RestoredImages) save(ctx context.Context, img resource.RestoreImage) error {
	ri.mu.Lock()
	defer ri.mu.Unlock()
	if err := ri.load(ctx); err != nil {
		return err
	}
	if err := ri.store.SaveRestoredImage(ctx, img); err != nil {
		return fmt.Errorf("save component %s's image after a restore: %w", img.Component, err)
	}
	if img.State.Settled() {
		delete(ri.byComp, img.Component)
	} else {
		ri.byComp[img.Component] = img
	}
	return nil
}

// Held reports whether comp's apps wait for its image, and why. It reads
// only memory, once the store was read.
func (ri *RestoredImages) Held(ctx context.Context, comp string) (string, bool, error) {
	img, ok, err := ri.entry(ctx, comp)
	if err != nil || !ok {
		return "", false, err
	}
	return heldMessage(img), true, nil
}

func heldMessage(img resource.RestoreImage) string {
	switch img.State {
	case resource.ImageRebuilding:
		return fmt.Sprintf("its image didn't come back with the restore, and build %s makes it again", img.Build)
	case resource.ImageLost:
		return img.Message
	}
	if img.Message != "" {
		return img.Message
	}
	return "looking for its image, which may not have come back with the restore"
}

// PlanRestoredImages lists, for a resume at at, each source Component
// with a Deployment, the image it runs and the commit that image was built
// from.
func PlanRestoredImages(ctx context.Context, at time.Time,
	comps store.Store[resource.ComponentSpec, resource.ComponentStatus],
	deployments store.Store[resource.DeploymentSpec, resource.DeploymentStatus],
	builds store.Store[resource.BuildSpec, resource.BuildStatus],
) ([]resource.RestoreImage, error) {
	all, err := comps.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list components: %w", err)
	}
	source := map[string]resource.Component{}
	for _, c := range all {
		if c.Spec.Source != nil && c.Status.Image != "" {
			source[c.Metadata.ID] = c
		}
	}
	if len(source) == 0 {
		return nil, nil
	}
	ds, err := deployments.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	var out []resource.RestoreImage
	seen := map[string]bool{}
	for _, d := range ds {
		c, ok := source[d.Spec.Component]
		if !ok || seen[c.Metadata.ID] {
			continue
		}
		seen[c.Metadata.ID] = true
		img := resource.RestoreImage{Component: c.Metadata.ID, Image: c.Status.Image, State: resource.ImageChecking, Since: at.UTC()}
		bs, err := builds.List(ctx, store.ListOptions{OwnerID: c.Metadata.ID})
		if err != nil {
			return nil, fmt.Errorf("list component %s's builds: %w", c.Metadata.ID, err)
		}
		// The newest that made this image: an older one at another commit
		// can't have made the same tag.
		var made []resource.Build
		for _, b := range bs {
			if b.Status.Phase == resource.BuildSucceeded && b.Status.Image == img.Image && commitID.MatchString(b.Status.Commit) {
				made = append(made, b)
			}
		}
		if b := newestSucceeded(made); b != nil {
			img.Commit = b.Status.Commit
		}
		out = append(out, img)
	}
	slices.SortFunc(out, func(a, b resource.RestoreImage) int { return cmp.Compare(a.Component, b.Component) })
	return out, nil
}

// UseRestoredImages has a source Component that ran before a restore
// wait for its image, and build it again if it's gone. ri is shared with
// the Deployment reconciler.
func (r *ComponentReconciler) UseRestoredImages(ri *RestoredImages) *ComponentReconciler {
	r.restoredImages = ri
	return r
}

// UseRestoredImages holds a Deployment whose Component's image may not
// have come back with a restore.
func (r *DeploymentReconciler) UseRestoredImages(ri *RestoredImages) *DeploymentReconciler {
	r.restoredImages = ri
	return r
}

// restoredImage takes comp's image after a restore one step on, and holds
// st's image while it isn't there. all are comp's Builds.
func (r *ComponentReconciler) restoredImage(ctx context.Context, comp resource.Component, all []resource.Build, st *sourceState) error {
	img, ok, err := r.restoredImages.entry(ctx, comp.Metadata.ID)
	if err != nil || !ok {
		return err
	}
	next, err := r.imageStep(ctx, comp, all, img)
	if err != nil {
		return err
	}
	if next != img {
		if err := r.restoredImages.save(ctx, next); err != nil {
			return err
		}
	}
	if next.State.Settled() {
		return nil
	}
	reason := ReasonCheckingImage
	switch next.State {
	case resource.ImageRebuilding:
		reason = ReasonRebuildingAfterRestore
	case resource.ImageLost:
		reason = ReasonImageLost
	}
	st.image, st.waiting = "", heldMessage(next)
	c := keepTransitionTime(comp.Status.Conditions, resource.Condition{
		Type: conditionBuilt, Status: resource.ConditionFalse, Reason: reason, Message: st.waiting, LastTransitionTime: r.now().UTC(),
	})
	st.built = &c
	return nil
}

// imageStep is img's next state.
func (r *ComponentReconciler) imageStep(ctx context.Context, comp resource.Component, all []resource.Build, img resource.RestoreImage) (resource.RestoreImage, error) {
	// A Build that succeeded since the resume, whoever started it, settles
	// it: of the same commit, or a later one (auto-build), whose image the
	// Component then runs instead. Either is in the registry.
	for _, b := range all {
		if b.Status.Phase == resource.BuildSucceeded && b.Status.Image != "" && (b.Metadata.ID == img.Build || b.Metadata.CreatedAt.After(img.Since)) {
			img.State, img.Message = resource.ImageRebuilt, "build "+b.Metadata.ID+" made the image again"
			return img, nil
		}
	}
	if img.Build != "" {
		i := slices.IndexFunc(all, func(b resource.Build) bool { return b.Metadata.ID == img.Build })
		if i >= 0 && !all[i].Status.Phase.Done() {
			img.State, img.Message = resource.ImageRebuilding, ""
			return img, nil
		}
		why := "it was removed"
		if i >= 0 {
			why = string(all[i].Status.Phase)
			if c := findCondition(all[i].Status.Conditions, conditionReady); c != nil && c.Message != "" {
				why += ": " + c.Message
			}
		}
		img.State, img.Message = resource.ImageLost, fmt.Sprintf("its image didn't come back with the restore, and build %s of %s at commit %s didn't make it again (%s); its source may be gone: start a new build",
			img.Build, sourceName(comp), img.Commit, why)
		return img, nil
	}
	if img.State == resource.ImageLost {
		return img, nil
	}
	exists := false
	if checker, ok := r.buildProvider.(ImageChecker); ok {
		var err error
		if exists, err = checker.ImageExists(ctx, img.Image); err != nil {
			// Asked again at the next pass; meanwhile the apps wait.
			if errors.Is(err, ErrProviderNotReady) {
				return img, nil
			}
			// Logged once, when it starts failing: the Built Condition
			// says so meanwhile.
			const cannotAsk = "the registry can't be asked whether its image came back with the restore; asking again"
			if img.Message != cannotAsk {
				log.Printf("reconcile: component %s: look for its image after the restore: %v", comp.Metadata.ID, err)
			}
			img.Message = cannotAsk
			return img, nil
		}
	}
	if exists {
		img.State, img.Message = resource.ImagePresent, "the image came back with the restore"
		return img, nil
	}
	if img.Commit == "" {
		img.State, img.Message = resource.ImageLost, fmt.Sprintf("its image didn't come back with the restore, and no build of it is known, so it can't be built again from %s: start a new build", sourceName(comp))
		return img, nil
	}
	b, err := r.builds.Create(audit.WithActor(ctx, AutoBuildActor), resource.Build{
		Metadata: resource.Metadata{Name: "rebuild-after-restore-" + img.Commit[:12], Kind: resource.KindBuild,
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: comp.Metadata.ID}}},
		Spec: resource.BuildSpec{Commit: img.Commit},
	})
	if err != nil && !errors.Is(err, store.ErrDuplicate) {
		return img, fmt.Errorf("build %s's image again after the restore: %w", comp.Metadata.ID, err)
	}
	if err != nil {
		// Made by a pass whose save was lost: it's the one with that name.
		// all holds every Build of the Component, as listed this pass.
		i := slices.IndexFunc(all, func(o resource.Build) bool {
			return o.Metadata.Name == "rebuild-after-restore-"+img.Commit[:12] && o.Spec.Commit == img.Commit
		})
		if i < 0 {
			return img, fmt.Errorf("build %s's image again after the restore: %w", comp.Metadata.ID, err)
		}
		b = all[i]
	}
	img.State, img.Build, img.Message = resource.ImageRebuilding, b.Metadata.ID, ""
	return img, nil
}

// sourceName says where comp's source is, for a person: never a
// credential written into the repository's URL.
func sourceName(comp resource.Component) string {
	src := comp.Spec.Source.WithDefaults()
	repo := src.Repository
	if u, err := url.Parse(repo); err == nil && (u.User != nil || u.RawQuery != "") {
		u.User, u.RawQuery = nil, ""
		repo = u.String()
	} else if err != nil && strings.Contains(repo, "@") && strings.Contains(repo, "://") {
		repo = "its repository"
	}
	return fmt.Sprintf("%s (branch %s)", repo, src.Branch)
}

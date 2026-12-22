package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strconv"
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
	// byComp is nil until read; read, it holds only the unsettled ones,
	// each Component's current image first.
	byComp map[string][]resource.RestoreImage
	// pinnedBuilds are the Builds that make an older image again for
	// pinned Deployments, settled or not: never a Component's own image.
	pinnedBuilds map[string]bool
}

// NewRestoredImages reads s when first asked.
func NewRestoredImages(s RestoredImageStore) *RestoredImages {
	return &RestoredImages{store: s}
}

// entries are comp's unsettled images.
func (ri *RestoredImages) entries(ctx context.Context, comp string) ([]resource.RestoreImage, error) {
	if ri == nil {
		return nil, nil
	}
	ri.mu.Lock()
	defer ri.mu.Unlock()
	if err := ri.load(ctx); err != nil {
		return nil, err
	}
	return slices.Clone(ri.byComp[comp]), nil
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
	ri.byComp, ri.pinnedBuilds = map[string][]resource.RestoreImage{}, map[string]bool{}
	for _, img := range all {
		if img.Pinned && img.Build != "" {
			ri.pinnedBuilds[img.Build] = true
		}
		if !img.State.Settled() {
			ri.byComp[img.Component] = append(ri.byComp[img.Component], img)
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
	if img.Pinned && img.Build != "" {
		ri.pinnedBuilds[img.Build] = true
	}
	list := slices.DeleteFunc(ri.byComp[img.Component], func(o resource.RestoreImage) bool { return o.Image == img.Image })
	if !img.State.Settled() {
		list = append(list, img)
		slices.SortStableFunc(list, func(a, b resource.RestoreImage) int { return cmp.Compare(boolInt(a.Pinned), boolInt(b.Pinned)) })
	}
	if len(list) == 0 {
		delete(ri.byComp, img.Component)
	} else {
		ri.byComp[img.Component] = list
	}
	return nil
}

// OwnBuilds are builds without those that make an older image again for
// pinned Deployments: what a Component chooses its own image from.
func (ri *RestoredImages) OwnBuilds(ctx context.Context, builds []resource.Build) ([]resource.Build, error) {
	if ri == nil {
		return builds, nil
	}
	ri.mu.Lock()
	defer ri.mu.Unlock()
	if err := ri.load(ctx); err != nil {
		return nil, err
	}
	// Besides the Builds recorded, while an older image is still awaited any
	// Build that makes it is the pinned Deployments', whoever started it.
	pinnedImages := map[string]bool{}
	for _, list := range ri.byComp {
		for _, img := range list {
			if img.Pinned {
				pinnedImages[img.Image] = true
			}
		}
	}
	if len(ri.pinnedBuilds) == 0 && len(pinnedImages) == 0 {
		return builds, nil
	}
	return slices.DeleteFunc(slices.Clone(builds), func(b resource.Build) bool {
		return ri.pinnedBuilds[b.Metadata.ID] || b.Status.Image != "" && pinnedImages[b.Status.Image]
	}), nil
}

// lostAdvice says what to do about a lost image: a new build makes the
// Component's own again, never an older one a release pins.
func lostAdvice(img resource.RestoreImage) string {
	if img.Pinned {
		return "pin the Deployments of releases " + strings.Join(img.Releases, ", ") + " to another release, or none"
	}
	return "start a new build"
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Held reports whether a Deployment of comp waits for the image it runs,
// and why: release is the one it's pinned to, "" for the Component's
// current image. It reads only memory, once the store was read.
func (ri *RestoredImages) Held(ctx context.Context, comp, release string) (string, bool, error) {
	imgs, err := ri.entries(ctx, comp)
	if err != nil {
		return "", false, err
	}
	for _, img := range imgs {
		if release == "" && !img.Pinned || release != "" && slices.Contains(img.Releases, release) {
			return heldMessage(img), true, nil
		}
	}
	return "", false, nil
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

// PlanRestoredImages lists, for a resume at at, each image a source
// Component's Deployments run, with the commit it was built from: the
// Component's current image, and each older one a Deployment is pinned to
// through a release the backup holds (releases, by Component and name;
// spec 038 T014a).
func PlanRestoredImages(ctx context.Context, at time.Time,
	comps store.Store[resource.ComponentSpec, resource.ComponentStatus],
	deployments store.Store[resource.DeploymentSpec, resource.DeploymentStatus],
	builds store.Store[resource.BuildSpec, resource.BuildStatus],
	releases []resource.SavedRelease,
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
	imageOf := map[[2]string]string{}
	for _, r := range releases {
		imageOf[[2]string{r.Component, r.Name}] = r.Image
	}
	// Each Component's images, its current one first.
	byComp := map[string][]resource.RestoreImage{}
	add := func(c resource.Component, image, release string) {
		list := byComp[c.Metadata.ID]
		i := slices.IndexFunc(list, func(o resource.RestoreImage) bool { return o.Image == image })
		if i < 0 {
			list = append(list, resource.RestoreImage{Component: c.Metadata.ID, Image: image, State: resource.ImageChecking, Since: at.UTC(),
				Pinned: image != c.Status.Image})
			i = len(list) - 1
		}
		if release != "" && !slices.Contains(list[i].Releases, release) {
			list[i].Releases = append(list[i].Releases, release)
		}
		byComp[c.Metadata.ID] = list
	}
	for _, d := range ds {
		c, ok := source[d.Spec.Component]
		if !ok {
			continue
		}
		image := c.Status.Image
		if d.Spec.Release != "" {
			// A release the backup doesn't hold waits as such. One it holds
			// with no image recorded isn't held for an image: if that's
			// gone, its pod says so when pulling (RP-278).
			if image = imageOf[[2]string{c.Metadata.ID, d.Spec.Release}]; image == "" {
				continue
			}
		}
		if image == c.Status.Image {
			add(c, image, "")
		}
		add(c, image, d.Spec.Release)
	}
	var out []resource.RestoreImage
	for id, list := range byComp {
		bs, err := builds.List(ctx, store.ListOptions{OwnerID: id})
		if err != nil {
			return nil, fmt.Errorf("list component %s's builds: %w", id, err)
		}
		for _, img := range list {
			// The newest that made this image: an older one at another
			// commit can't have made the same tag.
			var made []resource.Build
			for _, b := range bs {
				if b.Status.Phase == resource.BuildSucceeded && b.Status.Image == img.Image && commitID.MatchString(b.Status.Commit) {
					made = append(made, b)
				}
			}
			if b := newestSucceeded(made); b != nil {
				img.Commit = b.Status.Commit
			}
			slices.Sort(img.Releases)
			out = append(out, img)
		}
	}
	slices.SortFunc(out, func(a, b resource.RestoreImage) int {
		return cmp.Or(cmp.Compare(a.Component, b.Component), cmp.Compare(boolInt(a.Pinned), boolInt(b.Pinned)), cmp.Compare(a.Image, b.Image))
	})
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
	imgs, err := r.restoredImages.entries(ctx, comp.Metadata.ID)
	if err != nil {
		return err
	}
	for _, img := range imgs {
		next, err := r.imageStep(ctx, comp, all, img)
		if err != nil {
			return err
		}
		if !sameRestoreImage(next, img) {
			if err := r.restoredImages.save(ctx, next); err != nil {
				return err
			}
		}
		// An older image only pinned Deployments run holds those alone.
		if next.Pinned || next.State.Settled() {
			continue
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
	}
	return nil
}

func sameRestoreImage(a, b resource.RestoreImage) bool {
	return a.State == b.State && a.Message == b.Message && a.Build == b.Build && a.Commit == b.Commit
}

// imageStep is img's next state.
func (r *ComponentReconciler) imageStep(ctx context.Context, comp resource.Component, all []resource.Build, img resource.RestoreImage) (resource.RestoreImage, error) {
	// A Build that succeeded since the resume, whoever started it, settles
	// it: of the same commit, or a later one (auto-build), whose image the
	// Component then runs instead. Either is in the registry.
	// An older, pinned image is settled only by a Build of that very image;
	// the Component's own, by none of those.
	pinnedBuilds := map[string]bool{}
	if !img.Pinned {
		own, err := r.restoredImages.OwnBuilds(ctx, all)
		if err != nil {
			return img, err
		}
		for _, b := range all {
			pinnedBuilds[b.Metadata.ID] = !slices.ContainsFunc(own, func(o resource.Build) bool { return o.Metadata.ID == b.Metadata.ID })
		}
	}
	for _, b := range all {
		if img.Pinned && b.Status.Image != img.Image || pinnedBuilds[b.Metadata.ID] {
			continue
		}
		if b.Status.Phase == resource.BuildSucceeded && b.Status.Image != "" && (b.Metadata.ID == img.Build || b.Metadata.CreatedAt.After(img.Since)) {
			img.State, img.Message = resource.ImageRebuilt, "build "+b.Metadata.ID+" made the image again"
			if img.Pinned {
				// Whoever started it, it's never the Component's own.
				img.Build = b.Metadata.ID
			}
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
		img.State, img.Message = resource.ImageLost, fmt.Sprintf("its image didn't come back with the restore, and build %s of %s at commit %s didn't make it again (%s); its source may be gone: %s",
			img.Build, sourceName(comp), img.Commit, why, lostAdvice(img))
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
		img.State, img.Message = resource.ImageLost, fmt.Sprintf("its image didn't come back with the restore, and no build of it is known, so it can't be built again from %s: %s", sourceName(comp), lostAdvice(img))
		return img, nil
	}
	// The name holds the resume's time: a backup of a restored install
	// carries its rebuild's Build, which mustn't stand for the next
	// restore's, whose registry may not have the image.
	name := rebuildName(img)
	// A pass whose save was lost made it already: Build names aren't
	// unique, so look before making a second. all holds every Build of the
	// Component, as listed this pass.
	if i := slices.IndexFunc(all, func(o resource.Build) bool {
		return o.Metadata.Name == name && o.Spec.Commit == img.Commit && !o.Metadata.CreatedAt.Before(img.Since)
	}); i >= 0 {
		img.State, img.Build, img.Message = resource.ImageRebuilding, all[i].Metadata.ID, ""
		return img, nil
	}
	b, err := r.builds.Create(audit.WithActor(ctx, AutoBuildActor), resource.Build{
		Metadata: resource.Metadata{Name: name, Kind: resource.KindBuild,
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: comp.Metadata.ID}}},
		Spec: resource.BuildSpec{Commit: img.Commit},
	})
	if err != nil {
		return img, fmt.Errorf("build %s's image again after the restore: %w", comp.Metadata.ID, err)
	}
	img.State, img.Build, img.Message = resource.ImageRebuilding, b.Metadata.ID, ""
	return img, nil
}

// rebuildName names the Build that makes img again after this restore.
func rebuildName(img resource.RestoreImage) string {
	return "rebuild-after-restore-" + img.Commit[:12] + "-" + strconv.FormatInt(img.Since.Unix(), 36)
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

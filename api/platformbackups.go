package api

import (
	"cmp"
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Serendip's own backups (spec 038 plan decisions 5, 6 and 12). The policy
// is a singleton at "/", like the heartbeat. The recovery kit is made and
// confirmed in two steps, like a vault's key: it's in one answer only, and
// Serendip keeps the versions of what it was made from, never the kit. A
// backup is asked for here and written only by serendipd afterwards. Every
// route is decided at "/", and all but the reads are a person's
// (core/policy's personOnly).

type platformBackupsHandler struct {
	policies store.Store[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus]
	points   store.Store[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus]
	// backups checks a vault as the apps' backups do (mayUseVault).
	backups *recoveryPointsHandler
	secrets store.Store[resource.SecretSpec, resource.SecretStatus]
	// values is nil without a Secrets capability: the kit's routes answer
	// 503.
	values *reconcile.SecretReconciler
	// install is this install's ID.
	install      func(ctx context.Context) (string, error)
	recordDenied dbForAudit
	now          func() time.Time
	// mu is held through each write here: a kit made while the policy's
	// vault changes, or two backups asked for at once, would disagree.
	mu sync.Mutex
}

func (h *platformBackupsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/platformbackup/policy", h.getPolicy)
	mux.HandleFunc("PUT /v1/platformbackup/policy", h.putPolicy)
	mux.HandleFunc("DELETE /v1/platformbackup/policy", h.deletePolicy)
	mux.HandleFunc("POST /v1/platformbackup/policy/kit", h.createKit)
	mux.HandleFunc("POST /v1/platformbackup/policy/confirmkit", h.confirmKit)
	mux.HandleFunc("POST /v1/platformbackup/backups", h.backUp)
	mux.HandleFunc("GET /v1/platformbackup/backups", h.list)
	mux.HandleFunc("GET /v1/platformbackup/backups/{id}", h.get)
	mux.HandleFunc("DELETE /v1/platformbackup/backups/{id}", h.delete)
}

// platformBackupRoutes are the routes' rules, all decided at "/": the
// policy and the backups belong to the platform, and a backup inherits
// from "/" alone.
func platformBackupRoutes() map[string]rule {
	pol, pt := resource.KindPlatformBackupPolicy, resource.KindPlatformRecoveryPoint
	return map[string]rule{
		"GET /v1/platformbackup/policy":             {action: action(pol, "read"), target: targetRoot, kind: pol},
		"PUT /v1/platformbackup/policy":             {action: action(pol, "write"), target: targetRoot, kind: pol},
		"DELETE /v1/platformbackup/policy":          {action: action(pol, "delete"), target: targetSingleton, kind: pol},
		"POST /v1/platformbackup/policy/kit":        {action: policy.Action{Name: policy.ActionPlatformBackupCreateKit}, target: targetRoot, kind: pol},
		"POST /v1/platformbackup/policy/confirmkit": {action: policy.Action{Name: policy.ActionPlatformBackupConfirmKit}, target: targetRoot, kind: pol},
		"POST /v1/platformbackup/backups":           {action: action(pt, "write"), target: targetRoot, kind: pt},
		"GET /v1/platformbackup/backups":            {list: true, action: action(pt, "read"), kind: pt},
		"GET /v1/platformbackup/backups/{id}":       {action: action(pt, "read"), target: targetResource, kind: pt},
		"DELETE /v1/platformbackup/backups/{id}":    {action: action(pt, "delete"), target: targetResource, kind: pt},
	}
}

// fail answers err, and audits a refusal the handler decided itself.
func (h *platformBackupsHandler) fail(w http.ResponseWriter, r *http.Request, kind resource.Kind, err error) {
	if rf, ok := errors.AsType[*deployRefusal](err); ok {
		auditRefusal(r, rf, kind, h.recordDenied)
		WriteProblem(w, rf.status, rf.title, rf.detail, audit.RequestIDFrom(r.Context()))
		return
	}
	if errors.Is(err, resource.ErrValidation) {
		WriteProblem(w, http.StatusBadRequest, "validation failed", validationText(err), audit.RequestIDFrom(r.Context()))
		return
	}
	writeStoreErr(w, r, err)
}

// policy is the install's one policy, or nil.
func (h *platformBackupsHandler) policy(ctx context.Context) (*resource.PlatformBackupPolicy, error) {
	list, err := h.policies.List(ctx, store.ListOptions{})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

var errNoPlatformPolicy = deployRefuse(http.StatusNotFound, "not found", "there's no platform backup policy; save one first")

func (h *platformBackupsHandler) getPolicy(w http.ResponseWriter, r *http.Request) {
	p, err := h.policy(r.Context())
	if err == nil && p == nil {
		err = errNoPlatformPolicy
	}
	if err != nil {
		h.fail(w, r, resource.KindPlatformBackupPolicy, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// putPolicy saves the policy: created when there's none, replaced
// otherwise. Its status is the server's. Saving it records who did and the
// decision that let them stop the services, which every scheduled backup
// rests on (as spec 032's policies do).
func (h *platformBackupsHandler) putPolicy(w http.ResponseWriter, r *http.Request) {
	var p resource.PlatformBackupPolicy
	if !decodeResourceBody(w, r, &p) {
		return
	}
	kind := resource.KindPlatformBackupPolicy
	if err := resource.ValidatePlatformBackupPolicy(p.Metadata, p.Spec); err != nil {
		h.fail(w, r, kind, err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := r.Context()
	current, err := h.policy(ctx)
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	if current != nil && p.Metadata.ResourceVersion != 0 && p.Metadata.ResourceVersion != current.Metadata.ResourceVersion {
		h.fail(w, r, kind, deployRefuse(http.StatusConflict, "conflict", "the policy changed since it was read; read it again"))
		return
	}
	// Sending Serendip's state to a vault is checked when the vault is
	// chosen, so the policy can still be changed, or turned off, while its
	// vault is down.
	if current == nil || current.Spec.Vault != p.Spec.Vault {
		if ctx, err = h.backups.mayUseVault(ctx, p.Spec.Vault); err != nil {
			h.fail(w, r, kind, err)
			return
		}
	}
	if current == nil || p.Spec.Keep < current.Spec.Keep {
		if ctx, err = h.mayExpire(ctx, p.Spec.Keep); err != nil {
			h.fail(w, r, kind, err)
			return
		}
	}
	caller, _ := callerFrom(ctx)
	by := requesterOf(ctx, caller)
	saved, err := h.changePolicy(ctx, current, func(s *resource.PlatformBackupPolicyStatus, was *resource.PlatformBackupPolicy) {
		s.SavedBy, s.StopDecision = &by, ""
		if d := audit.PolicyDecisionFrom(ctx); d != nil {
			s.StopDecision = *d
		}
		if was == nil || was.Spec.Schedule != p.Spec.Schedule || (p.Spec.IsEnabled() && !was.Spec.IsEnabled()) {
			s.Since = h.now().UTC()
		}
		// A kit names its vault: one saved for another doesn't open this one.
		if was != nil && was.Spec.Vault != p.Spec.Vault {
			s.Kit, s.KitShownAt, s.KitShownTo = nil, nil, ""
		}
	}, p)
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	status := http.StatusOK
	if current == nil {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
}

// changePolicy writes p's spec over the stored policy (current, or a new
// one when nil) with set applied to its status, from a fresh read each
// time a reconcile pass wrote the policy in between.
func (h *platformBackupsHandler) changePolicy(ctx context.Context, current *resource.PlatformBackupPolicy,
	set func(s *resource.PlatformBackupPolicyStatus, was *resource.PlatformBackupPolicy), p resource.PlatformBackupPolicy) (resource.PlatformBackupPolicy, error) {
	return h.writePolicy(ctx, current, set, &p)
}

// writePolicy is changePolicy, and with a nil p changes the status alone,
// keeping the spec and metadata as read each time.
func (h *platformBackupsHandler) writePolicy(ctx context.Context, current *resource.PlatformBackupPolicy,
	set func(s *resource.PlatformBackupPolicyStatus, was *resource.PlatformBackupPolicy), body *resource.PlatformBackupPolicy) (resource.PlatformBackupPolicy, error) {
	if body == nil {
		return h.retry(ctx, *current, func(next *resource.PlatformBackupPolicy) { set(&next.Status, nil) })
	}
	p := *body
	p.Metadata.OwnerRefs = nil
	p.Metadata.Relationships = resource.PlatformBackupPolicyRelationships(p.Spec)
	if current == nil {
		p.Metadata.ID, p.Status = "", resource.PlatformBackupPolicyStatus{}
		if p.Metadata.Name == "" {
			p.Metadata.Name = "platform-backups"
		}
		set(&p.Status, nil)
		created, err := h.policies.Create(ctx, p)
		if errors.Is(err, store.ErrDuplicate) {
			err = deployRefuse(http.StatusConflict, "conflict", "a platform backup policy was saved meanwhile; read it and try again")
		}
		return created, err
	}
	return h.retry(ctx, *current, func(next *resource.PlatformBackupPolicy) {
		was := *next
		next.Spec = p.Spec
		if p.Metadata.Name != "" {
			next.Metadata.Name = p.Metadata.Name
		}
		next.Metadata.Labels, next.Metadata.Relationships = p.Metadata.Labels, p.Metadata.Relationships
		set(&next.Status, &was)
	})
}

// retry applies change to the policy as stored and writes it, from a fresh
// read each time a reconcile pass wrote it in between: what that pass
// wrote to the status stays.
func (h *platformBackupsHandler) retry(ctx context.Context, current resource.PlatformBackupPolicy, change func(next *resource.PlatformBackupPolicy)) (resource.PlatformBackupPolicy, error) {
	for attempt := 0; ; attempt++ {
		next := current
		next.Status.Conditions = slices.Clone(current.Status.Conditions)
		change(&next)
		updated, err := h.policies.Update(ctx, next)
		if !errors.Is(err, store.ErrConflict) || attempt >= 3 {
			return updated, err
		}
		if current, err = h.policies.Get(ctx, current.Metadata.ID); err != nil {
			return current, err
		}
	}
}

// changeStatus applies set to the stored policy's status alone.
func (h *platformBackupsHandler) changeStatus(ctx context.Context, current resource.PlatformBackupPolicy, set func(s *resource.PlatformBackupPolicyStatus)) (resource.PlatformBackupPolicy, error) {
	return h.writePolicy(ctx, &current, func(s *resource.PlatformBackupPolicyStatus, _ *resource.PlatformBackupPolicy) { set(s) }, nil)
}

// mayExpire: keeping fewer than there are deletes backups, so it needs the
// right to. Otherwise a custom role without it could still empty the vault.
func (h *platformBackupsHandler) mayExpire(ctx context.Context, keep int) (context.Context, error) {
	points, err := h.points.List(ctx, store.ListOptions{})
	if err != nil {
		return ctx, err
	}
	have := 0
	for _, o := range points {
		if o.Spec.Scheduled && o.Status.Phase == resource.PlatformBackupSucceeded {
			have++
		}
	}
	if have <= keep {
		return ctx, nil
	}
	del := action(resource.KindPlatformRecoveryPoint, "delete")
	ctx, ok, err := allowedNoted(ctx, del, resource.RootScope)
	if err == nil && !ok {
		err = deployRefuse(http.StatusForbidden, "forbidden", "missing %s at /: there are %d scheduled platform backups, so keeping %d deletes the oldest", del.Name, have, keep)
	}
	return ctx, err
}

// deletePolicy stops the schedule. The backups stay, and can be deleted on
// their own.
func (h *platformBackupsHandler) deletePolicy(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p, err := h.policy(r.Context())
	if err == nil && p == nil {
		err = errNoPlatformPolicy
	}
	if err == nil {
		err = h.policies.Delete(r.Context(), p.Metadata.ID, false)
	}
	if err != nil {
		h.fail(w, r, resource.KindPlatformBackupPolicy, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type createKitAnswer struct {
	Policy resource.PlatformBackupPolicy `json:"policy"`
	// Kit is the recovery kit's text, shown only in this answer.
	Kit string `json:"kit"`
}

// kitNow reads what the policy's vault's kit holds now, and the sources it
// was made from. The sources are read first: if a value changes in between,
// the kit is confirmed as made from the older one, and the health says it's
// out of date.
func (h *platformBackupsHandler) kitNow(ctx context.Context, p resource.PlatformBackupPolicy) (resource.RecoveryKitText, resource.KitSources, error) {
	var none resource.RecoveryKitText
	if h.values == nil {
		return none, resource.KitSources{}, reconcile.ErrProviderNotReady
	}
	// Decided before anything about the vault is said.
	read := action(resource.KindBackupVault, "read")
	at := resource.Scope{Kind: resource.KindBackupVault, ID: p.Spec.Vault}
	if ok, err := allowedAt(ctx, read, at); err != nil || !ok {
		if err == nil {
			err = deployRefuse(http.StatusForbidden, "forbidden", "missing %s at %s: the recovery kit says where the vault is", read.Name, at)
		}
		return none, resource.KitSources{}, err
	}
	v, err := h.backups.vaults.Get(ctx, p.Spec.Vault)
	if errors.Is(err, store.ErrNotFound) {
		err = deployRefuse(http.StatusConflict, "conflict", "the policy's vault no longer exists; choose another")
	}
	if err != nil {
		return none, resource.KitSources{}, err
	}
	if v.Spec.EncryptionKeySecretID == "" || !v.Status.KeyConfirmed {
		return none, resource.KitSources{}, deployRefuse(http.StatusConflict, "conflict", "nobody has confirmed they saved the vault's encryption key; confirm it first")
	}
	// The kit shows three Secrets' values, so making it needs reading each,
	// as naming them in a vault does: the kit's own action isn't enough.
	for _, id := range v.Spec.SecretIDs() {
		at := resource.Scope{Kind: resource.KindSecret, ID: id}
		ok, err := allowedAt(ctx, secretValueRead, at)
		if err != nil {
			return none, resource.KitSources{}, err
		}
		if !ok {
			return none, resource.KitSources{}, deployRefuse(http.StatusForbidden, "forbidden",
				"missing %s at %s: the recovery kit shows the values of the vault's Secrets", secretValueRead.Name, at)
		}
	}
	install, err := h.install(ctx)
	if err != nil {
		return none, resource.KitSources{}, err
	}
	sources, err := reconcile.KitSourcesNow(ctx, h.secrets, install, v)
	if err != nil {
		return none, resource.KitSources{}, err
	}
	k := resource.RecoveryKitText{Install: install, Endpoint: v.Spec.Endpoint, Bucket: v.Spec.Bucket, Prefix: v.Spec.Prefix,
		Region: v.Spec.Region, CACertificate: v.Spec.CACertificate}
	for _, f := range []struct {
		into *string
		id   string
		what string
	}{
		{&k.AccessKey, v.Spec.AccessKeySecretID, "access key"},
		{&k.SecretKey, v.Spec.SecretKeySecretID, "secret key"},
		{&k.EncryptionKey, v.Spec.EncryptionKeySecretID, "encryption key"},
	} {
		data, err := h.values.ReadValue(ctx, f.id)
		if errors.Is(err, reconcile.ErrProviderNotReady) {
			return none, resource.KitSources{}, err
		}
		if err == nil {
			*f.into, err = reconcile.SecretString(data)
		}
		if err != nil {
			log.Printf("api: recovery kit: the vault's %s, Secret %s (request %s): %v", f.what, f.id, audit.RequestIDFrom(ctx), err)
			return none, resource.KitSources{}, deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "the vault's %s Secret (%s) has no value that can be read as one piece of text", f.what, f.id)
		}
	}
	if err := k.Validate(); err != nil {
		return none, resource.KitSources{}, deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "the vault can't go in a recovery kit: %s", validationText(err))
	}
	return k, sources, nil
}

// createKit makes the recovery kit and answers with it, once. Serendip
// notes when, and for whom, never what.
func (h *platformBackupsHandler) createKit(w http.ResponseWriter, r *http.Request) {
	// The kit holds three secrets' values.
	if refuseUnconfirmed(w, r) {
		return
	}
	kind := resource.KindPlatformBackupPolicy
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := r.Context()
	p, err := h.policy(ctx)
	if err == nil && p == nil {
		err = errNoPlatformPolicy
	}
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	k, _, err := h.kitNow(ctx, *p)
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	text, err := k.Text()
	if err != nil { // kitNow validated it
		h.fail(w, r, kind, err)
		return
	}
	saved, err := h.changeStatus(ctx, *p, func(s *resource.PlatformBackupPolicyStatus) {
		now := h.now().UTC()
		s.KitShownAt, s.KitShownTo = &now, audit.ActorFrom(ctx)
	})
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	writeJSON(w, http.StatusCreated, createKitAnswer{Policy: saved, Kit: text})
}

type confirmKitBody struct {
	LastCharacters string `json:"lastCharacters"`
}

// confirmKit records that a person saved the kit, shown by repeating its
// last characters: its check code, which covers everything in it. The kit
// is made again to compare, so one made before the vault or a key changed
// doesn't match.
func (h *platformBackupsHandler) confirmKit(w http.ResponseWriter, r *http.Request) {
	kind := resource.KindPlatformBackupPolicy
	var body confirmKitBody
	if !decodeBody(w, r, &body) {
		return
	}
	given := strings.TrimSpace(body.LastCharacters)
	if len(given) < resource.MinRecoveryKitConfirm {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "lastCharacters: at least the kit's last 8 characters, hyphen included", audit.RequestIDFrom(r.Context()))
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := r.Context()
	p, err := h.policy(ctx)
	if err == nil && p == nil {
		err = errNoPlatformPolicy
	}
	if err == nil && p.Status.KitShownAt == nil {
		err = deployRefuse(http.StatusConflict, "conflict", "no recovery kit was made for this policy's vault; make one first")
	}
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	k, sources, err := h.kitNow(ctx, *p)
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	text, err := k.Text()
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	text = strings.TrimSpace(text)
	if len(given) > len(text) || subtle.ConstantTimeCompare([]byte(text[len(text)-len(given):]), []byte(given)) != 1 {
		h.fail(w, r, kind, deployRefuse(http.StatusUnprocessableEntity, "unprocessable",
			"that isn't how the kit ends; check the copy you saved. If the vault or one of its keys changed since it was made, make a new one"))
		return
	}
	saved, err := h.changeStatus(ctx, *p, func(s *resource.PlatformBackupPolicyStatus) {
		s.Kit = &resource.RecoveryKit{ConfirmedAt: h.now().UTC(), ConfirmedBy: audit.ActorFrom(ctx), From: sources}
	})
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

// backUp asks for a platform backup now, to the policy's vault. What it
// checks here is checked again when the backup starts; asking first says
// so at once.
func (h *platformBackupsHandler) backUp(w http.ResponseWriter, r *http.Request) {
	kind := resource.KindPlatformRecoveryPoint
	if r.ContentLength != 0 {
		var body struct{}
		if !decodeBody(w, r, &body) {
			return
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := r.Context()
	p, err := h.policy(ctx)
	if err == nil && p == nil {
		err = deployRefuse(http.StatusConflict, "conflict", "there's no platform backup policy, which says where backups go; save one first")
	}
	if err == nil && p.Status.Kit == nil {
		err = deployRefuse(http.StatusConflict, "conflict", "nobody has confirmed they saved the recovery kit, and without it a platform backup can't be restored; make and confirm one first")
	}
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	if ctx, err = h.backups.mayUseVault(ctx, p.Spec.Vault); err != nil {
		h.fail(w, r, kind, err)
		return
	}
	points, err := h.points.List(ctx, store.ListOptions{})
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	// The schedule may still make one between this check and the create,
	// since it doesn't take mu. Then the later of the two waits for the
	// other and runs after it (PlatformRecoveryPointReconciler).
	if i := slices.IndexFunc(points, func(o resource.PlatformRecoveryPoint) bool { return !o.Status.Phase.Done() }); i >= 0 {
		h.fail(w, r, kind, deployRefuse(http.StatusConflict, "conflict", "a platform backup is already %s (%s); wait for it to end", points[i].Status.Phase, points[i].Metadata.ID))
		return
	}
	install, err := h.install(ctx)
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	point := resource.NewPlatformRecoveryPoint(p.Spec.Vault, install, false, h.now())
	caller, _ := callerFrom(ctx)
	by := requesterOf(ctx, caller)
	point.Status.RequestedBy = &by
	if d := audit.PolicyDecisionFrom(ctx); d != nil {
		point.Status.StopDecision = *d
	}
	if err := resource.ValidatePlatformRecoveryPoint(point.Metadata, point.Spec); err != nil {
		h.fail(w, r, kind, err)
		return
	}
	created, err := h.points.Create(ctx, point)
	if err != nil {
		h.fail(w, r, kind, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// list answers the platform backups, newest first.
func (h *platformBackupsHandler) list(w http.ResponseWriter, r *http.Request) {
	all, err := h.points.List(r.Context(), store.ListOptions{})
	if err == nil {
		all, err = filterReadable(r.Context(), all)
	}
	if err != nil {
		h.fail(w, r, resource.KindPlatformRecoveryPoint, err)
		return
	}
	slices.SortFunc(all, func(a, b resource.PlatformRecoveryPoint) int {
		return cmp.Or(b.Metadata.CreatedAt.Compare(a.Metadata.CreatedAt), cmp.Compare(b.Metadata.ID, a.Metadata.ID))
	})
	writeJSON(w, http.StatusOK, nonNil(all))
}

func (h *platformBackupsHandler) get(w http.ResponseWriter, r *http.Request) {
	p, err := h.points.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, resource.KindPlatformRecoveryPoint, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// delete removes a platform backup that has ended. Its Approval's clean-up
// then deletes it from the vault.
func (h *platformBackupsHandler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.points.Delete(r.Context(), r.PathValue("id"), false); err != nil {
		h.fail(w, r, resource.KindPlatformRecoveryPoint, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

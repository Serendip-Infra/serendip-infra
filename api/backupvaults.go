package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Backup vaults (spec 032 plan decision 8): the generic CRUD, decided at
// "/", and the encryption key's two steps. The key is in an answer once,
// when it's made; everything else about a vault shows Secrets' IDs.

// vaultLabel marks the Secret made for a vault's key, so a request cut
// short before the value was written is picked up by the next one.
const vaultLabel = "serendip.io/backup-vault"

type backupVaultsHandler struct {
	*ResourceHandler[resource.BackupVaultSpec, resource.BackupVaultStatus]
	vaults  store.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	secrets store.Store[resource.SecretSpec, resource.SecretStatus]
	// values is nil without a Secrets capability: the key routes answer 503.
	values   *reconcile.SecretReconciler
	projects store.Store[resource.ProjectSpec, resource.ProjectStatus]
	now      func() time.Time
	// keys is held through each key step: two at once could store one key
	// and show another.
	keys sync.Mutex
}

func (h *backupVaultsHandler) Register(mux Mux) {
	h.ResourceHandler.Register(mux)
	mux.HandleFunc("POST /v1/backupvaults/{id}/key", h.createKey)
	mux.HandleFunc("POST /v1/backupvaults/{id}/confirmkey", h.confirmKey)
	mux.HandleFunc("POST /v1/backupvaults/{id}/search", h.search)
}

// backupVaultRoutes are the vaults' routes. A vault says where every
// Project's data is sent, so its writes are decided at "/" and held back
// from Contributor, like the AI connection's. The key's steps are a
// person's (core/policy's personOnly): the key must not reach an
// assistant, and "I saved it" is a person's word.
func backupVaultRoutes() map[string]rule {
	k := resource.KindBackupVault
	return map[string]rule{
		"POST /v1/backupvaults":                 {action: action(k, "write"), target: targetRoot, kind: k},
		"PUT /v1/backupvaults/{id}":             {action: action(k, "write"), target: targetRoot, kind: k},
		"POST /v1/backupvaults/{id}/key":        {action: policy.Action{Name: policy.ActionBackupVaultCreateKey}, target: targetResource, kind: k},
		"POST /v1/backupvaults/{id}/confirmkey": {action: policy.Action{Name: policy.ActionBackupVaultConfirmKey}, target: targetResource, kind: k},
		"POST /v1/backupvaults/{id}/search":     {action: policy.Action{Name: policy.ActionBackupVaultSearch}, target: targetResource, kind: k},
	}
}

func prepareBackupVault(v *resource.BackupVault) error {
	if err := resource.ValidateBackupVault(v.Metadata, v.Spec); err != nil {
		return err
	}
	v.Metadata.Relationships = resource.BackupVaultRelationships(v.Spec)
	return nil
}

// backupVaultSecrets: a vault uses the Secrets it names for the caller, so
// naming one needs reading its value, as for an SMTP server. The store's
// credentials are checked again when the endpoint changes, since that
// decides where they're used. A confirmed key can't be swapped: the backups
// made with it would stop being readable.
func backupVaultSecrets(ctx context.Context, v resource.BackupVault, current *resource.BackupVault) (context.Context, error) {
	had := map[string]bool{}
	if current != nil {
		if current.Status.KeyConfirmed && v.Spec.EncryptionKeySecretID != current.Spec.EncryptionKeySecretID {
			return ctx, deployRefuse(http.StatusConflict, "conflict", "the vault's encryption key is confirmed and can't change, or the backups made with it couldn't be read; create another vault instead")
		}
		if current.Spec.EncryptionKeySecretID != "" && v.Spec.EncryptionKeySecretID == "" {
			return ctx, deployRefuse(http.StatusConflict, "conflict", "encryptionKeySecretId: the vault has an encryption key, and leaving it out would drop it; send the vault as you read it")
		}
		had[current.Spec.EncryptionKeySecretID] = true
		if current.Spec.Endpoint == v.Spec.Endpoint {
			had[current.Spec.AccessKeySecretID], had[current.Spec.SecretKeySecretID] = true, true
		}
	}
	for _, id := range v.Spec.SecretIDs() {
		if had[id] {
			continue
		}
		at := resource.Scope{Kind: resource.KindSecret, ID: id}
		var ok bool
		var err error
		ctx, ok, err = allowedNoted(ctx, secretValueRead, at)
		if err != nil {
			return ctx, err
		}
		if !ok {
			return ctx, deployRefuse(http.StatusForbidden, "forbidden",
				"missing %s at %s: a backup vault uses the Secrets it names, so naming one needs reading its value", secretValueRead.Name, at)
		}
	}
	return ctx, nil
}

type createKeyBody struct {
	// Replace makes another key when the vault has one nobody confirmed.
	Replace bool `json:"replace"`
}

type createKeyAnswer struct {
	Vault resource.BackupVault `json:"vault"`
	// Key is shown only in this answer.
	Key string `json:"key"`
}

// keyTaken says why a vault can't be given a new key now, or nil.
func keyTaken(v resource.BackupVault, replace bool) error {
	switch {
	case v.Status.KeyConfirmed:
		return deployRefuse(http.StatusConflict, "conflict", "the vault's encryption key is confirmed and can't change, or the backups made with it couldn't be read")
	case v.Spec.EncryptionKeySecretID != "" && !replace:
		return deployRefuse(http.StatusConflict, "conflict", "the vault already has an encryption key that nobody confirmed; confirm it, or send replace: true for a new one if it was lost")
	}
	return nil
}

// createKey makes the vault's encryption key, keeps it in a Secret of its
// own and answers with it, once. Replacing an unconfirmed key makes a new
// Secret and leaves the old one: it may be one a person brought.
func (h *backupVaultsHandler) createKey(w http.ResponseWriter, r *http.Request) {
	var body createKeyBody
	if r.ContentLength != 0 && !decodeBody(w, r, &body) {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	h.keys.Lock()
	defer h.keys.Unlock()
	v, err := h.vaults.Get(ctx, id)
	if err == nil {
		err = keyTaken(v, body.Replace)
	}
	if err == nil && h.values == nil {
		err = reconcile.ErrProviderNotReady
	}
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	named := v.Spec.EncryptionKeySecretID
	sec, err := h.keySecret(ctx, v)
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	key := newBackupKey()
	if _, err := h.values.WriteValue(ctx, sec.Metadata.ID, map[string]any{"value": key}); err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	v, err = h.change(ctx, id, func(v *resource.BackupVault) error {
		if err := keyTaken(*v, body.Replace); err != nil {
			return err
		}
		if v.Spec.EncryptionKeySecretID != named {
			return deployRefuse(http.StatusConflict, "conflict", "the vault was given another key meanwhile; read it again")
		}
		v.Spec.EncryptionKeySecretID = sec.Metadata.ID
		v.Metadata.Relationships = resource.BackupVaultRelationships(v.Spec)
		return nil
	})
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, createKeyAnswer{Vault: v, Key: key})
}

// keySecret is a Secret for v's new key: one an earlier request made and
// never wrote, or a new one.
func (h *backupVaultsHandler) keySecret(ctx context.Context, v resource.BackupVault) (resource.Secret, error) {
	made, err := h.secrets.List(ctx, store.ListOptions{Labels: map[string]string{vaultLabel: v.Metadata.ID}})
	if err != nil {
		return resource.Secret{}, err
	}
	for _, s := range made {
		// Only Serendip's own empty one: its path names this vault, and it
		// belongs to nobody else.
		if s.Spec.Path == vaultKeyPath(v) && len(s.Metadata.OwnerRefs) == 0 && s.Status.LastSyncedAt == nil && s.Status.ValueVersion == 0 {
			return s, nil
		}
	}
	// A key that was replaced keeps its Secret, and a person may have used
	// the name, so the next free one is taken: x-backup-key, x-backup-key-2.
	name := v.Metadata.Name + "-backup-key"
	for n := 1; ; n++ {
		try := name
		if n > 1 {
			try = fmt.Sprintf("%s-%d", name, n)
		}
		s, err := h.secrets.Create(ctx, resource.Secret{
			Metadata: resource.Metadata{Name: try, Labels: map[string]string{vaultLabel: v.Metadata.ID}},
			Spec:     resource.SecretSpec{Path: vaultKeyPath(v)},
		})
		if n == maxKeyNames || !errors.Is(err, store.ErrDuplicate) {
			return s, err
		}
	}
}

// maxKeyNames bounds the search for a free name.
const maxKeyNames = 100

func vaultKeyPath(v resource.BackupVault) string { return "backupvaults/" + v.Metadata.ID + "/key" }

// newBackupKey is 256 random bits as letters and digits, in groups of four
// so it can be copied by hand. The hyphens are part of it.
func newBackupKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
	var groups []string
	for ; len(s) > 4; s = s[4:] {
		groups = append(groups, s[:4])
	}
	return strings.Join(append(groups, s), "-")
}

type confirmKeyBody struct {
	LastCharacters string `json:"lastCharacters"`
}

// confirmKey records that a person saved the key, shown by repeating its
// last characters.
func (h *backupVaultsHandler) confirmKey(w http.ResponseWriter, r *http.Request) {
	var body confirmKeyBody
	if !decodeBody(w, r, &body) {
		return
	}
	given := strings.TrimSpace(body.LastCharacters)
	if len(given) < resource.MinBackupKeyConfirm {
		h.writeError(w, r, http.StatusBadRequest, "validation failed", "lastCharacters: at least the key's last 8 characters, hyphens included")
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	h.keys.Lock()
	defer h.keys.Unlock()
	v, err := h.vaults.Get(ctx, id)
	if err == nil && v.Spec.EncryptionKeySecretID == "" {
		err = deployRefuse(http.StatusConflict, "conflict", "the vault has no encryption key yet; create one first")
	}
	if err == nil && h.values == nil {
		err = reconcile.ErrProviderNotReady
	}
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	secretID := v.Spec.EncryptionKeySecretID
	key, written, err := h.readKey(ctx, secretID)
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	if len(given) > len(key) || subtle.ConstantTimeCompare([]byte(key[len(key)-len(given):]), []byte(given)) != 1 {
		h.writeError(w, r, http.StatusUnprocessableEntity, "unprocessable", "that isn't how the key ends; check the copy you saved")
		return
	}
	v, err = h.change(ctx, id, func(v *resource.BackupVault) error {
		if v.Spec.EncryptionKeySecretID != secretID {
			return deployRefuse(http.StatusConflict, "conflict", "the vault was given another key meanwhile; read it again")
		}
		v.Status.KeyConfirmed = true
		v.Status.KeyConfirmation = &resource.KeyConfirmation{At: h.now().UTC(), By: audit.ActorFrom(ctx), ValueWrittenAt: written}
		return nil
	})
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// readKey reads the key and when it was written. The time is read first: if
// the value changes in between, the confirmation is for the old one, and
// the reconciler drops it.
func (h *backupVaultsHandler) readKey(ctx context.Context, secretID string) (string, *time.Time, error) {
	sec, err := h.secrets.Get(ctx, secretID)
	if err != nil {
		return "", nil, err
	}
	data, err := h.values.ReadValue(ctx, secretID)
	if errors.Is(err, reconcile.ErrProviderNotReady) {
		return "", nil, err
	}
	if err != nil {
		log.Printf("api: backup vault key %s (request %s): %v", secretID, audit.RequestIDFrom(ctx), err)
		return "", nil, deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "the encryption key's Secret has no value that can be read")
	}
	key, err := reconcile.SecretString(data)
	if err != nil {
		return "", nil, deployRefuse(http.StatusUnprocessableEntity, "unprocessable", `the encryption key's Secret needs one key, or "value", holding text`)
	}
	if err := resource.ValidateBackupKey(key); err != nil {
		return "", nil, deployRefuse(http.StatusUnprocessableEntity, "unprocessable", "%s", validationText(err))
	}
	return key, sec.Status.LastSyncedAt, nil
}

// change updates a vault from a fresh read, again when a reconcile pass
// wrote it in between.
func (h *backupVaultsHandler) change(ctx context.Context, id string, f func(v *resource.BackupVault) error) (resource.BackupVault, error) {
	for attempt := 0; ; attempt++ {
		v, err := h.vaults.Get(ctx, id)
		if err != nil {
			return v, err
		}
		if err := f(&v); err != nil {
			return v, err
		}
		updated, err := h.vaults.Update(ctx, v)
		if errors.Is(err, store.ErrConflict) && attempt < 3 {
			continue
		}
		return updated, err
	}
}

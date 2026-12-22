package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// takenOverMessage says why an install that a restore replaced writes
// nothing to a vault.
const takenOverMessage = "another Serendip, restored from this one's backup, has this vault now, so this one writes nothing there"

// VaultGuard keeps an install that a restore replaced from writing to the
// vault it made its platform backups in (spec 038 plan decision 7): its apps'
// backups, restores and deletes, its platform backups and the vault's own
// check. Before each write it reads the vault's mark, but only for a vault
// whose mark this install held: one that never did writes as before
// (RP-256). Once another install has the mark, this one never reads it
// again, and writes nothing there.
type VaultGuard struct {
	Marks  VaultMarks
	Marker VaultMarker
	Now    func() time.Time
	// Taken is told a vault's ID when another install is first seen to
	// have its mark, so the vault's status says so at once. It must not
	// block: a platform backup's goroutine calls it too. Nil is no one.
	Taken func(vaultID string)

	// mu keeps two notes of one takeover, from the engine and a platform
	// backup at once, from both being saved and told.
	mu sync.Mutex
}

// TakenBy answers the install that has taken over the vault, from what this
// install noted: it asks the vault nothing. Empty while none has.
func (g *VaultGuard) TakenBy(ctx context.Context, vaultID, location string) (string, error) {
	if g == nil || g.Marks == nil {
		return "", nil
	}
	known, err := g.Marks.Mark(ctx, vaultID, location)
	if err != nil || known == nil {
		return "", err
	}
	return known.TakenBy, nil
}

// Check answers why this install mustn't write to the vault a reaches, now;
// empty when it may. A vault that answers but can't be used (a *VaultError,
// the mark's object unreadable included) is a reason; any other failure is
// an error, and the caller tries again: whether the vault is still this
// install's isn't known either way.
func (g *VaultGuard) Check(ctx context.Context, a BackupAccess) (reason, message string, err error) {
	if g == nil || g.Marks == nil || g.Marker == nil {
		return "", "", nil
	}
	known, err := g.Marks.Mark(ctx, a.VaultID, resource.BackupVaultSpec{Endpoint: a.Endpoint, Bucket: a.Bucket, Prefix: a.Prefix}.Location())
	if err != nil || known == nil {
		return "", "", err
	}
	if known.TakenBy != "" {
		return ReasonTakenOver, takenOverMessage, nil
	}
	install, err := g.Marks.Install(ctx)
	if err != nil {
		return "", "", err
	}
	cctx, cancel := context.WithTimeout(ctx, vaultCheckTimeout)
	holder, err := g.Marker.ReadVaultMark(cctx, a)
	cancel()
	if ctx.Err() != nil {
		return "", "", ctx.Err()
	}
	if ve, ok := errors.AsType[*VaultError](err); ok {
		return ve.Reason, ve.Message, nil
	}
	if err != nil {
		return "", "", fmt.Errorf("read the vault's owner mark: %w", err)
	}
	// No mark at all: a person removed it. The next platform backup writes
	// it again.
	if holder == "" || holder == install {
		return "", "", nil
	}
	if err := g.noteTaken(ctx, a, holder); err != nil {
		return "", "", err
	}
	return ReasonTakenOver, takenOverMessage, nil
}

// noteTaken records that holder has taken over the vault this install held,
// once, and tells Taken. A note already there is kept as it is.
func (g *VaultGuard) noteTaken(ctx context.Context, a BackupAccess, holder string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	known, err := g.Marks.Mark(ctx, a.VaultID, resource.BackupVaultSpec{Endpoint: a.Endpoint, Bucket: a.Bucket, Prefix: a.Prefix}.Location())
	if err != nil || known == nil || known.TakenBy == holder {
		return err
	}
	now := time.Now
	if g.Now != nil {
		now = g.Now
	}
	at := now().UTC()
	known.TakenBy, known.TakenAt = holder, &at
	if err := g.Marks.SaveMark(ctx, a.VaultID, *known); err != nil {
		return err
	}
	log.Printf("reconcile: backup vault %s: another install (%s) has its owner mark now, so this one writes nothing there", a.VaultID, holder)
	if g.Taken != nil {
		g.Taken(a.VaultID)
	}
	return nil
}

// write answers the access to one vault, for a write: read's, then the
// guard's. reason says why it can't be used.
func (r VaultAccess) write(ctx context.Context, vaultID string) (a BackupAccess, reason, message string, err error) {
	if a, reason, message, err = r.read(ctx, vaultID); err != nil || reason != "" {
		return a, reason, message, err
	}
	reason, message, err = r.Guard.Check(ctx, a)
	return a, reason, message, err
}

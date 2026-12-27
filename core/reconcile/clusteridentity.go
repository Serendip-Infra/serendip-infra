package reconcile

import (
	"context"
	"fmt"
	"log"
	"time"
)

// ClusterIdentity is the Compute capability's view of who Serendip is to the
// cluster it runs on (spec 035 plan decision 11): a credential in Serendip's
// own name, so the cluster can tell its changes from a person's.
type ClusterIdentity interface {
	// WhoAmI asks the cluster whose requests it takes Serendip's to be.
	WhoAmI(ctx context.Context) (string, error)
	// Credential describes the credential in use, without asking the cluster.
	Credential() ClusterCredential
	// Renew replaces the credential while requests go on: the new one is
	// checked against the cluster and stored before it is used, and the old
	// one stays in use when anything fails.
	Renew(ctx context.Context) error
}

// ClusterCredential is what Serendip knows of its credential by itself.
type ClusterCredential struct {
	// Own is false for a credential that isn't in Serendip's name, such as
	// an administrator's. Serendip never renews that one.
	Own                 bool
	NotBefore, NotAfter time.Time
	// Fingerprint tells one certificate from another: its SHA-256, in hex.
	Fingerprint string
}

// RenewAt is when a third of the credential's life is left.
func (c ClusterCredential) RenewAt() time.Time {
	return c.NotAfter.Add(-c.NotAfter.Sub(c.NotBefore) / 3)
}

const (
	// identityCheckEvery bounds one sleep, so a machine that was suspended
	// or whose clock was set notices within the hour.
	identityCheckEvery = time.Hour
	// identityRetryMin is the shortest wait after a renewal that failed.
	identityRetryMin = 10 * time.Second
	// identityRenewLimit ends a renewal the cluster took and never answered.
	identityRenewLimit = time.Minute
	// ClusterIdentityActor is who the audit row of a new credential names.
	ClusterIdentityActor = "system:cluster-identity"
)

// KeepClusterIdentity renews Serendip's credential when a third of its life
// is left, until ctx ends. A failed renewal is tried again after a tenth of
// what's left, between ten seconds and an hour. It returns at once when the
// credential isn't Serendip's own. renewed is called after each new one.
func KeepClusterIdentity(ctx context.Context, id ClusterIdentity, renewed func()) {
	for {
		c := id.Credential()
		if !c.Own {
			return
		}
		wait := time.Until(c.RenewAt())
		if wait <= 0 {
			renewCtx, cancel := context.WithTimeout(ctx, identityRenewLimit)
			err := id.Renew(renewCtx)
			cancel()
			if err == nil {
				renewed()
			}
			if ctx.Err() != nil {
				return
			}
			switch now := id.Credential(); {
			case err != nil:
				log.Printf("cluster identity: not renewed, the one in use ends %s: %v", c.NotAfter.UTC().Format(time.RFC3339), err)
			case !now.NotAfter.After(c.NotAfter):
				err = fmt.Errorf("ends %s, no later than the last", now.NotAfter.UTC().Format(time.RFC3339))
				log.Printf("cluster identity: the renewed one %v; the cluster's own authority may be about to end", err)
			default:
				log.Printf("cluster identity: renewed, valid until %s", now.NotAfter.UTC().Format(time.RFC3339))
				continue
			}
			wait = max(identityRetryMin, time.Until(c.NotAfter)/10)
		}
		select {
		case <-time.After(min(wait, identityCheckEvery)):
		case <-ctx.Done():
			return
		}
	}
}

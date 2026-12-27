package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const clusterIdentityUsage = "usage: serendipd cluster-identity ensure --admin-kubeconfig <path> [--kubeconfig <path>] [--owner <user>] [--wait <duration>] [--lifetime <duration>]"

// clusterRetry is the wait between tries while the cluster doesn't answer.
var clusterRetry = 2 * time.Second

// runClusterIdentity is `serendipd cluster-identity ensure` (spec 035 plan
// decision 11): it makes serendipd's kubeconfig one in Serendip's own name,
// with an administrator's kubeconfig that it only reads. It runs before each
// start, so it waits for a cluster that's starting too, and keeps a good
// identity when the cluster doesn't answer.
func runClusterIdentity(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "ensure" {
		return errors.New(clusterIdentityUsage)
	}
	fs := flag.NewFlagSet("cluster-identity ensure", flag.ContinueOnError)
	fs.SetOutput(stderr)
	adminPath := fs.String("admin-kubeconfig", "", "an administrator's kubeconfig for the cluster, only read")
	path := fs.String("kubeconfig", os.Getenv("SERENDIP_KUBECONFIG"), "serendipd's own kubeconfig, written")
	ownerName := fs.String("owner", "", "the user the file is for (default: whoever runs this)")
	wait := fs.Duration("wait", time.Minute, "how long to wait for the cluster to answer")
	lifetime := fs.Duration("lifetime", kubernetes.IdentityLifetime, "how long a new certificate is asked for")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if *adminPath == "" || *path == "" || fs.NArg() > 0 {
		return errors.New(clusterIdentityUsage)
	}
	if *lifetime < kubernetes.MinIdentityLifetime || *lifetime > kubernetes.IdentityLifetime {
		return fmt.Errorf("--lifetime is between %s and %s", kubernetes.MinIdentityLifetime, kubernetes.IdentityLifetime)
	}
	if same, err := sameFile(*adminPath, *path); err != nil {
		return err
	} else if same {
		return errors.New("--admin-kubeconfig and --kubeconfig are the same file: the administrator's would be lost")
	}
	owner, err := fileOwner(*ownerName, *path)
	if err != nil {
		return err
	}
	admin, err := kubernetes.LoadConfig(*adminPath)
	if err != nil {
		return err
	}

	waitCtx, cancel := context.WithTimeout(ctx, *wait)
	defer cancel()
	var last error
	refused := false
	for {
		made, cred, err := kubernetes.EnsureIdentity(waitCtx, admin, *path, owner, *lifetime)
		if err == nil {
			did := "kept"
			if made {
				did = "made"
			}
			fmt.Fprintf(stdout, "%s: %s the certificate for %s, valid until %s\n", *path, did, kubernetes.ClusterUser, cred.NotAfter.UTC().Format(time.RFC3339))
			return nil
		}
		refused = refused || errors.Is(err, kubernetes.ErrIdentityRefused)
		// An error after the time is up only says so; the one before it
		// says what was wrong.
		if waitCtx.Err() == nil || last == nil {
			last = err
		}
		// What the cluster answered won't change by waiting, except while
		// it starts.
		var answered *kubernetes.StatusError
		if errors.As(err, &answered) && answered.Code < 500 && answered.Code != 429 && answered.Code != 401 && answered.Code != 403 {
			return err
		}
		select {
		case <-time.After(clusterRetry):
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if _, ok := kubernetes.KeptIdentity(*path, admin); ok && !refused && kubernetes.Unanswered(last) {
				fmt.Fprintf(stderr, "serendipd cluster-identity: the cluster doesn't answer, so %s stays as it is: %v\n", *path, last)
				return nil
			}
			return fmt.Errorf("after %s: %w", *wait, last)
		}
	}
}

// sameFile reports whether a and b are one file, through links too. b may
// not exist.
func sameFile(a, b string) (bool, error) {
	fa, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	if fb, err := os.Stat(b); err == nil {
		return os.SameFile(fa, fb), nil
	}
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	return absA == absB, errors.Join(errA, errB)
}

// fileOwner looks name up. Without one, root leaves the file at path with
// the owner it has, or its directory's, so running this by hand never takes
// it away from serendipd; anyone else owns what they write (nil).
func fileOwner(name, path string) (*kubernetes.FileOwner, error) {
	if name == "" {
		return ownerOfPath(path), nil
	}
	u, err := user.Lookup(name)
	if err != nil {
		return nil, err
	}
	uid, errU := strconv.Atoi(u.Uid)
	gid, errG := strconv.Atoi(u.Gid)
	if errU != nil || errG != nil {
		return nil, fmt.Errorf("--owner isn't for this system: user %s has no numeric ID", name)
	}
	return &kubernetes.FileOwner{UID: uid, GID: gid}, nil
}

// noteForeignKubeconfig says so when a restore runs with a kubeconfig that
// isn't Serendip's own: serendipd would then start with it too.
func noteForeignKubeconfig(w io.Writer, path string) {
	cfg, err := kubernetes.LoadConfig(path)
	if err != nil || kubernetes.NewClusterIdentity(nil, cfg, path).Credential().Own {
		return // an unreadable one is the restore's to report
	}
	fmt.Fprintf(w, "note: %s isn't Serendip's own, so the cluster can't tell its changes from an administrator's. Before serendipd starts, make it one: serendipd cluster-identity ensure --admin-kubeconfig <an administrator's> --kubeconfig <serendipd's>\n", path)
}

// keepClusterIdentity says once whose credential serendipd runs with, and
// renews Serendip's own until ctx ends, whatever the install's state. Each
// certificate gets an audit row once running closes, the one made before
// this start too. The channel closes when the store is no longer written.
func keepClusterIdentity(ctx context.Context, running <-chan struct{}, db *sql.DB, id reconcile.ClusterIdentity) <-chan struct{} {
	cred := id.Credential()
	if !cred.Own {
		log.Printf("serendipd: the kubeconfig isn't Serendip's own, so the cluster can't tell its changes from an administrator's; `serendipd cluster-identity ensure` makes one")
		done := make(chan struct{})
		close(done)
		return done
	}
	log.Printf("serendipd: in the cluster as %s, certificate valid until %s", kubernetes.ClusterUser, cred.NotAfter.UTC().Format(time.RFC3339))
	renewed := make(chan struct{}, 1)
	go reconcile.KeepClusterIdentity(ctx, id, func() {
		select {
		case renewed <- struct{}{}:
		default: // one is waiting to be recorded already
		}
	})
	return held(ctx, running, func() { recordClusterCredentials(ctx, db, id, renewed) })
}

// credentialRetry is the wait after an audit row that couldn't be written.
const credentialRetry = time.Minute

func recordClusterCredentials(ctx context.Context, db *sql.DB, id reconcile.ClusterIdentity, renewed <-chan struct{}) {
	ctx = audit.WithInterface(audit.WithActor(ctx, reconcile.ClusterIdentityActor), reconcile.InterfaceName)
	for {
		cred := id.Credential()
		var retry <-chan time.Time
		if err := sqlite.RecordClusterCredential(ctx, db, cred.Fingerprint, cred.NotBefore, cred.NotAfter); err != nil && ctx.Err() == nil {
			log.Printf("serendipd: cluster identity: %v", err)
			retry = time.After(credentialRetry)
		}
		select {
		case <-renewed:
		case <-retry:
		case <-ctx.Done():
			return
		}
	}
}

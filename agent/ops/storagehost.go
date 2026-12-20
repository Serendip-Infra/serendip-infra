package ops

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

const (
	iscsidService    = "iscsid"
	multipathService = "multipathd"
)

// iscsiPrograms are the initiator's service and its command, each where a
// distribution may put it. The storage's own pods run the command on the
// host.
var iscsiPrograms = [][]string{
	{"/usr/sbin/iscsid", "/sbin/iscsid"},
	{"/usr/sbin/iscsiadm", "/sbin/iscsiadm", "/usr/bin/iscsiadm"},
}

// prepareReplicatedStorage sets this machine up for replicated storage
// (spec 032 plan decision 14). Each part is changed only where it isn't
// already as needed, so a second run changes nothing; the result says
// what changed.
func (h Host) prepareReplicatedStorage(ctx context.Context, _ client.Operation, s *run.Session) (run.Outcome, error) {
	for _, paths := range iscsiPrograms {
		if !h.anyExists(paths) {
			return run.Outcome{}, fmt.Errorf("%s isn't installed on this machine: install the package open-iscsi "+
				"(on Debian or Ubuntu: sudo apt-get install open-iscsi), then apply a new plan", paths[0])
		}
	}
	var changed []string
	did := func(what string) {
		changed = append(changed, what)
		s.Progress(what)
	}
	wrote, err := bootstrap.WriteStorageHostFiles(h.Root)
	for _, p := range wrote {
		did("wrote " + p)
	}
	if err != nil {
		return run.Outcome{}, err
	}
	if !bootstrap.StorageModuleLoaded(h.Root) {
		if _, err := h.Run.Run(ctx, Command{Name: "modprobe", Args: []string{bootstrap.ISCSIModule}}); err != nil {
			return run.Outcome{}, fmt.Errorf("load the kernel module %s: %w", bootstrap.ISCSIModule, err)
		}
		did("loaded the kernel module " + bootstrap.ISCSIModule)
	}
	if !h.enabled(ctx, iscsidService) || !h.active(ctx, iscsidService) {
		if _, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"enable", "--now", iscsidService}}); err != nil {
			return run.Outcome{}, fmt.Errorf("start %s: %w", iscsidService, err)
		}
		did("started " + iscsidService + ", now and at every boot")
	}
	if skips, err := h.multipathSkips(ctx); err != nil {
		return run.Outcome{}, err
	} else if !skips {
		// A reload: its other devices stay as they are.
		if _, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"reload", multipathService}}); err != nil {
			return run.Outcome{}, fmt.Errorf("reload %s: %w", multipathService, err)
		}
		did("reloaded " + multipathService)
	}
	var last error
	if !h.wait(ctx, func() bool { last = h.storagePrepared(ctx); return last == nil }) {
		if ctx.Err() != nil {
			return run.Outcome{}, ctx.Err()
		}
		return run.Outcome{}, fmt.Errorf("this machine isn't ready for replicated storage after the changes: %w", last)
	}
	if len(changed) == 0 {
		return storageOutcome("nothing"), nil
	}
	return storageOutcome(strings.Join(changed, "; ")), nil
}

// verifyPrepareReplicatedStorage only checks: what an interrupted run
// changed is no longer known.
func (h Host) verifyPrepareReplicatedStorage(ctx context.Context, _ client.Operation, _ *run.Session) (run.Outcome, error) {
	if err := h.storagePrepared(ctx); err != nil {
		return run.Outcome{}, notDone("%v", err)
	}
	return storageOutcome("not known: the agent restarted while it ran; everything is in place"), nil
}

func storageOutcome(changed string) run.Outcome {
	return run.Outcome{Result: map[string]string{"changed": changed}}
}

// storagePrepared says what this machine lacks for replicated storage, now
// or at its next boot.
func (h Host) storagePrepared(ctx context.Context) error {
	if missing := bootstrap.StorageHostMissing(h.Root); len(missing) > 0 {
		return errors.New("it lacks " + strings.Join(missing, ", "))
	}
	if !h.enabled(ctx, iscsidService) {
		return errors.New(iscsidService + " doesn't start at boot")
	}
	skips, err := h.multipathSkips(ctx)
	if err != nil {
		return err
	}
	if !skips {
		return errors.New(multipathService + " doesn't leave the storage's devices alone")
	}
	return nil
}

// multipathSkips reports whether multipathd leaves the storage's devices
// alone, as the running service lists its rules: the file alone doesn't
// say it was read. True where it doesn't run; it reads the file when it
// starts.
func (h Host) multipathSkips(ctx context.Context) (bool, error) {
	if !h.active(ctx, multipathService) {
		return true, nil
	}
	out, err := h.Run.Run(ctx, Command{Name: "multipathd", Args: []string{"show", "blacklist"}})
	if err != nil {
		return false, fmt.Errorf("read %s's rules: %w", multipathService, err)
	}
	return strings.Contains(out, bootstrap.StorageMultipathRule), nil
}

// enabled reports whether a systemd unit starts at boot.
func (h Host) enabled(ctx context.Context, unit string) bool {
	out, err := h.Run.Run(ctx, Command{Name: "systemctl", Args: []string{"is-enabled", unit}})
	return err == nil && strings.TrimSpace(out) == "enabled"
}

func (h Host) anyExists(paths []string) bool {
	for _, p := range paths {
		if h.exists(p) {
			return true
		}
	}
	return false
}

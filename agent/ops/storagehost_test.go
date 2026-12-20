package ops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/run"
)

// storageHost is a fresh machine: open-iscsi installed, iscsid stopped, and
// multipathd running or not.
func storageHost(t *testing.T, multipath bool) (Host, *fakeRunner) {
	t.Helper()
	r := &fakeRunner{}
	h := host(t, r)
	touch(t, h.Root, "/usr/sbin/iscsid", "/usr/sbin/iscsiadm")
	enabled, rules := false, false
	r.answer = func(c Command) (string, error) {
		switch l := line(c); l {
		case "modprobe iscsi_tcp":
			touch(t, h.Root, "/sys/module/iscsi_tcp/refcnt")
		case "systemctl enable --now iscsid":
			enabled = true
			write(t, h.Root, "/run/iscsid.pid", "77\n")
			write(t, h.Root, "/proc/77/comm", "iscsid\n")
			touch(t, h.Root, "/etc/systemd/system/sysinit.target.wants/iscsid.service")
		case "systemctl is-enabled iscsid":
			if !enabled {
				return "disabled\n", errors.New("exit status 1")
			}
			return "enabled\n", nil
		case "systemctl is-active iscsid":
			if !enabled {
				return "inactive\n", errors.New("exit status 3")
			}
			return "active\n", nil
		case "systemctl is-active multipathd":
			if !multipath {
				return "inactive\n", errors.New("exit status 3")
			}
			return "active\n", nil
		case "systemctl reload multipathd":
			rules = h.exists(bootstrap.StorageMultipathPath)
		case "multipathd show blacklist":
			if rules {
				return "device rules:\n- blacklist:\n\t(config file rule) IET:VIRTUAL-DISK\n", nil
			}
			return "device rules:\n- blacklist:\n\t(default) SGI:Universal Xport\n", nil
		default:
			t.Errorf("unexpected command %q", l)
		}
		return "", nil
	}
	return h, r
}

// changes are the commands that change the machine.
func changes(r *fakeRunner) []string {
	return slices.DeleteFunc(r.lines(), func(l string) bool {
		return strings.Contains(l, " is-") || strings.Contains(l, " show ")
	})
}

// T016's Verify at unit level: the second run changes nothing.
func TestPrepareReplicatedStorage_Twice(t *testing.T) {
	for _, multipath := range []bool{true, false} {
		h, r := storageHost(t, multipath)
		s, _ := session("")
		op := operation("prepareReplicatedStorage", nil)
		if _, err := h.verifyPrepareReplicatedStorage(context.Background(), op, s); !errors.Is(err, run.ErrNotDone) {
			t.Errorf("verify on a fresh machine: %v", err)
		}
		out, err := h.prepareReplicatedStorage(context.Background(), op, s)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"modprobe iscsi_tcp", "systemctl enable --now iscsid"}
		if multipath {
			want = append(want, "systemctl reload multipathd")
		}
		equal(t, "first run", changes(r), want)
		if !strings.Contains(out.Result["changed"], "started iscsid") {
			t.Errorf("changed %q", out.Result["changed"])
		}
		file := filepath.Join(h.Root, filepath.FromSlash(bootstrap.StorageMultipathPath))
		before, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		r.cmds = nil
		out, err = h.prepareReplicatedStorage(context.Background(), op, s)
		if err != nil || out.Result["changed"] != "nothing" || len(changes(r)) != 0 {
			t.Errorf("second run: %+v, %v, %q", out, err, changes(r))
		}
		if after, err := os.Stat(file); err != nil || !after.ModTime().Equal(before.ModTime()) {
			t.Errorf("the second run wrote the file again: %v", err)
		}
		if _, err := h.verifyPrepareReplicatedStorage(context.Background(), op, s); err != nil {
			t.Errorf("verify after: %v", err)
		}
	}
}

// Without open-iscsi nothing is touched, and the error says what to install.
func TestPrepareReplicatedStorage_NoInitiator(t *testing.T) {
	r := &fakeRunner{}
	h := host(t, r)
	s, _ := session("")
	_, err := h.prepareReplicatedStorage(context.Background(), operation("prepareReplicatedStorage", nil), s)
	if err == nil || !strings.Contains(err.Error(), "apt-get install open-iscsi") {
		t.Errorf("error %v", err)
	}
	if len(r.lines()) != 0 || h.exists(bootstrap.StorageModulePath) {
		t.Errorf("the machine was touched: %q", r.lines())
	}
}

// multipathd that never takes the exception fails the operation.
func TestPrepareReplicatedStorage_MultipathKeepsItsRules(t *testing.T) {
	h, r := storageHost(t, true)
	answer := r.answer
	r.answer = func(c Command) (string, error) {
		if line(c) == "systemctl reload multipathd" {
			return "", nil
		}
		return answer(c)
	}
	s, _ := session("")
	_, err := h.prepareReplicatedStorage(context.Background(), operation("prepareReplicatedStorage", nil), s)
	if err == nil || !strings.Contains(err.Error(), "doesn't leave the storage's devices alone") {
		t.Errorf("error %v", err)
	}
}

//go:build unix

package main

import (
	"os"
	"path/filepath"
	"syscall"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// ownerOfPath is, for root, the owner of the file at path, or of its
// directory when there's no file. Nil for anyone else.
func ownerOfPath(path string) *kubernetes.FileOwner {
	if os.Geteuid() != 0 {
		return nil
	}
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		if fi, err = os.Stat(filepath.Dir(path)); err != nil {
			return nil
		}
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return &kubernetes.FileOwner{UID: int(st.Uid), GID: int(st.Gid)}
	}
	return nil
}

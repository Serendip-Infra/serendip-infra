package main

import (
	"errors"
	"fmt"
	"os"
)

// errStoreLocked: another serendipd, or a restore, has the store.
var errStoreLocked = errors.New("another serendipd or a restore is using this store")

// lockPath is the file whose lock says the store is in use. The lock is
// the operating system's, so it ends with the process, however it ends.
func lockPath(dbPath string) string { return dbPath + ".lock" }

// lockStore takes the store's lock without waiting, and answers how to give
// it back. errStoreLocked when it's held (spec 038 plan decision 8).
func lockStore(dbPath string) (unlock func(), err error) {
	f, err := os.OpenFile(lockPath(dbPath), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("the store's lock %s: %w", lockPath(dbPath), err)
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return func() { unlockFile(f); f.Close() }, nil
}

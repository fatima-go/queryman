//go:build darwin || linux || freebsd || openbsd || netbsd || dragonfly

package queryman

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// All cooperating test binaries on this machine must lock before inspecting
// VM state. The kernel releases the lock even if the helper is killed.
func lockMySQL(ctx context.Context) (string, func(), error) {
	root, err := os.UserCacheDir()
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Join(root, "queryman")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "mysql.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return "", nil, err
	}
	unlock := func() { file.Close() }
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			unlock()
			return "", nil, err
		}
		select {
		case <-ctx.Done():
			unlock()
			return "", nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	// Scope stale-container removal to this lock, including on shared engines.
	path := filepath.Join(dir, "mysql.owner")
	id, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || (err == nil && len(id) == 0) {
		id = []byte(rand.Text())
		err = os.WriteFile(path, id, 0600)
	}
	if err != nil {
		unlock()
		return "", nil, err
	}
	return string(id), unlock, nil
}

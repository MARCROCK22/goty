//go:build darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd

package testutil

import (
	"os"
	"syscall"
)

// sharedCacheSupported reports whether tryLock can lock files, so that runs
// can share a suite's build cache. The build constraint is the one under which
// cmd/go locks files with flock (cmd/go/internal/lockedfile).
const sharedCacheSupported = true

// tryLock takes an exclusive lock on the file path, creating it if needed,
// without waiting. ok reports whether it got the lock; unlock releases it. The
// system also releases the lock when the process ends, however it ends, so a
// killed run never leaves the cache locked.
func tryLock(path string) (unlock func(), ok bool) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o666)
	if err != nil {
		return nil, false
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		f.Close()
		return nil, false
	}
	// Closing the file releases the lock. unlock keeps f reachable, so the
	// file's finalizer cannot close it earlier.
	return func() { f.Close() }, true
}

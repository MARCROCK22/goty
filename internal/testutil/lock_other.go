//go:build !(darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd)

package testutil

// sharedCacheSupported reports whether tryLock can lock files. Here it cannot,
// so every run uses a private build cache.
const sharedCacheSupported = false

// tryLock always fails: this system has no flock.
func tryLock(path string) (unlock func(), ok bool) {
	return nil, false
}

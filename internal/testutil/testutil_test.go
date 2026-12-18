package testutil

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestRemoveStale(t *testing.T) {
	tmp := t.TempDir()
	now := time.Now()
	old := now.Add(-staleAge - time.Minute)
	recent := now.Add(-staleAge + time.Minute)
	entries := []struct {
		name    string
		dir     bool
		modTime time.Time
		removed bool
	}{
		{"goty-x-old", true, old, true},
		{"goty-x-recent", true, recent, false},
		{"goty-y-old", true, old, false}, // another prefix
		{"goty-x-file", false, old, false},
	}
	for _, e := range entries {
		path := filepath.Join(tmp, e.name)
		if e.dir {
			if err := os.MkdirAll(filepath.Join(path, "gocache", "00"), 0o777); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, nil, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, e.modTime, e.modTime); err != nil {
			t.Fatal(err)
		}
	}

	removeStale(tmp, "goty-x-", now)

	for _, e := range entries {
		_, err := os.Stat(filepath.Join(tmp, e.name))
		switch {
		case e.removed && err == nil:
			t.Errorf("%s was not removed", e.name)
		case !e.removed && err != nil:
			t.Errorf("%s: %v", e.name, err)
		}
	}
}

func TestRemoveStaleMissingDir(t *testing.T) {
	removeStale(filepath.Join(t.TempDir(), "missing"), "goty-", time.Now())
}

func TestPruneExecutables(t *testing.T) {
	cache := t.TempDir()
	dirs := []string{
		"ab/0123-d",   // a cached executable
		"fuzz/abc-d",  // not a shard: left alone
		"cd/4567-d/x", // nested inside an executable directory
	}
	files := []string{
		"ab/0123-d/prog",
		"ab/89ab-d", // an output stored as a file
		"ab/89ab-a", // an index entry
		"README",
	}
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(cache, d), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(cache, f), []byte("data"), 0o666); err != nil {
			t.Fatal(err)
		}
	}

	PruneExecutables(cache)

	for _, gone := range []string{"ab/0123-d", "cd/4567-d"} {
		if _, err := os.Stat(filepath.Join(cache, gone)); err == nil {
			t.Errorf("%s was not removed", gone)
		}
	}
	for _, kept := range []string{"fuzz/abc-d", "ab/89ab-d", "ab/89ab-a", "README"} {
		if _, err := os.Stat(filepath.Join(cache, kept)); err != nil {
			t.Errorf("%s: %v", kept, err)
		}
	}
	PruneExecutables(filepath.Join(cache, "missing"))
}

// TestPruneExecutablesRealCache checks the cache layout PruneExecutables
// relies on against the go command in use.
func TestPruneExecutablesRealCache(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a program with an empty build cache")
	}
	cache, src := t.TempDir(), filepath.Join(t.TempDir(), "hello.go")
	if err := os.WriteFile(src, []byte("package main\n\nfunc main() { println(\"hello\") }\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	goRun := func() {
		t.Helper()
		cmd := exec.Command("go", "run", src)
		cmd.Env = append(os.Environ(), "GOFLAGS=", "GOTOOLCHAIN=local", "GOCACHE="+cache)
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != "hello\n" {
			t.Fatalf("go run: %v\n%s", err, out)
		}
	}
	executables := func() []string {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(cache, "??", "*-d", "hello*"))
		if err != nil {
			t.Fatal(err)
		}
		return found
	}

	goRun()
	if found := executables(); len(found) != 1 {
		t.Fatalf("after go run, the cache holds executables %q; want one at GOCACHE/XX/ID-d/hello", found)
	}
	PruneExecutables(cache)
	if found := executables(); len(found) != 0 {
		t.Fatalf("after PruneExecutables, the cache still holds %q", found)
	}
	goRun() // a pruned entry must be a cache miss, not an error
}

func TestCloseDiscardsLargeCache(t *testing.T) {
	defer func(limit int64) { cacheLimit = limit }(cacheLimit)
	cacheLimit = 10
	for _, tc := range []struct {
		size int
		kept bool
	}{{10, true}, {11, false}} {
		unlocked := false
		w := &Workspace{Dir: t.TempDir(), GOCACHE: t.TempDir(), unlock: func() { unlocked = true }}
		entry := filepath.Join(w.GOCACHE, "ab", "0123-a")
		if err := os.MkdirAll(filepath.Dir(entry), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(entry, make([]byte, tc.size), 0o666); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(w.Dir); err == nil {
			t.Errorf("size %d: Close left the temporary directory", tc.size)
		}
		if _, err := os.Stat(w.GOCACHE); (err == nil) != tc.kept {
			t.Errorf("size %d: cache kept = %v, want %v", tc.size, err == nil, tc.kept)
		}
		if !unlocked {
			t.Errorf("size %d: Close did not release the lock", tc.size)
		}
	}
}

func TestSuiteCache(t *testing.T) {
	base := t.TempDir()
	shared := filepath.Join(base, "goty-tests", "s")

	dir1 := t.TempDir()
	cache1, unlock1 := suiteCache(base, "s", dir1)
	if !sharedCacheSupported {
		if cache1 != filepath.Join(dir1, "gocache") || unlock1 != nil {
			t.Fatalf("without file locks: got cache %s, want the private one", cache1)
		}
		return
	}
	if cache1 != shared || unlock1 == nil {
		t.Fatalf("first run: got cache %s (locked %v), want %s, locked", cache1, unlock1 != nil, shared)
	}

	// A second run while the first holds the lock gets a private cache.
	dir2 := t.TempDir()
	if cache2, unlock2 := suiteCache(base, "s", dir2); cache2 != filepath.Join(dir2, "gocache") || unlock2 != nil {
		t.Errorf("second run: got cache %s (locked %v), want the private one in %s", cache2, unlock2 != nil, dir2)
	}
	// Another suite has its own lock.
	if cache, unlock := suiteCache(base, "other", t.TempDir()); unlock == nil {
		t.Errorf("another suite: got cache %s, want its shared one", cache)
	} else {
		unlock()
	}

	unlock1()
	cache3, unlock3 := suiteCache(base, "s", t.TempDir())
	if cache3 != shared || unlock3 == nil {
		t.Fatalf("after unlock: got cache %s (locked %v), want %s, locked", cache3, unlock3 != nil, shared)
	}
	unlock3()

	if cache, unlock := suiteCache("", "s", dir1); cache != filepath.Join(dir1, "gocache") || unlock != nil {
		t.Errorf("no user cache directory: got cache %s, want the private one", cache)
	}
}

// lockHelperEnv makes the test binary run as TestTryLockAcrossProcesses's
// helper: it locks the file the variable names, says so, and waits.
const lockHelperEnv = "GOTY_TESTUTIL_LOCK_HELPER"

func TestTryLockAcrossProcesses(t *testing.T) {
	if path := os.Getenv(lockHelperEnv); path != "" {
		if _, ok := tryLock(path); !ok {
			os.Exit(3)
		}
		os.Stdout.WriteString("locked\n")
		// The parent kills the helper; the sleep bounds its life should the
		// parent die first.
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	if !sharedCacheSupported {
		t.Skip("no file locks on this system")
	}
	if testing.Short() {
		t.Skip("starts a helper process")
	}
	path := filepath.Join(t.TempDir(), "suite.lock")
	helper := exec.Command(os.Args[0], "-test.run=^TestTryLockAcrossProcesses$")
	helper.Env = append(os.Environ(), lockHelperEnv+"="+path)
	stdout, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatal(err)
	}
	defer helper.Process.Kill()
	line := make([]byte, len("locked\n"))
	if _, err := io.ReadFull(stdout, line); err != nil || string(line) != "locked\n" {
		t.Fatalf("helper did not lock: %q, %v", line, err)
	}

	if unlock, ok := tryLock(path); ok {
		unlock()
		t.Fatal("got the lock while another process holds it")
	}
	// The lock goes with the process, as when go test -timeout kills a run.
	if err := helper.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	helper.Wait()
	unlock, ok := tryLock(path)
	if !ok {
		t.Fatal("lock still held after its process was killed")
	}
	unlock()
}

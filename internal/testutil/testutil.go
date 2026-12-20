// Package testutil holds helpers shared by goty's test suites.
package testutil

import (
	"bytes"
	"errors"
	"fmt"
	goscanner "go/scanner"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/MARCROCK22/goty/internal/syntax/scanner"
)

// AbsPath returns an absolute path of this system for one with slashes, such as
// /w/x.go: on Windows, C:\w\x.go.
func AbsPath(path string) string {
	if runtime.GOOS == "windows" {
		path = "C:" + path
	}
	return filepath.FromSlash(path)
}

// UsesKeywords reports whether src, the source of a .go file, has a name that is a
// keyword of goty, such as a variable called in. A .gty file cannot have it, so the
// suites that turn .go files into .gty files leave such a file as it is.
func UsesKeywords(src []byte) bool {
	var s goscanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, func(token.Position, string) {}, 0)
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			return false
		}
		if tok == token.IDENT && scanner.IsKeyword(lit) {
			return true
		}
	}
}

// NotExist returns what the system says of a file that does not exist.
func NotExist() string {
	_, err := os.Stat("a file that does not exist")
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) {
		return "no error"
	}
	return pathErr.Err.Error()
}

var (
	gorootOnce sync.Once
	goroot     string
	gorootErr  error
)

// GOROOT returns the root of the Go toolchain that the go command on PATH
// uses, as reported by `go env GOROOT`.
func GOROOT() (string, error) {
	gorootOnce.Do(func() {
		out, err := exec.Command("go", "env", "GOROOT").Output()
		if err != nil {
			gorootErr = fmt.Errorf("go env GOROOT: %w", err)
			return
		}
		goroot = strings.TrimSpace(string(out))
		if goroot == "" {
			gorootErr = fmt.Errorf("go env GOROOT printed nothing")
		}
	})
	return goroot, gorootErr
}

// GoTests returns the directory GOROOT/test, with the tests of the compiler, or an
// empty string if there is none: a toolchain that the go command has downloaded
// by itself does not have it. In CI that is an error, so that nothing stops being
// tested there.
func GoTests() (string, error) {
	root, err := GOROOT()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "test")
	if _, err := os.Stat(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) && os.Getenv("CI") == "" {
			return "", nil
		}
		return "", err
	}
	return dir, nil
}

// GoFiles returns every .go file in GOROOT/src and in GOROOT/test, if there is
// one, including testdata and the tests that are meant not to compile.
func GoFiles() ([]string, error) {
	root, err := GOROOT()
	if err != nil {
		return nil, err
	}
	tests, err := GoTests()
	if err != nil {
		return nil, err
	}
	dirs := []string{filepath.Join(root, "src")}
	if tests != "" {
		dirs = append(dirs, tests)
	}
	var files []string
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") {
				files = append(files, path)
			}
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	if len(files) < 8000 {
		return nil, fmt.Errorf("found only %d .go files in %s", len(files), root)
	}
	return files, nil
}

// Workspace holds what one run of a test binary that drives goty needs: a
// temporary directory with the goty binary, and a Go build cache.
//
// The suites do not use the user's build cache because, since Go 1.24, go run
// keeps every executable it links there. The suites run thousands of programs
// from fresh temporary directories, so none of those entries is ever reused:
// a full conformance run would leave gigabytes behind until go trims entries
// unused for five days. Instead each suite has its own cache, kept between
// runs so compiled packages stay warm, from which the suites remove the
// executables (see PruneExecutables). A run holds a lock on that cache, so no
// other run uses it while executables are removed; a run that finds it locked
// uses a private cache in its temporary directory.
type Workspace struct {
	Dir     string // the run's temporary files
	Goty    string // the goty binary
	GOCACHE string // build cache for the go and goty commands under test

	unlock func() // releases the lock on the suite's cache; nil for a private cache
}

// staleAge is how old a run's temporary directory must be for NewWorkspace to
// treat it as left behind. A test binary killed by go test -timeout skips
// TestMain's cleanup; runs end long before this age.
const staleAge = 6 * time.Hour

// cacheLimit is the size past which Close discards the suite's build cache,
// so the next run starts with an empty one. Besides the executables, which
// the suites remove, a full conformance run leaves about 250 MB of packages
// that later runs do not reuse (the programs' own, built in fresh temporary
// directories); go removes them only after five days unused, so without the
// limit the cache would grow with every run. A variable for tests.
var cacheLimit int64 = 1 << 30

// NewWorkspace prepares a run of the suite called name. The build cache is
// goty-tests/NAME under the user's cache directory, unless another run holds
// it or there is no such directory; the run then uses a private cache inside
// its temporary directory. Temporary directories of the suite older than
// staleAge are removed first. Call it from TestMain so goty is built once per
// test package, and call Close when the tests end.
func NewWorkspace(name string) (*Workspace, error) {
	prefix := "goty-" + name + "-"
	tmp := os.TempDir()
	removeStale(tmp, prefix, time.Now())
	dir, err := os.MkdirTemp(tmp, prefix+"*")
	if err != nil {
		return nil, err
	}
	w := &Workspace{Dir: dir}
	base, _ := os.UserCacheDir()
	w.GOCACHE, w.unlock = suiteCache(base, name, dir)
	if w.unlock != nil {
		// Executables left by a run that was killed before Close.
		PruneExecutables(w.GOCACHE)
	}
	w.Goty, err = buildGoty(dir)
	if err == nil {
		err = w.warm()
	}
	if err != nil {
		w.Close()
		return nil, err
	}
	return w, nil
}

// suiteCache returns the build cache for a run of the suite name whose
// temporary directory is dir. It is the shared cache goty-tests/NAME under
// base, the user's cache directory, if the run can lock it; unlock then
// releases the lock. Otherwise it is a private cache in dir and unlock is nil.
func suiteCache(base, name, dir string) (gocache string, unlock func()) {
	private := filepath.Join(dir, "gocache")
	if base == "" {
		return private, nil
	}
	root := filepath.Join(base, "goty-tests")
	if err := os.MkdirAll(root, 0o777); err != nil {
		return private, nil
	}
	unlock, ok := tryLock(filepath.Join(root, name+".lock"))
	if !ok {
		return private, nil
	}
	return filepath.Join(root, name), unlock
}

// warmPackages are compiled into the build cache before the tests start. They
// and their dependencies (runtime, reflect, sync, time, ...) are what nearly
// every test program needs; with an empty cache each of the parallel tests
// would compile them on its own.
var warmPackages = []string{"fmt", "os", "testing"}

// warm compiles warmPackages into the build cache, with the settings the
// suites pin down for the commands under test so the cache keys match.
func (w *Workspace) warm() error {
	cmd := exec.Command("go", append([]string{"build"}, warmPackages...)...)
	cmd.Env = append(os.Environ(), "GOFLAGS=", "GOTOOLCHAIN=local", "GOCACHE="+w.GOCACHE)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("warming the build cache: %v\n%s", err, out)
	}
	return nil
}

// Close removes the run's temporary directory, with a private cache. For the
// suite's shared cache, it removes the executables cached during the run,
// discards the cache if it is larger than cacheLimit, and releases the lock.
// Call it when no command of the run is still using the cache.
func (w *Workspace) Close() error {
	err := os.RemoveAll(w.Dir)
	if w.unlock != nil {
		PruneExecutables(w.GOCACHE)
		if size, sizeErr := dirSize(w.GOCACHE); sizeErr == nil && size > cacheLimit {
			if rmErr := os.RemoveAll(w.GOCACHE); err == nil {
				err = rmErr
			}
		}
		w.unlock()
		w.unlock = nil
	}
	return err
}

// PruneExecutables removes the executables that go run stored in the build
// cache gocache. cmd/go keeps an executable in a directory GOCACHE/XX/ID-d,
// where every other output is a file; a removed entry is a cache miss, so go
// links the program again. Call it only when no go command is using gocache:
// one could be about to run an executable it found there. For a Workspace's
// cache that means between the run's own commands; its lock keeps other runs
// out.
func PruneExecutables(gocache string) {
	shards, err := os.ReadDir(gocache)
	if err != nil {
		return
	}
	for _, shard := range shards {
		if !shard.IsDir() || len(shard.Name()) != 2 {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(gocache, shard.Name()))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && strings.HasSuffix(e.Name(), "-d") {
				os.RemoveAll(filepath.Join(gocache, shard.Name(), e.Name()))
			}
		}
	}
}

// dirSize returns the total size of the regular files under dir.
func dirSize(dir string) (int64, error) {
	var size int64
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			size += info.Size()
		}
		return nil
	})
	return size, err
}

// removeStale removes the directories in tmp whose name starts with prefix
// and that were last modified more than staleAge before now.
func removeStale(tmp, prefix string, now time.Time) {
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		info, err := e.Info()
		if err == nil && now.Sub(info.ModTime()) > staleAge {
			os.RemoveAll(filepath.Join(tmp, e.Name()))
		}
	}
}

// buildGoty compiles cmd/goty into dir and returns the path of the binary.
func buildGoty(dir string) (string, error) {
	root, err := ModuleRoot()
	if err != nil {
		return "", err
	}
	exe := filepath.Join(dir, "goty")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", exe, "./cmd/goty")
	cmd.Dir = root
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("building goty: %v\n%s", err, out.Bytes())
	}
	return exe, nil
}

// ModuleRoot returns the directory that holds goty's go.mod. It walks up from
// the current directory, which go test sets to the package under test.
func ModuleRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && bytes.HasPrefix(data, []byte("module github.com/MARCROCK22/goty\n")) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no go.mod of goty above the current directory")
		}
		dir = parent
	}
}

// CgoWorks reports whether go can build packages with C code here.
func CgoWorks() bool {
	out, err := exec.Command("go", "env", "CGO_ENABLED", "CC").Output()
	if err != nil {
		return false
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 || fields[0] != "1" {
		return false
	}
	_, err = exec.LookPath(fields[1])
	return err == nil
}

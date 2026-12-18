package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"goty/internal/transpile"
)

// overlay is a translated set of .goty files ready to hand to the go command.
type overlay struct {
	path  string // the overlay JSON file, for -overlay
	dir   string // temporary directory holding path and the translated files
	files []translated
}

// translated is a .goty file of an overlay.
type translated struct {
	goty   string // its path
	source string // the file with its contents: see userOverlay.source
	text   []byte // its contents
	result *transpile.Result
	path   string // the file with the translation
}

// overlayName is the name of the overlay JSON file in its directory.
const overlayName = "overlay.json"

// remove deletes the temporary files of the overlay.
func (o *overlay) remove() { os.RemoveAll(o.dir) }

// overlayJSON is the format the go command reads with -overlay
// (see `go help build`).
type overlayJSON struct {
	Replace map[string]string
}

// prepareOverlay finds the .goty files the go command may need, translates
// them into a temporary directory and writes the overlay JSON that maps each
// virtual .go path to its translation. It returns nil when there is nothing to
// translate, in which case the go command must run unchanged.
//
// workDir is the directory the go command runs in (after -C). The files come
// from two places: the .goty files named on the command line, and every .goty
// file in the main module or workspace modules, so that imported packages
// written in goty build too. Files are looked up as the go command would with
// the user's -overlay, if any: see userOverlay.
func prepareOverlay(goBin, workDir string, inv *invocation, env []string) (*overlay, error) {
	set, err := findSources(goBin, workDir, inv.fileArgs(), inv.userOverlay, env)
	if err != nil || len(set.paths) == 0 {
		return nil, err
	}
	return set.write(workDir, transpile.Translate)
}

// sources are the .goty files a command may need.
type sources struct {
	user  userOverlay
	paths []string // sorted
}

// findSources finds the .goty files for a go command that runs in workDir:
// see prepareOverlay. fileArgs are the ones named on the command line, and
// overlayFile is the user's -overlay file, or "".
func findSources(goBin, workDir string, fileArgs []string, overlayFile string, env []string) (*sources, error) {
	user, userErr := readUserOverlay(workDir, overlayFile)
	// With an unusable -overlay file, look for .goty files on disk only. If
	// there are none, go runs unchanged and reports the problem itself.

	files := make(map[string]bool) // absolute paths of .goty files
	for _, arg := range fileArgs {
		path := arg
		if !filepath.IsAbs(path) {
			path = filepath.Join(workDir, path)
		}
		path = filepath.Clean(path)
		if backing, ok := user[path]; ok {
			if backing == "" {
				// What go says of a file argument its overlay deletes.
				return nil, &fs.PathError{Op: "stat", Path: arg, Err: fs.ErrNotExist}
			}
			files[path] = true
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			var pe *fs.PathError
			if errors.As(err, &pe) {
				return nil, &fs.PathError{Op: pe.Op, Path: arg, Err: pe.Err}
			}
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", arg)
		}
		files[path] = true
	}

	for _, root := range moduleDirs(goBin, workDir, env) {
		if err := findGotyFiles(root, user, files); err != nil {
			return nil, err
		}
	}
	if len(files) > 0 && userErr != nil {
		return nil, userErr
	}
	return &sources{user: user, paths: slices.Sorted(maps.Keys(files))}, nil
}

// write translates the files with translate and writes the translations and
// the overlay JSON into a temporary directory.
func (set *sources) write(workDir string, translate func(name string, src []byte, mode transpile.Mode) (*transpile.Result, error)) (*overlay, error) {
	replace := make(map[string]string, len(set.user)+len(set.paths))
	for from, to := range set.user {
		replace[from] = to
	}

	tmp, err := os.MkdirTemp("", "goty-overlay-")
	if err != nil {
		return nil, err
	}
	ov := &overlay{dir: tmp, path: filepath.Join(tmp, overlayName)}
	fail := func(err error) (*overlay, error) {
		ov.remove()
		return nil, err
	}

	ov.files = make([]translated, len(set.paths))
	errs := make([]error, len(set.paths))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(set.paths)) {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(set.paths) {
					return
				}
				path := filepath.Join(tmp, fmt.Sprintf("%04d_%s", i, filepath.Base(goName(set.paths[i]))))
				ov.files[i], errs[i] = set.translateFile(workDir, set.paths[i], path, translate)
			}
		})
	}
	wg.Wait()
	for i, f := range ov.files {
		if errs[i] != nil {
			return fail(errs[i])
		}
		replace[goName(f.goty)] = f.path
	}

	data, err := json.MarshalIndent(overlayJSON{Replace: replace}, "", "\t")
	if err != nil {
		return fail(err)
	}
	if err := os.WriteFile(ov.path, data, 0o644); err != nil {
		return fail(err)
	}
	return ov, nil
}

// translateFile translates the .goty file gotyPath and writes the translation
// to path.
func (set *sources) translateFile(workDir, gotyPath, path string, translate func(name string, src []byte, mode transpile.Mode) (*transpile.Result, error)) (translated, error) {
	goPath := goName(gotyPath)
	if backing, ok := set.user[goPath]; ok {
		if backing != "" {
			return translated{}, fmt.Errorf("-overlay file also replaces %s, the translation of %s",
				displayPath(workDir, goPath), displayPath(workDir, gotyPath))
		}
		// The overlay deletes goPath; the translation takes its place.
	} else if _, err := os.Lstat(goPath); err == nil {
		return translated{}, fmt.Errorf("both %s and %s exist; remove one of them",
			displayPath(workDir, gotyPath), displayPath(workDir, goPath))
	}
	// A .goty file from the overlay is translated under the name of its
	// backing file, as go compiles a .go file from an overlay: compiler errors
	// and relative //line directives then refer to the backing file, and go
	// vet, which reads the sources of cgo packages again from disk by those
	// names, finds it.
	source := set.user.source(gotyPath)
	src, err := os.ReadFile(source)
	if err != nil {
		return translated{}, err
	}
	res, err := translate(source, src, transpile.Build)
	if err != nil {
		return translated{}, err
	}
	if err := os.WriteFile(path, res.Go, 0o644); err != nil {
		return translated{}, err
	}
	return translated{goty: gotyPath, source: source, text: src, result: res, path: path}, nil
}

// userOverlay is the -overlay file given by the user: its Replace map, with
// every path made absolute and clean. The go command builds as if each path it
// replaces exists with the contents of its backing file, or does not exist if
// the backing path is empty; goty looks for .goty files the same way, so that
// a .goty file can come from an overlay, as editors send unsaved files. Such a
// file is translated under its backing file's name (see prepareOverlay).
type userOverlay map[string]string

// readUserOverlay reads the -overlay file name, relative to workDir. It
// returns an empty overlay when name is "".
func readUserOverlay(workDir, name string) (userOverlay, error) {
	if name == "" {
		return nil, nil
	}
	path := name
	if !filepath.IsAbs(path) {
		path = filepath.Join(workDir, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading -overlay file: %w", err)
	}
	var o overlayJSON
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("parsing -overlay file %s: %w", name, err)
	}
	user := make(userOverlay, len(o.Replace))
	for from, to := range o.Replace {
		// The go command resolves relative paths in the overlay against its
		// working directory; make both absolute so the merged file can live
		// anywhere.
		if !filepath.IsAbs(from) {
			from = filepath.Join(workDir, from)
		}
		if to != "" && !filepath.IsAbs(to) {
			to = filepath.Join(workDir, to)
		}
		user[filepath.Clean(from)] = to
	}
	return user, nil
}

// exists reports whether path exists for the go command: as the overlay says
// if it replaces path, otherwise on disk, checked with stat (os.Stat or
// os.Lstat).
func (u userOverlay) exists(path string, stat func(string) (fs.FileInfo, error)) bool {
	if backing, ok := u[path]; ok {
		return backing != ""
	}
	_, err := stat(path)
	return err == nil
}

// source returns the file that holds the contents of path: its backing file
// if the overlay replaces it, otherwise path itself.
func (u userOverlay) source(path string) string {
	if backing, ok := u[path]; ok && backing != "" {
		return backing
	}
	return path
}

// moduleDirs returns the root directories of the main modules: the current
// module, or every module of the go.work workspace. It returns nil outside a
// module, or if the go command cannot load the module; the real go command
// then reports the problem itself.
func moduleDirs(goBin, workDir string, env []string) []string {
	cmd := exec.Command(goBin, "list", "-m", "-f", "{{.Dir}}")
	cmd.Dir = workDir
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var dirs []string
	for _, line := range strings.Split(string(bytes.TrimSpace(out)), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			dirs = append(dirs, line)
		}
	}
	return dirs
}

// findGotyFiles adds to files every .goty file under root that belongs to the
// module rooted there, on disk or in the user overlay. It skips what the go
// command skips when it expands ./... : directories whose names begin with "."
// or "_", testdata, vendor and nested modules. Files whose names begin with
// "." or "_" are ignored by the go command, so they are skipped too.
func findGotyFiles(root string, user userOverlay, files map[string]bool) error {
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if path == root {
				return err
			}
			return nil // unreadable subdirectory: the go command reports it if it matters
		}
		name := d.Name()
		if d.IsDir() {
			if path == root {
				return nil
			}
			if skippedDir(name) {
				return filepath.SkipDir
			}
			if user.exists(filepath.Join(path, "go.mod"), os.Stat) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isGotyName(name) {
			return nil
		}
		if _, ok := user[path]; ok {
			return nil // the overlay decides; see below
		}
		info, err := os.Stat(path) // follows symlinks, like the go command
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		files[filepath.Clean(path)] = true
		return nil
	})
	if err != nil {
		return err
	}
	for path, backing := range user {
		if backing != "" && isGotyName(filepath.Base(path)) && inModuleTree(root, path, user) {
			files[path] = true
		}
	}
	return nil
}

// inModuleTree reports whether the go command would see path, a file, when
// it expands root/... : path lies under root, outside the directories
// findGotyFiles skips.
func inModuleTree(root, path string, user userOverlay) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	dir := root
	parts := strings.Split(rel, string(filepath.Separator))
	for _, name := range parts[:len(parts)-1] {
		dir = filepath.Join(dir, name)
		if skippedDir(name) || user.exists(filepath.Join(dir, "go.mod"), os.Stat) {
			return false
		}
	}
	return true
}

// skippedDir reports whether the go command skips a directory with this name
// when it expands a ./... pattern.
func skippedDir(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "vendor"
}

// isGotyName reports whether a file with this name is a .goty file the go
// command would consider: not one whose name begins with "." or "_".
func isGotyName(name string) bool {
	return strings.HasSuffix(name, ".goty") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_")
}

// displayPath shortens path to be relative to dir when it lies inside dir.
func displayPath(dir, path string) string {
	if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

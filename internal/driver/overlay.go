package driver

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"goty/internal/transpile"
)

// overlay is a translated set of .goty files ready to hand to the go command.
type overlay struct {
	path string // the overlay JSON file, for -overlay
	dir  string // temporary directory holding path and the translated files
}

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
// written in goty build too.
func prepareOverlay(goBin, workDir string, inv *invocation, env []string) (*overlay, error) {
	files := make(map[string]bool) // absolute paths of .goty files

	for _, arg := range inv.fileArgs() {
		path := arg
		if !filepath.IsAbs(path) {
			path = filepath.Join(workDir, path)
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
		files[filepath.Clean(path)] = true
	}

	for _, root := range moduleDirs(goBin, workDir, env) {
		if err := findGotyFiles(root, files); err != nil {
			return nil, err
		}
	}
	if len(files) == 0 {
		return nil, nil
	}

	replace := make(map[string]string)
	userTargets := make(map[string]bool) // user overlay paths, made absolute
	if inv.userOverlay != "" {
		userPath := inv.userOverlay
		if !filepath.IsAbs(userPath) {
			userPath = filepath.Join(workDir, userPath)
		}
		data, err := os.ReadFile(userPath)
		if err != nil {
			return nil, fmt.Errorf("reading -overlay file: %w", err)
		}
		var user overlayJSON
		if err := json.Unmarshal(data, &user); err != nil {
			return nil, fmt.Errorf("parsing -overlay file %s: %w", inv.userOverlay, err)
		}
		for from, to := range user.Replace {
			// The go command resolves relative paths in the overlay against
			// its working directory; make both absolute so the merged file
			// can live anywhere.
			absFrom, absTo := from, to
			if !filepath.IsAbs(absFrom) {
				absFrom = filepath.Join(workDir, absFrom)
			}
			if absTo != "" && !filepath.IsAbs(absTo) {
				absTo = filepath.Join(workDir, absTo)
			}
			replace[absFrom] = absTo
			userTargets[filepath.Clean(absFrom)] = true
		}
	}

	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	tmp, err := os.MkdirTemp("", "goty-overlay-")
	if err != nil {
		return nil, err
	}
	ov := &overlay{dir: tmp, path: filepath.Join(tmp, "overlay.json")}
	fail := func(err error) (*overlay, error) {
		ov.remove()
		return nil, err
	}

	for i, gotyPath := range paths {
		goPath := goName(gotyPath)
		if _, err := os.Lstat(goPath); err == nil {
			return fail(fmt.Errorf("both %s and %s exist; remove one of them",
				displayPath(workDir, gotyPath), displayPath(workDir, goPath)))
		}
		if userTargets[goPath] {
			return fail(fmt.Errorf("-overlay file also replaces %s, the translation of %s",
				displayPath(workDir, goPath), displayPath(workDir, gotyPath)))
		}
		src, err := os.ReadFile(gotyPath)
		if err != nil {
			return fail(err)
		}
		out, err := transpile.File(gotyPath, src)
		if err != nil {
			return fail(err)
		}
		translated := filepath.Join(tmp, fmt.Sprintf("%04d_%s", i, filepath.Base(goPath)))
		if err := os.WriteFile(translated, out, 0o644); err != nil {
			return fail(err)
		}
		replace[goPath] = translated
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
// module rooted there. It skips what the go command skips when it expands
// ./... : directories whose names begin with "." or "_", testdata, vendor and
// nested modules. Files whose names begin with "." or "_" are ignored by the
// go command, so they are skipped too.
func findGotyFiles(root string, files map[string]bool) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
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
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "vendor" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".goty") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			return nil
		}
		info, err := os.Stat(path) // follows symlinks, like the go command
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		files[filepath.Clean(path)] = true
		return nil
	})
}

// displayPath shortens path to be relative to dir when it lies inside dir.
func displayPath(dir, path string) string {
	if rel, err := filepath.Rel(dir, path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

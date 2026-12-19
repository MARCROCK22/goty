package driver

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/load"
)

// This file has goty export -o: a copy of the modules that go builds, in another
// directory.

const (
	// manifestName is the file that says which ones goty export wrote in a directory.
	manifestName = ".goty-export"

	manifestHeader = "# The files that goty export -o wrote here. It changes them, and removes the ones\n" +
		"# that are not necessary anymore. It does not touch any other.\n"

	// outsideDir has the modules that are not in the directory of the main one.
	outsideDir = "_modules"
)

// A treeModule is a module to copy.
type treeModule struct {
	dir  string // absolute
	to   string // its place in the copy, with slashes
	main bool   // and not one that a main module replaces another with
}

// A treeFile is a file of the copy.
type treeFile struct {
	from string // the file with its contents, or "" if text has them
	text []byte
}

// A tree is what goty export -o writes.
type tree struct {
	e       *exporter
	dir     string // where
	modules []*treeModule
	files   map[string]treeFile // by the name in the copy, with slashes
}

// exportTree runs goty export -o with e. It returns the exit code.
func (e *exporter) exportTree(stdout io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(e.stderr, "goty: %v\n", err)
		return 1
	}
	dir := e.flags.out
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(e.workDir, dir)
	}
	t := &tree{e: e, dir: filepath.Clean(dir), files: make(map[string]treeFile)}
	if err := t.find(); err != nil {
		return fail(err)
	}
	if e.failed {
		fmt.Fprintf(e.stderr, "goty: %s stays as it is\n", shortPath(e.workDir, t.dir))
		return 1
	}
	changes, err := t.write(e.flags.check)
	for _, c := range changes {
		fmt.Fprintln(stdout, c)
	}
	if err != nil {
		return fail(err)
	}
	if e.flags.check && len(changes) > 0 {
		return 1
	}
	return 0
}

// goEnv returns the values of some variables of go.
func (e *exporter) goEnv(names ...string) ([]string, error) {
	cmd := exec.Command(e.goBin, append([]string{"env"}, names...)...)
	cmd.Dir = e.workDir
	cmd.Env = load.EnvIn(e.env, e.workDir)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	values := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	if len(values) < len(names) {
		return nil, fmt.Errorf("unexpected output of go env: %q", out)
	}
	return values[:len(names)], nil
}

// find finds the files of the copy.
func (t *tree) find() error {
	e := t.e
	vars, err := e.goEnv("GOMOD", "GOWORK")
	if err != nil {
		return err
	}
	mod, work := vars[0], vars[1]
	if work == "off" {
		work = ""
	}
	if work == "" && (mod == "" || mod == os.DevNull) {
		return errors.New("goty export -o copies a module, and there is no go.mod here")
	}
	dirs := moduleDirs(e.goBin, e.workDir, e.env)
	if dirs == nil {
		_, err := e.modCommand("list", "-m")
		return cmp.Or(err, errors.New("goty export -o cannot find the module"))
	}
	root := filepath.Dir(cmp.Or(work, mod))
	for _, dir := range dirs {
		t.add(root, dir, filepath.Base(dir), true)
	}
	for _, m := range append(slices.Clone(dirs), root) {
		if isIn(t.dir, m) {
			return fmt.Errorf("goty export -o needs a directory for the copy alone, and %s has the module", shortPath(e.workDir, t.dir))
		}
	}

	var patterns []string
	for _, dir := range dirs {
		patterns = append(patterns, filepath.Join(dir, "..."))
	}
	exported, err := e.export(patterns)
	if err != nil || e.failed {
		return err
	}

	// go does not look at the directories of the other modules if it has what they
	// have in vendor, which must agree with go.mod.
	vendor := filepath.Join(root, "vendor")
	if e.set.user.exists(filepath.Join(vendor, "modules.txt"), os.Stat) {
		err := t.walk(vendor, func(file string) { t.copy("vendor/"+slashRel(vendor, file), file) })
		if err != nil {
			return err
		}
	} else if err := t.findReplaced(root, work); err != nil {
		return err
	}

	for _, m := range t.modules {
		files, err := t.list(m)
		if err != nil {
			return err
		}
		for _, file := range files {
			t.copy(path.Join(m.to, slashRel(m.dir, file)), file)
		}
	}
	place := func(file string) string {
		m := t.moduleOf(file)
		return path.Join(m.to, slashRel(m.dir, file))
	}
	for _, x := range exported {
		if x.text != nil {
			delete(t.files, place(gotyName(x.path)))
			t.files[place(x.path)] = treeFile{text: x.text}
		}
	}
	// Those that the packages use are necessary, whatever git says. A .gty file among
	// them is embedded in a program.
	for _, file := range e.packageFiles {
		if e.files[file] == nil {
			t.copy(place(file), file)
		}
	}
	return t.modFiles(root, work)
}

// add adds the module in dir to the ones to copy. Those that are not in root go
// together to a directory, with name.
func (t *tree) add(root, dir, name string, main bool) *treeModule {
	for _, m := range t.modules {
		if m.dir == dir {
			return m
		}
	}
	m := &treeModule{dir: dir, main: main}
	if isIn(root, dir) {
		m.to = slashRel(root, dir)
	} else {
		m.to = path.Join(outsideDir, name)
		for n := 2; slices.ContainsFunc(t.modules, func(o *treeModule) bool { return o.to == m.to }); n++ {
			m.to = path.Join(outsideDir, fmt.Sprintf("%s-%d", name, n))
		}
	}
	t.modules = append(t.modules, m)
	return m
}

// moduleOf returns the module that file is in. All the files of packages are in one.
func (t *tree) moduleOf(file string) *treeModule {
	var in *treeModule
	for _, m := range t.modules {
		if isIn(m.dir, file) && (in == nil || len(m.dir) > len(in.dir)) {
			in = m
		}
	}
	return in
}

// copy adds a file that has the contents of another one.
func (t *tree) copy(name, file string) {
	user := t.e.set.user
	if !user.exists(file, os.Stat) {
		return // removed, and git does not know it yet
	}
	t.files[name] = treeFile{from: user.source(file)}
}

// list returns the files of m: those of its directory, but for what git ignores, the
// other modules in it, and what begins with a ".", which is for tools.
func (t *tree) list(m *treeModule) ([]string, error) {
	user := t.e.set.user
	var files []string
	add := func(file string) {
		if t.isPart(m, file) {
			files = append(files, file)
		}
	}
	if err := t.walkGit(m.dir, add); err != nil {
		return nil, err
	}
	for file, backing := range user {
		if backing != "" && isIn(m.dir, file) {
			add(file)
		}
	}
	return files, nil
}

// isPart reports whether file, in the directory of m, is part of m.
func (t *tree) isPart(m *treeModule, file string) bool {
	if isIn(t.dir, file) {
		return false
	}
	parts := strings.Split(slashRel(m.dir, file), "/")
	if parts[0] == "vendor" && len(parts) > 1 {
		return false
	}
	dir := m.dir
	for i, part := range parts {
		if strings.HasPrefix(part, ".") {
			return false
		}
		if i == len(parts)-1 {
			break
		}
		dir = filepath.Join(dir, part)
		if t.e.set.user.exists(filepath.Join(dir, "go.mod"), os.Stat) {
			return false
		}
		if _, err := os.Lstat(filepath.Join(dir, manifestName)); err == nil {
			return false // another copy
		}
	}
	switch name := parts[len(parts)-1]; name {
	case "go.work", "go.work.sum":
		return false // see modFiles
	}
	return true
}

// walkGit calls f with the files in dir, but for those that git ignores.
func (t *tree) walkGit(dir string, f func(file string)) error {
	cmd := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	cmd.Dir = dir
	cmd.Env = load.EnvIn(t.e.env, dir)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 { // no git, no repository, or git ignores the directory
		return t.walk(dir, f)
	}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		file := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Stat(file)
		switch {
		case err != nil:
		case info.Mode().IsRegular():
			f(file)
		case info.IsDir(): // another repository, or a link
			if link, err := os.Lstat(file); err == nil && link.IsDir() {
				if err := t.walkGit(file, f); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// walk calls f with the files in dir.
func (t *tree) walk(dir string, f func(file string)) error {
	return filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			if file != dir && (strings.HasPrefix(d.Name(), ".") || file == t.dir) {
				return filepath.SkipDir
			}
			return nil
		}
		if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
			f(file)
		}
		return nil
	})
}

// modJSON is what goty reads of what go mod edit -json and go work edit -json print.
type modJSON struct {
	Use []struct {
		DiskPath string
	}
	Replace []struct {
		Old, New struct{ Path, Version string }
	}
}

// readMod returns what is in the go.mod or go.work file called name.
func (e *exporter) readMod(name string) (*modJSON, error) {
	kind := "mod"
	if strings.HasSuffix(name, ".work") {
		kind = "work"
	}
	out, err := e.modCommand(kind, "edit", "-json", e.set.user.source(name))
	if err != nil {
		return nil, err
	}
	m := new(modJSON)
	return m, json.Unmarshal(out, m)
}

// modCommand runs a go command that does not load any module.
func (e *exporter) modCommand(args ...string) ([]byte, error) {
	cmd := exec.Command(e.goBin, args...)
	cmd.Dir = e.workDir
	cmd.Env = append(load.EnvIn(e.env, e.workDir), "GOFLAGS=")
	out, err := cmd.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) && len(exit.Stderr) > 0 {
		return nil, errors.New(strings.TrimSpace(string(exit.Stderr)))
	}
	return out, err
}

// modFile returns the file that is the go.mod of the main module m: the one of
// -modfile, if there is one.
func (t *tree) modFile(m *treeModule) string {
	file := cmp.Or(goflagsValue(t.e.flags.list, "modfile"), goflagsValue(t.e.goflags, "modfile"))
	if file == "" || len(t.e.set.modules) > 1 {
		return filepath.Join(m.dir, "go.mod")
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(t.e.workDir, file)
	}
	return file
}

// localDir returns the directory that newPath and version, of a replace directive in
// dir, say, and whether it has a module.
func (t *tree) localDir(dir, newPath, version string) (string, bool) {
	if version != "" {
		return "", false
	}
	if !filepath.IsAbs(newPath) {
		newPath = filepath.Join(dir, filepath.FromSlash(newPath))
	}
	newPath = filepath.Clean(newPath)
	return newPath, t.e.set.user.exists(filepath.Join(newPath, "go.mod"), os.Stat)
}

// findReplaced adds the modules in other directories that the main modules, or the
// workspace of the file called work, use in the place of others.
func (t *tree) findReplaced(root, work string) error {
	add := func(dir, file string) error {
		mod, err := t.e.readMod(file)
		if err != nil {
			return err
		}
		for _, r := range mod.Replace {
			if target, ok := t.localDir(dir, r.New.Path, r.New.Version); ok {
				t.add(root, target, r.Old.Path, false)
			}
		}
		return nil
	}
	for _, m := range slices.Clone(t.modules) {
		if err := add(m.dir, t.modFile(m)); err != nil {
			return err
		}
	}
	if work != "" {
		return add(root, work)
	}
	return nil
}

// modFiles adds the go.mod and go.sum files of the main modules, and those of the
// workspace, with the directories of the other modules in the copy.
func (t *tree) modFiles(root, work string) error {
	for _, m := range t.modules {
		if !m.main {
			continue
		}
		name := path.Join(m.to, "go.mod")
		delete(t.files, path.Join(m.to, "go.sum"))
		file := t.modFile(m)
		if err := t.addModFile(name, file, m.dir, m.to); err != nil {
			return err
		}
		if sum := strings.TrimSuffix(file, ".mod") + ".sum"; t.e.set.user.exists(sum, os.Stat) {
			t.copy(path.Join(m.to, "go.sum"), sum)
		}
	}
	if work == "" {
		return nil
	}
	t.copy("go.work.sum", work+".sum")
	return t.addModFile("go.work", work, root, "")
}

// addModFile adds a file called name with the contents of file, a go.mod or go.work
// file whose paths are relative to dir, for the copy of that directory, to.
func (t *tree) addModFile(name, file, dir, to string) error {
	t.copy(name, file)
	mod, err := t.e.readMod(file)
	if err != nil {
		return err
	}
	var edits []string
	place := func(target string) (string, bool) {
		i := slices.IndexFunc(t.modules, func(m *treeModule) bool { return m.dir == target })
		if i < 0 {
			return "", false
		}
		rel, err := filepath.Rel(filepath.FromSlash("/"+to), filepath.FromSlash("/"+t.modules[i].to))
		if err != nil {
			return "", false
		}
		if rel = filepath.ToSlash(rel); rel != "." && !strings.HasPrefix(rel, "../") {
			rel = "./" + rel
		}
		return rel, true
	}
	for _, r := range mod.Replace {
		target, ok := t.localDir(dir, r.New.Path, r.New.Version)
		if !ok {
			continue
		}
		if rel, ok := place(target); ok && !samePath(rel, r.New.Path) {
			old := r.Old.Path
			if r.Old.Version != "" {
				old += "@" + r.Old.Version
			}
			edits = append(edits, "-replace="+old+"="+rel)
		}
	}
	for _, use := range mod.Use {
		target, ok := t.localDir(dir, use.DiskPath, "")
		if !ok {
			continue
		}
		if rel, ok := place(target); ok && !samePath(rel, use.DiskPath) {
			edits = append(edits, "-dropuse="+use.DiskPath, "-use="+rel)
		}
	}
	if edits == nil {
		return nil
	}

	tmp, err := os.MkdirTemp("", "goty-export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	text, err := os.ReadFile(t.e.set.user.source(file))
	if err != nil {
		return err
	}
	edited := filepath.Join(tmp, path.Base(name))
	if err := os.WriteFile(edited, text, 0o644); err != nil {
		return err
	}
	kind := strings.TrimPrefix(path.Ext(name), ".")
	if _, err := t.e.modCommand(append(append([]string{kind, "edit"}, edits...), edited)...); err != nil {
		return err
	}
	text, err = os.ReadFile(edited)
	t.files[name] = treeFile{text: text}
	return err
}

// samePath reports whether two relative paths in a go.mod file are the same.
func samePath(a, b string) bool {
	return path.Clean(filepath.ToSlash(a)) == path.Clean(filepath.ToSlash(b))
}

// read returns the contents of the file called name in the copy, and its permissions.
func (t *tree) read(name string) ([]byte, fs.FileMode, error) {
	f := t.files[name]
	if f.from == "" {
		return f.text, 0o644, nil
	}
	info, err := os.Stat(f.from)
	if err != nil {
		return nil, 0, err
	}
	text, err := os.ReadFile(f.from)
	return text, 0o644 | info.Mode()&0o111, err
}

// write brings the copy up to date, or with check only finds what is not. It returns
// a line for each change.
func (t *tree) write(check bool) (changes []string, err error) {
	display := func(name string) string {
		return shortPath(t.e.workDir, filepath.Join(t.dir, filepath.FromSlash(name)))
	}
	var root *os.Root // nil if there is nothing yet
	if root, err = os.OpenRoot(t.dir); err == nil {
		defer func() { root.Close() }()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var ours map[string]bool
	if root != nil {
		var empty bool
		if ours, empty, err = readManifest(root); err != nil {
			return nil, err
		} else if ours == nil && !empty {
			return nil, fmt.Errorf("%s has files, and goty export did not write them: use another directory, or remove them", shortPath(t.e.workDir, t.dir))
		}
	}

	names := slices.Sorted(maps.Keys(t.files))
	var pending []string
	for _, name := range names {
		text, _, err := t.read(name)
		if err != nil {
			return nil, err
		}
		state := "is missing"
		if root != nil {
			old, err := root.ReadFile(filepath.FromSlash(name))
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return nil, err
			case bytes.Equal(old, text):
				continue
			case !ours[name]:
				return nil, fmt.Errorf("%s is there, and goty export did not write it", display(name))
			default:
				state = "is not up to date"
			}
		}
		pending = append(pending, name)
		if check {
			changes = append(changes, display(name)+" "+state)
		}
	}
	var stale []string
	for _, name := range slices.Sorted(maps.Keys(ours)) {
		if _, ok := t.files[name]; ok {
			continue
		}
		if _, err := root.Lstat(filepath.FromSlash(name)); err == nil {
			stale = append(stale, name)
			if check {
				changes = append(changes, display(name)+" is not necessary anymore")
			}
		}
	}
	if check {
		return changes, nil
	}

	if root == nil {
		if err := os.MkdirAll(t.dir, 0o755); err != nil {
			return nil, err
		}
		if root, err = os.OpenRoot(t.dir); err != nil {
			return nil, err
		}
		defer root.Close()
	}
	// If it stops in the middle, the next time it knows what it wrote.
	if err := writeManifest(root, append(slices.Clone(stale), names...)); err != nil {
		return nil, err
	}
	for _, name := range stale {
		file := filepath.FromSlash(name)
		if err := root.Remove(file); err != nil {
			return changes, err
		}
		changes = append(changes, display(name)+" (removed)")
		for dir := filepath.Dir(file); dir != "." && root.Remove(dir) == nil; dir = filepath.Dir(dir) {
			// Only the directories that are empty now.
		}
	}
	for _, name := range pending {
		text, mode, err := t.read(name)
		if err != nil {
			return changes, err
		}
		file := filepath.FromSlash(name)
		if err := root.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return changes, err
		}
		if err := root.WriteFile(file, text, mode); err != nil {
			return changes, err
		}
		changes = append(changes, display(name))
	}
	return changes, writeManifest(root, names)
}

// readManifest returns the names of the files that goty export wrote in root, or nil
// if it wrote none, and whether there is nothing in root but what begins with a ".".
func readManifest(root *os.Root) (names map[string]bool, empty bool, err error) {
	text, err := root.ReadFile(manifestName)
	if errors.Is(err, fs.ErrNotExist) {
		entries, err := fs.ReadDir(root.FS(), ".")
		return nil, !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !strings.HasPrefix(e.Name(), ".") }), err
	} else if err != nil {
		return nil, false, err
	}
	names = make(map[string]bool)
	for line := range strings.Lines(string(text)) {
		line = strings.TrimRight(line, "\r\n")
		if line != "" && !strings.HasPrefix(line, "#") && filepath.IsLocal(filepath.FromSlash(line)) {
			names[line] = true
		}
	}
	return names, false, nil
}

// writeManifest writes the names of the files that goty export wrote in root.
func writeManifest(root *os.Root, names []string) error {
	slices.Sort(names)
	text := []byte(manifestHeader + strings.Join(names, "\n") + "\n")
	if old, err := root.ReadFile(manifestName); err == nil && bytes.Equal(old, text) {
		return nil
	}
	return root.WriteFile(manifestName, text, 0o644)
}

// isIn reports whether file is dir, or is in it.
func isIn(dir, file string) bool {
	rel, err := filepath.Rel(dir, file)
	return err == nil && filepath.IsLocal(rel)
}

// slashRel returns the path of file from dir, with slashes.
func slashRel(dir, file string) string {
	rel, err := filepath.Rel(dir, file)
	if err != nil {
		return filepath.ToSlash(file)
	}
	return filepath.ToSlash(rel)
}

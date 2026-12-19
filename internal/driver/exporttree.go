package driver

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/version"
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

// This file finds what goty export -o writes: a copy of the modules that go builds, in
// another directory. See treewrite.go for how it writes it.

// outsideDir has, in the copy, the modules that are not in the directory of the main one.
const outsideDir = "_modules"

// A treeModule is a module to copy.
type treeModule struct {
	dir  string          // absolute
	path string          // the one that go knows it by
	main bool            // and not one that a main module replaces another with
	to   string          // its place in the copy, with slashes
	dirs map[string]bool // see hasDir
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
	root    string // the directory of the main module, or of go.work
	work    string // the go.work file, or ""
	vendor  bool   // go takes the other modules from the vendor directory of root
	modules []*treeModule
	files   map[string]treeFile // by the name in the copy, with slashes
	links   []string            // see follow
	noted   map[string]bool     // see note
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
	t := &tree{e: e, dir: filepath.Clean(dir), files: make(map[string]treeFile), noted: make(map[string]bool)}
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
	if err := t.findMain(); err != nil {
		return err
	}
	if err := e.open(nil); err != nil {
		return err
	}
	defer e.ov.remove()

	// go does not look at the directories of the other modules if it has what they
	// have in vendor, which must agree with go.mod.
	var err error
	if t.vendor, err = t.usesVendor(); err != nil {
		return err
	}
	if !t.vendor {
		if err := t.findReplaced(); err != nil {
			return err
		}
	}
	for _, dir := range append([]string{t.root}, t.dirs()...) {
		if contains(t.dir, dir) {
			return fmt.Errorf("goty export -o needs a directory for the copy alone, and %s has the module", shortPath(e.workDir, t.dir))
		}
	}

	if t.vendor {
		vendor := filepath.Join(t.root, "vendor")
		if err := t.walk(nil, vendor, func(file string) { t.copy("vendor/"+slashRel(vendor, file), file) }); err != nil {
			return err
		}
	}
	var dirs []string // those of the packages of the main modules
	for _, m := range t.modules {
		files, err := t.list(m)
		if err != nil {
			return err
		}
		for _, file := range files {
			t.copy(path.Join(m.to, slashRel(m.dir, file)), file)
			if name := filepath.Base(file); m.main && (isGoName(name) || isGotyName(name)) && inModuleTree(m.dir, file, e.set.user) {
				dirs = append(dirs, filepath.Dir(file))
				if isGotyName(name) && e.files[goName(file)] == nil { // it is in a link to a directory
					fmt.Fprintf(e.stderr, "goty: %s is copied without a translation, because goty does not find it\n", shortPath(e.workDir, file))
				}
			}
		}
	}

	// What the packages use is necessary, whatever git says.
	used := t.packageFiles(dirs)
	for _, file := range slices.Sorted(maps.Keys(used)) {
		if e.files[file] == nil {
			t.copy(t.place(file), file)
		}
	}
	var targets []string
	for _, file := range slices.Sorted(maps.Keys(e.files)) {
		if m := t.moduleOf(file); m == nil || !m.holds(t, filepath.Dir(file)) {
			continue
		}
		if _, ok := t.files[t.place(e.files[file].goty)]; ok || used[file] {
			targets = append(targets, file)
		}
	}
	texts, err := e.translate(targets)
	if err != nil || e.failed {
		return err
	}
	for _, file := range targets {
		if goty := e.files[file].goty; !used[goty] { // otherwise, it is embedded in a program
			delete(t.files, t.place(goty))
		}
		t.files[t.place(file)] = treeFile{text: texts[file]}
	}
	return t.modFiles()
}

// findMain adds the main modules.
func (t *tree) findMain() error {
	e := t.e
	vars, err := e.goEnv("GOMOD", "GOWORK")
	if err != nil {
		return err
	}
	mod, work := vars[0], vars[1]
	if mod == os.DevNull {
		mod = ""
	}
	if work == "off" {
		work = ""
	}
	if mod == "" && work == "" {
		return errors.New("goty export -o copies a module, and there is no go.mod here")
	}
	t.work, t.root = work, filepath.Dir(cmp.Or(work, mod))

	args := []string{"list", "-m", "-f", "{{.Path}}\n{{.Dir}}"}
	if file := t.flag("modfile"); file != "" {
		args = append(args, "-modfile="+file)
	}
	if mod := t.flag("mod"); mod != "" && mod != "vendor" {
		args = append(args, "-mod="+mod)
	}
	out, err := e.modCommand(args...)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(string(out)), "\r\n", "\n"), "\n")
	for i := 0; i+1 < len(lines); i += 2 {
		t.add(lines[i+1], lines[i], path.Base(filepath.ToSlash(lines[i+1])), true)
	}
	if t.modules == nil {
		return errors.New("goty export -o cannot find the module")
	}
	if mod != "" && !slices.ContainsFunc(t.modules, func(m *treeModule) bool { return sameFile(m.dir, filepath.Dir(mod)) }) {
		return fmt.Errorf("the module of %s is not in %s: add it with go work use, or set GOWORK=off to copy it alone",
			shortPath(e.workDir, mod), shortPath(e.workDir, work))
	}
	return nil
}

// add adds the module in dir to the ones to copy. Those that are not in t.root go together
// to a directory, with name.
func (t *tree) add(dir, modPath, name string, main bool) {
	if slices.Contains(t.dirs(), dir) {
		return
	}
	m := &treeModule{dir: dir, path: modPath, main: main, dirs: make(map[string]bool)}
	if isIn(t.root, dir) {
		m.to = slashRel(t.root, dir)
	} else {
		taken := func(o *treeModule) bool { return o.to == m.to }
		m.to = path.Join(outsideDir, name)
		for n := 2; slices.ContainsFunc(t.modules, taken) || t.exists(t.root, filepath.FromSlash(m.to)); n++ {
			m.to = path.Join(outsideDir, fmt.Sprintf("%s-%d", name, n))
		}
	}
	t.modules = append(t.modules, m)
}

// dirs returns the directories of the modules.
func (t *tree) dirs() []string {
	var dirs []string
	for _, m := range t.modules {
		dirs = append(dirs, m.dir)
	}
	return dirs
}

// moduleOf returns the module that file is in, or nil.
func (t *tree) moduleOf(file string) *treeModule {
	var in *treeModule
	for _, m := range t.modules {
		if isIn(m.dir, file) && (in == nil || len(m.dir) > len(in.dir)) {
			in = m
		}
	}
	return in
}

// place returns the name in the copy of file, which is in one of the modules.
func (t *tree) place(file string) string {
	m := t.moduleOf(file)
	return path.Join(m.to, slashRel(m.dir, file))
}

// exists reports whether the file called name is in dir.
func (t *tree) exists(dir, name string) bool {
	var user userOverlay
	if t.e.set != nil {
		user = t.e.set.user
	}
	return user.exists(filepath.Join(dir, name), os.Stat)
}

// copy adds a file that has the contents of another one.
func (t *tree) copy(name, file string) {
	user := t.e.set.user
	if name == manifestName || !user.exists(file, os.Stat) {
		return // the name is taken, or it has been removed and git does not know it yet
	}
	t.files[name] = treeFile{from: user.source(file)}
}

// list returns the files of m: those of its directory, but for what git ignores and what
// is not part of m.
func (t *tree) list(m *treeModule) ([]string, error) {
	var files []string
	add := func(file string) {
		if t.isPart(m, file) {
			files = append(files, file)
		}
	}
	if err := t.walkGit(m, m.dir, add); err != nil {
		return nil, err
	}
	for file, backing := range t.e.set.user {
		if backing != "" && isIn(m.dir, file) {
			add(file)
		}
	}
	return files, nil
}

// isPart reports whether file, in the directory of m, is part of m. What begins with a "."
// is not, because it is for tools, unless it is for tests.
func (t *tree) isPart(m *treeModule, file string) bool {
	if !m.hasDir(t, filepath.Dir(file)) {
		return false
	}
	if m.inTestdata(file) {
		return true
	}
	name := filepath.Base(file)
	if name == "go.work" || name == "go.work.sum" {
		return filepath.Dir(file) != m.dir // see modFiles
	}
	return !strings.HasPrefix(name, ".")
}

// hasDir reports whether the files in dir, which is the directory of m or one in it, are
// part of m. Those of other modules are not, and neither are those of a copy of goty
// export, this one or another.
func (m *treeModule) hasDir(t *tree, dir string) bool {
	if dir == m.dir {
		return true
	}
	has, known := m.dirs[dir]
	if !known {
		has = m.hasDir(t, filepath.Dir(dir)) && dir != t.dir
		if has && t.exists(dir, manifestName) {
			has = false
			if !t.exists(dir, "go.mod") && !t.exists(dir, "go.work") {
				t.note(dir, "it has a "+manifestName+", as the copies")
			}
		}
		if has && !m.inTestdata(filepath.Join(dir, "file")) {
			name := slashRel(m.dir, dir)
			has = name != "vendor" && !strings.HasPrefix(path.Base(name), ".") && !t.exists(dir, "go.mod")
		}
		m.dirs[dir] = has
	}
	return has
}

// holds reports whether dir, which is the directory of m or one in it, can have a package
// of m. Unlike hasDir, its name does not matter.
func (m *treeModule) holds(t *tree, dir string) bool {
	for ; dir != m.dir; dir = filepath.Dir(dir) {
		if dir == t.dir || t.exists(dir, "go.mod") || t.exists(dir, manifestName) {
			return false
		}
	}
	return true
}

// inTestdata reports whether file is in a testdata directory of m: what is there is for
// its tests.
func (m *treeModule) inTestdata(file string) bool {
	return slices.Contains(strings.Split(path.Dir(slashRel(m.dir, file)), "/"), "testdata")
}

// git returns what a command of git says in dir. If git does not work, it is an error in a
// repository, because the copy would have what must not be in it. Elsewhere, ok is false.
func (t *tree) git(dir string, args ...string) (out []byte, ok bool, err error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = load.EnvIn(t.e.env, dir)
	isDir := func(v string) bool { return strings.HasPrefix(v, "GIT_DIR=") && v != "GIT_DIR=" }
	repository := inRepository(dir)
	if repository {
		// git sets these for what it runs, such as a hook, and they can be of another
		// repository or directory.
		cmd.Env = slices.DeleteFunc(cmd.Env, func(v string) bool {
			name, _, _ := strings.Cut(v, "=")
			return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_COMMON_DIR"}, name)
		})
	} else {
		repository = slices.ContainsFunc(cmd.Env, isDir)
	}
	out, err = cmd.Output()
	if err == nil || !repository {
		return out, err == nil, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if exit.ExitCode() == 1 && len(exit.Stderr) == 0 { // the answer is no
			return out, false, nil
		}
		if len(exit.Stderr) > 0 {
			err = errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
	}
	return nil, false, fmt.Errorf("git does not say which files of %s it ignores: %w", shortPath(t.e.workDir, dir), err)
}

// inRepository reports whether dir seems to be in a git repository.
func inRepository(dir string) bool {
	for dir = realPath(dir); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

// ignores reports whether git ignores the file that the link called name leads to.
func (t *tree) ignores(name string) (bool, error) {
	file := realPath(name)
	_, ignored, err := t.git(filepath.Dir(file), "check-ignore", "-q", "--", filepath.Base(file))
	return ignored, err
}

// walkGit calls f with the files in dir, the directory of m or one in it, but for those
// that git ignores. If it ignores the whole directory of m, it has nothing to say.
func (t *tree) walkGit(m *treeModule, dir string, f func(file string)) error {
	out, ok, err := t.git(dir, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	if !ok || len(out) == 0 && dir == m.dir {
		return t.walk(m, dir, f)
	}
	if len(out) == 0 {
		if len(t.links) > 0 {
			t.note(dir, "it is a link to a directory that git ignores")
		}
		return nil
	}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		file := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Lstat(file)
		if err != nil {
			continue // removed
		}
		isLink := info.Mode()&fs.ModeSymlink != 0
		if isLink {
			if info, err = os.Stat(file); err != nil {
				continue // a link to nothing
			}
		}
		switch {
		case info.Mode().IsRegular():
			if isLink {
				if ignored, err := t.ignores(file); err != nil {
					return err
				} else if ignored {
					t.note(file, "it is a link to a file that git ignores")
					continue
				}
			}
			f(file)
		case info.IsDir() && file != dir && m.hasDir(t, file): // another repository, or a link
			walk := func() error { return t.walkGit(m, file, f) }
			if isLink {
				err = t.follow(file, walk)
			} else {
				err = walk()
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// walk calls f with the files in dir, but for those in the directories that are not part
// of m, if it is not nil.
func (t *tree) walk(m *treeModule, dir string, f func(file string)) error {
	return load.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			if file != dir && m != nil && !m.hasDir(t, file) {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Stat(file)
		switch {
		case err != nil: // a link to nothing
		case info.Mode().IsRegular():
			f(file)
		case info.IsDir() && (m == nil || m.hasDir(t, file)):
			return t.follow(file, func() error { return t.walk(m, file, f) })
		}
		return nil
	})
}

// maxLinks is how many links to directories there can be in the name of a file. With
// several directories that have links to all the others, there is no end in practice.
const maxLinks = 2

// follow calls walk, which walks the directory that link, the name of a link, leads to. go
// uses the packages in it if something imports them, and programs open the files. It does
// not call it if that directory has the link, because it would not end.
func (t *tree) follow(link string, walk func() error) error {
	target := realPath(link)
	t.links = append(t.links, realPath(filepath.Dir(link)))
	defer func() { t.links = t.links[:len(t.links)-1] }()
	if slices.ContainsFunc(t.links, func(at string) bool { return isIn(target, at) }) {
		t.note(link, "it is a link to a directory that has it")
		return nil
	}
	if len(t.links) > maxLinks {
		t.note(link, fmt.Sprintf("it is a link that takes %d others to get to", maxLinks))
		return nil
	}
	return walk()
}

// note tells why file is not in the copy, once for all the names that it has.
func (t *tree) note(file, why string) {
	real := filepath.Join(realPath(filepath.Dir(file)), filepath.Base(file))
	if !t.noted[real] {
		t.noted[real] = true
		fmt.Fprintf(t.e.stderr, "goty: %s is not in the copy: %s\n", shortPath(t.e.workDir, file), why)
	}
}

// realPath returns the name of a file without links, or name if there is none.
func realPath(name string) string {
	if real, err := filepath.EvalSymlinks(name); err == nil {
		return real
	}
	return name // there are directories on Windows that it does not know how to follow
}

// modJSON is what goty reads of what go mod edit -json and go work edit -json print.
type modJSON struct {
	Go  string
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

// flag returns the value of a build flag, or "".
func (t *tree) flag(name string) string {
	return cmp.Or(goflagsValue(t.e.flags.list, name), goflagsValue(t.e.goflags, name))
}

// usesVendor reports whether go uses the vendor directory of t.root. It does not use the
// one of a module in a workspace, nor that of a workspace without it.
func (t *tree) usesVendor() (bool, error) {
	text, err := t.e.set.read(filepath.Join(t.root, "vendor", "modules.txt"))
	if err != nil {
		return false, nil
	}
	if mod := t.flag("mod"); mod != "" {
		return mod == "vendor", nil
	}
	file := t.work
	if file == "" {
		file = t.modFile(t.modules[0])
	}
	mod, err := t.e.readMod(file)
	if err != nil || mod.Go == "" || version.Compare("go"+mod.Go, "go1.14") < 0 {
		return false, err
	}
	line, _, _ := strings.Cut(string(text), "\n")
	notes, ok := strings.CutPrefix(strings.TrimSpace(line), "## ")
	ofWork := ok && slices.ContainsFunc(strings.Split(notes, ";"), func(s string) bool { return strings.TrimSpace(s) == "workspace" })
	return ofWork == (t.work != ""), nil
}

// modFile returns the file that is the go.mod of m: the one of -modfile, if there is one.
func (t *tree) modFile(m *treeModule) string {
	file := t.flag("modfile")
	if file == "" || t.work != "" || !m.main {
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
// workspace, use in the place of others.
func (t *tree) findReplaced() error {
	add := func(dir, file string) error {
		mod, err := t.e.readMod(file)
		if err != nil {
			return err
		}
		for _, r := range mod.Replace {
			if target, ok := t.localDir(dir, r.New.Path, r.New.Version); ok {
				t.add(target, r.Old.Path, r.Old.Path, false)
			}
		}
		return nil
	}
	for _, m := range slices.Clone(t.modules) {
		if err := add(m.dir, t.modFile(m)); err != nil {
			return err
		}
	}
	if t.work != "" {
		return add(t.root, t.work)
	}
	return nil
}

// modFiles adds the go.mod and go.sum files of the main modules, and those of the
// workspace, with the directories of the other modules in the copy.
func (t *tree) modFiles() error {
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
	if t.work == "" {
		return nil
	}
	t.copy("go.work.sum", t.work+".sum")
	return t.addModFile("go.work", t.work, t.root, "")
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
		i := slices.Index(t.dirs(), target)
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
		newPath, ok := "", false
		if target, isModule := t.localDir(dir, r.New.Path, r.New.Version); !t.vendor {
			if isModule {
				newPath, ok = place(target)
			}
		} else if r.New.Version == "" && !filepath.IsAbs(r.New.Path) && to != slashRel(t.root, dir) {
			// go does not look at the directory, but its path from the one of go.work
			// must be the one in vendor/modules.txt.
			up := strings.Repeat("../", strings.Count(to, "/")+1)
			newPath, ok = path.Join(up, slashRel(t.root, target)), true
		}
		if ok && !samePath(newPath, r.New.Path) {
			old := r.Old.Path
			if r.Old.Version != "" {
				old += "@" + r.Old.Version
			}
			edits = append(edits, "-replace="+old+"="+newPath)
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

// contains reports whether file is dir, or is in it, also if there are links in their
// names or the file system does not tell upper from lower case.
func contains(dir, file string) bool {
	for _, file := range []string{file, realPath(file)} {
		for ; ; file = filepath.Dir(file) {
			if sameFile(dir, file) {
				return true
			}
			if file == filepath.Dir(file) {
				break
			}
		}
	}
	return false
}

// sameFile reports whether two names are of the same file or directory, which is there.
func sameFile(a, b string) bool {
	infoA, err := os.Stat(a)
	if err != nil {
		return false
	}
	infoB, err := os.Stat(b)
	return err == nil && os.SameFile(infoA, infoB)
}

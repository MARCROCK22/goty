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

// This file finds what goty export -o writes: a copy of the modules that go builds, in
// another directory. See treewrite.go for how it writes it.

// outsideDir has, in the copy, the modules that are not in the directory of the main one.
const outsideDir = "_modules"

// A treeModule is a module to copy.
type treeModule struct {
	dir  string          // absolute
	path string          // of a main module, or "" for one that a main module replaces another with
	to   string          // its place in the copy, with slashes
	dirs map[string]bool // see tree.hasDir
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
	if err := t.findMain(); err != nil {
		return err
	}
	if err := e.open(nil); err != nil {
		return err
	}
	defer e.ov.remove()

	// go does not look at the directories of the other modules if it has what they
	// have in vendor, which must agree with go.mod.
	vendor := filepath.Join(t.root, "vendor")
	if t.vendor = t.exists(vendor, "modules.txt"); !t.vendor {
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
		err := t.walk(vendor, func(string) bool { return false }, func(file string) { t.copy("vendor/"+slashRel(vendor, file), file) })
		if err != nil {
			return err
		}
	}
	var goFiles []string // of the main modules
	for _, m := range t.modules {
		files, err := t.list(m)
		if err != nil {
			return err
		}
		for _, file := range files {
			t.copy(path.Join(m.to, slashRel(m.dir, file)), file)
			if m.path != "" && isGoName(filepath.Base(file)) && inModuleTree(m.dir, file, e.set.user) {
				goFiles = append(goFiles, file)
			}
		}
	}

	// The translations of all the .gty files, also if go list says nothing of them:
	// those of a package for other platforms, for instance.
	var targets []string
	for _, file := range slices.Sorted(maps.Keys(e.files)) {
		if m := t.moduleOf(file); m != nil && m.hasDir(t, filepath.Dir(file)) {
			targets = append(targets, file)
		}
	}
	used, err := t.usedFiles(append(goFiles, targets...))
	if err != nil || e.failed {
		return err
	}
	texts, err := e.translate(targets)
	if err != nil || e.failed {
		return err
	}
	for _, file := range targets {
		delete(t.files, t.place(gotyName(file)))
		t.files[t.place(file)] = treeFile{text: texts[file]}
	}
	// Those that the packages use are necessary, whatever git says. A .gty file among
	// them is embedded in a program.
	for _, file := range used {
		if e.files[file] == nil {
			t.copy(t.place(file), file)
		}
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
	if file := t.modfileFlag(); file != "" {
		args = append(args, "-modfile="+file)
	}
	out, err := e.modCommand(args...)
	if err != nil {
		return err
	}
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(string(out)), "\r\n", "\n"), "\n")
	for i := 0; i+1 < len(lines); i += 2 {
		t.add(lines[i+1], lines[i], path.Base(filepath.ToSlash(lines[i+1])))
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

// add adds the module in dir to the ones to copy: modPath is the path of a main one, or
// "". Those that are not in t.root go together to a directory, with name.
func (t *tree) add(dir, modPath, name string) {
	if slices.Contains(t.dirs(), dir) {
		return
	}
	m := &treeModule{dir: dir, path: modPath, dirs: make(map[string]bool)}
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

// usedFiles returns the files that the packages of the main modules use, also on the
// platforms where those of files are, the .go names of all their source files.
func (t *tree) usedFiles(files []string) ([]string, error) {
	e := t.e
	var patterns []string
	for _, m := range t.modules {
		if m.path != "" {
			// The directory would not do if its name is one of those that go skips.
			patterns = append(patterns, m.path+"/...")
		}
	}
	var said bytes.Buffer
	pkgs, failed, err := listPackages(e.goBin, e.workDir, e.ov.path, exportListTemplate, e.flags.list, patterns, e.env, &said)
	for line := range bytes.Lines(said.Bytes()) {
		// The copy has what is in the links, and the packages for other platforms.
		if !bytes.HasPrefix(line, []byte("warning: ignoring symlink ")) && !bytes.HasSuffix(bytes.TrimSpace(line), []byte(" matched no packages")) {
			e.stderr.Write(line)
		}
	}
	if err != nil {
		return nil, err
	}
	e.failed = e.failed || failed
	var used, others []string
	listed := make(map[string]bool) // directories
	add := func(p *goPackage) bool {
		m := t.moduleOf(p.dir)
		if p.dependency || m == nil || !m.hasDir(t, p.dir) {
			return false
		}
		used = append(used, p.files...)
		return true
	}
	for _, p := range pkgs {
		if !add(p) {
			continue
		}
		listed[p.dir] = true
		if p.errText != "" {
			fmt.Fprintln(e.stderr, p.errText)
			e.failed = true
		}
		for _, file := range p.ignored {
			if text, err := e.text(file); err == nil && bytes.Contains(text, []byte("//go:embed")) {
				others = append(others, file)
			}
		}
	}
	for _, file := range files {
		if !listed[filepath.Dir(file)] {
			others = append(others, file)
		}
	}
	if e.failed || others == nil {
		return used, nil
	}

	platforms, err := e.platforms()
	if err != nil {
		return nil, err
	}
	builds := make(map[string]build)
	paths := make(map[string][]string)
	for _, file := range others {
		if b, ok := e.buildWith(file, platforms); ok {
			key, m := fmt.Sprint(b), t.moduleOf(file)
			builds[key] = b
			paths[key] = append(paths[key], path.Join(m.path, slashRel(m.dir, filepath.Dir(file))))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(builds)) {
		flags, env := e.inBuild(builds[key])
		slices.Sort(paths[key])
		pkgs, _, err := listPackages(e.goBin, e.workDir, e.ov.path, exportListTemplate, flags, slices.Compact(paths[key]), env, io.Discard)
		if err != nil {
			return nil, err
		}
		for _, p := range pkgs {
			add(p)
		}
	}
	return used, nil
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
	if err := t.walkGit(m.dir, func(dir string) bool { return !m.hasDir(t, dir) }, add); err != nil {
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
		has = m.hasDir(t, filepath.Dir(dir)) && dir != t.dir && !t.exists(dir, manifestName)
		if has && !m.inTestdata(filepath.Join(dir, "file")) {
			name := slashRel(m.dir, dir)
			has = name != "vendor" && !strings.HasPrefix(path.Base(name), ".") && !t.exists(dir, "go.mod")
		}
		m.dirs[dir] = has
	}
	return has
}

// inTestdata reports whether file is in a testdata directory of m: what is there is for
// its tests.
func (m *treeModule) inTestdata(file string) bool {
	return slices.Contains(strings.Split(path.Dir(slashRel(m.dir, file)), "/"), "testdata")
}

// walkGit calls f with the files in dir, but for those that git ignores, and those in the
// directories that skip reports.
func (t *tree) walkGit(dir string, skip func(dir string) bool, f func(file string)) error {
	cmd := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	cmd.Dir = dir
	cmd.Env = load.EnvIn(t.e.env, dir)
	out, err := cmd.Output()
	if err != nil && inRepository(dir) {
		// Without git, the copy would have what must not be in it.
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			err = errors.New(strings.TrimSpace(string(exit.Stderr)))
		}
		return fmt.Errorf("git does not say which files of %s it ignores: %w", shortPath(t.e.workDir, dir), err)
	}
	if err != nil || len(out) == 0 { // no repository, or git ignores the directory
		return t.walk(dir, skip, f)
	}
	for name := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		file := filepath.Join(dir, filepath.FromSlash(name))
		info, err := os.Stat(file)
		switch {
		case err != nil: // removed, or a link to nothing
		case info.Mode().IsRegular():
			f(file)
		case info.IsDir() && file != dir && !skip(file): // another repository, or a link
			walk := func() error { return t.walkGit(file, skip, f) }
			if link, err := os.Lstat(file); err == nil && !link.IsDir() {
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

// inRepository reports whether dir seems to be in a git repository.
func inRepository(dir string) bool {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

// walk calls f with the files in dir, but for those in the directories that skip reports.
func (t *tree) walk(dir string, skip func(dir string) bool, f func(file string)) error {
	return load.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			if file != dir && skip(file) {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Stat(file)
		switch {
		case err != nil: // a link to nothing
		case info.Mode().IsRegular():
			f(file)
		case info.IsDir() && !skip(file):
			return t.follow(file, func() error { return t.walk(file, skip, f) })
		}
		return nil
	})
}

// follow calls walk, which walks the directory that link, the name of a link, leads to. go
// uses the packages in it if something imports them, and programs open the files. It does
// not call it if that directory has the link, because it would not end.
func (t *tree) follow(link string, walk func() error) error {
	at, err := filepath.EvalSymlinks(filepath.Dir(link))
	if err != nil {
		return err
	}
	target, err := filepath.EvalSymlinks(link)
	if err != nil {
		return err
	}
	t.links = append(t.links, at)
	defer func() { t.links = t.links[:len(t.links)-1] }()
	if slices.ContainsFunc(t.links, func(at string) bool { return isIn(target, at) }) {
		fmt.Fprintf(t.e.stderr, "goty: %s is not in the copy: it is a link to a directory that has it\n", shortPath(t.e.workDir, link))
		return nil
	}
	return walk()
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

// modfileFlag returns the value of -modfile, or "".
func (t *tree) modfileFlag() string {
	return cmp.Or(goflagsValue(t.e.flags.list, "modfile"), goflagsValue(t.e.goflags, "modfile"))
}

// modFile returns the file that is the go.mod of m: the one of -modfile, if there is one.
func (t *tree) modFile(m *treeModule) string {
	file := t.modfileFlag()
	if file == "" || t.work != "" || m.path == "" {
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
				t.add(target, "", r.Old.Path)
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
		if m.path == "" {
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
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		real = file
	}
	for _, file := range []string{file, real} {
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

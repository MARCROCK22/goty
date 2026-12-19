package load

import (
	"go/version"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// Libraries written in goty.
//
// A library that goty export has prepared has both its .gty files and the .go
// files that go compiles. The latter are what the go command talks about, and the
// declarations of its enums and the default values of its parameters are only in
// the former.

// enumSources returns the .gty files that goty export has written files from, by
// the name of the .go file, if some of them declares an enum or a default value.
// files are the .go files of a package.
func (cfg *Config) enumSources(files []string) map[string]string {
	if len(files) == 0 {
		return nil
	}
	// Most packages have no .gty files.
	entries, _ := os.ReadDir(filepath.Dir(files[0]))
	if !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return strings.HasSuffix(e.Name(), ".gty") }) {
		return nil
	}
	read := cfg.ListFile
	if read == nil {
		read = cfg.ReadFile
	}
	sources := make(map[string]string)
	enums := false
	for _, file := range files {
		gty := gotyPath(file)
		text, err := read(gty)
		if err != nil {
			continue
		}
		if exported, err := read(file); err != nil || !transpile.IsExport(file, exported) {
			continue
		}
		sources[file] = gty
		enums = enums || transpile.Declared(text).Matter()
	}
	if !enums {
		return nil
	}
	return sources
}

// An EnumFinder finds the enums of other modules that the files of a module, or
// of those of a workspace, can use, and the functions there with default values.
// The go command says where the packages are, and that can be remembered while the
// files that it takes it from are the same.
type EnumFinder struct {
	Config            // Overlay is the one of the user
	Modules  []string // the directories of the main modules
	Packages map[string]*EnumPackage

	// Files returns the names of the files in a directory.
	Files func(dir string) []string
	// Aliases is transpile.GoAliases for the .go file at path, in a main module,
	// if somebody remembers it. It can be nil.
	Aliases func(path string) *transpile.Names

	goroot   string
	paths    map[string]string // the import path of each of Modules
	requires map[string]bool   // the modules that they require, and whether a package of theirs imports them
	unpruned bool              // some go.mod is of a version that does not name all the modules: see https://go.dev/ref/mod#graph-pruning
}

// An EnumPackage is a package of another module.
type EnumPackage struct {
	Dir string
	// Fixed tells that its files never change, and Names is what they declare.
	Fixed bool
	Names []*transpile.Names

	// These are only for AllModules. Dirs are the directories of the modules whose
	// files can change; Names has the functions of the others. Absent is where
	// those that go has not downloaded will be, and Unsure tells that a package of
	// the main modules imports one of them.
	Dirs, Absent []string `json:",omitempty"`
	Unsure       bool     `json:",omitempty"`
}

// AllModules is the key in EnumFinder.Packages of the modules that the main ones
// require. A file can call the methods of packages that it does not import, so
// their functions with default values are looked for everywhere. Until all the
// modules are there, any call may need a default value.
const AllModules = "*"

// Find returns the names in the packages that files can use the enums of. files
// has those of the .gty files of the main modules.
//
// missing are the packages that are not in f.Packages. Until Resolve finds them,
// what files take from them counts as an enum: see UsesEnums.
func (f *EnumFinder) Find(files map[string]*transpile.Names) (names []*transpile.Names, missing map[string]bool) {
	missing = make(map[string]bool)
	seen := make(map[string]bool)
	var paths, dirs []string // to look at
	add := func(list []*transpile.Names) {
		names = append(names, list...)
		for _, n := range list {
			paths = append(paths, n.Imports...)
		}
	}
	for file, n := range files {
		paths = append(paths, n.Imports...)
		dirs = append(dirs, filepath.Dir(file))
	}
	for len(paths)+len(dirs) > 0 {
		for _, dir := range take(&dirs, seen) {
			// The enums of a main module are in files, but its .go files can
			// also give another name to those of other modules.
			for _, n := range f.aliasesIn(dir) {
				if n.Imports != nil {
					add([]*transpile.Names{n})
				}
			}
		}
		for _, path := range take(&paths, seen) {
			if dir, ok := f.inModules(path); ok {
				dirs = append(dirs, dir)
				continue
			}
			p := f.Packages[path]
			switch {
			case p == nil && f.standard(path):
			case p == nil:
				missing[path] = true
			case p.Fixed:
				add(p.Names)
			default:
				add(f.namesIn(p.Dir))
			}
		}
	}

	if len(f.required()) > 0 && len(files) > 0 {
		all := f.Packages[AllModules]
		if all == nil || all.Unsure || f.Outdated() {
			missing[AllModules] = true
		}
		if all != nil {
			names = append(names, all.Names...)
			for _, dir := range all.Dirs {
				names = append(names, f.functionsIn(dir)...)
			}
		}
	}

	// What gives another name to something that is missing.
	for _, n := range slices.AppendSeq(slices.Clone(names), maps.Values(files)) {
		if uses(n, missing) {
			unsure := new(transpile.Names)
			for _, a := range n.Aliases {
				unsure.Enums = append(unsure.Enums, a.Name)
			}
			names = append(names, unsure)
		}
	}
	return names, missing
}

// Outdated reports whether there is something else to find in the packages that
// Resolve has found, because go has downloaded more modules since.
func (f *EnumFinder) Outdated() bool {
	all := f.Packages[AllModules]
	return all != nil && slices.ContainsFunc(all.Absent, isDir)
}

// take returns the elements of list that are not in seen, and adds them. It
// leaves list empty.
func take(list *[]string, seen map[string]bool) []string {
	var taken []string
	for _, s := range *list {
		if !seen[s] {
			seen[s] = true
			taken = append(taken, s)
		}
	}
	*list = nil
	return taken
}

// uses reports whether the file with the names n imports one of missing.
func uses(n *transpile.Names, missing map[string]bool) bool {
	return len(missing) > 0 && slices.ContainsFunc(n.Imports, func(path string) bool { return missing[path] })
}

// UsesEnums reports whether the translation of the file with the names n can
// depend on enums of other files, or on their functions with default values.
// enums are the names that denote them, and missing is what Find returns.
func UsesEnums(n *transpile.Names, enums, missing map[string]bool) bool {
	return n.Use(enums) || uses(n, missing) || missing[AllModules] && len(n.Calls) > 0
}

// aliasesIn returns the names in the .go files in dir, a directory of a main
// module.
func (f *EnumFinder) aliasesIn(dir string) []*transpile.Names {
	var list []*transpile.Names
	for _, name := range f.Files(dir) {
		if !strings.HasSuffix(name, ".go") || ignored(name) {
			continue
		}
		path := filepath.Join(dir, name)
		if f.Aliases != nil {
			list = append(list, f.Aliases(path))
		} else if text, err := f.ReadFile(path); err == nil {
			list = append(list, transpile.GoAliases(text))
		}
	}
	return list
}

// namesIn returns what the files in dir, the directory of a package of another
// module, declare that has to do with enums.
func (f *EnumFinder) namesIn(dir string) []*transpile.Names {
	var list []*transpile.Names
	for _, name := range f.Files(dir) {
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || ignored(name) {
			continue
		}
		path := filepath.Join(dir, name)
		text, err := f.ReadFile(path)
		if err != nil {
			continue
		}
		n := transpile.GoAliases(text)
		if transpile.IsExport(path, text) {
			if text, err := f.ReadFile(gotyPath(path)); err == nil {
				n = transpile.Declared(text)
			}
		}
		if n.Matter() || n.Aliases != nil {
			list = append(list, n)
		}
	}
	return list
}

// ignored reports whether go ignores the files with this name.
func ignored(name string) bool { return name[0] == '_' || name[0] == '.' }

// gotyPath returns the path of the .gty file for the .go file at path.
func gotyPath(path string) string { return strings.TrimSuffix(path, ".go") + ".gty" }

// Resolve asks the go command where the packages with the import paths in paths
// are, and adds those that it finds to f.Packages. It does not download anything.
func (f *EnumFinder) Resolve(paths []string) {
	cfg := f.Config
	cfg.Env = append(slices.Clip(cfg.Env), "GOPROXY=off")
	cfg.Stderr = nil
	if f.Packages == nil {
		f.Packages = make(map[string]*EnumPackage)
	}
	if i := slices.Index(paths, AllModules); i >= 0 {
		f.Packages[AllModules] = f.resolveModules(&cfg)
		paths = slices.Concat(paths[:i], paths[i+1:])
	}
	if len(paths) == 0 {
		return
	}
	list, err := cfg.goList([]string{"-find", "-json=ImportPath,Dir,Standard,Module"}, cfg.Overlay, slices.Sorted(slices.Values(paths)))
	if err != nil {
		return // go will say it
	}
	for _, l := range list {
		if l.Dir == "" && !l.Standard {
			continue
		}
		p := &EnumPackage{Dir: l.Dir, Fixed: l.fixed(f.Modules)}
		if p.Fixed && !l.Standard {
			p.Names = f.namesIn(l.Dir)
		}
		f.Packages[l.ImportPath] = p
	}
}

// resolveModules returns the functions with default values in the modules that the
// main ones require.
func (f *EnumFinder) resolveModules(cfg *Config) *EnumPackage {
	all := &EnumPackage{Dirs: f.vendored()}
	required := f.required()
	var modules []listedModule
	var err error
	if f.unpruned {
		modules, err = cfg.listModules([]string{"all"})
	}
	if !f.unpruned || err != nil { // there is no "all" with a vendor directory
		modules, err = cfg.listModules(slices.Sorted(maps.Keys(required)))
	}
	if err != nil {
		return all // go will say it
	}
	modCache := ""
	for _, m := range modules {
		is := &m
		if m.Replace != nil {
			is = m.Replace
		}
		switch {
		case m.Main || slices.Contains(f.Modules, m.Dir):
		case m.Dir != "" && is.Version == "":
			all.Dirs = append(all.Dirs, m.Dir)
		case m.Dir != "":
			all.Names = append(all.Names, f.functionsIn(m.Dir)...)
		case is.Error != nil && is.Version != "": // and not in a vendor directory
			if modCache == "" {
				if modCache = cfg.goEnv("GOMODCACHE"); modCache == "" {
					return all
				}
			}
			if dir := filepath.Join(modCache, escaped(is.Path)+"@"+escaped(is.Version)); !isDir(dir) {
				all.Absent = append(all.Absent, dir)
				all.Unsure = all.Unsure || required[m.Path]
			}
		}
	}
	return all
}

// vendored returns the vendor directories of the main modules and of their
// workspace.
func (f *EnumFinder) vendored() []string {
	var dirs []string
	add := func(dir string) {
		if dir = filepath.Join(dir, "vendor"); isDir(dir) && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	for _, dir := range f.Modules {
		for add(dir); ; dir = filepath.Dir(dir) {
			if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
				add(dir)
				break
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	return dirs
}

// functionsIn returns the functions with default values that the packages in root,
// the directory of a module or of several, declare.
func (f *EnumFinder) functionsIn(root string) []*transpile.Names {
	var names []*transpile.Names
	last := ""
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case d.IsDir():
			if path != root && (ignored(d.Name()) || d.Name() == "testdata") {
				return filepath.SkipDir
			}
		case strings.HasSuffix(path, ".gty") && filepath.Dir(path) != last:
			last = filepath.Dir(path)
			for _, n := range f.namesIn(last) {
				if n.Funcs != nil {
					names = append(names, &transpile.Names{Funcs: n.Funcs})
				}
			}
		}
		return nil
	})
	return names
}

// escaped returns the path or the version of a module as it is in the name of its
// directory.
func escaped(s string) string {
	var b strings.Builder
	for _, r := range s {
		if 'A' <= r && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return filepath.FromSlash(b.String())
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// required returns the paths of the modules that the main ones require, and for
// each one whether a package of theirs imports it.
func (f *EnumFinder) required() map[string]bool {
	f.readModules()
	return f.requires
}

// readModules reads the go.mod files.
func (f *EnumFinder) readModules() {
	if f.paths != nil {
		return
	}
	f.paths, f.requires = make(map[string]string), make(map[string]bool)
	for _, dir := range f.Modules {
		if data, err := f.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			if path := modulePath(string(data)); path != "" {
				f.paths[path] = dir
			}
			for path, direct := range requirements(string(data)) {
				f.requires[path] = f.requires[path] || direct
			}
			f.unpruned = f.unpruned || version.Compare("go"+languageVersion(string(data)), "go1.17") < 0
		}
	}
}

// inModules returns the directory of the package with the given import path if
// it is in a main module.
func (f *EnumFinder) inModules(pkg string) (dir string, ok bool) {
	f.readModules()
	for root := pkg; root != "."; root = path.Dir(root) {
		if main := f.paths[root]; main != "" {
			dir := filepath.Join(main, filepath.FromSlash(strings.TrimPrefix(pkg, root)))
			return dir, inModule(main, dir)
		}
		if root == "/" {
			break
		}
	}
	return "", false
}

// inModule reports whether dir is there and belongs to the module in the
// directory root, and not to another one inside it.
func inModule(root, dir string) bool {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return false
	}
	for ; dir != root && len(dir) > len(root); dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return false
		}
	}
	return true
}

// modulePath returns the path of the module with the given go.mod file, or "".
func modulePath(mod string) string {
	for line := range strings.Lines(mod) {
		line, _, _ = strings.Cut(line, "//")
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module")
		if !ok || rest == "" || !strings.ContainsAny(rest[:1], " \t\"`") {
			continue
		}
		path := strings.TrimSpace(rest)
		if unquoted, err := strconv.Unquote(path); err == nil {
			path = unquoted
		}
		return path
	}
	return ""
}

// languageVersion returns the version of Go in the given go.mod file. It is the one
// that go takes if there is none.
func languageVersion(mod string) string {
	for line := range strings.Lines(mod) {
		line, _, _ = strings.Cut(line, "//")
		if words := strings.Fields(line); len(words) == 2 && words[0] == "go" {
			return words[1]
		}
	}
	return "1.16"
}

// requirements returns the paths of the modules that the given go.mod file
// requires, and for each one whether it does not say that it is indirect.
func requirements(mod string) map[string]bool {
	paths := make(map[string]bool)
	inBlock := false
	for line := range strings.Lines(mod) {
		line, comment, _ := strings.Cut(line, "//")
		words := strings.Fields(line)
		if !inBlock {
			if words = strings.Fields(strings.Replace(line, "(", " ( ", 1)); len(words) < 2 || words[0] != "require" {
				continue
			}
			if words = words[1:]; words[0] == "(" {
				inBlock = true
				continue
			}
		}
		switch {
		case len(words) == 0:
		case words[0] == ")":
			inBlock = false
		case len(words) == 2:
			path := words[0]
			if unquoted, err := strconv.Unquote(path); err == nil {
				path = unquoted
			}
			first, _, _ := strings.Cut(comment, ";")
			paths[path] = strings.TrimSpace(first) != "indirect"
		}
	}
	return paths
}

// standard reports whether the package with the given import path is in the
// standard library, if that is easy to tell.
func (f *EnumFinder) standard(path string) bool {
	if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
		return false
	}
	if f.goroot == "" {
		f.goroot = f.findGOROOT()
	}
	info, err := os.Stat(filepath.Join(f.goroot, "src", filepath.FromSlash(path)))
	return err == nil && info.IsDir()
}

// findGOROOT returns the directory of the go command's GOROOT, from where it is,
// or a name that does not exist.
func (f *EnumFinder) findGOROOT() string {
	var dirs []string
	for _, kv := range f.Env {
		if dir, ok := strings.CutPrefix(kv, "GOROOT="); ok {
			dirs = append(dirs, dir)
		}
	}
	if goBin, err := exec.LookPath(f.Go); err == nil {
		dirs = append(dirs, filepath.Dir(filepath.Dir(goBin)))
		if goBin, err = filepath.EvalSymlinks(goBin); err == nil {
			dirs = append(dirs, filepath.Dir(filepath.Dir(goBin)))
		}
	}
	for _, dir := range dirs {
		if info, err := os.Stat(filepath.Join(dir, "src", "fmt")); dir != "" && err == nil && info.IsDir() {
			return dir
		}
	}
	return "?"
}

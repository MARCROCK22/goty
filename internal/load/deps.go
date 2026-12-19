package load

import (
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
// declarations of its enums are only in the former.

// enumSources returns the .gty files that goty export has written files from, by
// the name of the .go file, if some of them declares an enum. files are the .go
// files of a package.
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
		enums = enums || len(transpile.Declared(text).Enums) > 0
	}
	if !enums {
		return nil
	}
	return sources
}

// An EnumFinder finds the enums of other modules that the files of a module, or
// of those of a workspace, can use. The go command says where the packages are,
// and that can be remembered while the files that it takes it from are the same.
type EnumFinder struct {
	Config            // Overlay is the one of the user
	Modules  []string // the directories of the main modules
	Packages map[string]*EnumPackage

	// Files returns the names of the files in a directory.
	Files func(dir string) []string
	// Aliases is transpile.GoAliases for the .go file at path, in a main module,
	// if somebody remembers it. It can be nil.
	Aliases func(path string) *transpile.Names

	goroot string
	paths  map[string]string // the import path of each of Modules
}

// An EnumPackage is a package of another module.
type EnumPackage struct {
	Dir string
	// Fixed tells that its files never change, and Names is what they declare.
	Fixed bool
	Names []*transpile.Names
}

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
// depend on enums of other files. enums are the names that denote them, and
// missing is what Find returns.
func UsesEnums(n *transpile.Names, enums, missing map[string]bool) bool {
	return n.Use(enums) || uses(n, missing)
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
		if n.Enums != nil || n.Aliases != nil {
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
	if len(paths) == 0 {
		return
	}
	cfg := f.Config
	cfg.Env = append(slices.Clip(cfg.Env), "GOPROXY=off")
	cfg.Stderr = nil
	list, err := cfg.goList([]string{"-find", "-json=ImportPath,Dir,Standard,Module"}, cfg.Overlay, slices.Sorted(slices.Values(paths)))
	if err != nil {
		return // go will say it
	}
	if f.Packages == nil {
		f.Packages = make(map[string]*EnumPackage)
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

// inModules returns the directory of the package with the given import path if
// it is in a main module.
func (f *EnumFinder) inModules(pkg string) (dir string, ok bool) {
	if f.paths == nil {
		f.paths = make(map[string]string)
		for _, dir := range f.Modules {
			if data, err := f.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
				if path := modulePath(string(data)); path != "" {
					f.paths[path] = dir
				}
			}
		}
	}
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

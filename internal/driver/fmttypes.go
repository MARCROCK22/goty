package driver

import (
	"bytes"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// goty fmt writes in the .gty files the types that goty infers. To know them, it
// has to type-check the package of the file, which takes some runs of the go
// command, so it does it only for the files that lack some: after formatting
// them once, they have them all.
//
// It is a help, and not what the command is for. If something fails, such as a
// module that is not there, the files are formatted without types, and what is
// wrong is for the other commands to say.

// A fmtFile is a file that goty fmt may add types to.
type fmtFile struct {
	path string // absolute
	src  *transpile.Source
	text []byte // the contents with the types
}

// inferredTypes returns the contents of the .gty files among files with the
// types that they lack, or a function that returns src as it is for those that
// lack none. The names of files are relative to workDir.
func inferredTypes(goBin, workDir string, f *fmtFlags, files, env []string) func(name string, src []byte) []byte {
	found := make([]*fmtFile, len(files))
	parallel(len(files), func(i int) {
		if !gotyfile.Is(files[i]) {
			return
		}
		path := files[i]
		if !filepath.IsAbs(path) {
			path = filepath.Join(workDir, path)
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return
		}
		if src := transpile.Parse(token.NewFileSet(), path, text); src.Err == nil {
			found[i] = &fmtFile{path: path, src: src}
		}
	})

	groups := make(map[string][]*fmtFile) // by the directory of the module
	for _, file := range found {
		if file != nil {
			root, _ := moduleRoot(filepath.Dir(file.path))
			groups[root] = append(groups[root], file)
		}
	}
	// What the command says of its module is not for others.
	workRoot, _ := moduleRoot(workDir)
	for root, group := range groups {
		if root == workRoot {
			addTypes(goBin, workDir, f.list, f.overlay, group, env)
		} else {
			addTypes(goBin, root, nil, "", group, env)
		}
	}

	byName := make(map[string]*fmtFile)
	for i, file := range found {
		if file != nil && file.text != nil {
			byName[files[i]] = file
		}
	}
	return func(name string, src []byte) []byte {
		if file := byName[name]; file != nil && bytes.Equal(src, file.src.Src) {
			return file.text
		}
		return src
	}
}

// moduleRoot returns the directory of the module that dir is in. Outside of
// modules, it returns dir and false.
func moduleRoot(dir string) (string, bool) {
	for up := dir; ; up = filepath.Dir(up) {
		if info, err := os.Stat(filepath.Join(up, "go.mod")); err == nil && !info.IsDir() {
			return up, true
		}
		if up == filepath.Dir(up) {
			return dir, false
		}
	}
}

// addTypes sets the text of those of files, all of a module, that lack types.
// The go command runs in dir, with flags. overlayFile is the user's -overlay
// file, or "".
func addTypes(goBin, dir string, flags []string, overlayFile string, files []*fmtFile, env []string) {
	// The other files of their packages. If they are in a directory that ./...
	// skips, only this finds them.
	inDir := make(map[string][]string)
	var sources []string
	for _, file := range files {
		d := filepath.Dir(file.path)
		if _, ok := inDir[d]; ok {
			continue
		}
		inDir[d] = nil
		entries, _ := os.ReadDir(d)
		for _, e := range entries {
			path := filepath.Join(d, e.Name())
			if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
				continue
			}
			if isGotyName(e.Name()) {
				sources = append(sources, path)
				inDir[d] = append(inDir[d], goName(path))
			} else if isGoName(e.Name()) {
				inDir[d] = append(inDir[d], path)
			}
		}
	}
	var lacking, rest []*fmtFile
	for _, file := range files {
		switch {
		case isIgnored(filepath.Base(file.path)):
		case file.src.LacksTypes(nil):
			lacking = append(lacking, file)
		default:
			rest = append(rest, file)
		}
	}
	if lacking == nil && !slices.ContainsFunc(rest, func(file *fmtFile) bool { return len(file.src.Names().Uses) > 0 }) {
		return
	}
	env = append(slices.Clone(env), "GOPROXY=off") // formatting does not download anything
	set, err := findSources(goBin, dir, sources, overlayFile, env)
	if err != nil {
		return
	}
	// Next to a .go file with its name, or to one of goty with the other extension, a
	// .gty file is an error for other commands.
	count := make(map[string]int)
	for _, path := range set.paths {
		count[goName(path)]++
	}
	set.paths = slices.DeleteFunc(set.paths, func(path string) bool {
		goPath := goName(path)
		return count[goPath] > 1 || set.user.exists(goPath, os.Lstat) && !set.exported(goPath)
	})
	if generic := set.genericEnums(set.finder(goBin, dir, flags, overlayFile, env), rest); len(generic) > 0 {
		for _, file := range rest {
			if file.src.LacksTypes(generic) {
				lacking = append(lacking, file)
			}
		}
	}
	if lacking == nil {
		return
	}

	fset := token.NewFileSet()
	ov, err := set.write(dir, func(f *translated) error {
		source, text := f.source, f.text
		f.parse = sync.OnceValue(func() *transpile.Source { return transpile.Parse(fset, source, text) })
		return nil
	})
	if err != nil {
		return
	}
	defer ov.remove()
	byPath := make(map[string]*translated, len(ov.files))
	for i := range ov.files {
		byPath[goName(ov.files[i].goty)] = &ov.files[i]
	}
	patterns := make(map[string]bool)
	tests := false
	for _, file := range lacking {
		tests = tests || gotyfile.IsTest(file.path)
		d := filepath.Dir(file.path)
		if _, ok := moduleRoot(d); !ok {
			for _, path := range inDir[d] {
				patterns[path] = true
			}
		} else if rel, err := filepath.Rel(dir, d); err == nil {
			patterns["."+string(filepath.Separator)+rel] = true
		}
	}
	pkgs, err := load.List(load.Config{
		Go:      goBin,
		Dir:     dir,
		Env:     env,
		Flags:   flags,
		Overlay: ov.path,
		Fset:    fset,
		IsGoty:  func(path string) bool { return byPath[path] != nil },
		Source: func(path string) *transpile.Source {
			if f := byPath[path]; f != nil {
				return f.parse()
			}
			return nil
		},
		ReadFile: set.read,
	}, slices.Sorted(maps.Keys(patterns)), tests)
	if err != nil {
		return
	}
	in := make([]*load.Package, len(lacking))
	var targets []*load.Package
	for i, file := range lacking {
		if in[i] = pkgs.Find(goName(file.path)); in[i] != nil {
			targets = append(targets, in[i])
		}
	}
	if targets == nil || pkgs.Load(targets) != nil {
		return
	}
	parallel(len(lacking), func(i int) {
		if in[i] != nil {
			lacking[i].text = pkgs.AddTypes(in[i], goName(lacking[i].path))
		}
	})
}

// genericEnums returns the names of the generic enums that files may use.
func (set *sources) genericEnums(finder *load.EnumFinder, files []*fmtFile) map[string]bool {
	list := make([]*transpile.Names, len(set.paths))
	parallel(len(set.paths), func(i int) {
		text, _ := set.read(set.paths[i])
		list[i] = transpile.Declared(text)
	})
	names := make(map[string]*transpile.Names)
	for i, n := range list {
		names[set.paths[i]] = n
	}
	for _, file := range files {
		names[file.path] = file.src.Names()
	}
	found, _ := set.findNames(finder, names)
	if !slices.ContainsFunc(found, func(n *transpile.Names) bool { return len(n.Generic) > 0 }) {
		return nil
	}
	return transpile.GenericEnums(append(found, set.goAliases(nil)...))
}

// Package load type-checks the packages that have .gty files whose translation
// depends on types.
//
// The go command says which files make up each package and its dependencies. The
// packages of the main modules are checked from source, because some of them
// may not compile yet: they can have .gty files that are not translated. Those of
// other modules that declare enums are too, as nothing else says it. For the rest,
// the go command has or makes export data, as for a build.
package load

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"go/version"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/importer"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// A Config says how to load packages.
type Config struct {
	Go      string    // the go command
	Dir     string    // the directory to run it in
	Env     []string  // its environment
	Flags   []string  // build flags for it
	Overlay string    // the file for -overlay, where it finds the .go names of .gty files
	Stderr  io.Writer // gets what the go command says it downloads
	Fset    *token.FileSet
	Context context.Context // kills the go command when it is done; it can be nil

	// IsGoty reports whether path, the name of a .go file, stands for a .gty
	// file. Source returns it, or nil if it is not there anymore. LoadSource is
	// Source for Load, if it is not nil.
	IsGoty     func(path string) bool
	Source     func(path string) *transpile.Source
	LoadSource func(path string) *transpile.Source
	// ReadFile returns the contents of another file. ListFile is ReadFile for
	// List, if it is not nil.
	ReadFile func(path string) ([]byte, error)
	ListFile func(path string) ([]byte, error)
}

// Packages are packages and their dependencies.
type Packages struct {
	cfg      Config
	patterns []string
	byID     map[string]*Package
	list     []*Package        // in the order of go list: dependencies first
	exports  map[string]string // import path -> file with export data
	sizes    types.Sizes

	// published are the .gty files that declare what is in the .go files of the
	// packages of other modules that have enums, by the names of these.
	published map[string]string

	sqlExport func() (string, error) // findSQLExport, once

	mu       sync.Mutex // guards the rest
	imported map[string]*types.Package
	parsed   map[string]*parsedFile      // the .go files, by path
	names    map[string]*types.FileNames // those in the files of packages with enums, by path: see namesIn
}

// A parsedFile is a .go file.
type parsedFile struct {
	ast *ast.File
	err error
}

// A Package is a package, or a variant of one for a test.
type Package struct {
	ID      string // such as "p", "p [p.test]" or "p_test [p.test]"
	Dir     string
	GoFiles []string // absolute paths; .gty files with their .go name

	standard  bool
	fixed     bool     // its files never change: it is in the module cache or the standard library
	main      bool     // in a main module
	source    bool     // checked from source
	name      string   // the one in its package clause
	others    []string // the names of its files that are not in GoFiles, as those: its tests, and those of other platforms
	usesCgo   bool
	cgoTypes  string // the file with the declarations that cgo writes; "" if there is none yet, or cgo fails
	goVersion string
	imports   []string // IDs
	importMap map[string]string

	full, light *check
}

// A check is the result of type-checking a package.
type check struct {
	once sync.Once
	info Info
}

// Info is what the type checker finds in a package.
type Info struct {
	transpile.Types
	Errors []Error // sorted by position; only those of syntax if there are any

	// TypeErrors has those of the type checker as it reports them.
	TypeErrors []types.Error
}

// An Error is an error in the source.
type Error struct {
	Pos token.Position
	Msg string
}

// listed is a package in the output of go list.
type listed struct {
	ImportPath string
	Name       string
	Dir        string
	Standard   bool
	Export     string
	Module     *struct {
		Version   string
		Main      bool
		Replace   *struct{}
		Dir       string
		GoVersion string
	}
	GoFiles        []string
	CgoFiles       []string
	TestGoFiles    []string
	IgnoredGoFiles []string
	Imports        []string
	ImportMap      map[string]string

	CompiledGoFiles []string
}

// fixed reports whether the files of the package never change. mainDirs are the
// directories of the main modules.
func (l *listed) fixed(mainDirs []string) bool {
	m := l.Module
	if m == nil {
		return l.Standard
	}
	inMain := slices.ContainsFunc(mainDirs, func(root string) bool { return within(root, l.Dir) })
	return !m.Main && m.Version != "" && m.Replace == nil && !inMain
}

// List returns the packages that patterns name, in the syntax of the go
// command, with their dependencies. tests adds the variants for tests.
func List(cfg Config, patterns []string, tests bool) (*Packages, error) {
	args := []string{"-deps", "-json=ImportPath,Name,Dir,Standard,Module,GoFiles,CgoFiles,TestGoFiles,IgnoredGoFiles,Imports,ImportMap"}
	if tests {
		args = append(args, "-test")
	}
	list, err := cfg.goList(args, cfg.Overlay, patterns)
	if err != nil {
		return nil, err
	}
	ps := &Packages{cfg: cfg, patterns: patterns, byID: make(map[string]*Package), published: make(map[string]string), imported: make(map[string]*types.Package), parsed: make(map[string]*parsedFile), names: make(map[string]*types.FileNames)}
	ps.sqlExport = sync.OnceValues(ps.findSQLExport)
	var mainDirs []string
	ignored := make(map[string][]string) // by directory: go list has them only in its package, and not in that of its tests
	for _, l := range list {
		if l.Module != nil && l.Module.Main {
			mainDirs = append(mainDirs, l.Module.Dir)
		}
		if len(l.IgnoredGoFiles) > 0 {
			ignored[l.Dir] = l.IgnoredGoFiles
		}
	}
	for _, l := range list {
		p := &Package{ID: l.ImportPath, name: l.Name, Dir: l.Dir, standard: l.Standard, imports: l.Imports, importMap: l.ImportMap, usesCgo: len(l.CgoFiles) > 0, full: new(check), light: new(check)}
		if m := l.Module; m != nil {
			p.goVersion = m.GoVersion
			p.main = m.Main
		} else {
			p.main = !l.Standard // files named on the command line
		}
		p.fixed = l.fixed(mainDirs)
		p.source = p.main
		for _, f := range append(l.GoFiles, l.CgoFiles...) {
			if !filepath.IsAbs(f) {
				f = filepath.Join(l.Dir, f)
			}
			p.GoFiles = append(p.GoFiles, f)
			p.source = p.source || cfg.IsGoty(f)
		}
		slices.Sort(p.GoFiles)
		for _, f := range slices.Concat(l.TestGoFiles, ignored[l.Dir]) {
			if f = filepath.Join(l.Dir, f); !slices.Contains(p.GoFiles, f) {
				p.others = append(p.others, f)
			}
		}
		if !p.source && !p.standard {
			sources := cfg.enumSources(p.GoFiles)
			maps.Copy(ps.published, sources)
			p.source = sources != nil
		}
		if p.usesCgo && p.source {
			p.imports = append(p.imports, "runtime/cgo", "syscall") // in what cgo writes
		}
		for _, id := range p.imports {
			// What depends on a package checked from source has to be too.
			if dep := ps.byID[id]; dep != nil && dep.source {
				p.source = true
			}
		}
		ps.byID[p.ID] = p
		ps.list = append(ps.list, p)
	}
	arch := ""
	for _, kv := range cfg.Env {
		if v, ok := strings.CutPrefix(kv, "GOARCH="); ok {
			arch = v
		}
	}
	if ps.sizes = types.SizesFor("gc", cmp.Or(arch, runtime.GOARCH)); ps.sizes == nil {
		ps.sizes = types.SizesFor("gc", runtime.GOARCH)
	}
	return ps, nil
}

// EnvIn returns env for a go command that runs in dir. If dir has a symbolic link in
// it, go has to find its name in PWD to use it in the names of the files, as the
// shell and gopls do. Otherwise it uses the name of the directory without links.
func EnvIn(env []string, dir string) []string {
	if dir == "" || runtime.GOOS == "windows" { // where go does not look at PWD
		return env
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return env
	}
	return append(slices.Clip(env), "PWD="+dir)
}

// goList runs go list.
func (cfg *Config) goList(args []string, overlay string, patterns []string) ([]listed, error) {
	return runList[listed](cfg, args, overlay, patterns)
}

// listedModule is a module in the output of go list -m.
type listedModule struct {
	Path, Version, Dir string
	Main               bool
	Error              *struct{ Err string }
	Replace            *listedModule
}

// listModules returns the modules with the given paths that the main ones use.
func (cfg *Config) listModules(paths []string) ([]listedModule, error) {
	return runList[listedModule](cfg, []string{"-m", "-json"}, "", paths)
}

// goEnv returns the value of a variable of the go command, or "".
func (cfg *Config) goEnv(name string) string {
	cmd := exec.Command(cfg.Go, "env", name)
	cmd.Dir = cfg.Dir
	cmd.Env = EnvIn(cfg.Env, cfg.Dir)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// runList runs go list, with -e and the flags args, and returns what it prints.
func runList[T any](cfg *Config, args []string, overlay string, patterns []string) ([]T, error) {
	args = append([]string{"list", "-e"}, args...)
	args = append(args, cfg.Flags...)
	if overlay != "" {
		args = append(args, "-overlay="+overlay)
	}
	args = append(append(args, "--"), patterns...)
	ctx := cfg.Context
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, cfg.Go, args...)
	cmd.Dir = cfg.Dir
	cmd.Env = EnvIn(cfg.Env, cfg.Dir)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if cfg.Stderr != nil {
		cmd.Stderr = io.MultiWriter(&stderr, &downloads{w: cfg.Stderr})
	}
	if err := cmd.Run(); err != nil {
		if msg := bytes.TrimSpace(stderr.Bytes()); len(msg) > 0 {
			return nil, errors.New(string(msg))
		}
		return nil, fmt.Errorf("go list: %w", err)
	}
	var list []T
	for dec := json.NewDecoder(&stdout); ; {
		var l T
		if err := dec.Decode(&l); err == io.EOF {
			return list, nil
		} else if err != nil {
			return nil, fmt.Errorf("go list: %w", err)
		}
		list = append(list, l)
	}
}

// downloads passes on the lines about downloads in what the go command prints.
type downloads struct {
	w       io.Writer
	pending []byte
}

func (d *downloads) Write(p []byte) (int, error) {
	d.pending = append(d.pending, p...)
	for {
		i := bytes.IndexByte(d.pending, '\n')
		if i < 0 {
			return len(p), nil
		}
		if line := d.pending[:i+1]; bytes.HasPrefix(line, []byte("go: downloading ")) {
			d.w.Write(line)
		}
		d.pending = d.pending[i+1:]
	}
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Find returns the package that the .go file path is in: the one for a build
// if it is in several, or nil.
func (ps *Packages) Find(path string) *Package {
	var found *Package
	for _, p := range ps.list {
		if slices.Contains(p.GoFiles, path) && (found == nil || len(p.ID) < len(found.ID)) {
			found = p
		}
	}
	return found
}

// Load makes the go command find what it takes to check targets: the export
// data of the packages that they and their dependencies import, and what cgo
// says of those that use it.
func (ps *Packages) Load(targets []*Package) error {
	sources := ps.sources(targets)
	if err := ps.runCgo(sources); err != nil {
		return err
	}
	var paths []string
	for _, p := range sources {
		for _, id := range p.imports {
			if dep := ps.byID[id]; dep != nil && !dep.source && id != "unsafe" && ps.exports[id] == "" {
				paths = append(paths, id)
			}
		}
	}
	if len(paths) == 0 {
		return nil
	}
	slices.Sort(paths)
	list, err := ps.cfg.goList([]string{"-export", "-json=ImportPath,Export"}, ps.cfg.Overlay, slices.Compact(paths))
	if err != nil {
		return err
	}
	if ps.exports == nil {
		ps.exports = make(map[string]string)
	}
	for _, l := range list {
		ps.exports[l.ImportPath] = l.Export
	}
	return nil
}

// sources returns those of the packages and their dependencies that are checked
// from source.
func (ps *Packages) sources(pkgs []*Package) []*Package {
	seen := make(map[*Package]bool)
	var list []*Package
	var visit func(p *Package)
	visit = func(p *Package) {
		if p == nil || seen[p] || !p.source {
			return
		}
		seen[p] = true
		list = append(list, p)
		for _, id := range p.imports {
			visit(ps.byID[id])
		}
	}
	for _, p := range pkgs {
		visit(p)
	}
	return list
}

// runCgo finds the declarations that cgo writes for those of pkgs that use it.
func (ps *Packages) runCgo(pkgs []*Package) error {
	users := make(map[string][]*Package) // a package and its variants, by the import path
	var paths []string
	for _, p := range pkgs {
		if !p.usesCgo || p.cgoTypes != "" {
			continue
		}
		path := p.path()
		if users[path] == nil && path != commandLine {
			paths = append(paths, path)
		}
		users[path] = append(users[path], p)
	}
	if len(users) == 0 {
		return nil
	}
	overlay, remove, err := ps.cgoOverlay()
	defer remove()
	if err != nil {
		return err
	}
	slices.Sort(paths)
	runs := [][]string{paths}
	if users[commandLine] != nil {
		runs = append(runs, ps.patterns) // files
	}
	for _, patterns := range runs {
		if len(patterns) == 0 {
			continue
		}
		list, err := ps.cfg.goList([]string{"-compiled", "-json=ImportPath,GoFiles,CompiledGoFiles"}, overlay, patterns)
		if err != nil {
			return err
		}
		for _, l := range list {
			// What cgo writes comes after the files that do not import "C",
			// and the declarations are first. If it fails, there is nothing.
			if len(l.CompiledGoFiles) <= len(l.GoFiles) {
				continue
			}
			for _, p := range users[l.ImportPath] {
				p.cgoTypes = l.CompiledGoFiles[len(l.GoFiles)]
			}
		}
	}
	return nil
}

// commandLine is the import path that the go command gives to a package of
// files named on its command line.
const commandLine = "command-line-arguments"

// cgoOverlay writes an overlay like that of the configuration, but with files
// that cgo can read. The function removes it.
func (ps *Packages) cgoOverlay() (path string, remove func(), err error) {
	overlay := struct{ Replace map[string]string }{make(map[string]string)}
	if ps.cfg.Overlay != "" {
		data, err := os.ReadFile(ps.cfg.Overlay)
		if err == nil {
			err = json.Unmarshal(data, &overlay)
		}
		if err != nil {
			return "", func() {}, err
		}
	}
	dir, err := os.MkdirTemp("", "goty-cgo-")
	if err != nil {
		return "", func() {}, err
	}
	remove = func() { os.RemoveAll(dir) }
	source := ps.cfg.LoadSource
	if source == nil {
		source = ps.cfg.Source
	}
	n := 0
	for _, p := range ps.list {
		if !p.usesCgo || !p.source {
			continue
		}
		for _, path := range p.GoFiles {
			if !ps.cfg.IsGoty(path) || overlay.Replace[path] == "" {
				continue
			}
			src := source(path)
			if src == nil || !src.HasGoty() {
				continue
			}
			n++
			file := filepath.Join(dir, strconv.Itoa(n)+".go")
			if err := os.WriteFile(file, src.CgoSketch().Go, 0o600); err != nil {
				return "", remove, err
			}
			overlay.Replace[path] = file
		}
	}
	data, err := json.Marshal(overlay)
	if err != nil {
		return "", remove, err
	}
	path = filepath.Join(dir, "overlay.json")
	return path, remove, os.WriteFile(path, data, 0o600)
}

// path returns the import path of p, the same for its variants.
func (p *Package) path() string {
	path, _, _ := strings.Cut(p.ID, " ")
	return path
}

// CgoFails reports whether cgo has found something wrong with p or with a
// package that it depends on. The go command will say what.
func (ps *Packages) CgoFails(p *Package) bool {
	return slices.ContainsFunc(ps.sources([]*Package{p}), func(p *Package) bool { return p.usesCgo && p.cgoTypes == "" })
}

// Broken returns the import path of a package that p depends on and has errors that the
// type checker finds in its declarations, or "".
func (ps *Packages) Broken(p *Package) string {
	for _, dep := range ps.sources([]*Package{p}) {
		if dep != p && len(ps.declarations(dep).Errors) > 0 {
			return dep.path()
		}
	}
	return ""
}

// declarations type-checks p without the bodies of its functions.
func (ps *Packages) declarations(p *Package) *Info {
	p.light.once.Do(func() { p.light.info = ps.check(p, true, ps.parse) })
	return &p.light.info
}

// Inputs returns the directories whose .go and .gty files the types in p
// depend on, but for those that never change. ok is false if it is not known where
// some package is, because go list does not find it.
func (ps *Packages) Inputs(p *Package) (dirs []string, ok bool) {
	seen := make(map[*Package]bool)
	ok = true
	var visit func(p *Package)
	visit = func(p *Package) {
		if p == nil || seen[p] || p.standard {
			return
		}
		seen[p] = true
		ok = ok && p.Dir != ""
		if !p.fixed {
			dirs = append(dirs, p.Dir)
		}
		for _, id := range p.imports {
			visit(ps.byID[id])
		}
	}
	visit(p)
	slices.Sort(dirs)
	return slices.Compact(dirs), ok
}

// Changed forgets what depends on the contents of the source file path, which
// has the name of a .go file, after they change. It reports whether the file is
// in some package. There must not be a Check running.
func (ps *Packages) Changed(path string) bool {
	if f := ps.parsed[path]; f != nil {
		if f.ast != nil {
			ps.cfg.Fset.RemoveFile(ps.cfg.Fset.File(f.ast.FileStart))
		}
		delete(ps.parsed, path)
	}
	// The enums of the packages that do not have the file among theirs can have other
	// names in Go.
	names := ps.names[path]
	delete(ps.names, path)
	otherNames := names != nil && !names.Equal(ps.namesIn(path))
	changed := make(map[*Package]bool)
	for _, p := range ps.list { // dependencies come first
		if slices.Contains(p.GoFiles, path) || otherNames && slices.Contains(p.others, path) || slices.ContainsFunc(p.imports, func(id string) bool { return changed[ps.byID[id]] }) {
			changed[p] = true
			p.full, p.light = new(check), new(check)
		}
	}
	return len(changed) > 0
}

// TakeFiles gives ps the syntax trees of the files that old has read, and what
// cgo said of the packages for which it fails now. It is for a new list of the
// same packages; old is of no use anymore.
func (ps *Packages) TakeFiles(old *Packages) {
	for id, p := range ps.byID {
		if o := old.byID[id]; o != nil && p.usesCgo && p.cgoTypes == "" {
			p.cgoTypes = o.cgoTypes
		}
	}
	for path, f := range old.parsed {
		if ps.parsed[path] == nil {
			ps.parsed[path] = f
		}
	}
	old.parsed = nil
}

// Unknown returns the import paths in the files of p that are not among those
// that List found, or have no types, and the names of C, as C.x, that cgo has
// said nothing of.
func (ps *Packages) Unknown(p *Package) []string {
	var unknown []string
	for _, path := range p.GoFiles {
		f, _ := ps.parse(path)
		if f == nil {
			continue
		}
		for _, spec := range f.Imports {
			path, err := strconv.Unquote(spec.Path.Value)
			if err != nil || path == "unsafe" || path == "C" {
				continue
			}
			id := path
			if mapped := p.importMap[path]; mapped != "" {
				id = mapped
			}
			if dep := ps.byID[id]; dep == nil || !dep.source && ps.exports[id] == "" {
				unknown = append(unknown, path)
			}
		}
		if names := transpile.CNames(f); names != nil {
			scope := ps.Check(p).Pkg.Scope()
			for sel := range names {
				name := sel.Sel.Name
				if name == "malloc" {
					name = "_CMalloc" // see the type checker
				}
				if !slices.ContainsFunc(types.CgoPrefixes(), func(prefix string) bool { return scope.Lookup(prefix+name) != nil }) {
					unknown = append(unknown, "C."+sel.Sel.Name)
				}
			}
		}
	}
	return unknown
}

// parse returns the syntax tree of a file, and its syntax errors or the error
// of reading it.
func (ps *Packages) parse(path string) (*ast.File, error) {
	if ps.cfg.IsGoty(path) {
		if src := ps.cfg.Source(path); src != nil {
			return src.AST, src.Err
		}
	}
	ps.mu.Lock()
	f := ps.parsed[path]
	ps.mu.Unlock()
	if f == nil {
		f = new(parsedFile)
		var src []byte
		if gty := ps.published[path]; gty != "" {
			if src, err := ps.cfg.ReadFile(gty); err == nil {
				// With a mistake, the .go file says what there is to know.
				if src := transpile.Parse(ps.cfg.Fset, gty, src); src.Err == nil {
					f.ast = src.AST
				}
			}
		}
		if f.ast == nil {
			if src, f.err = ps.cfg.ReadFile(path); f.err == nil {
				f.ast, f.err = parser.ParseFile(ps.cfg.Fset, path, src, parser.SkipObjectResolution)
			}
		}
		ps.mu.Lock()
		ps.parsed[path] = f
		ps.mu.Unlock()
	}
	return f.ast, f.err
}

// Check type-checks p.
func (ps *Packages) Check(p *Package) *Info {
	p.full.once.Do(func() { p.full.info = ps.check(p, false, ps.parse) })
	return &p.full.info
}

// AddTypes returns the contents of a .gty file of p, the one with the .go name
// path, with the types that goty infers in it: see transpile.Source.AddTypes.
func (ps *Packages) AddTypes(p *Package, path string) []byte {
	src := ps.cfg.Source(path)
	if src == nil {
		return nil
	}
	info := ps.Check(p)
	// Errors does not have those of the types if there are errors of syntax.
	count := func(info *Info) int { return len(info.Errors) + len(info.TypeErrors) }
	return src.AddTypes(&info.Types, count(info), func(text []byte) (*transpile.Source, *transpile.Types, int) {
		edited := transpile.Parse(ps.cfg.Fset, src.Name, text)
		if edited.File != nil {
			defer ps.cfg.Fset.RemoveFile(edited.File)
		}
		info := ps.check(p, false, func(file string) (*ast.File, error) {
			if file == path {
				return edited.AST, edited.Err
			}
			return ps.parse(file)
		})
		return edited, &info.Types, count(&info)
	})
}

// check type-checks p, without the bodies of its functions if light is set:
// nothing in other packages depends on them. parse returns its files.
func (ps *Packages) check(p *Package, light bool, parse func(path string) (*ast.File, error)) Info {
	others := sync.OnceValue(func() []*types.FileNames { return ps.others(p) })
	res := Info{Types: transpile.Types{
		Info: transpile.NewInfo(),
		IsTaken: func(name string) bool {
			return slices.ContainsFunc(others(), func(n *types.FileNames) bool { return n.Declares(name) })
		},
	}}
	if light {
		res.Info = nil
	}

	paths := p.GoFiles
	if p.cgoTypes != "" {
		paths = append(slices.Clone(paths), p.cgoTypes)
	}
	files := make([]*ast.File, len(paths))
	errs := make([]error, len(paths))
	var wg sync.WaitGroup
	for i, path := range paths {
		wg.Go(func() { files[i], errs[i] = parse(path) })
	}
	wg.Wait()
	for i, err := range errs {
		var list scanner.ErrorList
		if errors.As(err, &list) {
			for _, e := range list {
				res.Errors = append(res.Errors, Error{Pos: e.Pos, Msg: "syntax error: " + e.Msg})
			}
		} else if err != nil {
			res.Errors = append(res.Errors, Error{Pos: token.Position{Filename: paths[i]}, Msg: err.Error()})
		}
	}
	onlySyntax := len(res.Errors) > 0 // as go: the other errors can come from what is not there
	tests := make(map[string]bool)    // the files with tests, which an overlay can have with any name
	for i, f := range files {
		if f != nil && strings.HasSuffix(paths[i], "_test.go") {
			tests[ps.cfg.Fset.PositionFor(f.Package, false).Filename] = true
		}
	}
	files = slices.DeleteFunc(files, func(f *ast.File) bool { return f == nil })
	isTest := func(file string) bool { return tests[file] }
	res.Optional = transpile.OptionalFile(files, func(f *ast.File) bool { return isTest(ps.cfg.Fset.PositionFor(f.Package, false).Filename) })

	conf := types.Config{
		IsTest:           isTest,
		Others:           others,
		Published:        func() []*types.FileNames { return ps.publishedNames(p) },
		GoVersion:        goVersion(p.goVersion),
		IgnoreFuncBodies: light,
		FakeImportC:      p.cgoTypes == "",
		Importer:         importFunc(func(path string) (*types.Package, error) { return ps.importFor(p, path) }),
		Sizes:            ps.sizes,
		Error: func(err error) {
			var e types.Error
			if !errors.As(err, &e) {
				return
			}
			e.Msg = cNames(e.Msg)
			res.TypeErrors = append(res.TypeErrors, e)
			if onlySyntax {
				return
			}
			pos := e.Fset.Position(e.Pos)
			if more, ok := strings.CutPrefix(e.Msg, "\t"); ok && len(res.Errors) > 0 {
				// It is part of the last error.
				res.Errors[len(res.Errors)-1].Msg += fmt.Sprintf("\n\t%s: %s", pos, more)
				return
			}
			res.Errors = append(res.Errors, Error{Pos: pos, Msg: e.Msg})
		},
	}
	if p.cgoTypes != "" {
		conf.UseCgo()
	}
	res.Pkg, _ = conf.Check(p.path(), ps.cfg.Fset, files, res.Info)
	slices.SortStableFunc(res.Errors, func(a, b Error) int {
		return cmp.Or(strings.Compare(a.Pos.Filename, b.Pos.Filename), cmp.Compare(a.Pos.Line, b.Pos.Line), cmp.Compare(a.Pos.Column, b.Pos.Column))
	})
	return res
}

// others returns the names in the files of p that are not in what goty checks.
func (ps *Packages) others(p *Package) (list []*types.FileNames) {
	for _, path := range p.others {
		if file, _ := ps.parse(path); file != nil && file.Name.Name == p.name {
			list = append(list, ps.namesIn(path))
		}
	}
	return list
}

// publishedNames returns the names in the .go files of p, if it is a library that goty
// export has prepared.
func (ps *Packages) publishedNames(p *Package) (list []*types.FileNames) {
	for _, path := range p.GoFiles {
		if ps.published[path] != "" {
			list = append(list, ps.namesIn(path))
		}
	}
	return list
}

// namesIn returns the names in a file. Those of one that goty export wrote are the ones of
// the .go file, and not those of the .gty one, which ps.parse returns.
func (ps *Packages) namesIn(path string) *types.FileNames {
	ps.mu.Lock()
	names := ps.names[path]
	ps.mu.Unlock()
	if names != nil {
		return names
	}
	var file *ast.File
	if ps.published[path] == "" {
		file, _ = ps.parse(path)
	} else if src, err := ps.cfg.ReadFile(path); err == nil {
		file, _ = parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	}
	if file == nil {
		file = new(ast.File)
	}
	names = types.NamesOf(file)
	names.File = filepath.Base(path)
	ps.mu.Lock()
	ps.names[path] = names
	ps.mu.Unlock()
	return names
}

// cNames puts the names of C in msg in the place of those that cgo gives them,
// as the go command does with the messages of the compiler.
func cNames(msg string) string { return cgoName.ReplaceAllString(msg, "C.") }

var cgoName = regexp.MustCompile(`\b_C2?(type|func|var|macro)_\B`)

type importFunc func(path string) (*types.Package, error)

func (f importFunc) Import(path string) (*types.Package, error) { return f(path) }

// importFor returns the package that p gets when it imports path.
func (ps *Packages) importFor(p *Package, path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	id := path
	if mapped := p.importMap[path]; mapped != "" {
		id = mapped
	}
	dep := ps.byID[id]
	if dep == nil && path != sqlDriver {
		return nil, fmt.Errorf("package %s is not among the dependencies of %s", id, p.ID)
	}
	if dep != nil && dep.source {
		return ps.declarations(dep).Pkg, nil
	}
	file := ps.exports[id]
	if file == "" && path == sqlDriver {
		var err error
		if file, err = ps.sqlExport(); err != nil {
			return nil, err
		}
	}
	if file == "" {
		return nil, fmt.Errorf("there is no export data for package %s", id)
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	ps.mu.Lock()
	defer ps.mu.Unlock()
	return importer.Import(ps.cfg.Fset, ps.imported, id, f)
}

// sqlDriver is the package of what an enum with the attribute sql is in a database. Its files can lack the
// import, which the translation has.
const sqlDriver = "database/sql/driver"

// findSQLExport returns the file with the export data of that package.
func (ps *Packages) findSQLExport() (string, error) {
	overlay := ps.cfg.Overlay
	if _, err := os.Stat(overlay); err != nil {
		overlay = "" // it was for the .gty files, and it is not there anymore
	}
	list, err := ps.cfg.goList([]string{"-export", "-json=ImportPath,Export"}, overlay, []string{sqlDriver})
	if err != nil {
		return "", err
	}
	for _, l := range list {
		if l.ImportPath == sqlDriver {
			return l.Export, nil
		}
	}
	return "", nil
}

// goVersion returns the version of the language for a module whose go.mod file
// has version v. The type checker refuses versions newer than its own, which
// the go command has accepted.
func goVersion(v string) string {
	if v == "" {
		return ""
	}
	v = "go" + v
	if version.Compare(version.Lang(v), newestGo) > 0 {
		return ""
	}
	return v
}

// newestGo is the version of the language that the type checker is for.
const newestGo = "go1.27"

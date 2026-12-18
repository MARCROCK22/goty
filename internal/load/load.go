// Package load type-checks the packages that have .goty files whose translation
// depends on types.
//
// The go command says which files make up each package and its dependencies. The
// packages of the main modules are checked from source, because some of them
// may not compile yet: they can have .goty files that are not translated. For
// the rest, the go command has or makes export data, as for a build.
package load

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"go/version"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/importer"
	"goty/internal/syntax/parser"
	"goty/internal/syntax/scanner"
	"goty/internal/syntax/types"
	"goty/internal/transpile"
)

// A Config says how to load packages.
type Config struct {
	Go     string    // the go command
	Dir    string    // the directory to run it in
	Env    []string  // its environment
	Flags  []string  // build flags for it; among them -overlay, if needed for it to find the .go names of .goty files
	Stderr io.Writer // gets what the go command says it downloads
	Fset   *token.FileSet

	// IsGoty reports whether path, the name of a .go file, stands for a .goty
	// file. Source returns it, or nil if it is not there anymore.
	IsGoty func(path string) bool
	Source func(path string) *transpile.Source
	// ReadFile returns the contents of another file.
	ReadFile func(path string) ([]byte, error)
}

// Packages are packages and their dependencies.
type Packages struct {
	cfg     Config
	byID    map[string]*Package
	list    []*Package        // in the order of go list: dependencies first
	exports map[string]string // import path -> file with export data
	sizes   types.Sizes

	mu       sync.Mutex // guards the rest
	imported map[string]*types.Package
	parsed   map[string]*parsedFile // the .go files, by path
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
	GoFiles []string // absolute paths; .goty files with their .go name

	standard  bool
	fixed     bool // its files never change: it is in the module cache or the standard library
	main      bool // in a main module
	source    bool // checked from source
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
	Errors []Error // sorted by position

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
	GoFiles   []string
	CgoFiles  []string
	Imports   []string
	ImportMap map[string]string
}

// List returns the packages that patterns name, in the syntax of the go
// command, with their dependencies. tests adds the variants for tests.
func List(cfg Config, patterns []string, tests bool) (*Packages, error) {
	args := []string{"-e", "-deps", "-json=ImportPath,Dir,Standard,Module,GoFiles,CgoFiles,Imports,ImportMap"}
	if tests {
		args = append(args, "-test")
	}
	list, err := cfg.goList(append(args, cfg.Flags...), patterns)
	if err != nil {
		return nil, err
	}
	ps := &Packages{cfg: cfg, byID: make(map[string]*Package), imported: make(map[string]*types.Package), parsed: make(map[string]*parsedFile)}
	var mainDirs []string
	for _, l := range list {
		if l.Module != nil && l.Module.Main {
			mainDirs = append(mainDirs, l.Module.Dir)
		}
	}
	inMain := func(dir string) bool {
		return slices.ContainsFunc(mainDirs, func(root string) bool { return within(root, dir) })
	}
	for _, l := range list {
		p := &Package{ID: l.ImportPath, Dir: l.Dir, standard: l.Standard, imports: l.Imports, importMap: l.ImportMap, full: new(check), light: new(check)}
		if m := l.Module; m != nil {
			p.goVersion = m.GoVersion
			p.main = m.Main
			p.fixed = !m.Main && m.Version != "" && m.Replace == nil && !inMain(l.Dir)
		} else {
			p.main = !l.Standard // files named on the command line
			p.fixed = l.Standard
		}
		p.source = p.main
		for _, f := range append(l.GoFiles, l.CgoFiles...) {
			if !filepath.IsAbs(f) {
				f = filepath.Join(l.Dir, f)
			}
			p.GoFiles = append(p.GoFiles, f)
			p.source = p.source || cfg.IsGoty(f)
		}
		slices.Sort(p.GoFiles)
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

// goList runs go list.
func (cfg *Config) goList(args, patterns []string) ([]listed, error) {
	cmd := exec.Command(cfg.Go, slices.Concat([]string{"list"}, args, []string{"--"}, patterns)...)
	cmd.Dir = cfg.Dir
	cmd.Env = cfg.Env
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
	var list []listed
	for dec := json.NewDecoder(&stdout); ; {
		var l listed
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

// LoadExports makes the go command find the export data of the packages that
// targets and their dependencies import, so that they can be checked.
func (ps *Packages) LoadExports(targets []*Package) error {
	seen := make(map[*Package]bool)
	var paths []string
	var visit func(p *Package)
	visit = func(p *Package) {
		if seen[p] {
			return
		}
		seen[p] = true
		if !p.source {
			if p.ID != "unsafe" && ps.exports[p.ID] == "" {
				paths = append(paths, p.ID)
			}
			return
		}
		for _, id := range p.imports {
			if dep := ps.byID[id]; dep != nil {
				visit(dep)
			}
		}
	}
	for _, p := range targets {
		visit(p)
	}
	if len(paths) == 0 {
		return nil
	}
	slices.Sort(paths)
	list, err := ps.cfg.goList(append([]string{"-e", "-export", "-json=ImportPath,Export"}, ps.cfg.Flags...), paths)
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

// Inputs returns the directories whose .go and .goty files the types in p
// depend on, but for those that never change.
func (ps *Packages) Inputs(p *Package) []string {
	seen := make(map[*Package]bool)
	var dirs []string
	var visit func(p *Package)
	visit = func(p *Package) {
		if p == nil || seen[p] || p.standard {
			return
		}
		seen[p] = true
		if !p.fixed && p.Dir != "" {
			dirs = append(dirs, p.Dir)
		}
		for _, id := range p.imports {
			visit(ps.byID[id])
		}
	}
	visit(p)
	slices.Sort(dirs)
	return slices.Compact(dirs)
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
	changed := make(map[*Package]bool)
	for _, p := range ps.list { // dependencies come first
		if slices.Contains(p.GoFiles, path) || slices.ContainsFunc(p.imports, func(id string) bool { return changed[ps.byID[id]] }) {
			changed[p] = true
			p.full, p.light = new(check), new(check)
		}
	}
	return len(changed) > 0
}

// TakeFiles gives ps the syntax trees of the files that old has read. It is for
// a new list of the same packages; old is of no use anymore.
func (ps *Packages) TakeFiles(old *Packages) {
	for path, f := range old.parsed {
		if ps.parsed[path] == nil {
			ps.parsed[path] = f
		}
	}
	old.parsed = nil
}

// Unknown returns the import paths in the files of p that are not among those
// that List found, or have no types.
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
		if src, f.err = ps.cfg.ReadFile(path); f.err == nil {
			f.ast, f.err = parser.ParseFile(ps.cfg.Fset, path, src, parser.SkipObjectResolution)
		}
		ps.mu.Lock()
		ps.parsed[path] = f
		ps.mu.Unlock()
	}
	return f.ast, f.err
}

// Check type-checks p.
func (ps *Packages) Check(p *Package) *Info {
	p.full.once.Do(func() { p.full.info = ps.check(p, false) })
	return &p.full.info
}

// check type-checks p, without the bodies of its functions if light is set:
// nothing in other packages depends on them.
func (ps *Packages) check(p *Package, light bool) Info {
	res := Info{Types: transpile.Types{Info: &types.Info{
		Types:     make(map[ast.Expr]types.TypeAndValue),
		Defs:      make(map[*ast.Ident]types.Object),
		Uses:      make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
		Scopes:    make(map[ast.Node]*types.Scope),
	}}}
	if light {
		res.Info = nil
	}

	files := make([]*ast.File, len(p.GoFiles))
	errs := make([]error, len(p.GoFiles))
	var wg sync.WaitGroup
	for i, path := range p.GoFiles {
		wg.Go(func() { files[i], errs[i] = ps.parse(path) })
	}
	wg.Wait()
	for i, err := range errs {
		var list scanner.ErrorList
		if errors.As(err, &list) {
			for _, e := range list {
				res.Errors = append(res.Errors, Error{Pos: e.Pos, Msg: "syntax error: " + e.Msg})
			}
		} else if err != nil {
			res.Errors = append(res.Errors, Error{Pos: token.Position{Filename: p.GoFiles[i]}, Msg: err.Error()})
		}
	}
	files = slices.DeleteFunc(files, func(f *ast.File) bool { return f == nil })

	path, _, _ := strings.Cut(p.ID, " ") // without the variant
	conf := types.Config{
		GoVersion:        goVersion(p.goVersion),
		IgnoreFuncBodies: light,
		FakeImportC:      true,
		Importer:         importFunc(func(path string) (*types.Package, error) { return ps.importFor(p, path) }),
		Sizes:            ps.sizes,
		Error: func(err error) {
			var e types.Error
			if !errors.As(err, &e) {
				return
			}
			res.TypeErrors = append(res.TypeErrors, e)
			pos := e.Fset.Position(e.Pos)
			if more, ok := strings.CutPrefix(e.Msg, "\t"); ok && len(res.Errors) > 0 {
				// It is part of the last error.
				res.Errors[len(res.Errors)-1].Msg += fmt.Sprintf("\n\t%s: %s", pos, more)
				return
			}
			res.Errors = append(res.Errors, Error{Pos: pos, Msg: e.Msg})
		},
	}
	res.Pkg, _ = conf.Check(path, ps.cfg.Fset, files, res.Info)
	slices.SortStableFunc(res.Errors, func(a, b Error) int {
		return cmp.Or(strings.Compare(a.Pos.Filename, b.Pos.Filename), cmp.Compare(a.Pos.Line, b.Pos.Line), cmp.Compare(a.Pos.Column, b.Pos.Column))
	})
	return res
}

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
	if dep == nil {
		return nil, fmt.Errorf("package %s is not among the dependencies of %s", id, p.ID)
	}
	if dep.source {
		dep.light.once.Do(func() { dep.light.info = ps.check(dep, true) })
		return dep.light.info.Pkg, nil
	}
	file := ps.exports[id]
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

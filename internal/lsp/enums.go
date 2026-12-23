package lsp

import (
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Documents that use the enums of others.
//
// The translation of Level.Warn depends on whether Level is an enum, which is in
// another file, and that of connect("localhost") on whether it has all the
// arguments. The errors in Server{} depend on the fields that are required. goty-lsp knows
// what the documents declare and use from their names alone (see transpile.Names), so that
// most edits do not change it, and those documents depend on types.
//
// Who holds proxy.editing uses an enumNames.
type enumNames struct {
	p       *proxy
	enums   map[string]bool // the names of enums and of their aliases, and what transpile.Names.Funcs has
	missing map[string]bool // the packages that go does not find: see load.EnumFinder
	// functions has the names of the functions and methods with default values.
	functions map[string]bool
	// goFiles has the aliases of the .go files of the workspace that goty-lsp has
	// read, by path, and scanned tells that they are all there. It is nil until
	// there is a document.
	goFiles map[string]*transpile.Names
	scanned bool
	// modules has what finds the enums of other modules, by the directory of the
	// module that uses them.
	modules map[string]*dependencies
}

// dependencies are the packages of other modules that the documents of a module
// import. The go command says where they are, in the background.
type dependencies struct {
	finder *load.EnumFinder
	asked  map[string]bool // the import paths; true if it has answered
}

// A lookup is a question for the go command.
type lookup struct {
	deps   *dependencies
	finder *load.EnumFinder // for the answer
	paths  []string
}

// used reports whether d uses an enum of another file.
func (e *enumNames) used(d *document) bool {
	return d.names != nil && load.UsesEnums(d.names, e.enums, e.missing)
}

// known reports whether d uses an enum of another file that exists, and not only
// a package that go does not find.
func (e *enumNames) known(d *document) bool {
	return d.names != nil && load.UsesEnums(d.names, e.enums, nil)
}

// update finds out which names are enums, and returns the documents that now
// use one, or do not anymore, and what to ask about packages. After that there
// has to be another update.
func (e *enumNames) update() (affected []*document, lookups []*lookup) {
	var docs []*document
	e.p.mu.Lock()
	for _, d := range e.p.docs {
		if d.known != nil {
			docs = append(docs, d)
		}
	}
	e.p.mu.Unlock()

	var names []*transpile.Names
	modules := make(map[string]map[string]*transpile.Names)
	for _, d := range docs {
		names = append(names, d.known)
		root := e.p.types.root(filepath.Dir(d.goty))
		if modules[root] == nil {
			modules[root] = make(map[string]*transpile.Names)
		}
		modules[root][d.goty] = d.known
	}
	if e.goFiles == nil && docs != nil {
		e.goFiles = make(map[string]*transpile.Names)
	}
	missing := make(map[string]bool)
	for root, files := range modules {
		deps := e.dependencies(root)
		found, unknown := deps.finder.Find(files)
		names = append(names, found...)
		var paths []string
		outdated := deps.finder.Outdated()
		for path := range unknown {
			if answered, asked := deps.asked[path]; answered && !(outdated && path == load.AllModules) {
				missing[path] = true
			} else if !asked || answered {
				deps.asked[path] = false
				paths = append(paths, path)
			}
		}
		if paths != nil {
			lookups = append(lookups, &lookup{deps, e.finder(root), paths})
		}
	}

	old, oldMissing := e.enums, e.missing
	e.enums, e.missing = nil, missing
	if slices.ContainsFunc(names, (*transpile.Names).Matter) {
		if !e.scanned {
			e.scan()
		}
		e.enums = transpile.Enums(slices.AppendSeq(names, maps.Values(e.goFiles)))
	}
	e.functions = functionsIn(e.enums)
	e.p.mu.Lock()
	e.p.declared = e.enums
	e.p.mu.Unlock()
	if maps.Equal(old, e.enums) && maps.Equal(oldMissing, e.missing) {
		return nil, lookups
	}
	return slices.DeleteFunc(docs, func(d *document) bool {
		return load.UsesEnums(d.known, old, oldMissing) == load.UsesEnums(d.known, e.enums, e.missing)
	}), lookups
}

// dependencies returns those of the module in the directory root.
func (e *enumNames) dependencies(root string) *dependencies {
	deps := e.modules[root]
	if deps == nil {
		deps = &dependencies{finder: e.finder(root), asked: make(map[string]bool)}
		deps.finder.ReadFile = e.p.types.read
		deps.finder.Aliases = e.aliases
		if e.modules == nil {
			e.modules = make(map[string]*dependencies)
		}
		e.modules[root] = deps
	}
	return deps
}

// finder returns what finds the enums of other modules for the one in root. It
// only looks at the disk.
func (e *enumNames) finder(root string) *load.EnumFinder {
	cfg := e.p.types.config(root)
	cfg.ReadFile = os.ReadFile
	return &load.EnumFinder{
		Config:   cfg,
		Modules:  []string{root},
		Packages: make(map[string]*load.EnumPackage),
		Files: func(dir string) []string {
			var names []string
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				names = append(names, e.Name())
			}
			return names
		},
	}
}

// answer adds the answers to what l asks, if nobody has forgotten it.
func (l *lookup) answer() {
	maps.Copy(l.deps.finder.Packages, l.finder.Packages)
	for _, path := range l.paths {
		l.deps.asked[path] = true
	}
}

// updated is update after a change in a document or in a .go file. The documents
// that it affects get another translation in a moment.
func (e *enumNames) updated() {
	docs, lookups := e.update()
	e.schedule(docs, nil)
	for _, l := range lookups {
		done := e.p.commands.start()
		if done == nil {
			return
		}
		go func() {
			l.finder.Resolve(l.paths)
			done()
			e.p.editing.Lock()
			defer e.p.editing.Unlock()
			if l.answer(); !e.p.exited() {
				e.updated()
			}
		}()
	}
}

// schedule has docs translated again in a moment, other than those in except.
func (e *enumNames) schedule(docs []*document, except map[*document]bool) {
	for _, d := range docs {
		if except[d] {
			continue
		}
		m := e.p.types.module(d)
		m.docs[d] = true
		e.p.types.schedule(m, false)
	}
}

// changed tells that d has other names, or is not a file for gopls anymore.
func (e *enumNames) changed(d *document) {
	old, names := d.known, d.names
	if !e.p.isVirtual(d) {
		names = nil
	}
	if d.known = names; old == names {
		return
	}
	if old == nil {
		old = new(transpile.Names)
	}
	if names == nil {
		names = new(transpile.Names)
	}
	if !slices.Equal(old.Enums, names.Enums) || !slices.Equal(old.Funcs, names.Funcs) || !sameAliases(old, names) {
		e.updated()
	}
}

func sameAliases(a, b *transpile.Names) bool {
	return slices.Equal(a.Aliases, b.Aliases) && slices.Equal(a.Imports, b.Imports)
}

// opened is changed for several documents, which get their first translation
// after it. It waits for the go command.
func (e *enumNames) opened(docs []*document) {
	opened := make(map[*document]bool)
	for _, d := range docs {
		opened[d] = true
		if d.known = nil; e.p.isVirtual(d) {
			d.known = d.names
		}
	}
	for {
		docs, lookups := e.update()
		e.schedule(docs, opened)
		if lookups == nil {
			return
		}
		e.p.editing.Unlock()
		for _, l := range lookups {
			l.finder.Resolve(l.paths)
		}
		e.p.editing.Lock()
		for _, l := range lookups {
			l.answer()
		}
	}
}

// changedOnDisk tells that the file at path, a .go file or one that says what the
// modules are, is another one or does not exist anymore.
func (e *enumNames) changedOnDisk(path string) {
	if strings.HasSuffix(path, ".go") {
		e.goChanged(path)
	} else if e.goFiles != nil {
		e.modules = nil
		e.updated()
	}
}

// goChanged is changedOnDisk for a .go file, in the editor if it is open there.
func (e *enumNames) goChanged(path string) {
	if e.goFiles == nil || !strings.HasSuffix(path, ".go") {
		return
	}
	old := e.goFiles[path]
	if old == nil {
		old = new(transpile.Names)
	}
	delete(e.goFiles, path)
	if !sameAliases(old, e.aliases(path)) {
		e.updated()
	}
}

// aliases returns the aliases in the .go file at path.
func (e *enumNames) aliases(path string) *transpile.Names {
	n := e.goFiles[path]
	if n == nil {
		text, _ := e.p.types.read(path)
		n = transpile.GoAliases(text)
		e.goFiles[path] = n
	}
	return n
}

// scan reads the .go files of the workspace.
func (e *enumNames) scan() {
	e.scanned = true
	for _, f := range e.p.folders {
		for _, root := range f.roots {
			load.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				switch {
				case err != nil:
				case d.IsDir():
					if path != root && skippedDir(d.Name()) {
						return filepath.SkipDir
					}
				case strings.HasSuffix(path, ".go"):
					e.aliases(path)
				}
				return nil
			})
		}
	}
	for path := range e.p.types.files { // open, and maybe outside the workspace
		e.aliases(path)
	}
}

// declared returns the range of what declares the name at r in gopls's text: that of the
// enum, also in gopls's text, if it is a method that only the translation of the enum has,
// such as Has, or that of the first field that can be absent, if it is in the type that these fields
// have in Go. Otherwise it returns r.
func (t *translation) declared(r textRange, enc encoding) textRange {
	if _, exact := t.toText(r, enc); exact {
		return r
	}
	fset := token.NewFileSet()
	file, _ := goparser.ParseFile(fset, "", t.out.text, goparser.SkipObjectResolution)
	if file == nil {
		return r
	}
	offset := func(pos token.Pos) int { return fset.PositionFor(pos, false).Offset }
	at, recv := t.out.offset(r.Start, enc), ""
	for _, decl := range file.Decls {
		if decl, ok := decl.(*goast.GenDecl); ok && t.isAddedField(decl) && offset(decl.Pos()) <= at && at < offset(decl.End()) {
			return t.firstOptional(r, enc)
		}
	}
	for _, decl := range file.Decls {
		if decl, ok := decl.(*goast.FuncDecl); ok && decl.Recv != nil && offset(decl.Name.Pos()) == at {
			typ := decl.Recv.List[0].Type
			if star, ok := typ.(*goast.StarExpr); ok {
				typ = star.X
			}
			if index, ok := typ.(*goast.IndexExpr); ok && t.isAddedField(index) {
				return t.firstOptional(r, enc)
			}
			if id, ok := typ.(*goast.Ident); ok {
				recv = id.Name
			}
		}
	}
	for _, decl := range file.Decls {
		decl, ok := decl.(*goast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range decl.Specs {
			if spec, ok := spec.(*goast.TypeSpec); ok && spec.Name.Name == recv {
				return textRange{t.out.position(offset(spec.Name.Pos()), enc), t.out.position(offset(spec.Name.End()), enc)}
			}
		}
	}
	return r
}

// given returns why nobody can rename what has the name at r in gopls's text, if only the translation declares it: a method
// of an enum, or something in the type of the fields that can be absent. Otherwise it returns "".
func (t *translation) given(r textRange, enc encoding) string {
	decl := t.declared(r, enc)
	if decl == r || t.file == nil || t.file.AST == nil {
		return ""
	}
	if t.file.AST.Optional.IsValid() && decl == t.firstOptional(r, enc) {
		return "it is in the type that the fields that can be absent have in Go"
	}
	name, _ := t.out.slice(decl, enc)
	if slices.ContainsFunc(t.file.AST.Decls, func(d ast.Decl) bool {
		enum, ok := d.(*ast.EnumDecl) // the variants of one with data have the methods of the source
		return ok && enum.Name.Name == string(name) && !enum.HasData()
	}) {
		return "it is a method that the enum has without declaring it"
	}
	return ""
}

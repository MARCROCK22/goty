package lsp

import (
	"cmp"
	"go/token"
	"slices"
	"strconv"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// packageNames gives the names that enums and packages have in a file, for the code that an
// edit writes there.
type packageNames struct {
	file    *ast.File
	info    *transpile.Types
	at      token.Pos          // where the code goes
	hidden  bool               // whether something else has one of the names there
	imports []transpile.Import // those that the file does not have, and needs
}

// lookup returns what is called name where the code goes, or nil.
func (n *packageNames) lookup(name string) types.Object {
	scope := n.info.Info.Scopes[n.file]
	if scope == nil {
		return nil
	}
	if inner := scope.Innermost(n.at); inner != nil {
		scope = inner
	}
	_, obj := scope.LookupParent(name, n.at)
	return obj
}

// enum returns the name of e in the file, with that of its package if it needs it.
func (n *packageNames) enum(e *types.Enum) string { return n.typeName(e.Obj()) }

// typeName returns the name of the type obj in the file, with that of its package if it
// needs it.
func (n *packageNames) typeName(obj *types.TypeName) string {
	if pkg := n.name(obj.Pkg()); pkg != "" {
		return pkg + "." + obj.Name()
	}
	n.hidden = n.hidden || n.lookup(obj.Name()) != obj
	return obj.Name()
}

// name returns the name of p in the file, or "" if its declarations need none.
func (n *packageNames) name(p *types.Package) string {
	if p == n.info.Pkg {
		return ""
	}
	isImport := func(name string) bool {
		pkg, _ := n.lookup(name).(*types.PkgName)
		return pkg != nil && pkg.Imported() == p
	}
	found := ""
	for _, spec := range n.file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err != nil || path != p.Path() {
			continue
		}
		switch {
		case spec.Name == nil:
			found = p.Name()
		case spec.Name.Name == ".":
			return ""
		case spec.Name.Name != "_":
			found = spec.Name.Name
		}
		if found != "" && isImport(found) {
			return found
		}
	}
	if found != "" {
		n.hidden = true
		return found
	}
	for _, imp := range n.imports {
		if imp.Path == p.Path() {
			name := cmp.Or(imp.Name, p.Name())
			n.hidden = n.hidden || n.lookup(name) != nil
			return name
		}
	}
	isTaken := func(name string) bool {
		return n.lookup(name) != nil || slices.ContainsFunc(n.imports, func(imp transpile.Import) bool {
			return name == cmp.Or(imp.Name, packageName(imp.Path))
		})
	}
	name := p.Name()
	for i := 2; isTaken(name); i++ {
		name = p.Name() + strconv.Itoa(i)
	}
	imp := transpile.Import{Path: p.Path()}
	if packageName(p.Path()) != name {
		imp.Name = name
	}
	n.imports = append(n.imports, imp)
	return name
}

// edits returns the edits that add to the file the imports that it needs. It reports
// whether the file can have them.
func (n *packageNames) edits(src *transpile.Source) (edits []offsetEdit, ok bool) {
	if n.imports == nil {
		return nil, true
	}
	text, ok := transpile.EditImports(src.Src, nil, n.imports)
	if !ok {
		return nil, false
	}
	return []offsetEdit{diffSpan(src.Src, text)}, true
}

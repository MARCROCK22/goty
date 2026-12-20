package lsp

import (
	"slices"
	"strconv"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// packageNames gives the names that packages have in a file, for the code that an edit
// writes there.
type packageNames struct {
	file    *ast.File
	pkg     *types.Package     // the one of file
	imports []transpile.Import // those that the file does not have, and needs
}

// name returns the name of p in the file, or "" if its declarations need none.
func (n *packageNames) name(p *types.Package) string {
	if p == n.pkg {
		return ""
	}
	for _, spec := range n.file.Imports {
		if path, err := strconv.Unquote(spec.Path.Value); err != nil || path != p.Path() {
			continue
		}
		switch {
		case spec.Name == nil:
			return p.Name()
		case spec.Name.Name == ".":
			return ""
		case spec.Name.Name != "_":
			return spec.Name.Name
		}
	}
	imp := transpile.Import{Path: p.Path()}
	if packageName(p.Path()) != p.Name() {
		imp.Name = p.Name()
	}
	if !slices.Contains(n.imports, imp) {
		n.imports = append(n.imports, imp)
	}
	return p.Name()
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

package lsp

import (
	"encoding/json"
	"fmt"
	"go/token"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// The type parameters of an enum with data, and those of a type with the attribute implements,
// are several in Go: each variant has its own, and so does the function with the variables for
// the interfaces. gopls only finds one of them, so goty-lsp answers what is about all.

// typeParamRequest returns the answer to m if it is about the places of one of those type
// parameters. ok is false if it is not.
func (p *proxy) typeParamRequest(m message) (answer any, err error, ok bool) {
	switch m.Method {
	case "textDocument/references", "textDocument/documentHighlight", "textDocument/rename":
	default:
		return nil, nil, false
	}
	d, info, at := p.typesAt(m.Params)
	if info == nil {
		return nil, nil, false
	}
	src := p.parse(d)
	id := identAt(src.AST, at)
	if id == nil {
		return nil, nil, false
	}
	object := func(id *ast.Ident) types.Object {
		if obj := info.Info.Defs[id]; obj != nil {
			return obj
		}
		return info.Info.Uses[id]
	}
	obj, _ := object(id).(*types.TypeName)
	if obj == nil {
		return nil, nil, false
	}
	if _, isParam := obj.Type().(*types.TypeParam); !isParam {
		return nil, nil, false
	}
	decl := declarationAt(src.AST, id.Pos())
	if decl == nil {
		return nil, nil, false
	}

	var params struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		NewName string `json:"newName"`
		Context struct {
			IncludeDeclaration bool `json:"includeDeclaration"`
		} `json:"context"`
	}
	if json.Unmarshal(m.Params, &params) != nil {
		return nil, nil, false
	}
	uri := params.TextDocument.URI
	text := newIndexedText(src.Src)
	place := func(n ast.Node) textRange {
		position := func(pos token.Pos) position { return text.position(src.File.Offset(pos), p.encoding()) }
		return textRange{position(n.Pos()), position(n.End())}
	}
	var ids []*ast.Ident
	taken := false
	ast.Inspect(decl, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if object(id) == obj {
				ids = append(ids, id)
			}
			taken = taken || id.Name == params.NewName
		}
		return true
	})
	list := []any{}
	switch m.Method {
	case "textDocument/references":
		for _, id := range ids {
			if params.Context.IncludeDeclaration || info.Info.Defs[id] == nil {
				list = append(list, map[string]any{"uri": uri, "range": place(id)})
			}
		}
		return list, nil, true
	case "textDocument/documentHighlight":
		for _, id := range ids {
			list = append(list, map[string]any{"range": place(id), "kind": 1})
		}
		return list, nil, true
	}
	switch name := params.NewName; {
	case name == obj.Name():
		return nil, nil, true
	case !token.IsIdentifier(name) || name == "_":
		return nil, fmt.Errorf("goty-lsp cannot use the name %q for a type parameter", name), true
	case scanner.IsKeyword(name):
		return nil, keywordError(name), true
	case taken:
		return nil, fmt.Errorf("goty-lsp cannot use the name %s: the declaration of the type has another %s", name, name), true
	}
	for _, id := range ids {
		list = append(list, textEdit{Range: place(id), NewText: params.NewName})
	}
	return map[string]any{"documentChanges": []any{map[string]any{
		"textDocument": map[string]any{"uri": uri, "version": d.version},
		"edits":        list,
	}}}, nil, true
}

// declarationAt returns the declaration at pos of an enum with data, or of a type with the
// attribute implements, or nil.
func declarationAt(file *ast.File, pos token.Pos) ast.Node {
	i := slices.IndexFunc(file.Decls, func(d ast.Decl) bool { return d.Pos() <= pos && pos < d.End() })
	if i < 0 {
		return nil
	}
	switch d := file.Decls[i].(type) {
	case *ast.EnumDecl:
		if d.HasData() {
			return d
		}
	case *ast.GenDecl:
		for _, s := range d.Specs {
			s, ok := s.(*ast.TypeSpec)
			switch {
			case !ok:
			case d.Attrs.Get("implements") != nil:
				return d // with the attribute
			case s.Attrs.Get("implements") != nil && s.Pos() <= pos && pos < s.End():
				return s
			}
		}
	}
	return nil
}

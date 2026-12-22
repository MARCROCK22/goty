package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"slices"
	"time"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// keywordRename returns an error if edit, the changes of a rename to name, puts that name
// in a .gty file and it is a keyword of goty.
func (p *proxy) keywordRename(name string, edit any) error {
	if !scanner.IsKeyword(name) {
		return nil
	}
	var e struct { // its maps and lists can have several types
		Changes         map[string]json.RawMessage `json:"changes"`
		DocumentChanges []struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
		} `json:"documentChanges"`
	}
	data, _ := json.Marshal(edit)
	json.Unmarshal(data, &e)
	var uris []string
	for uri := range e.Changes {
		uris = append(uris, uri)
	}
	for _, c := range e.DocumentChanges {
		uris = append(uris, c.TextDocument.URI)
	}
	for _, uri := range uris {
		if p.isGotyFile(pathFromURI(uri)) {
			return keywordError(name)
		}
	}
	return nil
}

func keywordError(name string) error {
	return fmt.Errorf("goty-lsp cannot use the name %s: it is a keyword of goty, which cannot be a name in a .gty file", name)
}

// messageRename returns an error if m is a request for a rename that would give another
// meaning to a name in the message of a variant of an enum of errors. For gopls, the data of the
// variant are fields there, which nothing hides.
func (p *proxy) messageRename(m message) error {
	if m.Method != "textDocument/rename" {
		return nil
	}
	var params struct {
		NewName string `json:"newName"`
	}
	d, info, at := p.typesAt(m.Params)
	if info == nil || json.Unmarshal(m.Params, &params) != nil {
		return nil
	}
	file := p.parse(d).AST
	var variants []*types.Variant
	for _, d := range file.Decls {
		if d, ok := d.(*ast.EnumDecl); ok && d.IsError() {
			if obj, _ := info.Info.Defs[d.Name].(*types.TypeName); obj != nil && types.EnumOf(obj.Type()) != nil {
				variants = append(variants, types.EnumOf(obj.Type()).Variants()...)
			}
		}
	}
	obj := renamedObject(file, info, variants, at)
	if obj == nil || obj.Parent() == nil {
		return nil
	}
	for _, v := range variants {
		if v.Decl().Value == nil {
			continue
		}
		var err error
		ast.Inspect(v.Decl().Value, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok || err != nil {
				return err == nil
			}
			scope := info.Info.Scopes[file].Innermost(id.Pos())
			if _, found := scope.LookupParent(id.Name, id.Pos()); found == nil || found != info.Info.Uses[id] {
				return true // a declaration, or a name that is not looked for in the scopes
			}
			switch where, other := scope.LookupParent(params.NewName, id.Pos()); {
			case other == nil:
			case info.Info.Uses[id] == obj && where != obj.Parent() && isInside(where, obj.Parent()), // it would be the other one
				id.Name == params.NewName && where != obj.Parent() && isInside(obj.Parent(), where) && isInside(scope, obj.Parent()): // or this one
				err = fmt.Errorf("goty-lsp cannot use the name %s: the message of %s has another %s, and one would hide the other", params.NewName, v, params.NewName)
			}
			return true
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// renamedObject returns what has the name at the position at of file, or nil. For the data of
// one of variants, it is the variable of its message.
func renamedObject(file *ast.File, info *transpile.Types, variants []*types.Variant, at token.Pos) types.Object {
	var name *ast.Ident
	ast.Inspect(file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Pos() <= at && at <= id.End() {
			name = id
		}
		return n != nil && n.Pos() <= at && at <= n.End()
	})
	if name == nil {
		return nil
	}
	for _, v := range variants {
		if v.Decl().Params == nil || at < v.Decl().Params.Pos() || v.Decl().Params.End() < at {
			continue
		}
		i := 0
		for _, f := range v.Decl().Params.List {
			for _, id := range f.Names {
				if id == name && i < len(v.Data()) {
					return v.Data()[i]
				}
				i++
			}
		}
	}
	if obj := info.Info.Uses[name]; obj != nil {
		return obj
	}
	return info.Info.Defs[name]
}

// isInside reports whether scope is in outer, or is outer.
func isInside(scope, outer *types.Scope) bool {
	for ; scope != nil; scope = scope.Parent() {
		if scope == outer {
			return true
		}
	}
	return false
}

// Renaming an enum.
//
// For gopls, an enum and its variants have nothing to do with each other, but in
// Go the names of the variants begin with that of the enum. So goty-lsp asks
// gopls to rename the variants too, and takes from that the places where the Go
// name is written, in .go files or in .gty files that use them as types. The
// rest comes by itself, since the translation has other names.

// An enumRename is an enum that gets another name.
type enumRename struct {
	path string // the .go name of the file with its declaration
	tr   *translation
	decl *ast.EnumDecl
	name string // the new one
}

// renamedEnum returns the enum whose name is in the source from start to end,
// which gets another one, or nil.
func (t *translation) renamedEnum(start, end int, name string) *enumRename {
	if t.file == nil {
		return nil
	}
	for _, d := range t.file.AST.Decls {
		if d, ok := d.(*ast.EnumDecl); ok && t.file.File.Offset(d.Name.Pos()) == start && t.file.File.Offset(d.Name.End()) == end {
			return &enumRename{tr: t, decl: d, name: name}
		}
	}
	return nil
}

// renameVariants returns result, the edits that rename the enum e, with those
// for the Go names of its variants. all are the translations that gopls had
// then. It asks gopls.
func (p *proxy) renameVariants(result any, e *enumRename, all map[string]*translation, enc encoding) (any, error) {
	for path, tr := range all {
		if tr == e.tr {
			e.path = path
		}
	}
	var answers []<-chan message
	for _, v := range e.decl.Variants {
		at := e.tr.file.File.Offset(v.Name.Pos())
		i := slices.IndexFunc(e.tr.names, func(n changedName) bool { return n.src == at })
		if i < 0 {
			continue
		}
		answers = append(answers, p.ask("textDocument/rename", map[string]any{
			"textDocument": map[string]any{"uri": uriFromPath(e.path)},
			"position":     e.tr.out.position(e.tr.names[i].out, enc),
			"newName":      e.name + v.Name.Name,
		}))
	}
	timeout := time.After(loadTimeout)
	for _, answer := range answers {
		var m message
		select {
		case m = <-answer:
		case <-timeout:
			return nil, errors.New("goty-lsp: gopls does not answer")
		}
		if len(m.Error) > 0 {
			var err struct {
				Message string `json:"message"`
			}
			json.Unmarshal(m.Error, &err)
			return nil, fmt.Errorf("renaming the variants in Go: %s", err.Message)
		}
		more, ok := decode(m.Result)
		if !ok {
			continue
		}
		w := &mapper{enc: enc, find: func(uri string) *translation { return all[pathFromURI(uri)] }, toText: true, names: true, goNames: true}
		w.value(more, nil)
		addEdits(object(result), object(more))
	}
	return result, nil
}

// addEdits adds to edit the edits of more. Both are a WorkspaceEdit.
func addEdits(edit, more map[string]any) {
	if changes := object(more["changes"]); changes != nil && object(edit["changes"]) != nil {
		for uri, edits := range changes {
			old, _ := object(edit["changes"])[uri].([]any)
			if edits, _ := edits.([]any); len(edits) > 0 {
				object(edit["changes"])[uri] = append(old, edits...)
			}
		}
	}
	list, _ := edit["documentChanges"].([]any)
	changes, _ := more["documentChanges"].([]any)
	for _, c := range changes {
		edits, _ := object(c)["edits"].([]any)
		if len(edits) == 0 {
			continue
		}
		uri := object(object(c)["textDocument"])["uri"]
		i := slices.IndexFunc(list, func(old any) bool { return object(object(old)["textDocument"])["uri"] == uri })
		if i < 0 {
			list = append(list, c)
			continue
		}
		old, _ := object(list[i])["edits"].([]any)
		object(list[i])["edits"] = append(old, edits...)
	}
	if list != nil {
		edit["documentChanges"] = list
	}
}

// ask sends gopls a request of goty-lsp, with names of .go files, and returns
// where its answer will be.
func (p *proxy) ask(method string, params any) <-chan message {
	answer := make(chan message, 1)
	p.mu.Lock()
	p.asks++
	id := fmt.Sprintf(`"goty-lsp-%d"`, p.asks)
	p.asked[id] = answer
	p.mu.Unlock()
	if err := p.server.writeJSON(map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id), "method": method, "params": params}); err != nil {
		answer <- message{Error: json.RawMessage(`{"message": "gopls has ended"}`)}
	}
	return answer
}

// answered passes m, a response of gopls, on to what asked for it, and reports
// whether it is the one of a request of goty-lsp.
func (p *proxy) answered(m message) bool {
	p.mu.Lock()
	answer := p.asked[string(m.ID)]
	delete(p.asked, string(m.ID))
	p.mu.Unlock()
	if answer != nil {
		answer <- m
	}
	return answer != nil
}

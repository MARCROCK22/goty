package lsp

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"github.com/MARCROCK22/goty/internal/diff"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
)

// A textEdit is an LSP TextEdit.
type textEdit struct {
	Range   textRange `json:"range"`
	NewText string    `json:"newText"`
}

// formatting answers a textDocument/formatting request for a .gty file,
// which goty-lsp formats itself, as `goty fmt` does: gopls has a translation
// of the file, not the file. It reports whether the request was for one. The
// caller holds p.editing.
func (p *proxy) formatting(m message) (bool, error) {
	uri := gotyDocument(m.Params)
	if uri == "" {
		return false, nil
	}
	path := pathFromURI(uri)
	p.mu.Lock()
	d := p.docs[path]
	enc := p.enc
	p.mu.Unlock()

	var src []byte
	if d != nil && (d.open || d.onDisk) {
		src = d.text
	} else {
		var err error
		if src, err = os.ReadFile(path); err != nil {
			return true, p.respondError(m.ID, err)
		}
	}
	typed := src
	if d != nil {
		typed = p.inferredTypes(d, src)
	}
	res, err := formatted(typed)
	if err != nil {
		return true, p.respondError(m.ID, err)
	}
	return true, p.client.writeJSON(map[string]any{
		"jsonrpc": "2.0", "id": m.ID, "result": lineEdits(string(src), string(res), enc),
	})
}

// formatted returns src as `goty fmt` writes it.
func formatted(src []byte) ([]byte, error) {
	f, err := format.Parse("", src, true, false)
	if err != nil {
		return nil, err
	}
	f.SetEnumTypes()
	if f.Complete() {
		ast.SortImports(f.Fset, f.AST)
	}
	return f.Bytes()
}

// inferredTypes returns text, that of d, with the types that goty infers and it does
// not say. It does not wait for the packages: if they are not there yet, the next
// time the document is formatted they will be.
func (p *proxy) inferredTypes(d *document, text []byte) (typed []byte) {
	if !p.isVirtual(d) || !p.types.needs(d) {
		return text
	}
	defer func() {
		if e := recover(); e != nil { // a bug
			fmt.Fprintf(p.log, "goty-lsp: adding types to %s: %v\n%s\n", d.goty, e, debug.Stack())
			typed = text
		}
	}()
	info, _ := p.types.info(d)
	if info == nil || p.parse(d).Err != nil {
		return text
	}
	pkgs := p.types.module(d).pkgs
	return pkgs.AddTypes(pkgs.Find(d.goPath), d.goPath)
}

// respondError answers a request of the editor with an error, with the code
// gopls gives its own.
func (p *proxy) respondError(id json.RawMessage, err error) error {
	return p.client.writeJSON(map[string]any{
		"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": 0, "message": err.Error()},
	})
}

// lineEdits returns the edits that turn old into new. They are small, so that
// the editor keeps the cursor, the selection and its marks in place: where
// lines change but are as many as before, each gets its own edit, and an edit
// holds only what changes.
func lineEdits(old, new string, enc encoding) []textEdit {
	edits := []textEdit{}
	oldLines := diff.Split(old)
	add := func(start int, from, to string) {
		if from == to {
			return
		}
		c := contentDiff([]byte(from), []byte(to), enc)
		c.Range.Start.Line += start
		c.Range.End.Line += start
		edits = append(edits, textEdit{Range: *c.Range, NewText: c.Text})
	}
	for _, e := range diff.Edits(oldLines, diff.Split(new)) {
		if e.End-e.Start == len(e.New) {
			for i, line := range e.New {
				add(e.Start+i, oldLines[e.Start+i], line)
			}
		} else {
			add(e.Start, strings.Join(oldLines[e.Start:e.End], ""), strings.Join(e.New, ""))
		}
	}
	return edits
}

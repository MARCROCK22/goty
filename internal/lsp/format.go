package lsp

import (
	"encoding/json"
	"os"
	"strings"

	"goty/internal/diff"
	"goty/internal/syntax/format"
)

// A textEdit is an LSP TextEdit.
type textEdit struct {
	Range   textRange `json:"range"`
	NewText string    `json:"newText"`
}

// formatting answers a textDocument/formatting request for a .goty file,
// which goty-lsp formats itself, as `goty fmt` does: gopls has a translation
// of the file, not the file. It reports whether the request was for one.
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
	res, err := format.Source(src)
	if err != nil {
		return true, p.respondError(m.ID, err)
	}
	return true, p.client.writeJSON(map[string]any{
		"jsonrpc": "2.0", "id": m.ID, "result": lineEdits(string(src), string(res), enc),
	})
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

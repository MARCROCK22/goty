package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"goty/internal/transpile"
)

// Requests and responses about documents with syntax of goty: see mapping.go.
// Where the user points at something that gopls does not have, such as the "if"
// of an if expression, goty-lsp answers that there is nothing there. Changes to
// a file that gopls proposes are passed on only if they are changes to what the
// user wrote.

// A pending is a request of the editor that gopls has not answered.
type pending struct {
	method string
	// all are the translations that gopls had when it got the request, and tr
	// the one of the document that it is about, if any.
	all map[string]*translation
	tr  *translation
	// exact reports whether the code that the request is about is in the
	// document as gopls has it.
	exact bool
	// positions are those of a selectionRange request.
	positions []position
	hover     *enumHover
}

// errAddedCode is the answer to a request for a change that goty-lsp cannot
// make.
var errAddedCode = errors.New("goty-lsp cannot make this change: it is in code that goty adds to the translation of the file")

// mapRequest returns body, a request of the editor with the names that gopls
// knows, with the positions that it knows, and remembers it for the response.
// It reports false if it does not have to go to gopls, because the answer is
// null.
func (p *proxy) mapRequest(m message, body []byte) ([]byte, bool) {
	var hover *enumHover
	if m.Method == "textDocument/hover" {
		hover = p.enumHover(m)
	}
	p.mu.Lock()
	q := &pending{method: m.Method, all: p.translations, exact: true, hover: hover}
	enc := p.enc
	p.mu.Unlock()
	if len(q.all) == 0 {
		return body, true
	}
	v, ok := decode(body)
	msg, _ := v.(map[string]any)
	params, _ := msg["params"].(map[string]any)
	if !ok || params == nil {
		return body, true
	}
	for _, key := range []string{"textDocument", "item"} {
		if doc, ok := params[key].(map[string]any); ok {
			uri, _ := doc["uri"].(string)
			q.tr = q.find(uri)
		}
	}
	if q.tr != nil {
		if pos, ok := positionIn(object(params["position"])); ok {
			if _, exact := q.tr.toOut(textRange{pos, pos}, enc); !exact {
				return nil, false
			}
		}
		region, hasRegion := rangeIn(object(params["range"]))
		if hasRegion {
			_, q.exact = q.tr.toOut(region, enc)
		}
		list, _ := params["positions"].([]any)
		for _, e := range list {
			pos, _ := positionIn(object(e))
			q.positions = append(q.positions, pos)
		}
		if name, ok := params["newName"].(string); ok {
			pos, _ := positionIn(object(params["position"]))
			if n := q.tr.nameAt(pos, enc); n != nil {
				params["newName"] = q.tr.renamed(n, name)
			}
		}
		w := &mapper{enc: enc, find: q.find}
		w.object(params, q.tr)
		if hasRegion && (m.Method == "textDocument/inlayHint" || m.Method == "textDocument/semanticTokens/range") {
			params["range"] = q.tr.cover(region, enc)
		}
		body = encode(msg, body)
	}
	p.mu.Lock()
	p.pending[string(m.ID)] = q
	p.mu.Unlock()
	return body, true
}

func (q *pending) find(uri string) *translation { return q.all[pathFromURI(uri)] }

// object returns v if it is an object.
func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// encode returns msg in JSON, or body if that fails.
func encode(msg any, body []byte) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(msg) != nil {
		return body
	}
	return bytes.TrimSuffix(b.Bytes(), []byte("\n"))
}

// mapResponse returns body, a response of gopls, with the editor's positions.
func (p *proxy) mapResponse(m message, body []byte) []byte {
	p.mu.Lock()
	q := p.pending[string(m.ID)]
	delete(p.pending, string(m.ID))
	enc := p.enc
	p.mu.Unlock()
	if q == nil || len(m.Result) == 0 || string(m.Result) == "null" {
		return body
	}
	if q.tr == nil && !bytes.Contains(m.Result, []byte(`.go"`)) && !bytes.Contains(m.Result, []byte(transpile.EditorPrefix)) {
		return body // nothing about a file of goty
	}
	data := []byte(m.Result)
	if q.method != "textDocument/completion" && bytes.Contains(data, []byte(transpile.EditorMethod)) {
		data = withoutInterfaces(data)
	}
	result, ok := decode(data)
	if !ok {
		return body
	}
	response := map[string]any{"jsonrpc": "2.0", "id": m.ID}
	if result, err := q.mapResult(result, enc); err != nil {
		response["error"] = map[string]any{"code": 0, "message": err.Error()}
	} else {
		response["result"] = result
	}
	return encode(response, body)
}

// markCanceled returns body, a response of gopls, with the error code that says
// that the editor canceled the request, if it did: gopls does not always give
// it, and VS Code shows the user any other error.
func markCanceled(m message, body []byte) []byte {
	if !bytes.Contains(m.Error, []byte("context canceled")) {
		return body
	}
	var e struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if json.Unmarshal(m.Error, &e) != nil || e.Code != 0 || !strings.HasSuffix(e.Message, "context canceled") {
		return body
	}
	const requestCancelled = -32800
	return encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": requestCancelled, "message": e.Message}}, body)
}

// mapResult returns the result of a request with the editor's positions, or an
// error instead.
func (q *pending) mapResult(result any, enc encoding) (any, error) {
	w := &mapper{enc: enc, find: q.find, toText: true}
	obj := object(result)
	list, _ := result.([]any)
	switch q.method {
	case "textDocument/semanticTokens/full", "textDocument/semanticTokens/range":
		if data, ok := obj["data"].([]any); ok && q.tr != nil {
			obj["data"] = w.semanticTokens(data, q.tr)
		}
		return result, nil

	case "textDocument/selectionRange":
		if q.tr != nil && len(list) == len(q.positions) {
			for i := range list {
				list[i] = w.selectionRange(object(list[i]), q.positions[i], q.tr)
			}
		}
		return result, nil

	case "textDocument/hover":
		if _, ok := w.value(result, q.tr); !ok {
			delete(obj, "range")
		}
		if text := object(obj["contents"]); q.hover != nil && text["kind"] == "markdown" {
			s, _ := text["value"].(string)
			text["value"] = q.hover.describe(s)
		}
		return result, nil

	case "textDocument/completion":
		w.completion = true
		items := list
		if obj != nil {
			items, _ = obj["items"].([]any)
			delete(obj, "items")
			w.object(obj, q.tr) // the default range
		}
		kept := make([]any, 0, len(items))
		for _, item := range items {
			label, _ := object(item)["label"].(string)
			w.inexact = false
			item, _ := w.value(item, q.tr)
			if !w.inexact && !strings.HasPrefix(label, transpile.EditorPrefix) {
				kept = append(kept, item)
			}
		}
		if obj == nil {
			return kept, nil
		}
		obj["items"] = kept
		return obj, nil

	case "textDocument/codeAction":
		kept := make([]any, 0, len(list))
		for _, action := range list {
			kind, _ := object(action)["kind"].(string)
			if !q.exact && !strings.HasPrefix(kind, "source") {
				continue // it is about the code that goty adds
			}
			w.inexact = false
			if action, _ := w.value(action, q.tr); !w.inexact {
				kept = append(kept, action)
			}
		}
		return kept, nil

	case "workspace/executeCommand":
		if files, ok := obj["Files"].([]any); ok && obj["Symbols"] != nil {
			w.packageSymbols(obj["Symbols"], files)
			return result, nil
		}

	case "textDocument/diagnostic":
		if items, ok := obj["items"].([]any); ok && q.tr != nil {
			obj["items"] = q.tr.diagnostics(w, items)
			return result, nil
		}

	case "textDocument/prepareRename":
		if r, ok := rangeIn(object(obj["range"])); ok && q.tr != nil {
			if n := q.tr.nameInOut(r, enc); n != nil {
				obj["placeholder"] = string(q.tr.src[n.src:n.srcEnd])
			}
		}

	case "textDocument/rename":
		w.names = true
	}

	result, ok := w.value(result, q.tr)
	if w.badName != "" {
		return nil, fmt.Errorf("goty-lsp cannot use the name %s: in Go, a variant of an enum has the name of the enum and its own, which begins with an upper case letter", w.badName)
	}
	if w.inexact {
		return nil, errAddedCode
	}
	if !ok {
		return nil, nil
	}
	return result, nil
}

// selectionRange maps the ranges around pos, from the innermost to the
// outermost, which are in a linked list. Among the ones of the translation
// there can be some that are the same in the source, or that do not fit.
func (w *mapper) selectionRange(m map[string]any, pos position, tr *translation) map[string]any {
	ranges := []textRange{{pos, pos}}
	for ; m != nil; m = object(m["parent"]) {
		r, ok := rangeIn(object(m["range"]))
		if !ok {
			break
		}
		mapped, _ := w.textRange(r, tr)
		r, _ = rangeIn(mapped)
		inner := ranges[len(ranges)-1]
		if r != inner && !before(inner.Start, r.Start) && !before(r.End, inner.End) {
			ranges = append(ranges, r)
		}
	}
	if len(ranges) > 1 {
		ranges = ranges[1:] // gopls's are enough
	}
	var out map[string]any
	for i := len(ranges) - 1; i >= 0; i-- {
		next := map[string]any{"range": ranges[i]}
		if out != nil {
			next["parent"] = out
		}
		out = next
	}
	return out
}

// packageSymbols maps the result of the command gopls.package_symbols, where
// symbols name their file by its index in files.
func (w *mapper) packageSymbols(symbols any, files []any) {
	list, _ := symbols.([]any)
	for _, s := range list {
		s := object(s)
		i := 0
		if n, ok := s["file"].(json.Number); ok {
			n, _ := n.Int64()
			i = int(n)
		}
		if i < 0 || i >= len(files) {
			continue
		}
		uri, _ := files[i].(string)
		if tr := w.find(uri); tr != nil {
			for _, key := range []string{"range", "selectionRange"} {
				if v := s[key]; v != nil {
					s[key], _ = w.value(v, tr)
				}
			}
		}
		w.packageSymbols(s["children"], files)
	}
}

// mapServerRequest returns body, a request of gopls, with the editor's
// positions. It returns nil if goty-lsp has answered it.
func (p *proxy) mapServerRequest(m message, body []byte) ([]byte, error) {
	p.mu.Lock()
	q := &pending{all: p.translations}
	enc := p.enc
	p.mu.Unlock()
	if len(q.all) == 0 || m.Method != "workspace/applyEdit" && m.Method != "window/showDocument" {
		return body, nil
	}
	v, ok := decode(body)
	msg, _ := v.(map[string]any)
	params, _ := msg["params"].(map[string]any)
	if !ok || params == nil {
		return body, nil
	}
	w := &mapper{enc: enc, find: q.find, toText: true}
	w.object(params, nil)
	if w.inexact {
		if err := p.client.writeJSON(notification("window/showMessage", map[string]any{"type": 1, "message": errAddedCode.Error()})); err != nil {
			return nil, err
		}
		return nil, p.server.writeJSON(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{
			"applied": false, "failureReason": errAddedCode.Error(),
		}})
	}
	return encode(msg, body), nil
}

func before(a, b position) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Character < b.Character
}

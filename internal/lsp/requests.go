package lsp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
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
	// region is the range that the request is about, in the editor's text, if any.
	region *textRange
	// positions are those of a selectionRange request.
	positions []position
	// hover and completions are what goty-lsp adds to the answer.
	hover       *enumHover
	completions []any
	// added are the names of the package that only the translations have.
	added []string
	// optionals is for the fields that can be absent, in a .gty file.
	optionals *optionals
	// inPresent tells that a request for code actions is about the value of one of them: see
	// proxy.inPresent.
	inPresent bool
	// optionalsIn is mapper.optionals.
	optionalsIn func(path string) *optionals
	// interfaces tells that only an interface can be where the completions go.
	interfaces bool
	// completion is where the completions go, in a .gty file.
	completion *completionPlace
	// enum is the enum that a rename is about, once gopls answers, if any.
	enum *enumRename
	// function is the one that the request is about, if it can have default
	// values: see defaults.go.
	function *functionName
	// field is what a hover is about, if it can be a field or a struct with default
	// values or attributes: see fields.go.
	field *functionName
	// optional is the field that can be absent that a request for the definition of its type is about.
	optional *functionName
	// place is where a name for an argument can go, for a completion.
	place *argPlace
	// symbol is what a request for references or a rename is about, if calls can
	// name it, and request is that request: see argnames.go.
	symbol  *functionName
	request message
	// newName is the one that a rename gives.
	newName string
	// inGoty reports whether the document that the request is about is a .gty file, also
	// if it has no syntax of goty and so no translation.
	inGoty bool
}

// errBreaksString is the answer to a request for a change that puts a line break
// in a string that has only one line.
var errBreaksString = errors.New("goty-lsp cannot make this change: it puts a line break in a value of a string, which can have it only between back quotes")

// errAddedCode is the answer to a request for a change that goty-lsp cannot
// make.
var errAddedCode = errors.New("goty-lsp cannot make this change: it is in code that goty adds to the translation of the file")

// mapRequest returns body, a request of the editor with the names that gopls
// knows, with the positions that it knows, and remembers it for the response.
// It reports false if it does not have to go to gopls, which does not have what
// it is about. Then it returns the answer.
func (p *proxy) mapRequest(m message, body []byte) (_ []byte, answer any, ok bool) {
	q := &pending{method: m.Method, exact: true}
	switch m.Method {
	case "textDocument/hover":
		if answer := p.coalesceHover(m); answer != nil {
			return nil, answer, false
		}
		if answer := p.attributeHover(m); answer != nil {
			return nil, answer, false
		}
		q.hover = p.enumHover(m)
	case "textDocument/completion":
		q.completions = slices.Concat(p.patternCompletions(m), p.messageCompletions(m), p.attributeCompletions(m), p.keywordCompletions(m))
		q.interfaces = p.wantsInterface(m)
	case "textDocument/signatureHelp":
		if answer := p.variantSignature(m); answer != nil {
			return nil, answer, false
		}
	}
	p.mu.Lock()
	q.all = p.translations
	enc := p.enc
	p.mu.Unlock()
	q.optionalsIn = p.optionalsIn(q.all, p.enums.enums)
	if m.Method == "textDocument/hover" || m.Method == "textDocument/signatureHelp" {
		q.function = p.functionAt(m, q.all)
	}
	if m.Method == "textDocument/hover" && q.hover == nil {
		q.field = p.fieldAt(m, q.all)
	}
	if m.Method == "textDocument/typeDefinition" {
		q.optional = p.optionalAt(m, q.all)
	}
	if m.Method == "textDocument/completion" {
		q.completion = p.completionPlace(m, q.all)
		if q.place = p.argPlace(m, q.all); q.place != nil && q.place.data != nil {
			q.completions, q.place = append(q.completions, q.place.dataNames()...), nil
		}
	}
	// A .gty file without syntax of goty has no translation, but it cannot have a keyword
	// of goty as a name: see inGoty and keywordRename.
	keywords := (m.Method == "textDocument/completion" || m.Method == "textDocument/rename") && p.hasDocs.Load()
	if len(q.all) == 0 && q.place == nil && len(q.completions) == 0 && !keywords {
		return body, nil, true
	}
	v, ok := decode(body)
	msg, _ := v.(map[string]any)
	params, _ := msg["params"].(map[string]any)
	if !ok || params == nil {
		return body, nil, true
	}
	q.newName, _ = params["newName"].(string)
	for _, key := range []string{"textDocument", "item"} {
		if doc, ok := params[key].(map[string]any); ok {
			uri, _ := doc["uri"].(string)
			q.tr = q.find(uri)
			q.inGoty = q.tr != nil || p.isGotyFile(pathFromURI(uri))
			if q.inGoty {
				q.optionals = p.optionals(m, pathFromURI(uri), q.all)
				q.inPresent = q.optionals != nil && m.Method == "textDocument/codeAction" && p.inPresent(m)
			}
			if m.Method == "textDocument/completion" {
				for path, tr := range q.all {
					if filepath.Dir(path) == filepath.Dir(pathFromURI(uri)) {
						q.added = append(q.added, tr.added...)
					}
				}
			}
		}
	}
	if q.tr != nil {
		w := &mapper{enc: enc, find: q.find, completion: m.Method == "textDocument/completion"}
		if m.Method == "textDocument/signatureHelp" {
			if n := p.argNameAt(m, q.all); n != nil { // its argument is in gopls's text
				params["position"] = map[string]any{"line": n.value.Line, "character": n.value.Character}
			}
		}
		if pos, ok := positionIn(object(params["position"])); ok {
			if _, exact := w.textRange(textRange{pos, pos}, q.tr); !exact {
				return nil, addCompletions(nil, q.completions), false
			}
			inText, inValue := q.tr.inString(pos, enc)
			if inText || inValue && m.Method == "textDocument/signatureHelp" {
				return nil, nil, false
			}
		}
		region, hasRegion := rangeIn(object(params["range"]))
		if hasRegion {
			_, q.exact = w.textRange(region, q.tr)
			q.region = &region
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
		w.object(params, q.tr)
		if hasRegion && (m.Method == "textDocument/inlayHint" || m.Method == "textDocument/semanticTokens/range") {
			params["range"] = q.tr.cover(region, enc)
		}
		body = encode(msg, body)
	}
	if (m.Method == "textDocument/references" || m.Method == "textDocument/rename") && hasArgNames(q.all) {
		uri, _ := object(params["textDocument"])["uri"].(string)
		if at, ok := positionIn(object(params["position"])); ok {
			q.symbol, q.request = &functionName{uri: uri, at: at}, m
		}
	}
	p.mu.Lock()
	p.pending[string(m.ID)] = q
	p.mu.Unlock()
	return body, nil, true
}

// variants returns mapper.variants for the translations that gopls had.
func (q *pending) variants() func(tr *translation) goNames {
	known := make(map[*translation]goNames)
	return func(tr *translation) goNames {
		names, ok := known[tr]
		if !ok {
			names = goNamesIn(q.all, tr.path)
			known[tr] = names
		}
		return names
	}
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

// mapResponse returns body, a response of gopls, with the editor's positions. If
// it takes more requests to gopls, it returns a function that makes them and
// returns the response.
func (p *proxy) mapResponse(m message, body []byte) (_ []byte, later func() []byte) {
	p.mu.Lock()
	q := p.pending[string(m.ID)]
	delete(p.pending, string(m.ID))
	enc := p.enc
	p.mu.Unlock()
	if q == nil || len(m.Error) > 0 {
		return body, nil
	}
	if isNull(m.Result) {
		result := addCompletions(nil, q.completions)
		respond := func() []byte { return encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}, body) }
		if q.place != nil {
			return nil, func() []byte {
				result = addCompletions(result, p.argNames(q.place, q.all, enc))
				return respond()
			}
		}
		if result == nil {
			return body, nil
		}
		return respond(), nil
	}
	if q.tr == nil && !q.inGoty && q.added == nil && q.function == nil && q.field == nil && q.optional == nil && q.place == nil && q.symbol == nil && len(q.completions) == 0 && !bytes.Contains(m.Result, []byte(`.go"`)) && !bytes.Contains(m.Result, []byte(transpile.EditorPrefix)) {
		return body, nil // nothing about a file of goty
	}
	data := []byte(m.Result)
	if q.method != "textDocument/completion" && bytes.Contains(data, []byte(transpile.EditorMethod)) {
		data = withoutInterfaces(data)
	}
	result, ok := decode(data)
	if !ok {
		return body, nil
	}
	respond := func(result any, err error) []byte {
		response := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		if err == nil && q.method == "textDocument/rename" {
			err = p.keywordRename(q.newName, result)
		}
		if q.optionals != nil && bytes.Contains(m.Result, []byte(types.OptionalName+"[")) {
			result = q.optionals.source(result)
		}
		if err != nil {
			response["error"] = map[string]any{"code": 0, "message": err.Error()}
		} else {
			response["result"] = result
		}
		return encode(response, body)
	}
	result, err := q.mapResult(result, enc)
	if err == nil && q.enum != nil {
		return nil, func() []byte { return respond(p.renameVariants(result, q.enum, q.all, enc)) }
	}
	if err == nil && q.place != nil {
		return nil, func() []byte { return respond(addCompletions(result, p.argNames(q.place, q.all, enc)), nil) }
	}
	if err == nil && q.symbol != nil {
		return nil, func() []byte {
			uri, at, ok := p.place(p.ask("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": q.symbol.uri}, "position": q.symbol.at}))
			if !ok {
				return respond(result, nil)
			}
			if decl, param := p.declAt(uri, at, q.all, enc); param != "" {
				return respond(p.withArgNames(q.request, result, decl, param, q.all, enc))
			}
			return respond(result, nil)
		}
	}
	if err == nil && q.optional != nil {
		return nil, func() []byte {
			if places := p.valueTypeOf(q, enc); places != nil {
				result = places
			}
			return respond(result, nil)
		}
	}
	if err == nil && (q.function != nil || q.field != nil) {
		return nil, func() []byte {
			if q.function != nil {
				p.addDefaults(result, q, enc)
			}
			if q.field != nil {
				p.addFields(result, q, enc)
			}
			return respond(result, nil)
		}
	}
	return respond(result, err), nil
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
	w := &mapper{enc: enc, find: q.find, toText: true, variants: q.variants(), optionals: q.optionalsIn}
	obj := object(result)
	list, _ := result.([]any)
	switch q.method {
	case "textDocument/semanticTokens/full", "textDocument/semanticTokens/range":
		if data, ok := obj["data"].([]any); ok && q.tr != nil {
			obj["data"] = w.semanticTokens(data, q.tr)
		}
		return result, nil

	case "textDocument/documentHighlight":
		// In a call with a format, gopls shows the whole argument of a verb.
		list = slices.DeleteFunc(list, func(h any) bool {
			r, ok := rangeIn(object(object(h)["range"]))
			return ok && q.tr != nil && q.tr.isStringValue(r, enc)
		})
		return w.list(list, q.tr), nil

	case "textDocument/inlayHint":
		list = slices.DeleteFunc(list, func(h any) bool {
			pos, ok := positionIn(object(object(h)["position"]))
			return ok && q.tr != nil && (q.tr.isFormatArgument(pos, enc) || q.tr.isDefault(pos, enc) || q.tr.hasArgName(pos, enc))
		})
		return w.list(list, q.tr), nil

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
		labels := make(map[string]bool)
		for _, item := range items {
			label, _ := object(item)["label"].(string)
			labels[label] = true
		}
		for _, item := range items {
			w.inexact = false
			old, _ := object(item)["label"].(string)
			item := w.completionItem(item, q.tr)
			label, _ := object(item)["label"].(string)
			if label != old && labels[label] {
				continue // what it names has that name in the translation too
			}
			if q.completion != nil && q.completion.hides(old, fmt.Sprint(object(item)["kind"])) ||
				q.interfaces && !canBeInterface(object(item)) {
				continue
			}
			if q.optionals != nil && !q.optionals.keeps(object(item)) {
				continue
			}
			if addsPackage(object(item)) || q.tr.inAddedPackage(old) {
				continue
			}
			name, _, _ := strings.Cut(label, "(")
			name = name[strings.LastIndexByte(name, '.')+1:] // s.isShape, to call a method of s
			if q.inGoty && scanner.IsKeyword(name) {
				continue // a .gty file cannot have it
			}
			if !w.inexact && !strings.HasPrefix(label, transpile.EditorPrefix) && !slices.Contains(q.added, name) {
				kept = append(kept, item)
			}
		}
		if obj == nil {
			return addCompletions(kept, q.completions), nil
		}
		obj["items"] = kept
		return addCompletions(obj, q.completions), nil

	case "textDocument/definition":
		for _, loc := range list {
			uri, _ := object(loc)["uri"].(string)
			if tr := q.find(uri); tr != nil {
				if r, ok := rangeIn(object(object(loc)["range"])); ok {
					object(loc)["range"] = tr.declared(r, enc).object()
				}
			}
		}

	case "textDocument/documentSymbol":
		list := w.list(list, q.tr)
		if q.tr != nil {
			list = q.tr.enumSymbols(list, enc)
		}
		return list, nil

	case "workspace/symbol":
		for _, s := range list {
			nameInGoty(object(s), q.find, enc)
		}

	case "textDocument/codeAction":
		kept := make([]any, 0, len(list))
		for _, action := range list {
			kind, _ := object(action)["kind"].(string)
			if !q.exact && !strings.HasPrefix(kind, "source") {
				continue // it is about the code that goty adds
			}
			title, _ := object(action)["title"].(string)
			if q.inPresent && isAboutElements(title) {
				continue
			}
			if q.tr != nil && q.region != nil && q.tr.isSprintfAction(title, kind, q.region.Start, enc) {
				continue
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
	if w.given != "" {
		return nil, errors.New("goty-lsp cannot rename " + w.given)
	}
	if err := w.refusal(); err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	q.enum = w.enum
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
	enc, declared := p.enc, p.declared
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
	w := &mapper{enc: enc, find: q.find, toText: true, variants: q.variants(), optionals: p.optionalsIn(q.all, declared)}
	w.object(params, nil)
	if refusal := w.refusal(); refusal != nil {
		if err := p.client.writeJSON(notification("window/showMessage", map[string]any{"type": 1, "message": refusal.Error()})); err != nil {
			return nil, err
		}
		return nil, p.server.writeJSON(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{
			"applied": false, "failureReason": refusal.Error(),
		}})
	}
	return encode(msg, body), nil
}

func before(a, b position) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Character < b.Character
}

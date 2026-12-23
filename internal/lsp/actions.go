package lsp

import (
	"bytes"
	"encoding/json"
	"go/token"
	"slices"
	"strings"
	"time"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// The code actions of goty-lsp, which it adds to those that gopls answers.

// convertKind is the kind of the action that converts an error check to a "?":
// see convert.go.
const convertKind = "refactor.rewrite.convertToTry"

// coalesceKind is the kind of the action that converts an if statement to a "??=": see
// convertcoalesce.go.
const coalesceKind = "refactor.rewrite.convertToCoalesce"

// stringKind is the kind of the action that converts a call of fmt.Sprintf to a
// string with values inside, or the format of another function: see
// convertstring.go.
const stringKind = "refactor.rewrite.convertToString"

// allStringsKind is the kind of the action that does that with all the calls of a
// file. VS Code asks for it when it saves one.
const allStringsKind = "source.convertToString"

// blockKind is the kind of the action that puts a string of several lines between """: see
// convertblock.go.
const blockKind = "refactor.rewrite.convertToBlock"

// casesKind is the kind of the action that adds the missing arms to a match
// expression, and that of the one that adds the required fields to a composite literal:
// see cases.go and addfields.go.
const casesKind = "quickfix"

// An actionContext is the context of a codeAction request.
type actionContext struct {
	Only        []string          `json:"only"`
	TriggerKind int               `json:"triggerKind"`
	Diagnostics []json.RawMessage `json:"diagnostics"`
}

// wants reports whether the editor asks for actions of a kind, as gopls decides
// it: in particular, it does not when it asks by itself, because the cursor
// moves, unless the action fixes an error.
func (c actionContext) wants(kind string) bool {
	const automatic = 2
	only := c.Only
	if len(only) == 0 {
		only = []string{""}
		if c.TriggerKind == automatic {
			only = []string{"quickfix"}
		}
	}
	for _, o := range only {
		if o == "" || kind == o || strings.HasPrefix(kind, o+".") {
			return true
		}
	}
	return false
}

// asks reports whether the editor names a kind, or one that has it: the actions for
// all the file are not among the ones for the code at the cursor.
func (c actionContext) asks(kind string) bool {
	return !slices.Contains(c.Only, "") && len(c.Only) > 0 && c.wants(kind)
}

// saveTimeout is how long an action that runs when a file is saved waits for the
// types. Without them it does nothing until the next time.
const saveTimeout = 3 * time.Second

// ownActions looks for the actions that goty-lsp has for a codeAction request.
// It can take a while, if it has to load the types.
func (p *proxy) ownActions(m message) {
	var params struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		Range   textRange     `json:"range"`
		Context actionContext `json:"context"`
	}
	if json.Unmarshal(m.Params, &params) != nil ||
		!params.Context.wants(convertKind) && !params.Context.wants(coalesceKind) && !params.Context.wants(stringKind) && !params.Context.wants(blockKind) && !params.Context.wants(casesKind) && !params.Context.asks(allStringsKind) {
		return
	}
	p.mu.Lock()
	d := p.docs[pathFromURI(params.TextDocument.URI)]
	p.mu.Unlock()
	if d == nil || !d.open || !p.isVirtual(d) {
		return
	}
	src := p.parse(d)
	enc := p.encoding()
	pos := func(pos position) token.Pos { return src.File.Pos(offset(src.Src, pos, enc)) }
	start, end := pos(params.Range.Start), pos(params.Range.End)

	// An ownAction is an action whose edits depend on types.
	type ownAction struct {
		action map[string]any
		edits  func(*transpile.Types) []offsetEdit
	}
	var possible []ownAction
	if params.Context.wants(casesKind) {
		add := func(title, code string, at token.Pos, edits func(*transpile.Types) []offsetEdit) {
			fixes := []json.RawMessage{}
			for _, raw := range params.Context.Diagnostics {
				var diag diagnostic
				if json.Unmarshal(raw, &diag) == nil && diag.Code == code && pos(diag.Range.Start) == at {
					fixes = append(fixes, raw)
				}
			}
			if len(fixes) == 0 && code == "InvalidStructLit" {
				return // literals are everywhere
			}
			possible = append(possible, ownAction{map[string]any{"title": title, "kind": casesKind, "diagnostics": fixes, "isPreferred": true}, edits})
		}
		if e, stmt := matchHeader(src.AST, start); e != nil {
			add("Add the missing cases", "NonExhaustiveMatch", e.Match, func(t *transpile.Types) []offsetEdit { return missingCases(e, stmt, src, t) })
		}
		fixes := []json.RawMessage{}
		for _, raw := range params.Context.Diagnostics {
			var diag diagnostic
			if json.Unmarshal(raw, &diag) == nil && needsEnum(diag) {
				fixes = append(fixes, raw)
			}
		}
		if len(fixes) > 0 {
			possible = append(possible, ownAction{
				map[string]any{"title": "Write the enum before its variants", "kind": casesKind, "diagnostics": fixes, "isPreferred": true},
				func(t *transpile.Types) []offsetEdit { return writeEnums(src, t) },
			})
		}
		for _, raw := range params.Context.Diagnostics {
			var diag diagnostic
			if json.Unmarshal(raw, &diag) != nil || !needsArg(diag) {
				continue
			}
			s, v := valueAt(src.AST, pos(diag.Range.Start))
			if v == nil || v.Colon.IsValid() {
				continue
			}
			at := src.File.Offset(v.Rbrace)
			for i, format := range argFormats(src.AST, s) {
				possible = append(possible, ownAction{
					map[string]any{"title": "Send the value as an argument: {" + p.sourceOf(v.X) + ":" + format + "}", "kind": casesKind, "diagnostics": []json.RawMessage{raw}, "isPreferred": i == 0},
					func(*transpile.Types) []offsetEdit { return []offsetEdit{{at, at, ":" + format}} },
				})
			}
		}
		for _, raw := range params.Context.Diagnostics {
			var diag diagnostic
			if json.Unmarshal(raw, &diag) != nil {
				continue
			}
			if advice := typePattern(diag); advice != "" {
				edits := nameType(src.Src, src.File.Offset(pos(diag.Range.Start)), src.File.Offset(pos(diag.Range.End)), advice)
				possible = append(possible, ownAction{
					map[string]any{"title": "Write " + advice, "kind": casesKind, "diagnostics": []json.RawMessage{raw}, "isPreferred": true},
					func(*transpile.Types) []offsetEdit { return edits },
				})
			}
		}
		if lit := literalAt(src.AST, start); lit != nil {
			add("Add the required fields", "InvalidStructLit", lit.Pos(), func(t *transpile.Types) []offsetEdit { return missingFields(lit, src, t) })
		}
	}
	if params.Context.wants(convertKind) && src.Err == nil {
		if c := findErrorCheck(src.AST, start, end); c != nil {
			possible = append(possible, ownAction{
				map[string]any{"title": "Convert error check to ?", "kind": convertKind},
				func(t *transpile.Types) []offsetEdit { return c.convert(src.File, src.Src, t) },
			})
		}
	}
	if params.Context.wants(coalesceKind) && src.Err == nil {
		if s := findMissingCheck(src.AST, src.File, src.Src, start, end); s != nil {
			possible = append(possible, ownAction{
				map[string]any{"title": "Convert to ??=", "kind": coalesceKind},
				func(t *transpile.Types) []offsetEdit { return convertMissingCheck(s, src, t) },
			})
		}
	}
	if params.Context.wants(stringKind) && src.Err == nil {
		if c := findFormatCall(src.AST, start, end); c != nil {
			possible = append(possible, ownAction{
				map[string]any{"title": c.title(), "kind": stringKind},
				func(t *transpile.Types) []offsetEdit { return c.convert(src.File, src.Src, t) },
			})
		}
	}
	if params.Context.wants(blockKind) && src.Err == nil {
		if e := findRawText(src.AST, start, end); e != nil {
			possible = append(possible, ownAction{
				map[string]any{"title": `Convert to """`, "kind": blockKind},
				func(*transpile.Types) []offsetEdit { return convertRawText(e, src) },
			})
		}
	}
	timeout := loadTimeout
	if params.Context.asks(allStringsKind) && src.Err == nil {
		if list := formatCalls(src.AST); list != nil {
			timeout = saveTimeout
			possible = append(possible, ownAction{
				map[string]any{"title": `Convert all the calls with a format to $"..."`, "kind": allStringsKind},
				func(t *transpile.Types) []offsetEdit { return convertFormats(list, src.File, src.Src, t) },
			})
		}
	}
	if possible == nil {
		return
	}

	actions := make(chan []any, 1)
	p.mu.Lock()
	p.actions[string(m.ID)] = actions
	p.mu.Unlock()
	go func() {
		var list []any
		p.withTypes(d, src, timeout, func(t *transpile.Types) {
			for _, a := range possible {
				var edits []textEdit
				for _, e := range a.edits(t) {
					r := textRange{positionOf(src.Src, e.start, enc), positionOf(src.Src, e.end, enc)}
					edits = append(edits, textEdit{Range: r, NewText: e.text})
				}
				if edits == nil {
					continue
				}
				a.action["edit"] = map[string]any{"documentChanges": []any{map[string]any{
					"textDocument": map[string]any{"uri": params.TextDocument.URI, "version": d.version},
					"edits":        edits,
				}}}
				list = append(list, a.action)
			}
		})
		actions <- list
	}()
}

// typePattern returns the pattern that the message of diag says to write, if it is about a type
// in one, or "".
func typePattern(diag diagnostic) string {
	var texts []string
	switch diag.Code {
	case "InvalidPattern":
		texts = []string{"is a type, and a pattern for its values needs a variable or _ before it: ", "a type in a pattern has no parentheses: "}
	case "UnusedVar":
		texts = []string{", write "}
	}
	for _, text := range texts {
		if _, advice, ok := strings.Cut(diag.Message, text); ok {
			return advice
		}
	}
	return ""
}

// nameType returns the edits that make advice, (_ T), _ T or T, of the type T, which is in src
// from start to end and can be in parentheses, which go away.
func nameType(src []byte, start, end int, advice string) []offsetEdit {
	if start >= end || end > len(src) {
		return nil
	}
	from, to := start, end
	for src[from] == '(' && src[to-1] == ')' && to-from > 2 {
		inner := bytes.TrimSpace(src[from+1 : to-1])
		from += 1 + bytes.Index(src[from+1:to-1], inner)
		to = from + len(inner)
		if from == to {
			return nil
		}
	}
	before, after := "", ""
	switch {
	case strings.HasPrefix(advice, "(_ "):
		before, after = "(_ ", ")"
	case strings.HasPrefix(advice, "_ "):
		before = "_ "
	}
	edits := []offsetEdit{{start, from, before}}
	if to < end || after != "" {
		edits = append(edits, offsetEdit{to, end, after})
	}
	return edits
}

// withTypes calls f with the types of src, the source of d, when they are known,
// and with proxy.editing held. It does not if they cannot be known, or not in that
// time, or if the document changes.
func (p *proxy) withTypes(d *document, src *transpile.Source, wait time.Duration, f func(*transpile.Types)) {
	timeout := time.After(wait)
	p.editing.Lock()
	defer p.editing.Unlock()
	for p.parse(d) == src && p.isVirtual(d) {
		if info, _ := p.types.ask(d); info != nil {
			if info.Info.Scopes[src.AST] != nil {
				f(&info.Types)
			}
			return
		}
		m := p.types.module(d)
		if m.loading == nil && !m.reload {
			return // there is nothing to wait for
		}
		loading := m.loading
		p.editing.Unlock()
		expired := false
		select {
		case <-loading:
		case <-time.After(editDelay): // it starts to load
		case <-timeout:
			expired = true
		}
		p.editing.Lock()
		if expired {
			return
		}
	}
}

// takeActions returns the actions that goty-lsp has for the request that gopls
// answers with m, if it can have some.
func (p *proxy) takeActions(m message) <-chan []any {
	p.mu.Lock()
	defer p.mu.Unlock()
	actions := p.actions[string(m.ID)]
	delete(p.actions, string(m.ID))
	if len(m.Error) > 0 {
		return nil
	}
	return actions
}

// addActions returns body, the response to a codeAction request, with more
// actions.
func addActions(body []byte, actions []any) []byte {
	if len(actions) == 0 {
		return body
	}
	var m struct {
		ID     json.RawMessage `json:"id"`
		Result []any           `json:"result"`
		Error  json.RawMessage `json:"error"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if dec.Decode(&m) != nil || m.Error != nil {
		return body
	}
	return encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": append(m.Result, actions...)}, body)
}

// addKinds returns body, gopls's answer to the initialize request, with the kinds of
// the actions of goty-lsp that gopls does not have, if it says which ones there are.
// An editor does not ask for others.
func addKinds(body []byte) []byte {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if dec.Decode(&m) != nil {
		return body
	}
	result, _ := m["result"].(map[string]any)
	caps, _ := result["capabilities"].(map[string]any)
	provider, _ := caps["codeActionProvider"].(map[string]any)
	kinds, ok := provider["codeActionKinds"].([]any)
	if !ok {
		return body
	}
	provider["codeActionKinds"] = append(kinds, allStringsKind)
	return encode(m, body)
}

package lsp

import (
	"bytes"
	"encoding/json"
	"go/token"
	"strings"
	"time"

	"goty/internal/transpile"
)

// The code actions of goty-lsp, which it adds to those that gopls answers.

// convertKind is the kind of the action that converts an error check to a "?":
// see convert.go.
const convertKind = "refactor.rewrite.convertToTry"

// An actionContext is the context of a codeAction request.
type actionContext struct {
	Only        []string `json:"only"`
	TriggerKind int      `json:"triggerKind"`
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
	if json.Unmarshal(m.Params, &params) != nil || !params.Context.wants(convertKind) {
		return
	}
	p.mu.Lock()
	d := p.docs[pathFromURI(params.TextDocument.URI)]
	p.mu.Unlock()
	if d == nil || !d.open || !p.isVirtual(d) {
		return
	}
	src := p.parse(d)
	if src.Err != nil {
		return
	}
	enc := p.encoding()
	pos := func(pos position) token.Pos { return src.File.Pos(offset(src.Src, pos, enc)) }
	c := findErrorCheck(src.AST, pos(params.Range.Start), pos(params.Range.End))
	if c == nil {
		return
	}

	actions := make(chan any, 1)
	p.mu.Lock()
	p.actions[string(m.ID)] = actions
	p.mu.Unlock()
	go func() {
		var edits []offsetEdit
		version := int32(0)
		p.withTypes(d, src, func(t *transpile.Types) {
			edits = c.convert(src.File, src.Src, t)
			version = d.version
		})
		if edits == nil {
			actions <- nil
			return
		}
		var list []textEdit
		for _, e := range edits {
			r := textRange{positionOf(src.Src, e.start, enc), positionOf(src.Src, e.end, enc)}
			list = append(list, textEdit{Range: r, NewText: e.text})
		}
		actions <- map[string]any{
			"title": "Convert error check to ?",
			"kind":  convertKind,
			"edit": map[string]any{"documentChanges": []any{map[string]any{
				"textDocument": map[string]any{"uri": params.TextDocument.URI, "version": version},
				"edits":        list,
			}}},
		}
	}()
}

// withTypes calls f with the types of src, the source of d, when they are known,
// and with proxy.editing held. It does not if they cannot be known, or if the
// document changes.
func (p *proxy) withTypes(d *document, src *transpile.Source, f func(*transpile.Types)) {
	timeout := time.After(loadTimeout)
	p.editing.Lock()
	defer p.editing.Unlock()
	for p.parse(d) == src && p.isVirtual(d) {
		if info, _ := p.types.info(d); info != nil {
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
func (p *proxy) takeActions(m message) <-chan any {
	p.mu.Lock()
	defer p.mu.Unlock()
	actions := p.actions[string(m.ID)]
	delete(p.actions, string(m.ID))
	if len(m.Error) > 0 {
		return nil
	}
	return actions
}

// addAction returns body, the response to a codeAction request, with one more
// action, unless it is nil.
func addAction(body []byte, action any) []byte {
	if action == nil {
		return body
	}
	var m struct {
		ID     json.RawMessage   `json:"id"`
		Result []json.RawMessage `json:"result"`
		Error  json.RawMessage   `json:"error"`
	}
	if json.Unmarshal(body, &m) != nil || m.Error != nil {
		return body
	}
	raw, err := json.Marshal(action)
	if err != nil {
		return body
	}
	m.Result = append(m.Result, bytes.TrimSpace(raw))
	return encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": m.Result}, body)
}

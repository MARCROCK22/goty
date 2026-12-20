package lsp

import (
	"bytes"
	"fmt"
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Attributes, such as @[required], which gopls does not know: what they are, and their
// names as completions.

// An attribute is one that goty has.
type attribute struct{ name, doc string }

var attributes = []attribute{
	{"required", "The composite literals of the struct must have a value for this field. It is an error in the files of goty; nothing else looks at it, such as `new`, `json.Unmarshal` or the code in .go files."},
}

// attributeHover returns the answer to a hover request about the name of an attribute,
// or nil if it is about something else.
func (p *proxy) attributeHover(m message) any {
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	var found *ast.Ident
	ast.Inspect(src.AST, func(n ast.Node) bool {
		if list, ok := n.(*ast.Attributes); ok {
			for _, a := range list.List {
				if a.Name.Pos() <= at && at <= a.Name.End() {
					found = a.Name
				}
			}
		}
		return found == nil
	})
	if found == nil {
		return nil
	}
	text := newIndexedText(src.Src)
	place := func(pos token.Pos) position { return text.position(src.File.Offset(pos), p.encoding()) }
	for _, a := range attributes {
		if a.name == found.Name {
			return map[string]any{
				"contents": map[string]any{"kind": "markdown", "value": "```goty\n@[" + a.name + "]\n```\n\n" + a.doc},
				"range":    textRange{place(found.Pos()), place(found.End())},
			}
		}
	}
	return nil
}

// attributeCompletions returns the names of the attributes that can be at the position
// of a completion request.
func (p *proxy) attributeCompletions(m message) []any {
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	end := src.File.Offset(at)
	start := end
	for start > 0 && isNameByte(src.Src[start-1]) {
		start--
	}
	given, ok := attributesBefore(src.Src[:start])
	if !ok || inComment(src, at) || inString(src, at) {
		return nil
	}
	if rest, _, ok := bytes.Cut(src.Src[end:], []byte("]")); ok && !bytes.ContainsAny(rest, "\n@") {
		given = append(given, strings.FieldsFunc(string(rest), func(r rune) bool { return r < 0x80 && !isNameByte(byte(r)) })...)
	}
	enc := p.encoding()
	cursor := textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	var items []any
	for i, a := range attributes {
		has := false
		for _, name := range given {
			has = has || name == a.name
		}
		if has {
			continue
		}
		items = append(items, map[string]any{
			"label":            a.name,
			"kind":             14, // a keyword
			"detail":           "attribute",
			"documentation":    map[string]any{"kind": "markdown", "value": a.doc},
			"sortText":         fmt.Sprintf(firstItems+"%05d", i),
			"insertTextFormat": 1,
			"textEdit":         textEdit{Range: cursor, NewText: a.name},
		})
	}
	return items
}

// attributesBefore returns the words in the list of attributes that text ends in, where
// another one can begin. It reports whether there is such a list.
func attributesBefore(text []byte) ([]string, bool) {
	i := bytes.LastIndex(text, []byte("@["))
	if i < 0 {
		return nil, false
	}
	list := text[i+len("@["):]
	if trimmed := bytes.TrimSpace(list); bytes.ContainsAny(trimmed, "]{};") || len(trimmed) > 0 && trimmed[len(trimmed)-1] != ',' {
		return nil, false
	}
	return strings.FieldsFunc(string(list), func(r rune) bool { return r < 0x80 && !isNameByte(byte(r)) }), true
}

// inComment reports whether at is in a comment of src, whose tree does not have them.
func inComment(src *transpile.Source, at token.Pos) bool {
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", src.File.Base(), len(src.Src)), src.Src, nil, scanner.ScanComments)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF || pos >= at {
			return false
		}
		if end := pos + token.Pos(len(lit)); tok == token.COMMENT && (at < end || at == end && strings.HasPrefix(lit, "//")) {
			return true
		}
	}
}

// inString reports whether at is in a string of src.
func inString(src *transpile.Source, at token.Pos) bool {
	in := false
	ast.Inspect(src.AST, func(n ast.Node) bool {
		if n != nil && n.Pos() < at && at < n.End() {
			switch n.(type) {
			case *ast.BasicLit, *ast.StringExpr:
				in = true
			}
		}
		return !in
	})
	return in
}

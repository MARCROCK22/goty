package lsp

import (
	"fmt"
	"go/token"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Attributes, such as @[required], which gopls does not know: what they are, and their
// names as completions.

// An attributePlace is what an attribute is for.
type attributePlace int

const (
	onNothing attributePlace = iota // where no attribute can be
	onEnum
	onVariant
	onField
)

// An attribute is one that goty has, for one thing.
type attribute struct {
	name  string
	place attributePlace
	doc   string
}

var attributes = []attribute{
	{"required", onField, "The composite literals of the struct must have a value for this field. It is an error in the files of goty; nothing else looks at it, such as `new`, `json.Unmarshal` or the code in .go files."},
	{"flag", onEnum, "Each variant without a value is a bit, so a value can have several: `Read | Write`. The method `Has` tells if a value has some, and `String` gives the names of all: `Read|Write`."},
	{"json", onEnum, "In JSON, the values are the names of the variants, and not numbers: the enum has the methods `MarshalText` and `UnmarshalText`. Another name for a variant is an attribute after it: `Admin @[json: \"admin\"]`."},
	{"json", onVariant, "The name of the variant in JSON, if the enum has the attribute `json`: `Admin @[json: \"admin\"]`."},
}

// attributeHover returns the answer to a hover request about the name of an attribute,
// or nil if it is about something else.
func (p *proxy) attributeHover(m message) any {
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	var found *ast.Ident
	place := onNothing
	ast.Inspect(src.AST, func(n ast.Node) bool {
		list, of := attributesOf(n)
		if list == nil {
			return found == nil
		}
		for _, a := range list.List {
			if a.Name.Pos() <= at && at <= a.Name.End() {
				found, place = a.Name, of
			}
		}
		return found == nil
	})
	if found == nil {
		return nil
	}
	text := newIndexedText(src.Src)
	position := func(pos token.Pos) position { return text.position(src.File.Offset(pos), p.encoding()) }
	for _, a := range attributes {
		if a.name == found.Name && a.place == place {
			return map[string]any{
				"contents": map[string]any{"kind": "markdown", "value": "```goty\n@[" + a.name + "]\n```\n\n" + a.doc},
				"range":    textRange{position(found.Pos()), position(found.End())},
			}
		}
	}
	return nil
}

// attributesOf returns the attributes of n, if it can have some, and what n is.
func attributesOf(n ast.Node) (*ast.Attributes, attributePlace) {
	switch n := n.(type) {
	case *ast.EnumDecl:
		return n.Attrs, onEnum
	case *ast.Variant:
		return n.Attrs, onVariant
	case *ast.Field:
		return n.Attrs, onField
	}
	return nil, onNothing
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
	list := attributesAt(src.Src, start, end)
	if list.place == onNothing {
		return nil
	}
	name := "name" // for the one in JSON
	for _, decl := range src.AST.Decls {
		enum, ok := decl.(*ast.EnumDecl)
		if !ok {
			continue
		}
		hasData, here := false, enum.Attrs != nil && src.File.Offset(enum.Attrs.At) == list.at
		for _, v := range enum.Variants {
			hasData = hasData || v.Params != nil
			if v.Attrs != nil && src.File.Offset(v.Attrs.At) == list.at {
				here = true
				r, n := utf8.DecodeRuneInString(v.Name.Name)
				name = string(unicode.ToLower(r)) + v.Name.Name[n:]
			}
		}
		if here && hasData { // which cannot have any of those that there are
			return nil
		}
	}
	enc := p.encoding()
	cursor := textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	var items []any
	for i, a := range attributes {
		if a.place != list.place || slices.Contains(list.names, a.name) {
			continue
		}
		item := map[string]any{
			"label":            a.name,
			"kind":             14, // a keyword
			"detail":           "attribute",
			"documentation":    map[string]any{"kind": "markdown", "value": a.doc},
			"sortText":         fmt.Sprintf(firstItems+"%05d", i),
			"insertTextFormat": 1,
			"textEdit":         textEdit{Range: cursor, NewText: a.name},
		}
		if a.place == onVariant && !list.hasValue && p.features.snippets {
			item["insertTextFormat"] = 2
			item["textEdit"] = textEdit{Range: cursor, NewText: a.name + `: "${1:` + name + `}"`}
		}
		items = append(items, item)
	}
	return items
}

// An attributeList is a list of attributes where somebody writes the name of one.
type attributeList struct {
	place    attributePlace
	at       int      // offset of the list
	names    []string // of the other attributes
	hasValue bool     // whether the attribute has one already
}

// attributesAt returns the list of attributes of src that can have the name of one at
// start, where the name that there is now, if any, ends at end. Its place is onNothing
// if there is no such list. It only needs the tokens, because the tree of a list that
// somebody is writing is not reliable.
func attributesAt(src []byte, start, end int) attributeList {
	const begin = token.Token(-1) // what prev is after @[
	// What the brackets that are open are for.
	const (
		other = iota
		ofStruct
		ofEnum
		ofAttributes
	)
	type bracket struct {
		kind int
		list attributeList
	}
	var open []bracket
	top := func() int {
		if len(open) == 0 {
			return other
		}
		return open[len(open)-1].kind
	}
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(src))
	s.Init(file, src, nil, scanner.ScanComments)
	prev, inEnum := token.SEMICOLON, false // inEnum: before the variants of an enum
	for {
		pos, tok, lit := s.Scan()
		offset := file.Offset(pos)
		if tok == token.EOF || offset >= start {
			if top() != ofAttributes || prev != token.COMMA && prev != begin {
				return attributeList{}
			}
			list := open[len(open)-1].list
			if tok == token.IDENT && offset == start {
				prev = tok
				_, tok, lit = s.Scan()
			}
			list.hasValue = tok == token.COLON
			for depth := 0; ; _, tok, lit = s.Scan() {
				switch tok {
				case token.COMMENT:
					continue
				case token.LPAREN, token.LBRACK:
					depth++
				case token.RPAREN, token.RBRACK:
					depth--
				case token.IDENT:
					if depth == 0 && (prev == token.COMMA || prev == begin) {
						list.names = append(list.names, lit)
					}
				}
				if depth < 0 || tok == token.SEMICOLON || tok == token.LBRACE || tok == token.RBRACE || tok == token.EOF {
					return list
				}
				prev = tok
			}
		}
		if end < offset+len(lit) || end == offset+len(lit) && strings.HasPrefix(lit, "//") {
			return attributeList{} // in a comment or in a string
		}
		if (lit == "@[" || lit == "enum" && prev != token.RBRACK) && (offset == 0 || src[offset-1] == '\n') {
			open, prev = nil, token.SEMICOLON // a declaration, also if what is before does not end
		}
		switch tok {
		case token.COMMENT:
			continue
		case token.ILLEGAL: // also goty's keywords
			if lit == "enum" && (prev == token.SEMICOLON || prev == token.RBRACK) {
				inEnum = len(open) == 0
			}
			if lit != "@[" {
				break
			}
			b := bracket{ofAttributes, attributeList{at: offset}}
			switch after := prev != token.SEMICOLON && prev != token.LBRACE && prev != token.COMMA; {
			case top() == ofStruct && after:
				b.list.place = onField
			case top() == ofEnum && after:
				b.list.place = onVariant
			case len(open) == 0 && prev == token.SEMICOLON:
				b.list.place = onEnum
			}
			open = append(open, b)
			prev = begin
			continue
		case token.IDENT:
			if top() == ofAttributes && (prev == token.COMMA || prev == begin) {
				list := &open[len(open)-1].list
				list.names = append(list.names, lit)
			}
		case token.SEMICOLON:
			if len(open) == 0 {
				inEnum = false
			}
			for top() == ofAttributes { // one that does not end
				open = open[:len(open)-1]
			}
		case token.LPAREN, token.LBRACK:
			open = append(open, bracket{kind: other})
		case token.LBRACE:
			b := bracket{kind: other}
			switch {
			case prev == token.STRUCT:
				b.kind = ofStruct
			case inEnum && len(open) == 0 && prev != token.INTERFACE:
				b.kind, inEnum = ofEnum, false
			}
			open = append(open, b)
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
		}
		prev = tok
	}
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

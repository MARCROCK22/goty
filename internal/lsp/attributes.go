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
	onType
	onEnum
	onVariant
	onDecl // an enum or a type, which is not there yet

	// It is not the place of an attribute, but that of an interface of implements.
	inImplements
	onField
)

// An attribute is one that goty has, for one thing.
type attribute struct {
	name  string
	place attributePlace
	doc   string
}

const implementsDoc = "The interfaces that the type implements, or a pointer to it: `@[implements: io.Reader, fmt.Stringer]`. It is an error if one of them does not have what it needs. It goes after the other attributes."

var attributes = []attribute{
	{"required", onField, "The composite literals of the struct must have a value for this field. It is an error in the files of goty; nothing else looks at it, such as `new`, `json.Unmarshal` or the code in .go files."},
	{"flag", onEnum, "Each variant without a value is a bit, so a value can have several: `Read | Write`. The method `Has` tells if a value has some, and `String` gives the names of all: `Read|Write`."},
	{"json", onEnum, "In JSON, the values are the names of the variants, and not numbers: the enum has the methods `MarshalText` and `UnmarshalText`. Another name for a variant is an attribute after it: `Admin @[json: \"admin\"]`."},
	{"sql", onEnum, "In a database, the values are the names of the variants, and not numbers: the enum has the methods `Value` and `Scan`, which `database/sql` and others look for. A name is that of an attribute after the variant, `Admin @[sql: \"admin\"]`, or else the one that it has in JSON. For a column that can be null, there is `sql.Null[Role]`."},
	{"implements", onEnum, implementsDoc},
	{"implements", onType, implementsDoc},
	{"json", onVariant, "The name of the variant in JSON, if the enum has the attribute `json`: `Admin @[json: \"admin\"]`."},
	{"sql", onVariant, "The name of the variant in a database, if the enum has the attribute `sql`: `Admin @[sql: \"admin\"]`. Without it, the name is the one in JSON."},
}

// neverTogether has the attributes that an enum cannot have at the same time.
var neverTogether = map[string]string{"flag": "sql", "sql": "flag"}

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
	case *ast.GenDecl:
		return n.Attrs, onType
	case *ast.TypeSpec:
		return n.Attrs, onType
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
	if list.place == onNothing || list.place == inImplements {
		return nil
	}
	name := "name"     // for the one in JSON or in a database
	hasData := false   // whether it is of an enum with data
	var named []string // the attributes of the enum of the variant that give names to its variants
	for _, decl := range src.AST.Decls {
		enum, ok := decl.(*ast.EnumDecl)
		if !ok {
			continue
		}
		here := enum.Attrs != nil && src.File.Offset(enum.Attrs.At) == list.at
		for _, v := range enum.Variants {
			if v.Attrs != nil && src.File.Offset(v.Attrs.At) == list.at {
				here = true
				r, n := utf8.DecodeRuneInString(v.Name.Name)
				name = string(unicode.ToLower(r)) + v.Name.Name[n:]
				for _, attr := range []string{"json", "sql"} {
					if enum.Attrs.Get(attr) != nil {
						named = append(named, attr)
					}
				}
			}
		}
		hasData = hasData || here && enum.HasData()
	}
	enc := p.encoding()
	cursor := textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	var items []any
	for i, a := range attributes {
		types := a.name == "implements"
		if a.place != list.place && !(list.place == onDecl && a.place == onEnum) || // a type has nothing else
			slices.Contains(list.names, a.name) || types && !list.last || hasData && !types ||
			a.place != onVariant && slices.Contains(list.names, neverTogether[a.name]) ||
			a.place == onVariant && named != nil && !slices.Contains(named, a.name) {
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
		if types && !list.hasValue {
			item["textEdit"] = textEdit{Range: cursor, NewText: a.name + ": "}
		}
		items = append(items, item)
	}
	return items
}

// wantsInterface reports whether the position of a completion request is that of an interface
// of an attribute implements, or of its package.
func (p *proxy) wantsInterface(m message) bool {
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return false
	}
	end := src.File.Offset(at)
	start := end
	for start > 0 && (isNameByte(src.Src[start-1]) || src.Src[start-1] == '.') {
		start--
	}
	return attributesAt(src.Src, start, end).place == inImplements
}

// canBeInterface reports whether item, a completion, can be an interface that a type implements,
// or have one after it.
func canBeInterface(item map[string]any) bool {
	label, _ := item["label"].(string)
	switch fmt.Sprint(item["kind"]) {
	case "7": // a type of a package that the file does not import, for which gopls does not say more
		detail, _ := item["detail"].(string)
		return strings.HasPrefix(detail, "type (from ")
	case "8": // an interface
		return label != "comparable"
	case "9": // a package
		return true
	case "14": // a keyword
		return label == "interface"
	}
	return false
}

// An attributeList is a list of attributes where somebody writes the name of one.
type attributeList struct {
	place    attributePlace
	at       int      // offset of the list
	names    []string // of the other attributes
	last     bool     // whether none of them is after it
	hasValue bool     // whether the attribute has one already
}

// attributesAt returns the list of attributes of src that can have the name of one at
// start, where the name that there is now, if any, ends at end. Its place is onNothing
// if there is no such list, and inImplements if what goes there is an interface. It only needs the tokens, because the tree of a list that
// somebody is writing is not reliable.
func attributesAt(src []byte, start, end int) attributeList {
	const begin = token.Token(-1) // what prev is after @[
	// What the brackets that are open are for.
	const (
		other = iota
		ofStruct
		ofEnum
		ofTypes // the parentheses of a declaration of several types
		ofAttributes
		ofInterfaces // the brackets of attributes, after "implements:"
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
			if top() == ofInterfaces && (prev == token.COMMA || prev == token.COLON) {
				return attributeList{place: inImplements}
			}
			if top() != ofAttributes || prev != token.COMMA && prev != begin {
				return attributeList{}
			}
			list := open[len(open)-1].list
			if tok == token.IDENT && offset == start {
				prev = tok
				_, tok, lit = s.Scan()
			}
			list.hasValue = tok == token.COLON
			list.last = true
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
						list.last = false
					}
				}
				if depth >= 0 && tok != token.SEMICOLON && tok != token.LBRACE && tok != token.RBRACE && tok != token.EOF {
					prev = tok
					continue
				}
				if list.place == onDecl && (depth < 0 || tok == token.SEMICOLON) {
					_, tok, lit = s.Scan()
					for tok == token.COMMENT || tok == token.SEMICOLON && lit == "\n" {
						_, tok, lit = s.Scan()
					}
					switch {
					case tok == token.TYPE:
						list.place = onType
					case lit == "enum":
						list.place = onEnum
					}
				}
				return list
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
			case top() == ofTypes && (prev == token.LPAREN || prev == token.SEMICOLON):
				b.list.place = onType
			case len(open) == 0 && prev == token.SEMICOLON:
				b.list.place = onDecl
			}
			open = append(open, b)
			prev = begin
			continue
		case token.IDENT:
			if top() == ofAttributes && (prev == token.COMMA || prev == begin) {
				list := &open[len(open)-1].list
				list.names = append(list.names, lit)
			}
		case token.COLON:
			if top() == ofAttributes {
				if b := &open[len(open)-1]; len(b.list.names) > 0 && b.list.names[len(b.list.names)-1] == "implements" {
					b.kind = ofInterfaces
				}
			}
		case token.SEMICOLON:
			if len(open) == 0 {
				inEnum = false
			}
			for top() == ofAttributes || top() == ofInterfaces { // one that does not end
				open = open[:len(open)-1]
			}
		case token.LPAREN, token.LBRACK:
			b := bracket{kind: other}
			if tok == token.LPAREN && prev == token.TYPE && len(open) == 0 {
				b.kind = ofTypes
			}
			open = append(open, b)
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

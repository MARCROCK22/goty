package lsp

import (
	"fmt"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The words of goty's own syntax, such as errdefer, as completions. gopls offers those of
// Go, and does not know these.

// A keyword is a word of goty's own syntax, for a place where it can be.
type keyword struct {
	name string
	// instead is what the parser gets in the place of the word being written, and find
	// reports whether n, a node of its tree, shows that the word can be at at. Nothing
	// else knows as well as the parser where a word is one of these and not a name.
	instead string
	find    func(n ast.Node, at token.Pos) bool
	alone   bool // nothing else can be there, as after an operand
	doc     string
}

const ifInstead = "if x { x } else { x }"

var keywords = []keyword{
	{"enum", "enum E { A }", func(n ast.Node, at token.Pos) bool {
		e, ok := n.(*ast.EnumDecl)
		return ok && e.Enum == at
	}, false, "Declares a type with a few values, each one with its name. They can have data:\n\n```goty\nenum Shape {\n\tCircle(r float64)\n\tEmpty\n}\n```"},

	{"errdefer", "errdefer f()", func(n ast.Node, at token.Pos) bool {
		s, ok := n.(*ast.DeferStmt)
		return ok && s.OnError && s.Defer == at
	}, false, "As `defer`, but the call only happens if the function returns an error:\n\n```goty\nf := os.Create(path)?\nerrdefer os.Remove(path)\n```"},

	{"assert", "assert x", func(n ast.Node, at token.Pos) bool {
		s, ok := n.(*ast.AssertStmt)
		return ok && s.Assert == at
	}, false, "Makes the test fail if the condition is false, and says what its values are:\n\n```goty\nassert Sum(1, 2) == 3\n```"},

	{"match", "match x { _ => x }", func(n ast.Node, at token.Pos) bool {
		e, ok := n.(*ast.MatchExpr)
		return ok && e.Match == at
	}, false, "Takes the arm whose pattern the value has. It has to have one for each variant of the enum:\n\n```goty\nmatch shape {\n\tCircle(r) => 3 * r * r\n\tEmpty => 0\n}\n```"},

	{"if", ifInstead, func(n ast.Node, at token.Pos) bool {
		a, ok := n.(*ast.Arm)
		if !ok || a.If != at || len(a.Patterns) == 0 {
			return false
		}
		_, isBad := a.Patterns[len(a.Patterns)-1].(*ast.BadExpr)
		return !isBad // which is for no pattern at all
	}, true, "The arm is only for the values with which the condition is true too:\n\n```goty\nCircle(r) if r > 1 => \"big\"\n```"},

	{"if", ifInstead, func(n ast.Node, at token.Pos) bool {
		e, ok := n.(*ast.IfExpr)
		return ok && e.If == at
	}, false, "The value of one of two branches:\n\n```goty\nif n == 1 { \"file\" } else { \"files\" }\n```"},

	{"else", "else { x }", func(n ast.Node, at token.Pos) bool {
		e, ok := n.(*ast.IfExpr)
		return ok && e.ElsePos == at
	}, true, "The value if the condition is false:\n\n```goty\nif n == 1 { \"file\" } else { \"files\" }\n```"},

	{"is", "in y", isOperator, true, "Tells if a value is of a variant of its enum, whose data can have names where it is true:\n\n```goty\nif shape is Circle(r) && r > 1 {\n```"},
	{"in", "in y", isOperator, true, "Tells if a value is one of a list, a key of a map, or in a slice or an array:\n\n```goty\nif role in [\"admin\", \"owner\"] {\n```"},
}

// isOperator is the find of those that go after an operand.
func isOperator(n ast.Node, at token.Pos) bool {
	e, ok := n.(*ast.InExpr)
	return ok && e.In == at
}

// hasNone reports whether none of the words can be at at although the parser takes it,
// because n has there something else:
//
//   - A pattern, which the parser reads as an expression.
//   - The name after a for. With "in" or "is" it would be a condition with a variable from
//     outside of the loop, but it looks like a range over values, as in other languages.
func hasNone(n ast.Node, at token.Pos) bool {
	switch n := n.(type) {
	case *ast.Arm:
		return slices.ContainsFunc(n.Patterns, func(p ast.Expr) bool { return p.Pos() <= at && at < p.End() })
	case *ast.ForStmt:
		cond := n.Cond
		if init, ok := n.Init.(*ast.ExprStmt); ok { // without its body
			cond = init.X
		}
		if in, ok := cond.(*ast.InExpr); ok && in.In == at {
			_, ok = in.X.(*ast.Ident)
			return ok
		}
	}
	return false
}

// A foundKeyword is a word that can be at a place of a source.
type foundKeyword struct {
	keyword
	order int
	// before is, for one that goes after an operand, where that is in the source.
	before [2]int
}

// keywordsAt returns the words of goty's syntax that can be in the place of the one in
// src[start:end], which begins with prefix. filename is that of src.
func keywordsAt(filename string, src []byte, start, end int, prefix string) []foundKeyword {
	if prefix == "" {
		return nil
	}
	trees := make(map[string]*transpile.Source) // by what they have instead of the word
	var all []foundKeyword
	for i, k := range keywords {
		if !strings.HasPrefix(k.name, strings.ToLower(prefix)) || k.name == "assert" && !gotyfile.IsTest(filename) {
			continue
		}
		tree := trees[k.instead]
		if tree == nil {
			tree = transpile.Parse(token.NewFileSet(), filename, slices.Concat(src[:start], []byte(k.instead), src[end:]))
			trees[k.instead] = tree
		}
		if tree.AST == nil || tree.File == nil {
			continue
		}
		at := tree.File.Pos(start)
		var found ast.Node
		ast.Inspect(tree.AST, func(n ast.Node) bool {
			if n == nil || found != nil {
				return false
			}
			if k.find(n, at) {
				found = n
			}
			return !hasNone(n, at)
		})
		if found == nil {
			continue
		}
		f := foundKeyword{keyword: k, order: i}
		if in, ok := found.(*ast.InExpr); ok {
			f.before = [2]int{tree.File.Offset(in.X.Pos()), tree.File.Offset(in.X.End())}
		}
		all = append(all, f)
	}
	return all
}

// keywordCompletions returns the words of goty's syntax that can be at the position of a
// completion request, which begin as what is written there.
func (p *proxy) keywordCompletions(m message) []any {
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	cursor := src.File.Offset(at)
	start, end := cursor, cursor
	for start > 0 && isNameByte(src.Src[start-1]) {
		start--
	}
	for end < len(src.Src) && isNameByte(src.Src[end]) {
		end++
	}
	enc := p.encoding()
	word := textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	var items []any
	for _, k := range keywordsAt(d.goty, src.Src, start, end, string(src.Src[start:cursor])) {
		if k.name == "is" && !p.canBeEnum(m, k.before) {
			continue
		}
		order := inScope
		if k.alone {
			order = firstItems
		}
		items = append(items, map[string]any{
			"label":            k.name,
			"kind":             14, // a keyword
			"documentation":    map[string]any{"kind": "markdown", "value": k.doc},
			"sortText":         fmt.Sprintf(order+"%05d", k.order),
			"insertTextFormat": 1,
			"textEdit":         textEdit{Range: word, NewText: k.name},
		})
	}
	return items
}

// canBeEnum reports whether the type of the operand at what, two offsets of the document
// of a request, is an enum, or is not known.
func (p *proxy) canBeEnum(m message, what [2]int) bool {
	d, info, _ := p.typesAt(m.Params)
	if info == nil {
		return true
	}
	src := p.parse(d)
	pos, end := src.File.Pos(what[0]), src.File.Pos(what[1])
	var typ types.Type
	ast.Inspect(src.AST, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && typ == nil && e.Pos() == pos && e.End() == end {
			typ = info.Info.TypeOf(e)
		}
		return typ == nil && n != nil && n.Pos() <= pos && end <= n.End()
	})
	return typ == nil || typ == types.Typ[types.Invalid] || types.EnumOf(typ) != nil
}

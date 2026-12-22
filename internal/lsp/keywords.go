package lsp

import (
	"bytes"
	"errors"
	"fmt"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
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
	}, false, "Declares a type with a few values, each one with its name. They can have data:\n\n```goty\nenum Shape {\n\tCircle(r float64)\n\tEmpty\n}\n```\n\nThe values of one whose type is `error` are errors, each variant with its message:\n\n```goty\nenum StoreError error {\n\tNotFound(id int) = $\"user {id} does not exist\"\n\tClosed = \"the store is closed\"\n}\n```"},

	{"errdefer", "errdefer f()", func(n ast.Node, at token.Pos) bool {
		s, ok := n.(*ast.DeferStmt)
		return ok && s.OnError && s.Defer == at
	}, false, "As `defer`, but the call only happens if the function returns an error:\n\n```goty\nf := os.Create(path)?\nerrdefer os.Remove(path)\n```"},

	{"use", "use f := f()", func(n ast.Node, at token.Pos) bool {
		s, ok := n.(*ast.UseStmt)
		return ok && s.Use == at
	}, false, "Declares a variable whose value is closed at the end of its block, however the block ends. If `Close` returns an error, it is the one of the function if there was no other:\n\n```goty\nfor _, path := range paths {\n\tuse f := os.Open(path)?\n\t// ...\n}\n```"},

	{"assert", "assert x", func(n ast.Node, at token.Pos) bool {
		s, ok := n.(*ast.AssertStmt)
		return ok && s.Assert == at
	}, false, "Makes the test fail if the condition is false, and says what its values are:\n\n```goty\nassert Sum(1, 2) == 3\n```"},

	{"match", "match x { _ => x }", func(n ast.Node, at token.Pos) bool {
		e, ok := n.(*ast.MatchExpr)
		return ok && e.Match == at
	}, false, "Takes the arm whose pattern the value has. It has to have one for each variant of the enum:\n\n```goty\nmatch shape {\n\tShape.Circle(r) => 3 * r * r\n\tShape.Empty => 0\n}\n```"},

	{"if", ifInstead, func(n ast.Node, at token.Pos) bool {
		a, ok := n.(*ast.Arm)
		if !ok || a.If != at || len(a.Patterns) == 0 {
			return false
		}
		_, isBad := a.Patterns[len(a.Patterns)-1].(*ast.BadExpr)
		return !isBad // which is for no pattern at all
	}, true, "The arm is only for the values with which the condition is true too:\n\n```goty\nShape.Circle(r) if r > 1 => \"big\"\n```"},

	{"if", ifInstead, func(n ast.Node, at token.Pos) bool {
		e, ok := n.(*ast.IfExpr)
		return ok && e.If == at
	}, false, "The value of one of two branches:\n\n```goty\nif n == 1 { \"file\" } else { \"files\" }\n```"},

	{"go", "go (f(), f())", beginsWithGo, false, "Does several calls at the same time, waits for all of them and has their results:\n\n```goty\nuser, orders := go (api.User(ctx, id), api.Orders(ctx, id))?\n```\n\nOr runs the body of a loop for all its elements at the same time, 8 of them here:\n\n```goty\nusers := go(8) for _, id := range ids { api.User(ctx, id) }?\n```"},

	{"for", "for range x { x }", func(n ast.Node, at token.Pos) bool {
		e, ok := n.(*ast.GoForExpr)
		return ok && e.For == at
	}, false, "Runs the body for all the elements at the same time, waits for all of them and has their values, in the order of the list:\n\n```goty\nusers := go for _, id := range ids { api.User(ctx, id) }?\n```\n\n`go(8) for` runs 8 of them at the same time at most."},

	{"else", "else { x }", func(n ast.Node, at token.Pos) bool {
		e, ok := n.(*ast.IfExpr)
		return ok && e.ElsePos == at
	}, true, "The value if the condition is false:\n\n```goty\nif n == 1 { \"file\" } else { \"files\" }\n```"},

	{"is", "in y", isOperator, true, "Tells if a value is of a variant of its enum, whose data can have names where it is true, or has a type:\n\n```goty\nif shape is Shape.Circle(r) && r > 1 {\n```\n\n```goty\nif v is int || v is *User {\n```"},
	{"in", "in y", isOperator, true, "Tells if a value is a key of a map, or in a slice or an array:\n\n```goty\nif role in []string{\"admin\", \"owner\"} {\n```"},
}

// beginsWithGo is the find of go.
func beginsWithGo(n ast.Node, at token.Pos) bool {
	switch e := n.(type) {
	case *ast.GoExpr:
		return e.Go == at
	case *ast.GoForExpr:
		return e.Go == at
	}
	return false
}

// isOperator is the find of those that go after an operand.
func isOperator(n ast.Node, at token.Pos) bool {
	e, ok := n.(*ast.InExpr)
	if !ok || e.In != at {
		return false
	}
	_, isBad := ast.Unparen(e.X).(*ast.BadExpr)
	return !isBad && e.X.Pos() < e.X.End()
}

// beforeOperand are the words after which an operand goes.
var beforeOperand = []string{"assert", "else", "errdefer", "in", "is", "match"}

// hasNone reports whether none of the words can be at at although the parser takes it,
// because n has there something else:
//
//   - A pattern, which the parser reads as an expression.
//   - An attribute.
//   - The go of a statement, which gopls offers.
func hasNone(n ast.Node, at token.Pos) bool {
	switch n := n.(type) {
	case *ast.Arm:
		return slices.ContainsFunc(n.Patterns, func(p ast.Expr) bool { return p.Pos() <= at && at < p.End() })
	case *ast.IsExpr:
		return n.Pattern.Pos() <= at && at < n.Pattern.End()
	case *ast.Attributes:
		return true
	case *ast.ExprStmt:
		return beginsWithGo(n.X, at)
	}
	return false
}

// looksLikeRange reports whether n, in the tree of src, is a for with nothing but the
// operator at at, after a name. It would be a condition with a variable from outside of the loop, but it looks like a
// range over values, as in other languages.
func looksLikeRange(src *transpile.Source, n ast.Node, at token.Pos) bool {
	loop, ok := n.(*ast.ForStmt)
	if !ok {
		return false
	}
	cond := loop.Cond
	if init, ok := loop.Init.(*ast.ExprStmt); ok { // without its body
		cond = init.X
	}
	in, ok := cond.(*ast.InExpr)
	if !ok || in.In != at {
		return false
	}
	_, isName := in.X.(*ast.Ident)
	before := src.Src[src.File.Offset(loop.For)+len("for") : src.File.Offset(in.X.Pos())]
	return isName && len(bytes.TrimSpace(before)) == 0 // and not a ";"
}

// isDeclared reports whether the name at at is one that file declares there, or a label.
func isDeclared(file *ast.File, at token.Pos) (found bool) {
	isThere := func(e ast.Expr) { found = found || e != nil && e.Pos() == at }
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, e := range n.Lhs {
					isThere(e)
				}
			}
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				isThere(n.Key)
				isThere(n.Value)
			}
		case *ast.GoForExpr:
			if n.Tok == token.DEFINE {
				isThere(n.Key)
				isThere(n.Value)
			}
		case *ast.LabeledStmt:
			isThere(n.Label)
		case *ast.Field:
			for _, name := range n.Names {
				isThere(name)
			}
		}
		return !found && n != nil
	})
	return found
}

// inBody reports whether at is in the body of a function of file.
func inBody(file *ast.File, at token.Pos) bool {
	return slices.ContainsFunc(file.Decls, func(d ast.Decl) bool {
		f, ok := d.(*ast.FuncDecl)
		return ok && f.Body != nil && f.Body.Lbrace < at && at <= f.Body.End()
	})
}

// returnsError reports whether the last result of the function around at is an error, as far
// as the source says it: what a lambda returns is not there.
func returnsError(file *ast.File, at token.Pos) bool {
	is := false
	ast.Inspect(file, func(n ast.Node) bool {
		var typ *ast.FuncType
		var body *ast.BlockStmt
		switch n := n.(type) {
		case *ast.FuncDecl:
			typ, body = n.Type, n.Body
		case *ast.FuncLit:
			typ, body = n.Type, n.Body
		case *ast.LambdaExpr:
			body = n.Body
		}
		if body == nil || at <= body.Lbrace || at > body.End() {
			return true
		}
		if is = typ == nil; typ != nil && typ.Results.NumFields() > 0 {
			id, ok := typ.Results.List[len(typ.Results.List)-1].Type.(*ast.Ident)
			is = ok && id.Name == "error"
		}
		return true
	})
	return is
}

// A foundKeyword is a word that can be at a place of a source.
type foundKeyword struct {
	keyword
	// before is, for one that goes after an operand, where that is in the source.
	before [2]int
	// unlikely is set if it is only there when the operand is for sure of an enum.
	unlikely bool
}

// keywordsAt returns the words of goty's syntax that can be in the place of the one in
// src.Src[start:end], which begins with prefix. filename is that of src.
func keywordsAt(filename string, source *transpile.Source, start, end int, prefix string) []foundKeyword {
	src := source.Src
	if prefix == "" || start > 0 && src[start-1] == '.' {
		return nil
	}
	inFunction := false
	if source.AST != nil && source.File != nil {
		at := source.File.Pos(start)
		if isDeclared(source.AST, at) {
			return nil
		}
		inFunction = inBody(source.AST, at)
	}
	line := bytes.TrimRight(src[bytes.LastIndexByte(src[:start], '\n')+1:start], " \t")
	last := line[len(bytes.TrimRightFunc(line, isNameRune)):]
	noOperand := slices.Contains(beforeOperand, string(last)) && !bytes.HasSuffix(line[:len(line)-len(last)], []byte("."))

	trees := make(map[string]*transpile.Source) // by what they have instead of the word
	var all []foundKeyword
	for _, k := range keywords {
		if !strings.HasPrefix(k.name, strings.ToLower(prefix)) || k.name == "assert" && !gotyfile.IsTest(filename) {
			continue
		}
		switch k.name { // what does not need another tree
		case "enum":
			if inFunction {
				continue
			}
		case "else":
			if len(line) == 0 { // it goes on the line of the }
				continue
			}
		case "errdefer", "assert", "use":
			if len(line) > 0 && !bytes.ContainsAny(line[len(line)-1:], "{;:") { // they begin statements
				continue
			}
		case "is", "in":
			if noOperand {
				continue
			}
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
		unlikely := false
		ast.Inspect(tree.AST, func(n ast.Node) bool {
			if n == nil || found != nil {
				return false
			}
			if k.find(n, at) {
				found = n
			}
			unlikely = unlikely || looksLikeRange(tree, n, at)
			return !hasNone(n, at)
		})
		if found == nil || unlikely && k.name != "is" || isWrongAt(tree.Err, start) {
			continue
		}
		if k.name == "errdefer" && !returnsError(tree.AST, at) {
			continue
		}
		f := foundKeyword{keyword: k, unlikely: unlikely}
		if in, ok := found.(*ast.InExpr); ok {
			f.before = [2]int{tree.File.Offset(in.X.Pos()), tree.File.Offset(in.X.End())}
		}
		all = append(all, f)
	}
	return all
}

// isWrongAt reports whether err, the errors of a source, has one at the offset at.
func isWrongAt(err error, at int) bool {
	var list scanner.ErrorList
	return errors.As(err, &list) && slices.ContainsFunc(list, func(e *scanner.Error) bool { return e.Pos.Offset == at })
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
	words := keywordsAt(d.goty, src, start, end, string(src.Src[start:cursor]))
	words = slices.DeleteFunc(words, func(k foundKeyword) bool {
		if k.name != "is" {
			return false
		}
		isEnum, known := p.isEnum(d, src, k.before)
		return known && !isEnum || !known && k.unlikely
	})
	if len(words) > 1 && words[0].name == "is" {
		if _, known := p.isEnum(d, src, words[0].before); !known {
			slices.Reverse(words) // "in" can be there for sure
		}
	}
	var items []any
	for i, k := range words {
		order := inScope
		if k.alone {
			order = firstItems
		}
		items = append(items, map[string]any{
			"label":            k.name,
			"kind":             14, // a keyword
			"documentation":    map[string]any{"kind": "markdown", "value": k.doc},
			"sortText":         fmt.Sprintf(order+"%05d", i),
			"insertTextFormat": 1,
			"textEdit":         textEdit{Range: word, NewText: k.name},
		})
	}
	return items
}

// isEnum reports whether the type of the operand at what, two offsets of src, the source of
// d, is an enum. It may not be known: if nothing in the document needed the types, they will
// be there the next time.
func (p *proxy) isEnum(d *document, src *transpile.Source, what [2]int) (is, known bool) {
	info, _ := p.types.ask(d)
	if info == nil || info.Info.Scopes[src.AST] == nil {
		return false, false
	}
	pos, end := src.File.Pos(what[0]), src.File.Pos(what[1])
	var typ types.Type
	ast.Inspect(src.AST, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && typ == nil && e.Pos() == pos && e.End() == end {
			typ = info.Info.TypeOf(e)
		}
		return typ == nil && n != nil && n.Pos() <= pos && end <= n.End()
	})
	if typ == nil || typ == types.Typ[types.Invalid] {
		return false, false
	}
	return types.EnumOf(typ) != nil, true
}

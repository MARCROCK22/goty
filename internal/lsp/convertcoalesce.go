package lsp

import (
	"cmp"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The change of
//
//	if options.Log == nil {
//		options.Log = slog.Default()
//	}
//
// to
//
//	options.Log ??= slog.Default()
//
// and that of
//
//	if _, ok := ages[name]; !ok {
//		ages[name] = 18
//	}
//
// to
//
//	ages[name] ??= 18

// A missingCheck is an if statement that could be a "??=".
type missingCheck struct {
	stmt   *ast.IfStmt
	assign *ast.AssignStmt // its only statement
	ok     *ast.Ident      // the variable that says whether the map has the key, or nil
}

// findMissingCheck returns the innermost check in the code from start to end, by its form
// alone, if it has no comments that would be lost.
func findMissingCheck(root *ast.File, file *token.File, src []byte, start, end token.Pos) *missingCheck {
	text := func(from, to token.Pos) string { return string(src[file.Offset(from):file.Offset(to)]) }
	same := func(x, y ast.Expr) bool {
		x, y = ast.Unparen(x), ast.Unparen(y)
		return text(x.Pos(), x.End()) == text(y.Pos(), y.End())
	}
	var found *missingCheck
	visit := func(s *ast.IfStmt) {
		if s.Else != nil || len(s.Body.List) != 1 {
			return
		}
		a, ok := s.Body.List[0].(*ast.AssignStmt)
		if !ok || a.Tok != token.ASSIGN || a.Coalesce || len(a.Lhs) != 1 || len(a.Rhs) != 1 {
			return
		}
		c := &missingCheck{stmt: s, assign: a}
		switch cond := ast.Unparen(s.Cond).(type) {
		case *ast.BinaryExpr: // x == nil
			if cond.Op != token.EQL || s.Init != nil || !same(cond.X, a.Lhs[0]) || !isNamed(cond.Y, "nil") {
				return
			}
		case *ast.UnaryExpr: // !ok
			init, isAssign := s.Init.(*ast.AssignStmt)
			if cond.Op != token.NOT || !isAssign || init.Tok != token.DEFINE || len(init.Lhs) != 2 || len(init.Rhs) != 1 ||
				!isNamed(init.Lhs[0], "_") || !same(init.Rhs[0], a.Lhs[0]) {
				return
			}
			c.ok, _ = init.Lhs[1].(*ast.Ident)
			if c.ok == nil || !isNamed(cond.X, c.ok.Name) {
				return
			}
		default:
			return
		}
		if !hasComment(src[file.Offset(s.Pos()):file.Offset(a.Pos())]) && !hasComment(src[file.Offset(a.End()):file.Offset(s.End())]) {
			found = c
		}
	}
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil || n != ast.Node(root) && (end < n.Pos() || n.End() < start) {
			return false
		}
		for _, s := range stmtList(n) { // not the one after an else
			if s, ok := s.(*ast.IfStmt); ok && s.Pos() <= start && end <= s.End() {
				visit(s)
			}
		}
		return true
	})
	return found
}

// isNamed reports whether e is the identifier name.
func isNamed(e ast.Expr, name string) bool {
	id, ok := ast.Unparen(e).(*ast.Ident)
	return ok && id.Name == name
}

// convertMissingCheck returns the edits that put a "??=" in the place of c, or nil if it
// would not be the same.
func convertMissingCheck(c *missingCheck, src *transpile.Source, t *transpile.Types) []offsetEdit {
	info := t.Info
	left, right := c.assign.Lhs[0], c.assign.Rhs[0]
	typ := info.TypeOf(left)
	if typ == nil || typ == types.Typ[types.Invalid] {
		return nil
	}
	if c.ok == nil {
		if y := ast.Unparen(c.stmt.Cond).(*ast.BinaryExpr).Y; !info.Types[y].IsNil() {
			return nil // it has another meaning
		}
	} else {
		index, ok := ast.Unparen(left).(*ast.IndexExpr)
		if !ok || info.TypeOf(index.X) == nil || !types.IsMap(info.TypeOf(index.X)) || types.HasNil(typ) {
			return nil // a nil in the map would be missing too
		}
		if ok := info.Defs[c.ok]; uses(info, left, ok) || uses(info, right, ok) {
			return nil
		}
	}
	if runs(info, left) || src.ReadsOnce(t, left, right) { // it would not be twice
		return nil
	}
	offset := src.File.Offset
	edits := []offsetEdit{{offset(c.stmt.Pos()), offset(right.Pos()), string(src.Src[offset(left.Pos()):offset(left.End())]) + " ??= "}}
	edits = append(edits, dedent(src, right)...)
	return append(edits, offsetEdit{offset(right.End()), offset(c.stmt.End()), ""})
}

// dedent returns the edits that take a tab from the beginning of the lines of e, but for the first
// one, which leaves a block: those that begin in a string or in a comment stay as they are, but for
// those between """, whose indentation is not in the text.
func dedent(src *transpile.Source, e ast.Expr) []offsetEdit {
	var fixed []ast.Node
	var edits []offsetEdit
	ast.Inspect(e, func(n ast.Node) bool {
		var block *ast.Block
		switch n := n.(type) {
		case *ast.BasicLit:
			block = n.Block
		case *ast.StringExpr:
			block = n.Block
		default:
			return true
		}
		if block != nil && strings.HasPrefix(block.Indent, "\t") { // which is not in the text
			for _, line := range block.Lines {
				if at := src.File.Offset(n.Pos()) + line.Start; src.Src[at] == '\t' {
					edits = append(edits, offsetEdit{at, at + 1, ""})
				}
			}
		}
		fixed = append(fixed, n)
		return false
	})
	for _, c := range src.AST.Comments {
		fixed = append(fixed, c)
	}
	text := src.Src[src.File.Offset(e.Pos()):src.File.Offset(e.End())]
	for i := range text {
		at := e.Pos() + token.Pos(i)
		if text[i] == '\t' && i > 0 && text[i-1] == '\n' && !slices.ContainsFunc(fixed, func(n ast.Node) bool { return n.Pos() < at && at < n.End() }) {
			edits = append(edits, offsetEdit{src.File.Offset(at), src.File.Offset(at) + 1, ""})
		}
	}
	slices.SortFunc(edits, func(a, b offsetEdit) int { return cmp.Compare(a.start, b.start) })
	return edits
}

// runs reports whether the evaluation of e does a call other than a conversion or one of a
// built-in function, or receives something.
func runs(info *types.Info, e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.CallExpr:
			tv := info.Types[ast.Unparen(n.Fun)]
			found = found || !tv.IsType() && !tv.IsBuiltin()
		case *ast.UnaryExpr:
			found = found || n.Op == token.ARROW
		case *ast.TryExpr, *ast.GoExpr, *ast.GoForExpr:
			found = true
		}
		return !found
	})
	return found
}

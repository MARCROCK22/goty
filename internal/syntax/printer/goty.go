package printer

import (
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// This file prints goty's own syntax.

// ifExpr prints an if expression: on one line if it is on one line in the
// source and its parts fit on one, otherwise with each branch on lines of its own, as an if statement.
func (p *printer) ifExpr(x *ast.IfExpr) {
	// save/restore composite literal nesting level
	defer func(level int) {
		p.level = level
	}(p.level)
	p.level = 0

	p.ifExprChain(x, p.lineFor(x.Pos()) == p.lineFor(x.End()) && p.ifExprFits(x))
}

// ifExprFits reports whether each part of x is printed on one line.
func (p *printer) ifExprFits(x *ast.IfExpr) bool {
	if x.Init != nil && !p.fits(x.Init) || !p.fits(x.Cond) || !p.fits(x.Then.X) {
		return false
	}
	switch e := x.Else.(type) {
	case *ast.IfExpr:
		return p.ifExprFits(e)
	case *ast.Branch:
		return p.fits(e.X)
	default:
		return p.fits(e)
	}
}

// fits reports whether n is printed on one line, however long it is.
func (p *printer) fits(n ast.Node) bool { return p.nodeSize(n, infinity) <= infinity }

func (p *printer) ifExprChain(x *ast.IfExpr, oneLine bool) {
	p.setPos(x.If)
	p.print(token.IF)
	p.controlClause(false, x.Init, x.Cond, nil)
	p.branch(x.Then, oneLine)
	p.print(blank)
	p.setPos(x.ElsePos)
	p.print(token.ELSE, blank)
	switch e := x.Else.(type) {
	case *ast.IfExpr:
		p.ifExprChain(e, oneLine)
	case *ast.Branch:
		p.branch(e, oneLine)
	default:
		p.expr(e)
	}
}

// branch prints an expression in braces.
func (p *printer) branch(b *ast.Branch, oneLine bool) {
	if !oneLine {
		p.block(&ast.BlockStmt{Lbrace: b.Lbrace, List: []ast.Stmt{&ast.ExprStmt{X: b.X}}, Rbrace: b.Rbrace}, 1)
		return
	}
	p.setPos(b.Lbrace)
	p.print(token.LBRACE, blank)
	p.expr(b.X)
	p.print(blank, noExtraLinebreak)
	p.setPos(b.Rbrace)
	p.print(token.RBRACE, noExtraLinebreak)
}

// matchExpr prints a match expression: on one line if it is on one line in the
// source and its arms fit on one, otherwise with each arm on a line of its own. A comma separates them.
// The arrows of consecutive lines are aligned, as the values of a composite
// literal after their keys: see exprList.
func (p *printer) matchExpr(x *ast.MatchExpr) {
	// save/restore composite literal nesting level
	defer func(level int) {
		p.level = level
	}(p.level)
	p.level = 0

	p.setPos(x.Match)
	p.print("match", blank)
	p.expr(stripParensOf(x.X, isTypeOrInstance))
	p.print(blank)
	p.setPos(x.Lbrace)
	p.print(token.LBRACE)

	if p.lineFor(x.Match) == p.lineFor(x.Rbrace) && p.fits(x.X) && !slices.ContainsFunc(x.Arms, func(a *ast.Arm) bool { return !p.isOneLine(a) }) {
		for i, a := range x.Arms {
			if i > 0 {
				p.print(token.COMMA)
			}
			p.print(blank)
			p.arm(a, blank)
		}
		if len(x.Arms) > 0 {
			p.print(blank)
		}
		p.print(noExtraLinebreak)
		p.setPos(x.Rbrace)
		p.print(token.RBRACE, noExtraLinebreak)
		return
	}

	p.print(indent)
	var sizes alignment
	for i, a := range x.Arms {
		size := p.headSize(a)
		if !p.isOneLine(a) {
			size = 0
		}
		if nbreaks := p.linebreak(p.lineFor(a.Pos()), 1, ignore, sizes.breaks(size) || i == 0); nbreaks > 1 {
			sizes.reset()
		}
		sizes.add(size)
		sep := vtab
		if size == 0 {
			sep = blank
		}
		p.arm(a, sep)
		p.print(token.COMMA)
	}
	p.print(unindent)
	p.linebreak(p.lineFor(x.Rbrace), 1, ignore, true)
	p.setPos(x.Rbrace)
	p.print(token.RBRACE)
}

// An alignment decides, with the sizes of the first columns of consecutive
// lines, where a new section begins: see exprList, which does the same.
type alignment struct {
	size    int // of the previous line; 0 if it is not aligned
	log2sum float64
	count   int
}

// breaks reports whether a line whose first column has the given size begins a
// section.
func (a *alignment) breaks(size int) bool {
	if a.size == 0 || size == 0 {
		return true
	}
	const smallSize = 40
	if a.count == 0 || a.size <= smallSize && size <= smallSize {
		return false
	}
	const r = 2.5 // threshold
	ratio := float64(size) / exp2ish(a.log2sum/float64(a.count))
	return r*ratio <= 1 || r <= ratio
}

func (a *alignment) reset() { a.log2sum, a.count = 0, 0 }

func (a *alignment) add(size int) {
	a.size = size
	if size > 0 {
		a.log2sum += log2ish(float64(size))
		a.count++
	}
}

// withNames returns the arguments of a call with their names, as the elements of a
// composite literal with their keys, which are printed in the same way. They are
// always the same nodes for a call, so that nodeSize remembers their sizes.
func (p *printer) withNames(x *ast.CallExpr) []ast.Expr {
	if x.Names == nil {
		return x.Args
	}
	if list, ok := p.namedArgs[x]; ok {
		return list
	}
	list := slices.Clone(x.Args)
	for i := range list {
		if name := x.ArgName(i); name != nil {
			list[i] = &ast.KeyValueExpr{Key: name.Name, Colon: name.Colon, Value: list[i]}
		}
	}
	p.namedArgs[x] = list
	return list
}

// paramDefault prints the default value of a parameter, after its type. Its operators
// have the spaces that they would have in the arguments of a call.
func (p *printer) paramDefault(d *ast.Default) {
	p.print(blank)
	p.setPos(d.Assign)
	p.print(token.ASSIGN, blank)
	p.expr0(d.Value, depthInParams)
}

// optional prints the "?" of a field that can be absent.
func (p *printer) optional(f *ast.Field) {
	if f.Optional.IsValid() {
		p.setPos(f.Optional)
		p.print("?")
	}
}

// fieldEnd prints what a field of a struct has after its type: its default value, its
// tag and its attributes.
func (p *printer) fieldEnd(f *ast.Field) {
	if d := f.Default; d != nil {
		p.setPos(d.Assign)
		p.print(token.ASSIGN, blank)
		p.exprList(d.Assign, []ast.Expr{d.Value}, 1, 0, token.NoPos, false)
		if f.Tag != nil || f.Attrs != nil {
			p.print(blank)
		}
	}
	if f.Tag != nil {
		p.expr(f.Tag)
		if f.Attrs != nil {
			p.print(blank)
		}
	}
	if f.Attrs != nil {
		p.attributes(f.Attrs)
	}
}

// attributesStart is the token "@[", for which go/token has no token.
type attributesStart struct{}

// attributes prints a list of attributes, on one line, unless there are comments in it and it
// has several lines, or is going to.
func (p *printer) attributes(list *ast.Attributes) {
	p.setPos(list.At)
	p.print(attributesStart{})
	if p.hasComment(list.At, list.Rbrack) && (p.lineFor(list.At) < p.lineFor(list.Rbrack) || slices.ContainsFunc(list.List, p.hasLines)) {
		p.print(indent)
		for i, a := range list.List {
			p.linebreak(p.lineFor(a.Pos()), 1, ignore, i == 0) // the field is not aligned with them
			p.attribute(a, true)
			p.comma(a, max(0, len(a.Types)-1))
		}
		p.print(unindent, formfeed)
		p.setPos(list.Rbrack)
		p.print(token.RBRACK)
		return
	}
	for i, a := range list.List {
		if i > 0 {
			p.comma(list.List[i-1], 0)
			p.print(blank)
		}
		p.attribute(a, false)
	}
	p.setPos(list.Rbrack)
	p.print(token.RBRACK)
}

// attribute prints an attribute. If inLines, its types are on the lines that they are on in the
// source.
func (p *printer) attribute(a *ast.Attribute, inLines bool) {
	p.expr(a.Name)
	if a.Value == nil && a.Types == nil {
		return
	}
	p.setPos(a.Colon)
	p.print(token.COLON)
	if a.Value != nil {
		p.print(blank)
		p.expr(a.Value)
		return
	}
	line := p.lineFor(a.Colon)
	ws, last := indent, -1 // the last type that begins a line: see exprList
	for i, t := range a.Types {
		if i > 0 {
			p.comma(a, i-1)
		}
		if next := p.lineFor(t.Pos()); inLines && line < next && p.linebreak(next, 0, ws, last+1 < i) > 0 {
			ws, last = ignore, i
		} else {
			p.print(blank)
		}
		p.expr(t)
		line = p.lineFor(t.End())
	}
	if ws == ignore {
		p.print(unindent)
	}
}

// comma prints the comma i of a: see [ast.Attribute]. The comments before it stay there.
func (p *printer) comma(a *ast.Attribute, i int) {
	if i < len(a.Commas) {
		p.setPos(a.Commas[i])
	}
	p.print(token.COMMA)
}

// hasLines reports whether a, which is on one line in the source, is going to be on several.
func (p *printer) hasLines(a *ast.Attribute) bool {
	return slices.ContainsFunc(a.Types, func(t ast.Expr) bool {
		found := false
		ast.Inspect(t, func(n ast.Node) bool {
			switch n.(type) {
			case *ast.InterfaceType, *ast.StructType:
				found = found || p.hasComment(n.Pos(), n.End())
			}
			return !found
		})
		return found || p.nodeSize(t, infinity) > infinity
	})
}

// hasComment reports whether there is a comment from from to to, which is after what is
// printed.
func (p *printer) hasComment(from, to token.Pos) bool {
	return slices.ContainsFunc(p.comments, func(c *ast.CommentGroup) bool { return from < c.Pos() && c.Pos() < to })
}

// hasLongComment reports whether there is a comment from from to to that takes the rest of its
// line, or several ones.
func (p *printer) hasLongComment(from, to token.Pos) bool {
	return slices.ContainsFunc(p.comments, func(c *ast.CommentGroup) bool {
		return from < c.Pos() && c.Pos() < to && slices.ContainsFunc(c.List, func(c *ast.Comment) bool {
			return strings.HasPrefix(c.Text, "//") || strings.Contains(c.Text, "\n")
		})
	})
}

// depthInParams is the depth of the expressions in a list of several: see exprList.
const depthInParams = 2

// coalesceExpr prints a ?? b. There are always spaces around the operator, as
// around the comparisons, which are the next ones that bind less: see binaryExpr.
func (p *printer) coalesceExpr(x *ast.CoalesceExpr, prec1, depth int) {
	const prec = 4 // the lowest one of the operators that bind more
	if prec < prec1 {
		// As in binaryExpr, the parser inserts an ast.ParenExpr.
		p.print(token.LPAREN)
		p.expr0(x, reduceDepth(depth))
		p.print(token.RPAREN)
		return
	}
	ws := indent
	for {
		p.expr1(x.X, prec, depth+1)
		p.print(blank)
		xline := p.pos.Line
		yline := p.lineFor(x.Y.Pos())
		p.setPos(x.OpPos)
		p.print("??")
		if xline != yline && xline > 0 && yline > 0 && p.linebreak(yline, 1, ws, true) > 0 {
			ws = ignore
		} else {
			p.print(blank)
		}
		y, ok := x.Y.(*ast.CoalesceExpr)
		if !ok {
			break
		}
		x = y
	}
	p.expr1(x.Y, prec, depth+1)
	if ws == ignore {
		p.print(unindent)
	}
}

// isExpr prints x is Pattern, as a comparison.
func (p *printer) isExpr(x *ast.IsExpr, prec1, depth int) {
	const prec = 3
	if prec < prec1 {
		// As in binaryExpr, the parser inserts an ast.ParenExpr.
		p.print(token.LPAREN)
		p.expr0(x, reduceDepth(depth))
		p.print(token.RPAREN)
		return
	}
	p.expr1(x.X, prec, depth+1)
	p.print(blank)
	p.keyword("is", x.Is, x.Pattern.Pos(), func() { p.expr1(keepProduct(x.Pattern), prec+1, depth+1) })
}

// keyword prints word, an operator that is at pos, and with operand what is after it, at next.
// The line break between them stays, as in binaryExpr.
func (p *printer) keyword(word string, pos, next token.Pos, operand func()) {
	line, nextLine := p.pos.Line, p.lineFor(next)
	p.setPos(pos)
	p.print(word)
	if line != nextLine && line > 0 && nextLine > 0 && p.linebreak(nextLine, 1, indent, true) > 0 {
		operand()
		p.print(unindent)
		return
	}
	p.print(blank)
	operand()
}

// A productPattern is the pattern ((a * b)), a product of constants: with only one pair of
// parentheses, it would be the variable a with the type *b.
type productPattern struct{ *ast.ParenExpr }

// keepProduct returns the only pattern of an arm or of is, so that it is printed with the
// parentheses that it needs. The printer leaves one pair of those that are together.
func keepProduct(x ast.Expr) ast.Expr {
	paren, ok := x.(*ast.ParenExpr)
	if !ok {
		return x
	}
	inner, ok := paren.X.(*ast.ParenExpr)
	for ok {
		paren = inner
		inner, ok = paren.X.(*ast.ParenExpr)
	}
	if product, ok := paren.X.(*ast.BinaryExpr); !ok || product.Op != token.MUL || paren == x {
		return x
	} else if _, ok := product.X.(*ast.Ident); !ok {
		return x
	}
	return productPattern{paren}
}

// productPattern prints ((a * b)).
func (p *printer) productPattern(x productPattern, depth int) {
	p.print(token.LPAREN)
	p.expr0(x.ParenExpr, depth)
	p.print(token.RPAREN)
}

// inExpr prints x in Y, as a comparison.
func (p *printer) inExpr(x *ast.InExpr, prec1, depth int) {
	const prec = 3
	if prec < prec1 {
		// As in binaryExpr, the parser inserts an ast.ParenExpr.
		p.print(token.LPAREN)
		p.expr0(x, reduceDepth(depth))
		p.print(token.RPAREN)
		return
	}
	p.expr1(x.X, prec, depth+1)
	p.print(blank)
	p.keyword("in", x.In, x.Y.Pos(), func() { p.expr1(x.Y, prec+1, depth+1) })
}

// tupleExpr prints the values of a match expression on several, or the patterns
// for them, as the arguments of a call.
func (p *printer) tupleExpr(x *ast.TupleExpr, depth int) {
	if len(x.Elts) > 1 {
		depth++
	}
	p.setPos(x.Lparen)
	p.print(token.LPAREN)
	p.exprList(x.Lparen, x.Elts, depth, commaTerm, x.Rparen, false)
	p.setPos(x.Rparen)
	p.print(token.RPAREN)
}

// patternsOf returns the patterns of an arm, to print them.
func patternsOf(a *ast.Arm) []ast.Expr {
	if len(a.Patterns) == 1 {
		return []ast.Expr{keepProduct(a.Patterns[0])}
	}
	list := make([]ast.Expr, len(a.Patterns))
	for i, x := range a.Patterns {
		list[i] = keepPointerVars(x)
		if paren, ok := x.(*ast.ParenExpr); ok {
			if v := pointerVar(paren.X); v != nil {
				list[i] = &ast.ParenExpr{Lparen: paren.Lparen, X: v, Rparen: paren.Rparen}
			}
		}
	}
	return list
}

// keepPointerVars returns x, a pattern of an arm with several, so that the variables in it with the type
// of a pointer are printed as such: the parser takes e *E there for a product.
func keepPointerVars(x ast.Expr) ast.Expr {
	call, ok := x.(*ast.CallExpr)
	if !ok {
		return x
	}
	var args []ast.Expr
	for i, arg := range call.Args {
		kept := keepPointerVars(arg)
		if v := pointerVar(arg); v != nil {
			kept = v
		}
		if kept != arg && args == nil {
			args = slices.Clone(call.Args)
		}
		if args != nil {
			args[i] = kept
		}
	}
	if args == nil {
		return x
	}
	kept := *call
	kept.Args = args
	return &kept
}

// pointerVar returns the variable with its type that x, a product for the parser, is if it is written as
// one, with a blank only before the "*", or nil. Only the type checker knows what it is, and that is how
// the format leaves them.
func pointerVar(x ast.Expr) *ast.PatternVar {
	b, ok := x.(*ast.BinaryExpr)
	if !ok || b.Op != token.MUL || b.OpPos+1 != b.Y.Pos() {
		return nil
	}
	name, ok := b.X.(*ast.Ident)
	if !ok || name.End() >= b.OpPos {
		return nil
	}
	switch b.Y.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.StarExpr,
		*ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.StructType:
		return &ast.PatternVar{Name: name, Type: &ast.StarExpr{Star: b.OpPos, X: b.Y}}
	}
	return nil
}

// headSize returns the size of what an arm has before its arrow.
func (p *printer) headSize(a *ast.Arm) int {
	size := 0
	for i, x := range patternsOf(a) {
		if i > 0 {
			size += len(", ")
		}
		size += p.nodeSize(x, 100)
	}
	if a.Guard != nil {
		size += len(" if ") + p.nodeSize(stripParens(a.Guard), 100)
	}
	return size
}

// isOneLine reports whether the arm is printed on one line. In the source, it can have lines that
// the format joins, as in p.T[
// int].V => 1.
func (p *printer) isOneLine(a *ast.Arm) bool {
	if p.headSize(a) > 100 {
		return false
	}
	patterns := patternsOf(a)
	for i, x := range patterns {
		if i > 0 && p.lineFor(patterns[i-1].End()) < p.lineFor(x.Pos()) {
			return false
		}
	}
	if p.lineFor(a.Pos()) != p.lineFor(a.Arrow) && p.hasLongComment(a.Pos(), a.Arrow) {
		return false
	}
	if s := a.Stmt(); s != nil {
		return p.lineFor(s.Pos()) == p.lineFor(a.Arrow) && p.fits(s)
	}
	if a.Body != nil {
		return p.headSize(a)+len(" =>")+p.bodySize(a.Body, 100) <= 100
	}
	return p.lineFor(a.X.Pos()) == p.lineFor(a.Arrow) && p.fits(a.X)
}

// arm prints an arm of a match expression. sep is the space before the arrow.
func (p *printer) arm(a *ast.Arm, sep whiteSpace) {
	p.exprList(a.Pos(), patternsOf(a), 1, 0, a.Arrow, false)
	if a.Guard != nil {
		p.print(blank)
		p.setPos(a.If)
		p.print(token.IF, blank)
		p.expr(stripParens(a.Guard))
	}
	p.print(sep)
	p.setPos(a.Arrow)
	p.print(arrow{})
	if s := a.Stmt(); s != nil {
		p.print(blank)
		line := p.lineFor(s.Pos())
		isBelow := p.lineFor(a.Arrow) < line && p.linebreak(line, 0, indent, true) > 0
		p.stmt(s, false)
		if isBelow {
			p.print(unindent)
		}
		return
	}
	if a.Body != nil {
		p.funcBody(p.headSize(a)+len(" =>"), blank, a.Body)
		return
	}
	p.print(blank)
	p.exprList(a.Arrow, []ast.Expr{a.X}, 1, 0, token.NoPos, false)
}

// goFor prints a loop that runs its body for all the elements at the same time. The body stays on
// one line if it is in the source, as that of a function literal or a branch of an if expression.
func (p *printer) goFor(x *ast.GoForExpr) {
	p.setPos(x.Go)
	p.print("go")
	from := p.out.Column - len("go")
	if x.Limit != nil {
		p.setPos(x.Lparen)
		p.print(token.LPAREN)
		p.expr(stripParensAlways(x.Limit))
		p.setPos(x.Rparen)
		p.print(token.RPAREN)
	}
	p.print(blank)
	p.setPos(x.For)
	p.print(token.FOR, blank)
	if x.Key != nil {
		p.expr(x.Key)
		if x.Value != nil {
			p.setPos(x.Value.Pos()) // see RangeStmt
			p.print(token.COMMA, blank)
			p.expr(x.Value)
		}
		p.print(blank)
		p.setPos(x.TokPos)
		p.print(x.Tok, blank)
	}
	p.setPos(x.Range)
	p.print(token.RANGE, blank)
	p.expr(stripParensOf(x.X, isTypeOrInstance))
	if x.Body.Body != nil {
		p.funcBody(p.distanceFrom(x.Go, from), blank, x.Body.Body)
		return
	}
	// save/restore composite literal nesting level
	defer func(level int) { p.level = level }(p.level)
	p.level = 0
	p.print(blank)
	p.branch(&ast.Branch{Lbrace: x.Lbrace, X: x.Body.X, Rbrace: x.Rbrace}, p.lineFor(x.Lbrace) == p.lineFor(x.Rbrace) && p.fits(x.Body.X))
}

// lambda prints a lambda. Its block is that of a function literal.
func (p *printer) lambda(x *ast.LambdaExpr) {
	if x.Results != nil {
		p.signature(&ast.FuncType{Params: x.Params, Results: x.Results})
	} else if x.Params.Opening.IsValid() {
		params := x.Params
		if len(params.List) > 0 && params.List[0].Type == nil {
			// The names are printed as types without names.
			params = &ast.FieldList{Opening: params.Opening, Closing: params.Closing}
			for _, f := range x.Params.List {
				for _, name := range f.Names {
					params.List = append(params.List, &ast.Field{Type: name})
				}
			}
		}
		p.parameters(params, funcParam)
	} else {
		p.expr(x.Params.List[0].Names[0])
	}
	p.print(blank)
	p.setPos(x.Arrow)
	p.print(arrow{})
	if x.Body != nil {
		header := p.nodeSize(&ast.LambdaExpr{Params: x.Params, Results: x.Results, Arrow: x.Arrow, X: ast.NewIdent("_")}, 100)
		p.funcBody(header-len(" _"), blank, x.Body)
		return
	}
	p.print(blank)
	p.exprList(x.Arrow, []ast.Expr{x.X}, 1, 0, token.NoPos, false)
}

// patternVar prints a variable of a pattern with its type.
func (p *printer) patternVar(x *ast.PatternVar) {
	p.expr(x.Name)
	p.print(blank)
	p.expr(stripParensAlways(x.Type))
}

// listPattern prints a pattern for a slice, as the elements of a composite literal.
func (p *printer) listPattern(x *ast.ListPattern) {
	p.setPos(x.Lbrack)
	p.print(token.LBRACK)
	p.exprList(x.Lbrack, x.Elts, 1, commaTerm, x.Rbrack, false)
	p.setPos(x.Rbrack)
	p.print(token.RBRACK)
}

// restPattern prints the "..." of a pattern for a slice.
func (p *printer) restPattern(x *ast.RestPattern) {
	p.setPos(x.Dots)
	p.print(token.ELLIPSIS)
	if x.Name != nil {
		p.expr(x.Name)
	}
	if x.Type != nil {
		p.print(blank)
		p.expr(stripParensAlways(x.Type))
	}
}

// arrow is the token "=>", for which go/token has no token.
type arrow struct{}

// enumDecl prints the declaration of an enum: on one line if it is on one line
// in the source, otherwise with each variant on a line of its own. Its attributes have
// their own line.
func (p *printer) enumDecl(d *ast.EnumDecl) {
	p.setComment(d.Doc)
	if d.Attrs != nil {
		p.attributes(d.Attrs)
		p.print(formfeed)
	}
	p.setPos(d.Enum)
	p.print("enum", blank)
	p.expr(d.Name)
	if d.TypeParams != nil {
		p.parameters(d.TypeParams, typeTParam)
	}
	if d.Type != nil {
		p.print(blank)
		p.expr(d.Type)
	}
	p.print(blank)
	p.setPos(d.Lbrace)
	p.print(token.LBRACE)

	if p.lineFor(d.Enum) == p.lineFor(d.Rbrace) {
		sep := token.COMMA
		if d.HasData() {
			sep = token.SEMICOLON
		}
		for i, v := range d.Variants {
			if i > 0 {
				p.print(sep)
			}
			p.print(blank)
			p.variant(v, blank)
		}
		p.print(blank, noExtraLinebreak)
		p.setPos(d.Rbrace)
		p.print(token.RBRACE, noExtraLinebreak)
		return
	}

	p.print(indent, formfeed)
	hasAttrs := slices.ContainsFunc(d.Variants, func(v *ast.Variant) bool { return v.Attrs != nil })
	var line int
	for i, v := range d.Variants {
		if i > 0 {
			p.linebreak(p.lineFor(v.Pos()), 1, ignore, p.linesFrom(line) > 0)
		}
		p.setComment(v.Doc)
		p.recordLine(&line)
		p.variant(v, vtab)
		next := d.Rbrace
		if i+1 < len(d.Variants) {
			next = d.Variants[i+1].Pos()
		}
		if v.Comment != nil || p.hasLineComment(v.End(), next) {
			if v.Value == nil && v.Attrs == nil {
				p.print(vtab)
			}
			if hasAttrs && v.Attrs == nil {
				p.print(vtab)
			}
			p.print(vtab)
			p.setComment(v.Comment)
		}
	}
	p.print(unindent, formfeed)
	p.setPos(d.Rbrace)
	p.print(token.RBRACE)
}

// hasLineComment reports whether the next comment is between from and to, in the line of the
// first: it will be in the column of the line comments, also if it is before a separator.
func (p *printer) hasLineComment(from, to token.Pos) bool {
	c := p.comment
	return c != nil && from <= c.Pos() && c.End() <= to && p.lineFor(c.Pos()) == p.lineFor(from)
}

// hasAttributes reports whether d is an enum or a type with attributes, which come before it as
// its documentation.
func hasAttributes(d ast.Decl) bool {
	switch d := d.(type) {
	case *ast.EnumDecl:
		return d.Attrs != nil
	case *ast.GenDecl:
		return d.Attrs != nil
	}
	return false
}

// variant prints a variant of an enum, without its comments. sep is the space
// before the "=" and before the attributes, which are aligned if each variant is on
// its line.
func (p *printer) variant(v *ast.Variant, sep whiteSpace) {
	p.setPos(v.Pos())
	p.expr(v.Name)
	if v.Params != nil {
		p.parameters(v.Params, funcParam)
	}
	if v.Value != nil {
		p.print(sep)
		p.setPos(v.Assign)
		p.print(token.ASSIGN, blank)
		p.expr(v.Value)
	}
	if v.Attrs != nil {
		if v.Value == nil && sep == vtab {
			p.print(sep)
		}
		p.print(sep)
		p.attributes(v.Attrs)
	}
}

// withoutCR returns the text of x without the carriage returns that mean nothing
// in it, as gofmt does with a literal between back quotes. An interpreted literal
// in a value has them in its own value.
func withoutCR(x *ast.StringExpr) string {
	if !x.IsRaw() || !strings.Contains(x.Text, "\r") {
		return x.Text
	}
	var b strings.Builder
	in := literalsIn(x, nil)
	for i := range len(x.Text) {
		if x.Text[i] != '\r' || in.at(x.Dollar+token.Pos(i)).interpreted {
			b.WriteByte(x.Text[i])
		}
	}
	return b.String()
}

// blockWithIndent returns the source of b, the block of x, for all its lines to begin with n tabs
// in the place of the indentation that is not in its text, which stays the same. The code of a
// value moves with the text.
func blockWithIndent(x ast.Expr, b *ast.Block, n int) string {
	tabs := strings.Repeat("\t", n)
	var out strings.Builder
	in := literalsIn(x, b)
	out.WriteString(b.Source[:strings.IndexByte(b.Source, '"')] + "\"\"\"\n")
	for i, line := range b.Lines {
		end := b.Close
		if i+1 < len(b.Lines) {
			end = b.Lines[i+1].Start
		}
		if line.Text < b.Close && strings.Trim(b.Source[line.Text:end], "\r\n") == "" {
			out.WriteByte('\n')
			continue
		}
		out.WriteString(tabs)
		for off := line.Text; off < end; off++ {
			c := b.Source[off]
			if c == '\r' && !in.at(x.Pos()+token.Pos(off)).interpreted {
				continue
			}
			out.WriteByte(c)
			if next := off + 1; c == '\n' && next < end && strings.HasPrefix(b.Source[next:], b.Indent) && !in.at(x.Pos()+token.Pos(next)).stays {
				out.WriteString(tabs)
				off += len(b.Indent)
			}
		}
	}
	return out.String() + b.Source[b.Close:]
}

// literals tells, for each place of a literal, what is of the innermost one around it. Someone
// asks for the places in their order.
type literals struct {
	parts []literalPart // in the order of the source
	next  int           // the first one that is after the last place
}

// A literalPart is a part of the source where it does not change.
type literalPart struct {
	from        token.Pos
	interpreted bool // the literal is not between back quotes
	stays       bool // a line that begins there cannot move, since it is the text of the literal
}

func (l *literals) at(pos token.Pos) literalPart {
	for l.next < len(l.parts) && l.parts[l.next].from <= pos {
		l.next++
	}
	if l.next == 0 {
		return literalPart{}
	}
	return l.parts[l.next-1]
}

// literalsIn returns the literals in x, which is one. The text of those between """ that have the
// indentation of the block b, or more, moves with it.
func literalsIn(x ast.Expr, b *ast.Block) *literals {
	l := new(literals)
	stays := func(other *ast.Block) bool {
		return other == nil || b == nil || !strings.HasPrefix(other.Indent, b.Indent)
	}
	add := func(from token.Pos, p literalPart) {
		p.from = from
		l.parts = append(l.parts, p)
	}
	var visit func(e ast.Expr, outer literalPart)
	inside := func(e ast.Expr, outer literalPart) {
		ast.Inspect(e, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit, *ast.StringExpr:
				visit(n.(ast.Expr), outer)
				return false
			}
			return true
		})
	}
	visit = func(e ast.Expr, outer literalPart) {
		switch e := e.(type) {
		case *ast.BasicLit:
			add(e.Pos()+1, literalPart{interpreted: e.Value[0] != '`' && e.Block == nil, stays: stays(e.Block)})
		case *ast.StringExpr:
			own := literalPart{interpreted: !e.IsRaw(), stays: stays(e.Block)}
			add(e.Pos()+1, own)
			for _, v := range e.Values {
				code := literalPart{interpreted: own.interpreted}
				add(v.Lbrace+1, code)
				inside(v.X, code)
				if v.Rbrace.IsValid() {
					add(v.Rbrace+1, own)
				}
			}
		}
		add(e.End(), outer)
	}
	visit(x, literalPart{})
	return l
}

// isTypeOrInstance is isTypeName, also for a generic type with its type arguments, such as
// T[int]: match (T[int]{}) { needs its parentheses as match (T{}) {.
func isTypeOrInstance(x ast.Expr) bool {
	switch t := x.(type) {
	case *ast.IndexExpr:
		return isTypeName(t.X)
	case *ast.IndexListExpr:
		return isTypeName(t.X)
	}
	return isTypeName(x)
}

// isStructPattern reports whether x, a pattern after "is", is one for a struct.
func isStructPattern(x ast.Expr) bool {
	lit, ok := x.(*ast.CompositeLit)
	if !ok {
		return false
	}
	_, isPointer := lit.Type.(*ast.StarExpr)
	return isPointer || isTypeOrInstance(lit.Type)
}

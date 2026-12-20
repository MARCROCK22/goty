package transpile

import (
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Conditions with "in". What asks for a value of a list is a comparison with each of them:
//
//	role in ["admin", "owner"]
//
//	role == "admin" || role == "owner"
//
// What asks for a key of a map is in the header of an if statement if it can, as the type
// assertions of "is":
//
//	if name in ages { a() }
//
//	if _, ok := ages[name]; ok { a() }
//
// What asks for an element of a slice or an array is a call:
//
//	id in ids
//
//	slices.Contains(ids, id)
//
// The left operand runs once, before the rest. If it does more than read variables, it goes
// into a variable.

// adviceForIn says what to do when the type of the left operand of "in" has no name.
const adviceForIn = "use =="

// inMap reports whether e asks for a key of a map.
func (l *lowerer) inMap(e *ast.InExpr) bool {
	_, isMap := l.valuesOf(e).(*types.Map)
	return isMap
}

// valuesOf returns the type under that of the right operand of e: that of a map, a slice, an
// array or a pointer to an array. It returns nil if it is a list, or there is an error in it.
func (l *lowerer) valuesOf(e *ast.InExpr) types.Type {
	if _, isList := e.Y.(*ast.ListExpr); isList {
		return nil
	}
	_, under := types.Elements(l.needTypes().TypeOf(e.Y))
	return under
}

// markIns records the conditions in l.ins, as mark does. It is for when all the names that
// the file declares are known. Those that are inside others come later.
func (l *lowerer) markIns() {
	for _, stack := range slices.Backward(l.ins) {
		l.markAs(stack, l.mode != reference && l.inMoves(stack[len(stack)-1].(*ast.InExpr)))
	}
}

// inMoves reports whether the code for e needs statements before it, besides those of its
// operands.
func (l *lowerer) inMoves(e *ast.InExpr) bool {
	if list, ok := e.Y.(*ast.ListExpr); ok {
		return l.keepsLeft(e, list)
	}
	return l.inMap(e) || l.isLeftEarly(e) || l.copiesArray(e)
}

// keepsLeft reports whether the left operand of e has to be in a variable, since the code
// for e, with the values of list, has it more than once.
func (l *lowerer) keepsLeft(e *ast.InExpr, list *ast.ListExpr) bool {
	if l.mode == Editor || len(list.Elts) == 0 {
		return false
	}
	isTwice := len(list.Elts) > 1
	if isTwice && l.runs(e.X) || shiftsConstant(l.types.Info, e.X) {
		return true
	}
	return (isTwice || l.hoists[list.Elts[0]]) && slices.ContainsFunc(list.Elts, l.canChange) && !l.isSame(e.X, l.callsChange())
}

// isLeftEarly reports whether the left operand of e must run in statements before it,
// since the code has it after the right one.
func (l *lowerer) isLeftEarly(e *ast.InExpr) bool {
	return l.mode != Editor && l.ordered(e.X) && (l.ordered(e.Y) || l.canChange(e.X) && !l.isSame(e.Y, l.callsChange()))
}

// copiesArray reports whether the right operand of e is an array without an address, that
// cannot be sliced.
func (l *lowerer) copiesArray(e *ast.InExpr) bool {
	_, isArray := l.valuesOf(e).(*types.Array)
	return isArray && !l.types.Info.Types[e.Y].Addressable()
}

// inExpr returns the code for e. It writes the statements that must run before.
func (l *lowerer) inExpr(e *ast.InExpr) code {
	if l.mode == reference || l.closures && l.inMoves(e) {
		return l.closure(e)
	}
	list, isList := e.Y.(*ast.ListExpr)
	switch {
	case isList:
		c, n := l.inList(e, list)
		if n > 1 && l.around[e] > orPrec || n == 1 && l.around[e] >= comparisonPrec {
			c = slices.Concat(gen("(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
		}
		return c
	case l.inMap(e):
		return l.asked(e)
	}
	return l.inElements(e)
}

// The precedences of the operators of Go that matter here.
const (
	orPrec         = 1
	comparisonPrec = 3
)

// isOr reports whether the code for e is an || operation, if it is not in a variable.
func isOr(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.BinaryExpr:
		return e.Op == token.LOR
	case *ast.InExpr:
		list, ok := e.Y.(*ast.ListExpr)
		return ok && len(list.Elts) > 1
	}
	return false
}

// precAround returns the precedence of the operation that has the last node of stack as an
// operand, or 0 if there is none or its code is in parentheses.
func precAround(stack []ast.Node) int {
	switch n := stack[len(stack)-2].(type) {
	case *ast.BinaryExpr:
		return n.Op.Precedence()
	case *ast.IsExpr, *ast.InExpr, *ast.ListExpr:
		return comparisonPrec
	}
	return 0
}

// inList returns the code for e, with the values of list, and how many comparisons it has,
// or 0 if it is a variable.
func (l *lowerer) inList(e *ast.InExpr, list *ast.ListExpr) (c code, n int) {
	x := l.expr(e.X)
	if l.keepsLeft(e, list) && !isName(x) {
		x = l.keep(e.X, x, "in", adviceForIn)
	}
	// equal returns the code for another comparison of x, with y. In the code for the compiler,
	// it is in the line of y, where a debugger stops.
	equal := func(y ast.Expr) code {
		at := y.Pos()
		again := l.leftOf(e.X, x.repeat(), y)
		if l.mode == Build {
			again = gen(l.text(again), l.offset(at))
		}
		return append(again, gen(" == ", l.offset(at))...)
	}
	name := ""                             // of the variable for the comparisons, if it has one
	pos, end := list.Lbrack+1, list.Rbrack // of what comes next
	if !end.IsValid() {
		end = list.End()
	}
	for i, y := range list.Elts {
		if i > 0 && l.hoists[y] && !l.closures {
			// The statements for y only run if the value is none of those before.
			if name == "" {
				name = l.startIn(e, c)
			} else {
				l.gen(name+" = ", pos)
				l.add(c)
				l.gen(" }; ", pos)
			}
			l.gen("if !"+name+" { ", y.Pos())
			if l.mode == Plain {
				l.looseComments(pos, y.Pos())
			}
			c, n = nil, 0
		}
		value := l.inHeader(y, l.inComparison(y, l.expr(y)))
		switch {
		case i == 0:
			c = slices.Concat(l.leftOf(e.X, x, y), l.source(e.X.End(), e.In), gen("==", l.offset(e.In)), l.source(e.In+token.Pos(len("in")), list.Lbrack))
			if l.mode == Plain {
				c = append(c, l.inlineComments(pos, y.Pos())...)
			} else if l.mode == Editor {
				c = append(c, l.source(pos, y.Pos())...)
			}
		case n == 0:
			c = equal(y)
		default:
			c = slices.Concat(c, l.or(pos, y.Pos()), equal(y))
			value = l.afterBlanks(y, value)
		}
		c = append(c, value...)
		n++
		pos = y.End()
	}
	switch l.mode {
	case Plain:
		c = append(c, l.inlineComments(pos, end)...)
	case Editor:
		c, n = l.unfinishedList(l.inComparison(e.X, x), c, n, pos, end)
	}
	if name == "" {
		return c, n
	}
	l.gen(name+" = ", pos)
	l.add(c)
	l.gen(" }; ", end)
	return l.ref(name, e), 0
}

// leftOf returns x, the code for e, the left operand of an "in", as that of its comparison with
// y, a value of the list. Go would give the default type to an untyped one if y is an interface,
// instead of the one that e has.
func (l *lowerer) leftOf(e ast.Expr, x code, y ast.Expr) code {
	info := l.types.Info
	t, typ := info.TypeOf(y), info.TypeOf(e)
	if isName(x) || t == nil || typ == nil || isTypeParam(t) || !types.IsInterface(t) {
		return l.inComparison(e, x)
	}
	if untyped := l.untyped(e); untyped == nil || types.Identical(types.Default(untyped), typ) {
		return l.inComparison(e, x)
	}
	return l.conversion(e, x, typ, "cannot name the type of this operand of in", adviceForIn)
}

// conversion returns c, the code for e, as a value of type typ. If that type cannot be in the
// code, it reports an error: see typeText.
func (l *lowerer) conversion(e ast.Expr, c code, typ types.Type, what, advice string) code {
	text, err := l.typeText(typ, e.Pos(), what, advice)
	if err != nil {
		l.problem(err)
	}
	if strings.HasPrefix(text, "*") || strings.HasPrefix(text, "<-") || strings.HasPrefix(text, "func") || strings.HasPrefix(text, "chan") {
		text = "(" + text + ")"
	}
	return slices.Concat(gen(text+"(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
}

// startIn writes the declaration of a variable for the value of e, with the one of c, and
// returns its name.
func (l *lowerer) startIn(e *ast.InExpr, c code) string {
	text, typ, _ := l.condType(e)
	name := l.newName()
	if types.Identical(typ, types.Typ[types.Bool]) {
		l.gen(name+" := ", e.Pos())
	} else {
		l.gen("var "+name+" "+text+" = ", e.Pos())
	}
	l.add(c)
	l.gen("; ", e.End())
	return name
}

// unfinishedList returns c, the code for the n comparisons of x with the values of a list, in
// an Editor translation, with one more if somebody can be about to write another value between
// from and to: after a comma, or if there is none.
func (l *lowerer) unfinishedList(x, c code, n int, from, to token.Pos) (code, int) {
	if n > 0 && !strings.Contains(string(l.Src[l.offset(from):l.offset(to)]), ",") {
		return c, n
	}
	if n > 0 {
		c = append(c, gen(" || ", l.offset(to))...)
	}
	c = slices.Concat(c, x.repeat(), gen(" ==", l.offset(to)))
	missing := &ast.BadExpr{From: to, To: to}
	// In parentheses, x is not the same expression for the checks of gopls.
	value := slices.Concat(mark(l.offset(to)), gen(" (", l.offset(to)), x.repeat(), gen(")", l.offset(to)))
	return append(c, l.afterBlanks(missing, value)...), n + 1
}

// inComparison returns c, the code for e, as an operand of a comparison.
func (l *lowerer) inComparison(e ast.Expr, c code) code {
	switch e := e.(type) {
	case *ast.BinaryExpr:
		if e.Op.Precedence() > comparisonPrec {
			return c
		}
	case *ast.IsExpr:
	default:
		return c
	}
	if isName(c) {
		return c
	}
	return slices.Concat(gen("(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
}

// or returns the code for the || between two comparisons, whose values have in the source
// what is between from and to: a comma, with comments and line breaks.
func (l *lowerer) or(from, to token.Pos) code {
	if l.mode != Plain {
		return gen(" || ", l.offset(to))
	}
	before, after, lines := l.commentsIn(from, to, false)
	if !lines {
		return slices.Concat(l.inline(before), gen(" || ", l.offset(to)), l.inline(after))
	}
	c := gen(" ||", l.offset(from))
	for i, list := range [][]comment{before, after} {
		newLine := false
		for _, s := range list {
			c = slices.Concat(c, gen(" ", l.offset(s.from)), l.source(s.from, s.to))
			if newLine = s.line; newLine {
				c = append(c, gen("\n", l.offset(s.to))...)
			}
		}
		if i == 0 && !newLine {
			c = append(c, gen("\n", l.offset(to))...)
		}
	}
	return append(c, gen(" ", l.offset(to))...)
}

// inlineComments returns the code for the comments between from and to, where there is
// nothing else but commas: see inline.
func (l *lowerer) inlineComments(from, to token.Pos) code { return l.inline(l.allComments(from, to)) }

// inline returns the code for the comments of list. None of them goes on to the end of the
// line, since the code after them has to be in it.
func (l *lowerer) inline(list []comment) code {
	var c code
	for _, s := range list {
		text := l.source(s.from, s.to)
		if s.line {
			inside := string(l.Src[l.offset(s.from)+len("//") : l.offset(s.to)])
			text = gen("/*"+strings.ReplaceAll(strings.TrimRight(inside, "\r"), "*/", "* /")+" */", l.offset(s.from))
		}
		c = slices.Concat(c, gen(" ", l.offset(s.from)), text, gen(" ", l.offset(s.to)))
	}
	return c
}

// inElements returns the code for e, whose right operand is a slice or an array. It writes the
// statements that must run before.
func (l *lowerer) inElements(e *ast.InExpr) code {
	x, y := l.inOperands(e)
	if _, isMissing := e.Y.(*ast.BadExpr); isMissing {
		y = l.afterBlanks(e.Y, y)
	}
	info := l.types.Info
	elem, under := types.Elements(info.TypeOf(e.Y))
	switch under.(type) {
	case *types.Array, *types.Pointer:
		if l.copiesArray(e) && !isName(y) {
			y = l.define(e.Y, y)
		}
		y = append(l.primary(e.Y, y), gen("[:]", l.offset(e.Y.End()))...)
	}
	// The types of the elements and of the value have to be the same for the function.
	if t := info.TypeOf(e.X); elem != nil && t != nil && !types.Identical(t, elem) && l.untyped(e.X) == nil && !info.Types[e.X].IsNil() {
		x = l.conversion(e.X, x, elem, "cannot name the type of what is in the right operand of this in", "use a loop")
	}
	c := slices.Concat(gen(l.stdPackage("slices", e.Pos())+".Contains(", l.offset(e.Pos())), y, gen(", ", l.offset(e.X.Pos())), x)
	if l.mode == Plain {
		c = slices.Concat(c, l.inlineComments(e.X.End(), e.In), l.inlineComments(e.In+token.Pos(len("in")), e.Y.Pos()))
	}
	c = append(c, gen(")", l.offset(e.End()))...)
	if l.isOtherBool(e) { // the function returns a bool
		text, _, _ := l.condType(e)
		c = slices.Concat(gen(text+"(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
	}
	return c
}

// inOperands returns the code for the operands of e, which is not a list: the left one runs
// first. It writes the statements that must run before.
func (l *lowerer) inOperands(e *ast.InExpr) (x, y code) {
	early := 0
	if l.isLeftEarly(e) {
		early = 1
	}
	values := l.valuesAfter([]ast.Expr{e.X, e.Y}, early)
	return values[0], values[1]
}

// keyIndex returns the code for the element of the map of e that its key has, in the header of
// a statement or in an assignment. It writes the statements that must run before.
func (l *lowerer) keyIndex(e *ast.InExpr) code {
	x, y := l.inOperands(e)
	return slices.Concat(l.inHeader(e.Y, l.primary(e.Y, y)), gen("[", l.offset(e.In)), x, gen("]", l.offset(e.X.End())))
}

// primary returns c, the code for e, for something to go after it: a dot or an index.
func (l *lowerer) primary(e ast.Expr, c code) code {
	switch e.(type) {
	case *ast.StarExpr, *ast.UnaryExpr, *ast.BinaryExpr, *ast.FuncLit, *ast.LambdaExpr,
		// A type where a value must be, in an Editor translation.
		*ast.ArrayType, *ast.ChanType, *ast.FuncType, *ast.MapType:
		if !isName(c) {
			return slices.Concat(gen("(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
		}
	}
	return c
}

// inReference writes what returns the value of e in a reference translation.
func (l *lowerer) inReference(e *ast.InExpr) {
	// hold returns the code for x in a variable, unless it is nil.
	hold := func(x ast.Expr) string {
		if l.types.Info.Types[x].IsNil() {
			return "nil"
		}
		c, typ, name := l.expr(x), l.typeOf(x), l.newName()
		l.gen("var "+name+" ", x.Pos())
		l.add(typ)
		l.gen(" = ", x.Pos())
		l.add(c)
		l.gen("; ", x.End())
		return name
	}
	at := e.End()
	x := hold(e.X)
	if list, ok := e.Y.(*ast.ListExpr); ok {
		for _, y := range list.Elts {
			l.gen("{ ", y.Pos())
			l.gen("if "+x+" == "+hold(y)+" { return true } }; ", y.End())
		}
		l.gen("return false", at)
		return
	}
	y := hold(e.Y)
	if l.inMap(e) {
		l.gen("_, ok := "+y+"["+x+"]; return ok", at)
		return
	}
	l.gen("for _, v := range "+y+" { if v == "+x+" { return true } }; return false", at)
}

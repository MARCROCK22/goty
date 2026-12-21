package transpile

import (
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Conditions with "in". What asks for a key of a map is in the header of an if statement if
// it can, as the type assertions of "is":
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

// inMap reports whether e asks for a key of a map.
func (l *lowerer) inMap(e *ast.InExpr) bool {
	_, isMap := l.valuesOf(e).(*types.Map)
	return isMap
}

// valuesOf returns the type under that of the right operand of e: that of a map, a slice, an
// array or a pointer to an array. It returns nil if there is an error in it.
func (l *lowerer) valuesOf(e *ast.InExpr) types.Type {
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
	return l.inMap(e) || l.isLeftEarly(e) || l.copiesArray(e)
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
	if l.inMap(e) {
		return l.asked(e)
	}
	return l.inElements(e)
}

// isOr reports whether the code for e is an || operation, if it is not in a variable.
func isOr(e ast.Expr) bool {
	b, ok := e.(*ast.BinaryExpr)
	return ok && b.Op == token.LOR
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

// inlineComments returns the code for the comments between from and to, where there is
// nothing else: see inline.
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
	if bad, isBad := e.Y.(*ast.BadExpr); isBad {
		if bad.From != bad.To { // a list, which is not Go: there is nothing in its place either
			y = l.rest(&ast.BadExpr{From: bad.From, To: bad.From})
		}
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
	if t := info.TypeOf(e.X); elem != nil && t != nil && !types.Identical(types.Default(t), elem) && (l.untyped(e.X) == nil || hasConditions(e.X)) && !info.Types[e.X].IsNil() {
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

// hasConditions reports whether e has an "in" or an "is": if it is untyped, its code can be a
// bool all the same, a call or a variable.
func hasConditions(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n.(type) {
		case *ast.InExpr, *ast.IsExpr:
			found = true
		}
		return !found
	})
	return found
}

// inOperands returns the code for the operands of e: the left one runs first. It writes the statements that must run before.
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
	y := hold(e.Y)
	if l.inMap(e) {
		l.gen("_, ok := "+y+"["+x+"]; return ok", at)
		return
	}
	l.gen("for _, v := range "+y+" { if v == "+x+" { return true } }; return false", at)
}

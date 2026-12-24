package transpile

import (
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// expr returns the code for e. It writes the statements that must run before.
func (l *lowerer) expr(e ast.Expr) code {
	if c, ok := l.evaluated[e]; ok {
		return c
	}
	if !l.changes[e] {
		return append(l.source(e.Pos(), e.End()), l.rest(e)...)
	}
	if l.isVariant(e) {
		return l.variant(e, l.values(variantData(e)))
	}
	if points := l.chainOf(e); points != nil {
		if l.closures || l.mode == reference {
			return l.closure(e)
		}
		return l.chainExpr(e, points)
	}
	switch e := e.(type) {
	case *ast.IfExpr, *ast.MatchExpr, *ast.CoalesceExpr:
		if l.closures || l.mode == reference {
			return l.closure(e)
		}
		return l.branchTemp(e)
	case *ast.TryExpr:
		if l.isNilSafe(e) {
			if c, ok := l.points[e]; ok {
				return c
			}
			return l.expr(e.X) // in a type, in an Editor translation
		}
		if l.closures || l.mode == reference {
			return l.closure(e)
		}
		return l.tryExpr(e)
	case *ast.GoExpr:
		if l.closures || l.mode == reference {
			return l.closure(e)
		}
		return l.goExpr(e)
	case *ast.GoForExpr:
		if l.closures || l.mode == reference {
			return l.closure(e)
		}
		return l.goForExpr(e, nil)
	case *ast.FuncLit:
		return l.capture(func() {
			fn := l.newFunction(e.Type, e.Body)
			l.add(l.results(fn, e.Pos(), e.Body.Pos()))
			l.body(fn, e.Body)
		})
	case *ast.LambdaExpr:
		return l.lambda(e)
	case *ast.StringExpr:
		return l.stringExpr(e)
	case *ast.IsExpr:
		if l.isComparison(e) {
			return l.comparison(e, l.expr(e.X), token.EQL)
		}
		if l.closures || l.mode == reference {
			return l.closure(e)
		}
		return l.asked(e)
	case *ast.InExpr:
		return l.inExpr(e)
	case *ast.CallExpr:
		if l.isReordered(e) || l.queries[e] != nil {
			return l.reorderedCall(e)
		}
		if f, ok := l.formats[e]; ok {
			return l.formatCall(e, f)
		}
	case *ast.ParenExpr:
		x := ast.Unparen(e)
		if l.chainOf(x) != nil {
			return l.withoutParens(e, l.expr)
		}
		switch x := x.(type) {
		case *ast.IfExpr, *ast.MatchExpr, *ast.CoalesceExpr, *ast.TryExpr, *ast.GoExpr, *ast.GoForExpr:
			return l.withoutParens(e, l.expr)
		case *ast.IsExpr, *ast.InExpr, *ast.BinaryExpr:
			if l.asserts(x) || l.binds(x) {
				return l.expr(x)
			}
			in, ok := x.(*ast.InExpr)
			drop := ok && l.mode == Plain && l.valuesOf(in) != nil && !l.isOtherBool(x) // it is a call
			if is, ok := x.(*ast.IsExpr); ok {
				drop = l.andFree[x] && isParts(is.Pattern) || // they are necessary in goty: see parseIs
					l.mode == Plain && l.callsStrings(is)
			}
			if drop && len(l.allComments(e.Pos(), x.Pos())) == 0 && len(l.allComments(x.End(), e.End())) == 0 {
				return l.expr(x)
			}
		}
	case *ast.BinaryExpr:
		if l.binds(e) {
			if l.closures || l.mode == reference {
				return l.closure(e)
			}
			return l.asked(e)
		}
		if isLogical(e) && l.hoists[e.Y] && !l.closures {
			return l.logical(e)
		}
	case *ast.ArrayType, *ast.StructType, *ast.FuncType, *ast.InterfaceType, *ast.MapType, *ast.ChanType:
		return l.source(e.Pos(), e.End()) // see inTypes
	}
	return l.literalInParens(e, l.operands(e.Pos(), e.End(), operandsOf(e)))
}

// withoutParens returns the code that write returns for e without its parentheses. The comments in them
// come after the statements that it needs before its value.
func (l *lowerer) withoutParens(e ast.Expr, write func(ast.Expr) code) code {
	before := len(*l.out)
	c := write(ast.Unparen(e))
	if len(*l.out) > before {
		l.keepComments(e, func() {})
	}
	return c
}

// rest returns what e lacks in an Editor translation: all of it, the operand after its
// operator, or the quotes at the end of a string. Without it, gopls would not understand the code that comes
// next.
func (l *lowerer) rest(e ast.Expr) code {
	if l.mode != Editor {
		return nil
	}
	switch e := e.(type) {
	case *ast.BadExpr:
		if e.Pos() == e.End() {
			at := l.offset(e.Pos())
			return append(mark(at), gen(" nil", at)...)
		}
	case *ast.BinaryExpr:
		return l.rest(e.Y)
	case *ast.StarExpr:
		return l.rest(e.X)
	case *ast.UnaryExpr:
		return l.rest(e.X)
	case *ast.BasicLit:
		if e.Kind != token.STRING && e.Kind != token.CHAR {
			break
		}
		text := e.Value
		quote := text[:1]
		if len(text) > 1 && strings.HasSuffix(text, quote) && (quote == "`" || !endsInEscape(text[1:len(text)-1])) {
			break
		}
		if quote != "`" && endsInEscape(text[1:]) {
			quote = `\` + quote
		}
		return gen(quote, l.offset(e.End()))
	}
	return nil
}

// endsInEscape reports whether text, in quotes, ends in a backslash that changes
// the meaning of what comes next.
func endsInEscape(text string) bool {
	return (len(text)-len(strings.TrimRight(text, `\`)))%2 == 1
}

// operands returns the code from from to to, in which the expressions of list
// are evaluated one after the other, with their code in their place. It writes
// the statements that must run before.
func (l *lowerer) operands(from, to token.Pos, list []ast.Expr) code {
	return l.operandsWith(from, to, list, func(_ int, c code) code { return c })
}

// operandsWith is operands with what change returns for the code of each expression.
func (l *lowerer) operandsWith(from, to token.Pos, list []ast.Expr, change func(i int, c code) code) code {
	var c code
	for i, v := range l.values(list) {
		c = append(c, l.source(from, list[i].Pos())...)
		c = append(c, change(i, v)...)
		from = list[i].End()
	}
	return append(c, l.source(from, to)...)
}

// values returns the code for each of the expressions of list, which are
// evaluated one after the other. It writes the statements that must run before.
func (l *lowerer) values(list []ast.Expr) []code { return l.valuesAfter(list, 0) }

// valuesAfter is values for a list whose first early expressions must run before the
// rest, in statements.
func (l *lowerer) valuesAfter(list []ast.Expr, early int) []code {
	return l.valuesWith(list, early, func(int, []code) {})
}

// valuesWith is valuesAfter, and calls after with the place of each expression of list once
// its code is in the ones that it returns.
func (l *lowerer) valuesWith(list []ast.Expr, early int, after func(i int, codes []code)) []code {
	last := early // the last one that moves something out
	if !l.closures {
		for i, e := range list {
			if l.hoists[e] {
				last = max(last, i)
			}
		}
	}
	// stays reports whether the expression i can be evaluated after those that move,
	// because it only calls built-in functions and nothing changes what they give.
	stays := func(i int) bool {
		rest := list[i+1:]
		if i >= early {
			rest = list[i+1 : last+1]
		}
		return !l.runs(list[i]) && !slices.ContainsFunc(rest, l.canChange)
	}
	codes := make([]code, len(list))
	for i, e := range list {
		if i < last && !stays(i) {
			codes[i] = l.evaluate(e)
		} else {
			codes[i] = l.expr(e)
		}
		after(i, codes)
	}
	return codes
}

// operandsOf returns the operands of e, in the order of their evaluation, which
// is that of the source.
func operandsOf(e ast.Expr) []ast.Expr {
	switch e := e.(type) {
	case *ast.BinaryExpr:
		return []ast.Expr{e.X, e.Y}
	case *ast.CallExpr:
		return append([]ast.Expr{e.Fun}, e.Args...)
	case *ast.CompositeLit:
		return e.Elts
	case *ast.IndexExpr:
		return []ast.Expr{e.X, e.Index}
	case *ast.IndexListExpr:
		return []ast.Expr{e.X}
	case *ast.KeyValueExpr:
		return []ast.Expr{e.Key, e.Value}
	case *ast.ParenExpr:
		return []ast.Expr{e.X}
	case *ast.SelectorExpr:
		return []ast.Expr{e.X}
	case *ast.SliceExpr:
		list := []ast.Expr{e.X}
		for _, x := range []ast.Expr{e.Low, e.High, e.Max} {
			if x != nil {
				list = append(list, x)
			}
		}
		return list
	case *ast.StarExpr:
		return []ast.Expr{e.X}
	case *ast.TypeAssertExpr:
		return []ast.Expr{e.X}
	case *ast.UnaryExpr:
		return []ast.Expr{e.X}
	}
	return nil
}

// evaluate returns the code for e, like expr, but when the statements it writes
// have run, everything in e that has a place in the order of evaluation has
// been evaluated: only variables are left to read.
func (l *lowerer) evaluate(e ast.Expr) code {
	if c, ok := l.evaluated[e]; ok {
		return c
	}
	if !l.ordered(e) {
		return l.expr(e)
	}
	if l.isVariant(e) {
		var data []code
		for _, x := range variantData(e) {
			data = append(data, l.evaluate(x))
		}
		return l.variant(e, data)
	}
	inOrder := func(x ast.Expr) code { // x has statements before, but for a call of a function in a reference translation
		c := l.expr(x)
		if l.mode == reference && !isName(c) {
			return l.defineTyped(x, l.typeOf(x), c)
		}
		return c
	}
	if l.chainOf(ast.Unparen(e)) != nil {
		return l.withoutParens(e, inOrder)
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.IfExpr, *ast.MatchExpr, *ast.CoalesceExpr, *ast.TryExpr, *ast.GoExpr, *ast.GoForExpr:
		return l.withoutParens(e, inOrder)
	case *ast.CallExpr:
		if l.isCall(x) {
			return l.define(x, l.expr(x))
		}
	case *ast.StringExpr:
		return l.define(x, l.expr(x))
	case *ast.UnaryExpr:
		if x.Op == token.ARROW {
			return l.define(x, l.expr(x))
		}
	case *ast.IsExpr:
		switch {
		case !l.isComparison(x):
			return inOrder(x)
		case isParts(x.Pattern): // something else can change them
			return l.define(x, l.expr(x))
		case x == e:
			return l.comparison(x, l.evaluate(x.X), token.EQL)
		}
		// Its parentheses are necessary: !(level is Low).
	case *ast.InExpr:
		if c := l.expr(x); isName(c) {
			return c
		} else {
			return l.defineTyped(x, l.typeOf(x), c)
		}
	case *ast.BinaryExpr:
		if l.binds(x) {
			return inOrder(x)
		}
		if isLogical(x) && l.ordered(x.Y) {
			if l.hoists[x.Y] {
				return l.logical(x)
			}
			return l.defineTyped(x, l.typeOf(x), l.expr(x)) // its operands can be of a type other than bool
		}
	}
	var c code
	pos := e.Pos()
	for _, x := range operandsOf(e) {
		c = append(c, l.source(pos, x.Pos())...)
		c = append(c, l.evaluate(x)...)
		pos = x.End()
	}
	return l.literalInParens(e, append(c, l.source(pos, e.End())...))
}

// literalInParens returns c, the code for e, with the parentheses that Go needs if e is a
// composite literal in the header of a statement, or its address.
func (l *lowerer) literalInParens(e ast.Expr, c code) code {
	if !l.inParens[e] {
		return c
	}
	return slices.Concat(gen("(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
}

// ordered reports whether there is something in e that has a place in the order
// of evaluation: a call, a receive operation or an expression of goty. A string
// with values inside is a call, and those of some types have methods that it
// calls.
func (l *lowerer) ordered(e ast.Expr) bool {
	return contains(e, func(e ast.Expr) bool {
		switch e := e.(type) {
		case *ast.CallExpr:
			return l.isCall(e)
		case *ast.InExpr: // in a slice, it is a call too
			return l.mode != Editor && !l.inMap(e) && l.valuesOf(e) != nil
		}
		return false
	})
}

// runs reports whether the evaluation of e does more than read variables.
func (l *lowerer) runs(e ast.Expr) bool {
	return contains(e, func(e ast.Expr) bool {
		call, ok := e.(*ast.CallExpr)
		return ok && !l.isPure(call)
	})
}

// contains reports whether there is a receive operation, an expression of goty or
// something for which isCall, which gets what has the form of a call and what has an "in", is
// true in e, but not in the functions that it has.
func contains(e ast.Expr, isCall func(ast.Expr) bool) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.IfExpr, *ast.MatchExpr, *ast.StringExpr, *ast.CoalesceExpr, *ast.TryExpr, *ast.GoExpr, *ast.GoForExpr:
			found = true
		case *ast.IsExpr: // its pattern has no calls
			found = found || contains(n.X, isCall)
			return false
		case *ast.CallExpr, *ast.InExpr:
			found = found || isCall(n.(ast.Expr))
		case *ast.UnaryExpr:
			found = found || n.Op == token.ARROW
		}
		return !found
	})
	return found
}

// isCall reports whether e, which has the form of a call, has a place in the order
// of evaluation. Besides those that are not pure, the built-in functions have it:
// what they return can depend on what runs before. For an editor it is the same.
func (l *lowerer) isCall(e *ast.CallExpr) bool {
	if !l.isPure(e) {
		return true
	}
	id, ok := ast.Unparen(e.Fun).(*ast.Ident)
	if !ok || !measures[id.Name] || l.declared[id.Name] || l.mode == Editor {
		return false
	}
	if l.types == nil && (id.Name == "len" || id.Name == "cap") {
		_, isLit := ast.Unparen(e.Args[0]).(*ast.BasicLit)
		return !isLit
	}
	return l.needTypes().Types[e].Value == nil // a constant has to stay where it is
}

// measures has the built-in functions without side effects that give a value that
// their operands have at that moment.
var measures = map[string]bool{
	"cap": true, "complex": true, "imag": true, "len": true, "max": true, "min": true, "real": true,
}

// isPure reports whether e, which has the form of a call, is a variant of an
// enum, a conversion or calls a built-in function that only computes something from its operands. The
// operands can still have calls. If that cannot be known without types, it is a
// call.
func (l *lowerer) isPure(e *ast.CallExpr) bool {
	if l.isVariant(e) {
		return true
	}
	fun := ast.Unparen(e.Fun)
	if l.types != nil {
		if tv, ok := l.types.Info.Types[fun]; ok && tv.IsType() {
			return true
		}
	}
	switch fun := fun.(type) {
	case *ast.ArrayType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.MapType, *ast.StructType:
		return true
	case *ast.Ident:
		return pure[fun.Name] && !l.declared[fun.Name]
	case *ast.SelectorExpr:
		x, ok := fun.X.(*ast.Ident)
		return ok && x.Name == "unsafe" && !l.declared["unsafe"]
	}
	return false
}

// pure has the predeclared types, and the built-in functions without side
// effects.
var pure = map[string]bool{
	"any": true, "bool": true, "byte": true, "complex128": true,
	"complex64": true, "error": true, "float32": true, "float64": true,
	"int": true, "int16": true, "int32": true, "int64": true, "int8": true,
	"rune": true, "string": true, "uint": true, "uint16": true,
	"uint32": true, "uint64": true, "uint8": true, "uintptr": true,

	"cap": true, "complex": true, "imag": true, "len": true, "make": true,
	"max": true, "min": true, "new": true, "real": true,
}

func isLogical(e *ast.BinaryExpr) bool { return e.Op == token.LAND || e.Op == token.LOR }

// If and match expressions.

// A sink is what to do with the value of an expression.
type sink struct {
	// use writes the statement that uses the value of the expression, whose code
	// it gets. It is called in each branch.
	use func(ast.Expr, code)
	// returns tells that the statement is a return statement or a panic.
	returns bool
	// typ is the type of the place where the value goes, or nil if it is not
	// known.
	typ types.Type
	// zeroed tells that the place is a variable that has its zero value.
	zeroed bool
	// lambda, if it is not nil, writes the statements for a value that is a lambda,
	// in place of use, and reports whether it could. It gets the lambda without its
	// parentheses and with them.
	lambda func(x *ast.LambdaExpr, value ast.Expr) bool
}

// branching returns e, without parentheses, if it is an expression that has its
// value in branches: an if or match expression, or one with "??". Otherwise it
// returns nil.
func branching(e ast.Expr) ast.Expr {
	if e, ok := ast.Unparen(e).(*ast.CoalesceExpr); ok {
		return e
	}
	return conditional(e)
}

// conditional returns e, without parentheses, if it is an if or match expression,
// whose type depends on where it is. Otherwise it returns nil.
func conditional(e ast.Expr) ast.Expr {
	switch e := ast.Unparen(e).(type) {
	case *ast.IfExpr, *ast.MatchExpr:
		return e
	}
	return nil
}

// branches writes the statement for e, for which see branching, with the
// statements that use its value in each branch.
func (l *lowerer) branches(e ast.Expr, to sink) {
	switch e := e.(type) {
	case *ast.CoalesceExpr:
		l.coalesce(e, to)
	case *ast.IfExpr:
		l.ifChain(e, to, false)
	case *ast.MatchExpr:
		l.match(e, to, false)
	}
}

// store is branches for any expression: it uses the value of others where it
// is.
func (l *lowerer) store(e ast.Expr, to sink) {
	if x := branching(e); x != nil {
		l.keepComments(e, func() { l.branches(x, to) })
		return
	}
	if x := ast.Unparen(e); l.storesChain(x, to) {
		l.keepComments(e, func() { l.storeChain(x, to) })
		return
	}
	if l.neverGoesOn(e) { // there is no value
		l.lastStmt(e)
		return
	}
	if x, ok := ast.Unparen(e).(*ast.LambdaExpr); ok && to.lambda != nil && to.lambda(x, e) {
		return
	}
	to.use(e, l.expr(e))
}

// branchTemp writes statements that store the value of e, for which see
// branching, in a new variable, and returns the code for the variable.
func (l *lowerer) branchTemp(e ast.Expr) code {
	typ := l.typeOf(e)
	name := l.newName()
	l.gen("var "+name+" ", e.Pos())
	l.add(typ)
	l.gen("; ", e.Pos())
	l.branches(e, sink{typ: l.placeOf(e), zeroed: true, use: func(v ast.Expr, c code) {
		l.gen(name+" = ", v.Pos())
		l.add(c)
	}})
	l.gen("; ", e.End())
	return l.ref(name, e)
}

// placeOf returns the type of a variable that holds the value of e, or nil if it
// is not known.
func (l *lowerer) placeOf(e ast.Expr) types.Type {
	if l.types == nil {
		return nil
	}
	t := l.types.Info.TypeOf(e)
	if t == nil || t == types.Typ[types.Invalid] {
		return nil
	}
	return types.Default(t)
}

// closure returns the code for e outside functions, where there are no
// statements: a call of a function literal.
func (l *lowerer) closure(e ast.Expr) code {
	switch e := e.(type) {
	case *ast.LambdaExpr, *ast.StringExpr: // in a type
		return l.expr(e)
	case *ast.TryExpr:
		if l.isNilSafe(e) { // and this one
			return l.expr(e)
		}
	}
	if points := l.chainOf(e); points != nil {
		return l.capture(func() {
			savedFn, savedClosures := l.fn, l.closures
			l.fn, l.closures = &function{results: 1}, false
			l.chainFunc(e, points)
			l.fn, l.closures = savedFn, savedClosures
		})
	}
	var typ code
	switch e := e.(type) {
	case *ast.TryExpr:
		typ = l.tryType(e)
	case *ast.GoExpr:
		groups, _ := l.goResults(e, false)
		typ = l.typeList(resultTypes(valueResults(groups)), e.Pos())
	case *ast.GoForExpr:
		typ = l.typeList(l.valuesOfExpr(e), e.Pos())
	default:
		typ = l.typeOf(e)
	}
	return l.capture(func() {
		savedFn, savedClosures := l.fn, l.closures
		l.fn, l.closures = &function{results: 1}, false
		l.gen("func() ", e.Pos())
		l.add(typ)
		l.gen(" { ", e.Pos())
		giveBack := func(v ast.Expr, c code) {
			l.gen("return ", v.Pos())
			l.add(c)
		}
		switch e := e.(type) {
		case *ast.IfExpr, *ast.MatchExpr, *ast.CoalesceExpr:
			if savedClosures {
				l.markAt(e.Pos())
			}
			l.branches(e, sink{use: giveBack, returns: true, typ: l.placeOf(e)})
		case *ast.IsExpr, *ast.BinaryExpr:
			giveBack(e, l.asked(e))
		case *ast.InExpr:
			if l.mode == reference {
				l.inReference(e)
			} else {
				giveBack(e, l.expr(e))
			}
		case *ast.TryExpr:
			if results, ok := l.tryResults(e); ok && len(results) == 0 {
				l.tryStmt(e)
			} else {
				giveBack(e, l.tryExpr(e))
			}
		case *ast.GoExpr:
			if groups, ok := l.goResults(e, false); ok && len(valueResults(groups)) == 0 {
				l.goStmt(e, nil)
			} else {
				giveBack(e, l.goExpr(e))
			}
		case *ast.GoForExpr:
			if savedClosures {
				l.markAt(e.Pos())
			}
			if len(l.valuesOfExpr(e)) == 0 {
				l.goForStmt(e, nil)
			} else {
				giveBack(e, l.goForExpr(e, nil))
			}
		}
		l.gen(" }()", e.End())
		l.fn, l.closures = savedFn, savedClosures
	})
}

// ifChain writes the if statement for e. inBlock tells whether the statement is
// alone in a block.
func (l *lowerer) ifChain(e *ast.IfExpr, to sink, inBlock bool) {
	next, chain := e.Else.(*ast.IfExpr)
	if chain && l.takesMore(next.Init, next.Cond, true, l.headerHoists(next.Init, next.Cond)) {
		chain = false
	}
	otherwise := func() {
		switch x := e.Else.(type) {
		case *ast.Branch:
			l.branch(x, to)
		case *ast.IfExpr:
			if !chain {
				l.gen("{ ", x.Pos())
				l.ifChain(x, to, true)
				l.gen(" }", x.End())
			} else {
				l.ifChain(x, to, false)
			}
		default: // it is missing
			l.fail(e)
		}
	}
	if l.testsIs(e.Cond, true) {
		then := func() {
			b := e.Then
			l.markAt(b.Lbrace + 1)
			l.comments(b.Lbrace+1, b.X.Pos())
			l.store(b.X, to)
			l.between(b.X.End(), max(b.X.End(), b.Rbrace))
		}
		c := &ifCode{pos: e.If, init: e.Init, cond: e.Cond, then: then, leaves: to.returns, otherwise: otherwise, chain: chain, from: e.Then.End(), to: e.Else.Pos()}
		if b, ok := e.Else.(*ast.Branch); ok && !l.hoists[b.X] {
			c.flat = func() {
				l.comments(b.Lbrace+1, b.X.Pos())
				l.store(b.X, to)
				l.between(b.X.End(), max(b.X.End(), b.Rbrace))
			}
		}
		l.ifHolds(c, inBlock)
		return
	}
	closing := l.ifHeader(e.If, e.Init, e.Cond, e.Then.Lbrace, inBlock)
	l.branch(e.Then, to)
	l.copy(e.Then.End(), e.Else.Pos())
	otherwise()
	l.gen(closing, e.End())
}

func (l *lowerer) branch(b *ast.Branch, to sink) {
	if l.lacks(b.Lbrace, '{') {
		l.gen("{", b.Lbrace)
	}
	l.copy(b.Lbrace, b.X.Pos())
	l.begins(b.X, false)
	l.store(b.X, to)
	l.copy(b.X.End(), b.End())
	if !b.Rbrace.IsValid() {
		l.gen("}", b.End())
	}
}

func (l *lowerer) headerHoists(init ast.Stmt, cond ast.Expr) bool {
	return init != nil && l.hoists[init] || l.hoists[cond]
}

// ifHeader writes the code of an if statement or expression up to its first
// brace, and the statements that must run before. It returns what to write
// after the if statement. inBlock tells whether the statement is alone in a
// block.
func (l *lowerer) ifHeader(pos token.Pos, init ast.Stmt, cond ast.Expr, lbrace token.Pos, inBlock bool) (closing string) {
	switch {
	case init == nil:
		c := l.cond(cond)
		l.copy(pos, cond.Pos())
		l.add(c)
	case !l.hoists[cond]:
		c := l.simpleStmt(init)
		l.copy(pos, init.Pos())
		l.add(c)
		l.copy(init.End(), cond.Pos())
		l.add(l.expr(cond))
	default:
		// What moves out of the condition can use the variables of init.
		if !inBlock {
			l.gen("{ ", pos)
			closing = " }"
		}
		l.stmt(init)
		l.gen("; ", init.End())
		c := l.cond(cond)
		l.copy(pos, init.Pos())
		l.add(c)
	}
	l.copy(cond.End(), lbrace)
	return closing
}

// cond returns the code for e, which is the condition of a statement or part of
// one, and so can have any boolean type. It writes the statements that must run
// before.
func (l *lowerer) cond(e ast.Expr) code { return l.condAfter(e, nil) }

// condAfter is cond for e after the conditions of before, which hold when it is
// evaluated: the first operands of && operations. go vet does not like a
// comparison twice in one of them, as in
//
//	u != nil && u.Admin && u != nil && u.Active
//
// for u?.Admin && u?.Active. So the code does not have what before already says,
// and it is empty if that is everything in e. An Editor translation has it, for gopls to
// know its names, but as nil != u.
func (l *lowerer) condAfter(e ast.Expr, before []ast.Expr) code {
	repeated := len(before) > 0 && slices.ContainsFunc(conjuncts(e), func(e ast.Expr) bool { return l.isRepeated(e, before) })
	if !l.hoists[e] && !repeated {
		return l.expr(e)
	}
	if l.isRepeated(e, before) {
		if x := ast.Unparen(e).(*ast.BinaryExpr); l.mode == Editor {
			return slices.Concat(l.expr(x.Y), gen(" "+x.Op.String()+" ", l.offset(x.OpPos)), l.expr(x.X))
		}
		return nil
	}
	if c, ok := l.inlineChain(e, before); ok {
		return c
	}
	if l.binds(e) {
		return l.expr(e)
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		c := l.condAfter(x.X, before)
		if isName(c) || len(c) == 0 {
			return c
		}
		return slices.Concat(l.source(x.Pos(), x.X.Pos()), c, l.source(x.X.End(), x.End()))
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			c := l.source(x.Pos(), x.X.Pos())
			if chain, ok := l.inlineChain(x.X, nil); ok {
				return slices.Concat(c, gen("(", l.offset(x.X.Pos())), chain, gen(")", l.offset(x.End())))
			}
			return append(c, l.cond(x.X)...)
		}
	case *ast.IfExpr, *ast.MatchExpr, *ast.CoalesceExpr:
		name := l.newName()
		text, typ, set := l.condType(x)
		l.gen("var "+name+" "+text+"; ", x.Pos())
		l.branches(x, sink{typ: typ, zeroed: true, use: func(v ast.Expr, c code) { set(name, v, c) }})
		l.gen("; ", x.End())
		return l.ref(name, x)
	case *ast.BinaryExpr:
		if !isLogical(x) {
			break
		}
		var after []ast.Expr
		if x.Op == token.LAND {
			after = append(slices.Clip(before), x.X)
		} else {
			before = nil
		}
		if l.hoists[x.Y] && !l.inlines(x.Y) {
			text, typ, set := l.condType(x)
			return l.logicalTemp(x, gen(text, l.offset(x.Pos())), typ, set)
		}
		if !l.isBool(x.Y) {
			l.needTypes() // the variables for x have its type
		}
		a := l.condAfter(x.X, before)
		b := l.condAfter(x.Y, after)
		if len(a) == 0 || len(b) == 0 {
			return append(a, b...)
		}
		return slices.Concat(a, l.source(x.X.End(), x.Y.Pos()), b)
	}
	return l.expr(e)
}

// isRepeated reports whether e compares with nil a variable that the conditions of
// before say that is not nil, because there is a "?." after it there.
func (l *lowerer) isRepeated(e ast.Expr, before []ast.Expr) bool {
	if l.types == nil || len(before) == 0 {
		return false
	}
	x := l.nilChecked(e)
	return x != nil && l.isChecked(x, before, true)
}

// condType returns the type of the variable for e, a condition, as code and by
// itself, and what sets that variable, which is false, to a value. It is bool if
// the types are not known.
func (l *lowerer) condType(e ast.Expr) (text string, typ types.Type, set func(name string, v ast.Expr, c code)) {
	if t := l.placeOf(e); t != nil && !types.Identical(t, types.Typ[types.Bool]) && (isTypeParam(t) || !types.IsInterface(t)) {
		if text, err := l.typeText(t, e.Pos(), "", ""); err == nil && text != "" {
			return text, t, func(name string, v ast.Expr, c code) {
				l.gen(name+" = ", v.Pos())
				l.add(c)
			}
		}
	}
	return l.builtin("bool", e.Pos()), types.Typ[types.Bool], l.setBool
}

// isName reports whether c is the name of a variable that the translation adds.
func isName(c code) bool { return len(c) == 1 && c[0].kind == generated }

// setBool writes a statement that sets the variable name, which is false, to
// the value of e, of any boolean type, whose code is c.
func (l *lowerer) setBool(name string, e ast.Expr, c code) {
	if l.isBool(e) {
		l.gen(name+" = ", e.Pos())
		l.add(c)
		return
	}
	l.gen("if ", e.Pos())
	l.add(l.inHeader(e, c))
	l.gen(" { "+name+" = "+l.builtin("true", e.End())+" }", e.End())
}

// inHeader returns c, the code for e, to write it before the brace of a
// statement, where a composite literal needs parentheses.
func (l *lowerer) inHeader(e ast.Expr, c code) code {
	if !isName(c) && endsInType(e) {
		return l.notType(e, c)
	}
	found := false
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.IfExpr, *ast.LambdaExpr, *ast.MatchExpr, *ast.StringExpr, *ast.CoalesceExpr, *ast.GoForExpr, *ast.ParenExpr:
			return false
		case *ast.IsExpr:
			ast.Inspect(n.X, visit)
			return false
		case *ast.InExpr: // its code has its own parentheses
			return false
		case *ast.TryExpr:
			// With an error, its code can be n.X: see unguarded and notTry.
			return n.Chain != nil && l.mode == Editor || l.notTries[n]
		case *ast.CallExpr:
			ast.Inspect(n.Fun, visit)
			return false
		case *ast.IndexExpr:
			ast.Inspect(n.X, visit)
			return false
		case *ast.CompositeLit:
			if n.InHeader { // its code has them
				return false
			}
			switch n.Type.(type) {
			case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr:
				found = true
			}
			return false
		}
		return !found
	}
	if !isName(c) {
		ast.Inspect(e, visit)
	}
	if !found {
		return c
	}
	return slices.Concat(gen("(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
}

// outOfHeader returns c, the code for e, for a place that is not the header of a statement: a
// composite literal needs no parentheses there.
func (l *lowerer) outOfHeader(e ast.Expr, c code) code {
	if l.inParens[e] && len(c) > 2 && c[0].text == "(" && c[len(c)-1].text == ")" {
		return c[1 : len(c)-1]
	}
	return c
}

// endsInType reports whether e, a value, ends in a type literal, as ([]T) or x == -struct{}.
// That is an error, since a type is not a value; but before the brace of a statement, Go
// would take that brace for the one of a composite literal or of a function literal, even
// if the type is in parentheses.
func endsInType(e ast.Expr) bool {
	for {
		switch x := ast.Unparen(e).(type) {
		case *ast.ArrayType, *ast.StructType, *ast.MapType, *ast.FuncType:
			return true
		case *ast.UnaryExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.BinaryExpr:
			e = x.Y
		default:
			return false
		}
	}
}

// notType returns c, the code for e, for which endsInType holds, in parentheses, so that a
// brace after it is that of a statement. Go ignores them around a type, so if e is one, it
// is compared with true in them: either way, the error is that the type is not a value.
func (l *lowerer) notType(e ast.Expr, c code) code {
	switch ast.Unparen(e).(type) {
	case *ast.ArrayType, *ast.StructType, *ast.MapType, *ast.FuncType:
		c = append(c, gen(" == "+l.builtin("true", e.End()), l.offset(e.End()))...)
	}
	return slices.Concat(gen("(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
}

// isBool reports whether the value of e, a boolean, can be assigned to a
// variable of type bool for sure.
func (l *lowerer) isBool(e ast.Expr) bool {
	if l.types != nil {
		if t := l.types.Info.TypeOf(e); t != nil {
			return types.Identical(types.Default(t), types.Typ[types.Bool])
		}
	}
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		return (e.Name == "true" || e.Name == "false") && !l.declared[e.Name]
	case *ast.UnaryExpr:
		return e.Op == token.NOT && l.isBool(e.X)
	case *ast.BinaryExpr:
		switch e.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return true
		case token.LAND, token.LOR:
			return l.isBool(e.X) && l.isBool(e.Y)
		}
	}
	return false
}

// logical writes statements that store the value of e, an operation && or ||
// whose second operand needs statements, in a new variable, and returns the
// code for the variable.
func (l *lowerer) logical(e *ast.BinaryExpr) code {
	return l.logicalTemp(e, l.typeOf(e), l.placeOf(e), func(name string, v ast.Expr, c code) {
		l.gen(name+" = ", v.Pos())
		l.add(c)
	})
}

// logicalTemp is logical for a variable of type typ, whose code is text, which set
// sets to a value, if it is false.
func (l *lowerer) logicalTemp(e *ast.BinaryExpr, text code, typ types.Type, set func(string, ast.Expr, code)) code {
	name := l.newName()
	l.gen("var "+name+" ", e.Pos())
	l.add(text)
	l.gen("; ", e.Pos())
	x := l.inHeader(e.X, l.cond(e.X))
	l.gen("if ", e.Pos())
	l.add(x)
	if e.Op == token.LOR {
		l.gen(" { "+name+" = "+l.builtin("true", e.OpPos)+" } else { ", e.OpPos)
	} else {
		l.gen(" { ", e.OpPos)
	}
	l.store(e.Y, sink{typ: typ, zeroed: true, use: func(v ast.Expr, c code) { set(name, v, c) }})
	l.gen(" }; ", e.End())
	return l.ref(name, e)
}

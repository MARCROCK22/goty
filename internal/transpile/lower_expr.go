package transpile

import (
	"go/token"
	"slices"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/types"
)

// expr returns the code for e. It writes the statements that must run before.
func (l *lowerer) expr(e ast.Expr) code {
	if !l.changes[e] {
		return l.source(e.Pos(), e.End())
	}
	switch e := e.(type) {
	case *ast.IfExpr:
		if l.closures || l.mode == reference {
			return l.closure(e)
		}
		return l.ifTemp(e)
	case *ast.TryExpr:
		if l.closures || l.mode == reference {
			return l.closure(e)
		}
		return l.tryExpr(e)
	case *ast.FuncLit:
		return l.capture(func() {
			l.copy(e.Pos(), e.Body.Pos())
			l.body(e.Type, e.Body)
		})
	case *ast.ParenExpr:
		switch x := ast.Unparen(e).(type) {
		case *ast.IfExpr, *ast.TryExpr:
			return l.expr(x)
		}
	case *ast.BinaryExpr:
		if isLogical(e) && l.hoists[e.Y] && !l.closures {
			return l.logical(e)
		}
	case *ast.ArrayType, *ast.StructType, *ast.FuncType, *ast.InterfaceType, *ast.MapType, *ast.ChanType:
		return l.source(e.Pos(), e.End()) // see inTypes
	}
	return l.operands(e.Pos(), e.End(), operandsOf(e))
}

// operands returns the code from from to to, in which the expressions of list
// are evaluated one after the other, with their code in their place. It writes
// the statements that must run before.
func (l *lowerer) operands(from, to token.Pos, list []ast.Expr) code {
	last := -1 // the last one that moves something out
	if !l.closures {
		for i, e := range list {
			if l.hoists[e] {
				last = i
			}
		}
	}
	var c code
	for i, e := range list {
		c = append(c, l.source(from, e.Pos())...)
		if i < last {
			c = append(c, l.evaluate(e)...)
		} else {
			c = append(c, l.expr(e)...)
		}
		from = e.End()
	}
	return append(c, l.source(from, to)...)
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
	if !l.ordered(e) {
		return l.expr(e)
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.IfExpr, *ast.TryExpr:
		return l.expr(x)
	case *ast.CallExpr:
		if !l.isPure(x) {
			return l.define(x, l.expr(x))
		}
	case *ast.UnaryExpr:
		if x.Op == token.ARROW {
			return l.define(x, l.expr(x))
		}
	case *ast.BinaryExpr:
		if isLogical(x) && l.ordered(x.Y) {
			if l.hoists[x.Y] {
				return l.logical(x)
			}
			typ := l.typeOf(x) // its operands can be of a type other than bool
			c := l.expr(x)
			name := l.newName()
			l.gen("var "+name+" ", x.Pos())
			l.add(typ)
			l.gen(" = ", x.Pos())
			l.add(c)
			l.gen("; ", x.End())
			return l.ref(name, x)
		}
	}
	var c code
	pos := e.Pos()
	for _, x := range operandsOf(e) {
		c = append(c, l.source(pos, x.Pos())...)
		c = append(c, l.evaluate(x)...)
		pos = x.End()
	}
	return append(c, l.source(pos, e.End())...)
}

// ordered reports whether there is something in e that has a place in the order
// of evaluation: a call, a receive operation or an expression of goty.
func (l *lowerer) ordered(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.IfExpr, *ast.TryExpr:
			found = true
		case *ast.CallExpr:
			found = found || !l.isPure(n)
		case *ast.UnaryExpr:
			found = found || n.Op == token.ARROW
		}
		return !found
	})
	return found
}

// isPure reports whether e, which has the form of a call, is a conversion or
// calls a built-in function that only computes something from its operands. The
// operands can still have calls. If that cannot be known without types, it is a
// call.
func (l *lowerer) isPure(e *ast.CallExpr) bool {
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

// If expressions.

// ifTemp writes statements that store the value of e in a new variable, and
// returns the code for the variable.
func (l *lowerer) ifTemp(e *ast.IfExpr) code {
	typ := l.typeOf(e)
	name := l.newName()
	l.gen("var "+name+" ", e.Pos())
	l.add(typ)
	l.gen("; ", e.Pos())
	l.ifExpr(e, func(v ast.Expr, c code) {
		l.gen(name+" = ", v.Pos())
		l.add(c)
	})
	l.gen("; ", e.End())
	return l.ref(name, e)
}

// closure returns the code for e outside functions, where there are no
// statements: a call of a function literal.
func (l *lowerer) closure(e ast.Expr) code {
	var typ code
	if try, ok := e.(*ast.TryExpr); ok {
		typ = l.tryType(try)
	} else {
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
		case *ast.IfExpr:
			l.markAt(e.Pos())
			l.ifExpr(e, giveBack)
		case *ast.TryExpr:
			if results, ok := l.tryResults(e); ok && len(results) == 0 {
				l.tryStmt(e)
			} else {
				giveBack(e, l.tryExpr(e))
			}
		}
		l.gen(" }()", e.End())
		l.fn, l.closures = savedFn, savedClosures
	})
}

// store calls use with the code for e, if it is not an if expression. If it is,
// it writes an if statement, and calls use in each branch with its value.
func (l *lowerer) store(e ast.Expr, use func(ast.Expr, code)) {
	if x, ok := ast.Unparen(e).(*ast.IfExpr); ok {
		l.ifExpr(x, use)
		return
	}
	use(e, l.expr(e))
}

// ifExpr writes the if statement for e, with the statements that use writes in
// each branch to use its value.
func (l *lowerer) ifExpr(e *ast.IfExpr, use func(ast.Expr, code)) {
	l.ifChain(e, use, false)
}

// ifChain is ifExpr. inBlock tells whether the statement is alone in a block.
func (l *lowerer) ifChain(e *ast.IfExpr, use func(ast.Expr, code), inBlock bool) {
	closing := l.ifHeader(e.If, e.Init, e.Cond, e.Then.Lbrace, inBlock)
	l.branch(e.Then, use)
	l.copy(e.Then.End(), e.Else.Pos())
	switch x := e.Else.(type) {
	case *ast.Branch:
		l.branch(x, use)
	case *ast.IfExpr:
		if l.headerHoists(x.Init, x.Cond) {
			l.gen("{ ", x.Pos())
			l.ifChain(x, use, true)
			l.gen(" }", x.End())
		} else {
			l.ifChain(x, use, false)
		}
	default: // it is missing
		l.fail(e)
	}
	l.gen(closing, e.End())
}

func (l *lowerer) branch(b *ast.Branch, use func(ast.Expr, code)) {
	if off := l.offset(b.Lbrace); off >= len(l.Src) || l.Src[off] != '{' { // it is missing
		l.gen("{", b.Lbrace)
	}
	l.copy(b.Lbrace, b.X.Pos())
	l.store(b.X, use)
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
func (l *lowerer) cond(e ast.Expr) code {
	if !l.hoists[e] {
		return l.expr(e)
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		c := l.cond(x.X)
		if isName(c) {
			return c
		}
		return slices.Concat(l.source(x.Pos(), x.X.Pos()), c, l.source(x.X.End(), x.End()))
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			return append(l.source(x.Pos(), x.X.Pos()), l.cond(x.X)...)
		}
	case *ast.IfExpr:
		name := l.newName()
		l.gen("var "+name+" bool; ", x.Pos())
		l.ifExpr(x, func(v ast.Expr, c code) { l.setBool(name, v, c) })
		l.gen("; ", x.End())
		return l.ref(name, x)
	case *ast.BinaryExpr:
		if isLogical(x) && l.hoists[x.Y] {
			return l.logicalTemp(x, gen("bool", l.offset(x.Pos())), l.setBool)
		}
		if isLogical(x) { // only in the first operand
			c := l.cond(x.X)
			c = append(c, l.source(x.X.End(), x.Y.Pos())...)
			return append(c, l.expr(x.Y)...)
		}
	}
	return l.expr(e)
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
	l.gen(" { "+name+" = true }", e.End())
}

// inHeader returns c, the code for e, to write it before the brace of a
// statement, where a composite literal needs parentheses.
func (l *lowerer) inHeader(e ast.Expr, c code) code {
	found := false
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.IfExpr, *ast.TryExpr, *ast.ParenExpr:
			return false
		case *ast.CallExpr:
			ast.Inspect(n.Fun, visit)
			return false
		case *ast.CompositeLit:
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
	return l.logicalTemp(e, l.typeOf(e), func(name string, v ast.Expr, c code) {
		l.gen(name+" = ", v.Pos())
		l.add(c)
	})
}

// logicalTemp is logical for a variable of type typ, which set sets to a value,
// if it is false.
func (l *lowerer) logicalTemp(e *ast.BinaryExpr, typ code, set func(string, ast.Expr, code)) code {
	name := l.newName()
	l.gen("var "+name+" ", e.Pos())
	l.add(typ)
	l.gen("; ", e.Pos())
	x := l.inHeader(e.X, l.cond(e.X))
	l.gen("if ", e.Pos())
	l.add(x)
	if e.Op == token.LOR {
		l.gen(" { "+name+" = true } else { ", e.OpPos)
	} else {
		l.gen(" { ", e.OpPos)
	}
	l.store(e.Y, func(v ast.Expr, c code) { set(name, v, c) })
	l.gen(" }; ", e.End())
	return l.ref(name, e)
}

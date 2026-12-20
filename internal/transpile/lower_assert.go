package transpile

import (
	"bytes"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Conditions that have to be true in a test. When one is not, the test fails with its
// code and the values of its operands:
//
//	assert Add(2, 3) == want, "small numbers"
//
//	tmp1 := Add(2, 3)
//	if tmp1 != want {
//		t.Fatalf("small numbers: assert Add(2, 3) == want\nAdd(2, 3) = %v\nwant = %v", tmp1, want)
//	}
//
// An operand that does more than read variables goes into one, for it to run only once.
// Each operand of && is an if statement, and those of || are one if they can, or one
// inside the other. Where an "is" declares variables, the conditions after it are in its
// if statement:
//
//	assert shape is Circle(r) && r > 2
//
//	if tmp1, ok := shape.(ShapeCircle); ok {
//		r := tmp1.R
//		if r <= 2 {
//			t.Fatalf("assert shape is Circle(r) && r > 2\nr = %v", r)
//		}
//	} else {
//		t.Fatalf("assert shape is Circle(r) && r > 2\nshape = %#v", shape)
//	}

const assertWord = "assert"

// An assertion is an assert statement while its code is written.
type assertion struct {
	*lowerer
	stmt *ast.AssertStmt
	test string    // what makes the test fail
	done token.Pos // the code has the comments of the condition up to here
	said bool      // the code has the message
	skip ast.Expr  // an operand that a failure does not show
}

// A shownValue is an operand that a failed assert shows.
type shownValue struct {
	name string // its code in the source, in one line
	verb string // for its value
	args []code
	runs bool // the same code can give another value
}

// inspectAssert records what the last node of stack, an assert statement, needs.
func (l *lowerer) inspectAssert(stack []ast.Node) {
	for _, n := range stack {
		l.changes[n] = true
	}
	s := stack[len(stack)-1].(*ast.AssertStmt)
	l.needTypes()
	l.hoists[s] = l.mode != reference
	if l.mode == Editor {
		return
	}

	t := l.types.Info.Asserts[s]
	if t == nil || l.testNames[t] != "" || !l.hidesTest(s, t) {
		return
	}
	for _, n := range slices.Backward(stack) {
		body := bodyOf(n)
		if scope := l.types.Info.Scopes[scopeOf(n)]; scope == nil || scope.Lookup(t.Name()) != t {
			continue
		}
		if body == nil { // a lambda with an expression
			l.problem(&lowerError{s.Pos(), "cannot use assert here: another variable hides " + t.Name() + "; rename it"})
			return
		}
		l.testNames[t] = l.unusedName(l.prefix())
		l.hiddenTests[body] = append(l.hiddenTests[body], t)
		return
	}
}

// hidesTest reports whether another variable has the name of t, what makes the test fail,
// in s.
func (l *lowerer) hidesTest(s *ast.AssertStmt, t *types.Var) bool {
	return l.lookup(t.Name(), s.Pos()) != t || slices.ContainsFunc(isVars(s.Cond), func(v *ast.Ident) bool { return v.Name == t.Name() })
}

// bodyOf returns the body of n, a function, or nil.
func bodyOf(n ast.Node) *ast.BlockStmt {
	switch n := n.(type) {
	case *ast.FuncDecl:
		return n.Body
	case *ast.FuncLit:
		return n.Body
	case *ast.LambdaExpr:
		return n.Body
	}
	return nil
}

// scopeOf returns the node whose scope has the parameters of n, a function, or nil.
func scopeOf(n ast.Node) ast.Node {
	switch n := n.(type) {
	case *ast.FuncDecl:
		return n.Type
	case *ast.FuncLit:
		return n.Type
	case *ast.LambdaExpr:
		return n
	}
	return nil
}

// assert writes the code for s.
func (l *lowerer) assert(s *ast.AssertStmt) {
	after := s.Assert + token.Pos(len(assertWord))
	if l.mode == Editor {
		l.assertForEditor(s, after)
		return
	}
	t := l.types.Info.Asserts[s]
	if t == nil {
		l.fail(s) // there is none, or it is not a test
	}
	defer func(m map[ast.Expr]code) { l.evaluated = m }(l.evaluated) // the code for s can be in more places
	l.evaluated = make(map[ast.Expr]code)
	a := &assertion{lowerer: l, stmt: s, test: t.Name(), done: after}
	if l.hidesTest(s, t) {
		a.test = l.testNames[t]
	}
	if l.mode == reference {
		c := l.expr(s.Cond)
		l.gen("if !(", s.Assert)
		l.add(c)
		l.gen(") { ", s.Cond.End())
		a.fatal(nil)
		l.gen(" }", s.End())
		return
	}
	a.all(conditions(s.Cond))
	if s.Message != nil {
		a.comments(s.Message.Pos())
	}
}

// assertForEditor writes the code for s in an Editor translation: for gopls, the condition
// is a boolean and the message is a string.
func (l *lowerer) assertForEditor(s *ast.AssertStmt, after token.Pos) {
	c := l.expr(s.Cond)
	typ := "bool"
	if l.isOtherBool(s.Cond) {
		typ = ""
	}
	l.gen("var _ "+typ+" =", s.Assert)
	l.markAt(after)
	if isName(c) { // the statements before it can have the blanks
		c = append(gen(" ", l.offset(s.Cond.Pos())), c...)
	} else {
		c = l.afterBlanks(s.Cond, c)
	}
	l.add(c)
	if s.Message != nil {
		l.gen("; ", s.Cond.End())
		c := l.expr(s.Message)
		l.gen("var _ string =", s.Cond.End())
		l.add(l.afterBlanks(s.Message, c))
	}
}

// isSimpleAssert reports whether s is an assert that only needs if statements, without
// more variables.
func (l *lowerer) isSimpleAssert(s ast.Stmt) bool {
	a, ok := s.(*ast.AssertStmt)
	if !ok || l.mode == Editor || l.runs(a.Cond) {
		return false
	}
	simple := true
	ast.Inspect(a.Cond, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.IsExpr:
			simple = simple && l.isComparison(n)
		case *ast.BinaryExpr: // see shiftsConstant
			simple = simple && n.Op != token.SHL && n.Op != token.SHR
		}
		return simple
	})
	return simple
}

// comments writes the comments of the condition up to pos.
func (a *assertion) comments(pos token.Pos) {
	if a.done < pos {
		a.looseComments(a.done, pos)
		a.done = pos
	}
}

// all writes the code for list, the conditions that have to be true from left to right.
func (a *assertion) all(list []ast.Expr) {
	for i, e := range list {
		if i > 0 {
			a.gen("; ", list[i-1].End())
		}
		if a.binds(e) {
			a.holding(list[i:])
			return
		}
		a.check(e, true)
	}
}

// holding writes the code for list, whose first condition is an "is" with variables that
// the others can use.
func (a *assertion) holding(list []ast.Expr) {
	is := list[0].(*ast.IsExpr)
	a.comments(is.Pos())
	a.done = is.End()

	// The message is not in the if statement if its names could be those of the variables.
	apart := a.stmt.Message != nil && slices.ContainsFunc(isVars(is), func(v *ast.Ident) bool { return hasIdent(a.stmt.Message, v.Name) })
	codes, values := a.operands([]ast.Expr{is.X}, 0, apart && slices.ContainsFunc(list[1:], a.runs))
	a.evaluated[is.X] = codes[0]
	steps, rest := a.steps(list[:1]), list[1:]
	if apart {
		steps, rest = a.steps(list), nil
		a.done = list[len(list)-1].End()
	} else if a.isOne(steps) {
		a.hold(steps, func() { a.all(rest) })
		a.gen(" else { ", is.End())
		a.fatal(values)
		a.gen(" }", is.End())
		return
	}
	name := a.newName()
	a.gen(name+" := "+a.builtin("false", is.Pos())+"; ", is.Pos())
	a.hold(steps, func() {
		a.gen(name+" = "+a.builtin("true", is.End()), is.End())
		if rest != nil {
			a.gen("; ", is.End())
			a.all(rest)
		}
	})
	a.gen("; if !"+name+" { ", is.End())
	a.fatal(values)
	a.gen(" }", is.End())
}

// check writes the code for the condition e, which has to be want.
func (a *assertion) check(e ast.Expr, want bool) {
	if isConstant, value := a.boolValue(e); isConstant && value != want {
		a.comments(e.Pos())
		a.done = e.End()
		a.fatal(nil)
		return
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			a.check(x.X, !want)
			return
		}
	case *ast.BinaryExpr:
		if x.Op == token.LAND && want || x.Op == token.LOR && !want {
			a.check(x.X, want)
			a.gen("; ", x.OpPos)
			a.check(x.Y, want)
			return
		}
	}

	// It fails if none of them is what it has to be.
	var conds code
	var values []shownValue
	ends := 0
	claims := a.claims(e, want)
	for i, o := range claims {
		var c code
		var shown []shownValue
		later := slices.ContainsFunc(claims[i+1:], func(o claim) bool { return a.runs(o.e) })
		before := a.capture(func() { c, shown = a.failure(o, later) })
		at := o.e.Pos()
		if len(before) > 0 && i > 0 {
			a.gen("if ", at)
			a.add(conds)
			a.gen(" { ", at)
			conds = nil
			ends++
		}
		a.add(before)
		if conds != nil {
			conds = append(conds, gen(" && ", a.offset(at))...)
		}
		conds = append(conds, c...)
		values = append(values, shown...)
	}
	a.gen("if ", e.Pos())
	a.add(conds)
	a.gen(" { ", e.End())
	a.fatal(values)
	a.gen(strings.Repeat(" }", 1+ends), e.End())
}

// boolValue returns the value of e if it is a constant.
func (a *assertion) boolValue(e ast.Expr) (isConstant, value bool) {
	tv := a.types.Info.Types[e]
	if tv.Value == nil {
		return false, false
	}
	return true, tv.Value.String() == "true"
}

// A claim is one of the conditions of an || operation: e, which has to be want.
type claim struct {
	e    ast.Expr
	want bool
}

// claims returns the conditions, one of which has to hold for e to be want.
func (a *assertion) claims(e ast.Expr, want bool) []claim {
	switch x := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			return a.claims(x.X, !want)
		}
	case *ast.BinaryExpr:
		if (x.Op == token.LOR && want || x.Op == token.LAND && !want) && !a.binds(x) {
			return append(a.claims(x.X, want), a.claims(x.Y, want)...)
		}
	}
	return []claim{{e, want}}
}

// opposite has the operators of the comparisons that are true when others are false.
var opposite = map[token.Token]token.Token{
	token.EQL: token.NEQ, token.NEQ: token.EQL,
	token.LSS: token.GEQ, token.GEQ: token.LSS,
	token.GTR: token.LEQ, token.LEQ: token.GTR,
}

// failure returns the code for the condition that is true when o.e is not o.want, for the
// header of an if statement, and the values to show then. It writes the statements that
// must run before. later tells whether something can change the values before the test
// shows them.
func (a *assertion) failure(o claim, later bool) (c code, values []shownValue) {
	e := ast.Unparen(o.e)
	a.comments(e.Pos())
	a.done = e.End()
	switch x := e.(type) {
	case *ast.BinaryExpr:
		op, ok := opposite[x.Op]
		if !ok {
			break
		}
		list := []ast.Expr{x.X, x.Y}
		codes, values := a.operands(list, 0, later)
		if isRune(x.X) || isRune(x.Y) {
			for i := range values {
				if values[i].verb == "%v" {
					values[i].verb = "%q"
				}
			}
		}
		for i := range codes {
			codes[i] = a.inHeader(list[i], codes[i])
		}
		between := a.source(x.X.End(), x.Y.Pos())
		switch {
		case !o.want:
		case op == token.EQL || op == token.NEQ || !a.canBeNaN(x.X) && !a.canBeNaN(x.Y):
			between = slices.Concat(a.source(x.X.End(), x.OpPos), gen(op.String(), a.offset(x.OpPos)), a.source(x.OpPos+token.Pos(len(x.Op.String())), x.Y.Pos()))
		default: // !(x < y) is not x >= y
			codes[0] = append(gen("!(", a.offset(x.Pos())), codes[0]...)
			codes[1] = append(codes[1], gen(")", a.offset(x.End()))...)
		}
		return slices.Concat(codes[0], between, codes[1]), values
	case *ast.IsExpr:
		codes, values := a.operands([]ast.Expr{x.X}, 0, later)
		if !a.isComparison(x) {
			a.evaluated[x.X] = codes[0]
			c := a.asked(x)
			if o.want {
				c = append(gen("!", a.offset(x.Pos())), c...)
			}
			return c, values
		}
		op := token.EQL
		if o.want {
			op = token.NEQ
		}
		return a.comparison(x, a.inHeader(x.X, codes[0]), op), values
	case *ast.CallExpr:
		if a.types.Info.Types[ast.Unparen(x.Fun)].IsType() || a.changesOperand(x) {
			break
		}
		c, values := a.call(x)
		c = a.inHeader(x, c)
		if o.want {
			c = append(gen("!", a.offset(x.Pos())), c...)
		}
		return c, values
	}

	c = a.inHeader(e, a.cond(e))
	if !o.want {
		return c, nil
	}
	switch e.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.CallExpr, *ast.TypeAssertExpr:
		if !a.changes[e] {
			return append(gen("!", a.offset(e.Pos())), c...), nil
		}
	}
	if isName(c) {
		return append(gen("!", a.offset(e.Pos())), c...), nil
	}
	return slices.Concat(gen("!(", a.offset(e.Pos())), c, gen(")", a.offset(e.End()))), nil
}

// changesOperand reports whether the code for a call is not a call with the code for its
// operands, because there is a "?." in what it calls.
func (a *assertion) changesOperand(call *ast.CallExpr) bool {
	return a.chainOf(call) != nil
}

// call returns the code for x, the call of a function or method that returns a boolean,
// and the values to show: its arguments, and what the method is of, if it has a text. It
// writes the statements that must run before.
func (a *assertion) call(x *ast.CallExpr) (code, []shownValue) {
	list := operandsOf(x)
	fun, isMethod := withoutIndex(x.Fun).(*ast.SelectorExpr)
	isMethod = isMethod && a.types.Info.Selections[fun] != nil && a.types.Info.Selections[fun].Kind() == types.MethodVal
	if isMethod {
		list[0] = fun.X
	}
	if !isMethod || !hasText(a.types.Info.TypeOf(fun.X)) {
		a.skip = list[0]
	}
	codes, values := a.operands(list, a.early(x), true)
	a.skip = nil
	if isMethod {
		codes[0] = slices.Concat(a.source(x.Pos(), fun.X.Pos()), codes[0], a.source(fun.X.End(), x.Fun.End()))
	}
	return a.withOperands(x, codes), values
}

// operands returns the code for the expressions of list, which are evaluated one after the
// other, and the values to show. It writes the statements that must run before: those for
// the first early ones, and for what is shown and cannot be in the code twice, or can
// change before it is shown if later is set.
func (a *assertion) operands(list []ast.Expr, early int, later bool) (codes []code, values []shownValue) {
	// The x of a len(x) is shown too.
	measured := func(e ast.Expr) ast.Expr {
		if call, ok := ast.Unparen(e).(*ast.CallExpr); ok && a.types.Info.Types[ast.Unparen(call.Fun)].IsBuiltin() && len(call.Args) == 1 && a.isShown(call) && a.isShown(call.Args[0]) {
			return call.Args[0]
		}
		return nil
	}
	if x := measured(list[0]); x != nil && a.runs(x) {
		a.evaluated[x] = a.evaluate(x)
		a.changes[ast.Unparen(list[0])], a.changes[list[0]] = true, true
	}
	for i, e := range list {
		if x := measured(e); a.isShown(e) && a.runs(e) && (x == nil || a.evaluated[x] == nil) {
			early = max(early, i+1)
		}
	}
	codes = a.valuesAfter(list, early)
	for i, e := range list {
		if !a.isShown(e) {
			continue
		}
		// The type of a shift depends on where it is.
		if !isName(codes[i]) && (later && !a.isSame(e, a.callsChange()) || shiftsConstant(a.types.Info, e)) {
			codes[i] = a.keep(e, codes[i])
		}
		values = append(values, a.shown(e, codes[i]))
		if x := measured(e); x != nil {
			if c := a.evaluated[x]; c != nil {
				values = append(values, a.shown(x, c))
			} else if !a.runs(x) && (!later || a.isSame(x, a.callsChange())) {
				values = append(values, a.shown(x, a.expr(x)))
			}
		}
	}
	return codes, values
}

// shown returns how to show e, whose code is c.
func (a *assertion) shown(e ast.Expr, c code) shownValue {
	v := shownValue{name: a.oneLine(ast.Unparen(e)), args: []code{c.repeat()}, runs: a.runs(e)}
	t := a.types.Info.TypeOf(e)
	v.verb = verbFor(t)
	if types.IsInterface(t) && !isTypeParam(t) && types.EnumOf(t) == nil && !hasText(t) {
		v.verb += " (%T)"
		v.args = append(v.args, c.repeat())
	}
	return v
}

// isShown reports whether a failed assert shows the value of e: it is not what the code
// says already, nor something without a useful text.
func (a *assertion) isShown(e ast.Expr) bool {
	t := a.types.Info.TypeOf(e)
	if t == nil || e == a.skip || a.isLiteral(e) || holdsLock(t) {
		return false
	}
	switch t.Underlying().(type) {
	case *types.Tuple, *types.Signature, *types.Chan:
		return false
	}
	return true
}

// callsChange returns the variables of the file that a call can change, even if the code of
// the call does not have them: something can have their address, or they change in a function
// literal.
func (l *lowerer) callsChange() map[types.Object]bool {
	if l.reached != nil {
		return l.reached
	}
	l.reached = make(map[types.Object]bool)
	info := l.types.Info
	address := func(e ast.Expr) {
		if v := l.variableOf(e); v != nil {
			l.reached[v] = true
		}
	}
	changing := l.changing()
	var stack []ast.Node
	ast.Inspect(l.AST, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		switch n := n.(type) {
		case *ast.Ident:
			v := info.Uses[n]
			if changing[v] && slices.ContainsFunc(stack, func(f ast.Node) bool { return scopeOf(f) != nil && (v.Pos() < f.Pos() || f.End() <= v.Pos()) }) {
				l.reached[v] = true
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				address(n.X)
			}
		case *ast.SliceExpr:
			if hasElements(info.TypeOf(n.X)) {
				address(n.X)
			}
		case *ast.SelectorExpr:
			if sel := info.Selections[n]; sel != nil && sel.Kind() == types.MethodVal && takesAddress(sel) {
				address(n.X)
			}
		}
		return true
	})
	return l.reached
}

// isLiteral reports whether e only has constants, or is nil, a type or a function literal.
func (a *assertion) isLiteral(e ast.Expr) bool {
	e = ast.Unparen(e)
	if tv, ok := a.types.Info.Types[e]; ok && (tv.Value != nil || tv.IsNil() || tv.IsType() || tv.IsBuiltin()) {
		return true
	}
	if a.isVariant(e) {
		return !slices.ContainsFunc(variantData(e), func(x ast.Expr) bool { return !a.isLiteral(x) })
	}
	switch e := e.(type) {
	case *ast.FuncLit, *ast.LambdaExpr:
		return true
	case *ast.CompositeLit:
		return !slices.ContainsFunc(e.Elts, func(x ast.Expr) bool {
			if kv, ok := x.(*ast.KeyValueExpr); ok {
				_, isField := kv.Key.(*ast.Ident)
				return !isField && !a.isLiteral(kv.Key) || !a.isLiteral(kv.Value)
			}
			return !a.isLiteral(x)
		})
	case *ast.UnaryExpr:
		return e.Op != token.ARROW && a.isLiteral(e.X)
	case *ast.CallExpr: // a conversion
		return a.types.Info.Types[ast.Unparen(e.Fun)].IsType() && len(e.Args) == 1 && a.isLiteral(e.Args[0])
	}
	return false
}

// canBeNaN reports whether a value of the type of e can be a NaN.
func (a *assertion) canBeNaN(e ast.Expr) bool {
	t := a.types.Info.TypeOf(e)
	if t == nil || isTypeParam(t) {
		return true
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsFloat != 0
}

func isRune(e ast.Expr) bool {
	lit, ok := ast.Unparen(e).(*ast.BasicLit)
	return ok && lit.Kind == token.CHAR
}

// shiftsConstant reports whether the value of e is a shift of a constant, whose type can
// depend on where it is.
func shiftsConstant(info *types.Info, e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.UnaryExpr:
		return shiftsConstant(info, e.X)
	case *ast.BinaryExpr:
		switch e.Op {
		case token.SHL, token.SHR:
			return info.Types[e].Value == nil && info.Types[e.X].Value != nil
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ, token.LAND, token.LOR:
			return false
		}
		return shiftsConstant(info, e.X) || shiftsConstant(info, e.Y)
	}
	return false
}

// hasText reports whether package fmt shows a value of type t as a text: it is of a basic
// type, or has a method for that.
func hasText(t types.Type) bool {
	if _, ok := t.Underlying().(*types.Basic); ok {
		return true
	}
	return hasMethod(t, "Error") || hasMethod(t, "String") || hasMethod(t, "Format")
}

// hasMethod reports whether a value of type t has a method called name.
func hasMethod(t types.Type, name string) bool {
	if enum := types.EnumOf(t); enum != nil && enum.HasData() {
		return false // in Go, they are functions
	}
	m, _, _ := types.LookupFieldOrMethod(t, false, nil, name)
	_, ok := m.(*types.Func)
	return ok
}

// verbFor returns the verb of package fmt to show a value of type t.
func verbFor(t types.Type) string { return verbAt(t, 0) }

// verbAt is verbFor for the elements of depth types, since a type can have itself inside.
func verbAt(t types.Type, depth int) string {
	if enum := types.EnumOf(t); enum != nil && enum.HasData() {
		return "%#v" // with the name of the variant
	}
	if depth > 3 || isTypeParam(t) || hasMethod(t, "Error") || hasMethod(t, "String") || hasMethod(t, "Format") {
		return "%v"
	}
	// list returns the verb for a list of elements.
	list := func(elem types.Type) string {
		if verb := verbAt(elem, depth+1); verb == "%q" || verb == "%+v" {
			return verb
		}
		return "%v"
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		if u.Info()&types.IsString != 0 || t == types.Universe.Lookup("rune").Type() {
			return "%q"
		}
	case *types.Slice:
		if types.Identical(u.Elem(), types.Typ[types.Uint8]) {
			return "%q"
		}
		return list(u.Elem())
	case *types.Array:
		return list(u.Elem())
	case *types.Map:
		key, elem := list(u.Key()), list(u.Elem())
		switch {
		case key == elem:
			return key
		case key == "%+v" || elem == "%+v":
			return "%+v"
		}
	case *types.Pointer:
		if _, ok := u.Elem().Underlying().(*types.Struct); ok {
			return "%+v"
		}
	case *types.Struct, *types.Interface:
		return "%+v" // with the names of the fields
	}
	return "%v"
}

// holdsLock reports whether a value of type t has something that must not be copied, as a
// sync.Mutex. go vet does not like it as an argument.
func holdsLock(t types.Type) bool {
	if isTypeParam(t) {
		return false
	}
	switch u := t.Underlying().(type) {
	case *types.Array:
		return holdsLock(u.Elem())
	case *types.Struct:
		if hasMethod(types.NewPointer(t), "Lock") && hasMethod(types.NewPointer(t), "Unlock") && !hasMethod(t, "Lock") {
			return true
		}
		for f := range u.Fields() {
			if holdsLock(f.Type()) {
				return true
			}
		}
	}
	return false
}

// fatal writes the statement that makes the test fail, with values.
func (a *assertion) fatal(values []shownValue) {
	at := a.stmt.Assert
	format := strings.ReplaceAll(assertWord+" "+a.oneLine(a.stmt.Cond), "%", "%%")
	var args code
	for i, v := range values {
		if !v.runs && slices.ContainsFunc(values[:i], func(w shownValue) bool { return w.name == v.name }) {
			continue
		}
		format += "\n" + strings.ReplaceAll(v.name, "%", "%%") + " = " + v.verb
		for _, c := range v.args {
			args = slices.Concat(args, gen(", ", a.offset(at)), c)
		}
	}

	write := func(format string, message code) {
		a.gen(a.test+".Fatalf("+strconv.Quote(format), at)
		a.add(message)
		a.add(args)
		a.gen(")", at)
	}
	m := a.stmt.Message
	if m == nil {
		write(format, nil)
		return
	}
	c := a.capture(func() { a.message(m, format, write) })
	if a.said {
		c = c.repeat()
	}
	a.add(c)
	a.said = true
}

// message calls write with the format and the code for the message m, with format after it.
func (a *assertion) message(m ast.Expr, format string, write func(format string, message code)) {
	if text, ok := literalText(m); ok {
		write(strings.ReplaceAll(text, "%", "%%")+": "+format, nil)
		return
	}
	if x, ok := ast.Unparen(m).(*ast.StringExpr); ok {
		c := a.stringArgs(x)
		text, err := strconv.Unquote(c[0].text)
		if err != nil {
			panic(err) // the parser would have reported it
		}
		write(text+": "+format, c[1:])
		return
	}
	a.store(m, sink{typ: types.Typ[types.String], use: func(v ast.Expr, c code) {
		if text, ok := literalText(v); ok {
			write(strings.ReplaceAll(text, "%", "%%")+": "+format, nil)
			return
		}
		write("%s: "+format, append(gen(", ", a.offset(v.Pos())), c...))
	}})
}

// literalText returns the value of e if it is the literal of a string.
func literalText(e ast.Expr) (string, bool) {
	lit, ok := ast.Unparen(e).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

// oneLine returns the code of e in the source, in one line and without comments.
func (l *lowerer) oneLine(e ast.Expr) string {
	text := string(l.Src[l.offset(e.Pos()):l.offset(e.End())])
	var line []byte
	var braces []int              // where those that are open end in line, or 0 if their line goes on
	blank, broken := false, false // before the next token there are blanks, and a comment or a line break
	newLine := false              // and a line break
	for i := 0; i < len(text); {
		rest, n := text[i:], 1
		c := text[i]
		isComment := strings.HasPrefix(rest, "//") || strings.HasPrefix(rest, "/*")
		if isSpace(c) || isComment {
			if strings.HasPrefix(rest, "/*") {
				n = strings.Index(rest, "*/") + len("*/")
			} else if isComment {
				n = strings.IndexByte(rest, '\n')
			}
			blank, broken, newLine = true, broken || isComment || c == '\n', newLine || c == '\n'
			i += n
			continue
		}
		if c == '`' || c == '"' || c == '\'' {
			for rest[n] != c {
				if rest[n] == '\\' && c != '`' {
					n++
				}
				n++
			}
			n++
		}
		if blank {
			last := line[len(line)-1]
			switch {
			case broken && strings.IndexByte(")]}", c) >= 0:
				before := len(line)
				line = bytes.TrimSuffix(line, []byte(","))
				if open := len(braces) - 1; c == '}' && newLine && len(line) == before && open >= 0 && braces[open] > 0 { // a block
					line = append(slices.Insert(line, braces[open], ' '), ' ')
				}
			case broken && strings.IndexByte("([{", last) >= 0:
				if last == '{' && newLine {
					braces[len(braces)-1] = len(line)
				}
			case newLine && endsStatement(last):
				line = append(line, "; "...)
			default:
				line = append(line, ' ')
			}
		}
		line = append(line, rest[:n]...)
		switch {
		case c == '{':
			braces = append(braces, 0)
		case c == '}' && len(braces) > 0:
			braces = braces[:len(braces)-1]
		}
		blank, broken, newLine = false, false, false
		i += n
	}
	return string(line)
}

// endsStatement reports whether there is a semicolon at the end of a line of code whose
// last byte is c.
func endsStatement(c byte) bool {
	return strings.IndexByte(")]}\"'`_", c) >= 0 || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c >= 0x80
}

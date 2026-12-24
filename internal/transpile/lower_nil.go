package transpile

import (
	"go/token"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Values that can be nil. An operand with a "?." goes in an if statement for each
// one:
//
//	city := user?.Address?.City
//
//	var city string
//	if user != nil {
//		if tmp1 := user.Address; tmp1 != nil {
//			city = tmp1.City
//		}
//	}
//
// And a "??" is like an if expression:
//
//	port := config.Port ?? 8080
//
//	var port int
//	if tmp1 := config.Port; tmp1 != nil {
//		port = *tmp1
//	} else {
//		port = 8080
//	}
//
// If the left is a call that returns an error, one of an enum of errors, or a bool, too:
//
//	n := strconv.Atoi(text) ?? 0
//
//	var n int
//	if tmp1, err := strconv.Atoi(text); err == nil {
//		n = tmp1
//	} else {
//		n = 0
//	}
//
// A "??=" is an if statement with an assignment:
//
//	options.Log ??= slog.Default()
//
//	if options.Log == nil { options.Log = slog.Default() }
//
// In a map whose values cannot be nil, it looks for the key:
//
//	ages[name] ??= 18
//
//	if _, ok := ages[name]; !ok { ages[name] = 18 }

// chainOf returns the "?." that skip the rest of e, from the inside out, if e is
// an operand with some, and its code is not being written: see chain.
func (l *lowerer) chainOf(e ast.Expr) []*ast.TryExpr {
	if l.types == nil || l.opened[e] {
		return nil
	}
	return l.types.Info.Chains[e]
}

// isNilSafe reports whether e is the one of a "?." for a nil, and not for the
// error of a call.
func (l *lowerer) isNilSafe(e *ast.TryExpr) bool {
	return e.Chain != nil && slices.Contains(l.needTypes().Chains[e.Chain], e)
}

// chain writes the if statements for e, whose "?." are points. body writes what
// goes in the last one, where l.expr(e) returns the code for e.
func (l *lowerer) chain(e ast.Expr, points []*ast.TryExpr, body func()) {
	l.opened[e] = true
	defer delete(l.opened, e)
	for _, t := range points {
		l.guard(t, e)
	}
	body()
	l.gen(strings.Repeat(" }", len(points)), e.End())
}

// guard writes the beginning of the if statement for t, a "?." of chain.
func (l *lowerer) guard(t *ast.TryExpr, chain ast.Expr) {
	l.points[t] = l.notNil(t.X, t.Question, l.readsFirst(t, chain))
	l.comments(t.X.End(), t.Question)
}

// notNil writes the beginning of an if statement for when e is not nil, up to its
// brace, and returns the code for its value there. again tells whether a variable
// can be read again instead of keeping its value. at is the position of the
// operator.
func (l *lowerer) notNil(e ast.Expr, at token.Pos, again bool) code {
	c := l.ifNotNil(e, at, again)
	l.gen(" { ", at)
	return c
}

// ifNotNil is notNil without the brace.
func (l *lowerer) ifNotNil(e ast.Expr, at token.Pos, again bool) code {
	c := l.expr(e)
	l.gen("if ", e.Pos())
	if !isName(c) && !(again && l.isLocal(e)) {
		name := l.newName()
		l.gen(name+" := ", e.Pos())
		l.add(l.inHeader(e, c))
		l.gen("; ", e.End())
		c = l.ref(name, e)
	}
	l.add(c)
	l.gen(" != "+l.builtin("nil", at), at)
	return c.repeat()
}

// isLocal reports whether e is a variable of a function. Another goroutine can
// change the others after the program looks whether they are nil.
func (l *lowerer) isLocal(e ast.Expr) bool {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok || l.mode == reference {
		return false
	}
	v, ok := l.types.Info.Uses[id].(*types.Var)
	return ok && v.Parent() != nil && v.Parent() != l.types.Pkg.Scope()
}

// readsFirst reports whether the chain reads the value of t before it runs
// something that can change the variable where that value is.
func (l *lowerer) readsFirst(t *ast.TryExpr, chain ast.Expr) bool {
	path := pathTo(t, chain)
	for _, e := range slices.Backward(path) {
		list := operandsOf(e)
		if slices.ContainsFunc(list[min(1, len(list)):], l.ordered) {
			return false
		}
		switch e.(type) {
		case *ast.CallExpr, *ast.TryExpr:
			return true
		}
	}
	return true
}

// pathTo returns the expressions of chain around t, from the outside in.
func pathTo(t *ast.TryExpr, chain ast.Expr) []ast.Expr {
	var path []ast.Expr
	for e := chain; e != t; {
		path = append(path, e)
		if try, ok := e.(*ast.TryExpr); ok {
			e = try.X
		} else {
			e = operandsOf(e)[0]
		}
	}
	return path
}

// chainTypes returns the types of the values of the operand e. If there is an
// error in it, ok is false.
func (l *lowerer) chainTypes(e ast.Expr) (list []types.Type, ok bool) {
	tv := l.types.Info.Types[e]
	if tv.IsVoid() {
		return nil, true
	}
	if t, ok := tv.Type.(*types.Tuple); ok {
		for v := range t.Variables() {
			list = append(list, v.Type())
		}
		return list, true
	}
	if tv.Type == nil || tv.Type == types.Typ[types.Invalid] {
		return nil, false
	}
	return append(list, tv.Type), true
}

// chainExpr returns the code for e, an operand whose "?." are points: the
// variables where it writes statements that store its values.
func (l *lowerer) chainExpr(e ast.Expr, points []*ast.TryExpr) code {
	list, ok := l.chainTypes(e)
	if len(list) == 0 || len(list) > 1 && !l.several[e] {
		l.fail(e) // it has no value, or several where there is one
		ok = false
	}
	if !ok { // an Editor translation
		return l.unguarded(e, points)
	}
	names := make([]string, len(list))
	for i, t := range list {
		names[i] = l.newName()
		l.gen("var "+names[i]+" "+l.chainType(t, e)+"; ", e.Pos())
	}
	vars := strings.Join(names, ", ")
	l.chain(e, points, func() { l.setChain(vars, e) })
	l.gen("; ", e.End())
	return l.ref(vars, e)
}

// setChain writes a statement that stores the values of e, an operand whose if
// statements are written, in the variables vars.
func (l *lowerer) setChain(vars string, e ast.Expr) {
	c := l.expr(e)
	l.gen(vars+" = ", e.Pos())
	l.add(c)
}

// chainType returns the code for t, the type of a value of the operand e.
func (l *lowerer) chainType(t types.Type, e ast.Expr) string {
	text, err := l.typeText(t, e.Pos(), "cannot name the type of this operand with ?.", "use an if statement")
	if err != nil {
		l.problem(err)
	} else if text == "" {
		l.failed()
	}
	if text == "" {
		return "any"
	}
	return text
}

// unguarded returns the code for e, an operand with an error, as if each "?."
// were a "." alone.
func (l *lowerer) unguarded(e ast.Expr, points []*ast.TryExpr) code {
	l.opened[e] = true
	defer delete(l.opened, e)
	for _, t := range points {
		l.points[t] = l.expr(t.X)
	}
	return l.expr(e)
}

// chainFunc writes the call of a function literal for e, as closure does.
func (l *lowerer) chainFunc(e ast.Expr, points []*ast.TryExpr) {
	list, ok := l.chainTypes(e)
	if !ok { // an Editor translation
		l.fail(e)
		var c code
		before := l.capture(func() { c = l.unguarded(e, points) })
		if len(before) == 0 {
			l.add(c)
			return
		}
		l.gen("func() { ", e.Pos()) // it has statements, as the context of a "?"
		l.add(before)
		l.gen("return ", e.Pos())
		l.add(c)
		l.gen(" }()", e.End())
		return
	}
	var results, names []string
	for _, t := range list {
		name := l.newName()
		names = append(names, name)
		results = append(results, name+" "+l.chainType(t, e))
	}
	l.gen("func() ", e.Pos())
	if results != nil {
		l.gen("("+strings.Join(results, ", ")+") ", e.Pos())
	}
	l.gen("{ ", e.Pos())
	l.chain(e, points, func() {
		if names != nil {
			l.setChain(strings.Join(names, ", "), e)
		} else {
			l.runChain(e)
		}
	})
	if results != nil {
		l.gen("; return", e.End())
	}
	l.gen(" }()", e.End())
}

// runChain writes the statement for e, an operand whose if statements are written
// and whose values nothing uses.
func (l *lowerer) runChain(e ast.Expr) {
	if try, ok := e.(*ast.TryExpr); ok && !l.isNilSafe(try) && l.mode != reference {
		l.tryStmt(try)
		return
	}
	l.add(l.expr(e))
}

// chainStmt writes the code for s, if it is a statement that does a call with a
// "?.", and reports whether it is.
func (l *lowerer) chainStmt(s ast.Stmt) bool {
	var e ast.Expr
	switch s := s.(type) {
	case *ast.DeferStmt:
		e = s.Call
	case *ast.ExprStmt:
		e = ast.Unparen(s.X)
	case *ast.GoStmt:
		e = s.Call
	}
	points := l.chainOf(e)
	if points == nil {
		return false
	}
	run := func() {
		l.chain(e, points, func() {
			if _, ok := s.(*ast.ExprStmt); ok {
				l.runChain(e)
			} else {
				l.add(l.simpleStmt(s))
			}
		})
	}
	if s, ok := s.(*ast.ExprStmt); ok {
		l.keepComments(s.X, run)
	} else {
		run()
	}
	return true
}

// storesChain reports whether the value of e, an operand with a "?.", can go to
// its place in the if statements: it is the zero value if they do nothing, or
// there can be a return statement after them.
func (l *lowerer) storesChain(e ast.Expr, to sink) bool {
	if to.typ == nil || !to.zeroed && !to.returns || l.closures || l.mode == reference || l.chainOf(e) == nil {
		return false
	}
	t := l.types.Info.TypeOf(e)
	return t != nil && types.Identical(t, to.typ)
}

// storeChain writes statements that use the value of e: see storesChain.
func (l *lowerer) storeChain(e ast.Expr, to sink) {
	l.chain(e, l.chainOf(e), func() { to.use(e, l.expr(e)) })
	if to.zeroed {
		return
	}
	l.gen("; ", e.End())
	end := &ast.BadExpr{From: e.End(), To: e.End()} // something in its place
	l.given[end] = zeroType(to.typ)
	to.use(end, gen(l.zero(to.typ, e.End()), l.offset(e.End())))
}

// zeroType returns the type that the code of zero for a value of type t has by
// itself.
func zeroType(t types.Type) types.Type {
	if isTypeParam(types.Unalias(t)) {
		return t
	}
	switch u := t.Underlying().(type) {
	case *types.Basic:
		switch info := u.Info(); {
		case info&types.IsNumeric != 0:
			return types.Typ[types.UntypedInt]
		case info&types.IsString != 0:
			return types.Typ[types.UntypedString]
		case info&types.IsBoolean != 0:
			return types.Typ[types.UntypedBool]
		}
	case *types.Struct, *types.Array:
		return t
	}
	return types.Typ[types.UntypedNil]
}

// inlineChain returns the code for e, a condition with a "?.", as part of an
// expression, if it can be:
//
//	user?.Admin
//
//	user != nil && user.Admin
//
// The conditions of before hold when it is evaluated: see condAfter.
func (l *lowerer) inlineChain(e ast.Expr, before []ast.Expr) (c code, ok bool) {
	if !l.inlinesChain(e) {
		return nil, false
	}
	t := l.chainOf(e)[0]
	x := l.expr(t.X)
	if l.isChecked(t.X, before, false) {
		l.points[t] = x
	} else {
		c = append(c, x...)
		c = append(c, l.source(t.X.End(), t.Question)...)
		c = append(c, gen(" != "+l.builtin("nil", t.Question)+" && ", l.offset(t.Question))...)
		l.points[t] = x.repeat()
	}
	l.opened[e] = true
	defer delete(l.opened, e)
	return append(c, l.expr(e)...), true
}

// inlines reports whether the code of cond for e needs no statements before it.
func (l *lowerer) inlines(e ast.Expr) bool {
	if !l.hoists[e] {
		return true
	}
	switch x := e.(type) {
	case *ast.BinaryExpr:
		return isLogical(x) && l.inlines(x.X) && l.inlines(x.Y)
	case *ast.ParenExpr:
		return l.inlines(x.X)
	case *ast.UnaryExpr:
		return x.Op == token.NOT && l.inlines(x.X)
	}
	return l.inlinesChain(e)
}

// inlinesChain reports whether inlineChain can write e.
func (l *lowerer) inlinesChain(e ast.Expr) bool {
	points := l.chainOf(e)
	if len(points) != 1 || !l.isLocal(points[0].X) || !l.readsFirst(points[0], e) {
		return false
	}
	for _, x := range pathTo(points[0], e) {
		list := operandsOf(x)
		if call, ok := x.(*ast.CallExpr); ok && l.early(call) > 0 {
			return false
		}
		if _, ok := x.(*ast.TryExpr); ok || slices.ContainsFunc(list[min(1, len(list)):], func(x ast.Expr) bool { return l.hoists[x] }) {
			return false
		}
	}
	return true
}

// isChecked reports whether the conditions of before, which hold, say that e, a
// local variable, is not nil: those with a "?." after it, and the comparisons with
// nil unless onlyChains is set.
func (l *lowerer) isChecked(e ast.Expr, before []ast.Expr, onlyChains bool) bool {
	variable := func(e ast.Expr) types.Object {
		if id, ok := ast.Unparen(e).(*ast.Ident); ok {
			return l.types.Info.Uses[id]
		}
		return nil
	}
	v := variable(e)
	for _, c := range slices.Backward(conjuncts(before...)) {
		if l.canChange(c) {
			return false // it can be another value now
		}
		if points := l.chainOf(c); points != nil && variable(points[0].X) == v {
			return true
		}
		if x := l.nilChecked(c); x != nil && !onlyChains && variable(x) == v {
			return true
		}
	}
	return false
}

// conjuncts returns the conditions that hold if all those of list do.
func conjuncts(list ...ast.Expr) []ast.Expr {
	var all []ast.Expr
	for _, e := range list {
		e = ast.Unparen(e)
		if x, ok := e.(*ast.BinaryExpr); ok && x.Op == token.LAND {
			all = append(all, conjuncts(x.X, x.Y)...)
		} else {
			all = append(all, e)
		}
	}
	return all
}

// nilChecked returns the local variable v if e is v != nil. Otherwise it returns
// nil.
func (l *lowerer) nilChecked(e ast.Expr) ast.Expr {
	x, ok := ast.Unparen(e).(*ast.BinaryExpr)
	if !ok || x.Op != token.NEQ {
		return nil
	}
	a, b := x.X, x.Y
	if l.types.Info.Types[a].IsNil() {
		a, b = b, a
	}
	if !l.types.Info.Types[b].IsNil() || !l.isLocal(a) {
		return nil
	}
	return a
}

// coalesce writes an if statement for e, a ?? b, that uses the value of one of
// them in each branch.
func (l *lowerer) coalesce(e *ast.CoalesceExpr, to sink) {
	info := l.needTypes()
	left, typ := info.TypeOf(e.X), info.TypeOf(e)
	value, last := types.Fallible(left)
	if value != nil {
		left = value
	}
	other := to
	if typ != nil {
		other = l.converted(to, typ)
	}
	use := func(c code) {
		if left != nil && typ != nil && types.Dereferences(left, typ) {
			star := &ast.StarExpr{Star: e.X.Pos(), X: e.X}
			l.given[star] = typ
			to.use(star, append(gen("*", l.offset(star.Star)), c...))
			return
		}
		other.use(e.X, c)
	}

	x := ast.Unparen(e.X)
	points := l.chainOf(x)
	index, _ := x.(*ast.IndexExpr)
	inMap := index != nil && info.TypeOf(index.X) != nil && types.IsMap(info.TypeOf(index.X))
	switch {
	case value != nil:
		use(l.fallible(e, x, points, value, last))
	case l.optionalOf(x) != nil && points == nil:
		use(l.isPresent(e.X, e.OpPos))
	case left == nil || points == nil && !inMap && !types.HasNil(left):
		l.fail(e)
		name := l.newName() // in an Editor translation
		c := l.expr(e.X)
		others := ""
		if t, ok := left.(*types.Tuple); ok {
			others = strings.Repeat(", _", max(0, t.Len()-1))
		}
		if sel, ok := e.X.(*ast.SelectorExpr); ok && sel.Sel.Name == "" { // go/parser needs a brace after the dot
			l.gen("if "+name+" := func() any { return ", e.X.Pos())
			l.add(c)
			l.gen(" }(); 0 == 0 { ", e.X.End())
		} else {
			l.gen("if "+name+others+" := ", e.X.Pos())
			l.add(l.inHeader(e.X, c))
			l.gen("; 0 == 0 { ", e.X.End())
		}
		use(l.ref(name, e.X))
	case types.HasNil(left):
		use(l.notNil(e.X, e.OpPos, true))
	case points == nil:
		c := l.expr(x)
		name := l.newName()
		ok := l.okName()
		l.gen("if "+name+", "+ok+" := ", e.X.Pos())
		l.add(l.inHeader(x, c))
		l.gen("; "+ok+" { ", e.OpPos)
		use(l.ref(name, e.X))
	default:
		use(l.foundChain(e, x, points, inMap))
	}

	l.gen(" } else { ", e.OpPos)
	l.markAt(e.OpPos + token.Pos(len("??")))
	l.comments(e.X.End(), e.OpPos)
	l.right(e.OpPos+token.Pos(len("??")), e.Y, other)
	l.gen(" }", e.End())
}

// right writes the comments from from, the end of an operator, to e, its right, and the
// statements that use the value of e. If somebody is writing it, the place for the cursor
// is before what is missing.
func (l *lowerer) right(from token.Pos, e ast.Expr, to sink) {
	if _, ok := e.(*ast.BadExpr); ok && l.mode == Editor {
		to.use(e, append(l.source(from, e.Pos()), l.expr(e)...))
		return
	}
	l.comments(from, e.Pos())
	l.begins(e, false)
	l.store(e, to)
}

// fallible writes the beginning of the if statement for e, x ?? y, up to its brace, where
// x is a call that returns a value and last, an error, an enum of them or a bool that says whether
// it is there: see types.Fallible. If points is not empty, they are the "?." of x. It returns
// the code for the value in the if statement.
func (l *lowerer) fallible(e *ast.CoalesceExpr, x ast.Expr, points []*ast.TryExpr, value, last types.Type) code {
	// succeeds returns the condition for when the call says that the value is there.
	succeeds := func(name string) string {
		if isFailure(last) {
			return name + " == " + l.builtin("nil", e.OpPos)
		}
		return name
	}
	lastName := func() string {
		if isFailure(last) {
			return l.errorNameInIf(last)
		}
		return l.okName()
	}

	name, ok := l.newName(), ""
	if points == nil {
		c := l.expr(x)
		ok = lastName()
		l.gen("if "+name+", "+ok+" := ", e.X.Pos())
		l.add(l.inHeader(x, c))
		l.gen("; "+succeeds(ok), e.OpPos)
	} else {
		// If a nil skips the call, there is no error, but no value either.
		ok = l.newName()
		typ := l.builtin("bool", x.Pos())
		if !isFailure(last) {
			typ = l.chainType(last, x)
		}
		l.gen("var "+name+" "+l.chainType(value, x)+"; var "+ok+" "+typ+"; ", x.Pos())
		l.chain(x, points, func() {
			if !isFailure(last) {
				l.setChain(name+", "+ok, x)
				return
			}
			c := l.expr(x)
			result, err := l.newName(), l.errorNameInIf(last)
			l.gen("if "+result+", "+err+" := ", x.Pos())
			l.add(l.inHeader(x, c))
			l.gen("; "+succeeds(err)+" { "+name+", "+ok+" = "+result+", "+l.builtin("true", x.End())+" }", x.End())
		})
		l.gen("; if "+ok, e.OpPos)
	}
	if types.HasNil(value) {
		l.gen(" && "+name+" != "+l.builtin("nil", e.OpPos), e.OpPos)
	}
	l.gen(" { ", e.OpPos)
	return l.ref(name, e.X)
}

// foundChain writes the beginning of the if statement for e, x ?? y, up to its
// brace, where the "?." of x are points and x is never nil, so that only they can
// tell whether there is a value, or the map that it comes from if inMap is set.
// It returns the code for the value in the if statement.
func (l *lowerer) foundChain(e *ast.CoalesceExpr, x ast.Expr, points []*ast.TryExpr, inMap bool) code {
	last := points[len(points)-1]
	field := l.optionalOf(x)
	if !inMap && l.mode != reference && (field == nil || isPathAfter(last, x)) {
		l.opened[x] = true
		defer delete(l.opened, x)
		if len(points) == 1 {
			l.points[last] = l.ifNotNil(last.X, last.Question, l.readsFirst(last, x))
			c := l.foundValue(e, x)
			l.comments(last.X.End(), last.Question)
			return c
		}
		// The value before the last "?." is nil if the others skip it.
		if text, _ := l.typeText(l.types.Info.TypeOf(last.X), x.Pos(), "", ""); text != "" {
			name := l.newName()
			l.gen("var "+name+" "+text+"; ", x.Pos())
			l.chain(x, points[:len(points)-1], func() {
				c := l.expr(last.X)
				l.gen(name+" = ", last.X.Pos())
				l.add(c)
			})
			l.opened[x] = true
			c := l.ref(name, last.X)
			l.points[last] = c.repeat()
			l.gen("; if ", last.X.End())
			l.add(c)
			l.gen(" != "+l.builtin("nil", e.OpPos), e.OpPos)
			return l.foundValue(e, x)
		}
		delete(l.opened, x)
	}
	name, found := l.newName(), l.newName()
	l.gen("var "+name+" "+l.chainType(l.types.Info.TypeOf(x), x)+"; var "+found+" "+l.builtin("bool", x.Pos())+"; ", x.Pos())
	l.chain(x, points, func() {
		if field != nil {
			c := l.isPresent(x, x.End())
			l.gen(name+", "+found+" = ", x.End())
			l.add(c)
			l.gen(", "+l.builtin("true", x.End())+" }", x.End())
			return
		}
		l.setChain(name+", "+found, x)
		if !inMap {
			l.gen(", "+l.builtin("true", x.End()), x.End())
		}
	})
	l.gen("; if "+found+" { ", e.OpPos)
	return l.ref(name, x)
}

// converted returns a sink that does with a value what to does after it is
// converted to typ, if it would be something else in the place where it goes. In
//
//	var x any = small ?? 1 // small is a *int8
//
// that place takes any type, and 1 alone would be an int.
func (l *lowerer) converted(to sink, typ types.Type) sink {
	if to.typ != nil && types.Identical(to.typ, typ) || types.IsInterface(typ) && !isTypeParam(typ) {
		return to
	}
	c := to
	c.typ = typ
	c.zeroed = false
	c.use = func(v ast.Expr, value code) {
		if l.changesType(v, typ) {
			text, err := l.typeText(typ, v.Pos(), "cannot name the type of this ??", "assign it to a variable of that type")
			if err != nil {
				l.problem(err)
			} else if text == "" {
				l.failed()
			}
			if text != "" {
				if strings.ContainsFunc(text, func(r rune) bool { return r != '_' && r != '.' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
					text = "(" + text + ")"
				}
				open, end := "(", ")"
				if _, ok := v.(*ast.ParenExpr); ok && strings.HasPrefix(l.text(value), "(") {
					open, end = "", ""
				}
				value = slices.Concat(gen(text+open, l.offset(v.Pos())), value, gen(end, l.offset(v.End())))
			}
		}
		to.use(v, value)
	}
	return c
}

// changesType reports whether v, a value that can be assigned to a variable of
// type typ, can have another type where the code does not say it.
func (l *lowerer) changesType(v ast.Expr, typ types.Type) bool {
	t := l.given[v]
	if t == nil {
		t = l.untyped(v)
	}
	if t == nil {
		tv, ok := l.types.Info.Types[v]
		if !ok {
			return false // it is from converted
		}
		if t = tv.Type; tv.IsNil() {
			return true
		}
	}
	return t == types.Typ[types.UntypedNil] || !types.Identical(types.Default(t), typ)
}

// untyped returns the type that e has without the place where it is, if it is an
// untyped one: for the type checker, it is the one that the place gives to it.
// Otherwise it returns nil.
func (l *lowerer) untyped(e ast.Expr) types.Type {
	constant := func(id *ast.Ident) types.Type {
		if c, ok := l.types.Info.Uses[id].(*types.Const); ok {
			if t, ok := c.Type().(*types.Basic); ok && t.Info()&types.IsUntyped != 0 {
				return t
			}
		}
		return nil
	}
	// together returns the type of an operation with the values of list.
	together := func(list ...ast.Expr) types.Type {
		var all types.Type
		for _, e := range list {
			t, _ := l.untyped(e).(*types.Basic)
			if t == nil {
				return nil
			}
			if all == nil || t.Kind() > all.(*types.Basic).Kind() {
				all = t
			}
		}
		return all
	}
	switch e := ast.Unparen(e).(type) {
	case *ast.BasicLit:
		switch e.Kind {
		case token.INT:
			return types.Typ[types.UntypedInt]
		case token.CHAR:
			return types.Typ[types.UntypedRune]
		case token.FLOAT:
			return types.Typ[types.UntypedFloat]
		case token.IMAG:
			return types.Typ[types.UntypedComplex]
		case token.STRING:
			return types.Typ[types.UntypedString]
		}
	case *ast.Ident:
		return constant(e)
	case *ast.SelectorExpr:
		return constant(e.Sel)
	case *ast.UnaryExpr:
		if e.Op != token.AND && e.Op != token.ARROW {
			return l.untyped(e.X)
		}
	case *ast.BinaryExpr:
		switch e.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
			return types.Typ[types.UntypedBool]
		case token.SHL, token.SHR:
			return l.untyped(e.X)
		}
		return together(e.X, e.Y)
	case *ast.InExpr, *ast.IsExpr:
		return types.Typ[types.UntypedBool]
	case *ast.CallExpr:
		id, _ := ast.Unparen(e.Fun).(*ast.Ident)
		if id == nil || l.types.Info.Types[e].Value == nil {
			return nil
		}
		if b, ok := l.types.Info.Uses[id].(*types.Builtin); ok {
			switch t := together(e.Args...); b.Name() {
			case "complex":
				if t != nil {
					return types.Typ[types.UntypedComplex]
				}
			case "imag", "real":
				if t != nil {
					return types.Typ[types.UntypedFloat]
				}
			case "max", "min":
				return t
			}
		}
	}
	return nil
}

// isCoalesce reports whether s is an assignment with "??=".
func isCoalesce(s ast.Stmt) bool {
	a, ok := s.(*ast.AssignStmt)
	return ok && a.Coalesce
}

// coalesceAssign writes the if statement for s, a ??= b.
func (l *lowerer) coalesceAssign(s *ast.AssignStmt) {
	info := l.needTypes()
	if len(s.Lhs) != 1 || len(s.Rhs) != 1 { // an Editor translation
		l.fail(s)
		lhs := l.operands(s.Pos(), s.TokPos, s.Lhs)
		rhs := l.operands(s.Rhs[0].Pos(), s.End(), s.Rhs) // what goes before it, goes before all
		l.add(lhs)
		l.gen("= ", s.TokPos)
		l.add(rhs)
		return
	}
	lhs, rhs := s.Lhs[0], s.Rhs[0]
	typ := info.TypeOf(lhs)
	index, _ := ast.Unparen(lhs).(*ast.IndexExpr)
	inMap := index != nil && info.TypeOf(index.X) != nil && types.IsMap(info.TypeOf(index.X))
	end := s.TokPos + token.Pos(len("??="))
	if typ == nil || typ == types.Typ[types.Invalid] {
		// In an Editor translation, the left can end in a dot: go/parser needs a brace there.
		l.fail(s)
		c := l.expr(lhs)
		l.gen("if 0 == 0 { _ = ", s.Pos())
		l.add(c)
		l.gen(" }; ", lhs.End())
		l.right(end, rhs, sink{use: func(v ast.Expr, c code) {
			l.gen("_ = ", v.Pos())
			l.add(c)
		}})
		return
	}
	field := l.optionalOf(lhs)
	canBeMissing := inMap || types.HasNil(typ) || field != nil
	if !canBeMissing {
		l.fail(s)
	}

	isChanged := l.changedBy(rhs)
	var place code
	before := l.capture(func() { place = l.place(lhs, isChanged) })
	if len(before) > 0 && l.fn.hasGoto { // see changedStmt
		l.gen("{ ", s.Pos())
		defer l.gen(" }", s.End())
	}
	l.add(before)
	l.gen("if ", s.Pos())
	switch {
	case !canBeMissing: // an Editor translation
		l.gen("0 == 0 { ", s.Pos())
	case field != nil:
		l.gen("!", s.Pos())
		l.add(l.inHeader(lhs, place))
		l.gen(".Set { ", s.TokPos)
		place = place.repeat()
	case types.HasNil(typ):
		l.add(l.inHeader(lhs, place))
		l.gen(" == "+l.builtin("nil", s.TokPos)+" { ", s.TokPos)
		place = place.repeat()
	default:
		ok := l.okName()
		l.gen("_, "+ok+" := ", s.Pos())
		l.add(l.inHeader(lhs, place))
		l.gen("; !"+ok+" { ", s.TokPos)
		place = place.repeat()
	}
	l.markAt(end)
	l.comments(lhs.End(), s.TokPos)
	to := sink{
		typ:    typ,
		zeroed: !inMap && field == nil && isChanged == nil,
		use: func(v ast.Expr, c code) {
			if field != nil {
				l.giveField(lhs, place, v, c)
			} else if head, c := l.notItself(lhs, v, place, c); head != nil {
				l.add(head)
				l.add(c)
			} else {
				l.add(place)
				l.gen(" = ", v.Pos())
				l.add(c)
			}
			place = place.repeat() // there can be others, in the branches
		},
	}
	hidden := false // the left would have another meaning in a branch of the right
	for name := range l.declaredIn(rhs) {
		hidden = hidden || l.needsName(lhs, name)
	}
	if hidden && !l.neverGoesOn(rhs) && !l.types.Info.NoValues[ast.Unparen(rhs)] { // otherwise, nothing writes the left there
		l.comments(end, rhs.Pos())
		to.use(rhs, l.expr(rhs))
	} else {
		l.right(end, rhs, to)
	}
	l.gen(" }", s.End())
}

// changedBy returns a function that reports whether e, the right of a "??=", can change the value
// of another expression, or nil if it changes nothing.
func (l *lowerer) changedBy(e ast.Expr) func(ast.Expr) bool {
	assigned := l.assignedIn(e)
	if assigned == nil && !l.canChange(e) && !l.callsUnseen(e) {
		return nil
	}
	changing := maps.Clone(l.callsChange())
	maps.Copy(changing, assigned)
	return func(e ast.Expr) bool { return !l.isSame(e, changing) }
}

// ReadsOnce reports whether it is not the same to evaluate left twice, once before right and once
// after it, as the if statement for a missing value does, and only once, as left ??= right does.
func (f *Source) ReadsOnce(t *Types, left, right ast.Expr) bool {
	l := &lowerer{Source: f, mode: Plain, types: t, names: make(map[string]bool)}
	if l.canChange(left) {
		return true
	}
	isChanged := l.changedBy(right)
	if isChanged == nil {
		return false
	}
	var visit func(e ast.Expr) bool
	visit = func(e ast.Expr) bool { // as place
		switch e := e.(type) {
		case *ast.IndexExpr:
			return visit(e.X) || isChanged(e.Index)
		case *ast.ParenExpr:
			return visit(e.X)
		case *ast.SelectorExpr:
			return visit(e.X)
		case *ast.StarExpr:
			return visit(e.X)
		case *ast.Ident:
			return false
		}
		return isChanged(e)
	}
	return visit(left)
}

// notItself returns the code for the left of an assignment of v, whose code is c, to lhs, if they
// are the same: go vet would not like x = x. head is nil if they are not, and what has the
// assignment needs no other left.
func (l *lowerer) notItself(lhs, v ast.Expr, place, c code) (head, value code) {
	if !l.same(lhs, v) && l.text(place) != l.text(c) {
		return nil, c
	}
	if _, ok := lhs.(*ast.Ident); ok {
		return gen("_ = ", l.offset(v.Pos())), c
	}
	return slices.Concat(place, gen(" = ", l.offset(v.Pos()))), slices.Concat(gen("(", l.offset(v.Pos())), c, gen(")", l.offset(v.End())))
}

// callsUnseen reports whether the evaluation of e calls something that is not in a call of its
// code, which can change a variable: the function of a range statement, what another goroutine
// did before it sent a value, the Close of a use, the method Is or As of an error, or the method
// UnmarshalText of what a pattern reads from a text.
func (l *lowerer) callsUnseen(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.RangeStmt:
			t := l.types.Info.TypeOf(n.X)
			if t == nil {
				break // an error
			}
			switch t.Underlying().(type) {
			case *types.Signature, *types.Chan:
				found = true
			}
			found = found || isTypeParam(t)
		case *ast.UseStmt, *ast.GoForExpr:
			found = true
		case *ast.StringExpr:
			found = found || l.unmarshals(n)
		case ast.Expr:
			found = found || isErrorPattern(l.types.Info.Patterns[n])
		}
		return !found
	})
	return found
}

// assignInHeader returns the code for s, a ??= b or one of those of inParts, in the header of a
// statement, which is before it.
func (l *lowerer) assignInHeader(s *ast.AssignStmt) code {
	write := l.assignParts
	if s.Coalesce {
		write = l.coalesceAssign
	}
	if l.mode != reference {
		write(s)
		l.gen("; ", s.End())
		return nil
	}
	return l.capture(func() {
		savedFn, savedClosures := l.fn, l.closures
		l.fn, l.closures = &function{results: 1}, false
		l.gen("func() { ", s.Pos())
		write(s)
		l.gen(" }()", s.End())
		l.fn, l.closures = savedFn, savedClosures
	})
}

// place returns the code for e, the left of a "??=", which its statement has twice. It
// writes the statements that evaluate what has to be evaluated once: the calls, and what the
// right changes of the indexes and of other values, such as that of a type assertion, which is
// a pointer, a map or a slice. They are not for the variable, the map or the slice where the
// value goes: like those that people write, the statement reads it again. isChanged is for the
// right: see changedBy.
func (l *lowerer) place(e ast.Expr, isChanged func(ast.Expr) bool) code {
	in := func(x ast.Expr, c code) code { // e with the code c for x
		return slices.Concat(l.source(e.Pos(), x.Pos()), c, l.source(x.End(), e.End()))
	}
	isRead := func(x ast.Expr) bool { return l.mode == reference || isChanged != nil && isChanged(x) } // here, and not later
	if l.chainOf(e) == nil {
		switch x := e.(type) {
		case *ast.IndexExpr:
			c := l.place(x.X, isChanged)
			at := l.evaluate(x.Index)
			if !isName(at) && l.types.Info.Types[x.Index].Value == nil && isRead(x.Index) {
				if hasOwnType(x.Index) {
					at = l.define(x.Index, at)
				} else {
					at = l.defineTyped(x.Index, l.typeAt(x.Index, x.Index.Pos()), at)
				}
			}
			return slices.Concat(c, l.source(x.X.End(), x.Index.Pos()), at, l.source(x.Index.End(), x.End()))
		case *ast.ParenExpr:
			c := l.place(x.X, isChanged)
			if isName(c) {
				return c
			}
			return in(x.X, c)
		case *ast.SelectorExpr:
			return in(x.X, l.place(x.X, isChanged))
		case *ast.StarExpr:
			return in(x.X, l.place(x.X, isChanged))
		}
	}
	if l.mode == reference && l.ordered(e) {
		return l.define(e, l.expr(e))
	}
	c := l.evaluate(e)
	if _, isVariable := e.(*ast.Ident); !isVariable && !isName(c) && isRead(e) {
		return l.define(e, c)
	}
	return c
}

// hasOwnType reports whether e, which is not a constant, has a type by itself. The one of a
// comparison or a shift can come from where it is.
func hasOwnType(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.BinaryExpr:
		switch e.Op {
		case token.ADD, token.SUB, token.MUL, token.QUO, token.REM, token.AND, token.OR, token.XOR, token.AND_NOT:
			return hasOwnType(e.X) && hasOwnType(e.Y)
		}
		return false
	case *ast.UnaryExpr:
		return e.Op != token.NOT && hasOwnType(e.X)
	}
	return true
}

// assignedIn returns the variables to which the blocks of e assign. It is nil if there are
// none.
func (l *lowerer) assignedIn(e ast.Expr) map[types.Object]bool {
	var found map[types.Object]bool
	assign := func(list ...ast.Expr) {
		for _, e := range list {
			if e == nil {
				continue
			}
			if found == nil {
				found = make(map[types.Object]bool)
			}
			if v := l.variableOf(e); v != nil {
				found[v] = true
			}
		}
	}
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.AssignStmt:
			if n.Tok != token.DEFINE {
				assign(n.Lhs...)
			}
		case *ast.IncDecStmt:
			assign(n.X)
		case *ast.RangeStmt:
			if n.Tok == token.ASSIGN {
				assign(n.Key, n.Value)
			}
		}
		return true
	})
	return found
}

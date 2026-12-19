package transpile

import (
	"go/token"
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
	c := l.notNil(t.X, t.Question, l.readsFirst(t, chain))
	l.points[t] = c
}

// notNil writes the beginning of an if statement for when e is not nil, up to its
// brace, and returns the code for its value there. again tells whether a variable
// can be read again instead of keeping its value. at is the position of the
// operator.
func (l *lowerer) notNil(e ast.Expr, at token.Pos, again bool) code {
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
	l.gen(" != nil { ", at)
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
	if !ok {
		l.fail(e)
		l.add(l.unguarded(e, points))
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
	l.chain(e, points, func() {
		if _, ok := s.(*ast.ExprStmt); ok {
			l.runChain(e)
		} else {
			l.add(l.simpleStmt(s))
		}
	})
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
	to.use(end, gen(l.zero(to.typ, e.End()), l.offset(e.End())))
}

// inlineChain returns the code for e, a condition with a "?.", as part of an
// expression, if it can be:
//
//	user?.Admin
//
//	user != nil && user.Admin
func (l *lowerer) inlineChain(e ast.Expr) (c code, ok bool) {
	points := l.chainOf(e)
	if len(points) != 1 || !l.isLocal(points[0].X) || !l.readsFirst(points[0], e) {
		return nil, false
	}
	t := points[0]
	for _, x := range pathTo(t, e) {
		list := operandsOf(x)
		if _, ok := x.(*ast.TryExpr); ok || slices.ContainsFunc(list[min(1, len(list)):], func(x ast.Expr) bool { return l.hoists[x] }) {
			return nil, false
		}
	}
	x := l.expr(t.X)
	c = append(c, x...)
	c = append(c, gen(" != nil && ", l.offset(t.Question))...)
	l.points[t] = x.repeat()
	l.opened[e] = true
	defer delete(l.opened, e)
	return append(c, l.expr(e)...), true
}

// coalesce writes an if statement for e, a ?? b, that uses the value of one of
// them in each branch.
func (l *lowerer) coalesce(e *ast.CoalesceExpr, to sink) {
	info := l.needTypes()
	left, typ := info.TypeOf(e.X), info.TypeOf(e)
	other := to
	if typ != nil {
		other = l.converted(to, typ)
	}
	use := func(c code) {
		if left != nil && typ != nil && types.Dereferences(left, typ) {
			star := &ast.StarExpr{Star: e.X.Pos(), X: e.X}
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
	case left == nil || points == nil && !inMap && !types.HasNil(left):
		l.fail(e)
		name := l.newName() // in an Editor translation
		c := l.expr(e.X)
		l.gen("if "+name+" := ", e.X.Pos())
		l.add(l.inHeader(e.X, c))
		l.gen("; 0 == 0 { ", e.X.End())
		use(l.ref(name, e.X))
	case types.HasNil(left):
		use(l.notNil(e.X, e.OpPos, true))
	case points == nil:
		c := l.expr(x)
		name, ok := l.newName(), "ok"
		if l.mode == Editor || l.names[ok] {
			ok = l.newName()
		}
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
	l.comments(e.OpPos+token.Pos(len("??")), e.Y.Pos())
	l.store(e.Y, other)
	l.gen(" }", e.End())
}

// foundChain writes the beginning of the if statement for e, x ?? y, up to its
// brace, where the "?." of x are points and x is never nil, so that only they can
// tell whether there is a value, or the map that it comes from if inMap is set.
// It returns the code for the value in the if statement.
func (l *lowerer) foundChain(e *ast.CoalesceExpr, x ast.Expr, points []*ast.TryExpr, inMap bool) code {
	last := points[len(points)-1]
	if !inMap && l.mode != reference {
		l.opened[x] = true
		defer delete(l.opened, x)
		if len(points) == 1 {
			l.guard(last, x)
			return l.expr(x)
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
			l.gen(" != nil { ", e.OpPos)
			return l.expr(x)
		}
		delete(l.opened, x)
	}
	name, found := l.newName(), l.newName()
	l.gen("var "+name+" "+l.chainType(l.types.Info.TypeOf(x), x)+"; var "+found+" bool; ", x.Pos())
	l.chain(x, points, func() {
		l.setChain(name+", "+found, x)
		if !inMap {
			l.gen(", true", x.End())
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
				value = slices.Concat(gen(text+"(", l.offset(v.Pos())), value, gen(")", l.offset(v.End())))
			}
		}
		to.use(v, value)
	}
	return c
}

// changesType reports whether v, a value that can be assigned to a variable of
// type typ, can have another type where the code does not say it.
func (l *lowerer) changesType(v ast.Expr, typ types.Type) bool {
	tv, ok := l.types.Info.Types[v]
	if !ok {
		return false // it is from converted or coalesce
	}
	if tv.IsNil() {
		return true
	}
	if tv.Value == nil {
		return !types.Identical(tv.Type, typ)
	}
	var kind types.BasicKind
	switch v := ast.Unparen(v).(type) {
	case *ast.BasicLit:
		switch v.Kind {
		case token.INT:
			kind = types.Int
		case token.FLOAT:
			kind = types.Float64
		case token.STRING:
			kind = types.String
		}
	case *ast.Ident:
		if (v.Name == "true" || v.Name == "false") && !l.declared[v.Name] {
			kind = types.Bool
		}
	}
	return !types.Identical(typ, types.Typ[kind])
}

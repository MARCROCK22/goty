package transpile

import (
	"bytes"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Conditions with "is". A variant without data is a comparison:
//
//	level is Low && shape is Empty
//
//	level == LevelLow && shape == (ShapeEmpty{})
//
// The others are type assertions, in the header of an if statement if they can:
//
//	if shape is Shape.Circle(r) && ready { a(r) } else { b() }
//
//	if tmp1, ok := shape.(ShapeCircle); ok && ready {
//		r := tmp1.R
//		a(r)
//	} else {
//		b()
//	}
//
// The variables are only in the block of that statement, so a condition that has
// them, or that comes before the "is", takes one more. If there is an "else", what
// says that they were all true is another variable, unless the block leaves:
//
//	if shape is Shape.Circle(r) && r > 2 { a(r) } else { b() }
//
//	tmp1 := false
//	if tmp2, ok := shape.(ShapeCircle); ok {
//		r := tmp2.R
//		if r > 2 {
//			tmp1 = true
//			a(r)
//		}
//	}
//	if !tmp1 {
//		b()
//	}

// isComparison reports whether e is a comparison in Go, or a call of errors.Is or
// errors.As without a variable; or several of them, for the parts of a value that needs no
// variable.
func (l *lowerer) isComparison(e *ast.IsExpr) bool {
	known := l.afterIs(e)
	if isText(e.Pattern) {
		_, r := l.isMatcher(e)
		return known != nil && len(r.tests) == 1 && !r.tests[0].needsIf()
	}
	if isParts(e.Pattern) {
		n := l.onlyConditions(e)
		return n == 1 || n > 1 && !l.apart(e)
	}
	if isErrorPattern(known) {
		return !isNamedAs(e.Pattern, known) && !l.isVariantAs(e.Pattern, known)
	}
	return known != nil && known.Variant != nil && len(known.Variant.Params()) == 0
}

// onlyConditions returns how many conditions say that e is true, whose pattern is for the
// parts of the value, or 0 if it takes something else: a variable, or statements. In an Editor
// translation it does, for a use of the names in the pattern.
func (l *lowerer) onlyConditions(e *ast.IsExpr) int {
	if l.mode == Editor || l.types.Info.Patterns[e.Pattern] == nil {
		return 0
	}
	_, r := l.isMatcher(e)
	n := len(r.tests)
	if len(r.vars) > 0 || l.usesParts(e.Pattern) || n > 1 && (l.mode == reference || l.isOtherBool(e)) ||
		slices.ContainsFunc(r.tests, func(t test) bool { return t.known == nil || t.needsIf() && !t.isEmpty() }) {
		return 0
	}
	return n
}

// isEmpty reports whether the test is that of a variant without data.
func (t test) isEmpty() bool { return t.isVariant() && len(t.known.Variant.Params()) == 0 }

// partsComparison is comparison for a pattern for the parts of the value.
func (l *lowerer) partsComparison(e *ast.IsExpr, x code, op token.Token) code {
	m, r := l.isMatcher(e)
	r.tests = l.newLengths(e, r.tests)
	m.x = l.primary(e.X, x)
	if p := l.pointerOf(e.X); p != nil && !isName(x) {
		m.pointer, m.x = p, x
	}
	if len(r.tests) == 1 {
		return m.testCode(r.tests[0], op == token.NEQ, l.isOtherBool(e))
	}
	m.v = m.x
	start, end := "", ""
	switch {
	case op == token.NEQ:
		start, end = "!(", ")"
	case !l.andBare[e]:
		start, end = "(", ")"
	}
	c := gen(start, l.offset(e.Pos()))
	for i, t := range r.tests {
		if i > 0 {
			c = append(c, gen(" && ", l.offset(t.Pos()))...)
		}
		c = append(c, m.testCode(t, false, false)...)
	}
	return append(c, gen(end, l.offset(e.End()))...)
}

// A chain is the operation with && that has an "is", with its other operands, which are
// before or after it. If it is the guard of an arm, what the arm is and the value that its
// patterns are for too.
type chain struct {
	before, after []ast.Expr
	arm           *ast.Arm
	value         ast.Expr
}

// chainOf returns the chain of the expression that is the last one of stack.
func chainOf(stack []ast.Node) (c chain) {
	i := len(stack) - 2
	for ; i > 0; i-- {
		if _, ok := stack[i].(*ast.ParenExpr); ok {
			continue
		}
		b, ok := stack[i].(*ast.BinaryExpr)
		if !ok || b.Op != token.LAND {
			break
		}
		if stack[i+1] == b.Y {
			c.before = append(conditions(b.X), c.before...)
		} else {
			c.after = append(c.after, conditions(b.Y)...)
		}
	}
	if a, ok := stack[i].(*ast.Arm); ok && stack[i+1] == a.Guard {
		if e, ok := stack[i-1].(*ast.MatchExpr); ok && len(a.Patterns) == 1 {
			c.arm, c.value = a, e.X
		}
	}
	return c
}

// lengthTexts returns the conditions on lengths and pointers that say that x has the pattern p, if
// it is for the parts of a value, without blanks.
func (l *lowerer) lengthTexts(x, p ast.Expr) []string {
	if !isParts(p) || l.types.Info.Patterns[p] == nil {
		return nil
	}
	m, r := l.isMatcher(&ast.IsExpr{X: x, Is: x.End(), Pattern: p})
	m.x = gen(string(l.Src[l.offset(x.Pos()):l.offset(x.End())]), l.offset(x.Pos()))
	m.v = m.x
	var list []string
	for _, t := range r.tests {
		if !t.list && !t.notNil {
			break // it can need a statement, and the next ones what that declares
		}
		list = append(list, m.lengthText(t))
	}
	return list
}

// lengthText returns the condition on the length or the pointer that t needs, without blanks.
func (m *matcher) lengthText(t test) string {
	var b strings.Builder
	for _, p := range m.testCode(t, false, false) {
		b.WriteString(p.text)
	}
	return withoutBlanks(b.String())
}

func withoutBlanks(s string) string { return strings.Join(strings.Fields(s), "") }

// newLengths returns tests, those of e, without the ones for a length or a pointer that something
// before it in its chain has said already, as in
//
//	s is [1, ...] && s is [..., 2]
//	p != nil && p is User{Age: 30}
//
//	len(s) >= 1 && s[0] == 1 && s[len(s)-1] == 2
//	p != nil && p.Age == 30
//
// If it could be another one by then, or nothing else is left, it is written in another way:
// go vet, which runs before the tests, does not want the same condition twice.
func (l *lowerer) newLengths(e *ast.IsExpr, tests []test) []test {
	c := l.chains[e]
	if l.mode != Build && l.mode != Plain || !slices.ContainsFunc(tests, func(t test) bool { return t.list || t.notNil }) || c.arm == nil && len(c.before)+len(c.after) == 0 {
		return tests
	}
	said, again := make(map[string]bool), make(map[string]bool) // the second ones cannot go away
	add := func(texts []string, x ast.Expr, holds bool) {
		for _, text := range texts {
			if holds && l.sameNames(x, e.X) {
				said[text] = true
			} else {
				again[text] = true
			}
		}
	}
	holds := !slices.ContainsFunc(c.before, l.canChange)
	for i, x := range slices.Concat(c.before, c.after) {
		isBefore := i < len(c.before)
		if is, ok := x.(*ast.IsExpr); !ok {
			add([]string{withoutBlanks(string(l.Src[l.offset(x.Pos()):l.offset(x.End())]))}, x, holds && isBefore)
		} else if isBefore {
			add(l.lengthTexts(is.X, is.Pattern), is.X, holds)
		}
	}
	if c.arm != nil {
		values, patterns := []ast.Expr{c.value}, c.arm.Patterns
		if t, ok := c.value.(*ast.TupleExpr); ok {
			values = nil
			if p, ok := patterns[0].(*ast.TupleExpr); ok && len(p.Elts) == len(t.Elts) {
				values, patterns = t.Elts, p.Elts
			}
		}
		for i, x := range values {
			add(l.lengthTexts(x, patterns[i]), x, holds && l.isPrivate(x))
		}
	}

	m, _ := l.isMatcher(e)
	m.x = gen(string(l.Src[l.offset(e.X.Pos()):l.offset(e.X.End())]), l.offset(e.X.Pos()))
	m.v = m.x
	var left []test
	for _, t := range tests {
		if t.list || t.notNil {
			text := m.lengthText(t)
			t.other = again[text]
			if said[text] && !t.other {
				if len(tests) > 1 {
					continue
				}
				t.other = true
			}
		}
		left = append(left, t)
	}
	if len(left) == 0 {
		tests[0].other = true
		return tests[:1]
	}
	return left
}

// sameNames reports whether the names of y are the same variables in x, if x has them.
func (l *lowerer) sameNames(x, y ast.Expr) bool {
	uses := l.types.Info.Uses
	objects := make(map[string]types.Object)
	ast.Inspect(y, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			objects[id.Name] = uses[id]
		}
		return true
	})
	same := true
	ast.Inspect(x, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && objects[id.Name] != nil && uses[id] != objects[id.Name] {
			same = false
		}
		return same
	})
	return same
}

// andStands reports whether the code of an expression can be an operation with && in the place
// where it is, the last one of stack, without parentheses of its own. free tells whether it
// can also be without those that it has there.
func andStands(stack []ast.Node) (bare, free bool) {
	i := len(stack) - 2
	for i > 0 {
		if _, ok := stack[i].(*ast.ParenExpr); !ok {
			break
		}
		i--
	}
	bare = i < len(stack)-2
	child, _ := stack[i+1].(ast.Expr)
	switch n := stack[i].(type) {
	case *ast.BinaryExpr:
		free = isLogical(n)
	case *ast.CallExpr:
		free = child != n.Fun
	case *ast.Arm:
		free = child == n.Guard || child == n.X
	case *ast.IfStmt, *ast.ForStmt, *ast.ReturnStmt, *ast.AssignStmt, *ast.ValueSpec, *ast.IfExpr, *ast.LambdaExpr:
		free = true
	}
	return bare || free, free
}

// comparison returns the code for e, for which see isComparison, or for its opposite if op
// is !=. x is the one for its left operand.
func (l *lowerer) comparison(e *ast.IsExpr, x code, op token.Token) code {
	if isParts(e.Pattern) {
		return l.partsComparison(e, x, op)
	}
	m, r := l.isMatcher(e)
	if isText(e.Pattern) {
		m.x = x
		return m.testCode(r.tests[0], op == token.NEQ, l.isOtherBool(e))
	}
	known := l.afterIs(e)
	if isErrorPattern(known) {
		c := m.errorTest(e.Pattern, known, x, nil)
		if known.Kind == types.ErrorVariantPattern && l.mode == Editor && !l.canonical { // with the name of the enum
			is := gen(l.stdPackage("errors", e.Pos())+".Is(", l.offset(e.Pos()))
			l.eachEnum(e.Pattern, known, func(enum ast.Expr, args string) {
				end := l.offset(e.End())
				c = slices.Concat(is, x, gen(", ", end), l.source(enum.Pos(), enum.End()), gen(args+"(", l.offset(enum.End())),
					l.structName(known.Variant, known.Struct, patternName(e.Pattern), e.Pattern), gen("{}))", end))
			})
		}
		switch {
		case l.isOtherBool(e): // the result of the call is a bool, and that of e is untyped
			want := "true"
			if op == token.NEQ {
				want = "false"
			}
			return append(c, gen(" == "+l.builtin(want, e.End()), l.offset(e.End()))...)
		case op == token.NEQ:
			return slices.Concat(gen("!", l.offset(e.Pos())), c)
		}
		return c
	}
	var y code
	if known.Kind == types.VariantPattern {
		off := l.offset(e.Pattern.End())
		y = slices.Concat(gen("(", l.offset(e.Pattern.Pos())), l.capture(func() { m.typeCase(e.Pattern, known) }), gen("{})", off))
	} else {
		y = m.operand(e.Pattern, known)
	}
	if l.mode == Editor && !l.canonical {
		l.eachEnum(e.Pattern, known, func(enum ast.Expr, args string) {
			y = slices.Concat(l.source(enum.Pos(), enum.End()), gen(args+"(", l.offset(enum.End())), y, gen(")", l.offset(e.End())))
		})
	}
	return slices.Concat(x, l.source(e.X.End(), e.Is), gen(op.String(), l.offset(e.Is)), l.source(e.Is+token.Pos(len("is")), e.Pattern.Pos()), y)
}

// afterIs returns what the type checker says of the pattern of e, or nil if it has an error.
// But in an Editor translation, one for the value of an interface that can be a type that
// somebody is writing is as a type, for gopls to offer them there.
func (l *lowerer) afterIs(e *ast.IsExpr) *types.Pattern {
	info := l.needTypes()
	if known := info.Patterns[e.Pattern]; known != nil || l.mode != Editor {
		return known
	}
	t := info.TypeOf(e.X)
	if t == nil || !types.IsInterface(t) || isTypeParam(t) || types.EnumOf(t) != nil {
		return nil
	}
	isError := types.IsErrorType(t) // a name can be that of a variable too
	isType := false
	switch p := e.Pattern.(type) {
	case *ast.StarExpr, *ast.ArrayType, *ast.MapType, *ast.ChanType:
		isType = true
	case *ast.BadExpr:
		isType = !isError && p.Pos() == p.End()
	case *ast.Ident:
		isType = !isError && info.Uses[p] == nil
	case *ast.SelectorExpr:
		isType = !isError && info.Uses[p.Sel] == nil
	}
	if !isType {
		return nil
	}
	return &types.Pattern{Kind: types.TypePattern}
}

// isMatcher returns what writes the code for e, whose left operand it has not
// evaluated, and what its pattern needs.
func (l *lowerer) isMatcher(e *ast.IsExpr) (*matcher, *row) {
	info := l.needTypes()
	known := l.afterIs(e)
	if known == nil {
		l.fail(e.Pattern)
	}
	end := &ast.BadExpr{From: e.End(), To: e.End()}
	arm := &matchArm{Arm: &ast.Arm{Patterns: []ast.Expr{e.Pattern}, X: end}, arrow: e.End(), patterns: []*types.Pattern{known}}
	m := &matcher{l: l, e: &ast.MatchExpr{Match: e.Is, X: e.X}, arms: []*matchArm{arm}, other: l.elses[e]}
	if t := info.TypeOf(e.X); t != nil {
		m.typ = types.Default(t)
		m.enum = types.EnumOf(t)
		m.data = m.enum != nil && m.enum.HasData()
	}
	return m, m.rows(m.arms, &place{typ: m.typ})[0]
}

// conditions returns the operands of the && operations that e is made of, which hold
// if it does.
func conditions(e ast.Expr) []ast.Expr {
	switch x := ast.Unparen(e).(type) {
	case *ast.BinaryExpr:
		if x.Op == token.LAND {
			return append(conditions(x.X), conditions(x.Y)...)
		}
	case *ast.IsExpr:
		return []ast.Expr{x}
	case *ast.InExpr:
		return []ast.Expr{x}
	}
	return []ast.Expr{e}
}

// asserts reports whether e is an "is" that is not a comparison, or an "in" that asks for a key
// of a map or the opposite: its code goes in the header of an if statement, with a variable for
// its value. In a reference translation, the second one is in a function, as any other
// expression.
func (l *lowerer) asserts(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.IsExpr:
		return !l.isComparison(x)
	case *ast.InExpr:
		return l.mode != reference && l.inMap(x)
	case *ast.UnaryExpr:
		in, ok := ast.Unparen(x.X).(*ast.InExpr)
		return ok && x.Op == token.NOT && l.mode != reference && l.inMap(in)
	}
	return false
}

// binds reports whether there are variables where e holds.
func (l *lowerer) binds(e ast.Expr) bool {
	found := false
	for _, x := range conditions(e) {
		if x, ok := x.(*ast.IsExpr); ok {
			ast.Inspect(x.Pattern, func(n ast.Node) bool {
				p, _ := n.(ast.Expr)
				known := l.types.Info.Patterns[p]
				found = found || known != nil && known.Kind == types.VarPattern || isNamedAs(p, known) || isNamedType(p, known)
				return !found
			})
		}
	}
	return found
}

// isVars returns the names of the variables that can be where e holds.
func (l *lowerer) isVars(e ast.Expr) []*ast.Ident {
	var list []*ast.Ident
	for _, x := range conditions(e) {
		if x, ok := x.(*ast.IsExpr); ok {
			list = append(list, l.patternNames(x.Pattern)...)
		}
	}
	return list
}

// A step is an if statement of those for a condition: a type assertion, or more than
// one if there are patterns in the pattern, and others after it; or only these. What asks for
// a key of a map is as a type assertion.
type step struct {
	is    ast.Expr       // an IsExpr or an InExpr; or nil
	not   *ast.UnaryExpr // the operation with it, if it has to be false; or nil
	conds []ast.Expr
}

// steps returns those for the conditions in list. In an Editor translation, all that is
// after variables can have them, since somebody may be writing their names.
func (l *lowerer) steps(list []ast.Expr) []step {
	var all []step
	for len(list) > 0 {
		var s step
		var vars []*ast.Ident
		if l.asserts(list[0]) {
			s.is, list = ast.Unparen(list[0]), list[1:]
			if x, ok := s.is.(*ast.UnaryExpr); ok {
				s.is, s.not = ast.Unparen(x.X), x
			}
			vars = l.isVars(s.is)
			if is, ok := s.is.(*ast.IsExpr); ok && isText(is.Pattern) {
				if m, r := l.isMatcher(is); m.inHeaders(r) {
					vars = nil // they are in the header where the conditions are
				}
			}
		}
		parts := false // the code for the variables is after the conditions
		if x, ok := s.is.(*ast.IsExpr); ok {
			parts = vars != nil && containsParts(x.Pattern)
		}
		for len(list) > 0 && !l.asserts(list[0]) {
			c := list[0]
			if parts && l.runs(c) || l.mode == reference && s.is != nil || l.mode == Editor && vars != nil || (s.is != nil || s.conds != nil) && !l.inlines(c) ||
				slices.ContainsFunc(vars, func(v *ast.Ident) bool { return hasIdent(c, v.Name) }) {
				break
			}
			s.conds, list = append(s.conds, c), list[1:]
		}
		all = append(all, s)
	}
	return all
}

// isOne reports whether the steps are one if statement, which can have an "else". A
// variant, a variable for errors.As and a type need an if statement each.
func (l *lowerer) isOne(steps []step) bool {
	if len(steps) != 1 {
		return false
	}
	levels := 0
	var visit func(p ast.Expr)
	visit = func(p ast.Expr) {
		known := l.types.Info.Patterns[p]
		t := l.newTest(p, known, nil)
		if isText(p) {
			if t.needsIf() && asks(known) {
				levels++
				t = l.newTest(p, unasked(known), nil)
			}
			for _, s := range t.text {
				if s.needsIf() {
					levels++
				}
			}
			return
		}
		if t.needsIf() {
			levels++
		}
		for _, d := range ast.PatternParts(p) {
			visit(d)
		}
	}
	if e, ok := steps[0].is.(*ast.IsExpr); ok {
		visit(e.Pattern)
		_, r := l.isMatcher(e)
		if len(r.tests) == 0 { // an error: with nothing to ask, there is no if statement
			return false
		}
		if levels > 0 && !r.beginsWithIf() {
			levels++ // the length of a slice is in one before
		}
	}
	return levels <= 1
}

// beginsWithIf reports whether the first if statement for the row is that of a test that
// needs one.
func (r *row) beginsWithIf() bool {
	return slices.ContainsFunc(r.tests, func(t test) bool { return t.needsIf() && r.ready(t.at) })
}

// apart reports whether the value of e, whose pattern is for its parts, needs a variable:
// its code can be more than once in that of the pattern.
func (l *lowerer) apart(e *ast.IsExpr) bool {
	if !l.readsParts(e.Pattern) {
		return false
	}
	_, isIdent := ast.Unparen(e.X).(*ast.Ident)
	m, _ := l.isMatcher(e)
	return !isIdent && l.pointerOf(e.X) == nil || m.looksForErrors() && !l.isPrivate(e.X)
}

// hold writes if statements for the steps, one in the other, with what then writes in
// the last one.
func (l *lowerer) hold(steps []step, then func()) {
	if len(steps) == 0 {
		then()
		return
	}
	s := steps[0]
	// and writes the conditions from the one at i on, which are after the one that ends
	// at end.
	and := func(i int, end token.Pos) {
		for ; i < len(s.conds); i++ {
			c := s.conds[i]
			if code := l.inHeader(c, l.condAfter(c, s.conds[:i])); len(code) > 0 { // the others do not tell it
				l.gen(" &&", end)
				l.between(end, c.Pos())
				if s.is != nil && l.isOtherBool(c) { // the one before it is a bool
					l.gen(l.builtin("bool", c.Pos())+"(", c.Pos())
					code = append(code, gen(")", l.offset(c.End()))...)
				}
				l.add(code)
			}
			end = c.End()
		}
	}
	if s.is == nil {
		first := s.conds[0]
		c := l.inHeader(first, l.cond(first))
		l.gen("if ", first.Pos())
		l.add(l.afterBlanks(first, c))
		and(1, first.End())
		l.gen(" { ", first.End())
		l.hold(steps[1:], then)
		l.gen(" }", first.End())
		return
	}

	if in, ok := s.is.(*ast.InExpr); ok {
		c, end, not := l.keyIndex(in), in.End(), ""
		if s.not != nil {
			end, not = s.not.End(), "!"
			l.looseComments(s.not.OpPos+1, in.Pos())
		}
		l.comments(in.X.End(), in.In)
		l.comments(in.In+token.Pos(len("in")), in.Y.Pos())
		l.looseComments(in.End(), end)
		ok := l.okName()
		l.gen("if _, "+ok+" := ", in.Pos())
		l.add(c)
		l.gen("; "+not+ok, in.End())
		and(0, end)
		l.gen(" { ", end)
		l.hold(steps[1:], then)
		l.gen(" }", end)
		return
	}
	e := s.is.(*ast.IsExpr)
	m, r := l.isMatcher(e)
	m.and = func() { and(0, e.End()) }
	x := l.expr(e.X)
	l.comments(e.X.End(), e.Is)
	l.comments(e.Is+token.Pos(len("is")), e.Pattern.Pos())
	switch {
	case isText(e.Pattern) && !asks(l.types.Info.Patterns[e.Pattern]):
		m.x = x
	case !l.readsParts(e.Pattern):
		m.x = m.asserted(x)
	case isName(x) || !l.apart(e):
		m.v = x
		if !isName(x) {
			m.pointer = l.pointerOf(e.X)
		}
	case r.beginsWithIf():
		m.v = l.define(e.X, x)
	default:
		name := l.newName()
		m.v = l.ref(name, e.X)
		m.header = slices.Concat(gen(name+" := ", l.offset(e.X.Pos())), l.inHeader(e.X, x), gen("; ", l.offset(e.X.End())))
	}
	m.inside(r, func(vars code) {
		m.useTypes(m.arms[0])
		if vars != nil {
			l.add(vars)
			l.gen("; ", e.End())
		}
		l.hold(steps[1:], then)
	})
}

// isOtherBool reports whether the type of e is boolean, but not bool.
func (l *lowerer) isOtherBool(e ast.Expr) bool {
	t := l.types.Info.TypeOf(e)
	if t == nil || types.Identical(types.Default(t), types.Typ[types.Bool]) {
		return false
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsBoolean != 0 || isTypeParam(t)
}

// afterBlanks returns c, the code for e, after the blanks that come before e in an
// Editor translation, since somebody may be going to write it there. Those before
// l.moved are where the value is used.
func (l *lowerer) afterBlanks(e ast.Expr, c code) code {
	if l.mode != Editor || e == l.moved {
		return c
	}
	before := l.Src[:l.offset(e.Pos())]
	blanks := len(before) - len(bytes.TrimRight(before, " \t\r\n"))
	return slices.Concat(l.source(e.Pos()-token.Pos(blanks), e.Pos()), c)
}

// testsIs reports whether ifHolds writes the if statement or expression whose
// condition is cond. hasElse tells whether it has an "else".
func (l *lowerer) testsIs(cond ast.Expr, hasElse bool) bool {
	if l.binds(cond) {
		return true
	}
	list := conditions(cond)
	return slices.ContainsFunc(list, l.asserts) && (!hasElse || l.isOne(l.steps(list)))
}

// takesMore reports whether the code for an if statement or expression may be more than
// an if statement, and so it cannot be after "else" without braces. hoists tells whether
// something moves out of its header.
func (l *lowerer) takesMore(init ast.Stmt, cond ast.Expr, hasElse, hoists bool) bool {
	if !l.testsIs(cond, hasElse) {
		return hoists
	}
	steps := l.steps(conditions(cond))
	if init != nil || hasElse && (l.mode == reference || !l.isOne(steps)) {
		return true
	}
	switch is := steps[0].is.(type) {
	case *ast.IsExpr:
		_, r := l.isMatcher(is)
		return l.hoists[is.X] || l.apart(is) && r.beginsWithIf() || len(r.tests) == 0 // an error: see isOne
	case *ast.InExpr:
		return l.hoists[is.X] || l.hoists[is.Y] || l.isLeftEarly(is)
	}
	return l.hoists[steps[0].conds[0]]
}

// An ifCode is what an if statement or expression has.
type ifCode struct {
	pos       token.Pos
	init      ast.Stmt // or nil
	cond      ast.Expr
	then      func()    // writes what is in the braces
	leaves    bool      // nothing runs after then
	otherwise func()    // writes a block for the "else", or an if statement; or nil
	flat      func()    // writes what is in that block, if it can be without the braces; or nil
	chain     bool      // it is an if statement
	from, to  token.Pos // where the "else" is
}

// ifHolds writes the code for s, for which testsIs is true. inBlock tells whether it
// is alone in a block.
func (l *lowerer) ifHolds(s *ifCode, inBlock bool) {
	if s.init != nil {
		if !inBlock {
			l.gen("{ ", s.pos)
			defer l.gen(" }", s.to)
		}
		l.stmt(s.init)
		l.gen("; ", s.init.End())
	}
	steps := l.steps(conditions(s.cond))
	switch {
	case s.otherwise == nil:
		l.hold(steps, s.then)
		l.markAt(s.from)
	case l.isOne(steps) && l.mode != reference:
		l.hold(steps, s.then)
		l.copy(s.from, s.to)
		s.otherwise()
	case s.leaves:
		l.hold(steps, s.then)
		l.gen("; ", s.from)
		l.between(s.from, s.to)
		l.markAt(l.afterElse(s.from, s.to))
		if s.flat != nil && l.mode == Plain {
			s.flat()
			break
		}
		s.otherwise()
	default:
		name := l.newName()
		l.gen(name+" := "+l.builtin("false", s.pos)+"; ", s.pos)
		l.hold(steps, func() {
			l.gen(name+" = "+l.builtin("true", s.cond.End())+"; ", s.cond.End())
			s.then()
		})
		l.gen("; ", s.from)
		l.between(s.from, s.to)
		l.gen("if !"+name+" ", s.to)
		l.markAt(l.afterElse(s.from, s.to))
		if s.chain {
			l.gen("{ ", s.to)
			defer l.gen(" }", s.to)
		}
		block := l.capture(s.otherwise)
		if len(block) == 0 { // it is missing
			block = gen("{}", l.offset(s.to))
		}
		l.add(block)
	}
}

// afterElse returns the end of the "else" that is between from and to, with comments
// perhaps, or to if it is missing.
func (l *lowerer) afterElse(from, to token.Pos) token.Pos {
	for pos := from; pos < to; pos++ {
		text := l.Src[l.offset(pos):l.offset(to)]
		end := -1
		switch {
		case bytes.HasPrefix(text, []byte("else")):
			return pos + token.Pos(len("else"))
		case bytes.HasPrefix(text, []byte("//")):
			end = bytes.IndexByte(text, '\n')
		case bytes.HasPrefix(text, []byte("/*")):
			end = bytes.Index(text, []byte("*/"))
		}
		pos += token.Pos(max(end, 0))
	}
	return to
}

// leaves reports whether nothing runs after the block b, of an if statement whose
// condition has "is".
func (l *lowerer) leaves(b *ast.BlockStmt) bool {
	return (l.types.Info.Terminating[b] || leaves(b)) && !l.reachesEnd(b)
}

// held writes what is in the braces of b, the block of a statement whose condition is
// cond. The variables of cond are in the same block, unless b declares them again.
func (l *lowerer) held(cond ast.Expr, b *ast.BlockStmt) {
	if redeclares(l.isVars(cond), b) {
		l.block(b)
		return
	}
	end := b.Rbrace
	if !end.IsValid() {
		end = b.End()
	}
	l.markAt(b.Lbrace + 1)
	l.stmts(b.List, b.Lbrace+1, end)
}

// asked returns the code for e, a condition with "is" or "in" that is not only
// comparisons, as a variable. It writes the statements that must run before.
func (l *lowerer) asked(e ast.Expr) code {
	e = ast.Unparen(e)
	name := l.newName()
	text, typ, set := l.condType(e)
	list := conditions(e)
	// assign writes what is before the code for the second value of an assignment.
	assign := func() {
		if types.Identical(typ, types.Typ[types.Bool]) {
			l.gen("_, "+name+" := ", e.Pos())
		} else {
			l.gen("var "+name+" "+text+"; _, "+name+" = ", e.Pos())
		}
	}
	if l.assignsOk(e, assign, "; ") {
		return l.ref(name, e)
	}
	if is, ok := e.(*ast.IsExpr); ok && isParts(is.Pattern) && l.onlyConditions(is) > 0 {
		x := l.expr(is.X)
		if l.apart(is) {
			x = l.define(is.X, x)
		}
		l.gen(name+" := ", e.Pos())
		l.andBare[e] = true
		l.add(l.partsComparison(is, x, token.EQL))
		l.gen("; ", e.End())
		return l.ref(name, e)
	}
	l.gen("var "+name+" "+text+"; ", e.Pos())
	defer func(old ast.Expr) { l.moved = old }(l.moved)
	l.moved = list[0]
	last := list[len(list)-1]
	if l.asserts(last) {
		l.hold(l.steps(list), func() { l.gen(name+" = "+l.builtin("true", e.End()), e.End()) })
	} else {
		l.hold(l.steps(list[:len(list)-1]), func() {
			l.store(last, sink{typ: typ, zeroed: true, use: func(v ast.Expr, c code) { set(name, v, l.afterBlanks(v, c)) }})
		})
	}
	l.gen("; ", e.End())
	return l.ref(name, e)
}

// assignsOk writes an assignment whose second value is that of e, a condition with "is" or
// "in", if there is one: a type assertion, or the element of a map. start writes what is before
// the operand, and end is what goes after the assignment.
func (l *lowerer) assignsOk(e ast.Expr, start func(), end string) bool {
	switch e := e.(type) {
	case *ast.InExpr:
		if !l.inMap(e) {
			return false
		}
		c := l.keyIndex(e)
		start()
		l.add(c)
		l.gen(end, e.End())
		return true
	case *ast.IsExpr:
		if l.isComparison(e) || l.binds(e) {
			return false
		}
		m, r := l.isMatcher(e)
		if len(r.tests) != 1 || !r.tests[0].isVariant() && !r.tests[0].isType() || asks(r.tests[0].known) || l.isNested(r.tests[0].Expr, r.tests[0].known) {
			return false
		}
		t := r.tests[0]
		m.x = m.asserted(l.expr(e.X))
		x := m.at(t.at, e.Is)
		m.useTypes(m.arms[0])
		start()
		l.add(x)
		l.gen(".(", e.Is)
		m.typeCase(t.Expr, t.known)
		l.gen(")"+end, e.End())
		return true
	}
	return false
}

// assignOk writes the code for s, if the variable that gets its value can be the second one
// of an assignment:
//
//	found := name in ages
//
//	_, found := ages[name]
func (l *lowerer) assignOk(s *ast.AssignStmt) bool {
	if len(s.Lhs) != 1 || len(s.Rhs) != 1 || s.Tok != token.DEFINE && s.Tok != token.ASSIGN || l.mode == reference {
		return false
	}
	id, ok := s.Lhs[0].(*ast.Ident)
	if !ok || id.Name == "_" || s.Tok == token.DEFINE && l.needTypes().Defs[id] == nil {
		return false
	}
	return l.assignsOk(ast.Unparen(s.Rhs[0]), func() {
		l.gen("_, ", s.Pos())
		l.copy(s.Pos(), s.Rhs[0].Pos())
	}, "")
}

// asserted returns x, the code for the value of the match expression, for a type
// assertion: in the header of a statement, and before a dot.
func (m *matcher) asserted(x code) code {
	return m.l.inHeader(m.e.X, m.l.primary(m.e.X, x))
}

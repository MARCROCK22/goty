package transpile

import (
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// This file writes the code for the patterns that take the values of a type in an
// interface that is not an enum nor an error, which is the value of a match or is in a
// place of it. If the patterns allow it, the match is a type switch, whose variable has
// the name of theirs if they all have the same one:
//
//	match v {
//		(n int) => n
//		(n int64) => int(n)
//		_ => 0
//	}
//
//	switch n := v.(type) {
//	case int:
//		tmp1 = n
//	case int64:
//		tmp1 = int(n)
//	default:
//		tmp1 = 0
//	}
//
// Otherwise, each one is an if statement, as for the data of a variant:
//
//	if n, ok := v.(int); ok && n > 2 {

// isTypePattern reports whether known is a pattern that takes the values of a type, or some of them.
func isTypePattern(known *types.Pattern) bool {
	return known != nil && (known.Kind == types.TypePattern || known.Asks == types.TypePattern)
}

func (t test) isType() bool { return isTypePattern(t.known) }

// asks reports whether known is the pattern of a struct or a text that asks something of the value
// before: that it has its type, as in v is User{Age: 30}, or that a pointer is not nil. A variant, whose
// test asks that already, is not one.
func asks(known *types.Pattern) bool {
	return known != nil && known.Asks != types.AnyPattern && known.Kind != types.VariantPattern
}

// asksError reports whether the test is that of a struct that errors.As looks for.
func (t test) asksError() bool { return t.known != nil && t.known.Asks == types.ErrorTypePattern }

// addAsked adds to the row the pattern p, one of those of asks, for the value at at. The test of
// a pointer is before those of what it points to, which has its fields in the same place; the one of a
// type gives another value, for which the others are added then: see ofType.
func (r *row) addAsked(l *lowerer, p ast.Expr, known *types.Pattern, at *place) {
	if known.Asks != types.PointerPattern {
		r.tests = append(r.tests, l.newTest(p, known, at))
		return
	}
	r.tests = append(r.tests, test{Expr: p, known: known, at: at, notNil: true})
	r.add(l, p, unasked(known), at)
}

// unasked returns known, one of the patterns of asks, for the value that has what it asks. That of a
// pointer to a struct, as in v is *User{Age: 30}, still asks that it is not nil once it has its type.
func unasked(known *types.Pattern) *types.Pattern {
	inner := *known
	inner.Asks = types.AnyPattern
	if known.Pointer {
		inner.Asks, inner.Pointer = types.PointerPattern, false
	}
	return &inner
}

// ofType returns what is left of r once the value of its test i, the pattern of a struct or a
// text, has the type that it asks; and the variable that has it with that type, or nil if nothing reads it.
func (m *matcher) ofType(r *row, i int) (next *row, name code) {
	l := m.l
	t := r.tests[i]
	at := &place{typ: t.known.Struct, asked: true}
	if isText(t.Expr) {
		at.typ = types.Typ[types.String]
	}
	next = &row{arm: r.arm, wrong: r.wrong, vars: slices.Clone(r.vars), tests: slices.Clone(r.tests[:i])}
	n := len(next.vars) + len(next.tests)
	next.add(l, t.Expr, unasked(t.known), at)
	if len(next.vars)+len(next.tests) > n {
		name = gen(l.newName(), l.offset(t.Pos()))
		at.elem = name.repeat()
	}
	next.tests = append(next.tests, r.tests[i+1:]...)
	return next, name
}

// pointerTest returns the code for the condition that a pointer, whose code is v, is not nil, or
// that it is if not is set.
func (m *matcher) pointerTest(t test, v code, not bool) code {
	at := m.l.offset(t.Pos())
	null := m.l.builtin("nil", t.Pos())
	if t.other {
		return slices.Concat(gen(null+equals(!not), at), v)
	}
	return slices.Concat(v, gen(equals(!not)+null, at))
}

// isNamedType reports whether known, the pattern p, takes the values of a type with a
// variable.
func isNamedType(p ast.Expr, known *types.Pattern) bool {
	return isTypePattern(known) && asVar(p).Name.Name != "_"
}

// typeArm returns the variable of the pattern of the arm that takes the values of a type,
// if it has one with a name, or nil. Such a pattern is the only one of its arm.
func (m *matcher) typeArm(a *matchArm) *ast.PatternVar {
	if len(a.Patterns) == 1 && isTypePattern(a.patterns[0]) {
		if v := asVar(a.Patterns[0]); v.Name.Name != "_" {
			return v
		}
	}
	return nil
}

// testsTypes reports whether some pattern of the arms takes the values of a type.
func (m *matcher) testsTypes() bool {
	return slices.ContainsFunc(m.arms, func(a *matchArm) bool { return slices.ContainsFunc(a.patterns, isTypePattern) })
}

// asksTypes reports whether a pattern of the arms, or one for a value of several, takes
// the values of a type. A value of an interface can always have another one.
func (m *matcher) asksTypes() bool {
	return slices.ContainsFunc(m.arms, func(a *matchArm) bool {
		for i, p := range a.Patterns {
			if isTypePattern(a.patterns[i]) {
				return true
			}
			if t, ok := p.(*ast.TupleExpr); ok && slices.ContainsFunc(t.Elts, func(e ast.Expr) bool { return isTypePattern(m.l.types.Info.Patterns[e]) }) {
				return true
			}
		}
		return false
	})
}

// isNil reports whether the pattern p is nil.
func (l *lowerer) isNil(p ast.Expr) bool {
	return l.types.Info.Types[ast.Unparen(p)].IsNil()
}

// typeCases reports whether each pattern of the arms can be in a case of a type switch:
// it takes the values of a type, is nil, or has all the values.
func (m *matcher) typeCases() bool {
	for _, a := range m.arms {
		for i, p := range a.patterns {
			isType := isTypePattern(p) && !asks(p) && !m.l.isNested(a.Patterns[i], p)
			if p == nil || !isType && p.Kind != types.AnyPattern && p.Kind != types.VarPattern && !m.l.isNil(a.Patterns[i]) {
				return false
			}
		}
	}
	return true
}

// typesOnly reports whether the patterns of the arm can be in a case of a type switch,
// and one of them takes the values of a type.
func (m *matcher) typesOnly(a *matchArm) bool {
	found := false
	for i, p := range a.patterns {
		switch {
		case isTypePattern(p):
			found = true
		case p == nil || !m.l.isNil(a.Patterns[i]):
			return false
		}
	}
	return found
}

// typeVar returns the name of the variables of the patterns that take the values of a
// type, if they all have the same one, for that of the type switch: the arms without
// one, in which it has another type, must not use it. Otherwise, it returns nil.
func (m *matcher) typeVar() *ast.Ident {
	if m.l.mode == Editor {
		return nil
	}
	var id *ast.Ident
	for _, a := range m.arms {
		v := m.typeArm(a)
		if v == nil {
			continue
		}
		if id != nil && id.Name != v.Name.Name {
			return nil
		}
		id = v.Name
	}
	if id == nil {
		return nil
	}
	// The code that the translation writes in the other arms can need what the name has
	// around the match, as fmt for $"{x}" or errors for is. The value can have it: where
	// the code reads the value, the variable of the switch has its type.
	if obj := m.l.lookup(id.Name, m.e.Pos()); obj != nil {
		if x, ok := ast.Unparen(m.e.X).(*ast.Ident); !ok || m.l.types.Info.Uses[x] != obj {
			return nil
		}
	}
	for _, a := range m.arms {
		if m.typeArm(a) == nil && m.l.needsName(a.Arm, id.Name) {
			return nil
		}
	}
	return id
}

// typeOf returns the code for the type of p, a pattern that takes the values of a type.
func (m *matcher) typeOf(p ast.Expr) code {
	t := asVar(p).Type
	c := m.l.expr(t)
	if _, isBad := t.(*ast.BadExpr); isBad { // gopls would offer methods, and not types, after "v.("
		c = slices.Concat(gen("(", m.l.offset(t.Pos())), c, gen(")", m.l.offset(t.End())))
	} else if missing := element(t); missing != nil && m.l.rest(t) == nil { // otherwise, expr has written it
		c = append(c, m.l.rest(missing)...)
	}
	return c
}

// element returns the last type in t, that of the elements of its elements, and so on, or nil if
// it is not of a type with elements.
func element(t ast.Expr) ast.Expr {
	var elem ast.Expr
	switch t := t.(type) {
	case *ast.StarExpr:
		elem = t.X
	case *ast.ArrayType:
		elem = t.Elt
	case *ast.MapType:
		elem = t.Value
	case *ast.ChanType:
		elem = t.Value
	default:
		return nil
	}
	if last := element(elem); last != nil {
		return last
	}
	return elem
}

// typeIf writes the header of an if statement up to the condition that the value has the
// type of the pattern of the test i of r, and returns what is left of r.
func (m *matcher) typeIf(r *row, i int) *row {
	l := m.l
	t := r.tests[i]
	v := asVar(t.Expr)
	next := &row{arm: r.arm, vars: slices.Clone(r.vars), tests: slices.Delete(slices.Clone(r.tests), i, i+1)}
	name := gen("_", l.offset(v.Pos()))
	if asks(t.known) {
		var target code
		if next, target = m.ofType(r, i); target != nil {
			name = target
		}
	} else if v.Name.Name != "_" {
		target, direct := m.asTarget(v, next.tests)
		if !direct {
			next.vars = append(next.vars, patternVar{id: v.Name, at: &place{elem: target}})
		}
		name = target
	}
	ok := l.okName()
	l.gen("if ", t.Pos())
	l.add(name)
	l.gen(", "+ok+" := ", t.Pos())
	l.add(m.at(t.at, t.Pos()))
	l.gen(".(", t.Pos())
	if isText(t.Expr) {
		l.gen(l.builtin("string", t.Pos()), t.Pos())
	} else {
		l.add(m.typeOf(t.Expr))
	}
	l.gen("); "+ok, t.End())
	return next
}

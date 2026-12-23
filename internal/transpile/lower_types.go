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

// isTypePattern reports whether known is a pattern that takes the values of a type.
func isTypePattern(known *types.Pattern) bool {
	return known != nil && known.Kind == types.TypePattern
}

func (t test) isType() bool { return isTypePattern(t.known) }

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
			if p == nil || !isTypePattern(p) && p.Kind != types.AnyPattern && p.Kind != types.VarPattern && !m.l.isNil(a.Patterns[i]) {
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
	if v.Name.Name != "_" {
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
	l.add(m.typeOf(t.Expr))
	l.gen("); "+ok, t.End())
	return next
}

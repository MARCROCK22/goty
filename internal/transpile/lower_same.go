package transpile

import (
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Arms with several patterns that have the same variables. Those are before what tests the patterns, and the
// first one that has the value gives them theirs:
//
//	match s { Shape.Circle(r), Shape.Square(r) => 2 * r, _ => 0 }
//
//	case ShapeCircle, ShapeSquare:
//		var r float64
//		switch tmp2 := tmp1.(type) {
//		case ShapeCircle:
//			r = tmp2.R
//		case ShapeSquare:
//			r = tmp2.Side
//		}
//		x = 2 * r
//
// If the patterns ask for more than a variant, each one is as that of an arm of its own, in if statements:
//
//	var name string
//	found := false
//	if tmp1, ok := strings.CutPrefix(path, "/users/"); ok {
//		name, found = tmp1, true
//	}
//	if !found {
//		if tmp2, ok := strings.CutPrefix(path, "/people/"); ok {
//			name, found = tmp2, true
//		}
//	}
//	if found {
//		x = name
//	}

// A sameVar is a variable that the patterns of an arm share.
type sameVar struct {
	id   *ast.Ident   // that of its first pattern
	uses []*ast.Ident // those of the others
	typ  types.Type   // or nil
	name code         // the variable that gets the values
}

// sameVars has the variables of an arm while the code of its patterns is written.
type sameVars struct {
	vars  []*sameVar
	own   bool   // the variables that get the values are the ones of the arm, and not others
	found string // the variable that says whether a pattern has the value, or ""
	in    bool   // the code is in a function that returns the values
}

// shares reports whether the arm has several patterns with variables.
func (m *matcher) shares(a *matchArm) bool {
	return len(a.Patterns) > 1 && len(m.sharedNames(a)) > 0
}

// sharedNames returns the names of the variables in the patterns of the arm. In an arm with errors,
// others can seem one: true, or the start of the name of a value that somebody is writing, as in
// io.EOF, ErrB. That one is a pattern by itself, and the others do not have it.
func (m *matcher) sharedNames(a *matchArm) []*ast.Ident {
	names := make([][]*ast.Ident, len(a.Patterns))
	for i, p := range a.Patterns {
		names[i] = m.namesIn(p)
	}
	inAll := func(name string) bool {
		return !slices.ContainsFunc(names, func(list []*ast.Ident) bool {
			return !slices.ContainsFunc(list, func(id *ast.Ident) bool { return id.Name == name })
		})
	}
	return slices.DeleteFunc(slices.Concat(names...), func(id *ast.Ident) bool {
		return slices.Contains(a.Patterns, ast.Expr(id)) && !inAll(id.Name)
	})
}

// namesIn returns the names of the variables in p, a pattern. The code of one with an error is that of
// the source, as in Nope(x), with its names in it. So is that of a pattern for several values in a
// match on one.
func (m *matcher) namesIn(p ast.Expr) (list []*ast.Ident) {
	_, several := p.(*ast.TupleExpr)
	if m.l.types.Info.Patterns[p] == nil && !(several && m.tuple != nil) && !isParts(p) && !isText(p) {
		return nil
	}
	if id := ast.PatternName(p); id != nil {
		if _, ok := m.l.types.Info.ObjectOf(id).(*types.Var); ok && !m.l.isConstant(p) {
			list = append(list, id)
		}
	}
	for _, part := range ast.PatternParts(p) {
		list = append(list, m.namesIn(part)...)
	}
	return list
}

// sharesSome reports whether some arm has several patterns with variables.
func (m *matcher) sharesSome() bool { return slices.ContainsFunc(m.arms, m.shares) }

// same returns the variables that the patterns of the arm share, with the names of those that get the
// values. They are the ones of the arm, unless the code of the patterns could need something else that
// has the name of one.
func (m *matcher) same(a *matchArm) *sameVars {
	l := m.l
	s := &sameVars{own: l.mode != Editor && l.mode != reference}
	for _, id := range m.sharedNames(a) {
		if i := slices.IndexFunc(s.vars, func(v *sameVar) bool { return v.id.Name == id.Name }); i >= 0 {
			s.vars[i].uses = append(s.vars[i].uses, id)
			continue
		}
		v := &sameVar{id: id}
		if obj := l.types.Info.ObjectOf(id); obj != nil {
			v.typ = obj.Type()
		}
		s.vars = append(s.vars, v)
	}
	s.own = s.own && !slices.ContainsFunc(s.vars, func(v *sameVar) bool { return m.hidesInPatterns(a, s, v) })
	for _, v := range s.vars {
		if s.own {
			v.name = l.source(v.id.Pos(), v.id.End())
		} else {
			v.name = gen(l.newName(), l.offset(v.id.Pos()))
		}
	}
	return s
}

// hidesInPatterns reports whether the code of the patterns of the arm could need something else with the name of
// v: what reads the values of the match expression, a type, or anything else that is in them.
func (m *matcher) hidesInPatterns(a *matchArm, s *sameVars, v *sameVar) bool {
	l := m.l
	name := v.id.Name
	obj := l.types.Info.ObjectOf(v.id)
	inType := func(t types.Type) bool { return t != nil && hasWord(types.GoTypeString(t, nil), name) }
	hides := l.codeNeeds(name) || slices.ContainsFunc(m.reads(), func(c code) bool { return l.textMentions(c, name) }) ||
		slices.ContainsFunc(s.vars, func(w *sameVar) bool { return inType(w.typ) })
	for _, p := range a.Patterns {
		ast.Inspect(p, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == name && l.types.Info.ObjectOf(id) != obj {
				hides = true
			}
			if e, ok := n.(ast.Expr); ok {
				known := l.types.Info.Patterns[e]
				hides = hides || known != nil && inType(known.Struct)
			}
			return !hides
		})
	}
	return hides
}

// declareSame writes the declarations of the variables that get the values.
func (m *matcher) declareSame(s *sameVars) {
	l := m.l
	for i, v := range s.vars {
		if i > 0 && v.typ != nil && s.vars[i-1].typ != nil && types.Identical(v.typ, s.vars[i-1].typ) {
			l.gen(", ", v.id.Pos())
		} else {
			l.gen("var ", v.id.Pos())
		}
		l.add(v.name)
		if i+1 == len(s.vars) || v.typ == nil || s.vars[i+1].typ == nil || !types.Identical(v.typ, s.vars[i+1].typ) {
			l.gen(" "+m.typeOfSame(v)+"; ", v.id.End())
		}
	}
}

// typeOfSame returns the type of v as text.
func (m *matcher) typeOfSame(v *sameVar) string {
	l := m.l
	if v.typ == nil {
		return l.builtin("any", v.id.Pos())
	}
	text, err := l.typeText(v.typ, v.id.Pos(), "cannot name the type of "+v.id.Name, "write an arm for each pattern")
	if err != nil {
		l.problem(err)
	} else if text == "" {
		l.failed()
	}
	if text == "" {
		return l.builtin("any", v.id.Pos())
	}
	return text
}

// assign returns the code that gives the values of vars, those of a pattern, to the variables that all of
// them share.
func (m *matcher) assign(vars []patternVar, arrow token.Pos) code {
	l := m.l
	s := m.sharing
	at := l.offset(arrow)
	var names, values code
	add := func(name, value code) {
		if names != nil {
			names = append(names, gen(", ", at)...)
			values = append(values, gen(", ", at)...)
		}
		names = append(names, name...)
		values = append(values, value...)
	}
	for _, v := range s.vars {
		i := slices.IndexFunc(vars, func(w patternVar) bool { return w.id.Name == v.id.Name })
		if i < 0 { // an error
			if s.in {
				add(nil, v.name.repeat())
			}
			continue
		}
		add(v.name.repeat(), m.valueOf(vars[i], arrow))
	}
	if s.in {
		add(nil, gen(l.builtin("true", arrow), at))
		return slices.Concat(gen("return ", at), values)
	}
	if s.found != "" {
		add(gen(s.found, at), gen(l.builtin("true", arrow), at))
	}
	if names == nil {
		return nil
	}
	return slices.Concat(names, gen(" = ", at), values)
}

// ownVars writes, where a pattern has the value, the variables of the arm, if others have got the values. The
// names of the other patterns are uses of them, for the editor.
func (m *matcher) ownVars(a *matchArm, s *sameVars) {
	if s.own {
		return
	}
	l := m.l
	at := l.offset(a.arrow)
	var names, values code
	for i, v := range s.vars {
		if i > 0 {
			names = append(names, gen(", ", at)...)
			values = append(values, gen(", ", at)...)
		}
		names = append(names, l.source(v.id.Pos(), v.id.End())...)
		values = append(values, v.name.repeat()...)
	}
	l.add(slices.Concat(names, gen(" := ", at), values))
	l.gen("; ", a.arrow)
	if l.mode != Editor {
		return
	}
	for _, v := range s.vars {
		for _, id := range v.uses {
			l.gen("_ = ", id.Pos())
			l.add(l.source(id.Pos(), id.End()))
			l.gen("; ", id.End())
		}
	}
}

// bindSame writes, in a case with the variants of an arm that shares their variables, what gives them the values.
func (m *matcher) bindSame(a *matchArm) {
	l := m.l
	s := m.same(a)
	m.declareSame(s)
	name := l.newName()
	l.gen("switch "+name+" := ", a.Pos())
	l.add(m.again(m.v, a.Pos()))
	l.gen(".(type) {", a.Pos())
	m.sharing = s
	for i, p := range a.Patterns {
		var vars []patternVar
		for _, d := range l.data(p, a.patterns[i]) {
			if d.is(types.VarPattern) {
				value := gen(name+"."+d.field, l.offset(d.Pos()))
				vars = append(vars, patternVar{id: ast.PatternName(d.Expr), at: &place{elem: value}})
			}
		}
		l.gen("case ", p.Pos())
		l.add(m.caseCode(p, a.patterns[i]).repeat())
		l.gen(": ", p.End())
		if c := m.assign(vars, a.arrow); c != nil {
			l.add(c)
			l.gen("; ", p.End())
		} else {
			l.gen("_ = "+name+"; ", p.End()) // there is an error in it
		}
	}
	m.sharing = nil
	l.gen("}; ", a.arrow)
	m.ownVars(a, s)
}

// sameIf is armIf for an arm that shares its variables. The first pattern that has the value gives them theirs,
// and the guard is after all of them.
func (m *matcher) sameIf(a *matchArm, rows []*row, last bool) {
	l := m.l
	s := m.same(a)
	// The last one can have all the values that are left.
	total := len(rows[len(rows)-1].tests) == 0
	sure := total || last && a.Guard == nil
	l.gen("{ ", a.Pos())
	if l.mode == reference {
		m.sameFunc(a, s, rows)
	} else {
		m.declareSame(s)
		alone := make([]bool, len(rows)) // no pattern before it can have the value
		for i, r := range rows {
			alone[i] = !slices.ContainsFunc(rows[:i], func(before *row) bool { return !m.apart(before, r) })
		}
		if !sure || slices.Contains(alone, false) {
			s.found = l.newName()
			l.gen(s.found+" := "+l.builtin("false", a.Pos())+"; ", a.Pos())
		}
		m.sharing = s
		for i, r := range rows {
			if !alone[i] {
				l.gen("if !"+s.found+" { ", a.Pos())
			}
			if sure && i+1 == len(rows) { // nothing asks for it any more
				s.found = ""
			}
			m.inside(r, func(c code) { l.add(c) })
			if !alone[i] {
				l.gen(" }", a.Pos())
			}
			l.gen("; ", a.Pos())
		}
		m.sharing = nil
	}
	switch {
	case sure:
		m.ownVars(a, s)
		m.guarded(a, nil, last)
	case s.own && a.Guard != nil && !l.hoists[a.Guard] && !l.testsIs(a.Guard, false):
		l.gen("if "+s.found+" && ", a.If)
		m.guard(a, true)
		l.gen(" { ", a.arrow)
		m.guardHolds(a, last)
		l.gen(" }", a.End())
	default:
		l.gen("if "+s.found+" { ", a.arrow)
		m.ownVars(a, s)
		m.guarded(a, nil, last)
		l.gen(" }", a.End())
	}
	l.gen(" }", a.End())
}

// sameFunc writes, for the reference translation, the call of a function that returns the values of the first
// pattern that has the value, and whether there is one.
func (m *matcher) sameFunc(a *matchArm, s *sameVars, rows []*row) {
	l := m.l
	s.found = l.newName()
	names := make([]string, len(s.vars))
	results := make([]string, len(s.vars))
	for i, v := range s.vars {
		names[i] = l.text(v.name)
		results[i] = names[i] + " " + m.typeOfSame(v)
	}
	list := strings.Join(append(names, s.found), ", ")
	l.gen(list+" := func() ("+strings.Join(append(results, s.found+" "+l.builtin("bool", a.Pos())), ", ")+") { ", a.Pos())
	s.in = true
	m.sharing = s
	for _, r := range rows {
		m.inside(r, func(c code) { l.add(c) })
		l.gen("; ", a.Pos())
	}
	m.sharing, s.in = nil, false
	if len(rows[len(rows)-1].tests) > 0 {
		l.gen("return "+list, a.Pos())
	}
	l.gen(" }(); _ = "+s.found+"; ", a.Pos())
}

// apart reports whether no value has the patterns of both rows: they ask for other variants, or for other
// constants, in the same place.
func (m *matcher) apart(r, s *row) bool {
	return slices.ContainsFunc(r.tests, func(t test) bool {
		return slices.ContainsFunc(s.tests, func(u test) bool {
			if t.at != u.at || t.known == nil || u.known == nil {
				return false
			}
			if t.isVariant() && u.isVariant() {
				return t.known.Variant != u.known.Variant
			}
			if t.known.Kind != types.ValuePattern || u.known.Kind != types.ValuePattern {
				return false
			}
			v, w := m.l.types.Info.Types[t.Expr], m.l.types.Info.Types[u.Expr]
			return v.Value != nil && w.Value != nil && types.Identical(v.Type, w.Type) && v.Value.ExactString() != w.Value.ExactString()
		})
	})
}

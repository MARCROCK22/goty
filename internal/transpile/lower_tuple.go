package transpile

import (
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Match expressions on several values. Each value is in a variable, unless it is
// a name already, and the patterns for them are tested as those in the data of a
// variant:
//
//	next := match (state, event) { (State.Idle, Event.Start) => State.Running; (s, _) => s }
//
//	var next State
//	switch {
//	case state == StateIdle && event == EventStart:
//		next = StateRunning
//	default:
//		s := state
//		next = s
//	}
//
// If a pattern is a variant with data, or a guard needs statements, the arms are
// if statements, one after the other, as in sequence.

// tupleMatch writes the code for a match on several values.
func (m *matcher) tupleMatch() {
	l := m.l
	info := l.types.Info
	elts := m.tuple.Elts
	codes := l.values(elts)
	index := make(map[*place]int)
	for i, elt := range elts {
		var typ types.Type
		if t := info.TypeOf(elt); t != nil {
			typ = types.Default(t)
		}
		m.places = append(m.places, &place{typ: typ})
		index[m.places[i]] = i
	}

	covered := m.covered()
	conditions := l.mode != reference && l.mode != Editor
	rows := make(map[*matchArm][]*row)
	used := make([]bool, len(elts))
	for i, a := range m.arms {
		rs := m.tupleRows(a)
		if covered && i == len(m.arms)-1 && !a.all {
			rs = []*row{{arm: a, vars: rs[0].vars}} // nothing else gets to it
		}
		rows[a] = rs
		for _, r := range rs {
			for _, t := range r.tests {
				used[index[t.at]] = true
				conditions = conditions && !t.isVariant() && !t.isNamedAs() && !t.isType()
			}
			for _, v := range r.vars {
				used[index[v.at]] = true
			}
		}
		if a.Guard != nil && (l.hoists[a.Guard] || !l.isBool(a.Guard) || len(isVars(a.Guard)) > 0 || len(rs[0].vars) > 0) {
			conditions = false
		}
	}

	// The values that are names stay where they are if nothing can change them.
	var names, values code
	fresh := false
	for i, elt := range elts {
		c := codes[i]
		_, isIdent := ast.Unparen(elt).(*ast.Ident)
		name := "_"
		switch {
		case !used[i] && covered:
		case isName(c) && l.mode != Editor:
			m.places[i].elem = c
			continue
		case isIdent && l.mode != Editor && !m.guardsRun() && (!m.looksForErrors() || l.isPrivate(elt)):
			m.places[i].elem = c.repeat()
			continue
		default:
			name = l.newName()
			m.places[i].elem = l.ref(name, elt)
			fresh = true
		}
		at := l.offset(elt.Pos())
		if names != nil {
			names = append(names, gen(", ", at)...)
			values = append(values, gen(", ", at)...)
		}
		names = append(names, gen(name, at)...)
		values = append(values, l.inHeader(elt, c)...)
	}
	var header code
	if names != nil {
		assign := " = "
		if fresh {
			assign = " := "
		}
		header = slices.Concat(names, gen(assign, l.offset(m.tuple.Pos())), values)
	}

	l.gen("switch ", m.e.Match)
	if header != nil {
		l.add(header)
		l.gen("; ", m.tuple.End())
	}
	if conditions {
		m.tupleConditions(rows, covered)
	} else {
		m.tupleSequence(rows, covered)
	}
}

// hasAll reports whether p, the pattern for the values of a match on several, has
// all of them.
func (l *lowerer) hasAll(p ast.Expr) bool {
	t, ok := p.(*ast.TupleExpr)
	if !ok {
		return false
	}
	for _, elt := range t.Elts {
		known := l.types.Info.Patterns[elt]
		if known == nil || known.Kind != types.AnyPattern && known.Kind != types.VarPattern {
			return false
		}
	}
	return true
}

// testsEnum reports whether a pattern for the values of a match on several tests one
// whose type is an enum, which can have values that no variant has.
func (m *matcher) testsEnum() bool {
	for _, a := range m.arms {
		for _, p := range a.Patterns {
			t, ok := p.(*ast.TupleExpr)
			if !ok || len(t.Elts) != len(m.places) {
				continue
			}
			for i, elt := range t.Elts {
				known := m.l.types.Info.Patterns[elt]
				if known == nil || known.Kind == types.AnyPattern || known.Kind == types.VarPattern {
					continue
				}
				if typ := m.places[i].typ; typ == nil || types.EnumOf(typ) != nil {
					return true
				}
			}
		}
	}
	return false
}

// tupleRows returns the rows of the arm a of a match on several values. If a pattern
// has all the values, as _ alone, it is the only one. A pattern with an error has no
// row, in an Editor translation: if the arm has no other, its only row is never.
func (m *matcher) tupleRows(a *matchArm) []*row {
	var rows []*row
	for i, p := range a.Patterns {
		known := a.patterns[i]
		t, ok := p.(*ast.TupleExpr)
		if known != nil && (known.Kind == types.AnyPattern || known.Kind == types.VarPattern) {
			return []*row{{arm: a}}
		}
		if !ok || known == nil || len(t.Elts) != len(m.places) {
			continue
		}
		r := &row{arm: a}
		for k, elt := range t.Elts {
			r.add(elt, m.l.types.Info.Patterns[elt], m.places[k])
		}
		if a.all && len(r.tests) == 0 {
			return []*row{r}
		}
		rows = append(rows, r)
	}
	if len(rows) == 0 {
		return []*row{{arm: a, never: true}}
	}
	return rows
}

// tupleConditions writes the arms of a match on several values as the cases of a
// switch statement without a value, after its header.
func (m *matcher) tupleConditions(rows map[*matchArm][]*row, covered bool) {
	l := m.l
	l.gen("{", m.tuple.End())
	// The last arm has the values that are left, if there are no others.
	last := covered && !m.arms[len(m.arms)-1].all
	for i, a := range m.arms {
		l.between(m.before(a), a.Pos())
		rs := rows[a]
		if a.all && a.Guard == nil || last && i == len(m.arms)-1 {
			l.gen("default: ", a.Pos())
		} else {
			l.gen("case ", a.Pos())
			tests := !a.all
			if tests {
				parens := a.Guard != nil && len(rs) > 1
				if parens {
					l.gen("(", a.Pos())
				}
				for j, r := range rs {
					if j > 0 {
						l.gen(" || ", r.tests[0].Pos())
					}
					for k, t := range r.tests {
						if k > 0 {
							l.gen(" && ", t.Pos())
						}
						m.condition(t)
					}
				}
				if parens {
					l.gen(")", a.End())
				}
			}
			if a.Guard != nil {
				if tests {
					l.gen(" && ", a.If)
				}
				m.guard(a, tests)
			}
			l.gen(": ", a.arrow)
		}
		m.useTypes(a)
		if vars := m.declare(rs[0].vars, a.arrow); vars != nil {
			l.add(vars)
			l.gen("; ", a.arrow)
		}
		m.arm(a)
		l.gen("; ", a.End())
	}
	pos := m.e.Lbrace + 1
	if len(m.arms) > 0 {
		pos = m.arms[len(m.arms)-1].End()
	}
	m.end(pos, !covered, "default: ")
}

// tupleSequence writes the arms of a match on several values as if statements, one
// after the other, in the default case of a switch statement, after its header.
func (m *matcher) tupleSequence(rows map[*matchArm][]*row, covered bool) {
	l := m.l
	l.gen("{ default: ", m.tuple.End())
	pos := m.e.Lbrace + 1
	for i, a := range m.arms {
		l.between(pos, a.Pos())
		last := i == len(m.arms)-1 && covered
		m.useTypes(a)
		// An arm that tests nothing and is not the last one has a guard, and its
		// variables are in the header of its if statement, or in a block: see armIf.
		if rs := rows[a]; rs[0].never && !last {
			// Its patterns have errors: the arms after it are not unreachable.
			l.gen("if "+l.builtin("false", a.Pos())+" { ", a.Pos())
			m.armIf(rs, false)
			l.gen(" }", a.End())
		} else {
			m.armIf(rs, last)
		}
		l.gen("; ", a.End())
		pos = a.End()
	}
	m.end(pos, !covered, "")
}

// tuplePanic writes the statement for values that have no arm in a match on
// several.
func (m *matcher) tuplePanic(pos token.Pos) {
	l := m.l
	verbs := make([]string, len(m.places))
	var args code
	for i, p := range m.places {
		verbs[i] = "%#v"
		if enum := types.EnumOf(p.typ); p.typ != nil && enum != nil {
			name := types.TypeString(p.typ, func(pkg *types.Package) string {
				if pkg == l.types.Pkg {
					return ""
				}
				return pkg.Name()
			})
			verb := "%d" // it does not call the String method, which can be what has the match
			if enum.HasData() {
				verb = "%#v"
			}
			verbs[i] = name + "(" + verb + ")"
		}
		if i > 0 {
			args = append(args, gen(", ", l.offset(pos))...)
		}
		args = append(args, m.at(p, pos)...)
	}
	fmtName := l.importName("fmt", "fmt", m.e.Pos())
	l.gen(l.builtin("panic", pos)+"("+fmtName+`.Sprintf("goty: match does not cover (`+strings.Join(verbs, ", ")+`)", `, pos)
	l.add(args)
	l.gen("))", pos)
}

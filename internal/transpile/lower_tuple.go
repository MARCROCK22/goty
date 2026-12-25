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
//
// The values can be the results of a call. A variable for one has the name that the arms give it, if
// it is the same one in all of them:
//
//	match strconv.Atoi(text) { (n, nil) if n > 0 => n, _ => 1 }
//
//	switch n, tmp1 := strconv.Atoi(text); {
//	case tmp1 == nil && n > 0:
//		return n
//	default:
//		return 1
//	}

// tupleMatch writes the code for a match on several values, or on one whose parts have
// patterns: see lower_parts.go.
func (m *matcher) tupleMatch() {
	l := m.l
	info := l.types.Info
	elts := []ast.Expr{m.e.X}
	if m.tuple != nil {
		elts = m.tuple.Elts
	}
	var codes []code
	var call code // what gives all the values, if it is one call
	if m.results != nil {
		elts = slices.Repeat(elts, len(m.results))
		x := m.e.X
		if l.hoists[x] {
			x = ast.Unparen(x) // its code can be the names of several variables
		}
		if call = l.expr(x); splitNames(call, len(elts)) != nil {
			codes, call = splitNames(call, len(elts)), nil
		}
	} else {
		codes = l.values(elts)
	}
	isExpression := func(i int) bool { return call == nil && joinsErrors(codes[i]) }
	index := make(map[*place]int)
	for i, elt := range elts {
		var typ types.Type
		if m.results != nil {
			typ = m.results[i]
		} else if t := info.TypeOf(elt); t != nil {
			typ = types.Default(t)
		}
		m.places = append(m.places, &place{typ: typ})
		index[m.places[i]] = i
	}

	conditions := l.mode != reference && l.mode != Editor
	rows := make(map[*matchArm][]*row)
	for _, a := range m.arms {
		rows[a] = m.tupleRows(a)
	}
	m.enums = testsEnum(rows)
	covered := m.covered()
	if n := len(m.arms); n > 0 && covered && !m.arms[n-1].all {
		last := m.arms[n-1]
		if m.shares(last) {
			// Its tests say which pattern gives the variables their values.
		} else if r := rows[last][0]; slices.ContainsFunc(r.tests, test.needsIf) {
			covered = false // no value gets to it, but it needs its variables
		} else {
			rows[last] = []*row{{arm: last, vars: r.vars}} // nothing else gets to it
		}
	}
	used := make([]bool, len(elts))
	names := make([]string, len(elts)) // those of the arms, for the results of a call that no variable has
	for i, p := range m.places {
		if call != nil || m.results != nil && isExpression(i) {
			names[i] = m.resultName(rows, p)
		}
	}
	for _, a := range m.arms {
		conditions = conditions && !m.shares(a)
		rs := rows[a]
		for _, r := range rs {
			for _, t := range r.tests {
				used[index[t.at.root()]] = true
				conditions = conditions && !t.needsIf()
			}
			for _, v := range r.vars {
				used[index[v.at.root()]] = true
			}
			if m.shares(a) {
				continue // it has its own variables
			}
			r.vars = slices.DeleteFunc(r.vars, func(v patternVar) bool {
				i, ok := index[v.at]
				return ok && names[i] != "" && v.isValue() // the one of the header is this one
			})
		}
		if a.Guard != nil && (l.hoists[a.Guard] || !l.isBool(a.Guard) || len(l.isVars(a.Guard)) > 0 || len(rs[0].vars) > 0) {
			conditions = false
		}
	}

	// The values that are names stay where they are if nothing can change them.
	var vars, values code
	fresh := false
	for i, elt := range elts {
		var c code
		if call == nil {
			c = codes[i]
		}
		_, isIdent := ast.Unparen(elt).(*ast.Ident)
		name := "_"
		switch {
		case !used[i] && covered:
			if isExpression(i) {
				continue
			}
		case names[i] != "":
			name = names[i]
			m.shared = append(m.shared, name)
			m.places[i].elem = l.ref(name, elt)
			fresh = true
		case isName(c) && !isExpression(i) && l.mode != Editor:
			m.places[i].elem = c
			continue
		case isIdent && l.mode != Editor && !m.guardsRun() && (!m.looksForErrors() || l.isPrivate(elt)):
			m.places[i].elem = c.repeat()
			continue
		case !m.several() && !m.guardsRun() && l.pointerOf(elt) != nil && rows[m.arms[0]][0].reads():
			m.pointer = l.pointerOf(elt)
			m.places[i].elem = c.repeat()
			continue
		default:
			name = l.newName()
			m.places[i].elem = l.ref(name, elt)
			fresh = true
		}
		at := l.offset(elt.Pos())
		if vars != nil {
			vars = append(vars, gen(", ", at)...)
			values = append(values, gen(", ", at)...)
		}
		vars = append(vars, gen(name, at)...)
		values = append(values, l.inHeader(elt, c)...)
	}
	if call != nil {
		values = l.inHeader(m.e.X, call)
	}
	var header code
	if vars != nil {
		assign := " = "
		if fresh {
			assign = " := "
		}
		header = slices.Concat(vars, gen(assign, l.offset(m.e.X.Pos())), values)
	}
	if !m.several() {
		m.v = m.places[0].elem
	}

	if !conditions && m.isPlain(covered) {
		m.plainHeader(header)
		m.endPlain(m.tupleIfs(rows, covered, m.firstPlain()), !covered)
		return
	}
	l.gen("switch ", m.e.Match)
	if header != nil {
		l.add(header)
		l.gen("; ", m.e.X.End())
	}
	if conditions {
		m.tupleConditions(rows, covered)
	} else {
		m.tupleSequence(rows, covered)
	}
}

// joinsErrors reports whether c is the error of all the elements of a go for, cmp.Or(errs...): an expression
// that the translation adds, which can run many times.
func joinsErrors(c code) bool { return isName(c) && strings.HasSuffix(c[0].text, "...)") }

// splitNames returns the code for each of the n values that c, the variables of the results of a call and maybe
// an expression after them, has, or nil if c is something else.
func splitNames(c code, n int) []code {
	if len(c) != 1 || c[0].kind != generated {
		return nil
	}
	texts := strings.Split(c[0].text, ", ")
	if len(texts) != n || !token.IsIdentifier(texts[0]) {
		return nil
	}
	list := make([]code, n)
	for i, text := range texts {
		list[i] = code{c[0]}
		list[i][0].text = text
	}
	return list
}

// resultName returns the name that all the arms which take the value at at as it is give it, if it can be that
// of its variable, which is in all of them. Otherwise, it returns "".
func (m *matcher) resultName(rows map[*matchArm][]*row, at *place) string {
	l := m.l
	if l.mode == Editor || l.mode == reference {
		return ""
	}
	ids := make(map[*matchArm]*ast.Ident)
	name := ""
	for _, a := range m.arms {
		if m.shares(a) {
			continue
		}
		for _, v := range rows[a][0].vars {
			if v.at != at || !v.isValue() {
				continue
			}
			if name != "" && name != v.id.Name || ids[a] != nil || m.guardChanges(a, v.id) {
				return ""
			}
			name, ids[a] = v.id.Name, v.id
		}
	}
	if name == "" || l.codeNeeds(name) {
		return ""
	}
	inType := func(t types.Type) bool { return t != nil && hasWord(types.GoTypeString(t, nil), name) }
	for _, a := range m.arms {
		if ids[a] == nil && (l.needsName(a.Arm, name) || m.hidesSome(name)) {
			return ""
		}
		// What tests the patterns comes after the variable, and can need something else with its name.
		hides := false
		for _, p := range a.Patterns {
			ast.Inspect(p, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok {
					obj := l.types.Info.ObjectOf(id)
					_, isVar := l.types.Info.Defs[id].(*types.Var)
					hides = hides || id.Name == name && id != ids[a] || isVar && inType(obj.Type())
				}
				if e, ok := n.(ast.Expr); ok {
					known := l.types.Info.Patterns[e]
					hides = hides || known != nil && inType(known.Struct)
				}
				return !hides
			})
		}
		if hides {
			return ""
		}
	}
	return name
}

// testsEnum reports whether some row tests a value whose type is an enum, which can have
// values that no variant has.
func testsEnum(rows map[*matchArm][]*row) bool {
	for _, rs := range rows {
		if slices.ContainsFunc(rs, func(r *row) bool { return slices.ContainsFunc(r.tests, func(t test) bool { return t.at.isEnum() }) }) {
			return true
		}
	}
	return false
}

// tupleRows returns the rows of the arm a of a match on several values. If a pattern
// has all the values, as _ alone, it is the only one. A pattern with an error has no
// row, in an Editor translation: if the arm has no other, its only row is never. For a match
// on one value, each pattern has its row.
func (m *matcher) tupleRows(a *matchArm) []*row {
	var rows []*row
	if !m.several() {
		rows = m.rows([]*matchArm{a}, m.places[0])
		if i := slices.IndexFunc(rows, func(r *row) bool { return len(r.tests) == 0 && !r.wrong }); i >= 0 && !m.shares(a) {
			return rows[i : i+1]
		}
	}
	for i, p := range a.Patterns {
		if !m.several() {
			break
		}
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
			r.add(m.l, elt, m.l.types.Info.Patterns[elt], m.places[k])
		}
		if a.all && len(r.tests) == 0 && !m.shares(a) {
			return []*row{r}
		}
		rows = append(rows, r)
	}
	rows = slices.DeleteFunc(rows, func(r *row) bool { return r.wrong && len(r.tests) == 0 })
	if len(rows) == 0 {
		return []*row{{arm: a, never: true}}
	}
	return rows
}

// tupleConditions writes the arms of a match on several values as the cases of a
// switch statement without a value, after its header.
func (m *matcher) tupleConditions(rows map[*matchArm][]*row, covered bool) {
	l := m.l
	l.gen("{", m.e.X.End())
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
	m.l.gen("{ default: ", m.e.X.End())
	m.end(m.tupleIfs(rows, covered, m.e.Lbrace+1), !covered, "")
}

// tupleIfs writes the if statements of the arms, and what is before them from pos on, and
// returns where the last one ends.
func (m *matcher) tupleIfs(rows map[*matchArm][]*row, covered bool, pos token.Pos) token.Pos {
	l := m.l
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
	return pos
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

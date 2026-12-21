package transpile

import (
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// This file writes the code for the patterns that look for an error in another, which
// is the value of a match or is in a place of it: a variable or a constant, which
// errors.Is looks for,
//
//	match err {
//		io.EOF => 1
//		(e *fs.PathError) => 2
//		_ => 3
//	}
//
// and a variable of another type, which errors.As looks for. Its variable is in the header
// of the statement:
//
//	switch e := (*fs.PathError)(nil); {
//	case errors.Is(err, io.EOF):
//		tmp1 = 1
//	case errors.As(err, &e):
//		tmp1 = 2
//	default:
//		tmp1 = 3
//	}

// isErrorPattern reports whether known is a pattern that errors.Is or errors.As looks for.
func isErrorPattern(known *types.Pattern) bool {
	return known != nil && (known.Kind == types.ErrorPattern || known.Kind == types.ErrorTypePattern)
}

// asVar returns the variable with its type of p, a pattern that errors.As looks for.
func asVar(p ast.Expr) *ast.PatternVar {
	if paren, ok := p.(*ast.ParenExpr); ok {
		p = paren.X
	}
	v, _ := p.(*ast.PatternVar)
	return v
}

// isNamedAs reports whether known, the pattern p, is one that errors.As looks for with a
// variable, which has to be declared before.
func isNamedAs(p ast.Expr, known *types.Pattern) bool {
	if known == nil || known.Kind != types.ErrorTypePattern {
		return false
	}
	v := asVar(p)
	return v != nil && v.Name.Name != "_"
}

func (t test) isNamedAs() bool { return isNamedAs(t.Expr, t.known) }

// namedAs returns the variable of the pattern of the arm that errors.As looks for with
// one, or nil. Such a pattern is the only one of its arm.
func (m *matcher) namedAs(a *matchArm) *ast.PatternVar {
	for i, p := range a.Patterns {
		if isNamedAs(p, a.patterns[i]) {
			return asVar(p)
		}
	}
	return nil
}

// testsErrors reports whether some pattern of the arms looks for an error.
func (m *matcher) testsErrors() bool {
	return slices.ContainsFunc(m.arms, func(a *matchArm) bool { return slices.ContainsFunc(a.patterns, isErrorPattern) })
}

// errorTest returns the code for the condition that the error v has the pattern p,
// whose kind is known. target is the variable for errors.As, or nil if it has none.
func (m *matcher) errorTest(p ast.Expr, known *types.Pattern, v, target code) code {
	l := m.l
	start, end := l.offset(p.Pos()), l.offset(p.End())
	pkg := l.stdPackage("errors", p.Pos())
	if known.Kind == types.ErrorPattern {
		return slices.Concat(gen(pkg+".Is(", start), v, gen(", ", start), m.expr(ast.Unparen(p)), gen(")", end))
	}
	c := slices.Concat(gen(pkg+".As(", start), v, gen(", ", start))
	if target == nil {
		t := asVar(p).Type
		return slices.Concat(c, gen(l.builtin("new", p.Pos())+"(", start), l.expr(t), gen("))", end))
	}
	return slices.Concat(c, gen("&", start), target, gen(")", end))
}

// zero returns the code for the zero value of the type of v, the variable of a pattern
// that errors.As looks for, in the header of a statement.
func (m *matcher) zero(v *ast.PatternVar) code {
	l := m.l
	start, end := l.offset(v.Type.Pos()), l.offset(v.Type.End())
	t := l.expr(v.Type)
	typ := l.types.Info.TypeOf(v.Type)
	if typ != nil && !isTypeParam(typ) {
		switch typ.Underlying().(type) {
		case *types.Pointer, *types.Interface, *types.Map, *types.Slice, *types.Chan, *types.Signature:
			return slices.Concat(gen("(", start), t, gen(")("+l.builtin("nil", v.Pos())+")", end))
		case *types.Struct, *types.Array:
			return slices.Concat(gen("(", start), t, gen("{})", end)) // its braces could be those of the statement
		}
	}
	return slices.Concat(gen("*"+l.builtin("new", v.Pos())+"(", start), t, gen(")", end))
}

// reads returns the code that reads the values of the match expression.
func (m *matcher) reads() []code {
	list := []code{m.x, m.v}
	for _, p := range m.places {
		list = append(list, p.elem)
	}
	return list
}

// asTarget returns the variable for errors.As in the pattern whose variable is v: v
// itself, unless what reads the values of the match expression has its name; then it
// is another, and direct is false.
func (m *matcher) asTarget(v *ast.PatternVar) (name code, direct bool) {
	l := m.l
	if !slices.ContainsFunc(m.reads(), func(c code) bool { return l.textMentions(c, v.Name.Name) }) {
		return l.source(v.Name.Pos(), v.Name.End()), true
	}
	return gen(l.newName(), l.offset(v.Name.Pos())), false
}

// asIf writes the header of an if statement up to the condition that the value has the
// pattern of the test i of r, which errors.As looks for with a variable, and returns
// what is left of r.
func (m *matcher) asIf(r *row, i int) *row {
	l := m.l
	t := r.tests[i]
	v := asVar(t.Expr)
	next := &row{arm: r.arm, vars: slices.Clone(r.vars), tests: slices.Delete(slices.Clone(r.tests), i, i+1)}
	target, direct := m.asTarget(v)
	if !direct {
		next.vars = append(next.vars, patternVar{v.Name, &place{elem: target}})
	}
	l.gen("if ", t.Pos())
	l.add(target)
	l.gen(" := ", t.Pos())
	l.add(m.zero(v))
	l.gen("; ", t.Pos())
	l.add(m.errorTest(t.Expr, t.known, m.at(t.at, t.Pos()), target.repeat()))
	return next
}

// targetsFit reports whether the variables for errors.As that the patterns of the arms
// need can be in the header of a switch statement: their names are nothing else in the
// other arms or in the value.
func (m *matcher) targetsFit() bool {
	for _, a := range m.arms {
		v := m.namedAs(a)
		if v == nil {
			continue
		}
		name := v.Name.Name
		if m.l.textMentions(m.x, name) || slices.ContainsFunc(m.arms, func(b *matchArm) bool { return b != a && hasIdent(b.Arm, name) }) {
			return false
		}
	}
	return true
}

// headerTargets returns the variables for errors.As that the patterns of the arms need,
// and their values, for the header of a switch statement; see targetsFit.
func (m *matcher) headerTargets() (names, values code) {
	l := m.l
	for _, a := range m.arms {
		v := m.namedAs(a)
		if v == nil {
			continue
		}
		at := l.offset(v.Pos())
		if names != nil {
			names = append(names, gen(", ", at)...)
			values = append(values, gen(", ", at)...)
		}
		target := l.source(v.Name.Pos(), v.Name.End())
		names = append(names, target...)
		values = append(values, m.zero(v)...)
		if m.targets == nil {
			m.targets = make(map[*matchArm]code)
		}
		m.targets[a] = target.repeat()
	}
	return names, values
}

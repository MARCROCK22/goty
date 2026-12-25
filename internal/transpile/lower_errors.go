package transpile

import (
	"go/token"
	"slices"
	"strings"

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

// A variant of an enum whose values are errors is a type for errors.As too, with a variable
// if something is asked of its data:
//
//	match err {
//		StoreError.NotFound(kind, id) => id
//		StoreError.Conflict => 1
//		StoreError.Closed => 2
//		_ => 3
//	}
//
//	switch tmp2 := (StoreErrorNotFound{}); {
//	case errors.As(err, &tmp2):
//		kind, id := tmp2.Kind, tmp2.Id
//		tmp1 = id
//	case errors.As(err, new(StoreErrorConflict)):
//		tmp1 = 1
//	case errors.Is(err, StoreErrorClosed{}):
//		tmp1 = 2
//	default:
//		tmp1 = 3
//	}

// isErrorPattern reports whether known is a pattern that errors.Is or errors.As looks for.
func isErrorPattern(known *types.Pattern) bool {
	return known != nil && (known.Kind == types.ErrorPattern || known.Kind == types.ErrorTypePattern || known.Kind == types.ErrorVariantPattern || known.Asks == types.ErrorTypePattern)
}

// asVar returns the variable with its type of p, a pattern that errors.As looks for or that takes
// the values of a type. A type alone is as one with "_", and so is that of a struct with its fields.
func asVar(p ast.Expr) *ast.PatternVar {
	switch p := p.(type) {
	case *ast.PatternVar:
		return p
	case *ast.ParenExpr:
		if v, ok := p.X.(*ast.PatternVar); ok {
			return v
		}
	case *ast.CompositeLit:
		return &ast.PatternVar{Name: &ast.Ident{NamePos: p.Pos(), Name: "_"}, Type: p.Type}
	}
	return &ast.PatternVar{Name: &ast.Ident{NamePos: p.Pos(), Name: "_"}, Type: p}
}

// isNamedAs reports whether known, the pattern p, is one that errors.As looks for with a
// variable, which has to be declared before.
func isNamedAs(p ast.Expr, known *types.Pattern) bool {
	if known == nil || known.Kind != types.ErrorTypePattern {
		return false
	}
	return asVar(p).Name.Name != "_"
}

func (t test) isNamedAs() bool { return isNamedAs(t.Expr, t.known) }

// isVariantAs reports whether known, the pattern p, is a variant that errors.As looks for with
// a variable: there is a pattern for its data that takes something else than any value.
func (l *lowerer) isVariantAs(p ast.Expr, known *types.Pattern) bool {
	return known != nil && known.Kind == types.ErrorVariantPattern &&
		slices.ContainsFunc(l.data(p, known), func(d datum) bool { return !d.is(types.AnyPattern) })
}

// asksVariants reports whether some pattern of the arm is as those of isVariantAs.
func (m *matcher) asksVariants(a *matchArm) bool {
	for i, p := range a.Patterns {
		if m.l.isVariantAs(p, a.patterns[i]) {
			return true
		}
	}
	return false
}

// A variantAs is what is left of the row of an arm once errors.As has found its variant, whose
// variable is target.
type variantAs struct {
	*row
	target code
}

// variantAs returns what is left of the test number i of r, a variant that errors.As looks for
// with a variable.
func (m *matcher) variantAs(r *row, i int) variantAs {
	t := r.tests[i]
	o := newOption(t)
	o.name = gen(m.l.newName(), m.l.offset(t.Pos()))
	return variantAs{r.in(m.l, o, i, m.l.data(t.Expr, t.known)), o.name}
}

// variantZero returns the code for the zero value of the type of the variant in p, in the
// header of a statement.
func (m *matcher) variantZero(p ast.Expr, known *types.Pattern) code {
	l := m.l
	return slices.Concat(gen("(", l.offset(p.Pos())), l.structName(known.Variant, known.Struct, patternName(p), p), gen("{})", l.offset(p.End())))
}

// variantIf writes the header of an if statement up to the condition that errors.As finds the
// variant of the test i of r, and returns what is left of r.
func (m *matcher) variantIf(r *row, i int) *row {
	l := m.l
	t := r.tests[i]
	value := m.at(t.at, t.Pos())
	as := m.variantAs(r, i)
	l.gen("if ", t.Pos())
	l.add(as.target)
	l.gen(" := ", t.Pos())
	l.add(m.variantZero(t.Expr, t.known))
	l.gen("; ", t.Pos())
	l.add(m.errorTest(t.Expr, t.known, value, as.target.repeat()))
	return as.row
}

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
	if target == nil && known.Kind == types.ErrorVariantPattern {
		name := l.structName(known.Variant, known.Struct, patternName(p), p)
		if len(known.Variant.Params()) == 0 {
			return slices.Concat(gen(pkg+".Is(", start), v, gen(", ", start), name, gen("{})", end))
		}
		return slices.Concat(c, gen(l.builtin("new", p.Pos())+"(", start), name, gen("))", end))
	}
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
// itself, unless the code after its declaration could need something else with its
// name: what reads the values of the match expression, the other tests, which are
// written after it, the "else" of its statement, or the code that the translation writes.
// Then it is another, and direct is false.
func (m *matcher) asTarget(v *ast.PatternVar, others []test) (name code, direct bool) {
	l := m.l
	n := v.Name.Name
	if m.sharing == nil && !slices.ContainsFunc(m.reads(), func(c code) bool { return l.textMentions(c, n) }) &&
		!slices.ContainsFunc(others, func(t test) bool { return hasIdent(t.Expr, n) }) && !l.codeNeeds(n) && !m.elseNeeds(n) {
		return l.source(v.Name.Pos(), v.Name.End()), true
	}
	return gen(l.newName(), l.offset(v.Name.Pos())), false
}

// codeNeeds reports whether code that the translation writes could need name: the name
// of a package of the file, of one that the translation imports, or a predeclared one.
func (l *lowerer) codeNeeds(name string) bool {
	switch name {
	case "errors", "fmt", "slices", "strconv", "strings", "time":
		return true
	}
	if types.Universe.Lookup(name) != nil {
		return true
	}
	return l.isImport(name) || l.isVariantInGo(name)
}

// isImport reports whether name is that of a package of the file.
func (l *lowerer) isImport(name string) bool {
	if l.types == nil {
		return false
	}
	_, isPkg := l.types.Info.Scopes[l.AST].Lookup(name).(*types.PkgName)
	return isPkg
}

// isVariantInGo reports whether name is the one that a variant of an enum has in Go, as
// LevelDebug, if the file can use it without the name of a package.
func (l *lowerer) isVariantInGo(name string) bool {
	if l.types == nil {
		return false
	}
	for _, scope := range []*types.Scope{l.types.Pkg.Scope(), l.types.Info.Scopes[l.AST]} { // the second one has what a dot import gives
		for _, enumName := range scope.Names() {
			if !strings.HasPrefix(name, enumName) {
				continue
			}
			obj, ok := scope.Lookup(enumName).(*types.TypeName)
			if !ok {
				continue
			}
			if enum := types.EnumOf(obj.Type()); enum != nil && slices.ContainsFunc(enum.Variants(), func(v *types.Variant) bool { return v.Obj().Name() == name }) {
				return true
			}
		}
	}
	return false
}

// looksForErrors reports whether a pattern of the arms, or one inside one, is one that
// errors.Is or errors.As looks for, or one that calls UnmarshalText. Those call methods, which
// could change a variable.
func (m *matcher) looksForErrors() bool {
	if m.l.types == nil {
		return false
	}
	found := false
	for _, a := range m.arms {
		for _, p := range a.Patterns {
			ast.Inspect(p, func(n ast.Node) bool {
				if e, ok := n.(ast.Expr); ok && isErrorPattern(m.l.types.Info.Patterns[e]) {
					found = true
				}
				if s, ok := n.(*ast.StringExpr); ok && m.l.unmarshals(s) {
					found = true
				}
				return !found
			})
		}
	}
	return found
}

// isPrivate reports whether e is the name of a local variable that only the code of its
// function can change: nothing takes its address, and no function literal or lambda uses
// it.
func (l *lowerer) isPrivate(e ast.Expr) bool {
	if !l.isLocal(e) {
		return false
	}
	obj := l.types.Info.Uses[ast.Unparen(e).(*ast.Ident)]
	private := true
	ast.Inspect(l.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.UnaryExpr:
			if id, ok := ast.Unparen(n.X).(*ast.Ident); ok && n.Op == token.AND && l.types.Info.Uses[id] == obj {
				private = false
			}
		case *ast.FuncLit, *ast.LambdaExpr:
			if hasObject(l.types.Info, n, obj) {
				private = false
			}
			return false
		}
		return private
	})
	return private
}

// hasObject reports whether n uses obj.
func hasObject(info *types.Info, n ast.Node, obj types.Object) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && info.Uses[id] == obj
		return !found
	})
	return found
}

// asIf writes the header of an if statement up to the condition that the value has the
// pattern of the test i of r, which errors.As looks for with a variable, and returns
// what is left of r.
func (m *matcher) asIf(r *row, i int) *row {
	l := m.l
	t := r.tests[i]
	v := asVar(t.Expr)
	if t.asksError() {
		next, target := m.ofType(r, i)
		l.gen("if ", t.Pos())
		if target != nil {
			l.add(target)
			l.gen(" := ", t.Pos())
			l.add(m.zero(v))
			l.gen("; ", t.Pos())
			target = target.repeat()
		}
		l.add(m.errorTest(t.Expr, t.known, m.at(t.at, t.Pos()), target))
		return next
	}
	next := &row{arm: r.arm, vars: slices.Clone(r.vars), tests: slices.Delete(slices.Clone(r.tests), i, i+1)}
	target, direct := m.asTarget(v, next.tests)
	if !direct {
		next.vars = append(next.vars, patternVar{id: v.Name, at: &place{elem: target}})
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
// other arms, in the value, or in the code that the translation writes for them.
func (m *matcher) targetsFit() bool {
	for _, a := range m.arms {
		for i, p := range a.Patterns {
			if !m.l.isVariantAs(p, a.patterns[i]) {
				continue
			}
			// What is in its data has to be in the same condition, and its variables are after it.
			if slices.ContainsFunc(m.l.data(p, a.patterns[i]), func(d datum) bool {
				return a.Guard != nil && d.is(types.VarPattern) || containsParts(d.Expr) || isText(d.Expr) || m.l.newTest(d.Expr, d.known, nil).needsIf()
			}) {
				return false
			}
		}
		v := m.namedAs(a)
		if v == nil {
			continue
		}
		name := v.Name.Name
		if m.l.textMentions(m.x, name) || m.l.codeNeeds(name) ||
			slices.ContainsFunc(m.arms, func(b *matchArm) bool { return b != a && (m.l.needsName(b.Arm, name) || m.hidesSome(name)) }) {
			return false
		}
	}
	return true
}

// headerTargets returns the variables for errors.As that the patterns of the arms need,
// and their values, for the header of a switch statement; see targetsFit.
func (m *matcher) headerTargets() (names, values code) {
	add := func(target, zero code, pos token.Pos) {
		at := m.l.offset(pos)
		if names != nil {
			names = append(names, gen(", ", at)...)
			values = append(values, gen(", ", at)...)
		}
		names = append(names, target...)
		values = append(values, zero...)
	}
	m.targets = make(map[*matchArm]code)
	m.variants = make(map[ast.Expr]variantAs)
	for _, a := range m.arms {
		if v := m.namedAs(a); v != nil {
			target := m.l.source(v.Name.Pos(), v.Name.End())
			add(target, m.zero(v), v.Pos())
			m.targets[a] = target.repeat()
		}
		for i, p := range a.Patterns {
			if known := a.patterns[i]; m.l.isVariantAs(p, known) {
				as := m.variantAs(&row{arm: a, tests: []test{m.l.newTest(p, known, &place{typ: m.typ})}}, 0)
				add(as.target, m.variantZero(p, known), p.Pos())
				m.variants[p] = as
			}
		}
	}
	return names, values
}

package transpile

import (
	"bytes"
	"go/token"
	"maps"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Match expressions. They become a switch statement:
//
//	x := match s { Shape.Circle(r) => r, Shape.Empty => 0 }
//
//	var x float64
//	switch tmp1 := s.(type) {
//	case ShapeCircle:
//		r := tmp1.R
//		x = r
//	case ShapeEmpty:
//		x = 0
//	default:
//		panic(fmt.Sprintf("goty: match does not cover Shape(%T)", tmp1))
//	}
//
// A guard that is false makes the next arms have their chance. Where that does
// not fit in the cases of a switch, the arms are if statements, one after the
// other, in one that only has a default case, which a break statement leaves.

// A matcher writes the code for a match expression.
type matcher struct {
	l      *lowerer
	e      *ast.MatchExpr
	to     sink
	stmt   bool // it is a statement
	typ    types.Type
	enum   *types.Enum // of the value, or nil
	data   bool        // it is an enum with data
	arms   []*matchArm
	x      code // the value
	v      code // the code to read the value again: a variable, or nil if it has none yet
	inCase code // the variable of a type switch, which has the type of the case
	// The variable of a type switch, if it has the name of the variables of the patterns
	// that take the values of a type; or nil.
	typeName *ast.Ident
	shared   []string // the variables of the arms that the values have: see sharedVariable and resultName
	pointer  code     // the one to p, if the value is *p and it is read there: see pointerOf; or nil
	other    ast.Node // the "else" of the statement that an "is" is in, or nil
	and      func()   // writes what else the header of the last if statement of a pattern has; or nil. See hold.
	header   code     // what the header of the first one has before its condition; or nil
	// The variables for errors.As of the arms, in the header of the statement, and of the
	// patterns that are variants.
	targets  map[*matchArm]code
	variants map[ast.Expr]variantAs
	// For a match on several values: the expressions that give them, or the types of the results of the
	// call that does.
	tuple   *ast.TupleExpr
	results []types.Type
	places  []*place // where each value is, also for one whose parts have patterns

	sharing *sameVars // the variables of the arm whose patterns are written, if they share them; or nil
	enums   bool      // some pattern for them tests an enum
}

type matchArm struct {
	*ast.Arm
	Patterns []ast.Expr       // those of Arm: see pointerVars
	arrow    token.Pos        // position of "=>", or the end of the arm if it is missing
	patterns []*types.Pattern // an element is nil after an error
	all      bool             // the pattern has any value
	variable *ast.Ident       // the pattern, if it is a variable
	block    *armBlock        // if it is a block that has a value
}

// match writes statements for e that use its value with to. If e is a
// statement, to is not used.
func (l *lowerer) match(e *ast.MatchExpr, to sink, stmt bool) {
	info := l.needTypes()
	m := &matcher{l: l, e: e, to: to, stmt: stmt}
	if t := info.TypeOf(e.X); t != nil {
		m.typ = types.Default(t)
		m.enum = types.EnumOf(t)
		m.data = m.enum != nil && m.enum.HasData()
	}
	guards := false
	for _, a := range e.Arms {
		arm := &matchArm{Arm: a, Patterns: l.pointerVars(a.Patterns), arrow: a.Arrow}
		if !a.Arrow.IsValid() {
			arm.arrow = a.End()
		}
		for _, p := range arm.Patterns {
			known := info.Patterns[p]
			if known == nil {
				l.fail(p)
			} else if known.Kind == types.AnyPattern {
				arm.all = true
			} else if known.Kind == types.VarPattern {
				arm.all = true
				if len(a.Patterns) == 1 { // if not, see lower_same.go
					arm.variable = ast.PatternName(p)
				}
			} else if l.hasAll(p) {
				arm.all = true
			}
			arm.patterns = append(arm.patterns, known)
		}
		if a.Body != nil && !stmt {
			arm.block = l.newArmBlock(a.Body, to)
		}
		guards = guards || a.Guard != nil
		m.arms = append(m.arms, arm)
	}

	if t, ok := e.X.(*ast.TupleExpr); ok {
		m.tuple = t
	} else if t, ok := info.TypeOf(e.X).(*types.Tuple); ok && t.Len() > 1 {
		m.results = l.typesIn(t)
	}
	if m.several() {
		m.tupleMatch()
		return
	}
	l.several[ast.Unparen(e.X)] = false // with an error, a go (f(), g()) could give several here
	shares := m.sharesSome()
	byType := l.mode != reference && !guards && !shares && m.testsTypes() && m.typeCases()
	if !byType && m.hasParts() {
		m.tupleMatch()
		return
	}

	m.x = l.expr(e.X)
	if isName(m.x) && !joinsErrors(m.x) {
		m.v = m.x
	} else if _, ok := ast.Unparen(e.X).(*ast.Ident); ok && !m.guardsRun() && (!m.looksForErrors() || l.isPrivate(e.X)) {
		m.v = m.x.repeat()
	}

	var groups [][]*matchArm
	switch {
	case l.mode == reference:
		m.sequence()
	case m.data && m.hasNested():
		if l.mode == Editor {
			m.sequence()
		} else {
			m.nested()
		}
	case m.data && !guards:
		for _, a := range m.arms {
			groups = append(groups, []*matchArm{a})
		}
		m.typeSwitch(groups)
	case m.data:
		if groups = m.group(); groups != nil {
			m.typeSwitch(groups)
		} else {
			m.sequence()
		}
	case byType:
		for _, a := range m.arms {
			groups = append(groups, []*matchArm{a})
		}
		m.typeSwitch(groups)
	case shares:
		m.sequence()
	case !guards && len(m.arms) > 0 && !m.arms[0].all && !m.testsErrors() && !m.testsTypes():
		m.valueSwitch()
	case m.simpleGuards() && m.targetsFit() && !m.testsTypes():
		m.conditions()
	default:
		m.sequence()
	}
}

// several reports whether the match is on several values.
func (m *matcher) several() bool { return m.tuple != nil || m.results != nil }

// guardsRun reports whether some guard does more than read variables, so that
// the value could change.
func (m *matcher) guardsRun() bool {
	return slices.ContainsFunc(m.e.Arms, func(a *ast.Arm) bool { return a.Guard != nil && m.l.runs(a.Guard) })
}

// variable writes, for the header of a statement, the declaration of a variable
// with the value, if there is none yet. If nothing reads the value, it is only
// evaluated: a variable needs that too, because Go could see no other use of it.
func (m *matcher) variable() (header code) {
	name, assign, value := m.variableParts()
	return slices.Concat(name, assign, value)
}

// variableParts returns what variable writes: the variable, the assignment and the
// value; or nils.
func (m *matcher) variableParts() (name, assign, value code) {
	l := m.l
	at := l.offset(m.e.Match)
	read := !m.covered()
	for i, a := range m.arms {
		// The last arm has all the values that are left, if there are no others.
		read = read || a.variable != nil || !a.all && i < len(m.arms)-1 || m.shares(a)
	}
	if !read || l.mode == Editor && len(m.arms) == 0 { // somebody is going to write the arms
		return gen("_", at), gen(" = ", at), l.inHeader(m.e.X, m.x)
	}
	if m.v != nil {
		return nil, nil, nil
	}
	if id := m.sharedVariable(); id != nil {
		name = l.source(id.Pos(), id.End())
		m.v = name[:1].repeat()
		m.shared = []string{id.Name}
		for _, a := range m.arms {
			if a.variable != nil {
				a.variable = nil
			}
		}
	} else {
		temp := l.newName()
		name = gen(temp, at)
		m.v = l.ref(temp, m.e.X)
	}
	return name, gen(" := ", at), l.inHeader(m.e.X, m.x)
}

// sharedVariable returns the variable that all the arms with one have for the
// value, if the others do not use its name for something else and no guard changes the one of
// its arm. Otherwise, it returns nil.
func (m *matcher) sharedVariable() *ast.Ident {
	if m.l.mode == Editor || m.l.mode == reference {
		return nil
	}
	var id *ast.Ident
	for _, a := range m.arms {
		if a.variable != nil {
			if id != nil && id.Name != a.variable.Name || m.guardChanges(a, a.variable) {
				return nil
			}
			id = a.variable
		}
	}
	if id == nil {
		return nil
	}
	for _, a := range m.arms {
		if a.variable == nil && (m.l.needsName(a.Arm, id.Name) || m.hidesSome(id.Name)) {
			return nil
		}
	}
	return id
}

// hidesSome reports whether a variable called name around all the arms would hide a type, a package or
// something predeclared, which the code that the translation writes in those without it can need.
func (m *matcher) hidesSome(name string) bool {
	if m.l.isVariantInGo(name) {
		return true
	}
	obj := m.l.lookup(name, m.e.Pos())
	switch obj.(type) {
	case nil:
		return false
	case *types.TypeName, *types.PkgName:
		return true
	}
	return obj.Parent() == types.Universe
}

// guardChanges reports whether the guard of the arm could change id, one of its variables: a statement
// assigns to it, a function literal has it, or something takes its address. The next arms have the value as it was.
func (m *matcher) guardChanges(a *matchArm, id *ast.Ident) bool {
	info := m.l.types.Info
	obj := info.Defs[id]
	if a.Guard == nil || obj == nil {
		return false
	}
	isVar := func(e ast.Expr) bool { // or a part of it
		for {
			switch x := ast.Unparen(e).(type) {
			case *ast.Ident:
				return info.Uses[x] == obj
			case *ast.SelectorExpr:
				e = x.X
			case *ast.IndexExpr:
				e = x.X
			default:
				return false
			}
		}
	}
	changes := false
	ast.Inspect(a.Guard, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			changes = changes || hasObject(info, n, obj)
		case *ast.AssignStmt:
			changes = changes || slices.ContainsFunc(n.Lhs, isVar)
		case *ast.IncDecStmt:
			changes = changes || isVar(n.X)
		case *ast.RangeStmt:
			changes = changes || isVar(n.Key) || isVar(n.Value)
		case *ast.UnaryExpr:
			changes = changes || n.Op == token.AND && isVar(n.X)
		case *ast.SliceExpr:
			_, isArray := types.CommonUnder(info.TypeOf(n.X)).(*types.Array)
			changes = changes || isArray && isVar(n.X)
		case *ast.SelectorExpr:
			if s := info.Selections[n]; s != nil && s.Kind() == types.MethodVal && isVar(n.X) {
				sig, _ := s.Obj().Type().(*types.Signature)
				_, isPointer := types.CommonUnder(info.TypeOf(n.X)).(*types.Pointer)
				if sig != nil && sig.Recv() != nil && !isPointer {
					_, takes := sig.Recv().Type().(*types.Pointer)
					changes = changes || takes
				}
			}
		}
		return !changes
	})
	return changes
}

// The forms of the code.

// typeSwitch writes a type switch, with a case for the arms of each group.
// Only the last one of a group has no guard.
func (m *matcher) typeSwitch(groups [][]*matchArm) {
	l := m.l
	// The variable of the switch is only there if something needs it.
	needsVar := m.v == nil && !m.covered()
	for _, a := range m.arms {
		needsVar = needsVar || len(m.bindings(a)) > 0 || m.v == nil && (a.variable != nil || m.shares(a)) || m.typeArm(a) != nil
	}
	m.typeHeader(needsVar)
	m.body(groups, func(a *matchArm) {
		for i, p := range a.Patterns {
			if i > 0 {
				l.copy(a.Patterns[i-1].End(), p.Pos())
			}
			m.typeCase(p, a.patterns[i])
		}
	})
}

// typeHeader writes a type switch up to its brace, with a variable if needsVar is
// set.
func (m *matcher) typeHeader(needsVar bool) {
	l := m.l
	l.gen("switch ", m.e.Match)
	if needsVar {
		var name string
		if m.typeName = m.typeVar(); m.typeName != nil {
			name = m.typeName.Name
		} else {
			name = l.newName()
		}
		l.gen(name+" := ", m.e.Match)
		m.inCase = l.ref(name, m.e.X)
		if m.v == nil {
			m.v = m.inCase
		}
	}
	l.add(m.asserted(m.x))
	l.gen(".(type) {", m.e.X.End())
}

// typeCase writes the pattern p in a case of a type switch.
func (m *matcher) typeCase(p ast.Expr, known *types.Pattern) { m.l.add(m.caseCode(p, known)) }

func (m *matcher) caseCode(p ast.Expr, known *types.Pattern) code {
	if known != nil && known.Kind == types.VariantPattern {
		return m.l.structName(known.Variant, known.Struct, patternName(p), p)
	}
	if isTypePattern(known) {
		return m.typeOf(p)
	}
	return m.expr(p) // nil
}

// patternName returns the name of the variant in the pattern p.
func patternName(p ast.Expr) *ast.Ident {
	if call, ok := p.(*ast.CallExpr); ok {
		p = call.Fun
	}
	if sel, ok := p.(*ast.SelectorExpr); ok {
		return sel.Sel
	}
	return p.(*ast.Ident)
}

// valueSwitch writes a switch statement for a match without guards whose
// patterns are constants or nil.
func (m *matcher) valueSwitch() {
	l := m.l
	needsVar := !m.covered() || slices.ContainsFunc(m.arms, func(a *matchArm) bool { return a.variable != nil })
	l.gen("switch ", m.e.Match)
	if needsVar && m.v == nil {
		l.add(m.variable())
		l.gen("; ", m.e.X.End())
		l.add(m.v)
	} else {
		l.add(l.inHeader(m.e.X, m.x))
	}
	l.gen(" {", m.e.X.End())
	var groups [][]*matchArm
	for _, a := range m.arms {
		groups = append(groups, []*matchArm{a})
	}
	m.body(groups, func(a *matchArm) {
		for i, p := range a.Patterns {
			if i > 0 {
				l.copy(a.Patterns[i-1].End(), p.Pos())
			}
			l.add(m.value(p, a.patterns[i]))
		}
	})
}

// value returns the code for the pattern p, a constant or nil.
func (m *matcher) value(p ast.Expr, known *types.Pattern) code {
	if known != nil && known.Variant != nil {
		return m.l.constant(known.Variant, patternName(p), p)
	}
	return m.expr(p)
}

// operand returns the code for the pattern p, a constant or nil, as an operand
// of a comparison.
func (m *matcher) operand(p ast.Expr, known *types.Pattern) code {
	c := m.value(p, known)
	_, parens := p.(*ast.ParenExpr)
	if _, ok := ast.Unparen(p).(*ast.BinaryExpr); ok || !parens && hasComposite(p) {
		c = slices.Concat(gen("(", m.l.offset(p.Pos())), c, gen(")", m.l.offset(p.End())))
	}
	return c
}

// hasComposite reports whether there is a composite literal in p, which is an
// error in a pattern, where its braces could be those of an if statement.
func hasComposite(p ast.Expr) (has bool) {
	ast.Inspect(p, func(n ast.Node) bool {
		_, ok := n.(*ast.CompositeLit)
		has = has || ok
		return !has
	})
	return has
}

// expr returns the code for the pattern p as an expression. If p has the types
// of its variables, there is an error in it, and it goes without them: see
// useTypes.
func (m *matcher) expr(p ast.Expr) code {
	l := m.l
	if l.hoists[p] { // an error: there is no place for its statements
		defer func(closures bool) { l.closures = closures }(l.closures)
		l.closures = true
	}
	return m.withoutTypes(p)
}

// withoutTypes returns the code for the pattern p as an expression, with its variables
// without their types. What is around them is translated: f(a T, x?.y) has syntax of goty.
func (m *matcher) withoutTypes(p ast.Expr) code {
	l := m.l
	p = l.pointerVar(p)
	if sel, ok := p.(*ast.SelectorExpr); ok && l.mode == Editor && sel.Sel.Name == "_" && !bytes.HasPrefix(l.Src[l.offset(sel.Sel.Pos()):], []byte("_")) {
		// Its name is not there yet, and what comes next would be a part of it: E. =>
		dot := bytes.TrimRight(l.Src[l.offset(sel.Pos()):l.offset(sel.Sel.Pos())], " \t\r\n")
		end := sel.Pos() + token.Pos(len(dot))
		return append(l.source(sel.Pos(), end), gen("_", l.offset(end))...)
	}
	if !m.hasPatterns(p) {
		return l.expr(p)
	}
	switch p := p.(type) {
	case *ast.TupleExpr, *ast.ListPattern: // an error: patterns for something else
		c := gen("[]"+l.builtin("any", p.Pos())+"{", l.offset(p.Pos()))
		for _, elt := range ast.PatternParts(p) {
			c = append(c, m.withoutTypes(elt)...)
			c = append(c, gen(", ", l.offset(elt.End()))...)
		}
		return append(c, gen("}", l.offset(p.End()))...)
	case *ast.StringExpr: // only its variables
		c := gen(l.stdPackage("fmt", p.Pos())+".Sprint(", l.offset(p.Pos()))
		for _, part := range ast.PatternParts(p) {
			c = append(c, m.withoutTypes(part)...)
			c = append(c, gen(", ", l.offset(part.End()))...)
		}
		return append(c, gen(")", l.offset(p.End()))...)
	case *ast.PatternVar:
		return l.source(p.Name.Pos(), p.Name.End())
	case *ast.RestPattern:
		if p.Name == nil {
			return gen(l.builtin("nil", p.Pos()), l.offset(p.Pos()))
		}
		return l.source(p.Name.Pos(), p.Name.End())
	case *ast.CompositeLit:
		c := l.source(p.Pos(), p.Lbrace+1)
		for _, elt := range p.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				c = append(c, l.source(kv.Pos(), kv.Value.Pos())...)
				elt = kv.Value
			}
			c = append(c, m.withoutTypes(elt)...)
			c = append(c, gen(", ", l.offset(elt.End()))...)
		}
		return append(c, gen("}", l.offset(p.End()))...)
	case *ast.ParenExpr:
		// Without what is after the variable, which can be a comma: (n int,).
		return slices.Concat(l.source(p.Lparen, p.X.Pos()), m.withoutTypes(p.X), gen(")", l.offset(p.End())))
	case *ast.CallExpr:
		c := slices.Concat(l.expr(p.Fun), l.source(p.Fun.End(), p.Lparen+1))
		for _, arg := range p.Args {
			c = append(c, m.withoutTypes(arg)...)
			c = append(c, gen(", ", l.offset(arg.End()))...)
		}
		return append(c, gen(")", l.offset(p.End()))...)
	}
	return l.expr(p) // hasPatterns has no others
}

// hasPatterns reports whether there is something in the pattern p that no expression has:
// a variable with its type, patterns for several values where p is for one, which is an
// error, or a pattern for a slice or a text. Data in parentheses of their own, as in
// E.B((x, y)), are one too: the parser takes the parentheses off.
func (m *matcher) hasPatterns(p ast.Expr) (has bool) {
	l := m.l
	ast.Inspect(p, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			from := n.Lparen + 1
			for _, arg := range n.Args {
				if from < arg.Pos() { // in a file with errors, they can be in each other
					has = has || bytes.ContainsRune(l.Src[l.offset(from):l.offset(arg.Pos())], '(')
				}
				from = arg.End()
			}
		case *ast.PatternVar, *ast.TupleExpr, *ast.ListPattern, *ast.RestPattern:
			has = true
		case *ast.BinaryExpr:
			has = has || l.types.Info.PointerVars[n] != nil
		case *ast.StringExpr:
			has = has || isText(n)
		}
		return !has
	})
	return has
}

// simpleGuards reports whether conditions can write the arms.
func (m *matcher) simpleGuards() bool {
	variable := false
	for _, a := range m.arms {
		if a.Guard == nil {
			continue
		}
		if m.l.hoists[a.Guard] || !m.l.isBool(a.Guard) {
			return false
		}
		variable = variable || a.variable != nil
	}
	if !variable {
		return true
	}
	if m.sharedVariable() == nil {
		return false
	}
	m.v = nil // it gets the name that the arms give it
	return true
}

// conditions writes a switch statement without a value, with a condition for
// each arm. That includes a match whose only arm has any value, which can be one
// that Go does not compare. The variables for errors.As are in its header.
func (m *matcher) conditions() {
	l := m.l
	l.gen("switch ", m.e.Match)
	name, assign, value := m.variableParts()
	if targets, zeros := m.headerTargets(); targets != nil {
		at := l.offset(m.e.Match)
		if name != nil {
			targets = slices.Concat(name, gen(", ", at), targets)
			zeros = slices.Concat(value, gen(", ", at), zeros)
		}
		name, assign, value = targets, gen(" := ", at), zeros
	}
	if name != nil {
		l.add(slices.Concat(name, assign, value))
		l.gen("; ", m.e.X.End())
	}
	l.gen("{", m.e.X.End())
	var groups [][]*matchArm
	for _, a := range m.arms {
		groups = append(groups, []*matchArm{a})
	}
	m.body(groups, func(a *matchArm) {
		if !a.all {
			m.test(a, ", ", a.Guard != nil)
		}
		if a.Guard != nil {
			if !a.all {
				l.gen(" && ", a.If)
			}
			m.guard(a, !a.all)
		}
	})
}

// test writes the condition that the value is one of the constants of the arm, or
// has one of its errors. If it is not an operand of &&, or separates the conditions.
func (m *matcher) test(a *matchArm, or string, and bool) {
	l := m.l
	open, end := "", ""
	if and {
		or = " || "
		if len(a.Patterns) > 1 {
			open, end = "(", ")"
		}
	}
	l.gen(open, a.Pos())
	for i, p := range a.Patterns {
		if i > 0 {
			l.gen(or, p.Pos())
		}
		if as, ok := m.variants[p]; ok {
			l.add(m.errorTest(p, a.patterns[i], m.v.repeat(), as.target.repeat()))
			for _, t := range as.tests {
				l.gen(" && ", t.Pos())
				m.condition(t)
			}
			continue
		}
		if isErrorPattern(a.patterns[i]) {
			l.add(m.errorTest(p, a.patterns[i], m.v.repeat(), m.targets[a]))
			continue
		}
		l.add(m.compare(m.v.repeat(), p, a.patterns[i]))
	}
	l.gen(end, a.Pos())
}

// compare returns the comparison of v, the code for a value, with p, a constant or nil.
// If p ends in a type, which is an error, it is in parentheses: see endsInType.
func (m *matcher) compare(v code, p ast.Expr, known *types.Pattern) code {
	at := m.l.offset(p.Pos())
	c := slices.Concat(v, gen(" == ", at), m.operand(p, known))
	if endsInType(p) {
		c = slices.Concat(gen("(", at), c, gen(")", m.l.offset(p.End())))
	}
	return c
}

// guard writes the guard of an arm. and tells whether it is an operand of &&.
func (m *matcher) guard(a *matchArm, and bool) {
	l := m.l
	c := l.cond(a.Guard)
	l.comments(a.If+2, a.Guard.Pos())
	if and && isOr(a.Guard) && !isName(c) {
		c = slices.Concat(gen("(", l.offset(a.Guard.Pos())), c, gen(")", l.offset(a.Guard.End())))
	}
	l.add(c)
}

// body writes what a switch statement has after its brace: the arms of each
// group, after their case, whose expressions head writes.
func (m *matcher) body(groups [][]*matchArm, head func(*matchArm)) {
	l := m.l
	covered := m.covered()
	// A boolean has no other value for the last arm.
	last := covered && !m.arms[len(m.arms)-1].all
	for i, g := range groups {
		a := g[0]
		l.between(m.before(a), a.Pos())
		if a.all && a.Guard == nil || last && i == len(groups)-1 {
			l.gen("default: ", a.Pos())
		} else {
			l.gen("case ", a.Pos())
			head(a)
			l.gen(": ", a.arrow)
		}
		start := len(*l.out)
		m.useTypes(g...)
		m.useVariants(g[1:]...)
		if len(g) == 1 {
			m.bind(a)
			if len(*l.out) == start {
				if a.Body != nil {
					l.beginsBlock(a.Body.List)
				} else {
					l.begins(a.X, true)
				}
			}
			m.arm(a)
		} else {
			m.chain(g)
		}
		l.gen("; ", a.End())
		for _, b := range g[1:] {
			l.between(m.before(b), b.Pos())
		}
	}
	pos := m.e.Lbrace + 1
	if len(m.arms) > 0 {
		pos = m.arms[len(m.arms)-1].End()
	}
	m.end(pos, !covered, "default: ")
}

// end writes what is after the last arm, from pos. If panics is set, that
// includes the panic for a value that has no arm, after head.
func (m *matcher) end(pos token.Pos, panics bool, head string) {
	l := m.l
	end := m.e.Rbrace
	if !end.IsValid() {
		end = max(pos, m.e.Lbrace)
	}
	if !m.e.Lbrace.IsValid() { // an Editor translation
		l.gen(" }", m.e.End())
		return
	}
	l.between(pos, end)
	if panics {
		l.gen(head, end)
		m.panic(end)
		l.gen(" ", end)
	}
	if m.e.Rbrace.IsValid() {
		l.copy(end, end+1)
	} else {
		l.gen("}", end)
	}
}

// before returns the position where the arm before a ends.
func (m *matcher) before(a *matchArm) token.Pos {
	for i, b := range m.arms {
		if a == b && i > 0 {
			return m.arms[i-1].End()
		}
	}
	return m.e.Lbrace + 1
}

// covered reports whether the arms have all the values that the type allows, so
// that no other one can be there when the program runs. Enums can have them.
func (m *matcher) covered() bool {
	for _, a := range m.arms {
		if a.all && a.Guard == nil {
			return true
		}
	}
	if m.asksTypes() { // only an arm for any value covers them, which is missing in an editor
		return false
	}
	if n := len(m.arms); n > 0 && m.arms[n-1].Guard != nil {
		return false // no value gets to the last arm, but Go does not know it
	}
	if m.places != nil {
		return len(m.arms) > 0 && !m.enums
	}
	return m.enum == nil && len(m.arms) > 0
}

// panic writes the statement for a value that has no arm.
func (m *matcher) panic(pos token.Pos) {
	l := m.l
	if m.several() && l.mode != Editor {
		m.tuplePanic(pos)
		return
	}
	if l.mode == Editor || m.typ == nil {
		l.gen(l.builtin("panic", pos)+`("goty: match")`, pos)
		return
	}
	verb := "%d" // it does not call the String method, which can be what has the match
	if m.places != nil || m.hasNested() {
		verb = "%#v"
	} else if m.data {
		verb = "%T"
	}
	name := types.TypeString(m.typ, func(p *types.Package) string {
		if p == l.types.Pkg {
			return ""
		}
		return p.Name()
	})
	fmtName := l.importName("fmt", "fmt", m.e.Pos())
	l.gen(l.builtin("panic", pos)+"("+fmtName+`.Sprintf("goty: match does not cover `+name+"("+verb+`)", `, pos)
	l.add(m.v.repeat())
	l.gen("))", pos)
}

// The arms.

// A binding is a variable that a pattern gives to the data of a variant.
type binding struct {
	id    *ast.Ident
	field string
}

// bindings returns the variables that the arm gives to the data of its variant,
// but not those of the patterns in them.
func (m *matcher) bindings(a *matchArm) []binding {
	if len(a.Patterns) != 1 {
		return nil
	}
	var list []binding
	for _, d := range m.l.data(a.Patterns[0], a.patterns[0]) {
		if d.is(types.VarPattern) {
			list = append(list, binding{ast.PatternName(d.Expr), d.field})
		}
	}
	return list
}

// useTypes writes, before the code for the arms, a use of the types that their
// patterns say, for which that code has no place. Those that are necessary are
// the ones of a package that nothing else in the file uses, since it would be an
// error to import it. The editor needs them all, to know what is in them, and the
// enums before the variants.
func (m *matcher) useTypes(arms ...*matchArm) {
	l := m.l
	if l.canonical {
		return
	}
	use := func(t ast.Expr, args string) {
		l.gen("var _ ", t.Pos())
		l.copy(t.Pos(), t.End())
		l.gen(args+"; ", t.End())
	}
	for _, a := range arms {
		for i, p := range a.Patterns {
			if l.mode == Editor {
				l.eachEnum(p, a.patterns[i], use)
				l.missingTypes(p)
				l.useLocals(p)
			}
			for _, t := range l.patternTypes(p) {
				if l.mode == Editor || l.onlyThere(t) {
					use(t, "")
				}
			}
			l.useParts(p)
		}
	}
}

// useVariants writes a use of the variants of arms whose code is in the case of another
// one, for gopls to find them there.
func (m *matcher) useVariants(arms ...*matchArm) {
	l := m.l
	if l.mode != Editor || l.canonical {
		return
	}
	for _, a := range arms {
		for i, p := range a.Patterns {
			if known := a.patterns[i]; known != nil && known.Kind == types.VariantPattern {
				l.gen("var _ ", p.Pos())
				m.typeCase(p, known)
				l.gen("; ", p.End())
			}
		}
	}
}

// eachEnum calls f with the enum before each variant in the pattern p, and the type
// arguments that it needs and the pattern does not have.
func (l *lowerer) eachEnum(p ast.Expr, known *types.Pattern, f func(enum ast.Expr, args string)) {
	if l.isExpr(p) {
		return
	}
	if _, ok := p.(*ast.CallExpr); !ok {
		for _, d := range partsOf(p) {
			l.eachEnum(d, l.types.Info.Patterns[d], f)
		}
	}
	name := p
	if call, ok := p.(*ast.CallExpr); ok {
		name = call.Fun
	}
	if sel, ok := name.(*ast.SelectorExpr); ok && known != nil && known.Variant != nil {
		args, ok := l.enumArgs(sel.X, known.Struct)
		if !ok {
			return
		}
		f(sel.X, args)
	}
	for _, d := range l.data(p, known) {
		l.eachEnum(d.Expr, d.known, f)
	}
}

// enumArgs returns the type arguments that enum, the one before a variant, needs and does
// not have, if typ is the type of the enum or of the variant. It returns false if it cannot
// know them.
func (l *lowerer) enumArgs(enum ast.Expr, typ types.Type) (args string, ok bool) {
	t := l.types.Info.TypeOf(enum)
	if t == nil || !isType(enum) {
		return "", false // it lacks its package, or it has a syntax that Go does not take there
	}
	if !isGeneric(t) {
		return "", true
	}
	named, _ := types.Unalias(typ).(*types.Named)
	if named == nil {
		return "", false
	}
	targs := slices.Collect(named.TypeArgs().Types())
	if alias, ok := t.(*types.Alias); ok {
		targs = types.AliasArgs(alias, targs)
	}
	if len(targs) == 0 {
		return "", false
	}
	return "[" + strings.Join(l.typeTexts(targs, enum.End()), ", ") + "]", true
}

// isGeneric reports whether t has type parameters, and no arguments for them.
func isGeneric(t types.Type) bool {
	switch t := t.(type) {
	case *types.Named:
		return t.TypeParams().Len() > 0 && t.TypeArgs().Len() == 0
	case *types.Alias:
		return t.TypeParams().Len() > 0 && t.TypeArgs().Len() == 0
	}
	return false
}

// pointerVar returns the pattern p, or if it is a variable that the parser took for a product, what it
// is: e *E in R.Bad(e *E), R.Worse(e *E) => e.N, and in code that somebody is writing, x is S{E: e *E.
func (l *lowerer) pointerVar(p ast.Expr) ast.Expr {
	if l.types != nil {
		if v := l.types.Info.PointerVars[p]; v != nil {
			return v
		}
	}
	return p
}

// pointerVars returns the patterns in list, each one as pointerVar gives it.
func (l *lowerer) pointerVars(list []ast.Expr) []ast.Expr {
	if l.types == nil || len(l.types.Info.PointerVars) == 0 {
		return list
	}
	vars := make([]ast.Expr, len(list))
	for i, p := range list {
		vars[i] = l.pointerVar(p)
	}
	return vars
}

// patternTypes returns the types that the patterns say, but for those that errors.As
// looks for, a type switch or assertion, or what reads a text, which the code has.
func (l *lowerer) patternTypes(patterns ...ast.Expr) []ast.Expr {
	var list []ast.Expr
	var visit func(p ast.Expr, as, inText, inExpr bool)
	visit = func(p ast.Expr, as, inText, inExpr bool) {
		p = l.pointerVar(p)
		inExpr = inExpr || l.isExpr(p)
		known := l.needTypes().Patterns[p]
		as = as || known != nil && (known.Kind == types.ErrorTypePattern || known.Kind == types.TypePattern)
		switch p := p.(type) {
		case *ast.PatternVar:
			if !as && !(inText && l.writesType(p)) {
				list = append(list, p.Type)
			}
		case *ast.RestPattern:
			if p.Type != nil {
				list = append(list, p.Type)
			}
		case *ast.ParenExpr:
			visit(p.X, as, false, inExpr)
		default: // a type alone, which has all the values
			if id, ok := p.(*ast.Ident); known != nil && known.Kind == types.AnyPattern && (!ok || id.Name != "_") && !inExpr {
				list = append(list, p)
			}
		}
		for _, d := range partsOf(p) {
			visit(d, false, isText(p), inExpr)
		}
	}
	for _, p := range patterns {
		visit(p, false, false, false)
	}
	return list
}

// onlyThere reports whether t, a type that a pattern says or the default value of
// a parameter, has something of a package that the file only uses in those.
func (l *lowerer) onlyThere(t ast.Expr) bool {
	if l.elsewhere == nil {
		l.elsewhere = make(map[types.Object]bool)
		removed := make(map[ast.Expr]bool)
		remove := func(patterns ...ast.Expr) {
			for _, t := range l.patternTypes(patterns...) {
				removed[t] = true
				if star, ok := t.(*ast.StarExpr); ok {
					removed[star.X] = true // the tree does not have that of pointerVars
				}
			}
			for _, p := range patterns {
				l.partTypes(p, func(p *ast.CompositeLit, _ string) { removed[p.Type] = l.readsParts(p) })
			}
		}
		ast.Inspect(l.AST, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Arm:
				remove(n.Patterns...)
			case *ast.IsExpr:
				remove(n.Pattern)
			case *ast.Field:
				if n.Default != nil {
					removed[n.Default.Value] = true
				}
			}
			e, _ := n.(ast.Expr)
			if removed[e] {
				return false
			}
			imp, more := l.importOf(e)
			if imp != nil {
				l.elsewhere[imp] = true
			}
			return more
		})
	}
	only := false
	ast.Inspect(t, func(n ast.Node) bool {
		e, _ := n.(ast.Expr)
		imp, more := l.importOf(e)
		only = only || imp != nil && !l.elsewhere[imp]
		return more && !only
	})
	return only
}

// importOf returns the import that e needs to mean what it does, if it is
// something of a package, or nil. more reports whether there can be others in e.
func (l *lowerer) importOf(e ast.Expr) (imp types.Object, more bool) {
	info := l.types.Info
	if sel, ok := e.(*ast.SelectorExpr); ok {
		if id, ok := sel.X.(*ast.Ident); ok {
			if pkg, ok := info.Uses[id].(*types.PkgName); ok {
				return pkg, false
			}
		}
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return nil, true
	}
	obj := info.Uses[id]
	if obj == nil || obj.Pkg() == nil || obj.Pkg() == l.types.Pkg || obj.Pkg().Scope().Lookup(obj.Name()) != obj {
		return nil, true
	}
	for _, spec := range l.AST.Imports {
		if spec.Name != nil && spec.Name.Name == "." {
			if name, ok := info.Defs[spec.Name].(*types.PkgName); ok && name.Imported() == obj.Pkg() {
				return name, true
			}
		}
	}
	return nil, true
}

// declaration returns the code that declares the variables of the arm, whose
// data are in the variable v, if it has some.
func (m *matcher) declaration(a *matchArm, v code) code {
	l := m.l
	if a.variable != nil {
		return slices.Concat(l.source(a.variable.Pos(), a.variable.End()), gen(" := ", l.offset(a.variable.End())), m.v.repeat())
	}
	if tv := m.typeArm(a); tv != nil {
		if m.typeName != nil {
			return nil // the variable of the type switch has its name
		}
		return slices.Concat(l.source(tv.Name.Pos(), tv.Name.End()), gen(" := ", l.offset(a.arrow)), v.repeat())
	}
	if as, ok := m.variants[a.Patterns[0]]; ok {
		return m.declare(as.vars, a.arrow)
	}
	list := m.bindings(a)
	if list == nil {
		return nil
	}
	var c, values code
	for i, b := range list {
		off := l.offset(b.id.End())
		if i > 0 {
			c = append(c, gen(", ", off)...)
			values = append(values, gen(", ", off)...)
		}
		c = append(c, l.source(b.id.Pos(), b.id.End())...)
		values = append(values, v.repeat()...)
		values = append(values, gen("."+b.field, off)...)
	}
	return slices.Concat(c, gen(" := ", l.offset(a.arrow)), values)
}

// bind writes the declaration of the variables of the arm.
func (m *matcher) bind(a *matchArm) {
	if m.shares(a) {
		m.bindSame(a)
		return
	}
	if d := m.declaration(a, m.inCase); d != nil {
		m.l.add(d)
		m.l.gen("; ", a.arrow)
	}
}

// arm writes what the arm does.
func (m *matcher) arm(a *matchArm) {
	l := m.l
	switch {
	case a.block != nil && !a.block.inPlace:
		l.comments(a.arrow+2, a.Body.Pos())
		m.callBlock(a)
	case a.Body != nil:
		if a.block != nil {
			defer func(saved *armBlock) { l.arm = saved }(l.arm)
			l.arm = a.block
		}
		l.comments(a.arrow+2, a.Body.Pos())
		if s := a.Stmt(); s != nil && !l.changes[s] { // otherwise, stmt writes the mark
			l.markAt(s.Pos())
			if right := rightOf(s); right != nil && l.mode == Editor { // it can lack something
				l.copy(s.Pos(), right.Pos())
				l.add(l.expr(right))
				return
			}
		}
		if l.lacks(a.Body.Lbrace, '{') {
			l.stmts(a.Body.List, a.Body.Lbrace, a.Body.End())
			return
		}
		if redeclares(l.patternVars(a.Arm), a.Body) {
			l.block(a.Body)
			return
		}
		end := a.Body.Rbrace
		if !end.IsValid() {
			end = a.Body.End()
		}
		if n := len(a.Body.List); n > 0 && l.mode == Plain && m.isBlank(a.Body.List[n-1].End(), end) {
			end = a.Body.List[n-1].End() // the brace is not there, so its line would be empty
		}
		l.markAt(a.Body.Lbrace + 1)
		l.stmts(a.Body.List, a.Body.Lbrace+1, end)
	case l.neverGoesOn(a.X):
		l.comments(a.arrow+2, a.X.Pos())
		l.markAt(a.X.Pos())
		l.lastStmt(a.X)
	case m.stmt || m.isVoid(a) && branching(a.X) == nil:
		l.comments(a.arrow+2, a.X.Pos())
		if !l.changes[a.X] { // otherwise, stmt writes the mark
			l.markAt(a.X.Pos())
		}
		l.stmt(l.armStmt(a.Arm))
	default:
		l.comments(a.arrow+2, a.X.Pos())
		l.markAt(a.X.Pos())
		l.store(a.X, m.to)
	}
}

// rightOf returns what s, the statement of an arm, assigns or sends, or nil.
func rightOf(s ast.Stmt) ast.Expr {
	switch s := s.(type) {
	case *ast.AssignStmt:
		return s.Rhs[0]
	case *ast.SendStmt:
		return s.Value
	}
	return nil
}

// armStmt returns the expression of an arm as a statement.
func (l *lowerer) armStmt(a *ast.Arm) ast.Stmt {
	s := &ast.ExprStmt{X: a.X}
	l.changes[s] = l.changes[a.X]
	l.hoists[s] = l.hoists[a.X]
	return s
}

// isVoid reports whether the arm has no value: it is a call of panic, or a "?" that always returns.
func (m *matcher) isVoid(a *matchArm) bool {
	tv, ok := m.l.types.Info.Types[a.X]
	return ok && tv.IsVoid()
}

// redeclares reports whether body, a block with the variables vars of a pattern,
// declares one again, so that it must be a block in Go too.
func redeclares(vars []*ast.Ident, body *ast.BlockStmt) bool {
	names := make(map[string]bool)
	for _, id := range vars {
		names[id.Name] = true
	}
	for _, s := range body.List {
		for {
			labeled, ok := s.(*ast.LabeledStmt)
			if !ok {
				break
			}
			s = labeled.Stmt
		}
		switch s := s.(type) {
		case *ast.AssignStmt:
			if s.Tok == token.DEFINE {
				for _, v := range s.Lhs {
					if id, ok := v.(*ast.Ident); ok && names[id.Name] {
						return true
					}
				}
			}
		case *ast.DeclStmt:
			d, ok := s.Decl.(*ast.GenDecl)
			if !ok {
				return true
			}
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.ValueSpec:
					for _, id := range spec.Names {
						if names[id.Name] {
							return true
						}
					}
				case *ast.TypeSpec:
					if names[spec.Name.Name] {
						return true
					}
				}
			}
		}
	}
	return false
}

// Guards on variants with data.

// group returns the arms that each case of a type switch has: those of a
// variant, in which a guard makes the next one have its chance. If a guard can
// take the value to an arm that others get to too, it returns nil.
func (m *matcher) group() [][]*matchArm {
	var groups [][]*matchArm
	open := make(map[*types.Variant]int) // the groups that need more arms, plus 1
	for _, a := range m.arms {
		if a.Guard != nil && m.l.hoists[a.Guard] {
			return nil
		}
		single := len(a.patterns) == 1 && a.patterns[0] != nil && a.patterns[0].Kind == types.VariantPattern
		if single {
			v := a.patterns[0].Variant
			i := open[v]
			if i == 0 {
				groups = append(groups, nil)
				i = len(groups)
			}
			groups[i-1] = append(groups[i-1], a)
			open[v] = i
			if a.Guard == nil {
				delete(open, v)
			}
			continue
		}
		if a.Guard != nil || a.all && len(open) > 0 {
			return nil
		}
		for _, p := range a.patterns {
			if p != nil && open[p.Variant] > 0 {
				return nil
			}
		}
		groups = append(groups, []*matchArm{a})
	}
	if len(open) > 0 || slices.ContainsFunc(groups, m.hides) {
		return nil
	}
	return groups
}

// hides reports whether the variables of an arm of the group would hide
// something in the next ones, which are in the "else" of its if statement.
func (m *matcher) hides(group []*matchArm) bool {
	if m.isFlat(group) || m.shareBindings(group) {
		return false
	}
	for i, a := range group {
		for _, b := range m.bindings(a) {
			for _, next := range group[i+1:] {
				own := slices.ContainsFunc(m.bindings(next), func(c binding) bool { return c.id.Name == b.id.Name })
				if !own && (m.l.needsName(next.Arm, b.id.Name) || m.hidesSome(b.id.Name)) {
					return true
				}
			}
		}
	}
	return false
}

// isFlat reports whether the arms of the group, but for the last one, end the
// function, so that the next ones need no "else".
func (m *matcher) isFlat(group []*matchArm) bool {
	return !slices.ContainsFunc(group[:len(group)-1], func(a *matchArm) bool { return !m.terminates(a) })
}

// chain writes the arms of a group: if statements, up to the last one.
func (m *matcher) chain(group []*matchArm) {
	l := m.l
	shared := m.shareBindings(group)
	if shared {
		m.bind(group[0])
	}
	guarded, last := group[:len(group)-1], group[len(group)-1]
	flat := m.isFlat(group)
	for _, a := range guarded {
		l.gen("if ", a.Pos())
		if !shared {
			if d := m.declaration(a, m.inCase); d != nil {
				l.add(d)
				l.gen("; ", a.If)
			}
		}
		c := l.inHeader(a.Guard, l.cond(a.Guard))
		l.comments(a.If+2, a.Guard.Pos())
		l.add(c)
		l.gen(" { ", a.arrow)
		m.arm(a)
		if flat {
			l.gen(" }; ", a.End())
		} else {
			l.gen(" } else ", a.End())
		}
	}
	if !flat {
		l.gen("{ ", last.Pos())
	}
	if !shared {
		m.bind(last)
	}
	m.arm(last)
	if !flat {
		l.gen(" }", last.End())
	}
}

// shareBindings reports whether the arms of the group give the same names to
// the data, so that their variables can be the same ones. In an Editor translation each
// arm has its own, for gopls to know all their names.
func (m *matcher) shareBindings(group []*matchArm) bool {
	if m.l.mode == Editor {
		return false
	}
	names := func(a *matchArm) string {
		s := ""
		for _, b := range m.bindings(a) {
			s += b.id.Name + "=" + b.field + " "
		}
		return s
	}
	first := names(group[0])
	if first == "" {
		return false
	}
	for _, a := range group {
		if names(a) != first || a.Guard != nil && m.l.runs(a.Guard) {
			return false
		}
	}
	return true
}

// Arms one after the other.

// sequence writes the arms as if statements in the default case of a switch
// statement. At the end of each one, a break statement leaves it, unless the
// arm returns.
func (m *matcher) sequence() {
	l := m.l
	header, covered := m.variable(), m.covered()
	plain := m.isPlain(covered)
	pos := m.e.Lbrace + 1
	if plain {
		m.plainHeader(header)
		pos = m.firstPlain()
	} else {
		l.gen("switch ", m.e.Match)
		if header != nil {
			l.add(header)
			l.gen("; ", m.e.X.End())
		}
		l.gen("{ default: ", m.e.X.End())
	}
	for i, a := range m.arms {
		l.between(pos, a.Pos())
		m.sequenceArm(a, covered && i == len(m.arms)-1)
		l.gen("; ", a.End())
		pos = a.End()
	}
	if plain {
		m.endPlain(pos, !covered)
		return
	}
	m.end(pos, !covered, "")
}

// isPlain reports whether the arms, one after the other, need no switch statement around
// them: nothing runs after any of them, and what the last one declares, which is not in an
// if statement if the arms are covered, has the name of nothing else there.
func (m *matcher) isPlain(covered bool) bool {
	l := m.l
	if l.mode != Plain && l.mode != Build || len(m.arms) == 0 || !m.e.Rbrace.IsValid() ||
		slices.ContainsFunc(m.arms, func(a *matchArm) bool {
			// In a block that ends in a panic, a return statement before it has a break.
			return !m.terminates(a) || a.block != nil && !m.to.returns
		}) {
		return false
	}
	jumps := false // a goto statement cannot jump over the variables
	ast.Inspect(l.AST, func(n ast.Node) bool {
		s, ok := n.(*ast.BranchStmt)
		jumps = jumps || ok && s.Tok == token.GOTO
		return !jumps
	})
	if jumps || !covered && m.shared == nil {
		return !jumps
	}
	last := m.arms[len(m.arms)-1]
	names := make(map[string]bool)
	for _, id := range l.patternVars(last.Arm) {
		names[id.Name] = true
	}
	for _, name := range m.shared {
		names[name] = true
	}
	if last.Body != nil {
		l.addBlock(last.Body, names)
	} else {
		maps.Copy(names, l.declaredIn(last.X))
	}
	scope := l.types.Info.Scopes[l.AST].Innermost(m.e.Pos())
	for name := range names {
		if scope == nil || scope.Lookup(name) != nil || l.plain[scope][name] {
			return false // it can also be declared after the match
		}
		if v, ok := l.lookup(name, m.e.Pos()).(*types.Var); ok && v.Parent() != l.types.Pkg.Scope() {
			return false
		}
	}
	if l.plain[scope] == nil {
		l.plain[scope] = make(map[string]bool)
	}
	maps.Copy(l.plain[scope], names)
	return true
}

// plainHeader writes, as a statement, the header that the switch statement would have.
func (m *matcher) plainHeader(header code) {
	if header != nil {
		m.l.add(header)
		m.l.gen("; ", m.e.X.End())
	}
}

// firstPlain returns where the code for the arms begins, if there is no switch statement
// around them: at the first one, if there are no comments before it.
func (m *matcher) firstPlain() token.Pos {
	if first := m.arms[0].Pos(); m.isBlank(m.e.Lbrace+1, first) {
		return first
	}
	return m.e.Lbrace + 1
}

// endPlain writes what is after the last arm, from pos, as end does.
func (m *matcher) endPlain(pos token.Pos, panics bool) {
	if !m.isBlank(pos, m.e.Rbrace) {
		m.l.between(pos, m.e.Rbrace)
	}
	if panics {
		m.panic(m.e.Rbrace)
	}
}

// isBlank reports whether there is nothing between from and to, which are between the arms
// or the braces, but for what separates them.
func (m *matcher) isBlank(from, to token.Pos) bool {
	return len(bytes.Trim(m.l.Src[m.l.offset(from):m.l.offset(to)], " \t\r\n,;")) == 0
}

// guarded writes what the arm does, if its guard is true, after the declaration
// of its variables. At the end of it, if it is not the last one, a break statement
// leaves the switch statement around.
func (m *matcher) guarded(a *matchArm, vars code, last bool) {
	l := m.l
	inHeader := vars != nil && a.Guard != nil && !l.hoists[a.Guard]
	if vars != nil && !inHeader {
		l.add(vars)
		l.gen("; ", a.arrow)
	}
	body := func() { m.guardHolds(a, last) }
	if a.Guard == nil {
		body()
		return
	}
	if l.testsIs(a.Guard, false) {
		if inHeader { // in the reference translation
			l.add(vars)
			l.gen("; ", a.If)
		}
		l.comments(a.If+2, a.Guard.Pos())
		l.hold(l.steps(conditions(a.Guard)), body)
		return
	}
	c := l.inHeader(a.Guard, l.cond(a.Guard))
	l.gen("if ", a.If)
	if inHeader {
		l.add(vars)
		l.gen("; ", a.If)
	}
	l.comments(a.If+2, a.Guard.Pos())
	l.add(c)
	l.gen(" { ", a.arrow)
	body()
	l.gen(" }", a.End())
}

// guardHolds writes what the arm does once its guard is true: see guarded.
func (m *matcher) guardHolds(a *matchArm, last bool) {
	m.arm(a)
	if !last && !m.terminates(a) {
		m.l.gen("; break", a.End())
	}
}

func (m *matcher) sequenceArm(a *matchArm, last bool) {
	l := m.l
	guarded := func() { m.guarded(a, nil, last) }

	m.useTypes(a)
	variant := !a.all && slices.ContainsFunc(a.patterns, func(p *types.Pattern) bool { return p != nil && p.Kind == types.VariantPattern })
	typed := !a.all && slices.ContainsFunc(a.patterns, isTypePattern)
	switch {
	case m.shares(a):
		m.armIf(m.rows([]*matchArm{a}, &place{typ: m.typ}), last)
	case last && len(m.bindings(a)) == 0 && m.namedAs(a) == nil && !typed:
		m.bind(a)
		guarded()
	case a.all:
		l.gen("{ ", a.Pos())
		m.bind(a)
		guarded()
		l.gen(" }", a.End())
	case m.isNested(a) || m.namedAs(a) != nil || m.asksVariants(a) || typed && (len(a.Patterns) == 1 || !m.typesOnly(a)):
		m.armIf(m.rows([]*matchArm{a}, &place{typ: m.typ}), last)
	case variant && len(a.Patterns) == 1:
		v := code(nil)
		ok := l.okName()
		l.gen("if ", a.Pos())
		d := len(m.bindings(a)) > 0
		if d {
			name := l.newName()
			v = gen(name, l.offset(a.Pos()))
			l.gen(name+", "+ok+" := ", a.Pos())
		} else {
			l.gen("_, "+ok+" := ", a.Pos())
		}
		l.add(m.v.repeat())
		l.gen(".(", a.Pos())
		m.typeCase(a.Patterns[0], a.patterns[0])
		l.gen("); "+ok+" { ", a.Pos())
		if d {
			l.add(m.declaration(a, v))
			l.gen("; ", a.arrow)
		}
		guarded()
		l.gen(" }", a.End())
	case variant || typed:
		name := l.newName()
		l.gen(name+" := "+l.builtin("false", a.Pos())+"; switch ", a.Pos())
		l.add(m.v.repeat())
		l.gen(".(type) { case ", a.Pos())
		for i, p := range a.Patterns {
			if i > 0 {
				l.copy(a.Patterns[i-1].End(), p.Pos())
			}
			m.typeCase(p, a.patterns[i])
		}
		l.gen(": "+name+" = "+l.builtin("true", a.arrow)+" }; if "+name+" { ", a.arrow)
		guarded()
		l.gen(" }", a.End())
	default:
		l.gen("if ", a.Pos())
		m.test(a, " || ", false)
		l.gen(" { ", a.arrow)
		guarded()
		l.gen(" }", a.End())
	}
}

// terminates reports whether nothing runs after the arm.
func (m *matcher) terminates(a *matchArm) bool {
	switch {
	case a.block != nil:
		return m.to.returns || a.block.inPlace && len(a.block.last) == 0
	case m.stmt:
		return (m.l.types.Info.Terminating[a.Arm] || leaves(a.Body)) && !m.l.reachesEnd(a.Arm)
	case m.isVoid(a):
		return m.l.types.Info.Terminating[a.Arm]
	}
	return m.to.returns
}

// leaves reports whether s ends in statements such as break and continue, which
// are not terminating ones but go somewhere else too.
func leaves(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.BlockStmt:
		return s != nil && len(s.List) > 0 && leaves(s.List[len(s.List)-1])
	case *ast.BranchStmt:
		return s.Tok != token.FALLTHROUGH
	case *ast.ReturnStmt:
		return true
	case *ast.LabeledStmt:
		return leaves(s.Stmt)
	case *ast.IfStmt:
		return s.Else != nil && leaves(s.Body) && leaves(s.Else)
	case *ast.ExprStmt:
		m, ok := s.X.(*ast.MatchExpr)
		return ok && len(m.Arms) > 0 && !slices.ContainsFunc(m.Arms, func(a *ast.Arm) bool { return !leaves(a.Body) })
	}
	return false
}

package types

import (
	"go/constant"
	"go/token"
	"strings"

	"goty/internal/syntax/ast"
	. "goty/internal/syntax/types/errors"
)

// This file type-checks match expressions.

// A PatternKind is what a pattern of a match expression is.
type PatternKind int

const (
	AnyPattern     PatternKind = iota // _
	VarPattern                        // a variable for the value
	ValuePattern                      // a constant or nil
	VariantPattern                    // a variant of an enum with data
)

// A Pattern is what the checker knows of a pattern of a match expression.
type Pattern struct {
	Kind    PatternKind
	Variant *Variant // if it is the name of one, also for a ValuePattern
	Struct  Type     // the type of the variant for a VariantPattern
}

// A matcher checks the arms of a match expression.
type matcher struct {
	check *Checker
	x     operand // the value
	enum  *Enum   // of which the value is, or nil
	arm   *ast.Arm

	valid    bool // the value has no errors
	broken   bool // it or a pattern has one, so some value may seem to have no arm
	constant valueMap
	isNil    token.Pos // of the pattern nil
	variants map[*Variant]token.Pos
	guarded  map[*Variant]bool
	all      token.Pos // of the pattern that all the values have
}

// match type-checks the match expression e. For each arm, in its scope, it
// calls body.
func (check *Checker) match(e *ast.MatchExpr, body func(*ast.Arm)) {
	m := &matcher{
		check:    check,
		constant: make(valueMap),
		variants: make(map[*Variant]token.Pos),
		guarded:  make(map[*Variant]bool),
	}
	check.expr(nil, &m.x, e.X)
	check.assignment(&m.x, nil, "match expression")
	m.valid = m.x.isValid() && isValid(m.x.typ()) && check.isComplete(m.x.typ())
	if m.valid {
		m.enum = EnumOf(m.x.typ())
	}
	m.broken = !m.valid

	for _, arm := range e.Arms {
		check.openScope(arm, "arm")
		m.arm = arm
		m.patterns()
		if arm.Guard != nil {
			var g operand
			check.expr(nil, &g, arm.Guard)
			if g.isValid() && isValid(g.typ()) && !allBoolean(g.typ()) {
				check.error(arm.Guard, InvalidCond, "non-boolean guard in match expression")
			}
		}
		body(arm)
		check.closeScope()
	}
	m.exhaustive(e)
}

// patterns checks the patterns of the arm.
func (m *matcher) patterns() {
	check := m.check
	if m.all.IsValid() {
		err := check.newError(UnreachableArm)
		err.addf(m.arm.Patterns[0], "no value gets to this arm of match")
		err.addf(atPos(m.all), "this pattern has them all")
		err.report()
	}
	all := m.all
	for _, p := range m.arm.Patterns {
		m.pattern(p)
	}
	if all.IsValid() {
		m.all = all
	}
}

func (m *matcher) pattern(p ast.Expr) {
	check := m.check
	switch p := p.(type) {
	case *ast.BadExpr:
		m.broken = true
		return

	case *ast.Ident:
		if p.Name == "_" {
			check.recordDef(p, nil)
			check.recordPattern(p, &Pattern{Kind: AnyPattern})
			m.coverAll(p.Pos())
			return
		}
		if v := m.variant(p.Name); v != nil {
			m.variantPattern(p, p, v, nil)
			return
		}
		switch obj := check.lookup(p.Name); obj.(type) {
		case *Const, *Nil:
		default:
			if !token.IsExported(p.Name) {
				m.variable(p)
				return
			}
			if m.enum != nil {
				m.noVariant(p)
				return
			}
			if !m.valid {
				return
			}
		}

	case *ast.SelectorExpr:
		if v := check.variantOf(p); v != nil {
			if m.qualified(p) {
				m.variantPattern(p, p.Sel, v, nil)
			}
			return
		}
		if m.enum != nil && check.denotesEnum(p.X) == m.enum {
			m.qualified(p)
			m.noVariant(p.Sel)
			return
		}

	case *ast.ParenExpr:
		if v, ok := p.X.(*ast.PatternVar); ok {
			m.typedVariable(p, v)
			return
		}

	case *ast.CallExpr:
		switch fun := p.Fun.(type) {
		case *ast.Ident:
			if v := m.variant(fun.Name); v != nil {
				m.variantPattern(p, fun, v, p)
				return
			}
			if (m.enum != nil || !m.valid) && check.lookup(fun.Name) == nil && token.IsExported(fun.Name) {
				if m.valid {
					m.noVariant(fun)
				}
				m.variables(p.Args, nil)
				return
			}
		case *ast.SelectorExpr:
			if v := check.variantOf(fun); v != nil {
				if m.qualified(fun) {
					m.variantPattern(p, fun.Sel, v, p)
				} else {
					m.variables(p.Args, nil)
				}
				return
			}
			if m.enum != nil && check.denotesEnum(fun.X) == m.enum {
				m.qualified(fun)
				m.noVariant(fun.Sel)
				m.variables(p.Args, nil)
				return
			}
		}
		if len(p.Args) > 0 {
			if _, ok := p.Args[0].(*ast.PatternVar); ok {
				if m.valid {
					check.errorf(p, InvalidPattern, "%s is not a variant of an enum, so it cannot have variables", p.Fun)
				}
				m.variables(p.Args, nil)
				m.broken = true
				return
			}
		}
	}
	m.value(p)
}

// variant returns the variant of the enum of the value with the given name, or
// nil.
func (m *matcher) variant(name string) *Variant {
	if m.enum == nil {
		return nil
	}
	return m.enum.Variant(name)
}

// noVariant reports that the enum of the value does not have the variant name.
func (m *matcher) noVariant(name *ast.Ident) {
	m.check.errorf(name, MissingFieldOrMethod, "enum %s has no variant %s", m.enum.obj.name, name.Name)
	m.broken = true
}

// qualified checks the type before the name of a variant, and reports whether
// it is the one of the value.
func (m *matcher) qualified(sel *ast.SelectorExpr) bool {
	check := m.check
	var t operand
	check.exprOrType(&t, sel.X, true)
	if !t.isValid() || !m.valid {
		m.broken = true
		return false
	}
	if EnumOf(t.typ()) != m.enum || !isGeneric(t.typ()) && !Identical(t.typ(), m.x.typ()) {
		check.errorf(sel, MismatchedTypes, "%s is not a variant of %s, the type of %s", ast.Expr(sel), m.x.typ(), m.x.expr)
		m.broken = true
		return false
	}
	return true
}

// variantPattern checks the pattern p, the variant v of the enum of the value.
// Its data are the arguments of call, if it is not nil.
func (m *matcher) variantPattern(p ast.Expr, name *ast.Ident, v *Variant, call *ast.CallExpr) {
	check := m.check
	check.objDecl(v.obj)
	check.recordUse(name, v.obj)
	check.addDeclDep(v.obj)

	var args []ast.Expr
	if call != nil {
		args = call.Args
	}
	if call != nil && len(v.params) == 0 {
		check.errorf(inNode(call, call.Lparen), WrongArgCount, "%s has no data: write it without ()", v)
		m.variables(args, nil)
		m.broken = true
		return
	}

	if c, _ := v.obj.(*Const); c != nil {
		if !isValid(c.typ) || c.val.Kind() == constant.Unknown {
			m.broken = true
			return
		}
		x := operand{mode_: constant_, expr: p, typ_: c.typ, val: c.val}
		check.record(&x)
		check.recordPattern(p, &Pattern{Kind: ValuePattern, Variant: v})
		if m.arm.Guard != nil {
			m.guarded[v] = true
		}
		m.coverConst(&x, v.Name())
		return
	}

	check.recordPattern(p, &Pattern{Kind: VariantPattern, Variant: v, Struct: check.variantType(v, m.x.typ())})
	if call != nil {
		if len(args) != len(v.params) {
			check.errorf(inNode(call, call.Rparen), WrongArgCount, "%s has %d data, not %d: %s", v, len(v.params), len(args), v.usage())
			m.variables(args, nil)
			m.broken = true
			return
		}
		m.variables(args, check.variantFields(v, m.x.typ()))
	}
	if pos := m.variants[v]; pos.IsValid() {
		m.duplicate(p, pos, v.Name())
	} else if m.arm.Guard == nil {
		m.variants[v] = p.Pos()
	} else {
		m.guarded[v] = true
	}
}

// variables declares the variables that a pattern gives to the data of a
// variant, in fields. It can be nil after an error.
func (m *matcher) variables(args []ast.Expr, fields []*Var) {
	check := m.check
	typs := make([]Type, len(args))
	for i := range args {
		typs[i] = Typ[Invalid]
		if fields != nil {
			typs[i] = fields[i].typ
		}
	}
	// As in a function, a variable can have the name of a type.
	for i, start := 0, 0; i < len(args); i++ {
		if v, ok := args[i].(*ast.PatternVar); ok && v.Type != nil {
			m.types(v.Type, args[start:i+1], typs[start:i+1])
			start = i + 1
		}
	}
	for i, arg := range args {
		id := ast.PatternName(arg)
		if _, ok := arg.(*ast.ParenExpr); ok {
			id = nil
		}
		switch {
		case id == nil:
			if _, ok := arg.(*ast.BadExpr); !ok {
				check.error(arg, InvalidPattern, "a pattern can only give names to the data of a variant: to compare them, use a guard")
			}
		case id.Name == "_":
			check.recordDef(id, nil)
		default:
			v := m.declare(id, typs[i])
			if fields == nil {
				check.usedVars[v] = true // avoid follow-on errors
			}
		}
	}
}

// types checks the type that the pattern says for vars, which must be the ones
// in typs. They have it even if it is not, so that there is only one error.
func (m *matcher) types(e ast.Expr, vars []ast.Expr, typs []Type) {
	check := m.check
	T := check.varType(e)
	if !isValid(T) {
		return
	}
	wrong := false
	for i, typ := range typs {
		if isValid(typ) && !Identical(T, typ) && !wrong {
			check.errorf(e, MismatchedTypes, "%s has type %s, not %s", ast.PatternName(vars[i]), typ, T)
			wrong = true
		}
		if wrong || !isValid(typ) {
			typs[i] = T
		}
	}
}

// variable checks the pattern p, a variable for the value.
func (m *matcher) variable(p *ast.Ident) {
	m.check.recordPattern(p, &Pattern{Kind: VarPattern})
	m.declare(p, m.typ())
	m.coverAll(p.Pos())
}

// typedVariable checks the pattern p, the variable v for the value with its
// type.
func (m *matcher) typedVariable(p ast.Expr, v *ast.PatternVar) {
	check := m.check
	typs := []Type{m.typ()}
	if v.Type != nil {
		m.types(v.Type, []ast.Expr{v}, typs)
	}
	if v.Name.Name == "_" {
		check.recordDef(v.Name, nil)
		check.recordPattern(p, &Pattern{Kind: AnyPattern})
	} else {
		check.recordPattern(p, &Pattern{Kind: VarPattern})
		m.declare(v.Name, typs[0])
	}
	m.coverAll(p.Pos())
}

// typ returns the type of the value.
func (m *matcher) typ() Type {
	if !m.valid {
		return Typ[Invalid]
	}
	return m.x.typ()
}

func (m *matcher) declare(id *ast.Ident, typ Type) *Var {
	check := m.check
	if len(m.arm.Patterns) > 1 {
		check.errorf(id, InvalidPattern, "a pattern with variables must be the only one of its arm: %s", id.Name)
	}
	v := newVar(LocalVar, id.Pos(), check.pkg, id.Name, typ)
	if !isValid(typ) {
		check.usedVars[v] = true // avoid follow-on errors
	}
	check.declare(check.scope, id, v, m.arm.Patterns[len(m.arm.Patterns)-1].End())
	return v
}

// value checks the pattern p, a constant or nil.
func (m *matcher) value(p ast.Expr) {
	check := m.check
	var v operand
	check.expr(nil, &v, p)
	if !v.isValid() || !m.valid {
		m.broken = true
		return
	}
	if v.mode() != constant_ && !v.isNil() {
		check.errorf(p, InvalidPattern, "%s is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == %s", p, p)
		m.broken = true
		return
	}
	isNil := v.isNil()
	check.convertUntyped(&v, m.x.typ())
	if !v.isValid() {
		m.broken = true
		return
	}
	res := v
	check.inMatch = true
	check.comparison(&res, &m.x, token.EQL, true)
	check.inMatch = false
	if !res.isValid() {
		m.broken = true
		return
	}
	check.recordPattern(p, &Pattern{Kind: ValuePattern})
	if !isNil {
		m.coverConst(&v, check.sprintf("%s", p))
	} else if m.isNil.IsValid() {
		m.duplicate(p, m.isNil, "nil")
	} else if m.arm.Guard == nil {
		m.isNil = p.Pos()
	}
}

// coverConst records that the arm has the constant in v.
func (m *matcher) coverConst(v *operand, name string) {
	val := matchVal(v.val)
	if val == nil {
		return
	}
	for _, vt := range m.constant[val] {
		if Identical(v.typ(), vt.typ) {
			m.duplicate(v, vt.pos, name)
			return
		}
	}
	if m.arm.Guard == nil {
		m.constant[val] = append(m.constant[val], valueType{v.Pos(), v.typ()})
	}
}

// matchVal returns the constant as a key of the map of the ones seen, or nil if
// it cannot be one.
func matchVal(val constant.Value) any {
	if val.Kind() == constant.Bool {
		return constant.BoolVal(val)
	}
	return goVal(val)
}

// coverAll records that the arm has all the values, for the pattern at pos.
func (m *matcher) coverAll(pos token.Pos) {
	if m.arm.Guard == nil {
		m.all = pos
	}
}

// duplicate reports that the pattern at p repeats the one at pos.
func (m *matcher) duplicate(p positioner, pos token.Pos, name string) {
	err := m.check.newError(DuplicateCase)
	err.addf(p, "duplicate pattern %s in match expression", name)
	err.addf(atPos(pos), "previous pattern")
	err.report()
}

// exhaustive checks that every value has an arm.
func (m *matcher) exhaustive(e *ast.MatchExpr) {
	if m.broken || m.all.IsValid() {
		return
	}
	check := m.check
	typ := m.x.typ()
	var missing, patterns []string
	switch {
	case m.enum != nil:
		for _, v := range m.missingVariants() {
			name := v.Name()
			if m.guarded[v] {
				name += " (without a guard)"
			}
			missing = append(missing, name)
			p := v.Name()
			if n := len(v.params); n > 0 {
				p += "(_" + strings.Repeat(", _", n-1) + ")"
			}
			patterns = append(patterns, p)
		}
	case isBoolean(typ) && !isTypeParam(typ):
		for _, b := range []bool{true, false} {
			if m.constant[b] == nil {
				missing = append(missing, constant.MakeBool(b).String())
			}
		}
		patterns = missing
	default:
		missing = []string{"_"}
		patterns = missing
	}
	if missing != nil {
		if check.Missing != nil {
			check.Missing[e] = patterns
		}
		at := posSpan{e.Match, e.Match, e.X.End()}
		check.errorf(at, NonExhaustiveMatch, "match is not exhaustive: missing %s", strings.Join(missing, ", "))
	}
}

// missingVariants returns the variants without an arm.
func (m *matcher) missingVariants() []*Variant {
	var missing []*Variant
	for _, v := range m.enum.variants {
		if c, _ := v.obj.(*Const); c != nil {
			m.check.objDecl(c)
			if c.val.Kind() == constant.Unknown || m.constant[matchVal(c.val)] != nil {
				continue
			}
		} else if m.variants[v].IsValid() {
			continue
		}
		missing = append(missing, v)
	}
	return missing
}

// matchExpr type-checks a match expression that is used as a value.
func (check *Checker) matchExpr(T *target, x *operand, e *ast.MatchExpr) {
	var values []*operand
	valid := true
	check.match(e, func(arm *ast.Arm) {
		if arm.Body != nil {
			list, ok := check.armBlock(T, arm.Body)
			values = append(values, list...)
			valid = valid && ok
			return
		}
		v := new(operand)
		check.rawExpr(T, v, arm.X, nil, false)
		if v.mode() == novalue && check.isPanicCall(arm.X) {
			check.recordTerminating(arm)
			return
		}
		check.exclude(v, 1<<novalue|1<<builtin|1<<typexpr)
		check.singleValue(v)
		valid = valid && v.isValid()
		values = append(values, v)
	})
	if values == nil && valid && len(e.Arms) > 0 {
		check.error(e, InvalidMatchArm, "the match expression has no value: none of its arms has one")
	}
	check.branches(x, e, values)
	if x.isValid() {
		check.recordMatch(e, false)
	}
}

// An armBlock is the block of an arm of a match expression that is used as a
// value. It is like the body of a function, but for the calls with a "?" in it:
// a return statement gives the arm its value.
type armBlock struct {
	target *target
	values []*operand  // of the return statements
	open   []*openExpr // the expressions in them, whose type depends on where the match expression is
	failed bool        // an error was reported
}

// armBlock type-checks the block of an arm, and returns the values that it can
// give. ok is false if an error was reported.
func (check *Checker) armBlock(T *target, body *ast.BlockStmt) (values []*operand, ok bool) {
	b := &armBlock{target: T}
	around, hasLabel := check.arm, check.hasLabel
	defer func() { check.arm, check.hasLabel = around, hasLabel }()
	check.arm, check.hasLabel = b, false

	scope := check.scope
	check.stmt(0, body)
	if check.hasLabel {
		check.labels(body)
	}
	if body.Rbrace.IsValid() && !check.isTerminating(body, "") {
		check.error(atPos(body.Rbrace), MissingReturn, "missing return")
		b.failed = true
	}
	if check.sig == nil && around == nil {
		// Otherwise, the function or the block around does it.
		check.later(func() { check.usage(scope) }).describef(body, "variables of an arm")
	}
	check.openExprList = append(check.openExprList, b.open...)
	return b.values, !b.failed
}

// armReturn type-checks a return statement in the block of an arm. The statement
// around the match expression is the one that can give a type to the value.
func (check *Checker) armReturn(s *ast.ReturnStmt) {
	b := check.arm
	if len(s.Results) != 1 {
		check.use(s.Results...)
		at := positioner(s)
		if len(s.Results) > 0 {
			at = s.Results[0]
		}
		check.errorf(at, WrongResultCount, "a return statement in an arm of match has one value, that of the arm, and not %d", len(s.Results))
		b.failed = true
		return
	}
	first := len(check.openExprList)
	v := new(operand)
	check.rawExpr(b.target, v, s.Results[0], nil, false)
	check.exclude(v, 1<<novalue|1<<builtin|1<<typexpr)
	check.singleValue(v)
	b.failed = b.failed || !v.isValid()
	b.values = append(b.values, v)
	b.open = append(b.open, check.openExprList[first:]...)
	check.openExprList = check.openExprList[:first]
}

// isPanicCall reports whether e is a call of the predeclared function panic.
func (check *Checker) isPanicCall(e ast.Expr) bool {
	call, _ := ast.Unparen(e).(*ast.CallExpr)
	if call == nil {
		return false
	}
	id, _ := ast.Unparen(call.Fun).(*ast.Ident)
	return id != nil && id.Name == "panic" && check.lookup(id.Name) == Universe.Lookup("panic")
}

// matchStmt type-checks a match expression that is a statement, so that its
// arms are too.
func (check *Checker) matchStmt(ctxt stmtContext, e *ast.MatchExpr) {
	check.match(e, func(arm *ast.Arm) {
		s := armStmt(arm)
		check.stmt(ctxt, s)
		if check.isTerminating(s, "") {
			check.recordTerminating(arm)
		}
	})
	check.recordTypeAndValue(e, novalue, (*Tuple)(nil), nil)
	check.recordMatch(e, true)
}

// armStmt returns an arm of a match expression that is a statement as a
// statement.
func armStmt(arm *ast.Arm) ast.Stmt {
	if arm.Body != nil {
		return arm.Body
	}
	return &ast.ExprStmt{X: arm.X}
}

// armStmts returns the arms of s as statements, if it is a match expression.
func armStmts(s *ast.ExprStmt) []ast.Stmt {
	m, _ := s.X.(*ast.MatchExpr)
	if m == nil {
		return nil
	}
	var list []ast.Stmt
	for _, arm := range m.Arms {
		list = append(list, armStmt(arm))
	}
	return list
}

// isTerminatingMatch reports whether s is a match expression all of whose arms
// are terminating statements. A value without an arm is a panic.
func (check *Checker) isTerminatingMatch(s *ast.ExprStmt) bool {
	arms := armStmts(s)
	for _, arm := range arms {
		if !check.isTerminating(arm, "") {
			return false
		}
	}
	return len(arms) > 0
}

// recordPattern records what the pattern p is.
func (check *Checker) recordPattern(p ast.Expr, pattern *Pattern) {
	if check.Patterns != nil {
		check.Patterns[p] = pattern
	}
}

// recordTerminating records that arm is a terminating statement.
func (check *Checker) recordTerminating(arm *ast.Arm) {
	if check.Terminating != nil {
		check.Terminating[arm] = true
	}
}

// recordMatch records whether the match expression e is a statement.
func (check *Checker) recordMatch(e *ast.MatchExpr, stmt bool) {
	if check.Matches != nil {
		check.Matches[e] = stmt
	}
}

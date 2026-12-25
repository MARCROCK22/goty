package types

import (
	"fmt"
	"go/constant"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks match expressions.

// A PatternKind is what a pattern of a match expression is.
type PatternKind int

const (
	AnyPattern          PatternKind = iota // _
	VarPattern                             // a variable for the value
	ValuePattern                           // a constant or nil
	VariantPattern                         // a variant of an enum with data
	TuplePattern                           // patterns in parentheses for the values of a match on several
	ErrorPattern                           // a variable or a constant that errors.Is looks for in an error
	ErrorTypePattern                       // a variable of a type that errors.As looks for in an error
	ErrorVariantPattern                    // a variant of an enum with data that errors.As looks for in an error
	TypePattern                            // a variable of a type that the value of an interface can have
	ListPattern                            // patterns in brackets for the elements of a slice or an array
	StructPattern                          // patterns for the fields of a struct
	TextPattern                            // a string with variables that take parts of a text
	PointerPattern                         // only for Pattern.Asks: the value is not nil
	PresentPattern                         // only for the values of a field that can be absent: it is there
	AbsentPattern                          // and it is not
)

// A Pattern is what the checker knows of a pattern of a match expression.
type Pattern struct {
	Kind    PatternKind
	Variant *Variant // if it is the name of one, also for a ValuePattern
	Struct  Type     // the type of the variant for a VariantPattern or an ErrorVariantPattern, and of the value for a StructPattern
	Elem    Type     // the type of the elements for a ListPattern
	Len     int      // for a ListPattern, how many elements an array has, or -1 for a slice

	// What a pattern that says its type asks of a value of another one, before what it asks of
	// the one of its type: TypePattern for an interface, which has to have that type; ErrorTypePattern for
	// an error, in which errors.As looks for it; PointerPattern for a pointer, which cannot be nil; or
	// AnyPattern, which is nothing. It is for a VariantPattern, a StructPattern or a TextPattern.
	Asks PatternKind
	// Pointer is set for a StructPattern with a "*", as *User{Age: 30}: the type that it asks for is that of
	// a pointer to the struct, which cannot be nil.
	Pointer bool
}

// A matcher checks the arms of a match expression.
type matcher struct {
	check *Checker
	x     *subject   // the value
	tuple []*subject // the values of a match on several, or nil
	arm   *ast.Arm
	is    bool // it is for the pattern after "is", and not for a match expression

	broken  bool      // the value or a pattern has an error, so some value may seem to have no arm
	seen    []*values // of the patterns without a guard
	guarded []*values // of those with one
	all     token.Pos // of the pattern that all the values have

	vars []patternVar // those of the arm, until declareVars
}

// A patternVar is a variable that a pattern declares, called id.
type patternVar struct {
	id  *ast.Ident
	obj *Var
}

// declareVars declares the variables of the patterns of the arm, which are after all of them:
// a name in a pattern is never one of those, as the second e in (e *T, (e)).
func (m *matcher) declareVars() {
	end := m.arm.Patterns[len(m.arm.Patterns)-1].End()
	for _, v := range m.vars {
		m.check.declare(m.check.scope, v.id, v.obj, end)
	}
	m.vars = nil
}

// A subject is what a pattern is compared with: the value of the match
// expression, or one of the data of a variant.
type subject struct {
	operand
	valid   bool  // it has no errors
	enum    *Enum // of which it is, or nil
	unnamed bool  // it is one of the results of a call, so its expression is only for the errors
	commaOk bool  // an assignment can have a bool with it, as m[k]
}

// match type-checks the match expression e. For each arm, in its scope, it
// calls body.
func (check *Checker) match(e *ast.MatchExpr, body func(*ast.Arm)) {
	m := &matcher{check: check}
	if t, ok := e.X.(*ast.TupleExpr); ok {
		m.x = new(subject)
		m.broken = len(t.Elts) < 2
		for _, elt := range t.Elts {
			x := check.matched(elt)
			m.tuple = append(m.tuple, x)
			m.broken = m.broken || !x.valid
		}
		if m.tuple == nil {
			m.tuple = []*subject{} // there is an error
		}
	} else if m.x, m.tuple = check.matchedAll(e.X); m.tuple != nil {
		m.broken = slices.ContainsFunc(m.tuple, func(x *subject) bool { return !x.valid })
	} else {
		m.broken = !m.x.valid
	}

	for _, arm := range e.Arms {
		check.openScope(arm, "arm")
		scope := check.scope
		m.arm = arm
		m.patterns()
		if arm.Guard != nil {
			var g operand
			check.condition(&g, arm.Guard)
			if g.isValid() && isValid(g.typ()) && !allBoolean(g.typ()) {
				check.error(arm.Guard, InvalidCond, "non-boolean guard in match expression")
			}
		}
		body(arm)
		check.closeScopes(scope, arm.End()) // those of the guard
		check.closeScope()
	}
	m.exhaustive(e)
}

// matched type-checks e, a value of a match expression.
func (check *Checker) matched(e ast.Expr) *subject {
	var x operand
	check.expr(nil, &x, e)
	check.assignment(&x, nil, "match expression")
	return check.subject(x)
}

// matchedAll type-checks e, which is all that a match expression has after its keyword. If it is a
// call with several results, it returns them, and a subject with nothing.
func (check *Checker) matchedAll(e ast.Expr) (one *subject, several []*subject) {
	var x operand
	check.rawExpr(nil, &x, e, nil, false)
	check.exclude(&x, 1<<novalue|1<<builtin|1<<typexpr)
	if t, ok := x.typ().(*Tuple); ok && x.isValid() {
		for i, v := range t.vars {
			name := &ast.Ident{NamePos: e.Pos(), Name: "the " + nth(i+1, "value")}
			s := check.subject(operand{mode_: value, expr: name, typ_: v.typ})
			s.unnamed = true
			several = append(several, s)
		}
		return new(subject), several
	}
	commaOk := x.mode() == mapindex || x.mode() == commaok
	check.assignment(&x, nil, "match expression")
	one = check.subject(x)
	one.commaOk = commaOk
	return one, nil
}

func (check *Checker) subject(x operand) *subject {
	s := &subject{operand: x}
	if x.isValid() && isValid(x.typ()) && check.isComplete(x.typ()) {
		s.valid = true
		s.enum = EnumOf(x.typ())
	}
	return s
}

// isError reports whether the value is an error: its type is an interface with the
// method of error, and not an enum. A variable or a constant is compared with it with
// errors.Is, and a variable of another type asks errors.As.
func (x *subject) isError() bool {
	return x.valid && x.enum == nil && IsErrorType(x.typ())
}

// isInterface reports whether the value is of an interface that is not an enum nor an
// error: a variable of another type takes the values of that type, as a case of a type
// switch.
func (x *subject) isInterface() bool {
	return x.valid && x.enum == nil && IsInterface(x.typ()) && !isTypeParam(x.typ()) && !x.isError()
}

// asksTypes reports whether a variable of another type than that of the value asks
// whether it has that type: errors.As does for an error, and a type assertion for
// another interface.
func (x *subject) asksTypes() bool { return x.isError() || x.isInterface() }

// varType returns the type of a variable for the value.
func (x *subject) varType() Type {
	if !x.valid {
		return Typ[Invalid]
	}
	return x.typ()
}

// variant returns the variant of the enum of the value with the given name, or
// nil.
func (x *subject) variant(name string) *Variant {
	if x.enum == nil {
		return nil
	}
	return x.enum.Variant(name)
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
	seen := m.seen
	vars := make([][]patternVar, len(m.arm.Patterns))
	broken := make([]bool, len(vars))
	var all ast.Expr // the pattern of the arm that takes all the values with its variables
	for i, p := range m.arm.Patterns {
		var vals *values
		if m.tuple != nil {
			vals = m.tuplePattern(p)
		} else {
			vals = m.pattern(p, m.x)
		}
		vars[i], m.vars = m.vars, nil
		broken[i] = vals == nil
		if vals != nil && all != nil {
			check.errorf(p, DuplicateCase, "no value gets to this pattern: %s, before it, has them all", check.withPointerVars(all))
			all = nil
		} else if vals != nil && vals.any() && len(vars[i]) > 0 {
			all = p
		}
		switch {
		case vals == nil:
			m.broken = true
		case m.arm.Guard != nil:
			m.guarded = append(m.guarded, vals)
		case vals.any():
			if !m.all.IsValid() {
				m.all = p.Pos()
			}
		}
		if vals != nil && !vals.any() {
			m.cover(p, vals)
		}
	}
	if m.arm.Guard != nil {
		m.seen = seen // the next arms can have them too
	}
	m.vars = m.sharedVars(vars, broken)
	m.declareVars()
}

// sharedVars returns the variables of the arm. All its patterns have the same ones, with the
// same types: vars has those of each one, and broken tells which ones have an error. The variable is the one
// of the first pattern, and its name in the others is a use of it.
func (m *matcher) sharedVars(vars [][]patternVar, broken []bool) []patternVar {
	check := m.check
	shared := vars[0]
	if len(vars) > 1 {
		shared = nil
	}
	find := func(list []patternVar, name string) int {
		return slices.IndexFunc(list, func(v patternVar) bool { return v.id.Name == name })
	}
	for i, list := range vars {
		if len(vars) == 1 {
			break
		}
		for j, v := range list {
			name := v.id.Name
			first := find(shared, name)
			if first >= 0 && find(list, name) == j { // or else it is twice in the pattern, which declareVars reports
				obj := shared[first].obj
				if isValid(obj.typ) && isValid(v.obj.typ) && !Identical(obj.typ, v.obj.typ) {
					check.errorf(v.id, MismatchedTypes, "%s has type %s in this pattern, and %s in another one of its arm", name, v.obj.typ, obj.typ)
				}
				check.recordUse(v.id, obj)
				continue
			}
			shared = append(shared, v)
			for k := range vars {
				if first < 0 && k != i && !broken[i] && !broken[k] && find(vars[k], name) < 0 {
					check.errorf(v.id, InvalidPattern, "%s is not in %s: all the patterns of an arm have the same variables%s", name, check.withPointerVars(m.arm.Patterns[k]), v.obj.typeAdvice())
					check.usedVars[v.obj] = true
					break
				}
			}
		}
	}
	return shared
}

// cover records that the arm has vals, those of the pattern p, if no other one
// before has them.
func (m *matcher) cover(p ast.Expr, vals *values) {
	for _, before := range m.seen {
		if before.have(vals) {
			err := m.check.newError(DuplicateCase)
			err.addf(p, "duplicate pattern %s in match expression", vals)
			err.addf(atPos(before.expr.Pos()), "previous pattern")
			err.report()
			return
		}
	}
	m.seen = append(m.seen, vals)
}

// tuplePattern checks the pattern p for the values of a match on several, and
// returns the values that it has, or nil if there is an error.
func (m *matcher) tuplePattern(p ast.Expr) *values {
	check := m.check
	t, ok := p.(*ast.TupleExpr)
	if !ok {
		if id, ok := p.(*ast.Ident); ok && id.Name == "_" {
			return m.variable(p, id, nil, true)
		}
		if _, bad := p.(*ast.BadExpr); !bad {
			check.errorf(p, InvalidPattern, "the match has %d values, so a pattern for them is %d in parentheses, or _", len(m.tuple), len(m.tuple))
		}
		m.pattern(p, new(subject)) // for its variables
		return nil
	}
	check.recordPattern(p, &Pattern{Kind: TuplePattern}) // also with errors, as a variant
	if len(t.Elts) != len(m.tuple) {
		if len(m.tuple) >= 2 {
			check.errorf(t, WrongArgCount, "%s has %d patterns, but the match has %d values", ast.Expr(t), len(t.Elts), len(m.tuple))
		}
		m.data(t.Elts, nil, nil)
		return nil
	}
	data := m.patternsFor(t.Elts, m.tuple)
	if slices.Contains(data, nil) {
		return nil
	}
	return &values{expr: p, kind: TuplePattern, data: data}
}

// pattern checks the pattern p for x, and returns the values that it has, or nil
// if there is an error.
func (m *matcher) pattern(p ast.Expr, x *subject) *values {
	check := m.check
	switch p := p.(type) {
	case *ast.BadExpr:
		return nil

	case *ast.TupleExpr:
		if x.valid {
			advice := ""
			if x.commaOk && !m.is {
				advice = check.sprintf(" (for its ok, declare both before: v, ok := %s)", x.expr)
			}
			check.errorf(p, InvalidPattern, "the match has one value, so a pattern for it cannot be several in parentheses%s", advice)
		}
		m.data(p.Elts, nil, nil) // for their variables
		return nil

	case *ast.Ident:
		if m.isVariable(p, x) {
			return m.nameAlone(p, x, x.varType(), x.valid)
		}
		if v := x.variant(p.Name); v != nil {
			m.needsEnum(p, v)
			return m.variantPattern(p, p, v, nil, x)
		}
		switch check.lookup(p.Name).(type) {
		case *Const, *Nil:
		default:
			if x.enum != nil {
				return m.noVariant(p, x)
			}
			if !x.valid {
				return nil
			}
		}

	case *ast.SelectorExpr:
		if v := m.misnamed(p, x); v != nil {
			return m.variantPattern(p, p.Sel, v, nil, x)
		}
		if v := check.variantOf(p); v != nil {
			if _, isConst := v.obj.(*Const); isConst && x.valid && x.enum == nil && IsInterface(x.typ()) {
				break // a value as any other, for what can be of any type
			}
			if x.asksTypes() {
				return m.askVariant(p, p, v, nil, x)
			}
			if !m.qualified(p, x) {
				return nil
			}
			return m.variantPattern(p, p.Sel, v, nil, x)
		}
		if x.enum != nil && check.denotesEnum(p.X) == x.enum {
			m.qualified(p, x)
			return m.noVariant(p.Sel, x)
		}

	case *ast.PatternVar:
		return m.typedVariable(p, p, x)

	case *ast.ListPattern:
		return m.listPattern(p, x)

	case *ast.CompositeLit:
		if isStructPattern(p) {
			return m.structPattern(p, x)
		}

	case *ast.StringExpr:
		if p.Pattern {
			return m.textPattern(p, x)
		}

	case *ast.ParenExpr:
		if v, ok := p.X.(*ast.PatternVar); ok {
			return m.typedVariable(p, v, x)
		}
		if v := check.pointerVar(p.X); v != nil && slices.Contains(m.arm.Patterns, ast.Expr(p)) {
			known := check.recordPointerVar(p, &ast.ParenExpr{Lparen: p.Lparen, X: v, Rparen: p.Rparen}).(*ast.ParenExpr)
			vals := m.typedVariable(known, known.X.(*ast.PatternVar), x)
			check.recordAlsoFor(p, known)
			return vals
		}
		inner := ast.Unparen(p)
		call, _ := inner.(*ast.CallExpr)
		if call != nil {
			inner = call.Fun
		}
		var v *Variant
		switch inner := inner.(type) {
		case *ast.Ident:
			if v = x.variant(inner.Name); v != nil {
				if _, isConst := check.lookup(inner.Name).(*Const); !isConst || call != nil {
					return m.pattern(ast.Unparen(p), x) // it needs its enum
				}
				v = nil
			}
		case *ast.SelectorExpr:
			if v = check.variantOf(inner); v != nil && !v.enum.HasData() && !m.is {
				v = nil // a constant can be in them
			}
		}
		if v != nil {
			check.error(p, InvalidPattern, "a variant in a pattern cannot be in parentheses")
			if call != nil {
				m.data(call.Args, nil, nil)
			}
			return nil
		}

	case *ast.CallExpr:
		switch fun := p.Fun.(type) {
		case *ast.Ident:
			if v := x.variant(fun.Name); v != nil {
				m.needsEnum(fun, v)
				return m.variantPattern(p, fun, v, p, x)
			}
			if (x.enum != nil || !x.valid) && check.lookup(fun.Name) == nil && token.IsExported(fun.Name) {
				if x.valid {
					m.noVariant(fun, x)
				}
				m.data(p.Args, nil, nil)
				return nil
			}
		case *ast.SelectorExpr:
			if v := m.misnamed(fun, x); v != nil {
				return m.variantPattern(p, fun.Sel, v, p, x)
			}
			if v := check.variantOf(fun); v != nil {
				if x.asksTypes() && v.enum.HasData() {
					return m.askVariant(p, fun, v, p, x)
				}
				if m.qualified(fun, x) {
					return m.variantPattern(p, fun.Sel, v, p, x)
				}
				m.data(p.Args, nil, nil)
				return nil
			}
			if x.enum != nil && check.denotesEnum(fun.X) == x.enum {
				m.qualified(fun, x)
				m.noVariant(fun.Sel, x)
				m.data(p.Args, nil, nil)
				return nil
			}
		}
		if isName(p.Fun) {
			var fun operand
			check.exprOrType(&fun, p.Fun, true)
			if !fun.isValid() {
				m.data(p.Args, nil, nil) // as if it were a variant, so that its variables are there
				return nil
			}
		}
		isPointerVar := func(arg ast.Expr) bool { return check.pointerVar(ast.Unparen(arg)) != nil }
		if hasVariables(p) || slices.ContainsFunc(p.Args, isPointerVar) {
			if x.valid {
				check.errorf(p, InvalidPattern, "%s is not a variant of an enum, so it cannot have variables", p.Fun)
			}
			m.data(p.Args, nil, nil)
			return nil
		}
	}
	return m.value(p, x)
}

// isVariable reports whether p, a pattern for x, is the name of a variable without
// its type, or "_".
func (m *matcher) isVariable(p ast.Expr, x *subject) bool {
	id, ok := p.(*ast.Ident)
	if !ok {
		return false
	}
	if id.Name == "_" {
		return true
	}
	if token.IsExported(id.Name) || x.variant(id.Name) != nil {
		return false
	}
	switch m.check.lookup(id.Name).(type) {
	case *Const, *Nil:
		return false
	}
	return true
}

// isName reports whether e is a name, maybe with others before it and with type arguments,
// as that of a variant.
func isName(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return isName(e.X)
	case *ast.IndexExpr:
		return isName(e.X)
	case *ast.IndexListExpr:
		return isName(e.X)
	}
	return false
}

// hasVariables reports whether there is something in the pattern p that no expression
// has: a variable with its type, the pattern for a slice, or a text with variables.
func hasVariables(p ast.Expr) bool {
	switch p.(type) {
	case *ast.PatternVar, *ast.ListPattern, *ast.RestPattern:
		return true
	case *ast.StringExpr:
		return len(ast.PatternParts(p)) > 0
	}
	return slices.ContainsFunc(ast.PatternParts(p), hasVariables)
}

// needsEnum reports that the name of the variant v is alone. The pattern is that
// variant anyway, so that there are no other errors because of it.
func (m *matcher) needsEnum(name *ast.Ident, v *Variant) {
	check := m.check
	if enum := v.enum.obj; !check.canNameEnum(v.enum) {
		check.errorf(name, UnexportedName, "%s has no name here: package %s does not export %s", name.Name, enum.pkg.name, enum.name)
		return
	}
	enum, hidden := check.enumName(v.enum)
	more := ""
	if hidden != "" {
		more = ", but another " + hidden + " hides it here: rename that one"
	} else if _, isConst := check.lookup(name.Name).(*Const); isConst && !v.enum.HasData() && !m.is {
		more = "; for the constant " + name.Name + ", write (" + name.Name + ")"
	}
	check.errorf(name, InvalidPattern, "%s needs its enum: %s.%s%s", name.Name, enum, name.Name, more)
}

// misnamed returns the variant of x that sel has to be, and reports what is wrong before
// it: the enum or its package are missing, or there is something else with that name. It
// returns nil if sel is something else.
func (m *matcher) misnamed(sel *ast.SelectorExpr, x *subject) *Variant {
	check := m.check
	v := x.variant(sel.Sel.Name)
	if v == nil || !check.canNameEnum(x.enum) {
		return nil
	}
	enum := x.enum.obj
	name, hidden := check.enumName(x.enum)
	switch e := sel.X.(type) {
	case *ast.Ident:
		switch obj := check.lookup(e.Name).(type) {
		case nil:
			if e.Name == enum.name {
				check.errorf(e, UndeclaredName, "%s needs its package: %s", e.Name, name)
				return v
			}
		case *PkgName:
			if obj.imported == enum.pkg && obj.imported.scope.Lookup(v.Name()) == nil {
				check.usedPkgNames[obj] = true
				check.recordUse(e, obj)
				m.needsEnum(sel.Sel, v)
				return v
			}
		default:
			if hidden == e.Name && enum.pkg == check.pkg && !hasMember(obj, v.Name()) {
				m.hides(e, hidden)
				return v
			}
		}
	case *ast.SelectorExpr:
		id, _ := e.X.(*ast.Ident)
		if id != nil && hidden == id.Name && enum.pkg != check.pkg && e.Sel.Name == enum.name && !hasMember(check.lookup(id.Name), enum.name) {
			m.hides(id, hidden)
			return v
		}
	}
	return nil
}

// hides reports that the name id, before a variant, is of something else.
func (m *matcher) hides(id *ast.Ident, name string) {
	m.check.use(id)
	m.check.errorf(id, InvalidPattern, "another %s hides the one of the enum here: rename that one", name)
}

// hasMember reports whether what obj denotes has something called name after a ".".
func hasMember(obj Object, name string) bool {
	if obj == nil || obj.Type() == nil {
		return false
	}
	found, _, _ := LookupFieldOrMethod(obj.Type(), true, obj.Pkg(), name)
	return found != nil
}

// enumName returns the name of enum in the file that is checked, with that of its package.
// If one of them means something else in the current scope, hidden is that one.
func (check *Checker) enumName(enum *Enum) (name, hidden string) {
	obj := enum.obj
	if check.lookup(obj.name) == obj {
		return obj.name, "" // also from a dot import
	}
	if obj.pkg == check.pkg {
		return obj.name, obj.name
	}
	pkg := obj.pkg.name // if the file does not import it
	file := check.scope
	for file != nil && file.parent != check.pkg.scope {
		file = file.parent
	}
	if file != nil {
		for _, name := range file.Names() {
			if p, _ := file.Lookup(name).(*PkgName); p != nil && p.imported == obj.pkg {
				if pkg, hidden = name, name; check.lookup(name) == p {
					hidden = ""
					break
				}
			}
		}
	}
	return pkg + "." + obj.name, hidden
}

// noVariant reports that the enum of x does not have the variant name.
func (m *matcher) noVariant(name *ast.Ident, x *subject) *values {
	m.check.errorf(name, MissingFieldOrMethod, "enum %s has no variant %s", x.enum.obj.name, name.Name)
	return nil
}

// qualified checks the type before the name of a variant, and reports whether
// it is the one of x.
func (m *matcher) qualified(sel *ast.SelectorExpr, x *subject) bool {
	check := m.check
	var t operand
	check.exprOrType(&t, sel.X, true)
	if !t.isValid() || !x.valid {
		return false
	}
	if EnumOf(t.typ()) != x.enum || !isGeneric(t.typ()) && !Identical(t.typ(), x.typ()) {
		check.errorf(sel, MismatchedTypes, "%s is not a variant of %s, the type of %s", ast.Expr(sel), x.typ(), x.expr)
		return false
	}
	return true
}

// variantPattern checks the pattern p, the variant v of the enum of x. Its data
// are the arguments of call, if it is not nil.
func (m *matcher) variantPattern(p ast.Expr, name *ast.Ident, v *Variant, call *ast.CallExpr, x *subject) *values {
	check := m.check
	check.objDecl(v.obj)
	check.recordUse(name, v.obj)
	check.addDeclDep(v.obj)

	if call != nil && len(v.params) == 0 {
		check.errorf(inNode(call, call.Lparen), WrongArgCount, "%s has no data: write it without ()", v)
		m.data(call.Args, nil, nil)
		return nil
	}

	if call != nil && hasDots(call) {
		check.errorf(inNode(call, call.Ellipsis), NonVariadicDotDotDot, "cannot use ... in a pattern")
		m.data(call.Args, nil, nil)
		return nil
	}

	if call != nil && call.Names != nil {
		check.noArgNames(call, check.sprintf("the data in a pattern is in order, as in %s", check.variantUsage(v)))
		m.data(call.Args, nil, nil)
		return nil
	}

	if c, _ := v.obj.(*Const); c != nil {
		if !isValid(c.typ) || c.val.Kind() == constant.Unknown {
			return nil
		}
		check.record(&operand{mode_: constant_, expr: p, typ_: c.typ, val: c.val})
		check.recordPattern(p, &Pattern{Kind: ValuePattern, Variant: v})
		return constValues(p, v, c.typ, c.val)
	}

	check.recordPattern(p, &Pattern{Kind: VariantPattern, Variant: v, Struct: check.variantType(v, x.typ())})
	vals := &values{expr: p, kind: VariantPattern, variant: v}
	if call != nil {
		if len(call.Args) != len(v.params) {
			check.errorf(inNode(call, call.Rparen), WrongArgCount, "%s has %d data, not %d: %s", v, len(v.params), len(call.Args), check.variantUsage(v))
			m.data(call.Args, nil, nil)
			return nil
		}
		vals.data = m.data(call.Args, v, check.variantFields(v, x.typ()))
		for _, d := range vals.data {
			if d == nil {
				return nil
			}
		}
	}
	return vals
}

// askVariant checks the pattern p for x, an error or another interface: the variant v, called sel, of an
// enum with data, which errors.As looks for in an error, and which another value has to be. Its data are the
// arguments of call, if it is not nil.
func (m *matcher) askVariant(p ast.Expr, sel *ast.SelectorExpr, v *Variant, call *ast.CallExpr, x *subject) *values {
	check := m.check
	var t operand
	check.exprOrType(&t, sel.X, true)
	valid := t.isValid() && isValid(t.typ())
	isError := x.isError()
	var cause string
	switch {
	case !valid:
	case isGeneric(t.typ()):
		who := "an error"
		if !isError {
			who = ExprString(x.expr)
		}
		check.errorf(sel.X, CannotInferTypeArgs, "%s needs its type arguments, which %s does not say: %s", ast.Expr(sel), who, check.withTypeArgs(v))
		valid = false
	case isError && !Implements(t.typ(), universeError.Underlying().(*Interface)):
		check.errorf(sel, InvalidPattern, "%s is not an error, so errors.As cannot look for it in %s: the enum needs a method Error, or the type error", ast.Expr(sel), x.expr)
		valid = false
	case !isError && !check.hasAllMethods(t.typ(), x.typ(), true, Identical, &cause):
		check.errorf(sel, ImpossibleAssert, "%s cannot be %s: %s does not implement %s %s", x.expr, ast.Expr(sel), t.typ(), x.typ(), cause)
		valid = false
	}
	if !valid {
		if call != nil {
			m.data(call.Args, nil, nil)
		}
		return nil
	}
	vals := m.variantPattern(p, sel.Sel, v, call, check.subject(operand{mode_: value, expr: x.expr, typ_: t.typ()}))
	known := &Pattern{Kind: VariantPattern, Variant: v, Struct: check.variantType(v, t.typ()), Asks: TypePattern}
	if isError {
		known.Kind, known.Asks = ErrorVariantPattern, AnyPattern
	}
	if check.Patterns[p] != nil {
		check.recordPattern(p, known)
	}
	if vals != nil {
		vals.kind, vals.typ = known.Kind, known.Struct
	}
	return vals
}

// data checks the patterns for the data of the variant v, which are in fields. It
// returns the values that each one has. v and fields are nil after an error.
func (m *matcher) data(args []ast.Expr, v *Variant, fields []*Var) []*values {
	check := m.check
	xs := make([]*subject, len(args))
	for i, arg := range args {
		if fields == nil {
			xs[i] = new(subject)
			continue
		}
		name := &ast.Ident{NamePos: arg.Pos(), Name: v.params[i]}
		xs[i] = check.subject(operand{mode_: variable, expr: name, typ_: fields[i].typ})
	}
	return m.patternsFor(args, xs)
}

// patternsFor checks the patterns args, each one for the value of the same index in
// xs, as the data of a variant, and returns the values that each one has.
func (m *matcher) patternsFor(args []ast.Expr, xs []*subject) []*values {
	written := args
	args = slices.Clone(args)
	for i, arg := range args {
		if v := m.check.pointerVar(arg); v != nil {
			args[i] = m.check.recordPointerVar(arg, v)
		}
	}
	typs := make([]Type, len(args))
	for i, x := range xs {
		typs[i] = x.varType()
	}
	// The type after some names is that of them all. As in a function, a variable
	// can have the name of a type. One of another type than that of an error or of
	// another interface is only for it, which errors.As or a type switch looks for.
	first := 0
	said := make([]Type, len(args))
	wrong := make([]bool, len(args)) // it has an error, which its uses must not repeat
	for i, arg := range args {
		if v, ok := arg.(*ast.PatternVar); ok {
			said[i] = m.check.varType(v.Type)
			if !m.asksType(xs[i], said[i]) {
				m.types(v.Type, said[i], args[first:i+1], typs[first:i+1])
			} else if j := slices.IndexFunc(args[first:i], func(e ast.Expr) bool { return !m.needsNoType(e.(*ast.Ident)) }); j >= 0 {
				name := args[first+j].(*ast.Ident).Name
				if xs[i].isError() {
					m.check.errorf(args[first+j], InvalidPattern, "%s cannot have the type of %s: errors.As looks for %s only in %s; say a type for %s", name, v.Name.Name, said[i], v.Name.Name, name)
				} else {
					m.check.errorf(args[first+j], InvalidPattern, "%s cannot have the type of %s: only the value of %s is asked whether it has type %s; say a type for %s", name, v.Name.Name, v.Name.Name, said[i], name)
				}
				wrong[first+j] = true
			}
			first = i + 1
		} else if !m.isVariable(arg, xs[i]) {
			first = i + 1
		}
	}
	list := make([]*values, len(args))
	for i, arg := range args {
		if v, ok := arg.(*ast.PatternVar); ok {
			if !isValid(said[i]) && xs[i].asksTypes() {
				m.typedVar(v.Name, said[i], false) // the error says what is wrong with the type
			} else if m.asksType(xs[i], said[i]) {
				list[i] = m.typed(arg, v.Name, said[i], xs[i])
			} else {
				list[i] = m.variable(arg, v.Name, typs[i], xs[i].valid)
			}
		} else if m.isVariable(arg, xs[i]) {
			list[i] = m.nameAlone(arg.(*ast.Ident), xs[i], typs[i], xs[i].valid && !wrong[i])
		} else {
			list[i] = m.pattern(arg, xs[i])
		}
		m.check.recordAlsoFor(written[i], arg)
	}
	return list
}

// needsNoType reports whether id, a name before others with a type, does not have that type: it
// is "_", or an error of its own.
func (m *matcher) needsNoType(id *ast.Ident) bool {
	return id.Name == "_" || m.check.isPredeclaredType(id)
}

// types checks the type T, which the pattern e says for vars, which must be the ones
// in typs. They have it even if it is not, so that there is only one error.
func (m *matcher) types(e ast.Expr, T Type, vars []ast.Expr, typs []Type) {
	check := m.check
	if !isValid(T) {
		return
	}
	wrong := false
	for i, typ := range typs {
		if id, ok := vars[i].(*ast.Ident); ok && m.needsNoType(id) {
			continue
		}
		if isValid(typ) && !Identical(T, typ) && !wrong {
			check.errorf(e, MismatchedTypes, "%s has type %s, not %s", ast.PatternName(vars[i]), typ, T)
			wrong = true
		}
		if wrong || !isValid(typ) {
			typs[i] = T
		}
	}
}

// nameAlone is variable for the pattern id, a name without its type, for x. That of a predeclared
// type is the pattern for the values of that type.
func (m *matcher) nameAlone(id *ast.Ident, x *subject, typ Type, valid bool) *values {
	if m.check.isPredeclaredType(id) {
		return m.onlyType(id, x)
	}
	return m.variable(id, id, typ, valid)
}

// onlyType checks the pattern p for x, a type alone. It is as (_ T).
func (m *matcher) onlyType(p ast.Expr, x *subject) *values {
	check := m.check
	T := check.varType(ast.Unparen(p)) // also for the packages in it, which are not unused
	switch {
	case !x.valid || !isValid(T):
		return nil
	case p != ast.Unparen(p):
		check.errorf(p, InvalidPattern, "a type in a pattern has no parentheses: %s", ast.Unparen(p))
		return nil
	case m.asksType(x, T):
		return m.typed(p, nil, T, x)
	case !Identical(T, x.varType()):
		check.errorf(p, MismatchedTypes, "%s has type %s, not %s", x.expr, x.varType(), T)
		return nil
	}
	check.recordPattern(p, &Pattern{Kind: AnyPattern})
	return &values{expr: p, kind: AnyPattern}
}

// typeAdvice returns what the error of v, the variable of a pattern, says if its name is that of a type
// too: how to write the pattern for that one.
func (v *Var) typeAdvice() string {
	if v.typeForm == "" {
		return ""
	}
	return "; for the type " + v.name + ", write " + v.typeForm
}

// wrongVariable declares id, a name that cannot be that of a variable of the pattern, as one
// that has an error, so that what uses it, as a value or as a type, has no other.
func (m *matcher) wrongVariable(id *ast.Ident) {
	check := m.check
	if slices.ContainsFunc(m.vars, func(v patternVar) bool { return v.id.Name == id.Name }) {
		return // it is twice in the pattern
	}
	v := newVar(LocalVar, id.Pos(), check.pkg, id.Name, Typ[Invalid])
	v.isType = true
	check.usedVars[v] = true
	m.vars = append(m.vars, patternVar{id, v})
}

// isPredeclaredType reports whether id is the name of a type of the language, as int, if
// nothing hides it. It still is after wrongVariable.
func (check *Checker) isPredeclaredType(id *ast.Ident) bool {
	switch obj := check.lookup(id.Name).(type) {
	case *TypeName:
		return obj == Universe.Lookup(id.Name)
	case *Var:
		return obj.isType
	}
	return false
}

// needsName reports that p, in the pattern of a text, is a type without the name of a variable.
func (m *matcher) needsName(p ast.Expr) {
	m.check.errorf(p, InvalidPattern, "%s is a type, and a pattern for its values needs a variable or _ before it: _ %s", p, p)
}

// variable checks the pattern p, the variable id, which can be "_", with the
// given type. If it is not valid, an error was reported for its value.
func (m *matcher) variable(p ast.Expr, id *ast.Ident, typ Type, valid bool) *values {
	check := m.check
	vals := &values{expr: p, kind: VarPattern}
	if id.Name == "_" {
		vals.kind = AnyPattern
		check.recordDef(id, nil)
		check.recordPattern(p, &Pattern{Kind: AnyPattern})
		return vals
	}
	check.recordPattern(p, &Pattern{Kind: VarPattern})
	v := newVar(LocalVar, id.Pos(), check.pkg, id.Name, typ)
	if !valid {
		check.usedVars[v] = true // avoid follow-on errors
	}
	if _, ok := check.lookup(id.Name).(*TypeName); ok && p == id {
		if v.typeForm = "_ " + id.Name; slices.Contains(m.arm.Patterns, p) {
			v.typeForm = "(" + v.typeForm + ")"
		}
	}
	m.vars = append(m.vars, patternVar{id, v})
	return vals
}

// typedVariable checks the pattern p for x, the variable v with its type, which can be
// in parentheses.
func (m *matcher) typedVariable(p ast.Expr, v *ast.PatternVar, x *subject) *values {
	T := m.check.varType(v.Type)
	if !isValid(T) && x.asksTypes() {
		m.typedVar(v.Name, T, false) // the error says what is wrong with the type
		return nil
	}
	if m.asksType(x, T) {
		return m.typed(p, v.Name, T, x)
	}
	typs := []Type{x.varType()}
	m.types(v.Type, T, []ast.Expr{v}, typs)
	return m.variable(p, v.Name, typs[0], x.valid)
}

// asksType reports whether a variable of type T, for x, takes only some of its values:
// those of that type. x is an error, in which errors.As looks for one, or another
// interface, and T is another type.
func (m *matcher) asksType(x *subject, T Type) bool {
	return x.asksTypes() && isValid(T) && !Identical(T, x.typ())
}

// typed checks the pattern p for x, an interface: the variable id, which can be "_", of
// another type T, which takes the values of x of that type, or which errors.As looks for in an
// error. id is nil if p is only the type.
func (m *matcher) typed(p ast.Expr, id *ast.Ident, T Type, x *subject) *values {
	kind, valid := m.asks(p, T, x)
	m.typedVar(id, T, valid)
	if !valid {
		return nil
	}
	m.check.recordPattern(p, &Pattern{Kind: kind})
	return &values{expr: p, kind: kind, typ: T}
}

// asks checks that x, an interface, can have a value of type T, which the pattern p asks, or that
// errors.As can look for one in it, if it is an error. It returns what the pattern asks, and
// reports whether there is no error.
func (m *matcher) asks(p ast.Expr, T Type, x *subject) (PatternKind, bool) {
	check := m.check
	if !x.isError() {
		var cause string
		valid := check.assertableTo(x.typ(), T, &cause)
		if !valid && isStructPattern(p) && !isStar(p.(*ast.CompositeLit).Type) && check.assertableTo(x.typ(), NewPointer(T), nil) {
			check.errorf(p, ImpossibleAssert, "%s cannot have type %s, which does not implement %s, but *%s does: %s", x.expr, T, x.typ(), T, withStar(p))
			return TypePattern, false
		}
		if !valid {
			check.errorf(p, ImpossibleAssert, "%s cannot have type %s, which does not implement %s %s", x.expr, T, x.typ(), cause)
		}
		return TypePattern, valid
	}
	// A type parameter can be any type, so it has to implement error.
	isError := universeError.Underlying().(*Interface)
	valid := Implements(T, isError) || IsInterface(T) && !isTypeParam(T)
	switch {
	case valid:
	case isTypeParam(T):
		check.errorf(p, InvalidPattern, "%s does not implement error, so errors.As cannot look for it in %s: it could be another type than an interface", T, x.expr)
	case isStructPattern(p) && Implements(NewPointer(T), isError):
		check.errorf(p, InvalidPattern, "%s is not an error, so errors.As cannot look for it in %s, but *%s is: %s", T, x.expr, T, withStar(p))
	default:
		check.errorf(p, InvalidPattern, "%s is not an interface and does not implement error, so errors.As cannot look for it in %s", T, x.expr)
	}
	return ErrorTypePattern, valid
}

// asking returns the values of the pattern p that asks something of a value before what the
// pattern of its type, whose values are vals, asks of it: see Pattern.Asks. T is that type.
func asking(asks PatternKind, p ast.Expr, T Type, vals *values) *values {
	if vals == nil || asks == AnyPattern {
		return vals
	}
	return &values{expr: p, kind: asks, typ: T, data: []*values{vals}}
}

// typedVar declares id, the variable of type T of a pattern that takes the values of that
// type, if there is one and it is not "_". If valid is not set, there is an error in the pattern.
func (m *matcher) typedVar(id *ast.Ident, T Type, valid bool) {
	check := m.check
	if id == nil {
		return
	}
	if id.Name == "_" {
		check.recordDef(id, nil)
		return
	}
	v := newVar(LocalVar, id.Pos(), check.pkg, id.Name, T)
	if !valid {
		check.usedVars[v] = true // avoid follow-on errors
	}
	m.vars = append(m.vars, patternVar{id, v})
}

// errorValue checks the pattern p, whose value is v, for x, an error: a variable or a
// constant that errors.Is looks for in x.
func (m *matcher) errorValue(p ast.Expr, v *operand, x *subject) *values {
	check := m.check
	var vals *values
	switch {
	case v.mode() == constant_:
		vals = constValues(p, nil, v.typ(), v.val)
		vals.kind = ErrorPattern
	case v.mode() == variable && check.variableOf(p) != nil:
		vals = &values{expr: p, kind: ErrorPattern, obj: check.variableOf(p)}
	default:
		advice := fmt.Sprintf("use a guard, as in e if errors.Is(e, %s)", ExprString(p))
		if m.is {
			advice = fmt.Sprintf("call errors.Is(%s, %s)", ExprString(x.expr), ExprString(p))
		}
		check.errorf(p, InvalidPattern, "%s is not nil, a constant or the name of a variable, which errors.Is can look for in %s: to compare with it, %s", p, x.expr, advice)
		return nil
	}
	if ok, _ := v.assignableTo(check, universeError, nil); !ok {
		check.errorf(p, MismatchedTypes, "%s is not an error, so errors.Is cannot look for it in %s", p, x.expr)
		return nil
	}
	check.recordPattern(p, &Pattern{Kind: ErrorPattern})
	return vals
}

// variableOf returns the variable that p is, if it is its name, maybe after that of
// its package and in parentheses, or nil.
func (check *Checker) variableOf(p ast.Expr) *Var {
	switch p := ast.Unparen(p).(type) {
	case *ast.Ident:
		v, _ := check.lookup(p.Name).(*Var)
		return v
	case *ast.SelectorExpr:
		id, ok := p.X.(*ast.Ident)
		if !ok {
			return nil
		}
		if pkg, ok := check.lookup(id.Name).(*PkgName); ok {
			v, _ := pkg.imported.scope.Lookup(p.Sel.Name).(*Var)
			return v
		}
	}
	return nil
}

// pointerVar returns the variable with its type that p is, name *T, or nil if it is something else. Where
// there can be the product of two constants, the parser takes it for one, and only what T and name are
// tells that it is not.
func (check *Checker) pointerVar(p ast.Expr) *ast.PatternVar {
	b, _ := p.(*ast.BinaryExpr)
	if b == nil || b.Op != token.MUL {
		return nil
	}
	name, _ := b.X.(*ast.Ident)
	if name == nil || !check.isType(ast.Unparen(b.Y)) && (check.lookup(name.Name) != nil || check.isDefined(b.Y)) {
		return nil
	}
	return &ast.PatternVar{Name: name, Type: &ast.StarExpr{Star: b.OpPos, X: b.Y}}
}

// isDefined reports whether e is not a name, maybe after that of its package, that nothing has.
func (check *Checker) isDefined(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		return check.lookup(e.Name) != nil
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			if pkg, ok := check.lookup(id.Name).(*PkgName); ok {
				return check.imported(pkg, e.Sel.Name) != nil
			}
		}
	}
	return true
}

// recordPointerVar records that p, which the parser took for a product, is v, and returns v.
func (check *Checker) recordPointerVar(p, v ast.Expr) ast.Expr {
	if check.PointerVars == nil {
		return v
	}
	if old := check.PointerVars[p]; old != nil {
		return old
	}
	check.PointerVars[p] = v
	return v
}

// recordAlsoFor records for p, which the parser took for a product, what the pattern v, what it is, is.
func (check *Checker) recordAlsoFor(p, v ast.Expr) {
	if known := check.Patterns[v]; known != nil {
		check.recordPattern(p, known)
	}
}

// withPointerVars returns the pattern p with the variables that the parser took for products as what they
// are, to write it in an error.
func (check *Checker) withPointerVars(p ast.Expr) ast.Expr {
	switch p := p.(type) {
	case *ast.ParenExpr:
		if v := check.PointerVars[p]; v != nil {
			return v
		}
	case *ast.CallExpr:
		call := *p
		call.Args = slices.Clone(p.Args)
		for i, arg := range call.Args {
			if v := check.PointerVars[arg]; v != nil {
				call.Args[i] = v
			} else {
				call.Args[i] = check.withPointerVars(arg)
			}
		}
		return &call
	}
	return p
}

// misplacedVar reports that the pattern p for x, the variable v with its type, cannot be written like
// that where it is: see pointerVar.
func (m *matcher) misplacedVar(p ast.Expr, v *ast.PatternVar, x *subject) {
	check := m.check
	m.typedVar(v.Name, check.varType(v.Type), false) // also for the packages in it, which are not unused
	if !x.valid {
		return
	}
	paren, _ := p.(*ast.ParenExpr)
	if paren != nil && slices.Contains(m.arm.Patterns, p) {
		paren, _ = paren.X.(*ast.ParenExpr) // it can have some
	}
	if paren != nil {
		check.error(paren, InvalidPattern, "a pattern in another cannot be in parentheses")
	} else {
		check.errorf(v.Name, InvalidPattern, "a variable with its type is in parentheses: (%s)", v)
	}
}

// value checks the pattern p for x, a constant or nil; or for an error, a variable that
// errors.Is looks for.
func (m *matcher) value(p ast.Expr, x *subject) *values {
	check := m.check
	if v := check.pointerVar(ast.Unparen(p)); v != nil {
		m.misplacedVar(p, v, x)
		return nil
	}
	if check.isType(ast.Unparen(p)) {
		return m.onlyType(p, x)
	}
	var v operand
	check.expr(nil, &v, p)
	if !v.isValid() || !isValid(v.typ()) || !x.valid {
		return nil
	}
	if x.isError() && !v.isNil() {
		return m.errorValue(p, &v, x)
	}
	if v.mode() != constant_ && !v.isNil() {
		switch {
		case !m.is:
			check.errorf(p, InvalidPattern, "%s is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == %s", p, p)
		case x == m.x:
			m.noValue(p)
		default:
			check.errorf(p, InvalidPattern, "%s is not a constant, a variant or a name for the value: to compare with it, use a name, and && after the pattern", p)
		}
		return nil
	}
	return m.constant(p, &v, x)
}

// constant checks the pattern p for x, whose value is v: a constant or nil.
func (m *matcher) constant(p ast.Expr, v *operand, x *subject) *values {
	check := m.check
	if !x.valid {
		return nil
	}
	if x.isError() && !v.isNil() {
		return m.errorValue(p, v, x)
	}
	isNil := v.isNil()
	if !isNil && x.enum != nil && x.enum.HasData() {
		check.errorf(p, MismatchedTypes, "%s is not a variant of %s, the type of %s", p, x.typ(), x.expr)
		return nil
	}
	check.convertUntyped(v, x.typ())
	if !v.isValid() {
		return nil
	}
	res, y := *v, x.operand
	check.inMatch = true
	check.comparison(&res, &y, token.EQL, true)
	check.inMatch = false
	if !res.isValid() {
		return nil
	}
	check.recordPattern(p, &Pattern{Kind: ValuePattern})
	if isNil {
		return &values{expr: p, kind: ValuePattern, isNil: true}
	}
	return constValues(p, nil, v.typ(), v.val)
}

// The values that the patterns have.

// values are those that a pattern has.
type values struct {
	expr    ast.Expr // the pattern; nil for one that is missing
	kind    PatternKind
	variant *Variant // if it is the name of one, also for a ValuePattern
	// For a ValuePattern, and an ErrorPattern with a constant.
	isNil bool
	val   any  // the constant, as the key of a map; nil if it cannot be one
	typ   Type // also of the variable of an ErrorTypePattern or a TypePattern, of the variant of an ErrorVariantPattern or of a value that is not of an enum, and of a struct
	// For an ErrorPattern, the variable, if it is one. For a StructPattern, and what asks something before
	// it, the name of its type, or nil if there is no pattern for it but for promoted fields that it has.
	obj Object
	// For a VariantPattern, or an ErrorVariantPattern, what each one of its data can be, or
	// nil if they can be anything. Also what each field of a StructPattern can be, and the elements
	// that a ListPattern has. And what the value of the type of an ErrorTypePattern or a TypePattern can
	// be, or what a pointer that is not nil points to, for a PointerPattern: see asking. And the value of
	// a field, for a PresentPattern.
	data []*values
	// For a ListPattern, how many of its elements are before the "...", or -1 if there
	// is none; and how many an array has, or -1 for a slice.
	rest, size int
	text       *textValues // for a TextPattern
	// part is set in a missing pattern whose variant is in a pattern with other
	// data.
	part bool
}

var anyValue = &values{kind: AnyPattern}

// constValues returns the only value of the pattern p, a constant, or that of
// the variant v if it is not nil.
func constValues(p ast.Expr, v *Variant, typ Type, val constant.Value) *values {
	vals := &values{expr: p, kind: ValuePattern, variant: v, typ: typ}
	if val.Kind() == constant.Bool {
		vals.val = constant.BoolVal(val)
	} else {
		vals.val = goVal(val)
	}
	return vals
}

// any reports whether v has all the values that can be there.
func (v *values) any() bool {
	switch v.kind {
	case ListPattern:
		return v.anyList()
	case TuplePattern, StructPattern:
		return !slices.ContainsFunc(v.data, func(d *values) bool { return !d.any() })
	case TextPattern:
		return v.text.any()
	}
	return v.kind == AnyPattern || v.kind == VarPattern
}

// same reports whether v and w are the same constant, or the same variant with
// any data.
func (v *values) same(w *values) bool {
	switch {
	case v.kind != w.kind:
		return false
	case v.kind == VariantPattern:
		return v.variant == w.variant && (v.typ == nil || w.typ == nil || Identical(v.typ, w.typ))
	case v.kind == ValuePattern:
		return v.isNil && w.isNil || v.val != nil && v.val == w.val && Identical(v.typ, w.typ)
	case v.kind == ErrorPattern:
		return v.obj != nil && v.obj == w.obj || v.val != nil && v.val == w.val && Identical(v.typ, w.typ)
	case v.kind == ErrorTypePattern || v.kind == TypePattern || v.kind == ErrorVariantPattern:
		return Identical(v.typ, w.typ)
	}
	return true
}

// have reports whether v has all the values of w. It does not see that some
// values together are all that there can be, because an enum can have others
// when the program runs.
func (v *values) have(w *values) bool {
	if v.any() {
		return true
	}
	if v.kind == TypePattern && w.kind == ValuePattern && !w.isNil {
		return Identical(v.typ, w.typ) && (v.data == nil || v.data[0].have(w)) // a constant of that type
	}
	if v.kind == ErrorTypePattern && w.kind == ErrorVariantPattern {
		// What errors.As finds for the second one, it finds for the first one too. It is
		// errors.Is that looks for one without data, and it calls the method Is of the others.
		return len(w.variant.params) > 0 && IsInterface(v.typ) && !isTypeParam(v.typ) && Implements(w.typ, v.typ.Underlying().(*Interface))
	}
	if v.kind == TextPattern {
		s, isString := w.val.(string)
		return w.kind == TextPattern && v.text.have(w.text) || w.kind == ValuePattern && isString && v.text.has(s)
	}
	if v.kind == ListPattern && w.kind == ValuePattern {
		return w.isNil && v.rest < 0 && len(v.data) == 0 // a nil slice has no elements
	}
	if !v.same(w) {
		return false
	}
	if v.kind == ListPattern {
		return v.haveElements(w)
	}
	for i, d := range v.data {
		if w.data == nil && !d.any() || w.data != nil && !d.have(w.data[i]) {
			return false
		}
	}
	return true
}

// A MissingPattern is a pattern for some values that have no arm.
type MissingPattern struct{ values *values }

// Text returns the code for the pattern where name gives the name of each type, an enum or
// a struct.
func (p MissingPattern) Text(name func(*TypeName) string) string { return p.values.pattern(true, name) }

// canNameEnum reports whether the code that is checked can have the name of enum.
func (check *Checker) canNameEnum(enum *Enum) bool {
	return enum.obj.pkg == check.pkg || enum.obj.Exported()
}

// nameable returns v with any value in the place of the variants that the code that is
// checked cannot name.
func (check *Checker) nameable(v *values) *values {
	if v.variant != nil && !check.canNameEnum(v.variant.enum) {
		return anyValue
	}
	for i, d := range v.data {
		if n := check.nameable(d); n != d {
			w := *v
			w.data, w.part = slices.Clone(v.data), true
			w.data[i] = n
			v = &w
		}
	}
	return v
}

// String returns v as a pattern without the names of packages.
func (v *values) String() string { return v.pattern(false, nil) }

// pattern returns v as a pattern, where the names of the types are those that name
// says, or their own if it is nil. A variant is alone if its data can be anything and no
// pattern has only a part of them, but if full is set, all the variants have their data.
func (v *values) pattern(full bool, name func(*TypeName) string) string {
	if name == nil {
		name = func(obj *TypeName) string { return obj.name }
	}
	texts := func() []string {
		data := make([]string, len(v.data))
		for i, d := range v.data {
			data[i] = d.pattern(full, name)
		}
		return data
	}
	switch {
	case v.kind == TuplePattern:
		return "(" + strings.Join(texts(), ", ") + ")"
	case v.any():
		return "_"
	case v.kind == ListPattern:
		data := texts()
		if v.rest >= 0 {
			data = slices.Insert(data, v.rest, "...")
		}
		return "[" + strings.Join(data, ", ") + "]"
	case v.kind == PresentPattern:
		return v.data[0].pattern(full, name)
	case v.kind == StructPattern:
		return name(v.obj.(*TypeName)) + "{" + strings.Join(v.fieldTexts(full, name), ", ") + "}"
	case v.kind == ValuePattern && v.variant == nil:
		if v.expr == nil && v.isNil {
			return "nil"
		}
		if v.expr == nil { // a boolean
			return constant.MakeBool(v.val.(bool)).String()
		}
		return ExprString(v.expr)
	case v.obj != nil && (v.kind == ErrorTypePattern || v.kind == TypePattern || v.kind == PointerPattern): // of a struct
		d := v.data[0]
		if d.kind == PointerPattern { // *User{Age: 30}
			return "*" + d.pattern(full, name)
		}
		if !d.any() {
			return d.pattern(full, name)
		}
		return name(v.obj.(*TypeName)) + "{}"
	case v.kind == ErrorPattern || v.kind == ErrorTypePattern || v.kind == TypePattern || v.kind == TextPattern:
		return ExprString(v.expr)
	}
	data := make([]string, len(v.variant.params))
	same := true
	for i := range data {
		data[i] = "_"
		if v.data != nil {
			data[i] = v.data[i].pattern(full, name)
			same = same && v.data[i].any()
		}
	}
	if len(data) == 0 || same && !full && !v.part {
		return name(v.variant.enum.obj) + "." + v.variant.Name()
	}
	return name(v.variant.enum.obj) + "." + v.variant.Name() + "(" + strings.Join(data, ", ") + ")"
}

// exhaustive checks that every value has an arm.
func (m *matcher) exhaustive(e *ast.MatchExpr) {
	if m.broken || m.all.IsValid() {
		return
	}
	check := m.check
	s := &search{check: check, limit: 100}
	xs := []*subject{m.x}
	if m.tuple != nil {
		xs = m.tuple
	}
	typs := make([]Type, len(xs))
	for i, x := range xs {
		typs[i] = x.typ()
		if x.enum != nil {
			s.limit = max(s.limit, len(x.enum.variants))
		}
	}
	rows := make([][]*values, len(m.seen))
	for i, v := range m.seen {
		rows[i] = []*values{v}
		if m.tuple != nil {
			rows[i] = v.data
		}
	}
	found := s.missing(rows, typs, true)
	at := posSpan{e.Match, e.Match, e.X.End()}
	if s.steps > maxSteps {
		check.errorf(at, NonExhaustiveMatch, "match has too many combinations of patterns to know whether it is exhaustive: add an arm for any other value, _")
		return
	}
	if found == nil {
		return
	}
	if enum := m.x.enum; enum != nil && enum.flag {
		if check.Missing != nil {
			check.Missing[e] = []MissingPattern{{anyValue}}
		}
		check.errorf(at, NonExhaustiveMatch, "match is not exhaustive: missing _, since a value of %s can have several flags", enum.obj.name)
		return
	}
	var missing []string
	var patterns []MissingPattern
	seen := make(map[string]bool)
	for _, row := range found {
		v := row[0]
		if m.tuple != nil {
			v = &values{kind: TuplePattern, data: row}
		}
		p := check.nameable(v)
		var tuple []ast.Expr
		for _, x := range m.tuple {
			tuple = append(tuple, x.expr)
		}
		absent := absentText(p.absent(tuple))
		if text := p.pattern(true, nil) + absent; seen[text] {
			continue // the same variants, which have no name here
		} else {
			seen[text] = true
		}
		name := check.sprintf("%s", p) + absent
		for _, g := range m.guarded {
			if (m.x.enum != nil || m.tuple != nil || v.data != nil || v.kind == ListPattern) && !g.any() && g.have(v) {
				name += " (without a guard)"
				break
			}
		}
		missing = append(missing, name)
		patterns = addMissing(patterns, p)
	}
	if s.more {
		missing = append(missing, "...")
	}
	if check.Missing != nil {
		check.Missing[e] = patterns
	}
	check.errorf(at, NonExhaustiveMatch, "match is not exhaustive: missing %s%s", strings.Join(missing, ", "), m.flagReason(xs, found))
}

// flagReason returns why a pattern of a match on several values is missing, if it is
// because a value of an enum of flags can have several: some arms have its variants,
// and what is missing has any value there.
func (m *matcher) flagReason(xs []*subject, found [][]*values) string {
	if m.tuple == nil {
		return ""
	}
	for i, x := range xs {
		if x.enum == nil || !x.enum.flag {
			continue
		}
		tested := slices.ContainsFunc(m.seen, func(v *values) bool { return i < len(v.data) && !v.data[i].any() })
		lacks := slices.ContainsFunc(found, func(row []*values) bool { return row[i].any() })
		if tested && lacks {
			return m.check.sprintf(", since a value of %s can have several flags", x.enum.obj.name)
		}
	}
	return ""
}

// A search looks for the values that no pattern has.
type search struct {
	check *Checker
	steps int
	limit int  // how many to look for
	more  bool // there can be others
}

// maxSteps is how many steps a search can have. Each one is a type and some rows
// of patterns.
const maxSteps = 100_000

// missing returns the values that no row has. Each row has the values for each one
// of the types typs, and so do those that it returns, with the variants that are
// missing one by one, also if nothing tells them from each other, if all is set.
func (s *search) missing(rows [][]*values, typs []Type, all bool) [][]*values {
	if len(typs) == 0 {
		if len(rows) > 0 {
			return nil
		}
		return [][]*values{nil}
	}
	if s.steps++; s.steps > maxSteps {
		return nil
	}
	if len(rows) == 0 && !all {
		return [][]*values{slices.Repeat([]*values{anyValue}, len(typs))}
	}
	for _, row := range rows {
		if !slices.ContainsFunc(row, func(v *values) bool { return !v.any() }) {
			return nil
		}
		all = all || !row[0].any()
	}
	var options []*values
	if all {
		options = s.options(typs[0], rows)
	}
	if options == nil {
		options = []*values{anyValue}
	}
	var found [][]*values
	for _, v := range options {
		fields := s.fields(v, typs[0])
		var rest [][]*values
		part := false
		for _, row := range rows {
			data := row[0].data
			switch {
			case row[0].any():
				data = nil
			case v.kind == ListPattern:
				elements, ok := row[0].elements(v)
				if !ok {
					continue
				}
				data = elements
			case !row[0].same(v):
				continue
			}
			next := make([]*values, 0, len(fields)+len(row)-1)
			for i := range fields {
				if data != nil {
					part = part || !data[i].any()
					next = append(next, data[i])
				} else {
					next = append(next, anyValue)
				}
			}
			rest = append(rest, append(next, row[1:]...))
		}
		for _, row := range s.missing(rest, append(fields, typs[1:]...), false) {
			if len(found) == s.limit {
				s.more = true
				return found
			}
			w := *v
			w.part = part
			if len(fields) > 0 {
				w.data = row[:len(fields):len(fields)]
			}
			w.tidy()
			found = append(found, append([]*values{&w}, row[len(fields):]...))
		}
	}
	return found
}

// fields returns the types of the data of v, one of the options of the type typ.
func (s *search) fields(v *values, typ Type) []Type {
	var vars []*Var
	switch v.kind {
	case VariantPattern:
		vars = s.check.variantFields(v.variant, typ)
	case StructPattern:
		vars = typ.Underlying().(*Struct).fields
	case PointerPattern:
		return []Type{typ.Underlying().(*Pointer).base}
	case PresentPattern:
		return []Type{optionalValue(typ)}
	case ListPattern:
		var elem Type
		switch u, _ := commonUnder(typ, nil); u := u.(type) {
		case *Slice:
			elem = u.elem
		case *Array:
			elem = u.elem
		}
		return slices.Repeat([]Type{elem}, len(v.data))
	}
	var typs []Type
	for _, f := range vars {
		typs = append(typs, f.typ)
	}
	return typs
}

// options returns all the values of the type typ, with any data, or nil if that
// is not possible: if it is not an enum or a boolean, or it is one of flags, whose
// values can have several. Those of a slice, an array, a struct or a pointer are the ones that
// some of the rows, whose first values are of that type, tell from each other.
func (s *search) options(typ Type, rows [][]*values) []*values {
	var fields *values
	for _, row := range rows {
		switch v := row[0]; v.kind {
		case ListPattern:
			return lists(rows)
		case PresentPattern:
			return []*values{{kind: AbsentPattern}, {kind: PresentPattern, data: []*values{anyValue}}}
		case PointerPattern:
			return []*values{{kind: ValuePattern, isNil: true}, {kind: PointerPattern, obj: v.obj, data: []*values{anyValue}}}
		case StructPattern:
			if fields == nil {
				fields = &values{kind: StructPattern, typ: typ}
			}
			if fields.obj == nil {
				fields.obj = v.obj
			}
		}
	}
	if fields != nil {
		return []*values{fields}
	}
	if enum := EnumOf(typ); enum != nil {
		if enum.flag {
			return nil
		}
		list := make([]*values, 0, len(enum.variants))
		for _, v := range enum.variants {
			c, _ := v.obj.(*Const)
			if c == nil {
				list = append(list, &values{kind: VariantPattern, variant: v})
				continue
			}
			s.check.objDecl(c)
			if c.val.Kind() != constant.Unknown {
				list = append(list, constValues(nil, v, c.typ, c.val))
			}
		}
		return list
	}
	if isBoolean(typ) && !isTypeParam(typ) {
		return []*values{
			constValues(nil, nil, typ, constant.MakeBool(true)),
			constValues(nil, nil, typ, constant.MakeBool(false)),
		}
	}
	return nil
}

// matchExpr type-checks a match expression that is used as a value.
func (check *Checker) matchExpr(T *target, x *operand, e *ast.MatchExpr) {
	isBranch := check.branchExpr == e
	var values []*operand
	valid := true
	check.match(e, func(arm *ast.Arm) {
		if s := arm.Stmt(); s != nil {
			check.stmt(0, s)
			check.error(s, InvalidMatchArm, "a statement gives no value to the match expression: write a block that returns it, as in { n++; return n }")
			valid = false
			return
		}
		if arm.Body != nil {
			list, ok := check.armBlock(T, arm.Body)
			values = append(values, list...)
			valid = valid && ok
			return
		}
		v := new(operand)
		if check.branch(T, v, arm.X, branchOf{expr: e}) {
			check.recordTerminating(arm)
			return
		}
		valid = valid && v.isValid()
		values = append(values, v)
	})
	if values == nil && valid && len(e.Arms) > 0 {
		check.noValue(x, e, isBranch, InvalidMatchArm, "the match expression has no value: none of its arms has one")
	} else {
		check.branches(x, e, values)
	}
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
	around, hasLabel, using := check.arm, check.hasLabel, check.using
	defer func() { check.arm, check.hasLabel, check.using = around, hasLabel, using }()
	check.arm, check.hasLabel, check.using = b, false, nil

	check.stmt(isBody, body)
	if check.hasLabel {
		check.labels(body)
	}
	if body.Rbrace.IsValid() && !check.isTerminating(body, "") {
		check.error(atPos(body.Rbrace), MissingReturn, "missing return")
		b.failed = true
	}
	if check.sig == nil && around == nil {
		check.armScopes = append(check.armScopes, check.scope)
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
		if r := check.lambdaResults[check.sig]; r != nil && r.each != nil {
			r.failed = true // it may be what somebody wanted to return for the element
		}
		return
	}
	first := len(check.openExprList)
	v := new(operand)
	check.rawExpr(b.target, v, s.Results[0], nil, false)
	check.exclude(v, 1<<novalue|1<<builtin|1<<typexpr)
	check.singleValue(v)
	b.failed = b.failed || !v.isValid()
	b.values = append(b.values, v)
	if check.returned == nil {
		check.returned = make(map[ast.Expr]bool)
	}
	check.returned[v.expr] = true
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

// recordTerminating records that n, an arm of match or the block of an if statement
// whose condition has "is", is a terminating statement.
func (check *Checker) recordTerminating(n ast.Node) {
	if check.Terminating != nil {
		check.Terminating[n] = true
	}
}

// recordMatch records whether the match expression e is a statement.
func (check *Checker) recordMatch(e *ast.MatchExpr, stmt bool) {
	if check.Matches != nil {
		check.Matches[e] = stmt
	}
}

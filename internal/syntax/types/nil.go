package types

import (
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the operators for values that can be nil: ?. and ??.

// nilSafe type-checks x, the value before a "?.", which is not a call that
// returns an error: if it is nil, the rest of the chain of e is skipped.
func (check *Checker) nilSafe(x *operand, e *ast.TryExpr) {
	check.exclude(x, 1<<novalue|1<<builtin|1<<typexpr)
	check.singleValue(x)
	check.settle(x)
	if !x.isValid() {
		return
	}
	switch {
	case !isValid(x.typ()):
		x.invalidate() // an error was reported, or will be
		return
	case x.isNil():
		check.error(x, UntypedNilUse, "cannot use ?. on nil")
		check.nilOpenExpr(x)
		x.invalidate()
		return
	case !hasNil(x.typ()):
		if _, ok := ast.Unparen(e.X).(*ast.CallExpr); ok {
			check.errorf(x, InvalidCall, "cannot use ? on %s: its last result is not error, and it is never nil", x)
		} else {
			check.errorf(x, InvalidCall, "cannot use ?. on a value that is never nil: %s", x)
		}
		x.invalidate()
		return
	}
	x.mode_ = value // the rest has a copy of it
	if check.skipping == nil {
		check.skipping = make(map[*ast.TryExpr]bool)
	}
	check.skipping[e] = true
	if check.chains == nil {
		check.chains = make(map[ast.Expr]bool)
	}
	check.chains[e.Chain] = true
	if check.Chains != nil && !slices.Contains(check.Chains[e.Chain], e) { // some expressions are checked twice
		check.Chains[e.Chain] = append(check.Chains[e.Chain], e)
	}
}

// endChain makes x, the value of an operand with a "?.", the one that it has
// together with the zero value for when the rest was skipped: it is not a
// variable.
func (check *Checker) endChain(x *operand) {
	check.hasCallOrRecv = true // so that it is not a constant, as in len(x?.array)
	if x.isValid() && x.mode() != novalue {
		x.mode_ = value
	}
}

// coalesceExpr type-checks a ?? b. The value has the type of a if b can be
// assigned to it. Otherwise, it has the one of what a points to, if b can be
// assigned to that, or the type of b.
func (check *Checker) coalesceExpr(x *operand, e *ast.CoalesceExpr) {
	check.letAbsent(e.X, true)
	check.rawExpr(nil, x, e.X, nil, false)
	inMap := x.mode() == mapindex
	check.exclude(x, 1<<novalue|1<<builtin|1<<typexpr)
	if _, ok := ast.Unparen(e.X).(*ast.GoExpr); ok && x.isValid() {
		check.error(x, InvalidCall, "the left of ?? cannot be go (...): put its results in variables")
		x.invalidate()
	} else if _, ok := ast.Unparen(e.X).(*ast.GoForExpr); ok && x.isValid() {
		check.error(x, InvalidCall, "the left of ?? cannot be go for: put its value in a variable")
		x.invalidate()
	}
	canFail := check.fallible(x)
	check.singleValue(x)
	check.settle(x)
	if x.isValid() && !isValid(x.typ()) {
		x.invalidate() // an error was reported, or will be
	}
	if x.isValid() && !canFail && !check.canBeMissing(x, e.X, inMap, "??") {
		x.invalidate()
	}

	var y operand
	var T *target
	if x.isValid() {
		typ := x.typ()
		if p, _ := typ.Underlying().(*Pointer); p != nil {
			typ = p.base // there are no functions of type typ
		}
		T = newTarget(typ, "the right of ??")
	}
	leaves := check.branch(T, &y, e.Y, branchOf{typ: x.typ()})
	check.hasCallOrRecv = true // it is never a constant
	if !x.isValid() {
		check.skipOpenExpr(&y)
		return
	}
	if leaves { // the value is always that of a
		x.mode_ = value
		return
	}
	if y.isValid() {
		typ := check.coalesceType(x, &y)
		if info := check.openExprOf(y.expr); typ == nil && check.hasNoType(&y) && info.hasBranches() {
			x.invalidate()
			return // the error is that of its branches
		}
		if typ == nil {
			advice := ""
			if check.canReturn() {
				advice = check.adviceFor(&y)
			}
			err := check.newError(MismatchedTypes)
			err.addf(e, "the sides of ?? have different types: %s and %s%s", x.typ(), check.kindOfBranch(&y), advice)
			err.report()
			check.skipOpenExpr(&y)
			x.invalidate()
			return
		}
		check.assignment(&y, typ, "the right of ??")
		x.typ_ = typ
	} else if p, _ := x.typ().Underlying().(*Pointer); p != nil {
		x.invalidate() // the right says if it is the pointer, and there is an error in it
		return
	}
	x.mode_ = value
}

// fallible leaves in x, the left of a "??", the value of a call that says whether it has
// one, and reports whether x was such a call: see Fallible.
func (check *Checker) fallible(x *operand) bool {
	if !x.isValid() {
		return false
	}
	t, ok := x.typ().(*Tuple)
	if !ok {
		return false
	}
	value, _ := Fallible(t)
	if value == nil {
		check.errorf(x, TooManyValues, "the left of ?? can be one value, or one and an error or a bool, but not %s", x)
		x.invalidate()
		return false
	}
	x.typ_ = value
	return true
}

// Fallible returns the types of the two results of a call that says with the last one, an
// error or a bool, whether the first one is there, if t is the type of both. Otherwise it
// returns nil.
func Fallible(t Type) (value, last Type) {
	if t, ok := t.(*Tuple); ok && t.Len() == 2 {
		if last := t.vars[1].typ; isError(last) || isBoolean(last) {
			return t.vars[0].typ, last
		}
	}
	return nil, nil
}

// coalesceAssign checks a ??= b, which assigns b to a if a is missing, as for a "??".
func (check *Checker) coalesceAssign(s *ast.AssignStmt) {
	if len(s.Lhs) != 1 || len(s.Rhs) != 1 {
		check.error(inNode(s, s.TokPos), MultiValAssignOp, "assignment operation ??= requires single-valued expressions")
		check.use(s.Lhs...)
		check.use(s.Rhs...)
		return
	}
	lhs, rhs := s.Lhs[0], s.Rhs[0]
	typ := check.lhsVar(lhs)
	if !isValid(typ) {
		check.use(rhs)
		return
	}
	var x operand
	check.letAbsent(lhs, true)
	check.rawExpr(nil, &x, lhs, nil, false) // it is a use too, as in +=
	inMap := x.mode() == mapindex
	check.exclude(&x, 1<<novalue|1<<builtin|1<<typexpr)
	if !x.isValid() || !check.canBeMissing(&x, lhs, inMap, "??=") {
		check.use(rhs)
		return
	}

	var y operand
	if check.branch(newTarget(typ, "the right of ??="), &y, rhs, branchOf{typ: typ}) {
		return
	}
	p, _ := typ.Underlying().(*Pointer)
	if p != nil && y.isValid() && isValid(y.typ()) && !check.canAssign(&y, typ) && check.canAssign(&y, p.base) && check.fits(&y, p.base) {
		// With "??", it would be the value that the left points to.
		advice := "&v, where v is a variable that has it"
		if check.allowVersion(go1_26) {
			advice = check.sprintf("new(%s)", rhs)
			if !Identical(Default(y.typ()), p.base) {
				advice = check.sprintf("new(%s(%s))", p.base, rhs)
			}
		}
		check.errorf(&y, IncompatibleAssign, "cannot use %s as %s value in assignment: the right of ??= has the type of the left (write %s)", &y, typ, advice)
		check.skipOpenExpr(&y)
		return
	}
	check.assignVar(lhs, nil, &y, "assignment")
}

// fits reports whether the type T has the value of x, if it is a constant.
func (check *Checker) fits(x *operand, T Type) bool {
	b, ok := T.Underlying().(*Basic)
	return x.mode() != constant_ || !ok || representableConst(x.val, check, b, nil)
}

// canBeMissing reports whether x, the value of e, which is the left of op, can be missing,
// so that there is a reason for the right. If not, it reports the error.
func (check *Checker) canBeMissing(x *operand, e ast.Expr, inMap bool, op string) bool {
	left := ast.Unparen(e)
	if _, ok := left.(*ast.TypeAssertExpr); ok && !check.chains[left] {
		check.errorf(x, InvalidCall, "the left of %s cannot be a type assertion, which panics if the value has another type: %s", op, x)
		return false
	}
	try, _ := left.(*ast.TryExpr)
	switch {
	case check.isOptional(left):
		return check.onlyAbsent(x, left, op)
	case x.isNil():
		check.errorf(x, UntypedNilUse, "the left of %s is nil", op)
		check.nilOpenExpr(x)
	case inMap, check.chains[left], hasNil(x.typ()):
		return true
	case try != nil && !check.givesEnum(try.X): // the right of ?? is not for an enum of errors
		check.errorf(x, InvalidCall, "the left of %s is never missing: %s (the ? returns the error: without it, there is the right of ?? for an error)", op, x)
	case allBasic(x.typ(), IsConstType):
		check.errorf(x, InvalidCall, "the left of %s is never missing: %s (for a zero value, there is cmp.Or)", op, x)
	default:
		check.errorf(x, InvalidCall, "the left of %s is never missing: %s", op, x)
	}
	return false
}

// givesEnum reports whether the last value of e, which was type-checked, is of an enum of errors.
func (check *Checker) givesEnum(e ast.Expr) bool {
	t := check.Types[e].Type
	if results, ok := t.(*Tuple); ok && results.Len() > 0 {
		t = results.vars[results.Len()-1].typ
	}
	return IsErrorEnum(t)
}

// coalesceType returns the type of x ?? y, or nil if there is none.
func (check *Checker) coalesceType(x, y *operand) Type {
	values := []*operand{y}
	if info := check.openExprOf(y.expr); info != nil && info.hasBranches() {
		values = info.leaves(check, nil)
	}
	if check.canAssignAll(values, x.typ()) {
		return x.typ()
	}
	if p, _ := x.typ().Underlying().(*Pointer); p != nil && check.canAssignAll(values, p.base) {
		return p.base
	}
	if isValid(y.typ()) && isTyped(y.typ()) && check.canAssign(x, y.typ()) {
		return y.typ()
	}
	return nil
}

// Dereferences reports whether x ?? y, of type typ where x has type left, is what
// x points to.
func Dereferences(left, typ Type) bool {
	p, _ := left.Underlying().(*Pointer)
	return p != nil && !Identical(left, typ) && Identical(p.base, typ)
}

// isPropagated reports whether the "?" after a call is for its error: x is the
// value of the call. If that is only an enum of errors, a "?." is for a nil one.
func isPropagated(x *operand, kind exprKind) bool {
	if !x.isValid() || kind == conversion || x.mode() == novalue {
		return false
	}
	typ := x.typ()
	if t, ok := typ.(*Tuple); ok {
		if t.Len() == 0 {
			return false
		}
		return endsInError(t.vars[t.Len()-1].typ)
	}
	return isError(typ)
}

// HasNil reports whether a value of type t can be nil.
func HasNil(t Type) bool { return hasNil(t) }

// IsMap reports whether an index of a value of type t is a key of a map.
func IsMap(t Type) bool {
	u, _ := commonUnder(t, nil)
	_, ok := u.(*Map)
	return ok
}

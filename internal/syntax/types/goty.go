package types

import (
	"go/token"
	"slices"

	"goty/internal/syntax/ast"
	. "goty/internal/syntax/types/errors"
)

// This file type-checks goty's own syntax.

// An ifInfo is what the checker knows of an if expression.
//
// Where the expression is assigned to a variable of a known type, as defined
// by the assignment method, each branch is assigned to that type, which is
// also the type of the expression:
//
//	var err error = if ok { nil } else { &MyError{} }
//
// Anywhere else the branches decide: see commonType. Which case it is, the
// checker learns only after it has looked at the branches. So it remembers
// them, and by the end of the package, it gives the expressions nobody has
// assigned the type of their branches (see finishIfExprs).
type ifInfo struct {
	expr   *ast.IfExpr
	values [2]*operand // of the two branches; the second one can be an if expression
	typ    Type        // the type the branches decide; nil if they do not agree
	done   bool        // the expression has its final type
}

// ifExpr type-checks an if expression. If its branches do not agree on a type,
// x gets an invalid type, which other parts of the checker do not complain of.
func (check *Checker) ifExpr(T *target, x *operand, e *ast.IfExpr) {
	check.openScope(e, "if")
	defer check.closeScope()

	if e.Init != nil {
		check.simpleStmt(e.Init)
	}
	var cond operand
	check.expr(nil, &cond, e.Cond)
	if cond.isValid() && isValid(cond.typ()) && !allBoolean(cond.typ()) {
		check.error(e.Cond, InvalidCond, "non-boolean condition in if expression")
	}

	info := &ifInfo{expr: e}
	other := e.Else
	if b, ok := other.(*ast.Branch); ok {
		other = b.X
	}
	for i, branch := range []ast.Expr{e.Then.X, other} {
		v := new(operand)
		check.expr(T, v, branch)
		info.values[i] = v
	}

	x.expr = e
	if !info.values[0].isValid() && !info.values[1].isValid() {
		return // x is invalid
	}
	x.mode_ = value
	x.val = nil
	// If an error was reported for one branch, this goes on with the other.
	info.typ = check.commonType(info.leaves(check, nil))
	x.typ_ = info.typ
	if info.typ == nil {
		x.typ_ = Typ[Invalid]
		check.undecidedIfExpr = true
	}
	if check.ifExprs == nil {
		check.ifExprs = make(map[*ast.IfExpr]*ifInfo)
	}
	check.ifExprs[e] = info
	check.ifExprList = append(check.ifExprList, info)
}

// ifInfoOf returns the information on e, which may have parentheses, if it is
// an if expression with a valid branch.
func (check *Checker) ifInfoOf(e ast.Expr) *ifInfo {
	if e, ok := ast.Unparen(e).(*ast.IfExpr); ok {
		return check.ifExprs[e]
	}
	return nil
}

// leaves appends to list the values that the expression can give, with those
// of the if expressions in its branches, and without those for which an error
// was reported.
func (info *ifInfo) leaves(check *Checker, list []*operand) []*operand {
	for _, v := range info.values {
		if inner := check.ifInfoOf(v.expr); inner != nil {
			list = inner.leaves(check, list)
		} else if v.isValid() && isValid(v.typ()) {
			list = append(list, v)
		}
	}
	return list
}

// commonType returns the type that the values of the branches of an
// expression give it: the first of their types that all of them can be
// assigned to, which is the one they have, or one such as an interface. If all
// the values are untyped, it is an untyped type, as in an operation between
// them. It returns nil if there is none.
func (check *Checker) commonType(values []*operand) Type {
	var types []Type
	for _, v := range values {
		if isTyped(v.typ()) && !slices.ContainsFunc(types, func(t Type) bool { return Identical(t, v.typ()) }) {
			types = append(types, v.typ())
		}
	}
	for _, typ := range types {
		if check.canAssignAll(values, typ) {
			return typ
		}
	}
	if types != nil {
		return nil
	}
	var typ Type
	for _, v := range values {
		if typ == nil {
			typ = v.typ()
		} else if typ = maxType(typ, v.typ()); typ == nil {
			return nil
		}
	}
	return typ
}

// canAssignAll reports whether all the values can be assigned to a variable of
// type T.
func (check *Checker) canAssignAll(values []*operand, T Type) bool {
	for _, v := range values {
		if !check.canAssign(v, T) {
			return false
		}
	}
	return true
}

// canAssign reports whether v can be assigned to a variable of type T.
func (check *Checker) canAssign(v *operand, T Type) bool {
	w := *v
	if isUntyped(w.typ()) {
		// A constant too large for T gets a better error when it is assigned.
		_, _, code := check.implicitTypeAndValue(&w, T)
		return code == 0 || code == TruncatedFloat || code == NumericOverflow
	}
	ok, _ := w.assignableTo(check, T, nil)
	return ok
}

// assignBranches assigns the branches of x, the value of the if expression of
// info, to a variable of type T: see assignment.
func (check *Checker) assignBranches(x *operand, info *ifInfo, T Type, context string) {
	if !isValid(T) {
		x.invalidate()
		return // an error was reported, or will be if the branches do not agree
	}
	info.done = true
	ok := true
	for _, v := range info.values {
		w := *v
		check.assignment(&w, T, context)
		ok = ok && w.isValid()
	}
	if !ok {
		x.invalidate()
		return
	}
	x.mode_ = value
	x.typ_ = T
	x.val = nil
	check.recordIfExpr(x.expr, T)
	check.recordIfExpr(info.expr, T)
}

// convertBranches checks the conversion to type T of x, the value of the if
// expression of info, if its branches can be assigned to T, and reports
// whether it has. They are then the ones that get converted, so that the nil in
//
//	error(if ok { nil } else { &MyError{} })
//
// is a nil error. Otherwise, the conversion is that of a value of the type of
// the if expression.
func (check *Checker) convertBranches(x *operand, info *ifInfo, T Type) bool {
	if !x.isValid() {
		return false
	}
	if isValid(T) && check.canAssignAll(info.leaves(check, nil), T) {
		check.assignBranches(x, info, T, "conversion")
		return true
	}
	if isUntyped(x.typ()) {
		check.assignment(x, nil, "conversion")
	}
	return !x.isValid()
}

// recordIfExpr records the final type of e, an if expression that may have
// parentheses.
func (check *Checker) recordIfExpr(e ast.Expr, typ Type) {
	for {
		delete(check.untyped, e)
		check.recordTypeAndValue(e, value, typ, nil)
		p, ok := e.(*ast.ParenExpr)
		if !ok {
			return
		}
		e = p.X
	}
}

// updateIfExprType updates the type of the branches of x, an if expression of
// untyped branches: see updateExprType.
func (check *Checker) updateIfExprType(x *ast.IfExpr, typ Type, final bool) {
	info := check.ifExprs[x]
	if info == nil {
		return
	}
	if isTyped(typ) {
		info.done = true
	}
	for _, v := range info.values {
		check.updateExprType(v.expr, typ, final)
	}
}

// finishIfExprs checks the branches of the if expressions that were not
// assigned to a variable of a known type, and reports those whose branches do
// not agree on a type.
func (check *Checker) finishIfExprs() {
	// An if expression comes after the ones in its branches.
	for i := len(check.ifExprList) - 1; i >= 0; i-- {
		info := check.ifExprList[i]
		switch {
		case info.done:
		case info.typ == nil:
			info.markDone(check)
			check.mismatchedBranches(info)
		case isUntyped(info.typ):
			// Nothing gave the expression a type, as in s << if c { 1 } else { 2 }.
			x := operand{mode_: value, expr: info.expr, typ_: info.typ}
			check.assignment(&x, nil, "if expression")
			info.markDone(check)
		default:
			x := operand{mode_: value, expr: info.expr, typ_: info.typ}
			check.assignBranches(&x, info, info.typ, "if expression")
		}
	}
	check.processDelayed(0)
	check.ifExprs = nil
	check.ifExprList = nil
}

// nilIfExpr is called when an error is reported for x because it is an untyped
// nil.
func (check *Checker) nilIfExpr(x *operand) {
	if info := check.ifInfoOf(x.expr); info != nil {
		info.markDone(check)
	}
}

// markDone marks the expression and the if expressions in its branches as done.
func (info *ifInfo) markDone(check *Checker) {
	info.done = true
	for _, v := range info.values {
		if inner := check.ifInfoOf(v.expr); inner != nil {
			inner.markDone(check)
		}
	}
}

// mismatchedBranches reports that the branches of an if expression have
// different types.
func (check *Checker) mismatchedBranches(info *ifInfo) {
	values := info.leaves(check, nil)
	first := values[0]
	other := first
	for _, v := range values[1:] {
		if check.commonType([]*operand{first, v}) == nil {
			other = v
			break
		}
	}
	err := check.newError(MismatchedTypes)
	err.addf(info.expr, "the branches of the if expression have different types: %s and %s", check.kindOfBranch(first), check.kindOfBranch(other))
	err.report()
}

func (check *Checker) kindOfBranch(v *operand) string {
	if v.isNil() {
		return "nil"
	}
	return check.sprintf("%s", v.typ())
}

// UseCgo makes the type checker look for what C.x means in the declarations
// that cgo writes to the file _cgo_gotypes.go, which has to be one of those of
// the package.
func (conf *Config) UseCgo() { conf.go115UsesCgo = true }

// CgoPrefixes are the prefixes of the names there.
func CgoPrefixes() []string { return cgoPrefixes[:] }

// Code returns the name of the kind of error, as in the package errors.
func (err Error) Code() string { return err.go116code.String() }

// Start and End return the limits of the code that the error is about.
func (err Error) Start() token.Pos { return err.go116start }
func (err Error) End() token.Pos   { return err.go116end }

package types

import (
	"go/constant"
	"go/token"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks goty's own syntax.

// An openExpr is what the checker knows of an expression whose type depends on
// where it is.
//
// The main ones are if and match expressions. Where one is assigned to a
// variable of a known type, as defined by the assignment method, each branch is
// assigned to that type, which is also the type of the expression:
//
//	var err error = if ok { nil } else { &MyError{} }
//
// Anywhere else the branches decide: see commonType. The arms of a match
// expression are its branches.
//
// The other ones are lambdas, see lambda.go, and the variants of a generic enum,
// if the code does not say its type arguments. A variant has the type of the
// variable, if it is an instance of the enum, or that which the data of the
// variant give it:
//
//	var o Option[float64] = Option.Some(1)
//	o := Option.Some(1) // an Option[int]
//
// Which case it is, the checker learns only after it has looked at the branches
// or the data. So it remembers them, and by the end of the package, it gives
// the expressions nobody has assigned the type that they have by themselves
// (see finishOpenExprs).
type openExpr struct {
	expr    ast.Expr
	variant *Variant   // if it is one, or nil
	lambda  *lambda    // if it is one, or nil; with neither, it is an if or match expression
	values  []*operand // of the branches, or the data of the variant
	typ     Type       // the type the values decide, or nil; the final one when done
	done    bool       // the expression has its final type

	result Type // the errorResult of the function around
}

// addOpenExpr makes x the value of the expression of info. If that has no type
// yet, x gets an invalid type, which other parts of the checker do not complain
// of.
func (check *Checker) addOpenExpr(x *operand, info *openExpr) {
	info.result = check.errorResult()
	x.expr = info.expr
	x.mode_ = value
	x.val = nil
	x.typ_ = info.typ
	if info.typ == nil {
		x.typ_ = Typ[Invalid]
		check.undecided = true
	}
	if check.openExprs == nil {
		check.openExprs = make(map[ast.Expr]*openExpr)
	}
	check.openExprs[info.expr] = info
	check.openExprList = append(check.openExprList, info)
}

// hasBranches reports whether it is an if or match expression.
func (info *openExpr) hasBranches() bool { return info.variant == nil && info.lambda == nil }

// openExprOf returns the information on e, which may have parentheses, if it
// is an expression whose type depends on where it is.
func (check *Checker) openExprOf(e ast.Expr) *openExpr {
	if check.openExprs == nil {
		return nil
	}
	return check.openExprs[ast.Unparen(e)]
}

// ifExpr type-checks an if expression.
func (check *Checker) ifExpr(T *target, x *operand, e *ast.IfExpr) {
	isBranch := check.branchExpr == e
	check.openScope(e, "if")
	defer check.closeScope()

	if e.Init != nil {
		check.simpleStmt(e.Init)
	}
	var cond operand
	scope := check.scope
	check.condition(&cond, e.Cond)
	if cond.isValid() && isValid(cond.typ()) && !allBoolean(cond.typ()) {
		check.error(e.Cond, InvalidCond, "non-boolean condition in if expression")
	}

	other := e.Else
	if b, ok := other.(*ast.Branch); ok {
		other = b.X
	}
	var values []*operand
	for _, branch := range []ast.Expr{e.Then.X, other} {
		v := new(operand)
		if !check.branch(T, v, branch, branchOf{expr: e}) {
			values = append(values, v)
		}
		check.closeScopes(scope, e.Then.End()) // those of the condition
	}
	if values == nil {
		check.noValue(x, e, isBranch, TooManyValues, "the if expression has no value: none of its branches has one")
		return
	}
	check.branches(x, e, values)
}

// branches makes x the value of e, an if or match expression whose branches
// have the given values.
func (check *Checker) branches(x *operand, e ast.Expr, values []*operand) {
	info := &openExpr{expr: e, values: values}
	x.expr = e
	leaves := info.leaves(check, nil)
	if len(leaves) == 0 {
		x.invalidate()
		return
	}
	// If an error was reported for one branch, this goes on with the others.
	info.typ = check.commonType(leaves)
	check.addOpenExpr(x, info)
}

// leaves appends to list the values that the expression can give, with those
// of the if and match expressions in its branches, and without those for which
// an error was reported.
func (info *openExpr) leaves(check *Checker, list []*operand) []*operand {
	for _, v := range info.values {
		switch inner := check.openExprOf(v.expr); {
		case inner != nil && inner.hasBranches():
			list = inner.leaves(check, list)
		case v.isValid() && (inner != nil || isValid(v.typ())):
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
		if isValid(v.typ()) && isTyped(v.typ()) && !slices.ContainsFunc(types, func(t Type) bool { return Identical(t, v.typ()) }) {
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
		if !isValid(v.typ()) {
			return nil
		}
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
	if info := check.openExprOf(v.expr); info != nil && info.variant != nil && !info.done && EnumOf(T) == info.variant.enum {
		return true // if its data cannot, that is a better error
	} else if info != nil && info.lambda != nil && !info.done {
		sig := signatureOf(T)
		return sig != nil && sig.params.Len() == len(info.lambda.params)
	}
	w := *v
	if !isValid(w.typ()) {
		return false
	}
	if isUntyped(w.typ()) {
		// A constant too large for T gets a better error when it is assigned.
		_, _, code := check.implicitTypeAndValue(&w, T)
		return code == 0 || code == TruncatedFloat || code == NumericOverflow
	}
	ok, _ := w.assignableTo(check, T, nil)
	return ok
}

// assignBranches assigns the branches of x, the value of the if or match
// expression of info, to a variable of type T: see assignment.
func (check *Checker) assignBranches(x *operand, info *openExpr, T Type, context string) {
	if !isValid(T) {
		x.invalidate()
		return // an error was reported, or will be if the branches do not agree
	}
	info.done = true
	info.typ = T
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
	check.recordOpenExpr(x.expr, T)
	check.recordOpenExpr(info.expr, T)
}

// convertOpenExpr checks the conversion to type T of x, the value of the
// expression of info, if its type depends on T, and reports whether it has.
//
// Such are an if or match expression if its branches can be assigned to T, so
// that they are the ones that get converted and the nil in
//
//	error(if ok { nil } else { &MyError{} })
//
// is a nil error, and a variant if T is an instance of its enum. Otherwise, the
// conversion is that of a value of the type that the expression has by itself.
func (check *Checker) convertOpenExpr(x *operand, info *openExpr, T Type) bool {
	if !x.isValid() {
		return false
	}
	if info.lambda != nil {
		check.decideLambda(x, info, T, nil)
		return !x.isValid()
	}
	if info.variant != nil {
		check.decideVariant(x, info, T)
		return !x.isValid()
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

// compareOpenExpr gives x, if it is a variant of a generic enum, the type of y,
// the value it is compared with.
func (check *Checker) compareOpenExpr(x, y *operand) {
	if !x.isValid() || !y.isValid() {
		return
	}
	if info := check.openExprOf(x.expr); info != nil && info.variant != nil && EnumOf(y.typ()) == info.variant.enum {
		check.decideVariant(x, info, y.typ())
	}
}

// hasNoType reports whether x is an expression without a type until it is
// assigned.
func (check *Checker) hasNoType(x *operand) bool {
	return check.undecided && !isValid(x.typ()) && check.openExprOf(x.expr) != nil
}

// skipOpenExpr is called when x is assigned to a variable whose type has an
// error.
func (check *Checker) skipOpenExpr(x *operand) {
	info := check.openExprOf(x.expr)
	switch {
	case info == nil || info.done:
	case info.lambda != nil:
		v := *x
		check.decideLambda(&v, info, Typ[Invalid], nil)
	case info.variant != nil:
		info.done = info.typ == nil
	default:
		for _, v := range info.values {
			check.skipOpenExpr(v)
		}
	}
}

// recordOpenExpr records the final type of e, an expression that may have
// parentheses.
func (check *Checker) recordOpenExpr(e ast.Expr, typ Type) {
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

// updateBranches updates the type of the branches of x, an if or match
// expression of untyped branches: see updateExprType.
func (check *Checker) updateBranches(x ast.Expr, typ Type, final bool) {
	info := check.openExprOf(x)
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

// finishOpenExprs gives their type to the expressions that were not assigned
// to a variable of a known type, and reports those that do not have any.
func (check *Checker) finishOpenExprs() {
	// An expression comes after the ones in its branches or its data.
	for i := len(check.openExprList) - 1; i >= 0; i-- {
		info := check.openExprList[i]
		x := operand{mode_: value, expr: info.expr, typ_: info.typ}
		switch {
		case info.done:
		case info.lambda != nil: // in an expression with an error
			check.decideLambda(&x, info, Typ[Invalid], nil)
		case info.variant != nil:
			check.decideVariant(&x, info, nil)
		case info.typ == nil:
			info.markDone(check)
			check.mismatchedBranches(info)
		case isUntyped(info.typ):
			// Nothing gave the expression a type, as in s << if c { 1 } else { 2 }.
			check.assignment(&x, nil, info.what())
			info.markDone(check)
		default:
			check.assignBranches(&x, info, info.typ, info.what())
		}
	}
	check.processDelayed(0)
	check.openExprs = nil
	check.openExprList = nil
}

// what returns what the expression is called in errors.
func (info *openExpr) what() string {
	if _, ok := info.expr.(*ast.MatchExpr); ok {
		return "match expression"
	}
	return "if expression"
}

// nilOpenExpr is called when an error is reported for x because it is an
// untyped nil.
func (check *Checker) nilOpenExpr(x *operand) {
	if info := check.openExprOf(x.expr); info != nil {
		info.markDone(check)
	}
}

// markDone marks the expression and the if and match expressions in its
// branches as done.
func (info *openExpr) markDone(check *Checker) {
	info.done = true
	for _, v := range info.values {
		if inner := check.openExprOf(v.expr); inner != nil && inner.hasBranches() {
			inner.markDone(check)
		}
	}
}

// mismatchedBranches reports that the branches of an if or match expression
// have different types.
func (check *Checker) mismatchedBranches(info *openExpr) {
	values := info.leaves(check, nil)
	if len(values) == 0 {
		return // an error was reported for each of them
	}
	for _, v := range values {
		if inner := check.openExprOf(v.expr); inner != nil && inner.lambda != nil && inner.typ == nil {
			return // an error was reported for the lambda
		}
	}
	first := values[0]
	other := first
	for _, v := range values[1:] {
		if check.commonType([]*operand{first, v}) == nil && check.kindOfBranch(first) != check.kindOfBranch(v) {
			other = v
			break
		}
	}
	if other == first && !isValid(first.typ()) {
		return // the error is that of the variant
	}
	what := "the branches of the if expression"
	if _, ok := info.expr.(*ast.MatchExpr); ok {
		what = "the arms of the match expression"
	}
	err := check.newError(MismatchedTypes)
	err.addf(info.expr, "%s have different types: %s and %s%s", what, check.kindOfBranch(first), check.kindOfBranch(other), check.adviceFor(info.result, first, other))
	err.report()
	for _, v := range values {
		if inner := check.openExprOf(v.expr); inner != nil {
			inner.done = true
		}
	}
}

func (check *Checker) kindOfBranch(v *operand) string {
	switch info := check.openExprOf(v.expr); {
	case v.isNil():
		return "nil"
	case !isValid(v.typ()) && info != nil && info.variant != nil:
		return info.variant.enum.obj.name
	case !isValid(v.typ()) && info != nil && info.lambda != nil:
		return "a lambda"
	}
	return check.sprintf("%s", v.typ())
}

// tryExpr type-checks a call with a "?". Its value has the results of the call
// without the last one, the error. It can be instead a value of type error, and then
// there is nothing left. Before a selector, it can be any value that can be nil: see nilSafe.
func (check *Checker) tryExpr(x *operand, e *ast.TryExpr) {
	if e.Chain == nil {
		check.canReturnError(atPos(e.Question), "?")
	}
	loop, _ := ast.Unparen(e.X).(*ast.GoForExpr)
	if loop != nil && e.Chain == nil {
		check.triedFor = loop
	}
	kind := check.rawExpr(nil, x, e.X, nil, false)
	if e.Chain != nil {
		if _, ok := ast.Unparen(e.X).(*ast.CallExpr); !ok || x.isValid() && !isPropagated(x, kind) {
			check.nilSafe(x, e)
			return
		}
		check.canReturnError(atPos(e.Question), "?")
	}
	result := check.errorResult()
	if x.isValid() {
		what, given := "", []Type(nil)
		if e.Context == nil && result != nil && !isError(result) && !check.isErrorVariant(e.X) {
			what, given = check.sprintf("%s", x), check.givenErrors(x, e.X)
		}
		switch calls := ast.Unparen(e.X).(type) {
		case *ast.GoExpr:
			check.tryAll(x, calls)
		case *ast.CallExpr, *ast.GoForExpr:
			if kind == conversion && IsErrorEnum(x.typ()) || check.isErrorVariant(e.X) {
				check.tryError(x, e)
			} else {
				check.tryResults(x, kind)
			}
		default:
			check.tryError(x, e)
		}
		if x.isValid() {
			check.inEnum(e, what, given, result)
		}
	}

	if e.Context != nil {
		check.tryContext(e.Context, result)
	}
}

// tryContext type-checks the context of a "?": a string to put before the error, or
// a function that takes the error and returns the one that the function around
// returns, which has type result: error, or an enum of errors. A lambda that does not say its types
// takes them from there. If result is nil, that function returns no error, and an error says so.
func (check *Checker) tryContext(e ast.Expr, result Type) {
	if result == nil {
		result = universeError
	}
	wrapper := NewSignatureType(nil, nil, nil, NewTuple(NewParam(nopos, nil, "", universeError)), NewTuple(NewParam(nopos, nil, "", result)), false)
	var y operand
	check.expr(newTarget(wrapper, "the context of ?"), &y, e) // for the type arguments of a generic function
	// Branches with that type take it, without the names of their parameters, as if
	// some of them were lambdas without types: those that goty fmt writes change nothing.
	if info := check.openExprOf(e); info != nil && (info.hasLambdas(check) || info.hasBranches() && y.isValid() && Identical(y.typ(), wrapper)) {
		check.assignment(&y, wrapper, "the context of ?")
		check.nilWrappers(info)
		return
	}
	if info := check.openExprOf(e); info != nil && info.hasBranches() && check.differentFuncs(info) {
		return
	}
	if !y.isValid() {
		return
	}
	u, _ := commonUnder(y.typ(), nil)
	sig, _ := u.(*Signature)
	if sig == nil {
		check.textContext(&y, result)
		return
	}
	if sig.params.Len() == 1 && sig.variadic && sig.results.Len() == 1 {
		check.errorf(&y, WrongArgCount, "cannot use %s as the context of ?: its parameter, for the error, cannot be variadic", &y)
		return
	}
	if sig.params.Len() != 1 || sig.variadic || sig.results.Len() != 1 {
		check.errorf(&y, WrongArgCount, "cannot use %s as the context of ?: a function there must have one parameter, for the error, and one result, the error to return", &y)
		return
	}
	err := operand{mode_: value, typ_: universeError}
	if ok, _ := err.assignableTo(check, sig.params.vars[0].typ, nil); !ok {
		check.errorf(&y, IncompatibleAssign, "cannot use %s as the context of ?: an error cannot be assigned to its parameter, of type %s", &y, sig.params.vars[0].typ)
		return
	}
	given := operand{mode_: value, typ_: sig.results.vars[0].typ}
	if ok, _ := given.assignableTo(check, result, nil); !ok {
		want := "an error"
		if !isError(result) {
			want = check.sprintf("of type %s, as the last one of the function", result)
		}
		check.errorf(&y, IncompatibleAssign, "cannot use %s as the context of ?: its result, of type %s, is not %s", &y, sig.results.vars[0].typ, want)
		return
	}
	if info := check.openExprOf(e); info != nil && info.hasBranches() {
		check.nilWrappers(info)
	}
	if c, ok := ast.Unparen(e).(*ast.CoalesceExpr); ok && isNilExpr(c.Y) {
		check.error(c.Y, InvalidCall, "the function after ? cannot be nil: it is called when there is an error")
	}
}

// textContext checks y, the context of a "?" that is not a function: it is a string to put before the
// error, if the function around returns any error, and not only those of an enum, result.
func (check *Checker) textContext(y *operand, result Type) {
	values := []*operand{y}
	info := check.openExprOf(y.expr)
	if info != nil && info.hasBranches() {
		values = info.leaves(check, nil)
	}
	problems := check.errors
	defer func() {
		if check.errors == problems {
			return
		}
		// Nothing says that the types of the branches are not the same, or not known, too.
		for _, v := range values {
			check.skipOpenExpr(v)
		}
		if info != nil {
			info.markDone(check)
		}
	}()
	for _, v := range values {
		what := check.sprintf("%s", v)
		if !isValid(v.typ()) { // a variant of a generic enum
			what = ExprString(v.expr)
		}
		switch isText := check.canAssign(v, Typ[String]); {
		case !isText && !v.isNil() && check.canAssign(v, result):
			check.errorf(v, IncompatibleAssign, "cannot use %s as the context of ?: it is not a function (to return it, write _ => %s)", what, v.expr)
			return
		case isError(result):
		case isText:
			check.errorf(v, IncompatibleAssign, "cannot use a string as the context of ?: it makes another error, and the function returns a value of type %s (to say which one, write a function: err => ...)", result)
			return
		case !isSignature(CommonUnder(v.typ())):
			check.errorf(v, IncompatibleAssign, "cannot use %s as the context of ?: it is not a function that gives a value of type %s for the error, as in err => ...", what, result)
			return
		}
	}
	check.assignment(y, Typ[String], "the context of ?")
}

// isSignature reports whether t is a function type.
func isSignature(t Type) bool {
	_, ok := t.(*Signature)
	return ok
}

// isNilExpr reports whether e is the name nil, in parentheses or not.
func isNilExpr(e ast.Expr) bool {
	id, ok := ast.Unparen(e).(*ast.Ident)
	return ok && id.Name == "nil"
}

// differentFuncs reports whether the branches of info, the context of a "?", are functions
// of different types, which have no type together. The if or match expression says it, and
// they are not strings, which the context could be.
func (check *Checker) differentFuncs(info *openExpr) bool {
	leaves := info.leaves(check, nil)
	var first *operand
	for _, v := range leaves {
		if !v.isValid() || v.isNil() {
			continue
		}
		if u, _ := commonUnder(v.typ(), nil); !isSignature(u) {
			return false // a string, or something else, which the assignment to string reports
		}
		if first == nil {
			first = v
		} else if !Identical(first.typ(), v.typ()) {
			return true
		}
	}
	return false
}

// CommonUnder returns the underlying type that all the types of the type set of t have,
// or nil if they have several or none. For a type that is not a type parameter, it is its
// underlying type. It is nil for a nil t, the type of an expression that the type checker did
// not reach. The translation sees with it what the type checker does.
func CommonUnder(t Type) Type {
	if t == nil {
		return nil
	}
	u, _ := commonUnder(t, nil)
	return u
}

// nilWrappers reports an error for each branch of info, the context of a "?", that is
// nil: the function would be called.
func (check *Checker) nilWrappers(info *openExpr) {
	if !info.hasBranches() {
		return
	}
	for _, v := range info.leaves(check, nil) {
		if v.isNil() {
			check.error(v, InvalidCall, "the function after ? cannot be nil: it is called when there is an error")
		}
	}
}

// canReturnError reports an error if the function around what is at at, a "?" or an
// "errdefer", cannot return one.
func (check *Checker) canReturnError(at positioner, what string) {
	if check.sig == nil {
		check.errorf(at, InvalidCall, "cannot use %s outside a function", what)
	} else if check.eachOf() != nil {
		check.eachFails(at)
	} else if r := check.lambdaResults[check.sig]; r != nil && !r.counted {
		if !r.quiet {
			check.errorf(at, InvalidCall, "cannot use %s in a lambda that nothing gives a type: assign it to a variable declared with one", what)
		}
	} else if t := check.errorResult(); t == nil && r != nil && what == "?" && r.mayFail() {
		check.errorf(at, InvalidCall, "cannot use ? in a lambda the type of whose last result, %s, is not known: write those of its results before the =>", r.want[len(r.want)-1].typ)
	} else if t == nil || !isError(t) && what != "?" {
		check.errorf(at, InvalidCall, "cannot use %s in a function whose last result is not error", what)
	}
}

// errdefer checks s, a deferred call for when the function returns an error.
func (check *Checker) errdefer(s *ast.DeferStmt) {
	at := atPos(s.Defer)
	if check.arm != nil {
		check.error(at, InvalidDefer, "cannot use errdefer in a block with a value, which never is an error")
	} else if each := check.eachOf(); each != nil {
		each.errdefers = append(each.errdefers, at)
	} else {
		check.canReturnError(at, "errdefer")
	}
	if id, ok := ast.Unparen(s.Call.Fun).(*ast.Ident); ok {
		if b, ok := check.lookup(id.Name).(*Builtin); ok && b.id == _Recover {
			check.error(s.Call, InvalidDefer, "errdefer cannot call recover, because a function that panics does not return an error")
		}
	}
	check.suspendedCall("errdefer", s.Call)
}

// tryError checks that x, which is not a call but has the "?" of e, is a value of type error, or
// of an enum of errors: also that one is nil if there is no error. A variant of it never is.
func (check *Checker) tryError(x *operand, e *ast.TryExpr) {
	check.exclude(x, 1<<novalue|1<<builtin|1<<typexpr)
	check.singleValue(x)
	check.settle(x)
	result := check.errorResult()
	if result == nil || e.Context != nil {
		result = universeError
	}
	switch {
	case !x.isValid():
	case !isValid(x.typ()) && (isError(result) || check.openExprOf(x.expr) == nil):
		x.invalidate() // an error was reported, or will be
	case !isValid(x.typ()) && !check.isErrorVariant(e.X): // branches with a variant of a generic enum
		check.assignment(x, result, "?")
		if x.isValid() {
			x.mode_ = novalue
		}
	case check.isErrorVariant(e.X):
		check.assignment(x, result, "?") // also for the type arguments of a generic enum
		if x.isValid() {
			x.mode_ = novalue
			check.raise(e)
		}
	case isError(x.typ()), IsErrorEnum(x.typ()):
		x.mode_ = novalue
	default:
		if c, ok := CommonUnder(x.typ()).(*Chan); ok && endsInError(c.elem) {
			check.errorf(x, InvalidCall, "cannot use ? on %s: for the error that comes from it, write (<-%s)?", x, x.expr)
		} else {
			check.errorf(x, InvalidCall, "cannot use ? on %s: it is not a call, and its type is not error", x)
		}
		x.invalidate()
	}
}

// tryResults takes the last result, the error, out of x, the value of a call.
func (check *Checker) tryResults(x *operand, kind exprKind) {
	if kind == conversion && !isError(x.typ()) {
		check.errorf(x, InvalidCall, "cannot use ? on a conversion: %s", x)
		x.invalidate()
		return
	}
	var results []*Var
	switch t := x.typ_.(type) {
	case *Tuple:
		results = t.vars
	case nil:
	default:
		if x.mode() != novalue {
			results = []*Var{NewParam(token.NoPos, check.pkg, "", t)}
		}
	}
	n := len(results) - 1
	switch {
	case n < 0 || !endsInError(results[n].typ):
		check.errorf(x, InvalidCall, "cannot use ? on a call whose last result is not error: %s", x)
		x.invalidate()
	case n == 0:
		x.mode_ = novalue
	case n == 1:
		x.mode_ = value
		x.typ_ = results[0].typ
	default:
		x.mode_ = value
		x.typ_ = NewTuple(results[:n]...)
	}
}

// isCallOrTry reports whether e is a call, with or without a "?": the
// expressions that can have several values.
func isCallOrTry(e ast.Expr) bool {
	switch ast.Unparen(e).(type) {
	case *ast.CallExpr, *ast.TryExpr, *ast.GoExpr, *ast.GoForExpr:
		return true
	}
	return false
}

// stringExpr type-checks a string with values inside. It is never a constant,
// and each value is like an argument of a function that takes any of them. One
// with the format w is an error, in the string of a call of errors.New, which
// becomes one of fmt.Errorf, or of fmt.Errorf.
func (check *Checker) stringExpr(x *operand, e *ast.StringExpr) {
	wrap, inNew := check.wrapStrings[e]
	q, isQuery := check.queries[e]
	consts := make(map[*ast.StringValue]string)
	for _, v := range e.Values {
		var y operand
		check.expr(nil, &y, v.X)
		if y.mode() == constant_ {
			b, _ := y.typ().(*Basic) // what is of another type can have a method String
			switch {
			case (!v.Colon.IsValid() || v.Format == "s") && isString(y.typ()):
				consts[v] = constant.StringVal(y.val)
			case (!v.Colon.IsValid() || v.Format == "d") && b != nil && isInteger(b):
				consts[v] = y.val.ExactString()
			}
		}
		check.inQuery(v, &y, isQuery)
		if v.Format != "w" {
			check.assignment(&y, universeAny.Type(), "a string")
		} else if wrap {
			check.assignment(&y, universeError, "a string, with the format w")
		} else if inNew {
			check.error(atPos(v.Colon+1), InvalidCall, "the format w is not for errors.New or fmt.Errorf in a go or defer statement, which gets the string when it runs")
		} else {
			check.error(atPos(v.Colon+1), InvalidCall, `the format w is only for a string that is the whole argument of errors.New or fmt.Errorf, or the message of an enum of errors, as in errors.New($"read: {err:w}")`)
		}
	}
	if isQuery {
		check.query(e, q, consts)
	}
	x.mode_ = value
	x.typ_ = Typ[String]
	check.hasCallOrRecv = true // what makes the string is a call
}

func isError(t Type) bool { return Identical(t, universeError) }

// endsInError reports whether a call whose last result has type t can have a "?": it is an error, or
// an enum of errors, which is nil too if there is none.
func endsInError(t Type) bool { return isError(t) || IsErrorEnum(t) }

// wrapping notes the string that is the whole argument of the call, if fn is
// errors.New or fmt.Errorf. Its values can have the format w, as those of
// fmt.Errorf, which the call is then, if it is not that of a go or defer
// statement: there the values are put in the string when the statement runs, and
// in the error later.
func (check *Checker) wrapping(call *ast.CallExpr, fn *Func) {
	if fn == nil || fn.Pkg() == nil || len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return
	}
	if path, name := fn.Pkg().Path(), fn.Name(); !(path == "errors" && name == "New" || path == "fmt" && name == "Errorf") {
		return
	}
	if s, ok := ast.Unparen(call.Args[0]).(*ast.StringExpr); ok {
		if check.wrapStrings == nil {
			check.wrapStrings = make(map[*ast.StringExpr]bool)
		}
		check.wrapStrings[s] = call != check.suspended
	}
}

// UseCgo makes the type checker look for what C.x means in the declarations
// that cgo writes to the file _cgo_gotypes.go, which has to be one of those of
// the package.
func (conf *Config) UseCgo() { conf.go115UsesCgo = true }

// CgoPrefixes are the prefixes of the names there.
func CgoPrefixes() []string { return cgoPrefixes[:] }

// Code returns the name of the kind of error, as in the package errors.
func (err Error) Code() string { return err.go116code.Name() }

// Start and End return the limits of the code that the error is about.
func (err Error) Start() token.Pos { return err.go116start }
func (err Error) End() token.Pos   { return err.go116end }

// hasStatements reports whether e, which has to be constant, has an expression of goty that is
// not, whose code has statements: it can use what a type that is not complete yet has, as the body
// of a function can. inUnsafe tells whether one is in the operand of unsafe.Sizeof, or one like it,
// which does not run it and can be constant.
func hasStatements(e ast.Expr) (runs, inUnsafe bool) {
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.IfExpr, *ast.MatchExpr, *ast.TryExpr, *ast.GoExpr, *ast.GoForExpr, *ast.CoalesceExpr, *ast.IsExpr, *ast.InExpr, *ast.StringExpr:
			runs = true
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && slices.Contains([]string{"Sizeof", "Alignof", "Offsetof"}, sel.Sel.Name) {
				for _, arg := range n.Args {
					runs, in := hasStatements(arg)
					inUnsafe = inUnsafe || runs || in
				}
				return false
			}
		}
		return !runs
	})
	return runs, inUnsafe
}

// usesComplete reports whether the types that e names are complete, and the error if one is not.
func (check *Checker) usesComplete(e ast.Expr) bool {
	complete := true
	ast.Inspect(e, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && complete {
			if obj, ok := check.lookup(id.Name).(*TypeName); ok {
				check.objDecl(obj)
				complete = obj.typ == nil || !isValid(obj.typ) || check.isComplete(obj.typ)
			}
		}
		return complete
	})
	return complete
}

// notConstant type-checks e, the length of an array that has statements, once the types are
// complete, and reports that it is not constant.
func (check *Checker) notConstant(e ast.Expr) {
	env := check.environment
	check.later(func() {
		defer func(env environment) { check.environment = env }(check.environment)
		check.environment = env
		var x operand
		check.expr(nil, &x, e)
		if x.isValid() {
			check.errorf(&x, InvalidArrayLen, "array length %s must be constant", &x)
		} else if check.firstErr == nil { // it uses the type of this array, which is not valid
			check.errorf(e, InvalidArrayLen, "array length %s must be constant", e)
		}
	}).describef(e, "array length %s", e)
}

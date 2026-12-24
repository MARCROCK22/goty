package types

import (
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// Several calls at the same time:
//
//	user, orders := go (api.User(id), api.Orders(id))?
//
// The value has the results of all the calls, in the order of the source, as if they were
// those of one. With a "?", it has them without the last one of each call that is an error.

// goExpr type-checks e.
func (check *Checker) goExpr(x *operand, e *ast.GoExpr) {
	groups := make([][]*Var, len(e.Calls))
	valid := true
	for i, arg := range e.Calls {
		results, ok := check.goCall(arg)
		groups[i], valid = results, valid && ok
	}
	check.hasCallOrRecv = true
	if !valid || len(e.Calls) < 2 { // the parser has reported the last one
		x.invalidate()
		return
	}
	if check.groups == nil {
		check.groups = make(map[*ast.GoExpr][][]*Var)
	}
	check.groups[e] = groups
	x.setResults(groups)
}

// setResults makes x the value of calls with those results.
func (x *operand) setResults(groups [][]*Var) {
	var all []*Var
	for _, g := range groups {
		all = append(all, g...)
	}
	switch x.mode_ = value; len(all) {
	case 0:
		x.mode_ = novalue
		x.typ_ = (*Tuple)(nil)
	case 1:
		x.typ_ = all[0].typ
	default:
		x.typ_ = NewTuple(all...)
	}
}

// goCall type-checks e, one of the calls of a GoExpr, and returns its results.
func (check *Checker) goCall(e ast.Expr) (results []*Var, ok bool) {
	var x operand
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		if check.rawExpr(nil, &x, e, nil, false); !x.isValid() {
			return nil, false
		}
		if try, ok := ast.Unparen(e).(*ast.TryExpr); ok {
			check.error(atPos(try.Question), InvalidGo, "the ? for calls at the same time goes after the parentheses, and is for all of them: go (...)?")
		} else {
			check.errorf(e, InvalidGo, "go (...) is for calls of functions, and %s is not one", e)
		}
		return nil, false
	}
	outer := check.suspended
	check.suspended = call
	kind := check.rawExpr(nil, &x, call, nil, false)
	check.suspended = outer
	if !x.isValid() {
		return nil, false
	}
	if check.chains[call] {
		check.error(e, InvalidGo, "a call after ?. cannot be in go (...), since there may be nothing to call: do it in a function literal")
		return nil, false
	}
	if kind != statement { // a conversion, a variant of an enum or a built-in function that only gives a value
		check.errorf(e, InvalidGo, "go (...) is for calls of functions, and %s is not one", e)
		return nil, false
	}
	switch t := x.typ().(type) {
	case nil:
		return nil, true
	case *Tuple:
		return t.vars, true
	default:
		if x.mode() == novalue {
			return nil, true
		}
		return []*Var{NewParam(nopos, check.pkg, "", t)}, true
	}
}

// tryAll takes the errors out of x, the value of e, which has a "?": the last result of each
// call, if it is one.
func (check *Checker) tryAll(x *operand, e *ast.GoExpr) {
	groups := make([][]*Var, len(e.Calls))
	found := false
	for i, g := range check.groups[e] {
		if n := len(g) - 1; n >= 0 && endsInError(g[n].typ) {
			g, found = g[:n], true
		}
		groups[i] = g
	}
	if !found {
		check.errorf(x, InvalidCall, "cannot use ? on calls of which none has an error as its last result: %s", x)
		x.invalidate()
		return
	}
	x.setResults(groups)
}

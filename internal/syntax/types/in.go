package types

import (
	"go/token"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks x in ys, which asks whether a value is one of others: those of a
// list, the keys of a map, or the elements of a slice or an array.

// leftOfIn is how the errors call the left operand of "in".
const leftOfIn = "the left operand of in"

// inExpr type-checks the expression e.
func (check *Checker) inExpr(x *operand, e *ast.InExpr) {
	check.expr(nil, x, e.X)
	check.hasCallOrRecv = true // it is never a constant
	if list, ok := e.Y.(*ast.ListExpr); ok {
		check.inList(x, list)
	} else {
		check.inValue(x, e)
	}
	if !x.isValid() {
		return
	}
	x.mode_ = value
	x.typ_ = Typ[UntypedBool]
	x.val = nil
}

// inList checks that x can be compared with each of the values of list. Otherwise, x
// becomes invalid.
func (check *Checker) inList(x *operand, list *ast.ListExpr) {
	values := make([]operand, len(list.Elts))
	for i, e := range list.Elts {
		check.expr(nil, &values[i], e)
	}
	// An untyped x takes the type of the first one that has a type. An interface can have any.
	for i := range values {
		if v := &values[i]; x.isValid() && isUntyped(x.typ()) && v.isValid() && isTyped(v.typ()) && !isNonTypeParamInterface(v.typ()) {
			y := *v
			if check.matchTypes(x, &y); !x.isValid() {
				return
			}
		}
	}
	if !x.isNil() || check.openExprOf(x.expr) != nil {
		check.assignment(x, nil, leftOfIn)
	}
	valid := x.isValid()
	for i := range values {
		v := &values[i]
		if !x.isValid() || !v.isValid() {
			valid = false
			continue
		}
		res := *x
		if check.matchTypes(&res, v); res.isValid() {
			check.comparison(&res, v, token.EQL, false)
		}
		if !res.isValid() {
			valid = false
			if !Comparable(x.typ()) {
				break // it would be the same error
			}
		}
	}
	if !valid {
		x.invalidate()
	}
}

// Elements returns the type of what "in" looks for in a value of type t, the keys of a map or
// the elements of a slice, an array or the array that a pointer points to, and the type under
// t. Both are nil if t is of something else.
func Elements(t Type) (elem, under Type) {
	if t == nil {
		return nil, nil
	}
	switch u, _ := commonUnder(t, nil); u := u.(type) {
	case *Map:
		return u.key, u
	case *Slice:
		return u.elem, u
	case *Array:
		return u.elem, u
	case *Pointer:
		if a, _ := u.base.Underlying().(*Array); a != nil {
			return a.elem, u
		}
	}
	return nil, nil
}

// inValue checks that x can be one of those that the right operand of e has. Otherwise, x
// becomes invalid.
func (check *Checker) inValue(x *operand, e *ast.InExpr) {
	var y operand
	check.expr(nil, &y, e.Y)
	if !y.isValid() || !isValid(y.typ()) {
		x.invalidate()
		return
	}
	elem, under := Elements(y.typ())
	switch {
	case elem != nil:
	case allString(y.typ()):
		check.errorf(&y, UndefinedOp, "cannot use in with %s: to look for something in a string, use package strings", &y)
	case isTypeParam(y.typ()):
		check.errorf(&y, UndefinedOp, "cannot use in with %s: the types that it can be do not have the same map, slice or array under them", &y)
	default:
		check.errorf(&y, UndefinedOp, "cannot use in with %s: it is not a list, a map, a slice or an array", &y)
	}
	if elem == nil {
		x.invalidate()
		return
	}
	if _, isMap := under.(*Map); !isMap {
		if !Comparable(elem) {
			cause := check.incomparableCause(elem)
			if cause == "" {
				cause = check.sprintf("values of type %s cannot be compared", elem)
			}
			check.errorf(&y, UndefinedOp, invalidOp+"%s (%s)", ast.Expr(e), cause)
			x.invalidate()
			return
		}
		check.verifyVersionf(&y, go1_21, "in with a slice or an array")
	}
	check.assignment(x, elem, leftOfIn)
}

// lacksRange reports an error if s is a loop such as those of other languages, whose
// variable is not declared:
//
//	for x in xs {
func (check *Checker) lacksRange(s *ast.ForStmt) bool {
	in, ok := s.Cond.(*ast.InExpr)
	if !ok || s.Init != nil || s.Post != nil {
		return false
	}
	x, ok := in.X.(*ast.Ident)
	if !ok || check.lookup(x.Name) != nil {
		return false
	}
	check.errorf(x, UndeclaredName, "undefined: %s (to loop over values, use for _, %s := range)", x.Name, x.Name)
	if list, ok := in.Y.(*ast.ListExpr); ok {
		check.use(list.Elts...)
	} else {
		check.use(in.Y)
	}
	return true
}

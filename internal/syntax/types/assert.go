package types

import (
	"cmp"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks assert. What makes the test fail is a parameter of the function
// around, or of one around it, such as
//
//	t *testing.T

// assertStmt type-checks s.
func (check *Checker) assertStmt(s *ast.AssertStmt) {
	at := atPos(s.Assert)
	if !check.inTest(s.Assert) {
		check.error(at, UnsupportedFeature, "assert is only for tests, in files such as x_test.gty")
	} else if t := check.testing(); t == nil {
		check.error(at, InvalidCall, "cannot use assert here: no function around has a parameter such as t *testing.T")
	} else if check.Asserts != nil {
		check.Asserts[s] = t
	}

	var x operand
	around := check.scope
	check.condition(&x, s.Cond)
	if x.isValid() && isValid(x.typ()) && !allBoolean(x.typ()) {
		check.error(s.Cond, InvalidCond, "non-boolean condition in assert statement")
	}
	check.closeScopes(around, s.Cond.End())
	if s.Message != nil {
		check.expr(nil, &x, s.Message)
		check.assignment(&x, Typ[String], "the message of assert")
	}
}

// testing returns the parameter, or receiver, with the methods that an assert calls:
// the first one of the innermost function that has one. Otherwise, it returns nil.
func (check *Checker) testing() *Var {
	for s := check.scope; s != nil; s = s.parent {
		if !s.isFunc {
			continue
		}
		var params []*Var
		for _, obj := range s.elems {
			if v, ok := obj.(*Var); ok && (v.kind == ParamVar || v.kind == RecvVar) && v.typ != nil {
				params = append(params, v)
			}
		}
		slices.SortFunc(params, func(a, b *Var) int { return cmp.Compare(a.pos, b.pos) })
		for _, v := range params {
			if check.fails(v.typ) {
				return v
			}
		}
	}
	return nil
}

// fails reports whether a value of type T can make a test fail, as a *testing.T does: it
// has the methods Helper() and Fatalf(format string, args ...any). The first one is not
// for the assert, but a *log.Logger does not have it.
func (check *Checker) fails(T Type) bool {
	if !isValid(T) {
		return false
	}
	method := func(name string) *Signature {
		obj, _, _ := LookupFieldOrMethod(T, true, check.pkg, name)
		m, ok := obj.(*Func)
		if !ok {
			return nil
		}
		check.objDecl(m)
		sig, _ := m.typ.(*Signature)
		return sig
	}
	helper, fatalf := method("Helper"), method("Fatalf")
	if helper == nil || helper.params.Len() != 0 || fatalf == nil || !fatalf.variadic || fatalf.params.Len() != 2 {
		return false
	}
	args, ok := fatalf.params.vars[1].typ.(*Slice)
	return ok && Identical(fatalf.params.vars[0].typ, Typ[String]) && Identical(args.elem, universeAny.Type())
}

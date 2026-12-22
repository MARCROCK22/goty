package types

import (
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the variables whose value is closed at the end of their block:
//
//	use f := os.Open(path)?
//
// If the block is not the body of a function, the translation needs a function for what
// comes after, so that there cannot be a deferred call nor a recover there: they are for the
// function around.

// A Closing is what a use statement does at the end of its block.
type Closing struct {
	Var *Var // whose method Close it calls
	Err bool // the method returns an error
	// Inner tells whether the block is not the body of a function, nor that of an arm of a
	// match expression with a value.
	Inner bool
}

// useStmt type-checks s. body tells whether it is in the body of a function: see
// Closing.Inner.
func (check *Checker) useStmt(s *ast.UseStmt, body bool) {
	d, ok := s.Decl.(*ast.AssignStmt)
	if !ok || d.Tok != token.DEFINE || len(d.Lhs) != 1 { // the parser has reported it
		check.stmt(0, s.Decl)
		return
	}
	check.shortVarDecl(d, d.Lhs, d.Rhs)
	id, ok := d.Lhs[0].(*ast.Ident)
	if !ok {
		return
	}
	v, ok := check.scope.Lookup(id.Name).(*Var)
	if !ok || v.pos != id.Pos() {
		return // it is not a new one
	}
	check.usedVars[v] = true
	if !isValid(v.typ) {
		return
	}
	returns, ok := check.closer(id, v.typ)
	if !ok {
		return
	}
	if returns {
		check.canReturnClose(id)
	}
	if check.closed == nil {
		check.closed = make(map[*Var]bool)
	}
	check.closed[v] = true
	if check.Closings != nil {
		check.Closings[s] = &Closing{Var: v, Err: returns, Inner: !body}
	}
}

// closer reports whether the method Close of a variable of type T, which id declares, returns
// an error. If the variable has no such method, or it is another one, ok is false.
func (check *Checker) closer(id *ast.Ident, T Type) (returns, ok bool) {
	obj, _, _ := lookupFieldOrMethod(T, true, check.pkg, "Close", false)
	f, _ := obj.(*Func)
	if f == nil {
		what := "has no method Close"
		if obj != nil {
			what = "has a field Close, which is not a method"
		}
		check.errorf(id, InvalidCall, "use needs a value with a method Close, and %s, of type %s, %s", id.Name, check.sprintf("%s", T), what)
		return false, false
	}
	check.objDecl(f)
	sig, _ := f.typ.(*Signature)
	if sig == nil {
		return false, false
	}
	n := sig.results.Len()
	if sig.params.Len() > 0 || n > 1 || n == 1 && !isError(sig.results.vars[0].typ) {
		check.errorf(id, InvalidCall, "use needs a method Close without parameters that returns an error or nothing, and that of %s is %s", id.Name, strings.Replace(check.sprintf("%s", sig), "func", "Close", 1))
		return false, false
	}
	return n == 1, true
}

// canReturnClose reports an error if the function around cannot return that of closing the
// variable that id declares.
func (check *Checker) canReturnClose(id *ast.Ident) {
	if check.eachOf() != nil {
		check.eachFails(id)
		return
	}
	if r := check.lambdaResults[check.sig]; r != nil && !r.counted {
		if !r.quiet {
			check.errorf(id, InvalidCall, "cannot return the error of closing %s from a lambda that nothing gives a type: assign it to a variable declared with one", id.Name)
		}
		return
	}
	if check.sig != nil {
		if n := check.sig.results.Len(); n > 0 && isError(check.sig.results.vars[n-1].typ) {
			return
		}
	}
	check.errorf(id, InvalidCall, "the error of closing %s would be lost: use needs a function whose last result is error", id.Name)
}

// inUse reports an error if there is a variable of a use before what is at at, in an inner
// block of the function: what is a deferred call or a recover.
func (check *Checker) inUse(at positioner, what string) {
	if s := check.using; s != nil {
		where := "after"
		if at.Pos() < s.End() {
			where = "in"
		}
		check.errorf(at, InvalidDefer, "%s cannot be %s a use in a block that is not the body of the function: do it before, or put the block in another function", what, where)
	}
}

// notClosed reports an error if v, to which the source assigns at at, is closed at the end
// of its block. It reports whether it is not.
func (check *Checker) notClosed(at positioner, v *Var) bool {
	if check.closed[v] {
		check.errorf(at, UnassignableOperand, "cannot assign to %s: the value that use gives it is the one that is closed", v.name)
		return false
	}
	return true
}

// jumpsBack reports an error if s, a goto statement in b, jumps to a label that is before a
// use of the same block: its variable has not come to its end.
func (check *Checker) jumpsBack(b *block, s *ast.BranchStmt, target *ast.LabeledStmt) {
	for ; b != nil; b = b.parent {
		if b.labels[target.Label.Name] == target {
			if b.use != nil && b.use.Use > target.Pos() {
				check.softErrorf(s.Label, JumpOverDecl, "goto %s jumps back over the use at line %d: put what is after the label in a block", s.Label.Name, check.fset.Position(b.use.Use).Line)
			}
			return
		}
	}
}

// recordConverted has convertsVar look at the value that id, a variable from before, gets
// from a :=.
func (check *Checker) recordConverted(id *ast.Ident, v *Var) {
	if check.Converted == nil {
		return
	}
	if check.redeclared == nil {
		check.redeclared = make(map[*Var]*ast.Ident)
	}
	check.redeclared[v] = id
}

// convertsVar records whether a new variable with the value x would not have the type of v, if a
// := gives x to v.
func (check *Checker) convertsVar(v *Var, x *operand) {
	id := check.redeclared[v]
	if id == nil {
		return
	}
	delete(check.redeclared, v)
	if !x.isValid() || !isValid(x.typ()) || !Identical(Default(x.typ()), v.typ) || isGenericFunc(check, x.expr) {
		check.Converted[id] = true
	}
}

// isGenericFunc reports whether e is a generic function, whose type arguments can be those of
// the variable that gets it.
func isGenericFunc(check *Checker, e ast.Expr) bool {
	for {
		switch x := ast.Unparen(e).(type) {
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.Sel
		case *ast.Ident:
			f, _ := check.Uses[x].(*Func)
			return f != nil && f.Signature().TypeParams().Len() > 0
		default:
			return false
		}
	}
}

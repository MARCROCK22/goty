package types

import (
	"go/constant"
	"go/token"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the default values of parameters and the calls that use
// them. Those of fields are in field.go.

// A DefaultValue is the value of a parameter in the calls without an argument
// for it, or of a field in the composite literals without it.
type DefaultValue struct {
	Param *Var     // or the field
	Expr  ast.Expr // what the declaration says, or nil if it lacks one, an error

	// Value is the value and Type its type, which is the one of the parameter
	// except if that is an interface. Both are nil if it is nil.
	Value constant.Value
	Type  Type

	// What its names mean: those of scope, which is the one of the file with the
	// declaration, or of the block of a local type, at pos.
	scope *Scope
	pos   token.Pos
}

// Defaults returns the default values that the declaration of the function gives
// to its last parameters, without the one with the "...".
func (obj *Func) Defaults() []*DefaultValue { return obj.Origin().defaults }

// A callee is an expression that refers to a declared function or method, or to
// a method of an interface.
type callee struct {
	expr ast.Expr
	fn   *Func
}

// calleeOf returns the function or method that call names, or nil if it calls
// something else, such as a variable. Its operand has just been checked.
func (check *Checker) calleeOf(call *ast.CallExpr) *Func {
	fun := ast.Unparen(call.Fun)
	switch e := fun.(type) {
	case *ast.IndexExpr:
		fun = ast.Unparen(e.X)
	case *ast.IndexListExpr:
		fun = ast.Unparen(e.X)
	}
	if check.callee.expr != fun {
		return nil
	}
	return check.callee.fn.Origin()
}

// defaultValues collects the default values of the parameters of a declared
// function.
func (check *Checker) defaultValues(obj *Func, sig *Signature, decl *declInfo) {
	i := 0
	for _, field := range decl.fdecl.Type.Params.List {
		_, variadic := field.Type.(*ast.Ellipsis)
		for range max(len(field.Names), 1) {
			if i >= sig.params.Len() {
				return
			}
			param := sig.params.vars[i]
			i++
			switch {
			case field.Default != nil && variadic:
				check.errorf(field.Default.Value, BadDecl, "the last parameter of a variadic function has no default value: it can already be missing")
				continue
			case field.Default != nil:
				d := &DefaultValue{Param: param, Expr: field.Default.Value, scope: decl.file}
				obj.defaults = append(obj.defaults, d)
				check.later(func() {
					defer func(env environment) { check.environment = env }(check.environment)
					check.environment = environment{scope: decl.file, version: decl.version}
					check.defaultValue(d)
				}).describef(d.Expr, "default value of %s", param.name)
			case len(obj.defaults) > 0 && !variadic:
				check.errorf(param, BadDecl, "%s needs a default value, since the parameter before it has one", paramName(param))
				obj.defaults = append(obj.defaults, &DefaultValue{Param: param}) // so that there are no more errors
			}
		}
	}
}

func paramName(param *Var) string {
	if param.IsField() {
		return "field " + param.name
	}
	if param.name == "" {
		return "this parameter"
	}
	return "parameter " + param.name
}

// defaultValue type-checks one default value: a constant or nil.
func (check *Checker) defaultValue(d *DefaultValue) {
	of := "a parameter"
	if d.Param.IsField() {
		of = "a field"
	}
	T := d.Param.typ
	var x operand
	check.expr(newTarget(T, "default value"), &x, d.Expr)
	if !x.isValid() {
		return
	}
	switch isNil := x.isNil(); {
	case !isNil && x.mode() != constant_:
		check.skipOpenExpr(&x)
		check.errorf(d.Expr, InvalidConstVal, "the default value of %s must be a constant or nil: %s", of, d.Expr)
		return
	case !isValid(T):
		return // an error was reported
	case isTypeParam(T):
		check.errorf(d.Expr, InvalidConstVal, "%s cannot have a default value: its type is a type parameter", paramName(d.Param))
		return
	case isNil:
		check.assignment(&x, T, "default value")
		return
	case IsInterface(T):
		// So that a call can have it as a literal.
		if isTyped(x.typ()) {
			check.errorf(d.Expr, InvalidConstVal, "the default value of %s of an interface type must be an untyped constant or nil: %s", of, &x)
			return
		}
		check.convertUntyped(&x, Default(x.typ()))
		if !x.isValid() {
			return
		}
		value, typ := x.val, x.typ()
		if check.assignment(&x, T, "default value"); x.isValid() {
			d.Value, d.Type = value, typ
		}
	default:
		if check.assignment(&x, T, "default value"); x.isValid() {
			d.Value, d.Type = x.val, T
		}
	}
}

// addDefaults returns the arguments of a call to fn, which can be nil, with the
// default values of the last parameters if it does not have enough of them. If
// it does not have either, it returns args.
func (check *Checker) addDefaults(call *ast.CallExpr, fn *Func, sig *Signature, args []*operand) []*operand {
	if fn == nil || len(fn.defaults) == 0 || hasDots(call) || len(args) > len(call.Args) {
		return args // with f(g()) or f(x...), the argument is all of them
	}
	n := sig.params.Len()
	if sig.variadic {
		n--
	}
	missing := n - len(args)
	if missing <= 0 || missing > len(fn.defaults) {
		return args
	}
	defaults := fn.defaults[len(fn.defaults)-missing:]
	args = args[:len(args):len(args)]
	for i, param := range sig.params.vars[n-missing : n] {
		args = append(args, defaultOperand(call, sig, param, defaults[i]))
	}
	if check.Defaults != nil {
		check.Defaults[call] = defaults
	}
	return args
}

// defaultOperand returns the operand for d, the default value of param, a parameter of
// sig, in call. d is nil if the declaration has none, an error.
func defaultOperand(call *ast.CallExpr, sig *Signature, param *Var, d *DefaultValue) *operand {
	arg := &operand{mode_: value, typ_: param.typ}
	arg.expr = &ast.BadExpr{From: call.Rparen, To: call.Rparen}
	if !isParameterized(sig.TypeParams().list(), param.typ) {
		return arg
	}
	// The type is one such as []T, or type ID[T any] int, which is known when T is.
	arg.typ_ = Typ[UntypedNil]
	if basic, ok := param.typ.Underlying().(*Basic); ok && d != nil && d.Value != nil {
		arg.mode_, arg.val = constant_, d.Value
		switch info := basic.info; {
		case info&IsBoolean != 0:
			arg.typ_ = Typ[UntypedBool]
		case info&IsString != 0:
			arg.typ_ = Typ[UntypedString]
		case info&IsInteger != 0:
			arg.typ_ = Typ[UntypedInt]
		case info&IsFloat != 0:
			arg.typ_ = Typ[UntypedFloat]
		default:
			arg.typ_ = Typ[UntypedComplex]
		}
	}
	return arg
}

// Lookup returns what name means in Expr, outside a selector, or nil.
func (d *DefaultValue) Lookup(name string) Object {
	_, obj := d.scope.LookupParent(name, d.pos)
	return obj
}

// IsNil reports whether the value is nil.
func (d *DefaultValue) IsNil() bool {
	id, ok := ast.Unparen(d.Expr).(*ast.Ident)
	return ok && id.Name == "nil" && d.Lookup("nil") == Universe.Lookup("nil")
}

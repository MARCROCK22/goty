package types

import (
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the names of arguments.

// An Argument is what a parameter gets in a call that has names.
type Argument struct {
	Index   int           // of the argument in the call, if Default is nil
	Default *DefaultValue // if the call does not have it
}

// DefaultsOf returns the default values that call gets, in the order of the parameters.
func (info *Info) DefaultsOf(call *ast.CallExpr) []*DefaultValue {
	if call.Names == nil {
		return info.Defaults[call]
	}
	var values []*DefaultValue
	for _, arg := range info.Arguments[call] {
		if arg.Default != nil {
			values = append(values, arg.Default)
		}
	}
	return values
}

// noArgNames reports an error if some argument of call has a name.
func (check *Checker) noArgNames(call *ast.CallExpr, why string) {
	for _, name := range call.Names {
		if name != nil {
			check.errorf(name, WrongArgCount, "cannot use a name for an argument here: %s", why)
			return
		}
	}
}

// declared returns the function or method that is declared as fn: the one of the
// source, if fn is a method of an enum with data, whose type is an interface. It
// returns nil if fn is a method of an interface.
func declared(fn *Func) *Func {
	recv := fn.Signature().recv
	if recv == nil || !IsInterface(recv.typ) {
		return fn
	}
	if enum := EnumOf(recv.typ); enum != nil {
		for _, m := range enum.methods {
			if m.fun.name == fn.name {
				return m.fun
			}
		}
	}
	return nil
}

// nameArgs returns the arguments of a call that has names, whose operands are args
// and have the type arguments atargs, in the order of the parameters of sig, with the
// default values of those that are missing. fn is the function that it calls, or nil
// if it calls something else.
//
// If it reports an error, ok is false.
func (check *Checker) nameArgs(call *ast.CallExpr, fn *Func, sig *Signature, args []*operand, atargs [][]Type) (_ []*operand, _ [][]Type, ok bool) {
	if fn != nil {
		fn = declared(fn)
	}
	if fn == nil {
		check.noArgNames(call, check.sprintf("%s is not a declared function or method", call.Fun))
		return args, atargs, false
	}
	if strings.HasPrefix(fn.name, "_Cfunc_") {
		check.noArgNames(call, "cgo does not keep the names of the parameters of C functions")
		return args, atargs, false
	}
	if len(args) != len(call.Args) {
		check.errorf(call.Args[0], WrongArgCount, "cannot use a name for the %d values of %s", len(args), call.Args[0])
		return args, atargs, false
	}
	params := sig.params.list()
	if sig.variadic {
		params = params[:len(params)-1]
	}
	ok = true
	errorf := func(at positioner, format string, args ...any) {
		check.errorf(at, WrongArgCount, format, args...)
		ok = false
	}

	index := make([]int, len(params)) // of the argument for each one, plus 1
	for i, arg := range call.Args {
		name := call.ArgName(i)
		at := i
		if name != nil {
			at = slices.IndexFunc(params, func(p *Var) bool { return p.name == name.Name.Name && p.name != "_" })
		}
		switch {
		case name == nil && at < len(params):
			index[at] = i + 1
		case name == nil:
			if !sig.variadic {
				errorf(arg, "too many arguments in call to %s", call.Fun)
			}
		case at < 0 && sig.variadic && sig.params.vars[len(params)].name == name.Name.Name:
			errorf(name, "%s of %s cannot have a name in a call: it can have any number of arguments", name.Name.Name, call.Fun)
		case at < 0:
			errorf(name, "%s has no parameter called %s", call.Fun, name.Name.Name)
		default:
			check.recordUse(name.Name, fn.Signature().params.vars[at]) // in the declaration
			if index[at] > 0 {
				errorf(name, "%s has two arguments in call to %s", name.Name.Name, call.Fun)
				break
			}
			index[at] = i + 1
		}
	}

	var missing []string
	var all []Argument
	var ordered []*operand
	var targs [][]Type
	first := len(params) - len(fn.defaults) // the first one with a default value
	for i, param := range params {
		if at := index[i] - 1; at >= 0 {
			all = append(all, Argument{Index: at})
			ordered = append(ordered, args[at])
			if at < len(atargs) {
				targs = append(targs, atargs[at])
			} else {
				targs = append(targs, nil)
			}
			continue
		}
		var d *DefaultValue
		switch {
		case i >= first:
			d = fn.defaults[i-first]
			all = append(all, Argument{Default: d})
		case param.name == "" || param.name == "_":
			missing = append(missing, check.sprintf("the parameter %d", i+1))
		default:
			missing = append(missing, param.name)
		}
		ordered = append(ordered, defaultOperand(call, sig, param, d))
		targs = append(targs, nil)
	}
	if ok && missing != nil {
		errorf(atPos(call.Rparen), "missing %s in call to %s", strings.Join(missing, ", "), call.Fun)
	}
	if ok && check.Arguments != nil {
		check.Arguments[call] = all
	}
	return ordered, targs, ok
}

// nameData returns the data that call has for v, a variant of an enum whose fields are
// fields, in the order of v. If it reports an error, ok is false.
func (check *Checker) nameData(call *ast.CallExpr, v *Variant, fields []*Var) (data []ast.Expr, ok bool) {
	if call.Names == nil {
		return call.Args, true
	}
	ok = true
	data = make([]ast.Expr, len(v.params))
	for i, arg := range call.Args {
		at := i
		if name := call.ArgName(i); name != nil {
			if at = slices.Index(v.params, name.Name.Name); at < 0 {
				check.errorf(name, WrongArgCount, "%s has no %s: %s", v, name.Name.Name, check.variantUsage(v))
				ok = false
				continue
			}
			if at < len(fields) {
				check.recordUse(name.Name, fields[at])
			}
			if data[at] != nil {
				check.errorf(name, WrongArgCount, "%s has two values for %s", v, name.Name.Name)
				ok = false
				continue
			}
		}
		data[at] = arg
	}
	for i, e := range data {
		if ok && e == nil {
			check.errorf(atPos(call.Rparen), WrongArgCount, "missing %s in %s: %s", v.params[i], v, check.variantUsage(v))
			ok = false
		}
	}
	return data, ok
}

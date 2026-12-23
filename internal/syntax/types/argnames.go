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
	var rest []int                    // the arguments for the last parameter of a variadic function
	places := argPlaces{check: check, of: call.Fun}
	for i, arg := range call.Args {
		name := call.ArgName(i)
		at := i
		if name != nil {
			at = slices.IndexFunc(params, func(p *Var) bool { return p.name == name.Name.Name && p.name != "_" })
			places.named(i, at, name)
		} else if !places.unnamed(arg) {
			ok = false
			continue
		}
		switch {
		case name == nil && at < len(params):
			index[at] = i + 1
		case name == nil && sig.variadic:
			rest = append(rest, i)
		case name == nil:
			errorf(arg, "too many arguments in call to %s", call.Fun)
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
	for _, i := range rest {
		all = append(all, Argument{Index: i})
		ordered = append(ordered, args[i])
		if i < len(atargs) {
			targs = append(targs, atargs[i])
		}
	}
	if ok && check.Arguments != nil {
		check.Arguments[call] = all
	}
	return ordered, targs, ok
}

// argPlaces looks at the arguments of a call, or the data of a variant, that have no name:
// they can come after others that have one if those are in the places of their parameters.
type argPlaces struct {
	check *Checker
	of    any // what the call calls
	moved bool
	name  *ast.ArgName // the first one that is in another place, or nil if it has no place
	place int          // where it goes
}

// named notes that the argument i has a name, whose parameter is the one at place, or -1.
func (p *argPlaces) named(i, place int, name *ast.ArgName) {
	if i == place || p.moved {
		return
	}
	p.moved, p.place = true, place
	if place >= 0 {
		p.name = name
	}
}

// unnamed reports whether arg, which has no name, can be where it is. The first time that it
// cannot, it reports an error.
func (p *argPlaces) unnamed(arg ast.Expr) bool {
	if p.name != nil {
		p.check.errorf(arg, WrongArgCount, "an argument without a name cannot come after one that is out of its place: %s is the argument %d of %s", p.name.Name.Name, p.place+1, p.of)
		p.name = nil
	}
	return !p.moved
}

// nameData returns the data that call has for v, a variant of an enum whose fields are
// fields, in the order of v. If it reports an error, ok is false.
func (check *Checker) nameData(call *ast.CallExpr, v *Variant, fields []*Var) (data []ast.Expr, ok bool) {
	if call.Names == nil {
		return call.Args, true
	}
	ok = true
	data = make([]ast.Expr, len(v.params))
	places := argPlaces{check: check, of: v}
	for i, arg := range call.Args {
		at := i
		if name := call.ArgName(i); name == nil {
			if !places.unnamed(arg) {
				ok = false
				continue
			}
		} else {
			at = slices.Index(v.params, name.Name.Name)
			places.named(i, at, name)
			if at < 0 {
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

package types

import (
	"fmt"
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// The enums of errors, whose type is error. The value of each variant is its message, in
// which its data are variables:
//
//	enum StoreError error {
//		NotFound(kind string, id int) = $"{kind} {id} does not exist"
//		Query(sql string, err error)  = $"{sql:q}: {err:w}"
//	}
//
// They are as any enum with data, also if no variant has some, and their interface has the
// method of error. The messages give it to the variants, and Unwrap too to those whose
// message has a value with the format w:
//
//	func (e StoreErrorQuery) Error() string { return fmt.Sprintf("%q: %v", e.Sql, e.Err) }
//	func (e StoreErrorQuery) Unwrap() error { return e.Err }

// IsError reports whether e is an enum of errors.
func (e *Enum) IsError() bool { return e.decl.IsError() }

// IsErrorType reports whether t is an interface with the method of error, and not an enum: a
// pattern for a value of that type can be a variant of any enum whose values are errors.
func IsErrorType(t Type) bool {
	return t != nil && EnumOf(t) == nil && IsInterface(t) && Implements(t, universeError.Underlying().(*Interface))
}

// Data returns the variables that the data of v, a variant of an enum of errors, are in its
// message, in order.
func (v *Variant) Data() []*Var { return v.data }

// Wraps returns the values with the format w in the message of v, the errors that the ones
// of the variant have inside.
func (v *Variant) Wraps() []ast.Expr {
	if !v.enum.IsError() {
		return nil
	}
	s, _ := ast.Unparen(v.decl.Value).(*ast.StringExpr)
	if s == nil {
		return nil
	}
	var list []ast.Expr
	for _, value := range s.Values {
		if value.Format == "w" {
			list = append(list, value.X)
		}
	}
	return list
}

// givesError reports whether the messages of the variants of enum give them the method.
func (e *Enum) givesError(method string) bool {
	return e.IsError() && (method == "Error" || method == "Unwrap")
}

// errorEnum checks the type of enum, an enum of errors, and gives its interface, and the types
// of its variants, the methods of the messages.
func (check *Checker) errorEnum(enum *Enum, iface *Interface, types []*Named) {
	d := enum.decl
	if check.varType(d.Type) != universeError {
		check.error(d.Type, BadDecl, "the type of an enum of errors must be the predeclared error, but the package declares another error")
	}
	iface.embeddeds = append(iface.embeddeds, universeError)
	iface.embedPos = &[]token.Pos{d.Type.Pos()}
	for i, v := range enum.variants {
		add := func(name string, result Type) {
			pos := v.decl.Name.Pos()
			sig := &Signature{results: NewTuple(newVar(ResultVar, pos, check.pkg, "", result))}
			check.addVariantMethod(types[i], nil, NewFunc(pos, check.pkg, name, sig))
		}
		add("Error", Typ[String])
		switch len(v.Wraps()) {
		case 0:
		case 1:
			add("Unwrap", universeError)
		default:
			add("Unwrap", NewSlice(universeError))
		}
		if v.decl.Value == nil {
			example := `"..."`
			if len(v.params) > 0 {
				example = "$\"{" + strings.Join(v.params, "} {") + "}\""
			}
			check.errorf(v.decl.Name, BadDecl, "variant %s needs its message, as others of %s, an enum of errors: %s = %s", v.Name(), enum.obj.name, strings.TrimPrefix(check.variantUsage(v), enum.obj.name+"."), example)
		}
	}
}

// message checks the message of v, a variant of an enum of errors, in scope, that of its enum.
func (check *Checker) message(v *Variant, scope *Scope) {
	value := v.decl.Value
	if value == nil {
		return
	}
	sig := &Signature{results: NewTuple(newVar(ResultVar, nopos, check.pkg, "", Typ[String]))}
	sig.scope = NewScope(scope, v.decl.Pos(), v.decl.End(), "message")
	sig.scope.isFunc = true
	check.recordScope(v.decl, sig.scope)
	for _, data := range v.data {
		if sig.scope.Lookup(data.name) == nil { // or else an error was reported
			check.declare(sig.scope, nil, data, v.decl.Assign)
		}
	}
	// As in funcBody.
	defer func(env environment, indent int) {
		check.environment, check.indent = env, indent
	}(check.environment, check.indent)
	check.environment = environment{decl: check.objMap[v.obj], scope: sig.scope, version: check.version, sig: sig}
	check.indent = 0
	defer check.usage(sig.scope)
	defer check.finishStmt(len(check.delayed), len(check.openExprList), check.errors)

	if s, ok := ast.Unparen(value).(*ast.StringExpr); ok {
		if check.wrapStrings == nil {
			check.wrapStrings = make(map[*ast.StringExpr]bool)
		}
		check.wrapStrings[s] = true
	}
	var x operand
	check.expr(nil, &x, value)
	check.assignment(&x, Typ[String], fmt.Sprintf("the message of %s", v))
}

// This file is part of goty, not of go/types. It checks the attributes of types, and the
// attribute implements of types and enums, which has the interfaces that they implement:
//
//	@[implements: io.Reader, fmt.Stringer]
//	type T struct { ... }

package types

import (
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// typeAttributes checks the attributes of the type that obj declares, whose type parameters
// tparams are in the current scope.
func (check *Checker) typeAttributes(obj *TypeName, tparams *TypeParamList) {
	d := check.objMap[obj]
	if d == nil { // it is in a function, which is a syntax error
		return
	}
	a := check.attributes(d.attrs, "a type", "implements").Get("implements")
	if a != nil && d.isAlias() {
		check.errorf(a, BadDecl, "the attribute implements is for the declaration of a type, and %s is an alias", obj.name)
		check.useAttribute(a)
		return
	}
	check.implementations(obj, tparams, a)
}

// implementations checks a, the attribute implements of the type that obj declares, or nil.
// What it says holds if the type implements each interface, or if a pointer to it does.
func (check *Checker) implementations(obj *TypeName, tparams *TypeParamList, a *ast.Attribute) {
	if a == nil {
		return
	}
	if len(a.Types) == 0 {
		check.errorf(a, BadDecl, "the attribute implements needs interfaces: @[implements: io.Reader]")
		return
	}
	if i := slices.IndexFunc(tparams.list(), func(t *TypeParam) bool { return t.obj.name == obj.name }); i >= 0 {
		check.errorf(a, BadDecl, "%s cannot have the attribute implements, because its type parameter %s hides it", obj.name, obj.name)
		check.useAttribute(a)
		return
	}
	env := environment{scope: check.scope, version: check.version}
	check.later(func() {
		var list []Type
		func() {
			defer func(env environment) { check.environment = env }(check.environment)
			check.environment = env
			for _, e := range a.Types {
				list = append(list, check.implementedType(e))
			}
		}()

		T := obj.typ
		if named := asNamed(T); named != nil && tparams.Len() > 0 {
			var targs []Type
			for _, t := range tparams.list() {
				targs = append(targs, t)
			}
			T = check.instance(obj.pos, named, targs, nil, check.context())
		}
		if !isValid(T.Underlying()) {
			return // there is an error
		}
		if obj.name == "_" {
			check.error(a, BadDecl, "_ cannot have the attribute implements, because nothing can name it")
			return
		}
		byPointer := Type(NewPointer(T))
		switch u := T.Underlying().(type) {
		case *Interface:
			if !u.typeSet().IsMethodSet() {
				check.errorf(a, BadDecl, "%s cannot have the attribute implements, because it is a constraint", obj.name)
				return
			}
			byPointer = nil
		case *Pointer: // a pointer to it has no methods either
			byPointer = nil
		}
		for i, typ := range list {
			e := a.Types[i]
			if !isValid(typ) || !isValid(typ.Underlying()) {
				continue
			}
			iface, _ := typ.Underlying().(*Interface)
			switch {
			case isTypeParam(typ):
				check.errorf(e, InvalidIfaceAssign, "%s cannot implement %s: it is a type parameter, not an interface", obj.name, typ)
				continue
			case iface == nil:
				check.errorf(e, InvalidIfaceAssign, "%s cannot implement %s: it is not an interface", obj.name, typ)
				continue
			case !iface.typeSet().IsMethodSet():
				continue // varType reports it
			case slices.ContainsFunc(list[:i], func(t Type) bool { return Identical(t, typ) }):
				check.errorf(e, DuplicateDecl, "the interface %s is there twice", typ)
				continue
			}
			by := T
			if byPointer != nil && !(hasNil(T) && check.implements(T, typ, false, nil)) {
				by = byPointer
			}
			cause := ""
			if !check.implements(by, typ, false, &cause) {
				check.errorf(e, InvalidIfaceAssign, "%s", cause)
				continue
			}
			if check.Implementations != nil {
				check.Implementations[e] = by
			}
		}
	}).describef(a, "check what %s implements", obj.name)
}

// useAttribute checks the interfaces of a when it has an error, so that their packages are used.
func (check *Checker) useAttribute(a *ast.Attribute) {
	env := environment{scope: check.scope, version: check.version}
	check.later(func() {
		defer func(env environment) { check.environment = env }(check.environment)
		check.environment = env
		for _, e := range a.Types {
			check.varType(e)
		}
	}).describef(a, "check the types of an attribute")
}

// implementedType returns the type of e, which is among those of an attribute implements.
func (check *Checker) implementedType(e ast.Expr) Type {
	if id, _ := e.(*ast.Ident); id != nil && (id.Name == "json" || id.Name == "sql" || id.Name == "flag") && check.lookup(id.Name) == nil {
		check.errorf(id, UndeclaredName, "undefined: %s: the attribute implements must be the last one, because all that is after it are interfaces", id.Name)
		return Typ[Invalid]
	}
	return check.varType(e)
}

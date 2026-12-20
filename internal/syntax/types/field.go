package types

import (
	"cmp"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks what the declaration of a field says besides its type,
// @[required] and its default value, and the composite literals without it.

// IsRequired reports whether the composite literals of the struct must have a value
// for obj, a field.
func (obj *Var) IsRequired() bool { return obj.Origin().required }

// Default returns the default value of obj, a field, or nil.
func (obj *Var) Default() *DefaultValue { return obj.Origin().value }

// markFields takes what the declaration f says of fields, the ones that it declares.
func (check *Checker) markFields(f *ast.Field, fields []*Var) {
	required := check.attributes(f.Attrs, "a field", "required").Get("required")
	if required != nil && required.Value != nil {
		check.errorf(required.Value, BadDecl, "the attribute required has no value")
	}
	if len(fields) == 0 || required == nil && f.Default == nil {
		return
	}
	if fields[0].name == "_" {
		what := "have a default value"
		if required != nil {
			what = "be required"
		}
		check.errorf(fields[0], BadDecl, "a field called _ cannot %s, since no literal can give it one", what)
		return
	}
	for _, v := range fields {
		v.required = required != nil
	}
	if f.Default == nil || len(f.Names) != 1 { // the parser reports the second one
		return
	}
	if required != nil {
		check.errorf(required, BadDecl, "a required field cannot have a default value, since all the literals have the field")
	}
	d := &DefaultValue{Param: fields[0], Expr: f.Default.Value, scope: check.scope, pos: f.Default.Value.Pos()}
	fields[0].value = d
	env := environment{scope: check.scope, version: check.version}
	check.later(func() {
		defer func(env environment) { check.environment = env }(check.environment)
		check.environment = env
		check.defaultValue(d)
	}).describef(d.Expr, "default value of %s", d.Param.name)
}

// attributes returns list, which can be nil, the attributes of what, after checking
// that they are among known and each of them is there once.
func (check *Checker) attributes(list *ast.Attributes, what string, known ...string) *ast.Attributes {
	if list == nil {
		return nil
	}
	seen := make(map[string]bool)
	for _, a := range list.List {
		switch name := a.Name.Name; {
		case !slices.Contains(known, name):
			check.errorf(a, BadDecl, "unknown attribute %s: %s can have %s", name, what, strings.Join(known, ", "))
		case seen[name]:
			check.errorf(a, BadDecl, "the attribute %s is there twice", name)
		default:
			seen[name] = true
		}
	}
	return list
}

// addFields looks for the fields that lit, a composite literal of type typ, whose
// underlying type is s, does not have. given has the indexes of those that it has
// with their names. Promoted fields are like the others, unless the literal has the
// struct that they are in.
//
// It does nothing in .go files, where goty has no say.
func (check *Checker) addFields(lit *ast.CompositeLit, typ Type, s *Struct, given [][]int) {
	var around []*Named
	if named := asNamed(typ); named != nil {
		around = []*Named{named.Origin()}
	}
	if !marked(s, around) || strings.HasSuffix(check.fset.PositionFor(lit.Pos(), false).Filename, ".go") {
		return
	}
	var missing []string // the required ones
	var required []*Var  // and those of them that the literal can have with their names
	var defaults []*DefaultValue
	old := "" // a promoted one with a default value that this version of Go cannot write
	// visit looks for those of t, which is at path in s, inside the types around. It
	// returns false after an error.
	var visit func(t *Struct, path []int, around []*Named) bool
	visit = func(t *Struct, path []int, around []*Named) bool {
		for i, f := range t.fields {
			index := append(path[:len(path):len(path)], i)
			some := false // whether the literal has a field in f
			has := slices.ContainsFunc(given, func(g []int) bool {
				some = some || len(g) > len(index) && slices.Equal(g[:len(index)], index)
				return slices.Equal(g, index)
			})
			if has {
				continue
			}
			d := f.Default()
			needed := f.IsRequired() && !some
			if needed || d != nil && !d.IsNil() {
				what := "which is required"
				if !needed {
					what = "which has a default value"
				}
				_, at, _ := lookupFieldOrMethod(s, false, check.pkg, f.name, false)
				switch {
				case !f.Exported() && f.pkg != check.pkg && path == nil:
					check.errorf(inNode(lit, lit.Rbrace), InvalidStructLit, "only package %s can have a struct literal of type %s: its field %s, %s, is not exported", f.pkg.name, typ, f.name, what)
					return false
				case !f.Exported() && f.pkg != check.pkg:
					check.errorf(inNode(lit, lit.Rbrace), InvalidStructLit, "missing field %s in struct literal of type %s: its field %s, %s, is not exported by package %s", fieldPath(s, path), typ, f.name, what, f.pkg.name)
					return false
				case needed:
					missing = append(missing, fieldPath(s, index))
					if path == nil || slices.Equal(at, index) && check.allowVersion(go1_27) {
						required = append(required, f)
					}
					continue
				case !slices.Equal(at, index):
					check.errorf(inNode(lit, lit.Rbrace), InvalidStructLit, "missing field %s in struct literal of type %s: its field %s, %s, is hidden by another with the same name", fieldPath(s, path), typ, f.name, what)
					return false
				case path != nil && !check.allowVersion(go1_27):
					old = cmp.Or(old, fieldPath(s, index))
				}
				defaults = append(defaults, d)
			}
			if u, named := embeddedStruct(f); u != nil && !slices.Contains(around, named) && !visit(u, index, with(around, named)) {
				return false
			}
		}
		return true
	}
	if !visit(s, nil, around) {
		return
	}
	switch len(missing) {
	case 0:
		if old != "" {
			check.versionErrorf(inNode(lit, lit.Rbrace), go1_27, "default value of promoted field %s in struct literal of type %s", old, typ)
		}
	case 1:
		check.errorf(inNode(lit, lit.Rbrace), InvalidStructLit, "missing required field %s in struct literal of type %s", missing[0], typ)
	default:
		check.errorf(inNode(lit, lit.Rbrace), InvalidStructLit, "missing required fields %s in struct literal of type %s", strings.Join(missing, ", "), typ)
	}
	if len(missing) > 0 && len(missing) == len(required) && check.Required != nil {
		check.Required[lit] = required
	}
	if defaults != nil && check.Fields != nil {
		check.Fields[lit] = defaults
	}
}

// marked reports whether a field of s, or of the structs embedded in it, is required
// or has a default value. around are the types that s is embedded in.
func marked(s *Struct, around []*Named) bool {
	return slices.ContainsFunc(s.fields, func(f *Var) bool {
		if f.IsRequired() || f.Default() != nil {
			return true
		}
		u, named := embeddedStruct(f)
		return u != nil && !slices.Contains(around, named) && marked(u, with(around, named))
	})
}

// embeddedStruct returns the struct that f, a field, embeds, and its type if it has a
// name, without type arguments: it can only be there again, embedded in itself, if it
// is not valid. The struct is nil if f is not embedded, or is a pointer.
func embeddedStruct(f *Var) (*Struct, *Named) {
	if !f.embedded {
		return nil, nil
	}
	s, _ := f.typ.Underlying().(*Struct)
	if named := asNamed(f.typ); named != nil {
		return s, named.Origin()
	}
	return s, nil
}

// with returns around with named, if it is not nil.
func with(around []*Named, named *Named) []*Named {
	if named == nil {
		return around
	}
	return append(around[:len(around):len(around)], named)
}

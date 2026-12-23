package types

import (
	"cmp"
	"slices"
	"strconv"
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

// marks returns a text that is another one for a field that is required, can be absent, or has
// another default value.
func (obj *Var) marks() string {
	text := ""
	if obj.IsRequired() {
		text = "@"
	}
	if obj.IsOptional() {
		text += "?"
	}
	if d := obj.Default(); d != nil {
		text += "=" + strconv.Itoa(int(d.pos))
	}
	return text
}

// markFields takes what the declaration f says of fields, the ones that it declares.
func (check *Checker) markFields(f *ast.Field, fields []*Var) {
	required := check.attributes(f.Attrs, "a field", "required").Get("required")
	if required != nil && required.Value != nil {
		check.errorf(required.Value, BadDecl, "the attribute required has no value")
	}
	if f.Optional.IsValid() {
		check.markOptional(f, fields, required)
		return
	}
	if len(fields) == 0 || required == nil && f.Default == nil {
		return
	}
	for _, v := range fields {
		if v.name != "_" {
			v.required = required != nil
			continue
		}
		what := "have a default value"
		if required != nil {
			what = "be required"
		}
		check.errorf(v, BadDecl, "a field called _ cannot %s, since no literal can give it one", what)
	}
	if f.Default == nil || len(f.Names) != 1 || fields[0].name == "_" { // the parser reports the second one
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
	if strings.HasSuffix(check.fset.PositionFor(lit.Pos(), false).Filename, ".go") {
		return
	}
	end := inNode(lit, lit.Rbrace)
	if isTypeParam(typ) { // each type of its constraint can have its own
		for t, u := range typeset(typ) {
			s, _ := u.(*Struct)
			if s == nil {
				continue
			}
			if absent := absentFields(t, s, given); len(absent) > 0 {
				what := "is required"
				if !absent[0].needed {
					what = "has a default value"
				}
				check.errorf(end, InvalidStructLit, "missing field %s in struct literal of type %s, a type parameter: it %s in %s", fieldPath(s, absent[0].index), typ, what, t)
				return
			}
		}
		return
	}

	var missing []string // the required ones
	var required []*Var  // and those of them that the literal can have with their names
	var defaults []*DefaultValue
	old := "" // a promoted one with a default value that this version of Go cannot write
	for _, a := range absentFields(typ, s, given) {
		f, path := a.field, a.index[:len(a.index)-1]
		obj, at, _ := lookupFieldOrMethod(typ, false, check.pkg, f.name, false)
		v, _ := obj.(*Var)
		found := v != nil && slices.Equal(at, a.index) // it is not hidden
		reason := ""
		switch {
		case !f.Exported() && f.pkg != check.pkg:
			reason = "is not exported"
		case !found && !(a.needed && check.canName(s, path)):
			reason = "is hidden by another with the same name"
		case a.needed:
			missing = append(missing, fieldPath(s, a.index))
			if len(path) == 0 || found && check.allowVersion(go1_27) {
				required = append(required, f)
			}
			continue
		case len(path) > 0 && !check.allowVersion(go1_27):
			old = cmp.Or(old, fieldPath(s, a.index))
		}
		if reason == "" {
			defaults = append(defaults, f.Default())
			continue
		}
		what := "which is required"
		if !a.needed {
			what = "which has a default value"
		}
		for !check.canName(s, path) {
			path = path[:len(path)-1]
		}
		if len(path) == 0 {
			check.errorf(end, InvalidStructLit, "only package %s can have a struct literal of type %s: its field %s, %s, %s", f.pkg.name, typ, fieldPath(s, a.index), what, reason)
			return
		}
		if !f.Exported() && f.pkg != check.pkg {
			reason += " by package " + f.pkg.name
		}
		check.errorf(end, InvalidStructLit, "missing field %s in struct literal of type %s: its field %s, %s, %s", fieldPath(s, path), typ, fieldPath(s, a.index)[len(fieldPath(s, path))+1:], what, reason)
		return
	}
	switch len(missing) {
	case 0:
		if old != "" {
			check.versionErrorf(end, go1_27, "default value of promoted field %s in struct literal of type %s", old, typ)
		}
	case 1:
		check.errorf(end, InvalidStructLit, "missing required field %s in struct literal of type %s", missing[0], typ)
	default:
		check.errorf(end, InvalidStructLit, "missing required fields %s in struct literal of type %s", strings.Join(missing, ", "), typ)
	}
	if len(missing) > 0 && len(missing) == len(required) && check.Required != nil {
		check.Required[lit] = required
	}
	if defaults != nil && check.Fields != nil {
		check.Fields[lit] = defaults
	}
}

// canName reports whether the package can use the names of all the fields on the path
// in s.
func (check *Checker) canName(s *Struct, path []int) bool {
	for _, i := range path {
		f := s.fields[i]
		if !f.Exported() && f.pkg != check.pkg {
			return false
		}
		s, _ = embeddedStruct(f)
	}
	return true
}

// An absentField is a field with an attribute or a default value that a literal does not
// have.
type absentField struct {
	field  *Var
	index  []int // in the struct of the literal
	needed bool  // whether it is required, and not one with a default value
}

// absentFields returns those of s, the underlying type of typ, for a literal with the
// given ones. It leaves out the ones that are nil by default.
func absentFields(typ Type, s *Struct, given [][]int) (list []absentField) {
	// visit looks for those of t, which is at path in s, inside the types around.
	var visit func(t *Struct, path []int, around []*Named)
	visit = func(t *Struct, path []int, around []*Named) {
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
			if needed := f.IsRequired() && !some; needed || f.Default() != nil && !f.Default().IsNil() {
				list = append(list, absentField{f, index, needed})
				if needed {
					continue
				}
			}
			if u, named := embeddedStruct(f); u != nil && !slices.Contains(around, named) && marked(u, make(map[*Named]bool)) {
				in := around
				if named != nil {
					in = append(around[:len(around):len(around)], named)
				}
				visit(u, index, in)
			}
		}
	}
	if marked(s, make(map[*Named]bool)) {
		var around []*Named
		if named := asNamed(typ); named != nil {
			around = []*Named{named.Origin()}
		}
		visit(s, nil, around)
	}
	return list
}

// marked reports whether a field of s, or of the structs embedded in it, is required
// or has a default value. seen has the types where it did not find any.
func marked(s *Struct, seen map[*Named]bool) bool {
	return slices.ContainsFunc(s.fields, func(f *Var) bool {
		if f.IsRequired() || f.Default() != nil {
			return true
		}
		u, named := embeddedStruct(f)
		if u == nil || named != nil && seen[named] {
			return false
		}
		if named != nil {
			seen[named] = true
		}
		return marked(u, seen)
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

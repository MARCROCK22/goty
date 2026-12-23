package types

import (
	"go/token"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the fields that can be absent, apart from being nil:
//
//	type Patch struct { Email? *string }
//
// In Go, the type of such a field is an instance of a generic one, which goty adds to the package:
//
//	type Field[T any] struct { Set bool; Value T }
//
// That is what the files in Go of the package, and other ones, see. In goty, a literal and an
// assignment give the field a value of T, and only a pattern, or a ??, gets it.

// OptionalName is the name of the type in Go of the fields that can be absent.
const OptionalName = "Field"

// IsOptional reports whether obj, a field, can be absent.
func (obj *Var) IsOptional() bool { return obj.Origin().optional }

// ValueType returns the type of the value of obj, which for a field that can be absent is not
// the one that it has in Go.
func (obj *Var) ValueType() Type {
	if obj.IsOptional() {
		return optionalValue(obj.typ)
	}
	return obj.typ
}

// optionalValue returns T, where typ is the type in Go of a field that can be absent, Field[T].
func optionalValue(typ Type) Type {
	if named := asNamed(typ); named != nil && named.TypeArgs().Len() == 1 {
		return named.TypeArgs().At(0)
	}
	return typ // there is an error in it
}

// declareOptional declares in the package the type of the fields that can be absent, if some file
// has one. It is for when the names of everything else in the source are there.
func (check *Checker) declareOptional() {
	i := slices.IndexFunc(check.files, func(f *ast.File) bool { return f.Optional.IsValid() })
	if i < 0 || check.optional != nil {
		return
	}
	at := check.files[i].Optional
	obj := NewTypeName(at, check.pkg, OptionalName, nil)
	obj.onlyGo = true
	check.optional = optionalType(obj)
	if imp := check.dotImport(OptionalName); imp != nil {
		err := check.newError(DuplicateDecl)
		err.addf(imp, "a field that can be absent has in Go a type called %s, and package %s has something with that name too: import it with a name, and not with a dot", OptionalName, imp.imported.name)
		err.addf(atPos(at), "a field that can be absent")
		err.report()
		return
	}
	alt, file := check.declaration(OptionalName), check.declaresElsewhere(OptionalName)
	if alt != nil || file != "" {
		err := check.newError(DuplicateDecl)
		where := ""
		if alt == nil {
			where = ": " + file + " declares it"
		}
		err.addf(atPos(at), "a field that can be absent has in Go a type called %s, so the package cannot have something else with that name%s", OptionalName, where)
		if alt != nil {
			err.addAltDecl(alt)
		}
		err.report()
		return
	}
	check.declare(check.pkg.scope, nil, obj, nopos)
}

// optionalType returns the type of the fields that can be absent, which obj is.
func optionalType(obj *TypeName) *Named {
	pos, pkg := obj.pos, obj.pkg
	param := func() *TypeParam { return NewTypeParam(NewTypeName(pos, pkg, "T", nil), universeAny.Type()) }
	named := NewNamed(obj, nil, nil)
	T := param()
	named.SetTypeParams([]*TypeParam{T})
	named.SetUnderlying(NewStruct([]*Var{NewField(pos, pkg, "Set", Typ[Bool], false), NewField(pos, pkg, "Value", T, false)}, nil))

	result := func(typ Type) *Var { return newVar(ResultVar, pos, pkg, "", typ) }
	bytes := NewSlice(universeByte)
	for _, m := range []struct {
		name            string
		pointer         bool
		params, results *Tuple
	}{
		{name: "UnmarshalJSON", pointer: true, params: NewTuple(newVar(ParamVar, pos, pkg, "data", bytes)), results: NewTuple(result(universeError))},
		{name: "MarshalJSON", results: NewTuple(result(bytes), result(universeError))},
		{name: "IsZero", results: NewTuple(result(Typ[Bool]))},
	} {
		T := param()
		inst, _ := Instantiate(nil, named, []Type{T}, false)
		if m.pointer {
			inst = NewPointer(inst)
		}
		sig := NewSignatureType(newVar(RecvVar, pos, pkg, "f", inst), []*TypeParam{T}, nil, m.params, m.results, false)
		named.AddMethod(NewFunc(pos, pkg, m.name, sig))
	}
	return named
}

// declaration returns what the package, or one of its files, declares with name, or nil: see isDeclared.
func (check *Checker) declaration(name string) Object {
	if obj := check.pkg.scope.Lookup(name); obj != nil {
		return obj
	}
	if check.isDeclared(name) {
		for _, file := range check.pkg.scope.children {
			if obj := file.Lookup(name); obj != nil {
				return obj
			}
		}
	}
	return nil
}

// isOptionalType reports whether obj, which can be of another package, is the type of the fields that can be absent.
func isOptionalType(obj Object) bool {
	named := asNamed(obj.Type())
	if named == nil || obj.Name() != OptionalName || named.TypeParams().Len() != 1 {
		return false
	}
	s, ok := named.Underlying().(*Struct)
	return ok && len(s.fields) == 2 && s.fields[0].name == "Set" && s.fields[1].name == "Value"
}

// dotImport returns the import with a dot that brings name to a file of the package, or nil.
func (check *Checker) dotImport(name string) *PkgName {
	for _, file := range check.pkg.scope.children {
		if imp := check.dotImportMap[dotImportKey{file, name}]; imp != nil {
			return imp
		}
	}
	return nil
}

// declaresElsewhere returns the name of a file of the package that is not checked, such as one for another
// platform, and declares name, or "".
func (check *Checker) declaresElsewhere(name string) string {
	if check.conf.Published != nil && check.conf.Published() != nil {
		return "" // the files in Go of the package have the translation of these ones
	}
	if check.conf.Others != nil {
		for _, f := range check.conf.Others() {
			if f.Declares(name) {
				return f.File
			}
		}
	}
	return ""
}

// withoutOptional returns cycle, one of types where the one at start is the first one, without those of the
// fields that can be absent, which are not in the source.
func (check *Checker) withoutOptional(cycle []Object, start int) ([]Object, int) {
	var list []Object
	for i := range cycle {
		obj := cycle[(start+i)%len(cycle)]
		if named := asNamed(obj.Type()); named == nil || check.optional == nil || named.Origin() != check.optional {
			list = append(list, obj)
		}
	}
	if len(list) == 0 {
		return cycle, start
	}
	return list, 0
}

// optionalField returns the type and the tag in Go of the fields that f declares, which can be
// absent and whose values have the type typ.
func (check *Checker) optionalField(f *ast.Field, typ Type, tag string) (Type, string) {
	check.verifyVersionf(atPos(f.Optional), go1_24, "a field that can be absent")
	if !isValid(typ) || check.optional == nil {
		return typ, tag
	}
	if token.IsExported(f.Names[0].Name) {
		if _, options, _ := strings.Cut(reflect.StructTag(tag).Get("json"), ","); slices.Contains(strings.Split(options, ","), "string") {
			check.later(func() { // the constraint of a type parameter has to be ready
				if isQuoted(typ) {
					check.errorf(f.Tag, BadDecl, "encoding/json does not see the option string in a field that can be absent, and would write a value without quotes")
				}
			}).describef(f.Tag, "option string")
		}
		tag = OmitZero(tag)
	}
	inst := check.instance(f.Type.Pos(), check.optional, []Type{typ}, nil, check.context())
	if named, ok := inst.(*Named); ok {
		check.later(func() { check.validType(named) }).describef(f, "field that can be absent, of type %s", typ)
	}
	return inst, tag
}

// isQuoted reports whether encoding/json writes the values of typ between quotes in a field with the option string, or
// those of a type that typ, a type parameter, can be.
func isQuoted(typ Type) bool {
	if p, ok := typ.Underlying().(*Pointer); ok {
		typ = p.base
	}
	if tpar, ok := Unalias(typ).(*TypeParam); ok {
		return !underIs(tpar, func(u Type) bool { return u != nil && !isQuoted(u) })
	}
	b, ok := typ.Underlying().(*Basic)
	return ok && b.info&(IsBoolean|IsInteger|IsFloat|IsString) != 0
}

// otherOptional returns why V and T are not the same type if they look so: they are of two packages, and have fields
// that can be absent. Otherwise it returns "".
func (check *Checker) otherOptional(V, T Type) string {
	if text := TypeString(V, check.qualifier); text != TypeString(T, check.qualifier) || !strings.Contains(text, "? ") {
		return ""
	}
	return "the type of a field that can be absent is not the same in two packages"
}

// OmitZero returns tag, that of a field, with what makes encoding/json leave the field out of what
// it writes if it is absent. It is the same one if it has it, or if the field is never written.
func OmitZero(tag string) string {
	const key, option = `json:"`, "omitzero"
	// This is how reflect.StructTag looks for a key.
	for i := 0; i < len(tag); {
		for i < len(tag) && tag[i] == ' ' {
			i++
		}
		start := i
		for i < len(tag) && tag[i] > ' ' && tag[i] != ':' && tag[i] != '"' && tag[i] != 0x7f {
			i++
		}
		if i == start && i < len(tag) || i+1 >= len(tag) && i > start || i+1 < len(tag) && (tag[i] != ':' || tag[i+1] != '"') {
			return key + "," + option + `" ` + tag // it is not one that encoding/json understands
		}
		if i >= len(tag) {
			break
		}
		end := i + 2
		for end < len(tag) && tag[end] != '"' {
			if tag[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(tag) {
			return key + "," + option + `" ` + tag
		}
		if tag[start:i+2] == key {
			value, err := strconv.Unquote(tag[i+1 : end+1])
			_, options, _ := strings.Cut(value, ",")
			if err != nil || value == "-" || slices.Contains(strings.Split(options, ","), option) {
				return tag
			}
			comma := ","
			if strings.HasSuffix(value, ",") {
				comma = ""
			}
			return tag[:end] + comma + option + tag[end:]
		}
		i = end + 1
	}
	if tag != "" {
		tag += " "
	}
	return tag + key + "," + option + `"`
}

// markOptional takes from the declaration f that fields, the ones that it declares, can be absent. required
// is the attribute that says that they are never absent, if it is there.
func (check *Checker) markOptional(f *ast.Field, fields []*Var, required *ast.Attribute) {
	for _, v := range fields {
		if v.name == "_" {
			check.errorf(v, BadDecl, "a field called _ cannot be absent, since no pattern can ask for it")
			continue
		}
		v.optional, v.tag = true, unquotedTag(f.Tag)
	}
	if required != nil {
		check.errorf(required, BadDecl, "a field that can be absent cannot be required")
	}
	if f.Default != nil {
		check.errorf(f.Default.Value, BadDecl, "a field that can be absent cannot have a default value: with it, the field would never be absent")
		check.use(f.Default.Value)
	}
}

// unquotedTag returns the text of tag, which can be nil.
func unquotedTag(tag *ast.BasicLit) string {
	if tag == nil {
		return ""
	}
	text, _ := strconv.Unquote(tag.Value)
	return text
}

// typeToGive returns the type of the value that a literal gives to v, a field.
func (check *Checker) typeToGive(v *Var) Type {
	if v.IsOptional() && check.inGoty() {
		return v.ValueType()
	}
	return v.typ
}

// letAbsent says that the code that is about to be checked is e, which gives a value to e if it is a
// field that can be absent, or says what to do if it is. It does nothing if given is not set.
func (check *Checker) letAbsent(e ast.Expr, given bool) {
	s, ok := ast.Unparen(e).(*ast.SelectorExpr)
	if !ok || !given {
		return
	}
	if check.asked == nil {
		check.asked = make(map[*ast.SelectorExpr]string)
	}
	check.asked[s] = "" // it is not known if it can be absent
}

// isOptional reports whether e, which has been checked after letAbsent, is a field that can be absent.
func (check *Checker) isOptional(e ast.Expr) bool {
	s, ok := e.(*ast.SelectorExpr)
	return ok && check.asked[s] != ""
}

// askOptional reports whether e, which is v, a field that can be absent of a value of type typ, can be
// there, without a pattern that asks whether it is present.
func (check *Checker) askOptional(e *ast.SelectorExpr, typ Type, v *Var) bool {
	if !check.inGoty() {
		return true
	}
	usage := check.usageOf(e.X, typ, v)
	if _, ok := check.asked[e]; !ok {
		if !hasNil(v.ValueType()) {
			usage += check.sprintf(", or say what to use without it: %s ?? v", ast.Expr(e))
		}
		check.errorf(e.Sel, InvalidPattern, "%s can be absent: ask for it with %s", ast.Expr(e), usage)
		return false
	}
	check.asked[e] = usage
	if check.Optionals != nil {
		check.Optionals[e] = true
	}
	return true
}

// usageOf returns the code that asks x, of type typ, for v, a field that can be absent.
func (check *Checker) usageOf(x ast.Expr, typ Type, v *Var) string {
	name := lowerFirst(v.name)
	if name == v.name || token.IsKeyword(name) || scanner.IsKeyword(name) {
		name = "v"
	}
	if p, ok := typ.Underlying().(*Pointer); ok {
		typ = p.base
	}
	if t, ok := ast.Unparen(x).(*ast.TryExpr); ok && check.skipping[t] {
		x = t.X // the pattern of a struct asks whether the pointer is nil
	}
	if asNamed(typ) == nil {
		return "is, which needs a name for the type of " + ExprString(x)
	}
	return check.sprintf("%s is %s{%s: %s}", x, typ, v.name, name)
}

// onlyAbsent reports whether the value of x, a field that can be absent and the left of op, is missing
// only if it is. If not, it reports the error.
func (check *Checker) onlyAbsent(x *operand, e ast.Expr, op string) bool {
	if !hasNil(x.typ()) {
		return true
	}
	check.errorf(x, InvalidCall, "the left of %s can be absent, or present and nil, which would be the same for it: ask for it with %s", op, check.asked[e.(*ast.SelectorExpr)])
	return false
}

// The values of a match for which a field is absent. There is no pattern for them alone, but one after those
// for when the field is present, without it, gets them.

// absent returns the fields that are absent in v, those of a missing pattern. If v is for the values of a match on
// several, tuple has them.
func (v *values) absent(tuple []ast.Expr) (list []string) {
	all := make([][]string, len(v.data)) // those of each part
	several := -1                        // how many parts have some, but for one
	for i, d := range v.data {
		if d.kind == AbsentPattern {
			all[i] = []string{""}
		} else {
			all[i] = d.absent(nil)
		}
		if len(all[i]) > 0 {
			several++
		}
	}
	for i, names := range all {
		in := ""
		switch {
		case v.kind == StructPattern && !(v.data[i].kind == StructPattern && v.data[i].obj == nil): // or else they are promoted
			in = v.typ.Underlying().(*Struct).fields[i].name
		case v.kind == StructPattern || several < 1:
		case v.kind == ListPattern:
			in = "[" + strconv.Itoa(i) + "]"
		case i < len(tuple):
			in = ExprString(tuple[i])
		case v.variant != nil && i < len(v.variant.params):
			in = v.variant.params[i]
		}
		for _, name := range names {
			if in != "" && name != "" {
				name = "." + name
			}
			list = append(list, in+name)
		}
	}
	return list
}

// absentText returns what the message of an error says of the fields that are absent in a missing pattern.
func absentText(names []string) string {
	switch n := len(names) - 1; {
	case n < 0:
		return ""
	case n == 0:
		return " (where " + names[0] + " is absent)"
	default:
		return " (where " + strings.Join(names[:n], ", ") + " and " + names[n] + " are absent)"
	}
}

// addMissing adds to list, those of patterns without an arm, the one of v. The code for it has nothing of the
// fields that are absent, so that it can have values of others, which must come before it.
func addMissing(list []MissingPattern, v *values) []MissingPattern {
	if len(v.absent(nil)) > 0 {
		v = v.withoutAbsent()
	}
	for i, p := range list {
		if v.pattern(true, nil) == p.values.pattern(true, nil) {
			return list
		}
		if p.values.have(v) {
			return slices.Insert(list, i, MissingPattern{v})
		}
	}
	return append(list, MissingPattern{v})
}

// withoutAbsent returns v with any value in the place of the fields that are absent.
func (v *values) withoutAbsent() *values {
	if v.kind == AbsentPattern {
		return anyValue
	}
	w := *v
	w.data = slices.Clone(v.data)
	for i, d := range w.data {
		w.data[i] = d.withoutAbsent()
	}
	return &w
}

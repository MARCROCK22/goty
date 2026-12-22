package types

import (
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// The attributes of the enums without data, and of their variants. With @[flag], each
// variant without a value is a bit, so that a value can have several, and there is a
// method to ask for them:
//
//	func (p Perm) Has(flags Perm) bool
//
// With @[json], there are the methods that encoding/json, and others, use for text. The
// names are those of the variants, unless their attributes say another one:
//
//	func (p Perm) MarshalText() ([]byte, error)
//	func (p *Perm) UnmarshalText(text []byte) error

// IsFlag reports whether the variants of the enum are bits, of which a value can have
// several.
func (e *Enum) IsFlag() bool { return e.flag }

// IsJSON reports whether the enum has names in JSON.
func (e *Enum) IsJSON() bool { return e.json }

// Gives reports whether the declaration of the enum, without data, gives it the method
// with the given name.
func (e *Enum) Gives(method string) bool { return slices.Contains(e.gives, method) }

// Flags returns the variants that are one bit.
func (e *Enum) Flags() []*Variant {
	var list []*Variant
	for _, v := range e.variants {
		if bits, ok := v.bits(); ok && bits != 0 && bits&(bits-1) == 0 {
			list = append(list, v)
		}
	}
	return list
}

// JSON returns the name of the variant in JSON.
func (v *Variant) JSON() string {
	if a := v.decl.Attrs.Get("json"); a != nil {
		if name, ok := stringLit(a.Value); ok {
			return name
		}
	}
	return v.Name()
}

// IsZero reports whether the value of the variant, of an enum without data, is zero.
func (v *Variant) IsZero() bool {
	bits, ok := v.bits()
	return ok && bits == 0
}

// bits returns the value of the variant, of an enum without data, unless it is negative
// or has an error.
func (v *Variant) bits() (uint64, bool) {
	c, _ := v.obj.(*Const)
	if c == nil || c.val.Kind() != constant.Int {
		return 0, false
	}
	return constant.Uint64Val(c.val)
}

// stringLit returns the value of e if it is the literal of a string.
func stringLit(e ast.Expr) (string, bool) {
	lit, _ := ast.Unparen(e).(*ast.BasicLit)
	if lit == nil || lit.Kind != token.STRING {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

// enumAttributes checks the attributes of an enum and of its variants.
func (check *Checker) enumAttributes(enum *Enum) {
	known := []string{"flag", "json"}
	list := check.attributes(enum.decl.Attrs, "an enum", append(known, "implements")...)
	unknown := list != nil && slices.ContainsFunc(list.List, func(a *ast.Attribute) bool {
		return !slices.Contains(known, a.Name.Name) && a.Name.Name != "implements"
	})
	for _, name := range known {
		switch a := list.Get(name); {
		case a == nil:
		case enum.HasData():
			check.errorf(a, BadDecl, "an enum with data cannot have the attribute %s: in Go, it is an interface", name)
		case a.Value != nil && name == "json":
			check.errorf(a.Value, BadDecl, "the attribute json of an enum has no value: its variants can have one")
		case a.Value != nil:
			check.errorf(a.Value, BadDecl, "the attribute %s has no value", name)
		}
	}
	names := make(map[string]*Variant)
	for _, v := range enum.variants {
		a := check.attributes(v.decl.Attrs, "a variant", "json").Get("json")
		if enum.HasData() {
			if a != nil {
				check.error(a, BadDecl, "a variant of an enum with data cannot have the attribute json: in Go, it is a struct")
			}
			continue
		}
		switch {
		case a == nil:
		case a.Value == nil:
			check.errorf(a, BadDecl, "the attribute json of a variant needs its name: @[json: %q]", lowerFirst(v.Name()))
			continue
		case !enum.json && unknown:
			continue // it can be json, not well written
		case !enum.json:
			check.errorf(a, BadDecl, "the attribute json of a variant needs another one before the enum: @[json]")
			continue
		default:
			if _, ok := stringLit(a.Value); !ok {
				check.errorf(a.Value, BadDecl, "the name of a variant in JSON must be a literal of a string, not %s", a.Value)
				check.use(a.Value)
				continue
			}
		}
		if !enum.json {
			continue
		}
		name := v.JSON()
		var at positioner = v.decl.Name
		if a != nil {
			at = a.Value
		}
		switch alt := names[name]; {
		case alt != nil:
			check.errorf(at, DuplicateDecl, "variants %s and %s have the same name in JSON, %q", alt.Name(), v.Name(), name)
		case !utf8.ValidString(name):
			check.errorf(at, BadDecl, "the name of a variant in JSON must be valid UTF-8: %q", name)
		case enum.flag && strings.Contains(name, "|"):
			check.errorf(at, BadDecl, "the name of a flag in JSON cannot have |, which is between the names of several: %q", name)
		default:
			names[name] = v
		}
	}
}

// enumMethods gives an enum without data the methods that it has without declaring
// them: String, unless the package declares it, and those of its attributes.
func (check *Checker) enumMethods(named *Named, enum *Enum) {
	pos := enum.decl.Name.Pos()
	param := func(name string, typ Type) *Var { return newVar(ParamVar, pos, check.pkg, name, typ) }
	result := func(typ Type) *Var { return newVar(ResultVar, pos, check.pkg, "", typ) }
	bytes := NewSlice(universeByte)
	for _, m := range []struct {
		name, attr      string // attr is the attribute that gives it, or ""
		given           bool
		pointer         bool
		params, results *Tuple
	}{
		{name: "String", given: true, results: NewTuple(result(Typ[String]))},
		{name: "Has", attr: "flag", given: enum.flag, params: NewTuple(param("flags", named)), results: NewTuple(result(Typ[Bool]))},
		{name: "MarshalText", attr: "json", given: enum.json, results: NewTuple(result(bytes), result(universeError))},
		{name: "UnmarshalText", attr: "json", given: enum.json, pointer: true, params: NewTuple(param("text", bytes)), results: NewTuple(result(universeError))},
	} {
		if !m.given {
			continue
		}
		if i := named.methodIndex(m.name, false); i >= 0 {
			if m.attr != "" {
				check.errorf(named.Method(i), DuplicateMethod, "method %s.%s already declared: the attribute %s of the enum gives it one", enum.obj.name, m.name, m.attr)
			}
			continue
		}
		var recv Type = named
		if m.pointer {
			recv = NewPointer(named)
		}
		sig := NewSignatureType(newVar(RecvVar, pos, check.pkg, "", recv), nil, nil, m.params, m.results, false)
		named.AddMethod(NewFunc(pos, check.pkg, m.name, sig))
		enum.gives = append(enum.gives, m.name)
	}
}

// flagConst gives the value of a variant without one of an enum whose variants are
// flags: the bit after the highest one of those before it.
func (check *Checker) flagConst(obj *Const, v *Variant) {
	bit := 0
	for i := slices.Index(v.enum.variants, v) - 1; i >= 0; i-- {
		before := v.enum.variants[i]
		c := before.obj.(*Const)
		check.objDecl(c)
		check.addDeclDep(c) // so that a cycle is an error
		val := constant.ToInt(c.val)
		if val.Kind() != constant.Int {
			return // an error was reported
		}
		bit = max(bit, constant.BitLen(val))
		if before.decl.Value == nil {
			break // it is the highest one
		}
	}
	typ := obj.typ.Underlying().(*Basic)
	val := constant.Shift(constant.MakeInt64(1), token.SHL, uint(bit))
	if !representableConst(val, check, typ, nil) {
		check.errorf(v.decl.Name, NumericOverflow, "the flag %s does not fit in %s: it is the bit %d", v.Name(), typ, bit)
		return
	}
	obj.val = val
}

// flagValues checks the values of the variants of an enum that are flags: each one is
// zero, a bit, or several that other variants have alone.
func (check *Checker) flagValues(enum *Enum) {
	var all uint64
	for _, v := range enum.variants {
		check.objDecl(v.obj)
		if constant.ToInt(v.obj.(*Const).val).Kind() != constant.Int {
			return // an error was reported
		}
	}
	for _, v := range enum.Flags() {
		bits, _ := v.bits()
		all |= bits
	}
	for _, v := range enum.variants {
		bits, ok := v.bits()
		switch rest := bits &^ all; {
		case !ok:
			check.errorf(v.decl.Value, BadDecl, "the value of %s, a flag, cannot be negative", v.Name())
		case rest != 0:
			check.errorf(v.decl.Value, BadDecl, "the value of %s has a bit that no flag is, %d", v.Name(), rest&-rest)
		case bits != 0 && enum.json && v.JSON() == "":
			check.errorf(v.decl.Attrs.Get("json").Value, BadDecl, "the name of a flag in JSON cannot be empty, unless its value is zero")
		}
	}
}

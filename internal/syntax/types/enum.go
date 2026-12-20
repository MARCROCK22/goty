package types

import (
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the declarations of enums and the uses of their
// variants.

// An Enum describes a type declared as an enum. Without data,
//
//	enum Level { Debug, Info }
//
// declares the type Level, of underlying type int, and the constants LevelDebug
// and LevelInfo. With data,
//
//	enum Shape { Circle(r float64), Empty }
//
// declares the interface Shape and, for each variant, a struct type that
// implements it: ShapeCircle, with a field R, and ShapeEmpty. The methods of
// Shape are those that the package declares for it, and isShape, which no type
// outside the package has.
//
// These names are for code in Go. In goty, they do not exist: a variant is
// Level.Debug. If the package has something else with one of them, the enum takes
// another: LevelDebug_.
type Enum struct {
	decl     *ast.EnumDecl
	obj      *TypeName
	variants []*Variant
	methods  []*EnumMethod
	gives    []string // the methods of an enum without data that the package does not declare
	marker   string   // the method that only the variants have, if it has data

	flag, json bool // it has these attributes, and no data
}

// A Variant describes a variant of an enum.
type Variant struct {
	decl   *ast.Variant
	enum   *Enum
	obj    Object   // a *Const, or a *TypeName if the enum has data
	params []string // the names of its data
	fields []string // those of the fields for each one, which are exported
}

// An EnumMethod is a method that the package declares for an enum with data.
type EnumMethod struct {
	fun  *Func  // as declared
	name string // of the function that has the body
}

// EnumOf returns the enum that declares the type t, which can be an instance
// of a generic one. It returns nil if t is another type.
func EnumOf(t Type) *Enum {
	if n, _ := Unalias(t).(*Named); n != nil {
		return n.Origin().obj.enum
	}
	return nil
}

// Obj returns the name of the type.
func (e *Enum) Obj() *TypeName { return e.obj }

// Decl returns the declaration of the enum.
func (e *Enum) Decl() *ast.EnumDecl { return e.decl }

// Variants returns the variants in the order of the declaration.
func (e *Enum) Variants() []*Variant { return e.variants }

// HasData reports whether the enum has variants with data, so that its type is
// an interface.
func (e *Enum) HasData() bool { return e.decl.HasData() }

// Methods returns the methods that the package declares for an enum with data.
func (e *Enum) Methods() []*EnumMethod { return e.methods }

// Marker returns the name of the method that only the variants of an enum with
// data have.
func (e *Enum) Marker() string { return e.marker }

// Variant returns the variant with the given name, or nil.
func (e *Enum) Variant(name string) *Variant {
	for _, v := range e.variants {
		if v.Name() == name {
			return v
		}
	}
	return nil
}

// VariantOf returns the variant that obj, its constant or its type, is in Go. It
// returns nil if obj is something else.
func VariantOf(obj Object) *Variant {
	if obj == nil || obj.Pkg() == nil {
		return nil
	}
	find := func(e *Enum) *Variant {
		if e != nil {
			for _, v := range e.variants {
				if v.obj == obj {
					return v
				}
			}
		}
		return nil
	}
	switch obj := obj.(type) {
	case *Const:
		return find(EnumOf(obj.typ))
	case *TypeName:
		for i := range obj.name {
			if enum, _ := obj.pkg.scope.Lookup(obj.name[:i]).(*TypeName); enum != nil {
				if v := find(EnumOf(enum.typ)); v != nil {
					return v
				}
			}
		}
	}
	return nil
}

func (v *Variant) Name() string       { return v.decl.Name.Name }
func (v *Variant) Decl() *ast.Variant { return v.decl }
func (v *Variant) Enum() *Enum        { return v.enum }
func (v *Variant) Obj() Object        { return v.obj }
func (v *Variant) Params() []string   { return v.params }

// Fields returns the names that the data has in Go.
func (v *Variant) Fields() []string { return v.fields }

// String returns the variant as in an expression: Level.Warn.
func (v *Variant) String() string { return variantString(v, nil) }

// variantString returns the code for the variant v where the names of the packages
// are those that qf says, or with none if it is nil.
func variantString(v *Variant, qf Qualifier) string {
	name := v.enum.obj.name + "." + v.Name()
	if qf != nil {
		if pkg := qf(v.enum.obj.pkg); pkg != "" {
			return pkg + "." + name
		}
	}
	return name
}

func (m *EnumMethod) Func() *Func  { return m.fun }
func (m *EnumMethod) Name() string { return m.name }

// upperFirst returns name with its first letter in upper case. If that is not
// possible, it returns name.
func upperFirst(name string) string { return mapFirst(name, unicode.ToUpper) }

func lowerFirst(name string) string { return mapFirst(name, unicode.ToLower) }

func mapFirst(name string, f func(rune) rune) string {
	r, n := utf8.DecodeRuneInString(name)
	return string(f(r)) + name[n:]
}

type enumDecl struct{ decl *ast.EnumDecl }

func (d enumDecl) node() ast.Node { return d.decl }

// collectEnum declares the objects of an enum in the package.
func (check *Checker) collectEnum(d *ast.EnumDecl, file *Scope) {
	obj := NewTypeName(d.Name.Pos(), check.pkg, d.Name.Name, nil)
	enum := &Enum{decl: d, obj: obj}
	if !d.HasData() {
		enum.flag = d.Attrs.Get("flag") != nil
		enum.json = d.Attrs.Get("json") != nil
	}
	obj.enum = enum
	check.declarePkgObj(d.Name, obj, &declInfo{file: file, version: check.version, enum: enum})
	if check.objMap[obj] == nil {
		return // no type can have this name, and an error was reported
	}

	names := make(map[string]*Variant)
	for i, vd := range d.Variants {
		name := vd.Name.Name
		if name == "_" {
			continue // the parser reported an error
		}
		if !token.IsExported(name) {
			// In a pattern, such a name is a variable.
			check.errorf(vd.Name, BadDecl, "the name of a variant must begin with an upper case letter: %s", upperFirst(name))
		}
		if alt := names[name]; alt != nil {
			err := check.newError(DuplicateDecl)
			err.addf(vd.Name, "variant %s of %s redeclared", name, d.Name.Name)
			err.addf(alt.decl.Name, "other declaration of %s", name)
			err.report()
			continue
		}
		v := &Variant{decl: vd, enum: enum}
		names[name] = v
		enum.variants = append(enum.variants, v)

		if d.HasData() {
			obj := NewTypeName(vd.Name.Pos(), check.pkg, "", nil)
			obj.onlyGo = true
			v.obj = obj
		} else {
			obj := NewConst(vd.Name.Pos(), check.pkg, "", nil, constant.MakeInt64(int64(i)))
			obj.onlyGo = true
			v.obj = obj
		}
		check.variants = append(check.variants, v)
		check.recordDef(vd.Name, v.obj)
		check.objMap[v.obj] = &declInfo{file: file, version: check.version, init: vd.Value, enum: enum, variant: v}
		v.obj.setOrder(uint32(len(check.objMap)))
	}
}

// declareVariants declares in the package the variants of its enums. It is for when the
// names of everything else are there, because they take others: what is called
// LevelDebug in the source has nothing to do with Level.Debug.
func (check *Checker) declareVariants() {
	for _, v := range check.variants {
		name := v.enum.obj.name + v.Name()
		for check.isTaken(v.enum, name) {
			name += "_"
		}
		switch obj := v.obj.(type) {
		case *Const:
			obj.name = name
		case *TypeName:
			obj.name = name
		}
		check.declare(check.pkg.scope, nil, v.obj, nopos)
	}
	check.variants = nil
}

// isTaken reports whether the package has something called name, or is going to have it
// with its tests or in another platform. The names that enum adds are the same in all of
// those cases, so they count too, although what is checked does not have them.
func (check *Checker) isTaken(enum *Enum, name string) bool {
	return check.isDeclared(name) || check.conf.IsTaken != nil && check.conf.IsTaken(enum.obj.name, name)
}

// markerOf returns the name of the method that only the variants of enum have, which
// nothing else of the package has.
func (check *Checker) markerOf(enum *Enum) string {
	if check.methodNames == nil { // those of the package, and the other markers
		check.methodNames = make(map[string]bool)
		for _, file := range check.files {
			if check.inTest(file.Package) {
				continue // the names in Go cannot depend on what not all have, and these clash with nothing
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.FuncDecl:
					if n.Recv != nil {
						check.methodNames[n.Name.Name] = true
					}
				case *ast.InterfaceType:
					if n.Methods != nil {
						for _, m := range n.Methods.List {
							for _, name := range m.Names {
								check.methodNames[name.Name] = true
							}
						}
					}
				}
				return true
			})
		}
	}
	name := "is" + upperFirst(enum.obj.name)
	for check.methodNames[name] {
		name += "_"
	}
	check.methodNames[name] = true
	return name
}

// nameInGoty returns, for the message of an error, how goty writes name if pkg has a variant
// with that name in Go. Otherwise, it returns nothing.
func (check *Checker) nameInGoty(pkg *Package, name string) string {
	obj := pkg.scope.Lookup(name)
	for tail := "_"; obj == nil && tail != "____"; tail += "_" { // it can have another because of a test
		obj = pkg.scope.Lookup(name + tail)
	}
	if obj == nil || !check.isHidden(obj) {
		return ""
	}
	v := VariantOf(obj)
	if v == nil {
		return ""
	}
	prefix := ""
	if pkg != check.pkg {
		prefix = pkg.name + "."
	}
	return " (in goty, it is " + prefix + v.String() + ")"
}

// sourceName returns the name of obj, which the package declares, in the source: Level.Debug
// for a variant.
func (check *Checker) sourceName(obj Object) string {
	if d := check.objMap[obj]; d != nil && d.variant != nil {
		return d.variant.String()
	}
	return obj.Name()
}

// hasMethod reports whether the package declares the method for enum.
func (check *Checker) hasMethod(enum *Enum, name string) bool {
	return slices.ContainsFunc(check.methods[enum.obj], func(m *Func) bool { return m.name == name })
}

// rhs returns the type that the declaration of a type gives it, or nil. An enum
// with data has none, even if its declaration has one by mistake.
func (d *declInfo) rhs() ast.Expr {
	switch {
	case d.tdecl != nil:
		return d.tdecl.Type
	case d.variant == nil && !d.enum.HasData():
		return d.enum.decl.Type
	}
	return nil
}

// isAlias reports whether d is the declaration of an alias.
func (d *declInfo) isAlias() bool { return d.tdecl != nil && d.tdecl.Assign.IsValid() }

// variantDecl type-checks the declaration of obj if it is the type of a
// variant, which the declaration of its enum includes. It reports whether it
// is.
func (check *Checker) variantDecl(obj Object) bool {
	if _, ok := obj.(*TypeName); !ok {
		return false
	}
	d := check.objMap[obj]
	if d == nil || d.variant == nil {
		return false
	}
	check.objDecl(d.enum.obj)
	return true
}

// enumDecl type-checks the declaration of an enum.
func (check *Checker) enumDecl(enum *Enum) {
	named := check.newNamed(enum.obj, nil, nil)
	check.validLater(named)
	check.enumAttributes(enum)
	if enum.HasData() {
		check.dataEnum(named, enum)
	} else {
		check.plainEnum(named, enum)
	}
}

func (check *Checker) validLater(named *Named) {
	check.later(func() {
		if isValid(named.obj.typ) {
			check.validType(named)
		}
	}).describef(named.obj, "validType(%s)", named.obj.Name())
}

// plainEnum type-checks the declaration of an enum without data.
func (check *Checker) plainEnum(named *Named, enum *Enum) {
	d := enum.decl
	if d.TypeParams != nil {
		check.error(d.TypeParams, BadDecl, "an enum without data cannot have type parameters")
	}
	if d.Type == nil {
		named.fromRHS = Typ[Int]
	} else {
		named.fromRHS = check.declaredType(d.Type, enum.obj)
		check.later(func() {
			if isValid(named.Underlying()) && !isInteger(named) {
				check.errorf(d.Type, InvalidConstType, "the type of an enum must be an integer type, not %s", d.Type)
			}
		}).describef(d.Type, "check type of enum")
	}

	for _, m := range check.methods[enum.obj] {
		if m.name == "String" {
			check.canDeclareMethod(enum, m)
		}
	}
	check.collectMethods(enum.obj)
	check.enumMethods(named, enum)

	if enum.flag {
		check.later(func() {
			check.distinctValues(enum)
			check.flagValues(enum)
		}).describef(d, "check values of flags")
	} else if enum.hasValues() {
		for _, v := range enum.variants {
			if v.decl.Value == nil {
				check.errorf(v.decl.Name, BadDecl, "variant %s must have a value, as others of %s do", v.Name(), enum.obj.name)
				break
			}
		}
		check.later(func() { check.distinctValues(enum) }).describef(d, "check values of enum")
	}
}

// hasValues reports whether some variant has a value.
func (e *Enum) hasValues() bool {
	for _, v := range e.variants {
		if v.decl.Value != nil {
			return true
		}
	}
	return false
}

// distinctValues reports the variants that have the value of a previous one.
func (check *Checker) distinctValues(enum *Enum) {
	seen := make(map[string]*Variant)
	for _, v := range enum.variants {
		c := v.obj.(*Const)
		check.objDecl(c)
		if c.val.Kind() == constant.Unknown {
			continue
		}
		val := c.val.ExactString()
		if alt := seen[val]; alt != nil {
			check.errorf(v.decl.Value, DuplicateCase, "variants %s and %s have the same value, %s", alt.Name(), v.Name(), val)
			continue
		}
		seen[val] = v
	}
}

// variantConst type-checks a variant of an enum without data.
func (check *Checker) variantConst(obj *Const, v *Variant) {
	val := obj.val
	obj.val = constant.MakeUnknown()

	check.objDecl(v.enum.obj)
	typ := v.enum.obj.typ
	if !isValid(typ) || !check.isComplete(typ) || !isInteger(typ) {
		obj.typ = Typ[Invalid] // an error was reported, or will be
		return
	}
	switch {
	case v.decl.Value != nil:
		// The variants are the constants of one declaration.
		defer func(iota constant.Value) { check.iota = iota }(check.iota)
		check.iota = val
		obj.typ = typ
		var x operand
		check.expr(nil, &x, v.decl.Value)
		check.initConst(obj, &x)
	case v.enum.flag:
		obj.typ = typ
		check.flagConst(obj, v)
	case v.enum.hasValues():
		obj.typ = typ
	default:
		obj.typ = typ
		if !representableConst(val, check, typ.Underlying().(*Basic), nil) {
			check.errorf(v.decl.Name, NumericOverflow, "enum %s has more variants than values has %s", v.enum.obj.name, v.enum.decl.Type)
			return
		}
		obj.val = val
	}
}

// dataEnum type-checks the declaration of an enum with data, with the types of
// its variants.
func (check *Checker) dataEnum(named *Named, enum *Enum) {
	d := enum.decl
	if d.Type != nil {
		check.error(d.Type, BadDecl, "an enum with data cannot have a type")
	}

	// The variants have the type parameters of the enum, each its own.
	types := make([]*Named, len(enum.variants))
	for i, v := range enum.variants {
		types[i] = check.newNamed(v.obj.(*TypeName), nil, nil)
		check.validLater(types[i])
	}
	// No variant is complete until its turn comes.
	for i := len(enum.variants) - 1; i >= 0; i-- {
		check.push(enum.variants[i].obj)
	}
	if d.TypeParams != nil {
		check.openScope(d, "type parameters")
		defer check.closeScope()
		check.collectTypeParams(&named.tparams, d.TypeParams)
		check.nameTParams(named.tparams)
	}
	smaps := make([]substMap, len(types))
	for i, t := range types {
		smaps[i] = check.copyTParams(t, named.tparams.list())
	}

	iface := check.newInterface()
	named.fromRHS = iface
	enum.marker = check.markerOf(enum)

	for i, v := range enum.variants {
		types[i].fromRHS = check.variantStruct(v, smaps[i])
		check.pop()
	}

	// The marker has the type parameters, so that Option[int] and
	// Option[string] do not have the same methods.
	var params []*Var
	for _, t := range named.tparams.list() {
		params = append(params, newVar(ParamVar, nopos, check.pkg, "", t))
	}
	marker := NewFunc(d.Name.Pos(), check.pkg, enum.marker, &Signature{params: NewTuple(params...)})
	marker.onlyGo = true
	var mset objset
	mset.insert(marker)
	check.addEnumMethod(named, types, smaps, marker)
	for _, m := range check.methods[enum.obj] {
		check.enumMethod(named, types, smaps, &mset, m)
	}
	delete(check.methods, enum.obj)

	sortMethods(iface.methods)
	iface.complete = true
	check.later(func() {
		computeInterfaceTypeSet(check, d.Pos(), iface)
	}).describef(d, "compute type set for %s", iface)
}

// copyTParams gives the type t copies of the type parameters tparams, and
// returns the map that replaces those with the copies.
func (check *Checker) copyTParams(t *Named, tparams []*TypeParam) substMap {
	if len(tparams) == 0 {
		return nil
	}
	list := make([]*TypeParam, len(tparams))
	for i, p := range tparams {
		list[i] = check.newTypeParam(NewTypeName(p.obj.pos, p.obj.pkg, p.obj.name, nil), Typ[Invalid])
	}
	smap := makeRenameMap(tparams, list)
	for i, p := range tparams {
		list[i].bound = check.subst(p.obj.pos, p.bound, smap, nil, check.context())
	}
	t.tparams = bindTParams(list)
	return smap
}

// variantStruct returns the struct type of a variant, with the type parameters
// that smap gives.
func (check *Checker) variantStruct(v *Variant, smap substMap) *Struct {
	if v.decl.Value != nil {
		check.error(v.decl.Value, BadDecl, "a variant of an enum with data cannot have a value")
		check.use(v.decl.Value)
	}
	if v.decl.Params == nil {
		return new(Struct)
	}
	var fields []*Var
	names := check.fieldNames(v)
	for _, f := range v.decl.Params.List {
		ftype := f.Type
		if t, _ := ftype.(*ast.Ellipsis); t != nil {
			check.error(t, InvalidSyntaxTree, "the data of a variant cannot have ...")
			ftype = t.Elt
		}
		typ := check.varType(ftype)
		typ = check.subst(ftype.Pos(), typ, smap, nil, check.context())
		for _, name := range f.Names {
			fld := NewField(name.Pos(), check.pkg, names[len(fields)], typ, false)
			check.recordDef(name, fld)
			if !fld.Exported() {
				check.errorf(name, BadDecl, "the name of the data of a variant must begin with a letter that has upper case: %s", name.Name)
			} else if i := slices.Index(v.params, name.Name); i >= 0 {
				err := check.newError(DuplicateDecl)
				err.addf(name, "%s redeclared", name.Name)
				err.addAltDecl(fields[i])
				err.report()
			}
			fields = append(fields, fld)
			v.params = append(v.params, name.Name)
		}
	}
	return &Struct{fields: fields} // NewStruct does not accept repeated names
}

// fieldNames returns the names in Go of the data of v: with their first letter in upper
// case, and different from the others and from those of the methods of the enum.
func (check *Checker) fieldNames(v *Variant) []string {
	var params []string
	for _, f := range v.decl.Params.List {
		for _, name := range f.Names {
			params = append(params, name.Name)
		}
	}
	v.fields = make([]string, len(params))
	taken := make(map[string]bool)
	for _, isSame := range []bool{true, false} { // what has that name already, first
		for i, name := range params {
			field := upperFirst(name)
			if (field == name) != isSame {
				continue
			}
			for taken[field] || check.hasMethod(v.enum, field) {
				field += "_"
			}
			v.fields[i], taken[field] = field, true
		}
	}
	return v.fields
}

// enumMethod adds m, a method declared for an enum with data, to its type and
// to those of its variants.
func (check *Checker) enumMethod(named *Named, types []*Named, smaps []substMap, mset *objset, m *Func) {
	enum := named.obj.enum
	if !check.canDeclareMethod(enum, m) {
		return
	}
	if alt := mset.insert(m); alt != nil {
		check.errorf(m, DuplicateMethod, "method %s.%s already declared at %v", enum.obj.name, m.name, check.fset.Position(alt.Pos()))
		return
	}
	check.objDecl(m)
	sig := m.typ.(*Signature)
	fdecl := check.objMap[m].fdecl
	switch {
	case m.hasPtrRecv():
		check.errorf(fdecl.Recv.List[0].Type, InvalidRecv, "a method of %s, an enum with data, cannot have a pointer as receiver", enum.obj.name)
		return
	case sig.tparams != nil:
		check.errorf(fdecl.Type.TypeParams, InvalidRecv, "a method of %s, an enum with data, cannot have type parameters", enum.obj.name)
		return
	case sig.rparams.Len() != named.tparams.Len():
		return // an error was reported
	}
	decl := &Signature{params: sig.params, results: sig.results, variadic: sig.variadic}
	if sig.rparams != nil {
		check.nameTParams(sig.rparams)
		decl = check.subst(m.pos, decl, makeRenameMap(sig.rparams.list(), named.tparams.list()), nil, check.context()).(*Signature)
	}
	method := NewFunc(m.pos, check.pkg, m.name, decl)
	method.defaults = m.defaults
	check.addEnumMethod(named, types, smaps, method)
	enum.methods = append(enum.methods, &EnumMethod{fun: m})
}

// canDeclareMethod reports an error if the file that declares the method m
// cannot have one of the enum, which changes the declaration of the enum in Go:
// go compiles that without the test files of the package, and the others are not
// translated.
func (check *Checker) canDeclareMethod(enum *Enum, m *Func) bool {
	file := func(obj Object) string { return check.fset.PositionFor(obj.Pos(), false).Filename }
	switch {
	case check.inTest(m.pos) && !check.inTest(enum.obj.pos):
		check.errorf(m, InvalidRecv, "a method %s of %s cannot be in a test file: the declaration of the enum depends on it", m.name, enum.obj.name)
		return false
	case enum.HasData() && strings.HasSuffix(file(m), ".go") && gotyfile.Is(file(enum.obj)):
		check.errorf(m, InvalidRecv, "a method of %s, an enum with data, must be in a .gty file", enum.obj.name)
		return false
	}
	return true
}

// inTest reports whether pos is in a file with tests.
func (check *Checker) inTest(pos token.Pos) bool {
	name := check.fset.PositionFor(pos, false).Filename
	if check.conf.IsTest != nil {
		return check.conf.IsTest(name)
	}
	return strings.HasSuffix(name, "_test.go") || gotyfile.IsTest(name)
}

// nameTParams gives names to the blank type parameters of an enum or a method,
// since its translation uses them.
func (check *Checker) nameTParams(tparams *TypeParamList) {
	used := func(name string) bool {
		return slices.ContainsFunc(tparams.list(), func(t *TypeParam) bool { return t.obj.name == name }) || check.isDeclared(name)
	}
	for _, t := range tparams.list() {
		if t.obj.name != "_" {
			continue
		}
		for i := 1; t.obj.name == "_"; i++ {
			if name := "T" + strconv.Itoa(i); !used(name) {
				t.obj.name = name
			}
		}
	}
}

// isDeclared reports whether the package, or one of its files, declares name. What a "." of a
// test imports does not count, because IsTaken does not know it.
func (check *Checker) isDeclared(name string) bool {
	if check.pkg.scope.Lookup(name) != nil {
		return true
	}
	for _, file := range check.pkg.scope.children {
		if obj := file.Lookup(name); obj != nil {
			_, isImport := obj.(*PkgName)
			return isImport || !check.inTest(file.pos)
		}
	}
	return false
}

// addEnumMethod adds the method m, whose signature has the type parameters of
// the enum and no receiver, to the type of the enum and to those of its
// variants.
func (check *Checker) addEnumMethod(named *Named, types []*Named, smaps []substMap, m *Func) {
	sig := m.typ.(*Signature)
	for i, t := range types {
		s := *sig
		if smaps[i] != nil {
			s = *check.subst(m.pos, &s, smaps[i], nil, check.context()).(*Signature)
		}
		var recv Type = t
		if t.tparams != nil {
			recv = check.instance(m.pos, t, typeArgs(t.tparams), nil, check.context())
		}
		s.recv = newVar(RecvVar, m.pos, check.pkg, "", recv)
		s.rparams = t.tparams
		method := NewFunc(m.pos, check.pkg, m.name, &s)
		method.defaults = m.defaults
		t.AddMethod(method)
	}
	sig.recv = newVar(RecvVar, m.pos, check.pkg, "", named)
	iface := named.fromRHS.(*Interface)
	iface.methods = append(iface.methods, m)
}

// typeArgs returns the type parameters as type arguments.
func typeArgs(tparams *TypeParamList) []Type {
	targs := make([]Type, tparams.Len())
	for i, t := range tparams.list() {
		targs[i] = t
	}
	return targs
}

// nameEnumMethods gives the functions with the bodies of the methods of enums
// names that the package does not use.
func (check *Checker) nameEnumMethods() {
	taken := make(map[string]bool)
	for _, obj := range check.objList {
		obj, _ := obj.(*TypeName)
		if obj == nil || obj.enum == nil {
			continue
		}
		for _, m := range obj.enum.methods {
			m.name = lowerFirst(obj.name) + upperFirst(m.fun.name)
			for taken[m.name] || check.isTaken(obj.enum, m.name) {
				m.name += "_"
			}
			taken[m.name] = true
		}
	}
}

// denotesEnum returns the enum that e, the operand of a selector, denotes, with
// or without type arguments. It returns nil if e is something else.
func (check *Checker) denotesEnum(e ast.Expr) *Enum {
	var obj Object
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		obj = check.lookup(e.Name)
	case *ast.SelectorExpr:
		id, _ := e.X.(*ast.Ident)
		if id == nil {
			return nil
		}
		pkg, _ := check.lookup(id.Name).(*PkgName)
		if pkg == nil {
			return nil
		}
		obj = pkg.imported.scope.Lookup(e.Sel.Name)
	case *ast.IndexExpr:
		return check.denotesEnum(e.X)
	case *ast.IndexListExpr:
		return check.denotesEnum(e.X)
	}
	tname, _ := obj.(*TypeName)
	if tname == nil {
		return nil
	}
	if tname.enum != nil {
		return tname.enum
	}
	if d := check.objMap[tname]; tname.typ == nil && d != nil && d.isAlias() {
		check.objDecl(tname)
	}
	if tname.typ == nil {
		return nil
	}
	return EnumOf(tname.typ)
}

// variantOf returns the variant that e denotes, or nil.
func (check *Checker) variantOf(e *ast.SelectorExpr) *Variant {
	if enum := check.denotesEnum(e.X); enum != nil {
		return enum.Variant(e.Sel.Name)
	}
	return nil
}

// enumSelector type-checks e if it selects a variant of an enum, or something
// that an enum does not have, and reports whether it does.
func (check *Checker) enumSelector(x *operand, e *ast.SelectorExpr, wantType bool) bool {
	enum := check.denotesEnum(e.X)
	if enum == nil {
		return false
	}
	v := enum.Variant(e.Sel.Name)
	if v == nil {
		check.objDecl(enum.obj)
		ok := check.isComplete(enum.obj.typ) // or else it reports the cycle
		if ok {
			if p, isPtr := enum.obj.typ.Underlying().(*Pointer); isPtr {
				ok = check.isComplete(p.base) // of an enum whose type is an error
			}
		}
		if !ok {
			x.invalidate()
			x.expr = e
			return true
		}
		if obj, _, _ := lookupFieldOrMethod(enum.obj.typ, false, check.pkg, e.Sel.Name, false); obj != nil && !check.isHidden(obj) {
			return false
		}
	}

	check.exprOrType(x, e.X, true)
	x.expr = e
	switch {
	case !x.isValid():
	case e.Sel.Name == "": // see Checker.selector
		x.invalidate()
	case v == nil:
		if v := enum.Variant(upperFirst(e.Sel.Name)); v != nil {
			check.errorf(e.Sel, MissingFieldOrMethod, "enum %s has no variant %s, but has %s", enum.obj.name, e.Sel.Name, v.Name())
		} else {
			check.errorf(e.Sel, MissingFieldOrMethod, "enum %s has no variant %s", enum.obj.name, e.Sel.Name)
		}
		x.invalidate()
	case wantType:
		check.errorf(e.Sel, NotAType, "%s is not a type", ast.Expr(e))
		x.invalidate()
	default:
		check.variantExpr(x, e, e.Sel, v, nil)
	}
	return true
}

// variantCall type-checks call if it is a variant of an enum with data, and
// reports whether it is.
func (check *Checker) variantCall(x *operand, call *ast.CallExpr) bool {
	sel, _ := call.Fun.(*ast.SelectorExpr)
	if sel == nil {
		return false
	}
	v := check.variantOf(sel)
	if v == nil || !v.enum.HasData() {
		return false
	}
	check.exprOrType(x, sel.X, true)
	x.expr = call
	if !x.isValid() {
		check.use(call.Args...)
		return true
	}
	check.variantExpr(x, call, sel.Sel, v, call)
	return true
}

// variantExpr type-checks e, the variant v of the enum type in x. Its data are
// the arguments of call, if it is not nil.
func (check *Checker) variantExpr(x *operand, e ast.Expr, name *ast.Ident, v *Variant, call *ast.CallExpr) {
	T := x.typ()
	check.objDecl(v.obj)
	check.recordUse(name, v.obj)
	check.addDeclDep(v.obj)

	if c, _ := v.obj.(*Const); c != nil {
		x.invalidate()
		if isValid(c.typ) {
			x.mode_ = constant_
			x.typ_ = c.typ
			x.val = c.val
			check.recordVariant(e, v, T)
		}
		return
	}

	var args []ast.Expr
	if call != nil {
		args = call.Args
	}
	typ := v.obj.(*TypeName).typ
	if !isValid(T) || !isValid(typ) || !check.isComplete(typ) || !check.isComplete(v.enum.obj.typ) { // it reports the cycle
		check.use(args...)
		x.invalidate()
		return
	}
	want := len(v.params)
	var at positioner = e
	if len(args) > want {
		at = args[want]
	} else if call != nil {
		at = atPos(call.Rparen)
	}
	switch {
	case call == nil && want > 0:
		check.errorf(e, WrongArgCount, "%s needs its data: %s", v, check.variantUsage(v))
	case call != nil && want == 0:
		check.errorf(inNode(call, call.Lparen), WrongArgCount, "%s has no data: write it without ()", v)
	case len(args) > want, len(args) < want && call.Names == nil:
		check.errorf(at, WrongArgCount, "wrong number of data for %s: have %d, want %d, as in %s", v, len(args), want, check.variantUsage(v))
	case call != nil && hasDots(call):
		check.errorf(inNode(call, call.Ellipsis), NonVariadicDotDotDot, "cannot use ... in %s", v)
	default:
		fields := check.variantFields(v, T)
		if call != nil {
			data, ok := check.nameData(call, v, fields)
			if !ok {
				break
			}
			args = data
		}
		if !isGeneric(T) {
			values := make([]*operand, len(args))
			for i, arg := range args {
				values[i] = new(operand)
				check.expr(newTarget(fields[i].typ, v.params[i]), values[i], arg)
			}
			check.assignData(v, values, fields)
			check.recordVariant(e, v, T)
			x.mode_ = value
			return
		}
		info := &openExpr{expr: e, variant: v}
		for _, arg := range args {
			y := new(operand)
			check.expr(nil, y, arg)
			info.values = append(info.values, y)
		}
		info.typ = check.inferVariant(info, check.newError(CannotInferTypeArgs))
		check.addOpenExpr(x, info)
		return
	}
	check.use(args...)
	x.invalidate()
}

// variantUsage returns the code for the variant v, with the names of its data.
func (check *Checker) variantUsage(v *Variant) string {
	data := ""
	if len(v.params) > 0 {
		data = "(" + strings.Join(v.params, ", ") + ")"
	}
	return check.sprintf("%s", v) + data
}

// variantType returns the type of the variant v of T, an enum with data.
func (check *Checker) variantType(v *Variant, T Type) Type {
	typ := v.obj.(*TypeName).typ
	orig, ok := typ.(*Named)
	if !ok {
		return typ // it is in a cycle
	}
	if targs := Unalias(T).(*Named).TypeArgs(); targs != nil {
		return check.instance(v.obj.Pos(), orig, targs.list(), nil, check.context())
	}
	return typ
}

// variantFields returns the fields of the variant v of T, an enum with data.
func (check *Checker) variantFields(v *Variant, T Type) []*Var {
	if typ := check.variantType(v, T); check.isComplete(typ) {
		if s, ok := typ.Underlying().(*Struct); ok { // otherwise, its type arguments have errors
			return s.fields
		}
	}
	fields := make([]*Var, len(v.params))
	for i, name := range v.params {
		fields[i] = NewField(nopos, check.pkg, name, Typ[Invalid], false)
	}
	return fields
}

// assignData assigns the data of a variant to its fields.
func (check *Checker) assignData(v *Variant, values []*operand, fields []*Var) {
	for i, y := range values {
		w := *y
		check.assignment(&w, fields[i].typ, check.sprintf("%s of %s", v.params[i], v))
	}
}

// inferVariant returns the type that the data of a variant of a generic enum
// give it, or nil and the reason in err.
func (check *Checker) inferVariant(info *openExpr, err *error_) Type {
	v := info.variant
	enum, ok1 := v.enum.obj.typ.(*Named)
	typ, ok2 := v.obj.(*TypeName).typ.(*Named)
	if !ok1 || !ok2 || len(info.values) == 0 || !check.isComplete(typ) { // not ok if it is in a cycle
		return nil
	}
	var params []*Var
	var args []*operand
	for i, fld := range typ.Underlying().(*Struct).fields {
		y := *info.values[i]
		if !y.isValid() {
			return nil
		}
		params = append(params, NewParam(fld.pos, fld.pkg, fld.name, fld.typ))
		args = append(args, &y)
	}
	for _, tpar := range typ.tparams.list() {
		if !check.isComplete(tpar.bound) { // it reports the cycle
			return nil
		}
	}
	pos := info.expr.Pos()
	tparams, tuple := check.renameTParams(pos, typ.tparams.list(), NewTuple(params...))
	targs := check.infer(info.expr, tparams, nil, tuple.(*Tuple), args, false, err)
	if targs == nil {
		return nil
	}
	return check.instance(pos, enum, targs, nil, check.context())
}

// decideVariant gives x, a variant of a generic enum, its final type: T, if it
// is an instance of the enum. If it is another type, such as an interface, the
// data decide.
func (check *Checker) decideVariant(x *operand, info *openExpr, T Type) {
	if T != nil && !isValid(T) {
		info.done = info.done || info.typ == nil // an error was reported
		x.invalidate()
		return
	}
	if !info.done {
		info.done = true
		switch {
		case EnumOf(T) == info.variant.enum && (info.typ == nil || !Identical(T, info.typ)):
			info.typ = T
		case info.typ == nil:
			check.cannotInfer(info)
			x.invalidate()
			return
		default:
			check.verifyVariant(info)
		}
		check.assignData(info.variant, info.values, check.variantFields(info.variant, info.typ))
		check.recordVariant(info.expr, info.variant, info.typ)
		check.recordOpenExpr(info.expr, info.typ)
	}
	if info.typ == nil {
		x.invalidate()
		return
	}
	x.mode_ = value
	x.typ_ = info.typ
	check.recordOpenExpr(x.expr, info.typ)
}

// verifyVariant checks that the type arguments that the data of a variant give
// satisfy their constraints.
func (check *Checker) verifyVariant(info *openExpr) {
	typ := info.typ.(*Named)
	check.later(func() {
		pos := info.expr.Pos()
		tparams, targs := typ.Origin().TypeParams().list(), typ.TypeArgs().list()
		if _, err := check.verify(pos, tparams, targs, check.context()); err != nil {
			check.softErrorf(info.expr, InvalidTypeArg, "%s", err)
		} else {
			check.mono.recordInstance(check.pkg, pos, tparams, targs, nil)
		}
		check.validType(typ)
	}).describef(info.expr, "verify instantiation %s", typ)
}

// cannotInfer reports that nothing gives a variant of a generic enum its type
// arguments.
func (check *Checker) cannotInfer(info *openExpr) {
	for _, y := range info.values {
		if !y.isValid() {
			return // an error was reported
		}
		if inner := check.openExprOf(y.expr); inner != nil && inner.typ == nil {
			return // an error was reported, or will be
		}
	}
	err := check.newError(CannotInferTypeArgs)
	if check.inferVariant(info, err); !err.empty() {
		err.report()
		return
	}
	v := info.variant
	enum, ok := v.enum.obj.typ.(*Named)
	if !ok {
		return // it is in a cycle, which was reported
	}
	tparams := enum.TypeParams()
	names, example := "", ""
	for i, t := range tparams.list() {
		if i > 0 {
			names += ", "
			example += ", "
		}
		names += t.obj.name
		example += "int"
	}
	check.errorf(info.expr, CannotInferTypeArgs, "cannot infer %s: write the type of the enum, as in %s[%s].%s", names, v.enum.obj.name, example, v.Name())
}

// A VariantUse is a variant of an enum in an expression.
type VariantUse struct {
	Variant *Variant
	Enum    Type // the type of the expression
	Struct  Type // the type of the variant; nil if the enum has no data
}

// recordVariant records that e is the variant v of the enum type T.
func (check *Checker) recordVariant(e ast.Expr, v *Variant, T Type) {
	if check.Variants == nil {
		return
	}
	use := &VariantUse{Variant: v, Enum: Unalias(T)}
	if v.enum.HasData() {
		use.Struct = check.variantType(v, T)
	}
	check.Variants[e] = use
}

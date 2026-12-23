package types

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// This file chooses the names that enums have in Go, which must not be those of
// something else in the package. They depend on all its files, and not only on those that
// are type-checked: with the tests, or in another platform, an enum has the same names.

// FileNames are the names in a file that those of the enums in Go depend on.
type FileNames struct {
	File    string                     // the name of the file, for the errors
	decls   map[string]bool            // what it declares in its package, but for variants, and its imports
	enums   map[string]*enumSource     // by name
	methods map[string]map[string]bool // those of each type
	members map[string]bool            // the fields and methods of any type that begin with markerPrefix
	tparams map[string]bool            // the type parameters of enums and of receivers
	structs map[string][]string        // the fields of each type that is a struct
}

// An enumSource is what the declaration of an enum says.
type enumSource struct {
	variants []string
	hasData  bool
}

// markerPrefix begins the names of the methods that only the variants of enums have.
const markerPrefix = "is"

// NamesOf returns the names in file.
func NamesOf(file *ast.File) *FileNames {
	n := &FileNames{
		decls:   make(map[string]bool),
		enums:   make(map[string]*enumSource),
		methods: make(map[string]map[string]bool),
		members: make(map[string]bool),
		tparams: make(map[string]bool),
		structs: make(map[string][]string),
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				n.decls[d.Name.Name] = true
				break
			}
			if len(d.Recv.List) > 0 {
				recv, tparams := receiver(d.Recv.List[0].Type)
				for _, p := range tparams {
					if id, ok := p.(*ast.Ident); ok {
						n.tparams[id.Name] = true
					}
				}
				if n.methods[recv] == nil {
					n.methods[recv] = make(map[string]bool)
				}
				n.methods[recv][d.Name.Name] = true
			}
			n.member(d.Name.Name)
		case *ast.EnumDecl:
			n.decls[d.Name.Name] = true
			e := n.enums[d.Name.Name]
			if e == nil { // or else it is an error
				e = new(enumSource)
				n.enums[d.Name.Name] = e
			}
			e.hasData = e.hasData || d.HasData()
			if d.TypeParams != nil {
				for _, f := range d.TypeParams.List {
					for _, name := range f.Names {
						n.tparams[name.Name] = true
					}
				}
			}
			for _, v := range d.Variants {
				e.variants = append(e.variants, v.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					n.decls[spec.Name.Name] = true
					if s, ok := spec.Type.(*ast.StructType); ok {
						n.structs[spec.Name.Name] = fieldsOf(s)
					}
				case *ast.ValueSpec:
					for _, id := range spec.Names {
						n.decls[id.Name] = true
					}
				case *ast.ImportSpec:
					if spec.Name != nil {
						n.decls[spec.Name.Name] = true
					} else if p, err := strconv.Unquote(spec.Path.Value); err == nil {
						n.decls[path.Base(p)] = true // its name, almost always
					}
				}
			}
		}
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.InterfaceType:
			if node.Methods != nil {
				for _, m := range node.Methods.List {
					for _, name := range m.Names {
						n.member(name.Name)
					}
				}
			}
		case *ast.StructType:
			for _, name := range fieldsOf(node) {
				n.member(name)
			}
		}
		return true
	})
	return n
}

func (n *FileNames) member(name string) {
	if strings.HasPrefix(name, markerPrefix) {
		n.members[name] = true
	}
}

// fieldsOf returns the names of the fields of s.
func fieldsOf(s *ast.StructType) (names []string) {
	if s.Fields == nil {
		return nil
	}
	for _, f := range s.Fields.List {
		for _, name := range f.Names {
			names = append(names, name.Name)
		}
		if f.Names == nil {
			name, _ := receiver(f.Type)
			names = append(names, name)
		}
	}
	return names
}

// receiver returns the name of the type e, that of a receiver or of an embedded field,
// without its package, and its type arguments.
func receiver(e ast.Expr) (name string, args []ast.Expr) {
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e, args = x.X, []ast.Expr{x.Index}
		case *ast.IndexListExpr:
			e, args = x.X, x.Indices
		case *ast.SelectorExpr:
			return x.Sel.Name, args
		case *ast.Ident:
			return x.Name, args
		default:
			return "", nil
		}
	}
}

// Declares reports whether the file declares name in its package, or imports something
// with that name. A variant of an enum does not count.
func (n *FileNames) Declares(name string) bool { return n.decls[name] }

// Equal reports whether the enums of a package have the same names in Go with any of the
// files.
func (n *FileNames) Equal(m *FileNames) bool {
	return maps.Equal(n.decls, m.decls) && maps.Equal(n.members, m.members) && maps.Equal(n.tparams, m.tparams) &&
		maps.EqualFunc(n.methods, m.methods, maps.Equal[map[string]bool]) &&
		maps.EqualFunc(n.enums, m.enums, func(a, b *enumSource) bool {
			return a.hasData == b.hasData && slices.Equal(a.variants, b.variants)
		})
}

// enumNames are the names in Go of what the enums of a package have.
type enumNames struct {
	check     *Checker
	files     []*FileNames // all those of the package
	others    []*FileNames // those that are not checked
	published []*FileNames // see Config.Published

	variants map[member]string
	funcs    map[member]string // those with the bodies of methods
	used     map[string]bool   // all of them
	markers  map[string]string // the method that only the variants have, for each enum with data
}

// A member is something of an enum: a variant or a method.
type member struct{ enum, name string }

// chooseNames chooses the names of the enums of the package. It is for when the package has
// the names of everything else.
func (check *Checker) chooseNames() *enumNames {
	n := &enumNames{
		check:    check,
		variants: make(map[member]string),
		funcs:    make(map[member]string),
		used:     make(map[string]bool),
	}
	for _, file := range check.files {
		n.files = append(n.files, NamesOf(file))
	}
	if check.conf.Published != nil {
		n.published = check.conf.Published()
	}
	if n.published == nil && check.conf.Others != nil {
		n.others = check.conf.Others()
		n.files = append(n.files, n.others...)
	}

	// In order, so that two enums for which the same name is good always get the same
	// one each. An enum can have a declaration for each platform.
	var variants, methods []member
	markers := make(map[string]string) // the enums with data
	for _, f := range n.files {
		for enum, e := range f.enums {
			for _, name := range e.variants {
				variants = append(variants, member{enum, name})
			}
			if e.hasData {
				markers[enum] = ""
			}
		}
	}
	for _, f := range n.files {
		for recv, names := range f.methods {
			if _, ok := markers[recv]; ok {
				for name := range names {
					methods = append(methods, member{recv, name})
				}
			}
		}
	}
	for _, v := range sortedMembers(variants) {
		n.variants[v] = n.free(v.enum, v.enum+v.name)
	}
	for _, f := range n.files {
		for name := range f.tparams {
			n.used[name] = true // in the methods, the functions cannot have the name of their type parameters
		}
	}
	for _, m := range sortedMembers(methods) {
		n.funcs[m] = n.free(m.enum, lowerFirst(m.enum)+upperFirst(m.name))
	}
	isMember := make(map[string]bool)
	for _, f := range n.files {
		maps.Copy(isMember, f.members)
	}
	for _, enum := range slices.Sorted(maps.Keys(markers)) {
		name := markerPrefix + upperFirst(enum)
		for isMember[name] {
			name += "_"
		}
		markers[enum], isMember[name] = name, true
	}
	n.markers = markers
	return n
}

func sortedMembers(list []member) []member {
	slices.SortFunc(list, func(a, b member) int {
		return cmp.Or(strings.Compare(a.enum, b.enum), strings.Compare(a.name, b.name))
	})
	return slices.Compact(list)
}

// free returns the first name that enum can have for something, of name, name_, and so on.
func (n *enumNames) free(enum, name string) string {
	for n.used[name] || n.check.isDeclared(name) || n.isTaken(enum, name) {
		name += "_"
	}
	n.used[name] = true
	return name
}

// isTaken reports whether the package has something called name in the files that are not
// checked, so that enum cannot use it. Those that have in the place of the enum a type
// written in Go, for other platforms, do not count: it is natural that the names are the same.
//
// In a library that goty export has prepared, its .go files say it.
func (n *enumNames) isTaken(enum, name string) bool {
	if n.published == nil {
		return slices.ContainsFunc(n.others, func(f *FileNames) bool {
			return f.decls[name] && (!f.decls[enum] || f.enums[enum] != nil)
		})
	}
	isThere := func(name string) bool {
		return slices.ContainsFunc(n.published, func(f *FileNames) bool { return f.decls[name] })
	}
	if isThere(name) {
		return false
	}
	for range 10 { // or else there is something wrong with them
		if name += "_"; isThere(name) {
			return true
		}
	}
	return false
}

// hasMethod reports whether some file declares the method of enum.
func (n *enumNames) hasMethod(enum *Enum, name string) bool {
	return n.check.hasMethod(enum, name) ||
		slices.ContainsFunc(n.files, func(f *FileNames) bool { return f.methods[enum.obj.name][name] })
}

// fields returns the names in Go of the data of v, which has params: with their first
// letter in upper case, and different from the others and from those of the methods of
// the enum.
func (n *enumNames) fields(v *Variant, params []string) []string {
	for _, f := range n.published {
		if fields := f.structs[v.obj.Name()]; len(fields) == len(params) {
			return fields
		}
	}
	fields := make([]string, len(params))
	taken := make(map[string]bool)
	for _, isSame := range []bool{true, false} { // what has that name already, first
		for i, name := range params {
			field := upperFirst(name)
			if (field == name) != isSame {
				continue
			}
			for taken[field] || n.hasMethod(v.enum, field) || v.enum.givesError(field) {
				field += "_"
			}
			fields[i], taken[field] = field, true
		}
	}
	return fields
}

// declareVariants declares in the package the variants of its enums. It is for when the
// names of everything else are there, because they take others: what is called
// LevelDebug in the source has nothing to do with Level.Debug.
func (check *Checker) declareVariants() {
	if check.variants == nil {
		return // there are no enums
	}
	check.names = check.chooseNames()
	for _, v := range check.variants {
		name := check.names.variants[member{v.enum.obj.name, v.Name()}]
		for check.pkg.scope.Lookup(name) != nil { // there are two enums with the same name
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

// nameEnumMethods gives names to the functions with the bodies of the methods of enums.
func (check *Checker) nameEnumMethods() {
	for _, obj := range check.objList {
		obj, _ := obj.(*TypeName)
		if obj == nil || obj.enum == nil {
			continue
		}
		for _, m := range obj.enum.methods {
			m.name = check.names.funcs[member{obj.name, m.fun.name}]
			if m.name == "" { // its receiver is an alias
				m.name = check.names.free(obj.name, lowerFirst(obj.name)+upperFirst(m.fun.name))
			}
		}
	}
}

// isDeclared reports whether the package, or one of its files, declares name. What a "." of a
// test imports does not count: without the tests, nobody knows it.
func (check *Checker) isDeclared(name string) bool {
	if check.pkg.scope.Lookup(name) != nil {
		return true
	}
	for _, file := range check.pkg.scope.children {
		if obj := file.Lookup(name); obj != nil {
			if _, isImport := obj.(*PkgName); isImport || !check.inTest(file.pos) {
				return true
			}
		}
	}
	return false
}

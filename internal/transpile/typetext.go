package transpile

import (
	"fmt"
	"go/token"
	"regexp"
	"strings"
	"unicode"

	"goty/internal/syntax/types"
)

// Types is what the type checker knows of the package of a file.
type Types struct {
	Pkg  *types.Package
	Info *types.Info // with Types, Defs, Uses, Implicits and Scopes
}

// An addedImport is an import that a translation needs to name a type.
type addedImport struct {
	name string
	path string
}

// typeText returns an expression that denotes the type t at pos.
//
// The types of the branches of an if expression can come from anywhere, so
// their names may have another meaning at pos, belong to a package that the
// file does not import, or not be accessible at all. If the type has errors, the
// text is empty.
func (l *lowerer) typeText(t types.Type, pos token.Pos) (string, *lowerError) {
	n := &typeNamer{l: l, pos: pos}
	n.visit(t)
	if n.problem == invalidType {
		return "", nil
	}
	if n.problem != "" {
		return "", &lowerError{pos, fmt.Sprintf("cannot name the type of this if expression, %s: %s; assign it to a variable declared with a type that you can name",
			types.TypeString(t, types.RelativeTo(l.types.Pkg)), n.problem)}
	}
	if !n.hidden {
		return n.text(t), nil
	}
	// Another declaration hides a name at pos, but not at the top level of the
	// file.
	n = &typeNamer{l: l, pos: token.NoPos}
	n.visit(t)
	if n.hidden || n.problem != "" {
		return "", &lowerError{pos, fmt.Sprintf("cannot name the type of this if expression, %s: other declarations hide a name in it; assign it to a variable declared with a type that you can name",
			types.TypeString(t, types.RelativeTo(l.types.Pkg)))}
	}
	text := n.text(t)
	for _, a := range l.aliases {
		if name, ok := strings.CutSuffix(a, " = "+text); ok {
			return strings.TrimPrefix(name, "type "), nil
		}
	}
	name := l.unusedName(l.prefix() + "Type")
	l.aliases = append(l.aliases, "type "+name+" = "+text)
	return name, nil
}

// invalidType is the problem of a type that has errors, which the type checker
// has reported.
const invalidType = "invalid type"

// A typeNamer looks at the names in a type.
type typeNamer struct {
	l       *lowerer
	pos     token.Pos // where the type goes; token.NoPos is the top level of the file
	hidden  bool      // some name has another meaning at pos
	problem string    // why the type has no name, if it does not
}

func (n *typeNamer) visit(t types.Type) {
	if n.problem != "" {
		return
	}
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Invalid:
			n.problem = invalidType
			return
		case types.UnsafePointer:
			n.qualifier(types.Unsafe)
			return
		}
		n.object(types.Universe.Lookup(t.Name()))
	case *types.Named:
		n.object(t.Obj())
		n.list(t.TypeArgs())
	case *types.Alias:
		n.object(t.Obj())
		n.list(t.TypeArgs())
	case *types.TypeParam:
		n.object(t.Obj())
	case *types.Pointer:
		n.visit(t.Elem())
	case *types.Slice:
		n.visit(t.Elem())
	case *types.Array:
		n.visit(t.Elem())
	case *types.Chan:
		n.visit(t.Elem())
	case *types.Map:
		n.visit(t.Key())
		n.visit(t.Elem())
	case *types.Signature:
		n.tuple(t.Params())
		n.tuple(t.Results())
	case *types.Struct:
		for f := range t.Fields() {
			n.member(f)
			n.visit(f.Type())
		}
	case *types.Interface:
		for m := range t.ExplicitMethods() {
			n.member(m)
			n.visit(m.Type())
		}
		for e := range t.EmbeddedTypes() {
			n.visit(e)
		}
	case *types.Union:
		for e := range t.Terms() {
			n.visit(e.Type())
		}
	default:
		n.problem = "unexpected " + fmt.Sprintf("%T", t)
	}
}

func (n *typeNamer) list(l *types.TypeList) {
	for t := range l.Types() {
		n.visit(t)
	}
}

func (n *typeNamer) tuple(t *types.Tuple) {
	for v := range t.Variables() {
		n.visit(v.Type())
	}
}

// member looks at a field or method of a type literal.
func (n *typeNamer) member(obj types.Object) {
	if !obj.Exported() && obj.Pkg() != n.l.types.Pkg {
		n.problem = fmt.Sprintf("%s is not exported by package %s", obj.Name(), obj.Pkg().Path())
	}
}

// text returns the type in the code.
func (n *typeNamer) text(t types.Type) string {
	text := types.TypeString(t, n.qualifier)
	if !strings.Contains(text, cTypePrefix) {
		return text
	}
	prefix := cTypePrefix
	if importsC(n.l.AST) {
		prefix = "C."
	}
	return cTypeName.ReplaceAllStringFunc(text, func(name string) string {
		return prefix + strings.TrimPrefix(n.cType(name), cTypePrefix)
	})
}

// cTypePrefix begins the names of the types of C in the code that cgo writes:
// _Ctype_int is C.int.
const cTypePrefix = "_Ctype_"

var (
	cTypeName = regexp.MustCompile(`\b` + cTypePrefix + `\w+`)
	// noCName matches the names that cgo makes for types that have none in C.
	noCName = regexp.MustCompile(`^` + cTypePrefix + `(struct|union|enum)___\d+$`)
)

// cType returns the name, among those that cgo has declared, to use for the type
// of C called name there. It is another one if the type has no name in C, but is
// the one that a typedef is for. If there is none, it returns "".
func (n *typeNamer) cType(name string) string {
	if !noCName.MatchString(name) {
		return name
	}
	scope := n.l.types.Pkg.Scope()
	obj := scope.Lookup(name)
	for _, other := range scope.Names() {
		if a, ok := scope.Lookup(other).(*types.TypeName); ok && obj != nil && a.IsAlias() &&
			strings.HasPrefix(other, cTypePrefix) && types.Identical(a.Type(), obj.Type()) {
			return other
		}
	}
	return ""
}

// object looks at the name of a type.
func (n *typeNamer) object(obj types.Object) {
	pkg := obj.Pkg()
	if pkg == n.l.types.Pkg && strings.HasPrefix(obj.Name(), cTypePrefix) {
		if n.cType(obj.Name()) == "" {
			n.problem = "it has no name in C"
		}
		return
	}
	if pkg != nil && pkg != n.l.types.Pkg {
		if !obj.Exported() {
			n.problem = fmt.Sprintf("%s is not exported by package %s", obj.Name(), pkg.Path())
			return
		}
		n.qualifier(pkg)
		return
	}
	if n.lookup(obj.Name()) != obj {
		n.hidden = true
	}
}

// lookup returns what name means at pos.
func (n *typeNamer) lookup(name string) types.Object {
	scope := n.l.types.Info.Scopes[n.l.AST]
	if scope == nil {
		return nil
	}
	if n.pos.IsValid() {
		if inner := scope.Innermost(n.pos); inner != nil {
			scope = inner
		}
	}
	_, obj := scope.LookupParent(name, n.pos)
	return obj
}

// qualifier returns the name of pkg in the file. If the file does not import
// it, it adds an import.
func (n *typeNamer) qualifier(pkg *types.Package) string {
	l := n.l
	if pkg == l.types.Pkg {
		return ""
	}
	for _, imp := range l.imports {
		if imp.path == pkg.Path() {
			return imp.name
		}
	}
	found := false
	for _, spec := range l.AST.Imports {
		var name *types.PkgName
		if spec.Name != nil {
			name, _ = l.types.Info.Defs[spec.Name].(*types.PkgName)
		} else {
			name, _ = l.types.Info.Implicits[spec].(*types.PkgName)
		}
		if name == nil || name.Imported() != pkg || name.Name() == "." || name.Name() == "_" {
			continue
		}
		if n.lookup(name.Name()) == name {
			return name.Name()
		}
		found = true
	}
	if found {
		n.hidden = true
		return ""
	}
	if !canImport(l.types.Pkg.Path(), pkg.Path()) {
		n.problem = fmt.Sprintf("package %s is internal to another module", pkg.Path())
		return ""
	}
	name := pkg.Name()
	if l.names[name] || l.types.Pkg.Scope().Lookup(name) != nil {
		name = l.unusedName(l.prefix() + "Pkg")
	}
	l.names[name] = true
	l.imports = append(l.imports, addedImport{name, pkg.Path()})
	return name
}

// canImport reports whether the package at path from can import the one at path
// to, as far as internal packages go.
func canImport(from, to string) bool {
	from = strings.TrimSuffix(from, "_test")
	i := strings.LastIndex("/"+to+"/", "/internal/")
	if i < 0 {
		return true
	}
	parent := strings.TrimSuffix(to[:max(i-1, 0)], "/")
	return parent == "" || from == parent || strings.HasPrefix(from, parent+"/")
}

// hasWord reports whether the identifier name appears in text.
func hasWord(text, name string) bool {
	return strings.Contains(" "+strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			return r
		}
		return ' '
	}, text)+" ", " "+name+" ")
}

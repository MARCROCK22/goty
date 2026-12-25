package transpile

import (
	"cmp"
	"fmt"
	"go/token"
	"go/version"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Types is what the type checker knows of the package of a file.
type Types struct {
	Pkg  *types.Package
	Info *types.Info // with the maps of NewInfo

	// IsTaken reports whether the package has something else called name, which Pkg does
	// not say: in its tests, or in another platform. The translation is the same there. It
	// can be nil.
	IsTaken func(name string) bool

	// Optional is the file whose translation has the type of the fields that can be absent,
	// if the package has some. See OptionalFile.
	Optional *ast.File
}

// NewInfo returns an Info with the maps that translations use.
func NewInfo() *types.Info {
	return &types.Info{
		Types:        make(map[ast.Expr]types.TypeAndValue),
		Defs:         make(map[*ast.Ident]types.Object),
		Uses:         make(map[*ast.Ident]types.Object),
		Implicits:    make(map[ast.Node]types.Object),
		Selections:   make(map[*ast.SelectorExpr]*types.Selection),
		Instances:    make(map[*ast.Ident]types.Instance),
		Scopes:       make(map[ast.Node]*types.Scope),
		Variants:     make(map[ast.Expr]*types.VariantUse),
		Patterns:     make(map[ast.Expr]*types.Pattern),
		Missing:      make(map[*ast.MatchExpr][]types.MissingPattern),
		Matches:      make(map[*ast.MatchExpr]bool),
		Chains:       make(map[ast.Expr][]*ast.TryExpr),
		FileVersions: make(map[*ast.File]string),
		Lambdas:      make(map[*ast.LambdaExpr]*types.Signature),
		Defaults:     make(map[*ast.CallExpr][]*types.DefaultValue),
		Fields:       make(map[*ast.CompositeLit][]*types.DefaultValue),
		Required:     make(map[*ast.CompositeLit][]*types.Var),
		Arguments:    make(map[*ast.CallExpr][]types.Argument),
		Terminating:  make(map[ast.Node]bool),
		Raises:       make(map[*ast.TryExpr]bool),
		PointerVars:  make(map[ast.Expr]ast.Expr),
		NoValues:     make(map[ast.Expr]bool),
		Asserts:      make(map[*ast.AssertStmt]*types.Var),
		Closings:     make(map[*ast.UseStmt]*types.Closing),
		Converted:    make(map[*ast.Ident]bool),
		GoFors:       make(map[*ast.GoForExpr]*types.GoFor),
		Optionals:    make(map[*ast.SelectorExpr]bool),

		Implementations: make(map[ast.Expr]types.Type),
	}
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
// text is empty. If there is no such expression, the error says what cannot be
// done, and how to avoid it.
func (l *lowerer) typeText(t types.Type, pos token.Pos, what, advice string) (string, *lowerError) {
	n := &typeNamer{l: l, pos: pos}
	n.visit(t)
	if n.problem == invalidType {
		return "", nil
	}
	if n.problem != "" {
		return "", &lowerError{pos, fmt.Sprintf("%s, %s: %s; %s", what, types.TypeString(t, types.RelativeTo(l.types.Pkg)), n.problem, advice)}
	}
	if !n.hidden {
		return n.text(t), nil
	}
	// Another declaration hides a name at pos, but not at the top level of the
	// file.
	n = &typeNamer{l: l, pos: token.NoPos}
	n.visit(t)
	if n.params != nil && n.problem == "" {
		if text, ok := l.genericAlias(t, n.params, pos); ok {
			return text, nil
		}
	}
	if n.hidden || n.problem != "" {
		return "", &lowerError{pos, fmt.Sprintf("%s, %s: other declarations hide a name in it; %s", what, types.TypeString(t, types.RelativeTo(l.types.Pkg)), advice)}
	}
	return l.alias("", n.text(t)), nil
}

// genericAlias returns the code at pos for t, which has the type parameters params, with an
// alias that has them too. It is for when something else hides a name of t there. ok is
// false if that cannot be done.
func (l *lowerer) genericAlias(t types.Type, params []*types.TypeParam, pos token.Pos) (text string, ok bool) {
	if v := l.goVersion(); v != "" && version.Compare(v, "go1.24") < 0 {
		return "", false
	}
	names := make([]string, len(params))
	for i, p := range params {
		if names[i] = p.Obj().Name(); l.lookup(names[i], pos) != p.Obj() {
			return "", false
		}
	}
	args := strings.Join(names, ", ")
	visit := func() *typeNamer {
		n := &typeNamer{l: l, pos: token.NoPos, tparams: names}
		n.visit(t)
		for _, p := range params {
			n.visit(p.Constraint())
		}
		return n
	}
	n := visit()
	if n.hidden { // by a type parameter, which has the name of a type in t
		for i, j := 0, 1; i < len(names); j++ {
			if name := "T" + strconv.Itoa(j); l.lookup(name, token.NoPos) == nil {
				names[i] = name
				i++
			}
		}
		t, params = types.RenameTypeParams(t, params, names)
		n = visit()
	}
	if n.hidden || n.problem != "" {
		return "", false
	}
	list := make([]string, len(params))
	for i, p := range params {
		list[i] = names[i] + " " + n.text(p.Constraint())
	}
	return l.alias("["+strings.Join(list, ", ")+"]", n.text(t)) + "[" + args + "]", true
}

// alias returns the name of a type that the translation declares at the end of the file, where
// text, the code for another one, has the meaning that it needs. tparams are the type
// parameters of the declaration, if it has some.
func (l *lowerer) alias(tparams, text string) string {
	for _, a := range l.aliases {
		if name, ok := strings.CutSuffix(a, tparams+" = "+text); ok && !strings.HasSuffix(name, "]") {
			return strings.TrimPrefix(name, "type ")
		}
	}
	name := l.aliasName()
	l.aliases = append(l.aliases, "type "+name+tparams+" = "+text)
	return name
}

// goVersion returns the version of Go of the file, or "" for the last one.
func (l *lowerer) goVersion() string {
	return cmp.Or(l.types.Info.FileVersions[l.AST], l.types.Pkg.GoVersion())
}

// aliasName returns a name for a type that the translation declares. It has that of
// the file, because the other files of the package can need one too.
func (l *lowerer) aliasName() string {
	var file strings.Builder
	base, _ := gotyfile.Cut(filepath.Base(l.Name))
	for _, r := range base {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			file.WriteRune(r)
		} else {
			fmt.Fprintf(&file, "_%x_", r)
		}
	}
	for i := 1; ; i++ {
		name := fmt.Sprintf("%sType%d_%s", l.prefix(), i, &file)
		if !l.names[name] && !l.isTaken(name) {
			l.names[name] = true
			return name
		}
	}
}

// invalidType is the problem of a type that has errors, which the type checker
// has reported.
const invalidType = "invalid type"

// A typeNamer looks at the names in a type.
type typeNamer struct {
	l       *lowerer
	pos     token.Pos          // where the type goes; token.NoPos is the top level of the file
	tparams []string           // type parameters that the type can have there, whatever they mean at pos
	hidden  bool               // some name has another meaning at pos
	params  []*types.TypeParam // those in the type
	problem string             // why the type has no name, if it does not
	long    bool               // the type has a literal that takes several lines in the code
	source  bool               // the code is of goty, where the variants of enums are not types
}

func (n *typeNamer) visit(t types.Type) {
	if n.problem != "" {
		return
	}
	switch t := t.(type) {
	case *types.Basic:
		switch t.Kind() {
		case types.Invalid, types.UntypedNil:
			n.problem = invalidType
			return
		case types.UnsafePointer:
			n.qualifier(types.Unsafe)
			return
		}
		n.object(types.Universe.Lookup(t.Name()))
	case *types.Named:
		n.named(t)
	case *types.Alias:
		n.named(t)
	case *types.TypeParam:
		if !slices.Contains(n.params, t) {
			n.params = append(n.params, t)
		}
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
		n.long = n.long || t.NumFields() > 1
		for f := range t.Fields() {
			n.member(f)
			if n.source {
				n.visit(f.ValueType())
			} else {
				n.visit(f.Type())
			}
		}
	case *types.Interface:
		n.long = n.long || t.NumExplicitMethods()+t.NumEmbeddeds() > 1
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

// named looks at a type with a name. A generic one without its type arguments is not a type,
// and the type checker has reported it: `match Opt { ... }`, with an enum Opt[T any].
func (n *typeNamer) named(t interface {
	Obj() *types.TypeName
	TypeParams() *types.TypeParamList
	TypeArgs() *types.TypeList
}) {
	if t.TypeParams().Len() > 0 && t.TypeArgs().Len() == 0 {
		n.problem = invalidType
		return
	}
	n.object(t.Obj())
	n.list(t.TypeArgs())
}

func (n *typeNamer) list(l *types.TypeList) {
	for t := range l.Types() {
		n.visit(t)
	}
}

func (n *typeNamer) tuple(t *types.Tuple) {
	for v := range t.Variables() {
		n.keyword(v.Name())
		n.visit(v.Type())
	}
}

// keyword looks at a name that goes in the code as it is. If that is of goty, the name cannot
// be one of its keywords.
func (n *typeNamer) keyword(name string) {
	if n.source && scanner.IsKeyword(name) {
		n.problem = name + " is a keyword of goty"
	}
}

// member looks at a field or method of a type literal.
func (n *typeNamer) member(obj types.Object) {
	n.keyword(obj.Name())
	if !obj.Exported() && obj.Pkg() != n.l.types.Pkg {
		n.problem = fmt.Sprintf("%s is not exported by package %s", obj.Name(), obj.Pkg().Path())
	}
}

// text returns the type in the code.
func (n *typeNamer) text(t types.Type) string {
	write := types.GoTypeString
	if n.source {
		write = types.TypeString
	}
	text := write(t, n.qualifier)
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

// object looks at the name of a type or constant.
func (n *typeNamer) object(obj types.Object) {
	n.keyword(obj.Name())
	pkg := obj.Pkg()
	if n.source && types.VariantOf(obj) != nil {
		n.problem = "it has no name in goty"
		return
	}
	if slices.Contains(n.tparams, obj.Name()) && (pkg == nil || pkg == n.l.types.Pkg) {
		if t, ok := obj.(*types.TypeName); !ok || !isTypeParam(t.Type()) {
			n.hidden = true
		}
		return
	}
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
		if n.qualifier(pkg) == "" && n.problem == "" && n.l.lookup(obj.Name(), n.pos) != obj { // a dot import
			n.hidden = true
		}
		return
	}
	if n.l.lookup(obj.Name(), n.pos) != obj {
		n.hidden = true
	}
}

func isTypeParam(t types.Type) bool {
	_, ok := t.(*types.TypeParam)
	return ok
}

// lookup returns what name means at pos; token.NoPos is the top level of the
// file. It returns nil for the names that the statement being written gives
// another meaning.
func (l *lowerer) lookup(name string, pos token.Pos) types.Object {
	scope := l.types.Info.Scopes[l.AST]
	if scope == nil {
		return nil
	}
	if pos.IsValid() {
		if slices.Contains(l.hiding, name) {
			return nil
		}
		if inner := scope.Innermost(pos); inner != nil {
			scope = inner
		}
	}
	in, obj := scope.LookupParent(name, pos)
	for l.messages.data[obj] { // Go does not have that variable: see dataUse
		in, obj = in.Parent().LookupParent(name, pos)
	}
	return obj
}

// qualifier returns the name of pkg in the file, which is empty if its names
// need none. If the file does not import it, it adds an import.
func (n *typeNamer) qualifier(pkg *types.Package) string {
	l := n.l
	if pkg == l.types.Pkg {
		return ""
	}
	name, hidden := l.importedAs(pkg.Path(), n.pos)
	if name == "" && l.importsNames(pkg.Path()) {
		return ""
	}
	if hidden {
		n.hidden = true
		return ""
	}
	if name != "" {
		n.keyword(name)
		return name
	}
	if !canImport(l.types.Pkg.Path(), pkg.Path()) {
		n.problem = fmt.Sprintf("package %s is internal to another module", pkg.Path())
		return ""
	}
	return l.addImport(pkg.Path(), pkg.Name())
}

// importedAs returns the name at pos of the package at path, if the file, or the
// translation, imports it. If it does, but other declarations hide its name
// there, it reports that. An import that the file does not use is an error that
// the translation must not hide, so it does not count.
func (l *lowerer) importedAs(path string, pos token.Pos) (name string, hidden bool) {
	for _, spec := range l.AST.Imports {
		var name *types.PkgName
		if spec.Name != nil {
			name, _ = l.types.Info.Defs[spec.Name].(*types.PkgName)
		} else {
			name, _ = l.types.Info.Implicits[spec].(*types.PkgName)
		}
		if name == nil || name.Imported().Path() != path || name.Name() == "." || name.Name() == "_" {
			continue
		}
		if !l.usesPackage(name) {
			l.names[name.Name()] = true // the one that the translation adds needs another name
			continue
		}
		if l.lookup(name.Name(), pos) == name {
			return name.Name(), false
		}
		hidden = true
	}
	for _, imp := range l.imports {
		if imp.path == path {
			return imp.name, false
		}
	}
	return "", hidden
}

// usesPackage reports whether the file uses an import.
func (l *lowerer) usesPackage(name *types.PkgName) bool {
	if l.packages == nil {
		l.packages = make(map[*types.PkgName]bool)
		for _, obj := range l.types.Info.Uses {
			if name, ok := obj.(*types.PkgName); ok {
				l.packages[name] = true
			}
		}
	}
	return l.packages[name]
}

// importsNames reports whether the file has a dot import of the package at path.
func (l *lowerer) importsNames(path string) bool {
	for _, spec := range l.AST.Imports {
		if spec.Name != nil && spec.Name.Name == "." {
			if p, err := strconv.Unquote(spec.Path.Value); err == nil && p == path {
				return true
			}
		}
	}
	return false
}

// addImport adds an import of the package at path, and returns the name it has
// in the file.
func (l *lowerer) addImport(path, name string) string {
	for i := 1; l.names[name] || l.isTaken(name); i++ {
		name = l.prefix() + "Pkg" + strconv.Itoa(i)
	}
	l.names[name] = true
	l.imports = append(l.imports, addedImport{name, path})
	return name
}

// importName returns the name at pos of the package at path, called name. If it
// has none there, it adds an import.
func (l *lowerer) importName(path, name string, pos token.Pos) string {
	if name, _ := l.importedAs(path, pos); name != "" {
		return name
	}
	return l.addImport(path, name)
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

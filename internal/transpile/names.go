package transpile

import (
	"bytes"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
)

// Names are the names in a file that tell whether its translation depends on
// the enums of other files, or on what their declarations say of parameters and
// fields, such as their default values. Level.Warn, connect("localhost") and
// Server{} can be in a file without goty's own syntax, and only the declarations
// of Level, connect and Server say that it has to be translated.
//
// Only the names count, not what they mean, so a file that seems to use an enum
// may not do it. Type-checking it takes time, but changes nothing.
type Names struct {
	Enums   []string // that the file declares
	Generic []string // those of Enums that have type parameters
	Aliases []Alias
	Uses    []string // those that may be of enums

	// Variants has the names that only the translation of the enums of the file has, such
	// as LevelDebug, and MayBe those in the file that can be one of them: goty has to
	// type-check it to say that there is no such thing. They are without any _ at their
	// end, because the enum has another name if something else has this one.
	Variants, MayBe []string

	// Funcs has the calls with fewer arguments than parameters that the functions
	// and methods of the file can have, each one as their name and the number of
	// arguments: connect/1. Calls has those that are in the file. Both can have
	// FieldsCall too, and the first one AttributesCall. They also have the fields that
	// can be absent, and what can be one of them after a ".": ?Email.
	Funcs, Calls []string

	// Imports are the paths of the packages that Uses, MayBe and Aliases may name
	// something of.
	Imports []string
}

// FieldsCall is in Names.Funcs if the file declares a field that is required, has a
// default value or can be absent, and in Names.Calls if it has a composite literal of a
// struct that can have such a field. There is no name in it because the literal can be of another type with
// the same fields, declared in a .go file: one that has the struct embedded, or a slice
// of it, whose elements need no type.
const FieldsCall = "{}"

// AttributesCall is in Names.Funcs if the file declares a type with attributes. Nothing
// depends on them, but the editor says what they are.
const AttributesCall = "@["

// Matter reports whether the file declares something that the translation of
// others can depend on.
func (n *Names) Matter() bool { return len(n.Enums) > 0 || len(n.Funcs) > 0 }

// An Alias is a declaration as type Name = Pkg.Type.
type Alias struct {
	Name string
	Pkg  string // the name of the package of Type in the file; "" if it has none
	Type string // without its type arguments
}

// Names returns the names in f.
func (f *Source) Names() *Names {
	n := new(Names)
	if f.AST == nil {
		return n
	}
	imports := make(map[string]bool)
	for _, spec := range f.AST.Imports {
		if name, _ := importName(spec); name != "" {
			imports[name] = true // if it has another name, it is one use more
		}
	}
	uses, pkgs, calls, maybe := make(map[string]bool), make(map[string]bool), make(map[string]bool), make(map[string]bool)
	marked := false     // whether some field is
	attributes := false // whether some type has them
	ast.Inspect(f.AST, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.EnumDecl:
			n.Enums = append(n.Enums, node.Name.Name)
			if node.TypeParams != nil {
				n.Generic = append(n.Generic, node.Name.Name)
			}
			if node.HasData() {
				r, size := utf8.DecodeRuneInString(node.Name.Name)
				n.Variants = append(n.Variants, variantName("is"+string(unicode.ToUpper(r))+node.Name.Name[size:]))
			}
			for _, v := range node.Variants {
				n.Variants = append(n.Variants, variantName(node.Name.Name+v.Name.Name))
			}
		case *ast.GenDecl:
			attributes = attributes || node.Attrs != nil
		case *ast.TypeSpec:
			attributes = attributes || node.Attrs != nil
			if pkg, name := typeName(node.Type); node.Assign.IsValid() && name != "" {
				n.Aliases = append(n.Aliases, Alias{node.Name.Name, pkg, name})
				pkgs[pkg] = true
			}
		case *ast.FuncDecl:
			if node.Recv != nil && len(node.Recv.List) == 1 { // it can be a method of an enum
				_, name := typeName(node.Recv.List[0].Type)
				uses[name] = true
			}
			n.Funcs = append(n.Funcs, shortCalls(node)...)
		case *ast.CallExpr:
			if name := calledName(node.Fun); name != "" {
				calls[callName(name, len(node.Args))] = true
			}
		case *ast.StructType:
			marked = marked || hasMarks(node)
			for _, f := range node.Fields.List {
				if f.Optional.IsValid() {
					for _, name := range f.Names {
						n.Funcs = append(n.Funcs, optionalMark+name.Name)
					}
				}
			}
		case *ast.CompositeLit:
			if node.Type != nil && canHaveMarks(node.Type, []*ast.CompositeLit{node}) {
				calls[FieldsCall] = true
			}
		case *ast.SelectorExpr:
			calls[optionalMark+node.Sel.Name] = true
			if pkg, name := typeName(node.X); pkg != "" || !imports[name] {
				uses[name] = true
				pkgs[pkg] = true
			} else if isCompound(node.Sel.Name) {
				pkgs[name] = true
			}
		case *ast.Ident:
			if isCompound(node.Name) {
				maybe[variantName(node.Name)] = true
			}
		}
		return true
	})
	if marked {
		n.Funcs = append(n.Funcs, FieldsCall)
	}
	if attributes {
		n.Funcs = append(n.Funcs, AttributesCall)
	}
	delete(uses, "")
	n.Uses = slices.Sorted(maps.Keys(uses))
	n.Calls = slices.Sorted(maps.Keys(calls))
	n.MayBe = slices.Sorted(maps.Keys(maybe))
	n.Imports = importsOf(f.AST.Imports, pkgs)
	return n
}

// variantName returns name, that of something in the translation of an enum, as it is in
// Names.
func variantName(name string) string { return strings.TrimRight(name, "_") }

// isCompound reports whether name can be the one of an enum and the one of a variant, which
// begins with an upper case letter.
func isCompound(name string) bool {
	_, size := utf8.DecodeRuneInString(name)
	return strings.ContainsFunc(name[size:], unicode.IsUpper)
}

// optionalMark is before the names of the fields that can be absent in Names.Funcs and
// Names.Calls.
const optionalMark = "?"

// hasMarks reports whether a field of s is required, has a default value or can be absent.
func hasMarks(s *ast.StructType) bool {
	return slices.ContainsFunc(s.Fields.List, func(f *ast.Field) bool { return f.Attrs != nil || f.Default != nil || f.Optional.IsValid() })
}

// canHaveMarks reports whether lits, composite literals of type typ, or those of their
// elements that do not say their type, can be of structs with fields that are required,
// have default values or can be absent. Any name can be one of them: even int can be another type.
func canHaveMarks(typ ast.Expr, lits []*ast.CompositeLit) bool {
	if len(lits) == 0 {
		return false
	}
	switch typ := typ.(type) {
	case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr:
		return true
	case *ast.ParenExpr:
		return canHaveMarks(typ.X, lits)
	case *ast.StarExpr:
		return canHaveMarks(typ.X, lits)
	case *ast.ArrayType:
		_, values := untyped(lits)
		return canHaveMarks(typ.Elt, values)
	case *ast.MapType:
		keys, values := untyped(lits)
		return canHaveMarks(typ.Key, keys) || canHaveMarks(typ.Value, values)
	case *ast.StructType:
		return hasMarks(typ) || slices.ContainsFunc(typ.Fields.List, func(f *ast.Field) bool { return f.Names == nil })
	}
	return false
}

// untyped returns the elements of lits that are composite literals without a type, and
// the keys of them that are.
func untyped(lits []*ast.CompositeLit) (keys, values []*ast.CompositeLit) {
	add := func(list *[]*ast.CompositeLit, e ast.Expr) {
		if lit, ok := e.(*ast.CompositeLit); ok && lit.Type == nil {
			*list = append(*list, lit)
		}
	}
	for _, lit := range lits {
		for _, e := range lit.Elts {
			if kv, ok := e.(*ast.KeyValueExpr); ok {
				add(&keys, kv.Key)
				e = kv.Value
			}
			add(&values, e)
		}
	}
	return keys, values
}

// shortCalls returns the calls of the function or method d with fewer arguments
// than it has parameters, as in Names.
func shortCalls(d *ast.FuncDecl) []string {
	var calls []string
	args := 0
	for _, f := range d.Type.Params.List {
		if _, variadic := f.Type.(*ast.Ellipsis); variadic {
			break
		}
		if f.Default != nil {
			calls = append(calls, callName(d.Name.Name, args))
		}
		args += max(len(f.Names), 1)
	}
	return calls
}

func callName(name string, args int) string { return name + "/" + strconv.Itoa(args) }

// calledName returns the name of the function or method that e denotes, if it
// has one.
func calledName(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			return x.Sel.Name
		case *ast.ParenExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		default:
			return ""
		}
	}
}

// importName returns the name that spec gives to a package, and whether it is
// the one of the package for sure and not only the usual one for its path.
func importName(spec *ast.ImportSpec) (name string, sure bool) {
	if spec.Name != nil {
		return spec.Name.Name, true
	}
	p, err := strconv.Unquote(spec.Path.Value)
	if err != nil {
		return "", false
	}
	return path.Base(p), false
}

// importsOf returns the paths of the imports whose package can have one of
// names in the file.
func importsOf(specs []*ast.ImportSpec, names map[string]bool) []string {
	delete(names, "")
	known := make(map[string]bool)
	for _, spec := range specs {
		name, _ := importName(spec)
		known[name] = true
	}
	// A name that is not in the imports can be of a variable, or of a package
	// whose path says another.
	others := false
	for name := range names {
		others = others || !known[name]
	}
	paths := make(map[string]bool)
	for _, spec := range specs {
		name, sure := importName(spec)
		if names[name] || name == "." || !sure && others {
			if p, err := strconv.Unquote(spec.Path.Value); err == nil && p != "C" && p != "unsafe" {
				paths[p] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(paths))
}

// typeName returns the name of the type that e denotes, if it denotes one with
// a name, and that of its package there, without its type arguments.
func typeName(e ast.Expr) (pkg, name string) {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return "", x.Name
		case *ast.SelectorExpr:
			if pkg, ok := x.X.(*ast.Ident); ok {
				return pkg.Name, x.Sel.Name
			}
			return "", ""
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		default:
			return "", ""
		}
	}
}

// Enums returns the names that denote enums in the files with the given names,
// and what is in their Funcs and Variants: what Names.Use needs.
func Enums(files []*Names) map[string]bool {
	return enumNames(files, func(n *Names) []string { return slices.Concat(n.Enums, n.Funcs, n.Variants) })
}

// GenericEnums is Enums for those with type parameters.
func GenericEnums(files []*Names) map[string]bool {
	return enumNames(files, func(n *Names) []string { return n.Generic })
}

func enumNames(files []*Names, declared func(*Names) []string) map[string]bool {
	enums := make(map[string]bool)
	for _, n := range files {
		for _, name := range declared(n) {
			enums[name] = true
		}
	}
	for more := len(enums) > 0; more; {
		more = false
		for _, n := range files {
			for _, a := range n.Aliases {
				if enums[a.Type] && !enums[a.Name] {
					enums[a.Name] = true
					more = true
				}
			}
		}
	}
	return enums
}

// Use reports whether the file uses one of the names of enums, or has one of the
// calls there.
func (n *Names) Use(enums map[string]bool) bool {
	in := func(name string) bool { return enums[name] }
	return len(enums) > 0 && (slices.ContainsFunc(n.Uses, in) || slices.ContainsFunc(n.Calls, in) || slices.ContainsFunc(n.MayBe, in))
}

// String returns n as ParseNames reads it.
func (n *Names) String() string {
	var aliases []string
	for _, a := range n.Aliases {
		aliases = append(aliases, a.Name, a.Pkg+"."+a.Type)
	}
	var lines []string
	for _, list := range [][]string{n.Enums, n.Generic, aliases, n.Uses, n.Imports, n.Funcs, n.Calls, n.Variants, n.MayBe} {
		lines = append(lines, strings.Join(list, " "))
	}
	return strings.Join(lines, "\n")
}

// ParseNames returns the names that String has written.
func ParseNames(s string) *Names {
	n := new(Names)
	var aliases []string
	for _, list := range []*[]string{&n.Enums, &n.Generic, &aliases, &n.Uses, &n.Imports, &n.Funcs, &n.Calls, &n.Variants, &n.MayBe} {
		var line string
		line, s, _ = strings.Cut(s, "\n")
		if line != "" {
			*list = strings.Split(line, " ")
		}
	}
	for pair := range slices.Chunk(aliases, 2) {
		if len(pair) == 2 {
			pkg, typ, _ := strings.Cut(pair[1], ".")
			n.Aliases = append(n.Aliases, Alias{pair[0], pkg, typ})
		}
	}
	return n
}

// GoAliases returns the names in src, a Go file, with nothing but its aliases and
// the imports for them. It does not parse the file: there can be many. It may
// take something else for an alias.
func GoAliases(src []byte) *Names {
	n := &Names{Aliases: aliasesIn(src)}
	pkgs := make(map[string]bool)
	for _, a := range n.Aliases {
		pkgs[a.Pkg] = true
	}
	if len(n.Aliases) > 0 {
		if f, _ := parser.ParseFile(token.NewFileSet(), "a.go", src, parser.ImportsOnly|parser.SkipObjectResolution); f != nil {
			n.Imports = importsOf(f.Imports, pkgs)
		}
	}
	return n
}

// Declared returns the names in src, a .gty file, that others can use: its enums,
// Funcs, and its aliases, with the imports for these.
func Declared(src []byte) *Names {
	n := GoAliases(src)
	all := Parse(token.NewFileSet(), "", src).Names()
	n.Enums, n.Generic, n.Funcs, n.Variants = all.Enums, all.Generic, all.Funcs, all.Variants
	return n
}

func aliasesIn(src []byte) []Alias {
	var list []Alias
	add := func(line []byte) {
		if a, ok := aliasIn(line); ok {
			list = append(list, a)
		}
	}
	keyword := []byte("type")
	for rest := src; ; {
		i := bytes.Index(rest, keyword)
		if i < 0 {
			return list
		}
		before := rest[:i]
		rest = rest[i+len(keyword):]
		if len(bytes.TrimLeft(before[bytes.LastIndexByte(before, '\n')+1:], " \t")) > 0 || len(rest) == 0 || rest[0] != ' ' && rest[0] != '\t' {
			continue
		}
		line, _, _ := bytes.Cut(rest, []byte("\n"))
		if line = bytes.TrimLeft(line, " \t"); len(line) == 0 || line[0] != '(' {
			add(line)
			continue
		}
		for line := range bytes.Lines(rest) {
			line = bytes.TrimLeft(line, " \t(")
			if len(line) > 0 && line[0] == ')' {
				break
			}
			add(line)
		}
	}
}

// aliasIn returns the alias that line declares, without the keyword.
func aliasIn(line []byte) (Alias, bool) {
	name, line := leadingIdent(line)
	line = bytes.TrimLeft(line, " \t")
	if len(line) > 0 && line[0] == '[' { // type parameters
		i := bytes.IndexByte(line, '=')
		if i < 0 {
			return Alias{}, false
		}
		line = line[i:]
	}
	line, ok := bytes.CutPrefix(line, []byte("="))
	if name == "" || !ok {
		return Alias{}, false
	}
	pkg, typ := "", ""
	typ, line = leadingIdent(bytes.TrimLeft(line, " \t("))
	if line, ok := bytes.CutPrefix(line, []byte(".")); ok {
		pkg = typ
		typ, _ = leadingIdent(line)
	}
	return Alias{name, pkg, typ}, typ != ""
}

// leadingIdent returns the identifier that b begins with, and the rest.
func leadingIdent(b []byte) (string, []byte) {
	i := 0
	for i < len(b) {
		r, size := utf8.DecodeRune(b[i:])
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			break
		}
		i += size
	}
	return string(b[:i]), b[i:]
}

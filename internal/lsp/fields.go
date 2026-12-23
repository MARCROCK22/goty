package lsp

import (
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Default values and attributes of fields in what gopls says about a field or a struct, those that
// can be absent, and the attributes of types.
// As for those of parameters, goty-lsp asks it where they are declared: see defaults.go.

// fieldAt returns the name that a hover request is about, if there are fields with
// default values or attributes, or types with attributes. all are the translations that gopls has.
func (p *proxy) fieldAt(m message, all map[string]*translation) *functionName {
	if !p.enums.enums[transpile.FieldsCall] && !p.enums.enums[transpile.AttributesCall] {
		return nil
	}
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	return p.functionName(d.goPath, src, identAt(src.AST, at), all)
}

// addFields adds to result, the answer of gopls to the hover request q about a field or
// a type, what the source says of the fields and of the type.
func (p *proxy) addFields(result any, q *pending, enc encoding) {
	const begin, end, field = "```go\n", "\n```", "field "
	text := object(object(result)["contents"])
	s, _ := text["value"].(string)
	before, rest, ok := strings.Cut(s, begin)
	code, after, ok2 := strings.Cut(rest, end)
	isField := strings.HasPrefix(code, field)
	if !ok || !ok2 || before != "" || !isField && !strings.HasPrefix(code, "type ") {
		return
	}
	definition := func(name *functionName) (path string, src *transpile.Source, decl ast.Node) {
		uri, at, ok := p.place(p.ask("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": name.uri}, "position": name.at}))
		if !ok {
			return "", nil, nil
		}
		src, decl = p.fieldDecl(uri, at, q.all, enc)
		return pathFromURI(uri), src, decl
	}
	path, src, decl := definition(q.field)
	if _, ok := decl.(*ast.TypeSpec); ok && isField { // the name of the type is the one of an embedded field
		src, decl = p.fieldDecl(q.field.uri, q.field.at, q.all, enc)
	}
	for range 5 { // code has the declaration of the type after that of another name for it
		spec, ok := decl.(*ast.TypeSpec)
		if !ok || !spec.Assign.IsValid() || q.all[path] == nil {
			break
		}
		names := fieldNames(&ast.Field{Type: spec.Type})
		if names == nil {
			break
		}
		name := p.functionName(path, src, names[0], q.all)
		if name == nil {
			break
		}
		path, src, decl = definition(name)
	}
	switch decl := decl.(type) {
	case *ast.Field:
		if !isField {
			return
		}
		const prefix, suffix = "type T struct {\n\t", "\n}"
		old := prefix + strings.TrimPrefix(code, field) + suffix
		code = withFields(old, nil, func(t goast.Expr, add func(*goast.Field, *ast.Field)) {
			if t, ok := t.(*goast.StructType); ok && len(t.Fields.List) == 1 {
				sameField(t.Fields.List[0], decl, add)
			}
		}, src)
		if code == old {
			return
		}
		code = field + strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(code, prefix), suffix), "\n\t", "\n")
	case *ast.TypeSpec:
		if isField {
			return
		}
		code = withFields(code, typeAttributes(src.AST, decl), func(t goast.Expr, add func(*goast.Field, *ast.Field)) { sameFields(t, decl.Type, add) }, src)
	default:
		return
	}
	text["value"] = "```goty\n" + code + end + after
}

// typeAttributes returns the attributes of the type that spec declares in file, or nil.
func typeAttributes(file *ast.File, spec *ast.TypeSpec) *ast.Attributes {
	for _, d := range file.Decls {
		if d, ok := d.(*ast.GenDecl); ok && d.Attrs != nil && slices.Contains(d.Specs, ast.Spec(spec)) {
			return d.Attrs
		}
	}
	return spec.Attrs
}

// withFields returns code, the declaration of a type, which can be after that of another
// name for it, with attrs, its attributes, which can be nil, and with what the fields of goty
// have and those of Go do not. pairs calls add for each two that are the same, and src is the
// source of the former.
func withFields(code string, attrs *ast.Attributes, pairs func(t goast.Expr, add func(*goast.Field, *ast.Field)), src *transpile.Source) string {
	const header = "package p\n\n"
	fset := token.NewFileSet()
	file, err := goparser.ParseFile(fset, "", header+code, goparser.SkipObjectResolution)
	if err != nil || len(file.Decls) == 0 {
		return code
	}
	decl, ok := file.Decls[len(file.Decls)-1].(*goast.GenDecl)
	if !ok || len(decl.Specs) != 1 {
		return code
	}
	spec, ok := decl.Specs[0].(*goast.TypeSpec)
	if !ok {
		return code
	}
	type edit struct {
		from, to int
		text     string
	}
	var list []edit
	source := func(n ast.Node) string {
		s := string(src.Src[src.File.Offset(n.Pos()):src.File.Offset(n.End())])
		if strings.Contains(s, "\n") {
			return strings.Join(strings.Fields(s), " ")
		}
		return s
	}
	add := func(from, to token.Pos, text string) {
		list = append(list, edit{fset.Position(from).Offset, fset.Position(to).Offset, text})
	}
	if attrs != nil {
		add(decl.Pos(), decl.Pos(), source(attrs)+"\n")
	}
	pairs(spec.Type, func(f *goast.Field, from *ast.Field) {
		if value := optionalType(f, from); value != nil {
			add(f.Names[0].End(), value.Pos(), "? ")
			add(value.End(), f.Type.End(), "")
			if f.Tag != nil {
				tag := ""
				if from.Tag != nil {
					tag = from.Tag.Value
				}
				add(f.Tag.Pos(), f.Tag.End(), tag)
			}
		}
		if from.Default != nil {
			add(f.Type.End(), f.Type.End(), " = "+source(from.Default.Value))
		}
		if from.Attrs != nil {
			add(f.End(), f.End(), " "+source(from.Attrs))
		}
	})
	if list == nil {
		return code
	}
	code = header + code
	slices.SortStableFunc(list, func(a, b edit) int { return a.from - b.from })
	for _, e := range slices.Backward(list) {
		code = code[:e.from] + e.text + code[e.to:]
	}
	if formatted, err := format.Source([]byte(code)); err == nil {
		code = string(formatted)
	}
	return strings.TrimSuffix(strings.TrimPrefix(code, header), "\n")
}

// optionalType returns the type of the value of f, in Go, if from is the same field in goty and can be
// absent, or nil.
func optionalType(f *goast.Field, from *ast.Field) goast.Expr {
	if index, ok := f.Type.(*goast.IndexExpr); ok && from.Optional.IsValid() && len(f.Names) == 1 {
		return index.Index
	}
	return nil
}

// sameFields calls add for the fields of the structs in t and from, which are the same
// type in Go and in goty. t may not have them all.
func sameFields(t goast.Expr, from ast.Expr, add func(*goast.Field, *ast.Field)) {
	switch t := t.(type) {
	case *goast.ParenExpr:
		if from, ok := from.(*ast.ParenExpr); ok {
			sameFields(t.X, from.X, add)
		}
	case *goast.StarExpr:
		if from, ok := from.(*ast.StarExpr); ok {
			sameFields(t.X, from.X, add)
		}
	case *goast.ArrayType:
		if from, ok := from.(*ast.ArrayType); ok {
			sameFields(t.Elt, from.Elt, add)
		}
	case *goast.MapType:
		if from, ok := from.(*ast.MapType); ok {
			sameFields(t.Key, from.Key, add)
			sameFields(t.Value, from.Value, add)
		}
	case *goast.ChanType:
		if from, ok := from.(*ast.ChanType); ok {
			sameFields(t.Value, from.Value, add)
		}
	case *goast.StructType:
		from, ok := from.(*ast.StructType)
		if !ok {
			return
		}
		named := make(map[string]*ast.Field)
		for _, f := range from.Fields.List {
			for _, name := range fieldNames(f) {
				named[name.Name] = f
			}
		}
		for _, f := range t.Fields.List {
			name := embeddedName(f.Type)
			if len(f.Names) > 0 {
				name = f.Names[0]
			}
			if name == nil || named[name.Name] == nil {
				continue
			}
			sameField(f, named[name.Name], add)
		}
	}
}

// sameField calls add for f and from, which are the same field, and for those of the structs in their types.
func sameField(f *goast.Field, from *ast.Field, add func(*goast.Field, *ast.Field)) {
	add(f, from)
	typ := f.Type
	if value := optionalType(f, from); value != nil {
		typ = value
	}
	sameFields(typ, from.Type, add)
}

// fieldNames returns the names of the fields that f declares.
func fieldNames(f *ast.Field) []*ast.Ident {
	if len(f.Names) > 0 {
		return f.Names
	}
	e := f.Type
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return []*ast.Ident{x}
		case *ast.SelectorExpr:
			return []*ast.Ident{x.Sel}
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		default:
			return nil
		}
	}
}

// embeddedName returns the name of an embedded field of type e, or nil.
func embeddedName(e goast.Expr) *goast.Ident {
	for {
		switch x := e.(type) {
		case *goast.Ident:
			return x
		case *goast.SelectorExpr:
			return x.Sel
		case *goast.StarExpr:
			e = x.X
		case *goast.IndexExpr:
			e = x.X
		case *goast.IndexListExpr:
			e = x.X
		default:
			return nil
		}
	}
}

// fieldDecl returns the declaration in a file of goty of the field or type whose name is
// at a place of gopls: an *ast.Field or an *ast.TypeSpec, or nil.
func (p *proxy) fieldDecl(uri string, at position, all map[string]*translation, enc encoding) (*transpile.Source, ast.Node) {
	path := pathFromURI(uri)
	if tr := all[path]; tr != nil && tr.file != nil {
		src := tr.file
		if src.AST == nil {
			return nil, nil
		}
		place, _ := tr.toText(textRange{at, at}, enc)
		off := newIndexedText(src.Src).offset(place.Start, enc)
		var found ast.Node
		ast.Inspect(src.AST, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.TypeSpec:
				if src.File.Offset(n.Name.Pos()) == off {
					found = n
				}
			case *ast.StructType:
				for _, f := range n.Fields.List {
					if slices.ContainsFunc(fieldNames(f), func(id *ast.Ident) bool { return src.File.Offset(id.Pos()) == off }) {
						found = f
					}
				}
			}
			return found == nil
		})
		return src, found
	}

	// Of another module, where go compiles what goty export has written. The type
	// declarations there have the same fields.
	text, err := os.ReadFile(path)
	if err != nil || !transpile.IsExport(path, text) {
		return nil, nil
	}
	file, d := p.parseGo(uri, all)
	if file == nil {
		return nil, nil
	}
	off := d.text.offset(at, enc)
	typ, index := "", -1 // the place among the names of the fields in typ
	for _, decl := range file.Decls {
		gen, ok := decl.(*goast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			spec, ok := spec.(*goast.TypeSpec)
			if !ok || d.file.Offset(spec.Pos()) > off || d.file.Offset(spec.End()) < off {
				continue
			}
			typ = spec.Name.Name
			if d.file.Offset(spec.Name.Pos()) == off {
				break
			}
			count := 0
			goast.Inspect(spec.Type, func(n goast.Node) bool {
				if s, ok := n.(*goast.StructType); ok {
					for _, f := range s.Fields.List {
						names := f.Names
						if len(names) == 0 {
							names = []*goast.Ident{embeddedName(f.Type)}
						}
						for _, id := range names {
							if id != nil && d.file.Offset(id.Pos()) == off {
								index = count
							}
							count++
						}
					}
				}
				return true
			})
			if index < 0 {
				return nil, nil
			}
		}
	}
	name, source, err := gotyfile.Read(path, os.ReadFile)
	if err != nil || typ == "" {
		return nil, nil
	}
	src := transpile.Parse(token.NewFileSet(), name, source)
	if src.AST == nil {
		return nil, nil
	}
	for _, decl := range src.AST.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			spec, ok := spec.(*ast.TypeSpec)
			if !ok || spec.Name.Name != typ {
				continue
			}
			if index < 0 {
				return src, spec
			}
			var found ast.Node
			count := 0
			ast.Inspect(spec.Type, func(n ast.Node) bool {
				if s, ok := n.(*ast.StructType); ok {
					for _, f := range s.Fields.List {
						names := max(1, len(f.Names))
						if found == nil && index < count+names {
							found = f
						}
						count += names
					}
				}
				return found == nil
			})
			return src, found
		}
	}
	return nil, nil
}

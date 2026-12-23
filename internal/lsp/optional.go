package lsp

import (
	"cmp"
	"encoding/json"
	"fmt"
	goast "go/ast"
	"go/format"
	"go/scanner"
	gotoken "go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The fields that can be absent. In a .gty file, what gopls says about them has the type that they
// have in Go, a struct: goty-lsp writes it as the source does, and leaves out what only a .go file can have.

// optionalPrefix is before the type of a field that can be absent, where its name is in another place.
const optionalPrefix = "? "

// optionals is what goty-lsp knows about these fields for a request in a .gty file.
type optionals struct {
	declared map[string]bool // see transpile.Names.Funcs
	// packages are the names of those that have in Go the type of these fields, and here those
	// that have it with no name before.
	packages map[string]bool
	here     bool
	// inField tells that a completion is after the dot of p.Name., which is only possible in Go.
	inField bool
}

// newOptionals returns what the .gty file at path needs, or nil if there are no such fields. all are the translations that
// gopls has.
func newOptionals(declared map[string]bool, all map[string]*translation, path string) *optionals {
	if !declared[transpile.FieldsCall] {
		return nil
	}
	o := &optionals{declared: declared, packages: make(map[string]bool)}
	for other, tr := range all {
		if tr.file == nil || tr.file.AST == nil || !tr.file.AST.Optional.IsValid() {
			continue
		}
		o.packages[strings.TrimSuffix(tr.file.AST.Name.Name, "_test")] = true
		o.here = o.here || filepath.Dir(other) == filepath.Dir(path)
	}
	return o
}

// optionalsIn returns newOptionals for the .gty files, and nil for any other, which can be called with a lock of p.
func (p *proxy) optionalsIn(all map[string]*translation, declared map[string]bool) func(path string) *optionals {
	known := make(map[string]*optionals) // by directory
	return func(path string) *optionals {
		if all[path] == nil && !p.isGotyFile(path) {
			return nil
		}
		dir := filepath.Dir(path)
		o, ok := known[dir]
		if !ok {
			o = newOptionals(declared, all, path)
			known[dir] = o
		}
		return o
	}
}

// optionals is newOptionals for the request m, which is about the file at path.
func (p *proxy) optionals(m message, path string, all map[string]*translation) *optionals {
	o := newOptionals(p.enums.enums, all, path)
	if o == nil {
		return nil
	}
	if m.Method != "textDocument/completion" {
		return o
	}
	d, info, at := p.typesAt(m.Params)
	if info == nil {
		return o
	}
	src := p.parse(d)
	for _, pkg := range info.Pkg.Imports() { // it can be of another module
		if hasOptional(pkg) {
			o.packages[pkg.Name()] = true
		}
	}
	ast.Inspect(src.AST, func(n ast.Node) bool {
		if n == nil || n.Pos() > at || n.End() < at {
			return false
		}
		if e, ok := n.(*ast.SelectorExpr); ok && e.X.End() < at {
			o.inField = o.inField || isOptional(e.X, info)
		}
		return true
	})
	return o
}

// hasOptional reports whether pkg, which another one imports, declares fields that can be absent.
func hasOptional(pkg *types.Package) bool {
	return slices.ContainsFunc(pkg.Scope().Names(), func(name string) bool {
		obj, ok := pkg.Scope().Lookup(name).(*types.TypeName)
		if !ok {
			return false
		}
		fields, ok := obj.Type().Underlying().(*types.Struct)
		return ok && slices.ContainsFunc(slices.Collect(fields.Fields()), func(f *types.Var) bool { return f.IsOptional() && f.Pkg() == pkg })
	})
}

// isOptional reports whether e is a field that can be absent.
func isOptional(e ast.Expr, info *transpile.Types) bool {
	s, ok := ast.Unparen(e).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	v, ok := info.Info.Uses[s.Sel].(*types.Var)
	return ok && v.IsOptional()
}

// adds reports whether goty adds to the package with the name pkg, or to the one of the file if it is "", the type of these
// fields.
func (o *optionals) adds(pkg string) bool { return pkg == "" && o.here || pkg != "" && o.packages[pkg] }

// madeOptional matches what gopls offers as a value for one of these fields: api.Field[string]{}.
var madeOptional = regexp.MustCompile(`^&?(?:([\pL_][\pL\pN_]*)\.)?` + types.OptionalName + `\b`)

// keeps reports whether item, a completion of gopls, can be in a .gty file.
func (o *optionals) keeps(item map[string]any) bool {
	if o.inField {
		return false
	}
	label, _ := item["label"].(string)
	if m := madeOptional.FindStringSubmatch(label); m != nil {
		if kind := fmt.Sprint(item["kind"]); kind != "5" && o.adds(m[1]) { // but a field can have that name
			return false
		}
	}
	names := strings.Split(label, ".")
	if detail, _ := item["detail"].(string); len(names) > 1 && o.declared["?"+names[len(names)-1]] {
		if _, rest, ok := o.valueType(detail); ok && rest == "" {
			return false // for gopls it has the type of the place, as p.Name in q.Name = p.Name, which is an error
		}
	}
	for i, name := range names[1:] {
		// p.Name.Value, where p.Name is all that a .gty file can have
		switch name, _, _ := strings.Cut(name, "("); name {
		case "Set", "Value", "IsZero", "MarshalJSON", "UnmarshalJSON":
			if o.declared["?"+names[i]] {
				return false
			}
		}
	}
	return true
}

// optionalAt returns the name that the request m is about, if it can be that of a field that can be absent.
func (p *proxy) optionalAt(m message, all map[string]*translation) *functionName {
	name := p.fieldAt(m, all)
	if name == nil || !p.enums.enums["?"+name.name] {
		return nil
	}
	return name
}

// valueTypeOf returns where the type of the values of q.optional is declared, or nil if it is not a field that
// can be absent. In Go, the type of the field is another one.
func (p *proxy) valueTypeOf(q *pending, enc encoding) any {
	uri, at, ok := p.place(p.ask("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": q.optional.uri}, "position": q.optional.at}))
	if !ok {
		return nil
	}
	file, d := p.parseGo(uri, q.all)
	if file == nil {
		return nil
	}
	off := d.text.offset(at, enc)
	var name *goast.Ident
	goast.Inspect(file, func(n goast.Node) bool {
		if f, ok := n.(*goast.Field); ok && len(f.Names) == 1 && d.file.Offset(f.Names[0].Pos()) == off {
			if t, ok := f.Type.(*goast.IndexExpr); ok {
				name = typeNameIn(t.Index)
			}
		}
		return name == nil
	})
	if name == nil {
		return nil
	}
	answer, ok := p.await(p.ask(q.method, map[string]any{"textDocument": map[string]any{"uri": uri}, "position": d.position(name.Pos(), enc)}))
	if !ok || len(answer.Error) > 0 {
		return nil
	}
	places, ok := decode(answer.Result)
	if !ok || places == nil {
		return nil
	}
	places, err := (&pending{method: q.method, all: q.all, tr: q.all[pathFromURI(uri)], exact: true}).mapResult(places, enc)
	if err != nil {
		return nil
	}
	return places
}

// typeNameIn returns the name of the type whose declaration gopls shows for a value of type t, or nil.
func typeNameIn(t goast.Expr) *goast.Ident {
	switch t := t.(type) {
	case *goast.Ident:
		return t
	case *goast.SelectorExpr:
		return t.Sel
	case *goast.ParenExpr:
		return typeNameIn(t.X)
	case *goast.StarExpr:
		return typeNameIn(t.X)
	case *goast.ArrayType:
		return typeNameIn(t.Elt)
	case *goast.ChanType:
		return typeNameIn(t.Value)
	case *goast.IndexExpr:
		return typeNameIn(t.X)
	case *goast.IndexListExpr:
		return typeNameIn(t.X)
	}
	return nil
}

// source returns v, a part of the answer of gopls, with the types of these fields as the source has them.
func (o *optionals) source(v any) any {
	switch v := v.(type) {
	case string:
		return o.text(v)
	case []any:
		for i := range v {
			v[i] = o.source(v[i])
		}
	case map[string]any:
		name, ok := v["label"].(string) // a completion
		if !ok {
			name, _ = v["name"].(string) // a symbol
		}
		detail, hasDetail := v["detail"].(string)
		for k := range v {
			switch k {
			case "data", "arguments", "newText", "insertText", "uri", "textEdit", "additionalTextEdits", "detail", "label", "name":
			default:
				v[k] = o.source(v[k])
			}
		}
		if label, ok := v["label"].(string); ok && !hasDetail { // of a signature, for example
			v["label"] = o.text(label)
		}
		if hasDetail {
			v["detail"] = o.text(detail)
			if value, rest, ok := o.valueType(detail); ok && rest == "" && o.declared["?"+name[strings.LastIndexByte(name, '.')+1:]] {
				v["detail"] = optionalPrefix + value
			}
		}
	}
	return v
}

// structType matches the beginning of the type of one of these fields in Go.
var structType = regexp.MustCompile(`^(?:[\pL_][\pL\pN_]*\.)?` + types.OptionalName + `\[`)

// valueType returns the type of the value of a field whose type in Go text begins with, and what is after it.
func (o *optionals) valueType(text string) (value, rest string, ok bool) {
	at := structType.FindStringIndex(text)
	if at == nil {
		return "", text, false
	}
	args, rest := typeArguments(text[at[1]-1:])
	if len(args) != 1 {
		return "", text, false
	}
	return o.text(args[0]), rest, true
}

// optionalField matches the name of a field and the beginning of its type.
var optionalField = regexp.MustCompile(`([\pL_][\pL\pN_]*)\s+(?:[\pL_][\pL\pN_]*\.)?` + types.OptionalName + `\[`)

// text returns text, which can have structs in Go, with those of these fields that it has as in goty:
//
//	struct{Name api.Field[string] "json:\"name,omitzero\""}
//
//	struct{Name? string "json:\"name\""}
func (o *optionals) text(text string) string {
	if !strings.Contains(text, types.OptionalName+"[") {
		return text
	}
	var b strings.Builder
	for {
		at := optionalField.FindStringSubmatchIndex(text)
		if at == nil {
			b.WriteString(text)
			return b.String()
		}
		name := text[at[2]:at[3]]
		typ := at[3] + len(text[at[3]:]) - len(strings.TrimLeft(text[at[3]:], " \t"))
		value, rest, ok := o.valueType(text[typ:])
		if !ok || !o.declared["?"+name] {
			b.WriteString(text[:at[1]])
			text = text[at[1]:]
			continue
		}
		b.WriteString(text[:at[3]] + optionalPrefix + value)
		text = rest
		spaces := text[:len(text)-len(strings.TrimLeft(text, " \t"))]
		if tag, err := strconv.QuotedPrefix(text[len(spaces):]); err == nil && tag[0] != '\'' {
			text = text[len(spaces)+len(tag):]
			if tag := withoutOmitZero(tag); tag != "" {
				b.WriteString(cmp.Or(spaces, " ") + tag)
			}
		}
	}
}

// withoutOmitZero returns tag, the literal that a field has in Go, without what goty adds to it: see
// types.OmitZero. It returns "" if there is nothing else.
func withoutOmitZero(tag string) string {
	s, err := strconv.Unquote(tag)
	if err != nil {
		return tag
	}
	const key = `json:"`
	start := strings.Index(s, key)
	if start < 0 {
		return tag
	}
	value, rest, _ := strings.Cut(s[start+len(key):], `"`)
	name, ok := strings.CutSuffix(value, ",omitzero")
	switch {
	case !ok:
		return tag
	case name != "":
		s = s[:start] + key + name + `"` + rest
	default:
		s = strings.TrimSpace(s[:start] + strings.TrimLeft(rest, " "))
	}
	switch {
	case s == "":
		return ""
	case tag[0] == '`':
		return "`" + s + "`"
	}
	return strconv.Quote(s)
}

// inPresent reports whether the innermost list of elements around the range of m, a request for code actions, is only in
// Go: it is the struct of a field that can be absent, which has a value there.
func (p *proxy) inPresent(m message) bool {
	var v struct {
		TextDocument json.RawMessage `json:"textDocument"`
		Range        textRange       `json:"range"`
	}
	if json.Unmarshal(m.Params, &v) != nil {
		return false
	}
	params, _ := json.Marshal(map[string]any{"textDocument": v.TextDocument, "position": v.Range.Start})
	d, info, at := p.typesAt(params)
	if info == nil {
		return false
	}
	found := false
	values := make(map[ast.Expr]bool)
	ast.Inspect(p.parse(d).AST, func(n ast.Node) bool {
		if n == nil || at < n.Pos() || n.End() < at {
			return false
		}
		if e, ok := n.(ast.Expr); ok && values[e] {
			found = true
		}
		switch n := n.(type) {
		case *ast.AssignStmt:
			for i, e := range n.Lhs {
				if len(n.Lhs) == len(n.Rhs) && isOptional(e, info) {
					values[n.Rhs[i]] = true
				}
			}
		case *ast.CompositeLit:
			found = found && at <= n.Lbrace
			for _, elt := range n.Elts {
				if kv, ok := elt.(*ast.KeyValueExpr); ok {
					key, _ := kv.Key.(*ast.Ident)
					if f, ok := info.Info.Uses[key].(*types.Var); ok && f.IsOptional() {
						values[kv.Value] = true
					}
				}
			}
		case *ast.CallExpr:
			found = found && at <= n.Lparen
		case *ast.FuncLit, *ast.LambdaExpr:
			found = false
		}
		return true
	})
	return found
}

// isAboutElements reports whether title is that of an action of gopls that puts the elements of a list in other lines.
func isAboutElements(title string) bool {
	return title == "Split elements into separate lines" || title == "Join elements into one line"
}

// The type in Go.

// isAddedField reports whether n, in the translation, is the declaration of the type that the fields that can be absent
// have in Go, or this type.
func (t *translation) isAddedField(n goast.Node) bool {
	if t.file == nil || t.file.AST == nil || !t.file.AST.Optional.IsValid() {
		return false
	}
	switch n := n.(type) {
	case *goast.GenDecl:
		if len(n.Specs) == 1 {
			spec, ok := n.Specs[0].(*goast.TypeSpec)
			return ok && spec.Name.Name == types.OptionalName
		}
	case *goast.IndexExpr:
		id, ok := n.X.(*goast.Ident)
		return ok && id.Name == types.OptionalName
	}
	return false
}

// firstOptional returns the range in gopls's text of the name of the first field that can be absent, or r.
func (t *translation) firstOptional(r textRange, enc encoding) textRange {
	ast.Inspect(t.file.AST, func(n ast.Node) bool {
		if f, ok := n.(*ast.Field); ok && f.Optional == t.file.AST.Optional && len(f.Names) > 0 {
			start, ok1 := shift(t.file.File.Offset(f.Names[0].Pos()), t.head, t.tail, len(t.src), len(t.text.text))
			end, ok2 := shift(t.file.File.Offset(f.Names[0].End()), t.head, t.tail, len(t.src), len(t.text.text))
			if out, exact := t.toOut(t.rangeOf(start, end, enc), enc); ok1 && ok2 && exact {
				r = out
			}
		}
		return true
	})
	return r
}

// What gopls writes in a .gty file.

// addedField matches the beginning of the type that these fields have in Go, in some code.
var addedField = regexp.MustCompile(`(?:([\pL_][\pL\pN_]*)\.)?\b` + types.OptionalName + `\[`)

// fieldKey matches the name of a field in a composite literal, with the spaces around it.
var fieldKey = regexp.MustCompile(`\s*\b([\pL_][\pL\pN_]*):\s*$`)

// code returns text, code that gopls wrote from the one that it has, with these fields as the source has them: a value
// without the struct around it, and nothing for one that is absent.
//
//	{Name: api.Field[string]{Set: true, Value: "Ann"}, Email: api.Field[*string]{}, ID: 0}
//
//	{Name: "Ann", ID: 0}
func (o *optionals) code(text string) string {
	if o == nil || !strings.Contains(text, types.OptionalName+"[") {
		return text
	}
	text = o.text(text)
	var b strings.Builder
	isShorter := false // without a field
	for {
		at := addedField.FindStringIndex(text)
		if at == nil {
			b.WriteString(text)
			break
		}
		head, begin := text[:at[0]], text[at[0]:at[1]]
		_, rest := typeArguments(text[at[1]-1:])
		value, after, ok := bracketed(rest)
		value = strings.TrimSpace(value)
		present, isPresent := strings.CutPrefix(value, "Set: true, Value:")
		key := fieldKey.FindStringSubmatchIndex(head)
		switch {
		case ok && isPresent:
			b.WriteString(head + o.code(strings.TrimSpace(present)))
			text = after
		case ok && value == "" && key != nil && o.declared["?"+head[key[2]:key[3]]]:
			b.WriteString(head[:key[0]])
			text = strings.TrimPrefix(after, ",")
			isShorter = true
		default:
			b.WriteString(head + begin)
			text = text[at[1]:]
		}
	}
	if isShorter {
		return aligned(b.String())
	}
	return b.String()
}

// aligned returns text, the braces of a composite literal and what they have, as gofmt leaves them.
func aligned(text string) string {
	inside, after, ok := bracketed(text)
	if !ok || after != "" || strings.Contains(text, "`") {
		return text
	}
	if strings.TrimSpace(inside) == "" {
		return "{}"
	}
	const head = "package p\n\nvar _ = T"
	formatted, err := format.Source([]byte(head + text))
	if err != nil {
		return text
	}
	indent := ""
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		indent = strings.TrimSuffix(text[i+1:], "}")
	}
	code := strings.TrimSuffix(strings.TrimPrefix(string(formatted), head), "\n")
	return strings.ReplaceAll(code, "\n", "\n"+indent)
}

// names reports whether text, code for a .gty file, has the type of these fields, which only Go has.
func (o *optionals) names(text string) bool {
	return o != nil && slices.ContainsFunc(addedField.FindAllStringSubmatch(text, -1), func(m []string) bool { return o.adds(m[1]) })
}

// bracketed returns what is in the brackets that code begins with, and what is after them.
func bracketed(code string) (inside, after string, ok bool) {
	var s scanner.Scanner
	file := gotoken.NewFileSet().AddFile("", -1, len(code))
	s.Init(file, []byte(code), func(gotoken.Position, string) {}, 0)
	for depth := 0; ; {
		pos, tok, _ := s.Scan()
		switch tok {
		case gotoken.LPAREN, gotoken.LBRACK, gotoken.LBRACE:
			depth++
		case gotoken.RPAREN, gotoken.RBRACK, gotoken.RBRACE:
			depth--
		case gotoken.EOF:
			return "", code, false
		}
		if depth == 0 {
			at := file.Offset(pos)
			if at == 0 {
				return "", code, false
			}
			return code[1:at], code[at+1:], true
		}
	}
}

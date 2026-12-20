package lsp

import (
	goast "go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Default values of parameters in what gopls says about functions.
//
// For gopls, func connect(host string, port int = 80) has no default values. So
// goty-lsp asks it where the function of a hover or signatureHelp request is
// declared, and adds to the answer the values that are there.

// A functionName is the name of a function in a request.
type functionName struct {
	name string
	uri  string   // of the document, as gopls knows it
	at   position // of the name, for gopls
}

// functionsIn returns the names of the functions in names, those of
// transpile.Enums: the ones whose calls can need default values.
func functionsIn(names map[string]bool) map[string]bool {
	functions := make(map[string]bool)
	for call := range names {
		if name, _, ok := strings.Cut(call, "/"); ok {
			functions[name] = true
		}
	}
	return functions
}

// functionAt returns the name that a hover request is about, or the one of the
// function that the call of a signatureHelp request calls, if there is a function
// called so with default values. all are the translations that gopls has.
func (p *proxy) functionAt(m message, all map[string]*translation) *functionName {
	if len(p.enums.functions) == 0 {
		return nil
	}
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	id := identAt(src.AST, at)
	if m.Method == "textDocument/signatureHelp" {
		if id = nil; callAt(src.AST, at) != nil {
			id = nameOf(callAt(src.AST, at).Fun)
		}
	}
	if id == nil || !p.enums.functions[id.Name] {
		return nil
	}
	return p.functionName(d.goPath, src, id, all)
}

// functionName returns the name id in src, the source of d, for gopls, or nil if it
// does not have it. all are the translations that gopls has.
func (p *proxy) functionName(goPath string, src *transpile.Source, id *ast.Ident, all map[string]*translation) *functionName {
	if id == nil {
		return nil
	}
	enc := p.encoding()
	f := &functionName{name: id.Name, uri: uriFromPath(goPath), at: newIndexedText(src.Src).position(src.File.Offset(id.Pos()), enc)}
	if tr := all[goPath]; tr != nil {
		r, exact := tr.toOut(textRange{f.at, f.at}, enc)
		if !exact {
			return nil
		}
		f.at = r.Start
	}
	return f
}

// isDefault reports whether at, a position in gopls's text, is where the arguments
// begin that the translation adds to a call.
func (t *translation) isDefault(at position, enc encoding) bool {
	out := t.out.offset(at, enc)
	return slices.ContainsFunc(t.marks, func(m transpile.Mark) bool {
		return m.Out == out && m.Src < len(t.src) && t.src[m.Src] == ')'
	})
}

// nameOf returns the name of the function or method that e, what a call calls,
// denotes, or nil if it has none.
func nameOf(e ast.Expr) *ast.Ident {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return x
		case *ast.SelectorExpr:
			return x.Sel
		case *ast.ParenExpr:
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

// A defaultValue is the code of the default value of a parameter.
type defaultValue struct{ param, code string }

// defaultsOf returns the default values of f, which gopls says where it is.
func (p *proxy) defaultsOf(f *functionName, all map[string]*translation, enc encoding) []defaultValue {
	decl := p.declOf(f, all, enc)
	if decl == nil {
		return nil
	}
	return decl.defaults(all, enc)
}

// defaults returns the default values of the parameters of d.
func (d *goDecl) defaults(all map[string]*translation, enc encoding) []defaultValue {
	path, name := pathFromURI(d.uri), d.name.Name
	var src *transpile.Source
	var found []*ast.FuncDecl
	if tr := all[path]; tr != nil && tr.file != nil {
		src = tr.file
		at := d.position(d.name.Pos(), enc)
		place, _ := tr.toText(textRange{at, at}, enc)
		for _, d := range functions(src, name) {
			if newIndexedText(src.Src).position(src.File.Offset(d.Name.Pos()), enc) == place.Start {
				found = append(found, d)
			}
		}
	} else if transpile.IsExport(path, d.text.text) {
		// Of another module, where go compiles what goty export has written.
		if file, text, err := gotyfile.Read(path, os.ReadFile); err == nil {
			src = transpile.Parse(token.NewFileSet(), file, text)
			found = functions(src, name)
		}
	}
	if len(found) != 1 {
		return nil // it has no default values, or it is not clear which one it is
	}
	var values []defaultValue
	for _, field := range found[0].Type.Params.List {
		if field.Default != nil && len(field.Names) == 1 {
			code := src.Src[src.File.Offset(field.Default.Value.Pos()):src.File.Offset(field.Default.Value.End())]
			values = append(values, defaultValue{field.Names[0].Name, strings.Join(strings.Fields(string(code)), " ")})
		}
	}
	return values
}

// functions returns the functions and methods of src called name.
func functions(src *transpile.Source, name string) []*ast.FuncDecl {
	var list []*ast.FuncDecl
	if src.AST != nil {
		for _, d := range src.AST.Decls {
			if d, ok := d.(*ast.FuncDecl); ok && d.Name.Name == name {
				list = append(list, d)
			}
		}
	}
	return list
}

// addDefaults adds to result, the answer of gopls to the request q about a
// function, the default values of its parameters.
func (p *proxy) addDefaults(result any, q *pending, enc encoding) {
	values := p.defaultsOf(q.function, q.all, enc)
	if values == nil {
		return
	}
	obj := object(result)
	if q.method == "textDocument/hover" {
		text := object(obj["contents"])
		s, _ := text["value"].(string)
		const begin, end = "```go\n", "\n```"
		before, rest, ok := strings.Cut(s, begin)
		code, after, ok2 := strings.Cut(rest, end)
		if ok && ok2 && strings.HasPrefix(code, "func ") {
			text["value"] = before + "```goty\n" + withDefaults(code, q.function.name, values) + end + after
		}
		return
	}
	signatures, _ := obj["signatures"].([]any)
	for _, s := range signatures {
		s := object(s)
		label, _ := s["label"].(string)
		s["label"] = withDefaults(label, q.function.name, values)
		params, _ := s["parameters"].([]any)
		for _, v := range values {
			for _, param := range params {
				param := object(param)
				if label, _ := param["label"].(string); strings.HasPrefix(label, v.param+" ") {
					param["label"] = label + " = " + v.code
				}
			}
		}
	}
}

// withDefaults returns code, the signature of the function called name as gopls
// writes it, with default values for its parameters.
func withDefaults(code, name string, values []defaultValue) string {
	at := regexp.MustCompile(`^(?:func )?(?:\([^()]*\) )?(?:[\pL\p{Nd}_]+\.)?` + regexp.QuoteMeta(name) + `[([]`).FindStringIndex(code)
	if at == nil {
		return code
	}
	open := at[1] - 1
	for depth := 0; open < len(code) && (depth > 0 || code[open] != '('); open++ { // after the type parameters
		switch code[open] {
		case '[':
			depth++
		case ']':
			depth--
		}
	}
	const prefix = "func"
	e, err := goparser.ParseExpr(prefix + code[open:])
	f, ok := e.(*goast.FuncType)
	if err != nil || !ok {
		return code
	}
	for _, field := range slices.Backward(f.Params.List) {
		for _, v := range values {
			if len(field.Names) == 1 && field.Names[0].Name == v.param {
				end := open + int(field.Type.End()) - 1 - len(prefix)
				code = code[:end] + " = " + v.code + code[end:]
			}
		}
	}
	return code
}

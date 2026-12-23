package lsp

import (
	"encoding/json"
	"errors"
	goast "go/ast"
	goparser "go/parser"
	goscanner "go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Names of arguments.
//
// The translation of connect("localhost", timeout: 5) does not have the name. So
// goty-lsp answers what the editor asks about it: it asks gopls the same about
// the parameter, where the function is declared. And what gopls says about a
// parameter, such as where it is used, does not have the calls that name it, and
// goty-lsp adds them.

// An argName is the name of an argument that a request is about.
type argName struct {
	name     string
	function *functionName // the one that the call calls
	at       textRange     // in the editor's text
	value    position      // of the argument, in the editor's text
}

// errNoParameter is the answer to a request about a name that no parameter has.
var errNoParameter = errors.New("goty-lsp does not find the parameter with this name")

// argNameAt returns the name of an argument that is at the position of a request,
// or nil. The data of a variant is not here: gopls has their names. all are the
// translations that gopls has.
func (p *proxy) argNameAt(m message, all map[string]*translation) *argName {
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	var call *ast.CallExpr
	index := 0
	ast.Inspect(src.AST, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			for i, name := range c.Names {
				if name != nil && name.Name.Pos() <= at && at <= name.Name.End() {
					call, index = c, i
				}
			}
		}
		return call == nil
	})
	if call == nil {
		return nil
	}
	enc := p.encoding()
	name := call.Names[index].Name
	text := newIndexedText(src.Src)
	r := textRange{text.position(src.File.Offset(name.Pos()), enc), text.position(src.File.Offset(name.End()), enc)}
	if tr := all[d.goPath]; tr != nil {
		if _, exact := tr.toOut(r, enc); exact {
			return nil
		}
	}
	f := p.functionName(d.goPath, src, nameOf(call.Fun), all)
	if f == nil {
		return nil
	}
	return &argName{name: name.Name, function: f, at: r, value: text.position(src.File.Offset(call.Args[index].Pos()), enc)}
}

// argNameRequest returns what answers m, a request about the name of an argument,
// or nil if it is about something else.
func (p *proxy) argNameRequest(m message) func() any {
	switch m.Method {
	case "textDocument/hover", "textDocument/definition", "textDocument/typeDefinition", "textDocument/references",
		"textDocument/prepareRename", "textDocument/rename", "textDocument/completion":
	default:
		return nil
	}
	p.mu.Lock()
	all := p.translations
	p.mu.Unlock()
	if !hasArgNames(all) {
		return nil
	}
	n := p.argNameAt(m, all)
	if n == nil {
		return nil
	}
	enc := p.encoding()
	response := func(result any, err error) any {
		if err != nil {
			return map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": 0, "message": err.Error()}}
		}
		return map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}
	}
	if m.Method == "textDocument/completion" {
		place := p.argPlace(m, all)
		return func() any { return response(addCompletions(nil, p.argNames(place, all, enc)), nil) }
	}
	return func() any { return response(p.aboutArgName(m, n, all, enc)) }
}

// aboutArgName returns the answer to m, a request about the name n of an argument.
func (p *proxy) aboutArgName(m message, n *argName, all map[string]*translation, enc encoding) (any, error) {
	isRename := strings.HasSuffix(strings.ToLower(m.Method), "rename")
	decl := p.declOf(n.function, all, enc)
	i := -1
	if decl != nil {
		i = slices.IndexFunc(decl.params(), func(id *goast.Ident) bool { return id.Name == n.name })
	}
	if i < 0 {
		if isRename {
			return nil, errNoParameter
		}
		return nil, nil
	}
	var params map[string]any
	if json.Unmarshal(m.Params, &params) != nil {
		return nil, nil
	}
	params["textDocument"] = map[string]any{"uri": decl.uri}
	params["position"] = decl.position(decl.params()[i].Pos(), enc)
	answer, ok := p.await(p.ask(m.Method, params))
	if !ok {
		return nil, nil
	}
	if len(answer.Error) > 0 {
		var e struct{ Message string }
		json.Unmarshal(answer.Error, &e)
		return nil, errors.New(e.Message)
	}
	result, ok := decode(answer.Result)
	if !ok || result == nil {
		return nil, nil
	}
	if m.Method == "textDocument/prepareRename" {
		return map[string]any{"range": n.at, "placeholder": n.name}, nil
	}
	q := &pending{method: m.Method, all: all, tr: all[pathFromURI(decl.uri)], exact: true}
	if result, err := q.mapResult(result, enc); err != nil || result == nil {
		return nil, err
	}
	switch m.Method {
	case "textDocument/hover":
		object(result)["range"] = n.at
	case "textDocument/references", "textDocument/rename":
		return p.withArgNames(m, result, decl, n.name, all, enc)
	}
	return result, nil
}

// withArgNames adds to result, the answer to m, a request for the references of the
// parameter of decl called param or for its rename, the calls that name it.
func (p *proxy) withArgNames(m message, result any, decl *goDecl, param string, all map[string]*translation, enc encoding) (any, error) {
	places := p.namesOf(decl, param, all, enc)
	if len(places) == 0 {
		return result, nil
	}
	paths := make([]string, 0, len(places))
	for path := range places {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	if m.Method == "textDocument/references" {
		list, _ := result.([]any)
		for _, path := range paths {
			for _, r := range places[path] {
				list = append(list, map[string]any{"uri": uriFromPath(path), "range": r})
			}
		}
		return list, nil
	}
	var params struct {
		NewName string `json:"newName"`
	}
	json.Unmarshal(m.Params, &params)
	if params.NewName == "_" {
		return nil, errors.New("goty-lsp cannot rename this parameter to _: a call names it")
	}
	more := map[string]any{}
	changes, documents := map[string]any{}, []any{}
	for _, path := range paths {
		var edits []any
		for _, r := range places[path] {
			edits = append(edits, map[string]any{"range": r, "newText": params.NewName})
		}
		document := map[string]any{"uri": uriFromPath(path), "version": nil}
		if v := all[path].version; v != 0 {
			document["version"] = v
		}
		changes[uriFromPath(path)] = edits
		documents = append(documents, map[string]any{"textDocument": document, "edits": edits})
	}
	if object(result)["changes"] != nil {
		more["changes"] = changes
	} else {
		more["documentChanges"] = documents
	}
	addEdits(object(result), more)
	return result, p.keywordRename(params.NewName, result)
}

// hasArgNames reports whether a call in one of the files has names.
func hasArgNames(all map[string]*translation) bool {
	for _, tr := range all {
		if len(tr.argNames()) > 0 {
			return true
		}
	}
	return false
}

// A namedArg is the name of an argument in a file, with the name of the function
// and where its value is.
type namedArg struct {
	function, name *ast.Ident
	value          token.Pos
}

// argNames returns the names of the arguments of the calls in the source.
func (t *translation) argNames() []namedArg {
	t.argsOnce.Do(func() {
		if t.file == nil || t.file.AST == nil {
			return
		}
		ast.Inspect(t.file.AST, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok && call.Names != nil {
				if id := nameOf(call.Fun); id != nil {
					for i, name := range call.Names {
						if name != nil {
							t.args = append(t.args, namedArg{id, name.Name, call.Args[i].Pos()})
						}
					}
				}
			}
			return true
		})
	})
	return t.args
}

// hasArgName reports whether the argument that begins at a position of gopls's
// text has a name, or is the default value of a parameter before one that has it.
func (t *translation) hasArgName(at position, enc encoding) bool {
	if len(t.argNames()) == 0 {
		return false
	}
	out := t.out.offset(at, enc)
	start, _, exact := t.m.SrcRange(out, out+1)
	return slices.ContainsFunc(t.args, func(n namedArg) bool {
		value := t.file.File.Offset(n.value)
		return exact && start == value || !exact && t.file.File.Offset(n.name.Pos()) <= start && start < value
	})
}

// namesOf returns where the calls of decl name the parameter called param, in the
// editor's text of each file. It asks gopls which function each call calls.
func (p *proxy) namesOf(decl *goDecl, param string, all map[string]*translation, enc encoding) map[string][]textRange {
	type call struct {
		path   string
		at     textRange
		answer <-chan message
	}
	var calls []call
	for path, tr := range all {
		for _, n := range tr.argNames() {
			if n.name.Name != param || n.function.Name != decl.name.Name {
				continue
			}
			place := func(id *ast.Ident) (textRange, bool) {
				start, ok1 := shift(tr.file.File.Offset(id.Pos()), tr.head, tr.tail, len(tr.src), len(tr.text.text))
				end, ok2 := shift(tr.file.File.Offset(id.End()), tr.head, tr.tail, len(tr.src), len(tr.text.text))
				return tr.rangeOf(start, end, enc), ok1 && ok2
			}
			fun, ok1 := place(n.function)
			at, ok2 := place(n.name)
			out, ok3 := tr.toOut(fun, enc)
			if ok1 && ok2 && ok3 {
				calls = append(calls, call{path, at, p.ask("textDocument/definition", map[string]any{
					"textDocument": map[string]any{"uri": uriFromPath(path)}, "position": out.Start,
				})})
			}
		}
	}
	places := make(map[string][]textRange)
	for _, c := range calls {
		uri, at, ok := p.place(c.answer)
		if ok && uri == decl.uri && at == decl.position(decl.name.Pos(), enc) {
			places[c.path] = append(places[c.path], c.at)
		}
	}
	return places
}

// await returns the answer of gopls to a request of goty-lsp, or false if it takes
// too long.
func (p *proxy) await(answer <-chan message) (message, bool) {
	select {
	case m := <-answer:
		return m, true
	case <-time.After(loadTimeout):
		return message{}, false
	}
}

// place returns the only place in the answer to a request for a definition.
func (p *proxy) place(answer <-chan message) (uri string, at position, ok bool) {
	m, ok := p.await(answer)
	var places []location
	if !ok || len(m.Error) > 0 || json.Unmarshal(m.Result, &places) != nil || len(places) != 1 {
		return "", position{}, false
	}
	return places[0].URI, places[0].Range.Start, true
}

// A goDecl is the declaration of a function in a file of gopls.
type goDecl struct {
	uri  string
	text *indexedText
	file *token.File
	fn   *goast.FuncDecl

	// name is the one that the calls use. If it is a method of an enum with data, it
	// is in an interface, and fn is a function whose first parameter is the receiver:
	// see lowerer.enumMethod.
	name *goast.Ident
}

// isMethod reports whether the declaration is the one of a method.
func (d *goDecl) isMethod() bool { return d.fn.Recv != nil || d.name != d.fn.Name }

// fields returns the parameters as they are declared.
func (d *goDecl) fields() []*goast.Field {
	list := d.fn.Type.Params.List
	if d.name != d.fn.Name && len(list) > 0 {
		return list[1:]
	}
	return list
}

// position returns where pos is, for gopls.
func (d *goDecl) position(pos token.Pos, enc encoding) position {
	return d.text.position(d.file.Offset(pos), enc)
}

// params returns the names of the parameters.
func (d *goDecl) params() []*goast.Ident {
	var list []*goast.Ident
	for _, f := range d.fields() {
		if len(f.Names) == 0 {
			list = append(list, goast.NewIdent(""))
		}
		list = append(list, f.Names...)
	}
	return list
}

// declOf returns the declaration of f, or nil. It asks gopls.
func (p *proxy) declOf(f *functionName, all map[string]*translation, enc encoding) *goDecl {
	uri, at, ok := p.place(p.ask("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": f.uri}, "position": f.at}))
	if !ok {
		return nil
	}
	decl, param := p.declAt(uri, at, all, enc)
	if param != "" {
		return nil // a function in a parameter
	}
	return decl
}

// declAt returns the declaration of the function whose name is at a place of
// gopls, or that of the one that has a parameter there, with its name. It returns
// nil if there is none.
func (p *proxy) declAt(uri string, at position, all map[string]*translation, enc encoding) (_ *goDecl, param string) {
	file, d := p.parseGo(uri, all)
	if file == nil {
		return nil, ""
	}
	off := d.text.offset(at, enc)
	for i, decl := range file.Decls {
		fn, ok := decl.(*goast.FuncDecl)
		if !ok {
			continue
		}
		d.fn, d.name = fn, fn.Name
		end := fn.End()
		if i+1 < len(file.Decls) {
			if name := methodOfEnum(file.Decls[i+1]); name != nil {
				d.name, end = name, file.Decls[i+1].End()
			}
		}
		if d.file.Offset(fn.Pos()) > off || d.file.Offset(end) < off {
			continue
		}
		if d.file.Offset(d.name.Pos()) == off {
			return d, ""
		}
		for _, id := range d.params() {
			if id.Pos().IsValid() && d.file.Offset(id.Pos()) == off {
				return d, id.Name
			}
		}
	}
	return nil, ""
}

// methodOfEnum returns the name of the method of an enum that decl is for, or nil: see
// lowerer.enumMethod.
func methodOfEnum(decl goast.Decl) *goast.Ident {
	if gen, ok := decl.(*goast.GenDecl); ok && len(gen.Specs) == 1 {
		if spec, ok := gen.Specs[0].(*goast.TypeSpec); ok && strings.HasPrefix(spec.Name.Name, transpile.EditorMethod) {
			if t, ok := spec.Type.(*goast.InterfaceType); ok && len(t.Methods.List) == 1 && len(t.Methods.List[0].Names) == 1 {
				return t.Methods.List[0].Names[0]
			}
		}
	}
	return nil
}

// parseGo parses a file of gopls, for a declaration that it has. It returns nil if it
// cannot.
func (p *proxy) parseGo(uri string, all map[string]*translation) (*goast.File, *goDecl) {
	path := pathFromURI(uri)
	var text []byte
	if tr := all[path]; tr != nil {
		text = tr.out.text
	} else if text = p.goText(path); text == nil {
		var err error
		if text, err = os.ReadFile(path); err != nil {
			return nil, nil
		}
	}
	fset := token.NewFileSet()
	file, _ := goparser.ParseFile(fset, "", text, goparser.SkipObjectResolution)
	if file == nil || !file.FileStart.IsValid() {
		return nil, nil
	}
	return file, &goDecl{uri: uri, text: newIndexedText(text), file: fset.File(file.FileStart)}
}

// isType reports whether a name is the one of a type. It asks gopls.
func (p *proxy) isType(name *functionName, all map[string]*translation, enc encoding) (is bool) {
	uri, at, ok := p.place(p.ask("textDocument/definition", map[string]any{"textDocument": map[string]any{"uri": name.uri}, "position": name.at}))
	if !ok {
		return false
	}
	file, d := p.parseGo(uri, all)
	if file == nil {
		return false
	}
	off := d.text.offset(at, enc)
	goast.Inspect(file, func(n goast.Node) bool {
		// A variant of an enum without data is a value, and its type has another name.
		if spec, ok := n.(*goast.TypeSpec); ok && d.file.Offset(spec.Name.Pos()) == off && spec.Name.Name == name.name {
			is = true
		}
		return !is
	})
	return is
}

// goText returns the text that gopls has of a .gty file without syntax of goty,
// from the name of its .go file, or nil if there is none.
func (p *proxy) goText(path string) []byte {
	p.mu.Lock()
	d := p.virtual[path]
	p.mu.Unlock()
	if d == nil {
		return nil
	}
	p.editing.Lock()
	defer p.editing.Unlock()
	return d.goText
}

// An argPlace is a place in a call where a name for an argument can go.
type argPlace struct {
	function *functionName
	operand  *functionName   // the name before the dot and the one of the function, or nil
	at       textRange       // what a completion replaces
	prefix   string          // what there is in at
	before   []string        // the names of the arguments before it, "" for those without one
	after    bool            // there is one without a name after it
	unnamed  map[int]bool    // the places of those without a name, which are those of their parameters
	used     map[string]bool // the other names in the call
	colon    bool            // the name is there already

	// data are the names for the data of a variant, with their types, if it is that
	// and not a call of a function.
	data []dataName
}

type dataName struct{ name, typ string }

// argPlace returns the place of a completion request if a name for an argument can
// go there, or nil.
func (p *proxy) argPlace(m message, all map[string]*translation) *argPlace {
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	call := callAt(src.AST, at)
	if call == nil {
		return nil
	}
	end := src.File.Offset(at)
	start := end
	for start > 0 && isNameByte(src.Src[start-1]) {
		start--
	}
	if start < end && '0' <= src.Src[start] && src.Src[start] <= '9' {
		return nil
	}
	open := src.File.Offset(call.Lparen) + 1
	if start < open || !startsArgument(src.Src[open:start]) {
		return nil
	}
	place := &argPlace{prefix: string(src.Src[start:end]), used: make(map[string]bool), unnamed: make(map[int]bool)}
	for i, arg := range call.Args {
		name := call.ArgName(i)
		from := arg.Pos()
		if name != nil {
			from = name.Pos()
		}
		switch off := src.File.Offset(from); {
		case off == start:
			place.colon = name != nil
		case name != nil:
			place.used[name.Name.Name] = true
			if off < start {
				place.before = append(place.before, name.Name.Name)
			}
		case off < start:
			place.before = append(place.before, "")
			place.unnamed[i] = true
		case arg.Pos() < arg.End():
			place.unnamed[i], place.after = true, true
		}
	}
	enc := p.encoding()
	text := newIndexedText(src.Src)
	place.at = textRange{text.position(start, enc), text.position(end, enc)}
	if _, _, v, _ := p.variantCall(m); v != nil {
		if _, arm := matchAt(src.AST, at); arm != nil && arm.Pos() <= call.Pos() && call.End() <= arm.Arrow {
			return nil // a pattern
		}
		if is := isAt(src, at); is != nil && is.Pattern.Pos() <= call.Pos() {
			return nil
		}
		place.data = p.dataOf(v)
		return place
	}
	if place.function = p.functionName(d.goPath, src, nameOf(call.Fun), all); place.function == nil {
		return nil
	}
	fun := ast.Unparen(call.Fun)
	if sel, ok := fun.(*ast.SelectorExpr); ok {
		x := ast.Unparen(sel.X)
		if star, ok := x.(*ast.StarExpr); ok {
			x = star.X
		}
		if name := nameOf(x); name != nil {
			place.operand = p.functionName(d.goPath, src, name, all)
		}
	}
	return place
}

// dataOf returns the names and types of the data of v.
func (p *proxy) dataOf(v *types.Variant) []dataName {
	var list []dataName
	for _, f := range v.Decl().Params.List {
		for _, name := range f.Names {
			list = append(list, dataName{name.Name, p.sourceOf(f.Type)})
		}
	}
	return list
}

// startsArgument reports whether an argument of a call begins after text, which is
// what there is after the parenthesis.
func startsArgument(text []byte) bool {
	var s goscanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(text)), text, func(token.Position, string) {}, 0)
	depth, last := 0, token.COMMA
	for {
		_, tok, lit := s.Scan()
		switch tok {
		case token.EOF:
			return depth == 0 && last == token.COMMA
		case token.SEMICOLON:
			if lit == "\n" {
				continue
			}
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			depth--
		}
		last = tok
	}
}

// argNames returns the completions for the names that can go in a place of a call.
// It asks gopls which function it is.
func (p *proxy) argNames(place *argPlace, all map[string]*translation, enc encoding) []any {
	if place == nil {
		return nil
	}
	decl := p.declOf(place.function, all, enc)
	if decl == nil || isBuiltin(decl.uri) {
		return nil
	}
	if decl.isMethod() && place.operand != nil && p.isType(place.operand, all, enc) {
		return nil // a method expression, which is a function without names
	}
	names := decl.params()
	values := decl.defaults(all, enc)
	places := place.places(len(names), func(i int) string { return names[i].Name })
	var items []any
	i := -1
	for _, f := range decl.fields() {
		for range max(len(f.Names), 1) {
			i++
			name := names[i].Name
			if _, variadic := f.Type.(*goast.Ellipsis); variadic || !places[i] || name == "_" || !place.takes(name) {
				continue
			}
			typ := string(decl.text.text[decl.file.Offset(f.Type.Pos()):decl.file.Offset(f.Type.End())])
			detail := strings.Join(strings.Fields(typ), " ")
			for _, v := range values {
				if v.param == name {
					detail += " = " + v.code
				}
			}
			items = append(items, place.item(i, name, detail))
		}
	}
	return items
}

// dataNames returns the completions for the names of the data of a variant.
func (place *argPlace) dataNames() []any {
	places := place.places(len(place.data), func(i int) string { return place.data[i].name })
	var items []any
	for i, d := range place.data {
		if places[i] && place.takes(d.name) {
			items = append(items, place.item(i, d.name, d.typ))
		}
	}
	return items
}

// places reports which ones of the n parameters, whose names name returns, can be the one of
// the argument, by what the other arguments are. One without a name can come after others that
// have one only if these are in the places of their parameters.
func (place *argPlace) places(n int, name func(i int) string) []bool {
	inOrder := true
	for i, before := range place.before {
		inOrder = inOrder && (before == "" || i < n && before == name(i))
	}
	can := make([]bool, n)
	for i := range can {
		can[i] = !place.unnamed[i] && (!place.after || inOrder && i == len(place.before))
	}
	return can
}

// takes reports whether a name can go in the place: no other argument has it, and
// it has the letters that are there, in their order, as what gopls completes.
func (place *argPlace) takes(name string) bool {
	if name == "" || place.used[name] {
		return false
	}
	rest := []rune(strings.ToLower(name))
	for _, r := range strings.ToLower(place.prefix) {
		i := slices.Index(rest, r)
		if i < 0 {
			return false
		}
		rest = rest[i+1:]
	}
	return true
}

// item returns the completion for the name of the parameter i.
func (place *argPlace) item(i int, name, detail string) any {
	text := name
	if !place.colon {
		text += ": "
	}
	order := lastItems // after what can be the value of the next one
	if len(place.used) > 0 {
		order = firstItems // it is likely to have a name too, if it does not have to
	}
	return map[string]any{
		"label": name + ":", "kind": 5, "detail": detail, "filterText": name,
		"sortText": order + string(rune('0'+min(i, 70))), "insertTextFormat": 1,
		"textEdit": textEdit{Range: place.at, NewText: text},
	}
}

// isBuiltin reports whether a file declares what the language has.
func isBuiltin(uri string) bool {
	dir := filepath.ToSlash(filepath.Dir(pathFromURI(uri)))
	return strings.HasSuffix(dir, "/src/builtin") || strings.HasSuffix(dir, "/src/unsafe")
}

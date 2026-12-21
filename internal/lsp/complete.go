package lsp

import (
	"bytes"
	"fmt"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The variants of an enum, which gopls does not know, as completions: after the
// name of the enum and a ".", after "is", and in the patterns of a match expression,
// those without an arm.

// clientFeatures are what the editor can do with a completion, and what the
// user wants.
type clientFeatures struct {
	snippets     bool
	placeholders bool // gopls's usePlaceholders setting
}

// enumCompletions returns the variants that can be at the position of a
// completion request.
func (p *proxy) enumCompletions(m message) []any {
	d, info, at := p.typesAt(m.Params)
	if info == nil {
		return nil
	}
	src := p.parse(d)
	end := src.File.Offset(at)
	start := end
	for start > 0 && isNameByte(src.Src[start-1]) {
		start--
	}
	if inComment(src, at) {
		return nil
	}

	var place patternPlace
	pattern, covered := false, map[*types.Variant]bool(nil)
	if is := isAt(src, src.File.Pos(start)); is != nil {
		pattern = place.findIs(is, src, info, src.File.Pos(start))
	} else if e, arm := matchAt(src.AST, at); e != nil && place.find(e, arm, src, info, start) {
		pattern, covered = true, place.covered(e, info, src.File.Pos(start))
	}
	var enum *types.Enum
	before := "" // what goes before the name of a variant
	names := &packageNames{file: src.AST, info: info, at: src.File.Pos(start)}
	if pattern && place.typ != nil {
		enum = types.EnumOf(place.typ)
	}
	if start > 0 && src.Src[start-1] == '.' {
		dot := src.File.Pos(start - 1)
		if e := enumBefore(src.AST, info, dot); e != nil {
			enum = e
		} else if enum != nil && isPackageBefore(src.AST, info, dot, enum.Obj().Pkg()) {
			before = enum.Obj().Name() + "."
		} else {
			enum = nil
		}
	} else if enum != nil {
		before = names.enum(enum) + "."
	}
	if enum == nil || names.hidden || enum.Obj().Pkg() != info.Pkg && !enum.Obj().Exported() {
		return nil
	}

	prefix := ""
	if enum.Obj().Pkg() != info.Pkg {
		prefix = enum.Obj().Pkg().Name() + "."
	}
	enc := p.encoding()
	cursor := textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	imports, ok := names.edits(src)
	if !ok {
		return nil
	}
	var more []any // the edits for the imports
	for _, e := range imports {
		r := textRange{positionOf(src.Src, e.start, enc), positionOf(src.Src, e.end, enc)}
		more = append(more, textEdit{Range: r, NewText: e.text})
	}
	var items []any
	for i, v := range enum.Variants() {
		if covered[v] {
			continue
		}
		name := before + v.Name()
		text, snippet := name, false
		rest := bytes.TrimLeftFunc(src.Src[end:], func(r rune) bool { return r < 0x80 && isNameByte(byte(r)) })
		if len(v.Params()) > 0 && !bytes.HasPrefix(rest, []byte("(")) {
			text, snippet = p.withData(name, v.Params(), pattern)
		}
		item := map[string]any{
			"label":            name,
			"kind":             20, // a member of an enum
			"detail":           prefix + enum.Obj().Name() + "." + p.sourceOf(v.Decl()),
			"sortText":         fmt.Sprintf(firstItems+"%05d", i),
			"insertTextFormat": 1,
			"textEdit":         textEdit{Range: cursor, NewText: text},
		}
		if snippet {
			item["insertTextFormat"] = 2
		}
		if more != nil {
			item["additionalTextEdits"] = more
		}
		doc := v.Decl().Doc.Text()
		if doc == "" {
			doc = v.Decl().Comment.Text()
		}
		if doc = strings.TrimSpace(doc); doc != "" {
			item["documentation"] = doc
		}
		items = append(items, item)
	}
	return items
}

// withData returns the text to insert for name, a variant with those data, in a
// pattern or in an expression, and whether it is a snippet.
func (p *proxy) withData(name string, data []string, pattern bool) (text string, snippet bool) {
	switch {
	case !p.features.snippets && pattern:
		return name + "(" + strings.Join(data, ", ") + ")", false
	case !p.features.snippets:
		return name, false
	case !pattern && !p.features.placeholders:
		return name + "($1)", true
	}
	var list []string
	for i, d := range data {
		list = append(list, fmt.Sprintf("${%d:%s}", i+1, d))
	}
	return name + "(" + strings.Join(list, ", ") + ")", true
}

// isPackageBefore reports whether what is before the "." at dot is the name of pkg.
func isPackageBefore(file *ast.File, info *transpile.Types, dot token.Pos, pkg *types.Package) (found bool) {
	ast.Inspect(file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.End() == dot {
			name, _ := info.Info.Uses[id].(*types.PkgName)
			found = name != nil && name.Imported() == pkg
		}
		return !found
	})
	return found
}

// enumBefore returns the enum whose name is before the "." at dot, or nil.
func enumBefore(file *ast.File, info *transpile.Types, dot token.Pos) *types.Enum {
	var enum *types.Enum
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.X.End() == dot {
			if tv, ok := info.Info.Types[sel.X]; ok && tv.IsType() {
				enum = types.EnumOf(tv.Type)
			}
		}
		return enum == nil
	})
	return enum
}

// variantCall returns the call that has the position of a request in its
// parentheses, if it makes a variant with data, with the variant and the position.
func (p *proxy) variantCall(m message) (src *transpile.Source, call *ast.CallExpr, v *types.Variant, at token.Pos) {
	d, info, at := p.typesAt(m.Params)
	if info == nil {
		return nil, nil, nil, at
	}
	src = p.parse(d)
	call = callAt(src.AST, at)
	if call == nil {
		return nil, nil, nil, at
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return nil, nil, nil, at
	}
	tv, ok := info.Info.Types[sel.X]
	if !ok || !tv.IsType() || types.EnumOf(tv.Type) == nil {
		return nil, nil, nil, at
	}
	v = types.EnumOf(tv.Type).Variant(sel.Sel.Name)
	if v == nil || v.Decl().Params == nil {
		return nil, nil, nil, at
	}
	return src, call, v, at
}

// variantSignature returns the answer to a signatureHelp request in the data of a
// variant, which is not a call for gopls, or nil if it is somewhere else.
func (p *proxy) variantSignature(m message) any {
	src, call, v, at := p.variantCall(m)
	if v == nil {
		return nil
	}
	active := 0
	for _, arg := range call.Args {
		if arg.End() < at && bytes.ContainsRune(src.Src[src.File.Offset(arg.End()):src.File.Offset(at)], ',') {
			active++
		}
	}
	data := p.dataOf(v)
	if n := call.ArgName(active); n != nil {
		if i := slices.IndexFunc(data, func(d dataName) bool { return d.name == n.Name.Name }); i >= 0 {
			active = i
		}
	}
	params := []any{}
	for _, d := range data {
		params = append(params, map[string]any{"label": d.name + " " + d.typ})
	}
	signature := map[string]any{"label": p.sourceOf(v.Decl()), "parameters": params}
	if v.Decl().Params.NumFields() != len(v.Decl().Params.List) { // w, h float64
		var list []string
		for _, param := range params {
			list = append(list, object(param)["label"].(string))
		}
		signature["label"] = v.Name() + "(" + strings.Join(list, ", ") + ")"
	}
	if doc := strings.TrimSpace(v.Decl().Doc.Text()); doc != "" {
		signature["documentation"] = doc
	}
	return map[string]any{"signatures": []any{signature}, "activeSignature": 0, "activeParameter": active}
}

// callAt returns the innermost call that has at in its parentheses, or nil.
func callAt(file *ast.File, at token.Pos) (call *ast.CallExpr) {
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if n.Lparen < at && at <= n.Rparen {
				call = n
			}
		case *ast.FuncLit:
			if n.Body.Lbrace < at && at <= n.Body.Rbrace {
				call = nil
			}
		case *ast.LambdaExpr:
			if n.Body != nil && n.Body.Lbrace < at && at <= n.Body.Rbrace {
				call = nil
			}
		}
		return true
	})
	return call
}

// matchAt returns the innermost match expression that has at in its braces, and
// its arm that has it, if there is one.
func matchAt(file *ast.File, at token.Pos) (e *ast.MatchExpr, arm *ast.Arm) {
	ast.Inspect(file, func(n ast.Node) bool {
		if m, ok := n.(*ast.MatchExpr); ok && m.Lbrace.IsValid() && m.Lbrace < at && (at <= m.Rbrace || !m.Rbrace.IsValid()) {
			e, arm = m, nil
			for _, a := range m.Arms {
				if a.Pos() <= at && at <= a.End() {
					arm = a
				}
			}
		}
		return true
	})
	return e, arm
}

// isAt returns the innermost "is" that has at in its pattern, or where it goes, or nil.
func isAt(src *transpile.Source, at token.Pos) (is *ast.IsExpr) {
	ast.Inspect(src.AST, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.IsExpr:
			if e.Is+token.Pos(len("is")) < at && at <= e.Pattern.End() {
				is = e
			}
		}
		return true
	})
	return is
}

// A patternPlace is where a pattern can be, in a match expression or after "is": for a
// value, or for one of the data of the variant of another pattern.
type patternPlace struct {
	typ types.Type // of what the pattern is for, or nil
	in  []datum    // the patterns around, from the outer one
}

// A datum is one of the data of a variant, or one of the values of a match on
// several if variant is nil.
type datum struct {
	variant *types.Variant
	index   int
}

// find looks for the place where a pattern of e, which can be in arm, can begin
// at the offset start of the source. It reports whether there is one.
func (place *patternPlace) find(e *ast.MatchExpr, arm *ast.Arm, src *transpile.Source, info *transpile.Types, start int) bool {
	place.typ = info.Info.TypeOf(e.X)
	values, _ := e.X.(*ast.TupleExpr)
	at := src.File.Pos(start)
	if arm != nil {
		end := arm.Arrow
		if arm.If.IsValid() {
			end = arm.If
		}
		if end.IsValid() && at >= end {
			return false
		}
		for _, p := range arm.Patterns {
			switch p := p.(type) {
			case *ast.TupleExpr:
				if values != nil && at > p.Lparen && (at < p.Rparen || !p.Rparen.IsValid()) {
					return place.enterTuple(p.Elts, values, src, info, at)
				}
			case *ast.CallExpr:
				if at > p.Fun.End() && at <= p.End() {
					return place.enter(p, src, info, at)
				}
			case *ast.ParenExpr: // the name of a variable, or its type
				if at > p.Pos() && at <= p.End() {
					if _, isVar := p.X.(*ast.PatternVar); values != nil && !isVar && (at <= p.Rparen || !p.Rparen.IsValid()) {
						return place.enterTuple([]ast.Expr{p.X}, values, src, info, at) // that of the first value, before the comma
					}
					return false
				}
			}
		}
		if end.IsValid() {
			return true
		}
	}
	before := bytes.TrimRight(src.Src[:start], " \t\r")
	if values != nil { // a pattern for the values is in parentheses
		index, ok := tupleIndex(before)
		if !ok || index >= len(values.Elts) {
			return false
		}
		place.typ = info.Info.TypeOf(values.Elts[index])
		place.in = append(place.in, datum{nil, index})
		return before[len(before)-1] != '.' || arm != nil
	}
	if len(before) > 0 && before[len(before)-1] == '.' { // after the name of the enum
		return arm != nil
	}
	return len(before) == 0 || strings.ContainsRune("{,;\n", rune(before[len(before)-1]))
}

// tupleIndex returns which value of a match on several a pattern is for, if it
// ends src, after the "(" of those for all the values or a comma between them,
// or the name of an enum and a dot.
func tupleIndex(src []byte) (index int, ok bool) {
	src = bytes.TrimRight(src, " \t\r")
	if n := len(src); n > 0 && src[n-1] == '.' {
		src = bytes.TrimRightFunc(src[:n-1], func(r rune) bool { return r < 0x80 && isNameByte(byte(r)) })
	}
	if n := len(src); n == 0 || src[n-1] != '(' && src[n-1] != ',' {
		return 0, false
	}
	depth := 0
	for i := len(src) - 1; i >= 0; i-- {
		switch src[i] {
		case ')', ']', '}':
			depth++
		case '[', '{':
			if depth == 0 {
				return 0, false
			}
			depth--
		case '(':
			if depth == 0 {
				return index, true
			}
			depth--
		case ',':
			if depth == 0 {
				index++
			}
		case '\n', ';', '>':
			if depth == 0 {
				return 0, false
			}
		}
	}
	return 0, false
}

// enterTuple is find for a place in elts, the patterns for the values of a match on
// several.
func (place *patternPlace) enterTuple(elts []ast.Expr, values *ast.TupleExpr, src *transpile.Source, info *transpile.Types, at token.Pos) bool {
	index := 0
	for i, elt := range elts {
		if at > elt.End() {
			if bytes.ContainsRune(src.Src[src.File.Offset(elt.End()):src.File.Offset(at)], ',') {
				index = i + 1
			}
			continue
		}
		if at < elt.Pos() {
			break
		}
		if _, ok := elt.(*ast.PatternVar); ok {
			return false
		}
		index = i
	}
	if index >= len(values.Elts) {
		return false
	}
	place.typ = info.Info.TypeOf(values.Elts[index])
	place.in = append(place.in, datum{nil, index})
	if index < len(elts) {
		if call, ok := elts[index].(*ast.CallExpr); ok && at > call.Fun.End() && at <= call.End() {
			return place.enter(call, src, info, at)
		}
	}
	return true
}

// findIs is find for the pattern of e, where at is.
func (place *patternPlace) findIs(e *ast.IsExpr, src *transpile.Source, info *transpile.Types, at token.Pos) bool {
	place.typ = info.Info.TypeOf(e.X)
	if p, ok := e.Pattern.(*ast.CallExpr); ok && at > p.Fun.End() {
		return place.enter(p, src, info, at)
	}
	return true
}

// enter is find for a place in the data of the variant of p.
func (place *patternPlace) enter(p *ast.CallExpr, src *transpile.Source, info *transpile.Types, at token.Pos) bool {
	known := info.Info.Patterns[p]
	if known == nil || known.Struct == nil {
		return false
	}
	index := 0
	for i, arg := range p.Args {
		if at > arg.End() {
			if bytes.ContainsRune(src.Src[src.File.Offset(arg.End()):src.File.Offset(at)], ',') {
				index = i + 1
			}
			continue
		}
		if at < arg.Pos() {
			break
		}
		if _, ok := arg.(*ast.PatternVar); ok {
			return false
		}
		index = i
	}
	fields, _ := known.Struct.Underlying().(*types.Struct)
	if fields == nil || index >= fields.NumFields() {
		return false
	}
	place.typ = fields.Field(index).Type()
	place.in = append(place.in, datum{known.Variant, index})
	if index < len(p.Args) {
		if arg, ok := p.Args[index].(*ast.CallExpr); ok && at > arg.Fun.End() && at <= arg.End() {
			return place.enter(arg, src, info, at)
		}
	}
	return true
}

// covered returns the variants that the patterns of e have at the place, with
// any data, but for the one at at and those with a guard.
func (place *patternPlace) covered(e *ast.MatchExpr, info *transpile.Types, at token.Pos) map[*types.Variant]bool {
	covered := make(map[*types.Variant]bool)
	isAny := func(p ast.Expr) bool {
		known := info.Info.Patterns[p]
		return known != nil && (known.Kind == types.AnyPattern || known.Kind == types.VarPattern)
	}
	for _, a := range e.Arms {
	patterns:
		for _, p := range a.Patterns {
			if a.Guard != nil {
				continue
			}
			for _, d := range place.in {
				if d.variant == nil {
					t, _ := p.(*ast.TupleExpr)
					if t == nil || d.index >= len(t.Elts) {
						continue patterns
					}
					for i, elt := range t.Elts {
						if i != d.index && !isAny(elt) {
							continue patterns
						}
					}
					p = t.Elts[d.index]
					continue
				}
				call, _ := p.(*ast.CallExpr)
				if known := info.Info.Patterns[p]; call == nil || known == nil || known.Variant != d.variant || d.index >= len(call.Args) {
					continue patterns
				}
				for i, arg := range call.Args {
					if i != d.index && !isAny(arg) {
						continue patterns
					}
				}
				p = call.Args[d.index]
			}
			known := info.Info.Patterns[p]
			if known == nil || p.Pos() <= at && at <= p.End() {
				continue
			}
			if call, ok := p.(*ast.CallExpr); !ok || !slices.ContainsFunc(call.Args, func(arg ast.Expr) bool { return !isAny(arg) }) {
				covered[known.Variant] = true
			}
		}
	}
	return covered
}

// addCompletions returns result, that of gopls for a completion request, with
// items in the place that their sortText gives them: before or after its own.
func addCompletions(result any, items []any) any {
	if len(items) == 0 {
		return result
	}
	obj := object(result)
	list, _ := result.([]any)
	if obj != nil {
		list, _ = obj["items"].([]any)
	}
	isKeyword := func(item any, label any) bool {
		return fmt.Sprint(object(item)["kind"]) == "14" && object(item)["label"] == label
	}
	var before, middle, after []any
	for _, item := range items {
		if label := object(item)["label"]; isKeyword(item, label) { // gopls can have it too: "if"
			if i := slices.IndexFunc(list, func(other any) bool { return isKeyword(other, label) }); i >= 0 {
				if !strings.HasPrefix(object(item)["sortText"].(string), firstItems) {
					continue
				}
				list = slices.Delete(list, i, i+1)
			}
		}
		switch order, _ := object(item)["sortText"].(string); {
		case strings.HasPrefix(order, lastItems):
			after = append(after, item)
		case strings.HasPrefix(order, inScope):
			middle = append(middle, item)
		default:
			before = append(before, item)
		}
	}
	if len(middle) > 0 {
		last := firstItems
		i := slices.IndexFunc(list, needsImport)
		if i < 0 {
			i = len(list)
		}
		if i > 0 {
			last, _ = object(list[i-1])["sortText"].(string)
		}
		for _, item := range middle {
			obj := object(item)
			obj["sortText"] = last + strings.Replace(obj["sortText"].(string), inScope, lastItems, 1)
		}
		if i == 0 {
			before = append(before, middle...)
		} else {
			list = slices.Insert(list, i, middle...)
		}
	}
	if len(before) > 0 {
		for _, item := range list {
			delete(object(item), "preselect") // the first one of ours is better
		}
	}
	list = slices.Concat(before, list, after)
	switch {
	case obj != nil:
		obj["items"] = list
		return obj
	case result != nil:
		return list
	}
	return map[string]any{"isIncomplete": false, "items": list}
}

// needsImport reports whether item, a completion, adds an import to the file. gopls gives
// them after what the file has already.
func needsImport(item any) bool {
	edits, _ := object(item)["additionalTextEdits"].([]any)
	return slices.ContainsFunc(edits, func(e any) bool {
		text, _ := object(e)["newText"].(string)
		if e, ok := e.(textEdit); ok { // of goty-lsp: see editImports
			text = e.NewText
		}
		return strings.Contains(text, `"`)
	})
}

// These begin the sortText of the completions of goty-lsp, for those of gopls,
// which are numbers, to be after or before them.
const (
	firstItems = "!"
	inScope    = "@" // after those that do not need an import
	lastItems  = "~"
)

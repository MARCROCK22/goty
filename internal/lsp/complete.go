package lsp

import (
	"bytes"
	"fmt"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The variants of an enum, which gopls does not know, as completions: after the
// name of the enum and a ".", after "is", and in the patterns of a match expression,
// those without an arm. In the pattern of a struct, its fields too. And the types that can
// be a pattern where the name is that of a variable: for gopls, it is a new one.

// clientFeatures are what the editor can do with a completion, and what the
// user wants.
type clientFeatures struct {
	snippets     bool
	placeholders bool // gopls's usePlaceholders setting
}

// patternCompletions returns the variants that can be at the position of a completion
// request, or what else is only in patterns: a struct with its fields.
func (p *proxy) patternCompletions(m message) []any {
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
	} else if start == end && place.findBraces(src, info, at) {
		pattern = true
	} else if e, arm := matchAt(src.AST, at); e != nil && place.find(e, arm, src, info, start) {
		pattern, covered = true, place.covered(e, info, src.File.Pos(start))
	}
	var enum *types.Enum
	var structName string // the type of the value, if it is a struct whose pattern can be there
	before := ""          // what goes before the name of a variant
	names := &packageNames{file: src.AST, info: info, at: src.File.Pos(start)}
	if pattern && place.fieldsOf != nil {
		return p.fieldItems(&place, src, info, start, end)
	}
	if pattern && place.typ != nil {
		enum = types.EnumOf(place.typ)
	}
	afterDot := start > 0 && src.Src[start-1] == '.'
	if named, ok := types.Unalias(pointed(place.typ)).(*types.Named); ok && pattern && enum == nil && !afterDot && (named.Obj().Pkg() == info.Pkg || named.Obj().Exported()) {
		if _, ok := named.Underlying().(*types.Struct); ok && named.Obj().Pkg() != nil {
			structName = names.typeName(named.Obj())
		}
	}
	if afterDot {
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
	enc := p.encoding()
	cursor := textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	rest := bytes.TrimLeftFunc(src.Src[end:], func(r rune) bool { return r < 0x80 && isNameByte(byte(r)) })
	var typeNames []any
	if pattern && enum == nil && !afterDot && isVariableAt(info, src.File.Pos(start)) {
		typeNames = typeItems(place.typ, info, src.File.Pos(start), cursor)
	}
	if pattern && enum == nil && !afterDot && types.IsErrorType(place.typ) {
		var items []any
		for _, e := range errorEnums(src.AST, info) {
			names := &packageNames{file: src.AST, info: info, at: src.File.Pos(start)}
			if before := names.enum(e) + "."; !names.hidden && names.imports == nil {
				items = append(items, p.variantItems(e, info, before, len(items), covered, cursor, rest, pattern)...)
			}
		}
		return append(items, typeNames...)
	}
	if typeNames != nil {
		return typeNames
	}
	if enum == nil && structName == "" || names.hidden || enum != nil && enum.Obj().Pkg() != info.Pkg && !enum.Obj().Exported() {
		return nil
	}

	imports, ok := names.edits(src)
	if !ok {
		return nil
	}
	var more []any // the edits for the imports
	for _, e := range imports {
		r := textRange{positionOf(src.Src, e.start, enc), positionOf(src.Src, e.end, enc)}
		more = append(more, textEdit{Range: r, NewText: e.text})
	}
	if structName != "" {
		text, format := structName, 1
		switch {
		case bytes.HasPrefix(rest, []byte("{")):
		case p.features.snippets:
			text, format = structName+"{$1}", 2
		default:
			text += "{}"
		}
		item := map[string]any{
			"label":            structName + "{}",
			"kind":             22, // a struct
			"sortText":         firstItems + "00000",
			"insertTextFormat": format,
			"textEdit":         textEdit{Range: cursor, NewText: text},
		}
		if more != nil {
			item["additionalTextEdits"] = more
		}
		return []any{item}
	}
	items := p.variantItems(enum, info, before, 0, covered, cursor, rest, pattern)
	if more != nil {
		for _, item := range items {
			object(item)["additionalTextEdits"] = more
		}
	}
	return items
}

// messageAt returns the variant of an enum of errors whose message has the position at, or nil.
func messageAt(file *ast.File, info *transpile.Types, at token.Pos) *types.Variant {
	for _, d := range file.Decls {
		d, ok := d.(*ast.EnumDecl)
		if !ok || at < d.Pos() || d.End() < at || !d.IsError() {
			continue
		}
		obj, _ := info.Info.Defs[d.Name].(*types.TypeName)
		if obj == nil || types.EnumOf(obj.Type()) == nil {
			return nil
		}
		for _, v := range types.EnumOf(obj.Type()).Variants() {
			if value := v.Decl().Value; value != nil && value.Pos() < at && at <= value.End() {
				return v
			}
		}
	}
	return nil
}

// inText reports whether at is in the text of a string or a character of e, or in the format of
// a value.
func inText(e ast.Expr, at token.Pos) bool {
	in := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BasicLit:
			in = in || (n.Kind == token.STRING || n.Kind == token.CHAR) && n.Pos() < at && at <= n.End()
		case *ast.StringExpr:
			if at <= n.Pos() || n.End() < at {
				return false
			}
			in = !slices.ContainsFunc(n.Values, func(v *ast.StringValue) bool {
				return v.Lbrace < at && (at <= v.Rbrace || !v.Rbrace.IsValid()) && (at <= v.Colon || !v.Colon.IsValid())
			})
		}
		return true
	})
	return in
}

// messageCompletions returns the data of a variant of an enum of errors for a completion
// request in its message, where gopls has the fields of the receiver of a method.
func (p *proxy) messageCompletions(m message) []any {
	d, info, at := p.typesAt(m.Params)
	if info == nil {
		return nil
	}
	src := p.parse(d)
	v := messageAt(src.AST, info, at)
	if v == nil || inComment(src, at) || inText(v.Decl().Value, at) {
		return nil
	}
	end := src.File.Offset(at)
	start := end
	for start > 0 && isNameByte(src.Src[start-1]) {
		start--
	}
	if src.Src[start-1] == '.' || start < end && '0' <= src.Src[start] && src.Src[start] <= '9' {
		return nil
	}
	enc := p.encoding()
	place := &argPlace{prefix: string(src.Src[start:end])}
	place.at = textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	scope := info.Info.Scopes[src.AST].Innermost(at - 1) // the scope of the message does not have its end
	list := p.dataOf(v)
	var items []any
	for i, data := range v.Data() {
		if _, obj := scope.LookupParent(data.Name(), at); obj != data || !place.takes(data.Name()) {
			continue // a parameter of a function in the message can hide it
		}
		items = append(items, map[string]any{
			"label":            data.Name(),
			"kind":             6, // a variable
			"detail":           list[i].typ,
			"sortText":         fmt.Sprintf(firstItems+"%05d", i),
			"insertTextFormat": 1,
			"textEdit":         textEdit{Range: place.at, NewText: data.Name()},
		})
	}
	return items
}

// errorEnums returns the enums whose values are errors that file can name, those of the
// package and then those of its imports. It has none with type parameters, whose arguments
// an error does not say.
func errorEnums(file *ast.File, info *transpile.Types) []*types.Enum {
	var enums []*types.Enum
	add := func(scope *types.Scope, exported bool) {
		for _, name := range scope.Names() {
			obj, ok := scope.Lookup(name).(*types.TypeName)
			if !ok || obj.IsAlias() || exported && !obj.Exported() {
				continue
			}
			named, _ := obj.Type().(*types.Named)
			if enum := types.EnumOf(obj.Type()); enum != nil && enum.Obj() == obj && named.TypeParams().Len() == 0 &&
				types.Implements(named, types.Universe.Lookup("error").Type().Underlying().(*types.Interface)) {
				enums = append(enums, enum)
			}
		}
	}
	add(info.Pkg.Scope(), false)
	if scope := info.Info.Scopes[file]; scope != nil {
		for _, name := range scope.Names() {
			if pkg, ok := scope.Lookup(name).(*types.PkgName); ok {
				add(pkg.Imported().Scope(), true)
			}
		}
	}
	return enums
}

// isVariableAt reports whether the pattern that begins at at is the name of a variable.
func isVariableAt(info *transpile.Types, at token.Pos) bool {
	for p, known := range info.Info.Patterns {
		if id, ok := p.(*ast.Ident); ok && id.Pos() == at && known.Kind == types.VarPattern {
			return true
		}
	}
	return false
}

// typeItems returns the completions for the types that a value of type typ, that of an
// interface, can have, for the name at cursor, which begins at at. It has those with a name
// there, and the packages of the imports, whose types come after a ".". gopls does not
// complete a name in lower case, which is that of a variable until it is that of a type.
func typeItems(typ types.Type, info *transpile.Types, at token.Pos, cursor textRange) []any {
	if typ == nil || !types.IsInterface(typ) {
		return nil
	}
	if _, ok := types.Unalias(typ).(*types.TypeParam); ok {
		return nil
	}
	iface := typ.Underlying().(*types.Interface)
	scope := info.Pkg.Scope().Innermost(at)
	if scope == nil {
		scope = info.Pkg.Scope()
	}
	var items []any
	hidden := make(map[string]bool)
	for ; scope != nil; scope = scope.Parent() {
		for _, name := range scope.Names() {
			obj := scope.Lookup(name)
			// What is in a function is not there before its declaration.
			if hidden[name] || isLocal(obj, info.Pkg) && obj.Pos() >= at {
				continue
			}
			hidden[name] = true
			item := map[string]any{
				"label":            name,
				"filterText":       name,
				"sortText":         fmt.Sprintf(lastItems+"%05d", len(items)),
				"insertTextFormat": 1,
			}
			switch obj := obj.(type) {
			case *types.PkgName:
				item["kind"] = 9 // a module
				item["detail"] = strconv.Quote(obj.Imported().Path())
			case *types.TypeName:
				t := obj.Type()
				if t == nil {
					continue
				}
				switch u := t.Underlying().(type) {
				case *types.Struct:
					item["kind"] = 22
				case *types.Interface:
					if !u.IsMethodSet() || types.Implements(typ, u) {
						continue // a constraint, or a type that all the values have
					}
					item["kind"] = 8
				default:
					item["kind"] = 7 // a class
				}
				named, _ := types.Unalias(t).(*types.Named)
				if isGeneric := named != nil && named.TypeParams().Len() > 0 && named.TypeArgs().Len() == 0; isGeneric || types.IsInterface(t) || types.Implements(t, iface) {
					break
				}
				if !types.Implements(types.NewPointer(t), iface) {
					continue
				}
				item["label"] = "*" + name
			default:
				continue
			}
			item["textEdit"] = textEdit{Range: cursor, NewText: item["label"].(string)}
			items = append(items, item)
		}
	}
	return items
}

// isLocal reports whether obj is declared in a function.
func isLocal(obj types.Object, pkg *types.Package) bool {
	if _, ok := obj.(*types.PkgName); ok || obj.Parent() == nil {
		return false
	}
	return obj.Parent() != types.Universe && obj.Parent() != pkg.Scope()
}

// variantItems returns the completions for the variants of enum that covered does not have,
// with before before their names, for the text at cursor, before rest. pattern tells whether
// they are patterns, and first is how many items there are before them.
func (p *proxy) variantItems(enum *types.Enum, info *transpile.Types, before string, first int, covered map[*types.Variant]bool, cursor textRange, rest []byte, pattern bool) []any {
	var items []any
	prefix := ""
	if enum.Obj().Pkg() != info.Pkg {
		prefix = enum.Obj().Pkg().Name() + "."
	}
	for i, v := range enum.Variants() {
		if covered[v] {
			continue
		}
		name := before + v.Name()
		text, snippet := name, false
		if len(v.Params()) > 0 && !bytes.HasPrefix(rest, []byte("(")) {
			text, snippet = p.withData(name, v.Params(), pattern)
		}
		item := map[string]any{
			"label":            name,
			"kind":             20, // a member of an enum
			"detail":           prefix + enum.Obj().Name() + "." + p.variantSource(v.Decl()),
			"sortText":         fmt.Sprintf(firstItems+"%05d", first+i),
			"insertTextFormat": 1,
			"textEdit":         textEdit{Range: cursor, NewText: text},
		}
		if snippet {
			item["insertTextFormat"] = 2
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
	label := p.sourceOf(v.Decl())
	if label != "" { // without the message of an error
		label = label[:v.Decl().Params.End()-v.Decl().Pos()]
	}
	signature := map[string]any{"label": label, "parameters": params}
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
			if inPattern(src, e, at) {
				is = e
			}
		}
		return true
	})
	return is
}

// inPattern reports whether at is in the pattern of e, or where it goes: if there is none yet, also
// in the lines after that of the "is".
func inPattern(src *transpile.Source, e *ast.IsExpr, at token.Pos) bool {
	after := e.Is + token.Pos(len("is"))
	if at <= after || at <= e.Pattern.End() {
		return at > after
	}
	none, ok := e.Pattern.(*ast.BadExpr)
	return ok && none.From == none.To && len(bytes.TrimSpace(src.Src[src.File.Offset(after):src.File.Offset(at)])) == 0
}

// A patternPlace is where a pattern can be, in a match expression or after "is": for a
// value, or for a part of the value of another pattern.
type patternPlace struct {
	typ types.Type // of what the pattern is for, or nil
	in  []part     // where it is in the patterns around, from the outer one
	// If it is the name of a field what can be there, the type of the struct, and the
	// names that its pattern has.
	fieldsOf types.Type
	has      map[string]bool
}

// A part is where a pattern is in another: one of the data of a variant, a field of a struct,
// an element of a slice, or one of the values of a match on several.
type part struct {
	variant *types.Variant // or nil
	field   string         // or ""
	of      types.Type     // the struct of the field
	pointer bool           // the pattern of the struct is for a pointer to it: *User{}
	inList  bool
	index   int
}

// find looks for the place where a pattern of e, which can be in arm, can begin
// at the offset start of the source. It reports whether there is one.
func (place *patternPlace) find(e *ast.MatchExpr, arm *ast.Arm, src *transpile.Source, info *transpile.Types, start int) bool {
	place.typ = info.Info.TypeOf(e.X)
	values := matchedTypes(e, info)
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
			if at <= p.Pos() || at > p.End() {
				continue
			}
			switch p := p.(type) {
			case *ast.TupleExpr:
				if values != nil && (at < p.Rparen || !p.Rparen.IsValid()) {
					return place.enterTuple(p.Elts, values, src, info, at)
				}
			case *ast.ParenExpr: // the name of a variable, or its type
				if _, isVar := p.X.(*ast.PatternVar); values != nil && !isVar && (at <= p.Rparen || !p.Rparen.IsValid()) {
					return place.enterTuple([]ast.Expr{p.X}, values, src, info, at) // that of the first value, before the comma
				}
				return false
			case *ast.CallExpr, *ast.CompositeLit, *ast.ListPattern:
				if !isBeforeParts(p, at) {
					return place.enter(p, src, info, at)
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
		if !ok || index >= len(values) {
			return false
		}
		place.typ = values[index]
		place.in = append(place.in, part{index: index})
		return before[len(before)-1] != '.' || arm != nil
	}
	if len(before) > 0 && before[len(before)-1] == '.' { // after the name of the enum
		return arm != nil
	}
	return len(before) == 0 || strings.ContainsRune("{,;\n", rune(before[len(before)-1]))
}

// matchedTypes returns the types of the values of e, a match on several, or nil if it is on one. Those of
// values with an error are nil.
func matchedTypes(e *ast.MatchExpr, info *transpile.Types) []types.Type {
	list := []types.Type{}
	if t, ok := e.X.(*ast.TupleExpr); ok {
		for _, elt := range t.Elts {
			list = append(list, info.Info.TypeOf(elt))
		}
		return list
	}
	if t, ok := info.Info.TypeOf(e.X).(*types.Tuple); ok && t.Len() > 1 {
		for v := range t.Variables() {
			list = append(list, v.Type())
		}
		return list
	}
	return nil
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

// itemAt returns which one of list, patterns with commas between them, at is in, or goes to,
// and that one if it is there.
func itemAt(list []ast.Expr, src *transpile.Source, at token.Pos) (index int, item ast.Expr) {
	for i, elt := range list {
		if at < elt.Pos() {
			break
		}
		if at <= elt.End() {
			return i, elt
		}
		if bytes.ContainsRune(src.Src[src.File.Offset(elt.End()):src.File.Offset(at)], ',') {
			index = i + 1
		}
	}
	return index, nil
}

// enterTuple is find for a place in elts, the patterns for the values of a match on
// several, whose types are values.
func (place *patternPlace) enterTuple(elts []ast.Expr, values []types.Type, src *transpile.Source, info *transpile.Types, at token.Pos) bool {
	index, elt := itemAt(elts, src, at)
	if index >= len(values) {
		return false
	}
	place.typ = values[index]
	place.in = append(place.in, part{index: index})
	return place.enter(elt, src, info, at)
}

// findIs is find for the pattern of e, where at is.
func (place *patternPlace) findIs(e *ast.IsExpr, src *transpile.Source, info *transpile.Types, at token.Pos) bool {
	place.typ = info.Info.TypeOf(e.X)
	switch e.Pattern.(type) {
	case *ast.CallExpr, *ast.CompositeLit, *ast.ListPattern:
		return place.enter(e.Pattern, src, info, at)
	}
	return true
}

// findBraces is find for the braces of a struct after "is" in the header of a statement, with
// nothing in them, if at is there: without others after them, they are the block. goty fmt
// writes a space before that one.
func (place *patternPlace) findBraces(src *transpile.Source, info *transpile.Types, at token.Pos) bool {
	i := src.File.Offset(at)
	open := len(bytes.TrimRight(src.Src[:i], " \t")) - 1
	if open < 0 || src.Src[open] != '{' || !bytes.HasPrefix(bytes.TrimLeft(src.Src[i:], " \t"), []byte("}")) {
		return false
	}
	is := isAt(src, src.File.Pos(open))
	if is == nil || is.Pattern.End() != src.File.Pos(open) {
		return false
	}
	place.fieldsOf = structOf(is.Pattern, info.Info.TypeOf(is.X), info)
	return place.fieldsOf != nil
}

// structOf returns the struct whose fields can be in a pattern with braces after name, for a
// value of type t: that of the value, or what it points to. An interface can have any, so it is
// the one that name says, or a pointer to it: *User{}. It returns nil if there is none.
func structOf(name ast.Expr, t types.Type, info *transpile.Types) types.Type {
	if t = pointed(t); t != nil && types.IsInterface(t) {
		if star, ok := name.(*ast.StarExpr); ok {
			name = star.X
		}
		t = info.Info.TypeOf(name)
	}
	if t == nil {
		return nil
	}
	if _, ok := t.Underlying().(*types.Struct); !ok {
		return nil
	}
	return t
}

func isStar(e ast.Expr) bool {
	_, ok := e.(*ast.StarExpr)
	return ok
}

// pointed returns what a value of type t points to, or t if it is not a pointer.
func pointed(t types.Type) types.Type {
	if t != nil {
		if p, ok := t.Underlying().(*types.Pointer); ok {
			return p.Elem()
		}
	}
	return t
}

// isBeforeParts reports whether at is not after what opens the parts of p, a pattern.
func isBeforeParts(p ast.Expr, at token.Pos) bool {
	switch p := p.(type) {
	case *ast.CallExpr:
		return at <= p.Lparen
	case *ast.CompositeLit:
		return at <= p.Lbrace
	case *ast.ListPattern:
		return at <= p.Lbrack
	}
	return true
}

// isAfter reports whether at is after the closing token at end, if it is there: somebody can be
// writing the pattern.
func isAfter(src *transpile.Source, end token.Pos, closing byte, at token.Pos) bool {
	return end.IsValid() && at > end && src.Src[src.File.Offset(end)] == closing
}

// enter is find for a place in p, a pattern for a value of type place.typ, or nil if there is
// nothing there yet.
func (place *patternPlace) enter(p ast.Expr, src *transpile.Source, info *transpile.Types, at token.Pos) bool {
	if v := info.Info.PointerVars[p]; v != nil {
		p = v
	}
	switch p.(type) {
	case *ast.PatternVar, *ast.RestPattern: // a name, or its type
		return false
	}
	if p == nil || isBeforeParts(p, at) {
		return true
	}
	switch p := p.(type) {
	case *ast.CallExpr:
		known := info.Info.Patterns[p]
		if known == nil || known.Struct == nil || isAfter(src, p.Rparen, ')', at) {
			return false
		}
		index, arg := itemAt(p.Args, src, at)
		fields, _ := known.Struct.Underlying().(*types.Struct)
		if fields == nil || index >= fields.NumFields() {
			return false
		}
		place.typ = fields.Field(index).Type()
		place.in = append(place.in, part{variant: known.Variant, index: index})
		return place.enter(arg, src, info, at)

	case *ast.ListPattern:
		if place.typ == nil || isAfter(src, p.Rbrack, ']', at) {
			return false
		}
		index, elt := itemAt(p.Elts, src, at)
		switch t := place.typ.Underlying().(type) {
		case *types.Slice:
			place.typ = t.Elem()
		case *types.Array:
			place.typ = t.Elem()
		default:
			return false
		}
		place.in = append(place.in, part{inList: true, index: index})
		return place.enter(elt, src, info, at)

	case *ast.CompositeLit:
		if isAfter(src, p.Rbrace, '}', at) {
			return false
		}
		if place.typ = structOf(p.Type, place.typ, info); place.typ == nil {
			return false
		}
		index, elt := itemAt(p.Elts, src, at)
		if kv, ok := elt.(*ast.KeyValueExpr); ok && at > kv.Colon {
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				return false
			}
			obj, _, _ := types.LookupFieldOrMethod(place.typ, false, info.Pkg, key.Name)
			field, ok := obj.(*types.Var)
			if !ok {
				return false
			}
			place.in = append(place.in, part{field: key.Name, of: place.typ, pointer: isStar(p.Type)})
			place.typ = field.ValueType()
			if at < kv.Value.Pos() {
				return true
			}
			return place.enter(kv.Value, src, info, at)
		} else if _, isName := elt.(*ast.Ident); !ok && !isName && index < len(p.Elts) {
			return false // there is something else, or a comma is missing
		}
		place.fieldsOf, place.typ = place.typ, nil
		place.has = make(map[string]bool)
		for i, elt := range p.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok && i != index {
				if key, ok := kv.Key.(*ast.Ident); ok {
					place.has[key.Name] = true
				}
			}
		}
		return true
	}
	return true
}

// partOf returns the pattern that p has where at says, if the others in p are for any value,
// or nil.
func (at part) partOf(p ast.Expr, info *transpile.Types) ast.Expr {
	var list []ast.Expr
	index := at.index
	switch p := p.(type) {
	case *ast.TupleExpr:
		if at.variant == nil && at.field == "" && !at.inList {
			list = p.Elts
		}
	case *ast.CallExpr:
		if known := info.Info.Patterns[p]; at.variant != nil && known != nil && known.Variant == at.variant {
			list = p.Args
		}
	case *ast.CompositeLit:
		name := p.Type
		if star, ok := name.(*ast.StarExpr); ok {
			name = star.X
		}
		if t := info.Info.TypeOf(name); at.field == "" || t == nil || !types.Identical(t, at.of) || isStar(p.Type) != at.pointer {
			return nil
		}
		list = ast.PatternParts(p)
		index = slices.IndexFunc(p.Elts, func(e ast.Expr) bool {
			kv, _ := e.(*ast.KeyValueExpr)
			if kv == nil {
				return false
			}
			key, _ := kv.Key.(*ast.Ident)
			return key != nil && key.Name == at.field
		})
	}
	// A slice of another length has other values, so nothing covers those of a list.
	if index < 0 || index >= len(list) {
		return nil
	}
	for i, e := range list {
		if i != index && !isAnyPattern(e, info) {
			return nil
		}
	}
	return list[index]
}

// isAnyPattern reports whether p is a pattern for any value.
func isAnyPattern(p ast.Expr, info *transpile.Types) bool {
	known := info.Info.Patterns[p]
	return known != nil && (known.Kind == types.AnyPattern || known.Kind == types.VarPattern)
}

// covered returns the variants that the patterns of e have at the place, with
// any data, but for the one at at and those with a guard.
func (place *patternPlace) covered(e *ast.MatchExpr, info *transpile.Types, at token.Pos) map[*types.Variant]bool {
	covered := make(map[*types.Variant]bool)
	for _, a := range e.Arms {
		for _, p := range a.Patterns {
			if a.Guard != nil {
				continue
			}
			for _, part := range place.in {
				if p != nil {
					p = part.partOf(p, info)
				}
			}
			if p == nil {
				continue
			}
			known := info.Info.Patterns[p]
			if known == nil || p.Pos() <= at && at <= p.End() {
				continue
			}
			if call, ok := p.(*ast.CallExpr); !ok || !slices.ContainsFunc(call.Args, func(arg ast.Expr) bool { return !isAnyPattern(arg, info) }) {
				covered[known.Variant] = true
			}
		}
	}
	return covered
}

// fieldItems returns the fields that the pattern for a struct can have at the place, in the
// text of src from start to end: also those of the structs that are embedded in it, as in a
// selector, but not through a pointer.
func (p *proxy) fieldItems(place *patternPlace, src *transpile.Source, info *transpile.Types, start, end int) []any {
	enc := p.encoding()
	cursor := textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	after := bytes.TrimLeftFunc(src.Src[end:], func(r rune) bool { return r < 0x80 && isNameByte(byte(r)) })
	colon := ": "
	if bytes.HasPrefix(bytes.TrimLeft(after, " \t"), []byte(":")) {
		colon = ""
	}
	var items []any
	seen := make(map[*types.Named]bool)
	for level := []types.Type{place.fieldsOf}; len(level) > 0; {
		var next []types.Type
		for _, t := range level {
			if named, ok := types.Unalias(t).(*types.Named); ok {
				if seen[named] {
					continue
				}
				seen[named] = true
			}
			s, ok := t.Underlying().(*types.Struct)
			if !ok {
				continue
			}
			for f := range s.Fields() {
				if f.Embedded() {
					next = append(next, f.Type())
				}
				// Another one can hide it, and those of other packages can be unexported.
				if obj, _, _ := types.LookupFieldOrMethod(place.fieldsOf, false, info.Pkg, f.Name()); obj != f || place.has[f.Name()] || f.Name() == "_" {
					continue
				}
				detail := types.TypeString(f.ValueType(), (*types.Package).Name)
				if f.IsOptional() {
					detail = optionalPrefix + detail
				}
				items = append(items, map[string]any{
					"label":            f.Name(),
					"kind":             5, // a field
					"detail":           detail,
					"sortText":         fmt.Sprintf(firstItems+"%05d", len(items)),
					"insertTextFormat": 1,
					"textEdit":         textEdit{Range: cursor, NewText: f.Name() + colon},
				})
			}
		}
		level = next
	}
	return items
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
	is := func(item any, kind string, label any) bool {
		return fmt.Sprint(object(item)["kind"]) == kind && object(item)["label"] == label
	}
	isKeyword := func(item any, label any) bool { return is(item, "14", label) }
	var before, middle, after []any
	for _, item := range items {
		if label := object(item)["label"]; isKeyword(item, label) { // gopls can have it too: "if"
			if i := slices.IndexFunc(list, func(other any) bool { return isKeyword(other, label) }); i >= 0 {
				if !strings.HasPrefix(object(item)["sortText"].(string), firstItems) {
					continue
				}
				list = slices.Delete(list, i, i+1)
			}
		} else if text := fmt.Sprint(label); is(item, "5", label) || strings.HasSuffix(text, "{}") {
			// A field or a struct in a pattern, which gopls can have for a composite literal.
			list = slices.DeleteFunc(list, func(other any) bool {
				return object(other)["label"] == label && (strings.HasSuffix(text, "{}") || is(other, "5", label))
			})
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

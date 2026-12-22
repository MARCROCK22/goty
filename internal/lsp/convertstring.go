package lsp

import (
	"bytes"
	"cmp"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The change of
//
//	fmt.Sprintf("%s has %.2f%%", name, x)
//
// to
//
//	$"{name} has {x:.2f}%"
//
// and of the functions that do something with the string that they make, to the one
// that does the same with the string that it gets:
//
//	fmt.Printf("%s has %d\n", name, n)       fmt.Println($"{name} has {n}")
//	fmt.Errorf("no user %s", name)           errors.New($"no user {name}")
//	fmt.Errorf("read %s: %w", path, err)     errors.New($"read {path}: {err:w}")
//	log.Printf("took %v", d)                 log.Print($"took {d}")
//	t.Errorf("got %v, want %v", got, want)   t.Error($"got {got}, want {want}")
//
// A call whose format is a string with values already is the one without it:
//
//	fmt.Printf($"{name} has {n}\n")          fmt.Println($"{name} has {n}")
//	fmt.Errorf($"read: {err:w}")             errors.New($"read: {err:w}")

// A formatCall is a call that could have a string with values inside in the place
// of its format.
type formatCall struct {
	call   *ast.CallExpr
	fun    *ast.SelectorExpr // its function
	file   *ast.File
	parent ast.Node       // what has it, without the parentheses, or nil
	match  *ast.MatchExpr // the one of parent, if that is an arm
}

// formatFuncs are the names of the functions and methods with a format that have
// another one without it.
var formatFuncs = map[string]bool{
	"Sprintf": true, "Printf": true, "Fprintf": true, "Appendf": true, // of fmt; Printf is also of log
	"Errorf": true, "Fatalf": true, // of fmt, log and testing
	"Panicf": true,                // of log
	"Logf":   true, "Skipf": true, // of testing
}

// findFormatCall returns the innermost call with a format around the code from start
// to end, by its form alone.
func findFormatCall(file *ast.File, start, end token.Pos) *formatCall {
	var found *formatCall
	ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
		if n != file && (end < n.Pos() || n.End() < start) {
			return false
		}
		if c := formatCallOf(file, n, stack); c != nil && c.call.Pos() <= start && end <= c.call.End() {
			found = c
		}
		return true
	})
	return found
}

// formatCalls returns the calls with a format of a file that are to be converted
// when it is saved, by their form alone, in order: the outer ones first. Those in
// another one are there too, also in its strings.
func formatCalls(file *ast.File) []*formatCall {
	var list []*formatCall
	ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
		if c := formatCallOf(file, n, stack); c != nil {
			list = append(list, c)
		}
		return true
	})
	return list
}

// formatCallOf returns n, which is in stack, as a call with a format, or nil if it
// does not have the form of one.
func formatCallOf(file *ast.File, n ast.Node, stack []ast.Node) *formatCall {
	call, ok := n.(*ast.CallExpr)
	if !ok || len(call.Args) == 0 || call.Ellipsis.IsValid() || call.Names != nil {
		return nil
	}
	if _, isString := call.Args[0].(*ast.StringExpr); len(call.Args) == 1 && !isString {
		return nil // nothing to put in the format
	}
	fun, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !formatFuncs[fun.Sel.Name] {
		return nil
	}
	around := len(stack) - 1
	for around > 0 && isParen(stack[around]) {
		around--
	}
	c := &formatCall{call: call, fun: fun, file: file}
	if around >= 0 {
		c.parent = stack[around]
		switch c.parent.(type) {
		case *ast.Arm:
			c.match, _ = stack[around-1].(*ast.MatchExpr)
		case *ast.GoStmt, *ast.DeferStmt, *ast.GoExpr:
			return nil // the values would get their format before
		case *ast.ExprStmt:
			if fun.Sel.Name == "Sprintf" {
				return nil // a string is not a statement
			}
		}
	}
	return c
}

func isParen(n ast.Node) bool {
	_, ok := n.(*ast.ParenExpr)
	return ok
}

// title returns the title of the action that converts the call.
func (c *formatCall) title() string {
	name := c.fun.Sel.Name
	if x, ok := c.fun.X.(*ast.Ident); ok {
		name = x.Name + "." + name
	}
	if c.takesText() {
		return "Convert " + name + " to the function without a format"
	}
	return "Convert " + name + ` to $"..."`
}

// takesText reports whether the format of the call is a string with values, by its
// form alone.
func (c *formatCall) takesText() bool {
	format := 0
	if name := c.fun.Sel.Name; name == "Fprintf" || name == "Appendf" {
		format = 1
	}
	if format >= len(c.call.Args) {
		return false
	}
	_, ok := c.call.Args[format].(*ast.StringExpr)
	return ok
}

// convert returns the edits that put a string with values inside in the place of
// the call, or of its format and what follows, or nil if it would not be the same.
func (c *formatCall) convert(file *token.File, src []byte, t *transpile.Types) []offsetEdit {
	return convertFormats([]*formatCall{c}, file, src, t)
}

// convertFormats returns the edits of all the calls in list, which are of a file and
// in order, that can be converted. A call in another one is converted first, and
// that one has its code then.
func convertFormats(list []*formatCall, file *token.File, src []byte, t *transpile.Types) []offsetEdit {
	var edits []offsetEdit // in order, and those of the calls in another one too
	var imports stringImports
	for _, c := range slices.Backward(list) {
		e := c.edits(file, src, edits, t, &imports)
		if e == nil {
			continue
		}
		edits = slices.DeleteFunc(edits, func(in offsetEdit) bool {
			return slices.ContainsFunc(e, func(out offsetEdit) bool { return out.start <= in.start && in.end <= out.end })
		})
		edits = append(edits, e...)
		slices.SortFunc(edits, func(a, b offsetEdit) int { return cmp.Compare(a.start, b.start) })
	}
	if edits == nil {
		return nil
	}
	first, ok := imports.edits(list[0].file, file, src, t)
	if !ok {
		return nil
	}
	return append(first, edits...)
}

// edits returns the edits of the call, without those of the imports, which it adds
// to imports, or nil if it cannot be converted. inner has those of the calls in it,
// whose code it takes.
func (c *formatCall) edits(file *token.File, src []byte, inner []offsetEdit, t *transpile.Types, imports *stringImports) []offsetEdit {
	source := func(n ast.Node) string { return edited(src, inner, file.Offset(n.Pos()), file.Offset(n.End())) }
	f, ok := t.Info.Uses[c.fun.Sel].(*types.Func)
	if !ok || f.Pkg() == nil {
		return nil
	}
	name, inFmt := strings.TrimSuffix(f.Name(), "f"), false
	switch f.Pkg().Path() {
	case "fmt":
		inFmt = true
	case "log", "testing":
		// The receiver can have its own method with the other name.
		if f.Signature().Recv() != nil {
			obj, _, _ := types.LookupFieldOrMethod(t.Info.TypeOf(c.fun.X), true, t.Pkg, name)
			if m, ok := obj.(*types.Func); !ok || m.FullName()+"f" != f.FullName() {
				return nil
			}
		}
	default:
		return nil
	}

	if inFmt && name == "Sprint" && (c.isFormat(t) || c.isUnused(t.Info)) {
		return nil
	}

	first := f.Signature().Params().Len() - 2 // the format
	if first < 0 || len(c.call.Args) < first+1 {
		return nil
	}
	if s, ok := c.call.Args[first].(*ast.StringExpr); ok {
		return c.textEdits(file, src, source, t, imports, s, name, inFmt, f.Pkg().Path() == "testing")
	}
	format, ok := c.call.Args[first].(*ast.BasicLit)
	if !ok || len(c.call.Args) < first+2 {
		return nil
	}
	literal := sourceOf(format)
	switch line, endsLine, ok := cutNewline(literal, format.Block); {
	case f.Pkg().Path() == "testing" && endsLine:
		// Error adds a line break always, and Errorf if there is none.
		if !ok {
			return nil
		}
		literal = line
	case inFmt && name != "Sprint" && name != "Error" && ok && literal[0] == '"' && format.Block == nil && !strings.HasSuffix(line, `\n"`):
		literal, name = line, name+"ln"
	}
	text, ok := interpolate(t.Info, source, literal, c.call.Args[first+1:], inFmt && name == "Error", name == "Sprint" && c.isQuery(t.Info))
	if !ok {
		return nil
	}
	if inFmt && (name == "Sprint" || name == "Error") {
		return c.callEdit(file, src, t, imports, text, name)
	}

	// What there is before the format stays as it is.
	from, to := file.Offset(format.Pos()), file.Offset(c.call.Rparen)
	if before := src[:from]; len(bytes.TrimSpace(before[bytes.LastIndexByte(before, '\n')+1:])) == 0 {
		to = file.Offset(c.call.Args[len(c.call.Args)-1].End()) // the format starts a line
	}
	if hasComment(src[from:to]) {
		return nil
	}
	sel := offsetEdit{file.Offset(c.fun.Sel.Pos()), file.Offset(c.fun.Sel.End()), name}
	return []offsetEdit{sel, {from, to, text}}
}

// isQuery reports whether the call is a query of SQL, the argument of another one. A string
// with values needs their formats there.
func (c *formatCall) isQuery(info *types.Info) bool {
	outer, ok := c.parent.(*ast.CallExpr)
	if !ok {
		return false
	}
	t := info.TypeOf(outer.Fun)
	if t == nil {
		return false
	}
	sig, ok := t.Underlying().(*types.Signature)
	if !ok {
		return false
	}
	arg, _ := types.QueryArg(outer, sig)
	return arg == c.call
}

// isFormat reports whether the call is the format of another one that has no values,
// as in fmt.Printf(fmt.Sprintf("%s\n", s)). A % in what it makes is of a verb there, and
// it would not be in a string with values.
func (c *formatCall) isFormat(t *transpile.Types) bool {
	outer, ok := c.parent.(*ast.CallExpr)
	if !ok {
		return false
	}
	args := len(outer.Args)
	var name *ast.Ident
	switch fun := ast.Unparen(outer.Fun).(type) {
	case *ast.Ident:
		name = fun
	case *ast.SelectorExpr:
		name = fun.Sel
		if sel := t.Info.Selections[fun]; sel != nil && sel.Kind() == types.MethodExpr {
			args-- // the receiver
		}
	default:
		return false
	}
	f, ok := t.Info.Uses[name].(*types.Func)
	if !ok || f.Pkg() == nil || !formatFuncs[f.Name()] {
		return false
	}
	switch f.Pkg().Path() {
	case "fmt", "log", "testing":
		return args == f.Signature().Params().Len()-1
	}
	return false
}

// isUnused reports whether nothing uses what the call returns, in an arm of a match
// that is a statement, or in a lambda without results: a string cannot be there.
func (c *formatCall) isUnused(info *types.Info) bool {
	switch n := c.parent.(type) {
	case *ast.Arm:
		return info.Matches[c.match]
	case *ast.LambdaExpr:
		sig := signature(info, n)
		return sig != nil && sig.Results().Len() == 0
	}
	return false
}

// callEdit returns the edit that puts text in the place of the call, a string with
// values, or errors.New with it in that of fmt.Errorf.
func (c *formatCall) callEdit(file *token.File, src []byte, t *transpile.Types, imports *stringImports, text, name string) []offsetEdit {
	start, end := file.Offset(c.call.Pos()), file.Offset(c.call.End())
	edit := offsetEdit{start, end, text}
	if hasComment(src[start:end]) {
		return nil
	}
	pkg, isIdent := c.fun.X.(*ast.Ident)
	if name == "Error" {
		errors, has, ok := c.errorsPackage(t)
		if !ok || !isIdent {
			return nil
		}
		imports.addErrors = imports.addErrors || !has
		edit.text = errors + ".New(" + text + ")"
	}
	if isIdent {
		imports.unused = append(imports.unused, pkg)
	}
	return []offsetEdit{edit}
}

// textEdits returns the edits of a call whose format is s, the last argument, which
// becomes one of the function without a format, as those of edits. name is that of
// the function.
func (c *formatCall) textEdits(file *token.File, src []byte, source func(ast.Node) string, t *transpile.Types, imports *stringImports,
	s *ast.StringExpr, name string, inFmt, inTesting bool) []offsetEdit {
	if c.call.Args[len(c.call.Args)-1] != s {
		return nil
	}
	if slices.ContainsFunc(s.Values, func(v *ast.StringValue) bool { return v.Format == "w" }) && !(inFmt && name == "Error") {
		return nil // the type checker says so
	}

	// The text after the last value, as a literal.
	text := source(s)
	tail := text[1:] // after the $
	if n := len(s.Values); n > 0 {
		end := file.Offset(s.Values[n-1].Rbrace) + 1 - file.Offset(s.Pos())
		tail = s.Text[:2][1:] + text[len(text)-(len(s.Text)-end):]
	}
	head := text[:len(text)-len(tail)+1]
	switch line, endsLine, ok := cutNewline(tail, s.Block); {
	case inTesting && endsLine:
		// Error adds a line break always, and Errorf if there is none.
		if !ok {
			return nil
		}
		tail = line
	case inFmt && name != "Sprint" && name != "Error" && ok && tail[0] == '"' && s.Block == nil && !strings.HasSuffix(line, `\n"`):
		tail, name = line, name+"ln"
	}
	text = head + tail[1:]

	if inFmt && (name == "Sprint" || name == "Error") {
		return c.callEdit(file, src, t, imports, text, name)
	}
	sel := offsetEdit{file.Offset(c.fun.Sel.Pos()), file.Offset(c.fun.Sel.End()), name}
	return []offsetEdit{sel, {file.Offset(s.Pos()), file.Offset(s.End()), text}}
}

// edited returns the code of src from start to end, with the edits in it, which are
// in order.
func edited(src []byte, edits []offsetEdit, start, end int) string {
	var b strings.Builder
	from := start
	for _, e := range edits {
		if start <= e.start && e.end <= end {
			b.Write(src[from:e.start])
			b.WriteString(e.text)
			from = e.end
		}
	}
	b.Write(src[from:end])
	return b.String()
}

// errorsPackage returns the name that package errors has at the call, and whether the
// file imports it. ok is false if the name is of something else.
func (c *formatCall) errorsPackage(t *transpile.Types) (name string, has, ok bool) {
	scope := t.Info.Scopes[c.file]
	if scope == nil {
		return "", false, false
	}
	name = "errors"
	for _, spec := range c.file.Imports {
		if imp, ok := transpile.ImportOf(spec); ok && imp.Path == "errors" && imp.Name != "_" && imp.Name != "." {
			name = cmp.Or(imp.Name, name)
			break
		}
	}
	if in := scope.Innermost(c.call.Pos()); in != nil {
		scope = in
	}
	_, obj := scope.LookupParent(name, c.call.Pos())
	if obj == nil {
		return name, false, true
	}
	pkg, ok := obj.(*types.PkgName)
	return name, true, ok && pkg.Imported().Path() == "errors"
}

// A stringImports is what some conversions change in the imports of a file.
type stringImports struct {
	unused    []*ast.Ident // the names of packages that are not used there anymore
	addErrors bool         // package errors is used, and the file does not import it
}

// edits returns the edits of the imports of f: those that remove the packages that
// nothing else uses, and the one that adds errors.
func (c *stringImports) edits(f *ast.File, file *token.File, src []byte, t *transpile.Types) (edits []offsetEdit, ok bool) {
	var remove []transpile.Import
	cut := true
	for _, spec := range unusedImports(f, c.unused, t.Info) {
		if c.addErrors && len(f.Imports) == 1 {
			return []offsetEdit{{file.Offset(spec.Pos()), file.Offset(spec.End()), `"errors"`}}, true // in its place
		}
		imp, ok := transpile.ImportOf(spec)
		if !ok {
			return nil, false
		}
		remove = append(remove, imp)
		edit, ok := cutImport(f, spec, file, src)
		edits, cut = append(edits, edit), cut && ok
	}
	if !c.addErrors && cut {
		return edits, true
	}
	var add []transpile.Import
	if c.addErrors {
		add = append(add, transpile.Import{Path: "errors"})
	}
	text, ok := transpile.EditImports(src, remove, add)
	if !ok {
		return nil, false
	}
	return []offsetEdit{diffSpan(src, text)}, true
}

// sourceOf returns the source code of lit.
func sourceOf(lit *ast.BasicLit) string {
	if lit.Block != nil {
		return lit.Block.Source
	}
	return lit.Value
}

// unquote returns the string of a literal, given by its source code.
func unquote(literal string) (string, error) {
	if b := blockOf(literal); b != nil {
		return b.Text(), nil
	}
	return strconv.Unquote(literal)
}

// blockOf returns the literal as one between """, or nil if it is not.
func blockOf(literal string) *ast.Block {
	if !strings.HasPrefix(literal, blockQuotes) || len(literal) < 2*len(blockQuotes) {
		return nil
	}
	if b, errs := ast.NewBlock(literal, nil); errs == nil {
		return b
	}
	return nil
}

// lastBreak returns what is between the last line of the text of b and its last quotes, if they
// are alone in the next one. ok reports whether the text would only lose that line break without
// it.
func lastBreak(b *ast.Block) (blank string, endsLine, ok bool) {
	last := len(b.Lines) - 1
	if last < 1 || b.Lines[last].Text < b.Close {
		return "", false, false
	}
	isBlank := func(i int) bool { return strings.TrimSpace(b.Source[b.Lines[i].Text:b.Lines[i+1].Start]) == "" }
	if isBlank(last - 1) {
		return "", true, false // the quotes would be alone too
	}
	for i := range last {
		text := b.Lines[i].Text
		if !isBlank(i) && b.Source[text] != ' ' && b.Source[text] != '\t' {
			end := len(strings.TrimRight(b.Source[:b.Lines[last].Start], "\r\n"))
			return b.Source[end:b.Close], true, true
		}
	}
	return "", true, false // it would have another indentation
}

// cutNewline returns the literal of a string without the line break at its end; or what is after
// the last value of one with values, between the same quotes. block is the whole one, if its text
// is between """. endsLine reports whether the string has a line break there, and ok whether the
// literal could be cut.
func cutNewline(literal string, block *ast.Block) (line string, endsLine, ok bool) {
	if block != nil {
		blank, endsLine, ok := lastBreak(block)
		if ok {
			literal = strings.TrimSuffix(literal, blank+blockQuotes) + blockQuotes
		}
		return literal, endsLine, ok
	}
	s, err := strconv.Unquote(literal)
	if err != nil || !strings.HasSuffix(s, "\n") {
		return literal, false, false
	}
	quote := literal[len(literal)-1:]
	end := `\n`
	if quote == "`" {
		end = "\n"
	}
	line, ok = strings.CutSuffix(literal[:len(literal)-1], end)
	return strings.TrimSuffix(line, "\r") + quote, true, ok
}

// formatVerb matches a verb of a format that takes one argument, the next one.
var formatVerb = regexp.MustCompile(`%[-+# 0]*[0-9]*(\.[0-9]*)?[a-zA-Z]`)

var doubleBraces = strings.NewReplacer("{", "{{", "}", "}}")

// interpolate returns the source code of a string with the arguments inside that
// is the same as what package fmt makes with them and the format in the literal.
// source gives the code of an argument. ok is false if there is none, or it would
// not be in a line. If wrap is set, the string is for errors.New, which can have
// errors with the format w, as those of %w for fmt.Errorf. If explicit is set, every value
// that is not a constant has its format.
func interpolate(info *types.Info, source func(ast.Node) string, literal string, args []ast.Expr, wrap, explicit bool) (text string, ok bool) {
	format, err := unquote(literal)
	if err != nil || strings.Count(format, "%") != strings.Count(literal, "%") {
		return "", false // a % is written in another way
	}
	var b strings.Builder
	b.WriteByte('$')
	for {
		before, _, found := strings.Cut(literal, "%")
		b.WriteString(doubleBraces.Replace(before))
		literal = literal[len(before):]
		if !found {
			return b.String(), len(args) == 0
		}
		if strings.HasPrefix(literal, "%%") {
			b.WriteByte('%')
			literal = literal[2:]
			continue
		}
		verb := formatVerb.FindString(literal)
		wraps := strings.HasSuffix(verb, "w")
		if verb == "" || !strings.HasPrefix(literal, verb) || wraps && (!wrap || verb != "%w") || len(args) == 0 {
			return "", false
		}
		arg := ast.Unparen(args[0])
		t := info.TypeOf(arg)
		if _, isTuple := t.(*types.Tuple); t == nil || isTuple || wraps && !types.AssignableTo(t, universeError) {
			return "", false
		}
		value := source(arg)
		if strings.Contains(value, "\n") {
			return "", false
		}
		b.WriteString("{" + value)
		if wraps || !isDefaultVerb(verb, t) || explicit && info.Types[arg].Value == nil {
			b.WriteString(":" + verb[1:])
		}
		b.WriteString("}")
		literal, args = literal[len(verb):], args[1:]
	}
}

var universeError = types.Universe.Lookup("error").Type()

// isDefaultVerb reports whether verb gives the values of type t the same format
// as %v.
func isDefaultVerb(verb string, t types.Type) bool {
	if verb == "%v" {
		return true
	}
	b, ok := types.Unalias(types.Default(t)).(*types.Basic)
	if !ok {
		return false // it can have methods
	}
	switch verb {
	case "%s":
		return b.Info()&types.IsString != 0
	case "%d":
		return b.Info()&types.IsInteger != 0
	case "%t":
		return b.Info()&types.IsBoolean != 0
	}
	return false
}

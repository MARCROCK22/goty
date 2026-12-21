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

// A formatCall is a call that could have a string with values inside in the place
// of its format.
type formatCall struct {
	call *ast.CallExpr
	fun  *ast.SelectorExpr // its function
	file *ast.File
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
// when it is saved, by their form alone, in order: the outer ones first. Those that
// would have a string in another one are not there, which are hard to read, but the
// calls in them are.
func formatCalls(file *ast.File) []*formatCall {
	var list []*formatCall
	ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
		if _, isString := n.(*ast.StringExpr); isString {
			return false
		}
		if c := formatCallOf(file, n, stack); c != nil && !slices.ContainsFunc(c.call.Args, func(arg ast.Expr) bool { return makesString(file, arg) }) {
			list = append(list, c)
		}
		return true
	})
	return list
}

// makesString reports whether there is a string with values in an expression, or a
// call that could be one.
func makesString(file *ast.File, x ast.Expr) (makes bool) {
	ast.PreorderStack(x, nil, func(n ast.Node, stack []ast.Node) bool {
		_, isString := n.(*ast.StringExpr)
		makes = makes || isString || formatCallOf(file, n, stack) != nil
		return !makes
	})
	return makes
}

// formatCallOf returns n, which is in stack, as a call with a format, or nil if it
// does not have the form of one.
func formatCallOf(file *ast.File, n ast.Node, stack []ast.Node) *formatCall {
	call, ok := n.(*ast.CallExpr)
	if !ok || len(call.Args) < 2 || call.Ellipsis.IsValid() || call.Names != nil {
		return nil
	}
	fun, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !formatFuncs[fun.Sel.Name] {
		return nil
	}
	around := len(stack) - 1
	for around > 0 && isParen(stack[around]) {
		around--
	}
	if around >= 0 {
		switch stack[around].(type) {
		case *ast.GoStmt, *ast.DeferStmt:
			return nil // the values would get their format before
		case *ast.ExprStmt:
			if fun.Sel.Name == "Sprintf" {
				return nil // a string is not a statement
			}
		}
	}
	return &formatCall{call, fun, file}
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
	return "Convert " + name + ` to $"..."`
}

// convert returns the edits that put a string with values inside in the place of
// the call, or of its format and what follows, or nil if it would not be the same.
func (c *formatCall) convert(file *token.File, src []byte, t *transpile.Types) []offsetEdit {
	return convertFormats([]*formatCall{c}, file, src, t)
}

// convertFormats returns the edits of all the calls in list, which are of a file and
// in order, that can be converted. A call in another one stays if that one is.
func convertFormats(list []*formatCall, file *token.File, src []byte, t *transpile.Types) []offsetEdit {
	var edits []offsetEdit
	var imports stringImports
	end := token.NoPos
	for _, c := range list {
		if c.call.Pos() < end {
			continue
		}
		if e := c.edits(file, src, t, &imports); e != nil {
			edits, end = append(edits, e...), c.call.End()
		}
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
// to imports, or nil if it cannot be converted.
func (c *formatCall) edits(file *token.File, src []byte, t *transpile.Types, imports *stringImports) []offsetEdit {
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

	first := f.Signature().Params().Len() - 2 // the format
	if first < 0 || len(c.call.Args) < first+2 {
		return nil
	}
	format, ok := c.call.Args[first].(*ast.BasicLit)
	if !ok {
		return nil
	}
	literal := format.Value
	switch line, endsLine, ok := cutNewline(literal); {
	case f.Pkg().Path() == "testing" && endsLine:
		// Error adds a line break always, and Errorf if there is none.
		if !ok {
			return nil
		}
		literal = line
	case inFmt && name != "Sprint" && name != "Error" && ok && literal[0] == '"' && !strings.HasSuffix(line, `\n"`):
		literal, name = line, name+"ln"
	}
	text, ok := interpolate(t.Info, file, src, literal, c.call.Args[first+1:], inFmt && name == "Error")
	if !ok {
		return nil
	}

	start, end := file.Offset(c.call.Pos()), file.Offset(c.call.End())
	if inFmt && (name == "Sprint" || name == "Error") {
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

// cutNewline returns the literal of a string without the line break at its end.
// endsLine reports whether the string has one, and ok whether the literal could be
// cut.
func cutNewline(literal string) (line string, endsLine, ok bool) {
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
// ok is false if there is none, or it would not be in a line. If wrap is set, the
// string is for errors.New, which can have errors with the format w, as those of
// %w for fmt.Errorf.
func interpolate(info *types.Info, file *token.File, src []byte, literal string, args []ast.Expr, wrap bool) (text string, ok bool) {
	format, err := strconv.Unquote(literal)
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
		value := string(src[file.Offset(arg.Pos()):file.Offset(arg.End())])
		if strings.Contains(value, "\n") {
			return "", false
		}
		b.WriteString("{" + value)
		if wraps || !isDefaultVerb(verb, t) {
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

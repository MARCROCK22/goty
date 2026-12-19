package lsp

import (
	"bytes"
	"cmp"
	"go/token"
	"regexp"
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
		call, ok := n.(*ast.CallExpr)
		if !ok || start < call.Pos() || call.End() < end || len(call.Args) < 2 || call.Ellipsis.IsValid() || call.Names != nil {
			return true
		}
		fun, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || !formatFuncs[fun.Sel.Name] {
			return true
		}
		around := len(stack) - 1
		for around > 0 && isParen(stack[around]) {
			around--
		}
		switch stack[around].(type) {
		case *ast.GoStmt, *ast.DeferStmt:
			return true // the values would get their format before
		case *ast.ExprStmt:
			if fun.Sel.Name == "Sprintf" {
				return true // a string is not a statement
			}
		}
		found = &formatCall{call, fun, file}
		return true
	})
	return found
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
	text, ok := interpolate(t.Info, file, src, literal, c.call.Args[first+1:])
	if !ok {
		return nil
	}

	start, end := file.Offset(c.call.Pos()), file.Offset(c.call.End())
	if inFmt && (name == "Sprint" || name == "Error") {
		edit := offsetEdit{start, end, text}
		if hasComment(src[start:end]) {
			return nil
		}
		if name == "Sprint" {
			if pkg, ok := c.fun.X.(*ast.Ident); ok {
				if drop, ok := unusedImport(c.file, pkg, t.Info, file, src); ok {
					return []offsetEdit{drop, edit}
				}
			}
			return []offsetEdit{edit}
		}
		pkg, imports, ok := c.errorsPackage(file, src, t)
		if !ok {
			return nil
		}
		edit.text = pkg + ".New(" + text + ")"
		return append(imports, edit)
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

// errorsPackage returns the name that package errors has at the call, and the edits
// of the imports for that: one that adds it, if the file does not import it, and
// removes the one of fmt, if nothing else uses it. ok is false if the name is of
// something else.
func (c *formatCall) errorsPackage(file *token.File, src []byte, t *transpile.Types) (name string, edits []offsetEdit, ok bool) {
	pkg, isIdent := c.fun.X.(*ast.Ident)
	scope := t.Info.Scopes[c.file]
	if !isIdent || scope == nil {
		return "", nil, false
	}
	var add, remove []transpile.Import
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
	switch _, obj := scope.LookupParent(name, c.call.Pos()); obj := obj.(type) {
	case nil:
		add = append(add, transpile.Import{Path: "errors"})
	case *types.PkgName:
		if obj.Imported().Path() != "errors" {
			return "", nil, false
		}
	default:
		return "", nil, false
	}
	if drop, ok := unusedImport(c.file, pkg, t.Info, file, src); ok {
		if add == nil {
			return name, []offsetEdit{drop}, true
		}
		for _, spec := range c.file.Imports {
			start, end := file.Offset(spec.Pos()), file.Offset(spec.End())
			if start < drop.start || drop.end <= start {
				continue
			}
			if len(c.file.Imports) == 1 {
				return name, []offsetEdit{{start, end, `"errors"`}}, true // in its place
			}
			if imp, ok := transpile.ImportOf(spec); ok {
				remove = append(remove, imp)
			}
		}
	}
	if add == nil {
		return name, nil, true
	}
	text, ok := transpile.EditImports(src, remove, add)
	if !ok {
		return "", nil, false
	}
	return name, []offsetEdit{diffSpan(src, text)}, true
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
// ok is false if there is none, or it would not be in a line.
func interpolate(info *types.Info, file *token.File, src []byte, literal string, args []ast.Expr) (text string, ok bool) {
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
		if verb == "" || !strings.HasPrefix(literal, verb) || strings.HasSuffix(verb, "w") || len(args) == 0 {
			return "", false
		}
		arg := ast.Unparen(args[0])
		t := info.TypeOf(arg)
		if _, isTuple := t.(*types.Tuple); t == nil || isTuple {
			return "", false
		}
		value := string(src[file.Offset(arg.Pos()):file.Offset(arg.End())])
		if strings.Contains(value, "\n") {
			return "", false
		}
		b.WriteString("{" + value)
		if !isDefaultVerb(verb, t) {
			b.WriteString(":" + verb[1:])
		}
		b.WriteString("}")
		literal, args = literal[len(verb):], args[1:]
	}
}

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

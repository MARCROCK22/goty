package lsp

import (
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

// A sprintfCall is a call that could be a string with values inside.
type sprintfCall struct {
	call *ast.CallExpr
	name *ast.Ident // of the package
	file *ast.File
}

// findSprintf returns the innermost call of fmt.Sprintf around the code from
// start to end, by its form alone.
func findSprintf(file *ast.File, start, end token.Pos) *sprintfCall {
	var found *sprintfCall
	ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
		if n != file && (end < n.Pos() || n.End() < start) {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok || start < call.Pos() || call.End() < end || len(call.Args) < 2 || call.Ellipsis.IsValid() {
			return true
		}
		around := len(stack) - 1
		for around > 0 && isParen(stack[around]) {
			around--
		}
		switch stack[around].(type) {
		case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt:
			return true // a string is not a statement
		}
		if fun, ok := call.Fun.(*ast.SelectorExpr); ok && fun.Sel.Name == "Sprintf" {
			if name, ok := fun.X.(*ast.Ident); ok {
				found = &sprintfCall{call, name, file}
			}
		}
		return true
	})
	return found
}

func isParen(n ast.Node) bool {
	_, ok := n.(*ast.ParenExpr)
	return ok
}

// convert returns the edits that put a string with values inside in the place of
// the call, or nil if it would not be the same.
func (c *sprintfCall) convert(file *token.File, src []byte, t *transpile.Types) []offsetEdit {
	f, ok := t.Info.Uses[c.call.Fun.(*ast.SelectorExpr).Sel].(*types.Func)
	format, isLit := c.call.Args[0].(*ast.BasicLit)
	if !ok || f.FullName() != "fmt.Sprintf" || !isLit {
		return nil
	}
	start, end := file.Offset(c.call.Pos()), file.Offset(c.call.End())
	text, ok := interpolate(t.Info, file, src, format.Value, c.call.Args[1:])
	if !ok || hasComment(src[start:end]) {
		return nil
	}
	edits := []offsetEdit{{start, end, text}}
	if drop, ok := unusedImport(c.file, c.name, t.Info, file, src); ok {
		edits = []offsetEdit{drop, edits[0]}
	}
	return edits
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

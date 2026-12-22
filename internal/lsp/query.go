package lsp

import (
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// needsArg reports whether diag is about a value without a format in a query of SQL.
func needsArg(diag diagnostic) bool {
	return diag.Code == "InvalidCall" && strings.HasPrefix(diag.Message, "a value in a query needs a format")
}

// valueAt returns the value of a string of file that begins at the position at, and the string.
func valueAt(file *ast.File, at token.Pos) (of *ast.StringExpr, value *ast.StringValue) {
	ast.Inspect(file, func(n ast.Node) bool {
		if s, ok := n.(*ast.StringExpr); ok {
			for _, v := range s.Values {
				if v.X.Pos() == at && v.Rbrace.IsValid() {
					of, value = s, v
				}
			}
		}
		return true
	})
	return of, value
}

// argFormats returns the formats that can make an argument of a value of s, a query of file:
// that of its other arguments, or both, with the one that the file has first.
func argFormats(file *ast.File, s *ast.StringExpr) []string {
	format := func(n ast.Node) string {
		found := ""
		ast.Inspect(n, func(n ast.Node) bool {
			if s, ok := n.(*ast.StringExpr); ok && found == "" {
				for _, v := range s.Values {
					if found == "" && v.IsArg() {
						found = v.Format
					}
				}
			}
			return found == ""
		})
		return found
	}
	for _, v := range s.Values {
		if v.IsArg() {
			return []string{v.Format}
		}
	}
	if format(file) == "$" {
		return []string{"$", "?"}
	}
	return []string{"?", "$"}
}

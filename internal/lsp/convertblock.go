package lsp

import (
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The change of a string of several lines between back quotes, such as
//
//		const help = `usage: tool [flags]
//
//		  -v    say more
//		`
//
// to the same one between """, whose text can have the indentation of the code:
//
//		const help = """
//			usage: tool [flags]
//
//			  -v    say more
//			"""

const blockQuotes = `"""`

// findRawText returns the innermost string between back quotes with line breaks that has the code
// from start to end, but not in one of its values, or nil. It can have values.
func findRawText(root *ast.File, start, end token.Pos) ast.Expr {
	var found ast.Expr
	ast.Inspect(root, func(n ast.Node) bool {
		if n == nil || n != ast.Node(root) && (end < n.Pos() || n.End() < start) {
			return false
		}
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.Field:
			if n.Tag != nil && n.Tag.Pos() <= start && end <= n.Tag.End() {
				return false
			}
		case *ast.BasicLit:
			if n.Pos() <= start && end <= n.End() {
				found = nil
				if n.Kind == token.STRING && n.Value[0] == '`' && strings.Contains(n.Value, "\n") {
					found = n
				}
			}
		case *ast.StringExpr:
			if n.Pos() <= start && end <= n.End() {
				found = nil
				if n.IsRaw() && n.Block == nil && hasLineBreak(n) {
					found = n
				}
				for _, v := range n.Values {
					if v.Lbrace < start && end <= v.Rbrace {
						found = nil
					}
				}
			}
		}
		return true
	})
	return found
}

// hasLineBreak reports whether the text of s, without its values, has several lines.
func hasLineBreak(s *ast.StringExpr) bool {
	for i := range len(s.Values) + 1 {
		if strings.Contains(s.TextBefore(i), "\n") {
			return true
		}
	}
	return false
}

// convertRawText returns the edits that put e, which findRawText returns, between """, or nil if
// the text would not be the same.
func convertRawText(e ast.Expr, src *transpile.Source) []offsetEdit {
	start, end := src.File.Offset(e.Pos()), src.File.Offset(e.End())
	line := src.Src[:start]
	line = line[strings.LastIndexByte(string(line), '\n')+1:]
	indent := string(line[:len(line)-len(strings.TrimLeft(string(line), " \t"))]) + "\t"

	// inText reports whether the offset off of the source is not in a value.
	inText := func(off int) bool {
		s, ok := e.(*ast.StringExpr)
		if !ok {
			return true
		}
		for _, v := range s.Values {
			if src.File.Offset(v.Lbrace) < off && off <= src.File.Offset(v.Rbrace) {
				return false
			}
		}
		return true
	}
	text := string(src.Src[start:end])
	open := strings.IndexByte(text, '`')
	edits := []offsetEdit{{start + open, start + open + 1, blockQuotes + "\n"}}
	add := func(off int) {
		if off == len(text)-1 || text[off] != '\n' {
			edits = append(edits, offsetEdit{start + off, start + off, indent})
		}
	}
	add(open + 1)
	for off := open + 1; off < len(text); off++ {
		if text[off] == '\n' && inText(start+off) {
			add(off + 1)
		}
	}
	edits = append(edits, offsetEdit{end - 1, end, blockQuotes})

	converted, err := parser.ParseExpr(edited(src.Src, edits, start, end))
	if err != nil || !sameText(converted, e) {
		return nil
	}
	return edits
}

// sameText reports whether x and y, strings with the same values, have the same text.
func sameText(x, y ast.Expr) bool {
	switch x := x.(type) {
	case *ast.BasicLit:
		y, ok := y.(*ast.BasicLit)
		if !ok {
			return false
		}
		s, err1 := unquote(sourceOf(x))
		t, err2 := unquote(sourceOf(y))
		return err1 == nil && err2 == nil && s == t
	case *ast.StringExpr:
		y, ok := y.(*ast.StringExpr)
		if !ok || len(x.Values) != len(y.Values) {
			return false
		}
		for i := range len(x.Values) + 1 {
			if x.TextBefore(i) != y.TextBefore(i) {
				return false
			}
		}
		return true
	}
	return false
}

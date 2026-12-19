package transpile

import (
	"go/token"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// Types of C.
//
// What C.x is, only cgo knows. The go command runs it on the files of the
// package that import "C", which have to be Go, and it writes the declarations
// of what they use. The type checker takes them from there.

// CNames returns the uses in file of names of the package C, if the file
// imports it. Like cgo, it takes for granted that nothing else is called C. Those
// that are called are true.
func CNames(file *ast.File) map[*ast.SelectorExpr]bool {
	if file == nil || !importsC(file) {
		return nil
	}
	uses := make(map[*ast.SelectorExpr]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && isCName(sel) {
				uses[sel] = true
			}
		case *ast.SelectorExpr:
			if isCName(n) && !uses[n] {
				uses[n] = false
			}
		}
		return true
	})
	return uses
}

func isCName(sel *ast.SelectorExpr) bool {
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == "C"
}

func importsC(file *ast.File) bool {
	for _, spec := range file.Imports {
		if spec.Path.Value == `"C"` {
			return true
		}
	}
	return false
}

// CgoSketch returns a Go file for cgo, with the imports of the file and one use
// of each name of C. cgo finds the same in it as in the translation of the
// file, which depends on what cgo says, and its errors have the positions of
// the source.
func (f *Source) CgoSketch() *Result {
	start, end := f.skip(), f.importsEnd()
	c := code{{kind: copied, start: start, end: f.File.Offset(end)}}
	c = append(c, gen("\nfunc _() {\n", f.File.Offset(end))...)

	type use struct {
		name   string
		called bool
	}
	seen := make(map[use]bool)
	uses := CNames(f.AST)
	ast.Inspect(f.AST, func(n ast.Node) bool { // in the order of the source
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		called, ok := uses[sel]
		if u := (use{sel.Sel.Name, called}); !ok || seen[u] {
			return true
		} else {
			seen[u] = true
		}
		from, to := f.File.Offset(sel.Pos()), f.File.Offset(sel.End())
		c = append(c, gen("_ = ", from)...)
		c = append(c, piece{kind: copied, start: from, end: to})
		if called {
			c = append(c, gen("()", to)...)
		}
		c = append(c, gen("\n", to)...)
		return true
	})
	c = append(c, gen("}\n", len(f.Src))...)
	return f.render(c, Build)
}

// importsEnd returns the end of the last import declaration, or that of the
// package clause.
func (f *Source) importsEnd() token.Pos {
	end := f.AST.Name.End()
	for _, d := range f.AST.Decls {
		if d, ok := d.(*ast.GenDecl); ok && d.Tok == token.IMPORT {
			end = d.End()
		}
	}
	return end
}

package transpile_test

import (
	"bytes"
	"go/token"
	"os"
	"path/filepath"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestPlaces checks that each name of a variable of a function, and of a variant in a
// pattern, has its place in the translation for the editor. Without one, gopls knows
// nothing about it, and renames the others.
func TestPlaces(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "lower", "*_typed.gty"))
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no input files (%v)", err)
	}
	names := 0
	for _, in := range inputs {
		src, err := os.ReadFile(in)
		if err != nil {
			t.Fatal(err)
		}
		fset := token.NewFileSet()
		f := transpile.Parse(fset, in, src)
		known, _ := typecheck(f, fset)
		res, err := f.Translate(transpile.Editor, known)
		if err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		check := func(id *ast.Ident) {
			from := f.File.Offset(id.Pos())
			if _, _, exact := res.Map.OutRange(from, from+len(id.Name)); !exact {
				line, _, _ := bytes.Cut(src[from-fset.Position(id.Pos()).Column+1:], []byte("\n"))
				t.Errorf("%s: %s has no place in the translation: %s", fset.Position(id.Pos()), id.Name, bytes.TrimSpace(line))
			}
			names++
		}
		args := make(map[*ast.Ident]bool) // the translation does not have the names of arguments
		ast.Inspect(f.AST, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.EnumDecl:
				return false // its translation has the names of the fields
			case *ast.CallExpr:
				for _, name := range n.Names {
					if name != nil {
						args[name.Name] = true
					}
				}
			case *ast.Arm:
				for _, p := range n.Patterns {
					if call, ok := p.(*ast.CallExpr); ok {
						p = call.Fun
					}
					if sel, ok := p.(*ast.SelectorExpr); ok && filepath.Base(in) != "enum_typed.gty" { // where other things have the names of the variants
						check(sel.Sel)
					}
				}
			case *ast.Ident:
				obj := known.Info.ObjectOf(n)
				if v, ok := obj.(*types.Var); ok && !v.IsField() && n.Name != "_" && v.Parent() != nil && v.Parent() != known.Pkg.Scope() && !args[n] {
					check(n)
				}
			}
			return true
		})
	}
	if names < 1000 {
		t.Errorf("only %d names", names)
	}
}

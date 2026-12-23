package transpile_test

import (
	"bytes"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/srcmap"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestPlaces checks that each name that means something has its place in the translation for
// the editor. Without one, gopls knows nothing about it, and renames the others.
func TestPlaces(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "lower", "*.gty"))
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
		args := make(map[*ast.Ident]bool) // the translation does not have the names of arguments
		ast.Inspect(f.AST, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				for _, name := range n.Names {
					if name != nil {
						args[name.Name] = true
					}
				}
			case *ast.Ident:
				obj := known.Info.ObjectOf(n)
				if obj == nil || n.Name == "_" || args[n] {
					break
				}
				names++
				from := f.File.Offset(n.Pos())
				if _, _, exact := res.Map.OutRange(from, from+len(n.Name)); exact {
					break
				}
				// The fields for the data of a variant begin with an upper case letter.
				field := strings.ToUpper(n.Name[:1])
				if _, ok := obj.(*types.Var); ok && slices.ContainsFunc(res.Map.Segments(), func(s srcmap.Segment) bool {
					return s.Src == from && s.SrcLen == 1 && string(res.Go[s.Out:s.Out+s.OutLen]) == field
				}) {
					break
				}
				line, _, _ := bytes.Cut(src[from-fset.Position(n.Pos()).Column+1:], []byte("\n"))
				t.Errorf("%s: %s has no place in the translation: %s", fset.Position(n.Pos()), n.Name, bytes.TrimSpace(line))
			}
			return true
		})
	}
	if names < 10000 {
		t.Errorf("only %d names", names)
	}
}

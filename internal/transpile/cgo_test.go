package transpile_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/testutil"
	"github.com/MARCROCK22/goty/internal/transpile"
)

var aGoty, bGo = testutil.AbsPath("/w/a.gty"), testutil.AbsPath("/w/b.go")

func TestCgoSketch(t *testing.T) {
	src := transpile.Parse(token.NewFileSet(), aGoty, []byte(`package p

import "fmt"

/*
int f(int);
*/
import "C"

type T struct{ p C.point }

func f(ok bool) C.int {
	x := if ok { C.f(1) } else { C.f(C.MAX) }
	fmt.Println(C.f, x.C.y, C.int(x))
	return x
}
`))
	code := src.CgoSketch().Go
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", code, parser.ParseComments)
	if err != nil {
		t.Fatalf("%v\n%s", err, code)
	}
	if doc := f.Decls[1].(*ast.GenDecl).Doc.Text(); doc != "int f(int);\n" {
		t.Errorf("preamble: %q", doc)
	}
	var got []string
	ast.Inspect(f, func(n ast.Node) bool {
		name := ""
		switch n := n.(type) {
		case *ast.CallExpr:
			name = n.Fun.(*ast.SelectorExpr).Sel.Name + "()"
		case *ast.SelectorExpr:
			name = n.Sel.Name
		default:
			return true
		}
		got = append(got, fset.Position(n.Pos()).String()+" "+name)
		return false
	})
	want := []string{
		aGoty + ":10:18 point",
		aGoty + ":12:17 int",
		aGoty + ":13:15 f()",
		aGoty + ":13:35 MAX",
		aGoty + ":14:14 f",
		aGoty + ":14:26 int()",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q\n%s", got, want, code)
	}
}

// TestStub checks that cgo, which reads files with go/parser, finds in a stub
// the errors that the compiler finds. For those, see the scenarios of package
// e2e.
func TestStub(t *testing.T) {
	src := transpile.Parse(token.NewFileSet(), aGoty, []byte(`package p

import "C"

func f(ok bool) {
	a := if ok { 1 } else { "a" }
	b := if ok { 1 } else { "b" }
}
`))
	at := func(file string, line, col int) token.Position {
		return token.Position{Filename: file, Line: line, Column: col}
	}
	stub := src.Stub([]transpile.StubError{{Pos: at(aGoty, 6, 7), Number: 0}, {Pos: at(aGoty, 7, 7), Number: 1}, {Pos: at(bGo, 3, 1), Number: 2}})
	_, err := parser.ParseFile(token.NewFileSet(), "", stub.Go, 0)
	var list scanner.ErrorList
	errors.As(err, &list)
	var got []string
	for _, e := range list {
		got = append(got, e.Error())
	}
	want := []string{
		aGoty + ":6:7: expected ';', found goty_error_0",
		aGoty + ":7:7: expected ';', found goty_error_1",
		bGo + ":3:1: expected ';', found goty_error_2",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q\n%s", got, want, stub.Go)
	}
}

// TestStubImport checks that go finds the error of an import in a stub in its place.
func TestStubImport(t *testing.T) {
	for _, test := range []struct{ imports, want string }{
		{"import $\"os\"", ":2:8: illegal character U+0024 '$'"},
		{"import \"fmt\"; import x $`os\n`", ":2:24: illegal character U+0024 '$'"},
		{"import (\n\t$\"os\"\n)", ":3:2: illegal character U+0024 '$'"},
		{"import if", ":2:8: missing import path"},
	} {
		for _, rest := range []string{"", "\nvar x = if true { 1 } else { 2 }\n"} {
			src := transpile.Parse(token.NewFileSet(), aGoty, []byte("package p\n"+test.imports+rest))
			_, err := parser.ParseFile(token.NewFileSet(), "", src.Stub(nil).Go, parser.ImportsOnly)
			if err == nil || !strings.HasPrefix(err.Error(), aGoty+test.want) {
				t.Errorf("%s: got %v, want %s", test.imports, err, test.want)
			}
		}
	}
}

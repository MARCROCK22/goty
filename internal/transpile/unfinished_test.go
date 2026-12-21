package transpile_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestUnfinished checks that code that somebody has not finished does not hide
// from gopls what comes next, in the translation for the editor.
func TestUnfinished(t *testing.T) {
	const enums = "enum Level { Debug, Info }\n\n"
	for _, src := range []string{
		// Enums.
		"enum E {}",
		"enum E {\n\tA(r)\n\tB\n}",
		"enum E {\n\tA(r, b\n\tB\n}",
		"enum E {\n\tA(r float64\n\tB(\n}",
		"enum E {\n\tA(r float64,\n\tB\n}",
		"enum E {\n\tA(r []\n\tB\n}",
		"enum E {\n\tA(r.)\n\tB = \n}",
		"enum E {\n\tA(r struct {\n}",
		"enum E {\n\tA(",
		"enum E {\n\tA,\n",
		"enum E",

		// Statements, which go before another one.
		"func f(n int) {\n\tx := if n > 0 { } else { 1 }\n\tlast(x)\n}",
		"func f(n int) {\n\tx := if n > 0 { 1 } else {}\n\tlast(x)\n}",
		"func f(n int) {\n\tx := if n > 0 { 1 }\n\tlast(x)\n}",
		"func f(n int) {\n\tx := if { 1 } else { 2 }\n\tlast(x)\n}",
		enums + "func f(l Level) {\n\tx := match l {\n\t\tLevel.Debug => ,\n\t\tLevel.Info => 1,\n\t}\n\tlast(x)\n}",
		enums + "func f(l Level) {\n\tx := match l {\n\t\tLevel.Debug\n\t}\n\tlast(x)\n}",
		enums + "func f(l Level) {\n\tx := match l {}\n\tlast(x)\n}",
		enums + "func f(l Level) {\n\tx := match l {\n\t\tLevel.Debug => {}\n\t\tLevel.Info => {\n\t\t\treturn\n\t\t}\n\t}\n\tlast(x)\n}",
		"func g() (int, error)\n\nfunc f() error {\n\tx := g()? \"a\n\tlast(x)\n\treturn nil\n}",
		"func g() (int, error)\n\nfunc f() error {\n\tx := g()? \"a\\\n\tlast(x)\n\treturn nil\n}",
		"func g() (int, error)\n\nfunc f() error {\n\tx := g()? $\"a {\n\tlast(x)\n\treturn nil\n}",
		"func f(n int) {\n\tx := $\"a {} {n}\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"a {n\n\tlast(x)\n}",
		"func g(f func(int) int) int\n\nfunc f() {\n\tx := g((a) => )\n\tlast(x)\n}",
		"func g(a int, b int = ) int\n\nfunc f() {\n\tx := g(1)\n\tlast(x)\n}",
		"func f(n int) error {\n\terrdefer\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) error {\n\terrdefer n\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) error {\n\terrdefer func() {\n\t}\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) error {\n\terrdefer func() {\n\t\tn.\n\t}()\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) {\n\terrdefer last(n)\n\tlast(n)\n}",
		"func f(n int) error {\n\terrdefer (n)\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) error {\n\terrdefer (() => { n. })()\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) {\n\tx := n in\n\tlast(n)\n}",
		"func f(n int) {\n\tx := n in [\n\tlast(n)\n}",
		"func f(n int) {\n\tx := n in [1, \n\tlast(n)\n}",
		"func f(n int) {\n\tx := n in []\n\tlast(x)\n}",
		"func f(n int) {\n\tx := n in [1, ]\n\tlast(x)\n}",
		"func f(n int, m map[int]bool) {\n\tif n in m {\n\t}\n\tif n in {\n\t}\n\tlast(n)\n}",
		"func f(n int) {\n\tif n in [1 {\n\t}\n\tlast(n)\n}",
		"func f(n int) {\n\tfor n in [1, 2] {\n\t\tn.\n\t}\n\tlast(n)\n}",
		"func f(n int) {\n\tassert\n\tlast(n)\n}",
		"func f(n int) {\n\tassert n == 1\n\tlast(n)\n}",
		"import \"testing\"\n\nfunc f(t *testing.T, n int) {\n\tassert n == 1, \"a\n\tlast(n)\n}",
		"import \"testing\"\n\nfunc f(t *testing.T, n int) {\n\tassert n\n\tlast(n)\n}",
		"import \"testing\"\n\nfunc f(t *testing.T, n int) {\n\tassert $\"a\" == \"a\", n\n\tlast(n)\n}",
		"import \"testing\"\n\n" + enums + "func f(t *testing.T, l Level) {\n\tassert l is\n\tlast(l)\n}",
	} {
		text := "package p\n\n" + src + "\n\n// after has a comment.\nfunc after() {}\n\ntype T int\n\nvar v = 1\n"
		res, _, err := translate("x.gty", []byte(text), transpile.Editor)
		if res == nil {
			t.Errorf("%s:\n%v", src, err)
			continue
		}
		if errors.Is(err, transpile.ErrTypes) {
			t.Errorf("%s: no translation: %v", src, err)
			continue
		}
		file, _ := parser.ParseFile(token.NewFileSet(), "", res.Go, parser.ParseComments|parser.SkipObjectResolution)
		found := make(map[string]bool)
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Name.Name == "after" && n.Doc.Text() == "after has a comment.\n" {
					found["after"] = true
				}
			case *ast.TypeSpec:
				found[n.Name.Name] = true
			case *ast.ValueSpec:
				found[n.Names[0].Name] = true
			case *ast.ExprStmt:
				if call, ok := n.X.(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok {
						found[id.Name] = true
					}
				}
			}
			return true
		})
		want := []string{"after", "T", "v"}
		if strings.Contains(src, "last(") {
			want = append(want, "last")
		}
		for _, name := range want {
			if !found[name] {
				t.Errorf("%s:\ngo/parser does not find %s in the translation:\n%s", src, name, res.Go)
				break
			}
		}
	}
}

// TestTupleArmErrors checks that an arm of a match on several values whose patterns
// have errors does not take every value in the translation for the editor, where the
// arms after it would be unreachable code.
func TestTupleArmErrors(t *testing.T) {
	const enums = "enum Level { Debug, Info }\n\n"
	for _, arms := range []string{
		"(Level.Debug, true, 1) => 1\n\t\t(_, false) => 2\n\t\t_ => 3",
		"(Level.Debug, true) => 1\n\t\tLevel.Info => 2\n\t\t(_, false) => 3\n\t\t_ => 4",
		"(Level.Debug, true) => 1\n\t\t(Level.Info, _, _), (_, true, 2) => 2\n\t\t(_, _) => 3",
		"(Level.Debug, true) => 1\n\t\t(Level.Info, _, _), (_, true) => 2\n\t\t(_, _) => 3",
		"(Level.Debug, true, 1) => 1\n\t\t(x Level, y bool) if y && x == Level.Info => 2\n\t\t(_, _) => 3",
	} {
		src := "package p\n\n" + enums + "func f(l Level, b bool) int {\n\treturn match (l, b) {\n\t\t" + arms + "\n\t}\n}\n"
		res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
		if res == nil {
			t.Errorf("%s:\n%v", arms, err)
			continue
		}
		file := filepath.Join(t.TempDir(), "p.go")
		if err := os.WriteFile(file, res.Go, 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("go", "vet", file).CombinedOutput(); err != nil {
			t.Errorf("%s:\ngo vet: %v\n%s\n%s", arms, err, out, numbered(string(res.Go)))
		}
	}
}

// TestUnfinishedTypes checks that in a match on a value of an interface that is missing
// the arm for any other value, as it is while somebody writes it, the last arm keeps its
// type in the translation for the editor, where gopls reads its variables.
func TestUnfinishedTypes(t *testing.T) {
	for _, match := range []string{
		"match v { (n int) => n, (s string) => len(s) }",
		"match v { (n int) if n > 0 => n, (s string) => len(s) }",
		"match (v, v) { (n int, s string) => n + len(s) }",
		"match v { 1 => 1, (s string) => len(s) }",
		"match v { (n int) => n, (s fmt.Stringer) => len(s.String()) }",
	} {
		src := "package p\n\nimport \"fmt\"\n\nvar _ fmt.Stringer\n\nfunc f(v any) int {\n\treturn " + match + "\n}\n"
		res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
		if res == nil || err == nil || !strings.Contains(err.Error(), "match is not exhaustive: missing ") {
			t.Errorf("%s:\n%v", match, err)
			continue
		}
		file := filepath.Join(t.TempDir(), "p.go")
		if err := os.WriteFile(file, res.Go, 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("go", "vet", file).CombinedOutput(); err != nil {
			t.Errorf("%s:\ngo vet: %v\n%s\n%s", match, err, out, numbered(string(res.Go)))
		}
	}
}

// TestInvalidPatternTypes checks that a variable whose type in a pattern does not exist, as
// while somebody writes it, is still declared in the translation for the editor, with the
// type of the value, where that is not an error nor another interface.
func TestInvalidPatternTypes(t *testing.T) {
	for _, fn := range []string{
		"func f(o Option[int]) int {\n\treturn match o {\n\t\tOption.Some(x Nope) => x + 1\n\t\tOption.None => 0\n\t}\n}",
		"func f(n int) int {\n\treturn match n { (y Nope) if y > 0 => y, _ => 0 }\n}",
		"func f(o Option[int]) bool {\n\treturn o is Option.Some(x Nope) && x > 0\n}",
		"func f(o Option[int], n int) int {\n\treturn match (o, n) { (Option.Some(x Nope), y) => x + y, _ => 0 }\n}",
	} {
		src := "package p\n\nenum Option[T any] { Some(value T), None }\n\n" + fn + "\n"
		res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
		if res == nil || err == nil || !strings.Contains(err.Error(), "undefined: Nope") {
			t.Errorf("%s:\n%v", fn, err)
			continue
		}
		// The type is still there, for the editor: it is the only thing that is wrong.
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "p.go", res.Go, 0)
		if err != nil {
			t.Errorf("%s: %v", fn, err)
			continue
		}
		var errs []string
		conf := types.Config{Error: func(err error) {
			if !strings.Contains(err.Error(), "undefined: Nope") {
				errs = append(errs, err.Error())
			}
		}}
		conf.Check("p", fset, []*ast.File{file}, nil)
		if len(errs) > 0 {
			t.Errorf("%s:\n%s\n%s", fn, strings.Join(errs, "\n"), numbered(string(res.Go)))
		}
	}
}

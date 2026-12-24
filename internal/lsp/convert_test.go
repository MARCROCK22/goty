package lsp

import (
	"errors"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// convertHeader starts the files of the conversion tests.
const convertHeader = `package p

import (
	"fmt"
)

type T struct{ n int; s string }

func (t T) value() {}
func (t *T) pointer() {}

type myErr struct{}

func (*myErr) Error() string { return "" }

func e(...any) error { return nil }
func v(...any) (int, error) { return 0, nil }
func s() (string, error) { return "", nil }
func w() (int, int, error) { return 0, 0, nil }
func m() *myErr { return nil }
func a() ([2]int, error) { return [2]int{}, nil }
func st() (T, error) { return T{}, nil }
func see(...any) {}
func run(func() (int, error)) error { return nil }
func each[R any](func(int) (R, error)) R { panic(0) }

var global int
var globalErr error

func other() { fmt.Println() }

`

// stubs imports some packages of the standard library, or what the tests use of them.
type stubs struct {
	fset *token.FileSet
	pkgs map[string]*types.Package
}

var stubFiles = map[string]string{
	"fmt": `package fmt
func Errorf(format string, a ...any) error { return nil }
func Sprintf(format string, a ...any) string { return "" }
func Printf(format string, a ...any) (int, error) { return 0, nil }
func Fprintf(w any, format string, a ...any) (int, error) { return 0, nil }
func Appendf(b []byte, format string, a ...any) []byte { return b }
func Print(a ...any) (int, error) { return 0, nil }
func Println(a ...any) (int, error) { return 0, nil }
func Fprint(w any, a ...any) (int, error) { return 0, nil }
func Fprintln(w any, a ...any) (int, error) { return 0, nil }
func Append(b []byte, a ...any) []byte { return b }
func Appendln(b []byte, a ...any) []byte { return b }
`,
	"errors": `package errors
func New(text string) error { return nil }
`,
	"log": `package log
type Logger struct{}
func (l *Logger) Printf(format string, v ...any) {}
func (l *Logger) Print(v ...any) {}
func Printf(format string, v ...any) {}
func Print(v ...any) {}
func Fatalf(format string, v ...any) {}
func Fatal(v ...any) {}
func Panicf(format string, v ...any) {}
func Panic(v ...any) {}
`,
	"testing": `package testing
type common struct{}
func (c *common) Errorf(format string, args ...any) {}
func (c *common) Error(args ...any) {}
func (c *common) Logf(format string, args ...any) {}
func (c *common) Log(args ...any) {}
func (c *common) Fatalf(format string, args ...any) {}
func (c *common) Fatal(args ...any) {}
type T struct{ common }
type TB interface {
	Skipf(format string, args ...any)
	Skip(args ...any)
}
`,
}

func (i stubs) Import(path string) (*types.Package, error) {
	if pkg := i.pkgs[path]; pkg != nil {
		return pkg, nil
	}
	if stubFiles[path] == "" {
		return nil, errors.New("no package " + path)
	}
	f, err := parser.ParseFile(i.fset, path+".go", stubFiles[path], 0)
	if err != nil {
		return nil, err
	}
	pkg, err := new(types.Config).Check(path, i.fset, []*ast.File{f}, nil)
	i.pkgs[path] = pkg
	return pkg, err
}

func checkSource(src string) (*transpile.Source, *transpile.Types, error) {
	fset := token.NewFileSet()
	f := transpile.Parse(fset, "p.gty", []byte(src))
	if f.Err != nil {
		return nil, nil, f.Err
	}
	info := &types.Info{
		Types:      make(map[ast.Expr]types.TypeAndValue),
		Defs:       make(map[*ast.Ident]types.Object),
		Uses:       make(map[*ast.Ident]types.Object),
		Implicits:  make(map[ast.Node]types.Object),
		Scopes:     make(map[ast.Node]*types.Scope),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
		Instances:  make(map[*ast.Ident]types.Instance),
		Lambdas:    make(map[*ast.LambdaExpr]*types.Signature),
		Matches:    make(map[*ast.MatchExpr]bool),
		GoFors:     make(map[*ast.GoForExpr]*types.GoFor),
	}
	var errs []error
	conf := types.Config{Importer: stubs{fset, map[string]*types.Package{}}, Error: func(err error) { errs = append(errs, err) }}
	pkg, _ := conf.Check("p", fset, []*ast.File{f.AST}, info)
	return f, &transpile.Types{Pkg: pkg, Info: info}, errors.Join(errs...)
}

// convertAt converts the error check at the first "|" in src, which it removes.
// It returns "" if it cannot.
func convertAt(t *testing.T, src string) string {
	t.Helper()
	return editAt(t, src, func(f *transpile.Source, at token.Pos, info *transpile.Types) []offsetEdit {
		if c := findErrorCheck(f.AST, at, at); c != nil {
			return c.convert(f.File, f.Src, info)
		}
		return nil
	})
}

// convertString is like convertAt, for a call with a format.
func convertString(t *testing.T, src string) string {
	t.Helper()
	return editAt(t, src, func(f *transpile.Source, at token.Pos, info *transpile.Types) []offsetEdit {
		if c := findFormatCall(f.AST, at, at); c != nil {
			return c.convert(f.File, f.Src, info)
		}
		return nil
	})
}

// editAt returns src, without its first "|", after the edits that convert returns
// for that position, or "" if there are none.
func editAt(t *testing.T, src string, convert func(f *transpile.Source, at token.Pos, info *transpile.Types) []offsetEdit) string {
	t.Helper()
	at := strings.Index(src, "|")
	src = strings.Replace(src, "|", "", 1)
	f, info, err := checkSource(src)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	edits := convert(f, f.File.Pos(at), info)
	if edits == nil {
		return ""
	}
	out := src
	for i, e := range slices.Backward(edits) {
		if e.end > len(src) || e.start > e.end || i > 0 && edits[i-1].end > e.start {
			t.Fatalf("bad edits: %v", edits)
		}
		out = out[:e.start] + e.text + out[e.end:]
	}
	formatted, err := format.Source([]byte(out))
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if _, _, err := checkSource(out); err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	return string(formatted)
}

// TestConvert checks the conversion of error checks to a "?". The cursor is at
// the "|".
func TestConvert(t *testing.T) {
	const same = "" // not converted
	tests := []struct{ name, src, want string }{
		{"one result", `func f() error { x, err := v(); if| err != nil { return err }; see(x); return nil }`,
			`func f() error { x := v()?; see(x); return nil }`},
		{"in the call", `func f() error { x, err := v(1, |2); if err != nil { return err }; see(x); return nil }`,
			`func f() error { x := v(1, 2)?; see(x); return nil }`},
		{"in the return", `func f() error { x, err := v(); if err != nil { return |err }; see(x); return nil }`,
			`func f() error { x := v()?; see(x); return nil }`},
		{"outside", `func f() error { x, err := v(); if err != nil { return err }; see(|x); return nil }`, same},
		{"several results", `func f() error { x, y, err := w(); if| err != nil { return err }; see(x, y); return nil }`,
			`func f() error { x, y := w()?; see(x, y); return nil }`},
		{"a blank result", `func f() error { x, _, err := w(); if| err != nil { return err }; see(x); return nil }`,
			`func f() error { x, _ := w()?; see(x); return nil }`},
		{"blank results", `func f() error { _, _, err := w(); if| err != nil { return err }; return nil }`,
			`func f() error { w()?; return nil }`},
		{"no results", `func f() error { err := e(); if| err != nil { return err }; return nil }`,
			`func f() error { e()?; return nil }`},
		{"init", `func f() error { if| err := e(); err != nil { return err }; return nil }`,
			`func f() error { e()?; return nil }`},
		{"init, blank", `func f() error { if| _, err := v(); err != nil { return err }; return nil }`,
			`func f() error { v()?; return nil }`},
		{"init, with a variable", `func f() error { if| x, err := v(); err != nil { return err } else { see(x) }; return nil }`, same},
		{"init that assigns", `func f() error { x, err := v(); see(err); if| x, err = v(x); err != nil { return err }; see(x); return nil }`,
			`func f() error { x, err := v(); see(err); x = v(x)?; see(x); return nil }`},
		{"parentheses", `func f() error { x, err := (v()); if| err != nil { return (err) }; see(x); return nil }`,
			`func f() error { x := (v())?; see(x); return nil }`},

		// The form.
		{"else", `func f() error { err := e(); if| err != nil { return err } else { see() }; return nil }`, same},
		{"more statements", `func f() error { err := e(); if| err != nil { see(); return err }; return nil }`, same},
		{"another condition", `func f() error { err := e(); if| err == nil { return err }; return nil }`, same},
		{"two conditions", `func f(b bool) error { err := e(); if| err != nil && b { return err }; return nil }`, same},
		{"another variable", `func f(x error) error { err := e(); if| x != nil { return err }; return err }`, same},
		{"another error", `func f(x error) error { err := e(); if| err != nil { return x }; return nil }`,
			`func f(x error) error { e()? _ => x; return nil }`},
		{"no call", `func f(x error) error { err := x; if| err != nil { return err }; return nil }`,
			`func f(x error) error { err := x; err?; return nil }`},
		{"a conversion", `func f(x error) error { err := error(x); if| err != nil { return err }; return nil }`,
			`func f(x error) error { err := error(x); err?; return nil }`},
		{"another type of error", `func f() error { err := m(); if| err != nil { return err }; return nil }`, same},
		{"no error result", `func f() any { err := e(); if| err != nil { return err }; return nil }`, same},
		{"a statement between", `func f() error { err := e(); see(); if| err != nil { return err }; return nil }`,
			`func f() error { err := e(); see(); err?; return nil }`},

		// The other results.
		{"zeros", `func f() (int, string, bool, *T, T, [2]int, []int, error) { err := e(); if| err != nil { return 0, "", false, nil, T{}, [2]int{}, nil, err }; return 1, "", true, nil, T{}, [2]int{}, nil, nil }`,
			`func f() (int, string, bool, *T, T, [2]int, []int, error) { e()?; return 1, "", true, nil, T{}, [2]int{}, nil, nil }`},
		{"new", `func f[P any]() (P, error) { err := e(); if| err != nil { return *new(P), err }; return *new(P), nil }`,
			`func f[P any]() (P, error) { e()?; return *new(P), nil }`},
		{"not zero", `func f() (int, error) { err := e(); if| err != nil { return 1, err }; return 1, nil }`, same},
		{"not a zero string", `func f() (string, error) { err := e(); if| err != nil { return "0", err }; return "", nil }`, same},
		{"not a zero struct", `func f() (T, error) { err := e(); if| err != nil { return T{n: 1}, err }; return T{}, nil }`, same},
		{"an empty slice", `func f() ([]int, error) { err := e(); if| err != nil { return []int{}, err }; return nil, nil }`, same},
		{"0 in an interface", `func f() (any, error) { err := e(); if| err != nil { return 0, err }; return nil, nil }`, same},
		{"a struct in an interface", `func f() (any, error) { err := e(); if| err != nil { return T{}, err }; return nil, nil }`, same},
		{"a variable", `func f() (int, error) { x, err := v(); if| err != nil { return x, err }; return x, nil }`, same},
		{"a call", `func f() (int, error) { err := e(); if| err != nil { return v() }; return 1, err }`, same},

		// The context.
		{"context", `func f() error { err := e(); if| err != nil { return fmt.Errorf("doing it: %w", err) }; return nil }`,
			`func f() error { e()? "doing it"; return nil }`},
		{"a context between three quotes", "func f() error { err := e(); if| err != nil { return fmt.Errorf(\"\"\"\n\t\ta \"b\"\n\t\t  c: %w\"\"\", err) }; return nil }",
			"func f() error { e()? \"\"\"\n\t\ta \"b\"\n\t\t  c\"\"\"; return nil }"},
		{"a context between three quotes, with values", "func f(s string) error { err := e(); if| err != nil { return fmt.Errorf(\"\"\"\n\t\ta {b}\n\t\t  %s: %w\"\"\", s, err) }; return nil }",
			"func f(s string) error { e()? $\"\"\"\n\t\ta {{b}}\n\t\t  {s}\"\"\"; return nil }"},
		{"a context between three quotes that is alone in its line", "func f() error { err := e(); if| err != nil { return fmt.Errorf(\"\"\"\n\t\ta\n\t\t  : %w\"\"\", err) }; return nil }",
			"func f() error { e()? \"a\\n  \"; return nil }"},
		{"raw context", "func f() error { err := e(); if| err != nil { return fmt.Errorf(`a \"b\": %w`, err) }; return nil }",
			"func f() error { e()? `a \"b\"`; return nil }"},
		{"context with %%", `func f() error { err := e(); if| err != nil { return fmt.Errorf("100%%: %w", err) }; return nil }`,
			`func f() error { e()? "100%"; return nil }`},
		{"context with arguments", `func f(p string, n int) error { err := e(); if| err != nil { return fmt.Errorf("%s:\t%d: %w", p, n+1, err) }; return nil }`,
			`func f(p string, n int) error { e()? $"{p}:\t{n+1}"; return nil }`},
		{"a string", `func f(p string) error { err := e(); if| err != nil { return fmt.Errorf("%s: %w", p, err) }; return nil }`,
			`func f(p string) error { e()? p; return nil }`},
		{"a number", `func f(p int) error { err := e(); if| err != nil { return fmt.Errorf("%s: %w", p, err) }; return nil }`,
			`func f(p int) error { e()? $"{p:s}"; return nil }`},
		{"a string in lines", "func f(p string) error { err := e(); if| err != nil { return fmt.Errorf(\"%q: %w\", p +\n p, err) }; return nil }",
			"func f(p string) error { e()? fmt.Sprintf(\"%q\", p +\n p); return nil }"},
		{"a string with values", `func f(p int) error { err := e(); if| err != nil { return fmt.Errorf("%s: %w", $"{p}", err) }; return nil }`,
			`func f(p int) error { e()? $"{p}"; return nil }`},
		{"a string in parentheses", `func f(p string) error { err := e(); if| err != nil { return fmt.Errorf("%s: %w", (p), err) }; return nil }`,
			`func f(p string) error { e()? $"{p}"; return nil }`},
		{"no separator", `func f() error { err := e(); if| err != nil { return fmt.Errorf("doing it %w", err) }; return nil }`,
			`func f() error { e()? err => fmt.Errorf("doing it %w", err); return nil }`},
		{"%v", `func f() error { err := e(); if| err != nil { return fmt.Errorf("doing it: %v", err) }; return nil }`,
			`func f() error { e()? err => fmt.Errorf("doing it: %v", err); return nil }`},
		{"two errors", `func f(x error) error { err := e(); if| err != nil { return fmt.Errorf("%w: %w", x, err) }; return nil }`,
			`func f(x error) error { e()? err => fmt.Errorf("%w: %w", x, err); return nil }`},
		{"the error twice", `func f() error { err := e(); if| err != nil { return fmt.Errorf("%v: %w", err, err) }; return nil }`,
			`func f() error { e()? err => fmt.Errorf("%v: %w", err, err); return nil }`},
		{"arguments without verbs", `func f() error { err := e(); if| err != nil { return fmt.Errorf("a: %w", 1, err) }; return nil }`,
			`func f() error { e()? err => fmt.Errorf("a: %w", 1, err); return nil }`},
		{"an argument for two verbs", `func f() error { err := e(); if| err != nil { return fmt.Errorf("%d %d: %w", 1, err) }; return nil }`,
			`func f() error { e()? err => fmt.Errorf("%d %d: %w", 1, err); return nil }`},
		{"a width in an argument", `func f() error { err := e(); if| err != nil { return fmt.Errorf("%*d: %w", 1, 2, err) }; return nil }`,
			`func f() error { e()? err => fmt.Errorf("%*d: %w", 1, 2, err); return nil }`},
		{"verbs without arguments", `func f() error { err := e(); if| err != nil { return fmt.Errorf("%d: %w", err) }; return nil }`,
			`func f() error { e()? err => fmt.Errorf("%d: %w", err); return nil }`},
		{"a result of the call", `func f() error { x, err := v(); if| err != nil { return fmt.Errorf("%d: %w", x, err) }; return nil }`,
			`func f() error { x, err := v(); err? $"{x}"; return nil }`},
		{"an old value", `func f(x int) error { x, err := v(); if| err != nil { return fmt.Errorf("%d: %w", x, err) }; return nil }`,
			`func f(x int) error { x, err := v(); err? $"{x}"; return nil }`},
		{"a format that is not a literal", `func f(x string) error { err := e(); if| err != nil { return fmt.Errorf(x+": %w", err) }; return nil }`,
			`func f(x string) error { e()? err => fmt.Errorf(x+": %w", err); return nil }`},
		{"another function", `func f() error { wrap := func(error) error { return nil }; err := e(); if| err != nil { return wrap(err) }; return nil }`,
			`func f() error { wrap := func(error) error { return nil }; e()? err => wrap(err); return nil }`},

		// Other uses of the error.
		{"declared again", `func f() error { x, err := v(); if| err != nil { return err }; y, err := v(x); if err != nil { return err }; see(y); return nil }`,
			`func f() error { x := v()?; y, err := v(x); if err != nil { return err }; see(y); return nil }`},
		{"declared before", `func f() error { x, err := v(); if err != nil { return err }; y, err := v(x); if| err != nil { return err }; see(y); return nil }`,
			`func f() error { x, err := v(); if err != nil { return err }; y := v(x)?; see(y); return nil }`},
		{"assigned again", `func f() error { x, err := v(); if| err != nil { return err }; err = e(x); return err }`,
			`func f() error { x, err := v(); err?; err = e(x); return err }`},
		{"the second one", `func f() error { err := e(); if err != nil { return err }; err = e(1); if| err != nil { return err }; return nil }`,
			`func f() error { err := e(); if err != nil { return err }; e(1)?; return nil }`},
		{"used later", `func f() error { err := e(); if| err != nil { return err }; return err }`,
			`func f() error { err := e(); err?; return err }`},
		{"used by the next declaration", `func f() error { err := e(); if| err != nil { return err }; x, err := v(err); see(x); return err }`,
			`func f() error { err := e(); err?; x, err := v(err); see(x); return err }`},
		{"declared again with another type", `func f() error { err := e(); if| err != nil { return err }; { x, err := 1, m(); see(x, err) }; return nil }`,
			`func f() error { e()?; { x, err := 1, m(); see(x, err) }; return nil }`},
		{"assigned with another type", `func f() error { err := e(); if| err != nil { return err }; x, err := 1, m(); see(x); return err }`,
			`func f() error { err := e(); err?; x, err := 1, m(); see(x); return err }`},
		{"declared again and not used", `func f() error { err := e(); if| err != nil { return err }; x, err := v(); see(x); return nil }`,
			`func f() error { err := e(); err?; x, err := v(); see(x); return nil }`},
		{"the only use", `func f() error { var err error; err = e(); if| err != nil { return err }; return nil }`,
			`func f() error { var err error; err = e(); err?; return nil }`},
		{"another use", `func f() error { var err error; see(err); err = e(); if| err != nil { return err }; return nil }`,
			`func f() error { var err error; see(err); e()?; return nil }`},
		{"a parameter", `func f(err error) error { err = e(); if| err != nil { return err }; return nil }`,
			`func f(err error) error { e()?; return nil }`},
		{"global", `func f() error { globalErr = e(); if| globalErr != nil { return globalErr }; return nil }`,
			`func f() error { globalErr = e(); globalErr?; return nil }`},
		{"another function's", `func f() error { var err error; g := func() error { err = e(); if| err != nil { return err }; return nil }; see(g); return err }`,
			`func f() error { var err error; g := func() error { err = e(); err?; return nil }; see(g); return err }`},
		{"in a closure", `func f() { see(func() (int, error) { x, err := v(); if| err != nil { return 0, err }; return x, nil }) }`,
			`func f() { see(func() (int, error) { x := v()?; return x, nil }) }`},
		{"a closure before", `func f() error { var err error; defer func() { see(err) }(); err = e(); if| err != nil { return err }; return nil }`,
			`func f() error { var err error; defer func() { see(err) }(); err = e(); err?; return nil }`},
		{"a pointer before", `func f() error { var err error; defer see(&err); err = e(); if| err != nil { return err }; return nil }`,
			`func f() error { var err error; defer see(&err); err = e(); err?; return nil }`},
		{"a closure after it is set", `func f() error { var err error; err = e(); if| err != nil { return err }; err = e(1); see(func() { see(err) }); return nil }`,
			`func f() error { var err error; e()?; err = e(1); see(func() { see(err) }); return nil }`},

		// Named results.
		{"a named result", `func f() (x int, err error) { x, err = v(); if| err != nil { return 0, err }; return x, nil }`,
			`func f() (x int, err error) { x = v()?; return x, nil }`},
		{"a named result and a bare return", `func f() (x int, err error) { x, err = v(); if| err != nil { return 0, err }; return }`,
			`func f() (x int, err error) { x, err = v(); err?; return }`},
		{"set before a bare return", `func f() (x int, err error) { x, err = v(); if| err != nil { return 0, err }; err = e(); return }`,
			`func f() (x int, err error) { x = v()?; err = e(); return }`},
		{"a bare return before", `func f(b bool) (err error) { if b { return }; err = e(); if| err != nil { return err }; return nil }`,
			`func f(b bool) (err error) { if b { return }; e()?; return nil }`},
		{"recover", `func f() (err error) { defer func() { recover() }(); err = e(); if| err != nil { return err }; return nil }`,
			`func f() (err error) { defer func() { recover() }(); err = e(); err?; return nil }`},

		// Loops and jumps.
		{"in a loop", `func f() error { for { x, err := v(); if| err != nil { return err }; see(x) } }`,
			`func f() error { for { x := v()?; see(x) } }`},
		{"a variable of outside the loop", `func f() error { var err error; for { see(err); err = e(); if| err != nil { return err } } }`,
			"func f() error {\n\tvar err error\n\tfor {\n\t\tsee(err)\n\t\terr = e()\n\t\terr?\n\t}\n}"},
		{"used before the loop", `func f() error { var err error; see(err); for { err = e(); if| err != nil { return err } } }`,
			`func f() error { var err error; see(err); for { e()? } }`},
		{"used after the loop", `func f() error { var err error; for range 3 { err = e(); if| err != nil { return err } }; return err }`,
			"func f() error {\n\tvar err error\n\tfor range 3 {\n\t\terr = e()\n\t\terr?\n\t}\n\treturn err\n}"},
		{"a deferred function in the loop", `func f() error { var err error; for { err = e(); if| err != nil { return err }; err = e(1); defer func() { see(err) }() } }`,
			"func f() error {\n\tvar err error\n\tfor {\n\t\terr = e()\n\t\terr?\n\t\terr = e(1)\n\t\tdefer func() { see(err) }()\n\t}\n}"},
		{"goto", `func f() error { var err error; again: see(err); err = e(); if| err != nil { return err }; if global > 0 { goto again }; return nil }`,
			"func f() error {\n\tvar err error\nagain:\n\tsee(err)\n\terr = e()\n\terr?\n\tif global > 0 {\n\t\tgoto again\n\t}\n\treturn nil\n}"},
		{"in a case", `func f(n int) error { switch n { case 1: err := e(); if| err != nil { return err }; see(); }; return nil }`,
			`func f(n int) error { switch n { case 1: e()?; see(); }; return nil }`},

		// Variables that keep their value.
		{"a field", `func f(t *T) error { var err error; t.n, err = v(); if| err != nil { return err }; return err }`,
			`func f(t *T) error { var err error; t.n, err = v(); err?; return err }`},
		{"a global", `func f() error { _, err := v(); see(err); global, err = v(); if| err != nil { return err }; return nil }`,
			`func f() error { _, err := v(); see(err); global, err = v(); err?; return nil }`},
		{"a variable", `func f() error { var x int; x, err := v(); if| err != nil { return err }; see(x); return nil }`,
			`func f() error { var x int; x = v()?; see(x); return nil }`},
		{"a variable of a closure", `func f() error { var x int; defer func() { see(x) }(); x, err := v(); if| err != nil { return err }; return nil }`,
			`func f() error { var x int; defer func() { see(x) }(); x, err := v(); err?; return nil }`},
		{"a variable with a pointer", `func f() error { var x int; defer see(&x); x, err := v(); if| err != nil { return err }; return nil }`,
			`func f() error { var x int; defer see(&x); x, err := v(); err?; return nil }`},
		{"a slice of an array", `func f() error { var x [2]int; defer see(x[:]); x, err := a(); if| err != nil { return err }; return nil }`,
			`func f() error { var x [2]int; defer see(x[:]); x, err := a(); err?; return nil }`},
		{"a method with a pointer", `func f() error { var x T; defer x.pointer(); x, err := st(); if| err != nil { return err }; return nil }`,
			`func f() error { var x T; defer x.pointer(); x, err := st(); err?; return nil }`},
		{"a method with the value", `func f() error { var x T; defer x.value(); x, err := st(); if| err != nil { return err }; return nil }`,
			`func f() error { var x T; defer x.value(); x = st()?; return nil }`},

		// Lambdas.
		{"in a lambda", `func f() { run(() => { x, err := v(); if| err != nil { return 0, err }; return x, nil }) }`,
			`func f() { run(() => { x := v()?; return x, nil }) }`},
		{"in a lambda that gives a type argument", `func f() { each(n => { x, err := v(n); if| err != nil { return "", err }; return fmt.Sprintf("%d", x), nil }) }`,
			`func f() { each(n => { x := v(n)?; return fmt.Sprintf("%d", x), nil }) }`},
		{"in a lambda with results", `func f() { g := () (int, error) => { x, err := v(); if| err != nil { return 0, err }; return x, nil }; see(g) }`,
			`func f() { g := () (int, error) => { x := v()?; return x, nil }; see(g) }`},
		{"in a lambda with results and another type", `func f() { var g func() any = () any => { err := e(); if| err != nil { return err }; return nil }; see(g) }`, same},
		{"in a lambda without a type", `func f() { g := () => { x, err := v(); if| err != nil { return 0, err }; return x, error(nil) }; see(g) }`, same},
		{"in a lambda without an error", `func f() { var g func() any = () => { err := e(); if| err != nil { return err }; return nil }; see(g) }`, same},
		{"another function's, in a lambda", `func f() error { var err error; g := () => { err = e(); if| err != nil { return err }; return nil }; see(g); return err }`, same},
		{"a lambda before", `func f() error { var err error; defer () => { see(err) }(); err = e(); if| err != nil { return err }; return nil }`,
			`func f() error { var err error; defer () => { see(err) }(); err = e(); err?; return nil }`},
		{"a variable of a lambda", `func f() error { var x int; defer (() => see(x))(); x, err := v(); if| err != nil { return err }; return nil }`,
			`func f() error { var x int; defer (() => see(x))(); x, err := v(); err?; return nil }`},

		// The blocks of match.
		{"in the body of go for", `func f(ns []int) ([]int, error) { return go for _, n := range ns { x, err := v(n); if| err != nil { return 0, err }; return x } }`,
			`func f(ns []int) ([]int, error) { return go for _, n := range ns { x := v(n)?; return x } }`},
		{"in the body of go for, without a value", `func f(ns []int) ([]int, error) { return go for _, n := range ns { x, err := v(n); if| err != nil { return fmt.Errorf("n %d: %w", n, err) }; return x } }`,
			`func f(ns []int) ([]int, error) { return go for _, n := range ns { x := v(n)? $"n {n}"; return x } }`},
		{"in the body of go for that has no value", `func f(ns []int) error { go for _, n := range ns { if| err := e(); err != nil { return err }; see(n) }?; return nil }`,
			`func f(ns []int) error { go for _, n := range ns { e()?; see(n) }?; return nil }`},
		{"in the body of go for, with another value", `func f(ns []int) ([]int, error) { return go for _, n := range ns { x, err := v(n); if| err != nil { return 1, err }; return x } }`, same},
		{"in the body of go for, with the only value", `func f(ns []int) ([]int, error) { return go for _, n := range ns { x, err := v(n); if| err != nil { return 0, err }; see(x); return e() } }`, same},
		{"in the body of go for, with what gives the type", `func f(ns []int) ([]float64, error) { return go for _, n := range ns { x, err := v(n); if| err != nil { return 0.0, err }; see(x); return 1 } }`, same},
		{"in the body of go for in another function", `func f(ns []int) []func() error { return go for _, n := range ns { () => { x, err := v(n); if| err != nil { return err }; see(x); return nil } } }`, same},
		{"in a match", `func f(n int) error { match n { 1 => { err := e(); if| err != nil { return err }; see() }, _ => {} }; return nil }`,
			`func f(n int) error { match n { 1 => { e()?; see() }, _ => {} }; return nil }`},
		{"in a match with a value", `func f(n int) error { return match n { 1 => { err := e(); if| err != nil { return err }; return nil }, _ => nil } }`, same},
		{"in a match in one with a value", `func f(n int) error { return match n { 1 => { match n { _ => { err := e(); if| err != nil { return err } } }; return nil }, _ => nil } }`, same},
		{"in a match with a value in another", `func f(n int) error { match n { 1 => { x := match n { _ => { err := e(); if| err != nil { return err }; return nil } }; see(x) }, _ => {} }; return nil }`, same},
		{"in a closure in a match with a value", `func f(n int) error { return match n { 1 => { return func() error { err := e(); if| err != nil { return err }; return nil }() }, _ => nil } }`,
			`func f(n int) error { return match n { 1 => { return func() error { e()?; return nil }() }, _ => nil } }`},

		// Errors that no call returns there.
		{"a parameter", `func f(x error) (int, error) { if| x != nil { return 0, x }; return 1, nil }`,
			`func f(x error) (int, error) { x?; return 1, nil }`},
		{"a parameter and a context", `func f(x error) error { if| x != nil { return fmt.Errorf("reading: %w", x) }; return nil }`,
			`func f(x error) error { x? "reading"; return nil }`},
		{"a parameter and a function", `func f(x error) error { if| x != nil { return e(1, x) }; return nil }`,
			`func f(x error) error { x? x => e(1, x); return nil }`},
		{"a parameter and another error", `func f(x error) error { if| x != nil { return e() }; return nil }`, same},
		{"a parameter that is no error", `func f(x *myErr) error { if| x != nil { return x }; return nil }`, same},
		{"a parameter and another value", `func f(x error) (int, error) { if| x != nil { return 1, x }; return 1, nil }`, same},
		{"a parameter and an else", `func f(x error) error { if| x != nil { return x } else { see() }; return nil }`, same},
		{"a parameter in a value", `func f(x error) error { return match x { _ => { if| x != nil { return x }; return nil } } }`, same},
		{"a parameter and a comment", "func f(x error) error {\n\tif| x != nil { // c\n\t\treturn x\n\t}\n\treturn nil\n}", same},
		{"a field with an error", `func f(x struct{ y struct{ err error } }) error { if| x.y.err != nil { return x.y.err }; return nil }`,
			`func f(x struct{ y struct{ err error } }) error { x.y.err?; return nil }`},
		{"another field with an error", `func f(x struct{ a, b error }) error { if| x.a != nil { return x.b }; return nil }`, same},
		{"a field and a context", `func f(x struct{ a error }) error { if| x.a != nil { return fmt.Errorf("a: %w", x.a) }; return nil }`, same},
		{"from a channel", `func f(c chan error) error { if| err := <-c; err != nil { return err }; return nil }`,
			`func f(c chan error) error { (<-c)?; return nil }`},
		{"from a channel, in two statements", `func f(c chan error) error { err := <-c; if| err != nil { return fmt.Errorf("c: %w", err) }; return nil }`,
			`func f(c chan error) error { (<-c)? "c"; return nil }`},
		{"from a channel, in parentheses", `func f(c chan error) error { err := (<-c); if| err != nil { return err }; return nil }`,
			`func f(c chan error) error { (<-c)?; return nil }`},
		{"from a channel, used later", `func f(c chan error) error { err := <-c; if| err != nil { return err }; return err }`,
			`func f(c chan error) error { err := <-c; err?; return err }`},
		{"from a channel, with a comment", "func f(c chan error) error {\n\tif| err := <-c; err != nil { return err } // why\n\treturn nil\n}",
			"func f(c chan error) error {\n\t(<-c)? // why\n\treturn nil\n}"},
		{"from a channel with ok", `func f(c chan error) error { err, ok := <-c; if| err != nil { return err }; see(ok); return nil }`,
			`func f(c chan error) error { err, ok := <-c; err?; see(ok); return nil }`},
		{"from a map", `func f(m map[string]error) error { if| err := m["a"]; err != nil { return err }; return nil }`,
			`func f(m map[string]error) error { m["a"]?; return nil }`},
		{"from a map with ok", `func f(m map[error]error) error { _, err := m[nil]; if| err { return nil }; return nil }`, same},
		{"from an interface", `func f(x any) error { if| err := x.(error); err != nil { return err }; return nil }`,
			`func f(x any) error { x.(error)?; return nil }`},
		{"from a list of another type", `func f(x []*myErr) error { if| err := x[0]; err != nil { return err }; return nil }`, same},

		// Comments.
		{"comment after the call", "func f() error {\n\terr := e() // c\n\tif| err != nil {\n\t\treturn err\n\t}\n\t// d\n\treturn nil\n}",
			"func f() error {\n\te()? // c\n\t// d\n\treturn nil\n}"},
		{"comment and context", "func f() error {\n\terr := e() // c\n\tif| err != nil {\n\t\treturn fmt.Errorf(\"x: %w\", err)\n\t}\n\treturn nil\n}",
			"func f() error {\n\te()? \"x\" // c\n\treturn nil\n}"},
		{"comment before the check", "func f() error {\n\terr := e()\n\t// c\n\tif| err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}",
			"func f() error {\n\terr := e()\n\t// c\n\terr?\n\treturn nil\n}"},
		{"comment in the check", "func f() error {\n\terr := e()\n\tif| err != nil { // c\n\t\treturn err\n\t}\n\treturn nil\n}", same},
		{"comment in the assignment", "func f() error {\n\terr /* c */ := e()\n\tif| err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}",
			"func f() error {\n\terr /* c */ := e()\n\terr?\n\treturn nil\n}"},
		{"comment in the call", "func f() error {\n\terr := e( /* c */ )\n\tif| err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}",
			"func f() error {\n\te( /* c */ )?\n\treturn nil\n}"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := convertAt(t, convertHeader+test.src+"\n")
			want := ""
			if test.want != "" {
				formatted, err := format.Source([]byte(convertHeader + test.want + "\n"))
				if err != nil {
					t.Fatal(err)
				}
				want = string(formatted)
			}
			// Semicolons and lines are not what this test is about.
			if squeeze(got) != squeeze(want) {
				t.Errorf("got\n%s\nwant\n%s", strings.TrimPrefix(got, "package p"), test.want)
			}
		})
	}
}

// enumHeader is what the tests of errors that are enums have after convertHeader.
const enumHeader = `
enum Bad error { Closed = "closed"; Busy = "busy" }
enum Other error { Lost = "lost"; Any(err error) = $"any: {err:w}"; From(err Bad) = $"from: {err:w}" }
enum Gen[T any] error { None = "none"; Of(value T) = $"{value}" }
type wrong struct{ error }

func ee(...any) Bad { return nil }
func ev(...any) (int, Bad) { return 0, nil }
func toBad(error) Bad { return nil }
func again(Bad) Bad { return nil }
func nameOf[T error](T) Bad { return nil }
func gv() (int, Gen[int]) { return 0, nil }
func give[T any](T, func() (int, Gen[T])) {}

`

// TestConvertEnum is like TestConvert, for the functions whose last result is an enum of errors.
func TestConvertEnum(t *testing.T) {
	const same = "" // not converted
	for _, test := range []struct{ name, src, want string }{
		{"as an error", `func f() error { x, err := ev(); if| err != nil { return err }; see(x); return nil }`,
			`func f() error { x := ev()?; see(x); return nil }`},
		{"as an error, with a context", `func f() error { if| err := ee(); err != nil { return fmt.Errorf("a: %w", err) }; return nil }`,
			`func f() error { ee()? "a"; return nil }`},
		{"as an error, in a variable of type error", `func f() error { var err error; err = ee(); if| err != nil { return err }; return nil }`,
			`func f() error { var err error; err = ee(); err?; return nil }`},
		{"as the enum", `func f() (int, Bad) { x, err := ev(); if| err != nil { return 0, err }; return x, nil }`,
			`func f() (int, Bad) { x := ev()?; return x, nil }`},
		{"as the enum, without results", `func f() Bad { err := ee(); if| err != nil { return err }; return nil }`,
			`func f() Bad { ee()?; return nil }`},
		{"as the enum, a value that is not zero", `func f() (int, Bad) { x, err := ev(); if| err != nil { return 1, err }; return x, nil }`, same},
		{"as the enum, a parameter", `func f(x Bad) Bad { if| x != nil { return x }; return nil }`,
			`func f(x Bad) Bad { x?; return nil }`},
		{"as an error, a parameter", `func f(x Bad) error { if| x != nil { return x }; return nil }`,
			`func f(x Bad) error { x?; return nil }`},
		{"as an error, a parameter with a context", `func f(x Bad) error { if| x != nil { return fmt.Errorf("a: %w", x) }; return nil }`,
			`func f(x Bad) error { x? "a"; return nil }`},
		{"as the enum, a field", `func f(x struct{ a Bad }) Bad { if| x.a != nil { return x.a }; return nil }`,
			`func f(x struct{ a Bad }) Bad { x.a?; return nil }`},
		{"as the enum, from a channel", `func f(c chan Bad) Bad { if| err := <-c; err != nil { return err }; return nil }`,
			`func f(c chan Bad) Bad { (<-c)?; return nil }`},
		{"in a closure", `func f() error { g := func() Bad { err := ee(); if| err != nil { return err }; return nil }; return g() }`,
			`func f() error { g := func() Bad { ee()?; return nil }; return g() }`},

		// Other errors.
		{"an error, with a function", `func f() (int, Bad) { x, err := v(); if| err != nil { return 0, toBad(err) }; return x, nil }`,
			`func f() (int, Bad) { x := v()? err => toBad(err); return x, nil }`},
		{"an error, with a variant", `func f() (int, Bad) { x, err := v(); if| err != nil { return 0, Bad.Closed }; return x, nil }`,
			`func f() (int, Bad) { x := v()? _ => Bad.Closed; return x, nil }`},
		{"an error in a parameter, with a function", `func f(x error) Bad { if| x != nil { return toBad(x) }; return nil }`,
			`func f(x error) Bad { x? x => toBad(x); return nil }`},
		{"the enum, with another variant", `func f() Bad { err := ee(); if| err != nil { return Bad.Busy }; return nil }`,
			`func f() Bad { ee()? _ => Bad.Busy; return nil }`},
		{"another enum, with a variant", `func f() Other { err := ee(); if| err != nil { return Other.Lost }; return nil }`,
			`func f() Other { ee()? _ => Other.Lost; return nil }`},
		{"the enum, with a function that takes it", `func f() Bad { err := ee(); if| err != nil { return again(err) }; return nil }`, same},
		{"the enum in a parameter, with a function that takes it", `func f(x Bad) Bad { if| x != nil { return again(x) }; return nil }`, same},
		{"the enum, with a function that takes any error", `func f() Bad { err := ee(); if| err != nil { return toBad(err) }; return nil }`,
			`func f() Bad { ee()? err => toBad(err); return nil }`},
		{"the enum, with a generic function", `func f() Bad { err := ee(); if| err != nil { return nameOf(err) }; return nil }`, same},
		{"another enum, with the error inside", `func f() (int, Other) { x, err := ev(); if| err != nil { return 0, Other.Any(err) }; return x, nil }`,
			`func f() (int, Other) { x := ev()? err => Other.Any(err); return x, nil }`},
		{"another enum, with the enum inside", `func f() (int, Other) { x, err := ev(); if| err != nil { return 0, Other.From(err) }; return x, nil }`, same},
		{"a struct with the error", `func f() error { err := ee(); if| err != nil { return wrong{err} }; return nil }`,
			`func f() error { ee()? err => wrong{err}; return nil }`},
		{"the enum in a parameter, in a text", `func f(x Bad) error { if| x != nil { return fmt.Errorf("a %w b", x) }; return nil }`,
			`func f(x Bad) error { x? x => fmt.Errorf("a %w b", x); return nil }`},
		{"a match, which looks for the errors inside of an error", `func f() Other { err := ee(); if| err != nil { return match err { Bad.Closed => Other.Lost, _ => Other.Any(err) } }; return nil }`, same},
		{"a generic enum, with the enum inside", `func f() error { err := ee(); if| err != nil { return Gen.Of(err) }; return nil }`, same},
		{"a pointer to the variable", `func f() error { err := ee(); if| err != nil { return fmt.Errorf("%T %w", &err, err) }; return nil }`, same},
		{"in a closure", `func f() error { err := ee(); if| err != nil { return func() error { return err }() }; return nil }`, same},
		{"another variable", `func f() error { err := ee(); if| err != nil { return if x := err; x is Bad.Closed { nil } else { toBad(err) } }; return nil }`, same},
		{"a variant of the enum", `func f() Bad { err := ee(); if| err != nil { return if err is Bad.Closed { nil } else { err } }; return nil }`, same},

		// Where the type of the last result comes from somewhere else.
		{"the value of go for", `func f() []Bad { return go for i := range 3 { err := ee(i); if| err != nil { return err }; return Bad.Busy } }`, same},
		{"the value of go for, with another variant", `func f() []Bad { return go for i := range 3 { err := ee(i); if| err != nil { return Bad.Closed }; return Bad.Busy } }`, same},
		{"the error of go for", `func f() error { go for i := range 3 { err := ee(i); if| err != nil { return err }; see(i) }?; return nil }`,
			`func f() error { go for i := range 3 { ee(i)?; see(i) }?; return nil }`},
		{"a lambda that gives the type of the enum", `func f() { give(0, () => { x, err := gv(); if| err != nil { return 0, err }; return x, nil }) }`, same},
		{"a lambda whose place has the type of the enum", `func f() { give[int](0, () => { x, err := gv(); if| err != nil { return 0, err }; return x, nil }) }`,
			`func f() { give[int](0, () => { x := gv()?; return x, nil }) }`},

		// The declaration of the variable.
		{"declared again", `func f() Bad { x, err := ev(); if| err != nil { return err }; y, err := ev(x); if err != nil { return err }; see(y); return nil }`,
			`func f() Bad { x := ev()?; y, err := ev(x); if err != nil { return err }; see(y); return nil }`},
		{"used later", `func f() Bad { err := ee(); if| err != nil { return err }; return err }`,
			`func f() Bad { err := ee(); err?; return err }`},
	} {
		t.Run(test.name, func(t *testing.T) {
			const header = convertHeader + enumHeader
			got := convertAt(t, header+test.src+"\n")
			want := ""
			if test.want != "" {
				formatted, err := format.Source([]byte(header + test.want + "\n"))
				if err != nil {
					t.Fatal(err)
				}
				want = string(formatted)
			}
			if squeeze(got) != squeeze(want) {
				t.Errorf("got\n%s\nwant\n%s", strings.TrimPrefix(got, "package p"), test.want)
			}
		})
	}
}

// TestConvertSprintf checks the conversion of calls of fmt.Sprintf to strings with
// values inside. The cursor is at the "|".
func TestConvertSprintf(t *testing.T) {
	const same = "" // not converted
	for _, test := range []struct{ name, src, want string }{
		{"strings", `fmt.Sprintf("|a %s b %v c", s, s)`, `$"a {s} b {s} c"`},
		{"integers", `fmt.Sprintf|("%d%v%x%5d", n, n, n, n)`, `$"{n}{n}{n:x}{n:5d}"`},
		{"the type has methods", `fmt.Sprintf|("%s %d %v", x, x, x)`, `$"{x:s} {x:d} {x}"`},
		{"constants", `fmt.Sprintf|("%d %d %s %t", 1<<3, 'a', "b", true)`, `$"{1<<3} {'a'} {"b"} {true}"`},
		{"formats", `fmt.Sprintf|("%+.2f %-5s|%05d %#x % d", f, s, n, n, n)`, `$"{f:+.2f} {s:-5s}|{n:05d} {n:#x} {n: d}"`},
		{"braces and %", `fmt.Sprintf|("{%d} 100%% }{\t\"", n)`, `$"{{{n}}} 100% }}{{\t\""`},
		{"between three quotes", "fmt.Sprintf|(\"\"\"\n\t\"%s\"\n\t\t{} 100%%\n\t\"\"\", s)", "$\"\"\"\n\t\"{s}\"\n\t\t{{}} 100%\n\t\"\"\""},
		{"raw", "fmt.Sprintf|(`\"%s\"\n{}\n`, s)", "$`\"{s}\"\n{{}}\n`"},
		{"expressions", `fmt.Sprintf|("%v %v %v", (n + 1), m["a"], T{n, s})`, `$"{n + 1} {m["a"]} {T{n, s}}"`},
		{"a function", `fmt.Sprintf|("%v", func() int { x := 1; return x }())`, `$"{func() int { x := 1; return x }()}"`},
		{"the outermost", `fmt.Sprintf|("%q", fmt.Sprintf("%d", n))`, `$"{fmt.Sprintf("%d", n):q}"`},
		{"the innermost", `fmt.Sprintf("%q", fmt.Sprintf("%|d", n))`, `fmt.Sprintf("%q", $"{n}")`},
		{"an if expression", `fmt.Sprintf|("%d", if n > 1 { n } else { 0 })`, `$"{if n > 1 { n } else { 0 }:d}"`},
		{"in lines", "fmt.Sprintf|(\n\"%d\",\n n,\n)", `$"{n}"`},

		{"a value in lines", "fmt.Sprintf|(\"%d\", n +\n n)", same},
		{"a comment", `fmt.Sprintf|("%d", n /* n */)`, same},
		{"no values", `fmt.Sprintf|("a")`, same},
		{"a constant", `fmt.Sprintf|(format, n)`, same},
		{"a list", `fmt.Sprintf|("%d", list...)`, same},
		{"an index", `fmt.Sprintf|("%[1]d", n)`, same},
		{"a width", `fmt.Sprintf|("%*d", n, n)`, same},
		{"a missing value", `fmt.Sprintf|("%d %d", n)`, same},
		{"another value", `fmt.Sprintf|("%d", n, n)`, same},
		{"%w", `fmt.Sprintf|("%w", x)`, same},
		{"an escaped %", `fmt.Sprintf|("\x25d %d", n, n)`, same},
		{"not the one of fmt", `printer.Sprintf|("%d", n)`, same},
		{"outside", `s + fmt.Sprintf("%d", n)|`, `s + $"{n}"`},
		{"not in it", `s |+ fmt.Sprintf("%d", n)`, same},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := func(value string) string {
				return convertHeader + `type X int
func (X) String() string { return "" }
type sprinter struct{}
func (sprinter) Sprintf(string, ...any) string { return "" }
var printer sprinter
const format = "%d"
func g(s string, n int, x X, f float64, m map[string]int, list []any) string { return ` + value + " }\n"
			}
			got := convertString(t, file(test.src))
			want := test.want
			if want != same {
				formatted, err := format.Source([]byte(file(want)))
				if err != nil {
					t.Fatal(err)
				}
				want = string(formatted)
			}
			if got != want {
				t.Errorf("got\n%s\nwant\n%s", strings.TrimPrefix(got, convertHeader), strings.TrimPrefix(want, convertHeader))
			}
		})
	}

	const body = "\nfunc f(n int) string { return fmt.Sprintf(|\"%d\", n) }\n"
	if got, want := convertString(t, "package p\n\nimport \"fmt\"\n"+body), "package p\n\nfunc f(n int) string { return $\"{n}\" }\n"; got != want {
		t.Errorf("the import: got\n%s\nwant\n%s", got, want)
	}
	for _, stmt := range []string{"|fmt.Sprintf(\"%d\", n)", "((|fmt.Sprintf(\"%d\", n)))"} {
		if got := convertString(t, convertHeader+"func f(n int) { "+stmt+" }"); got != "" {
			t.Errorf("a statement: got\n%s", got)
		}
	}
}

// TestConvertFormat is like TestConvertSprintf, for the statements that call the other
// functions with a format.
func TestConvertFormat(t *testing.T) {
	const same = "" // not converted
	for _, test := range []struct{ name, src, want string }{
		{"Printf", `fmt.Printf|("%s has %d", s, n)`, `fmt.Print($"{s} has {n}")`},
		{"a line", `fmt.Printf|("%s has %d\n", s, n)`, `fmt.Println($"{s} has {n}")`},
		{"two line breaks", `fmt.Printf|("%d\n\n", n)`, `fmt.Print($"{n}\n\n")`},
		{"a backslash and an n", `fmt.Printf|("%d\\n", n)`, `fmt.Print($"{n}\\n")`},
		{"another line break", `fmt.Printf|("%d\x0a", n)`, `fmt.Print($"{n}\x0a")`},
		{"raw", "fmt.Printf|(`%d\n`, n)", "fmt.Print($`{n}\n`)"},
		{"its results", `x, err := fmt.Printf|("%d\n", n); _, _ = x, err`, `x, err := fmt.Println($"{n}"); _, _ = x, err`},
		{"Fprintf", `fmt.Fprintf|(w, "%d%%\n", n)`, `fmt.Fprintln(w, $"{n}%")`},
		{"Fprintf in the writer", `fmt.Fprintf(|w, "%d", n)`, `fmt.Fprint(w, $"{n}")`},
		{"a comment before the format", `fmt.Fprintf(w /* w */, |"%d", n)`, `fmt.Fprint(w /* w */, $"{n}")`},
		{"Appendf", `_ = fmt.Appendf|(nil, "%d\n", n)`, `_ = fmt.Appendln(nil, $"{n}")`},
		{"in lines", "fmt.Fprintf|(w, \"%d %d\",\n\tn,\n\tn,\n)", `fmt.Fprint(w, $"{n} {n}")`},
		{"the format in a line", "fmt.Fprintf|(\n\tw,\n\t\"%d %d\",\n\tn, n, // both\n)", "fmt.Fprint(\n\tw,\n\t$\"{n} {n}\", // both\n)"},
		{"log", `log.Printf|("%d\n", n)`, `log.Print($"{n}\n")`},
		{"Fatalf", `log.Fatalf|("%v: %d", x, n)`, `log.Fatal($"{x}: {n}")`},
		{"Panicf", `log.Panicf|("%d", n)`, `log.Panic($"{n}")`},
		{"a logger", `new(log.Logger).Printf|("%d", n)`, `new(log.Logger).Print($"{n}")`},
		{"an embedded logger", `own.Logger.Printf|("%d", n); logged.Printf("%d", n)`, `own.Logger.Print($"{n}"); logged.Printf("%d", n)`},
		{"another embedded logger", `logged.Printf|("%d", n)`, `logged.Print($"{n}")`},
		{"testing", `t.Errorf|("got %v, want %v", n, 1)`, `t.Error($"got {n}, want {1}")`},
		{"testing, with a line break", `t.Logf|("%d\n", n)`, `t.Log($"{n}")`},
		{"testing, with two", `t.Fatalf|("%d\n\n", n)`, `t.Fatal($"{n}\n")`},
		{"between three quotes", "fmt.Printf|(\"\"\"\n\ta %d\n\t\"\"\", n)", "fmt.Print($\"\"\"\n\ta {n}\n\t\"\"\")"},
		{"testing, between three quotes", "t.Logf|(\"\"\"\n\t\ta %d\n\n\t\t\tb\n\t\"\"\", n)", same},
		{"testing, between three quotes, with the same indentation", "t.Logf|(\"\"\"\n\ta %d\n\t\tb\"\n\t\"\"\", n)", "t.Log($\"\"\"\n\ta {n}\n\t\tb\"\"\"\")"},
		{"testing, between three quotes, without a line break", "t.Logf|(\"\"\"\n\ta\n\t%d\"\"\", n)", "t.Log($\"\"\"\n\ta\n\t{n}\"\"\")"},
		{"testing, between three quotes, two line breaks", "t.Logf|(\"\"\"\n\ta %d\n\n\t\"\"\", n)", same},
		{"testing, raw", "t.Logf|(`%d\n\n`, n)", "t.Log($`{n}\n`)"},
		{"testing.TB", `tb.Skipf|("%d", n)`, `tb.Skip($"{n}")`},
		{"an error", `err := fmt.Errorf|("no %d", n); _ = err`, `err := errors.New($"no {n}"); _ = err`},
		{"the innermost", `fmt.Printf("%v\n", fmt.Errorf("%|d", n))`, `fmt.Printf("%v\n", errors.New($"{n}"))`},
		{"the outermost", `fmt.Printf("%|v\n", fmt.Errorf("%d", n))`, `fmt.Println($"{fmt.Errorf("%d", n)}")`},
		{"an error with %w", `_ = fmt.Errorf|("no %d: %w", n, error(nil))`, `_ = errors.New($"no {n}: {error(nil):w}")`},
		{"two errors with %w", `_ = fmt.Errorf|("%w, %v: %w", error(nil), n, nil)`, `_ = errors.New($"{error(nil):w}, {n}: {nil:w}")`},
		{"%w in an argument of a later call", `defer fmt.Println(fmt.Errorf|("a: %w", error(nil)))`, `defer fmt.Println(errors.New($"a: {error(nil):w}"))`},
		{"a string in a value", `fmt.Printf("%|v\n", errors.New($"{n}"))`, `fmt.Println($"{errors.New($"{n}")}")`},
		{"a string as the format", `fmt.Printf|($"{s} has {n}")`, `fmt.Print($"{s} has {n}")`},
		{"a string with a line", `fmt.Printf|($"{s}\n")`, `fmt.Println($"{s}")`},
		{"a string without values", `fmt.Printf|($"a\n")`, `fmt.Println($"a")`},
		{"a string with two line breaks", `fmt.Printf|($"{n}\n\n")`, `fmt.Print($"{n}\n\n")`},
		{"a string with a backslash and an n", `fmt.Printf|($"{n}\\n")`, `fmt.Print($"{n}\\n")`},
		{"a raw string", "fmt.Printf|($`{n}\n`)", "fmt.Print($`{n}\n`)"},
		{"a string between three quotes", "fmt.Printf|($\"\"\"\n\ta {n}\n\t\"\"\")", "fmt.Print($\"\"\"\n\ta {n}\n\t\"\"\")"},
		{"a string between three quotes, in testing", "t.Errorf|($\"\"\"\n\t\ta {n}\n\t\tb {n:03d} c\n\t\t\"\"\")", "t.Error($\"\"\"\n\t\ta {n}\n\t\tb {n:03d} c\"\"\")"},
		{"a string between three quotes without values, in testing", "t.Errorf|($\"\"\"\n\ta\n\t\"\"\")", "t.Error($\"\"\"\n\ta\"\"\")"},
		{"a string with braces", `fmt.Printf|($"{{{n}}}\n")`, `fmt.Println($"{{{n}}}")`},
		{"a string for Fprintf", `fmt.Fprintf|(w, $"{n}\n")`, `fmt.Fprintln(w, $"{n}")`},
		{"a string for Appendf", `_ = fmt.Appendf|(nil, $"{n}")`, `_ = fmt.Append(nil, $"{n}")`},
		{"a string for Sprintf", `s = fmt.Sprintf|($"{n}\n")`, `s = $"{n}\n"`},
		{"a string for Errorf", `err := fmt.Errorf|($"no {n}"); _ = err`, `err := errors.New($"no {n}"); _ = err`},
		{"a string for Errorf, with w", `_ = fmt.Errorf|($"a: {error(nil):w}")`, `_ = errors.New($"a: {error(nil):w}")`},
		{"a string for log", `log.Printf|($"{n}\n")`, `log.Print($"{n}\n")`},
		{"a string for a logger", `new(log.Logger).Printf|($"{n}")`, `new(log.Logger).Print($"{n}")`},
		{"a string for testing", `t.Errorf|($"got {n}")`, `t.Error($"got {n}")`},
		{"a string for testing, with a line", `t.Logf|($"{n}\n")`, `t.Log($"{n}")`},
		{"a string for testing.TB", `tb.Skipf|($"{n}")`, `tb.Skip($"{n}")`},
		{"a string in parentheses", `fmt.Printf|(($"{n}"))`, same},
		{"a string with another value", `fmt.Printf|($"{n}", n)`, same},
		{"a string for its own Print", `own.Printf|($"{n}")`, same},
		{"a later call with a string", `defer fmt.Printf|($"{n}")`, same},
		{"the format of another", `fmt.Printf(fmt.Sprintf|("%s\n", s))`, same},
		{"the format of another, in parentheses", `t.Errorf((fmt.Sprintf|("%s", s)))`, same},
		{"the format of another, after the writer", `fmt.Fprintf(w, fmt.Sprintf|("%s", s))`, same},
		{"the format of another, with its name", `fmt.Fprintf(format: fmt.Sprintf|("%s", s), w: w)`, same},
		{"the format of another, with a string", `fmt.Printf(fmt.Sprintf|($"{s}"))`, same},
		{"the format of a method expression", `(*log.Logger).Printf(new(log.Logger), fmt.Sprintf|("%s", s))`, same},
		{"the format of a later call", `defer log.Printf(fmt.Sprintf|("%s", s))`, same},
		{"the format of another, with values", `fmt.Printf(fmt.Sprintf|("%s %%d", s), n)`, `fmt.Printf($"{s} %d", n)`},
		{"in an arm of a statement", `match n { 3 => fmt.Sprintf|("%d", n), _ => {} }`, same},
		{"in an arm in another", `match n { 3 => match s { "" => (fmt.Sprintf|("%d", n)), _ => {} }, _ => {} }`, same},
		{"in an arm with a value", `s = match n { 3 => fmt.Sprintf|("%d", n), _ => "" }`, `s = match n { 3 => $"{n}", _ => "" }`},
		{"in the condition of an arm", `match n { 3 if fmt.Sprintf|("%d", n) == s => {}, _ => {} }`, `match n { 3 if $"{n}" == s => {}, _ => {} }`},
		{"in a lambda without results", `do(() => fmt.Sprintf|("%d", n))`, same},
		{"in a lambda with a result", `get(() => fmt.Sprintf|("%d", n))`, `get(() => $"{n}")`},
		{"an error in a lambda without results", `do(() => fmt.Errorf|("%d", n))`, `do(() => errors.New($"{n}"))`},
		{"the argument of its own Printf", `mine.Printf(fmt.Sprintf|("%s", s))`, `mine.Printf($"{s}")`},

		{"%w for what is not an error", `_ = fmt.Errorf|("no %d: %w", n, x)`, same},
		{"%w with a flag", `_ = fmt.Errorf|("%+w", error(nil))`, same},
		{"%w out of fmt.Errorf", `t.Errorf|("%w", error(nil))`, same},
		{"a later call with %w", `defer fmt.Errorf|("%w", error(nil))`, same},
		{"testing, with a line break that has another form", `t.Logf|("%d\x0a", n)`, same},
		{"its own Print", `own.Printf|("%d", n)`, same},
		{"a method with the same name", `mine.Printf|("%d", n)`, same},
		{"a later call", `defer fmt.Printf|("%d", n)`, same},
		{"another later call", `go log.Printf|("%d", n)`, same},
		{"a call at the same time as others", `go (log.Printf|("%d", n), do(nil))`, same},
		{"the argument of a call at the same time as others", `go (log.Print(fmt.Sprintf|("%d", n)), do(nil))`, `go (log.Print($"{n}"), do(nil))`},
		{"a comment", `fmt.Printf|("%d", /* n */ n)`, same},
		{"no values", `fmt.Printf|("a")`, same},
		{"no values, with a writer", `fmt.Fprintf|(w, "a")`, same},
		{"names", `fmt.Printf|(format: "%d")`, same},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := func(stmt string) string {
				return `package p

import (
	"errors"
	"fmt"
	"log"
	"testing"
)

type Own struct{ *log.Logger }

func (Own) Print(a ...any) {}

type Mine struct{}

func (Mine) Printf(string, ...any) {}
func (Mine) Print(...any)          {}

func do(func())         {}
func get(func() string) {}

var (
	own    Own
	mine   Mine
	logged struct{ log.Logger }
	_, _   = errors.New, fmt.Sprintf
)

func f(s string, n int, x any, w any, t *testing.T, tb testing.TB) {
	` + stmt + "\n}\n"
			}
			got := convertString(t, file(test.src))
			want := test.want
			if want != same {
				formatted, err := format.Source([]byte(file(want)))
				if err != nil {
					t.Fatal(err)
				}
				want = string(formatted)
			}
			if got != want {
				_, got, _ = strings.Cut(got, "func f(")
				_, want, _ = strings.Cut(want, "func f(")
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// TestFormatTitle checks the titles of the actions for the calls with a format.
func TestFormatTitle(t *testing.T) {
	const text = " to the function without a format"
	for call, want := range map[string]string{
		`fmt.Printf("%d", n)`:              `Convert fmt.Printf to $"..."`,
		`t.Errorf("%v, %v", s, $"{n}")`:    `Convert t.Errorf to $"..."`,
		`fmt.Fprintf(w, "%v", $"{n}")`:     `Convert fmt.Fprintf to $"..."`,
		`a.b.Printf("%v", $"{n}")`:         `Convert Printf to $"..."`,
		`fmt.Printf($"{n}")`:               `Convert fmt.Printf` + text,
		`fmt.Fprintf(w, $"{n}")`:           `Convert fmt.Fprintf` + text,
		`fmt.Appendf($"{n}"[:0], "%d", n)`: `Convert fmt.Appendf to $"..."`,
	} {
		src := transpile.Parse(token.NewFileSet(), "p.gty", []byte("package p\n\nvar _ = "+call+"\n"))
		if src.Err != nil {
			t.Fatal(src.Err)
		}
		if list := formatCalls(src.AST); len(list) != 1 {
			t.Errorf("%s: %d calls", call, len(list))
		} else if got := list[0].title(); got != want {
			t.Errorf("%s: %s, want %s", call, got, want)
		}
	}
}

// TestConvertErrorf checks the imports after the conversion of a call of fmt.Errorf.
func TestConvertErrorf(t *testing.T) {
	const body = "\nfunc f(n int) error { return fmt.Errorf(|\"%d\", n) }\n"
	for _, test := range []struct{ name, imports, want, call string }{
		{"one", "import \"fmt\"\n", "import \"errors\"\n", "errors.New"},
		{"used", "import \"fmt\"\n\nvar _ = fmt.Sprintf\n", "import (\n\t\"errors\"\n\t\"fmt\"\n)\n\nvar _ = fmt.Sprintf\n", "errors.New"},
		{"there", "import (\n\t\"errors\"\n\t\"fmt\"\n)\n\nvar _ = errors.New\n", "import (\n\t\"errors\"\n)\n\nvar _ = errors.New\n", "errors.New"},
		{"another name", "import (\n\t\"fmt\"\n\te \"errors\"\n)\n\nvar _, _ = e.New, fmt.Print\n", "import (\n\te \"errors\"\n\t\"fmt\"\n)\n\nvar _, _ = e.New, fmt.Print\n", "e.New"},
		{"a block", "import (\n\t\"fmt\"\n\t\"log\"\n)\n\nvar _ = log.Print\n", "import (\n\t\"errors\"\n\t\"log\"\n)\n\nvar _ = log.Print\n", "errors.New"},
		{"the name is of something else", "import \"fmt\"\n\nvar errors []error\n", "", ""},
		{"the name is of a package", "import (\n\t\"fmt\"\n\terrors \"log\"\n)\n\nvar _ = errors.Print\n", "", ""},
	} {
		want := ""
		if test.call != "" {
			want = "package p\n\n" + test.want + "\nfunc f(n int) error { return " + test.call + "($\"{n}\") }\n"
		}
		if got := convertString(t, "package p\n\n"+test.imports+body); got != want {
			t.Errorf("%s: got\n%s\nwant\n%s", test.name, got, want)
		}
	}
	// The name has another meaning only there.
	if got := convertString(t, "package p\n\nimport \"fmt\"\n\nfunc f(errors int) error { return fmt.Errorf(|\"%d\", errors) }\n"); got != "" {
		t.Errorf("with a parameter called errors: got\n%s", got)
	}
}

// TestConvertFile checks the conversion of all the calls with a format of a file, as
// when it is saved.
func TestConvertFile(t *testing.T) {
	const fmtOnly = "import \"fmt\"\n\n"
	const both = "import (\n\t\"fmt\"\n\t\"log\"\n)\n\n"
	for _, test := range []struct{ name, src, want string }{
		{"several", both + `func f(s string, n int) {
	fmt.Printf("as %v", n)
	if n > 1 {
		log.Printf("%s: %d", s, n)
	}
	fmt.Printf("%s\n", s)
	fmt.Println(fmt.Sprintf("%03d", n), s)
}
`, both + `func f(s string, n int) {
	fmt.Print($"as {n}")
	if n > 1 {
		log.Print($"{s}: {n}")
	}
	fmt.Println($"{s}")
	fmt.Println($"{n:03d}", s)
}
`},
		{"between three quotes", fmtOnly + "func f(n int) {\n\tfmt.Printf(\"\"\"\n\t\ta %s\n\t\t\"\"\", fmt.Sprintf(\"%03d\", n))\n\tfmt.Printf($\"\"\"\n\t\ta {fmt.Sprintf(\"%x\", n)}\n\t\t\"\"\")\n}\n",
			fmtOnly + "func f(n int) {\n\tfmt.Print($\"\"\"\n\t\ta {$\"{n:03d}\"}\n\t\t\"\"\")\n\tfmt.Print($\"\"\"\n\t\ta {$\"{n:x}\"}\n\t\t\"\"\")\n}\n"},
		{"the last uses of fmt", fmtOnly + `func f(n int) string { return fmt.Sprintf("%d", n) + fmt.Sprintf("%x", n) }
`, `func f(n int) string { return $"{n}" + $"{n:x}" }
`},
		{"the last uses of fmt, with errors", fmtOnly + `func f(n int) (string, error) { return fmt.Sprintf("%d", n), fmt.Errorf("%x", n) }

func g(n int) error { return fmt.Errorf("g %d", n) }
`, `import "errors"

func f(n int) (string, error) { return $"{n}", errors.New($"{n:x}") }

func g(n int) error { return errors.New($"g {n}") }
`},
		{"errors in a block", both + `func f(n int) error { log.Printf("%d", n); return fmt.Errorf("%x", n) }
`, "import (\n\t\"errors\"\n\t\"log\"\n)\n\n" + `func f(n int) error { log.Print($"{n}"); return errors.New($"{n:x}") }
`},
		{"an import with a comment", "import \"fmt\" // c\n\n" + `func f(n int) string { return fmt.Sprintf("%d", n) }
`, `func f(n int) string { return $"{n}" }
`},
		{"messages of errors", fmtOnly + `enum E error {
	A(id int, s string) = fmt.Sprintf("%s: %03d", s, id)
	B(err error)        = "b: " + fmt.Sprintf("%v", err)
}
`, `enum E error {
	A(id int, s string) = $"{s}: {id:03d}"
	B(err error)        = "b: " + $"{err}"
}
`},
		{"one in another", fmtOnly + `func f(n int) { fmt.Printf("%s %d\n", fmt.Sprintf("%03d", n), n) }
`, fmtOnly + `func f(n int) { fmt.Println($"{$"{n:03d}"} {n}") }
`},
		{"one in a function in another", fmtOnly + `func f(n int) {
	fmt.Printf("%v %d\n", func() string {
		return fmt.Sprintf("%d", n)
	}(), n)
}
`, fmtOnly + `func f(n int) {
	fmt.Printf("%v %d\n", func() string {
		return $"{n}"
	}(), n)
}
`},
		{"some cannot", fmtOnly + `func f(n int, err error) error {
	defer fmt.Printf("%d", n)
	fmt.Printf("%[1]d %[1]x\n", n)
	fmt.Printf("%d\n" /* c */, n)
	fmt.Printf("%x\n", n)
	return fmt.Errorf("n: %+w", err)
}
`, fmtOnly + `func f(n int, err error) error {
	defer fmt.Printf("%d", n)
	fmt.Printf("%[1]d %[1]x\n", n)
	fmt.Printf("%d\n" /* c */, n)
	fmt.Println($"{n:x}")
	return fmt.Errorf("n: %+w", err)
}
`},
		{"errors that wrap others", fmtOnly + `func f(n int, err error) error {
	if n > 1 {
		return fmt.Errorf("n: %w", err)
	}
	return fmt.Errorf("%d: %w, %w", n, err, err)
}
`, `import "errors"

func f(n int, err error) error {
	if n > 1 {
		return errors.New($"n: {err:w}")
	}
	return errors.New($"{n}: {err:w}, {err:w}")
}
`},
		{"in a string", fmtOnly + "func f(n int) { fmt.Printf(\"a\"); fmt.Println($\"{fmt.Sprintf(\"%d\", n)}\") }\n",
			"import \"fmt\"\n\nfunc f(n int) { fmt.Printf(\"a\"); fmt.Println($\"{$\"{n}\"}\") }\n"},
		{"in another", fmtOnly + `func f(n int, err error) {
	fmt.Printf("fmt.Errorf(\"asd %%s\", \"asd\"): %v\n", fmt.Errorf("asd %w", err))
	fmt.Printf("%s\n", fmt.Sprintf("%d: %s", n, fmt.Sprintf("%x", n)))
	fmt.Printf(` + "`%d %s`" + `, n, fmt.Sprintf(` + "`%x`" + `, n))
}
`, `import (
	"errors"
	"fmt"
)

func f(n int, err error) {
	fmt.Println($"fmt.Errorf(\"asd %s\", \"asd\"): {errors.New($"asd {err:w}")}")
	fmt.Println($"{$"{n}: {$"{n:x}"}"}")
	fmt.Print($` + "`{n} {$`{n:x}`}`" + `)
}
`},
		{"queries of SQL", fmtOnly + `const table = "users"

func f(db DB, n int, s string) {
	db.Query(fmt.Sprintf("select %s from %s where id = %d and b = %x", s, table, n, n))
	db.Query((fmt.Sprintf("select %v", s)), fmt.Sprintf("%d", n))
	db.Query("select ?", fmt.Sprintf("%d", n))
	at(query: fmt.Sprintf("select %s", s), n: 1)
	at(1, fmt.Sprintf("select %s", fmt.Sprintf("%s", s)))
}

func at(n int, query string, args ...any) {}

type DB struct{}

func (DB) Query(query string, args ...any) {}
`, `const table = "users"

func f(db DB, n int, s string) {
	db.Query($"select {s:s} from {table} where id = {n:d} and b = {n:x}")
	db.Query(($"select {s:v}"), $"{n}")
	db.Query("select ?", $"{n}")
	at(query: $"select {s:s}", n: 1)
	at(1, $"select {$"{s}":s}")
}

func at(n int, query string, args ...any) {}

type DB struct{}

func (DB) Query(query string, args ...any) {}
`},
		{"strings as the formats", fmtOnly + `func f(n int, err error) error {
	fmt.Printf($"{fmt.Sprintf("%d", n)}\n")
	return fmt.Errorf($"n: {err:w}")
}
`, `import (
	"errors"
	"fmt"
)

func f(n int, err error) error {
	fmt.Println($"{$"{n}"}")
	return errors.New($"n: {err:w}")
}
`},
		{"the format of another", fmtOnly + `func f(n int, s string) {
	fmt.Printf(fmt.Sprintf("%s\n", fmt.Sprintf("%d", n)))
	fmt.Printf(fmt.Sprintf("%s %%d", s), n)
}
`, fmtOnly + `func f(n int, s string) {
	fmt.Printf(fmt.Sprintf("%s\n", $"{n}"))
	fmt.Printf($"{s} %d", n)
}
`},
		{"none", fmtOnly + "func f(n int) { fmt.Printf(\"a\"); fmt.Printf($\"{n}\", n) }\n", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			convert := func(src string) string {
				return editAt(t, src, func(f *transpile.Source, _ token.Pos, info *transpile.Types) []offsetEdit {
					return convertFormats(formatCalls(f.AST), f.File, f.Src, info)
				})
			}
			want := ""
			if test.want != "" {
				want = "package p\n\n" + test.want
			}
			got := convert("|package p\n\n" + test.src)
			if got != want {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
			if got != "" {
				if again := convert("|" + got); again != "" {
					t.Errorf("saving it again changes it:\n%s", again)
				}
			}
		})
	}
}

// squeeze removes the space and the semicolons of src.
func squeeze(src string) string {
	return strings.Join(strings.FieldsFunc(src, func(r rune) bool { return strings.ContainsRune(" \t\n;", r) }), " ")
}

// TestConvertImport checks that a conversion removes the import of fmt if
// nothing else uses it.
func TestConvertImport(t *testing.T) {
	const body = "\nfunc e() error { return nil }\n\nfunc f() error {\n\tif| err := e(); err != nil {\n\t\treturn fmt.Errorf(\"x: %w\", err)\n\t}\n\treturn nil\n}\n"
	const converted = "\nfunc e() error { return nil }\n\nfunc f() error {\n\te()? \"x\"\n\treturn nil\n}\n"
	for _, test := range []struct{ name, imports, want string }{
		{"one", "\nimport \"fmt\"\n", ""},
		{"a block with one", "\nimport (\n\t\"fmt\"\n)\n", ""},
		{"named", "\nimport fmt \"fmt\"\n", ""},
		{"used", "\nimport \"fmt\"\n\nvar _ = fmt.Sprintf\n", "\nimport \"fmt\"\n\nvar _ = fmt.Sprintf\n"},
		{"two", "\nimport (\n\t\"fmt\"\n\tx \"fmt\"\n)\n\nvar _ = x.Sprintf\n", "\nimport (\n\tx \"fmt\"\n)\n\nvar _ = x.Sprintf\n"},
	} {
		if got, want := convertAt(t, "package p\n"+test.imports+body), "package p\n"+test.want+converted; got != want {
			t.Errorf("%s: got\n%s\nwant\n%s", test.name, got, want)
		}
	}
}

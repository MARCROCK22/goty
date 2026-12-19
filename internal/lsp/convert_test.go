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
func use(...any) {}
func run(func() (int, error)) error { return nil }
func each[R any](func(int) (R, error)) R { panic(0) }

var global int
var globalErr error

func other() { fmt.Println() }

`

// stubs imports package fmt, or what the tests use of it.
type stubs struct{ fset *token.FileSet }

func (i stubs) Import(path string) (*types.Package, error) {
	if path != "fmt" {
		return nil, errors.New("no package " + path)
	}
	f, err := parser.ParseFile(i.fset, "fmt.go", `package fmt
func Errorf(format string, a ...any) error { return nil }
func Sprintf(format string, a ...any) string { return "" }
func Println(a ...any) {}
`, 0)
	if err != nil {
		return nil, err
	}
	return new(types.Config).Check(path, i.fset, []*ast.File{f}, nil)
}

func checkSource(src string) (*transpile.Source, *transpile.Types, error) {
	fset := token.NewFileSet()
	f := transpile.Parse(fset, "p.gty", []byte(src))
	if f.Err != nil {
		return nil, nil, f.Err
	}
	info := &types.Info{
		Types:     make(map[ast.Expr]types.TypeAndValue),
		Defs:      make(map[*ast.Ident]types.Object),
		Uses:      make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
		Scopes:    make(map[ast.Node]*types.Scope),
		Lambdas:   make(map[*ast.LambdaExpr]*types.Signature),
		Matches:   make(map[*ast.MatchExpr]bool),
	}
	var errs []error
	conf := types.Config{Importer: stubs{fset}, Error: func(err error) { errs = append(errs, err) }}
	pkg, _ := conf.Check("p", fset, []*ast.File{f.AST}, info)
	return f, &transpile.Types{Pkg: pkg, Info: info}, errors.Join(errs...)
}

// convertAt converts the error check at the first "|" in src, which it removes.
// It returns "" if it cannot.
func convertAt(t *testing.T, src string) string {
	t.Helper()
	at := strings.Index(src, "|")
	src = strings.Replace(src, "|", "", 1)
	f, info, err := checkSource(src)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	c := findErrorCheck(f.AST, f.File.Pos(at), f.File.Pos(at))
	if c == nil {
		return ""
	}
	edits := c.convert(f.File, f.Src, info)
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
		{"one result", `func f() error { x, err := v(); if| err != nil { return err }; use(x); return nil }`,
			`func f() error { x := v()?; use(x); return nil }`},
		{"in the call", `func f() error { x, err := v(1, |2); if err != nil { return err }; use(x); return nil }`,
			`func f() error { x := v(1, 2)?; use(x); return nil }`},
		{"in the return", `func f() error { x, err := v(); if err != nil { return |err }; use(x); return nil }`,
			`func f() error { x := v()?; use(x); return nil }`},
		{"outside", `func f() error { x, err := v(); if err != nil { return err }; use(|x); return nil }`, same},
		{"several results", `func f() error { x, y, err := w(); if| err != nil { return err }; use(x, y); return nil }`,
			`func f() error { x, y := w()?; use(x, y); return nil }`},
		{"a blank result", `func f() error { x, _, err := w(); if| err != nil { return err }; use(x); return nil }`,
			`func f() error { x, _ := w()?; use(x); return nil }`},
		{"blank results", `func f() error { _, _, err := w(); if| err != nil { return err }; return nil }`,
			`func f() error { w()?; return nil }`},
		{"no results", `func f() error { err := e(); if| err != nil { return err }; return nil }`,
			`func f() error { e()?; return nil }`},
		{"init", `func f() error { if| err := e(); err != nil { return err }; return nil }`,
			`func f() error { e()?; return nil }`},
		{"init, blank", `func f() error { if| _, err := v(); err != nil { return err }; return nil }`,
			`func f() error { v()?; return nil }`},
		{"init, with a variable", `func f() error { if| x, err := v(); err != nil { return err } else { use(x) }; return nil }`, same},
		{"init that assigns", `func f() error { x, err := v(); use(err); if| x, err = v(x); err != nil { return err }; use(x); return nil }`,
			`func f() error { x, err := v(); use(err); x = v(x)?; use(x); return nil }`},
		{"parentheses", `func f() error { x, err := (v()); if| err != nil { return (err) }; use(x); return nil }`,
			`func f() error { x := (v())?; use(x); return nil }`},

		// The form.
		{"else", `func f() error { err := e(); if| err != nil { return err } else { use() }; return nil }`, same},
		{"more statements", `func f() error { err := e(); if| err != nil { use(); return err }; return nil }`, same},
		{"another condition", `func f() error { err := e(); if| err == nil { return err }; return nil }`, same},
		{"two conditions", `func f(b bool) error { err := e(); if| err != nil && b { return err }; return nil }`, same},
		{"another variable", `func f(x error) error { err := e(); if| x != nil { return err }; return err }`, same},
		{"another error", `func f(x error) error { err := e(); if| err != nil { return x }; return nil }`, same},
		{"no call", `func f(x error) error { err := x; if| err != nil { return err }; return nil }`, same},
		{"a conversion", `func f(x error) error { err := error(x); if| err != nil { return err }; return nil }`, same},
		{"another type of error", `func f() error { err := m(); if| err != nil { return err }; return nil }`, same},
		{"no error result", `func f() any { err := e(); if| err != nil { return err }; return nil }`, same},
		{"a statement between", `func f() error { err := e(); use(); if| err != nil { return err }; return nil }`, same},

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
		{"raw context", "func f() error { err := e(); if| err != nil { return fmt.Errorf(`a \"b\": %w`, err) }; return nil }",
			"func f() error { e()? `a \"b\"`; return nil }"},
		{"context with %%", `func f() error { err := e(); if| err != nil { return fmt.Errorf("100%%: %w", err) }; return nil }`,
			`func f() error { e()? "100%"; return nil }`},
		{"context with arguments", `func f(p string, n int) error { err := e(); if| err != nil { return fmt.Errorf("%s:\t%d: %w", p, n+1, err) }; return nil }`,
			`func f(p string, n int) error { e()? fmt.Sprintf("%s:\t%d", p, n+1); return nil }`},
		{"a string", `func f(p string) error { err := e(); if| err != nil { return fmt.Errorf("%s: %w", p, err) }; return nil }`,
			`func f(p string) error { e()? p; return nil }`},
		{"a number", `func f(p int) error { err := e(); if| err != nil { return fmt.Errorf("%s: %w", p, err) }; return nil }`,
			`func f(p int) error { e()? fmt.Sprintf("%s", p); return nil }`},
		{"a string in parentheses", `func f(p string) error { err := e(); if| err != nil { return fmt.Errorf("%s: %w", (p), err) }; return nil }`,
			`func f(p string) error { e()? fmt.Sprintf("%s", (p)); return nil }`},
		{"no separator", `func f() error { err := e(); if| err != nil { return fmt.Errorf("doing it %w", err) }; return nil }`, same},
		{"%v", `func f() error { err := e(); if| err != nil { return fmt.Errorf("doing it: %v", err) }; return nil }`, same},
		{"two errors", `func f(x error) error { err := e(); if| err != nil { return fmt.Errorf("%w: %w", x, err) }; return nil }`, same},
		{"the error twice", `func f() error { err := e(); if| err != nil { return fmt.Errorf("%v: %w", err, err) }; return nil }`, same},
		{"arguments without verbs", `func f() error { err := e(); if| err != nil { return fmt.Errorf("a: %w", 1, err) }; return nil }`, same},
		{"an argument for two verbs", `func f() error { err := e(); if| err != nil { return fmt.Errorf("%d %d: %w", 1, err) }; return nil }`, same},
		{"a width in an argument", `func f() error { err := e(); if| err != nil { return fmt.Errorf("%*d: %w", 1, 2, err) }; return nil }`, same},
		{"verbs without arguments", `func f() error { err := e(); if| err != nil { return fmt.Errorf("%d: %w", err) }; return nil }`, same},
		{"a result of the call", `func f() error { x, err := v(); if| err != nil { return fmt.Errorf("%d: %w", x, err) }; return nil }`, same},
		{"an old value", `func f(x int) error { x, err := v(); if| err != nil { return fmt.Errorf("%d: %w", x, err) }; return nil }`, same},
		{"a format that is not a literal", `func f(x string) error { err := e(); if| err != nil { return fmt.Errorf(x+": %w", err) }; return nil }`, same},
		{"another function", `func f() error { wrap := func(error) error { return nil }; err := e(); if| err != nil { return wrap(err) }; return nil }`, same},

		// Other uses of the error.
		{"declared again", `func f() error { x, err := v(); if| err != nil { return err }; y, err := v(x); if err != nil { return err }; use(y); return nil }`,
			`func f() error { x := v()?; y, err := v(x); if err != nil { return err }; use(y); return nil }`},
		{"declared before", `func f() error { x, err := v(); if err != nil { return err }; y, err := v(x); if| err != nil { return err }; use(y); return nil }`,
			`func f() error { x, err := v(); if err != nil { return err }; y := v(x)?; use(y); return nil }`},
		{"assigned again", `func f() error { x, err := v(); if| err != nil { return err }; err = e(x); return err }`, same},
		{"the second one", `func f() error { err := e(); if err != nil { return err }; err = e(1); if| err != nil { return err }; return nil }`,
			`func f() error { err := e(); if err != nil { return err }; e(1)?; return nil }`},
		{"used later", `func f() error { err := e(); if| err != nil { return err }; return err }`, same},
		{"used by the next declaration", `func f() error { err := e(); if| err != nil { return err }; x, err := v(err); use(x); return err }`, same},
		{"declared again with another type", `func f() error { err := e(); if| err != nil { return err }; { x, err := 1, m(); use(x, err) }; return nil }`,
			`func f() error { e()?; { x, err := 1, m(); use(x, err) }; return nil }`},
		{"assigned with another type", `func f() error { err := e(); if| err != nil { return err }; x, err := 1, m(); use(x); return err }`, same},
		{"declared again and not used", `func f() error { err := e(); if| err != nil { return err }; x, err := v(); use(x); return nil }`, same},
		{"the only use", `func f() error { var err error; err = e(); if| err != nil { return err }; return nil }`, same},
		{"another use", `func f() error { var err error; use(err); err = e(); if| err != nil { return err }; return nil }`,
			`func f() error { var err error; use(err); e()?; return nil }`},
		{"a parameter", `func f(err error) error { err = e(); if| err != nil { return err }; return nil }`,
			`func f(err error) error { e()?; return nil }`},
		{"global", `func f() error { globalErr = e(); if| globalErr != nil { return globalErr }; return nil }`, same},
		{"another function's", `func f() error { var err error; g := func() error { err = e(); if| err != nil { return err }; return nil }; use(g); return err }`, same},
		{"in a closure", `func f() { use(func() (int, error) { x, err := v(); if| err != nil { return 0, err }; return x, nil }) }`,
			`func f() { use(func() (int, error) { x := v()?; return x, nil }) }`},
		{"a closure before", `func f() error { var err error; defer func() { use(err) }(); err = e(); if| err != nil { return err }; return nil }`, same},
		{"a pointer before", `func f() error { var err error; defer use(&err); err = e(); if| err != nil { return err }; return nil }`, same},
		{"a closure after it is set", `func f() error { var err error; err = e(); if| err != nil { return err }; err = e(1); use(func() { use(err) }); return nil }`,
			`func f() error { var err error; e()?; err = e(1); use(func() { use(err) }); return nil }`},

		// Named results.
		{"a named result", `func f() (x int, err error) { x, err = v(); if| err != nil { return 0, err }; return x, nil }`,
			`func f() (x int, err error) { x = v()?; return x, nil }`},
		{"a named result and a bare return", `func f() (x int, err error) { x, err = v(); if| err != nil { return 0, err }; return }`, same},
		{"set before a bare return", `func f() (x int, err error) { x, err = v(); if| err != nil { return 0, err }; err = e(); return }`,
			`func f() (x int, err error) { x = v()?; err = e(); return }`},
		{"a bare return before", `func f(b bool) (err error) { if b { return }; err = e(); if| err != nil { return err }; return nil }`,
			`func f(b bool) (err error) { if b { return }; e()?; return nil }`},
		{"recover", `func f() (err error) { defer func() { recover() }(); err = e(); if| err != nil { return err }; return nil }`, same},

		// Loops and jumps.
		{"in a loop", `func f() error { for { x, err := v(); if| err != nil { return err }; use(x) } }`,
			`func f() error { for { x := v()?; use(x) } }`},
		{"a variable of outside the loop", `func f() error { var err error; for { use(err); err = e(); if| err != nil { return err } } }`, same},
		{"used before the loop", `func f() error { var err error; use(err); for { err = e(); if| err != nil { return err } } }`,
			`func f() error { var err error; use(err); for { e()? } }`},
		{"used after the loop", `func f() error { var err error; for range 3 { err = e(); if| err != nil { return err } }; return err }`, same},
		{"a deferred function in the loop", `func f() error { var err error; for { err = e(); if| err != nil { return err }; err = e(1); defer func() { use(err) }() } }`, same},
		{"goto", `func f() error { var err error; again: use(err); err = e(); if| err != nil { return err }; if global > 0 { goto again }; return nil }`, same},
		{"in a case", `func f(n int) error { switch n { case 1: err := e(); if| err != nil { return err }; use(); }; return nil }`,
			`func f(n int) error { switch n { case 1: e()?; use(); }; return nil }`},

		// Variables that keep their value.
		{"a field", `func f(t *T) error { var err error; t.n, err = v(); if| err != nil { return err }; return err }`, same},
		{"a global", `func f() error { _, err := v(); use(err); global, err = v(); if| err != nil { return err }; return nil }`, same},
		{"a variable", `func f() error { var x int; x, err := v(); if| err != nil { return err }; use(x); return nil }`,
			`func f() error { var x int; x = v()?; use(x); return nil }`},
		{"a variable of a closure", `func f() error { var x int; defer func() { use(x) }(); x, err := v(); if| err != nil { return err }; return nil }`, same},
		{"a variable with a pointer", `func f() error { var x int; defer use(&x); x, err := v(); if| err != nil { return err }; return nil }`, same},
		{"a slice of an array", `func f() error { var x [2]int; defer use(x[:]); x, err := a(); if| err != nil { return err }; return nil }`, same},
		{"a method with a pointer", `func f() error { var x T; defer x.pointer(); x, err := st(); if| err != nil { return err }; return nil }`, same},
		{"a method with the value", `func f() error { var x T; defer x.value(); x, err := st(); if| err != nil { return err }; return nil }`,
			`func f() error { var x T; defer x.value(); x = st()?; return nil }`},

		// Lambdas.
		{"in a lambda", `func f() { run(() => { x, err := v(); if| err != nil { return 0, err }; return x, nil }) }`,
			`func f() { run(() => { x := v()?; return x, nil }) }`},
		{"in a lambda that gives a type argument", `func f() { each(n => { x, err := v(n); if| err != nil { return "", err }; return fmt.Sprintf("%d", x), nil }) }`,
			`func f() { each(n => { x := v(n)?; return fmt.Sprintf("%d", x), nil }) }`},
		{"in a lambda with results", `func f() { g := () (int, error) => { x, err := v(); if| err != nil { return 0, err }; return x, nil }; use(g) }`,
			`func f() { g := () (int, error) => { x := v()?; return x, nil }; use(g) }`},
		{"in a lambda with results and another type", `func f() { var g func() any = () any => { err := e(); if| err != nil { return err }; return nil }; use(g) }`, same},
		{"in a lambda without a type", `func f() { g := () => { x, err := v(); if| err != nil { return 0, err }; return x, error(nil) }; use(g) }`, same},
		{"in a lambda without an error", `func f() { var g func() any = () => { err := e(); if| err != nil { return err }; return nil }; use(g) }`, same},
		{"another function's, in a lambda", `func f() error { var err error; g := () => { err = e(); if| err != nil { return err }; return nil }; use(g); return err }`, same},
		{"a lambda before", `func f() error { var err error; defer () => { use(err) }(); err = e(); if| err != nil { return err }; return nil }`, same},
		{"a variable of a lambda", `func f() error { var x int; defer (() => use(x))(); x, err := v(); if| err != nil { return err }; return nil }`, same},

		// The blocks of match.
		{"in a match", `func f(n int) error { match n { 1 => { err := e(); if| err != nil { return err }; use() }, _ => {} }; return nil }`,
			`func f(n int) error { match n { 1 => { e()?; use() }, _ => {} }; return nil }`},
		{"in a match with a value", `func f(n int) error { return match n { 1 => { err := e(); if| err != nil { return err }; return nil }, _ => nil } }`, same},
		{"in a match in one with a value", `func f(n int) error { return match n { 1 => { match n { _ => { err := e(); if| err != nil { return err } } }; return nil }, _ => nil } }`, same},
		{"in a match with a value in another", `func f(n int) error { match n { 1 => { x := match n { _ => { err := e(); if| err != nil { return err }; return nil } }; use(x) }, _ => {} }; return nil }`, same},
		{"in a closure in a match with a value", `func f(n int) error { return match n { 1 => { return func() error { err := e(); if| err != nil { return err }; return nil }() }, _ => nil } }`,
			`func f(n int) error { return match n { 1 => { return func() error { e()?; return nil }() }, _ => nil } }`},

		// Comments.
		{"comment after the call", "func f() error {\n\terr := e() // c\n\tif| err != nil {\n\t\treturn err\n\t}\n\t// d\n\treturn nil\n}",
			"func f() error {\n\te()? // c\n\t// d\n\treturn nil\n}"},
		{"comment and context", "func f() error {\n\terr := e() // c\n\tif| err != nil {\n\t\treturn fmt.Errorf(\"x: %w\", err)\n\t}\n\treturn nil\n}",
			"func f() error {\n\te()? \"x\" // c\n\treturn nil\n}"},
		{"comment before the check", "func f() error {\n\terr := e()\n\t// c\n\tif| err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", same},
		{"comment in the check", "func f() error {\n\terr := e()\n\tif| err != nil { // c\n\t\treturn err\n\t}\n\treturn nil\n}", same},
		{"comment in the assignment", "func f() error {\n\terr /* c */ := e()\n\tif| err != nil {\n\t\treturn err\n\t}\n\treturn nil\n}", same},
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

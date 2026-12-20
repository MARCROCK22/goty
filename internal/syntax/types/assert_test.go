package types_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// assertPrelude has types as those of package testing.
const assertPrelude = ifExprPrelude + `
type (
	T struct{}
	TB interface{ Helper(); Fatalf(format string, args ...any); private() }
	Own struct{ *T }
	Logger struct{}
	Other struct{}
	Shape enum_
)

func (*T) Helper() {}
func (*T) Fatalf(format string, args ...any) {}
func (*T) Run(name string, f func(t *T)) {}
func (*Logger) Fatalf(format string, args ...any) {}
func (Other) Helper() {}
func (Other) Fatalf(args ...any) {}

type enum_ int
enum Sh { Circle(r float64), Empty }
var sh Sh
`

func TestAssert(t *testing.T) {
	const missing = "cannot use assert here: no function around has a parameter such as t *testing.T"
	for _, test := range []struct{ decl, want string }{
		{`func _(t *T) { assert c; assert i == 1 && s != "", s; assert !c, "a" }`, ``},
		{`func _(t TB) { assert c }`, ``},
		{`func _(t Own) { assert c }`, ``},
		{`func (t Own) _() { assert c }`, ``},
		{`func _[P TB](t P) { assert c }`, ``},
		{`func _(t *T) { func() { assert c }() }`, ``},
		{`func _(t *T) { t.Run("a", t => { assert c }) }`, ``},
		{`func _(t *T) { assert sh is Sh.Circle(r) && r > 1; assert sh is Sh.Empty; assert sh is Sh.Circle(_) }`, ``},
		{`func _(t *T) { type B bool; assert B(c) }`, ``},
		{`func _(t *T) { assert s }`, `1:23: non-boolean condition in assert statement`},
		{`func _(t *T) { assert i }`, `1:23: non-boolean condition in assert statement`},
		{`func _(t *T) { assert c, i }`, `1:26: cannot use i (variable of type int) as string value in the message of assert`},
		{`func _(t *T) { assert c, nope }`, `1:26: undefined: nope`},
		{`func _(t *T) { assert nope == 1 }`, `1:23: undefined: nope`},
		{`func _(t *T) { assert s == 1 }`, `1:28: invalid operation: s == 1 (mismatched types string and untyped int)`},
		{`func _(t *T) { assert f1() }; func f1() {}`, `1:23: f1() (no value) used as value`},
		{`func _(t *T) { assert sh is Sh.Circle(r) }`, `1:39: declared and not used: r`},
		{`func _(t *T) { assert sh is Sh.Circle(r) && r > 1; println(r) }`, `1:60: undefined: r`},
		{`func _(t *T) { assert sh is Sh.Circle(r) && r > 1, $"{r}" }`, `1:55: undefined: r`},
		{`func _(t *T) int { assert false }`, `1:33: missing return`},

		{`func _() { assert c }`, `1:12: ` + missing},
		{`func _(x int, l *Logger, o Other) { assert c }`, `1:37: ` + missing},
		{`func _(_ *T) { assert c }`, `1:16: ` + missing},
		{`func _(*T) { assert c }`, `1:14: ` + missing},
		{`func _(t T) { assert c }`, ``},
		{`func _() { var t *T; assert c; _ = t }`, `1:22: ` + missing},
		{`var _ = func() { assert c }`, `1:18: ` + missing},
		{`func _(t *T) { _ = match i { 1 => { assert c; return 1 }, _ => 2 } }`, ``},

		// Before a parenthesis it is the statement, if there is nothing with that name.
		{`func _(t *T) { assert (c); assert(i == 1); assert (sh is Sh.Circle(r) && r > 1); assert (b1)() }; func b1() bool { return c }`, ``},
		{`func _(t *T) { assert (s) }`, `1:23: non-boolean condition in assert statement`},
		{`func _() { assert (c) }`, `1:12: ` + missing},
		{`func _(t *T) { assert (nope) }`, `1:24: undefined: nope`},
		{`func _(t *T) { assert (c, s) }`, `1:16: undefined: assert`},
		{`func _(t *T) { assert (c); assert := (ok bool) => ok; assert (c); assert (s) }`,
			`1:75: cannot use s (variable of type string) as bool value in argument to assert`},
		{`func _() { assert (c); assert(ok: c); assert(c, "a") }; func assert(ok bool, text string = "b") {}`, ``},
		{`func _() { assert (c).b() }; func assert(ok bool) *MyErr { return nil }`, `1:23: assert(c).b undefined (type *MyErr has no field or method b)`},
	} {
		_, errs := checkGotyFile(t, "p_test.gty", assertPrelude+"//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}

	for name, isTest := range map[string]bool{"p.gty": false, "p_test.goty": true, "p_test.gty": true, "test.gty": false, "a_test.b.gty": false} {
		_, errs := checkGotyFile(t, name, assertPrelude+"//line f_test.gty:1:1\nfunc _(t *T) { assert c }\n")
		want := []string{"1:16: assert is only for tests, in files such as x_test.gty"}
		if isTest {
			want = nil
		}
		if !slices.Equal(errs, want) {
			t.Errorf("errors in %s: %q, want %q", name, errs, want)
		}
	}
}

// TestAssertParameter checks which parameter makes the test fail.
func TestAssertParameter(t *testing.T) {
	src := `
func a1(i int, x *T, y TB) { assert true }
func (o Own) b(x *T) { assert true }
func (o Logger) c(x *T) { assert true }
func a2(x *T) {
	assert true
	x.Run("a", y => { assert true; func(x int) { assert true }(1) })
	func(l *Logger, z TB) { assert true }(nil, nil)
	for _, x := range []int{1} { assert x == 1 }
	assert true
}
`
	f, errs := checkGotyFile(t, "p_test.gty", assertPrelude+src)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var got []string
	ast.Inspect(f.file, func(n ast.Node) bool {
		if s, ok := n.(*ast.AssertStmt); ok {
			v := f.info.Asserts[s]
			got = append(got, fmt.Sprint(v.Name(), " ", strings.ReplaceAll(v.Type().String(), "p.", "")))
		}
		return true
	})
	want := []string{"x *T", "o Own", "x *T", "x *T", "y *T", "y *T", "z TB", "x *T", "x *T"}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

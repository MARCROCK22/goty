package types_test

import (
	"strings"
	"testing"
)

func TestGoCalls(t *testing.T) {
	const (
		notCall = "go (...) is for calls of functions, and "
		inside  = "the ? for calls at the same time goes after the parentheses, and is for all of them: go (...)?"
	)
	for _, test := range []struct{ decl, want string }{
		{`func _() { go (f0(), f0()) }`, ``},
		{`func _() { go (f0(), one(), both(), fail()) }`, ``},
		{`func _() error { go (f0(), fail())?; return nil }`, ``},
		{`func _() error { go (fail(), fail())? "ctx"; return nil }`, ``},
		{`func _() error { go (fail(), fail())? err => err; return nil }`, ``},
		{`func _() (int, error) { a, s, b := go (both(), one())?; var _ string = s; return a + b, nil }`, ``},
		{`func _() (int, error) { a, s, err, b := go (both(), one()); var _ string = s; return a + b, err }`, ``},
		{`func _() (int, error) { return go (one(), fail()) }`, ``},
		{`func _() (int, string, int, error) { return go (both(), one())?, nil }`, "1:45: multiple-value go (both(), one())? (value of type (int, string, int)) in single-value context; 1:66: not enough return values\n\thave ((int, string, int), nil)\n\twant (int, string, int, error)"},
		{`func _() error { var n int = go (one(), fail(), f0())?; _ = n + go (f0(), one()); return nil }`, ``},
		{`func _() error { three(go (both(), one())?); return nil }`, ``},
		{`func _() error { println(go (both(), one())?); return nil }`, ``},
		{`func _() { a, err := go (one(), fail()); _, _ = a, err }`, ``},
		{`func _() { a, b := go ((func(x int) int { return x })(1), ((x int) => x)(2)); _, _ = a, b }`, ``},
		{`func _() { a, b := go (same(1), same("a")); var _ int = a; var _ string = b }`, ``},
		{`func _() { ch := make(chan int); go (close(ch), print(1), copy([]int{}, []int{})) }`, ``},
		{`func _() { _ = () => go (one(), f0()) }`, ``},
		{`func _() { _ = () error => { go (one(), fail())?; return nil } }`, ``},
		{`func _(ch chan int, m map[string]func() int) { go (m["a"](), f1(<-ch)) }`, ``},
		{`var a, b = go (one(), same("b"))`, ``},

		{`func _() { go (f0(), 1) }`, `1:22: ` + notCall + `1 is not one`},
		{`func _() { go (f0(), s) }`, `1:22: ` + notCall + `s is not one`},
		{`func _() { go (f0(), int(1)) }`, `1:22: ` + notCall + `int(1) is not one`},
		{`func _() { go (f0(), len("a")) }`, `1:22: ` + notCall + `len("a") is not one`},
		{`func _() { go (go (f0(), f0()), f0()) }`, `1:16: ` + notCall + `go (f0(), f0()) is not one`},
		{`func _() error { go (fail()?, fail()); return nil }`, `1:28: ` + inside},
		{`func _() { go (one(), fail())? }`, `1:30: cannot use ? in a function whose last result is not error`},
		{`func _() error { go (one(), f0())?; return nil }`,
			`1:18: cannot use ? on calls of which none has an error as its last result: go (one(), f0()) (value of type int)`},
		{`func _() error { go (f0(), f0())?; return nil }`,
			`1:18: cannot use ? on calls of which none has an error as its last result: go (f0(), f0()) (no value)`},
		{`func _() { a := go (f0(), f0()) }`, `1:17: go (f0(), f0()) (no value) used as value; 1:12: declared and not used: a`},
		{`func _() { a := go (one(), one()); _ = a }`, `1:17: assignment mismatch: 1 variable but go (one(), one()) returns 2 values`},
		{`func _() error { a := go (both(), one())?; _ = a; return nil }`, `1:23: assignment mismatch: 1 variable but go (both(), one())? returns 3 values`},
		{`func _() { go (nope(), f0()) }`, `1:16: undefined: nope`},
		{`func _() { a, b := go (nope(), f0()); _, _ = a, b }`, `1:24: undefined: nope`},
		{`func _() { go (f1("a"), f0()) }`, `1:19: cannot use "a" (untyped string constant) as int value in argument to f1`},
		{`func _() { _ = 1 + go (one(), one()) }`, `1:20: multiple-value go (one(), one()) (value of type (int, int)) in single-value context`},
		{`const k = go (one(), f0())`, `1:11: go (one(), f0()) (value of type int) is not constant`},
		{`func _(p *T) { go (p?.m(), f0()) }`, `1:20: a call after ?. cannot be in go (...), since there may be nothing to call: do it in a function literal`},
		{`func _() int { return go (one(), fail()) ?? 1 }`, `1:23: the left of ?? cannot be go (...): put its results in variables`},
	} {
		_, errs := checkGotyDecl(t, `func f0() {}
func f1(int) {}
func one() int { return 1 }
func both() (int, string, error) { return 1, "", nil }
func fail() error { return nil }
func three(int, string, int) {}
func same[T any](x T) T { return x }
type T struct{}
func (*T) m() {}
//line f:1:1
`+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// goForPrelude has what the tests of go for use.
const goForPrelude = `package p
func f0() {}
func f1(int) {}
func one() int { return 1 }
func fail() error { return nil }
func get(int) (int, error) { return 0, nil }
func ptr(int) (*T, error) { return nil, nil }
func both() (int, string, error) { return 1, "", nil }
func two() (int, string) { return 1, "" }
func seq(func(int, string) bool) {}
func open() (*T, error) { return nil, nil }
type T struct{ n int; inner struct{ m int }; *E }
type E struct{ k int }
func (*T) Close() error { return nil }
func (*T) Error() string { return "" }
type Q struct{}
func (Q) Close() {}
enum Shape { Circle(r int), Dot }
func typeOf(...any) {}
var xs []int
var m map[string]T
var ch chan string
var global int
var gt T
//line f:1:1
`

func TestGoForType(t *testing.T) {
	for _, tt := range []struct{ expr, want string }{
		{`go for _, x := range xs { get(x) }`, "([]int, error)"},
		{`go for _, x := range xs { x * 2 }`, "[]int"},
		{`go for range xs { "a" }`, "[]string"},
		{`go for range xs { 1.5 }`, "[]float64"},
		{`go for range xs { one() }`, "[]int"},
		{`go for range xs { ptr(1)? }`, "([]*T, error)"},
		{`go for range xs { fail() }`, "error"},
		{`go for range 3 { fail() }`, "error"},
		{`go for i := range 3 { i }`, "[]int"},
		{`go(2) for k, v := range m { v.n + len(k) }`, "[]int"},
		{`go(one()) for s := range ch { s }`, "[]string"},
		{`go for i, s := range seq { println(i, s); return s }`, "[]string"},
		{`go for i, r := range "abc" { r + rune(i) }`, "[]rune"},
		{`go for _, x := range [2]int{} { x }`, "[]int"},
		{`go for _, x := range &[2]int{} { x }`, "[]int"},
		{`go for _, x := range xs { return x }`, "[]int"},
		{`go for _, x := range xs { if x > 1 { return x, nil }; return get(x) }`, "([]int, error)"},
		{`go for _, x := range xs { if x > 1 { return fail() }; return x }`, "([]int, error)"},
		{`go for _, x := range xs { if x > 1 { return 0, gt.Close() }; return x }`, "([]int, error)"},
		{`go for _, x := range xs { if x > 1 { return 0, &gt }; return x }`, "([]int, error)"},
		{`go for _, x := range xs { y := get(x)?; return y }`, "([]int, error)"},
		{`go for _, x := range xs { use b := open()?; return x + b.n }`, "([]int, error)"},
		{`go for _, x := range xs { if x > 1 { return nil }; return ptr(x)? }`, "([]*T, error)"},
		{`go for _, x := range xs { if x > 1 { return nil, fail() }; return ptr(x)? }`, "([]*T, error)"},
		{`go for _, x := range xs { if x > 1 { return nil }; return fail() }`, "error"},
		{`go for _, x := range xs { if x > 1 { return nil }; fail()? }`, "error"},
		{`go for _, x := range xs { if x > 1 { return }; fail()? }`, "error"},
		{`go for _, x := range xs { if x > 1 { continue }; fail()? }`, "error"},
		{`go for _, x := range xs { match x { 1 => 2, _ => 3 } }`, "[]int"},
		{`go for _, x := range xs { match x { 1 => get(x)?, _ => { f1(x); return 3 } } }`, "([]int, error)"},
		{`go for _, x := range xs { return match x { 1 => nil, _ => &gt } }`, "[]*T"},
		{`go for _, x := range xs { return match x { 1 => nil, _ => fail() } }`, "error"},
		{`go for _, x := range xs { () => x }`, "[]func() int"},
		{`go for _, x := range xs { if x > 1 { return Shape.Dot }; return Shape.Circle(x) }`, "[]Shape"},
		{`go for _, x := range xs { go for _, y := range xs { get(x + y) }? }`, "([][]int, error) ([]int, error)"},
		{`go for _, x := range xs { if x > 1 { return x }; panic("a") }`, "[]int"},
		{`(go for _, x := range xs { get(x) })`, "([]int, error)"},
	} {
		file, errs := checkGotySrc(t, goForPrelude+"var _ = func() { typeOf("+tt.expr+") }\n")
		got := ""
		if file.file != nil {
			got = nodeTypes[*ast.GoForExpr](file.info, file.file)
		}
		if len(errs) > 0 || got != tt.want {
			t.Errorf("%s:\n\tgot  %s %v\n\twant %s", tt.expr, got, errs, tt.want)
		}
	}
}

func TestGoForErrors(t *testing.T) {
	for _, tt := range []struct{ decl, want string }{
		{`func _() { go for _, x := range xs { f1(x) } }`, ``},
		{`func _() { go for _, x := range xs { get(x) } }`, ``},
		{`func _() { go for _, x := range xs { both() ; _ = x } }`, ``},
		{`func _() { go for range xs { both() } }`, ``},
		{`func _() error { go for range xs { both() }?; return nil }`, ``},
		{`func _() error { go for range xs { fail() }?; return nil }`, ``},
		{`func _() error { go for range xs { fail() }? "ctx"; return nil }`, ``},
		{`func _() error { return go for range xs { fail() } }`, ``},
		{`func _() ([]int, error) { return go for _, x := range xs { get(x) } }`, ``},
		{`func _() ([]int, error) { return go for _, x := range xs { get(x) }?, nil }`, ``},
		{`func _() { a, err := go for _, x := range xs { get(x) }; _, _ = a, err }`, ``},
		{`func _() { typeOf(go for _, x := range xs { get(x) }) }`, ``},
		{`func _() { go for _, x := range xs { xs[x] = 1 } }`, ``},
		{`func _() { go for k, x := range m { m[k] = x } }`, ``},
		{`func _(p *T) { go for _, x := range xs { p.n = x; gt.k = x; p.inner.m = x; *p = T{}; (*p).n = 1 } }`, ``},
		{`func _() { go for _, x := range xs { n := x; n++; n += 2; x = 3; var t T; t.n = x; t.inner.m = n; func() { n = 2 }() } }`, ``},
		{`func _() { go for _, x := range xs { a, err := get(x); if a, err := get(a); err != nil { a = 1; err = nil; _ = a }; _, _ = a, err } }`, ``},
		{`var a = go for _, x := range xs { x }`, ``},
		{`var b, err = go for _, x := range xs { y := get(x)?; return y }`, ``},
		{`func _() { l: go for _, x := range xs { m: for { if x > 1 { break m }; continue }; goto l2; l2: }; goto l }`, ``},
		{`func _() error { go for range xs { errdefer f0(); fail()? }?; return nil }`, ``},
		{`func _() { go for _, x := range xs { match x { 1 => f0(), _ => { return } } } }`, ``},
		{`func _() { go for _, x := range xs { if x > 1 { return }; f0() } }`, ``},
		{`func _() { go for _, x := range xs { return x } }`, ``},
		{`func _[X any](l []X, f func(X) error) error { go for _, x := range l { f(x) }?; return nil }`, ``},
		{`func _[X any](l []X) []X { return go for _, x := range l { x } }`, ``},

		{`func _() { go for _, x := range xs { total += x } }`,
			`1:38: undefined: total`},
		{`func _() { total := 0; go for _, x := range xs { total += x }; _ = total }`,
			`1:50: cannot assign to total in the body of go for: total is not of the element, and all of them would do it at the same time`},
		{`func _() { total := 0; go for _, x := range xs { func() { total++ }(); _ = x }; _ = total }`,
			`1:59: cannot assign to total in the body of go for: total is not of the element, and all of them would do it at the same time`},
		{`func _() (total int) { go for _, x := range xs { total = x }; return }`,
			`1:50: cannot assign to total in the body of go for: total is not of the element, and all of them would do it at the same time`},
		{`func _() { go for _, x := range xs { global = x } }`,
			`1:38: cannot assign to global in the body of go for: global is not of the element, and all of them would do it at the same time`},
		{`func _() { var t T; go for _, x := range xs { t.n = x; t.inner.m = x; (t).n++ } }`,
			`1:47: cannot assign to t.n in the body of go for: t is not of the element, and all of them would do it at the same time; 1:56: cannot assign to t.inner.m in the body of go for: t is not of the element, and all of them would do it at the same time; 1:71: cannot assign to (t).n in the body of go for: t is not of the element, and all of them would do it at the same time`},
		{`func _() { go for _, x := range xs { gt.inner.m, xs[0] = x, x } }`,
			`1:38: cannot assign to gt.inner.m in the body of go for: gt is not of the element, and all of them would do it at the same time`},
		{`func _() { var p *int; go for range xs { p ??= new(int) }; _ = p }`,
			`1:42: cannot assign to p in the body of go for: p is not of the element, and all of them would do it at the same time`},
		{`func _() { i := 0; go for range xs { for i = range 3 { } }; _ = i }`,
			`1:42: cannot assign to i in the body of go for: i is not of the element, and all of them would do it at the same time`},
		{`func _() { go for _, x := range xs { go for _, y := range xs { x = y } } }`,
			`1:64: cannot assign to x in the body of go for: x is not of the element, and all of them would do it at the same time; 1:22: declared and not used: x`},
		{`func _() { go(0) for range xs { f0() } }`,
			`1:15: the limit of go for must be at least 1, and is 0: no element could run`},
		{`func _() { go(-1) for range xs { f0() } }`,
			`1:15: the limit of go for must be at least 1, and is -1: no element could run`},
		{`func _() { go(1.5) for range xs { f0() } }`,
			`1:15: 1.5 (untyped float constant) truncated to int`},
		{`func _() { go("a") for range xs { f0() } }`,
			`1:15: cannot convert "a" (untyped string constant) to type int`},
		{`func _() { go(nope) for range xs { f0() } }`,
			`1:15: undefined: nope`},
		{`func _() { go(8.0) for range xs { f0() } }`, ``},
		{`func _() { const big uint64 = 1 << 63; go(big) for range xs { f0() } }`,
			`1:43: big (constant 9223372036854775808 of type uint64) overflows int`},
		{`func _(n uint8) { go(n) for range xs { f0() } }`, ``},
		{`func _() { go for range xs { break } }`,
			`1:30: break cannot end a go for, whose elements are all running: return an error for no other one to start`},
		{`func _() { for { go for range xs { for { break }; break } } }`,
			`1:51: break cannot end a go for, whose elements are all running: return an error for no other one to start`},
		{`func _() { go for _, x := range xs { if x > 1 { continue }; f0() } }`, ``},
		{`func _() { a := go for _, x := range xs { if x > 1 { continue }; return x }; _ = a }`,
			`1:54: the element has no value here, and others have one: return it`},
		{`func _() { a := go for _, x := range xs { if x > 1 { return }; return x }; _ = a }`,
			`1:54: the element has no value here, and others have one: return it`},
		{`func _() { a := go for _, x := range xs { if x > 1 { return x } }; _ = a }`,
			`1:65: missing return`},
		{`func _() { a := go for _, x := range xs { if x > 1 { "a" } else if x > 2 { f0() } else { "b" } }; _ = a }`,
			`1:43: an if that begins a statement has no value: write return if … for the value of the element`},
		{`func _() error { return go for _, x := range xs { if x > 1 { fail()? } else { get(x)? } } }`, ``},
		{`func _() { go for _, x := range xs { if x > 1 { "a" } else { f0() } } }`,
			`1:49: "a" (untyped string constant) is not used`},
		{`func _() { go for _, x := range xs { match x { 1 => { return 1 }, _ => f0() } } }`,
			`1:79: missing return`},
		{`func _() { go for _, x := range xs { match x { 1 => { return 1 }, _ => { return 2 } } } }`, ``},
		{`func _() { go for _, x := range xs { match x { 1 => { return 1 }, _ => panic("a") } } }`, ``},
		{`func _() { a, err := go for _, x := range xs { if x > 1 { return &gt }; return x }; _, _ = a, err }`,
			`1:66: &gt (value of type *T) is an error, and others give a value of type int: return it after a value, or convert it to error`},
		{`func _() { a, err := go for _, x := range xs { if x > 1 { return 0, &gt }; return x }; _, _ = a, err }`, ``},
		{`func _() { a, err := go for _, x := range xs { if x > 1 { return error(&gt) }; return x }; _, _ = a, err }`, ``},
		{`func _() { a := go for _, x := range xs { return match x { 1 => { continue }, _ => 1 } }; _ = a }`,
			`1:67: continue cannot be in a block that gives an arm of match its value; 1:76: missing return`},
		{`func _() { l: for { go for range xs { break l; continue l; goto l } } }`,
			`1:45: invalid break label l; 1:57: invalid continue label l; 1:65: label l not declared; 1:12: label l declared and not used`},
		{`func _() { go for range xs { fail()? } }`,
			`1:36: the error would be lost: put a ? after the body of go for, or give its error to a variable`},
		{`func _() { go for range xs { return fail() } }`,
			`1:37: the error would be lost: put a ? after the body of go for, or give its error to a variable`},
		{`func _() { go for _, x := range xs { return x, nil } }`, ``},
		{`func _() { go for range xs { use t := open()?; _ = t } }`,
			`1:45: the error would be lost: put a ? after the body of go for, or give its error to a variable`},
		{`func _() { go for range xs { use t := &gt; _ = t } }`,
			`1:34: the error would be lost: put a ? after the body of go for, or give its error to a variable`},
		{`func _() { go for range xs { use t := Q{}; _ = t } }`, ``},
		{`func _() { go for range xs { fail()? }? }`,
			`1:39: cannot use ? in a function whose last result is not error`},
		{`func _() error { go for range xs { f0() }?; return nil }`,
			`1:21: cannot use ? on a go for whose body never gives an error`},
		{`func _() error { a := go for _, x := range xs { x }?; _ = a; return nil }`,
			`1:26: cannot use ? on a go for whose body never gives an error`},
		{`func _() { a := go for _, x := range xs { get(x) }; _ = a }`,
			`1:17: assignment mismatch: 1 variable but go for _, x := range xs {…} gives 2 values`},
		{`func _() { a := go for range xs { f0() }; _ = a }`,
			`1:17: go for range xs {…} (no value) used as value`},
		{`func _() error { a := go for range xs { fail() }?; _ = a; return nil }`,
			`1:23: go for range xs {…}? (no value) used as value`},
		{`func _() { a := go for range xs { two() }; _ = a }`,
			`1:35: each element of go for has one value, or one and an error, and not 2`},
		{`func _() { a := go for range xs { both() }; _ = a }`,
			`1:35: each element of go for has one value, or one and an error, and not 3`},
		{`func _() { a := go for range xs { return 1, 2, 3 }; _ = a }`,
			`1:42: each element of go for has one value, or one and an error, and not 3`},
		{`func _() { a := go for _, x := range xs { if x > 1 { return "a" }; return x }; _ = a }`,
			`1:75: the body of go for returns values of different types: untyped string and int`},
		{`func _() { a := go for _, x := range xs { if x > 1 { return "a" }; return nil }; _ = a }`,
			`1:75: the body of go for returns values of different types: untyped string and nil`},
		{`func _() { a := go for range xs { nil }; _ = a }`,
			`1:35: cannot infer the type that the body of go for returns from nil`},
		{`func _() { a := go for range xs { return nil }; _ = a }`,
			`1:42: cannot infer the type that the body of go for returns from nil`},
		{`func _() { a := go for range xs { y => y }; _ = a }`,
			`1:35: cannot infer the type of y: write it, as in (y int) => y`},
		{`func _() { go for range xs { () => 1 } }`,
			`1:30: () => 1 (value of type func() int) is not used`},
		{`func _() error { go for range xs { () => 1 }?; return nil }`,
			`1:36: () => 1 (value of type func() int) is not used`},
		// If it is not known whether an element can give an error, nothing speaks of one that lacks.
		{`func _() { a, err := go for _, x := range xs { if x > 1 { return 1 }; return nope(x) }; _, _ = a, err }`,
			`1:78: undefined: nope`},
		{`func _() ([]int, error) { return go for _, x := range xs { match x { 1 => { return 0, fail() }, _ => 3 } } }`,
			`1:84: a return statement in an arm of match has one value, that of the arm, and not 2`},
		{`func _() { a := go for range xs { panic("a") }; _ = a }`,
			`1:17: go for range xs {…} (no value) used as value`},
		{`func _() { a := go for range xs { int }; _ = a }`,
			`1:35: int (type) is not an expression`},
		{`func _() { a := go for range xs { len }; _ = a }`,
			`1:35: len (built-in) must be called`},
		{`func _() { a := go for range xs { nope }; _ = a }`,
			`1:35: undefined: nope`},
		{`func _() { a := go for range xs { return nope }; _ = a + 1 }`,
			`1:42: undefined: nope`},
		{`func _() { a := go for _, x := range xs { nope(); return x }; _ = a + 1 }`,
			`1:43: undefined: nope; 1:67: invalid operation: a + 1 (mismatched types []int and untyped int)`},
		{`func _() { go for _, x := range xs { x } }`,
			`1:38: x (variable of type int) is not used`},
		{`func _() error { go for _, x := range xs { x }?; return nil }`,
			`1:44: x (variable of type int) is not used`},
		{`func _() { go for range xs { errdefer f0(); f0() } }`,
			`1:30: cannot use errdefer in the body of a go for that never gives an error`},
		{`func _() { go for i, x := range xs { y := 1 } }`,
			`1:19: declared and not used: i; 1:22: declared and not used: x; 1:38: declared and not used: y`},
		{`func _() { go for _, _ := range xs { f0() } }`,
			`1:24: no new variables on left side of :=`},
		{`func _() { go for x := range 1.5 { f1(x) } }`,
			`1:30: cannot range over 1.5 (untyped float constant)`},
		{`func _() { go for x := range f0 { f1(x) } }`,
			`1:30: cannot range over f0 (value of type func()): func must be func(yield func(...) bool): wrong argument count`},
		{`func _() { go for a, b := range ch { f0() } }`,
			`1:22: range over ch (variable of type chan string) permits only one iteration variable; 1:19: declared and not used: a`},
		{`func _() { a := go for _, x := range xs { get(x) } ?? nil; _ = a }`,
			`1:17: the left of ?? cannot be go for: put its value in a variable`},
		{`func _() { a := go for _, x := range xs { get(x) }?; _ = a }`,
			`1:51: cannot use ? in a function whose last result is not error`},
		{`func _() { _ = 1 + go for _, x := range xs { get(x) } }`,
			`1:20: multiple-value go for _, x := range xs {…} (value of type ([]int, error)) in single-value context`},
		{`const k = go for range xs { 1 }`,
			`1:11: go for range xs {…} (value of type []int) is not constant`},
		{`var c = go for i := range xs { c }`,
			`1:16: declared and not used: i; 1:5: initialization cycle: c refers to itself`},
		{`var d = go for i := range xs { fail()? }?`,
			`1:41: cannot use ? outside a function; 1:16: declared and not used: i; 1:9: go for i := range xs {…}? (no value) used as value`},
		{`func _() { a := go for range xs { fail(), 1 }; _ = a }`,
			`f:1:35: expected 1 expression`},
		{`func _() { a := go for range xs { return fail(), fail() }; _ = a }`,
			`1:42: the value of an element of go for cannot be an error, which is that of the element`},
		{`func _() { a := go for range xs { return fail(), 1 }; _ = a }`,
			`1:42: each element of go for has one value, or one and an error, and not 2`},
		{`func _() { a, err := go for _, x := range xs { match x { 1 => fail()?, _ => f0() } }; _, _ = a, err }`,
			`1:63: fail()? (no value) used as value; 1:77: f0() (no value) used as value`},
		{`func _() error { go for _, x := range xs { match x { 1 => fail()?, _ => f0() } }?; return nil }`, ``},
		{`func _() { a := (go for _, x := range xs { Shape.Circle(x) }); _ = a[0] == Shape.Dot }`, ``},
		{`func _() { go for _, x := range xs { defer f1(x); recover() } }`, ``},
	} {
		_, errs := checkGotySrc(t, goForPrelude+tt.decl+"\n")
		if got := strings.Join(errs, "; "); got != tt.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", tt.decl, got, tt.want)
		}
	}
}

package types_test

import (
	"errors"
	"fmt"
	"go/token"
	"strings"
	"sync"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const ifExprPrelude = `package p

import "unsafe"

var _ unsafe.Pointer

type (
	MyErr   struct{ n int }
	Iface   interface{ M() }
	Iface2  interface{ M(); N() }
	T1      struct{}
	T2      struct{}
	Func    func()
	Func2   func()
	Num     interface{ ~int | ~float64 }
	Celsius float64
)

func (*MyErr) Error() string { return "" }
func (T1) M()                {}
func (T2) M()                {}
func (T2) N()                {}

var (
	c, d  bool
	i, j  int
	i8    int8
	u     uint
	f     float64
	s     string
	m     map[string]int
	e     error
	me    *MyErr
	t1    T1
	t2    T2
	if1   Iface
	if2   Iface2
	fn    Func
	fn2   Func2
	ch    chan int
	rch   <-chan int
	bs    []byte
	deg   Celsius
)

func id[T any](x T) T      { return x }
func two[T any](x, y T) T  { return x }
func takesAny(...any)      {}
func takesErr(error) int   { return 0 }
func takesF(float64) int   { return 0 }
func mapper[T, U any](x T, f func(T) U) U { return f(x) }

func try0() error                          { return nil }
func try1() (int, error)                   { return 0, nil }
func try2() (int, string, error)           { return 0, "", nil }
func tryFn() (func(int) (*S1, error), error) { return nil, nil }
func tryID[T any](x T) (T, error)          { return x, nil }
func two2(int, string) int                 { return 0 }

type Func3 func(error) error

type S1 struct{ n int }

func (*S1) try() (S1, error) { return S1{}, nil }
`

// TestIfExprType tests the type that an if expression gets. The code of each
// case is the body of a function, with the if expressions to look at between
// "if" and the end, in order of appearance.
func TestIfExprType(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		// All the same type.
		{`x := if c { i } else { j }; _ = x`, "int"},
		{`x := if c { s } else if d { "b" } else { "c" }; _ = x`, "string string"},
		{`var x = if c { me } else { nil }; _ = x`, "*MyErr"},
		{`x := if c { nil } else { me }; _ = x`, "*MyErr"},
		{`x := (if c { (i) } else { (if d { j } else { 0 }) }); _ = x`, "int int"},

		// Untyped branches.
		{`x := if c { 1 } else { 2 }; _ = x`, "int"},
		{`x := if c { 1 } else { 2.5 }; _ = x`, "float64"},
		{`x := if c { 'a' } else { 1 }; _ = x`, "rune"},
		{`x := if c { 1 } else { 2i }; _ = x`, "complex128"},
		{`x := if c { "a" } else { "b" }; _ = x`, "string"},
		{`x := if c { i == j } else { true }; _ = x`, "bool"},
		{`x := if c { 1 } else { f }; _ = x`, "float64"},
		{`x := if c { deg } else { 0 }; _ = x`, "Celsius"},
		{`x := if c { 1 } else if d { 2.5 } else { deg }; _ = x`, "Celsius Celsius"},
		{`x := if c { 1 << u } else { 2 }; _ = x`, "int"},

		// A type that can hold all of them.
		{`x := if c { t1 } else { if1 }; _ = x`, "Iface"},
		{`x := if c { if2 } else { if1 }; _ = x`, "Iface"},
		{`x := if c { me } else { e }; _ = x`, "error"},
		{`x := if c { ch } else { rch }; _ = x`, "<-chan int"},
		{`x := if c { fn } else { func() {} }; _ = x`, "Func"},
		{`x := if c { func() {} } else { fn }; _ = x`, "func()"},
		{`x := if c { fn } else if d { func() {} } else { fn2 }; _ = x`, "func() func()"},
		{`x := if c { t1 } else if d { t2 } else { if1 }; _ = x`, "Iface Iface"},
		{`x := if c { 1 } else { any(s) }; _ = x`, "any"},

		// A variable that has a type.
		{`var x any = if c { 1 } else { "a" }; _ = x`, "any"},
		{`var x Iface = if c { t1 } else { t2 }; _ = x`, "Iface"},
		{`var x Iface = if c { t1 } else if d { t2 } else { nil }; _ = x`, "Iface Iface"},
		{`var x Iface; x = if c { t1 } else { t2 }; _ = x`, "Iface"},
		{`var x Iface; x, i = if c { t1 } else { t2 }, 1; _ = x`, "Iface"},
		{`var x float32 = if c { 1 } else { 2 }; _ = x`, "float32"},
		{`var x float32 = -(if c { 1 } else { 2.5 }) * 3; _ = x`, "float32"},
		{`var x uint8 = (if c { 1 } else { 2 }) << u; _ = x`, "uint8"},
		{`f = if c { 1 } else { if d { 2 } else { 3 } }`, "float64 float64"},
		{`takesAny(if c { 1 } else { "a" })`, "any"},
		{`takesErr(if c { nil } else { me })`, "error"},
		{`takesF(if c { 1 } else { 2 })`, "float64"},
		{`ch <- if c { 1 } else { 2 }`, "int"},
		{`_ = []any{if c { 1 } else { s }}`, "any"},
		{`_ = []float64{0: if c { 1 } else { 2 }}`, "float64"},
		{`_ = map[any]error{if c { 1 } else { s }: if d { nil } else { me }}`, "any error"},
		{`_ = struct{ a error; b any }{if c { nil } else { me }, if d { 1 } else { s }}`, "error any"},
		{`_ = struct{ a error }{a: if c { nil } else { me }}`, "error"},
		{`var x map[any]int; _ = x[if c { 1 } else { s }]`, "any"},
		{`var x map[any]int; delete(x, if c { 1 } else { s })`, "any"},
		{`_ = append([]any{}, if c { 1 } else { s })`, "any"},
		{`panic(if c { 1 } else { s })`, "interface{}"},
		{`_ = func() error { return if c { nil } else { me } }`, "error"},
		{`_ = func() (int, error) { return 1, if c { nil } else { me } }`, "error"},
		{`var x func(int) int = if c { id } else { func(x int) int { return x } }; _ = x`, "func(int) int"},

		// Conversions.
		{`_ = error(if c { nil } else { me })`, "error"},
		{`_ = float32(if c { 1 } else { 2.5 })`, "float32"},
		{`_ = float32(if c { i } else { j })`, "int"},
		{`_ = []byte(if c { "a" } else { "b" })`, "string"},
		{`_ = []byte(if c { "a" } else { s })`, "string"},
		{`_ = string(if c { 'a' } else { 'b' })`, "rune"},
		{`_ = string(if c { "a" } else { "b" })`, "string"},

		// Operands.
		{`_ = (if c { 1 } else { 2 }) + i8`, "int8"},
		{`_ = i8 + if c { 1 } else { 2 }`, "int8"},
		{`_ = 1.5 * if c { 1 } else { f }`, "float64"},
		{`_ = 1.5 * if c { 1 } else { 2 }`, "float64"},
		{`_ = e == if c { nil } else { me }`, "*MyErr"},
		{`_ = i << if c { 1 } else { 2 }`, "int"},
		{`_ = s[if c { 1 } else { 2 }]`, "int"},
		{`_ = s[if c { 1 } else { 2 }:if d { u } else { 9 }]`, "int uint"},
		{`_ = make([]int, if c { 1 } else { 2 })`, "int"},
		{`_ = len(if c { "a" } else { "b" })`, "string"},
		{`_ = min(if c { 1 } else { 2 }, f)`, "float64"},
		{`_ = (if c { m } else { nil })["a"]`, "map[string]int"},
		{`(if c { t1 } else { t1 }).M()`, "T1"},
		{`(if c { fn } else { nil })()`, "Func"},
		{`_ = !if c { d } else { i == 1 }`, "bool"},
		{`_ = -if c { i } else { 1 }`, "int"},
		{`_ = <-if c { ch } else { nil }`, "chan int"},
		{`_ = *if c { me } else { nil }`, "*MyErr"},
		{`_, _ = (if c { any(1) } else { nil }).(int)`, "any"},
		{`i += if c { 1 } else { 2 }`, "int"},
		{`f *= if c { 1 } else { 2 }`, "float64"},
		{`_ = new(if c { 1 } else { 2 })`, "int"},

		// Type arguments.
		{`_ = id(if c { 1 } else { 2 })`, "int"},
		{`_ = id(if c { i8 } else { 2 })`, "int8"},
		{`_ = two(f, if c { 1 } else { 2 })`, "float64"},
		{`_ = id[any](if c { 1 } else { s })`, "any"},
		{`_ = mapper(1, if c { func(x int) string { return s } } else { nil })`, "func(int) string"},
		{`_ = mapper(if c { 1 } else { 2 }, func(x int) string { return s })`, "int"},

		// Statements.
		{`if if c { d } else { true } {}`, "bool"},
		{`for (if c { d } else { i == j }) {}`, "bool"},
		{`for range if c { 1 } else { 2 } {}`, "int"},
		{`for range if c { s } else { "" } {}`, "string"},
		{`for x := range if c { ch } else { rch } { _ = x }`, "<-chan int"},
		{`for i8 = range if c { 3 } else { 5 } {}`, "int8"},
		{`switch if c { 1 } else { 2 } { case 1: }`, "int"},
		{`switch f { case if c { 1 } else { 2 }: }`, "float64"},
		{`switch { case if c { d } else { true }: }`, "bool"},
		{`switch (if c { any(1) } else { nil }).(type) {}`, "any"},
		{`go takesF(if c { 1 } else { 2 })`, "float64"},
		{`select { case ch <- if c { 1 } else { 2 }: default: }`, "int"},

		// Init statements and scopes.
		{`x := if v, ok := m[s]; ok { v } else { 0 }; _ = x`, "int"},
		{`x := if v, ok := m[s]; ok { v } else if w := v + 1; w > 0 { w } else { v }; _ = x`, "int int"},
		{`x := if y := f; y > 0 { if y := s; y != "" { len(y) } else { 1 } } else { 2 }; _ = x`, "int int"},

		// Function literals with more of them.
		{`x := if c { func() any { return if d { 1 } else { s } } } else { nil }; _ = x`, "func() any any"},
	} {
		info, errs := checkGoty(t, test.code)
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		if got := nodeTypes[*ast.IfExpr](info.info, info.file); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestIfExprTypeParams tests if expressions in generic functions.
func TestIfExprTypeParams(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`func _[T Num](x, y T) T { return if c { x } else { 1 } }`, "T"},
		{`func _[T Num](x, y T) T { z := if c { 1 } else { y }; return z }`, "T"},
		{`func _[T Num](x, y T) T { return T(if c { 1 } else { 2 }) }`, "T"},
		{`func _[T any](x *T) *T { return if c { nil } else { x } }`, "*T"},
		{`func _[T any](x T) any { return if c { nil } else { x } }`, "any"},
		{`var x = if c { 1 } else { 2 }`, "int"},
		{`var x, y = if c { y } else { 2 }, f`, "float64"},
		{`var _ error = if c { nil } else { me }`, "error"},
		{`type S struct { a [unsafe.Sizeof(if c { i8 } else { 1 })]int }`, "int8"},
	} {
		info, errs := checkGotyDecl(t, test.code)
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		if got := nodeTypes[*ast.IfExpr](info.info, info.file); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestIfExprErrors tests the errors in if expressions: each one once, at its
// place.
func TestIfExprErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`x := if c { 1 } else { "a" }; _ = x`, `1:6: the branches of the if expression have different types: untyped int and untyped string`},
		{`x := if c { i } else { s }; _ = x + 1`, `1:6: the branches of the if expression have different types: int and string`},
		{`x := if c { i } else if d { j } else { s }; _ = x`, `1:6: the branches of the if expression have different types: int and string`},
		{`x := if c { i } else if d { 1.5 } else { s }; _ = x`, `1:6: the branches of the if expression have different types: int and string`},
		{`x := if c { t1 } else { t2 }; _ = x`, `1:6: the branches of the if expression have different types: T1 and T2`},
		{`x := if c { nil } else { i }; _ = x`, `1:6: the branches of the if expression have different types: nil and int`},
		{`x := if c { nil } else { nil }; _ = x`, `1:6: use of untyped nil in assignment`},
		{`_ = i + if c { 1 } else { s }`, `1:9: the branches of the if expression have different types: untyped int and string`},
		{`_ = id(if c { i } else { s })`, `1:8: the branches of the if expression have different types: int and string`},
		{`_ = float64(if c { i } else { s })`, `1:13: the branches of the if expression have different types: int and string`},
		{`_ = (if c { i } else { s }).x`, `1:6: the branches of the if expression have different types: int and string`},
		{`_ = if c { i } else { if d { 1 } else { s } }`, `1:5: the branches of the if expression have different types: int and string`},
		{`if if c { d } else { i } {}`, `1:4: the branches of the if expression have different types: bool and int`},
		{`for range if c { i } else { s } {}`, `1:11: the branches of the if expression have different types: int and string`},
		{`switch if c { i } else { s } { case 1: }`, `1:8: the branches of the if expression have different types: int and string`},
		{`x := if i { 1 } else { 2 }; _ = x`, `1:9: non-boolean condition in if expression`},
		{`x := if c { nope } else { 2 }; x = "a"; _ = x`, `1:13: undefined: nope; 1:36: cannot use "a" (untyped string constant) as int value in assignment`},
		{`x := if c { nope } else { nope2 }; x = "a"; _ = x`, `1:13: undefined: nope; 1:27: undefined: nope2`},
		{`i = if c { nope } else { nil }`, `1:12: undefined: nope; 1:26: cannot use nil as int value in assignment`},
		{`i = if c { nope } else { "a" }`, `1:12: undefined: nope; 1:26: cannot use "a" (untyped string constant) as int value in assignment`},
		{`i = if c { nope } else if d { s } else { 1 }`, `1:12: undefined: nope; 1:31: cannot use s (variable of type string) as int value in assignment`},
		{`_ = i + if c { nope } else { 1 }`, `1:16: undefined: nope`},
		{`i = if c { 1 } else { "a" }`, `1:23: cannot use "a" (untyped string constant) as int value in assignment`},
		{`i = if c { 1 } else { 1.5 }`, `1:23: cannot use 1.5 (untyped float constant) as int value in assignment (truncated)`},
		{`i8 = if c { 1 } else { 300 }`, `1:24: cannot use 300 (untyped int constant) as int8 value in assignment (overflows)`},
		{`x := if c { i8 } else { 300 }; _ = x`, `1:25: cannot use 300 (untyped int constant) as int8 value in assignment (overflows)`},
		{`i = if c { f } else if d { s } else { 1 }`, `1:12: cannot use f (variable of type float64) as int value in assignment; 1:28: cannot use s (variable of type string) as int value in assignment`},
		{`takesErr(if c { me } else { t1 })`, `1:29: cannot use t1 (variable of struct type T1) as error value in argument to takesErr: T1 does not implement error (missing method Error)`},
		{`_ = (if c { nil } else { nil }) == nil`, `1:36: invalid operation: (if c { nil } else { nil }) == nil (operator == not defined on untyped nil); 1:6: use of untyped nil in if expression`},
		{`_ = me == if c { nil } else { nil }`, `1:11: use of untyped nil in if expression`},
		{`_ = i + if c { t1 } else { nil }`, `1:9: the branches of the if expression have different types: T1 and nil`},
		{`_ = i == if c { i } else { s }`, `1:10: the branches of the if expression have different types: int and string`},
		{`const x = if c { 1 } else { 2 }`, `1:11: if c { 1 } else { 2 } (untyped int value) is not constant`},
		{`_ = i8 + if c { 1 } else { 300 }`, `1:28: 300 (untyped int constant) overflows int8`},
		{`_ = &if c { i } else { j }`, `1:6: invalid operation: cannot take address of if c { i } else { j } (value of type int)`},
		{`(if c { i } else { j }) = 1`, `1:1: cannot assign to (if c { i } else { j }) (neither addressable nor a map index expression)`},
		{`if c { i } else { j }`, `1:8: i (variable of type int) is not used; 1:19: j (variable of type int) is not used`},
		{`(if c { i } else { j })`, `1:1: (if c { i } else { j }) (value of type int) is not used`},
		{`() => i`, `1:1: () => i (value of type func() int) is not used`},
		{`(if c { () => 1 } else { () => 2 })`, `1:1: (if c { () => 1 } else { () => 2 }) (value of type func() int) is not used`},
		{`_ = if c { takesAny() } else { 1 }`, `1:12: takesAny() (no value) used as value`},
		{`_ = if c { int } else { 1 }`, `1:12: int (type) is not an expression`},
		{`_ = if v := i; c { 1 } else { 2 }`, `1:8: declared and not used: v`},
		{`_ = if v := i; v > 0 { 1 } else { 2 }; _ = v`, `1:44: undefined: v`},
		{`_ = f + (if c { 1 } else { 2 }) << u`, `1:9: invalid operation: shifted operand (if c { 1 } else { 2 }) (type float64) must be integer`},
		{`var x uint8 = uint8(if c { 1 } else { 256 }); _ = x`, `1:39: cannot use 256 (untyped int constant) as uint8 value in conversion (overflows)`},
	} {
		_, errs := checkGoty(t, test.code)
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestTryType tests the type of calls with a "?", as TestIfExprType does.
func TestTryType(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`try0()?`, "novalue"},
		{`try1()?`, "int"},
		{`(try1())?`, "int"},
		{`try2()? "why"`, "(int, string)"},
		{`x := try1()?; i = x`, "int"},
		{`x, y := try2()?; i, s = x, y`, "(int, string)"},
		{`i, s = try2()?`, "(int, string)"},
		{`var x, y = try2()?; _, _ = x, y`, "(int, string)"},
		{`_, _ = try2()?`, "(int, string)"},
		{`two2(try2()?)`, "(int, string)"},
		{`f = float64(try1()? + 1) * 2.5`, "int"},
		{`i = tryFn()?(1)?.try()?.n`, "S1 *S1 func(int) (*S1, error)"},
		{`e = tryID(e)?`, "error"},
		{`f = tryID(1.5)? "a" + s`, "float64"},
		{`f = tryID[float64](1)? + 1`, "float64"},
		{`for range try1()? {}`, "int"},
		{`switch try1()? { case tryID(1)?: }`, "int int"},
		{`if x := try1()?; x > 0 {}`, "int"},
		{`i = if c { try1()? } else { tryID(1)? }`, "int int"},
		{`_ = []int{try1()?: 1}`, ""},
		{`try1()? tryID("a")?`, "int string"},
		{`try1()? if c { s } else { "b" }`, "int"},
		{`func() (int, error) { return try1()?, nil }()?`, "int int"},
		{`_ = func() (x int, err error) { x = try1()?; return }`, "int"},
		{`_ = func() (int, string, error) { x, y := try2()?; return x, y, nil }`, "(int, string)"},
	} {
		info, errs := checkGotyDecl(t, "func _() (string, error) {\n//line f:1:1\n"+test.code+"\nreturn \"\", nil }")
		if test.want == "" {
			if errs == nil {
				t.Errorf("%s: no error", test.code)
			}
			continue
		}
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		if got := nodeTypes[*ast.TryExpr](info.info, info.file); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestTryErrors(t *testing.T) {
	const where = "cannot use ? in a function whose last result is not error"
	for _, test := range []struct{ decl, want string }{
		{`var _ = try1()?`, `1:15: cannot use ? outside a function`},
		{`var _ = func() error { try1()?; return nil }`, ``},
		{`func _() { try0()? }`, `1:18: ` + where},
		{`func _() int { return try1()? }`, `1:29: ` + where},
		{`func _() (error, int) { return nil, try1()? }`, `1:43: ` + where},
		{`func _() *MyErr { try0()?; return nil }`, `1:25: ` + where},
		{`func _() error { func() { try0()? }(); return nil }`, `1:33: ` + where},

		{`func _() error { takesErr(e)?; return nil }`, `1:18: cannot use ? on a call whose last result is not error: takesErr(e) (value of type int)`},
		{`func _() error { takesAny()?; return nil }`, `1:18: cannot use ? on a call whose last result is not error: takesAny() (no value)`},
		{`func _() error { id(me)?; return nil }`, `1:18: cannot use ? on a call whose last result is not error: id(me) (value of type *MyErr)`},
		{`func _() error { any(e)?; return nil }`, `1:18: cannot use ? on a conversion: any(e) (value of interface type any)`},
		{`func _() error { len(s)?; return nil }`, `1:18: cannot use ? on a call whose last result is not error: len(s) (value of type int)`},
		{`func _() error { panic(1)?; return nil }`, `1:18: cannot use ? on a call whose last result is not error: panic(1) (no value)`},
		{`func _() error { nope()? nope2; return nil }`, `1:18: undefined: nope; 1:26: undefined: nope2`},

		{`func _() error { x := try0()?; return nil }`, `1:23: try0()? (no value) used as value; 1:18: declared and not used: x`},
		{`func _() error { return try0()? }`, `1:25: try0()? (no value) used as value`},
		{`func _() error { i, s = try1()?; return nil }`, `1:25: assignment mismatch: 2 variables but try1()? returns 1 value`},
		{`func _() error { i := try2()? "a"; return nil }`, `1:23: assignment mismatch: 1 variable but try2()? returns 2 values; 1:18: declared and not used: i`},
		{`func _() error { _ = try2()? + 1; return nil }`, `1:22: multiple-value try2()? (value of type (int, string)) in single-value context`},
		{`func _() (int, error) { return try1()? }`, `1:32: not enough return values
	have (int)
	want (int, error)`},
		{`func _() error { _ = try1()?; try1()? + 1; return nil }`, `1:31: try1()? + 1 (value of type int) is not used`},

		{`func _() error { try0()? 1; return nil }`, `1:26: cannot use 1 (untyped int constant) as string value in the context of ?`},
		{`func _() error { try0()? e; return nil }`, `1:26: cannot use e (variable of interface type error) as the context of ?: it is not a function (to return it, write _ => e)`},
		{`func _() error { try0()? if c { e } else { s }; return nil }`, `1:33: cannot use e (variable of interface type error) as the context of ?: it is not a function (to return it, write _ => e)`},
		{`func _() error { try0()? try0()?; return nil }`, `1:26: try0()? (no value) used as value`},
		{`func _() error { try0()? if c { 1 } else { s }; return nil }`, `1:33: cannot use 1 (untyped int constant) as string value in the context of ?`},

		// A value that is an error.
		{`func _() error { e?; e? "a"; e? err => err; (e)?; error(me)?; (tryID(e)?)?; return nil }`, ``},
		{`func _(x chan error, l []error, m map[int]error, p *struct{ err error }, a any) error { (<-x)?; l[0]?; m[1]?; p.err?; a.(error)?; (*&e)?; return nil }`, ``},
		{`func _() error { (if c { e } else { nil })?; (match i { 1 => e, _ => nil })?; (e ?? e)?; return nil }`, ``},
		{`var _ = e?`, `1:10: cannot use ? outside a function; 1:9: e? (no value) used as value`},
		{`func _() { e? }`, `1:13: ` + where},
		{`func _() error { i?; return nil }`, `1:18: cannot use ? on i (variable of type int): it is not a call, and its type is not error`},
		{`func _() error { i?; j?.x; return nil }`, `1:18: cannot use ? on i (variable of type int): it is not a call, and its type is not error; 1:22: cannot use ?. on a value that is never nil: j (variable of type int)`},
		{`func _() error { me?; return nil }`, `1:18: cannot use ? on me (variable of type *MyErr): it is not a call, and its type is not error`},
		{`func _() error { (if c { me } else { nil })?; return nil }`, `1:18: cannot use ? on (if c { me } else { nil }) (value of type *MyErr): it is not a call, and its type is not error`},
		{`func _() error { nil?; return nil }`, `1:18: cannot use ? on nil: it is not a call, and its type is not error`},
		{`func _() error { "a"?; return nil }`, `1:18: cannot use ? on "a" (untyped string constant): it is not a call, and its type is not error`},
		{`func _() error { int?; return nil }`, `1:18: int (type) is not an expression`},
		{`func _() error { len?; return nil }`, `1:18: len (built-in) must be called`},
		{`func _() error { try0?; return nil }`, `1:18: cannot use ? on try0 (value of type func() error): it is not a call, and its type is not error`},
		{`func _() error { nope?; return nil }`, `1:18: undefined: nope`},
		{`func _(x chan error) error { <-x?; return nil }`, `1:32: cannot use ? on x (variable of type chan error): for the error that comes from it, write (<-x)?`},
		{`func _(l []error) error { l?[0]; return nil }`, `1:27: cannot use ? on l (variable of type []error): it is not a call, and its type is not error`},
		{`func _[T error](x T) error { x?; return nil }`, `1:30: cannot use ? on x (variable of type T constrained by error): it is not a call, and its type is not error`},
		{`func _() error { x := e?; return nil }`, `1:23: e? (no value) used as value; 1:18: declared and not used: x`},
		{`func _() error { return e? }`, `1:25: e? (no value) used as value`},
		{`func _() error { e??.a; return nil }`, `1:18: e? (no value) used as value`},
		{`func _() error { e?.Error(); return nil }`, ``},
		{`func _() error { e? 1; return nil }`, `1:21: cannot use 1 (untyped int constant) as string value in the context of ?`},
		{`func _() error { go (e?, try0()); return nil }`, `1:23: the ? for calls at the same time goes after the parentheses, and is for all of them: go (...)?`},
		{`func _() error { defer e?; return nil }`, `f:1:26: expression in defer must be function call`},

		// A function in the context.
		{`func _() error { try0()? id[error]; try0()? (x any) error => e; try0()? func(error) *MyErr { return me }; return nil }`, ``},
		{`func _() error { try0()? takesErr; return nil }`, `1:26: cannot use takesErr (value of type func(error) int) as the context of ?: its result, of type int, is not an error`},
		{`func _() error { try0()? takesF; return nil }`, `1:26: cannot use takesF (value of type func(float64) int) as the context of ?: an error cannot be assigned to its parameter, of type float64`},
		{`func _() error { try0()? takesAny; return nil }`, `1:26: cannot use takesAny (value of type func(...any)) as the context of ?: a function there must have one parameter, for the error, and one result, the error to return`},
		{`func _() error { try0()? two[error]; return nil }`, `1:26: cannot use two[error] (value of type func(x error, y error) error) as the context of ?: a function there must have one parameter, for the error, and one result, the error to return`},
		{`func _() error { try0()? two; return nil }`, `1:26: type func(error) error of the context of ? does not match func(x T, y T) T (cannot infer T)`},
		{`func _() error { try0()? (err error) int => 1; return nil }`, `1:26: cannot use (err error) int => 1 (value of type func(err error) int) as the context of ?: its result, of type int, is not an error`},
		{`func _() error { try0()? err => 1; return nil }`, `1:33: cannot use 1 (constant of type int) as error value in return statement: int does not implement error (missing method Error)`},
		{`func _() error { try0()? (x int) => e; return nil }`, `1:26: cannot use (x int) => e (value of type func(x int) error) as func(error) error value in the context of ?`},
		{`func _() error { try0()? if c { nil } else { id[error] }; return nil }`, `1:33: the function after ? cannot be nil: it is called when there is an error`},
		{`func _() error { try0()? if c { err => err } else { nil }; return nil }`, `1:53: the function after ? cannot be nil: it is called when there is an error`},
		{`func _() error { try0()? if c { err => err } else { "a" }; return nil }`, `1:53: cannot use "a" (untyped string constant) as func(error) error value in the context of ?`},
		{`func _() error { try0()? func(...error) error { return nil }; return nil }`, `1:26: cannot use (func(...error) error literal) (value of type func(...error) error) as the context of ?: its parameter, for the error, cannot be variadic`},
		{`func _(w func(error) error) error { try0()? w ?? nil; return nil }`, `1:50: the function after ? cannot be nil: it is called when there is an error`},
		{`func _() error { try0()? if c { id[error] } else { takesErr }; return nil }`, `1:26: the branches of the if expression have different types: func(x error) error and func(error) int`},
		{`func _() error { try0()? id; try0()? mapper[error, error]; return nil }`, `1:38: cannot use mapper[error, error] (value of type func(x error, f func(error) error) error) as the context of ?: a function there must have one parameter, for the error, and one result, the error to return`},
		{`func _[F interface{ func(error) error }, G interface{ Func3 }, H interface{ Func3 | func(error) error }](f F, g G, h H) error { try0()? f; try0()? g; try0()? h; return nil }`, ``},
		{`func _() int { try0()? err => err; return 0 }`, `1:22: cannot use ? in a function whose last result is not error`},
	} {
		_, errs := checkGotyDecl(t, "//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

// TestTryWrapperTypes tests the types of the lambdas after a "?".
func TestTryWrapperTypes(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`try1()? err => err`, "func(err error) error"},
		{`try1()? _ => me`, "func(_ error) error"},
		{`try1()? if c { err => err } else { e => me }`, "func(err error) error func(e error) error"},
		{`try1()? (x any) error => e`, "func(x any) error"},
		{`try1()? err => mapper(err, (x error) => x)`, "func(err error) error func(x error) error"},
	} {
		info, errs := checkGotyDecl(t, "func _() (string, error) {\n//line f:1:1\n"+test.code+"\nreturn \"\", nil }")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		if got := nodeTypes[*ast.LambdaExpr](info.info, info.file); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

type checkedFile struct {
	file *ast.File
	info *types.Info
	pkg  *types.Package
}

// checkGoty type-checks code, the body of a function, and returns the errors as
// LINE:COL: MSG, where the code starts at 1:1.
func checkGoty(t *testing.T, code string) (checkedFile, []string) {
	t.Helper()
	return checkGotyDecl(t, "func _() {\n//line f:1:1\n"+code+"\n}")
}

func checkGotyDecl(t *testing.T, code string) (checkedFile, []string) {
	t.Helper()
	return checkGotySrc(t, ifExprPrelude+code)
}

// checkGotySrc type-checks a file.
func checkGotySrc(t *testing.T, src string) (checkedFile, []string) {
	t.Helper()
	return checkGotyFile(t, "p.gty", src)
}

func checkGotyFile(t *testing.T, name, src string) (checkedFile, []string) {
	t.Helper()
	fset := token.NewFileSet()
	var errs []string
	f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return checkedFile{}, []string{err.Error()}
	}
	info := &types.Info{
		Raises:      make(map[*ast.TryExpr]bool),
		PointerVars: make(map[ast.Expr]ast.Expr),
		NoValues:    make(map[ast.Expr]bool),
		Types:       make(map[ast.Expr]types.TypeAndValue),
		Defs:        make(map[*ast.Ident]types.Object),
		Uses:        make(map[*ast.Ident]types.Object),
		Scopes:      make(map[ast.Node]*types.Scope),
		Variants:    make(map[ast.Expr]*types.VariantUse),
		Patterns:    make(map[ast.Expr]*types.Pattern),
		Matches:     make(map[*ast.MatchExpr]bool),
		Chains:      make(map[ast.Expr][]*ast.TryExpr),
		Asserts:     make(map[*ast.AssertStmt]*types.Var),
		Closings:    make(map[*ast.UseStmt]*types.Closing),
		Converted:   make(map[*ast.Ident]bool),
		Terminating: make(map[ast.Node]bool),
		GoFors:      make(map[*ast.GoForExpr]*types.GoFor),

		Implementations: make(map[ast.Expr]types.Type),
	}
	conf := types.Config{
		Importer: unsafeImporter{},
		Error: func(err error) {
			e := err.(types.Error)
			p := e.Fset.Position(e.Pos)
			errs = append(errs, fmt.Sprintf("%d:%d: %s", p.Line, p.Column, e.Msg))
		},
	}
	pkg, _ := conf.Check("p", fset, []*ast.File{f}, info)
	return checkedFile{f, info, pkg}, errs
}

// sqlDriver returns what an enum with the attribute sql needs of the package database/sql/driver.
var sqlDriver = sync.OnceValue(func() *types.Package {
	pkg := types.NewPackage("database/sql/driver", "driver")
	value := types.NewTypeName(token.NoPos, pkg, "Value", nil)
	types.NewNamed(value, types.NewInterfaceType(nil, nil), nil)
	result := func(t types.Type) *types.Var { return types.NewVar(token.NoPos, pkg, "", t) }
	sig := types.NewSignatureType(nil, nil, nil, nil, types.NewTuple(result(value.Type()), result(types.Universe.Lookup("error").Type())), false)
	valuer := types.NewTypeName(token.NoPos, pkg, "Valuer", nil)
	types.NewNamed(valuer, types.NewInterfaceType([]*types.Func{types.NewFunc(token.NoPos, pkg, "Value", sig)}, nil).Complete(), nil)
	pkg.Scope().Insert(value)
	pkg.Scope().Insert(valuer)
	pkg.MarkComplete()
	return pkg
})

type unsafeImporter struct{}

func (unsafeImporter) Import(path string) (*types.Package, error) {
	switch path {
	case "unsafe":
		return types.Unsafe, nil
	case "database/sql/driver":
		return sqlDriver(), nil
	}
	return nil, errors.New("no package")
}

// nodeTypes returns the types of the expressions of type N in the file,
// separated by spaces.
func nodeTypes[N ast.Expr](info *types.Info, file *ast.File) string {
	var list []string
	ast.Inspect(file, func(n ast.Node) bool {
		if n, ok := n.(N); ok {
			tv, ok := info.Types[n]
			switch {
			case !ok:
				list = append(list, "none")
			case !tv.IsValue():
				list = append(list, "novalue")
			default:
				list = append(list, types.TypeString(tv.Type, func(*types.Package) string { return "" }))
			}
		}
		return true
	})
	return strings.Join(list, " ")
}

// TestParenthesizedCycle tests a cycle that go/types does not see, and that
// overflows its stack when something needs the type.
func TestParenthesizedCycle(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`type T (T); var x = T{}`, `1:6: invalid recursive type: T refers to itself`},
		{`type T ((U)); type U (T); var x any = T{}`, "1:6: invalid recursive type T; 1:6: \tT refers to U; 1:20: \tU refers to T"},
		{`type T (U); type U (struct{}); var x any = T{}`, ``},
	} {
		_, errs := checkGotySrc(t, "package p\n//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestAliasInItsTypeParams tests an alias that its type parameters use: it has no type
// yet, which go/types needs (go.dev/issue/78296), and panics.
func TestAliasInItsTypeParams(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`type L[T L[T]] = int`, `1:10: invalid recursive type: L refers to itself`},
		{`type L[T interface{ ~[]L[T] }] = []T`, `1:24: invalid recursive type: L refers to itself`},
		{`type L[T any] = int; type M[T L[M[T]]] = int`, `1:33: invalid recursive type: M refers to itself`},
	} {
		_, errs := checkGotySrc(t, "package p\n//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestConstantOfInvalidType tests a constant too large that takes a type declared with one that
// is not valid: go/types panics.
func TestConstantOfInvalidType(t *testing.T) {
	for _, code := range []string{
		`var p P = 1 << 600`,
		`const p P = 1 << 600`,
		`var p = []P{1 << 600}`,
		`var p = P(1 << 600)`,
		`func f() P { return 1 << 600 }`,
		`func f(p P) { p = 1 << 600; f(1 << 600); f(p: 1 << 600) }`,
		`func f(p P) { switch p { case 1 << 600: } }`,
		`func f(p P) { match p { 1 << 600 => f(p), _ => {} } }`,
		`func f(p P) { match (p, 1) { (1 << 600, 1) => f(p), _ => {} } }`,
		`func f(p P) { match []P{p} { [1 << 600] => f(p), _ => {} } }`,
		`func f(p P, c bool) { p = if c { 1 << 600 } else { p } }`,
		`func f(p P) bool { return p in []P{1 << 600} || p is 1 << 600 }`,
		`func f(p P = 1 << 600) {}`,
		`type s struct { p P = 1 << 600 }; var v = s{}`,
		`enum E { A(p P) }; var v = E.A(1 << 600)`,
	} {
		_, errs := checkGotySrc(t, "package p\n//line f:1:1\n"+code+"\ntype P undefined\n")
		if len(errs) == 0 || errs[0] != "2:8: undefined: undefined" {
			t.Errorf("%s: got %s", code, strings.Join(errs, "; "))
			continue
		}
		for _, err := range errs[1:] {
			if !strings.HasSuffix(err, ": constant shift overflow") {
				t.Errorf("%s: got %s", code, err)
			}
		}
	}
}

// TestCycleInLength checks that the length of an array can use the type that it is in, wrongly: what goty
// adds has statements, and it is checked once the types are complete.
func TestCycleInLength(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`type T struct { a [if any(1) is *T{a: _} { 1 } else { 2 }]int }`, `1:20: array length if any(1) is *T{…} { 1 } else { 2 } (untyped int value) must be constant`},
		{`type T struct { a [if any(1) is **T{a: _} { 1 } else { 2 }]int }`,
			`1:33: a pattern with fields has one * at most: *T{a: a}; 1:20: array length if any(1) is **T{…} { 1 } else { 2 } (untyped int value) must be constant`},
		{`type T struct { a [if any(1) is T { 1 } else { 2 }]int }`, `1:20: array length if any(1) is T { 1 } else { 2 } (untyped int value) must be constant`},
		{`type T struct { a [if T{} in []T{} { 1 } else { 2 }]int }`, `1:20: array length if T{} in []T{} { 1 } else { 2 } (untyped int value) must be constant`},
		{`type T struct { a [match (*T)(nil) { nil => 1, T{a: _} => 2 }]int }`, `1:20: array length match (*T)(nil) {…} (untyped int value) must be constant`},
		{`type T struct { a [((*T)(nil)?.a ?? 1)]int }`, `1:20: array length ((*T)(nil)?.a ?? 1) must be constant`},
		{`type T [go for range T { 1 }]int`, `1:22: T (type) is not an expression; 1:9: array length go for range T {…} (value of type []int) must be constant`},
		{`type T = [if any(1) is T { 1 } else { 2 }]int`, `1:11: array length if any(1) is T { 1 } else { 2 } (untyped int value) must be constant`},
		{`enum T { A(a [if any(1) is T.A(_) { 1 } else { 2 }]int) }`, `1:15: array length if any(1) is T.A(_) { 1 } else { 2 } (untyped int value) must be constant`},
		{`type T struct { a [f(T{})?]int }; func f(t T) (int, error)`, `1:26: cannot use ? outside a function; 1:20: array length f(T{})? (value of type int) must be constant`},
		{`func f() { const n = 1; type T struct { a [if n in []int{len(T{}.a)} { 1 } else { 2 }]int } }`, `1:44: array length if n in []int{…} { 1 } else { 2 } (untyped int value) must be constant`},
		// These can be constant.
		{`type T struct { a [unsafe.Sizeof(if any(1) is *int { 1 } else { 2 })]int }; const c = len(T{}.a); var _ [8]int = [c]int{}`, ``},
		{`type T struct { a [unsafe.Sizeof(if any(1) is T { 1 } else { 2 })]int }`, `1:6: invalid recursive type: T refers to itself`},
		{`type T struct { a [unsafe.Sizeof(if any(1) is U { 1 } else { 2 })]int }; type U = T`, `1:6: invalid recursive type: T refers to itself`},
		{`type T [unsafe.Sizeof(go for range T { 1 })]int`, `1:6: invalid recursive type: T refers to itself`},
	} {
		_, errs := checkGotySrc(t, "package p\nimport \"unsafe\"\nvar _ unsafe.Pointer\n//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

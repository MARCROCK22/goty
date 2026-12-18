package types_test

import (
	"fmt"
	"go/token"
	"strings"
	"testing"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/parser"
	"goty/internal/syntax/types"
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
		if got := ifExprTypes(info.info, info.file); got != test.want {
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
		if got := ifExprTypes(info.info, info.file); got != test.want {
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

type checkedFile struct {
	file *ast.File
	info *types.Info
}

// checkGoty type-checks code, the body of a function, and returns the errors as
// LINE:COL: MSG, where the code starts at 1:1.
func checkGoty(t *testing.T, code string) (checkedFile, []string) {
	t.Helper()
	return checkGotyDecl(t, "func _() {\n//line f:1:1\n"+code+"\n}")
}

func checkGotyDecl(t *testing.T, code string) (checkedFile, []string) {
	t.Helper()
	fset := token.NewFileSet()
	var errs []string
	f, err := parser.ParseFile(fset, "p.goty", ifExprPrelude+code, parser.SkipObjectResolution)
	if err != nil {
		return checkedFile{}, []string{err.Error()}
	}
	info := &types.Info{
		Types:  make(map[ast.Expr]types.TypeAndValue),
		Uses:   make(map[*ast.Ident]types.Object),
		Scopes: make(map[ast.Node]*types.Scope),
	}
	conf := types.Config{
		Importer: unsafeImporter{},
		Error: func(err error) {
			e := err.(types.Error)
			p := e.Fset.Position(e.Pos)
			errs = append(errs, fmt.Sprintf("%d:%d: %s", p.Line, p.Column, e.Msg))
		},
	}
	conf.Check("p", fset, []*ast.File{f}, info)
	return checkedFile{f, info}, errs
}

type unsafeImporter struct{}

func (unsafeImporter) Import(path string) (*types.Package, error) { return types.Unsafe, nil }

// ifExprTypes returns the types of the if expressions in the file, separated by
// spaces.
func ifExprTypes(info *types.Info, file *ast.File) string {
	var list []string
	ast.Inspect(file, func(n ast.Node) bool {
		if n, ok := n.(*ast.IfExpr); ok {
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

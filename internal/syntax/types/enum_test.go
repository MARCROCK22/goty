package types_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const enumPrelude = `package p

import "unsafe"

var _ unsafe.Pointer

enum Level { Debug, Info, Warn, Error }

enum Code uint8 { OK = 10, Bad = 20 }

enum Shape {
	Circle(r float64)
	Rect(w, h float64)
	Empty
}

func (s Shape) Area() float64 { return 0 }
func (s Shape) Scale(by float64) Shape { return s }

enum Option[T any] {
	Some(value T)
	None
}

func (o Option[U]) Or(def U) U { return def }

enum Result[T any, E error] { Ok(value T), Err(err E) }

type (
	MyErr struct{}
	Lvl   = Level
	IntOp = Option[int]
	Num   interface{ ~int | ~float64 }
)

func (*MyErr) Error() string { return "" }

enum Vec[T Num] { One(x T), Two(x, y T) }

enum Pair { Levels(a, b Level), Both(x Shape, on bool), Any(v any) }

const limit = 3

var (
	c, d bool
	i    int
	f    float64
	s    string
	e    error
	me   *MyErr
	p    *int
	a    any
	l    Level
	code Code
	sh   Shape
	oi   Option[int]
	of   Option[float64]
	os   Option[string]
	osh  Option[Shape]
	oo   Option[Option[int]]
	pair Pair
)

func id[T any](x T) T                       { return x }
func unwrap[T any](o Option[T]) T           { return o.Or(*new(T)) }
func or[T any](o Option[T], def T) T        { return o.Or(def) }
func takesAny(...any)                       {}
func takesShape(Shape) Shape                { return nil }
func takesPair(Pair) float64                { return 0 }
func takesOpt(Option[float64]) Option[int]  { return nil }
func try1() (int, error)                    { return 0, nil }
func try2() (Level, Shape, error)           { return 0, nil, nil }
func two() (*[2]int, [2]int)                { return nil, [2]int{} }
func fail()                                 {}
`

// TestEnumDecl tests the objects that an enum declares.
func TestEnumDecl(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`enum E { A, B }`, `
			type E int
			func (E).String() string
			const EA E = 0
			const EB E = 1`},
		{`enum E uint8 { A = 1 << 3, B = 'b', C = 2.0 }`, `
			type E uint8
			func (E).String() string
			const EA E = 8
			const EB E = 98
			const EC E = 2`},
		{`enum E { A, B }; func (e E) String() string { return "" }; func (e *E) Set(string) {}`, `
			type E int
			func (E).String() string
			func (*E).Set(string)
			const EA E = 0
			const EB E = 1`},
		{`enum E B { X = y, Y = 1 }; type B int16; const y = 2 + E.Y*3 - 3 + E.Y`, `type B int16
			type E int16
			func (E).String() string
			const EX E = 3
			const EY E = 1
			const y E = 3`},
		{`enum E uint8 { A = 1 << iota, B = 1 << iota, AB = E.A | E.B, C = 1 << (iota - 1) }; const x = E.C`, `
			type E uint8
			func (E).String() string
			const EA E = 1
			const EAB E = 3
			const EB E = 2
			const EC E = 4
			const x E = 4`},
		{`enum E { A(x int), B }`, `
			type E interface{isE()}
			type EA struct{X int}
			func (EA).isE()
			type EB struct{}
			func (EB).isE()`},
		{`enum E { A(x int, e E, l []E), B }; func (e E) F(x ...E) (E, bool) { return e, true }; func (E) g() {}`, `
			type E interface{F(x ...E) (E, bool); g(); isE()}
			type EA struct{X int; E E; L []E}
			func (EA).isE()
			func (EA).F(x ...E) (E, bool)
			func (EA).g()
			type EB struct{}
			func (EB).isE()
			func (EB).F(x ...E) (E, bool)
			func (EB).g()`},
		{`enum Tree[K comparable, V any] { Leaf, Node(left, right Tree[K, V], k K, v V) }; func (t Tree[A, B]) Get(k A) (B, bool) { panic(0) }`, `
			type Tree[K comparable, V any] interface{Get(k K) (V, bool); isTree(K, V)}
			type TreeLeaf[K comparable, V any] struct{}
			func (TreeLeaf[K, V]).isTree(K, V)
			func (TreeLeaf[K, V]).Get(k K) (V, bool)
			type TreeNode[K comparable, V any] struct{Left Tree[K, V]; Right Tree[K, V]; K K; V V}
			func (TreeNode[K, V]).isTree(K, V)
			func (TreeNode[K, V]).Get(k K) (V, bool)`},
		{`enum L[T interface{ Less(T) bool }] { A(x T) }`, `
			type L[T interface{Less(T) bool}] interface{isL(T)}
			type LA[T interface{Less(T) bool}] struct{X T}
			func (LA[T]).isL(T)`},

		// The names in Go are not those of something else in the package.
		{`enum E { A, B }; const EA = "a"; func EB() {}`, `
			type E int
			func (E).String() string
			const EA_ E = 0
			const EB_ E = 1`},
		{`const EA = "a"; type EA_ int; enum E { A = iota + 1, B = E.A + 1 }`, `
			type E int
			func (E).String() string
			type EA_ int
			const EA__ E = 1
			const EB E = 2`},
		{`enum E { AB, A }; enum EA { B }`, `
			type E int
			func (E).String() string
			type EA int
			func (EA).String() string
			const EAB E = 0
			const EAB_ EA = 0
			const EA_ E = 1`},
		{`enum E { A(x int) }; type EA struct{ e E }; func (a EA) x() E { return E.A(1) }`, `
			type E interface{isE()}
			type EA struct{e E}
			func (EA).x() E
			type EA_ struct{X int}
			func (EA_).isE()`},
		{`enum E { A(x int, X, x_ string, y int) }; func (e E) X() {}; func (e E) Y() {}; func (e E) isE() {}`, `
			type E interface{X(); Y(); isE(); isE_()}
			type EA struct{X__ int; X_ string; X___ string; Y_ int}
			func (EA).isE_()
			func (EA).X()
			func (EA).Y()
			func (EA).isE()`},
		{`enum E { A(x int) }; enum e { A(x int) }; type T interface{ isE() }`, `
			type E interface{isE_()}
			type EA struct{X int}
			func (EA).isE_()
			type T interface{isE()}
			type e interface{isE__()}
			type eA struct{X int}
			func (eA).isE__()`},
	} {
		info, errs := checkGotySrc(t, "package p\n"+test.code+"\n")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		want := strings.ReplaceAll(strings.TrimSpace(test.want), "\t\t\t", "")
		if got := declared(info.pkg); !strings.HasSuffix(got, want) {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", test.code, got, want)
		}
	}
}

// declared returns the types of the package, with their methods, and the
// constants of types.
func declared(pkg *types.Package) string {
	var b strings.Builder
	qf := types.RelativeTo(pkg)
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		switch obj := scope.Lookup(name).(type) {
		case *types.TypeName:
			named, _ := obj.Type().(*types.Named)
			if named == nil {
				continue
			}
			s := types.ObjectString(obj, qf)
			fmt.Fprintln(&b, s)
			for m := range named.Methods() {
				recv := types.TypeString(m.Signature().Recv().Type(), qf)
				fmt.Fprintf(&b, "func (%s).%s%s\n", recv, m.Name(), strings.TrimPrefix(types.TypeString(m.Signature(), qf), "func"))
			}
		case *types.Const:
			if _, ok := obj.Type().(*types.Named); ok {
				fmt.Fprintf(&b, "const %s %s = %s\n", name, types.TypeString(obj.Type(), qf), obj.Val())
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// TestEnumDeclErrors tests the errors in declarations of enums.
func TestEnumDeclErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`enum E { A, b, A }`, `1:13: the name of a variant must begin with an upper case letter: B; 1:16: variant A of E redeclared; 1:10: 	other declaration of A`},
		{`enum E { A }; const x = EA`, `1:25: undefined: EA (in goty, it is E.A)`},
		{`enum E { A(x int) }; var x EA`, `1:28: undefined: EA (in goty, it is E.A)`},
		{`enum E[T any] { A(x T) }; var x E[string] = E[int].A(1)`, `1:45: cannot use E[int].A(1) (value of interface type E[int]) as E[string] value in variable declaration: E[int] does not implement E[string] (its type arguments are others)`},
		{`enum E { A(x int) }; func f(e E) { e.isE(); _ = E.isE }`, `1:38: e.isE undefined (type E has no field or method isE); 1:51: enum E has no variant isE`},
		{`enum E string { A, B }`, `1:8: the type of an enum must be an integer type, not string`},
		{`enum E nope { A, B }`, `1:8: undefined: nope`},
		{`enum E E { A, B }`, `1:6: invalid recursive type: E refers to itself`},
		{`enum E F { A }; type F E`, `1:6: invalid recursive type E; 1:6: 	E refers to F; 1:22: 	F refers to E`},
		{`enum E { A = 1, B }`, `1:17: variant B must have a value, as others of E do`},
		{`enum E { A = 1, B = 2, C = 1 }`, `1:28: variants A and C have the same value, 1`},
		{`enum E { A = 1.5 }`, `1:14: cannot use 1.5 (untyped float constant) as E value in constant declaration (truncated)`},
		{`enum E uint8 { A = -1, B = 256 }`, `1:20: cannot use -1 (untyped int constant) as E value in constant declaration (overflows); 1:28: cannot use 256 (untyped int constant) as E value in constant declaration (overflows)`},
		{`enum E { A = x }; var x = 1`, `1:14: x (variable of type int) is not constant`},
		{`enum E { A = iota, B = iota }; enum F { A(x [iota]int) }`, `1:46: cannot use iota outside constant declaration`},
		{`enum E E.X { A }`, `1:6: invalid recursive type: E refers to itself`},
		{`enum E E.A { A }`, `1:10: E.A is not a type`},
		{`enum E { A(x E.X) }`, `1:6: invalid recursive type E; 1:6: 	E refers to E.A; 1:10: 	E.A refers to E`},
		{`enum E { A(x E.A) }`, `1:16: E.A is not a type`},
		{`enum E { A(x int) }; func (e E) F() (x [len(E.X)]int) { return }`, `1:6: invalid recursive type E; 1:6: 	E refers to F; 1:33: 	F refers to E`},
		{`enum E { A = B, B = 1 }`, `1:14: undefined: B`},
		{`enum E { A = E.B, B = E.A }`, `1:10: initialization cycle for E.A; 1:10: 	E.A refers to E.B; 1:19: 	E.B refers to E.A`},
		{`enum E[T any] { A }`, `1:7: an enum without data cannot have type parameters`},
		{`enum E int { A(x int) }`, `1:8: an enum with data cannot have a type`},
		{`enum E E { A(x int) }; func _(E) { _ = E.A(1) }`, `1:8: an enum with data cannot have a type`},
		{`enum E T { A(x int) }; type T E; enum F { B(x E) }`, `1:8: an enum with data cannot have a type`},
		{`enum E F { A(x int) }; enum F E { B(x int) }; func _(E, F) {}`, `1:8: an enum with data cannot have a type; 1:31: an enum with data cannot have a type`},
		{`enum init { A }; func _() { _ = init.A; _ = initA }`, `1:6: cannot declare init - must be func; 1:33: undefined: init; 1:45: undefined: initA`},
		{`enum init { A(x int) }; type T initA`, `1:6: cannot declare init - must be func; 1:32: undefined: initA`},
		{`enum E { A(x int), B = 1 }`, `1:24: a variant of an enum with data cannot have a value`},
		{`enum E { A(x int, x string) }`, `1:19: x redeclared; 1:12: 	other declaration of X`},
		{`enum E { A(x ...int) }`, `f:1:14: invalid use of ...`},
		{`enum E { A(_ int, 本 int) }`, `1:12: the name of the data of a variant must begin with a letter that has upper case: _; 1:19: the name of the data of a variant must begin with a letter that has upper case: 本`},
		{`enum E { A(x nope) }`, `1:14: undefined: nope`},
		{`enum E { A(x EA) }`, `1:14: undefined: EA (in goty, it is E.A)`},
		{`enum F *T { A }; type T struct{ x [F.B]int }`, `1:6: invalid recursive type F; 1:6: 	F refers to T; 1:23: 	T refers to F; 1:8: the type of an enum must be an integer type, not *T`},
		{`enum E[T x.y] { A, B(z T) }; var x = E.A`, `1:17: invalid recursive type E.A; 1:17: 	E.A refers to x; 1:34: 	x refers to E.A`},
		{`enum E[T [len(x)]int] { A(y T) }; var x = [...]any{E.A(1)}`, `1:25: invalid recursive type E.A; 1:25: 	E.A refers to x; 1:39: 	x refers to E.A`},
		{`enum E[T any] { A(y [len(x)]T) }; var x = [...]any{E.A(1)}`, `1:17: invalid recursive type E.A; 1:17: 	E.A refers to x; 1:39: 	x refers to E.A`},
		{`enum E[T interface{ m(E[T]) }] { A(y T), B }; type t int; func (t) m(E[t]); var x = E[t].B`, ``},
		{`enum E { A(x int) }; func (e *E) F() {}`, `1:30: a method of E, an enum with data, cannot have a pointer as receiver`},
		{`enum E { A(x int) }; func (e E) F[T any]() {}`, `1:34: a method of E, an enum with data, cannot have type parameters`},
		{`enum E { A(x int) }; func (e E) F() {}; func (e E) F() {}`, `1:52: method E.F already declared at f:1:33`},
		{`enum E { A(x int) }; func (e EA) F() {}`, `1:30: undefined: EA (in goty, it is E.A)`},
		{`enum E { A }; func (e E) F() {}; func (e E) F() {}`, `1:45: method E.F already declared at f:1:26`},
		{`enum E { A(x int) }; func (e E) F(x nope) {}`, `1:37: undefined: nope`},
		{`enum E[T any] { A(x T) }; func (e E) F(x T) {}`, `1:35: cannot use generic type E[T any] without instantiation; 1:42: undefined: T`},
		{`enum E[T any] { A(x T) }; func (e E[T, U]) F(x T) {}`, `1:35: receiver declares 2 type parameters, but receiver base type declares 1`},
		{`type S struct{}; func (s S) m(E) {}; enum E { A(s S) }; func (e E) F() S { return 1 }`, `1:83: cannot use 1 (untyped int constant) as S value in return statement`},
	} {
		_, errs := checkGotySrc(t, "package p\n//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestVariantType tests the type of the variants of enums in expressions: in
// order, those that are calls, the rest and the match expressions.
func TestVariantType(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		// Without data.
		{`l = Level.Warn`, "Level"},
		{`l = (Level).Warn`, "Level"},
		{`l = Lvl.Warn + 1`, "Level"},
		{`x := Level.Warn; l = x`, "Level"},
		{`const x = Level.Warn; var y [x]int; i = len(y)`, "Level"},
		{`l = Level.Warn; s = Level.String(Level.Debug)`, "Level Level"},
		{`switch l { case Level.Warn, Level.Error: }`, "Level Level"},
		{`s = Level.Warn.String()`, "Level"},

		// With data.
		{`sh = Shape.Circle(1)`, "Shape"},
		{`x := Shape.Rect(1, f); sh = x`, "Shape"},
		{`x := Shape.Empty; sh = x`, "Shape"},
		{`f = Shape.Circle(float64(i)).Area()`, "Shape"},
		{`f = takesShape(Shape.Empty).Scale(2).Area()`, "Shape"},
		{`c = sh == Shape.Circle(2)`, "Shape"},
		{`g := Shape.Area; f = g(Shape.Empty)`, "Shape"},
		{`a = Shape.Empty; takesAny(Shape.Circle(1), Shape.Empty)`, "Shape Shape Shape"},
		{`sh = if c { Shape.Empty } else { Shape.Circle(2) }`, "Shape Shape"},
		{`x := if c { Shape.Empty } else { nil }; sh = x`, "Shape"},

		// Generic, with type arguments.
		{`oi = Option[int].Some(1)`, "Option[int]"},
		{`x := Option[int].None; oi = x`, "Option[int]"},
		{`x := Result[int, *MyErr].Err(nil); _ = x`, "Result[int, *MyErr]"},
		{`i = IntOp.Some(2).Or(3)`, "Option[int]"},

		// Generic, with those of the variable.
		{`oi = Option.Some(1)`, "Option[int]"},
		{`of = Option.Some(1)`, "Option[float64]"},
		{`var x Option[any] = Option.Some(1); _ = x`, "Option[any]"},
		{`var x Option[error] = Option.Some(nil); _ = x`, "Option[error]"},
		{`var x Option[Option[float64]] = Option.Some(Option.Some(1)); _ = x`, "Option[Option[float64]] Option[float64]"},
		{`var x Option[Option[float64]] = Option.Some(Option.None); _ = x`, "Option[Option[float64]] Option[float64]"},
		{`oi = Option.None`, "Option[int]"},
		{`oi = (Option.None)`, "Option[int]"},
		{`oi = takesOpt(Option.Some(1))`, "Option[float64]"},
		{`oi = takesOpt(Option.None)`, "Option[float64]"},
		{`_ = func() (int, Option[string]) { return 1, Option.None }`, "Option[string]"},
		{`_ = []Option[int]{Option.Some(1), Option.None}`, "Option[int] Option[int]"},
		{`_ = map[string]Option[int8]{"a": Option.Some(1)}`, "Option[int8]"},
		{`_ = append([]Option[int8]{}, Option.Some(1), Option.None)`, "Option[int8] Option[int8]"},
		{`c = of == Option.Some(1)`, "Option[float64]"},
		{`c = Option.None != of`, "Option[float64]"},
		{`_ = Option[float64](Option.Some(1))`, "Option[float64]"},
		{`switch of { case Option.None, Option.Some(1): }`, "Option[float64] Option[float64]"},
		{`i = or(Option.None, 1)`, "Option[int]"},
		{`of = if c { Option.Some(1) } else { Option.None }`, "Option[float64] Option[float64]"},
		{`var x Result[int, *MyErr] = if c { Result.Ok(1) } else { Result.Err(me) }; _ = x`, "Result[int, *MyErr] Result[int, *MyErr]"},

		// Generic, with those of the data.
		{`x := Option.Some(1); oi = x`, "Option[int]"},
		{`x := Option.Some(f); of = x`, "Option[float64]"},
		{`x := Option.Some(if c { 1 } else { f }); of = x`, "Option[float64]"},
		{`x := Option.Some(Option.Some(s)); _ = x`, "Option[Option[string]] Option[string]"},
		{`a = Option.Some(s)`, "Option[string]"},
		{`takesAny(Option.Some(s), any(Option.Some(1)))`, "Option[string] Option[int]"},
		{`i = Option.Some(1).Or(2)`, "Option[int]"},
		{`f = unwrap(Option.Some(f))`, "Option[float64]"},
		{`_ = id(Option.Some(f))`, "Option[float64]"},
		{`x := Vec.Two(1, f); _ = x`, "Vec[float64]"},
		{`x := if c { Option.Some(1) } else { Option.None }; oi = x`, "Option[int] Option[int]"},
		{`x := if c { Option.None } else { Option.Some(1) }; oi = x`, "Option[int] Option[int]"},
		{`x := if c { Option.None } else { of }; of = x`, "Option[float64]"},
		{`x := if c { of } else { Option.Some(1) }; of = x`, "Option[float64]"},
		{`_, c = a.(Option[int]); c = Option.Some(1) == Option.Some(2)`, "Option[int] Option[int]"},
	} {
		info, errs := checkGotySrc(t, enumPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		if got := variantTypes(t, info); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// variantTypes returns the types of the variants of enums in the last
// declaration of the file, separated by spaces.
func variantTypes(t *testing.T, info checkedFile) string {
	var list []string
	decls := info.file.Decls
	ast.Inspect(decls[len(decls)-1], func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && info.info.Variants[e] != nil {
			qf := types.RelativeTo(info.pkg)
			use := info.info.Variants[e]
			typ := types.TypeString(use.Enum, qf)
			if got := types.TypeString(types.Unalias(info.info.TypeOf(e)), qf); got != typ {
				t.Errorf("the type of the variant is %s, and that of the expression %s", typ, got)
			}
			list = append(list, typ)
			return true
		}
		return true
	})
	return strings.Join(list, " ")
}

// TestVariantErrors tests the errors in the uses of variants.
func TestVariantErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`l = Level.Nope`, `1:11: enum Level has no variant Nope`},
		{`l = Level.warn`, `1:11: enum Level has no variant warn, but has Warn`},
		{`_ = Option.Nope`, `1:12: enum Option has no variant Nope`},
		{`l = Level.Warn(1)`, `1:5: invalid operation: cannot call Level.Warn (constant 2 of int type Level): Level is not a function`},
		{`i = Level.Warn`, `1:5: cannot use Level.Warn (constant 2 of int type Level) as int value in assignment`},
		{`l.Warn = 1`, `1:3: l.Warn undefined (type Level has no field or method Warn)`},
		{`Level.Warn = 1`, `1:1: cannot assign to Level.Warn (neither addressable nor a map index expression)`},
		{`Level.Warn`, `1:1: Level.Warn (constant 2 of int type Level) is not used`},
		{`var x Level.Warn; _ = x`, `1:13: Level.Warn is not a type`},
		{`sh = Shape.Circle`, `1:6: Shape.Circle needs its data: Shape.Circle(r)`},
		{`sh = Shape.Circle()`, `1:19: wrong number of data for Shape.Circle: have 0, want 1, as in Shape.Circle(r)`},
		{`sh = Shape.Circle(1, s)`, `1:22: wrong number of data for Shape.Circle: have 2, want 1, as in Shape.Circle(r)`},
		{`sh = Shape.Circle(s)`, `1:19: cannot use s (variable of type string) as float64 value in r of Shape.Circle`},
		{`sh = Shape.Rect([]float64{}...)`, `1:31: wrong number of data for Shape.Rect: have 1, want 2, as in Shape.Rect(w, h)`},
		{`sh = Shape.Circle([]float64{}...)`, `1:30: cannot use ... in Shape.Circle`},
		{`sh = Shape.Empty()`, `1:17: Shape.Empty has no data: write it without ()`},
		{`Shape.Circle(1)`, `1:1: Shape.Circle(1) (value of interface type Shape) is not used`},
		{`sh = ShapeCircle`, `1:6: undefined: ShapeCircle (in goty, it is Shape.Circle)`},
		{`x := Option.None; _ = x`, `1:6: cannot infer T: write the type of the enum, as in Option[int].None`},
		{`_ = Option.None`, `1:5: cannot infer T: write the type of the enum, as in Option[int].None`},
		{`a = Option.None`, `1:5: cannot infer T: write the type of the enum, as in Option[int].None`},
		{`i = Option.None.Or(1)`, `1:5: cannot infer T: write the type of the enum, as in Option[int].None`},
		{`i = unwrap(Option.None)`, `1:12: cannot infer T: write the type of the enum, as in Option[int].None`},
		{`x := Option.Some(nil); _ = x`, `1:6: cannot infer T (declared at p.gty:20:13)`},
		{`x := Option.Some(Option.None); _ = x`, `1:18: cannot infer T: write the type of the enum, as in Option[int].None`},
		{`x := Result.Ok(1); _ = x`, `1:6: cannot infer E (declared at p.gty:27:20)`},
		{`x := Vec.Two(i, f); _ = x`, `1:17: type float64 of f does not match inferred type int for T`},
		{`x := Vec.One(s); _ = x`, `1:6: string does not satisfy Num (string missing in ~int | ~float64)`},
		{`oi = Option.Some(s)`, `1:18: cannot use s (variable of type string) as int value in value of Option.Some`},
		{`oi = Option.Some(1.5)`, `1:18: cannot use 1.5 (untyped float constant) as int value in value of Option.Some (truncated)`},
		{`oi = Option[string].Some(s)`, `1:6: cannot use Option[string].Some(s) (value of interface type Option[string]) as Option[int] value in assignment: Option[string] does not implement Option[int] (wrong type for method Or)
		have Or(string) string
		want Or(int) int`},
		{`i = Option.Some(1)`, `1:5: cannot use Option.Some(1) (value of interface type Option[int]) as int value in assignment`},
		{`i = Option.None`, `1:5: cannot infer T: write the type of the enum, as in Option[int].None`},
		{`oi = Option.Some(nope)`, `1:18: undefined: nope`},
		{`x := if c { Option.None } else { Option.None }; _ = x`, `1:34: cannot infer T: write the type of the enum, as in Option[int].None; 1:13: cannot infer T: write the type of the enum, as in Option[int].None`},
		{`x := if c { Option.None } else { 1 }; _ = x`, `1:6: the branches of the if expression have different types: Option and untyped int`},
		{`x := if c { Option.Some(1) } else { os }; _ = x`, `1:25: cannot use 1 (untyped int constant) as string value in value of Option.Some`},
		{`var x nope = Option.None`, `1:7: undefined: nope; 1:5: declared and not used: x`},
		{`oi = OptionSome[string]{}`, `1:6: undefined: OptionSome (in goty, it is Option.Some)`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestMatchType tests the type of match expressions and of the variables in
// their patterns.
func TestMatchType(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`x := match l { Level.Debug => 1; Level.Info, Level.Warn => 2; Level.Error => 3 }; i = x`, "int"},
		{`x := match l { Level.Debug => 1; _ => 2.5 }; f = x`, "float64"},
		{`f = match l { Level.Debug => 1; 1, 2, 3 => 2 }`, "float64"},
		{`s = match sh { Shape.Circle(r) if r > 10 => "big"; Shape.Circle(r) => string(rune(r)); Shape.Rect(w, _) => string(rune(w)); Shape.Empty => "" }`, "string | r float64 | r float64 | w float64"},
		{`s = match sh { Shape.Circle(r) if r > 1 => "b"; Shape.Circle => "a"; Shape.Rect(_, _), Shape.Empty => "c" }`, "string | r float64"},
		{`i = match oi { Option.Some(x) => x; Option.None => 0 }`, "int | x int"},
		{`x := match os { Option.Some(x) => x; Option[string].None => "" }; s = x`, "string | x string"},
		{`e = match i { 0 => nil; 1, 2 => me; n if n > 5 => e; _ => nil }`, "error | n int"},
		{`s = match s { "a" => "b"; x => x + "c" }`, "string | x string"},
		{`i = match c { true => 1; false => 2 }`, "int"},
		{`i = match i > 2 { true => 1; false => 2 }`, "int"},
		{`i = match p { nil => 1; x => *x }`, "int | x *int"},
		{`i = match a { 1, "a" => 1; nil => 2; x => len(x.(string)) }`, "int | x any"},
		{`i = match try1()? { 1 => 1; _ => 2 }`, "int"},
		{`i = match l { Level.Debug => 1; Level.Warn => panic("no"); _ => 2 }`, "int"},
		{`x := match l { Level.Debug => Option.Some(1); _ => Option.None }; oi = x`, "Option[int]"},
		{`i = match l { Level.Debug => match sh { Shape.Circle => 1; _ => 2 }; _ => if c { 1 } else { 2 } }`, "int int"},
		{`i = match 1 << 3 { 8 => 1; n => n }`, "int | n int"},
		{`i = match sh { nil => 0; Shape.Circle(_) => 1; x => int(x.Area()) }`, "int | x Shape"},

		// Errors.
		{`s = match e { nil => "a"; (x *MyErr) => x.Error(); _ => "b" }`, "string | x *MyErr"},
		{`i = match e { (me) => 1; (_ *MyErr) => 2; (x interface{ Unwrap() error }) => len(x.Unwrap().Error()); x => len(x.Error()) }`, "int | x interface{Unwrap() error} | Unwrap func() error | x error"},
		{`var r Result[int, error]; i = match r { Result.Ok(v) => v; Result.Err(x *MyErr) => len(x.Error()); Result.Err(_) => 2 }`, "int | v int | x *MyErr"},
		{`i = match (e, c) { (x *MyErr, true) => len(x.Error()); (y error, _) => len(y.Error()) }`, "int | x *MyErr | y error"},

		// With the types of the variables.
		{`s = match sh { Shape.Circle(r float64) if r > 10 => "big"; Shape.Rect(w, h float64) if w > h => string(rune(w + h)); Shape.Rect(w, _ float64) => string(rune(w)); _ => "" }`,
			"string | r float64 | w float64 | h float64 | w float64"},
		{`i = match oi { Option.Some(x int) => x; Option.None => 0 }`, "int | x int"},
		{`i = match oi { Option[int].Some(int int) => int; Option.None => 0 }`, "int | int int"},
		{`i = match p { nil => 1; (x *int) if *x > 1 => 2; (_ *int) => 3 }`, "int | x *int"},
		{`i = match i { 1 => 1; (N int) => N }`, "int | N int"},
		{`i = match i { (int int) => int }`, "int | int int"},
		{`match l { (Debug Level) => { _ = Debug } }`, "novalue | Debug Level"},

		// Nested patterns.
		{`f = match osh { Option.Some(Shape.Circle(r)) => r; Option.Some(Shape.Rect(w, h)) => w * h; Option.Some(Shape.Empty), Option.None => 0 }`, "float64 | r float64 | w float64 | h float64"},
		{`i = match oi { Option.Some(1), Option.Some(limit) => 1; Option.Some(-2) => 2; Option.Some(x) => x; Option.None => 0 }`, "int | x int"},
		{`i = match oo { Option.Some(Option.Some(0)) => 0; Option.Some(Option.Some(x)) if x > 1 => x; Option.Some(Option[int].Some(x)) => x; Option.Some(Option.None) => 1; Option[Option[int]].None => 2 }`, "int | x int | x int"},
		{`i = match osh { Option.Some(nil) => 0; Option.Some(Shape.Circle) => 1; Option.Some(x) => int(x.Area()); Option.None => 2 }`, "int | x Shape"},
		{`i = match pair { Pair.Levels(Level.Debug, Level.Info) => 0; Pair.Levels(Level.Warn, x) => int(x); Pair.Levels(_, 3) => 1; _ => 2 }`, "int | x Level"},
		{`i = match pair { Pair.Levels => 0; Pair.Both(Shape.Circle(r), true) => int(r); Pair.Both(_, true) => 1; Pair.Both(_, false) => 2; Pair.Any(1), Pair.Any("a"), Pair.Any(nil) => 3; Pair.Any(x) => x.(int) }`, "int | r float64 | x any"},
		{`i = match pair { Pair.Levels(Level.Debug, _), Pair.Levels(_, Level.Debug) => 0; Pair.Levels(Level.Info, Level.Info), Pair.Levels(Level.Info, Level.Warn), Pair.Levels(Level.Info, Level.Error) => 1; Pair.Levels(Level.Warn, _) => 2; Pair.Levels(Level.Error, Level.Info), Pair.Levels(Level.Error, Level.Warn), Pair.Levels(Level.Error, Level.Error) => 3; Pair.Both, Pair.Any => 4 }`, "int"},
		// Each variable has its type or not, and it is also that of the ones before it.
		{`f = match osh { Option.Some(Shape.Circle(r float64)) => r; Option.Some(Shape.Rect(w, h float64)) if h > 1 => w * h; Option.Some(Shape.Rect(_, h float64)) => h; Option.Some(Shape.Empty) => 0; Option.None => 0 }`, "float64 | r float64 | w float64 | h float64 | h float64"},
		{`f = match pair { Pair.Both(Shape.Rect(w float64, h), on bool) if on => w * h; Pair.Both(x Shape, on) if on => x.Area(); Pair.Both(Shape.Circle(Circle float64), _) => Circle; Pair.Both(_, on bool) if on => 1; _ => 0 }`,
			"float64 | w float64 | h float64 | on bool | x Shape | on bool | Circle float64 | on bool"},
		{`i = match pair { Pair.Levels(Level.Debug, b Level) => int(b); Pair.Levels(a, Level.Info) => int(a); Pair.Levels(a, b Level) => int(a + b); _ => 2 }`, "int | b Level | a Level | a Level | b Level"},
		{`i = match oi { Option.Some(limit int) => limit; Option.None => 0 }`, "int | limit int"},

		// Several values.
		{`i = match (l, c) { (Level.Debug, true) => 1; (Level.Debug, false) => 2; (_, true), (Level.Info, false) => 3; (x, false) => int(x) }`, "int | x Level"},
		{`f = match (sh, c) { (Shape.Circle(r), true) => r; (Shape.Rect(w, h float64), true) => w * h; (_, false) => 0; (s, _) => s.Area() }`, "float64 | r float64 | w float64 | h float64 | s Shape"},
		{`i = match (i, s, c) { (1, "a", _) => 1; (n int, x, true) if n > len(x) => n; _ => 0 }`, "int | n int | x string"},
		{`f = match (osh, pair) { (Option.Some(Shape.Circle(r)), Pair.Both(Shape.Empty, true)) => r; (Option.None, Pair.Levels(Level.Debug, _)) => 1; (a, b) => a.Or(nil).Area() + takesPair(b) }`, "float64 | r float64 | a Option[Shape] | b Pair"},
		{`i = match (c, d) { (true, true) => 1; (true, false) => 2; (false, _) => 3 }`, "int"},
		{`i = match (p, e, a) { (nil, nil, nil) => 0; (x, _, _) if x != nil => *x; (_, nil, 1) => 1; _ => 2 }`, "int | x *int"},
		{`i = match (try1()?, l) { (1, Level.Debug) => 1; (n, _) => n }`, "int | n int"},
		{`match (l, sh) { (Level.Debug, Shape.Circle(r)) => { f = r }; (_, Shape.Empty) => fail(); _ => {} }`, "novalue | r float64"},

		// The results of a call.
		{`i = match try1() { (0, _) => 1; (n, nil) if n > 1 => n; (_, err) => len(err.Error()) }`, "int | n int | err error"},
		{`i = match (try1()) { (n, nil) => n; _ => 0 }`, "int | n int"},
		{`i = match try2() { (Level.Debug, Shape.Circle(r), nil) => int(r); (_, _, x *MyErr) => len(x.Error()); (x Level, _, _) => int(x) }`, "int | r float64 | x *MyErr | x Level"},
		{`i = match try2()? { (Level.Debug, _) => 1; (_, x) => int(x.Area()) }`, "int | x Shape"},
		{`match try1() { (n, nil) => { i = n }; (1, e), (_, e) => { panic(e) } }`, "novalue | n int | e error | e error"},
		{`i = match go (try1(), id(c)) { (1, nil, true) => 1; (n, _, _) => n }`, "int | n int"},
		{`i = match go (try1(), id(c))? { (1, true) => 1; (n, _) => n }`, "int | n int"},
		{`i = match (go for i, x := range []int{1, 2} { id(e)?; return x + i }) { ([x], nil) => x; (xs, _) => len(xs) }`, "int | x int | xs []int"},
		{`i = match func() (a, b int) { return }() { (a, b) => a + b }`, "int | a int | b int"},
		{`i = match map[bool]func() (int, error){}[c]() { (_, nil) => 1; (n, _) => n }`, "int | n int"},

		// Blocks that return the value.
		{`x := match l { Level.Debug => { return 1 }; _ => { if c { return 2.5 }; return 3 } }; f = x`, "float64"},
		{`e = match i { 0 => { return nil }; 1 => { return me }; _ => { panic("no") } }`, "error"},
		{`x := match i { 0 => { return nil }; _ => me }; _ = x`, "*MyErr"},
		{`i = match sh { Shape.Circle(r) => { n := int(r); for n > 10 { n /= 2; if n == 7 { return n } }; return n }; _ => 0 }`, "int | r float64"},
		{`i = match l { Level.Debug => { x := match c { true => { return "a" }; false => "b" }; return len(x) }; _ => 0 }`, "int string"},
		{`i = match l { Level.Debug => { match c { true => { return 1 }; false => { return 2 } } }; _ => 0 }`, "int novalue"},
		{`i = match l { Level.Debug => { f := func() string { return "a" }; return len(f()) }; _ => { for {} } }`, "int"},
		{`oi = match l { Level.Debug => { return Option.Some(1) }; _ => { return Option.None } }`, "Option[int]"},
		{`var g func(int) int = match l { Level.Debug => { return x => x }; _ => { if c { return y => y + 1 }; return nil } }; _ = g`, "func(int) int"},
		{`i = match l { Level.Debug => { n := try1()?; return n }; _ => try1()? }`, "int"},
		{`i = match l { Level.Debug => { L: for { for { if c { break L }; continue L } }; goto End; End: return 1 }; _ => 0 }; L: for { break L }`, "int"},
		{`i = match l { Level.Debug => { defer fail(); return 1 }; _ => 0 }`, "int"},

		// Statements.
		{`match l { Level.Debug => fail(); Level.Info => { i = 1; s = "a" }; _ => {} }`, "novalue"},
		{`for { match l { Level.Debug => { break }; _ => { continue } } }`, "novalue"},
		{`L: for { match l { Level.Debug => { break L }; _ => { continue L } } }`, "novalue"},
		{`match sh { Shape.Circle(r) => { f = r; return 1, nil }; _ => match l { Level.Debug => fail(); _ => {} } }`, "novalue novalue | r float64"},
		{`match l { Level.Debug => { goto End }; _ => fail() }; End: i = 1`, "novalue"},
	} {
		info, errs := checkGotySrc(t, enumPrelude+"func _() (int, error) {\n//line f:1:1\n"+test.code+"\nreturn 0, nil\n}\n")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		decls := info.file.Decls
		last := &ast.File{Name: info.file.Name, Decls: decls[len(decls)-1:]}
		got := nodeTypes[*ast.MatchExpr](info.info, last)
		ast.Inspect(last, func(n ast.Node) bool {
			if arm, ok := n.(*ast.Arm); ok {
				for _, p := range arm.Patterns {
					ast.Inspect(p, func(n ast.Node) bool {
						if id, ok := n.(*ast.Ident); ok && info.info.Defs[id] != nil {
							got += " | " + id.Name + " " + types.TypeString(info.info.Defs[id].Type(), types.RelativeTo(info.pkg))
						}
						return true
					})
				}
			}
			return true
		})
		if got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestMatchErrors tests the errors in match expressions.
func TestMatchErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`i = match l { Level.Debug => 1; Level.Info => 2 }`, `1:5: match is not exhaustive: missing Level.Warn, Level.Error`},
		{`i = match l { Level.Debug => 1; Level.Info => 2; Level.Warn if c => 3; Level.Error => 4 }`, `1:5: match is not exhaustive: missing Level.Warn (without a guard)`},
		{`i = match sh { Shape.Circle(r) if r > 1 => 1; Shape.Empty => 2 }`, `1:5: match is not exhaustive: missing Shape.Circle (without a guard), Shape.Rect`},
		{`i = match oi { Option.Some(x) => x }`, `1:5: match is not exhaustive: missing Option.None`},
		{`i = match c { true => 1 }`, `1:5: match is not exhaustive: missing false`},
		{`i = match i { 1 => 1; n if n > 2 => 1 }`, `1:5: match is not exhaustive: missing _`},
		{`i = match l { _ => 1; Level.Debug => 2 }`, `1:23: no value gets to this arm of match; 1:15: 	this pattern has them all`},
		{`i = match l { Level.Debug => 1; Level.Debug, Level.Info => 2; Level.Debug if c => 1; 1 => 2; _ => 3 }`, `1:33: duplicate pattern Level.Debug in match expression; 1:15: 	previous pattern; 1:63: duplicate pattern Level.Debug in match expression; 1:15: 	previous pattern; 1:86: duplicate pattern 1 in match expression; 1:46: 	previous pattern`},
		{`i = match i { 1, 1 if c => 1; 1, 2 if c => 2; _ => 3 }`, `1:18: duplicate pattern 1 in match expression; 1:15: 	previous pattern`},
		{`i = match sh { Shape.Circle, Shape.Circle if c => 1; Shape.Circle => 2; _ => 3 }`, `1:30: duplicate pattern Shape.Circle in match expression; 1:16: 	previous pattern`},
		{`i = match sh { Shape.Circle => 1; Shape.Circle(r) => int(r); _ => 2 }`, `1:35: duplicate pattern Shape.Circle in match expression; 1:16: 	previous pattern`},
		{`i = match p { nil => 1; nil => 2; _ => 2 }`, `1:25: duplicate pattern nil in match expression; 1:15: 	previous pattern`},
		{`i = match l { Nope => 1; _ => 2 }`, `1:15: enum Level has no variant Nope`},
		{`i = match l { Level.Nope => 1; _ => 2 }`, `1:21: enum Level has no variant Nope`},
		{`i = match sh { Nope(x) => x; _ => 2 }`, `1:16: enum Shape has no variant Nope`},
		{`i = match sh { Shape.Nope(x) => x; _ => 2 }`, `1:22: enum Shape has no variant Nope`},
		{`i = match sh { Level.Debug => 1; _ => 2 }`, `1:16: Level.Debug is not a variant of Shape, the type of sh`},
		{`i = match oi { Option[string].Some(x) => x; _ => 2 }`, `1:16: Option[string].Some is not a variant of Option[int], the type of oi`},
		{`i = match any(i) { Level.Debug => 1; Level.Info, nil => 3; _ => 2 }`, ``},
		{`i = match any(i) { Level.Nope => 1; _ => 2 }`, `1:26: enum Level has no variant Nope`},
		{`i = match any(i) { Shape.Empty => 1; Shape.Empty => 2; _ => 3 }`, `1:38: duplicate pattern Shape.Empty in match expression; 1:20: 	previous pattern`},
		{`i = match i { Shape.Circle(r) => r; _ => 2 }`, `1:15: Shape.Circle is not a variant of int, the type of i`},
		{`i = match sh { Shape.Rect(w) => 1; _ => 2 }`, `1:28: Shape.Rect has 2 data, not 1: Shape.Rect(w, h)`},
		{`i = match sh { Shape.Empty() => 1; _ => 2 }`, `1:27: Shape.Empty has no data: write it without ()`},
		{`i = match l { Level.Debug(x) => 1; _ => 2 }`, `1:26: Level.Debug has no data: write it without ()`},
		{`i = match sh { Shape.Circle(r), Shape.Empty => int(r); _ => 2 }`, `1:29: r is not in Shape.Empty: all the patterns of an arm have the same variables`},
		{`i = match i { 1, n => n }`, `1:18: n is not in 1: all the patterns of an arm have the same variables`},
		{`i = match sh { Shape.Rect(w, w) => int(w); _ => 2 }`, `1:30: w redeclared in this block; 1:27: 	other declaration of w`},
		// The variables are not in the pattern.
		{`const w = 1.0; i = match sh { Shape.Rect(w float64, w) => int(w); _ => 2 }`, ``},
		{`const w = 1.0; i = match sh { Shape.Rect(w float64, w) => 1; _ => 2 }`, `1:42: declared and not used: w`},
		{`const w = 1.0; i = match sh { Shape.Rect(w float64, (w)) if w > 2 => 1; _ => 2 }`, ``},
		{`const w = 1.0; if sh is Shape.Rect(w float64, w) && w > 2 { i = int(w) }`, ``},
		{`i = match sh { Shape.Rect(w float64, (w)) => int(w); _ => 2 }`, `1:39: undefined: w`},
		{`i = match sh { Shape.Circle(r) => 1; _ => 2 }`, `1:29: declared and not used: r`},
		{`i = match i { n => 1 }`, `1:15: declared and not used: n`},
		{`i = match i { "a" => 1; _ => 2 }`, `1:15: cannot convert "a" (untyped string constant) to type int`},
		{`i = match i { 1.5 => 1; _ => 2 }`, `1:15: 1.5 (untyped float constant) truncated to int`},
		{`i = match i { Nope => 1; _ => 2 }`, `1:15: undefined: Nope`},
		{`i = match i { i + 1 => 1; _ => 2 }`, `1:15: i + 1 is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == i + 1`},
		{`i = match i { nil => 1; _ => 2 }`, `1:15: cannot convert nil to type int`},
		{`i = match sh { Shape.Circle(r int) => r; _ => 2 }`, `1:31: r has type float64, not int`},
		{`i = match sh { Shape.Rect(w, h int) => int(w + h); _ => 2 }`, `1:32: w has type float64, not int`},
		{`i = match sh { Shape.Rect(w, h float32) => 1; _ => 2 }`, `1:32: w has type float64, not float32; 1:27: declared and not used: w; 1:30: declared and not used: h`},
		{`i = match sh { Shape.Circle(r nope) => int(r); _ => 2 }`, `1:31: undefined: nope`},
		{`i = match sh { Shape.Circle(r f) => int(r); _ => 2 }`, `1:31: f (package-level variable) is not a type`},
		{`i = match osh { Option.Some(Shape.Circle(r)) => int(r); Option.None => 1 }`, `1:5: match is not exhaustive: missing Option.Some(Shape.Rect), Option.Some(Shape.Empty)`},
		{`i = match osh { Option.Some(Shape.Circle(r)) if r > 1 => 1 }`, `1:5: match is not exhaustive: missing Option.Some, Option.None`},
		{`i = match osh { Option.Some(Shape.Circle(r)) if r > 1 => 1; Option.Some(Shape.Rect), Option.Some(Shape.Empty), Option.None => 2 }`, `1:5: match is not exhaustive: missing Option.Some(Shape.Circle) (without a guard)`},
		{`i = match osh { Option.Some(Shape.Circle(1)) => 1; Option.Some(Shape.Rect(_, 2)), Option.Some(Shape.Empty) => 2; Option.None => 3 }`, `1:5: match is not exhaustive: missing Option.Some(Shape.Circle(_)), Option.Some(Shape.Rect(_, _))`},
		{`i = match oo { Option.Some(Option.Some(1)) => 1; Option.None => 2 }`, `1:5: match is not exhaustive: missing Option.Some(Option.Some(_)), Option.Some(Option.None)`},
		{`i = match pair { Pair.Both(Shape.Circle, true) => 1; Pair.Both(Shape.Rect, _) => 2; Pair.Levels, Pair.Any(1) => 3 }`, `1:5: match is not exhaustive: missing Pair.Both(Shape.Circle, false), Pair.Both(Shape.Empty, _), Pair.Any(_)`},
		{`i = match pair { Pair.Levels(Level.Debug, _) => 1; Pair.Levels(_, Level.Info) => 2; Pair.Both, Pair.Any => 3 }`, `1:5: match is not exhaustive: missing Pair.Levels(Level.Info, Level.Debug), Pair.Levels(Level.Info, Level.Warn), Pair.Levels(Level.Info, Level.Error), Pair.Levels(Level.Warn, Level.Debug), Pair.Levels(Level.Warn, Level.Warn), Pair.Levels(Level.Warn, Level.Error), Pair.Levels(Level.Error, Level.Debug), Pair.Levels(Level.Error, Level.Warn), Pair.Levels(Level.Error, Level.Error)`},
		{`i = match osh { Option.Some(_) => 1; Option.Some(Shape.Circle) => 2; Option.None => 3 }`, `1:38: duplicate pattern Option.Some(Shape.Circle) in match expression; 1:17: 	previous pattern`},
		{`i = match osh { Option.Some(Shape.Circle(1)), Option.Some(Shape.Circle(r)) => 1; Option.Some(Shape.Circle(_)) => 2; _ => 3 }`, `1:72: r is not in Option.Some(Shape.Circle(1)): all the patterns of an arm have the same variables; 1:82: duplicate pattern Option.Some(Shape.Circle) in match expression; 1:47: 	previous pattern`},
		{`i = match oi { Option.Some(3) => 1; Option.Some(limit) => 2; _ => 3 }`, `1:37: duplicate pattern Option.Some(limit) in match expression; 1:16: 	previous pattern`},
		{`i = match oi { Option.Some("a") => 1; _ => 3 }`, `1:28: cannot convert "a" (untyped string constant) to type int`},
		{`i = match oi { Option.Some(s) => 1; _ => 3 }`, `1:28: declared and not used: s`},
		// A variant without its enum.
		{`i = match l { Debug => 1; Level.Info, Warn => 2; Error => 3 }`, `1:15: Debug needs its enum: Level.Debug; 1:39: Warn needs its enum: Level.Warn; 1:50: Error needs its enum: Level.Error`},
		{`i = match l { (Debug), ((Info)) => 1; _ => 3 }`, `1:16: Debug needs its enum: Level.Debug; 1:26: Info needs its enum: Level.Info`},
		{`i = match sh { Circle(r) => int(r); Rect, Empty => 1 }`, `1:16: Circle needs its enum: Shape.Circle; 1:37: Rect needs its enum: Shape.Rect; 1:43: Empty needs its enum: Shape.Empty`},
		{`i = match sh { Circle(r) if r > 1 => 1; Rect(1) => 2; _ => 3 }`, `1:16: Circle needs its enum: Shape.Circle; 1:41: Rect needs its enum: Shape.Rect; 1:47: Shape.Rect has 2 data, not 1: Shape.Rect(w, h)`},
		{`i = match osh { Some(Circle(r)) => int(r); Option.Some(Rect(_, _)), Option.Some(Empty) => 1; None => 2 }`, `1:17: Some needs its enum: Option.Some; 1:22: Circle needs its enum: Shape.Circle; 1:56: Rect needs its enum: Shape.Rect; 1:81: Empty needs its enum: Shape.Empty; 1:94: None needs its enum: Option.None`},
		{`const Warn = Level.Info; i = match l { Warn => 1; _ => 2 }`, `1:40: Warn needs its enum: Level.Warn; for the constant Warn, write (Warn)`},
		{`const Warn = Level.Info; i = match l { (Warn) => 1; _ => 2 }`, ``},
		{`const Circle = 2; i = match sh { Circle => 1; _ => 2 }`, `1:34: Circle needs its enum: Shape.Circle`},
		{`const Circle = 2; i = match sh { Circle(r) => int(r); _ => 2 }`, `1:34: Circle needs its enum: Shape.Circle`},
		{`i = match osh { Option.Some((Shape.Circle(r))) => int(r); (Option.Some(x)) => 1; _ => 3 }`, `1:29: a variant in a pattern cannot be in parentheses; 1:59: a variant in a pattern cannot be in parentheses`},
		{`i = match oi { Option.Some(i + 1) => 1; _ => 3 }`, `1:28: i + 1 is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == i + 1`},
		{`i = match oi { Option.Some(Nope) => 1; _ => 3 }`, `1:28: undefined: Nope`},
		{`i = match osh { Option.Some(Nope) => 1; _ => 3 }`, `1:29: enum Shape has no variant Nope`},
		{`i = match osh { Option.Some(Nope(x, _)) => 1; _ => 3 }`, `1:29: enum Shape has no variant Nope`},
		{`i = match osh { Option.Some(Shape.Nope(1)) => 1; _ => 3 }`, `1:35: enum Shape has no variant Nope`},
		{`i = match osh { Option.Some(Debug) => 1; _ => 3 }`, `1:29: enum Shape has no variant Debug`},
		{`i = match osh { Option.Some(Level.Debug) => 1; _ => 3 }`, `1:29: Level.Debug is not a variant of Shape, the type of value`},
		{`i = match osh { Option.Some(Level.Debug(x int)) => x; _ => 3 }`, `1:29: Level.Debug is not a variant of Shape, the type of value`},
		{`i = match osh { Option.Some(Shape.Rect(1)) => 1; _ => 3 }`, `1:41: Shape.Rect has 2 data, not 1: Shape.Rect(w, h)`},
		{`i = match osh { Option.Some(Shape.Empty()) => 1; _ => 3 }`, `1:40: Shape.Empty has no data: write it without ()`},
		{`i = match osh { Option.Some(1) => 1; _ => 3 }`, `1:29: 1 is not a variant of Shape, the type of value`},
		{`i = match sh { Shape.Rect(w, _ int) => int(w); _ => 2 }`, `1:32: w has type float64, not int`},
		{`i = match sh { Shape.Rect(limit, _ int) => 1; _ => 2 }`, `1:36: _ has type float64, not int`},
		{`i = match sh { Shape.Rect(W, h float64) => int(h); _ => 2 }`, `1:27: undefined: W`},
		{`i = match pair { Pair.Levels(a, Level.Debug, b Level) => 1; _ => 2 }`, `1:53: Pair.Levels has 2 data, not 3: Pair.Levels(a, b)`},
		{`i = match pair { Pair.Both(Shape.Circle(r, x Shape), on bool) => 1; _ => 2 }`, `1:51: Shape.Circle has 1 data, not 2: Shape.Circle(r); 1:54: declared and not used: on`},
		{`i = match osh { Option.Some(nope(x int)) => x; _ => 2 }`, `1:29: undefined: nope`},
		{`i = match osh { Option.Some(Shape.Circle(Shape.Circle(r))) => 1; _ => 2 }`, `1:42: Shape.Circle is not a variant of float64, the type of r`},
		{`i = match sh { Shape.Circle(r, s float64) => 1; _ => 2 }`, `1:41: Shape.Circle has 1 data, not 2: Shape.Circle(r)`},
		{`i = match sh { Nope(x int) => x; _ => 2 }`, `1:16: enum Shape has no variant Nope`},
		{`i = match i { nope(x int) => x; _ => 2 }`, `1:15: undefined: nope`},
		{`type T struct{}; i = match sh { T.Circle(r) => int(r); _ => 2 }`, `1:35: T.Circle undefined (type T has no field or method Circle)`},
		{`i = match sh { l.Circle(r) => int(r); _ => 2 }`, `1:18: l.Circle undefined (type Level has no field or method Circle)`},
		{`i = match l { len(nope) => 1; _ => 2 }`, `1:19: undefined: nope`},

		// Something else has the name of the enum.
		{`Level := l; i = match Level { Debug => 1; _ => 2 }`, `1:31: Debug needs its enum: Level.Debug, but another Level hides it here: rename that one`},
		{`Level := l; i = match Level { Level.Debug => 1; _ => 2 }`, `1:31: another Level hides the one of the enum here: rename that one`},
		{`Shape := sh; i = match sh { Shape.Circle(r) => int(r); Shape.Rect(w, h) if w > h => 2; _ => 2 }`,
			`1:29: another Shape hides the one of the enum here: rename that one; 1:56: another Shape hides the one of the enum here: rename that one`},
		{`Level := struct{ Debug Level }{l}; i = match l { Level.Debug => 1; _ => 2 }`,
			`1:50: Level.Debug is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == Level.Debug`},
		{`i = match i { (x string) => len(x) }`, `1:18: x has type int, not string`},
		{`i = match i { 1, (x int) => x }`, `1:19: x is not in 1: all the patterns of an arm have the same variables`},
		{`i = match nope { Shape.Circle(r int) => r; (x int) => x }`, `1:11: undefined: nope`},
		{`i = match nope { nil => 1; Shape.Circle(r) => r; x => x }`, `1:11: undefined: nope`},
		{`i = match nil { nil => 1; _ => 2 }`, `1:11: use of untyped nil in match expression`},
		{`i = match i { n if i => n; _ => 2 }`, `1:20: non-boolean guard in match expression`},
		{`x := match l { Level.Debug => 1; _ => "a" }; _ = x`, `1:6: the arms of the match expression have different types: untyped int and untyped string`},
		{`i = match l { Level.Debug => 1; _ => "a" }`, `1:38: cannot use "a" (untyped string constant) as int value in assignment`},
		{`i = match l { Level.Debug => { return }; _ => 1 }`, `1:32: a return statement in an arm of match has one value, that of the arm, and not 0`},
		{`i = match l { Level.Debug => { return 1, nope }; _ => 1 }`, `1:42: undefined: nope; 1:39: a return statement in an arm of match has one value, that of the arm, and not 2`},
		{`i = match l { Level.Debug => { return try1() }; _ => 1 }`, `1:39: multiple-value try1() (value of type (int, error)) in single-value context`},
		{`i = match l { Level.Debug => { return fail() }; _ => 1 }`, `1:39: fail() (no value) used as value`},
		{`i = match l { Level.Debug => { return int }; _ => 1 }`, `1:39: int (type) is not an expression`},
		{`i = match l { Level.Debug => { fail() }; _ => 1 }`, `1:39: missing return`},
		{`i = match l { Level.Debug => {}; _ => 1 }`, `1:31: missing return`},
		{`i = match l { Level.Debug => { if c { return 1 } }; _ => 1 }`, `1:50: missing return`},
		{`i = match l { Level.Debug => { return "a" }; _ => { return 1 } }`, `1:39: cannot use "a" (untyped string constant) as int value in assignment`},
		{`x := match l { Level.Debug => { return "a" }; _ => { return 1 } }; _ = x`, `1:6: the arms of the match expression have different types: untyped string and untyped int`},
		{`i = match l { Level.Debug => { x := 1; return 2 }; _ => 1 }`, `1:32: declared and not used: x`},
		{`for { i = match l { Level.Debug => { break }; _ => { continue } } }`, `1:38: break not in for, switch, or select statement; 1:44: missing return; 1:54: continue not in for statement; 1:63: missing return`},
		{`L: for { i = match l { Level.Debug => { break L }; _ => 1 } }`, `1:47: invalid break label L; 1:49: missing return; 1:1: label L declared and not used`},
		{`i = match l { Level.Debug => { goto End }; _ => 1 }; End: i = 2`, `1:37: label End not declared; 1:54: label End declared and not used`},
		{`i = match l { Level.Debug => { return try1()? }; _ => 1 }`, `1:45: cannot use ? in a function whose last result is not error`},
		{`x := match l { Level.Debug => { return y => y }; _ => 1 }; _ = x`, `1:40: cannot infer the type of y: write it, as in (y int) => y`},
		{`i = match l { Level.Debug => fail(); _ => 1 }`, `1:30: fail() (no value) used as value`},
		{`i = match l { _ => panic(1) }`, `1:5: the match expression has no value: none of its arms has one`},
		{`i = match l { Level.Debug => { panic(1) }; _ => { for {} } }`, `1:5: the match expression has no value: none of its arms has one`},
		{`match l { Level.Debug => 1; _ => fail() }`, `1:26: 1 (untyped int constant) is not used`},
		// Statements without braces.
		{`match l { Level.Debug => i++; Level.Info => i = 2; Level.Warn => ch <- i; _ => p ??= new(1) }`, `1:66: undefined: ch`},
		{`match sh { Shape.Circle(r) if r > 1 => i = int(r); Shape.Rect(w, h) => i += int(w * h); _ => i = try1()? }`, `1:104: cannot use ? in a function whose last result is not error`},
		{`match l { Level.Debug => nope++; Level.Info => i = "a"; Level.Warn => 1 = i; _ => s++ }`, `1:26: undefined: nope; 1:52: cannot use "a" (untyped string constant) as int value in assignment; 1:71: cannot assign to 1 (neither addressable nor a map index expression); 1:83: invalid operation: s++ (non-numeric type string)`},
		{`match sh { Shape.Circle(r) => r = 1; _ => fail() }`, `1:25: declared and not used: r`},
		{`match l { Level.Debug => i++; Level.Info => i-- }`, `1:1: match is not exhaustive: missing Level.Warn, Level.Error`},
		{`i = match l { Level.Debug => i++; _ => 1 }`, `1:30: a statement gives no value to the match expression: write a block that returns it, as in { n++; return n }`},
		{`x := match l { Level.Debug => nope = 1; _ => { i = 2 } }; _ = x`, `1:31: undefined: nope; 1:31: a statement gives no value to the match expression: write a block that returns it, as in { n++; return n }; 1:54: missing return`},
		{`f := (n int) => match n { 0 => i++; _ => i = n }; f(1)`, `1:32: a statement gives no value to the match expression: write a block that returns it, as in { n++; return n }; 1:42: a statement gives no value to the match expression: write a block that returns it, as in { n++; return n }`},
		{`var f func(int) = n => match n { 0 => i++; _ => i = n }; f(1)`, ``},
		{`(match l { Level.Debug => 1; _ => 2 })`, `1:1: (match l {…}) (untyped int value) is not used`},
		{`match l { Level.Debug => { break }; _ => {} }`, `1:28: break not in for, switch, or select statement`},
		{`for { match l { Level.Debug => { fallthrough }; _ => {} } }`, `1:34: fallthrough statement out of place`},
		{`L: match l { Level.Debug => { break L }; _ => {} }`, `1:37: invalid break label L; 1:1: label L declared and not used`},
		{`match l { Level.Debug => { x := 1 }; _ => {} }`, `1:28: declared and not used: x`},
		{`go match l { _ => fail }()`, ``},
		// Several values.
		{`i = match (l, c) { (Level.Debug, true) => 1; (Level.Info, _) => 2 }`, `1:5: match is not exhaustive: missing (Level.Debug, false), (Level.Warn, _), (Level.Error, _)`},
		{`i = match (c, d) { (true, true) => 1; (false, false) => 2 }`, `1:5: match is not exhaustive: missing (true, false), (false, true)`},
		{`i = match (sh, l) { (Shape.Circle(r), _) => int(r); (Shape.Rect, Level.Debug) => 1; (Shape.Empty, _) => 2 }`, `1:5: match is not exhaustive: missing (Shape.Rect, Level.Info), (Shape.Rect, Level.Warn), (Shape.Rect, Level.Error)`},
		{`i = match (oi, c) { (Option.Some(x), true) if x > 1 => x; (Option.None, _) => 1; (_, false) => 2 }`, `1:5: match is not exhaustive: missing (Option.Some, true) (without a guard)`},
		{`i = match (i, s) { (1, "a") => 1 }`, `1:5: match is not exhaustive: missing (_, _)`},
		{`i = match (l, c) { (_, _) => 1; (Level.Debug, true) => 2 }`, `1:33: no value gets to this arm of match; 1:20: 	this pattern has them all`},
		{`i = match (l, c) { (Level.Debug, true) => 1; (Level.Debug, true) => 2; (Level.Debug, _) => 3; (Level.Debug, false) => 4; _ => 5 }`, `1:46: duplicate pattern (Level.Debug, true) in match expression; 1:20: 	previous pattern; 1:95: duplicate pattern (Level.Debug, false) in match expression; 1:72: 	previous pattern`},
		{`i = match (l, c) { (Level.Debug, true, 1) => 1; (Level.Info) => 2; _ => 3 }`, `1:20: (Level.Debug, true, 1) has 3 patterns, but the match has 2 values; 1:49: the match has 2 values, so a pattern for them is 2 in parentheses, or _`},
		{`i = match (l, c) { x => 1 }`, `1:20: the match has 2 values, so a pattern for them is 2 in parentheses, or _`},
		{`i = match (l, c) { Level.Debug => 1; _ => 2 }`, `1:20: the match has 2 values, so a pattern for them is 2 in parentheses, or _`},
		{`i = match l { (Level.Debug, true) => 1; _ => 2 }`, `1:15: the match has one value, so a pattern for it cannot be several in parentheses`},
		{`i = match (l, c) { (x, true), (Level.Info, y) => 1; _ => 2 }`, `1:21: x is not in (Level.Info, y): all the patterns of an arm have the same variables; 1:44: y is not in (x, true): all the patterns of an arm have the same variables`},
		{`i = match (l, c) { (x, x) => 1 }`, `1:24: x redeclared in this block; 1:21: 	other declaration of x; 1:21: declared and not used: x`},
		{`i = match (l, c) { (Shape.Circle, true) => 1; _ => 2 }`, `1:21: Shape.Circle is not a variant of Level, the type of l`},
		{`i = match (l, c) { (x Shape, true) => 1; _ => 2 }`, `1:23: x has type Level, not Shape; 1:21: declared and not used: x`},
		{`i = match (fail(), l) { _ => 1 }`, `1:12: fail() (no value) used as value`},
		{`i = match (nil, l) { _ => 1 }`, `1:12: use of untyped nil in match expression`},

		// The results of a call.
		{`i = match try1() { (n, nil) => n }`, `1:5: match is not exhaustive: missing (_, _)`},
		{`i = match try2() { (Level.Debug, _, nil) => 1; (_, Shape.Empty, _) => 2; (_, _, x *MyErr) => len(x.Error()) }`, `1:5: match is not exhaustive: missing (Level.Debug, Shape.Circle, _), (Level.Debug, Shape.Rect, _), (Level.Info, Shape.Circle, _), (Level.Info, Shape.Rect, _), (Level.Warn, Shape.Circle, _), (Level.Warn, Shape.Rect, _), (Level.Error, Shape.Circle, _), (Level.Error, Shape.Rect, _)`},
		{`i = match try1() { (n, nil, 2) => 1; (1) => 2; n => 3; _ => 4 }`, `1:20: (n, nil, 2) has 3 patterns, but the match has 2 values; 1:38: the match has 2 values, so a pattern for them is 2 in parentheses, or _; 1:48: the match has 2 values, so a pattern for them is 2 in parentheses, or _`},
		{`i = match try1() { (_, _) => 1; (1, nil) => 2 }`, `1:33: no value gets to this arm of match; 1:20: 	this pattern has them all`},
		{`i = match try1() { (_, "a") => 1; _ => 2 }`, `1:24: "a" is not an error, so errors.Is cannot look for it in the 2nd value`},
		{`i = match try1() { (_, $"a{s}") => len(s); _ => 2 }`, `1:24: this is a pattern for a string, but the 2nd value has type error: its text is that of its method Error`},
		{`i = match try2() { (_, Level.Debug, _) => 1; _ => 2 }`, `1:24: Level.Debug is not a variant of Shape, the type of the 2nd value`},
		{`i = match two() { ([x, _], _) => x; _ => 2 }`, `1:20: the 1st value is a pointer, which can be nil, and this is a pattern for what it points to: declare it before the match, and use * and its name`},
		{`i = match two() { (_, [_, ...rest]) => len(rest) }`, `1:27: the rest of an array has no name in a pattern: for a slice with it, declare the array before the match, and use it as one, as in a[:]`},
		{`i = match fail() { _ => 1 }`, `1:11: fail() (no value) used as value`},
		{`i = match (try1(), c) { _ => 1 }`, `1:12: multiple-value try1() (value of type (int, error)) in single-value context`},
		{`i = match map[int]int{}[1] { (x, true) => x; _ => 1 }`, `1:30: the match has one value, so a pattern for it cannot be several in parentheses (for its ok, declare both before: v, ok := map[int]int{}[1])`},
		{`i = match <-make(chan int) { (x, true) => x; _ => 1 }`, `1:30: the match has one value, so a pattern for it cannot be several in parentheses (for its ok, declare both before: v, ok := <-make(chan int))`},
		{`i = match a.(int) { (x, true) => x; _ => 1 }`, `1:21: the match has one value, so a pattern for it cannot be several in parentheses (for its ok, declare both before: v, ok := a.(int))`},

		{`i = match e { (me) => 1 }`, `1:5: match is not exhaustive: missing _`},
		{`i = match e { (x MyErr) => 1; _ => 2 }`, `1:15: MyErr is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`i = match e { (_ int) => 1; _ => 2 }`, `1:15: int is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`i = match e { 1 => 1; _ => 2 }`, `1:15: 1 is not an error, so errors.Is cannot look for it in e`},
		{`i = match e { id(e) => 1; _ => 2 }`, `1:15: id(e) is not nil, a constant or the name of a variable, which errors.Is can look for in e: to compare with it, use a guard, as in e if errors.Is(e, id(e))`},
		{`i = match e { e => 1; me => 2 }`, `1:23: no value gets to this arm of match; 1:15: 	this pattern has them all; 1:15: declared and not used: e; 1:23: declared and not used: me`},
		{`i = match e { (me), (e) => 1; (me) => 2; (x *MyErr) => len(x.Error()); (_ *MyErr) => 3; _ => 4 }`, `1:31: duplicate pattern (me) in match expression; 1:15: 	previous pattern; 1:72: duplicate pattern (_ *MyErr) in match expression; 1:42: 	previous pattern`},
		{`i = match e { (x interface{ Timeout() bool }), (me) => 1; _ => 2 }`, `1:16: x is not in (me): all the patterns of an arm have the same variables`},
		{`i = match e { (x *MyErr) => 1; _ => 2 }`, `1:16: declared and not used: x`},
		{`i = match e { (limit) => 1; _ => 2 }`, `1:15: (limit) is not an error, so errors.Is cannot look for it in e`},
		{`i = match a { (x *MyErr) => len(x.Error()); _ => 2 }`, ``}, // a is not an error, but another interface
		{`i = match (e, e) { (x, y *MyErr) => len(x.Error() + y.Error()); _ => 2 }`, `1:21: x cannot have the type of y: errors.As looks for *MyErr only in y; say a type for x`},
		{`i = match (e, e) { (_, y *MyErr) => len(y.Error()); (x error, _ *MyErr) => len(x.Error()); _ => 2 }`, `1:53: duplicate pattern (_, _ *MyErr) in match expression; 1:20: 	previous pattern`},

		{`sh = match nil { _ => 1 }`, `1:12: use of untyped nil in match expression; 1:23: cannot use 1 (constant of type int) as Shape value in assignment: int does not implement Shape (it is not one of its variants)`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestMatchErrorTypeParams tests type parameters as the types that errors.As looks for.
func TestMatchErrorTypeParams(t *testing.T) {
	for _, test := range []struct{ decl, want string }{
		{`func _[T any](err error) int { return match err { (_ T) => 1; _ => 2 } }`, `1:51: T does not implement error, so errors.As cannot look for it in err: it could be another type than an interface`},
		{`func _[T interface{ Timeout() bool }](err error) bool { return err is (_ T) }`, `1:71: T does not implement error, so errors.As cannot look for it in err: it could be another type than an interface`},
		{`func _[T interface{ error; Timeout() bool }](err error) int { return match err { (x T) => len(x.Error()); _ => 2 } }`, ``},
		{`func _[T *MyErr](err error) bool { return err is (_ T) }`, `1:50: T does not implement error, so errors.As cannot look for it in err: it could be another type than an interface`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

// TestMatchTypes tests the patterns that take the values of a type, in a match on a value of
// an interface that is not an enum nor an error.
func TestMatchTypes(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`i = match a { (n int) => n; (s string) => len(s); nil => 0; (_ []int), (_ map[int]int) => 2; _ => 1 }`, ``},
		{`i = match a { (n int) => n }`, `1:5: match is not exhaustive: missing _`},
		{`i = match a { (n int) => n; (m int) => m; _ => 0 }`, `1:29: duplicate pattern (m int) in match expression; 1:15: 	previous pattern`},
		{`i = match a { _ => 0; (n int) => n }`, `1:23: no value gets to this arm of match; 1:15: 	this pattern has them all`},
		{`i = match a { (x any) => len([]any{x}); (n int) => n }`, `1:41: no value gets to this arm of match; 1:15: 	this pattern has them all`},
		{`i = match a { (n int) if n > 0 => n; (n int) => -n; 1.5 => 2; _ => 0 }`, ``},
		{`i = match a { (n int), (s string) => 1; _ => 0 }`, `1:16: n is not in (s string): all the patterns of an arm have the same variables; 1:25: s is not in (n int): all the patterns of an arm have the same variables`},
		{`var ar interface{ Area() float64 }; i = match ar { (n int) => n; _ => 0 }`, `1:52: ar cannot have type int, which does not implement interface{Area() float64} (missing method Area)`},
		{`var ar interface{ Area() float64 }; i = match ar { (s Shape) => int(s.Area()); (_ interface{ Scale(float64) Shape }) => 2; _ => 0 }`, ``},
		{`i = match a { (n Nope) => 1; _ => 0 }`, `1:18: undefined: Nope`},
		{`i = match pair { Pair.Any(n int) => n; Pair.Any(_ string) => 1; _ => 0 }`, ``},
		{`i = match (a, i) { (n int, 0) => n; (_ string, m) => m; _ => 0 }`, ``},
		{`i = match (a, a) { (x, y int) => y; _ => 0 }`, `1:21: x cannot have the type of y: only the value of y is asked whether it has type int; say a type for x`},
		{`i = match (a, a) { (x any, y int) => y + len([]any{x}); _ => 0 }`, ``},
		{`i = match a { (_ int) => 1; 1 => 2; _ => 0 }`, "1:29: duplicate pattern 1 in match expression; 1:15: \tprevious pattern"},
		{`i = match a { (_ Level) => 1; Level.Info => 2; (_ int) if i > 0 => 3; 3 => 4; _ => 0 }`, "1:31: duplicate pattern Level.Info in match expression; 1:15: \tprevious pattern"},
		{`i = match pair { Pair.Any(_ int) => 1; Pair.Any(1) => 2; _ => 0 }`, "1:40: duplicate pattern Pair.Any(1) in match expression; 1:18: \tprevious pattern"},
		{`i = match a { (_ int64) => 1; 1 => 2; (_ interface{ String() string }) => 3; Level.Info => 4; nil => 5; _ => 0 }`, ``},
		{`c = a is (n int) && n > 0`, ``},
		{`c = a is (_ int) || a is (_ string)`, ``},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
	for _, test := range []struct{ decl, want string }{
		{`func _[T any](v T) int { return match v { (n int) => n; _ => 0 } }`, `1:46: n has type T, not int; 1:57: no value gets to this arm of match; 1:43: 	this pattern has them all`},
		{`func _[T any](v any) int { return match v { (_ T) => 1; _ => 0 } }`, ``},
		{`func _[T any](v any) bool { return v is (x T) && any(x) != nil }`, ``},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

// TestTerminatingMatch tests whether a function can end in a match expression.
func TestTerminatingMatch(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`match l { Level.Debug => { return 1 }; _ => panic("no") }`, ``},
		{`match l { Level.Debug => { return 1 }; _ => match c { true => { return 1 }; false => { return 2 } } }`, ``},
		{`match l { Level.Debug => { return 1 }; _ => fail() }`, `missing return`},
		{`match l { Level.Debug => { return 1 }; _ => i++ }`, `missing return`},
		{`for { match l { Level.Debug => { return 1 }; _ => i++ } }`, ``},
		{`for { match l { Level.Debug => { return 1 }; _ => fail() } }`, ``},
		{`for { match l { Level.Debug => { break }; _ => fail() } }`, `missing return`},
		{`L: for { match l { Level.Debug => { break L }; _ => fail() } }`, `missing return`},
		{`for { match l { Level.Debug => { for { break } }; _ => fail() } }`, ``},
		{`switch { default: match l { Level.Debug => { return 1 }; _ => { return 2 } } }`, ``},
		{`switch { default: match l { Level.Debug => { break }; _ => { return 2 } } }`, `missing return`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"func _() int {\n"+test.code+"\n}\n")
		got := strings.Join(errs, "; ")
		if i := strings.Index(got, ": "); i >= 0 {
			got = got[i+2:]
		}
		if got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestMatchOutsideFunctions tests the statements in the arms of a match
// expression that is not in a function.
func TestMatchOutsideFunctions(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`var x = match 1 { 1 => { return 2 }, _ => 3 }`, ``},
		{`var x int = match 1 { 1 => { n := 2; return n }, _ => { panic("no") } }`, ``},
		{`var x func(int) int = match 1 { 1 => { n := 2; return y => y + n }, _ => nil }`, ``},
		{`var x = match 1 { 1 => { return nope }, _ => 3 }`, `1:33: undefined: nope`},
		{`var x = match 1 { 1 => { if true { return } }, _ => 3 }`, `1:36: a return statement in an arm of match has one value, that of the arm, and not 0; 1:45: missing return`},
		{`var x = match 1 { 1 => { a := 1; return match 2 { 2 => { b := 2; return 3 }, _ => 4 } }, _ => 3 }`, `1:26: declared and not used: a; 1:58: declared and not used: b`},
		{`var x = match 1 { 1 => { return f()? }, _ => 3 }; func f() (int, error) { return 1, nil }`, `1:36: cannot use ? outside a function`},
		{`var x = if match 1 { _ => { return } }; true { 1 } else { 2 }`, `1:29: cannot use return outside a function`},
		{`var x = match 1 { _ => if match 1 { _ => { for { return nope } } }; true { 1 } else { 2 } }`, `1:50: cannot use return outside a function; 1:57: undefined: nope`},
		{`var x = if match 1 { _ => { func() { return }(); _ = match 1 { _ => { return 3 } } } }; true { 1 } else { 2 }`, ``},
	} {
		_, errs := checkGotySrc(t, "package p\n//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestEnumCycles tests that the type checker reports the enums that depend on a
// value that depends on them, whatever the cycle goes through.
func TestEnumCycles(t *testing.T) {
	for _, enum := range []string{
		"enum E[T any] { A(y [len(x)]T), B }",
		"enum E[T any] { B, A(y T), C(z [len(x)]T) }",
		"enum E[T [len(x)]int] { A(y T), B }",
		"enum E[T x.y] { A(y T), B }",
		"enum E[T interface{ [len(x)]int; m(E[T]) }] { A(y T), B }",
		"enum E[T any] { A(y E[[len(x)]T]), B }",
		"enum E[T any] { A(y F[T]), B }; enum F[T any] { C(y [len(x)]T), D(e E[T]) }",
		"enum E[T any] { A(y T), B }; func (e E[T]) m(a [len(x)]T) {}",
		"type E[T any] = F[T]; enum F[T any] { A(y [len(x)]T), B }",
		"enum E[T C] { A(y T), B }; type C interface{ m([len(x)]int) }",
		"enum E[T C] { A(y T), B }; enum C { D(y [len(x)]int), F }",
	} {
		for _, value := range []string{
			"E.A(1)", "E.A", "E.B", "E[int].A(1)", "E[int].B", "E[[2]int].A([2]int{})", "E[E[int]].A(E.B)", "E.A(E.A(1))",
			"match E[int].B { E.A(y) => { z := y; return z }, E.B => { return 1 } }", "match E[int].B { E.A(y) => y, E.B => 1 }", "match E[int].B { E.A(y) => y, _ => 1 }",
			"func() E[int] { return E.B }", "func() E[int] { return E.A(1) }",
			"func(e E[int]) any { return match e { E.A(y) => y, E.B => e } }", "if x[0] == nil { E[int].B } else { E.B }",
			"E[int].B.m", "E[int].B.String()",
		} {
			code := enum + "; var x = [...]any{" + value + "}"
			_, errs := checkGotySrc(t, "package p\n//line f:1:1\n"+code+"\n")
			if got := strings.Join(errs, "; "); !strings.Contains(got, "invalid recursive type") && !strings.Contains(got, "cycle") {
				t.Errorf("%s: no cycle in the errors: %s", code, got)
			}
		}
	}
}

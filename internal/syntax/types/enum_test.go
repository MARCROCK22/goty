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
func takesOpt(Option[float64]) Option[int]  { return nil }
func try1() (int, error)                    { return 0, nil }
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
		{`x := match l { Debug => 1; Info, Warn => 2; Error => 3 }; i = x`, "int"},
		{`x := match l { Level.Debug => 1; _ => 2.5 }; f = x`, "float64"},
		{`f = match l { Level.Debug => 1; 1, 2, 3 => 2 }`, "float64"},
		{`s = match sh { Circle(r) if r > 10 => "big"; Circle(r) => string(rune(r)); Rect(w, _) => string(rune(w)); Empty => "" }`, "string | r float64 | r float64 | w float64"},
		{`s = match sh { Circle(r) if r > 1 => "b"; Shape.Circle => "a"; Rect(_, _), Empty => "c" }`, "string | r float64"},
		{`i = match oi { Some(x) => x; None => 0 }`, "int | x int"},
		{`x := match os { Option.Some(x) => x; Option[string].None => "" }; s = x`, "string | x string"},
		{`e = match i { 0 => nil; 1, 2 => me; n if n > 5 => e; _ => nil }`, "error | n int"},
		{`s = match s { "a" => "b"; x => x + "c" }`, "string | x string"},
		{`i = match c { true => 1; false => 2 }`, "int"},
		{`i = match i > 2 { true => 1; false => 2 }`, "int"},
		{`i = match p { nil => 1; x => *x }`, "int | x *int"},
		{`i = match a { 1, "a" => 1; nil => 2; x => len(x.(string)) }`, "int | x any"},
		{`i = match try1()? { 1 => 1; _ => 2 }`, "int"},
		{`i = match l { Debug => 1; Warn => panic("no"); _ => 2 }`, "int"},
		{`x := match l { Debug => Option.Some(1); _ => Option.None }; oi = x`, "Option[int]"},
		{`i = match l { Debug => match sh { Circle => 1; _ => 2 }; _ => if c { 1 } else { 2 } }`, "int int"},
		{`i = match 1 << 3 { 8 => 1; n => n }`, "int | n int"},
		{`i = match sh { nil => 0; Circle(_) => 1; x => int(x.Area()) }`, "int | x Shape"},

		// With the types of the variables.
		{`s = match sh { Circle(r float64) if r > 10 => "big"; Rect(w, h float64) if w > h => string(rune(w + h)); Shape.Rect(w, _ float64) => string(rune(w)); _ => "" }`,
			"string | r float64 | w float64 | h float64 | w float64"},
		{`i = match oi { Some(x int) => x; None => 0 }`, "int | x int"},
		{`i = match oi { Option[int].Some(int int) => int; None => 0 }`, "int | int int"},
		{`i = match p { nil => 1; (x *int) if *x > 1 => 2; (_ *int) => 3 }`, "int | x *int"},
		{`i = match i { 1 => 1; (N int) => N }`, "int | N int"},
		{`i = match i { (int int) => int }`, "int | int int"},
		{`match l { (Debug Level) => { _ = Debug } }`, "novalue | Debug Level"},

		// Nested patterns.
		{`f = match osh { Some(Circle(r)) => r; Some(Rect(w, h)) => w * h; Some(Empty), None => 0 }`, "float64 | r float64 | w float64 | h float64"},
		{`i = match oi { Some(1), Some(limit) => 1; Some(-2) => 2; Some(x) => x; None => 0 }`, "int | x int"},
		{`i = match oo { Some(Some(0)) => 0; Some(Option.Some(x)) if x > 1 => x; Some(Option[int].Some(x)) => x; Some(None) => 1; Option[Option[int]].None => 2 }`, "int | x int | x int"},
		{`i = match osh { Some(nil) => 0; Some(Circle) => 1; Some(x) => int(x.Area()); None => 2 }`, "int | x Shape"},
		{`i = match pair { Levels(Debug, Level.Info) => 0; Levels(Level.Warn, x) => int(x); Levels(_, 3) => 1; _ => 2 }`, "int | x Level"},
		{`i = match pair { Levels => 0; Both(Circle(r), true) => int(r); Both(_, true) => 1; Both(_, false) => 2; Any(1), Any("a"), Any(nil) => 3; Any(x) => x.(int) }`, "int | r float64 | x any"},
		{`i = match pair { Levels(Debug, _), Levels(_, Debug) => 0; Levels(Info, Info), Levels(Info, Warn), Levels(Info, Error) => 1; Levels(Warn, _) => 2; Levels(Error, Info), Levels(Error, Warn), Levels(Error, Error) => 3; Both, Any => 4 }`, "int"},
		// Each variable has its type or not, and it is also that of the ones before it.
		{`f = match osh { Some(Circle(r float64)) => r; Some(Rect(w, h float64)) if h > 1 => w * h; Some(Rect(_, h float64)) => h; Some(Empty) => 0; None => 0 }`, "float64 | r float64 | w float64 | h float64 | h float64"},
		{`f = match pair { Both(Rect(w float64, h), on bool) if on => w * h; Both(x Shape, on) if on => x.Area(); Both(Circle(Circle float64), _) => Circle; Both(_, on bool) if on => 1; _ => 0 }`,
			"float64 | w float64 | h float64 | on bool | x Shape | on bool | Circle float64 | on bool"},
		{`i = match pair { Levels(Debug, b Level) => int(b); Levels(a, Info) => int(a); Levels(a, b Level) => int(a + b); _ => 2 }`, "int | b Level | a Level | a Level | b Level"},
		{`i = match oi { Some(limit int) => limit; None => 0 }`, "int | limit int"},

		// Blocks that return the value.
		{`x := match l { Debug => { return 1 }; _ => { if c { return 2.5 }; return 3 } }; f = x`, "float64"},
		{`e = match i { 0 => { return nil }; 1 => { return me }; _ => { panic("no") } }`, "error"},
		{`x := match i { 0 => { return nil }; _ => me }; _ = x`, "*MyErr"},
		{`i = match sh { Circle(r) => { n := int(r); for n > 10 { n /= 2; if n == 7 { return n } }; return n }; _ => 0 }`, "int | r float64"},
		{`i = match l { Debug => { x := match c { true => { return "a" }; false => "b" }; return len(x) }; _ => 0 }`, "int string"},
		{`i = match l { Debug => { match c { true => { return 1 }; false => { return 2 } } }; _ => 0 }`, "int novalue"},
		{`i = match l { Debug => { f := func() string { return "a" }; return len(f()) }; _ => { for {} } }`, "int"},
		{`oi = match l { Debug => { return Option.Some(1) }; _ => { return Option.None } }`, "Option[int]"},
		{`var g func(int) int = match l { Debug => { return x => x }; _ => { if c { return y => y + 1 }; return nil } }; _ = g`, "func(int) int"},
		{`i = match l { Debug => { n := try1()?; return n }; _ => try1()? }`, "int"},
		{`i = match l { Debug => { L: for { for { if c { break L }; continue L } }; goto End; End: return 1 }; _ => 0 }; L: for { break L }`, "int"},
		{`i = match l { Debug => { defer fail(); return 1 }; _ => 0 }`, "int"},

		// Statements.
		{`match l { Debug => fail(); Info => { i = 1; s = "a" }; _ => {} }`, "novalue"},
		{`for { match l { Debug => { break }; _ => { continue } } }`, "novalue"},
		{`L: for { match l { Debug => { break L }; _ => { continue L } } }`, "novalue"},
		{`match sh { Circle(r) => { f = r; return 1, nil }; _ => match l { Debug => fail(); _ => {} } }`, "novalue novalue | r float64"},
		{`match l { Debug => { goto End }; _ => fail() }; End: i = 1`, "novalue"},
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
		{`i = match l { Debug => 1; Info => 2 }`, `1:5: match is not exhaustive: missing Warn, Error`},
		{`i = match l { Debug => 1; Info => 2; Warn if c => 3; Error => 4 }`, `1:5: match is not exhaustive: missing Warn (without a guard)`},
		{`i = match sh { Circle(r) if r > 1 => 1; Empty => 2 }`, `1:5: match is not exhaustive: missing Circle (without a guard), Rect`},
		{`i = match oi { Some(x) => x }`, `1:5: match is not exhaustive: missing None`},
		{`i = match c { true => 1 }`, `1:5: match is not exhaustive: missing false`},
		{`i = match i { 1 => 1; n if n > 2 => 1 }`, `1:5: match is not exhaustive: missing _`},
		{`i = match l { _ => 1; Debug => 2 }`, `1:23: no value gets to this arm of match; 1:15: 	this pattern has them all`},
		{`i = match l { Debug => 1; Debug, Info => 2; Level.Debug if c => 1; 1 => 2; _ => 3 }`, `1:27: duplicate pattern Debug in match expression; 1:15: 	previous pattern; 1:45: duplicate pattern Debug in match expression; 1:15: 	previous pattern; 1:68: duplicate pattern 1 in match expression; 1:34: 	previous pattern`},
		{`i = match sh { Circle => 1; Circle(r) => int(r); _ => 2 }`, `1:29: duplicate pattern Circle in match expression; 1:16: 	previous pattern`},
		{`i = match p { nil => 1; nil => 2; _ => 2 }`, `1:25: duplicate pattern nil in match expression; 1:15: 	previous pattern`},
		{`i = match l { Nope => 1; _ => 2 }`, `1:15: enum Level has no variant Nope`},
		{`i = match l { Level.Nope => 1; _ => 2 }`, `1:21: enum Level has no variant Nope`},
		{`i = match sh { Nope(x) => x; _ => 2 }`, `1:16: enum Shape has no variant Nope`},
		{`i = match sh { Shape.Nope(x) => x; _ => 2 }`, `1:22: enum Shape has no variant Nope`},
		{`i = match sh { Level.Debug => 1; _ => 2 }`, `1:16: Level.Debug is not a variant of Shape, the type of sh`},
		{`i = match oi { Option[string].Some(x) => x; _ => 2 }`, `1:16: Option[string].Some is not a variant of Option[int], the type of oi`},
		{`i = match any(i) { Level.Debug => 1; Level.Info, nil => 3; _ => 2 }`, ``},
		{`i = match any(i) { Level.Nope => 1; _ => 2 }`, `1:26: enum Level has no variant Nope`},
		{`i = match any(i) { Shape.Empty => 1; _ => 2 }`, `1:20: Shape.Empty is not a variant of any, the type of any(i)`},
		{`i = match i { Shape.Circle(r) => r; _ => 2 }`, `1:15: Shape.Circle is not a variant of int, the type of i`},
		{`i = match sh { Rect(w) => 1; _ => 2 }`, `1:22: Shape.Rect has 2 data, not 1: Shape.Rect(w, h)`},
		{`i = match sh { Empty() => 1; _ => 2 }`, `1:21: Shape.Empty has no data: write it without ()`},
		{`i = match l { Debug(x) => 1; _ => 2 }`, `1:20: Level.Debug has no data: write it without ()`},
		{`i = match sh { Circle(r), Empty => int(r); _ => 2 }`, `1:23: a pattern with variables must be the only one of its arm: r`},
		{`i = match i { 1, n => n }`, `1:18: a pattern with variables must be the only one of its arm: n`},
		{`i = match sh { Rect(w, w) => int(w); _ => 2 }`, `1:24: w redeclared in this block; 1:21: 	other declaration of w`},
		{`i = match sh { Circle(r) => 1; _ => 2 }`, `1:23: declared and not used: r`},
		{`i = match i { n => 1 }`, `1:15: declared and not used: n`},
		{`i = match i { "a" => 1; _ => 2 }`, `1:15: cannot convert "a" (untyped string constant) to type int`},
		{`i = match i { 1.5 => 1; _ => 2 }`, `1:15: 1.5 (untyped float constant) truncated to int`},
		{`i = match i { Nope => 1; _ => 2 }`, `1:15: undefined: Nope`},
		{`i = match i { i + 1 => 1; _ => 2 }`, `1:15: i + 1 is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == i + 1`},
		{`i = match i { nil => 1; _ => 2 }`, `1:15: cannot convert nil to type int`},
		{`i = match sh { Circle(r int) => r; _ => 2 }`, `1:25: r has type float64, not int`},
		{`i = match sh { Rect(w, h int) => int(w + h); _ => 2 }`, `1:26: w has type float64, not int`},
		{`i = match sh { Rect(w, h float32) => 1; _ => 2 }`, `1:26: w has type float64, not float32; 1:21: declared and not used: w; 1:24: declared and not used: h`},
		{`i = match sh { Circle(r nope) => int(r); _ => 2 }`, `1:25: undefined: nope`},
		{`i = match sh { Circle(r f) => int(r); _ => 2 }`, `1:25: f (package-level variable) is not a type`},
		{`i = match osh { Some(Circle(r)) => int(r); None => 1 }`, `1:5: match is not exhaustive: missing Some(Rect), Some(Empty)`},
		{`i = match osh { Some(Circle(r)) if r > 1 => 1 }`, `1:5: match is not exhaustive: missing Some, None`},
		{`i = match osh { Some(Circle(r)) if r > 1 => 1; Some(Rect), Some(Empty), None => 2 }`, `1:5: match is not exhaustive: missing Some(Circle) (without a guard)`},
		{`i = match osh { Some(Circle(1)) => 1; Some(Rect(_, 2)), Some(Empty) => 2; None => 3 }`, `1:5: match is not exhaustive: missing Some(Circle(_)), Some(Rect(_, _))`},
		{`i = match oo { Some(Some(1)) => 1; None => 2 }`, `1:5: match is not exhaustive: missing Some(Some(_)), Some(None)`},
		{`i = match pair { Both(Circle, true) => 1; Both(Rect, _) => 2; Levels, Any(1) => 3 }`, `1:5: match is not exhaustive: missing Both(Circle, false), Both(Empty, _), Any(_)`},
		{`i = match pair { Levels(Debug, _) => 1; Levels(_, Info) => 2; Both, Any => 3 }`, `1:5: match is not exhaustive: missing Levels(Info, Debug), Levels(Info, Warn), Levels(Info, Error), Levels(Warn, Debug), Levels(Warn, Warn), Levels(Warn, Error), Levels(Error, Debug), Levels(Error, Warn), Levels(Error, Error)`},
		{`i = match osh { Some(_) => 1; Some(Circle) => 2; None => 3 }`, `1:31: duplicate pattern Some(Circle) in match expression; 1:17: 	previous pattern`},
		{`i = match osh { Some(Circle(1)), Some(Circle(r)) => 1; Some(Circle(_)) => 2; _ => 3 }`, `1:46: a pattern with variables must be the only one of its arm: r; 1:56: duplicate pattern Some(Circle) in match expression; 1:34: 	previous pattern; 1:46: declared and not used: r`},
		{`i = match oi { Some(3) => 1; Some(limit) => 2; _ => 3 }`, `1:30: duplicate pattern Some(limit) in match expression; 1:16: 	previous pattern`},
		{`i = match oi { Some("a") => 1; _ => 3 }`, `1:21: cannot convert "a" (untyped string constant) to type int`},
		{`i = match oi { Some(s) => 1; _ => 3 }`, `1:21: declared and not used: s`},
		{`i = match l { (Debug), ((Info)) => 1; _ => 3 }`, `1:15: a variant in a pattern cannot be in parentheses; 1:24: a variant in a pattern cannot be in parentheses`},
		{`i = match osh { Some((Circle(r))) => int(r); (Some(x)) => 1; _ => 3 }`, `1:22: a variant in a pattern cannot be in parentheses; 1:46: a variant in a pattern cannot be in parentheses`},
		{`i = match oi { Some(i + 1) => 1; _ => 3 }`, `1:21: i + 1 is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == i + 1`},
		{`i = match oi { Some(Nope) => 1; _ => 3 }`, `1:21: undefined: Nope`},
		{`i = match osh { Some(Nope) => 1; _ => 3 }`, `1:22: enum Shape has no variant Nope`},
		{`i = match osh { Some(Nope(x, _)) => 1; _ => 3 }`, `1:22: enum Shape has no variant Nope`},
		{`i = match osh { Some(Shape.Nope(1)) => 1; _ => 3 }`, `1:28: enum Shape has no variant Nope`},
		{`i = match osh { Some(Debug) => 1; _ => 3 }`, `1:22: enum Shape has no variant Debug`},
		{`i = match osh { Some(Level.Debug) => 1; _ => 3 }`, `1:22: Level.Debug is not a variant of Shape, the type of value`},
		{`i = match osh { Some(Level.Debug(x int)) => x; _ => 3 }`, `1:22: Level.Debug is not a variant of Shape, the type of value`},
		{`i = match osh { Some(Rect(1)) => 1; _ => 3 }`, `1:28: Shape.Rect has 2 data, not 1: Shape.Rect(w, h)`},
		{`i = match osh { Some(Empty()) => 1; _ => 3 }`, `1:27: Shape.Empty has no data: write it without ()`},
		{`i = match osh { Some(1) => 1; _ => 3 }`, `1:22: cannot convert 1 (untyped int constant) to type interface{Area() float64; Scale(by float64) Shape; isShape()}`},
		{`i = match sh { Rect(w, _ int) => int(w); _ => 2 }`, `1:26: w has type float64, not int`},
		{`i = match sh { Rect(limit, _ int) => 1; _ => 2 }`, `1:30: _ has type float64, not int`},
		{`i = match sh { Rect(W, h float64) => int(h); _ => 2 }`, `1:21: undefined: W`},
		{`i = match pair { Levels(a, Debug, b Level) => 1; _ => 2 }`, `1:42: Pair.Levels has 2 data, not 3: Pair.Levels(a, b)`},
		{`i = match pair { Both(Circle(r, x Shape), on bool) => 1; _ => 2 }`, `1:40: Shape.Circle has 1 data, not 2: Shape.Circle(r); 1:43: declared and not used: on`},
		{`i = match osh { Some(nope(x int)) => x; _ => 2 }`, `1:22: nope is not a variant of an enum, so it cannot have variables`},
		{`i = match osh { Some(Circle(Circle(r))) => 1; _ => 2 }`, `1:29: undefined: Circle; 1:36: undefined: r`},
		{`i = match sh { Circle(r, s float64) => 1; _ => 2 }`, `1:35: Shape.Circle has 1 data, not 2: Shape.Circle(r)`},
		{`i = match sh { Nope(x int) => x; _ => 2 }`, `1:16: enum Shape has no variant Nope`},
		{`i = match i { nope(x int) => x; _ => 2 }`, `1:15: nope is not a variant of an enum, so it cannot have variables`},
		{`i = match i { (x string) => len(x) }`, `1:18: x has type int, not string`},
		{`i = match i { 1, (x int) => x }`, `1:19: a pattern with variables must be the only one of its arm: x`},
		{`i = match nope { Circle(r int) => r; (x int) => x }`, `1:11: undefined: nope`},
		{`i = match nope { nil => 1; Circle(r) => r; x => x }`, `1:11: undefined: nope`},
		{`i = match nil { nil => 1; _ => 2 }`, `1:11: use of untyped nil in match expression`},
		{`i = match i { n if i => n; _ => 2 }`, `1:20: non-boolean guard in match expression`},
		{`x := match l { Debug => 1; _ => "a" }; _ = x`, `1:6: the arms of the match expression have different types: untyped int and untyped string`},
		{`i = match l { Debug => 1; _ => "a" }`, `1:32: cannot use "a" (untyped string constant) as int value in assignment`},
		{`i = match l { Debug => { return }; _ => 1 }`, `1:26: a return statement in an arm of match has one value, that of the arm, and not 0`},
		{`i = match l { Debug => { return 1, nope }; _ => 1 }`, `1:36: undefined: nope; 1:33: a return statement in an arm of match has one value, that of the arm, and not 2`},
		{`i = match l { Debug => { return try1() }; _ => 1 }`, `1:33: multiple-value try1() (value of type (int, error)) in single-value context`},
		{`i = match l { Debug => { return fail() }; _ => 1 }`, `1:33: fail() (no value) used as value`},
		{`i = match l { Debug => { return int }; _ => 1 }`, `1:33: int (type) is not an expression`},
		{`i = match l { Debug => { fail() }; _ => 1 }`, `1:33: missing return`},
		{`i = match l { Debug => {}; _ => 1 }`, `1:25: missing return`},
		{`i = match l { Debug => { if c { return 1 } }; _ => 1 }`, `1:44: missing return`},
		{`i = match l { Debug => { return "a" }; _ => { return 1 } }`, `1:33: cannot use "a" (untyped string constant) as int value in assignment`},
		{`x := match l { Debug => { return "a" }; _ => { return 1 } }; _ = x`, `1:6: the arms of the match expression have different types: untyped string and untyped int`},
		{`i = match l { Debug => { x := 1; return 2 }; _ => 1 }`, `1:26: declared and not used: x`},
		{`for { i = match l { Debug => { break }; _ => { continue } } }`, `1:32: break not in for, switch, or select statement; 1:38: missing return; 1:48: continue not in for statement; 1:57: missing return`},
		{`L: for { i = match l { Debug => { break L }; _ => 1 } }`, `1:41: invalid break label L; 1:43: missing return; 1:1: label L declared and not used`},
		{`i = match l { Debug => { goto End }; _ => 1 }; End: i = 2`, `1:31: label End not declared; 1:48: label End declared and not used`},
		{`i = match l { Debug => { return try1()? }; _ => 1 }`, `1:39: cannot use ? in a function whose last result is not error`},
		{`x := match l { Debug => { return y => y }; _ => 1 }; _ = x`, `1:34: cannot infer the type of y: write it, as in (y int) => y`},
		{`i = match l { Debug => fail(); _ => 1 }`, `1:24: fail() (no value) used as value`},
		{`i = match l { _ => panic(1) }`, `1:5: the match expression has no value: none of its arms has one`},
		{`i = match l { Debug => { panic(1) }; _ => { for {} } }`, `1:5: the match expression has no value: none of its arms has one`},
		{`match l { Debug => 1; _ => fail() }`, `1:20: 1 (untyped int constant) is not used`},
		{`(match l { Debug => 1; _ => 2 })`, `1:1: (match l {…}) (untyped int value) is not used`},
		{`match l { Debug => { break }; _ => {} }`, `1:22: break not in for, switch, or select statement`},
		{`for { match l { Debug => { fallthrough }; _ => {} } }`, `1:28: fallthrough statement out of place`},
		{`L: match l { Debug => { break L }; _ => {} }`, `1:31: invalid break label L; 1:1: label L declared and not used`},
		{`match l { Debug => { x := 1 }; _ => {} }`, `1:22: declared and not used: x`},
		{`go match l { _ => fail }()`, ``},
		{`sh = match nil { _ => 1 }`, `1:12: use of untyped nil in match expression; 1:23: cannot use 1 (constant of type int) as Shape value in assignment: int does not implement Shape (it is not one of its variants)`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestTerminatingMatch tests whether a function can end in a match expression.
func TestTerminatingMatch(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`match l { Debug => { return 1 }; _ => panic("no") }`, ``},
		{`match l { Debug => { return 1 }; _ => match c { true => { return 1 }; false => { return 2 } } }`, ``},
		{`match l { Debug => { return 1 }; _ => fail() }`, `missing return`},
		{`for { match l { Debug => { return 1 }; _ => fail() } }`, ``},
		{`for { match l { Debug => { break }; _ => fail() } }`, `missing return`},
		{`L: for { match l { Debug => { break L }; _ => fail() } }`, `missing return`},
		{`for { match l { Debug => { for { break } }; _ => fail() } }`, ``},
		{`switch { default: match l { Debug => { return 1 }; _ => { return 2 } } }`, ``},
		{`switch { default: match l { Debug => { break }; _ => { return 2 } } }`, `missing return`},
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
			"match E[int].B { A(y) => { z := y; return z }, B => { return 1 } }", "match E[int].B { A(y) => y, B => 1 }", "match E[int].B { A(y) => y, _ => 1 }",
			"func() E[int] { return E.B }", "func() E[int] { return E.A(1) }",
			"func(e E[int]) any { return match e { A(y) => y, B => e } }", "if x[0] == nil { E[int].B } else { E.B }",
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

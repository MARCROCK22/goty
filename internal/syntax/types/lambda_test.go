package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// lambdaLib has the functions that the tests of lambdas use.
const lambdaLib = `
type User struct { Name string; Age int; Tags []string }
var users []User
func Map[T, R any](xs []T, f func(T) R) []R { return nil }
func MapErr[T, R any](xs []T, f func(T) (R, error)) ([]R, error) { return nil, nil }
func Filter[S ~[]E, E any](xs S, f func(E) bool) S { return nil }
func Reduce[T, A any](xs []T, init A, f func(A, T) A) A { return init }
func Fold[T, A any](f func(A, T) A, init A, xs []T) A { return init }
func Sort[S ~[]E, E any](x S, cmp func(a, b E) int) {}
func Apply[F ~func(int) R, R any](f F) R { return f(1) }
func Compose[A, B, C any](f func(A) B, g func(B) C) func(A) C { return nil }
func Curry[A, B, C any](f func(A, B) C) func(A) func(B) C { return nil }
func Id[T any](x T) T { return x }
func Do(f func()) {}
func Try(f func() error) {}
func Var(f func(...int) int) {}
func All(fs ...func(int) int) {}
func parse(s string) (int, error) { return 0, nil }
func cmp(a, b int) int { return 0 }
type Pred[T any] func(T) bool
func Where[T any](xs []T, p Pred[T]) []T { return nil }
type Op func(int) int
type Seq[V any] func(yield func(V) bool)
func Collect[V any](s Seq[V]) []V { return nil }
enum Option[T any] { Some(v T); None }
enum Level { Low, High }
`

func TestLambdaType(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		// From the variable.
		{"var f func(int) int = x => x", "func(x int) int"},
		{"var f func(int) any = x => x", "func(x int) any"},
		{"var f Op = (x) => x + 1", "func(x int) int"},
		{"var f Op; func g() { f = x => { return x } }", "func(x int) int"},
		{"func g() Op { return x => x }", "func(x int) int"},
		{"func g(c chan Op) { c <- x => x }", "func(x int) int"},
		{"var f = Op(x => x)", "func(x int) int"},
		{"var f = []Op{x => x, (y) => y + 1}", "func(x int) int func(y int) int"},
		{"var f = map[string]func() int{\"a\": () => 1}", "func() int"},
		{"var f = struct{ f Op }{f: x => x}", "func(x int) int"},
		{"var f func(a, b int) (int, error) = (a, b) => { return a + b, nil }", "func(a int, b int) (int, error)"},
		{"var f func(string) (int, error) = s => parse(s)", "func(s string) (int, error)"},
		{"var f func(string) (int, error) = s => { n := parse(s)?; return n + 1, nil }", "func(s string) (int, error)"},
		{"var f func(int) func(int) int = x => y => x + y", "func(x int) func(int) int func(y int) int"},
		{"var f func(...int) int = xs => len(xs)", "func(xs ...int) int"},
		{"var f func(int, string) = (_, _) => {}", "func(_ int, _ string)"},
		{"var f Op = if true { x => x } else { nil }", "func(x int) int"},
		{"var f Op = match Level.Low { Level.Low => x => x, Level.High => x => { return 2 } }", "func(x int) int func(x int) int"},
		{"func g(f Op) { if f == nil { f = x => x } }", "func(x int) int"},

		// In calls.
		{"func g() { Do(() => {}); Do(() => Do(nil)); Try(() => nil) }", "func() func() func() error"},
		{"func g() { Do(() => match Level.Low { Level.Low => { return }, _ => {} }) }", "func()"},
		{"func g() { Var(xs => xs[0]); All(x => x, y => y) }", "func(xs ...int) int func(x int) int func(y int) int"},
		{"func g(fs []Op) { fs = append(fs, x => x) }", "func(x int) int"},
		{"func g() { Sort(users, (a, b) => cmp(a.Age, b.Age)) }", "func(a User, b User) int"},
		{"func g() { defer func(f Op) {}(x => x) }", "func(x int) int"},

		// The results give type arguments.
		{"var x = Map(users, u => u.Name)", "func(u User) string"},
		{"var x = Map(users, u => &u)", "func(u User) *User"},
		{"var x = Map(users, u => 1)", "func(u User) int"},
		{"var x = Map(users, u => u.Age > 3)", "func(u User) bool"},
		{"var x = Map(users, u => { if u.Age > 3 { return 1.5 }; return 2 })", "func(u User) float64"},
		{"var x = Map(users, u => { if u.Age > 3 { return nil }; return &u })", "func(u User) *User"},
		{"var x = Map(users, u => if u.Age > 3 { nil } else { &u })", "func(u User) *User"},
		{"var x = Map(users, u => Map(u.Tags, t => len(t)))", "func(u User) []int func(t string) int"},
		{"var x = Map(Filter(users, u => u.Age > 3), u => u.Name)", "func(u User) bool func(u User) string"},
		{"var x = Map(users, u => Option.Some(u.Age))", "func(u User) Option[int]"},
		{"var x = Map(users, u => { if u.Age > 1 { return Option.None }; return Option.Some(u) })", "func(u User) Option[User]"},
		{"var x = Map(users, u => (n int) => n + u.Age)", "func(u User) func(n int) int func(n int) int"},
		{"var x, _ = MapErr([]string{}, s => parse(s))", "func(s string) (int, error)"},
		{"var x, _ = MapErr([]string{}, s => { n := parse(s)?; return float64(n), nil })", "func(s string) (float64, error)"},
		{"var x = Where(users, u => u.Age > 3)", "func(u User) bool"},
		{"var x = Collect[int](yield => { yield(1) })", "func(yield func(int) bool)"},
		{"var x = Map[User, any](users, u => u.Name)", "func(u User) any"},
		{"var x = Map[User](users, u => u.Name)", "func(u User) string"},
		{"func Len[T any](xs [][]T) []int { return Map(xs, x => len(x)) }", "func(x []T) int"},

		// The order in which the arguments give them.
		{"var x = Reduce(users, 0, (n, u) => n + u.Age)", "func(n int, u User) int"},
		{"var x = Fold((n, u) => n + u.Age, 0, users)", "func(n int, u User) int"},
		{"var x = Reduce(users, \"\", (s, u) => s + u.Name)", "func(s string, u User) string"},
		{"var x = Reduce(users, map[string]int{}, (m, u) => { m[u.Name]++; return m })", "func(m map[string]int, u User) map[string]int"},
		{"var x = Compose((x int) => x > 1, b => if b { \"a\" } else { \"b\" })", "func(x int) bool func(b bool) string"},
		{"var x = Compose(parse1, x => x + 1); func parse1(s string) int { return 0 }", "func(x int) int"},
		{"var x = Curry((a int, b string) => len(b) + a)(1)(\"a\")", "func(a int, b string) int"},
		{"var x = Apply(x => x > 1)", "func(x int) bool"},
		{"var x = Apply(if true { x => x + 1 } else { y => y })", "func(x int) int func(y int) int"},

		// By itself.
		{"func g() { f := (x int) => x * 2; _ = f }", "func(x int) int"},
		{"func g() { f := () => {}; f() }", "func()"},
		{"func g() { f := (a, b int, c ...string) => c; _ = f }", "func(a int, b int, c ...string) []string"},
		{"var f = (s string) => parse(s)", "func(s string) (int, error)"},
		{"var f = (s string) => { return parse(s) }", "func(s string) (int, error)"},
		{"var f = () => Do(nil)", "func()"},
		{"var f any = (x int) => x", "func(x int) int"},
		{"var f = Id((x int) => x)", "func(x int) int"},
		{"var f = Option.Some((x int) => x)", "func(x int) int"},
		{"var f Option[Op] = Option.Some(x => x)", "func(x int) int"},
		{"var f = if true { (x int) => x } else { (y int) => y + 1 }", "func(x int) int func(y int) int"},
		{"var f = if true { (x int) => x } else { nil }", "func(x int) int"},
		{"var f = []any{(x int) => x}", "func(x int) int"},
		{"func g() { ((x int) => Do(nil))(3); go () => { Do(nil) }(); _ = (x int) => x }", "func(x int) func() func(x int) int"},
		{"func g() { x := 1; _ = (y int) => x + y }", "func(y int) int"},
		{"var f = (x int) => g(x); func g(x int) int { return x }", "func(x int) int"},
		{"func g() { L: for { f := () => { L: for { break L } }; f(); break L } }", "func()"},
		{"var f = () => { for {} }", "func()"},
		{"var f = (x int) => { if x > 0 { return x }; panic(0) }", "func(x int) int"},
		{"var f Op = x => panic(x)", "func(x int) int"},
		{"var f func() = () => panic(1)", "func()"},
		{"var f = () => panic(1)", "func()"},
		{"var f Op = x => (panic(x))", "func(x int) int"},

		// From another branch.
		{"var f = if true { (x int) => x } else { x => -x }", "func(x int) int func(x int) int"},
		{"var f = if true { x => -x } else if false { nil } else { (x int) => x }", "func(x int) int func(x int) int"},
		{"var f = match Level.Low { Level.Low => x => x, Level.High => func(x int) int { return x } }", "func(x int) int"},
		{"var x = match Level.Low { Level.Low => x => { return x * 2 }, _ => (x int) => x }(2)", "func(x int) int func(x int) int"},
		{"var f = if true { (x int) => x } else { if false { x => x } else { nil } }", "func(x int) int func(x int) int"},
		{"var ok = (if true { (x int) => x } else { nil }) == nil; var y int = if ok { 1 } else { 2 }", "func(x int) int"},
		{"var f Op; var x = (if true { f } else { x => x + 1 })(1)", "func(x int) int"},
		{"var f Op; var x = (if true { x => x + 1 } else { f }) == nil", "func(x int) int"},
		{"var ok = ((x int) => x) != nil; var y int = if ok { 1 } else { 2 }", "func(x int) int"},

		// The types it says count.
		{"var x = Map(users, (u User) => u.Name)", "func(u User) string"},
		{"var f func(int) any = (x int) => x", "func(x int) any"},
		{"var x = Map(nil, (u User) => u.Name)", "func(u User) string"},

		// And those of its results.
		{"var f = (x int) any => x", "func(x int) any"},
		{"var f = () (int, error) => parse(\"1\")", "func() (int, error)"},
		{"var f = () (int, error) => { n := parse(\"1\")?; return n, nil }", "func() (int, error)"},
		{"var f = () error => { parse(\"1\")?; return nil }", "func() error"},
		{"var f = (x int) (n int, err error) => { n = parse(\"1\")?; return }", "func(x int) (n int, err error)"},
		{"var f = (int int) int => int", "func(int int) int"},
		{"var f Op = (x int) int => panic(x)", "func(x int) int"},
		{"var x = Map(users, (u User) any => u.Name)", "func(u User) any"},
		{"var x []any = Map(users, (u User) any => u.Name)", "func(u User) any"},
		{"var x = Id((x int) float64 => 1)", "func(x int) float64"},
		{"var f = if true { (x int) float64 => 1 } else { x => 2 }", "func(x int) float64 func(x int) float64"},
		{"var f = match Level.Low { Level.Low => x => { return 1 }, _ => (x int) float64 => 1 }", "func(x int) float64 func(x int) float64"},
		{"var f = (x int) func(int) int => y => x + y", "func(x int) func(int) int func(y int) int"},
		{"var f = (x int) Option[string] => Option.None", "func(x int) Option[string]"},
		{"func g() { f := () int => 1; var y int = f(); _ = y; (() int => 1)() }", "func() int func() int"},
	} {
		f, errs := checkGotySrc(t, "package p\n"+lambdaLib+test.code+"\n")
		if errs != nil {
			t.Errorf("%s: %s", test.code, strings.Join(errs, "; "))
			continue
		}
		if got := nodeTypes[*ast.LambdaExpr](f.info, f.file); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestLambdaErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		// Nothing gives the types.
		{"var f = x => x * 2", "1:9: cannot infer the type of x: write it, as in (x int) => x * 2"},
		{"var f = (_, b) => { return b }", "1:13: cannot infer the type of b: write it, as in (_, b int) => {…}"},
		{"func g() { _ = x => x }", "1:16: cannot infer the type of x: write it, as in (x int) => x"},
		{"func g() { y := 1; _ = x => x + y }", "1:24: cannot infer the type of x: write it, as in (x int) => x + y"},
		{"var f any = x => x", "1:13: cannot infer the type of x: write it, as in (x int) => x"},
		{"var f = Id(x => x)", "1:12: cannot infer the type of x: write it, as in (x int) => x"},
		{"var f = Map(nil, x => x)", "1:18: cannot infer the type of x: write it, as in (x int) => x"},
		{"var f = Compose(x => x, (y int) => y)", "1:17: cannot infer the type of x: write it, as in (x int) => x"},
		{"var f = (x => x)(1)", "1:10: cannot infer the type of x: write it, as in (x int) => x"},
		{"var f = if true { x => x } else { nil }", "1:19: cannot infer the type of x: write it, as in (x int) => x"},
		{"var f = Id(if true { x => x } else { x => x })",
			"1:22: cannot infer the type of x: write it, as in (x int) => x; 1:38: cannot infer the type of x: write it, as in (x int) => x"},
		{"var f any = if true { (x int) => x } else { x => x }", "1:45: cannot infer the type of x: write it, as in (x int) => x"},
		{"var f = if true { (x int) => x } else { (x, y) => x }", "1:42: cannot infer the type of x: write it, as in (x, y int) => x"},
		{"var f = Option.Some(x => x)", "1:21: cannot infer the type of x: write it, as in (x int) => x"},
		{"func g() { x => x }", "1:12: cannot infer the type of x: write it, as in (x int) => x"},

		// It does not fit.
		{"var f int = x => x", "1:13: cannot use x => x, a function, as int value"},
		{"var f int = (x int) => x", "1:13: cannot use (x int) => x (value of type func(x int) int) as int value in variable declaration"},
		{"var f Op = (a, b) => a", "1:12: the lambda has 2 parameters, but Op has 1"},
		{"func g() { Sort(users, a => a.Age) }", "1:24: the lambda has 1 parameter, but func(a User, b User) int has 2 (use _ for one that is not necessary)"},
		{"var f Op = () => 1", "1:12: cannot use () => 1 (value of type func() int) as Op value in variable declaration"},
		{"var f Op = (s string) => 1", "1:12: cannot use (s string) => 1 (value of type func(s string) int) as Op value in variable declaration"},
		{"var f Op = x => \"a\"", "1:17: cannot use \"a\" (untyped string constant) as int value in return statement"},
		{"var f Op = x => { return }", "1:19: not enough return values\n\thave ()\n\twant (int)"},
		{"var f Op = x => {}", "1:18: missing return"},
		{"var f = if true { (x int) => x } else { (x string) => x }", "1:9: the branches of the if expression have different types: func(x int) int and func(x string) string"},
		{"var f = if true { (x int) => x } else { x => \"a\" }", "1:46: cannot use \"a\" (untyped string constant) as int value in return statement"},
		{"var f = if true { (x int) => x } else { 1 }", "1:9: the branches of the if expression have different types: func(x int) int and untyped int"},
		{"var f = (if true { (x int) => x } else { nil }).a", "1:49: (if true { (x int) => x } else { nil }).a undefined (type func(x int) int has no field or method a)"},
		{"var f Op = x => Do(nil)", "1:17: Do(nil) (no value) used as value"},
		{"func g() { Do(() => 1) }", "1:21: 1 (untyped int constant) is not used"},
		{"func g() { Do(() => { return 1 }) }", "1:30: too many return values\n\thave (number)\n\twant ()"},
		{"var f Op = x => parse(\"a\")", "1:17: too many return values\n\thave (int, error)\n\twant (int)"},
		{"var f Op = (x, x) => 1", "1:12: the lambda has 2 parameters, but Op has 1; 1:16: x redeclared in this block; 1:13: \tother declaration of x"},
		{"var x = Map(users, u => u.Nam)", "1:27: u.Nam undefined (type User has no field or method Nam)"},
		{"var x = Map(users, u => nope)", "1:25: undefined: nope"},
		{"var x = Map(users, u => nil)", "1:25: cannot infer the type that the lambda returns from nil"},
		{"var x = Map(users, (u int) => u)", "1:20: in call to Map, type func(u int) int of (u int) => u does not match inferred type func(User) R for func(T) R"},
		{"var x = Filter(users, u => u.Age)", "1:28: cannot use u.Age (variable of type int) as bool value in return statement"},
		{"func g() { Map(users, u => { y := 1; return u }) }", "1:30: declared and not used: y"},
		{"func g() { Map(users, u => Do(nil)) }", "1:28: Do(nil) (no value) used as value"},
		{"func g() { Map(users, u => parse(u.Name)) }", "1:28: too many return values\n\thave (int, error)\n\twant (R)"},
		{"func g() { Map(users, u => { if u.Age > 1 { return 1, 2 }; return \"a\" }) }", "1:55: too many return values\n\thave (number, number)\n\twant (R)"},
		{"func g() { Map(users) }", "1:21: not enough arguments in call to Map\n\thave ([]User)\n\twant ([]T, func(T) R)"},
		{"func g() { Sort((a, b) => a) }", "1:28: not enough arguments in call to Sort\n\thave (unknown type)\n\twant (S, func(a E, b E) int)"},
		{"var x = Map(users, u => panic(u))", "1:20: cannot infer the type that the lambda returns, because it never does"},
		{"var f Op = panic => panic(1)", "1:21: invalid operation: cannot call panic (variable of type int): int is not a function"},

		// The values it returns.
		{"var f = (x int) => { if x > 0 { return 1 }; return \"a\" }", "1:52: the lambda returns values of different types: untyped int and untyped string"},
		{"var f = (x int) => { if x > 0 { return 1, 2 }; return 3 }", "1:48: the return statements of the lambda have a different number of values: 2 and 1"},
		{"var f = (x int) => { if x > 0 { return 1 } }", "1:44: missing return"},
		{"var f = (x int) => nil", "1:20: cannot infer the type that the lambda returns from nil"},
		{"var f = (s string) => parse(s)?", "1:31: cannot use ? in a lambda that nothing gives a type: assign it to a variable declared with one"},
		{"var f Op = x => parse(\"a\")?", "1:27: cannot use ? in a function whose last result is not error"},
		{"var f = (x int) => f(x)", "1:5: initialization cycle: f refers to itself"},
		{"var f Op = x => f(x)", "1:5: initialization cycle: f refers to itself"},
		{"var f = (x nope) => x", "1:12: undefined: nope"},

		// The results it says.
		{"var f Op = (x int) any => x", "1:12: cannot use (x int) any => x (value of type func(x int) any) as Op value in variable declaration"},
		{"var f = (x int) string => x", "1:27: cannot use x (variable of type int) as string value in return statement"},
		{"var f = (x int) (int, error) => x", "1:33: not enough return values\n\thave (int)\n\twant (int, error)"},
		{"var f = (x int) int => Do(nil)", "1:24: Do(nil) (no value) used as value"},
		{"var f = (x int) int => {}", "1:25: missing return"},
		{"var f = (x int) int => { return }", "1:26: not enough return values\n\thave ()\n\twant (int)"},
		{"var f = (x int) nope => x", "1:17: undefined: nope"},
		{"var f = (x int) x => 1", "1:17: undefined: x"},
		{"var f = (x int) (x int) => 1", "1:18: x redeclared in this block; 1:10: \tother declaration of x"},
		{"var f = (x int) Option => Option.None", "1:17: cannot use generic type Option[T any] without instantiation"},
		{"var f = (x int) int => parse(\"1\")?", "1:34: cannot use ? in a function whose last result is not error"},
		{"func g() { _ = (x int) int => { y := 1; return x } }", "1:33: declared and not used: y"},
		{"var x = Sort(users, (a, b User) bool => true)", "1:21: in call to Sort, type func(a User, b User) bool of (a, b User) bool => true does not match inferred type func(a User, b User) int for func(a E, b E) int; 1:9: Sort(users, (a, b User) bool => true) (no value) used as value"},

		// One error is enough.
		{"func g() { nope(x => x.a) }", "1:12: undefined: nope"},
		{"func g() { Map(nope, x => x.a) }", "1:16: undefined: nope"},
		{"func g() { a := Map(users, u => u.nope); MapErr(a, x => { s := parse(x)?; return s, nil }); nope2(x => { parse(x)?; return nil }) }", "1:35: u.nope undefined (type User has no field or method nope); 1:93: undefined: nope2"},
		{"func g() { users.nope(x => x.a) }", "1:18: users.nope undefined (type []User has no field or method nope)"},
		{"var f = nope{x => x}", "1:9: undefined: nope"},
		{"var f nope = x => x.a", "1:7: undefined: nope"},
		{"func g() { for range (x => x) {} }", "1:23: cannot infer the type of x: write it, as in (x int) => x"},
		{"func g() { _ = (x => x) == nil }", "1:17: cannot infer the type of x: write it, as in (x int) => x"},
		{"func g() { _ = (x => x).a }", "1:17: cannot infer the type of x: write it, as in (x int) => x"},
		{"func g() { switch x => x { } }", "1:19: cannot infer the type of x: write it, as in (x int) => x"},
	} {
		_, errs := checkGotySrc(t, "package p\n"+lambdaLib+"//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestLambdaNoImport checks that the only error is that of the import.
func TestLambdaNoImport(t *testing.T) {
	_, errs := checkGotySrc(t, `package p
import h "no/such"
func g() {
	h.F((w, r) => { w.Write(nil) })
	h.F(if true { a => a } else { nil }, []func(){() => {}})
	var v h.T = x => x.a
	v.F(x => x)
	v = x => x
}
`)
	if got := strings.Join(errs, "\n"); strings.Count(got, "\n") > 0 || !strings.Contains(got, "could not import no/such") {
		t.Errorf("got %s", got)
	}
}

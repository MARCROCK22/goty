package transpile_test

import (
	"bytes"
	"fmt"
	goast "go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	gotyformat "github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// addTypes returns src, a package of one file, with the types that goty infers,
// and how many times it was type-checked for it.
func addTypes(src []byte) (text []byte, checks int) {
	check := func(text []byte) (*transpile.Source, *transpile.Types, int) {
		checks++
		fset := token.NewFileSet()
		f := transpile.Parse(fset, "/src/p.gty", text)
		t, err := typecheck(f, fset)
		n := 0
		if err != nil {
			n = len(err.(interface{ Unwrap() []error }).Unwrap())
		}
		return f, t, n
	}
	f, t, errs := check(src)
	checks = 0
	return f.AddTypes(t, errs, check), checks
}

const addTypesHeader = `package p

import (
	"net/http"
	"slices"
	"strconv"
	str "strings"
)

type User struct {
	Name string
	Age  int
	next *User
}

type Op func(int) int

enum Option[T any] { Some(value T); None }

enum Pair[A, B any] { Of(a A, b B); Left(a A); Nothing }

enum Shape { Circle(r float64); Empty }

type (
	Maybe[T any]   = Option[T]
	Flip[A, B any] = Pair[B, A]
	Ints           = Option[int]
)

var (
	users []User
	ok    bool
	_     = str.ToUpper
	_     = http.StatusOK
	_     = slices.Max[[]int]
	_     = strconv.Itoa
)

func Map[T, R any](xs []T, f func(T) R) []R { return nil }
func Reduce[T, A any](xs []T, a A, f func(A, T) A) A { return a }
func each(f func(i int, rest ...string)) {}
func hidden() (f func(func(x struct{ a int }))) { return nil }

`

func TestAddTypes(t *testing.T) {
	for _, test := range []struct{ name, in, want string }{
		{"one parameter", `var _ = Map(users, u => u.Name)`, `var _ = Map(users, (u User) string => u.Name)`},
		{"one in parentheses", `var _ = Map(users, (u) => u.Name)`, `var _ = Map(users, (u User) string => u.Name)`},
		{"two", `var _ = Reduce(users, 0, (n, u) => n + u.Age)`, `var _ = Reduce(users, 0, (n int, u User) int => n + u.Age)`},
		{"two of a type", `func _() { slices.SortFunc(users, (a, b) => a.Age - b.Age) }`, `func _() { slices.SortFunc(users, (a, b User) int => a.Age - b.Age) }`},
		{"blank", `var _ http.HandlerFunc = (w, _) => { w.WriteHeader(200) }`, `var _ http.HandlerFunc = (w http.ResponseWriter, _ *http.Request) => { w.WriteHeader(200) }`},
		{"variadic", `func _() { each((i, rest) => {}) }`, `func _() { each((i int, rest ...string) => {}) }`},
		{"comments", "var _ Op = /* a */ x /* b */ => /* c */ x", "var _ Op = /* a */ (x int) int /* b */ => /* c */ x"},
		{"lines", "var _ func(a, b int) = (\n\ta, // a\n\tb, // b\n) => {}", "var _ func(a, b int) = (\n\ta, // a\n\tb int, // b\n) => {}"},
		{"in the body of go for", `func _() { _ = go for _, u := range users { Map([]byte(u.Name), b => b > 'a') }; go for range 2 { println() }; _ = go for range 2 { x => 1 }; n := go for range 2 { return 1 }; _ = n }`,
			`func _() { _ = go for _, u := range users { Map([]byte(u.Name), (b byte) bool => b > 'a') }; go for range 2 { println() }; _ = go for range 2 { x => 1 }; n := go for range 2 { return 1 }; _ = n }`},
		{"nested", `var _ func(int) func(string) int = x => y => x + len(y)`, `var _ func(int) func(string) int = (x int) func(string) int => (y string) int => x + len(y)`},
		{"in a lambda", `var _ = Map(users, u => Map([]byte(u.Name), b => b > 'a'))`, `var _ = Map(users, (u User) []bool => Map([]byte(u.Name), (b byte) bool => b > 'a'))`},
		{"with the types of the parameters", `var _ = (x int) => x`, `var _ = (x int) int => x`},
		{"no parameters", `var _ func() = () => {}`, `var _ func() = () => {}`},
		{"type parameter", `func F[E any](xs []E) []*E { return Map(xs, x => &x) }`, `func F[E any](xs []E) []*E { return Map(xs, (x E) *E => &x) }`},
		{"local type", `func _() { type T struct{}; _ = Map([]T{}, x => 1) }`, `func _() { type T struct{}; _ = Map([]T{}, (x T) int => 1) }`},
		{"hidden type", `func _() { us := users; type User int; _ = Map(us, x => 1) }`, `func _() { us := users; type User int; _ = Map(us, x => 1) }`},
		{"parameter with the name of its type", `var _ = Map(users, User => User.Age)`, `var _ = Map(users, (User User) int => User.Age)`},
		{"struct", `var _ func(struct{ A int }) = x => {}`, `var _ func(struct{ A int }) = (x struct{A int}) => {}`},
		{"type of several lines", `var _ func(int, struct{ A, B int }) = (i, x) => {}; var _ func(interface{ A(); B() }) = x => {}`,
			`var _ func(int, struct{ A, B int }) = (i, x) => {}; var _ func(interface{ A(); B() }) = x => {}`},
		{"package not imported", `var _ = Map([]*http.Request{}, r => Map([]any{r.URL}, _ => 1)); var _ = Map(http.Request{}.TLS.PeerCertificates, c => 1)`,
			`var _ = Map([]*http.Request{}, (r *http.Request) []int => Map([]any{r.URL}, (_ any) int => 1)); var _ = Map(http.Request{}.TLS.PeerCertificates, c => 1)`},
		{"in a string", `var _ = $"a {Map(users, u => u.Name)}{ok}: {Reduce(users, 0, (n, u) => n + u.Age):03d}b"`,
			`var _ = $"a {Map(users, (u User) string => u.Name)}{ok}: {Reduce(users, 0, (n int, u User) int => n + u.Age):03d}b"`},
		{"in a string in lines", "var _ = $`\n\ta{ Option.Some( 1 ) } {{\n\t{match Option.Some(1) { Option.Some(x) => x; Option.None => 2 }}`",
			"var _ = $`\n\ta{ Option[int].Some( 1 ) } {{\n\t{match Option[int].Some(1) { Option.Some(x int) => x; Option.None => 2 }}`"},
		{"of a string", `var _ = Map(users, u => $"{u.Name}")`, `var _ = Map(users, (u User) string => $"{u.Name}")`},

		{"variant", `var _ = Option.Some(1)`, `var _ = Option[int].Some(1)`},
		{"variant without data", `var _ Option[User] = Option.None`, `var _ Option[User] = Option[User].None`},
		{"two type arguments", `var _ Pair[string, []int] = Pair.Left("a")`, `var _ Pair[string, []int] = Pair[string, []int].Left("a")`},
		{"in a variant", `var _ = Option.Some(Option.Some("a"))`, `var _ = Option[Option[string]].Some(Option[string].Some("a"))`},
		{"of a constant", `var _ Option[float64] = Option.Some(1)`, `var _ Option[float64] = Option[float64].Some(1)`},
		{"alias", `var _ = Maybe.Some(1)`, `var _ = Maybe[int].Some(1)`},
		{"alias with other arguments", `var _ = Flip.Of(1, "a")`, `var _ = Flip.Of(1, "a")`},
		{"alias with the same arguments", `var _ = Flip.Of(1, 2)`, `var _ = Flip[int, int].Of(1, 2)`},
		{"alias of an instance", `var _ = Ints.Some(1)`, `var _ = Ints.Some(1)`},
		{"not generic", `var _ = Shape.Circle(1)`, `var _ = Shape.Circle(1)`},
		{"pattern", `func (o Option[T]) Or(x T) T { return match o { Option.Some(v) => v, Option.None => x } }`, `func (o Option[T]) Or(x T) T { return match o { Option.Some(v T) => v, Option.None => x } }`},
		{"method", `func (o Option[T]) Not() Option[T] { return Option.None }`, `func (o Option[T]) Not() Option[T] { return Option[T].None }`},
		{"type argument", `var _ = Map(users, u => Option.Some(u))`, `var _ = Map(users, (u User) Option[User] => Option[User].Some(u))`},

		{"several results", `var _ func(string) (int, error) = s => strconv.Atoi(s); func _() { _ = (x int) => { if x > 0 { return x, "a", nil }; return 0, "", http.ErrBodyNotAllowed } }`,
			`var _ func(string) (int, error) = (s string) (int, error) => strconv.Atoi(s); func _() { _ = (x int) (int, string, error) => { if x > 0 { return x, "a", nil }; return 0, "", http.ErrBodyNotAllowed } }`},
		{"result without parameters", `var _ = () => 1.5`, `var _ = () float64 => 1.5`},
		{"result of the type it is assigned to", `var _ func() any = () => 1; var _ func(x int) (n int, _ error) = (x int) => { return x, nil }`,
			`var _ func() any = () any => 1; var _ func(x int) (n int, _ error) = (x int) (int, error) => { return x, nil }`},
		{"no result", `var _ func(int) = x => println(x); var _ func(int) = x => strconv.Itoa(x); var _ = () => { func() int { return 1 }() }`,
			`var _ func(int) = (x int) => println(x); var _ func(int) = (x int) => strconv.Itoa(x); var _ = () => { func() int { return 1 }() }`},
		{"panic", `var _ func(int) int = x => panic(x); var _ func(int) = x => panic(x)`, `var _ func(int) int = (x int) int => panic(x); var _ func(int) = (x int) => panic(x)`},
		{"result without a name", `var _ = () => http.Request{}.TLS; var _ = () => struct{ a, b int }{}`, `var _ = () => http.Request{}.TLS; var _ = () => struct{ a, b int }{}`},
		{"with results", `var _ = (x int) any => x; var _ = () (n int) => 1`, `var _ = (x int) any => x; var _ = () (n int) => 1`},

		{"data", `func (s Shape) R() float64 { return match s { Shape.Circle(r) => r, _ => 0 } }`, `func (s Shape) R() float64 { return match s { Shape.Circle(r float64) => r, _ => 0 } }`},
		{"data of different types", `func _() { match Pair[int, string].Nothing { Pair.Of(x, y) => println(x, y), Pair.Left(_) => {}, Pair.Nothing => {} } }`,
			`func _() { match Pair[int, string].Nothing { Pair.Of(x int, y string) => println(x, y), Pair.Left(_) => {}, Pair.Nothing => {} } }`},
		{"data of the same type", `func _(p Pair[int, int]) { match p { Pair.Of(x, _) if x > 0 => {}, Pair.Of(_, y) => println(y), _ => {} } }`,
			`func _(p Pair[int, int]) { match p { Pair.Of(x int, _) if x > 0 => {}, Pair.Of(_, y int) => println(y), _ => {} } }`},
		{"data with some types", `func _(p Pair[int, int]) { match p { Pair.Of(x, _ int) if x > 0 => {}, Pair.Of(x int, y) if x > 0 => println(y), Pair.Of(x, y int) => println(x, y), _ => {} } }`,
			`func _(p Pair[int, int]) { match p { Pair.Of(x, _ int) if x > 0 => {}, Pair.Of(x int, y int) if x > 0 => println(y), Pair.Of(x, y int) => println(x, y), _ => {} } }`},
		{"data of the same type in order", `func _(p Pair[int, int]) { match p { Pair.Of(x, y) => println(x, y), _ => {} } }`, `func _(p Pair[int, int]) { match p { Pair.Of(x, y int) => println(x, y), _ => {} } }`},
		{"nested patterns", `func _(o Option[Pair[int, Option[User]]]) { match o { Option.Some(Pair.Of(1, Option.Some(u))) => println(u.Name), Option.Some(Pair.Of(n, Option.None)) => println(n), Option.Some(Pair.Of(n, u)) => println(n, u), Option.Some(Pair.Left(limit)), Option.Some(Pair.Left(2)) => {}, Option.Some(Pair.Left(a)) => println(a), Option.Some(p) => println(p), Option.None => {} } }; const limit = 3`,
			`func _(o Option[Pair[int, Option[User]]]) { match o { Option.Some(Pair.Of(1, Option.Some(u User))) => println(u.Name), Option.Some(Pair.Of(n int, Option.None)) => println(n), Option.Some(Pair.Of(n int, u Option[User])) => println(n, u), Option.Some(Pair.Left(limit)), Option.Some(Pair.Left(2)) => {}, Option.Some(Pair.Left(a int)) => println(a), Option.Some(p Pair[int, Option[User]]) => println(p), Option.None => {} } }; const limit = 3`},
		{"nested pattern with a hidden type", `func _(p Pair[User, Option[int]]) { type User int; match p { Pair.Of(u, Option.Some(n)) => println(u.Name, n), Pair.Of(u, n) => println(u.Name, n), _ => {} } }`,
			`func _(p Pair[User, Option[int]]) { type User int; match p { Pair.Of(u, Option.Some(n int)) => println(u.Name, n), Pair.Of(u, n) => println(u.Name, n), _ => {} } }`},
		{"blank data", `func _(p Pair[int, int]) { match p { Pair.Of(_, _) => {}, _ => {} } }`, `func _(p Pair[int, int]) { match p { Pair.Of(_, _) => {}, _ => {} } }`},
		{"value", `func _(n *int) { match n { nil => {}, p if *p > 1 => {}, p => println(*p) } }`, `func _(n *int) { match n { nil => {}, (p *int) if *p > 1 => {}, (p *int) => println(*p) } }`},
		{"pointer data", `func _(o Option[*User]) { match o { Option.Some(u) => println(u.Name), Option.None => {} } }`, `func _(o Option[*User]) { match o { Option.Some(u *User) => println(u.Name), Option.None => {} } }`},
		{"pointer data in several patterns", `func _(p Pair[*User, *User], o Option[*User]) { match p { Pair.Of(u, _), Pair.Left(u) => println(u.Name), _ => {} }; match (p, o) { (Pair.Of(a, b), _), (Pair.Left(a), Option.Some(b *User)) if a != b => {}, _ => {} } }`,
			`func _(p Pair[*User, *User], o Option[*User]) { match p { Pair.Of(u *User, _), Pair.Left(u *User) => println(u.Name), _ => {} }; match (p, o) { (Pair.Of(a, b *User), _), (Pair.Left(a *User), Option.Some(b *User)) if a != b => {}, _ => {} } }`},
		{"data with a hidden type", `func _(o Option[User]) { type User int; match o { Option.Some(u) => println(u.Name), Option.None => {} } }`, `func _(o Option[User]) { type User int; match o { Option.Some(u) => println(u.Name), Option.None => {} } }`},
		{"variable with the name of its type", `type user User; func _(o Option[user]) { match o { Option.Some(user) => println(user.Name), Option.None => {} } }`, `type user User; func _(o Option[user]) { match o { Option.Some(user user) => println(user.Name), Option.None => {} } }`},
		{"several values", `func _(o Option[int], ok bool, name string) { match (o, ok, name) { (Option.Some(n), true, s) => println(n, s), (_, b, _) => println(b) } }`,
			`func _(o Option[int], ok bool, name string) { match (o, ok, name) { (Option.Some(n int), true, s string) => println(n, s), (_, b bool, _) => println(b) } }`},
		{"several values of a type", `func _(a, b int, s Shape) { match (a, b, s) { (x, y, Shape.Circle(r)) => println(x, y, r), (x, y int, _) => println(x, y) } }`,
			`func _(a, b int, s Shape) { match (a, b, s) { (x, y int, Shape.Circle(r float64)) => println(x, y, r), (x, y int, _) => println(x, y) } }`},
		{"several values with a hidden type", `func _(o Option[User]) { type User int; match (o, 1) { (Option.Some(u), n) => println(u.Name, n), _ => {} } }`,
			`func _(o Option[User]) { type User int; match (o, 1) { (Option.Some(u), n int) => println(u.Name, n), _ => {} } }`},
		{"slices", `func _(xs []string, us []User) { match xs { ["a", b, c, ...rest] => println(b, c, rest), [a, ..., z] => println(a, z), [a, _ string] => println(a), [x] => println(x), [..., x string, y], [...rest] => {} }; match us { [u, ...us []User] => println(u.Name, us), [] => {} } }`,
			`func _(xs []string, us []User) { match xs { ["a", b, c string, ...rest []string] => println(b, c, rest), [a string, ..., z string] => println(a, z), [a, _ string] => println(a), [x string] => println(x), [..., x string, y string], [...rest []string] => {} }; match us { [u User, ...us []User] => println(u.Name, us), [] => {} } }`},
		{"structs", `func _(u User, p struct{ U User; Os []Option[User] }) { match u { User{Name: "a", Age: n} => println(n), User{Name: s string, Age: _, next: p} => println(s, p) }; match p { {U: User{Name: s}, Os: [Option.Some(v), ...]} => {}, _ => {} } }`,
			`func _(u User, p struct{ U User; Os []Option[User] }) { match u { User{Name: "a", Age: n int} => println(n), User{Name: s string, Age: _, next: p *User} => println(s, p) }; match p { {U: User{Name: s}, Os: [Option.Some(v), ...]} => {}, _ => {} } }`},
		{"slices and structs in others", `type Line struct{ Us []User; Opt Option[[]int] }; func _(l Line, o Option[Line]) { match l { Line{Us: [User{Name: a}, User{Name: b}], Opt: Option.Some([n, ...ns])} => println(a, b, n, ns), Line{Opt: Option.Some(x)} => println(x), _ => {} }; if o is Option.Some(Line{Us: [u, ...]}) && u.Age > 2 { println(u.Name) }; for (l is Line{Us: us, Opt: Option.None}) { println(us) } }`,
			`type Line struct{ Us []User; Opt Option[[]int] }; func _(l Line, o Option[Line]) { match l { Line{Us: [User{Name: a string}, User{Name: b string}], Opt: Option.Some([n int, ...ns []int])} => println(a, b, n, ns), Line{Opt: Option.Some(x []int)} => println(x), _ => {} }; if o is Option.Some(Line{Us: [u User, ...]}) && u.Age > 2 { println(u.Name) }; for (l is Line{Us: us []User, Opt: Option.None}) { println(us) } }`},
		{"slices and structs with hidden types", `func _(us []User, u User) { type User int; match us { [a, ...b] => println(a.Name, b), [] => {} }; if (u is struct{ Name string }{Name: s}) { println(s) } }`,
			`func _(us []User, u User) { type User int; match us { [a, ...b] => println(a.Name, b), [] => {} }; if (u is struct{ Name string }{Name: s}) { println(s) } }`},
		{"texts, whose variables without a type are strings", `func _(s string, o Option[string]) { match s { $"a {x} b" => println(x), $"{a}:{n int}" => println(a, n), x => println(x) }; if o is Option.Some($"{a}={_}") { println(a) }; if s is $"{a}/" && a != "" { println(a) } }`,
			`func _(s string, o Option[string]) { match s { $"a {x} b" => println(x), $"{a}:{n int}" => println(a, n), (x string) => println(x) }; if o is Option.Some($"{a}={_}") { println(a) }; if s is $"{a}/" && a != "" { println(a) } }`},
		{"is", `func _(s Shape, o Option[User]) bool { ok := s is Shape.Circle(r) && r > 1; for o is Option.Some(u) && u.Age > 1 && s is Shape.Circle(_) && s is Shape.Empty && s is Shape.Circle { o = Option[User].None }; if s is Shape.Circle(r float64) { println(r) } else if o is Option.Some(u) { println(u.Name) }; return ok && o is Option.Some(u) && u.Age > 1 }`,
			`func _(s Shape, o Option[User]) bool { ok := s is Shape.Circle(r float64) && r > 1; for o is Option.Some(u User) && u.Age > 1 && s is Shape.Circle(_) && s is Shape.Empty && s is Shape.Circle { o = Option[User].None }; if s is Shape.Circle(r float64) { println(r) } else if o is Option.Some(u User) { println(u.Name) }; return ok && o is Option.Some(u User) && u.Age > 1 }`},
		{"nested patterns after is", `func _(o Option[Pair[int, Option[User]]]) int { return if o is Option.Some(Pair.Of(n, Option.Some(u))) && n > u.Age { n } else if o is Option.Some(Pair.Of(1, p)) { len([]Option[User]{p}) } else { 0 } }`,
			`func _(o Option[Pair[int, Option[User]]]) int { return if o is Option.Some(Pair.Of(n int, Option.Some(u User))) && n > u.Age { n } else if o is Option.Some(Pair.Of(1, p Option[User])) { len([]Option[User]{p}) } else { 0 } }`},
		{"is in a guard and a lambda", `func _(xs []Shape, o Option[int]) int { slices.IndexFunc(xs, s => s is Shape.Circle(r) && r > 2); return match xs[0] { Shape.Circle(r) if o is Option.Some(n) && n > int(r) => n, _ => 0 } }`,
			`func _(xs []Shape, o Option[int]) int { slices.IndexFunc(xs, (s Shape) bool => s is Shape.Circle(r float64) && r > 2); return match xs[0] { Shape.Circle(r float64) if o is Option.Some(n int) && n > int(r) => n, _ => 0 } }`},
		{"hidden type after is", `func _(o Option[User]) { type User int; if o is Option.Some(u) { println(u.Name) } }`, `func _(o Option[User]) { type User int; if o is Option.Some(u) { println(u.Name) } }`},
		{"variable with an is", `func _(s Shape) { ok := if s is Shape.Circle(r) { r > 1 } else { s is Shape.Empty }; _ = ok }`, `func _(s Shape) { var ok bool = if s is Shape.Circle(r float64) { r > 1 } else { s is Shape.Empty }; _ = ok }`},
		{"wrong data after is", `func _(s Shape) { _ = s is Shape.Circle(a, b); _ = s is Square(x); _ = s is Shape.Circle(x int); _ = 1 is Shape.Circle(x) }`, `func _(s Shape) { _ = s is Shape.Circle(a, b); _ = s is Square(x); _ = s is Shape.Circle(x int); _ = 1 is Shape.Circle(x) }`},
		{"several patterns with the same variables", `enum Fig { Ci(r float64), Sq(w float64), No }; func _(s Fig, p Pair[int, int]) float64 { match p { Pair.Of(x, y), Pair.Of(y int, x) if x > y => println(x, y), Pair.Of(1, y), Pair.Left(y) => println(y), _ => {} }; return match s { Fig.Ci(r), Fig.Sq(r) => r, _ => 0 } }`,
			`enum Fig { Ci(r float64), Sq(w float64), No }; func _(s Fig, p Pair[int, int]) float64 { match p { Pair.Of(x, y int), Pair.Of(y int, x int) if x > y => println(x, y), Pair.Of(1, y int), Pair.Left(y int) => println(y), _ => {} }; return match s { Fig.Ci(r float64), Fig.Sq(r float64) => r, _ => 0 } }`},
		{"several patterns, the last one for all", `func _(s string, v any) { match s { $"{a}.go", a => println(a) }; match v { User{Age: n}, (n int) => println(n), _ => {} } }`,
			`func _(s string, v any) { match s { $"{a}.go", (a string) => println(a) }; match v { User{Age: n int}, (n int) => println(n), _ => {} } }`},
		{"wrong data", `func _(s Shape) { match s { Shape.Circle(a, b) => {}, Square(x) => {}, Shape.Empty => {} } }`, `func _(s Shape) { match s { Shape.Circle(a, b) => {}, Square(x) => {}, Shape.Empty => {} } }`},

		{"variable", `func _() { x := if ok { 1 } else { 2.5 }; _ = x }`, `func _() { var x float64 = if ok { 1 } else { 2.5 }; _ = x }`},
		{"variable with a match", `func _(s Shape) { r := match s { Shape.Circle(r) => r, _ => 0 }; _ = r }`, `func _(s Shape) { var r float64 = match s { Shape.Circle(r float64) => r, _ => 0 }; _ = r }`},
		{"variable in parentheses", `func _() { x := (if ok { "a" } else { "b" }); _ = x }`, `func _() { var x string = (if ok { "a" } else { "b" }); _ = x }`},
		{"variable in a case", `func _() { switch { case ok: x:=if ok { 1 } else { 2 }; _ = x }; select { default: x /* a */ := /* b */ if ok { 1 } else { 2 }; _ = x } }`,
			`func _() { switch { case ok: var x int =if ok { 1 } else { 2 }; _ = x }; select { default: var x int /* a */ = /* b */ if ok { 1 } else { 2 }; _ = x } }`},
		{"variable that its value mentions", `func _(x int) { { x := if x > 0 { x } else { 2 }; _ = x }; { User := if ok { User{} } else { users[0] }; _ = User } }`,
			`func _(x int) { { var x int = if x > 0 { x } else { 2 }; _ = x }; { var User User = if ok { User{} } else { users[0] }; _ = User } }`},
		{"var", `var x = if ok { 1 } else { 2 }; var ( y = match x { 1 => "a", _ => "b" }; z, w = if ok { 1 } else { 2 }, 3 ); func _() { var x = if ok { 1 } else { 2 }; _ = x }`,
			`var x int = if ok { 1 } else { 2 }; var ( y string = match x { 1 => "a", _ => "b" }; z, w = if ok { 1 } else { 2 }, 3 ); func _() { var x int = if ok { 1 } else { 2 }; _ = x }`},
		{"var of functions", `var f = if ok { (x int) => x } else { x => -x }`, `var f func(x int) int = if ok { (x int) int => x } else { (x int) int => -x }`},
		{"no variable", `func _() { x, y := if ok { 1 } else { 2 }, 3; x = if ok { 1 } else { 2 }; if z := if ok { 1 } else { 2 }; z > 1 {}; _, _ = x, y; v := 1 + if ok { 1 } else { 2 }; _ = v }`,
			`func _() { x, y := if ok { 1 } else { 2 }, 3; x = if ok { 1 } else { 2 }; if z := if ok { 1 } else { 2 }; z > 1 {}; _, _ = x, y; v := 1 + if ok { 1 } else { 2 }; _ = v }`},
		{"variable without a name for its type", `func _() { x := if ok { http.Request{}.TLS } else { nil }; _ = x }`, `func _() { x := if ok { http.Request{}.TLS } else { nil }; _ = x }`},

		// The types of the branches of an expression depend on one another.
		{"branches", `var _ Op = if ok { x => x } else { x => -x }`, `var _ Op = if ok { (x int) int => x } else { (x int) int => -x }`},
		{"first branch", `var _ = if ok { (x int) => x } else { x => -x }`, `var _ = if ok { (x int) int => x } else { (x int) int => -x }`},
		{"result of the first branch", `var _ = if ok { (x int) => 0.5 } else { x => 1 }`, `var _ = if ok { (x int) float64 => 0.5 } else { (x int) float64 => 1 }`},
		{"type of another branch", `var op Op; var _ any = if ok { x => x } else { op }`, `var op Op; var _ any = if ok { x => x } else { op }`},
		{"one of several", `var op Op; var _ = []any{ if ok { x => x } else { op }, Map(users, u => u.Age), Option.None }`,
			`var op Op; var _ = []any{ if ok { x => x } else { op }, Map(users, (u User) int => u.Age), Option.None }`},

		// The lambda after a ? always has the types of func(error) error; one in a branch can
		// have those of the other branch.
		{"after ?", `func _(c bool) (int, error) { n := strconv.Atoi("1")? err => err; strconv.Atoi("3")? (e) => e; strconv.Atoi("4")? (_ => nil); strconv.Atoi("5")? (e error) => e; strconv.Atoi("2")? if c { _ => nil } else { (e) => e }; return n, nil }`,
			`func _(c bool) (int, error) { n := strconv.Atoi("1")? err => err; strconv.Atoi("3")? (e) => e; strconv.Atoi("4")? (_ => nil); strconv.Atoi("5")? (e error) => e; strconv.Atoi("2")? if c { (_ error) error => nil } else { (e error) error => e }; return n, nil }`},
		{"in the lambda after ?", `func _() error { strconv.Atoi("1")? err => { _ = Map(users, u => u.Age); return err }; return nil }`,
			`func _() error { strconv.Atoi("1")? err => { _ = Map(users, (u User) int => u.Age); return err }; return nil }`},

		{"errors", `var _ = Map(users, u => u.Name + wrong); var _ = undefined(x => x); var _ = Option.None; var _ Option[Wrong] = Option.None`,
			`var _ = Map(users, (u User) => u.Name + wrong); var _ = undefined(x => x); var _ = Option.None; var _ Option[Wrong] = Option.None`},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, _ := addTypes([]byte(addTypesHeader + test.in + "\n"))
			if got, want := strings.TrimPrefix(string(got), addTypesHeader), test.want+"\n"; got != want {
				t.Errorf("got  %swant %s", got, want)
			}
		})
	}
}

// TestAddTypesMeaning adds types to the code of TestLower and TestGolden, which
// must do the same then. Doing it again, or after formatting the code, must
// change nothing.
func TestAddTypesMeaning(t *testing.T) {
	var files []string
	for _, dir := range []string{"lower", "golden"} {
		list, _ := filepath.Glob(filepath.Join("testdata", dir, "*.gty"))
		files = append(files, list...)
	}
	if len(files) == 0 {
		t.Fatal("no files")
	}
	for _, path := range files {
		t.Run(strings.TrimSuffix(filepath.Base(path), ".gty"), func(t *testing.T) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			checkAddTypes(t, src)
		})
	}
}

// checkAddTypes adds types to src, and checks the result.
func checkAddTypes(t *testing.T, src []byte) []byte {
	t.Helper()
	plain := func(src []byte) string {
		res, _, err := translate("/src/p.gty", src, transpile.Plain)
		if err != nil {
			t.Fatalf("%v\n%s", err, numbered(string(src)))
		}
		return withoutVarTypes(t, res.Go)
	}
	typed, checks := addTypes(src)
	t.Logf("type-checked %d times", checks)
	if got, want := plain(typed), plain(src); got != want {
		t.Errorf("the code with types is another:\n%s\nwant\n%s", got, want)
	}
	if again, _ := addTypes(typed); !bytes.Equal(again, typed) {
		t.Errorf("adding types again changes\n%s\nto\n%s", typed, again)
	}
	formatted, err := gotyformat.Source(typed)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := addTypes(formatted); !bytes.Equal(again, formatted) {
		t.Errorf("after formatting it, adding types changes\n%s\nto\n%s", formatted, again)
	}
	return typed
}

// withoutVarTypes formats src, Go code, without the types of the variables that
// are declared with the value of a name or of a call of a function literal, and
// with all of them declared with "var": x := tmp1 is the same as var x int = tmp1. It does
// not have the messages of the asserts, where the source is.
func withoutVarTypes(t *testing.T, src []byte) string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	added := func(e goast.Expr) bool {
		switch e := e.(type) {
		case *goast.Ident:
			return true
		case *goast.CallExpr:
			_, ok := e.Fun.(*goast.FuncLit)
			return ok
		}
		return false
	}
	goast.Inspect(f, func(n goast.Node) bool {
		switch n := n.(type) {
		case *goast.ValueSpec:
			if len(n.Names) == 1 && len(n.Values) == 1 && added(n.Values[0]) {
				n.Type = nil
			}
		case *goast.CallExpr:
			if sel, ok := n.Fun.(*goast.SelectorExpr); ok && sel.Sel.Name == "Fatalf" && len(n.Args) > 0 {
				n.Args[0] = goast.NewIdent("message")
			}
		case *goast.BlockStmt:
			for i, s := range n.List {
				if s, ok := s.(*goast.AssignStmt); ok && s.Tok == token.DEFINE && len(s.Lhs) == 1 && added(s.Rhs[0]) {
					spec := &goast.ValueSpec{Names: []*goast.Ident{s.Lhs[0].(*goast.Ident)}, Values: s.Rhs}
					n.List[i] = &goast.DeclStmt{Decl: &goast.GenDecl{TokPos: s.Pos(), Tok: token.VAR, Specs: []goast.Spec{spec}}}
				}
			}
		}
		return true
	})
	var out bytes.Buffer
	if err := format.Node(&out, fset, f); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// TestAddTypesRandom adds types to random programs: see TestSemantics.
func TestAddTypesRandom(t *testing.T) {
	for i := range *seeds {
		n := *seed + uint64(i)
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			g := &generator{Rand: rand.New(rand.NewPCG(n, 0))}
			src := g.program(100)
			typed := checkAddTypes(t, []byte(src))
			t.Logf("%d of %d places without types", untyped(typed), untyped([]byte(src)))
		})
	}
}

// untypedData returns how many variants in the pattern p have some data that may
// be variables without types.
func untypedData(p ast.Expr) int {
	call, ok := p.(*ast.CallExpr)
	if !ok {
		return 0
	}
	n := 0
	found := false
	for i, arg := range call.Args {
		n += untypedData(arg)
		if id, ok := arg.(*ast.Ident); ok && id.Name != "_" && !token.IsExported(id.Name) {
			typed := false
			for _, next := range call.Args[i+1:] {
				if _, typed = next.(*ast.PatternVar); typed {
					break
				}
				if _, ok := next.(*ast.Ident); !ok {
					break
				}
			}
			found = found || !typed
		}
	}
	if found {
		n++
	}
	return n
}

// untyped returns how many lambdas, patterns, variables and variants of generic
// enums have no types in src.
func untyped(src []byte) int {
	n := 0
	f := transpile.Parse(token.NewFileSet(), "/src/p.gty", src)
	branching := func(e ast.Expr) bool {
		switch ast.Unparen(e).(type) {
		case *ast.IfExpr, *ast.MatchExpr:
			return true
		}
		return false
	}
	ast.Inspect(f.AST, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.LambdaExpr:
			if node.Results == nil {
				n++
			}
		case *ast.Arm:
			n += untypedData(node.Patterns[0])
		case *ast.ValueSpec:
			if node.Type == nil && branching(node.Values[0]) {
				n++
			}
		case *ast.AssignStmt:
			if node.Tok == token.DEFINE && len(node.Rhs) == 1 && branching(node.Rhs[0]) {
				n++
			}
		case *ast.SelectorExpr:
			if id, ok := node.X.(*ast.Ident); ok && (id.Name == "Op" || id.Name == "Option") {
				n++
			}
		}
		return true
	})
	return n
}

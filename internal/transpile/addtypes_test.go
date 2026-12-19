package transpile_test

import (
	"bytes"
	"fmt"
	"go/format"
	"go/token"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"goty/internal/syntax/ast"
	gotyformat "goty/internal/syntax/format"
	"goty/internal/transpile"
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
)

func Map[T, R any](xs []T, f func(T) R) []R { return nil }
func Reduce[T, A any](xs []T, a A, f func(A, T) A) A { return a }
func each(f func(i int, rest ...string)) {}
func hidden() (f func(func(x struct{ a int }))) { return nil }

`

func TestAddTypes(t *testing.T) {
	for _, test := range []struct{ name, in, want string }{
		{"one parameter", `var _ = Map(users, u => u.Name)`, `var _ = Map(users, (u User) => u.Name)`},
		{"one in parentheses", `var _ = Map(users, (u) => u.Name)`, `var _ = Map(users, (u User) => u.Name)`},
		{"two", `var _ = Reduce(users, 0, (n, u) => n + u.Age)`, `var _ = Reduce(users, 0, (n int, u User) => n + u.Age)`},
		{"two of a type", `func _() { slices.SortFunc(users, (a, b) => a.Age - b.Age) }`, `func _() { slices.SortFunc(users, (a, b User) => a.Age - b.Age) }`},
		{"blank", `var _ http.HandlerFunc = (w, _) => { w.WriteHeader(200) }`, `var _ http.HandlerFunc = (w http.ResponseWriter, _ *http.Request) => { w.WriteHeader(200) }`},
		{"variadic", `func _() { each((i, rest) => {}) }`, `func _() { each((i int, rest ...string) => {}) }`},
		{"comments", "var _ Op = /* a */ x /* b */ => /* c */ x", "var _ Op = /* a */ (x int) /* b */ => /* c */ x"},
		{"lines", "var _ func(a, b int) = (\n\ta, // a\n\tb, // b\n) => {}", "var _ func(a, b int) = (\n\ta, // a\n\tb int, // b\n) => {}"},
		{"nested", `var _ func(int) func(string) int = x => y => x + len(y)`, `var _ func(int) func(string) int = (x int) => (y string) => x + len(y)`},
		{"in a lambda", `var _ = Map(users, u => Map([]byte(u.Name), b => b > 'a'))`, `var _ = Map(users, (u User) => Map([]byte(u.Name), (b byte) => b > 'a'))`},
		{"with types", `var _ = (x int) => x`, `var _ = (x int) => x`},
		{"no parameters", `var _ func() = () => {}`, `var _ func() = () => {}`},
		{"type parameter", `func F[E any](xs []E) []*E { return Map(xs, x => &x) }`, `func F[E any](xs []E) []*E { return Map(xs, (x E) => &x) }`},
		{"local type", `func _() { type T struct{}; _ = Map([]T{}, x => 1) }`, `func _() { type T struct{}; _ = Map([]T{}, (x T) => 1) }`},
		{"hidden type", `func _() { us := users; type User int; _ = Map(us, x => 1) }`, `func _() { us := users; type User int; _ = Map(us, x => 1) }`},
		{"parameter with the name of its type", `var _ = Map(users, User => User.Age)`, `var _ = Map(users, (User User) => User.Age)`},
		{"struct", `var _ func(struct{ A int }) = x => {}`, `var _ func(struct{ A int }) = (x struct{A int}) => {}`},
		{"type of several lines", `var _ func(int, struct{ A, B int }) = (i, x) => {}; var _ func(interface{ A(); B() }) = x => {}`,
			`var _ func(int, struct{ A, B int }) = (i, x) => {}; var _ func(interface{ A(); B() }) = x => {}`},
		{"package not imported", `var _ = Map([]*http.Request{}, r => Map([]any{r.URL}, _ => 1)); var _ = Map(http.Request{}.TLS.PeerCertificates, c => 1)`,
			`var _ = Map([]*http.Request{}, (r *http.Request) => Map([]any{r.URL}, (_ any) => 1)); var _ = Map(http.Request{}.TLS.PeerCertificates, c => 1)`},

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
		{"pattern", `func (o Option[T]) Or(x T) T { return match o { Some(v) => v, None => x } }`, `func (o Option[T]) Or(x T) T { return match o { Some(v) => v, None => x } }`},
		{"method", `func (o Option[T]) Not() Option[T] { return Option.None }`, `func (o Option[T]) Not() Option[T] { return Option[T].None }`},
		{"type argument", `var _ = Map(users, u => Option.Some(u))`, `var _ = Map(users, (u User) => Option[User].Some(u))`},

		// The types of the branches of an expression depend on one another.
		{"branches", `var _ Op = if ok { x => x } else { x => -x }`, `var _ Op = if ok { (x int) => x } else { (x int) => -x }`},
		{"first branch", `var _ = if ok { (x int) => x } else { x => -x }`, `var _ = if ok { (x int) => x } else { (x int) => -x }`},
		{"result of the first branch", `var _ = if ok { (x int) => 0.5 } else { x => 1 }`, `var _ = if ok { (x int) => 0.5 } else { x => 1 }`},
		{"type of another branch", `var op Op; var _ any = if ok { x => x } else { op }`, `var op Op; var _ any = if ok { x => x } else { op }`},
		{"one of several", `var op Op; var _ = []any{ if ok { x => x } else { op }, Map(users, u => u.Age), Option.None }`,
			`var op Op; var _ = []any{ if ok { x => x } else { op }, Map(users, (u User) => u.Age), Option.None }`},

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
		out, err := format.Source(res.Go)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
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

// untyped returns how many lambdas and variants of generic enums have no types in
// src, but for the lambdas without parameters.
func untyped(src []byte) int {
	n := 0
	f := transpile.Parse(token.NewFileSet(), "/src/p.gty", src)
	ast.Inspect(f.AST, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.LambdaExpr:
			if len(node.Params.List) > 0 && node.Params.List[0].Type == nil {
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

package types_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// These tests check the patterns that say their type, for a value of another one: of an interface or
// of a pointer.

const asksPrelude = partsPrelude + `
type Named interface{ Name() string }

enum Shape {
	Circle(r float64)
	Square(r float64)
	Empty
}

enum Option[T any] { Some(value T); None }

enum Fail error {
	Missing(name string) = $"no {name}"
	Closed = "closed"
}

type Coded struct{ Code int; Cause error }
func (Coded) Error() string { return "" }

type Person struct {
	First string
	Boss  *Person
	Extra any
	Shape Shape
}
func (Person) Name() string { return "" }

type Slow struct{ Secs int }
func (*Slow) Name() string { return "" }

type Alias = Person
type PAlias = *Person
type Ref *Person

enum Bit { On }

func (Bit) Name() string { return "" }

type box[T any] struct{ v T }

var (
	n    Named
	v    any
	p    *Person
	ref  Ref
	pp   **Person
	ps   []*Person
	per  Person
	op   Option[*Person]
	pb   *box[int]
	str  *string
	sh   Shape
	psh  *Shape
)
`

func checkAsks(t *testing.T, tests []struct{ code, want string }) {
	t.Helper()
	for _, test := range tests {
		_, errs := checkGotySrc(t, asksPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestAskingPatterns(t *testing.T) {
	const missing = "1:5: match is not exhaustive: missing "
	checkAsks(t, []struct{ code, want string }{
		// A struct.
		{`c = v is Person{First: "Ada"}`, ``},
		{`c = v is Person{}`, ``},
		{`c = v is Person{First: _}`, ``},
		{`if v is Alias{First: name, Shape: Shape.Circle(r)} && r > 1 { s = name }`, ``},
		{`if v is Person{Boss: Person{First: name}} { s = name }`, ``},
		{`c = v is box[int]{v: 1} || v is box[string]{v: "a"}`, ``},
		{`if n is Person{First: name} { s = name }`, ``},
		{`if n is Order{ID: id} { i = id }`, `1:9: n cannot have type Order, which does not implement Named (missing method Name)`},
		{`if v is box{v: x} { i = x }`, `1:9: box needs its type arguments, which v does not say`},
		{`if v is Person{First: 1} {}`, `1:23: cannot convert 1 (untyped int constant) to type string`},
		{`if v is Person{Nope: 1} {}`, `1:16: unknown field Nope in struct literal of type Person`},
		{`if v is Person{first: 1} {}`, `1:16: unknown field first in struct literal of type Person, but does have First`},
		{`if v is Person{First: x int} { i = x }`, `1:25: x has type string, not int`},
		{`if v is Nope{First: x} { s = x }`, `1:9: undefined: Nope`},
		{`if v is IDs{A: x} { s = x }`, `1:9: IDs is not a struct: a pattern for a slice or an array has no type, as in [a, b]`},
		{`i = match v { Person{First: ""} => 1, Person{First: "a", Extra: x int} => x, Person => 3, 1 => 4, nil => 5, int => 6, _ => 7 }`, ``},
		{`i = match v { Person{First: f} => len(f), Person{First: "a"} => 2, Person => 3, Person{} => 4, _ => 7 }`,
			`1:43: duplicate pattern Person{First: "a"} in match expression; 1:15: 	previous pattern; 1:68: duplicate pattern Person in match expression; 1:15: 	previous pattern; 1:81: duplicate pattern Person{} in match expression; 1:15: 	previous pattern`},
		{`i = match v { Person{} => 1, Person{First: "a"} => 2, _ => 7 }`, `1:30: duplicate pattern Person{First: "a"} in match expression; 1:15: 	previous pattern`},
		{`i = match v { Person{First: "a"} => 1, *Person => 2, Order{ID: 1} => 3 }`, missing + `_`},
		{`i = match v { Person{First: "a"}, Order{ID: 1}, int => 1, _ => 2 }`, ``},
		{`i = match v { Person{First: f}, int => len(f), _ => 2 }`, `1:29: f is not in int: all the patterns of an arm have the same variables`},
		{`i = match (v, c) { (Person{First: f}, true) => len(f), _ => 2 }`, ``},
		{`i = match as { [Person{First: f}, int, ...] => len(f), _ => 2 }`, ``},
		{`i = match per { Person{Extra: Person{First: f}} => len(f), Person{Extra: $"a{x}"} => len(x), _ => 2 }`, ``},

		// In an error.
		{`if e is Coded{Code: 404} { i = 1 } else if e is Coded{Code: code, Cause: Coded{Code: other}} { i = code + other }`, ``},
		{`c = e is Coded{}`, ``},
		{`i = match e { Coded{Code: code} => code, *MyErr => 2, _ => 3 }`, ``},
		{`i = match e { Coded{Code: code} => code, Coded{} => 2, Coded => 3, _ => 3 }`, `1:42: duplicate pattern Coded{} in match expression; 1:15: 	previous pattern; 1:56: duplicate pattern Coded in match expression; 1:15: 	previous pattern`},
		{`if e is MyErr{Code: code} { i = code }`, `1:9: MyErr is not an error, so errors.As cannot look for it in e, but *MyErr is: *MyErr{Code: code}`},
		{`if e is Order{ID: id} { i = id }`, `1:9: Order is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`if e is Fail.Missing(name) { s = name }`, ``},

		// A pointer in an interface.
		{`c = v is *Person{First: "Ada"}`, ``},
		{`c = v is *Person{} || v is *Person`, ``},
		{`if v is *Alias{First: name, Boss: Person{Boss: nil}, Extra: *Order{ID: id}} { s = name; i = id }`, ``},
		{`c = v is *box[int]{v: 1} || v is *box[string]{v: "a"}`, ``},
		{`if n is *Person{First: name} { s = name } else if n is *Slow{Secs: x} { i = x }`, ``},
		{`if n is Slow{Secs: x} { i = x }`, `1:9: n cannot have type Slow, which does not implement Named, but *Slow does: *Slow{Secs: x}`},
		{`if n is *Order{ID: id} { i = id }`, `1:9: n cannot have type *Order, which does not implement Named (missing method Name)`},
		{`if v is *box{v: x} { i = x }`, `1:10: box needs its type arguments, which v does not say`},
		{`if v is *Person{Nope: 1} {}`, `1:17: unknown field Nope in struct literal of type Person`},
		{`if v is *Person{First: x int} { i = x }`, `1:26: x has type string, not int`},
		{`if v is *Person{First} { }`, `1:17: the pattern for a struct needs the name of each field, as in *Person{First: first}`},
		{`if v is *Nope{First: x} { s = x }`, `1:10: undefined: Nope`},
		{`if v is *IDs{A: x} { s = x }`, `1:9: IDs is not a struct: a pattern for a slice or an array has no type, as in [a, b]`},
		{`if v is *PAlias{First: x} { s = x }`, `1:9: PAlias is not a struct, so it has no pattern with fields`},
		{`c = v is **Person{First: "a"}`, `1:10: a pattern with fields has one * at most: *Person{First: first}`},
		{`c = v is *Shape.Circle{R: 1}`, `1:10: Shape.Circle is a variant of an enum, whose data are in parentheses: Shape.Circle(r)`},
		{`i = match v { *Person{First: f} => len(f), Person{First: "a"} => 2, *Person => 3, Person => 4, nil => 5, _ => 7 }`, ``},
		{`i = match v { *Person{First: f}, Person{First: f} => len(f), _ => 7 }`, ``},
		{`i = match v { *Person{} => 1, *Person{First: "a"} => 2, *Person => 3, (q *Person) => len(q.First), _ => 7 }`,
			`1:31: duplicate pattern *Person{First: "a"} in match expression; 1:15: 	previous pattern; 1:71: duplicate pattern (q *Person) in match expression; 1:57: 	previous pattern`},
		{`i = match v { *Person => 1, *Person{} => 2, _ => 7 }`, `1:29: duplicate pattern *Person{} in match expression; 1:15: 	previous pattern`},
		{`i = match v { *Person{First: "a"} => 1, *Person{Boss: *Person{}} => 2, _ => 7 }`, `1:55: a pattern with fields has no *, also for a pointer: Person{First: first}`},
		{`i = match v { *Person{} => 1, *Person => 2, Person => 3 }`, missing + `_`},
		{`i = match (v, c) { (*Person{First: f}, true) => len(f), (*Person{}, _) => 1, _ => 2 }`, ``},
		{`i = match as { [*Person{First: f}, *Order{ID: 1}, ...] => len(f), _ => 2 }`, ``},
		{`if e is *Coded{Code: 1} && c { }`, ``},
		{`if e is *MyErr{Code: code} { i = code }`, ``},
		{`if e is *Order{ID: id} { i = id }`, `1:9: *Order is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`i = match e { *MyErr{Code: 404} => 1, *MyErr{Code: code} if code > 499 => code, *MyErr{} => 2, *MyErr => 3, nil => 4, _ => 5 }`, ``},
		{`i = match e { *MyErr{Code: code} => code, *MyErr{Code: 1} => 1, _ => 5 }`, `1:43: duplicate pattern *MyErr{Code: 1} in match expression; 1:15: 	previous pattern`},

		// A pointer.
		{`c = p is Person{First: "Ada"} && ref is Person{} && ps[0] is Person{First: "a"}`, ``},
		{`if p is Person{First: name, Boss: Person{First: boss}} { s = name + boss }`, ``},
		{`if p is Person{First: x int} { i = x }`, `1:25: x has type string, not int`},
		{`if p is Order{ID: id} { i = id }`, `1:9: this is a pattern for Order, but p has type *Person`},
		{`if pp is Person{First: name} { s = name }`, `1:10: this is a pattern for Person, but pp has type **Person`},
		{`if *pp is Person{First: name} { s = name }`, ``},
		{`if pb is box{v: x} { i = x } else if pb is box[int]{v: x} { i = x }`, ``},
		{`if pb is box[string]{v: x} { s = x }`, `1:10: this is a pattern for box[string], but pb has type *box[int]`},
		{`c = p is Person`, `1:5: p is a pointer to a struct: after is, it needs a pattern with some of its fields, as in Person{First: first}`},
		{`c = p is nil`, `1:5: p is a pointer to a struct: after is, it needs a pattern with some of its fields, as in Person{First: first}`},
		{`c = str is "a"`, `1:5: str (variable of type *string) is not of an enum nor an interface, so it cannot be one of its variants nor have another type`},
		{`c = str is $"a{_}"`, `1:12: this is a pattern for a string, but str has type *string`},
		{`c = psh is Shape.Circle(_)`, `1:5: psh (variable of type *Shape) is not of an enum nor an interface, so it cannot be one of its variants nor have another type`},
		{`i = match p { nil => 1, Person{First: f} => len(f) }`, ``},
		{`i = match p { Person{} => 1, nil => 2 }`, ``},
		{`i = match p { Person{First: "a"} => 1, nil => 2 }`, missing + `Person{}`},
		{`i = match p { Person{First: "a"} => 1, _ => 2 }`, ``},
		{`i = match p { Person{First: "a"} => 1 }`, missing + `nil, Person{}`},
		{`i = match p { Person{Shape: Shape.Circle(_)} => 1, nil => 2 }`, missing + `Person{Shape: Shape.Square}, Person{Shape: Shape.Empty}`},
		{`i = match p { Person{Shape: Shape.Circle(_)} => 1, Person{Shape: Shape.Empty, First: "a"} => 2 }`, missing + `nil, Person{Shape: Shape.Square}, Person{Shape: Shape.Empty}`},
		{`i = match p { Person{Boss: nil} => 1, nil => 2 }`, missing + `Person{}`},
		{`i = match p { Person{Boss: Person{Boss: nil}} => 1, nil => 2, Person{Boss: nil} => 3 }`, missing + `Person{Boss: Person{}}`},
		{`i = match p { Person{} => 1 }`, missing + `nil`},
		{`i = match p { nil => 1 }`, missing + `_`},
		{`i = match p { Person{} => 1, Person{First: "a"} => 2, nil, nil => 3 }`, `1:30: duplicate pattern Person{First: "a"} in match expression; 1:15: 	previous pattern; 1:60: duplicate pattern nil in match expression; 1:55: 	previous pattern`},
		{`i = match p { Person{First: f} if f == "" => 1, nil => 2 }`, missing + `_`},
		{`i = match op { Option.Some(Person{First: f}) => len(f), Option.None => 2 }`, missing + `Option.Some(nil)`},
		{`i = match op { Option.Some(Person{First: f}) => len(f), Option.Some(nil) => 1, Option.None => 2 }`, ``},
		{`i = match ps { [] => 0, [Person{}, ...] => 1, [nil, ...] => 2 }`, ``},
		{`i = match (p, c) { (nil, _) => 0, (Person{}, true) => 1 }`, missing + `(Person{}, false)`},
		{`i = match po { Order{ID: id} => id, _ => 4 }`, ``},
		{`i = match o { Order{Next: Order{ID: id}} => id, _ => 4 }`, ``},
		{`i = match p { Nope{A: a} => a, _ => 4 }`, `1:15: undefined: Nope`},

		// A variant.
		{`if v is Shape.Circle(r) { f := r; _ = f }`, ``},
		{`c = v is Shape.Circle || v is Shape.Empty || v is Shape.Circle(1)`, ``},
		{`i = match v { Shape.Circle(r) if r > 1 => 1, Shape.Circle => 2, Shape.Empty, Shape.Square => 3, Shape => 4, _ => 5 }`, ``},
		{`i = match v { Shape.Circle => 2, Shape.Circle(1) => 3, _ => 5 }`, `1:34: duplicate pattern Shape.Circle(1) in match expression; 1:15: 	previous pattern`},
		{`i = match v { Shape.Circle => 1, Shape.Square => 2, Shape.Empty => 3 }`, missing + `_`},
		{`if v is Option[int].Some(x) { i = x }`, ``},
		{`i = match v { Option[int].Some(x) => x, Option[string].Some(x) => len(x), Option[int].None => 1, _ => 2 }`, ``},
		{`i = match v { Option[int].Some => 1, Option[int].Some(1) => 2, _ => 2 }`, `1:38: duplicate pattern Option.Some(1) in match expression; 1:15: 	previous pattern`},
		{`if v is Option.Some(x) { i = x }`, `1:9: Option.Some needs its type arguments, which v does not say: Option[int].Some`},
		{`if v is Shape.Circle(a, b) { _ = a + b }`, `1:26: Shape.Circle has 1 data, not 2: Shape.Circle(r)`},
		{`if v is Shape.Empty() {}`, `1:20: Shape.Empty has no data: write it without ()`},
		{`if v is (Shape.Circle(r)) { _ = r }`, `1:9: a variant in a pattern cannot be in parentheses`},
		{`if v is Shape.Nope(r) { _ = r }`, `1:15: enum Shape has no variant Nope`},
		{`if v is Circle(r) { _ = r }`, `1:9: undefined: Circle`},
		{`if n is Shape.Circle(r) { _ = r }`, `1:9: n cannot be Shape.Circle: Shape does not implement Named (missing method Name)`},
		{`c = v is Level.Low`, `1:10: another type than any must come after is, as in T or (x T): to compare with Level.Low, use ==`},
		{`i = match n { Bit.On => 1, _ => 2 }`, ``},
		{`i = match per { Person{Extra: Shape.Circle(r)} if r > 1 => 1, _ => 2 }`, ``},

		// A text.
		{`if v is $"/users/{id}" { s = id }`, ``},
		{`if v is $"/users/{id int}/{name}" { s = name; i = id }`, ``},
		{`i = match v { $"a{x}" => len(x), "b" => 1, string => 2, _ => 3 }`, ``},
		{`i = match v { $"a{_}" => 0, "ab" => 1, $"a{_}c" => 2, _ => 3 }`, `1:29: duplicate pattern "ab" in match expression; 1:15: 	previous pattern; 1:40: duplicate pattern $"a{_}c" in match expression; 1:15: 	previous pattern`},
		{`i = match v { $"{x}" => len(x), string => 1, _ => 3 }`, `1:33: duplicate pattern string in match expression; 1:15: 	previous pattern`},
		{`i = match v { string => 1, $"a{x}" => len(x), _ => 3 }`, `1:28: duplicate pattern $"a{x}" in match expression; 1:15: 	previous pattern`},
		{`if n is $"a{x}" { s = x }`, `1:9: n cannot have type string, which does not implement Named (missing method Name)`},
		{`if i is *Person{First: "a"} { }`, `1:9: this is a pattern for *Person, but i has type int`},
		{`if p is *Person{First: "a"} { }`, `1:9: a pattern with fields has no *, also for a pointer: Person{First: first}`},
		{`if per is *Person{First: "a"} { }`, `1:11: a pattern with fields has no *, also for a pointer: Person{First: first}`},
		{`c = p is **Nope{First: "a"}`, `1:12: undefined: Nope`},
		{`if e is $"a{x}" { s = x }`, `1:9: this is a pattern for a string, but e has type error: its text is that of e.Error()`},
		{`c = v is $"abc"`, `1:10: another type than any must come after is, as in T or (x T): to compare with $"abc", use ==`},
	})
	// A type parameter has no such patterns.
	_, errs := checkGotySrc(t, asksPrelude+"func f[T any, P *Person](t T, p P) bool {\n//line f:1:1\nreturn t is Person{First: \"a\"} ||\np is Person{First: \"a\"} }\n")
	if got, want := strings.Join(errs, "; "), "1:13: this is a pattern for Person, but t has type T; 2:6: this is a pattern for Person, but p has type P"; got != want {
		t.Errorf("type parameters: %s, want %s", got, want)
	}
}

// TestPointerOrProduct checks the patterns that the parser takes for the product of two constants, as
// (a * b), and that are a variable with its type.
func TestPointerOrProduct(t *testing.T) {
	const prelude = `package p

type E struct{ N int }
func (*E) Error() string { return "" }

type G[T any] struct{ V T }
type S struct{ E *E }

enum R {
	Ok(n int)
	Bad(e *E)
	Worse(e *E)
	Two(a, b *E)
	Gen(g *G[int])
	List(l *[]int)
	Pair(a, b *E)
	Mix(n int, e *E)
	Gen2(g *G[int])
	List2(l *[]int)
	Ptr(p **E)
	Ptr2(p **E)
	Err(err error)
	Any(v any)
}
enum O[T any] { Some(v T), None }

const A, B = 2, 3

func f() (int, *E) { return 0, nil }
func h(n int) int { return n }

func _(i int, ok bool, r R, s S, l []*E, err error, v any, o O[R]) {
//line f:1:1
`
	for _, test := range []struct{ code, want string }{
		// In parentheses inside another pattern.
		{`i = match f() { (_, (e *E)) => e.N }`, `1:21: a pattern in another cannot be in parentheses`},
		{`i = match f() { (n, (e **E)) => (*e).N + n }`, `1:21: a pattern in another cannot be in parentheses`},
		{`i = match r { R.Bad((e *E)) => e.N, _ => 0 }`, `1:21: a pattern in another cannot be in parentheses`},
		{`i = match r { R.Bad(((e *E))) => e.N, _ => 0 }`, `1:21: a pattern in another cannot be in parentheses`},
		{`i = match r { R.Gen((g *G[int])) => g.V, R.List((l *[]int)) => len(*l), _ => 0 }`, `1:21: a pattern in another cannot be in parentheses; 1:49: a pattern in another cannot be in parentheses`},
		{`i = match s { S{E: (e *E)} => e.N }`, `1:20: a pattern in another cannot be in parentheses`},
		{`i = match l { [(e *E), ...] => e.N, _ => 0 }`, `1:16: a pattern in another cannot be in parentheses`},
		{`i = match err { ((e *E)) => e.N, _ => 0 }`, `1:18: a pattern in another cannot be in parentheses`},
		{`if r is R.Bad((e *E)) && e.N > 0 { i = e.N }`, `1:15: a pattern in another cannot be in parentheses`},
		{`if err is ((e *E)) { i = e.N }`, `1:12: a pattern in another cannot be in parentheses`},
		{`i = match r { R.Ok((A * E)) => 1, _ => 0 }`, `1:20: a pattern in another cannot be in parentheses`},
		// In an arm with others.
		{`i = match r { R.Bad(e *E), R.Worse(e *E) => e.N, _ => 0 }`, ``},
		{`i = match r { R.Bad(e * E), R.Worse(e*E) => e.N, _ => 0 }`, ``},
		{`i = match r { R.Bad(e), R.Worse(e *E) if e.N > 1 => e.N, _ => 0 }`, ``},
		{`i = match r { R.Mix(A * B, e *E), R.Mix(_, e *E), R.Bad(e) => e.N, _ => 0 }`, ``},
		{`i = match r { R.Two(a, b *E), R.Pair(b, a *E) => a.N - b.N, _ => 0 }`, ``},
		{`i = match r { R.Err(e *E), R.Any(e *E), R.Bad(e *E) => e.N, _ => 0 }`, ``},
		{`i = match r { R.Ptr(p **E), R.Ptr2(p **E) => (*p).N, R.Gen(g *G[int]), R.Gen2(g *G[int]) => g.V, R.List(l *[]int), R.List2(l *[]int) => len(*l), _ => 0 }`, ``},
		{`i = match o { O.Some(R.Bad(e *E)), O[R].Some(R.Worse(e *E)) => e.N, _ => 0 }`, ``},
		{`i = match r { R.Bad(E *E), R.Worse(E *E) => E.N, _ => 0 }`, ``},
		{`i = match v { 1, (_ *E) => 1, _ => 0 }`, ``},
		{`i = match r { R.Bad((e *E)), R.Worse(e *E) => e.N, _ => 0 }`, `1:21: a pattern in another cannot be in parentheses`},
		{`i = match err { nil, ((e *E)) => 1, _ => 0 }`, `1:23: a pattern in another cannot be in parentheses`},
		{`i = match err { nil, (e *E) => 1, _ => 0 }`, `1:23: e is not in nil: all the patterns of an arm have the same variables`},
		{`i = match err { nil, e *E => 1, _ => 0 }`, `1:22: a variable with its type is in parentheses: (e *E)`},
		{`i = match r { R.Bad(e *E), R.Worse(f *E) => e.N + f.N, _ => 0 }`, `1:21: e is not in R.Worse(f *E): all the patterns of an arm have the same variables; 1:36: f is not in R.Bad(e *E): all the patterns of an arm have the same variables`},
		{`i = match r { R.Bad(e *E), R.Worse(e *E) => 1, _ => 0 }`, `1:21: declared and not used: e`},
		{`i = match r { R.Bad(e *S), R.Worse(e *E) => 1, _ => 0 }`, `1:23: e has type *E, not *S; 1:36: e has type *E in this pattern, and *S in another one of its arm; 1:21: declared and not used: e`},
		{`i = match r { R.Mix(n, e *E), R.Bad(e *E) => e.N, _ => 0 }`, `1:26: n has type int, not *E; 1:21: n is not in R.Bad(e *E): all the patterns of an arm have the same variables`},
		{`i = match i { h(1), h(e *E) => e.N, _ => 0 }`, `1:15: h(1) is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == h(1); 1:21: h is not a variant of an enum, so it cannot have variables`},
		{`i = match r { R.Nope(e *E), R.Worse(e *E) => e.N, _ => 0 }`, `1:17: enum R has no variant Nope`},
		// Without parentheses.
		{`i = match err { e *E => e.N, _ => 0 }`, `1:17: a variable with its type is in parentheses: (e *E)`},
		{`ok = err is e *E`, `1:13: a variable with its type is in parentheses: (e *E)`},
		{`i = match i { h(e *E) => e.N, _ => 0 }`, `1:15: h is not a variant of an enum, so it cannot have variables`},
		// Right.
		{`i = match f() { (n int, e *E) => e.N + n }`, ``},
		{`i = match r { R.Bad(e *E) if e.N > 1 => e.N, R.Bad(e), R.Worse(e) => e.N, _ => 0 }`, ``},
		{`i = match err { (e *E) => e.N, _ => 0 }`, ``},
		{`i = match r { R.Ok((A * B)) => 1, R.Ok((A * 5)), R.Ok(A * 7) => 2, _ => 0 }`, ``},
		{`i = match i { ((A * B)) => 1, (A * 5), 4 => 2, A * 7 => 3, _ => 0 }`, ``},
		{`i = match r { R.Ok(A * B), R.Ok(A *5) => 1, _ => 0 }`, ``},
		// What is not defined can be a constant.
		{`i = match r { R.Ok((A * nope)) => 1, _ => 0 }`, `1:25: undefined: nope`},
		{`i = match r { R.Ok(A * nope), R.Ok(3) => 1, _ => 0 }`, `1:24: undefined: nope`},
		{`i = match r { R.Ok(nope * A), R.Ok(3) => 1, _ => 0 }`, `1:20: undefined: nope`},
		// Or a type, if the name is not a constant either.
		{`i = match r { R.Bad(e *Nope), R.Worse(e *Nope) => e.N, _ => 0 }`, `1:24: undefined: Nope; 1:42: undefined: Nope`},
		{`i = match r { R.Bad(e *Nope), R.Worse(e *E) => e.N, _ => 0 }`, `1:24: undefined: Nope`},
		{`i = match nope { R.Bad((e *E)) => e.N, _ => 0 }`, `1:11: undefined: nope`},
	} {
		_, errs := checkGotySrc(t, prelude+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestPointerVars checks what is known of the variables that the parser takes for products.
func TestPointerVars(t *testing.T) {
	info, errs := checkGotySrc(t, `package p

type E struct{ N int }

enum R { Bad(e *E), Worse(e *E), Ok(n int) }

const A, B = 2, 3

func _(r R, v any) {
	_ = match r { R.Bad(e *E), R.Worse(e *E) => e.N, R.Ok(A * B), R.Ok(A * 5) => 1, _ => 0 }
	_ = match v { nil, (_ *E) => 1, (A * B), 5 => 2, (e *E) => e.N, _ => 0 }
}
`)
	if errs != nil {
		t.Fatal(errs)
	}
	var got []string
	ast.Inspect(info.file, func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		v := info.info.PointerVars[e]
		if v == nil {
			return true
		}
		got = append(got, types.ExprString(v))
		if info.info.Patterns[e] == nil || info.info.Patterns[e] != info.info.Patterns[v] {
			t.Errorf("%s: %+v and %+v", types.ExprString(v), info.info.Patterns[e], info.info.Patterns[v])
		}
		if paren, ok := v.(*ast.ParenExpr); ok {
			v = paren.X
		}
		if typ := info.info.TypeOf(v.(*ast.PatternVar).Type); typ == nil || typ.String() != "*p.E" {
			t.Errorf("%s has type %v", types.ExprString(v), typ)
		}
		return true
	})
	if want := []string{"e *E", "e *E"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// TestAsks checks what the checker says of these patterns.
func TestAsks(t *testing.T) {
	kinds := map[types.PatternKind]string{types.AnyPattern: "", types.TypePattern: "type", types.ErrorTypePattern: "error type", types.PointerPattern: "pointer",
		types.VariantPattern: "variant", types.ErrorVariantPattern: "error variant", types.StructPattern: "struct", types.TextPattern: "text"}
	for _, test := range []struct{ code, kind, asks, typ string }{
		{`c = v is Person{First: "a"}`, "struct", "type", "Person"},
		{`c = v is Person{}`, "type", "", "Person"},
		{`c = e is Coded{Code: 1}`, "struct", "error type", "Coded"},
		{`c = v is *Person{First: "a"}`, "struct", "type *", "Person"},
		{`c = v is *Person{}`, "struct", "type *", "Person"},
		{`c = e is *MyErr{}`, "struct", "error type *", "MyErr"},
		{`c = e is Coded{}`, "error type", "", "Coded"},
		{`c = p is Person{First: "a"}`, "struct", "pointer", "Person"},
		{`c = p is Person{}`, "struct", "pointer", "Person"},
		{`c = pb is box{v: 1}`, "struct", "pointer", "box[int]"},
		{`c = per is Person{First: "a"}`, "struct", "", "Person"},
		{`c = v is Shape.Circle(1)`, "variant", "type", "ShapeCircle"},
		{`c = v is Option[int].Some(1)`, "variant", "type", "OptionSome[int]"},
		{`c = sh is Shape.Circle(1)`, "variant", "", "ShapeCircle"},
		{`c = e is Fail.Missing("a")`, "error variant", "", "FailMissing"},
		{`c = v is $"a{_}"`, "text", "type", ""},
		{`c = s is $"a{_}"`, "text", "", ""},
	} {
		info, errs := checkGotySrc(t, asksPrelude+"func _() {\n"+test.code+"\n}\n")
		if errs != nil {
			t.Errorf("%s: %v", test.code, errs)
			continue
		}
		var known *types.Pattern
		ast.Inspect(info.file, func(n ast.Node) bool {
			if e, ok := n.(*ast.IsExpr); ok {
				known = info.info.Patterns[e.Pattern]
			}
			return true
		})
		typ := ""
		if known != nil && known.Struct != nil {
			typ = types.TypeString(known.Struct, types.RelativeTo(info.pkg))
		}
		asks := ""
		if known != nil {
			if asks = kinds[known.Asks]; known.Pointer {
				asks += " *"
			}
		}
		if known == nil || kinds[known.Kind] != test.kind || asks != test.asks || typ != test.typ {
			t.Errorf("%s: %+v", test.code, known)
		}
	}
}

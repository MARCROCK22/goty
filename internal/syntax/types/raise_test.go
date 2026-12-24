package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const raisePrelude = nilPrelude + `
enum StoreError error {
	NotFound(kind string, id int) = $"{kind} {id}"
	Closed                        = "closed"
}
enum Failure[T any] error { Bad(value T) = "bad", None = "none" }
enum Hand { Left(n int), Right }
func (h Hand) Error() string { return "" }
enum Shape { Circle(r int), Empty }
enum Level { Low, High }
func (l Level) Error() string { return "" }
type (
	Alias  = StoreError
	Timed  interface { error; Timeout() bool }
)
var (
	se   StoreError
	sp   *StoreError
	fi   Failure[int]
	ha   Hand
	sh   Shape
	lv   Level
	tm   Timed
)
func storeErr() StoreError          { return nil }
func storeErr2() (int, StoreError)  { return 0, nil }
func runErr(f func(int) (int, error)) {}
func callErr(f func() error) {}
func anyFunc[T any](f func() T) {}
func failure() Failure[int]            { return nil }
func hand2() (a, b int, err Hand)    { return 0, 0, nil }
func getUser() (*User, StoreError)     { return nil, nil }
`

func checkRaise(t *testing.T, code string) (checkedFile, []string) {
	t.Helper()
	return checkGotySrc(t, raisePrelude+code)
}

// TestRaise tests where a variant of an enum of errors can have a "?", which of them always
// return, and the types of the values around.
func TestRaise(t *testing.T) {
	for _, test := range []struct{ code, raises, want string }{
		{`StoreError.Closed?`, `StoreError.Closed?`, ``},
		{`(StoreError.NotFound("a", 1))? "b"`, `(StoreError.NotFound("a", 1))? "b"`, ``},
		{`StoreError.NotFound(id: 1, kind: "a")? err => err`, `StoreError.NotFound(id: 1, kind: "a")? err => err`, ``},
		{`Alias.Closed?`, `Alias.Closed?`, ``},
		{`Failure.Bad("a")?`, `Failure.Bad("a")?`, ``},
		{`Failure[int].None?`, `Failure[int].None?`, ``},
		{`Hand.Left(1)?`, `Hand.Left(1)?`, ``},
		{`Hand.Right?`, `Hand.Right?`, ``},
		{`if c { StoreError.Closed? }`, `StoreError.Closed?`, ``},

		// The right of a ?? and of a ??=.
		{`_ = m["a"] ?? StoreError.Closed?`, `StoreError.Closed?`, `int`},
		{`_ = us["a"] ?? StoreError.Closed?`, `StoreError.Closed?`, `*User`},
		{`_ = p ?? StoreError.Closed?`, `StoreError.Closed?`, `*int`},
		{`_ = find() ?? StoreError.Closed? "b"`, `StoreError.Closed? "b"`, `*User`},
		{`_ = a?.Name ?? (StoreError.Closed?)`, `StoreError.Closed?`, `string`},
		{`_ = m["a"] ?? m["b"] ?? StoreError.Closed?`, `StoreError.Closed?`, `int int`},
		{`_ = m["a"] ?? if c { StoreError.Closed? } else { Hand.Right? }`, `StoreError.Closed? Hand.Right?`, `int int`},
		{`_ = m["a"] ?? match i { 1 => StoreError.Closed?, _ => { print(i); Hand.Right? } }`, `StoreError.Closed? Hand.Right?`, `int int`},
		{`_ = us["a"] ?? if c { StoreError.Closed? } else if c { Hand.Right? } else { Hand.Right? }`, `StoreError.Closed? Hand.Right? Hand.Right?`, `*User *User *User`},
		{`_ = m["a"] ?? (match i { 1 => StoreError.Closed?, _ => panic("") })`, `StoreError.Closed?`, `int int`},
		{`m["a"] ??= if c { StoreError.Closed? } else { Hand.Right? }`, `StoreError.Closed? Hand.Right?`, `int`},
		{`m["a"] ??= StoreError.Closed?`, `StoreError.Closed?`, ``},
		{`a ??= if c { b } else { StoreError.Closed? }`, `StoreError.Closed?`, `*User`},

		// The branches of an if expression, and the arms of a match.
		{`_ = if c { 1 } else { StoreError.Closed? }`, `StoreError.Closed?`, `int`},
		{`_ = if c { StoreError.Closed? } else { nil } ?? b`, `StoreError.Closed?`, `!`},
		{`_ = if c { StoreError.Closed? } else if c { 1.5 } else { Hand.Right? }`, `StoreError.Closed? Hand.Right?`, `float64 float64`},
		{`_ = if c { 1 } else if c { StoreError.Closed? } else { Hand.Right? }`, `StoreError.Closed? Hand.Right?`, `int int`},
		{`var _ any = if c { 1 } else if c { StoreError.Closed? } else { Hand.Right? }`, `StoreError.Closed? Hand.Right?`, `any any`},
		{`var _ float64 = if c { 1 } else { StoreError.Closed? }`, `StoreError.Closed?`, `float64`},
		{`_ = if c { x => x + i } else { StoreError.Closed? }`, ``, `!`},
		{`var _ func(int) int = if c { x => x + i } else { StoreError.Closed? }`, `StoreError.Closed?`, `func(int) int`},
		{`_ = match i { 1 => "a", 2 => StoreError.Closed?, _ => panic("") }`, `StoreError.Closed?`, `string`},
		{`_ = match i { 1 => 1, _ => match i { 2 => StoreError.Closed?, _ => panic("") } }`, `StoreError.Closed?`, `int int`},
		{`_ = match i { 1 => 1, _ => { if c { return 2 }; StoreError.Closed? } }`, `StoreError.Closed?`, `int`},
		{`match i { 1 => StoreError.Closed?, _ => {} }`, `StoreError.Closed?`, ``},

		// Where a call of panic can be all there is.
		{`runErr(n => StoreError.NotFound("a", n)?)`, `StoreError.NotFound("a", n)?`, ``},
		{`callErr(() => StoreError.Closed?)`, `StoreError.Closed?`, ``},
		{`go for n := range 3 { StoreError.NotFound("a", n)? }?`, `StoreError.NotFound("a", n)?`, ``},
		{`l := go for n := range 3 { m["a"] ?? StoreError.NotFound("a", n)? }?; _ = l`, `StoreError.NotFound("a", n)?`, `int`},

		// A call of panic has no value either.
		{`_ = m["a"] ?? panic("")`, ``, `int`},
		{`_ = m["a"] ?? (panic)("")`, ``, `int`},
		{`_ = us["a"]?.Name ?? (panic(i))`, ``, `string`},
		{`_ = find() ?? panic("")`, ``, `*User`},
		{`m["a"] ??= panic("")`, ``, ``},
		{`_ = if c { 1 } else { panic("") }`, ``, `int`},
		{`_ = if c { panic("") } else if c { 1.5 } else { StoreError.Closed? }`, `StoreError.Closed?`, `float64 float64`},
		{`var _ func(int) int = if c { x => x + i } else { panic("") }`, ``, `func(int) int`},
		{`_ = m["a"] ?? if c { panic("a") } else { panic("b") }`, ``, `int int`},
		{`_ = m["a"] ?? match i { 1 => panic(""), _ => { panic("") } }`, ``, `int int`},
		{`_ = match i { 1 => 1, _ => if c { panic("") } else { match i { 2 => panic(""), _ => panic("") } } }`, ``, `int int int`},
		{`_ = m["a"] ?? panic(m["b"] ?? panic(""))`, ``, `int int`},

		// Those that can be nil go on.
		{`se?; se? "a"; (se)?; fi?; ha?; se? err => err`, ``, ``},
		{`StoreError(se)?; []StoreError{se}[0]?; (if c { se } else { nil })?`, ``, `StoreError`},
		{`match i { 1 => se?, _ => {} }`, ``, ``},

		// So do the calls whose last result is an enum of errors.
		{`storeErr()?; storeErr()? "a"; failure()? err => err; (storeErr())?`, ``, ``},
		{`_ = storeErr2()?`, ``, ``},
		{`_ = storeErr2()? + 1`, ``, ``},
		{`a, b := hand2()?; print(a, b)`, ``, ``},
		{`_ = getUser()?.Name`, ``, ``},
		{`_ = m["a"] ?? storeErr2()?`, ``, `int`},
		{`_ = if c { storeErr2()? "a" } else { 1 }`, ``, `int`},
		{`_, _ = go (storeErr2(), storeErr2())?`, ``, ``},
		{`go (storeErr(), failure())? "a"`, ``, ``},
		{`l := go for range 3 { storeErr2() }?; print(l[0] + 1)`, ``, ``},
		{`l, err := go for range 3 { storeErr2() }; print(l[0] + 1, err == e)`, ``, ``},
		{`l := go for range 3 { if c { return storeErr2() }; return 1, StoreError.Closed }?; print(l[0] + 1)`, ``, ``},
		{`go for range 3 { storeErr() }?`, ``, ``},
		{`go for range 3 { if c { return nil }; return StoreError.Closed }?`, ``, ``},
		{`l := go for range 3 { storeErr() }; print(l[0] == se)`, ``, ``}, // they are the values
	} {
		info, errs := checkRaise(t, "func _() (int, error) {\n//line f:1:1\n"+test.code+"\nreturn 0, nil\n}")
		if test.want == "!" {
			if errs == nil {
				t.Errorf("%s: no error", test.code)
			}
			continue
		}
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		var raises, got []string
		ast.Inspect(info.file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.TryExpr:
				if info.info.Raises[n] {
					raises = append(raises, types.ExprString(n))
					if !info.info.Types[n].IsVoid() {
						t.Errorf("%s: it has a value", test.code)
					}
				}
			case *ast.IfExpr, *ast.CoalesceExpr, *ast.MatchExpr:
				if tv := info.info.Types[n.(ast.Expr)]; !tv.IsVoid() {
					got = append(got, types.TypeString(tv.Type, func(*types.Package) string { return "" }))
				}
			}
			return true
		})
		if got := strings.Join(raises, " "); got != test.raises {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.raises)
		}
		if got := strings.Join(got, " "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestRaiseErrors(t *testing.T) {
	const (
		notError = ": it is not a call, and its type is not error"
		noIf     = "the if expression has no value: none of its branches has one"
		noMatch  = "the match expression has no value: none of its arms has one"
	)
	for _, test := range []struct{ decl, want string }{
		// Nothing runs after it.
		{`func _() (int, error) { StoreError.Closed? }`, ``},
		{`func _() error { if c { StoreError.Closed? } else { Hand.Right? "a" } }`, ``},
		{`func _() error { match i { 1 => StoreError.Closed?, _ => { Hand.Right? } } }`, ``},
		{`func _() error { for { StoreError.Closed? } }`, ``},
		{`func _() error { switch { case c: StoreError.Closed?; default: return nil } }`, ``},
		{`func _() error { if c { StoreError.Closed? } }`, `1:46: missing return`},
		{`func _() error { se? }`, `1:22: missing return`},
		{`func _() (int, error) { return m["a"] ?? StoreError.Closed?, nil }`, ``},

		{`func _() { StoreError.Closed? }`, `1:29: cannot use ? in a function whose last result is not error`},
		{`func _() StoreError { StoreError.Closed? }`, `1:40: cannot use ? in a function whose last result is not error`},
		{`var _ = m["a"] ?? StoreError.Closed?`, `1:36: cannot use ? outside a function`},
		{`func _() { runErr(n => StoreError.Closed?) }`, ``},
		{`func _() { anyFunc(() => StoreError.Closed?) }`, `1:43: cannot use ? in a function whose last result is not error; 1:20: cannot infer the type that the lambda returns, because it never does`},
		{`func _() error { go for range 3 { StoreError.Closed? }; return nil }`, `1:52: the error would be lost: put a ? after the body of go for, or give its error to a variable`},

		// It has no value.
		{`func _() error { x := StoreError.Closed?; return nil }`, `1:23: StoreError.Closed? (no value) used as value; 1:18: declared and not used: x`},
		{`func _() error { return StoreError.Closed? }`, `1:25: StoreError.Closed? (no value) used as value`},
		{`func _() (int, error) { return 0, StoreError.Closed? }`, `1:35: StoreError.Closed? (no value) used as value`},
		{`func _() error { print(StoreError.Closed?); return nil }`, `1:24: StoreError.Closed? (no value) used as value`},
		{`func _() error { _ = StoreError.Closed? ?? 1; return nil }`, `1:22: StoreError.Closed? (no value) used as value`},
		{`func _() error { _ = if c { StoreError.Closed? } else { Hand.Right? }; return nil }`, `1:22: ` + noIf},
		{`func _() error { _ = if c { StoreError.Closed? } else if c { Hand.Right? } else { Hand.Right? }; return nil }`, `1:22: ` + noIf},
		{`func _() error { _ = match i { 1 => StoreError.Closed?, _ => { Hand.Right? } }; return nil }`, `1:22: ` + noMatch},
		{`func _() int { return if c { panic("") } else { panic("") } }`, `1:23: ` + noIf},
		{`func _() int { return match i { 1 => panic(""), _ => { panic("") } } }`, `1:23: ` + noMatch},
		{`func _() int { return panic("") }`, `1:23: panic("") (no value) used as value`},
		{`func _() int { return panic("") ?? 1 }`, `1:23: panic("") (no value) used as value`},
		{`func _() int { return m["a"] ?? 1 + panic("") }`, `1:37: panic("") (no value) used as value`},
		{`func _() int { return m["a"] ?? print("") }`, `1:33: print("") (no value) used as value`},
		{`func _() int { panic := (s string) => {}; return m["a"] ?? panic("") }`, `1:60: panic("") (no value) used as value`},
		{`func _() int { return m["a"] ?? panic() }`, `1:39: invalid operation: not enough arguments for panic() (expected 1, found 0)`},
		{`func _() error { _ = match i { 1 => 1, _ => { return StoreError.Closed? } }; return nil }`, `1:54: StoreError.Closed? (no value) used as value`},
		{`func _() error { _ = if c { 1 } else { "a" + StoreError.Closed? }; return nil }`, `1:46: StoreError.Closed? (no value) used as value`},

		// Without the "?", the message says how to write it.
		{`func _() error { _ = m["a"] ?? StoreError.Closed; return nil }`, `1:22: the sides of ?? have different types: int and StoreError (to return the error, write StoreError.Closed?)`},
		{`func _() error { _ = if c { 1 } else { Alias.NotFound("a", 1) }; return nil }`, `1:22: the branches of the if expression have different types: untyped int and Alias (to return the error, write Alias.NotFound("a", 1)?)`},
		{`func _() error { _ = match i { 1 => StoreError.Closed, _ => i }; return nil }`, `1:22: the arms of the match expression have different types: StoreError and int (to return the error, write StoreError.Closed?)`},
		{`func _() error { _ = match i { 1 => 1, _ => { return StoreError.Closed } }; return nil }`, `1:22: the arms of the match expression have different types: untyped int and StoreError (to return the error, write StoreError.Closed? without the return)`},
		{`func _() error { _ = m["a"] ?? se; return nil }`, `1:22: the sides of ?? have different types: int and StoreError`},
		{`func _() error { _ = m["a"] ?? made{}.Closed(); return nil }; type made struct{}; func (made) Closed() StoreError { return nil }`, `1:22: the sides of ?? have different types: int and StoreError`},
		{`func _() error { _ = if c { 1 } else { made.Closed }; return nil }; var made struct{ Closed StoreError }`, `1:22: the branches of the if expression have different types: untyped int and StoreError`},
		{`func _() int { return m["a"] ?? StoreError.Closed }`, `1:23: the sides of ?? have different types: int and StoreError`},
		{`func _() { _ = if c { 1 } else { StoreError.Closed } }`, `1:16: the branches of the if expression have different types: untyped int and StoreError`},
		{`var _ = m["a"] ?? StoreError.Closed`, `1:9: the sides of ?? have different types: int and StoreError`},

		// What can be nil has no value either, and the others would need one.
		{`func _() error { _ = m["a"] ?? se?; return nil }`, `1:32: se? (no value) used as value`},
		{`func _() error { _ = if c { 1 } else { se? }; return nil }`, `1:40: se? (no value) used as value`},
		{`func _() error { _ = match i { 1 => 1, _ => se? }; return nil }`, `1:45: se? (no value) used as value`},
		{`func _() error { _ = m["a"] ?? error(StoreError.Closed)?; return nil }`, `1:32: error(StoreError.Closed)? (no value) used as value`},

		// Errors in the variant.
		{`func _() error { StoreError.NotFound?; return nil }`, `1:18: StoreError.NotFound needs its data: StoreError.NotFound(kind, id)`},
		{`func _() error { StoreError.Closed()?; return nil }`, `1:35: StoreError.Closed has no data: write it without ()`},
		{`func _() error { StoreError.NotFound("a", "b")?; return nil }`, `1:43: cannot use "b" (untyped string constant) as int value in id of StoreError.NotFound`},
		{`func _() error { StoreError.Nope?; return nil }`, `1:29: enum StoreError has no variant Nope`},
		{`func _() (int, error) { return m["a"] ?? StoreError.Nope?, nil }`, `1:53: enum StoreError has no variant Nope`},
		{`func _() error { Failure.None?; return nil }`, `1:18: cannot infer T: write the type of the enum, as in Failure[int].None`},
		{`func _() error { StoreError.Closed? 1; return nil }`, `1:37: cannot use 1 (untyped int constant) as string value in the context of ?`},

		// Those that are not errors, or have a nil that is not a nil error.
		{`func _() error { Shape.Empty?; return nil }`, `1:18: cannot use ? on Shape.Empty (value of interface type Shape)` + notError},
		{`func _() error { sh?; return nil }`, `1:18: cannot use ? on sh (variable of interface type Shape)` + notError},
		{`func _() error { Level.Low?; return nil }`, `1:18: cannot use ? on Level.Low (constant 0 of int type Level)` + notError},
		{`func _() error { lv?; return nil }`, `1:18: cannot use ? on lv (variable of int type Level)` + notError},
		{`func _() error { sp?; return nil }`, `1:18: cannot use ? on sp (variable of type *StoreError)` + notError},
		{`func _() error { tm?; return nil }`, `1:18: cannot use ? on tm (variable of interface type Timed)` + notError},
		{`func _[T StoreError](x T) error { x?; return nil }`, `1:35: cannot use ? on x (variable of type T constrained by StoreError)` + notError},

		// The calls whose last result is an enum of errors.
		{`func _() StoreError { storeErr()?; return nil }`, `1:33: cannot use ? in a function whose last result is not error`},
		{`func _() error { _ = storeErr()?; return nil }`, `1:22: storeErr()? (no value) used as value`},
		{`func _() error { _ = storeErr2()? ?? 1; return nil }`, `1:22: the left of ?? is never missing: storeErr2()? (value of type int) (for a zero value, there is cmp.Or)`},
		{`func shape() Shape { return nil }; func _() error { shape()?; return nil }`, `1:53: cannot use ? on a call whose last result is not error: shape() (value of interface type Shape)`},
		{`func _() error { go for range 3 { return storeErr() }; return nil }`, `1:42: the error would be lost: put a ? after the body of go for, or give its error to a variable`},
		{`func _() error { go for range 3 { storeErr() }; return nil }`, ``},
		{`func _() error { errs := go for range 3 { return storeErr() }; _ = errs; return nil }`, ``},
		{`func low() Level { return 0 }; func _() error { low()?; return nil }`, `1:49: cannot use ? on a call whose last result is not error: low() (value of int type Level)`},
		{`func timed() Timed { return nil }; func _() error { timed()?; return nil }`, `1:53: cannot use ? on a call whose last result is not error: timed() (value of interface type Timed)`},
		{`func ptr() *StoreError { return nil }; func _() error { ptr()?; return nil }`, `1:57: cannot use ? on a call whose last result is not error: ptr() (value of type *StoreError)`},
	} {
		_, errs := checkRaise(t, "\n//line f:1:1\n"+test.decl)
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

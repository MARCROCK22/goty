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
		{`_ = storeErr2() ?? 1`, ``, `int`},
		{`_ = storeErr2() ?? StoreError.Closed? "a"`, `StoreError.Closed? "a"`, `int`},
		{`_ = storeErr2() ?? storeErr2() ?? panic("")`, ``, `int int`},
		{`_ = getUser() ?? b`, ``, `*User`},
		{`_ = getUser()?.Name ?? "a"`, `!`, `!`},
		{`_ = (getUser() ?? b).Name`, ``, `*User`},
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
		{`func _() StoreError { StoreError.Closed? }`, ``},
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
		{`func _() StoreError { storeErr()?; return nil }`, ``},
		{`func _() error { _ = storeErr()?; return nil }`, `1:22: storeErr()? (no value) used as value`},
		{`func _() error { _ = storeErr2()? ?? 1; return nil }`, `1:22: the left of ?? is never missing: storeErr2()? (value of type int) (the ? returns the error: without it, there is the right of ?? for an error)`},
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

// TestEnumResult tests the "?" in a function whose last result is an enum of errors: it returns only
// those of that enum, or what the function after it says.
func TestEnumResult(t *testing.T) {
	const (
		only   = `: the function returns a value of type StoreError, and not any error (to say which one, write a function after the ?: err => ...)`
		text   = `cannot use a string as the context of ?: it makes another error, and the function returns a value of type StoreError (to say which one, write a function: err => ...)`
		result = `, is not of type StoreError, as the last one of the function`
		other  = ` as the context of ?: it is not a function that gives a value of type StoreError for the error, as in err => ...`
	)
	for _, test := range []struct{ code, want string }{
		{`storeErr()?; storeErr2()?; se?; StoreError(se)?; (se)?`, ``},
		{`_ = storeErr2()? + 1; _ = getUser()?.Name`, ``},
		{`if c { StoreError.Closed? }; if c { StoreError.NotFound("a", 1)? }; if c { Alias.Closed? }`, ``},
		{`_ = m["a"] ?? StoreError.Closed?; _ = if c { 1 } else { StoreError.Closed? }`, ``},
		{`_ = match i { 1 => 2, 2 => storeErr2()?, _ => { storeErr()?; return 1 } }`, ``},
		{`_, _ = go (storeErr2(), storeErr2())?; go (storeErr(), storeErr())?`, ``},
		{`var f func() StoreError = () => { storeErr()?; return nil }; f()?`, ``},
		{`run := () (int, StoreError) => { se?; return 1, nil }; _ = run()?`, ``},

		// A function says which error it is.
		{`failure()? wrap; fail()? wrap; se? wrap; er? wrap; StoreError.Closed? wrap`, ``},
		{`_ = fail2()? err => StoreError.Closed; _ = fail2()? _ => nil`, ``},
		{`_ = fail2()? err => if err is StoreError.Closed { StoreError.Closed } else { wrap(err) }`, ``},
		{`_ = fail2()? if c { wrap } else { err => StoreError.Closed }`, ``},
		{`_ = fail2()? (err error) StoreError => StoreError.Closed`, ``},
		{`_ = fail2()? wrapAny; _ = fail2()? made{}.wrap`, ``},
		{`_, _ = go (fail2(), storeErr2())? wrap`, ``},
		{`_ = go for range 3 { fail2()? "a" }? wrap`, ``},
		{`go for range 3 { storeErr()? }? err => StoreError.Closed`, ``},

		{`fail()?`, `1:1: cannot use ? on fail() (value of interface type error)` + only},
		{`_ = fail2()?`, `1:5: cannot use ? on fail2() (value of type (int, error))` + only},
		{`failure()?`, `1:1: cannot use ? on failure() (value of interface type Failure[int])` + only},
		{`er?`, `1:1: cannot use ? on er (variable of interface type error)` + only},
		{`fi?`, `1:1: cannot use ? on fi (variable of interface type Failure[int])` + only},
		{`error(se)?`, `1:1: cannot use ? on error(se) (value of interface type error)` + only},
		{`_, _ = go (storeErr2(), fail2())?`, `1:8: cannot use ? on go (storeErr2(), fail2()) (value of type (int, StoreError, int, error))` + only},
		{`go for range 3 { storeErr() }?`, `1:1: cannot use ? on go for range 3 {…} (value of interface type error)` + only},
		{`if c { Hand.Right? }`, `1:8: cannot use Hand.Right (value of interface type Hand) as StoreError value in ?: Hand does not implement StoreError (it is not one of its variants)`},
		{`storeErr()? "a"`, `1:13: ` + text},
		{`storeErr()? $"a {i}"`, `1:13: ` + text},
		{`storeErr()? 1`, `1:13: cannot use 1 (untyped int constant)` + other},
		{`storeErr()? nil`, `1:13: cannot use nil` + other},
		{`storeErr()? StoreError.Closed`, `1:13: cannot use StoreError.Closed (value of interface type StoreError) as the context of ?: it is not a function (to return it, write _ => StoreError.Closed)`},
		{`storeErr()? if c { "a" } else { "b" }`, `1:20: ` + text},
		{`storeErr()? if c { se } else { "b" }`, `1:20: cannot use se (variable of interface type StoreError) as the context of ?: it is not a function (to return it, write _ => se)`},
		{`storeErr()? er`, `1:13: cannot use er (variable of interface type error)` + other},
		{`if c { StoreError.Closed? "a" }`, `1:27: ` + text},
		{`storeErr()? any1`, `1:13: cannot use any1 (value of type func(err error) error) as the context of ?: its result, of type error` + result},
		{`storeErr()? (err error) error => err`, `1:13: cannot use (err error) error => err (value of type func(err error) error) as the context of ?: its result, of type error` + result},
		{`storeErr()? err => err`, `1:20: cannot use err (variable of interface type error) as StoreError value in return statement: error does not implement StoreError (it is not one of its variants)`},
		{`storeErr()? if c { nil } else { wrap }`, `1:20: the function after ? cannot be nil: it is called when there is an error`},
		{`_ = m["a"] ?? StoreError.Closed`, `1:5: the sides of ?? have different types: int and StoreError (to return the error, write StoreError.Closed?)`},
		{`_ = storeErr2()? ?? 1`, `1:5: the left of ?? is never missing: storeErr2()? (value of type int) (the ? returns the error: without it, there is the right of ?? for an error)`},
		{`ses?`, `1:1: cannot use ? on ses (variable of type chan StoreError): for the error that comes from it, write (<-ses)?`},
		{`try(() => { return storeErr2()?, StoreError.Closed })`, `1:31: cannot use ? in a lambda the type of whose last result, X, is not known: write those of its results before the =>`},
		{`try(() (int, StoreError) => { return storeErr2()?, nil })`, ``},
		{`_ = m["a"] ?? Hand.Right`, `1:5: the sides of ?? have different types: int and Hand`},
		{`_ = if c { 1 } else { Hand.Right }`, `1:5: the branches of the if expression have different types: untyped int and Hand`},
		{`errdefer print(1)`, `1:1: cannot use errdefer in a function whose last result is not error`},
	} {
		const more = `
var er error
var ses chan StoreError
func try[T any, X error](f func() (T, X)) {}
type made struct{}
func (made) wrap(err error) StoreError { return nil }
func fail() error                      { return nil }
func fail2() (int, error)              { return 0, nil }
func wrap(err error) StoreError        { return nil }
func wrapAny[T any](v T) StoreError    { return nil }
func any1(err error) error             { return err }
`
		_, errs := checkRaise(t, more+"func _() (string, StoreError) {\n//line f:1:1\n"+test.code+"\nreturn \"\", nil\n}")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}

	// The function gives a variant the type arguments of the enum.
	for _, test := range []struct{ decl, want string }{
		{`func _() (int, Failure[string]) { if c { Failure.None? }; Failure.Bad("a")? }`, ``},
		{`func _[T any](v T) (T, Failure[T]) { if c { Failure.Bad(v)? }; Failure.None? }`, ``},
		{`func _() Failure[string] { Failure.Bad(1)? }`, `1:40: cannot use 1 (untyped int constant) as string value in value of Failure.Bad`},
		{`func _(c bool) Failure[string] { (if c { Failure.None } else { nil })?; return nil }`, ``},
		{`func _() Failure[string] { failure()? as2; return nil }; func as2[T any](err error) Failure[T] { return nil }`, ``},
		{`func _(c bool) Failure[int] { fail()? if c { Failure.None } else { Failure.Bad(1) }; return nil }; func fail() error { return nil }`, `1:46: cannot use Failure.None as the context of ?: it is not a function (to return it, write _ => Failure.None)`},
		{`func _() { of(() => { se?; return StoreError.Closed }) }; func of[X interface{ error; comparable }](f func() X) {}`, `1:25: cannot use ? in a lambda the type of whose last result, X, is not known: write those of its results before the =>`},
		{`func _() { by(() => { se?; return StoreError.Closed }) }; func by[X StoreError](f func() X) {}`, `1:25: cannot use ? in a lambda the type of whose last result, X, is not known: write those of its results before the =>`},
		{`func _() { at(() => { se?; return wrong[int]{} }) }; func at[T any](f func() wrong[T]) {}; type wrong[T any] struct{ error }`, `1:25: cannot use ? in a function whose last result is not error`},
		{`func _() Failure[string] { failure()?; return nil }`, `1:28: cannot use ? on failure() (value of interface type Failure[int]): the function returns a value of type Failure[string], and not any error (to say which one, write a function after the ?: err => ...)`},
		{`func _() (a, b int, err Hand) { hand2()?; return 1, 2, nil }`, ``},
		{`func _() Shape { se?; return nil }`, `1:20: cannot use ? in a function whose last result is not error`},
		{`func _() Timed { se?; return nil }`, `1:20: cannot use ? in a function whose last result is not error`},
		{`func _() *StoreError { se?; return nil }`, `1:26: cannot use ? in a function whose last result is not error`},
		{`func _[T StoreError]() (v T) { se?; return }`, `1:34: cannot use ? in a function whose last result is not error`},
	} {
		if _, errs := checkRaise(t, "\n//line f:1:1\n"+test.decl); strings.Join(errs, "; ") != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, strings.Join(errs, "; "), test.want)
		}
	}
}

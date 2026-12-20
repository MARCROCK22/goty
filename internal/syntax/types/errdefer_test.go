package types_test

import (
	"strings"
	"testing"
)

func TestErrdefer(t *testing.T) {
	const where = "cannot use errdefer in a function whose last result is not error"
	for _, test := range []struct{ decl, want string }{
		{`func _() error { errdefer f0(); return nil }`, ``},
		{`func _() (int, error) { for c { errdefer func(i int) { s = "" }(i) }; return 1, nil }`, ``},
		{`func _() (_ int, err error) { { err := 1; _ = err; errdefer print(err) }; return }`, ``},
		{`func _[T any](x T) (T, error) { errdefer println(x); return x, nil }`, ``},
		{`func _() { _ = func() error { errdefer f0(); return nil } }`, ``},
		{`func _() { _ = () (int, error) => { errdefer f0(); return 1, nil } }`, ``},
		{`func _() { var _ func() error = () => { errdefer f0(); return nil } }`, ``},
		{`func _() error { errdefer f1(try1()?); return nil }`, ``},
		{`func _() error { defer func() { recover() }(); errdefer f0(); return nil }`, ``},
		{`func _() error { recover := f0; errdefer recover(); return nil }`, ``},

		{`func _() { errdefer f0() }`, `1:12: ` + where},
		{`func _() (err error, _ int) { errdefer f0(); return }`, `1:31: ` + where},
		{`func _() *MyErr { errdefer f0(); return nil }`, `1:19: ` + where},
		{`func _() error { func() { errdefer f0() }(); return nil }`, `1:27: ` + where},
		{`func _() error { _ = () => { errdefer f0(); return nil }; return nil }`,
			`1:30: cannot use errdefer in a lambda that nothing gives a type: assign it to a variable declared with one; 1:52: cannot infer the type that the lambda returns from nil`},
		{`func _() error { _ = match i { 1 => { errdefer f0(); return 1 }, _ => 2 }; return nil }`,
			`1:39: cannot use errdefer in a block with a value, which never is an error`},
		{`func _() error { _ = match i { 1 => { _ = func() error { errdefer f0(); return nil }; return 1 }, _ => 2 }; return nil }`, ``},

		{`func _() error { errdefer recover(); return nil }`,
			`1:27: errdefer cannot call recover, because a function that panics does not return an error`},
		{`func _() error { errdefer (recover)(); return nil }`,
			`1:27: errdefer cannot call recover, because a function that panics does not return an error`},
		{`func _() error { errdefer len(s); return nil }`, `1:27: errdefer discards result of len(s) (value of type int)`},
		{`func _() error { errdefer int(i); return nil }`, `1:27: errdefer requires function call, not conversion int(i) (value of type int)`},
		{`func _() error { errdefer f1(); return nil }`, "1:30: not enough arguments in call to f1\n\thave ()\n\twant (int)"},
		{`func _() error { errdefer f1("a"); return nil }`, `1:30: cannot use "a" (untyped string constant) as int value in argument to f1`},
		{`func _() error { errdefer nope(); return nil }`, `1:27: undefined: nope`},
		{`func _() error { errdefer func() { return 1 }(); return nil }`, "1:43: too many return values\n\thave (number)\n\twant ()"},
		{`func _() error { errdefer f0() }`, `1:32: missing return`},

		// Before a parenthesis it is the statement, if there is nothing with that name.
		{`func _() error { errdefer (f0)(); errdefer(f1)(1); errdefer (() => f1(1))(); errdefer (try1)()?.a; return nil }`,
			`1:87: expression in errdefer must be function call`},
		{`func _() { errdefer (f0)() }`, `1:12: ` + where},
		{`func _() error { errdefer (f0); return nil }`, `1:27: expression in errdefer must be function call`},
		{`func _() error { errdefer (f0()); return nil }`, `1:27: expression in errdefer must not be parenthesized`},
		{`func _() error { v := 1; errdefer ((v)); return nil }`, `1:35: expression in errdefer must be function call`},
		{`func _() error { errdefer (nope)(); errdefer (nope); return nil }`,
			`1:28: undefined: nope; 1:47: undefined: nope; 1:46: expression in errdefer must be function call`},
		{`func _() { errdefer (f0, f0)() }`, `1:12: undefined: errdefer`},
		{`func _() error { errdefer (f0,)(); errdefer (f0,); return nil }`, `1:18: undefined: errdefer; 1:36: undefined: errdefer`},

		// A statement is only where there can be one.
		{`func _() error { if errdefer (f0)(); c { }; for errdefer (f0); c; { }; return nil }`,
			`1:21: undefined: errdefer; 1:49: undefined: errdefer`},
		{`func _() error { f := func(func()) {}; f(() => errdefer (f0)()); match i { 1 => errdefer (f0)(), _ => f0() }; return nil }`,
			`1:48: undefined: errdefer; 1:81: undefined: errdefer`},
		{`func errdefer(func()) func() { return nil }; func _() { errdefer (f0)(); errdefer (f0); errdefer(() => {})() }`, ``},
		{`func _() { errdefer (f0)() }; func errdefer(func()) {}`, `1:12: errdefer(f0) (no value) used as value or type`},
		{`func _() { errdefer (f0)(); errdefer := (f func()) => f0; errdefer (f0)() }`, `1:12: ` + where},
		{`func _(errdefer func(func()) func()) { errdefer (f0)(); { errdefer (f0)() } }`, ``},
	} {
		_, errs := checkGotyDecl(t, "func f0() {}\nfunc f1(int) {}\n//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

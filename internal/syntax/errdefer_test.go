package syntax_test

import "testing"

func TestParseErrdefer(t *testing.T) {
	for _, tt := range []struct {
		src string // an expression
		err string // "" if it is valid
	}{
		{src: `func() { errdefer f.Close() }`},
		{src: `func() { errdefer f(); g() }`},
		{src: `func() { errdefer func() { errdefer g() }() }`},
		{src: `func() { errdefer func(a int) { }(1); errdefer func() error { return nil }() }`},
		{src: `func() { if c { errdefer f() } else { errdefer a.b[1].c(x, y...) } }`},
		{src: `func() { switch { case c: errdefer f(); default: errdefer f() } }`},
		{src: `func() { l: errdefer f() }`},
		{src: `func() { errdefer map[string]func(){}["a"]() }`},
		{src: `func() { errdefer struct{ f func() }{}.f() }`},
		{src: `func() { errdefer f?.Close(); errdefer f(g()?, if c { 1 } else { 2 }) }`},
		{src: `func() { errdefer(f)(); errdefer (func() {})(); errdefer (() => f())(); errdefer(*p).a[1].(T)[b, c].d[1:2].e(f) }`},
		{src: `func() { errdefer (p)?.a()?.b(); l: errdefer(f)(a, b); errdefer[]func(){f}[0]() }`},
		{src: `func() { errdefer (match x { _ => f })() }`},
		{src: `func() { errdefer /* a */ f() /* b */ }`},
		{src: `() => { errdefer f(); return nil }`},
		{src: `func() { errdefer isa() }`},

		// Line 1 is before the expression.
		{src: `func() { errdefer f }`, err: "2:20: expression in errdefer must be function call"},
		{src: `func() { errdefer func() { } }`, err: "2:29: expression in errdefer must be function call"},
		{src: `func() { errdefer 1 }`, err: "2:20: expression in errdefer must be function call"},
		{src: `func() { errdefer f()? }`, err: "2:23: expression in errdefer must be function call"},
		{src: `func() { errdefer f() g() }`, err: "2:23: expected ';', found g"},
		{src: `func() { errdefer (f) }`, err: "2:19: expression in errdefer must not be parenthesized"},
		{src: `func() { errdefer (f()) }`, err: "2:19: expression in errdefer must not be parenthesized"},
		{src: `func() { errdefer(f).a }`, err: "2:23: expression in errdefer must be function call"},
		{src: `func() { if errdefer f(); c { } }`, err: "2:13: errdefer is a keyword of goty, so it cannot be a name"},
	} {
		checkParse(t, tt.src, tt.err, true)
	}
}

func TestFormatErrdefer(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"errdefer f.Close()", ""},
		{"errdefer   f.Close( )", "errdefer f.Close()"},
		{"errdefer func() {\n\tf.Close()\n\tos.Remove(path)\n}()", ""},
		{"if c { errdefer f() }", "if c {\n\terrdefer f()\n}"},
		{"errdefer /* a */ f() // b", ""},
		{"// a\nerrdefer f(a,\n\tb) // b", ""},
		{"errdefer(f)()", "errdefer (f)()"},
		{"errdefer(() => {})()", "errdefer (() => {})()"},
		{"errdefer(*f).Close()", "errdefer (*f).Close()"},
		{"errdefer  ( f )( a,b )", "errdefer (f)(a, b)"},
		{"errdefer (() => { f() })()", "errdefer (() => { f() })()"},
		{"errdefer (*p).Close()", ""},
		{"defer f()\nerrdefer g()", ""},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

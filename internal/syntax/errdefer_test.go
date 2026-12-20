package syntax_test

import "testing"

func TestParseErrdefer(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		err  string // "" if it is valid
		isGo bool   // it has no syntax of goty, even if it seems so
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
		{src: `func() { errdefer errdefer(errdefer) }`},
		{src: `func() { errdefer /* a */ f() /* b */ }`},
		{src: `() => { errdefer f(); return nil }`},
		{src: `func() { errdefer is() }`},

		// "errdefer" is a name in Go.
		{src: `func() { errdefer := 1; errdefer++; errdefer.x = errdefer(errdefer); goto errdefer; errdefer: for { break errdefer } }`, isGo: true},
		{src: "func() { errdefer\nf() }", isGo: true},
		{src: `func() { errdefer(f)(); errdefer (func() {})(); errdefer[0](); errdefer *x; errdefer <- x; errdefer, x = 1, 2 }`, isGo: true},
		{src: `func() { var errdefer func(); type errdefer int; const errdefer = 1 }`, isGo: true},
		{src: `func(errdefer int, x errdefer) errdefer { return errdefer }`, isGo: true},

		// Line 1 is before the expression.
		{src: `func() { errdefer f }`, err: "2:20: expression in errdefer must be function call"},
		{src: `func() { errdefer func() { } }`, err: "2:29: expression in errdefer must be function call"},
		{src: `func() { errdefer 1 }`, err: "2:20: expression in errdefer must be function call"},
		{src: `func() { errdefer f()? }`, err: "2:23: expression in errdefer must be function call"},
		{src: `func() { errdefer f() g() }`, err: "2:23: expected ';', found g"},
		{src: `func() { if errdefer f(); c { } }`, err: "2:22: expected ';', found f", isGo: true},
	} {
		checkParse(t, tt.src, tt.err, !tt.isGo)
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
		{"errdefer(f)()", ""}, // it seems a call, and only the names in scope tell
		{"errdefer  ( f )( a,b )", "errdefer (f)(a, b)"},
		{"errdefer (() => { f() })()", "errdefer (() => { f() })()"},
		{"errdefer (*p).Close()", ""},
		{"errdefer ( f )", "errdefer(f)"},
		{"defer f()\nerrdefer g()", ""},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

package syntax_test

import "testing"

func TestParseGoCalls(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		err  string // "" if it is valid
		isGo bool   // it has nothing of goty
	}{
		{src: `go (f(), g())`},
		{src: `go (f(), g(), a.b(1, 2),)?`},
		{src: `go (f(), g())? "context"`},
		{src: `(go (f(), g())?)`},
		{src: `h(go (f(), g())?)`},
		{src: `1 + go (f(), g())`},
		{src: `go(f(), g())`},
		{src: "go (\n\tf(), // a\n\tg(),\n)"},
		{src: `func() { go (f(), g()) }`},
		{src: `func() { go (f(), g())?; a, b := go (f(), g())?; a, b = go (f(), g()) }`},
		{src: `func() { l: go (f(), g()) }`},
		{src: `func() (int, int) { return go (f(), g()) }`},
		{src: `func() { switch { case c: go (f(), g()); default: go (f(), g())? } }`},
		{src: `go (f(), g()).a[1](2)?.b`},
		{src: `() => go (f(), g())`},
		{src: `func() { match x { 1 => go (f)(1, 2), _ => 1 } }`, err: "2:25: a statement in an arm of match must be in {}"},
		{src: `() => go (f(), g())?`},
		{src: `match x { 1 => go (f(), g())?, _ => 1 }`},
		{src: `func() { match x { 1 => go (f(), g()), _ => { go (f)(1, 2) } } }`},
		{src: `go (func(a, b int) {}(1, 2), (x => x)(1), (f)(), a[1].b())`},
		{src: `match go (f(), g()) { 1 => 2, _ => 3 }`},
		{src: `1 in go (f(), g())`},
		{src: `func() { assert go (f(), g()); errdefer go (f(), g())(); f()? go (f(), g()) }`},
		{src: `go ((f()), (g()))?`},
		{src: `go (go (f(), g()), h())`}, // the type checker says that it is not a call

		// As in Go.
		{src: `func() { go f(1, 2); go (f)(1, 2); go (func(a, b int) {})(1, 2); go (a[b, c])(1, 2) }`, isGo: true},
		{src: `func() { go (T{a, b}).f(); go (func() { a, b := 1, 2 })() }`, isGo: true},

		// Line 1 is before the expression.
		{src: `go (f())`, err: "2:1: go (...) is for several calls at the same time: there have to be two at least"},
		{src: `go ()`, err: "2:1: go (...) is for several calls at the same time: there have to be two at least"},
		{src: `h(go (f())?)`, err: "2:3: go (...) is for several calls at the same time: there have to be two at least"},
		{src: `func() { go (f(),) }`, err: "2:10: go (...) is for several calls at the same time: there have to be two at least"},
		{src: `func() { go (f()) }`, err: "2:13: expression in go must not be parenthesized", isGo: true},
		{src: `func() { go (f) }`, err: "2:13: expression in go must not be parenthesized", isGo: true},
		{src: `func() { go () }`, err: "2:14: expected operand, found ')'", isGo: true},
		{src: `h(go f())`, err: "2:3: expected operand, found 'go'", isGo: true},
		{src: `go (f(), g()`, err: "2:13: missing ',' before newline in calls of go"},
		{src: `go (f() g())`, err: "2:9: missing ',' in calls of go"},
		{src: `func() { go f(), g() }`, err: "2:16: expected ';', found ','", isGo: true},
	} {
		checkParse(t, tt.src, tt.err, !tt.isGo)
	}
}

func TestFormatGoCalls(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"go (f(), g())", ""},
		{"go(f(),g( ))", "go (f(), g())"},
		{"go   (f(), g())  ?", "go (f(), g())?"},
		{"go (f(), g(),)", "go (f(), g())"},
		{"go (f(1,2), g(1+2))?   $\"a {b}\"", "go (f(1, 2), g(1+2))? $\"a {b}\""},
		{"a, b := go (f(), g())?", ""},
		{"a, b := go (\n\tf(), // the first\n\tg(1),\n)?", ""},
		{"a, b := go (\n    f(),\n    g(1))", "a, b := go (\n\tf(),\n\tg(1))"},
		{"return go (f(), g())", ""},
		{"_ = h(go (f(), g()))", ""},
		{"_ = 1+go (f(), g())", "_ = 1 + go (f(), g())"},
		{"go /* a */ (f() /* b */, g()) // c", ""},
		{"go (f)(1, 2)", ""},
		{"go(f)(1, 2)", "go (f)(1, 2)"},
		{"go (func() {\n\tf()\n}(), g())", ""},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

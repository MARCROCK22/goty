package syntax_test

import "testing"

func TestParseGoFor(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		err  string // "" if it is valid
		isGo bool   // it has nothing of goty
	}{
		{src: `go for _, x := range list { f(x) }`},
		{src: `go for i, x := range list { f(i, x) }?`},
		{src: `go for i := range 10 { i * i }`},
		{src: `go for range 10 { f() }? "context"`},
		{src: `go(8) for _, x := range list { f(x) }? $"{len(list)} of them"`},
		{src: `go (n+1) for x := range ch { return x }`},
		{src: "go(\n\t8,\n) for x := range ch { return x }", err: "3:3: expected ')' after the limit of go for, found ','"},
		{src: "go(8) for i, x := range list {\n\ty := f(x)?\n\tif y == nil { continue }\n\tg(i, y)?\n}?"},
		{src: `go for _, x := range list {}`},
		{src: `go for _, x := range list { match x { 1 => 2, _ => 3 } }`},
		{src: `go for _, x := range list { go for _, y := range x { f(y) } }`},
		{src: `(go for _, x := range list { x })[1:]`},
		{src: `len(go for _, x := range list { x })`},
		{src: `go for _, x := range list { x }[1:]`},
		{src: `go for _, x := range (T{1, 2}) { x }`},
		{src: `go for _, x := range f(T{1, 2}) { T{x} }`},
		{src: `() => go for _, x := range list { f(x) }`},
		{src: `match x { 1 => go for range 2 { f() }, _ => nil }`},
		{src: `if c { go for range 2 { f() } } else { nil }`},
		{src: `$"{go for range 2 { f() }}"`},
		{src: `func() { go for _, x := range list { f(x) } }`},
		{src: `func() { go(2) for _, x := range list { f(x) }?; g() }`},
		{src: `func() { a, err := go for _, x := range list { f(x) }; a = go (1) for _, x := range list { f(x) } }`},
		{src: `func() { l: go for _, x := range list { f(x) } }`},
		{src: `func() { if a := go for range 2 { f() }; len(a) > 0 { g() } }`},
		{src: `func() { if len(go for range 2 { f() }) > 0 { g() } }`},
		{src: `func() { for _, x := range go for range 2 { f() } { g(x) } }`},
		{src: `func() { defer f(); go for range 2 { f() }; go func() {}() }`},
		{src: `func() { go for _, x := range list { use f := open(x)?; read(f)? }? }`},

		// Line 1 is before the expression.
		{src: `go for { f() }`, err: "2:4: go for is only for a loop with range: go for i, x := range list { … }"},
		{src: `go for i := 0; i < 10; i++ { f(i) }`, err: "2:4: go for is only for a loop with range: go for i, x := range list { … }"},
		{src: `go(2) for x > 0 { f(i) }`, err: "2:7: go for is only for a loop with range: go for i, x := range list { … }"},
		{src: `go for _, x = range list { f(x) }`, err: "2:13: each element of go for has its own variables: declare them with :="},
		{src: `go for a, b, c := range list { f(x) }`, err: "2:14: expected at most 2 variables"},
		{src: `go for x in list { f(x) }`, err: "2:10: expected range clause (to loop over values, use go for _, x := range)"},
		{src: `go () for _, x := range list { f(x) }`, err: "2:5: missing limit in go () for: how many elements can run at the same time"},
		{src: `go (1, 2) for _, x := range list { f(x) }`, err: "2:6: expected ')' after the limit of go for, found ','"},
		{src: `go for _, x := range list f(x)`, err: "2:27: expected '{' after the range of go for, found f"},
		{src: "func() {\n\tgo\n\tfor _, x := range list { f(x) }\n}", err: "4:2: expected operand, found 'for'", isGo: true},
		{src: `h(go(2))`, err: "2:3: go (...) is for several calls at the same time: there have to be two at least"},
	} {
		checkParse(t, tt.src, tt.err, !tt.isGo)
	}
}

func TestFormatGoFor(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"a := go for _, x := range list { f(x) }", ""},
		{"a := go   for _,x:=range list{f(x)}  ?", "a := go for _, x := range list { f(x) }?"},
		{"go (8) for i := range 10 {f(i,1+2)}?  \"context\"", "go(8) for i := range 10 { f(i, 1+2) }? \"context\""},
		{"go( (n) ) for range 10 {f()}", "go(n) for range 10 { f() }"},
		{"go for range (list) {f()}", "go for range list { f() }"},
		{"go for range (T{1}) {f()}", "go for range (T{1}) { f() }"},
		{"go for _, x := range list {}", ""},
		{"go for _, x := range list {\n\tf(x)\n}?", ""},
		{"go for _, x := range list { f(x)\n}?", "go for _, x := range list {\n\tf(x)\n}?"},
		{"go for _, x := range list {\n  y := f(x)?\n\n  return y\n}?", "go for _, x := range list {\n\ty := f(x)?\n\n\treturn y\n}?"},
		{"go for _, x := range list { y := f(x)?; return y }?", ""},
		{"go for _, x := range list { y := f(x)?; if y { continue }; g(y) }?", "go for _, x := range list {\n\ty := f(x)?\n\tif y {\n\t\tcontinue\n\t}\n\tg(y)\n}?"},
		{"return h(go for _, x := range list { f(x) }, 1)", ""},
		{"a := []T{\n\tgo for range 2 { f() },\n\tgo for range 20 { f() },\n}", ""},
		{"go /* a */ for /* b */ _, x := range list { // c\n\t// d\n\tf(x) // e\n\t// f\n} // g", ""},
		{"go for _, x := range list {\n\t// nothing yet\n}", ""},
		{"if a := go for range 2 { f() }; len(a) > 0 {\n\tg()\n}", ""},
		{"if (go for range 2 { f() }) != nil {\n\tg()\n}", ""},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

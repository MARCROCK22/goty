package syntax_test

import "testing"

func TestParseUse(t *testing.T) {
	const (
		declares = "use declares a variable: use f := os.Open(path)?"
		one      = "use declares only one variable: use f := os.Open(path)?"
		name     = "use is a keyword of goty, so it cannot be a name"
	)
	for _, tt := range []struct {
		src string // the body of a function
		err string // "" if it is valid
	}{
		{src: "use f := os.Open(a)?"},
		{src: "use f := os.Open(a)? $\"opening {a}\"; f.x()"},
		{src: "use f := T{a: 1}"},
		{src: "use f := if a { b } else { c }"},
		{src: "use f := match a { 1 => b, _ => { use g := c; return g } }"},
		{src: "use /* a */ f /* b */ := g // c"},
		{src: "for { use f := g }"},
		{src: "switch a { case 1: use f := g; case 2: use h := g }"},
		{src: "l: use f := g"},
		{src: "g(() => { use f := g })"},
		{src: "use _ := f()"}, // the type checker says that it is no variable

		{src: "use f", err: "3:5: " + declares},
		{src: "use f = g", err: "3:5: " + declares},
		{src: "use f()", err: "3:5: " + declares},
		{src: "use f.g := h"}, // as Go, the type checker says that it is no name
		{src: "use f, g := h()", err: "3:5: " + one},
		{src: "use f, g := h, i", err: "3:5: " + one},
		{src: "use f := g, h", err: ""}, // the type checker counts them
		{src: "use f := range g", err: "3:10: expected operand, found 'range'"},
		{src: "use match := g", err: "3:5: match is a keyword of goty, so it cannot be a name"},
		{src: "use\n\tf := g", err: "3:4: expected a variable after use: use f := os.Open(path)?"},
		{src: "use", err: "3:4: expected a variable after use: use f := os.Open(path)?"},
		{src: "use := 1", err: "3:1: " + name},
		{src: "use(f)", err: "3:1: " + name},
		{src: "use.f()", err: "3:1: " + name},
		{src: "use++", err: "3:1: " + name},
		{src: "use in f", err: "3:1: " + name},
		{src: "a = use f", err: "3:5: " + name},
		{src: "if use f := g; f { }", err: "3:4: " + name},
		{src: "match a { 1 => use f := g, _ => b }", err: "3:16: a statement in an arm of match must be in {}"},
	} {
		checkParse(t, "func() {\n"+tt.src+"\n}", tt.err, true)
	}
}

func TestFormatUse(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"use f := g", ""},
		{"use   f:=g( a )?", "use f := g(a)?"},
		{"use f := os.Open(a)? $\"opening {a}\" // b", ""},
		{"use /* a */ f := g", ""},
		{"for {\n\tuse f := g\n\tf.x()\n}", ""},
		{"use f := g // a\nuse long := h // b", "use f := g    // a\nuse long := h // b"},
		{"use f := T{\n\ta: 1,\n}", ""},
		{"use f := func() {\n\tg()\n}", ""},
		{"if a { use f := g }", "if a {\n\tuse f := g\n}"},
		{"l:\n   use f := g", "l:\nuse f := g"},
		{"x := match a { 1 => { use f:=g; return f }, _ => b }", "x := match a { 1 => { use f := g; return f }, _ => b }"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

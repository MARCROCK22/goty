package syntax_test

import "testing"

func TestParseAssert(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		err  string // "" if it is valid
		isGo bool   // it has no syntax of goty, even if it seems so
	}{
		{src: `func() { assert a == b }`},
		{src: `func() { assert a; assert a(1), "text"; assert !a && b }`},
		{src: `func() { assert a == b, $"text {c}" }`},
		{src: `func() { assert 1 == a; assert "a" < b; assert 'a' != c; assert 1.5 > d; assert $"{a}" == "1" }`},
		{src: `func() { assert func() bool { return true }() }`},
		{src: `func() { assert []int{1}[0] == a; assert []rune(s)[0] == 'a' }`},
		{src: `func() { assert T{1} == a; assert struct{ a int }{1} == a; assert map[int]bool{1: true}[1] }`},
		{src: `func() { assert if a { b } else { c } == 1; assert match a { 1 => true, _ => b } }`},
		{src: `func() { assert a is Circle(r) && r > 1; assert is; assert is == 1; assert assert; assert assert == 1 }`},
		{src: `func() { switch { case c: assert a; default: assert b } }`},
		{src: `func() { l: assert a }`},
		{src: `func() { if c { assert a } }`},
		{src: "func() { assert a ==\n\tb,\n\t\"text\" }"},
		{src: `(t) => { assert a }`},

		// For Go's parser these are expressions, but for its compiler they cannot be
		// alone.
		{src: `func() { assert *p == 1; assert *p.q; assert *p * 2 > 3, "text" }`},
		{src: `func() { assert -a == 1; assert -a * b == 1; assert +a - b == 1; assert ^a & b == 0; assert &a == p }`},
		{src: `func() { assert (a || b) && c; assert (a).b == c; assert (a)[1] == c; assert (a)(1) != nil; assert (a), "text" }`},
		{src: `func() { assert (a).b()?.c ?? d; assert *p is Circle(r); assert (a) is Empty }`},
		{src: `func() { assert *p == 1 }`},
		{src: `func() { assert (a).b; assert (a)[1]; assert (a).(bool), "text" }`},
		{src: `func() { assert [2]int{1, 2} == a; assert [...]int{1} == a; assert [n]T{}[0] }`},

		// "assert" is a name in Go.
		{src: `func() { assert := 1; assert++; assert.Equal(t, a, b); assert(a); assert(a || b); assert(a).b(); goto assert; assert: for { break assert } }`, isGo: true},
		{src: "func() { assert\nf() }", isGo: true},
		{src: `func() { assert[0](); assert[a].b(); assert[[]int](a); assert <- a; assert <- a == b; assert, x = 1, 2; *assert = 1; assert = assert * 2 }`, isGo: true},
		{src: `func() { x := assert * 2; _ = assert(a) && b; f(assert & 1); if assert(a) && b { } }`, isGo: true},
		{src: `func() { var assert func(); type assert int; const assert = 1 }`, isGo: true},
		{src: `func() { assert == 1; assert.a * b; assert(a, b) && c; assert(a...) && c }`, isGo: true},

		// Line 1 is before the expression.
		{src: `func() { assert a b }`, err: "2:19: expected ';', found b"},
		{src: `func() { assert a, }`, err: "2:20: expected operand, found '}'"},
		{src: `func() { assert !}`, err: "2:18: expected operand, found '}'"},
		{src: `func() { assert a, b, c }`, err: "2:21: expected ';', found ','"},
		{src: `func() { assert *p == 1, "a", "b" }`, err: "2:10: expected 1 expression", isGo: true},
		{src: `func() { assert x := 1 }`, err: "2:19: expected ';', found ':='"},
		{src: `func() { if assert a; b { } }`, err: "2:20: expected ';', found a", isGo: true},
	} {
		checkParse(t, tt.src, tt.err, !tt.isGo)
	}
}

func TestFormatAssert(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"assert a == b", ""},
		{"assert   a==b&&c , \"text\"", "assert a == b && c, \"text\""},
		{"assert a == b, $\"case {i}\" // b", ""},
		{"assert *p == 1", ""},
		{"assert * p == 1", "assert *p == 1"},
		{"assert -a*b == 1", ""},
		{"assert (a||b)&&c", "assert (a || b) && c"},
		{"assert (a) == b", ""},
		{"assert (a || b), \"text\"", ""},
		{"assert a && // why\n\tb", ""},
		{"assert a,\n\"text\"", "assert a,\n\t\"text\""},
		{"assert slices.Equal(a, []int{\n\t1,\n\t2,\n})", ""},
		{"if c { assert a }", "if c {\n\tassert a\n}"},
		{"assert /* a */ a /* b */ == b // c", ""},
		{"assert(a)", ""},
		{"assert a is Circle( r )&&r>1", "assert a is Circle(r) && r > 1"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

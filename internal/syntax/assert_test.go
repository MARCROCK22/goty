package syntax_test

import "testing"

func TestParseAssert(t *testing.T) {
	for _, tt := range []struct {
		src string // an expression
		err string // "" if it is valid
	}{
		{src: `func() { assert a == b }`},
		{src: `func() { assert a; assert a(1), "text"; assert !a && b }`},
		{src: `func() { assert a == b, $"text {c}" }`},
		{src: `func() { assert 1 == a; assert "a" < b; assert 'a' != c; assert 1.5 > d; assert $"{a}" == "1" }`},
		{src: `func() { assert func() bool { return true }() }`},
		{src: `func() { assert []int{1}[0] == a; assert []rune(s)[0] == 'a' }`},
		{src: `func() { assert T{1} == a; assert struct{ a int }{1} == a; assert map[int]bool{1: true}[1] }`},
		{src: `func() { assert if a { b } else { c } == 1; assert match a { 1 => true, _ => b } }`},
		{src: `func() { assert a is Circle(r) && r > 1; assert a in b }`},
		{src: `func() { switch { case c: assert a; default: assert b } }`},
		{src: `func() { l: assert a }`},
		{src: `func() { if c { assert a } }`},
		{src: "func() { assert a ==\n\tb,\n\t\"text\" }"},
		{src: `(t) => { assert a }`},

		// In Go, these are expressions with something called assert.
		{src: `func() { assert *p == 1; assert *p.q; assert *p * 2 > 3, "text" }`},
		{src: `func() { assert -a == 1; assert -a * b == 1; assert +a - b == 1; assert ^a & b == 0; assert &a == p }`},
		{src: `func() { assert (a || b) && c; assert (a).b == c; assert (a)[1] == c; assert (a)(1) != nil; assert (a), "text" }`},
		{src: `func() { assert (a).b()?.c ?? d; assert *p is Circle(r); assert (a) is Empty }`},
		{src: `func() { assert *p == 1 }`},
		{src: `func() { assert (a).b; assert (a)[1]; assert (a).(bool), "text" }`},
		{src: `func() { assert(a); assert(a || b); assert(a).b(); assert (a); assert(a).b?.c(); assert(a)()? }`},
		{src: `func() { assert <-a; assert <-a == b; assert[]int{1}[0] == a }`},
		{src: `func() { assert [2]int{1, 2} == a; assert [...]int{1} == a; assert [n]T{}[0] }`},

		// Line 1 is before the expression.
		{src: `func() { assert a b }`, err: "2:19: expected ';', found b"},
		{src: `func() { assert a, }`, err: "2:20: expected operand, found '}'"},
		{src: `func() { assert !}`, err: "2:18: expected operand, found '}'"},
		{src: `func() { assert a, b, c }`, err: "2:21: expected ';', found ','"},
		{src: `func() { assert *p == 1, "a", "b" }`, err: "2:29: expected ';', found ','"},
		{src: `func() { assert x := 1 }`, err: "2:19: expected ';', found ':='"},
		{src: `func() { if assert a; b { } }`, err: "2:13: assert is a keyword of goty, so it cannot be a name"},
	} {
		checkParse(t, tt.src, tt.err, true)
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
		{"assert(a)", "assert (a)"},
		{"assert(a+b==c)", "assert (a+b == c)"},
		{"assert(a).b( )", "assert (a).b()"},
		{"assert(a)&&b", "assert (a) && b"},
		{"assert!a", "assert !a"},
		{"assert*p==1", "assert *p == 1"},
		{"assert[2]int{}==a", "assert [2]int{} == a"},
		{"assert  ( a==b )", "assert (a == b)"},
		{"assert (a).b( ).c", "assert (a).b().c"},
		{"assert (a).b( )", "assert (a).b()"},
		{"assert a is Circle( r )&&r>1", "assert a is Circle(r) && r > 1"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

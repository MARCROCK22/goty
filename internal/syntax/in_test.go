package syntax_test

import (
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
)

func TestParseIn(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		err  string // "" if it is valid
		isGo bool   // it has no syntax of goty, even if it seems so
	}{
		{src: `x in m && y in a.b || !(z in f(1))`},
		{src: `x + 1 in xs[1:]`},
		{src: `(x in xs) == false`},
		{src: `x in (xs)`},
		{src: `x in *p`},
		{src: `x in &a`},
		{src: `x in map[string]bool{"a": true}`},
		{src: `x in []int{1, 2}`},
		{src: `x in []int{1, 2, 3,}`},
		{src: "x in []int{\n\t1,\n\t2,\n}"},
		{src: `x in [3]int{1, 2, 3}`},
		{src: `x in [n][2]int{}`},
		{src: `x in [...]string{"a"}`},
		{src: `x in []*T{p}`},
		{src: `x in []func(){nil}`},
		{src: `x in []map[int]int{}`},
		{src: `x in []struct{}{}`},
		{src: `x in []any{T{1}, []int{2}[0], (a), -b, m["a"], f(1, 2)}`},
		{src: `x in [][2]int{{1, 2}, {3, 4}}`},
		{src: `x in "abc"`},
		{src: `x in []int{a} in []bool{true}`},
		{src: `x in []int{a} is True`},
		{src: `x in if a { xs } else { ys }`},
		{src: `x in match a { 1 => xs, _ => ys }`},
		{src: `x in []any{if a { 1 } else { 2 }, match b { _ => 3 }, y => y}`},
		{src: `if x in []int{1, 2} { 1 } else if x in xs { 2 } else { 3 }`},
		{src: `match x in []int{1, 2} { true => 1; false => 2 }`},
		{src: `match x { n if n in []int{1, 2} && n > y => 1, _ => 2 }`},
		{src: `func() { if x in []int{1, 2} { }; if x in xs { }; if y := f(); y in m { }; for x in xs { }; switch { case x in []int{a}: } }`},
		{src: `func() { if x in []T{{1}, {2}} { } }`},
		{src: `(x => x in []int{1, 2})(o)`},
		{src: `a?.b in []int{1, 2} && m["a"] ?? b in xs`},
		{src: `func() { return x in xs }`},
		{src: `f()? in []int{1, 2} || g()? in xs || h()? in map[int]bool{} || i()? in "abc"`},
		{src: `func() { if f()? in []int{1} { }; x := f()? in(xs); x = f()? "a" in xs; x = f()? in *p; x = f()? in <-c }`},
		{src: `func() { _ = f()? in if a { xs } else { ys }; _ = f()? in func() []int { return xs }() }`},
		{src: `x in(xs) && x in*p && x in&a && x in<-c && x in"abc"`},
		{src: `[]bool{x in xs, y in []int{1}}`},
		{src: `x in /* a */ []int{ /* b */ 1 /* c */, 2 /* d */ } /* e */ && c`},
		{src: `func() { type A [n + f(x in xs, [1]bool{y in []int{1}})]int; type B [f(m in xs) + n]int }`},
		{src: `func() { assert x in xs; assert *p in []int{1, 2}; assert (a) in xs, "text"; assert -a in []int{1} }`},

		// Line 1 is before the expression.
		{src: `x in`, err: "2:5: expected map, slice or array after in, found newline"},
		{src: `(x in )`, err: "2:7: expected map, slice or array after in, found ')'"},
		{src: `x in == 1`, err: "2:6: expected map, slice or array after in, found '=='"},
		{src: "x in\n[]int{1}"},
		{src: "x in // why\n\n// what\nm && y in\nf(1)"},
		{src: "x in\nmatch y { 1 => a, _ => b }"},
		{src: "f(x in\ny, if c := d; c > 1 { e } else { g }, h in\nk)"},
		{src: "func() { x := y in\nreturn }", err: "2:19: expected map, slice or array after in, found newline"},
		{src: "func() { x := y in\nz := 1 }", err: "2:19: expected map, slice or array after in, found newline"},
		{src: "func() { x := y in\nm[a].b, c += 1 }", err: "2:19: expected map, slice or array after in, found newline"},
		{src: "func() { x := y in\nn++ }", err: "2:19: expected map, slice or array after in, found newline"},
		{src: "match a { b => c in\nd => e }", err: "2:20: expected map, slice or array after in, found newline"},
		{src: "match a { b if c in\nd => e }"},
		{src: "match a { b if (c in\nd) && e in\nf => g }"},
		{src: "match a { b if c in\nd => e++; _ if f in\ng => h = 1 }"},
		{src: "match a { b => c = d in\ne }"},
		{src: "match a { b => c = d in\ne => f }", err: "2:24: expected map, slice or array after in, found newline"},
		{src: "f(a in\nb, c => d, e in\nm)"},
		{src: "func() { switch { case x in\nm: y = 1 }; for x in\nm { y = 1 }; if x in\nf(func() { a = 1 }); b { } }"},
		{src: "func() { x := y in\nis }", err: "2:19: expected map, slice or array after in, found newline"},
		{src: "x in\n[1, 2]", err: "3:1: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: `func() { if x in { } }`, err: "2:18: expected map, slice or array after in, found '{'"},

		// A list is not a value in Go.
		{src: `x in [1]`, err: "2:6: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: `x in [1, 2, 3,] && y`, err: "2:6: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: "x in [\n\t1,\n\t2,\n]", err: "2:6: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: `x in []`, err: "2:6: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: `func() { if x in [] { } }`, err: "2:18: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: "func() {\n\tif x in [1, 2] { }\n\tswitch { case x in [a]: }\n}", err: "3:10: a list after in is not Go: write a slice, as in x in []int{1, 2} (and 1 more errors)"},
		{src: `x in [T{1}, []int{2}[0], (a), -b, m["a"], f(1, 2)] in [true]`, err: "2:6: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: "x in [1, 2\ny := 1", err: "2:6: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: "func() {\n\tx := n in [1,\n\tf(x)\n}", err: "3:12: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: `func() { if x in [1 { } }`, err: "2:18: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: `x in [1 2]`, err: "2:6: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{src: `x in [1, , 2]`, err: "2:6: a list after in is not Go: write a slice, as in x in []int{1, 2}"},

		{src: `func() { for i, x in xs { } }`, err: "2:19: expected range clause (to loop over values, use for i, x := range)"},
		{src: `[1, 2]`, err: "2:3: unexpected comma; expecting ]", isGo: true},
		{src: `x in in`, err: "2:6: in is a keyword of goty, so it cannot be a name"},
	} {
		checkParse(t, tt.src, tt.err, !tt.isGo)
	}
}

// TestInPrecedence checks what the operands of "in" are.
func TestInPrecedence(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"a in b", "(a in b)"},
		{"a && b in []int{c} && d", "((a && (b in []int{c})) && d)"},
		{"a || b in c && d", "(a || ((b in c) && d))"},
		{"a + b in c + d", "((a + b) in (c + d))"},
		{"!a in b", "((!a) in b)"},
		{"a in b == c", "((a in b) == c)"},
		{"a == b in c", "((a == b) in c)"},
		{"a in b in c", "((a in b) in c)"},
		{"a in []int{b} in []bool{c}", "((a in []int{b}) in []bool{c})"},
		{"a ?? b in c ?? d", "((a ?? b) in (c ?? d))"},
		{"a in b is C", "((a in b) is C)"},
		{"a.b(c).d in e.f[1:]", "(a.b(c).d in e.f[1:])"},
		{"a in []bool{b || c, d == e} || f", "((a in []bool{b || c, d == e}) || f)"},
		{"a()? in b && c", "((a()? in b) && c)"},
		{"a in []int{1} && c", "((a in []int{1}) && c)"},
	} {
		x, err := parser.ParseExprFrom(token.NewFileSet(), "", tt.src, 0)
		if err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}
		text := func(n ast.Node) string { return tt.src[n.Pos()-1 : n.End()-1] }
		var show func(e ast.Expr) string
		show = func(e ast.Expr) string {
			switch e := e.(type) {
			case *ast.BinaryExpr:
				return "(" + show(e.X) + " " + e.Op.String() + " " + show(e.Y) + ")"
			case *ast.CoalesceExpr:
				return "(" + show(e.X) + " ?? " + show(e.Y) + ")"
			case *ast.UnaryExpr:
				return "(" + e.Op.String() + show(e.X) + ")"
			case *ast.IsExpr:
				return "(" + show(e.X) + " is " + text(e.Pattern) + ")"
			case *ast.InExpr:
				if got := tt.src[e.In-1:]; !strings.HasPrefix(got, "in ") {
					t.Errorf("%s: the operator is at %q", tt.src, got)
				}
				return "(" + show(e.X) + " in " + show(e.Y) + ")"
			}
			return text(e)
		}
		if got := show(x); got != tt.want {
			t.Errorf("%s: parsed as %s, want %s", tt.src, got, tt.want)
		}
	}
}

// TestFormatIn is like TestFormatIfExpr.
func TestFormatIn(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"x := y in []int{1, 2}", ""},
		{"x:=y   in  []int{ 1,2 , }&&z", "x := y in []int{1, 2} && z"},
		{"x := a +b in xs", "x := a+b in xs"},
		{"x := a in xs[ i+1 : ]", "x := a in xs[i+1:]"},
		{"x := a in []int{b+1, c * 2 + 1}", "x := a in []int{b + 1, c*2 + 1}"},
		{"if x in []int{1, 2} && y > 2 {\n\tf(x)\n}", ""},
		{"if (x in []int{1, 2}) {\n}", "if x in []int{1, 2} {\n}"}, // as any condition
		{"if !( x in xs ) {\n}", "if !(x in xs) {\n}"},
		{"if (x in T{1}) {\n}", ""},
		{"if x in []T{{1}, {2}} {\n}", ""},
		{"if x := f(); x in m {\n}", ""},
		{"x := s /* a */ in /* b */ xs // c", ""},
		{"x := y in []int{\n1, // a\n2,\n}", "x := y in []int{\n\t1, // a\n\t2,\n}"},
		{"x := y in []int{1,\n2}", "x := y in []int{1,\n\t2}"},
		{"if y in []string{\n\t\"a\",\n\t\"b\",\n} {\n\tf()\n}", ""},
		{"x := a &&\n\tb in xs &&\n\tc", ""},
		{"x := if a in xs { 1 } else { 0 }", ""},
		{"x := match n { v if v in []int{1,2} => 1, _ => 2 }", "x := match n { v if v in []int{1, 2} => 1, _ => 2 }"},
		{"f(a in xs, !(b in []int{1}))", ""},
		{"if f()?  in xs {\n}", "if f()? in xs {\n}"},
		{"assert  x  in[]int{1,2}", "assert x in []int{1, 2}"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

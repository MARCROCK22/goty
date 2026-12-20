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
		{src: `x in [1]`},
		{src: `x in [1, 2, 3]`},
		{src: `x in [1, 2, 3,]`},
		{src: "x in [\n\t1,\n\t2,\n]"},
		{src: `x in m && y in a.b || !(z in f(1))`},
		{src: `x + 1 in xs[1:]`},
		{src: `(x in xs) == false`},
		{src: `x in (xs)`},
		{src: `x in *p`},
		{src: `x in &a`},
		{src: `x in map[string]bool{"a": true}`},
		{src: `x in []int{1, 2}`},
		{src: `x in [3]int{1, 2, 3}`},
		{src: `x in [n][2]int{}`},
		{src: `x in [...]string{"a"}`},
		{src: `x in []*T{p}`},
		{src: `x in []func(){nil}`},
		{src: `x in []map[int]int{}`},
		{src: `x in []struct{}{}`},
		{src: `x in [T{1}, []int{2}[0], (a), -b, m["a"], f(1, 2)]`},
		{src: `x in [[2]int{1, 2}, [2]int{3, 4}]`},
		{src: `x in "abc"`},
		{src: `x in [a] in [true]`},
		{src: `x in [a] is True`},
		{src: `x in if a { xs } else { ys }`},
		{src: `x in [if a { 1 } else { 2 }, match b { _ => 3 }, y => y]`},
		{src: `if x in [1, 2] { 1 } else if x in xs { 2 } else { 3 }`},
		{src: `match x in [1, 2] { true => 1; false => 2 }`},
		{src: `match x { n if n in [1, 2] && n > y => 1, _ => 2 }`},
		{src: `func() { if x in [1, 2] { }; if x in xs { }; if y := f(); y in m { }; for x in xs { }; switch { case x in [a]: } }`},
		{src: `func() { if x in [T{1}, T{2}] { } }`},
		{src: `(x => x in [1, 2])(o)`},
		{src: `a?.b in [1, 2] && m["a"] ?? b in xs`},
		{src: `func() { return x in xs }`},
		{src: `f()? in [1, 2] || g()? in xs || h()? in map[int]bool{} || i()? in "abc"`},
		{src: `func() { if f()? in [1] { }; x := f()? in; x = f()? in + "a"; x = f()? in(1); x = f()? "a" in xs }`},
		{src: `func() { _ = f()? in if a { xs } else { ys }; _ = f()? in func() []int { return xs }() }`},
		{src: `func() { in in in; in := in in [in, in] && in }`},
		{src: `match in xs && match in [1, 2] && enum in xs`},
		{src: `func() { if match in xs { }; if match in [1] { }; if match in (xs) { }; if match in *p { } }`},
		{src: `match in (xs) && match in *p && match in &a && match in <-c && match in if a { xs } else { ys }`},
		{src: `match in { 1 => 2, _ => 3 } + match in[0] { 1 => 2, _ => 3 } + match in(0) { _ => 1 } + match in.x { _ => 1 }`},
		{src: `[]bool{x in xs, y in [1]}`},
		{src: `x in /* a */ [ /* b */ 1 /* c */, 2 /* d */ ] /* e */ && c`},
		{src: `func() { type A [n + f(x in xs, [1]bool{y in [1]})]int; type B [f(match in xs) + n]int }`},
		{src: `func() { assert x in xs; assert *p in [1, 2]; assert (a) in xs, "text"; assert in in xs; assert -a in [1] }`},

		// "in" is a name in Go.
		{src: `func() { in := 1; in++; in.x = in(in); goto in; in: for { break in } }`, isGo: true},
		{src: "func() { x = y\nin = 2 }", isGo: true},
		{src: `func(in int, x in, y, z in) (in in) { return in }`, isGo: true},
		{src: `struct{ in int; x in; in.T }{in: 1}.in`, isGo: true},
		{src: `func() { type in interface { in() in }; type T[P in] struct{}; type U[P, Q in, R *in] []P; type V[in in] []in }`, isGo: true},
		{src: `func() { type A [n * in]int; type T[P *in,] []P }`, isGo: true},
		{src: `func() { var x in = y; var x, in in }`, isGo: true},
		{src: `func() { var x in; for in := range in { in <- in } }`, isGo: true},

		// Line 1 is before the expression.
		{src: `x in`, err: "2:5: expected list, map, slice or array after in, found newline"},
		{src: `(x in )`, err: "2:7: expected list, map, slice or array after in, found ')'"},
		{src: `x in == 1`, err: "2:6: expected list, map, slice or array after in, found '=='"},
		{src: `x in []`, err: "2:6: the list after in is empty"},
		{src: `func() { if x in [] { } }`, err: "2:18: the list after in is empty"},
		{src: `x in [1, 2`, err: "2:11: expected ']', found newline"},
		{src: "x in [1,\n+2 + y", err: "2:8: expected ']', found newline"},
		{src: `func() { if x in [1 { } }`, err: "2:21: expected ']', found '{'"},
		{src: "x in [1\n]", err: "2:8: missing ',' before newline in list"},
		{src: `x in [1 2]`, err: "2:9: missing ',' in list"},
		{src: `x in [1, , 2]`, err: "2:10: expected operand, found ','"},
		{src: "x in\n[1]", err: "2:5: expected list, map, slice or array after in, found newline"},
		{src: `func() { if x in { } }`, err: "2:18: expected list, map, slice or array after in, found '{'"},
		{src: `func() { for i, x in xs { } }`, err: "2:19: expected range clause (to loop over values, use for i, x := range)"},
		{src: `[1, 2]`, err: "2:3: unexpected comma; expecting ]", isGo: true},
	} {
		checkParse(t, tt.src, tt.err, !tt.isGo)
	}
}

// TestParseInTypes checks that "in" can be the constraint of a type parameter, as in Go.
func TestParseInTypes(t *testing.T) {
	for _, src := range []string{
		"type in any\ntype T[P in] struct{}\n",
		"type T[P, Q in] struct{}\n",
		"type T[P in, Q any] struct{}\n",
		"type T[P *in, Q any] struct{}\n",
		"type T[P in.C] struct{}\n",
		"type T[P in[int]] struct{}\n",
		"func f[P in](x P) {}\n",
		"type T [n]in\n",
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "", "package p\n\n"+src, parser.SkipObjectResolution)
		if err != nil || f.Goty {
			t.Errorf("%s: goty %t, error %v", src, f.Goty, err)
		}
	}
}

// TestInPrecedence checks what the operands of "in" are.
func TestInPrecedence(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"a in b", "(a in b)"},
		{"a && b in [c] && d", "((a && (b in [c])) && d)"},
		{"a || b in c && d", "(a || ((b in c) && d))"},
		{"a + b in c + d", "((a + b) in (c + d))"},
		{"!a in b", "((!a) in b)"},
		{"a in b == c", "((a in b) == c)"},
		{"a == b in c", "((a == b) in c)"},
		{"a in b in c", "((a in b) in c)"},
		{"a in [b] in [c]", "((a in [b]) in [c])"},
		{"a ?? b in c ?? d", "((a ?? b) in (c ?? d))"},
		{"a in b is C", "((a in b) is C)"},
		{"a.b(c).d in e.f[1:]", "(a.b(c).d in e.f[1:])"},
		{"a in [b || c, d == e] || f", "((a in [b || c, d == e]) || f)"},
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
		{"x := y in [1, 2]", ""},
		{"x:=y   in  [ 1,2 , ]&&z", "x := y in [1, 2] && z"},
		{"x := a +b in xs", "x := a+b in xs"},
		{"x := a in xs[ i+1 : ]", "x := a in xs[i+1:]"},
		{"x := a in [b+1, c * 2 + 1]", "x := a in [b + 1, c*2 + 1]"},
		{"if x in [1, 2] && y > 2 {\n\tf(x)\n}", ""},
		{"if (x in [1, 2]) {\n}", "if x in [1, 2] {\n}"}, // as any condition
		{"if !( x in xs ) {\n}", "if !(x in xs) {\n}"},
		{"if (x in T{1}) {\n}", ""},
		{"if x in [T{1}, T{2}] {\n}", ""},
		{"if x := f(); x in m {\n}", ""},
		{"x := s /* a */ in /* b */ xs // c", ""},
		{"x := s in [ /* a */ 1 /* b */, 2 /* c */ ]", "x := s in [ /* a */ 1 /* b */, 2 /* c */]"},
		{"x := y in [\n1, // a\n2,\n]", "x := y in [\n\t1, // a\n\t2,\n]"},
		{"x := y in [1,\n2]", "x := y in [1,\n\t2]"},
		{"if y in [\n\t\"a\",\n\t\"b\",\n] {\n\tf()\n}", ""},
		{"x := a &&\n\tb in xs &&\n\tc", ""},
		{"x := if a in xs { 1 } else { 0 }", ""},
		{"x := match n { v if v in [1,2] => 1, _ => 2 }", "x := match n { v if v in [1, 2] => 1, _ => 2 }"},
		{"f(a in xs, !(b in [1]))", ""},
		{"x := a in []int{1, 2}", ""},
		{"match in xs", ""},
		{"if f()?  in xs {\n}", "if f()? in xs {\n}"},
		{"assert  x  in[1,2]", "assert x in [1, 2]"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

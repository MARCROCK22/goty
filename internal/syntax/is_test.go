package syntax_test

import (
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
)

func TestParseIs(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		err  string // "" if it is valid
		isGo bool   // it has no syntax of goty, even if it seems so
	}{
		{src: `s is Circle`},
		{src: `s is Shape.Circle(r)`},
		{src: `s is shape.Shape.Circle(r float64) && r > 0`},
		{src: `s.kind().x[1] is Option[int].Some(Circle(_), -1, "a")`},
		{src: `!(s is Circle) || f(s is Empty, o is None)`},
		{src: `(s is Circle(r)) == false`},
		{src: `-x is Some(1)`},
		{src: `if s is Circle(r) { r } else if s is Empty { 0 } else { 1 }`},
		{src: `match s is Circle { true => 1; false => 2 }`},
		{src: `match o { Some(s) if s is Circle(r) && r > 2 => r; _ => 0 }`},
		{src: `func() { if s is Circle { }; if x := f(); x is Some(v) { }; for o is Some(v) { }; switch { case s is Circle: } }`},
		{src: `func() { if s is Circle(r) && r > 2 { } else { } }`},
		{src: `(x => x is Some(_))(o)`},
		{src: `a?.b is Circle(r) && m["a"] ?? b is Empty`},
		{src: `func() { return s is Circle }`},
		{src: `f()? is Circle(r) && r > 2 || g()? is shape.Empty`},
		{src: `func() { if f()? is Circle { }; x := f()? is; x = f()? is + "a"; x = f()? "a" is Circle }`},
		{src: "func() { f()? is\nCircle() }"},
		{src: `func() { is is Is; is := is is Is(is) && is }`},
		{src: `match is Circle && enum is Circle`},
		{src: `func() { if match is Circle(r) { } }`},
		{src: `[]bool{s is Circle, o is None}`},
		{src: `s is /* a */ Circle /* b */ && c`},
		{src: `func() { type A [n + f(l is Low, [1]bool{o is None})]int; type B [f(match is Low) + n]int }`},

		// "is" is a name in Go.
		{src: `func() { is := 1; is++; is.x = is(is); goto is; is: for { break is } }`, isGo: true},
		{src: "func() { x = y\nis = 2 }", isGo: true},
		{src: `func(is int, x is, y, z is) (is is) { return is }`, isGo: true},
		{src: `struct{ is int; x is; is.T }{is: 1}.is`, isGo: true},
		{src: `func() { type is interface { is() is }; type T[P is] struct{}; type U[P, Q is, R *is] []P; type V[is is] []is }`, isGo: true},
		{src: `func() { type A [n * is]int; type T[P *is,] []P }`, isGo: true},
		{src: `func() { var x is = y; var x, is is }`, isGo: true},
		{src: `func(x is.T, is ...is) {}`, isGo: true},

		// Line 1 is before the expression.
		{src: `s is`, err: "2:5: expected variant of an enum after is, found newline"},
		{src: `(s is )`, err: "2:7: expected variant of an enum after is, found ')'"},
		{src: `s is == 1`, err: "2:6: expected variant of an enum after is, found '=='"},
		{src: `s is Circle(r`, err: "2:14: missing ',' before newline in argument list"},
		{src: `func() { if s is { } }`, err: "2:18: expected variant of an enum after is, found '{'"},
		{src: "s is\nCircle", err: "2:5: expected variant of an enum after is, found newline"},
		{src: `s is Circle is Circle`},
	} {
		checkParse(t, tt.src, tt.err, !tt.isGo)
	}
}

// TestParseIsTypes checks that "is" can be the constraint of a type parameter, as in Go.
func TestParseIsTypes(t *testing.T) {
	for _, src := range []string{
		"type is any\ntype T[P is] struct{}\n",
		"type T[P, Q is] struct{}\n",
		"type T[P is, Q any] struct{}\n",
		"type T[P *is, Q any] struct{}\n",
		"type T[P is.C] struct{}\n",
		"func f[P is](x P) {}\n",
		"type T [n]is\n",
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "", "package p\n\n"+src, parser.SkipObjectResolution)
		if err != nil || f.Goty {
			t.Errorf("%s: goty %t, error %v", src, f.Goty, err)
		}
	}
}

// TestIsPrecedence checks what the operands of "is" are.
func TestIsPrecedence(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"a is B", "(a is B)"},
		{"a && b is C && d", "((a && (b is C)) && d)"},
		{"a || b is C(x) && x", "(a || ((b is C(x)) && x))"},
		{"a + b is C", "((a + b) is C)"},
		{"!a is B", "((!a) is B)"},
		{"a is B == c", "((a is B) == c)"},
		{"a == b is C", "((a == b) is C)"},
		{"a ?? b is C", "((a ?? b) is C)"},
		{"a.b(c).d is e.F", "(a.b(c).d is e.F)"},
		{"a is B || c is D", "((a is B) || (c is D))"},
		{"a is B(-1)", "(a is B(-1))"},
		{"a()? is B && c", "((a()? is B) && c)"},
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
				if got := tt.src[e.Is-1:]; !strings.HasPrefix(got, "is ") {
					t.Errorf("%s: the operator is at %q", tt.src, got)
				}
				return "(" + show(e.X) + " is " + text(e.Pattern) + ")"
			}
			return text(e)
		}
		if got := show(x); got != tt.want {
			t.Errorf("%s: parsed as %s, want %s", tt.src, got, tt.want)
		}
	}
}

// TestFormatIs is like TestFormatIfExpr.
func TestFormatIs(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"x := s is Circle", ""},
		{"x:=s   is  Circle( r )&&r>2", "x := s is Circle(r) && r > 2"},
		{"x := a +b is Some(1+ 2)", "x := a+b is Some(1+2)"},
		{"if s is Circle(r) && r > 2 {\n\tf(r)\n}", ""},
		{"if (s is Circle(r)) {\n}", "if s is Circle(r) {\n}"}, // as any condition
		{"if s is Rect(w,h   float64)||c {\n}", "if s is Rect(w, h float64) || c {\n}"},
		{"for o is Some( x ) {\n}", "for o is Some(x) {\n}"},
		{"if x := f(); x is a.Option[int].Some(v) {\n}", ""},
		{"x := s /* a */ is /* b */ Circle // c", ""},
		{"x := a &&\n\ts is Circle(r) &&\n\tr > 2", ""},
		{"x := if s is Circle(r) { r } else { 0 }", ""},
		{"x := match s { A if o is Some(v) && v>1 => 1, _ => 2 }", "x := match s { A if o is Some(v) && v > 1 => 1, _ => 2 }"},
		{"f(s is Circle, !(o is None))", ""},
		{"x := T{1} is Some(_)", ""},
		{"if (T{1}) is Some(_) {\n}", "if (T{1}) is Some(_) {\n}"},
		{"if (T{1} is Some(_)) {\n}", ""},
		{"match is Circle(r)", ""},
		{"if f()?  is Circle(r) {\n}", "if f()? is Circle(r) {\n}"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

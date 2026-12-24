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
		src string // an expression
		err string // "" if it is valid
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
		{src: `func() { if f()? is Circle { }; x := f()? "a" is Circle }`},
		{src: `[]bool{s is Circle, o is None}`},
		{src: `s is /* a */ Circle /* b */ && c`},
		{src: `func() { type A [n + f(l is Low, [1]bool{o is None})]int; type B [f(m is Low) + n]int }`},

		// Types.
		{src: `v is int || v is *User || v is **a.User || v is List[int] || v is *a.Map[string, []int]`},
		{src: `v is []any || v is [3]int || v is [n + 1]*T || v is [][]int || v is [](int) || v is []func() || v is []<-chan int`},
		{src: `v is map[string]any || v is chan int || v is <-chan int || v is chan<- int && c`},
		{src: `v is func() || v is func(int, ...string) (int, error) || v is func(a int) string == true`},
		{src: `v is interface{ M() } || v is struct{ a int } || v is interface{} || v is struct{}`},
		{src: `func() { if v is *T { }; if v is []T { }; if v is [2]T { }; if v is map[K]V { }; if v is chan T { }; if v is func() { }; if v is func() int { } }`},
		{src: `func() { if v is interface{ M() } { }; if v is struct{ a int } && c { }; for v is *T && c { }; switch v is List[int] { }; switch { case v is []T, v is func(): } }`},
		{src: `func() { if v is *T{A: 1} { }; if v is *a.T{} && c { }; for v is **T[int]{A: x} && c { }; v := v is *T{A: 1}; switch { case v is *T{}: } }`}, // the type checker says that they are wrong
		{src: `match v { *T{A: x} => 1; *T => 2; (*T{A: x}, *T) => 3; *T{} if v is *T => 4; [*T{A: x}, *p] => 5; O.A(*T{}) => 6; T{A: *T{B: *p}} => 7; *p.x => 8 }`},
		{src: `if v is *T { 1 } else if v is []T { 2 } else if v is struct{} { 3 } else if v is int { 4 } else { 5 }`},
		{src: `match v { _ if v is []T => 1; _ if v is func() => 2; _ if v is *T => 3; _ => 4 }`},
		{src: `f(v => v is *T, v => !(v is []T), v => v is func())`},
		{src: "func() { a := v is []int\nb := v is func()\nc := v is *T\n_ = v is []\n(f)() }"},
		{src: `v is (_ int) || v is (_ [](int)) || v is (_ [2](T)) || v is (_ (int)) || v is (x [](int)) && x`},
		{src: `match v { []int => 1; [2]*T, [][]T => 2; (_ [](T)) => 3; _ => 4 }`}, // errors for the type checker
		// These are still patterns for a slice.
		{src: `s is [] || c`},
		{src: `s is [a] && a > 1 || s is [] == true || s is [] in x || (s is []) is b`},
		{src: `func() { if s is [] { }; if s is [a] { } }`},
		{src: `match s { [] => 1; [a] => 2; [a, ...b], [] => 3 }`},

		// Line 1 is before the expression.
		{src: `s is`, err: "2:5: expected variant of an enum or type after is, found newline"},
		{src: `(s is )`, err: "2:7: expected variant of an enum or type after is, found ')'"},
		{src: `s is == 1`, err: "2:6: expected variant of an enum or type after is, found '=='"},
		{src: `s is Circle(r`, err: "2:14: expected ')', found newline"},
		{src: `func() { if s is { } }`, err: "2:18: expected variant of an enum or type after is, found '{'"},
		{src: "s is\nCircle"},
		{src: "s is\n[] || s is\n[1] || s is\nchan int || s is\n[2]int"},
		{src: "s is // why\n\n// what\nShape.Circle(r) && t is\n*T || u is\n[1, ...]"},
		{src: "s is\n[]int && t is\n-1 && u is\n$\"/users/{id}\" && v is\n(x int)"},
		{src: "func() { if s is\nCircle(r) && t is\nPoint{X: 1} { } }"},
		{src: "func() { x := s is\nreturn }", err: "2:19: expected variant of an enum or type after is, found newline"},
		{src: "func() { x := s is\nt := 1 }", err: "2:19: expected variant of an enum or type after is, found newline"},
		{src: "func() { x := s is\nt[1] = 1 }", err: "2:19: expected variant of an enum or type after is, found newline"},
		{src: "match a { b => c is\nD(e) => f }", err: "2:20: expected variant of an enum or type after is, found newline"},
		{src: "match a { b => c is\nD(e) if g => f }", err: "2:20: expected variant of an enum or type after is, found newline"},
		{src: "match a { b => c = d is\nD, E if g => f = h }", err: "2:24: expected variant of an enum or type after is, found newline"},
		{src: "match a { b => c = d is\nD, E if g > 1 => f++ }", err: "2:24: expected variant of an enum or type after is, found newline"},
		{src: "match a { b => c = d is\nD, E => go for i := range f { i } }", err: "2:24: expected variant of an enum or type after is, found newline"},
		{src: "match a { b if c is\nD(e) && e > 1 => f }"},
		{src: "match a { b if c is\nD(e) && e > 1 => f += e }"},
		{src: "match a { b if c is\nD(e) && e > 1 => if f := g; f { h } else { i } }"},
		{src: "f(a is\nB, c => d, e is\nF(_))"},
		{src: "f(a is\nB(_), if c := d; c > 1 { e } else { g }, h is\nB, go for i := range j { i })"},
		{src: "f(a is\nB(_), b => if c := d; c > 1 { e } else { g })"},
		{src: "a is\nB(_) && if c := d; c > 1 { e } else { g }"},
		{src: "a is\nB(_) || b in\nc ?? if c := d; c > 1 { e } else { g }"},
		{src: "func() { if t is\n$\"<{_}>\" && u is (_ L) { n++ }; n++ }"},
		{src: "func() { x := s is\n$\"{a int}={b}\" }"},
		{src: "func() { x := s is\nmatch y { _ => 1 } }", err: "2:19: expected variant of an enum or type after is, found newline"},
		{src: `s is match`, err: "2:6: match is a keyword of goty, so it cannot be a name"},
		{src: `s is Circle is Circle`},
		{src: `s is [a, b]int`, err: "2:12: expected ';', found int"},
		{src: `s is <-c`, err: "2:6: expected variant of an enum or type after is, found '<-'"},
		{src: `s is []*`, err: "2:10: expected type, found 'EOF'"},
	} {
		checkParse(t, tt.src, tt.err, true)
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
		{"a is *B && c", "((a is *B) && c)"},
		{"a is []B == c", "((a is []B) == c)"},
		{"a is func() B || c", "((a is func() B) || c)"},
		{"a is chan B in c", "((a is chan B) in c)"},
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
			case *ast.InExpr:
				return "(" + show(e.X) + " in " + show(e.Y) + ")"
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
		{"if f()?  is Circle(r) {\n}", "if f()? is Circle(r) {\n}"},
		{"x := n is (((a*b)))||n is ((a+b))||n is (a*b)", "x := n is ((a*b)) || n is (a+b) || n is (a *b)"},
		{"x := v is   * User||v is [ ]  int || v is map [ string ]any||v is func( a int )string", "x := v is *User || v is []int || v is map[string]any || v is func(a int) string"},
		{"x := v is chan  int || v is <- chan int || v is chan <- int || v is [ 3 ]a . T", "x := v is chan int || v is <-chan int || v is chan<- int || v is [3]a.T"},
		{"x := v is struct{a int} || v is interface { M( ) } || v is interface{ }", "x := v is struct{ a int } || v is interface{ M() } || v is interface{}"},
		{"if (v is *T) {\n}", "if v is *T {\n}"},
		{"if (v is  * T{A:x}) {\n}", "if v is *T{A: x} {\n}"},
		{"if (v is struct{ a int }) {\n}", "if v is struct{ a int } {\n}"},
		{"if (v is func()) {\n}", "if v is func() {\n}"},
		{"if v is []T && ok {\n}", ""},
		{"if !(v is *T) || (v is []T) {\n}", ""},
		{"x := v is (_ int) || v is (_ *T)", ""},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

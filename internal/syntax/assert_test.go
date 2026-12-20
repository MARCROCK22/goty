package syntax_test

import (
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/printer"
)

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
		{"assert(a)", ""}, // it seems a call, and only the names in scope tell
		{"assert(a+b==c)", "assert(a+b == c)"},
		{"assert  ( a==b )", "assert (a == b)"},
		{"assert (a).b( ).c", "assert (a).b().c"},
		{"assert (a).b( )", "assert (a).b()"},
		{"assert (a, b)", "assert(a, b)"},
		{"assert a is Circle( r )&&r>1", "assert a is Circle(r) && r > 1"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

// TestParseUnsure checks the statements that are goty's or Go's, for what something with the
// name that they begin with tells.
func TestParseUnsure(t *testing.T) {
	for _, tt := range []struct {
		src        string
		goty, asGo string // the types of both statements, with their expressions; "" if there is only Go's
	}{
		{`errdefer (f)()`, "errdefer (f)()", "errdefer(f)()"},
		{`errdefer(f)(a, b)`, "errdefer (f)(a, b)", "errdefer(f)(a, b)"},
		{`errdefer (() => f())()`, "errdefer (() => f())()", "errdefer(() => f())()"},
		{`errdefer (*p).a[1].(T)[b, c].d[1:2].e(f)`, "errdefer (*p).a[1].(T)[b, c].d[1:2].e(f)", "errdefer(*p).a[1].(T)[b, c].d[1:2].e(f)"},
		{`errdefer (p)?.a()?.b()`, "errdefer (p)?.a()?.b()", "errdefer(p)?.a()?.b()"},
		{`errdefer (f)`, "", "errdefer(f)"},
		{`errdefer (f())`, "", "errdefer(f())"},
		{`errdefer (f).a`, "", "errdefer(f).a"},
		{`errdefer (f)()?`, "", "errdefer(f)()?"},
		{`assert (a)`, "assert (a)", "assert(a)"},
		{`assert(a == b)`, "assert (a == b)", "assert(a == b)"},
		{`assert (a).b()`, "assert (a).b()", "assert(a).b()"},
		{`assert (f)()?`, "assert (f)()?", "assert(f)()?"},
		{`l: assert (a)`, "assert (a)", "assert(a)"},

		// These are only one of them.
		{`errdefer (f, g)()`, "", ""},
		{`errdefer (f...)()`, "", ""},
		{`errdefer (a: f)()`, "", ""},
		{`errdefer (f,)()`, "", ""},
		{`assert (a, b)`, "", ""},
		{`assert (a,)`, "", ""},
		{`assert (a,).b(c)`, "", ""},
		{`assert.b(a)`, "", ""},
		{`assert (a) && b`, "", ""},
		{`assert (a), "b"`, "", ""},
		{`if assert(a); b { }`, "", ""},
		{`for assert(a); b; assert(a) { }`, "", ""},
		{`x := assert(a)`, "", ""},
	} {
		for _, name := range []string{"x.gty", "x.go"} {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, name, "package p; func f() { "+tt.src+" }", parser.SkipObjectResolution)
			if err != nil {
				t.Errorf("%s: %v", tt.src, err)
				continue
			}
			s := file.Decls[0].(*ast.FuncDecl).Body.List[0]
			if l, ok := s.(*ast.LabeledStmt); ok {
				s = l.Stmt
			}
			isGo := name == "x.go"
			if unsure := tt.asGo != "" && !isGo; file.Unsure != unsure {
				t.Errorf("%s in %s: File.Unsure is %v", tt.src, name, file.Unsure)
			}
			if tt.asGo == "" {
				continue
			}
			call := asGo(s)
			if hasGoty := call != s; hasGoty != (tt.goty != "" && !isGo) {
				t.Errorf("%s in %s is a %T, which is a call too: %v", tt.src, name, s, hasGoty)
				continue
			} else if hasGoty {
				if got := printed(t, fset, s); got != tt.goty {
					t.Errorf("%s is %s", tt.src, got)
				}
			}
			if got := printed(t, fset, call); got != tt.asGo {
				t.Errorf("%s is %s in Go", tt.src, got)
			}
		}
	}
}

// printed returns the code of the statement s of goty, or that of Go.
func printed(t *testing.T, fset *token.FileSet, s ast.Stmt) string {
	t.Helper()
	word, x := "", ast.Expr(nil)
	switch s := s.(type) {
	case *ast.AssertStmt:
		word, x = "assert ", s.Cond
	case *ast.DeferStmt:
		word, x = "errdefer ", s.Call
	case *ast.ExprStmt:
		x = s.X
	}
	var b strings.Builder
	if err := printer.Fprint(&b, fset, x); err != nil {
		t.Fatal(err)
	}
	return word + b.String()
}

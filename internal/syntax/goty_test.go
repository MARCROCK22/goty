package syntax_test

import (
	"bytes"
	"go/token"
	"reflect"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// These tests check the parser and the printer on goty's own syntax.

func TestParseIfExpr(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		err  string // "" if it is valid
		isGo bool   // it has no syntax of goty, even if it seems so
	}{
		{src: `if c { a } else { b }`},
		{src: "if c {\n\ta\n} else {\n\tb\n}"},
		{src: `if v, ok := m[k]; ok { v } else { 0 }`},
		{src: `if ; c { a } else { b }`},
		{src: `if a { 1 } else if b { 2 } else { 3 }`},
		{src: `if c { T{1} } else { []int{2}[0] }`},
		{src: `if (T{} == x) { a } else { b }`},
		{src: `if c { a } else { b }.x(1)[2]`},
		{src: `1 + if c { a } else { b } * 2`},
		{src: `f(if c { a } else { b }, 1)`},
		{src: `-if c { a } else { b }`},
		{src: `if if a { b } else { c } { 1 } else { 2 }`},
		{src: `func() { if c { f() } }`}, // a statement
		{src: `[]int{if c { 1 } else { 2 }: 3}`},
		{src: "if c { // why\n\ta // b\n} else { b }"},

		{src: "func() { if x := f()\nif x { } }", err: "3:1: expected operand, found 'if'", isGo: true}, // not finished

		// Line 1 is before the expression.
		{src: `if c { a }`, err: "2:11: if expression must have an else"},
		{src: `(if c { a })`, err: "2:12: if expression must have an else"},
		{src: "if c { a }\n\n// why\nelse { b }", err: "2:11: the else of an if expression must be on the line of the } before it"},
		{src: "if c { a } else if d { b }\nelse if e { c }\nelse { d }", err: "2:27: the else of an if expression must be on the line of the } before it"},
		{src: `if c { } else { b }`, err: "2:8: missing expression in {}"},
		{src: `if c { a } else b`, err: "2:17: expected if expression or {, found b"},
		{src: `if c { a; b } else { c }`, err: "2:9: expected '}' after the expression of the branch, found ';'"},
		{src: `if c { x := 1 } else { c }`, err: "2:10: expected '}' after the expression of the branch, found ':='"},
		{src: `if { a } else { b }`, err: "2:4: missing condition in if statement"},
		{src: `if c a else { b }`, err: "2:6: expected ';', found a"},
		{src: "if c {\n\treturn 1\n} else { b }", err: "3:2: expected operand, found 'return'"},
	} {
		goty := !tt.isGo && strings.Contains(strings.ReplaceAll(tt.src, "func() { if", ""), "if")
		checkParse(t, tt.src, tt.err, goty)
	}
}

func TestParseTry(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		want string // the expression in Go, with TRY(x, context) for x? context; "" if it is not valid
		err  string
	}{
		{src: `f()?`, want: `TRY(f())`},
		{src: `f()? "a"`, want: `TRY(f(), "a")`},
		{src: `(f())?`, want: `TRY((f()))`},
		{src: `a.b(1)(2)?`, want: `TRY(a.b(1)(2))`},
		{src: `f[int](x)?`, want: `TRY(f[int](x))`},
		{src: `func() error { return nil }()?`, want: `TRY(func() error { return nil }())`},

		// What goes on with the expression.
		{src: `f()?.x`, want: `TRY(f()).x`},
		{src: `f()?.g()?.h()?`, want: `TRY(TRY(TRY(f()).g()).h())`},
		{src: `f()?[1]`, want: `TRY(f())[1]`},
		{src: `f()?[1:2]`, want: `TRY(f())[1:2]`},
		{src: `f()?.(T)`, want: `TRY(f()).(T)`},
		{src: `f()?(1)`, want: `TRY(f())(1)`},
		{src: `f()?(1)? "x"`, want: `TRY(TRY(f())(1), "x")`},
		{src: `f()? + 1`, want: `TRY(f()) + 1`},
		{src: `f()? - x`, want: `TRY(f()) - x`},
		{src: `f()? * x`, want: `TRY(f()) * x`},
		{src: `f()? & x`, want: `TRY(f()) & x`},
		{src: `f()? == nil`, want: `TRY(f()) == nil`},
		{src: `-f()?`, want: `-TRY(f())`},
		{src: `<-f()?`, want: `<-TRY(f())`},
		{src: `*f()?`, want: `*TRY(f())`},
		{src: `!f()? && g()?`, want: `!TRY(f()) && TRY(g())`},
		{src: `1 + f()? * 2`, want: `1 + TRY(f())*2`},

		// How far the context goes.
		{src: `f()? "a" + x`, want: `TRY(f(), "a"+x)`},
		{src: `f()? a.b(c)[d]`, want: `TRY(f(), a.b(c)[d])`},
		{src: `g(f()? "a" + x, 1)`, want: `g(TRY(f(), "a"+x), 1)`},
		{src: `1 + f()? a + b`, want: `1 + TRY(f(), a+b)`},
		{src: `(f()? "a") + x`, want: `(TRY(f(), "a")) + x`},
		{src: `f()? g()? "a"`, want: `TRY(f(), TRY(g(), "a"))`},
		{src: `f()? "a" + g()? "b" + c`, want: `TRY(f(), "a"+TRY(g(), "b"+c))`},
		{src: `f()? func() string { return "" }()`, want: `TRY(f(), func() string { return "" }())`},
		{src: `f()? func() string { return "" }() + string(func() A(x)())`, want: `TRY(f(), func() string { return "" }()+string((func() A)(x)()))`},
		{src: `f()? if c { "a" } else { "b" }`, want: `TRY(f(), if c { "a" } else { "b" })`},
		{src: `if f()? { g()? } else { h()? "a" }`, want: `if TRY(f()) { TRY(g()) } else { TRY(h(), "a") }`},
		{src: `if f()? a { b } else { c }`, want: `if TRY(f(), a) { b } else { c }`},
		{src: `T{f()?, f()? "a", 1}`, want: `T{TRY(f()), TRY(f(), "a"), 1}`},
		{src: `T{a: f()? b, c: d}`, want: `T{a: TRY(f(), b), c: d}`},
		{src: "g(\n\tf()?,\n\tf()? \"a\",\n)", want: `g(TRY(f()), TRY(f(), "a"))`},
		{src: `"?" + string('?')`, want: `"?" + string('?')`},
		{src: `func() { f()? = 1; f()?++; f()? "a" }`, want: `func() { TRY(f()) = 1 TRY(f())++ TRY(f(), "a") }`},
		{src: `func() { for x := range f()? { } }`, want: `func() { for x := range TRY(f()) { } }`},
		{src: `func() { switch x := f()? a; x { case f()?: case f()? b: } }`, want: `func() { switch x := TRY(f(), a); x { case TRY(f()): case TRY(f(), b): } }`},

		// A function as the context.
		{src: `f()? err => g(err)`, want: `TRY(f(), err => g(err))`},
		{src: `f()? (err error) error => err`, want: `TRY(f(), (err error) error => err)`},
		{src: `f()? (err) => err`, want: `TRY(f(), (err) => err)`},
		{src: `f()? () => err`, want: `TRY(f(), () => err)`},
		{src: `g(f()? err => a, b)`, want: `g(TRY(f(), err => a), b)`},
		{src: `f()? err => if c { a } else { err }`, want: `TRY(f(), err => if c { a } else { err })`},
		{src: `f()? err => { return err }`, want: `TRY(f(), err => { return err })`},
		{src: `f()? err => g()? e => e`, want: `TRY(f(), err => TRY(g(), e => e))`},
		{src: `f()? a.wrap`, want: `TRY(f(), a.wrap)`},
		{src: `f()?(x) + 1`, want: `TRY(f())(x) + 1`},

		// A value that is an error. The type checker looks at its type.
		{src: `x?`, want: `TRY(x)`},
		{src: `x.y? "a"`, want: `TRY(x.y, "a")`},
		{src: `m[k]? e => e`, want: `TRY(m[k], e => e)`},
		{src: `(<-c)?`, want: `TRY((<-c))`},
		{src: `<-c?`, want: `<-TRY(c)`},
		{src: `x.(error)? "a" + b`, want: `TRY(x.(error), "a"+b)`},
		{src: `(a ?? b)?`, want: `TRY((OR(a, b)))`},
		{src: `func() { x?; if x? { }; x? "a" }`, want: `func() { TRY(x) if TRY(x) { } TRY(x, "a") }`},
		{src: `(f()?)?`, want: `TRY((TRY(f())))`},
		{src: `x?[1]`, want: `TRY(x)[1]`},
		{src: `x?(1)`, want: `TRY(x)(1)`},

		// Line 1 is before the expression.
		{src: `f()??`, err: "2:7: expected operand, found 'EOF'"},
		{src: `?`, err: "2:1: expected operand, found '?'"},
		{src: `c ? 1 : 2`, err: "2:3: there is no operator ?: in goty: write if c { a } else { b }"},
		{src: `(a > b) ? a : b`, err: "2:9: there is no operator ?: in goty: write if c { a } else { b }"},
		{src: `f()? ?`, err: "2:6: a ? after another one needs parentheses: (f()?)?"},
		{src: `f() ? 1 : 2`, err: "2:9: expected ';', found ':'"},
		{src: `f()? func() A()`, err: "2:6: the context of ? cannot begin with a function type"},
		{src: `f()? func() string(g)() + "a"`, err: "2:6: the context of ? cannot begin with a function type"},
		{src: `g(f()? func()(x), 1)`, err: "2:8: the context of ? cannot begin with a function type"},
		{src: "g(f()?\n)", err: "2:7: missing ',' before newline in argument list"},
		{src: "f()\n?", err: "3:1: expected declaration, found '?'"},
		{src: "f()?\n\"a\"", err: "3:1: expected declaration, found \"a\""},
		{src: `func() { defer f()? }`, err: "2:20: expression in defer must be function call"},
		{src: `func() { go f()? "a" }`, err: "2:21: expression in go must be function call"},
	} {
		file := checkParse(t, tt.src, tt.err, !strings.HasPrefix(tt.src, `"`))
		if tt.want == "" || file == nil {
			continue
		}
		x := &file.Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec).Values[0]
		replaceTry(reflect.ValueOf(x))
		var buf bytes.Buffer
		if err := format.Node(&buf, token.NewFileSet(), *x); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(strings.Fields(buf.String()), " "); got != tt.want {
			t.Errorf("%s: parsed as\n%s\nwant\n%s", tt.src, got, tt.want)
		}
	}
}

// replaceTry puts a call of TRY in the place of each TryExpr in v, and of OR in
// that of each CoalesceExpr.
func replaceTry(v reflect.Value) {
	switch v.Kind() {
	case reflect.Interface:
		replaceTry(v.Elem())
		if t, ok := v.Interface().(*ast.TryExpr); ok {
			call := &ast.CallExpr{Fun: ast.NewIdent("TRY"), Args: []ast.Expr{t.X}}
			if t.Context != nil {
				call.Args = append(call.Args, t.Context)
			}
			v.Set(reflect.ValueOf(call))
		}
		if x, ok := v.Interface().(*ast.CoalesceExpr); ok {
			v.Set(reflect.ValueOf(&ast.CallExpr{Fun: ast.NewIdent("OR"), Args: []ast.Expr{x.X, x.Y}}))
		}
	case reflect.Pointer:
		replaceTry(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).Name != "Chain" { // it goes back to what is around
				replaceTry(v.Field(i))
			}
		}
	case reflect.Slice:
		for i := range v.Len() {
			replaceTry(v.Index(i))
		}
	}
}

func TestParseMatch(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		err  string // "" if it is valid
		isGo bool   // it has no syntax of goty, even if it seems so
	}{
		{src: `match s { Circle(r) => r; Rect(w, h) => w * h }`},
		{src: `match s { Circle(r) => { return r }; Rect(w, h) => { if w > h { return w }; return h } }`},
		{src: `1 + match s { Circle(r) => { return r }, _ => 0 }`},
		{src: "match s {\n\tCircle(r) => r\n\tRect(w, h) => w * h\n}"},
		{src: "match s {\n\tCircle(r) => r,\n\tRect(w, h) =>\n\t\tw * h,\n}"},
		{src: `match n { 200, 201 => "ok"; c if c >= 500 => "bad"; _ => "?" }`},
		{src: `match n { 1 => a, 2, 3 => b }`},
		{src: `match n { f((a, b) => a + b, 1), g(1, (_, b) => b) => 1; _ => 0 }`},
		{src: `match s.kind().x[1] { -1 => a; shape.Circle(_) => b; Option[int].Some(x) if x > 0 => c }`},
		{src: `match match a { 1 => 2; _ => 3 } { 2 => a; _ => b }`},
		{src: `match if c { a } else { b } { 2 => a; _ => b }`},
		{src: `match !c { true => a; false => b }`},
		{src: `match (a) { 1 => T{2}; _ => T{} }.x`},
		{src: `match (*p) { 1 => a; _ => b }`},
		{src: `match *p { 1 => a; _ => b }`},
		{src: `match <-ch { 1 => a; _ => b }`},
		{src: `match -f(T{1}, x) { 1 => a; _ => b }`},
		{src: `match &T{1} { nil => a; _ => b }`},
		{src: `match [2]int{1, 2}[0] { 1 => a; _ => b }`},
		{src: `match (a).b * 2 { 1 => a; _ => b }`},
		{src: `match map[string]int{"a": 1}["a"] { 1 => a; _ => b }`},
		{src: `match (T{1}) { T{2} => a; _ => b }`},
		{src: `f(match a { 1 => 2; _ => 3 }, match b { _ => 1 }) + 1`},
		{src: "func() { match a {\n1 => { return }\n2 => {}\n_ => f()\n} }"},
		{src: `func() { if match a { 1 => true; _ => false } { } }`},
		{src: `match s {}`},
		// A statement that begins with an expression needs no braces.
		{src: "match s {\n1 => x = 1\n_ => x++\n}"},
		{src: `match s { 1 => x++; 2 => p.x[f(a, b)]--; 3 => *p = T{1}; 4 => (x) += y * 2; 5, 6 => x &^= 1; _ => ch <- <-c }`},
		{src: `match s { 1 => x++, 2 => x -= 1, 3 => m["a"] ??= b ?? c, _ => f() }`},
		{src: `match s { 1 if ok => x = y => y + 1, _ => x = match y { 1 => 2, _ => 3 } }`},
		{src: "match s {\n1 =>\n\tx++\n_ => x = if a { b } else { c }\n}"},
		{src: `func() { if match s { 1 => x++, _ => x = T{1} } { } }`},
		{src: `f(match s { 1 => x++, _ => 2 }, y)`}, // the checker says that it has no value
		{src: `match(x) { _ => 1 }`},
		{src: `match ^a { _ => 1 } + match &a { _ => 1 } + match []int{1}[0] { _ => 1 } + match"a"{ _ => 1 }`},
		{src: `func() { match <-ch { _ => 1 }; if match *p { _ => a } { } }`},

		// Line 1 is before the expression.
		{src: `match s`, err: "2:8: expected '{' after the value to match, found newline"},
		{src: `match (a, b)`, err: "2:13: expected '{' after the values to match, found newline"},
		{src: `match *p`, err: "2:9: expected '{' after the value to match, found newline"},
		{src: `match { _ => 1 }`, err: "2:7: expected operand, found '{'"},
		{src: `func() { if match { } }`, err: "2:13: match is a keyword of goty, so it cannot be a name"},
		{src: `match s { 1 }`, err: "2:13: expected '=>', found '}'"},
		{src: `match s { 1 = 2 }`, err: "2:13: expected '=>', found '='"},
		{src: `match s { => 2 }`, err: "2:11: expected pattern, found '=>'"},
		{src: `match s { 1 => 2 3 => 4 }`, err: "2:18: expected ';', newline or '}' after an arm of match, found 3"},
		{src: `match s { 1 => }`, err: "2:16: expected operand, found '}'"},
		{src: `match s { 1 => return 1; _ => 2 }`, err: "2:16: a statement in an arm of match must be in {}"},
		{src: `match s { 1 => errdefer f(); _ => 2 }`, err: "2:16: a statement in an arm of match must be in {}"},
		{src: `match s { 1 => x := 1; _ => 2 }`, err: "2:16: a statement in an arm of match must be in {}"},
		{src: `match s { 1 => if x { f() }; _ => 2 }`, err: "2:28: if expression must have an else"},
		{src: `match s { 1 => a, b = b, a; _ => 2 }`, err: "2:21: expected '=>', found '='"},
		{src: `match s { 1 => x + y++ z; _ => 2 }`, err: "2:24: expected ';', newline or '}' after an arm of match, found z"},
		{src: "match s {\n\t1 => 2\n\nfunc f() {}", err: "5:1: expected '}' after the arms of match, found 'func'"},
		{src: `match s { x.y => 1 } => 2`, err: "2:22: expected ';', found '=>'"},
		{src: `match s { (Circle(r float64)) => 1 }`, err: "2:11: a variant in a pattern cannot be in parentheses"},
		{src: `match s { Some(Circle(r float64) => 1 }`, err: "2:34: expected ')', found '=>'"},
		{src: `match s { Some(r Shape => 1 }`, err: "2:24: expected ')', found '=>'"},
		{src: `match s { Some((Circle(r float64))) => 1 }`, err: "2:16: a pattern in another cannot be in parentheses"},
		{src: `match s { Some(1, (a, b int)) => 1 }`, err: "2:19: a pattern in another cannot be in parentheses"},
		{src: `match s { ((a int)) => 1 }`, err: "2:12: a pattern in another cannot be in parentheses"},
		{src: `match s { ((a, b)) => 1 }`, err: "2:12: a pattern in another cannot be in parentheses"},
		{src: `match s { Some((a, b)) => 1 }`, err: "2:16: a pattern in another cannot be in parentheses"},
		{src: `match s { Some(1, (a * b, 2)) => 1 }`, err: "2:19: a pattern in another cannot be in parentheses"},
		{src: `match (a, b) { ((x, y)) => 1 }`, err: "2:17: a pattern in another cannot be in parentheses"},
		{src: `match s { Some((1), (a)) => 1 }`},
		{src: `match s { Some(Circle(r float64)), Rect(1, x int) => 1 }`},
		{src: `match s { Some(Circle(1), T{2}, a.B[int](-x), _), None => 1; Some(Some(Some(x => 1))) => 2 }`},

		// Several values.
		{src: `match (a, b) { (1, 2) => x; (_, c int) if c > 0 => y; _ => z }`},
		{src: `match (a, b,) { (1, 2,), (3, 4) => x }`},
		{src: "match (a, b) {\n(1, 2) => x\n(x, y int) => { return x }\n}"},
		{src: "match (\n\ta,\n\tb,\n) {\n\t(\n\t\t1,\n\t\t2,\n\t) => x,\n}"},
		{src: `match (f(x, y), [2]int{1, 2}[0], T{1}, (a)) { (A.B(r float64), 1, _, _), (_, _, T{2}, x) => x }`},
		{src: `match (a, b) { (Some(Circle(r float64)), None) => r; (Some(_), _), (None, Some(_)) => 0 }`},
		{src: `match (match a { _ => 1 }, if c { 2 } else { 3 }) { (1, x int) => x }`},
		{src: `match f(x, y) { (1, nil) => x; (n, err error) => n }`},
		{src: `match f()? { (1, _) => 1; _ => 2 }`},
		{src: `match go (f(), g(x, y)) { (1, _) => 1; _ => 2 }`},
		{src: `match (go for i, x := range f(a, b) { g(i, x) }) { (xs, nil) => xs; _ => nil }`},
		{src: `match (go for i, x := range list { g(i, x) }?) { [] => 1; _ => 2 }`},
		{src: `match go for i, x := range list { g(i, x) } { (xs, nil) => xs; _ => nil }`},
		{src: `match (go for i, x := range list { g(i, x) }, b) { ([], 1) => 1; _ => 2 }`},
		{src: `match (a, go(2) for i, x := range list { g(i, x) }) { (1, []) => 1; _ => 2 }`},
		{src: `match s { (a, b int) => 1 }`}, // the checker says that s is one value
		{src: `match (a,) { _ => 1 }`, err: "2:7: a match on several values needs two at least: without the comma, it is one"},
		{src: `match (a, (b, c)) { _ => 1 }`, err: "2:13: expected ')', found ','"},
		{src: `match (a, b) { (a,) => 1 }`, err: "2:16: a pattern for several values has two at least: without the comma, it is one"},
		{src: `match a { (0,) => 1 }`, err: "2:11: a pattern for several values has two at least: without the comma, it is one"},
		{src: `match a { (x int,) => 1; (_,) => 2 }`, err: "2:26: a pattern for several values has two at least: without the comma, it is one"},
		{src: `match (a, b) { ((1, 2), 3) => 1 }`, err: "2:17: a pattern in another cannot be in parentheses"},
		{src: `match s { Some((1, x int)) => 1 }`, err: "2:16: a pattern in another cannot be in parentheses"},
		{src: `match (a, b) { (1, 2 => x }`, err: "2:22: expected ')', found '=>'"},
		{src: `match (a, b) { (1, Circle(r float64) => x }`, err: "2:38: expected ')', found '=>'"},
		{src: `match (a, b) { (x, y int)) => 1 }`, err: "2:26: expected '=>', found ')'"},
		{src: `match s { Circle(r []) => 1 }`, err: "2:21: expected operand, found ']'"},
		{src: `match s { r float64 => 1 }`, err: "2:13: expected '=>', found float64"},
		{src: `match s { a.B(r float64) + 1 => 1 }`, err: "2:26: expected '=>', found '+'"},
	} {
		checkParse(t, tt.src, tt.err, !tt.isGo)
	}
}

func TestParseLambda(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		want string // what it is, as a function literal LAMBDA
		err  string
		isGo bool
	}{
		{src: `a => b`, want: `LAMBDA(a) { b }`},
		{src: `(a) => b`, want: `LAMBDA(a) { b }`},
		{src: `() => 1`, want: `LAMBDA() { 1 }`},
		{src: `(a, b) => a + b`, want: `LAMBDA(a, b) { a + b }`},
		{src: `(a, b,) => a`, want: `LAMBDA(a, b,) { a }`},
		{src: "(\n\ta,\n\tb,\n) =>\n\ta + b", want: `LAMBDA(a, b) { a + b }`},
		{src: `(a int) => a`, want: `LAMBDA(a int) { a }`},
		{src: `(a, b int, c ...string) => a`, want: `LAMBDA(a, b int, c ...string) { a }`},
		{src: `(a *T, b []T, c func(x int) int, d map[a]b, e <-chan T, f chan T, g pkg.T[int]) => a`,
			want: `LAMBDA(a *T, b []T, c func(x int) int, d map[a]b, e <-chan T, f chan T, g pkg.T[int]) { a }`},
		{src: `(a struct{ x int }, b interface{ f() }) => a`, want: `LAMBDA(a struct{ x int }, b interface{ f() }) { a }`},
		{src: `(_, _) => 1`, want: `LAMBDA(_, _) { 1 }`},

		// Results.
		{src: `(a int) int => a`, want: `LAMBDA(a int) int { a }`},
		{src: `() int => 1`, want: `LAMBDA() int { 1 }`},
		{src: `(a, b int) (int, error) => { return a, nil }`, want: `LAMBDA(a, b int) (int, error) { return a, nil }`},
		{src: `(a int) (b int, err error) => a`, want: `LAMBDA(a int) (b int, err error) { a }`},
		{src: `(a int) *T => a`, want: `LAMBDA(a int) *T { a }`},
		{src: `(a int) []T => a`, want: `LAMBDA(a int) []T { a }`},
		{src: `(a int) [2]a.T[b, c] => a`, want: `LAMBDA(a int) [2]a.T[b, c] { a }`},
		{src: `(a int) map[T]chan<- T => a`, want: `LAMBDA(a int) map[T]chan<- T { a }`},
		{src: `(a int) <-chan T => a`, want: `LAMBDA(a int) <-chan T { a }`},
		{src: `(a int) struct{ b int } => a`, want: `LAMBDA(a int) struct{ b int } { a }`},
		{src: `(a int) interface{ b() } => a`, want: `LAMBDA(a int) interface{ b() } { a }`},
		{src: `(a int) func(int) => a`, want: `LAMBDA(a int) func(int) { a }`},
		{src: `(a int) func(int) *T => (b int) (*T) => c`, want: `LAMBDA(a int) func(int) *T { LAMBDA(b int) (*T) { c } }`},
		{src: `f((a int) int => a, () int => { return 1 }())`, want: `f(LAMBDA(a int) int { a }, LAMBDA() int { return 1 }())`},
		{src: `match a { b => (c int) int => d, e => f }`, want: `match a { b => LAMBDA(c int) int { d }, e => f }`},
		{src: `func() { if f((a int) T => T{a}) { } }`, want: `func() { if f(LAMBDA(a int) T { T{a} }) { } }`},
		{src: `() => {}`, want: `LAMBDA() {}`},
		{src: `(a) => { return a }`, want: `LAMBDA(a) { return a }`},
		{src: "a => {\n\tf()\n\treturn T{a}\n}", want: `LAMBDA(a) { f() return T{a} }`},

		// The body takes all that it can.
		{src: `a => b => a + b`, want: `LAMBDA(a) { LAMBDA(b) { a + b } }`},
		{src: `a => a || b && c`, want: `LAMBDA(a) { a || b && c }`},
		{src: `a => T{a}`, want: `LAMBDA(a) { T{a} }`},
		{src: `a => (b)`, want: `LAMBDA(a) { (b) }`},
		{src: `a => b.c(d)[e]`, want: `LAMBDA(a) { b.c(d)[e] }`},
		{src: `1 + a => b + 2`, want: `1 + LAMBDA(a) { b + 2 }`},
		{src: `f(a => b, c)`, want: `f(LAMBDA(a) { b }, c)`},
		{src: `f(a, b => c)`, want: `f(a, LAMBDA(b) { c })`},
		{src: `f((a, b) => c, d)`, want: `f(LAMBDA(a, b) { c }, d)`},
		{src: `(a => b)(c)`, want: `(LAMBDA(a) { b })(c)`},
		{src: `() => { f() }()`, want: `LAMBDA() { f() }()`},
		{src: `() => { f() }.x`, want: `LAMBDA() { f() }.x`},
		{src: `T{a => b, c: d => e}`, want: `T{LAMBDA(a) { b }, c: LAMBDA(d) { e }}`},
		{src: `a => f()?`, want: `LAMBDA(a) { f()? }`},
		{src: `a => f()? "a" + b`, want: `LAMBDA(a) { f()? "a" + b }`},
		{src: `a => if b { c } else { d }`, want: `LAMBDA(a) { if b { c } else { d } }`},
		{src: `if a { b => c } else { (d) => e }`, want: `if a { LAMBDA(b) { c } } else { LAMBDA(d) { e } }`},

		// The arrows of match.
		{src: `match a { b => c => d, e => f }`, want: `match a { b => LAMBDA(c) { d }, e => f }`},
		{src: `match a { (b) => (c) => d }`, want: `match a { (b) => LAMBDA(c) { d } }`},
		{src: `match a { f(b => c) => d }`, want: `match a { f(LAMBDA(b) { c }) => d }`},
		{src: `match a { b if c => d }`, want: `match a { b if c => d }`},
		{src: `match a { b if (c) => d }`, want: `match a { b if (c) => d }`},
		{src: `match a { b if any(c => d) => e }`, want: `match a { b if any(LAMBDA(c) { d }) => e }`},
		{src: `match a { b if (c => d)(1) => e }`, want: `match a { b if (LAMBDA(c) { d })(1) => e }`},
		{src: `match a { b => { c(d => e) }, f => g }`, want: `match a { b => { c(LAMBDA(d) { e }) }, f => g }`},
		{src: `match a { b => func() { c = d => e } }`, want: `match a { b => func() { c = LAMBDA(d) { e } } }`},
		{src: `match a { b if func() bool { c = d => e; return f }() => g }`, want: `match a { b if func() bool { c = LAMBDA(d) { e }; return f }() => g }`},
		{src: `match a { b if if c { d => e } else { f } => g }`, want: `match a { b if if c { LAMBDA(d) { e } } else { f } => g }`},
		{src: `match a { b if if c(d => e) { f } else { g } => h }`, want: `match a { b if if c(LAMBDA(d) { e }) { f } else { g } => h }`},
		{src: `match a { b if match c(d => e) { f => g } => h }`, want: `match a { b if match c(LAMBDA(d) { e }) { f => g } => h }`},
		{src: `match a { b if func() bool { if c(d => e) { } }() => h }`, want: `match a { b if func() bool { if c(LAMBDA(d) { e }) { } }() => h }`},

		// Statements.
		{src: `func() { if f(a => T{a}) { } }`, want: `func() { if f(LAMBDA(a) { T{a} }) { } }`},
		{src: `func() { for a := range () => { b() } { } }`, want: `func() { for a := range LAMBDA() { b() } { } }`},
		{src: `func() { go () => { a() }() }`, want: `func() { go LAMBDA() { a() }() }`},
		{src: `func() { a = b => c; d := e => f }`, want: `func() { a = LAMBDA(b) { c }; d := LAMBDA(e) { f } }`},
		{src: `func() { return a => b, c }`, want: `func() { return LAMBDA(a) { b }, c }`},
		{src: `func() { a <- b => c }`, want: `func() { a <- LAMBDA(b) { c } }`},
		{src: `func() { (a) <- b => c; (a[1]) <- b => c; (a[1])[2] <- b => c }`, want: `func() { (a) <- LAMBDA(b) { c }; (a[1]) <- LAMBDA(b) { c }; (a[1])[2] <- LAMBDA(b) { c } }`},
		{src: `(a) * () => { return b }()`, want: `(a) * LAMBDA() { return b }()`},
		{src: `(a) * (b, c) => { return b }(1, 2)`, want: `(a) * LAMBDA(b, c) { return b }(1, 2)`},
		{src: `(a int) *(T) => b`, want: `LAMBDA(a int) *(T) { b }`},

		// What is not a lambda.
		{src: `(a)`, isGo: true},
		{src: `(a)(b)`, isGo: true},
		{src: `(a * b) + (c[1]) + (d(e))`, isGo: true},
		{src: `(func(a int))(b)`, isGo: true},
		{src: `(a(b))(c)[d].e`, isGo: true},
		{src: `(a[b]) * c`, isGo: true},

		// Line 1 is before the expression.
		{src: `=> a`, err: "2:1: expected operand, found '=>'"},
		{src: `a =>`, err: "2:6: expected operand, found 'EOF'"},
		{src: `1 => a`, err: "2:3: expected ';', found '=>'"},
		{src: `a.b => c`, err: "2:5: expected ';', found '=>'"},
		{src: `(a.b) => c`, err: "2:7: expected ';', found '=>'"},
		{src: `(a, 1) => c`, err: "2:5: expected ')', found 1"},
		{src: `(a, []b) => c`, err: "2:5: a parameter of a lambda must have a name"},
		{src: `(a, b.c) => c`, err: "2:5: a parameter of a lambda must have a name"},
		{src: `(a, b c, d) => c`, err: "2:11: missing parameter type"},
		{src: `(a, b) int => a`, err: "2:3: the parameters of a lambda must have types if its results have"},
		{src: `(a) *T => a`, err: "2:3: the parameters of a lambda must have types if its results have"},
		{src: `(a int) () => a`, err: "2:9: a lambda without results cannot have ()"},
		{src: `(a int) (b, c int, d) => a`, err: "2:21: missing parameter type"},
		{src: `(a int) (...int) => a`, err: "2:10: invalid use of ..."},
		{src: `(a int) 1 => a`, err: "2:4: expected ')', found int"},
		{src: `(a int) b c => a`, err: "2:4: expected ')', found int"},
		{src: `a int => a`, err: "2:3: expected ';', found int"},
		{src: `f(a => )`, err: "2:8: expected operand, found ')'"},
		{src: `f(a => a.)`, err: "2:10: expected selector or type assertion, found ')'"},
		{src: `f(a => a.b +, c)`, err: "2:13: expected operand, found ','"},
		{src: `match a { b => { break c } }`},
		{src: `a => return a`, err: "2:6: a statement in a lambda must be in {}"},
		{src: `a => errdefer f()`, err: "2:6: a statement in a lambda must be in {}"},
		{src: `a => b = 1`, err: "2:6: a statement in a lambda must be in {}"},
		{src: `f(a => a++)`, err: "2:8: a statement in a lambda must be in {}"},
		{src: `a => { return a`, err: "2:17: expected '}', found 'EOF'"},
	} {
		file := checkParse(t, tt.src, tt.err, !tt.isGo)
		if tt.want == "" || file == nil {
			continue
		}
		if got := lambdaString(file, tt.src); got != tt.want {
			t.Errorf("%s: parsed as\n%s\nwant\n%s", tt.src, got, tt.want)
		}
	}
}

// TestParsePatternVars tests which patterns have variables with their types.
func TestParsePatternVars(t *testing.T) {
	for _, tt := range []struct {
		src  string // a pattern, and a guard if there is one
		vars string // the variables, or "" if it has none with a type
	}{
		{"Circle(r float64)", "r float64"},
		{"Rect(w, h float64)", "h float64"},
		{"Rect(w, _ float64) if w > 0", "_ float64"},
		{"Rect(w float64, h)", "w float64"},
		{"a.Shape[int].Of(a A, b []B, c map[K]V, d func(int) int, e chan<- T, f [2]T, g a.T[int])", "a A, b []B, c map[K]V, d func(int) int, e chan<- T, f [2]T, g a.T[int]"},
		{"Some(p *User)", "p *User"},
		{"Some(p *User) if p != nil", "p *User"},
		{"Of(a, b *User, c int)", "b *User, c int"},
		{"Of(a *User, b)", "a *User"},
		{"Some(Circle(r float64))", "r float64"},
		{"Some(Some(Some(p *User)))", "p *User"},
		{"a.Of[int](Circle(r float64), None, -1, f(1, 2), x[2], y []int, a.Some[T](p *User)) if p != nil", "r float64, y []int, p *User"},
		{"Of(1 + 2, (a)(b), x a.T, T{1, 2}.x)", "x a.T"},
		{"Of(f(a * b), p *User)", "p *User"},
		{"Of(c, d*e, x int), b", "d *e, x int"},
		{"Some(\n\tx int, // x\n)", "x int"},
		{"(n int)", "n int"},
		{"(n *User) if n != nil", "n *User"},
		{"(n []a.T)", "n []a.T"},
		{"(n struct{ a int })", "n struct{a int}"},

		{"Circle(r)", ""},
		{"Circle(r, _)", ""},
		{"Circle()", ""},
		{"(n)", ""},
		{"n", ""},
		{"n if f(a *b)", ""},
		// Products of constants.
		{"(a * b) + 1", ""},
		{"(a * b) * c", ""},
		{"(a * 2)", ""},
		{"(2 * a)", ""},
		{"(a*b + 1)", ""},
		{"a * b", ""},
		{"min(a * b, c)", ""},
		{"T(a * b) + 1", ""},
		{"T((a * b))", ""},
		{"c, (a * b)", ""},
		{"(a * b), c", ""},
		{"T(a[1])", ""},
		{"t[int](5)", ""},
		{"(t[int](5))", ""},
		{"T(a(b))", ""},
		{"Some(Circle(r))", ""},
		{"Some(a * b), c", ""},
		{"Some(T((a * b)))", ""},
		{"Some(min(a * b, c))", ""},
		{"t(a * b)", ""},
		{"Some(a * 2)", ""},
		{"Some(a*b + 1)", ""},
	} {
		file := checkParse(t, "match s { "+tt.src+" => 1 }", "", true)
		if file == nil {
			continue
		}
		var got []string
		ast.Inspect(file, func(n ast.Node) bool {
			if v, ok := n.(*ast.PatternVar); ok {
				got = append(got, types.ExprString(v))
			}
			return true
		})
		if got := strings.Join(got, ", "); got != tt.vars {
			t.Errorf("%s: variables %q, want %q", tt.src, got, tt.vars)
		}
	}
}

// lambdaString returns the code for the expression src, whose file is file, on
// one line and with the lambdas as LAMBDA(params) { body }.
func lambdaString(file *ast.File, src string) string {
	start := len("package p; var _ =\n") + 1
	edits := map[int]string{} // by offset, what to write before it
	skip := map[int]int{}     // from one offset to another
	ast.Inspect(file, func(n ast.Node) bool {
		l, ok := n.(*ast.LambdaExpr)
		if !ok {
			return true
		}
		from, to := int(l.Params.Pos())-start, int(l.Signature())-start
		params := src[from:to]
		if !l.Params.Opening.IsValid() {
			params = "(" + params + ")"
		}
		edits[from] += "LAMBDA" + params
		skip[from] = int(l.Arrow) + 2 - start
		if l.X != nil {
			edits[from] += " {"
			edits[int(l.End())-start] += " }"
		}
		return true
	})
	var b strings.Builder
	for i := 0; i <= len(src); i++ {
		b.WriteString(edits[i])
		if to, ok := skip[i]; ok {
			i = to - 1
		} else if i < len(src) {
			b.WriteByte(src[i])
		}
	}
	return strings.NewReplacer("( ", "(", ", )", ")").Replace(strings.Join(strings.Fields(b.String()), " "))
}

func TestParseEnum(t *testing.T) {
	for _, tt := range []struct{ src, err string }{
		{src: `enum Level { Debug, Info, Warn, Error }`},
		{src: "enum Level {\n\tDebug\n\tInfo\n}"},
		{src: "enum Level {\n\tDebug,\n\tInfo;\n}"},
		{src: `enum Level { Debug = -4, Info = 0, Warn = 1 << 2 }`},
		{src: `enum Opcode uint8 { Load; Store }`},
		{src: `enum Opcode pkg.T { Load }`},
		{src: `enum Shape { Circle(r float64); Rect(w, h float64); Empty }`},
		{src: `enum Option[T any] { Some(value T); None }`},
		{src: "// A\nenum Level { // B\n// C\nDebug // D\n}"},
		{src: `enum E error { NotFound(kind string, id int) = $"{kind} {id}: {f(id)}"; Closed = "closed" }`},
		{src: "enum E[T any] error {\n\tBad(v T) = match v { nil => \"nil\", _ => \"bad\" }\n\tClosed = \"a\" + b, Last = (x) @[a]\n}"},

		{src: `enum {}`, err: "2:6: expected 'IDENT', found '{'"},
		{src: `enum Level {}`, err: "2:12: an enum must have variants"},
		{src: `enum Level`, err: "2:11: expected '{' before the variants, found newline"},
		{src: `enum Level { Debug Info }`, err: "2:20: expected ',', newline or '}' after a variant, found Info"},
		{src: `enum Level { Debug,, Info }`, err: "2:20: expected 'IDENT', found ','"},
		{src: `enum Shape { Circle() }`, err: "2:20: a variant without data cannot have ()"},
		{src: `enum Shape { Circle(float64) }`, err: "2:21: the data of a variant must have names"},
		{src: `enum Shape { Circle(r ...float64) }`, err: "2:23: invalid use of ..."},
		{src: `enum Shape { Circle(r float64) = 1 }`, err: "2:32: a variant with data cannot have a value"},
		{src: `enum Shape { Circle(r float64) = $"{r}" }`, err: "2:32: a variant with data has a message only in an enum of errors: enum Shape error {"},
		{src: `enum Shape pkg.error { Circle(r float64) = "r" }`, err: "2:42: a variant with data has a message only in an enum of errors: enum Shape error {"},
		{src: `enum E error { A(r float64) = }`, err: "2:31: expected operand, found '}'"},
		{src: "enum Shape {\n\tCircle(r float64)\n\nfunc f() {}", err: "5:1: expected '}' after the variants, found 'func'"},
		{src: "enum Shape {\n\tCircle(r float64\n\tEmpty\n}", err: "3:18: expected ')' after the data of the variant, found newline"},
		{src: "enum Shape {\n\tRect(\n\t\tw float64,\n\t\th float64\n\t)\n}", err: "5:12: missing ',' before newline in parameter list"},
		{src: "enum Shape { Circle(r float64 }", err: "2:31: expected ')' after the data of the variant, found '}'"},
		{src: "enum Shape {\n\tCircle(r float64)\n\nvar x = 1", err: "5:1: expected '}' after the variants, found 'var'"},
		{src: "enum Shape {\n\tCircle(\n\nenum Level { Debug }", err: "5:1: expected ')' after the data of the variant, found 'enum', a keyword of goty"},
		{src: "func f() {\n\tenum Level { Debug }\n}", err: "3:2: enums can only be declared outside functions"},
	} {
		checkParseFile(t, tt.src, tt.err, true)
	}
}

// checkParse parses an expression and checks the error it gives, if any,
// whether the parser says that it has goty's syntax, and the positions.
func checkParse(t *testing.T, src, wantErr string, goty bool) *ast.File {
	t.Helper()
	return checkParseFile(t, " var _ =\n"+src, wantErr, goty)
}

// checkParseFile is like checkParse for what is after the package clause.
func checkParseFile(t *testing.T, src, wantErr string, goty bool) *ast.File {
	t.Helper()
	if !strings.HasPrefix(src, " ") {
		src = "\n" + src
	}
	src = "package p;" + src + "\n"
	parser.ParseFile(token.NewFileSet(), "", src, parser.DeclarationErrors) // the resolver does not fail
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.ParseComments)
	if got := errString(err); wantErr == "" && err != nil || !strings.HasPrefix(got, wantErr) {
		t.Errorf("%s: error %q, want %q", src, got, wantErr)
	}
	if file.Goty != goty {
		t.Errorf("%s: File.Goty is %v", src, file.Goty)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		if n != nil && (!n.Pos().IsValid() || n.End() < n.Pos()) {
			t.Errorf("%s: %T from %d to %d", src, n, n.Pos(), n.End())
		}
		return true
	})
	if err != nil {
		return nil
	}
	return file
}

// TestFormatIfExpr formats expressions; those without a want are formatted
// already.
func TestFormatIfExpr(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"x := if c { a } else { b }", ""},
		{"x:=if   c{a}else{b}", "x := if c { a } else { b }"},
		{"x := if c {\na } else { b }", "x := if c {\n\ta\n} else {\n\tb\n}"},
		{"x := if c { a } else { b\n}", "x := if c {\n\ta\n} else {\n\tb\n}"},
		{"x := if c { a } else if d {\nb } else { e }", "x := if c {\n\ta\n} else if d {\n\tb\n} else {\n\te\n}"},
		{"x := if c {\n\n// why\n\na // because\n// end\n} else {/* no */ b }", "x := if c {\n\n\t// why\n\n\ta // because\n\t// end\n} else { /* no */\n\tb\n}"},
		{"x := if v,ok:=m[k];ok { v } else { 0 }", "x := if v, ok := m[k]; ok { v } else { 0 }"},
		{"f(a, if c { 1+2*3 } else { 2 }, b)", "f(a, if c { 1 + 2*3 } else { 2 }, b)"},
		{"f(\n\ta,\n\tif c {\n\t\tT{1}\n\t} else {\n\t\tT{2}\n\t},\n)", ""},
		{"if (if c { a } else { b }) {\n}", ""},
		{"if (c) { f() }", "if c {\n\tf()\n}"},
		{"x := []int{\n\t1,\n\tif c { 2 } else { 3 }, // two or three\n\t100, // a hundred\n}", "x := []int{\n\t1,\n\tif c { 2 } else { 3 }, // two or three\n\t100,                   // a hundred\n}"},
		{"return if c { a } else { b }", ""},
		// What is in it needs several lines.
		{"x := if c { func() int { f(); if d { return 1 }; return 2 }() } else { 1 }",
			"x := if c {\n\tfunc() int {\n\t\tf()\n\t\tif d {\n\t\t\treturn 1\n\t\t}\n\t\treturn 2\n\t}()\n} else {\n\t1\n}"},
		{"x := if c { 1 } else if d { f(x => { g(x); return x }) } else { 2 }", ""},
		{"x := if c { 1 } else if d { 2 } else { f(x => { if x { g() } }) }",
			"x := if c {\n\t1\n} else if d {\n\t2\n} else {\n\tf(x => {\n\t\tif x {\n\t\t\tg()\n\t\t}\n\t})\n}"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

// TestFormatTry is like TestFormatIfExpr.
func TestFormatTry(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"x := f()?", ""},
		{"x:=f( ) ?", "x := f()?"},
		{"f()?", ""},
		{"x, y := f()? \"a\"", ""},
		{"x := f()?\"a\"+b", "x := f()? \"a\" + b"},
		{"x := g(f()?   \"a\" + b, 1)", "x := g(f()? \"a\"+b, 1)"},
		{"x := f( )?  .y[f()  ?]", "x := f()?.y[f()?]"},
		{"x := 1+f()?*2", "x := 1 + f()?*2"},
		{"x := f()? /* why */ \"a\" // because\ny := 1", ""},
		{"x := f()? // because\ny := g()? \"a\" // why", "x := f()?     // because\ny := g()? \"a\" // why"},
		{"x := a.\n\tb()?.\n\tc()? \"a\"", ""},
		{"x := f()? \"a\" +\n\"b\"", "x := f()? \"a\" +\n\t\"b\""},
		{"x := f()? if c {\n\"a\" } else { b }", "x := f()? if c {\n\t\"a\"\n} else {\n\tb\n}"},
		{"if (f()?) { g()? }", "if f()? {\n\tg()?\n}"},
		{"if (f()? \"a\") {\n}", "if f()? \"a\" {\n}"},
		{"if (f()? T{}.s) {\n}", ""},
		{"for x := range f()? {\n}", ""},
		{"return f()?, nil", ""},
		{"x := T{\n\ta:   f()?,\n\tbcd: f()? \"a\", // why\n\te:   1,        // one\n}", ""},
		{"x := f()?   err=>wrap( err )", "x := f()? err => wrap(err)"},
		{"x := f()? (err error) error => err", ""},
		{"err  ?", "err?"},
		{"( <-c ) ?\"a\"", "(<-c)? \"a\""},
		{"m[ k ]?  err=>wrap( err )", "m[k]? err => wrap(err)"},
		{"if c {\n\ts.err?   // why\n\terr? \"a\" // because\n}", ""},
		{"f()? err => {\nlog(err); return err }", "f()? err => {\n\tlog(err)\n\treturn err\n}"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

// TestFormatMatch is like TestFormatIfExpr.
func TestFormatMatch(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"x := match s { Circle(r) => r, Rect(w, h) => w * h }", ""},
		{"x:=match s{Circle( r )=>r;Rect(w,h)=>w*h;}", "x := match s { Circle(r) => r, Rect(w, h) => w * h }"},
		{"x := match s {\n\tCircle(r)  => math.Pi * r * r,\n\tRect(w, h) => w * h,\n}", ""},
		{"x := match s {\nCircle(r)=>math.Pi*r*r\nRect(w,h)=>w*h}", "x := match s {\n\tCircle(r)  => math.Pi * r * r,\n\tRect(w, h) => w * h,\n}"},
		{"x := match s { Circle(r) => r,\nRect(w, h) =>\nw * h\n}", "x := match s {\n\tCircle(r) => r,\n\tRect(w, h) =>\n\t\tw * h,\n}"},
		{"x := match n {\n\n\t// Good.\n\t200, 201 => \"ok\" // why\n\n\tc if c>=500 => \"bad\" // because\n\t_ => \"?\"\n\t// end\n}",
			"x := match n {\n\n\t// Good.\n\t200, 201 => \"ok\", // why\n\n\tc if c >= 500 => \"bad\", // because\n\t_             => \"?\",\n\t// end\n}"},
		{"match (x) { 1 => { return }; 2, 3 => {}; _ => { f(); g()\n} }", "match x {\n\t1    => { return },\n\t2, 3 => {},\n\t_ => {\n\t\tf()\n\t\tg()\n\t},\n}"},
		{"match (x) { 1 => { return }; _ => {} }", "match x { 1 => { return }, _ => {} }"},
		{"match x {\n\t1 => {\n\t\treturn\n\t},\n\t_ => {\n\t},\n}", ""},
		{"match x {\n\t1   => 1,\n\t100 => 2,\n\tcolorful => T{\n\t\ta: 1,\n\t},\n\t10 => 4,\n\t2  => 5,\n}", ""},
		// The lines of the source do not count, only those of the output.
		{"x := match s {\n\tF => 1\n\tb.E[\nint].Bar => 2\n\tFoo => 3\n}", "x := match s {\n\tF            => 1,\n\tb.E[int].Bar => 2,\n\tFoo          => 3,\n}"},
		{"match (-x) {\n}", "match -x {\n}"},
		{"match ((*p).a) {}", "match (*p).a {}"},
		{"match (T{1}) { _ => f() }", ""},
		{"match (f(T{1})+1) { _ => f() }", "match (f(T{1}) + 1) { _ => f() }"},
		{"match (f([]T{1})+1) { _ => f() }", "match f([]T{1}) + 1 { _ => f() }"},
		{"if (match x { 1 => true, _ => false }) {\n}", ""},
		{"if match x { 1 => true, _ => false } {\n}", ""},
		{"match (T[int]{}) { _ => 1 }", ""},
		{"match (p.T[int, string]{1}) { _ => 1 }", ""},
		{"match ((T[int]{})) { _ => 1 }", "match (T[int]{}) { _ => 1 }"},
		{"match (a[1]) { _ => 1 }", "match a[1] { _ => 1 }"},
		{"x := match s { _ if (T[int]{} == y) => 1 }", "x := match s { _ if T[int]{} == y => 1 }"},
		{"f(match x { 1 => 1+2*3, _ => 0 }, b)", "f(match x { 1 => 1 + 2*3, _ => 0 }, b)"},
		{"f(a, match x {\n\t1 => 2,\n\t_ => 3,\n}, b)", ""},
		{"return match x {\n\t1,\n\t\t2 => \"a\",\n\t_ => \"b\",\n}, nil", ""},
		{"x := match s {\n\tA => // why\n\t\t1,\n\t_ => /* no */ 2,\n}", ""},
		{"x := match s { A => match t { B => 1, _ => 2 }, _ => if c { 3 } else { 4 } }", ""},
		{"x := match s {\n\tA(a) => f(a)? \"a\" + b,\n\tB    => 1,\n}", ""},
		// Statements without braces.
		{"match s { A=>n ++ ;B=>x=y+1;C => m [ k ]-=2*f( a )+1;_=>c<-  x }", "match s { A => n++, B => x = y + 1, C => m[k] -= 2*f(a) + 1, _ => c <- x }"},
		{"match s { A => (n)++, B => x.y = (1), _ => m[k]??=2 }", "match s { A => (n)++, B => x.y = (1), _ => m[k] ??= 2 }"},
		{"match s {\n\tA => n++ // one more\n\n\t// The others.\n\tBcd if n > 1 => x = T{1}\n\t_ => { n-- }\n}",
			"match s {\n\tA => n++, // one more\n\n\t// The others.\n\tBcd if n > 1 => x = T{1},\n\t_            => { n-- },\n}"},
		{"match s {\n\tA =>\n\t\tn++,\n\tB => // why\n\t\tn--,\n\t_ => /* no */ n = 1,\n}", ""},
		{"match s { A => x = if c {\n1 } else { 2 }, B => n++ }", "match s {\n\tA => x = if c {\n\t\t1\n\t} else {\n\t\t2\n\t},\n\tB => n++,\n}"},
		{"match s {\n\tA => x = func() int {\n\t\treturn 1\n\t}(),\n\tBcd => f = (a int) int => {\n\t\ta++\n\t\treturn a\n\t},\n\tC => n++,\n}", ""},
		{"match s { A => texts = append(texts, \"a long text to begin with\", \"and another one\"), B => texts = nil }", ""},
		{"match s { A => x = f(\na), B => n++ }", "match s {\n\tA => x = f(\n\t\ta),\n\tB => n++,\n}"},
		{"match s {\n\tA =>\n\t\t// Why.\n\t\tx = T{\n\t\t\ta: 1,\n\t\t},\n\tB => n++,\n}", ""},
		// What is in it needs several lines.
		{"match s { A => { if c { f() } }, B => 1 }", "match s {\n\tA => {\n\t\tif c {\n\t\t\tf()\n\t\t}\n\t},\n\tB => 1,\n}"},
		{"x := match s { Circle( r float64 )=>r, Rect(w,h   float64)=>w, Some(p * User) => 1, Of( a A,b *B,) => 2, ( n  int ) if n>1 => 3, (p *T) => 4 }",
			"x := match s { Circle(r float64) => r, Rect(w, h float64) => w, Some(p *User) => 1, Of(a A, b *B) => 2, (n int) if n > 1 => 3, (p *T) => 4 }"},
		// Patterns in others.
		{"x := match s { Some( Circle(r  float64) )=>r, Some(Rect(1 ,_)),None => 1, P(A( a,b),c  int , - 1)=>2, a.B[int](a.C( x*T ),_)=>3 }",
			"x := match s { Some(Circle(r float64)) => r, Some(Rect(1, _)), None => 1, P(A(a, b), c int, -1) => 2, a.B[int](a.C(x *T), _) => 3 }"},
		{"x := match s {\n\tSome(Some(Circle(r float64))) => r, // a\n\t// b\n\tKey(quit, _) if c => 2,\n}",
			"x := match s {\n\tSome(Some(Circle(r float64))) => r, // a\n\t// b\n\tKey(quit, _) if c => 2,\n}"},
		{"x := match s {\n\tOf(\n\t\tSome( // a\n\t\t\tb B,\n\t\t),\n\t\tNone,\n\t) => 1,\n\t_ => 2,\n}", ""},
		{"x := match s {\n\tCircle(r float64) => r,\n\tOf(\n\t\ta A, // a\n\t\tb B,\n\t) => 1,\n\t_ => 2,\n}", ""},
		{"x := match f(x => { for { } }) { A => 1 }", "x := match f(x => {\n\tfor {\n\t}\n}) {\n\tA => 1,\n}"},
		// A product of constants: with one pair of parentheses, it is a variable with its type.
		{"x := match n { ((a*b)) => 1, (((a*b.c)))if c => 2, ((a*b)), 3 => 4, 5, ((a*b)) => 6, ((2*a)) => 7, ((a+b)) => 8 }",
			"x := match n { ((a * b)) => 1, ((a * b.c)) if c => 2, (a * b), 3 => 4, 5, (a * b) => 6, (2 * a) => 7, (a + b) => 8 }"},
		{"x := match n {\n\t((a * b)) => 1,\n\t2         => 3,\n}", ""},
		// In an arm with several patterns, only the type checker can tell them apart: the format leaves them as they are.
		{"x := match n { A(p *T),B( p  *x.T ) => 1, A(B(p *T[int])), A(B( n,p **T)), C(p *[]int,  a*b) => 2, (p  *T), (a  *  b), ((p *T)) => 3 }",
			"x := match n { A(p *T), B(p *x.T) => 1, A(B(p *T[int])), A(B(n, p **T)), C(p *[]int, a*b) => 2, (p *T), (a * b), (p * T) => 3 }"},
		{"x := match n { A(a * b), A(a*b), A(a *2), A(2 *b), A(a *(b)), A(a *b(c)) => 1 }", "x := match n { A(a * b), A(a * b), A(a * 2), A(2 * b), A(a * (b)), A(a * b(c)) => 1 }"},
		// Several values.
		{"x:=match(a,b){(1,2)=>x;(_,c int)if c>0=>y}", "x := match (a, b) { (1, 2) => x, (_, c int) if c > 0 => y }"},
		{"x := match (s, e) {\n(State.Idle, Event.Start)=>1\n(_, _)=>2}", "x := match (s, e) {\n\t(State.Idle, Event.Start) => 1,\n\t(_, _)                    => 2,\n}"},
		{"match (a, b,) { (1,2,) => 1 }", "match (a, b) { (1, 2) => 1 }"},
		{"match (f( a,b )) {\n(1,nil)=>1\n(_,err) =>2}", "match f(a, b) {\n\t(1, nil) => 1,\n\t(_, err) => 2,\n}"},
		{"match (go for i,x := range list {f(i,x)}) { (_, nil)=>1, _ => 2 }", "match (go for i, x := range list { f(i, x) }) { (_, nil) => 1, _ => 2 }"},
		{"match (\n\ta,\n\tb,\n) {\n\t(\n\t\t1,\n\t\t2,\n\t) => 1,\n}", ""},
		{"match (a, f(x, y)) { (Some( r float64 ),_)=>r, (_, n  int) => n }", "match (a, f(x, y)) { (Some(r float64), _) => r, (_, n int) => n }"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

// TestFormatLambda is like TestFormatIfExpr.
func TestFormatLambda(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"slices.SortFunc(users, (a, b) => cmp.Compare(a.Age, b.Age))", ""},
		{"f(x=>x+1,( a,b )=>a*2+b, ()=>1)", "f(x => x + 1, (a, b) => a*2 + b, () => 1)"},
		{"f := x=>x*2+1", "f := x => x*2 + 1"},
		{"f := (x) => (x)", ""},
		{"f := (a,b int,c ...string)=>a", "f := (a, b int, c ...string) => a"},
		{"f := ( a  *T ) => a", "f := (a *T) => a"},
		{"f := (a int)int=>a", "f := (a int) int => a"},
		{"f := ()( (int) )=>1", "f := () int => 1"},
		{"f := (a int)  ( int,error )=>{\nreturn a, nil }", "f := (a int) (int, error) => {\n\treturn a, nil\n}"},
		{"f := (a int) (n int) => { return }", ""},
		{"f := (a int) func(int) *T => (b int) *T => c", ""},
		{"f(\n\t(a int) int => a, // a\n\tx => x,           // x\n)", ""},
		{"f := x=>y=>x+y", "f := x => y => x + y"},
		{"f := T{f: x=>x, g: ()=>{}}", "f := T{f: x => x, g: () => {}}"},
		{"http.HandleFunc(\"/\", (w, r)=>{\nw.Write(nil)\n})", "http.HandleFunc(\"/\", (w, r) => {\n\tw.Write(nil)\n})"},
		{"f(()=>{g()})", "f(() => { g() })"},
		{"f(()=>{g();h()\n})", "f(() => {\n\tg()\n\th()\n})"},
		{"go ()=>{ f() }()", "go () => { f() }()"},
		{"f := (\na,\nb,\n) => a", "f := (\n\ta,\n\tb,\n) => a"},
		{"f(a, x =>\nx+1, b)", "f(a, x =>\n\tx + 1, b)"},
		{"f(\n\ta,\n\tx => x+1, // why\n\t(a, b) => b, // because\n)", "f(\n\ta,\n\tx => x + 1,  // why\n\t(a, b) => b, // because\n)"},
		{"f := x /* a */ => /* b */ x // c", "f := x /* a */ => /* b */ x // c"},
		{"f := x => { // a\n// b\nreturn x\n// c\n}", "f := x => { // a\n\t// b\n\treturn x\n\t// c\n}"},
		{"f := x => if x { 1 } else { 2 }", ""},
		{"f := x => g(x)? \"a\" + b", ""},
		{"x := match s { A => a => b, _ => { f(c => d) } }", ""},
		{"if (f(x => x)) {\n}", ""},
		{"for x := range (() => { f() }) {\n}", ""},
		{"if (x => T{x})(1) {\n}", ""},
		{"match (x => x) { _ => 1 }", ""},
		{"match ((x) => x) { _ => 1 }", ""},
		{"f := (x => x)(1) + 2", ""},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

// TestFormatEnum is like TestFormatIfExpr, for declarations.
func TestFormatEnum(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"enum Level { Debug, Info, Warn, Error }", ""},
		{"enum  Level{Debug;Info ; Warn}", "enum Level { Debug, Info, Warn }"},
		{"enum Level { Debug,\nInfo }", "enum Level {\n\tDebug\n\tInfo\n}"},
		{"enum Level uint8 {\n\tDebug = -4 // why\n\tInfo = 0\n\n\t// Doc.\n\tWarning = 4 // because\n}",
			"enum Level uint8 {\n\tDebug = -4 // why\n\tInfo  = 0\n\n\t// Doc.\n\tWarning = 4 // because\n}"},
		{"enum Level { A=1, B=2 }", "enum Level { A = 1, B = 2 }"},
		{"enum Shape { Circle(r float64), Rect(w,h float64), Empty }", "enum Shape { Circle(r float64); Rect(w, h float64); Empty }"},
		{"enum Option[T  any] {\n\tSome(value T) // with\n\tNone // without\n}", "enum Option[T any] {\n\tSome(value T) // with\n\tNone          // without\n}"},
		{"// Level is.\nenum Level { // all\n\n\t// First.\n\tDebug\n\t// end\n}\ntype T int\nfunc f() {}",
			"// Level is.\nenum Level { // all\n\n\t// First.\n\tDebug\n\t// end\n}\ntype T int\n\nfunc f() {}"},
		{"enum E error { NotFound(id  int)=$\"{ id } x\", Closed=\"closed\" }", "enum E error { NotFound(id int) = $\"{ id } x\"; Closed = \"closed\" }"},
		{"enum E error {\n// A.\nNotFound(kind string, id int)=$\"{kind} {id}\" // a\nQuery(err error) = $\"{err:w}\"\n\nClosed = \"c\" // b\n}",
			"enum E error {\n\t// A.\n\tNotFound(kind string, id int) = $\"{kind} {id}\" // a\n\tQuery(err error)              = $\"{err:w}\"\n\n\tClosed = \"c\" // b\n}"},
		{"enum Level { A /* a */, Bad = 1,\nC /* c */ }", "enum Level {\n\tA   /* a */\n\tBad = 1\n\tC   /* c */\n}"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

// TestSetEnumTypes checks to which enums a type is added.
func TestSetEnumTypes(t *testing.T) {
	for _, tt := range []struct{ src, want string }{ // with want "", it does not change
		{"enum Level { Debug, Info }", "enum Level int { Debug, Info }"},
		{"enum Level { Debug = 1 << iota, Info = 1 << iota }", "enum Level int { Debug = 1 << iota, Info = 1 << iota }"},
		{"// Level is.\nenum Level /* a */ { // all\n\t// First.\n\tDebug // b\n}", "// Level is.\nenum Level int /* a */ { // all\n\t// First.\n\tDebug // b\n}"},
		{"enum A { X }\n\nenum B { Y }\n\nvar x = A.X", "enum A int { X }\n\nenum B int { Y }\n\nvar x = A.X"},
		{"package p\n\nenum Level { Debug }\n", "package p\n\nenum Level int { Debug }\n"},
		{"enum Level uint8 { Debug }", ""},
		{"enum Level string { Debug = \"debug\" }", ""},
		{"enum Shape { Circle(r float64); Empty }", ""},
		{"enum E[T any] { A }", ""},
		{"enum E error { A = \"a\" }", ""},
		{"enum Level { Debug }\n\ntype int string", ""},
		{"enum Level { Debug }\n\nenum int string { A = \"a\" }", ""},
		{"enum Level { Debug }\n\nvar x, int = 1, 2", ""},
		{"enum Level { Debug }\n\nfunc int() {}", ""},
		{"package p\n\nimport int \"strings\"\n\nenum Level { Debug }\n", ""},
		{"enum Level { int }\n\nfunc (l Level) int() {}", "enum Level int { int }\n\nfunc (l Level) int() {}"},
	} {
		want := tt.want
		if want == "" {
			want = tt.src
		}
		for _, src := range []string{tt.src, want} {
			f, err := format.Parse("", []byte(src), true, false)
			if err != nil {
				t.Errorf("%s\n%v", src, err)
				break
			}
			f.SetEnumTypes()
			if got, err := f.Bytes(); err != nil || string(got) != want {
				t.Errorf("types in\n%s\n%v\ngot:\n%s\nwant:\n%s", src, err, got, want)
				break
			}
		}
	}
}

// checkFormatted checks that src, some statements, is formatted as want, or as
// itself if want is "".
func checkFormatted(t *testing.T, src, want string) {
	t.Helper()
	if want == "" {
		want = src
	}
	for _, src := range []string{src, want} {
		got, err := format.Source([]byte(src))
		if err != nil || string(got) != want {
			t.Errorf("format of\n%s\n%v\ngot:\n%s\nwant:\n%s", src, err, got, want)
			break
		}
	}
}

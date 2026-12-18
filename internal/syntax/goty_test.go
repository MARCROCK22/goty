package syntax_test

import (
	"bytes"
	"go/token"
	"reflect"
	"strings"
	"testing"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/format"
	"goty/internal/syntax/parser"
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

		// Line 1 is before the expression.
		{src: `x?`, err: "2:2: ? must come after a function call"},
		{src: `x.y? "a"`, err: "2:4: ? must come after a function call"},
		{src: `f()??`, err: "2:5: ? must come after a function call"},
		{src: `m[k]?`, err: "2:5: ? must come after a function call"},
		{src: `(<-c)?`, err: "2:6: ? must come after a function call"},
		{src: `?`, err: "2:1: expected operand, found '?'"},
		{src: `c ? 1 : 2`, err: "2:3: ? must come after a function call"},
		{src: `f() ? 1 : 2`, err: "2:9: expected ';', found ':'"},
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

// replaceTry puts a call of TRY in the place of each TryExpr in v.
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
	case reflect.Pointer:
		replaceTry(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			replaceTry(v.Field(i))
		}
	case reflect.Slice:
		for i := range v.Len() {
			replaceTry(v.Index(i))
		}
	}
}

// checkParse parses an expression and checks the error it gives, if any,
// whether the parser says that it has goty's syntax, and the positions.
func checkParse(t *testing.T, src, wantErr string, goty bool) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "", "package p; var _ =\n"+src+"\n", parser.SkipObjectResolution)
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
	} {
		checkFormatted(t, tt.src, tt.want)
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

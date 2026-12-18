package syntax_test

import (
	"go/token"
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
		file, err := parser.ParseFile(token.NewFileSet(), "", "package p; var _ =\n"+tt.src+"\n", parser.SkipObjectResolution)
		if got := errString(err); tt.err == "" && err != nil || !strings.HasPrefix(got, tt.err) {
			t.Errorf("%s: error %q, want %q", tt.src, got, tt.err)
		}
		if goty := !tt.isGo && strings.Contains(strings.ReplaceAll(tt.src, "func() { if", ""), "if"); file.Goty != goty {
			t.Errorf("%s: File.Goty is %v", tt.src, file.Goty)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if n != nil && (!n.Pos().IsValid() || n.End() < n.Pos()) {
				t.Errorf("%s: %T from %d to %d", tt.src, n, n.Pos(), n.End())
			}
			return true
		})
	}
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
		want := tt.want
		if want == "" {
			want = tt.src
		}
		for _, src := range []string{tt.src, want} {
			got, err := format.Source([]byte(src))
			if err != nil || string(got) != want {
				t.Errorf("format of\n%s\n%v\ngot:\n%s\nwant:\n%s", src, err, got, want)
				break
			}
		}
	}
}

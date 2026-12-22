package syntax_test

import (
	"fmt"
	goparser "go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// TestParseString checks strings with values inside.
func TestParseString(t *testing.T) {
	for _, tt := range []struct {
		src  string // an expression
		want string // the values of its strings, each one with its format
		err  string
	}{
		{src: `$"a"`},
		{src: `$""`},
		{src: "$``"},
		{src: `$"{x}"`, want: `x`},
		{src: `$"hello {name}, {a + b}!"`, want: `name|a + b`},
		{src: `$"{x:.2f} {y:+05d}{z:T}{w:8}{v:-8.3}{u:.f}{t: x}{s:#v}"`, want: `x:.2f|y:+05d|z:T|w:8|v:-8.3|u:.f|t: x|s:#v`},
		{src: `$"{{}} {{{x}}} }}{{"`, want: `x`},
		{src: `$"{{{{{x}"`, want: `x`},
		{src: `$"\"{x}\x7b\u007d\\{y}\n"`, want: `x|y`},
		{src: `$"{ x }{	y	: d}"`, want: `x|y: d`},
		{src: `$"{m["a"]} {f("}", '"', ` + "`\"`" + `)}"`, want: "m[\"a\"]|f(\"}\", '\"', `\"`)"},
		{src: `$"{a[1:2]}{T{a: 1}}{map[string]int{"a": 1}["a"]:d}"`, want: `a[1:2]|T{…}|map[string]int{…}["a"]:d`},
		{src: `$"{if c { 1 } else { 2 }:d} {match x { 1 => "a", _ => "b" }}"`, want: `if c { 1 } else { 2 }:d|match x {…}`},
		{src: `$"{if x := f(); x > 0 { x } else { 1 }:d}"`, want: `if x > 0 { x } else { 1 }:d`},
		{src: `$"{f()? "a"} {g(x => x + 1, (y int) int => { return y })}"`, want: `f()? "a"|g(x => x + 1, (y int) int => {…})`},
		{src: `$"{func() int { for { break }; return 1 }()}"`, want: `(func() int literal)()`},
		{src: `$"a {$"b {c:d} {$"{e}"}"} f"`, want: `$"b {c:d} {$"{e}"}"|c:d|$"{e}"|e`},
		{src: "$\"{$`\"{x}\"`}\"", want: "$`\"{x}\"`|x"},
		{src: "$`a \\ \"{x}\"\n%d {y:x}\n`", want: `x|y:x`},
		{src: "$`{\n\tx\n}{f(\n1,\n2)\n:d}{func() int {\n\treturn 1\n}()}`", want: `x|f(1, 2):d|(func() int literal)()`},
		{src: "$`{$\"a{x}\"}\n`", want: `$"a{x}"|x`},
		{src: "$`{a +\nb}{a.\nb\n\n}{f()?\n}{f()?\n:d}{[]int{1}\r\n\t}{$`{a\n}`\n}`", want: "a + b|a.b|f()?|f()?:d|[]int{…}|$`{a\n}`|a"},
		{src: "[]string{$\"{x}\",\n$\"b\",\n}[0] + $\"{y}\" + \"c\"", want: `x|y`},
		{src: "f()? $\"b {x}\"", want: `x`},
		{src: "match $\"{x}\" { $\"a\" => $\"b{y}\"\n_ => 1 }", want: `x|y`},
		{src: "match *p + $\"{x => 1}\" { _ => 1 }", want: `x => 1`},
		{src: "match -f($\"{x}\", $\"{{\") { $\"b\" => 1; _ => 2 }", want: `x`},
		{src: `$"{x}".y[$"{z}"]`, want: `x|z`},
		{src: "$\"ñ{x}→{y}\"", want: `x|y`},
		{src: `$"a = {x:?} and b = {f()?:$} {y ?? z:?}{u?.v:$}{{?}} ?{$"{w:$}":?}$"`, want: "x:?|f()?:$|y ?? z:?|u?.v:$|$\"{w:$}\":?|w:$"},
		{src: "$`{x:?}\n{y\n:$}\n$1{z}$`", want: `x:?|y:$|z`},

		{src: `$"a`, err: "2:1: string literal not terminated"},
		{src: "$`a\n", err: "2:1: raw string literal not terminated"},
		{src: `$"a {x"`, err: "2:5: this { in a string has no }"},
		{src: `$"a {f("b")"`, err: "2:5: this { in a string has no }"},
		{src: `$"a {x`, err: "2:5: this { in a string has no }"},
		{src: "$\"a {x\n}\"", err: "2:5: this { in a string has no }"},
		{src: "$\"a {f(x\n)}\"", err: "2:5: this { in a string has no }"},
		{src: "$`a {x\n", err: "2:5: this { in a string has no }"},
		{src: "$\"a {$\"b {x\n}\"}\"", err: "2:5: this { in a string has no }"},
		{src: `$"a {x:d"`, err: "2:5: this { in a string has no }"},
		{src: "$\"a {x:d\n}\"", err: "2:5: this { in a string has no }"},
		{src: "$`{f\n(g())}`", err: "2:5: expected '}' after a value in a string, found newline"},
		{src: "$`{a\n+ b}`", err: "2:5: expected '}' after a value in a string, found newline"},
		{src: "$`{a\n.b}`", err: "2:5: expected '}' after a value in a string, found newline"},
		{src: "$`{f()?\n\"b\"}`", err: "2:8: expected '}' after a value in a string, found newline"},
		{src: "$`{$\"a\"\n\"b\"}`", err: "2:8: expected '}' after a value in a string, found newline"},
		{src: "$`{if a { b }\nelse { c }}`", err: "2:14: the else of an if expression must be on the line of the } before it"},
		{src: `$"a } b"`, err: "2:5: a } in a string with values is written }}"},
		{src: `$"{x}}"`, err: "2:6: a } in a string with values is written }}"},
		{src: `$"{}"`, err: "2:3: expected a value in the braces of a string: a brace is written {{"},
		{src: `$"a {:d}"`, err: "2:5: expected a value in the braces of a string: a brace is written {{"},
		{src: `$"{x:}"`, err: "2:6: the format of a value in a string is as those of package fmt, without the %, such as .2f or 5d"},
		{src: `$"{x:%d}"`, err: "2:6: the format of a value in a string is as those of package fmt"},
		{src: `$"{x:dd}"`, err: "2:6: the format of a value in a string is as those of package fmt"},
		{src: `$"{x:??}"`, err: "2:6: the format of a value in a string is as those of package fmt"},
		{src: `$"{x:$1}"`, err: "2:6: the format of a value in a string is as those of package fmt"},
		{src: `$"{x: ?}"`, err: "2:6: the format of a value in a string is as those of package fmt"},
		{src: `$"{x:?d}"`, err: "2:6: the format of a value in a string is as those of package fmt"},
		{src: `$"a {x:$"`, err: "2:5: this { in a string has no }"},
		{src: `$"a {x:?`, err: "2:5: this { in a string has no }"},
		{src: `$"{:?}"`, err: "2:3: expected a value in the braces of a string: a brace is written {{"},
		{src: `$"{x:*d}"`, err: "2:6: the format of a value in a string is as those of package fmt"},
		{src: `$"{x:[1]d}"`, err: "2:6: the format of a value in a string is as those of package fmt"},
		{src: `$"{x:{w}d}"`, err: "2:6: the format of a value in a string cannot have braces"},
		{src: `$"{x y}"`, err: "2:6: expected '}' after a value in a string, found y"},
		{src: `$"{x, y}"`, err: "2:5: expected '}' after a value in a string, found ','"},
		{src: `$"{x = y}"`, err: "2:6: expected '==', found '='"},
		{src: `$"{x := y}"`, err: "2:6: expected '}' after a value in a string, found ':='"},
		{src: `$"{x:=d}"`, err: "2:5: expected '}' after a value in a string, found ':='"},
		{src: `$"{e:+w}"`, err: "2:6: the format w has no flags, width or precision: it is {err:w}"},
		{src: `$"{e:5w}"`, err: "2:6: the format w has no flags, width or precision"},
		{src: `$"{f(x}"`, err: "2:7: missing ',' in argument list"},
		{src: `$"{a +}"`, err: "2:7: expected operand, found '}'"},
		{src: `$"{a +:d}"`, err: "2:7: expected operand, found ':'"},
		{src: `$"{a.}"`, err: "2:6: expected selector or type assertion, found '}'"},
		{src: `$"{return x}"`, err: "2:4: expected operand, found 'return'"},
		{src: `$"{a // b}"`, err: "2:6: a value in a string cannot have comments"},
		{src: "$`{a /* b */}`", err: "2:6: a value in a string cannot have comments"},
		{src: `$"\q"`, err: "2:4: unknown escape sequence"},
		{src: `$"{x}\q"`, err: "2:7: unknown escape sequence"},
		{src: `$"{x}" "a"`, err: "2:8: expected ';', found \"a\""},
		{src: `$"a" $"{b}"`, err: "2:6: expected ';', found a string"},
	} {
		f := checkParse(t, tt.src, tt.err, true)
		if f == nil {
			continue
		}
		src := "package p; var _ =\n" + tt.src + "\n"
		var got []string
		ast.Inspect(f, func(n ast.Node) bool {
			x, ok := n.(*ast.StringExpr)
			if !ok {
				return true
			}
			if text := src[x.Pos()-1 : x.End()-1]; text != x.Text || !strings.HasPrefix(text, "$") || text[1] != text[len(text)-1] || x.IsRaw() != (text[1] == '`') {
				t.Errorf("%s: a string is at %s, and its text is %s", tt.src, text, x.Text)
			}
			return true
		})
		ast.Inspect(f, func(n ast.Node) bool {
			x, ok := n.(*ast.StringExpr)
			if !ok {
				return true
			}
			for _, v := range x.Values {
				open, end := src[v.Lbrace-1], src[v.Rbrace-1]
				if open != '{' || end != '}' || v.X.Pos() <= v.Lbrace || v.X.End() > v.Rbrace {
					t.Errorf("%s: value at %s", tt.src, src[v.Lbrace-1:v.Rbrace])
				}
				s := types.ExprString(v.X)
				if v.Colon.IsValid() {
					if s += ":" + v.Format; src[v.Colon-1:v.Rbrace-1] != ":"+v.Format {
						t.Errorf("%s: format at %s", tt.src, src[v.Colon-1:v.Rbrace-1])
					}
				}
				got = append(got, s)
			}
			return true
		})
		if got := strings.Join(got, "|"); got != tt.want && !sameValues(got, tt.want) {
			t.Errorf("%s: values %s, want %s", tt.src, got, tt.want)
		}
	}
	// A "$" is nothing else.
	for _, src := range []string{"$", "$ \"a\"", "$x", "$'a'"} {
		checkParse(t, src, "2:1: illegal character U+0024 '$'", false)
	}
}

// sameValues reports whether got and want are the same in another order: that of
// a string in another depends on how they are found.
func sameValues(got, want string) bool {
	count := make(map[string]int)
	for _, s := range strings.Split(got, "|") {
		count[s]++
	}
	for _, s := range strings.Split(want, "|") {
		count[s]--
	}
	for _, n := range count {
		if n != 0 {
			return false
		}
	}
	return true
}

// TestFormatString is like TestFormatIfExpr. The strings stay as they are.
func TestFormatString(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`x := $"a {b}"`, ""},
		{`x:=$"a {b+c :.2f} {f( x,1 )}{{}}"+d`, `x := $"a {b+c :.2f} {f( x,1 )}{{}}" + d`},
		{"f($`\n  {x}\n\t{ y }\n`,   1)", "f($`\n  {x}\n\t{ y }\n`, 1)"},
		{"f($`{ func() int {\nreturn  1 }() }`,   1)", "f($`{ func() int {\nreturn  1 }() }`, 1)"},
		{"x := []string{\n$\"a\", // a\n$\"{b} c\", // b\n}", "x := []string{\n\t$\"a\",     // a\n\t$\"{b} c\", // b\n}"},
		{"f()?   $\"a {b}\"", "f()? $\"a {b}\""},
		{"x := match ($\"{a}\") { $\"a\" => 1, _ => 2 }", "x := match $\"{a}\" { $\"a\" => 1, _ => 2 }"},
		{"x := $\"{a}\" // why\ny := $\"b\"", ""},
		{"x := $`a\r\n{b\r\n}{\"c\rd\"}{`e\r`}{$\"f\r{'\r'}\"}`", "x := $`a\n{b\n}{\"c\rd\"}{`e`}{$\"f\r{'\r'}\"}`"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
	if got := fmt.Sprint(types.ExprString(checkParse(t, `a + $"b {c }"`, "", true).Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec).Values[0])); got != `a + $"b {c }"` {
		t.Errorf("ExprString: %s", got)
	}
}

// TestStringLineBreaks checks that a value between back quotes can have a line break in
// the same places as an argument in Go, which is what it is in the translation.
func TestStringLineBreaks(t *testing.T) {
	var good, bad int
	for _, value := range []string{
		"f ( g ( ) )", "a + b * - c", "a . b . c ( )", "a && ! b || c == d", "m [ \"x\" ] [ 1 : 2 ]", "[ ] int { 1 , 2 , }",
		"map [ string ] T { \"a\" : { x : 1 } }", "func ( x int ) int { return x } ( 1 )", "func ( ) { if a { b ( ) } ; c ++ } ( )", "x . ( T )",
		"& T { }", "* p", "<- c", "f [ int , string ] ( a , b ... )", "'a' + 1.5", "( a )", "struct { x int } { 1 }", "`a` + \"b\"",
	} {
		words := strings.Split(value, " ")
		for i := 1; i < len(words); i++ {
			broken := strings.Join(words[:i], " ") + "\n" + strings.Join(words[i:], " ")
			_, want := goparser.ParseFile(token.NewFileSet(), "", "package p\nvar x = y("+broken+")", 0)
			for _, src := range []string{"$`{" + broken + "}`", "$`a{ " + broken + "\n:d} {b\n}`"} {
				_, got := parser.ParseFile(token.NewFileSet(), "", "package p\nvar x = "+src, 0)
				if (got == nil) != (want == nil) {
					t.Errorf("%s: %v; as an argument in Go: %v", src, got, want)
				}
			}
			if want == nil {
				good++
			} else {
				bad++
			}
		}
	}
	if good < 50 || bad < 50 {
		t.Errorf("%d line breaks are right, and %d wrong", good, bad)
	}
}

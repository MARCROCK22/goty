package lsp

import (
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestConvertRawText checks the conversion of a string of several lines between back quotes to one
// between """. In the sources a ' is a back quote, and the cursor is at the "|".
func TestConvertRawText(t *testing.T) {
	const same = "" // not converted
	for _, test := range []struct{ name, src, want string }{
		{"a constant", "const c = 'a|\n  b\n'", "const c = \"\"\"\n\ta\n\t  b\n\t\"\"\""},
		{"without a line break at the end", "const c = 'a|\n  b'", "const c = \"\"\"\n\ta\n\t  b\"\"\""},
		{"with one at the beginning", "const c = '|\na\n'", "const c = \"\"\"\n\n\ta\n\t\"\"\""},
		{"an indentation", "const c = '|\n\ta\n\t\tb\n'", "const c = \"\"\"\n\n\t\ta\n\t\t\tb\n\t\"\"\""},
		{"blank lines", "const c = 'a|\n\n\nb\n\n'", "const c = \"\"\"\n\ta\n\n\n\tb\n\n\t\"\"\""},
		{"only a line break", "const c = '|\n'", "const c = \"\"\"\n\n\t\"\"\""},
		{"quotes", "const c = 'a| \"b\" \"\"\n\\n \"'", "const c = \"\"\"\n\ta \"b\" \"\"\n\t\\n \"\"\"\""},
		{"in a function", "func f() {\n\tprint(1, '|a\nb\n')\n}", "func f() {\n\tprint(1, \"\"\"\n\t\ta\n\t\tb\n\t\t\"\"\")\n}"},
		{"values", "func f(n int) string {\n\treturn $'a {n} {{\n  {|n:d} \"\n{n}\n'\n}", same},
		{"the text around a value", "func f(n int) string {\n\treturn $'a| {n} {{\n  {n:d} \"\n{n}\n'\n}", "func f(n int) string {\n\treturn $\"\"\"\n\t\ta {n} {{\n\t\t  {n:d} \"\n\t\t{n}\n\t\t\"\"\"\n}"},
		{"a value in lines", "func f(n int) string {\n\treturn $'a|\n{max(\n\t\tn,\n\t\t2)}\n'\n}", "func f(n int) string {\n\treturn $\"\"\"\n\t\ta\n\t\t{max(\n\t\tn,\n\t\t2)}\n\t\t\"\"\"\n}"},
		{"in a value", "func f() string {\n\treturn $'a\n{len('b|\nc')}\n'\n}", "func f() string {\n\treturn $'a\n{len(\"\"\"\n\tb\n\tc\"\"\")}\n'\n}"},
		{"a pattern", "func f(s string) bool {\n\treturn s is $'a|\n{_}\n'\n}", "func f(s string) bool {\n\treturn s is $\"\"\"\n\t\ta\n\t\t{_}\n\t\t\"\"\"\n}"},
		{"tabs and spaces after the indentation", "const c = '\ta|\n  b\n'", "const c = \"\"\"\n\t\ta\n\t  b\n\t\"\"\""},

		{"one line", "const c = 'a|b'", same},
		{"another string", "const c = \"a|\\nb\"", same},
		{"a line of blanks", "const c = 'a|\n \nb\n'", same},
		{"blanks before the end", "const c = 'a|\n\t'", same},
		{"all the lines with an indentation", "const c = '\ta|\n\tb'", same},
		{"tabs and spaces", "const c = '\ta|\n  b'", same},
		{"three quotes", "const c = 'a|\n\"\"\"\n'", same},
		{"quotes at the end", "const c = 'a|\n\"\"\"'", same},
		{"a tag", "type T struct {\n\tA int 'a|:\"b\"\n'\n}", same},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := func(s string) string { return "package p\n\n" + strings.ReplaceAll(s, "'", "`") + "\n" }
			got := editAt(t, source(test.src), func(f *transpile.Source, at token.Pos, _ *transpile.Types) []offsetEdit {
				if e := findRawText(f.AST, at, at); e != nil {
					return convertRawText(e, f)
				}
				return nil
			})
			if test.want == "" && got != "" || test.want != "" && got != source(test.want) {
				t.Errorf("got\n%s\nwant\n%s", got, source(test.want))
			}
		})
	}
}

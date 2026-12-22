package syntax_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// These tests check the parser and the printer on the literals of several lines. In their
// code, ' is a quote, and › a tab.

var blockChars = strings.NewReplacer("'", `"`, "›", "\t")

func TestParseBlock(t *testing.T) {
	const (
		first   = `the text of a """ begins on the line after it`
		noEnd   = `string literal between """ not terminated`
		noBrace = "this { in a string has no }"
		spaces  = "the indentation of this line has a space where that of the lines before it has a tab"
	)
	for _, tt := range []struct {
		src  string // an expression
		want string // the literals between """, without their indentation, and the values in them
		err  string
	}{
		{src: "'''\n›a\n›'''", want: `"a\n"`},
		{src: "'''\n›a'''", want: `"a"`},
		{src: "'''\n›'a''''", want: `"\"a\""`},
		{src: "f('''\n››a\n›››\\n `b`\n››''', 'c', '''\n››d\n››''')", want: `"a\n\t\\n ` + "`b`" + `\n"|"d\n"`},
		{src: "'''\r\n››a\r\n\r\n››b\r\n››'''", want: `"a\n\nb\n"`},
		{src: "'''\n›  a\n›››b\n›c'''", want: `"  a\n\t\tb\nc"`}, // no matter which line is first
		{src: "'''\n›c\n›››b\n›  a\n›'''", want: `"c\n\t\tb\n  a\n"`},
		{src: "'''\n›a\n›''' + '''\n›b''' == 'c'", want: `"a\n"|"b"`},
		{src: "'''\n›a'''[1:2]", want: `"a"`},
		{src: "match x { '''\n›a''' => 1, _ => 2 }", want: `"a"`},
		{src: "f()? '''\n›a'''", want: `"a"`},
		{src: "[]string{\n›'''\n››a''',\n›'''\n››b\n››''',\n}", want: `"a"|"b\n"`},

		{src: "$'''\n›a {x} b\n›'''", want: `"a "{x}" b\n"`},
		{src: "$'''\n››{x:.2f} 'a' {{b}}\n›››{y}{z}\n››'''", want: `""{x:.2f}" \"a\" {b}\n\t"{y}""{z}"\n"`},
		{src: "$'''\n›select {id:?},\n›{f(\n›››1,\n›››y)}\n›'''", want: `"select "{id:?}",\n"{f(1, y)}"\n"`},
		{src: "$'''\n›a {f('''\n››b {\n››''')} c\n›'''", want: `"a "{f("b {\n")}" c\n"|"b {\n"`},
		{src: "$'''\n››{g($'''\n›››b{x}\n››››'''):q}'''", want: `""{g($"b{x}\n"):q}""|"b"{x}"\n"`},
		{src: "$'''\n›{f()? '''\n›a\n›'''}\n›{f() ?? '''\n›b'''}'''", want: `""{f()? "a\n"}"\n"{f() ?? "b"}""|"a\n"|"b"`},
		{src: "$`{'''\n›a\n›'''} b`", want: `"a\n"`},
		{src: "match x { $'''\n›a {b int}\n›c''' => 1, _ => 2 }", want: `"a "{b int}"\nc"`},

		{src: "''''''", err: "2:4: " + first},
		{src: "'''a'''", err: "2:4: " + first},
		{src: "'''  a\n›b\n›'''", err: "2:6: " + first},
		{src: "$'''{x}\n›b\n›'''", err: "2:5: " + first},
		{src: "f('''\n››a\n  b\n››''')", err: "4:1: " + spaces},
		{src: "f($'''\n››{a}\n›  b\n››''')", err: "4:2: " + spaces},
		{src: "'''\n› a\n››b'''", err: "4:2: the indentation of this line has a tab where that of the lines before it has a space"},
		{src: "'''\n›› a\n›b\n  ››c\n››d'''", err: "5:1: " + spaces},
		{src: "'''", err: "2:1: " + noEnd},
		{src: "'''\n›a", err: "2:1: " + noEnd},
		{src: "f('''\n)", err: "2:3: " + noEnd},
		{src: "$'''\n›a", err: "2:1: " + noEnd},
		{src: "$'''\n›a {x\n›b\n›'''", err: "3:4: " + noBrace},
		{src: "$'''\n›a {x'''", err: "3:4: " + noBrace},
		{src: "$'''\n›a {f(x\n›b\n›'''", err: "3:4: " + noBrace},
		{src: "$'''\n›a {x\n›'''\n›+ b", err: "3:4: " + noBrace},
		{src: "$'''\n›a {\n›''' + b", err: "3:4: " + noBrace},
		{src: "$'''\n›a {x:\n›''' + b", err: "3:4: " + noBrace},
		{src: "f($'''\n›a {g(\n›''')", err: "3:4: " + noBrace},
		{src: "f($'''\n›a {x\n) + b", err: "3:4: " + noBrace},
		{src: "f($'''\n›a {f($'''\n››b {x\n››''')}\n›''')", err: "4:5: " + noBrace},
		{src: "f('''\n\n›a\n››b\n\n)", err: "2:3: " + noEnd},
		{src: "f($'''\n\n›a {x}\n››b\n\n)", err: "2:3: " + noEnd},
		{src: "$'''\n›a {}\n›'''", err: "3:4: expected a value in the braces of a string: a brace is written {{"},
		{src: "$'''\n›a } b\n›'''", err: "3:4: a } in a string with values is written }}"},
		{src: "$'''\n›{x:%d}\n›'''", err: "3:5: the format of a value in a string is as those of package fmt"},
		{src: "'''\n›a\n›''''''", err: "4:7: string literal not terminated"}, // two of them are of the text
		{src: "'''\n›a''' 'b'", err: `3:7: expected ';', found "b"`},
	} {
		src, want := blockChars.Replace(tt.src), strings.ReplaceAll(tt.want, "›", "\t")
		file := checkParse(t, src, tt.err, true)
		if file == nil {
			continue
		}
		var got []string
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.BasicLit:
				if n.Block != nil {
					got = append(got, n.Value)
					if s := string(n.Block.Source); int(n.End()-n.Pos()) != len(s) || !strings.HasPrefix(s, `"""`) {
						t.Errorf("%s: the source of a literal is %q", src, s)
					}
				}
			case *ast.StringExpr:
				if n.Block != nil {
					got = append(got, blockString(n))
				}
			}
			return true
		})
		if got := strings.Join(got, "|"); got != want {
			t.Errorf("%s: got %s, want %s", src, got, want)
		}
	}

	for _, tt := range []struct{ src, err string }{
		{"import '''\n›fmt'''", "2:8: the path of an import cannot be between \"\"\""},
		{"type T struct {\n›a int '''\n››json:'a'\n››'''\n}", "3:8: the tag of a field cannot be between \"\"\""},
	} {
		checkParseFile(t, blockChars.Replace(tt.src), tt.err, true)
	}
}

// blockString returns the texts of x and its values.
func blockString(x *ast.StringExpr) string {
	var b strings.Builder
	for i := range len(x.Values) + 1 {
		b.WriteString(types.ExprString(&ast.BasicLit{Value: quote(x.TextBefore(i))}))
		if i < len(x.Values) {
			v := x.Values[i]
			value := types.ExprString(v.X)
			if s, ok := v.X.(*ast.CallExpr); ok && len(s.Args) == 1 {
				if arg, ok := s.Args[0].(*ast.StringExpr); ok {
					value = types.ExprString(s.Fun) + "($" + strings.NewReplacer(`""`, "", `"{`, "{", `}"`, "}").Replace(blockString(arg)) + ")"
				}
			}
			if v.Colon.IsValid() {
				value += ":" + v.Format
			}
			b.WriteString("{" + value + "}")
		}
	}
	return b.String()
}

func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(s) + `"`
}

// TestFormatBlock checks that the lines of a text move with the code, and that it stays the same.
func TestFormatBlock(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"x := '''\n›a\n›'''", ""},
		{"x:='''  \n›››a\n››››b\n›››'''", "x := '''\n›a\n››b\n›'''"},
		{"x := '''\na\n  b\n\n   \n'''", "x := '''\n›a\n›  b\n\n\n›'''"},
		{"x := '''\n››a\n››b'''", "x := '''\n›a\n›b'''"},
		{"x := '''\n››a  \n'''", "x := '''\n›››a  \n›'''"},
		{"x := '''\n›a\n›››'''", "x := '''\n›a\n›'''"},
		{"x := '''\r\n  a\r\n  '''", "x := '''\n›a\n›'''"},
		{"if c {\nx = '''\n›a\n›'''\n}", "if c {\n›x = '''\n››a\n››'''\n}"},
		{"f('''\na\n''', '''\nb\n''')", "f('''\n›a\n›''', '''\n›b\n›''')"},
		{"f(\n'''\na\n''',\n'''\nb\n''')", "f(\n›'''\n››a\n››''',\n›'''\n››b\n››''')"},
		{"x := a+\n'''\nb'''", "x := a +\n›'''\n››b'''"},
		{"x := `\n›` + '''\n›››b'''", "x := `\n›` + '''\n›b'''"},
		{"m := map[string]string{\n'a': '''\n›a\n›''', // the first one\n'bcd': 'e', // the other\n}",
			"m := map[string]string{\n›'a': '''\n››a\n››''', // the first one\n›'bcd': 'e', // the other\n}"},
		{"switch s {\ncase '''\na''':\n}", "switch s {\ncase '''\n›a''':\n}"},

		// The code in the values moves too, but for the text of other literals.
		{"x := $'''\n›››a { b }\n›››'''", "x := $'''\n›a { b }\n›'''"},
		{"x := $'''\n›››a {if c {\n›››››b\n›››} else {\n›››››d\n›››}}\n›››'''", "x := $'''\n›a {if c {\n›››b\n›} else {\n›››d\n›}}\n›'''"},
		{"x := $'''\n›››a {f(`\n›››b`, '''\n››››c\n››››''', '''\n››d\n››''')}\n›››'''", "x := $'''\n›a {f(`\n›››b`, '''\n››c\n››''', '''\n››d\n››''')}\n›'''"},
		{"x := $'''\n›››{f($'''\n››››c {g(\n››››d)}\n››››''',\n›››2)}\n›››'''", "x := $'''\n›{f($'''\n››c {g(\n››d)}\n››''',\n›2)}\n›'''"},
		{"x := $'''\n›››{f($`c {g(\n›››d)}\n›››e`)}\n›››'''", "x := $'''\n›{f($`c {g(\n›d)}\n›››e`)}\n›'''"},
	} {
		checkFormatted(t, blockChars.Replace(tt.src), blockChars.Replace(tt.want))
	}
}

package types_test

import (
	"go/constant"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// TestBlockType tests that a literal between """ is an untyped constant, as any other of a
// string, and that one with values is a string that is not a constant. In the code of these tests,
// ' is a quote, and › a tab.
func TestBlockType(t *testing.T) {
	chars := strings.NewReplacer("'", `"`, "›", "\t")
	for _, test := range []struct{ code, want string }{
		{"const x = '''\n›a\n›  `b`\n›'''; s = x", "a\n  `b`\n"},
		{"type id string; var x id = '''\n›a\\n'''; _ = x", `a\n`},
		{"const n = len('''\n›abc'''); var _ [n]int = [3]int{}", "abc"},
		{"const x = '''\n›a''' + 'b'; switch s { case 'a', x, 'c': }", "a"},
		{"_ = match s { '''\n›a\n›''' => 1, 'a' => 2, _ => 3 }", "a\n"},
		{"bs = []byte('''\n›a'''); _ = '''\n›a'''[0]", "a"},
	} {
		code := chars.Replace(test.code)
		info, errs := checkGoty(t, code)
		if errs != nil {
			t.Errorf("%s:\n\t%v", code, errs)
			continue
		}
		ast.Inspect(info.file, func(n ast.Node) bool {
			if x, ok := n.(*ast.BasicLit); ok && x.Block != nil {
				if tv := info.info.Types[x]; tv.Value == nil || constant.StringVal(tv.Value) != test.want {
					t.Errorf("%s: %s is %v, want %q", code, x.Block.Source, tv, test.want)
				}
			}
			return true
		})
	}

	for _, test := range []struct{ code, want string }{
		{"i = '''\n›a\n›'''", `1:5: cannot use "a\n" (untyped string constant) as int value in assignment`},
		{"const x = $'''\n›a\n›'''", `1:11: $"a\n" (value of type string) is not constant`},
		{"_ = $'''\n›{i} 'b' {{\n›{nope:q}\n›''' + i", `3:3: undefined: nope; 1:5: invalid operation: $"{i} \"b\" {{\n{nope:q}\n" + i (mismatched types string and int)`},
		{"switch s { case 'a\\n', '''\n›a\n›''': }", `1:24: duplicate case "a\n" (constant of type string) in expression switch`},
		{"_ = match s { 'a\\n' => 1, '''\n›a\n›''' => 2, _ => 3 }", `1:27: duplicate pattern "a\n" in match expression`},
		{"_ = match s { '''\n›a\n›''' => 1 }", "1:5: match is not exhaustive: missing _"},
		{"_ = match s { $'''\n›a\n›{x int}''' => x, _ => 1 } + nope", "3:30: undefined: nope"},
	} {
		code := chars.Replace(test.code)
		_, errs := checkGoty(t, code)
		if got := strings.Join(errs, "; "); !strings.HasPrefix(got, test.want) {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", code, got, test.want)
		}
	}
}

// TestBlockQuery tests that a query between """ has arguments, and the errors in its text.
func TestBlockQuery(t *testing.T) {
	for _, test := range []struct{ text, want string }{
		{"\n\tselect {columns} -- it's all\n\tfrom t\n\twhere id = {id:?}\n\t", ""},
		{"\n\tselect 1\n\twhere name like '%{name:?}%'\n\t", "3:21: name is in a text of the query, where the database takes ? as such, and not as an argument"},
		{"\n\tselect 1\n\twhere id = {id}\n\t", "3:14: a value in a query needs a format"},
	} {
		_, errs := checkGotySrc(t, "package p\nfunc _() {\n//line f:1:1\ndb.Query($\"\"\""+test.text+"\"\"\") }"+queryDecls+"\n")
		if got := strings.Join(errs, "; "); !strings.HasPrefix(got, test.want) || test.want == "" && got != "" {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.text, got, test.want)
		}
	}
}

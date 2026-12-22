package syntax_test

import (
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
)

// TestParseEnumAttributes checks the attributes of enums and of their variants, and
// the syntax errors.
func TestParseEnumAttributes(t *testing.T) {
	for _, tt := range []struct {
		src  string
		want []string // the attributes of each enum or variant that has them
		err  string
	}{
		{"@[flag]\nenum E { A }", []string{"E flag"}, ""},
		{"@[flag, json] enum E { A }", []string{"E flag json"}, ""},
		{"@[\n\tflag,\n\tjson: 1,\n]\n\nenum E { A }", []string{"E flag json:1"}, ""},
		{"// Doc.\n@[flag] // why\n// more\nenum E { A }", []string{"E flag"}, ""},
		{"enum E { A @[json: \"a\"], B, C @[x, y]; D = 1 @[json: `d`] }", []string{"A json:\"a\"", "C x y", "D json:`d`"}, ""},
		{"enum E {\n\tA @[a] // c\n\tB(x int) @[b]\n\tC = F(1) @[c]\n}", []string{"A a", "B b", "C c"}, ""},
		{"@[a]\nenum E int { A @[b] }\n\n@[c]\nenum F { B }", []string{"E a", "A b", "F c"}, ""},
		{"@[a]\nenum E[T any] {\n\tA(x T) @[b],\n}", []string{"E a", "A b"}, ""},

		{"@[a]\n@[b]\nenum E { A }", nil, "2:1: all the attributes of an enum must be in one list: @[a, b]"},
		{"@[a] @[b] enum E { A }", nil, "1:16: all the attributes of an enum must be in one list: @[a, b]"},
		{"@[a]; enum E { A }", nil, "1:11: attributes must come before a type or an enum outside functions, or after a field or a variant, on its line"},
		{"@[a]\nvar x int", nil, "1:11: attributes must come before a type or an enum outside functions, or after a field or a variant, on its line"},
		{"@[a]\n", nil, "1:11: attributes must come before a type or an enum outside functions, or after a field or a variant, on its line"},
		{"@[a]\nenum E", nil, "2:7: expected '{' before the variants, found newline"},
		{"@[]\nenum E { A }", nil, "1:13: missing the name of an attribute"},
		{"@[\nenum E { A }", nil, "2:1: expected name of an attribute, found 'enum', a keyword of goty"},
		{"@[a, \nenum E { A }", nil, "2:1: expected ',' or ] in a list of attributes, found 'enum', a keyword of goty"},
		{"@[a\nenum E { A }", nil, "1:14: missing ',' or ] before newline in a list of attributes"},
		{"func f() {\n\t@[a]\n\tenum E { A }\n}", nil, "3:2: enums can only be declared outside functions"},
		{"func f() {\n\t@[a]\n\tx := 1\n}", nil, "2:2: attributes must come before a type or an enum outside functions, or after a field or a variant, on its line"},

		{"enum E { A @[a] @[b], B }", nil, "1:27: all the attributes of a variant must be in one list: @[a, b]"},
		{"enum E { A @[a] = 1, B }", nil, "1:27: the value of a variant must come before its attributes"},
		{"enum E { @[a] A, B }", nil, "1:20: attributes must come after the variant, on its line"},
		{"enum E {\n\tA\n\t@[a]\n\tB\n}", nil, "3:2: attributes must come after the variant, on its line"},
		{"enum E {\n\tA,\n\tB,\n\t@[a]\n}", nil, "4:2: attributes must come after the variant, on its line"},
		{"enum E {\n\tA\n@[a]\nenum F { B }", nil, "3:1: expected '}' after the variants, found '@['"},
		{"enum E { A @[a }", nil, "1:26: expected ',' or ] in a list of attributes, found '}'"},
		{"enum E { A @[a] B }", nil, "1:27: expected ',', newline or '}' after a variant, found B"},
	} {
		src := "package p;" + tt.src
		f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.AllErrors)
		if tt.err != "" {
			if err == nil || !strings.HasPrefix(err.Error(), tt.err) || strings.Contains(err.Error(), "more error") {
				t.Errorf("%s: error %v, want %s", tt.src, err, tt.err)
			}
			if n := strings.Count(tt.src, "enum E {"); err != nil && n > 0 && !strings.Contains(tt.src, "func") && !slices.ContainsFunc(f.Decls, isEnum) {
				t.Errorf("%s: the enum is missing", tt.src)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}
		var got []string
		add := func(n ast.Node, name *ast.Ident, list *ast.Attributes) {
			if list == nil {
				return
			}
			if list.Pos() < n.Pos() || n.End() < list.End() || src[list.Pos()-1:list.Pos()+1] != "@[" || src[list.End()-2] != ']' {
				t.Errorf("%s: the attributes of %s are from %d to %d", tt.src, name.Name, list.Pos(), list.End())
			}
			text := name.Name
			for _, a := range list.List {
				text += " " + a.Name.Name
				if a.Value != nil {
					text += ":" + src[a.Value.Pos()-1:a.Value.End()-1]
				}
			}
			got = append(got, text)
		}
		visited := 0
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.EnumDecl:
				add(n, n.Name, n.Attrs)
			case *ast.Variant:
				add(n, n.Name, n.Attrs)
			case *ast.Attributes:
				visited++
			}
			return true
		})
		if !slices.Equal(got, tt.want) || visited != len(got) {
			t.Errorf("%s: the attributes are %q (%d), want %q", tt.src, got, visited, tt.want)
		}
	}
}

func isEnum(d ast.Decl) bool {
	_, ok := d.(*ast.EnumDecl)
	return ok
}

// TestFormatEnumAttributes is like TestFormatIfExpr.
func TestFormatEnumAttributes(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"@[flag, json]\nenum Perm uint8 { Read, Write }", ""},
		{"@[ flag,json ]  enum Perm uint8 { Read,Write }", "@[flag, json]\nenum Perm uint8 { Read, Write }"},
		{"@[\n\tflag,\n\tjson,\n]\n\n\nenum Perm { Read }", "@[flag, json]\nenum Perm { Read }"},
		{"@[\n\tflag, // why\n\tjson,\n]\nenum Perm { Read }", ""},
		{"// Doc.\n@[flag]\nenum Perm { Read }", ""},
		{"// Doc.\n@[flag] // bits\n// More.\nenum Perm { Read }", ""},
		{"@[flag]\n\n// Doc.\nenum Perm { Read }", ""},
		{"@[flag] /* a */ enum Perm { Read }", "@[flag] /* a */\nenum Perm { Read }"},
		{"type A int\n@[flag]\nenum Perm { Read }\n@[flag]\nenum B { Read }", "type A int\n\n@[flag]\nenum Perm { Read }\n\n@[flag]\nenum B { Read }"},
		{"enum E { A   @[json:\"a\"],B, C=1 @[ x ] }", "enum E { A @[json: \"a\"], B, C = 1 @[x] }"},
		{"enum E { A /* a */, Bad @[json: \"b\"], C = 1 /* c */,\nD }",
			"enum E {\n\tA       /* a */\n\tBad     @[json: \"b\"]\n\tC   = 1 /* c */\n\tD\n}"},
		{"enum E {\nAdmin @[json: \"admin\"]\nMe @[json:\"me\"]\nGuest\n}", "enum E {\n\tAdmin @[json: \"admin\"]\n\tMe    @[json: \"me\"]\n\tGuest\n}"},
		{"enum E {\nAdmin = 1 @[json: \"admin\"] // a\nMe = 20 // b\nGuest // c\nX @[y] // d\n}", "enum E {\n\tAdmin = 1  @[json: \"admin\"] // a\n\tMe    = 20                  // b\n\tGuest                       // c\n\tX          @[y]             // d\n}"},
		{"enum E {\n\t// Doc.\n\tA @[a]\n\n\t// Doc.\n\tBcd @[b]\n}", "enum E {\n\t// Doc.\n\tA @[a]\n\n\t// Doc.\n\tBcd @[b]\n}"},
		{"enum E {\n\tA(x int) @[a]\n\tBcd @[b]\n}", "enum E {\n\tA(x int) @[a]\n\tBcd      @[b]\n}"},
		{"enum E {\n\tA @[\n\t\ta, // why\n\t\tb,\n\t] // c\n\tBcd @[b]\n}", ""},
	} {
		want := tt.want
		if want == "" {
			want = tt.src
		}
		got, err := format.Source([]byte("package p\n\n" + tt.src + "\n"))
		if err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}
		if got := strings.TrimSuffix(strings.TrimPrefix(string(got), "package p\n\n"), "\n"); got != want {
			t.Errorf("%s: formatted as\n%s\nwant\n%s", tt.src, got, want)
		}
		if again, err := format.Source(got); err != nil || string(again) != string(got) {
			t.Errorf("%s: formatted again as\n%s\nerror %v", tt.src, again, err)
		}
	}
}

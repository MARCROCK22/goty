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

// TestParseField checks the default values and the attributes of the fields of a
// struct, and the syntax errors. In the sources, a ";" is also a line break.
func TestParseField(t *testing.T) {
	for _, tt := range []struct {
		src  string
		want []string // what the fields have after their types
		err  string
	}{
		{"type T struct { A int = 1 }", []string{"A =1"}, ""},
		{"type T struct { A int = 1; B, C string; D time.Duration = 2 * x.Y `t` @[required] }", []string{"A =1", "D =2 * x.Y `t` required"}, ""},
		{"type T struct { A int @[required]; B, C int `t` @[a, b: 1, c: \"x\" + y] }", []string{"A required", "B C `t` a b:1 c:\"x\" + y"}, ""},
		{"type T struct { A @[a]; *B @[b]; p.C @[c]; *p.D `t` @[d]; E[int] @[e]; F[int, string] @[f] }", []string{" a", " b", " c", " `t` d", " e", " f"}, ""},
		{"type T struct { A [2]int = x @[a]; B []int = nil; C [n]int @[c] }", []string{"A =x a", "B =nil", "C c"}, ""},
		{"type T struct { A string = \"x\" \"tag\" }", []string{"A =\"x\" \"tag\""}, ""},
		{"type T struct { A struct { B int = 1 } @[a] }", []string{"A a", "B =1"}, ""},
		{"func f() { for _, x := range []struct{ A int = 1 }{{}, {2}} {}; if (struct{ B int @[b] }{}).B == 1 {} }", []string{"A =1", "B b"}, ""},
		{"type T struct { A int @[\n\ta,\n\tb,\n]; B int = /* c */ 1 +\n\t2 }", []string{"A a b", "B =1 +\n\t2"}, ""},
		{"type T struct { A int @[a, b,] }", []string{"A a b"}, ""},

		{"type T struct { A, B int = 1 }", nil, "1:36: a default value is for one field, which needs its own type"},
		{"type T struct { A = 1 }", nil, "1:29: a default value must come after the name and the type of its field"},
		{"type T struct { *A = nil }", nil, "1:30: a default value must come after the name and the type of its field"},
		{"type T struct { p.A = 1 }", nil, "1:31: a default value must come after the name and the type of its field"},
		{"type T struct { A int =\n\t1 @[a]; B int }", nil, "1:34: missing the default value, which must be on the line of the '='"},
		{"type T struct { A int =\n\t-x.Y\n}", nil, "1:34: missing the default value, which must be on the line of the '='"},
		{"type T struct { A int = // 1\n\tB int }", nil, "1:34: missing the default value, which must be on the line of the '='"},
		{"type T struct { A int = p.\n\tB int }", nil, "1:37: expected selector"},
		{"type T struct { A int = ; B int }", nil, "1:35: expected operand, found ';'"},
		{"type T struct { A int = }", nil, "1:35: expected operand, found '}'"},
		{"type T struct { A int `t` = 1; B int }", nil, "1:37: the default value of a field must come before its tag"},
		{"type T struct { A int @[a] = 1; B int }", nil, "1:38: the default value of a field must come before its attributes"},
		{"type T struct { A int @[a] `t`; B int }", nil, "1:38: the tag of a field must come before its attributes"},
		{"type T struct { A int @[a] @[b]; B int }", nil, "1:38: all the attributes of a field must be in one list: @[a, b]"},
		{"type T struct { A int = 1 = 2; B int }", nil, "1:37: expected '==', found '='"},
		{"type T struct { @[a]; A int }", nil, "1:27: attributes must come after the field, on its line"},
		{"type T struct { @[a] A int }", nil, "1:27: attributes must come after the field, on its line"},
		{"type T struct { B int; @[a]; A int }", nil, "1:34: attributes must come after the field, on its line"},
		{"type T struct { A int @[] }", nil, "1:35: missing the name of an attribute"},
		{"type T struct { A int @[\"a\"]; B int }", nil, "1:35: expected name of an attribute, found \"a\""},
		{"type T struct { A int @[a b]; B int }", nil, "1:37: expected ',' or ] in a list of attributes, found b"},
		{"type T struct { A int @[a:]; B int }", nil, "1:37: expected operand, found ']'"},
		{"type T struct { A int @[a\n]; B int }", nil, "1:36: missing ',' or ] before newline in a list of attributes"},
		{"type T struct { A int @[a; B int }", nil, "1:36: expected ',' or ] in a list of attributes, found ';'"},
		{"type T struct { A int @a }", nil, "1:33: "},
		{"type T struct { A int @ [a] }", nil, "1:33: "},
		{"@[a]; func f() {}", nil, "1:11: attributes must come before a type or an enum outside functions, or after a field or a variant, on its line"},
		{"@[a]", nil, "1:11: attributes must come before a type or an enum outside functions, or after a field or a variant, on its line"},
		{"func f(a int @[a]) {}", nil, "1:24: attributes must come before a type or an enum outside functions, or after a field or a variant, on its line"},
		{"func f() { x := @[a] }", nil, "1:27: expected operand, found '@['"},
	} {
		src := "package p;" + tt.src
		f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.AllErrors)
		var got []string
		ast.Inspect(f, func(n ast.Node) bool {
			field, ok := n.(*ast.Field)
			if !ok || field.Default == nil && field.Attrs == nil {
				return true
			}
			text := func(n ast.Node) string { return src[n.Pos()-1 : n.End()-1] }
			var parts, names []string
			for _, name := range field.Names {
				names = append(names, name.Name)
			}
			end := field.Type.End()
			next := func(n ast.Node) {
				if n.Pos() < end || n.End() < n.Pos() {
					t.Errorf("%s: %q is at %d, before %d", tt.src, text(n), n.Pos(), end)
				}
				end = n.End()
			}
			if d := field.Default; d != nil {
				if d.Assign < end {
					t.Errorf("%s: the = is before the end of the type", tt.src)
				}
				next(d.Value)
				parts = append(parts, "="+text(d.Value))
			}
			if field.Tag != nil {
				next(field.Tag)
				parts = append(parts, text(field.Tag))
			}
			if field.Attrs != nil {
				next(field.Attrs)
				for _, a := range field.Attrs.List {
					part := a.Name.Name
					if a.Value != nil {
						part += ":" + text(a.Value)
					}
					parts = append(parts, part)
				}
			}
			if field.End() != end {
				t.Errorf("%s: the field ends at %d, and what it has at %d", tt.src, field.End(), end)
			}
			got = append(got, strings.Join(names, " ")+" "+strings.Join(parts, " "))
			return true
		})
		if tt.err != "" {
			if err == nil || !strings.HasPrefix(err.Error(), tt.err) || strings.Contains(tt.err, "on the line of the '='") && strings.Contains(err.Error(), "more error") {
				t.Errorf("%s: error %v, want %s", tt.src, err, tt.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}
		if !f.Goty {
			t.Errorf("%s: it is Go", tt.src)
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: the fields have %q, want %q", tt.src, got, tt.want)
		}
	}
}

// TestFormatField is like TestFormatIfExpr.
func TestFormatField(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"type T struct {\n\tHost    string        @[required]\n\tPort    int           = 8080\n\tTimeout time.Duration = 30 * time.Second\n}", ""},
		{"type T struct {\nHost string @[ required ]\nPort int=8080\nTimeout   time.Duration=30*time.Second\n}", "type T struct {\n\tHost    string        @[required]\n\tPort    int           = 8080\n\tTimeout time.Duration = 30 * time.Second\n}"},
		{"type T struct { Port int = 8080 }", "type T struct {\n\tPort int = 8080\n}"},
		{"type T struct { Port int @[ a,b  :  1+2, ] }", "type T struct {\n\tPort int @[a, b: 1 + 2]\n}"},
		{"type T struct {\n\tA int `a` // tag\n\tBb string = \"x\" `b`   @[c] // all\n\tC bool // nothing\n}", "type T struct {\n\tA  int    `a`            // tag\n\tBb string = \"x\" `b` @[c] // all\n\tC  bool   // nothing\n}"},
		{"type T struct {\n\tBase @[required]\n\t*Other `o` @[required]\n\n\tA int = -1\n}", "type T struct {\n\tBase   @[required]\n\t*Other `o` @[required]\n\n\tA int = -1\n}"},
		{"type T struct {\n\tA string = \"x\" +\n\t\"y\" @[a]\n\tB int = 1\n}", "type T struct {\n\tA string = \"x\" +\n\t\t\"y\" @[a]\n\tB int = 1\n}"},
		{"type T struct {\n\tA int @[\n\t\ta,\n\t\tb,\n\t]\n}", "type T struct {\n\tA int @[a, b]\n}"},
		{"type T struct {\n\tA int @[\n\t\trequired,\n\t\t/* more */\n\t]\n\tBbb int = 1\n}", ""},
		{"type T struct {\n\tA int @[\n\t\ta, // why\n\n\t\t// b\n\t\tb: 1,\n\t] // c\n\tBbb int @[c]\n}", ""},
		{"type T struct {\n\tA int @[a, // why\n\tb]\n}", "type T struct {\n\tA int @[\n\t\ta, // why\n\t\tb,\n\t]\n}"},
		{"type T struct {\n\tA int /* a */ = /* b */ 1 /* c */ @[a /* d */] // e\n}", ""},
		{"type T struct {\n\t// Doc.\n\tA int = 1\n\n\t// Doc.\n\tB string @[required]\n}", ""},
		{"var x = []struct {\n\tA int = 1\n}{{}, {A: 2}}", ""},
		{"func f() {\n\tfor _, x := range []struct{ A int = 1 }{{}, {2}} {\n\t}\n}", "func f() {\n\tfor _, x := range []struct {\n\t\tA int = 1\n\t}{{}, {2}} {\n\t}\n}"},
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

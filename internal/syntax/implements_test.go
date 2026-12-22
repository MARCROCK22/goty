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

// TestParseImplements checks the attributes of types and enums with a list of interfaces, and
// the syntax errors.
func TestParseImplements(t *testing.T) {
	const place = "attributes must come before a type or an enum outside functions, or after a field or a variant, on its line"
	for _, tt := range []struct {
		src  string
		want []string // the attributes of each type or enum that has them
		err  string
	}{
		{"@[implements: I]\ntype T int", []string{"T implements: I"}, ""},
		{"@[implements: p.I, J[K, []V], interface{ F() }] type T[K, V any] struct{}", []string{"T implements: p.I | J[K, []V] | interface{ F() }"}, ""},
		{"// Doc.\n@[implements: I,]\n\n// More.\ntype T = int", []string{"T implements: I"}, ""},
		{"@[\n\timplements:\n\t\tp.I,\n\t\tJ,\n]\ntype T int", []string{"T implements: p.I | J"}, ""},
		{"@[a, b: 1, implements: I, J]\nenum E { A }", []string{"E a b: 1 implements: I | J"}, ""},
		{"@[implements]\ntype T int", []string{"T implements"}, ""},
		{"type (\n\t@[implements: I]\n\tA int\n\n\t// Doc.\n\t@[implements: J] // why\n\tB int\n\tC int\n\t@[a] D int\n)", []string{"A implements: I", "B implements: J", "D a"}, ""},
		{"@[a] type A int\n@[b] type B int; type C int", []string{"A a", "B b"}, ""},

		{"@[implements: I, json]\nenum E { A }", []string{"E implements: I | json"}, ""}, // the checker says that there is no such type
		{"@[implements: I, json: 1]\nenum E { A }", nil, "1:28: the attribute implements must be the last one, because its types end at the ]"},
		{"@[implements: I, implements: J]\ntype T int", nil, "1:28: the attribute implements must be the last one, because its types end at the ]"},
		{"@[implements:]\ntype T int", nil, "1:24: expected type, found ']'"},
		{"@[implements: I,, J]\ntype T int", nil, "1:27: expected type, found ','"},
		{"@[implements: I J]\ntype T int", nil, "1:27: expected ',' or ] in a list of attributes, found J"},
		{"@[implements: I\n]\ntype T int", nil, "1:26: missing ',' or ] before newline in a list of attributes"},
		{"@[implements: 1]\ntype T int", nil, "1:25: expected type, found 1"},
		{"@[a]\n@[b]\ntype T int", nil, "2:1: all the attributes of a type must be in one list: @[a, b]"},
		{"@[a]\ntype (\n\tA int\n)", nil, "1:11: the attributes of a type in a group must come before it, inside the parentheses"},
		{"@[a]\ntype T interface{ @[b] F() }", nil, "2:19: expected '}', found '@['…"},
		{"@[a]\nfunc f() {}", nil, "1:11: " + place},
		{"type (\n\t@[a]\n)", nil, "2:2: " + place},
		{"const (\n\t@[a]\n\tA = 1\n)", nil, "2:2: expected 'IDENT', found '@['…"},
		{"func f() {\n\t@[implements: I]\n\ttype T int\n}", nil, "2:2: " + place},
		{"func f() {\n\ttype (\n\t\t@[implements: I]\n\t\tT int\n\t)\n}", nil, "3:3: " + place},
	} {
		src := "package p;" + tt.src
		f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.AllErrors)
		if tt.err != "" {
			want, more := strings.CutSuffix(tt.err, "…") // there are more errors
			if err == nil || !strings.HasPrefix(err.Error(), want) || strings.Contains(err.Error(), "more error") != more {
				t.Errorf("%s: error %v, want %s", tt.src, err, tt.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}
		var got []string
		text := func(n ast.Node) string { return src[n.Pos()-1 : n.End()-1] }
		add := func(n ast.Node, name *ast.Ident, list *ast.Attributes) {
			if list == nil {
				return
			}
			if list.Pos() != n.Pos() || !strings.HasPrefix(text(list), "@[") || !strings.HasSuffix(text(list), "]") {
				t.Errorf("%s: the attributes of %s are %s, and it begins at %d", tt.src, name.Name, text(list), n.Pos())
			}
			s := name.Name
			for _, a := range list.List {
				s += " " + a.Name.Name
				if a.Value != nil {
					s += ": " + text(a.Value)
				}
				for i, typ := range a.Types {
					s += map[bool]string{true: ": ", false: " | "}[i == 0] + text(typ)
				}
			}
			got = append(got, s)
		}
		visited := 0
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.EnumDecl:
				add(n, n.Name, n.Attrs)
			case *ast.GenDecl:
				if n.Attrs != nil {
					add(n, n.Specs[0].(*ast.TypeSpec).Name, n.Attrs)
				}
			case *ast.TypeSpec:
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

// TestFormatImplements is like TestFormatIfExpr.
func TestFormatImplements(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"@[implements: p.I, J[K]]\ntype T[K any] struct{}", ""},
		{"@[ implements :p.I,J[K,V] ,]  type T[K,V any] struct{ }", "@[implements: p.I, J[K, V]]\ntype T[K, V any] struct{}"},
		{"@[\n\timplements:\n\t\tp.I,\n\t\tJ,\n]\ntype T int", "@[implements: p.I, J]\ntype T int"},
		{"@[\n\timplements: p.I, // why\n\tJ,\n]\ntype T int", "@[\n\timplements: p.I, // why\n\t\tJ,\n]\ntype T int"},
		{"@[\n\tjson, // why\n\timplements: p.I,\n\t\tJ, // and this\n]\nenum E { A }", ""},
		{"@[\n\timplements:\n\tp.I, // why\n\tJ, K,\n]\ntype T int", "@[\n\timplements:\n\t\tp.I, // why\n\t\tJ, K,\n]\ntype T int"},
		{"// Doc.\n@[implements: I] // why\ntype T int", ""},
		{"@[implements: I]\n\n// Doc.\ntype T int", ""},
		{"type A int\n@[implements: I]\ntype B int\ntype C int", "type A int\n\n@[implements: I]\ntype B int\ntype C int"},
		{"type (\nA int\n@[implements:I]\nBcd []string\n\n// Doc.\n@[implements: J]\nE struct{\n}\nF int // f\nGhi int\n)",
			"type (\n\tA int\n\t@[implements: I]\n\tBcd []string\n\n\t// Doc.\n\t@[implements: J]\n\tE struct {\n\t}\n\tF   int // f\n\tGhi int\n)"},
		{"@[implements: interface{ F(); G() }, func()]\ntype T int", "@[implements: interface {\n\tF()\n\tG()\n}, func()]\ntype T int"},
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

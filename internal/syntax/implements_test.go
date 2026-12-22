package syntax_test

import (
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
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
		// An editor needs what there is.
		{"@[implements: , I]\ntype T int", []string{"T implements:  | I"}, "1:25: expected type, found ','"},
		{"@[implements: I, , p., J]\ntype T int", []string{"T implements: I |  | p. | J"}, "1:28: expected type, found ','…"},
		{"@[a, implements: I, p.]\n\nfunc f() {}", []string{"_ a implements: I | p."}, "1:11: " + place + "…"},
		{"@[implements: I]\n\nfunc f() {}", []string{"_ implements: I"}, "1:11: " + place},
		{"@[implements: I", []string{"_ implements: I"}, "1:26: missing ',' or ] before newline in a list of attributes"},
		{"@[implements:\ntype T int", []string{"T implements: "}, "2:1: expected type, found 'type'"},
		{"@[implements: I,\ntype T int", []string{"T implements: I | "}, "2:1: expected type, found 'type'"},
		{"@[implements: p.\ntype T int", []string{"T implements: p.\n"}, "2:1: expected 'IDENT', found 'type'"},
		{"@[implements: I type T int", []string{"T implements: I"}, "1:27: expected ',' or ] in a list of attributes, found 'type'"},
		{"@[implements: interface{} enum E { A }", []string{"E implements: interface{}"}, "1:37: expected ',' or ] in a list of attributes, found 'enum', a keyword of goty"},
		{"@[implements: p.I func f() {}", []string{"_ implements: p.I"}, "1:29: expected ',' or ] in a list of attributes, found 'func'…"},
		{"@[a type T int", []string{"T a"}, "1:15: expected ',' or ] in a list of attributes, found 'type'"},
		{"@[implements: p.\n\nfunc f() {}", nil, "3:1: expected 'IDENT', found 'func'"},
		{"@[implements: I,\n@[a]\ntype T int", nil, "2:1: all the attributes of a type must be in one list: @[a, b]…"},
		{"@[implements:", nil, "1:24: expected type, found 'EOF'"},
		{"@[a]\n@[b]\ntype T int", nil, "2:1: all the attributes of a type must be in one list: @[a, b]"},
		{"@[a]\ntype (\n\tA int\n)", nil, "1:11: the attributes of a type in a group must come before it, inside the parentheses"},
		{"type T int @[a]", nil, "1:22: " + place},
		{"type T struct{} @[a]; type U int", nil, "1:27: " + place},
		{"type (\n\tT int @[a]\n\tU int @[b]\n)", nil, "2:8: " + place + "…"},
		{"type @[a] T int", nil, "1:16: " + place},
		{"@[a]\ntype @[b] T int", nil, "2:6: " + place},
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
			if tt.want == nil {
				continue
			}
		} else if err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}
		var got []string
		text := func(n ast.Node) string { return src[n.Pos()-1 : n.End()-1] }
		add := func(n ast.Node, name *ast.Ident, list *ast.Attributes) {
			if list == nil {
				return
			}
			if list.Pos() != n.Pos() || !strings.HasPrefix(text(list), "@[") || tt.err == "" && !strings.HasSuffix(text(list), "]") {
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
		{"@[a /* 1 */, b /* 2 */, /* 3 */ implements: /* 4 */ I /* 5 */, /* 6 */ p.J /* 7 */] /* 8 */\ntype T int", ""},
		{"@[a /* 1 */, b /* 2 */, /* 3 */ implements: /* 4 */ I /* 5 */, /* 6 */ p.J /* 7 */, /* 8 */ ]\ntype T int",
			"@[a /* 1 */, b /* 2 */, /* 3 */ implements: /* 4 */ I /* 5 */, /* 6 */ p.J /* 7 */ /* 8 */]\ntype T int"},
		{"@[\n\timplements:\n\t\tI /* 1 */, /* 2 */ J /* 3 */, // 4\n\t\tK /* 5 */, // 6\n]\ntype T int", ""},
		{"@[implements: interface{ F() /* 1 */ }]\ntype T int", "@[\n\timplements: interface {\n\t\tF() /* 1 */\n\t},\n]\ntype T int"},
		{"@[a, implements: interface{ F(); G() }, /* 1 */ I]\ntype T int", "@[\n\ta,\n\timplements: interface {\n\t\tF()\n\t\tG()\n\t}, /* 1 */ I,\n]\ntype T int"},
		{"@[implements: interface{ F() }, /* 1 */ p.G[K /* 2 */, V]]\ntype T int", ""},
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

// TestFormatAttributeComments puts a comment before each token of some lists of attributes. The
// format keeps it between the same two tokens, and formats the result as it is.
func TestFormatAttributeComments(t *testing.T) {
	tokens := func(src string) (list []string) {
		var s scanner.Scanner
		s.Init(token.NewFileSet().AddFile("", -1, len(src)), []byte(src), nil, scanner.ScanComments)
		for {
			_, tok, lit := s.Scan()
			switch {
			case tok == token.EOF:
				return list
			case tok == token.SEMICOLON:
				continue // a line can end or not
			case lit == "":
				lit = tok.String()
			}
			list = append(list, lit)
		}
	}
	for _, src := range []string{
		"@[a, b, implements: I, p.J, G[K, V]]\ntype T[K, V any] int",
		"@[implements: interface{ F() }, interface{ F(); G() }, I]\ntype T int",
		"@[\n\ta,\n\timplements: I,\n\t\tp.J, interface{ F() },\n]\ntype T int",
		"@[a, b: \"c\", implements: I]\nenum E { A @[a: \"b\"] }",
		"type (\n\t@[implements: I, J]\n\tT int\n)",
	} {
		begin, end := strings.Index(src, "@[")+2, strings.Index(src, "]\n")+1
		for i := begin; i < end; i++ {
			if isWord := func(c byte) bool { return c >= 'A' }; isWord(src[i]) && isWord(src[i-1]) && src[i-1] != '[' || src[i] == '\n' || src[i] == '"' {
				continue
			}
			if before := strings.TrimRight(src[:i], " "); strings.HasSuffix(before, "K,") || strings.HasSuffix(before, "p") {
				continue // inside a type, gofmt moves them
			}
			for _, comment := range []string{"/* c */", "// c\n"} {
				src := "package p\n\n" + src[:i] + comment + src[i:]
				once, err := format.Source([]byte(src))
				if err != nil {
					continue // the line cannot end there
				}
				again, err := format.Source(once)
				if err != nil || string(again) != string(once) {
					t.Errorf("%s\nis formatted as\n%s\nand then as\n%s\nerror %v", src, once, again, err)
				}
				withoutLast := func(list []string) string { // the last comma can be another one
					return strings.ReplaceAll(strings.ReplaceAll(strings.Join(list, " "), ", ]", "]"), " ]", "]")
				}
				if got, want := withoutLast(tokens(string(once))), withoutLast(tokens(src)); got != want {
					t.Errorf("%s\nis formatted as\n%s", src, once)
				}
			}
		}
	}
}

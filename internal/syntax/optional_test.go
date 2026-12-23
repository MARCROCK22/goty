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

// TestParseOptional checks the "?" after the names of fields, and the syntax errors. In the
// sources, a ";" is also a line break.
func TestParseOptional(t *testing.T) {
	for _, tt := range []struct {
		src  string
		want []string // the fields with a "?", and their types
		err  string
	}{
		{"type T struct { A? int }", []string{"A int"}, ""},
		{"type T struct { A? *string `json:\"a\"`; B int; C ?[]int; D/* a */? /* b */ map[K]V // c\n }", []string{"A *string", "C []int", "D map[K]V"}, ""},
		{"type T struct { A? [2]int; B? [n]int; C? E[int]; D? E[K, V]; F? (int); G? p.H }", []string{"A [2]int", "B [n]int", "C E[int]", "D E[K, V]", "F (int)", "G p.H"}, ""},
		{"type T struct { A? struct { B? func(a int) (b int) }; _? interface{ M() } }", []string{"A struct { B? func(a int) (b int) }", "B func(a int) (b int)", "_ interface{ M() }"}, ""},
		{"func f() { type T struct { A? int }; for range []struct{ B? int }{{}, {2}} {} }", []string{"A int", "B int"}, ""},
		{"type T struct { A? int = 1 @[required] }", []string{"A int"}, ""}, // the type checker reports them

		{"type T struct { A?, B string; C int }", nil, "1:28: a ? is for one field, which needs its own type"},
		{"type T struct { A, B? string; C int }", nil, "1:31: a ? is for one field, which needs its own type"},
		{"type T struct { A?, B? string; C int }", nil, "1:32: a ? is for one field, which needs its own type"},
		{"type T struct { A string?; C int }", nil, "1:35: the ? of a field must come after its name: A? T"},
		{"type T struct { A []int? `t` @[required]; C int }", nil, "1:34: the ? of a field must come after its name: A? T"},
		{"type T struct { A? string?; C int }", nil, "1:36: a field can only have one ?, after its name"},
		{"type T struct { *A?; C int }", nil, "1:29: an embedded field cannot have a ?: only one with a name can be absent"},
		{"type T struct { p.A?; C int }", nil, "1:30: an embedded field cannot have a ?: only one with a name can be absent"},
		{"type T struct { A[int]?; C int }", nil, "1:33: an embedded field cannot have a ?: only one with a name can be absent"},
		{"type T struct { A? }", nil, "1:30: expected the type of A after the ?: an embedded field cannot be absent"},
		{"type T struct { A?\n B int }", nil, "1:29: expected the type of A after the ?: an embedded field cannot be absent"},
		{"type T struct { A? `t`; B int }", nil, "1:30: expected the type of A after the ?: an embedded field cannot be absent"},
		{"type T struct { A? = 1; B int }", nil, "1:30: expected the type of A after the ?: an embedded field cannot be absent"},
		{"type T struct { A?? int; B int }", nil, "1:28: expected type, found '??'"},
		{"type T struct { A?.B; B int }", nil, "1:29: expected type, found '.'"},
		{"type T struct { ? int; B int }", nil, "1:27: "},
		{"func f(a? int) {}", nil, "1:19: "},
		{"type T interface { A?() int }", nil, "1:31: "},
	} {
		src := "package p;" + tt.src
		f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.AllErrors)
		var got []string
		ast.Inspect(f, func(n ast.Node) bool {
			if field, ok := n.(*ast.Field); ok && field.Optional.IsValid() {
				if c := src[field.Optional-1]; c != '?' {
					t.Errorf("%s: the ? is at %q", tt.src, c)
				}
				got = append(got, field.Names[0].Name+" "+src[field.Type.Pos()-1:field.Type.End()-1])
			}
			return true
		})
		if tt.err != "" {
			if err == nil || !strings.HasPrefix(err.Error(), tt.err) || !strings.HasSuffix(tt.err, " ") && strings.Contains(err.Error(), "more error") {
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
			t.Errorf("%s: the fields with a ? are %q, want %q", tt.src, got, tt.want)
		}
	}
}

// TestFormatOptional is like TestFormatIfExpr.
func TestFormatOptional(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"type T struct {\n\tID     int\n\tName?  string  `json:\"name\"`\n\tEmail? *string `json:\"email\"` // can be null\n}", ""},
		{"type T struct {\nID int\nName  ?string `json:\"name\"`\nEmail ? *string `json:\"email\"` // can be null\n}", "type T struct {\n\tID     int\n\tName?  string  `json:\"name\"`\n\tEmail? *string `json:\"email\"` // can be null\n}"},
		{"type T struct { A  ?  int }", "type T struct{ A? int }"},
		{"type T struct{ A? int }", ""},
		{"type T struct {\n\tA? int\n}", ""},
		{"type T struct {\n\tA /* a */ ? /* b */ int // c\n}", "type T struct {\n\tA /* a */ ? /* b */ int // c\n}"},
		{"type T struct {\n\t// Doc.\n\tA? struct {\n\t\tB?  int\n\t\tCcc int\n\t}\n\n\tDd? int\n}", ""},
		{"var x = []struct{ A? int }{{}, {A: 2}}", ""},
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

package syntax_test

import (
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
)

// TestParseDefault checks which parameters have default values, and the syntax errors.
func TestParseDefault(t *testing.T) {
	for _, tt := range []struct {
		src  string
		want []string // the parameters with one and their values
		err  string
	}{
		{"func f(a int = 1) {}", []string{"a=1"}, ""},
		{"func f(a int, b string = \"x\", c, d bool) {}", []string{"b=\"x\""}, ""},
		{"func f(a, b int, c T = -x.y * 2, d ...int) (int, error)", []string{"c=-x.y * 2"}, ""},
		{"func (t *T[P]) f[Q any](a []Q = nil, b func(int) (int, error) = nil) {}", []string{"a=nil", "b=nil"}, ""},
		{"func f(a [2]int = x, b [n]int = y, c [](T) = z) {}", []string{"a=x", "b=y", "c=z"}, ""},
		{"func f(\n\ta int = 1,\n\tb int = // c\n\t\t2,\n) {}", []string{"a=1", "b=2"}, ""},

		{"func f(a, b int = 1) {}", nil, "1:17: a default value is for one parameter, which needs its own type"},
		{"func f(a = 1) {}", nil, "1:10: a default value must come after the name and the type of its parameter"},
		{"func f(a = 1, b int) {}", nil, "1:10: a default value must come after the name and the type of its parameter"},
		{"func f(*T = nil) {}", nil, "1:11: a default value must come after the name and the type of its parameter"},
		{"func f(a int = ) {}", nil, "1:16: expected operand, found ')'"},
		{"func f(a int = , b int) {}", nil, "1:16: expected operand, found ','"},
		{"func (t T = 1) f() {}", nil, "1:11: only the parameters of a declared function or method can have default values"},
		{"func f() (a int = 1) {}", nil, "1:17: only the parameters of a declared function or method can have default values"},
		{"func f(g func(a int = 1)) {}", nil, "1:21: only the parameters of a declared function or method can have default values"},
		{"func f(a int = 1, g func(a int = 1)) {}", nil, "1:32: only the parameters of a declared function or method can have default values"},
		{"func f() { _ = func(a int = 1) {} }", nil, "1:27: only the parameters of a declared function or method can have default values"},
		{"var f = (a int = 1) => a", nil, "1:16: only the parameters of a declared function or method can have default values"},
		{"type F func(a int = 1)", nil, "1:19: only the parameters of a declared function or method can have default values"},
		{"type I interface { M(a int = 1) }", nil, "1:28: only the parameters of a declared function or method can have default values"},
		{"enum E { A(x int = 1) }", nil, "1:18: only the parameters of a declared function or method can have default values"},
		{"func f[T any = int](a T) {}", nil, "1:14: missing ','"},

		// The value is after what there is of the parameter, also if it has no type.
		{"func f(a int, b = 1) {}", nil, "1:17: a default value must come after the name and the type of its parameter"},
		{"func f(a = 1, b = 2, c int) {}", nil, "1:10: a default value must come after the name and the type of its parameter"},
		{"func f(a = 1, b ...int, c int) {}", nil, "1:10: a default value must come after the name and the type of its parameter"},
		{"func f(a, b = 1, c int) {}", nil, "1:13: a default value must come after the name and the type of its parameter"},
		{"func f(a int, = 1, b int) {}", nil, "1:15: "},
		{"func f(a int, *T = 1) {}", nil, "1:18: a default value must come after the name and the type of its parameter"},
		{"func f() (x int, x = 1; x > 0 {", nil, "1:20: only the parameters of a declared function or method can have default values"},
	} {
		src := "package p;" + tt.src
		f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.AllErrors|parser.LineErrors)
		ast.Inspect(f, func(n ast.Node) bool {
			if n, ok := n.(*ast.Field); ok && n.Default != nil && (n.Type.End() > n.Default.Assign || n.Default.Assign >= n.Default.Value.End()) {
				t.Errorf("%s: the value of a parameter is not after its type", tt.src)
			}
			return true
		})
		if tt.err != "" {
			line, rest, _ := strings.Cut(tt.err, ":")
			col, msg, _ := strings.Cut(rest, ": ")
			if err == nil || !strings.Contains(strings.Replace(err.Error(), "package p;", "", 1), msg) {
				t.Errorf("%s: error %v, want %s", tt.src, err, tt.err)
			} else if at := err.Error(); !strings.HasPrefix(at, line+":"+shift(col)+":") {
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
		var got []string
		ast.Inspect(f, func(n ast.Node) bool {
			if n, ok := n.(*ast.Field); ok && n.Default != nil {
				if n.End() != n.Default.Value.End() {
					t.Errorf("%s: the parameter %s ends at %d, and its value at %d", tt.src, n.Names[0].Name, n.End(), n.Default.Value.End())
				}
				got = append(got, n.Names[0].Name+"="+src[n.Default.Value.Pos()-1:n.Default.Value.End()-1])
			}
			return true
		})
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: the values are %q, want %q", tt.src, got, tt.want)
		}
	}
}

// TestFormatDefault is like TestFormatIfExpr.
func TestFormatDefault(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"func f(a int = 1) {}", ""},
		{"func f(a int=1,b  time.Duration=30  *  time.Second)", "func f(a int = 1, b time.Duration = 30*time.Second)"},
		{"func f(a int = 1 +  2, b ...int) {}", "func f(a int = 1+2, b ...int) {}"},
		{"func f(a (int) = (1)) {}", "func f(a int = (1)) {}"},
		{"func f(\n\ta int = 1,\n\tb string = \"x\", // c\n) {\n}", ""},
		{"func f(\na int = 1,\nb string =\n\"x\") {\n}", "func f(\n\ta int = 1,\n\tb string = \"x\") {\n}"},
		{"func f(a int /* a */ = /* b */ 1 /* c */) {}", ""},
		{"func (t T) f[P any](a []P = nil) int { return 1 }", ""},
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
			t.Errorf("%s: formatted again as\n%s (%v)", tt.src, again, err)
		}
	}
}

// shift returns the column col after "package p;".
func shift(col string) string { return shiftBy(col, len("package p;")) }

func shiftBy(col string, by int) string {
	n, _ := strconv.Atoi(col)
	return strconv.Itoa(n + by)
}

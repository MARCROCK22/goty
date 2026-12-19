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

// TestParseArgName checks which arguments have names, and the syntax errors.
func TestParseArgName(t *testing.T) {
	for _, tt := range []struct {
		src  string
		want []string // the arguments of the calls, with their names
		err  string
	}{
		{"f(a: 1)", []string{"a=1"}, ""},
		{"f(1, b: 2, c: x => x)", []string{"1", "b=2", "c=x => x"}, ""},
		{"f(\n\ta: 1,\n\tb: // c\n\t\t2,\n)", []string{"a=1", "b=2"}, ""},
		{"f(a: g(b: 1), c: 2)", []string{"a=g(b: 1)", "c=2", "b=1"}, ""},
		{"x.f[T](a: []int{0: 1}, b: m[1:2])", []string{"a=[]int{0: 1}", "b=m[1:2]"}, ""},
		{"Shape.Rect(h: 1, w: 2)", []string{"h=1", "w=2"}, ""},
		{"f(a: if c { 1 } else { 2 }, b: x ?? y)", []string{"a=if c { 1 } else { 2 }", "b=x ?? y"}, ""},
		{"f(a: struct{ x int }{x: 1})", []string{"a=struct{ x int }{x: 1}"}, ""},
		{"$\"{f(a: 1)} {f(b: 2):d}\"", []string{"a=1", "b=2"}, ""},

		{"f(a: 1, 2)", nil, "9: an argument without a name cannot come after one with a name"},
		{"f(a: 1, 2, 3)", nil, "9: an argument without a name cannot come after one with a name"},
		{"f(a: b...)", nil, "7: an argument with ... cannot have a name"},
		{"f(a.b: 1)", nil, "3: what comes before the : of an argument must be the name of a parameter"},
		{"f(a: 1, 2: 1)", nil, "9: what comes before the : of an argument must be the name of a parameter"},
		{"f(a: )", nil, "6: missing the value of the argument"},
		{"f(a: , b: 1)", nil, "6: missing the value of the argument"},
		{"f(a: 1 b: 2)", nil, "8: missing ',' in argument list"},
		{"f(a: b: 1)", nil, "7: missing ',' in argument list"},
		{"f(a := 1)", nil, "5: missing ',' in argument list"},
		{"f[a: 1]", nil, ""},
		{"f((a: 1))", nil, "5: expected ')', found ':'"},
	} {
		const before = "package p; func _() { "
		f, err := parser.ParseFile(token.NewFileSet(), "", before+tt.src+" }", parser.SkipObjectResolution|parser.AllErrors|parser.LineErrors)
		if tt.err != "" {
			col, msg, _ := strings.Cut(tt.err, ": ")
			want := "1:" + shiftBy(col, len(before)) + ": " + msg
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Errorf("%s: error %v, want %s", tt.src, err, want)
			}
			continue
		}
		if tt.want == nil {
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
		text := func(n ast.Node) string { return (before + tt.src)[n.Pos()-1 : n.End()-1] }
		ast.Inspect(f, func(n ast.Node) bool {
			if n, ok := n.(*ast.CallExpr); ok {
				if n.Names != nil && len(n.Names) != len(n.Args) {
					t.Errorf("%s: %d names for %d arguments", tt.src, len(n.Names), len(n.Args))
				}
				for i, arg := range n.Args {
					if name := n.ArgName(i); name != nil {
						if want := name.Name.Name + ":"; text(name) != want {
							t.Errorf("%s: the name is in %q, want %q", tt.src, text(name), want)
						}
						got = append(got, name.Name.Name+"="+text(arg))
					} else {
						got = append(got, text(arg))
					}
				}
			}
			return true
		})
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: the arguments are %q, want %q", tt.src, got, tt.want)
		}
	}
}

// TestFormatArgNameNested checks that the time that it takes to format calls in others
// does not double with each one.
func TestFormatArgNameNested(t *testing.T) {
	const depth = 60
	src := strings.Repeat("f(\na: ", depth) + "1" + strings.Repeat(",\nbc: 2,\n)", depth) + "\n"
	got, err := format.Source([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Repeat("\t", depth) + "a:  1,\n"; !strings.Contains(string(got), want) {
		t.Errorf("formatted as\n%s", got)
	}
}

// TestFormatArgName is like TestFormatIfExpr.
func TestFormatArgName(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"f(a: 1)", ""},
		{"f(1,b:2,c  :  x)", "f(1, b: 2, c: x)"},
		{"f(a: 5*time.Second, b: x+1)", ""},
		{"f(a: 5 * time.Second)", "f(a: 5 * time.Second)"},
		{"f(1+2, a: 1 + 2)", "f(1+2, a: 1+2)"},
		{"f(a: (1))", ""},
		{"f(\n\t1,\n\tport: 1, // a\n\tb: 2, // b\n)", "f(\n\t1,\n\tport: 1, // a\n\tb:    2, // b\n)"},
		{"f(a: 1,\nport: 2,\n)", "f(a: 1,\n\tport: 2,\n)"},
		{"f(a: /* c */ 1 /* d */, b /* e */ : 2)", "f(a: /* c */ 1 /* d */, b /* e */ : 2)"},
		{"f(a: x => {\nreturn x\n})", "f(a: x => {\n\treturn x\n})"},
		{"f(a: func() {\ng()\n}, b: 1)", "f(a: func() {\n\tg()\n}, b: 1)"},
		{"f(a: g(b: 1))", ""},
		{"x  := $\"{f(a:1)}\"", "x := $\"{f(a:1)}\""},
	} {
		want := tt.want
		if want == "" {
			want = tt.src
		}
		got, err := format.Source([]byte(tt.src + "\n"))
		if err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}
		if got := strings.TrimSuffix(string(got), "\n"); got != want {
			t.Errorf("%s: formatted as\n%s\nwant\n%s", tt.src, got, want)
		}
		if again, err := format.Source(got); err != nil || string(again) != string(got) {
			t.Errorf("%s: formatted again as\n%s (%v)", tt.src, again, err)
		}
	}
}

package syntax_test

import (
	"bytes"
	"go/token"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
)

// TestParseNil tests ?. and ??.
func TestParseNil(t *testing.T) {
	for _, tt := range []struct {
		src    string   // an expression
		want   string   // the expression in Go, with TRY(x) for x? and OR(x, y) for x ?? y; "" if it is not valid
		chains []string // what each ? skips, "" if nothing
		err    string
	}{
		// What a ?. skips.
		{src: `x?.a`, want: `TRY(x).a`, chains: []string{`x?.a`}},
		{src: `x?.a.b[1](2)[:3]`, want: `TRY(x).a.b[1](2)[:3]`, chains: []string{`x?.a.b[1](2)[:3]`}},
		{src: `x.a?.b?.c()`, want: `TRY(TRY(x.a).b).c()`, chains: []string{`x.a?.b?.c()`, `x.a?.b?.c()`}},
		{src: `(x?.a).b`, want: `(TRY(x).a).b`, chains: []string{`x?.a`}},
		{src: `(*x)?.a`, want: `TRY((*x)).a`, chains: []string{`(*x)?.a`}},
		{src: `*x?.a`, want: `*TRY(x).a`, chains: []string{`x?.a`}},
		{src: `-x?.a + 1`, want: `-TRY(x).a + 1`, chains: []string{`x?.a`}},
		{src: `x[1]?.a`, want: `TRY(x[1]).a`, chains: []string{`x[1]?.a`}},
		{src: `f(x?.a, y?.b)`, want: `f(TRY(x).a, TRY(y).b)`, chains: []string{`x?.a`, `y?.b`}},
		{src: `x?.a(y?.b).c`, want: `TRY(x).a(TRY(y).b).c`, chains: []string{`x?.a(y?.b).c`, `y?.b`}},
		{src: `x?.a.(T).b`, want: `TRY(x).a.(T).b`, chains: []string{`x?.a.(T).b`}},
		{src: `x ?. a`, want: `TRY(x).a`, chains: []string{`x ?. a`}},
		{src: "x?.\na", want: `TRY(x).a`, chains: []string{"x?.\na"}},
		{src: `$"{x?.a:.2f} {f()?}"`, want: `$"{x?.a:.2f} {f()?}"`, chains: []string{`x?.a`, ``}},
		{src: `func() { switch x?.a.(type) { } }`, want: `func() { switch TRY(x).a.(type) { } }`, chains: []string{`x?.a`}},
		{src: `func() { x?.a(); defer x?.b(); x?.c = 1 }`, want: `func() { TRY(x).a() defer TRY(x).b() TRY(x).c = 1 }`, chains: []string{`x?.a()`, `x?.b()`, `x?.c`}},
		{src: `match x?.a { 1 => y?.b; _ => 0 }`, chains: []string{`x?.a`, `y?.b`}},

		// With the ? of an error.
		{src: `f()?.a.b`, want: `TRY(f()).a.b`, chains: []string{`f()?.a.b`}},
		{src: `f()?`, want: `TRY(f())`, chains: []string{``}},
		{src: `f()??.a.b`, want: `TRY(TRY(f())).a.b`, chains: []string{`f()??.a.b`, ``}},
		{src: `f()? ?.a.b`, want: `TRY(TRY(f())).a.b`, chains: []string{`f()? ?.a.b`, ``}},
		{src: `x?.f()?`, want: `TRY(TRY(x).f())`, chains: []string{``, `x?.f()?`}},
		{src: `x?.f()? "a" + b`, want: `TRY(TRY(x).f(), "a"+b)`, chains: []string{``, `x?.f()? "a" + b`}},
		{src: `x?.f()??.a`, want: `TRY(TRY(TRY(x).f())).a`, chains: []string{`x?.f()??.a`, ``, `x?.f()??.a`}},
		{src: `f()?.(T)`, want: `TRY(f()).(T)`, chains: []string{``}},

		// ??.
		{src: `a ?? b`, want: `OR(a, b)`},
		{src: `a??b`, want: `OR(a, b)`},
		{src: `a ??.5`, want: `OR(a, .5)`},
		{src: "a ??\nb", want: `OR(a, b)`},
		{src: `a ?? b ?? c`, want: `OR(a, OR(b, c))`},
		{src: `(a ?? b) ?? c`, want: `OR((OR(a, b)), c)`},
		{src: `a ?? b + c * d`, want: `OR(a, b+c*d)`},
		{src: `a + b ?? c`, want: `OR(a+b, c)`},
		{src: `a + (b ?? c)`, want: `a + (OR(b, c))`},
		{src: `a ?? b == c`, want: `OR(a, b) == c`},
		{src: `a == b ?? c`, want: `a == OR(b, c)`},
		{src: `a ?? b >= c && d ?? e`, want: `OR(a, b) >= c && OR(d, e)`},
		{src: `!a ?? b`, want: `OR(!a, b)`},
		{src: `<-a ?? -b`, want: `OR(<-a, -b)`},
		{src: `x?.a ?? y?.b ?? 0`, want: `OR(TRY(x).a, OR(TRY(y).b, 0))`, chains: []string{`x?.a`, `y?.b`}},
		{src: `f()? ?? x`, want: `OR(TRY(f()), x)`, chains: []string{``}},
		{src: `f()???x`, want: `OR(TRY(f()), x)`, chains: []string{``}},
		{src: `f()? "a" ?? x`, want: `TRY(f(), OR("a", x))`, chains: []string{``}},
		{src: `m[a ?? b] ?? c`, want: `OR(m[OR(a, b)], c)`},
		{src: `if a ?? b { c ?? d } else { e }`, want: `if OR(a, b) { OR(c, d) } else { e }`},
		{src: `a ?? if b { c } else { d }`, want: `OR(a, if b { c } else { d })`},
		{src: `a ?? func() int { return 1 }()`, want: `OR(a, func() int { return 1 }())`},
		{src: `$"{a ?? b} {f()??.a:d}"`, want: `$"{a ?? b} {f()??.a:d}"`, chains: []string{`f()??.a`, ``}},
		{src: `func() { if x := a ?? b; x { }; x = a ?? b }`, want: `func() { if x := OR(a, b); x { } x = OR(a, b) }`},
		{src: `"??" + '?'`, want: `"??" + '?'`},

		// Line 1 is before the expression.
		{src: `x??.a`, err: "2:2: ? must come after a function call, or before a selector"},
		{src: `x?.5`, err: "2:2: ? must come after a function call, or before a selector"},
		{src: `x?[1]`, err: "2:2: ? must come after a function call, or before a selector"},
		{src: `x?(1)`, err: "2:2: ? must come after a function call, or before a selector"},
		{src: `x?.(T)`, err: "2:2: ?. must come before a name, not before a type assertion"},
		{src: `func() { switch x?.(type) { } }`, err: "2:18: ?. must come before a name, not before a type assertion"},
		{src: `x?.`, err: "2:5: expected selector or type assertion, found 'EOF'"},
		{src: "x?\n.a", err: "2:2: ? must come after a function call, or before a selector"},
		{src: `?? a`, err: "2:1: expected operand, found '??'"},
		{src: `a ??`, err: "2:6: expected operand, found 'EOF'"},
		{src: "a\n?? b", err: "3:1: expected declaration, found '??'"},
		{src: `a ?? ?? b`, err: "2:6: expected operand, found '??'"},
		{src: `func() { a ?? = b }`, err: "2:15: expected operand, found '='"},
	} {
		file := checkParse(t, tt.src, tt.err, !strings.HasPrefix(tt.src, `"`))
		if tt.err != "" || file == nil {
			continue
		}
		src := "package p; var _ =\n" + tt.src + "\n"
		x := &file.Decls[0].(*ast.GenDecl).Specs[0].(*ast.ValueSpec).Values[0]
		var chains []string
		ast.Inspect(*x, func(n ast.Node) bool {
			if t, ok := n.(*ast.TryExpr); ok {
				chain := ""
				if t.Chain != nil {
					chain = src[t.Chain.Pos()-1 : t.Chain.End()-1]
				}
				chains = append(chains, chain)
			}
			return true
		})
		if !slices.Equal(chains, tt.chains) {
			t.Errorf("%s: the chains are %q, want %q", tt.src, chains, tt.chains)
		}
		if tt.want == "" {
			continue
		}
		replaceTry(reflect.ValueOf(x))
		var buf bytes.Buffer
		if err := format.Node(&buf, token.NewFileSet(), *x); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(strings.Fields(buf.String()), " "); got != tt.want {
			t.Errorf("%s: parsed as\n%s\nwant\n%s", tt.src, got, tt.want)
		}
	}
}

// TestFormatNil is like TestFormatIfExpr.
func TestFormatNil(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"x := a?.b?.c(1)[2]", ""},
		{"x := a  ?.  b", "x := a?.b"},
		{"x := f()? ?.b", "x := f()??.b"},
		{"x := a?.\n\tb?.\n\tc()", ""},
		{"x := a.\n\tb()?.\n\tc()?.\n\td() ?? e", ""},
		{"a?.b()", ""},
		{"defer a?.b()", ""},
		{"x := a??b", "x := a ?? b"},
		{"x := f()???b", "x := f()? ?? b"},
		{"x := a+b??c*d", "x := a+b ?? c*d"},
		{"x := a??b>=c", "x := a ?? b >= c"},
		{"x := a==b??c&&d", "x := a == b ?? c && d"},
		{"f(a??b, c+d)", "f(a ?? b, c+d)"},
		{"x := (a+(b??c))*d", "x := (a + (b ?? c)) * d"},
		{"x := a ??\nb ??\nc", "x := a ??\n\tb ??\n\tc"},
		{"x := a ?? // why\n\tb", ""},
		{"x := a /* 1 */ ?? /* 2 */ b", ""},
		{"x := m[a??b]", "x := m[a ?? b]"},
		{"x := s[a??b:c]", "x := s[a ?? b : c]"},
		{"x := a ?? if b { c } else { d }", ""},
		{"x := a ?? T{1}", ""},
		{"if a ?? b {\n}", ""},
		{"if (a?.b ?? c) == d {\n}", ""},
		{"x := T{\n\ta:   b ?? c, // 1\n\tbcd: d?.e,   // 2\n}", ""},
		{"x := match a ?? b {\n\tc => d ?? e,\n\t_ => f?.g,\n}", ""},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

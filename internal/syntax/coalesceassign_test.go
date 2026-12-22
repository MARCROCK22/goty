package syntax_test

import (
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// TestParseCoalesceAssign tests the statements with "??=".
func TestParseCoalesceAssign(t *testing.T) {
	for _, tt := range []struct {
		src  string // in a function
		want string // "left|right" of each one, in the order of the source
		err  string
	}{
		{src: `a ??= b`, want: `a|b`},
		{src: `a??=b`, want: `a|b`},
		{src: "a ??=\nb", want: `a|b`},
		{src: `a.b[c] ??= d ?? e; *f ??= g()?`, want: `a.b[c]|d ?? e; *f|g()?`},
		{src: `(a) ??= if b { c } else { d }`, want: `(a)|if b { c } else { d }`},
		{src: `a ??= match b { _ => c }`, want: `a|match b { _ => c }`},
		{src: `a ??= x => x + 1`, want: `a|x => x + 1`},
		{src: `a, b ??= c, d`, want: `a, b|c, d`}, // the type checker says that it cannot be
		{src: `if a ??= b; a.c { }`, want: `a|b`},
		{src: `for a ??= b; ; c ??= d { }`, want: `a|b; c|d`},
		{src: `switch a ??= b; a { }`, want: `a|b`},
		{src: `switch a ??= b; c := a.(type) { default: _ = c }`, want: `a|b`},
		{src: `l: a ??= b`, want: `a|b`},
		{src: `_ = match a { b => { c ??= d } }`, want: `c|d`},
		{src: `f()???=a`, want: `f()?|a`},
		{src: `a ?? b ??= c`, want: `a ?? b|c`}, // so does this one

		{src: `f(a ??= b)`, err: "2:14: missing ',' in argument list"},
		{src: `a := b ??= c`, err: "2:17: expected ';', found '??='"},
		{src: `a ??= `, err: "2:17: expected operand, found '}'"},
		{src: `??= a`, err: "2:10: expected statement, found '??='"},
		{src: `a ??== b`, err: "2:15: expected operand, found '='"},
		{src: `a ?? = b`, err: "2:15: expected operand, found '='"},
		{src: `a ? ?= b`, err: "2:12: ? must come after a function call, or before a selector"},
		{src: "a\n??= b", err: "3:1: expected statement, found '??='"},
		{src: `use a ??= b`, err: "2:14: use declares a variable: use f := os.Open(path)?"},
		{src: `for a ??= range b { }`, err: "2:20: expected operand, found 'range'"},
		{src: `switch a ??= b.(type) { }`, err: "2:17: expected switch expression, found assignment"},
		{src: `if a ??= b { }`, err: "2:13: expected boolean expression, found assignment"},
		{src: `select { case a ??= <-b: }`, err: "2:26: expected ':', found '??='"},
		{src: `_ = x => a ??= b`, err: "2:19: a statement in a lambda must be in {}"},
		{src: `_ = match a { b => c ??= d }`, err: "2:29: a statement in an arm of match must be in {}"},
	} {
		src := "func() { " + tt.src + " }"
		file := checkParse(t, src, tt.err, true)
		if tt.err != "" || file == nil {
			continue
		}
		whole := "package p; var _ =\n" + src + "\n"
		text := func(from, to token.Pos) string { return whole[from-1 : to-1] }
		var got []string
		ast.Inspect(file, func(n ast.Node) bool {
			if s, ok := n.(*ast.AssignStmt); ok && s.Coalesce {
				if s.Tok != token.ASSIGN || text(s.TokPos, s.TokPos+3) != "??=" {
					t.Errorf("%s: the token is %s, at %q", tt.src, s.Tok, text(s.TokPos, s.TokPos+3))
				}
				got = append(got, text(s.Lhs[0].Pos(), s.Lhs[len(s.Lhs)-1].End())+"|"+text(s.Rhs[0].Pos(), s.Rhs[len(s.Rhs)-1].End()))
			}
			return true
		})
		if got := strings.Join(got, "; "); got != tt.want {
			t.Errorf("%s: got %s, want %s", tt.src, got, tt.want)
		}
	}
}

// TestFormatCoalesceAssign is like TestFormatIfExpr.
func TestFormatCoalesceAssign(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"a??=b", "a ??= b"},
		{"a  ??=  b  ??  c", "a ??= b ?? c"},
		{"a.b[c+1]??=d+e*f", "a.b[c+1] ??= d + e*f"},
		{"a ??= // why\n\tb", ""},
		{"a /* 1 */ ??= /* 2 */ b // 3", ""},
		{"a ??=\nb", "a ??=\n\tb"},
		{"a ??= T{\n\tb: c,\n}", ""},
		{"a ??= if b { c } else { d }", ""},
		{"f()???=a", "f()? ??= a"},
		{"if a??=b; a.c {\n}", "if a ??= b; a.c {\n}"},
		{"for a??=b; ; c??=d {\n}", "for a ??= b; ; c ??= d {\n}"},
		{"a ??= b\nabc = d // 1\nab ??= e // 2", "a ??= b\nabc = d  // 1\nab ??= e // 2"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

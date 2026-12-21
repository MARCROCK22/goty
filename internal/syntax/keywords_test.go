package syntax_test

import (
	stdparser "go/parser"
	"go/token"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
)

// TestKeywordNames checks that nothing can have a keyword of goty as its name in a file of
// goty, which is an error where the name is and nothing more, and that everything can in a
// .go file, as before.
func TestKeywordNames(t *testing.T) {
	for _, src := range []string{
		"var WORD = 1",
		"var a, WORD int",
		"var WORD struct{ a int } = b",
		"const WORD = 1",
		"type WORD int",
		"type WORD[P any] struct{}",
		"type T[WORD any] struct{}",
		"type T[WORD *a,] struct{}",
		"type T[P *WORD, Q any] struct{}",
		"type T [WORD]int",
		"type T []WORD",
		"type T struct {\n\tWORD int\n\ta  WORD\n\tWORD\n\t*WORD\n\tb, WORD []int `a`\n}",
		"type T interface {\n\tWORD()\n\tWORD\n\ta(WORD int)\n\t~WORD | b\n}",
		"type T map[WORD]WORD",
		"type T func(WORD) WORD",
		"func WORD() {}",
		"func WORD[P any]() {}",
		"func (WORD T) f() {}",
		"func (t WORD) f() {}",
		"func (t T) WORD() {}",
		"func f(WORD int) {}",
		"func f(a, WORD int) {}",
		"func f(a int, WORD ...string) {}",
		"func f(a WORD) {}",
		"func f(a ...WORD) {}",
		"func f[WORD any]() {}",
		"func f[P WORD](x P) {}",
		"func f() WORD { return a }",
		"func f() (WORD int, err error) { return }",
		"func f() {\n\tWORD := 1\n\tWORD = 2\n\tWORD += 3\n\tWORD++\n\tWORD--\n\ta, WORD := 1, 2\n\tWORD, a = 1, 2\n}",
		"func f() {\n\tvar WORD int\n\tconst WORD = 1\n\ttype WORD int\n}",
		"func f() {\n\tWORD.a = 1\n\tWORD.a()\n\ta.WORD = 1\n\ta.WORD()\n\ta.b().WORD.c()\n}",
		"func f() {\n\tgoto WORD\n\tgoto a\n}",
		"func f() {\nWORD:\n\tfor {\n\t\tbreak WORD\n\t}\n}",
		"func f() {\n\tfor WORD := range a {\n\t}\n\tfor _, WORD := range a {\n\t}\n\tfor WORD = 0; WORD < 1; WORD++ {\n\t}\n}",
		"func f() {\n\tif WORD {\n\t}\n\tif a == WORD {\n\t}\n\tif WORD == a {\n\t}\n\tif !WORD {\n\t}\n\tif a && WORD {\n\t}\n}",
		"func f() {\n\tswitch WORD {\n\tcase WORD:\n\tcase a, WORD:\n\t}\n\tswitch WORD := a.(type) {\n\tcase WORD:\n\t\tg(WORD)\n\t}\n}",
		"func f() {\n\tselect {\n\tcase WORD := <-a:\n\tcase WORD = <-a:\n\tcase a <- WORD:\n\t}\n}",
		"func f() {\n\treturn WORD\n}",
		"func f() {\n\tx = a + WORD\n\tx = WORD == a\n\tx = WORD / a\n\tx = a[WORD]\n\tx = a[WORD:]\n\tx = a[b:WORD]\n\tx = []int{WORD}\n\tx = T{WORD: 1}\n\tx = T{a: WORD}\n\tx = []WORD{}\n\tx = (WORD)\n\tx = *WORD\n\tx = &WORD\n\tx = -WORD\n}",
		"func f() {\n\tg(WORD)\n\tg(WORD, a)\n\tg(a, WORD)\n\tg(a, WORD...)\n\tgo WORD.a()\n\tdefer a.WORD()\n\tdefer WORD.a()\n}",
		"func f() {\n\tg(func(WORD int) {})\n\tg(func() (WORD int) { return })\n}",
		"func f() {\n\tx = a.(WORD)\n\tx = a.(*WORD)\n\tx = new(WORD)\n\tx = make(chan WORD)\n}",
	} {
		for _, word := range scanner.Keywords {
			isWord := regexp.MustCompile(`\b` + word + `\b`)
			src := "package p\n\n" + strings.ReplaceAll(src, "WORD", word) + "\n"
			if _, err := stdparser.ParseFile(token.NewFileSet(), "x.go", src, stdparser.SkipObjectResolution); err != nil {
				t.Fatalf("%s: %v", src, err) // the test is wrong
			}
			if isGoty, err := compareParsers("x.go", []byte(src)); isGoty || err != nil {
				t.Errorf("%s: in a .go file: goty %t, %v", src, isGoty, err)
			}
			file, err := parser.ParseFile(token.NewFileSet(), "x.gty", src, parser.SkipObjectResolution|parser.AllErrors)
			list, _ := err.(scanner.ErrorList)
			var lines, want []int
			for _, e := range list {
				atEnd := strings.HasSuffix(strings.Split(src, "\n")[e.Pos.Line-1][:e.Pos.Column-1], word) && e.Msg == "expected an expression after match"
				if e.Msg != word+" is a keyword of goty, so it cannot be a name" && !atEnd {
					t.Errorf("%s: %v", src, e)
				}
				lines = append(lines, e.Pos.Line)
			}
			for i, line := range strings.Split(src, "\n") {
				for range len(isWord.FindAllString(line, -1)) {
					want = append(want, i+1)
				}
			}
			if !slices.Equal(lines, want) {
				t.Errorf("%s: errors in the lines %v, want %v", src, lines, want)
			}
			if file == nil || !file.Goty {
				t.Errorf("%s: it does not have goty's syntax", src)
			}
		}
	}
}

// TestKeywordNameErrors checks the other errors for a keyword of goty out of its place.
func TestKeywordNameErrors(t *testing.T) {
	for _, tt := range []struct{ src, err string }{
		{"import match \"a\"", "2:8: match is a keyword of goty, so it cannot be a name"},
		{"import \"testing\"\nimport \"example.com/assert\"\n\nfunc f() {\n\tassert.Equal(1, 2)\n}",
			"6:2: assert is a keyword of goty, so it cannot be a name: import the package with another one"},
		{"import \"match\"\n\nvar a = match.New()", "4:9: match is a keyword of goty, so it cannot be a name: import the package with another one"},
		{"import m \"match\"\n\nvar a = match.New()", "4:9: match is a keyword of goty, so it cannot be a name"},
		{"type T[P in] struct{}", "2:12: expected list, map, slice or array after in, found ']'"},
		{"type T[P in []int] struct{}", "2:10: in is a keyword of goty, so it cannot be a name"},
		{"type T[P is int] struct{}", "2:10: is is a keyword of goty, so it cannot be a name"},
		{"type T[P is int, Q any] struct{}", "2:10: is is a keyword of goty, so it cannot be a name"},
		{"type T [n + len(xs)]int", ""},
		{"type T[P match] struct{}", "2:10: match is a keyword of goty, so it cannot be a name"},
		{"match x { _ => 1 }", "2:1: expected declaration, found 'match', a keyword of goty"},
		{"var a = enum", "2:9: enum is a keyword of goty, so it cannot be a name"},
		{"var a = assert b", "2:9: assert is a keyword of goty, so it cannot be a name"},
		{"enum match { A }", "2:6: match is a keyword of goty, so it cannot be a name"},
		{"enum E { in, A(is int) }", "2:10: in is a keyword of goty, so it cannot be a name"},
		{"enum E { A @[enum] }", "2:14: expected name of an attribute, found 'enum', a keyword of goty"},
		{"func f() {\n\tassert\n}", "3:8: expected an expression after assert"},
		{"func f() {\n\terrdefer\n\tg()\n}", "3:10: expected an expression after errdefer"},
		{"func f() {\n\tx := match\n\tg()\n}", "3:12: expected an expression after match"},
		{"func f() {\n\tenum\n}", "3:2: enum is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\ta.\n\tmatch b { _ => 1 }\n}", "4:2: expected selector or type assertion, found 'match', a keyword of goty"},
		{"func f() {\n\tassert(t, a == b)\n}", "3:10: expected ')', found ','"},
		{"func f() {\n\tmatch(a)\n}", "3:2: match is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tprintln(match(a, b))\n}", "3:10: match is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tprintln(match (a, b))\n}", "3:22: expected '{' after the values to match, found ')'"},
		{"import \"x/match\"\n\nvar a = match(1)", "4:9: match is a keyword of goty, so it cannot be a name"}, // a package is not called
		{"import \"x/match\"\n\nvar a = match.F(1)", "4:9: match is a keyword of goty, so it cannot be a name: import the package with another one"},
		{"import \"x/in-progress\"\n\nvar in = progress.X", "4:5: in is a keyword of goty, so it cannot be a name"},
		{"import \"x/in\"\n\nvar in = 1", "4:5: in is a keyword of goty, so it cannot be a name"},
		{"func f(match int, xs []int) bool {\n\treturn match in xs\n}", "2:8: match is a keyword of goty, so it cannot be a name"},
		{"func f() bool {\n\treturn match in xs\n}", "3:9: match is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tok := match is Shape.Circle\n}", "3:8: match is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tassert in xs\n}", "3:2: assert is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\terrdefer is A\n}", "3:2: errdefer is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tassert is }", "3:9: is is a keyword of goty, so it cannot be a name"},
		{"import \"x/in/v2\"\n\nvar a = in.F()", "4:9: in is a keyword of goty, so it cannot be a name: import the package with another one"},
		{"import \"gopkg.in/in.v2\"\n\nvar a = in.F()", "4:9: in is a keyword of goty, so it cannot be a name: import the package with another one"},
		{"import \"x/go-is\"\n\nvar a = is.F()", "4:9: is is a keyword of goty, so it cannot be a name: import the package with another one"},
		{"import \"x/v2\"\n\nvar a = in.F()", "4:9: in is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tassert in\n}", "3:9: in is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tassert is\n}", "3:9: is is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tassert enum\n}", "3:9: enum is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\terrdefer errdefer f()\n}", "3:11: errdefer is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\terrdefer assert(a)\n}", "3:11: assert is a keyword of goty, so it cannot be a name"},
		{"func f() {\n\tx := match (a)\n}", "3:16: expected '{' after the value to match, found newline"},
		{"func f() {\n\ta b match c { _ => 1 }\n}", "3:4: expected ';', found b"},
		{"var a = f(in => in + 1)", "2:11: in is a keyword of goty, so it cannot be a name"},
		{"var a = f((in, is int) => in + is)", "2:12: in is a keyword of goty, so it cannot be a name"},
		{"var a = f(in: 1)", "2:11: in is a keyword of goty, so it cannot be a name"},
		{"var a = match b { A(in) => in }", "2:21: in is a keyword of goty, so it cannot be a name"},
		{"var a = match b { A(in float64) => in }", "2:21: in is a keyword of goty, so it cannot be a name"},
		{"var a = $\"{in}\"", "2:12: in is a keyword of goty, so it cannot be a name"},
		{"var a = $\"{match}\"", "2:12: match is a keyword of goty, so it cannot be a name"},
	} {
		_, err := parser.ParseFile(token.NewFileSet(), "", "package p\n"+tt.src+"\n", parser.SkipObjectResolution)
		if got := errString(err); !strings.HasPrefix(got, tt.err) || strings.HasSuffix(tt.err, "a name") && got[len(tt.err):] != "" && !strings.HasPrefix(got[len(tt.err):], " (and ") {
			t.Errorf("%s: error %q, want %q", tt.src, got, tt.err)
		}
	}
}

// TestKeywords checks the list of the keywords, where the scanner searches.
func TestKeywords(t *testing.T) {
	if !slices.IsSorted(scanner.Keywords) {
		t.Errorf("%v is not sorted", scanner.Keywords)
	}
	for _, word := range scanner.Keywords {
		if !scanner.IsKeyword(word) || token.IsKeyword(word) || scanner.IsKeyword(word+"s") || scanner.IsKeyword(strings.ToUpper(word)) {
			t.Errorf("IsKeyword is wrong for %s", word)
		}
	}
}

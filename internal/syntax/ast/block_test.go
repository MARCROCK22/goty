package ast_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// TestBlock checks the text of literals between """. In them, › is a tab, · a space, and ¬ a
// carriage return.
func TestBlock(t *testing.T) {
	const (
		first  = `the text of a """ begins on the line after it`
		spaces = "the indentation of this line has a space where that of the lines before it has a tab"
		tabs   = "the indentation of this line has a tab where that of the lines before it has a space"
	)
	for _, tt := range []struct {
		src, text string
		errs      string // each one with its line and column in src
	}{
		{"\"\"\"\n\"\"\"", "", ""},
		{"\"\"\"\n››\"\"\"", "", ""},
		{"\"\"\"·› ¬\n›a\n›\"\"\"", "a\n", ""},
		{"\"\"\"\n\n\"\"\"", "\n", ""},
		{"\"\"\"\na\"\"\"", "a", ""},
		{"\"\"\"\n››a\n››b\"\"\"", "a\nb", ""},
		{"\"\"\"\n››a\n››b\n››\"\"\"", "a\nb\n", ""},
		{"\"\"\"\n››a\n››b\n›\"\"\"", "›a\n›b\n", ""},
		{"\"\"\"\n›a\n›b\n›››\"\"\"", "a\nb\n", ""},
		{"\"\"\"\n›››a\n››b\n››››c\n›››\"\"\"", "›a\nb\n››c\n", ""},
		{"\"\"\"\n››a\n\n·\n››››\n››b··\n››\"\"\"", "a\n\n\n\nb··\n", ""},
		{"\"\"\"\n··a\n···b\n··\"\"\"", "a\n·b\n", ""},
		{"\"\"\"\n›··a\n›·b\n›\"\"\"", "··a\n·b\n", ""},
		{"\"\"\"\n›a\n›·›b\n›\"\"\"", "a\n·›b\n", ""},
		{"\"\"\"¬\n›a¬\n›¬\n›b¬\n›\"\"\"", "a\n\nb\n", ""},
		{"\"\"\"\n›\\n `x` \"\"\n›\"\"\"", "\\n `x` \"\"\n", ""},
		{"\"\"\"\n›\"a\"\"\"\"", "\"a\"", ""},
		{"\"\"\"\n›a\n›\"\"\"\"\"", "a\n\"\"", ""},

		{"\"\"\"\"\"\"", "", "1:4: " + first},
		{"\"\"\"abc\"\"\"", "abc", "1:4: " + first},
		{"\"\"\"·abc\n››d\n››\"\"\"", "abc\nd\n", "1:5: " + first},
		{"\"\"\"\n›a\n··b\n›c\n\"\"\"", "›a\n··b\n›c\n", ""}, // no indentation goes away
		{"\"\"\"\n›a\n··b\n›c\n›\"\"\"", "›a\n··b\n›c\n", "3:1: " + spaces},
		{"\"\"\"\n··a\n·›b\n··\"\"\"", "·a\n›b\n", "3:2: " + tabs},
		{"\"\"\"\n›a\n·\"\"\"", "›a\n", "3:1: " + spaces},
		{"\"\"\"·a\n··b\n›c\"\"\"", "a\n··b\n›c", "1:5: " + first + "; 3:1: " + tabs},

		// Without the last quotes, there is another error.
		{"\"\"\"", "", "1:4: " + first},
		{"\"\"\"\n›a\n·", "a\n", ""},
	} {
		chars := strings.NewReplacer("›", "\t", "·", " ", "¬", "\r")
		src := chars.Replace(tt.src)
		b, errs := ast.NewBlock(src, nil)
		if got, want := b.Text(), chars.Replace(tt.text); got != want {
			t.Errorf("%q: the text is %q, want %q", src, got, want)
		}
		var got []string
		for _, err := range errs {
			before := src[:err.Offset]
			line := strings.Count(before, "\n")
			got = append(got, string(rune('1'+line))+":"+string(rune('0'+len(before)-strings.LastIndex(before, "\n")))+": "+err.Msg)
		}
		if got := strings.Join(got, "; "); got != tt.errs {
			t.Errorf("%q: errors %q, want %q", src, got, tt.errs)
		}
	}
}

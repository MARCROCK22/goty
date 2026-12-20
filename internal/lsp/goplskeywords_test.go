package lsp

import (
	"slices"
	"strings"
	"testing"
)

const keywordsSource = `package main

import (
	"errors"
	"fmt"
)

enum Level { Low, High }

enum Shape {
	Circle(r float64)
	Empty
}

type user struct {
	level Level
	name  string
}

func draw(s Shape, l Level, u *user, matched bool) (int, error) {
	err, names := errors.New("a"), []string{"a"}
	fmt.Println(s, l, u, err, names, matched)
	// here
	return 1, nil
}

func main() { fmt.Println(draw(Shape.Empty, Level.Low, nil, true)) }
`

// TestGoplsKeywords checks that the words of goty are among the completions of gopls while
// somebody writes them.
func TestGoplsKeywords(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{
		"go.mod":     enumFiles["go.mod"],
		name:         keywordsSource,
		"x_test.gty": "package main\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {\n\t// here\n}\n",
		"y.go":       "package main\n\nfunc y() {\n\t// here\n}\n",
	})
	for _, file := range []string{name, "x_test.gty", "y.go"} {
		s.open(file)
		s.wait(file)
	}

	for _, c := range []struct {
		file     string
		code     string // | is the cursor
		keywords string
		first    string // what is before the rest
		after    string // what is before the last keyword
	}{
		{name, "errd|", "errdefer", "", ""},
		{name, "e|", "else errdefer", "err", "errors"},
		{name, "er|", "errdefer", "err", "errors"},
		{name, "ret|", "return", "", ""},
		{name, "if matched {\n\t\terrd|\n\t}", "errdefer", "", ""},
		{name, "if matched {\n\t\tdef|\n\t}", "defer", "", ""},
		{name, "match s {\n\t\tCircle(r) => { errd| }\n\t\tEmpty => {}\n\t}", "errdefer", "", ""},
		{name, "match s {\n\t\tCircle(r) => { ret| }\n\t\tEmpty => {}\n\t}", "return", "", ""},
		{name, "func() error {\n\t\terrd|\n\t\treturn nil\n\t}()", "errdefer", "", ""},
		{name, "ass|", "", "", ""},
		{name, "mat|", "match", "matched", "matched"},
		{name, "x := mat|", "match", "matched", "matched"},
		{name, "x := i|", "if", "", ""},
		{name, "x := if matched { 1 } el|", "else", "else", ""},
		{name, "_ = match s {\n\t\tCircle(r) i| => 1\n\t\tEmpty => 2\n\t}", "if", "if", ""},
		{name, "if s i| {\n\t}", "is in", "is", "is"},
		{name, "if s i|", "is in", "is", "is"},
		{name, "if u.level i| {\n\t}", "is in", "is", "is"},
		{name, "if u.name i| {\n\t}", "in", "in", ""},
		{name, "if missing i| {\n\t}", "is in", "is", "is"},
		{name, "if matched && u.name i|", "in", "in", ""},
		{name, "ok := l i|", "is in", "is", "is"},
		{name, "ok := l.i|", "", "", ""},
		{name, "ok := l is|", "is", "is", ""},
		{name, "// errd|", "", "", ""},
		{name, "fmt.Println(\"errd|\")", "", "", ""},
		{name, "fmt.Println($\"errd|\")", "", "", ""},
		{name, "fmt.Println($\"{mat|}\")", "match", "matched", "matched"},
		{name, "|", "", "", ""},
		{"x_test.gty", "ass|", "assert", "", ""},
		{"x_test.gty", "x := ass|", "", "", ""},
		{"x_test.gty", "errd|", "errdefer", "", ""},
		{"y.go", "errd|", "", "", ""},
		{"y.go", "mat|", "", "", ""},
	} {
		const here = "\t// here"
		before, after, _ := strings.Cut(c.code, "|")
		s.edit(c.file, here, "\t"+before+after+"\n"+here)
		_, all := s.items(c.file, "\t"+before+"|"+after+"\n"+here)
		if got := strings.Join(s.keywords, " "); got != c.keywords {
			t.Errorf("%s: the keywords are %q, want %q", c.code, got, c.keywords)
		} else if c.first != "" && all[0] != c.first {
			t.Errorf("%s: the first completion is %q, want %q", c.code, all[0], c.first)
		} else if c.after != "" && slices.Index(all, c.after) > slices.Index(all, s.keywords[len(s.keywords)-1]) {
			t.Errorf("%s: %s is not before the keywords: %q", c.code, c.after, all)
		}
		if !slices.IsSorted(s.sorts) {
			t.Errorf("%s: the order is %q", c.code, s.sorts)
		}
		s.edit(c.file, "\t"+before+after+"\n"+here, here)
	}

	// At the top of the file.
	s.edit(name, "func main", "en\n\nfunc main")
	if _, all := s.items(name, "en|\n\nfunc main"); !slices.Contains(all, "enum") {
		t.Errorf("the completions of a declaration are %q", all)
	}
	s.edit(name, "en\n\nfunc main", "@[flag]\nen\n\nfunc main")
	if _, all := s.items(name, "en|\n\nfunc main"); !slices.Contains(all, "enum") {
		t.Errorf("the completions after the attributes are %q", all)
	}
	s.stop(served)
}

package lsp

import (
	"slices"
	"strings"
	"testing"
	"time"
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
		{name, "match s {\n\t\tShape.Circle(r) => { errd| }\n\t\tShape.Empty => {}\n\t}", "errdefer", "", ""},
		{name, "match s {\n\t\tShape.Circle(r) => { ret| }\n\t\tShape.Empty => {}\n\t}", "return", "", ""},
		{name, "func() error {\n\t\terrd|\n\t\treturn nil\n\t}()", "errdefer", "", ""},
		{name, "us|", "use", "", ""},
		{name, "for {\n\t\tus|\n\t}", "use", "", ""},
		{name, "ass|", "", "", ""},
		{name, "mat|", "match", "matched", "matched"},
		{name, "x := mat|", "match", "matched", "matched"},
		{name, "x := i|", "if", "", ""},
		{name, "x := g|", "go", "", ""},
		{name, "return g|", "go", "", ""},
		{name, "g|", "go goto", "", ""},
		{name, "x := if matched { 1 } el|", "else", "else", ""},
		{name, "_ = match s {\n\t\tShape.Circle(r) i| => 1\n\t\tShape.Empty => 2\n\t}", "if", "if", ""},
		{name, "if s i| {\n\t}", "is in", "is", "is"},
		{name, "if s i|", "is in", "is", "is"},
		{name, "if u.level i| {\n\t}", "is in", "is", "is"},
		{name, "if u.name i| {\n\t}", "in", "in", ""},
		{name, "if missing i| {\n\t}", "in is", "in", ""},
		{name, "for s i| {\n\t}", "is", "is", ""},
		{name, "for matched i| {\n\t}", "", "", ""},
		{name, "for n := 0; s i|; n++ {\n\t}", "is in", "is", "is"},
		{name, "x := if matched { 1 } else i|", "if", "", ""},
		{name, "_ = match s {\n\t\tShape.Circle(r) => i|\n\t}", "if", "", ""},
		{name, "err| := errors.New(\"\")", "", "", ""},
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
		{"x_test.gty", "errd|", "", "", ""}, // TestX does not return an error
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

	// "is" is there only after an enum also if nothing in the file needed the types, which may
	// not be there yet the first time.
	s.edit("x_test.gty", "\t// here", "\tname := \"a\"\n\tif name i\n\t// here")
	for range 100 {
		if s.items("x_test.gty", "name i|\n"); slices.Equal(s.keywords, []string{"in"}) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !slices.Equal(s.keywords, []string{"in"}) {
		t.Errorf("the keywords after a string are %q", s.keywords)
	}

	// What has the name of a keyword in Go is not among the completions in a .gty file.
	s.edit("y.go", "func y() {", "var in, matching = 1, 2\n\nfunc y() {")
	s.edit("y.go", "\t// here", "\t_ = i\n\t// here")
	for range 100 {
		if _, all := s.items("y.go", "_ = i|\n"); slices.Contains(all, "in") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, all := s.items("y.go", "_ = i|\n"); !slices.Contains(all, "in") {
		t.Errorf("the completions in Go are %q", all)
	}
	s.edit(name, "\t// here", "\t_ = i\n\t_ = mat\n\t// here")
	if _, all := s.items(name, "_ = i|\n"); slices.Contains(all, "in") {
		t.Errorf("the completions in goty are %q", all)
	}
	if _, all := s.items(name, "_ = mat|\n"); !slices.Contains(all, "matching") || !slices.Contains(all, "match") {
		t.Errorf("the completions in goty are %q", all)
	}
	s.edit(name, "\t_ = i\n\t_ = mat\n\t// here", "\t// here")

	// A rename to a keyword, where a .gty file would have it.
	s.edit("y.go", "\t_ = i\n", "")
	s.edit(name, "\t// here", "\t_ = matching\n\t// here")
	s.wait(name)
	for _, c := range []struct{ file, mark, to, err string }{
		{name, "err, na|mes :=", "in", "goty-lsp cannot use the name in: it is a keyword of goty, which cannot be a name in a .gty file"},
		{"y.go", "var in, matchi|ng", "match", "goty-lsp cannot use the name match: it is a keyword of goty, which cannot be a name in a .gty file"},
		{"y.go", "var i|n, matching", "is", ""},
	} {
		params := s.params(c.file, c.mark)
		params["newName"] = c.to
		m := s.request("textDocument/rename", params)
		if c.err == "" && (len(m.Error) > 0 || !strings.Contains(string(m.Result), `"newText":"is"`)) || c.err != "" && !strings.Contains(string(m.Error), c.err) {
			t.Errorf("rename at %s to %s: %s, %s", c.mark, c.to, m.Result, m.Error)
		}
	}
	s.edit(name, "\t_ = matching\n\t// here", "\t// here")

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

// TestGoplsFirstKeyword checks the same in a module without any syntax of goty yet: nothing is
// translated there.
func TestGoplsFirstKeyword(t *testing.T) {
	for _, name := range []string{"x.gty", "x.goty", "x_test.gty"} {
		t.Run(name, func(t *testing.T) {
			s, served := startGotySession(t, map[string]string{
				"go.mod": enumFiles["go.mod"],
				name:     "package main\n\nfunc show(name string) error {\n\t// here\n\treturn nil\n}\n\n// top\n",
				"y.go":   "package main\n\nvar in, matching = 1, 2\n",
			})
			s.open(name)
			s.open("y.go")
			for _, c := range []struct{ place, code, keyword string }{
				{"\t// here", "\terrd|", "errdefer"},
				{"\t// here", "\tus|", "use"},
				{"\t// here", "\tx := mat|", "match"},
				{"\t// here", "\tx := i|", "if"},
				{"\t// here", "\tif name i|", "in"},
				{"\t// here", "\tass|", "assert"},
				{"// top", "en|", "enum"},
			} {
				code := strings.Replace(c.code, "|", "", 1)
				s.edit(name, c.place, code+"\n"+c.place)
				s.items(name, c.code+"\n"+c.place)
				if got, want := slices.Contains(s.keywords, c.keyword), c.keyword != "assert" || name == "x_test.gty"; got != want {
					t.Errorf("%s: the keywords are %q", c.code, s.keywords)
				}
				s.edit(name, code+"\n"+c.place, c.place)
			}

			// Without a translation too, what has the name of a keyword in Go is not among the
			// completions of the .gty file, and a rename cannot put one there.
			s.edit(name, "\t// here", "\t_ = matching\n\t_ = i\n\t// here")
			for range 100 {
				if _, all := s.items(name, "_ = i|\n"); slices.Contains(all, "int") {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if _, all := s.items(name, "_ = i|\n"); slices.Contains(all, "in") || !slices.Contains(all, "int") {
				t.Errorf("the completions in goty are %q", all)
			}
			s.edit(name, "\t_ = i\n", "")
			for _, c := range []struct{ file, mark, to, err string }{
				{name, "_ = matchi|ng", "match", "goty-lsp cannot use the name match: it is a keyword of goty, which cannot be a name in a .gty file"},
				{"y.go", "var in, matchi|ng", "match", "goty-lsp cannot use the name match: it is a keyword of goty, which cannot be a name in a .gty file"},
				{"y.go", "var i|n, matching", "is", ""},
			} {
				params := s.params(c.file, c.mark)
				params["newName"] = c.to
				m := s.request("textDocument/rename", params)
				if c.err == "" && (len(m.Error) > 0 || !strings.Contains(string(m.Result), `"newText":"is"`)) || c.err != "" && !strings.Contains(string(m.Error), c.err) {
					t.Errorf("rename at %s to %s: %s, %s", c.mark, c.to, m.Result, m.Error)
				}
			}
			s.stop(served)
		})
	}
}

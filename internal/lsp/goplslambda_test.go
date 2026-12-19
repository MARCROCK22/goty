package lsp

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

const lambdaUse = `package main

import (
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"example.com/m/lib"
)

type User struct {
	ID   int
	Name string
}

// Title is for the page.
func (u User) Title() string { return "User " + u.Name }

func find(users []User, id int) int {
	return slices.IndexFunc(users, (u) => u.ID == id)
}

func main() {
	users := []User{{1, "Ana"}, {2, "Luis"}}
	slices.SortFunc(users, (a, b) => cmp.Compare(a.Name, b.Name))
	titles := lib.Map(users, u => u.Title())
	http.HandleFunc("/", (w, r) => {
		fmt.Fprintln(w, titles, r.URL)
	})
	nums, err := lib.MapErr(titles, s => {
		n := strconv.Atoi(s)? "number " + s
		return n * 2, nil
	})
	fmt.Println(find(users, 2), nums, err)
}
`

const lambdaLib = `package lib

// Map applies f to each element.
func Map[T, R any](list []T, f func(T) R) []R {
	var out []R
	for _, x := range list {
		out = append(out, f(x))
	}
	return out
}

func MapErr[T, R any](list []T, f func(T) (R, error)) ([]R, error) { return nil, nil }
`

var lambdaFiles = map[string]string{
	"go.mod":     "module example.com/m\n\ngo 1.27\n",
	"use.gty":    lambdaUse,
	"lib/lib.go": lambdaLib,
}

// TestGoplsLambda checks what an editor gets in lambdas.
func TestGoplsLambda(t *testing.T) {
	s, served := startGotySession(t, maps.Clone(lambdaFiles))
	use := "use.gty"
	s.open(use)
	s.wait(use)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"(|u) => u.ID", "```go\nvar u User\n```", "use.gty:22:u", []string{"use.gty:22:u", "use.gty:22:u"}},
		{"(u) => |u.ID", "```go\nvar u User\n```", "use.gty:22:u", []string{"use.gty:22:u", "use.gty:22:u"}},
		{"u.I|D ==", "```go\nfield ID int", "use.gty:14:ID", []string{"use.gty:14:ID", "use.gty:22:ID"}},
		{"== i|d)", "```go\nvar id int\n```", "use.gty:21:id", []string{"use.gty:21:id", "use.gty:22:id"}},
		{"(a, |b) =>", "```go\nvar b User\n```", "use.gty:27:b", []string{"use.gty:27:b", "use.gty:27:b"}},
		{"u => u.Ti|tle", "```go\nfunc (u User) Title() string\n```\n\n---\n\nTitle is for the page.", "use.gty:19:Title", []string{"use.gty:19:Title", "use.gty:28:Title"}},
		{"|u => u.Title", "```go\nvar u User\n```", "use.gty:28:u", []string{"use.gty:28:u", "use.gty:28:u"}},
		{"(w, |r) =>", "```go\nvar r *http.Request\n```", "use.gty:29:r", []string{"use.gty:29:r", "use.gty:30:r"}},
		{"|w, titles", "```go\nvar w http.ResponseWriter\n```", "use.gty:29:w", []string{"use.gty:29:w", "use.gty:30:w"}},
		{"|n := strconv", "```go\nvar n int\n```", "use.gty:33:n", []string{"use.gty:33:n", "use.gty:34:n"}},
		{"\"number \" + |s", "```go\nvar s string\n```", "use.gty:32:s", []string{"use.gty:32:s", "use.gty:33:s", "use.gty:33:s"}},
		{"lib.M|ap(", "```go\nfunc lib.Map(list []User, f func(User) string) []string // func[T, R any](list []T, f func(T) R) []R\n```", "lib/lib.go:4:Map", []string{"lib/lib.go:4:Map", "use.gty:28:Map"}},
	} {
		if got := s.hover(use, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(use, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		params := s.params(use, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}

	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"(|u) => u.ID", "user", []string{"use.gty:22:u=user", "use.gty:22:u=user"}},
		{"(a, |b) =>", "c", []string{"use.gty:27:b=c", "use.gty:27:b=c"}},
		{"|w, titles", "out", []string{"use.gty:29:w=out", "use.gty:30:w=out"}},
		{"u.Na|me }", "First", []string{"use.gty:15:Name=First", "use.gty:19:Name=First", "use.gty:27:Name=First", "use.gty:27:Name=First"}},
	} {
		if got := s.rename(use, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}

	tokens := s.tokens(use, map[string]any{"uri": s.uri(use)})
	for line, want := range map[string][]string{
		"22": {"22:return:keyword", "22:slices:namespace", "22:IndexFunc:function", "22:users:parameter", "22:u:parameter", "22:u:parameter", "22:ID:property", "22:==:operator", "22:id:parameter"},
		"28": {"28:titles:variable", "28::=:operator", "28:lib:namespace", "28:Map:function", "28:users:variable", "28:u:parameter", "28:u:parameter", "28:Title:method"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}

	// The signature of the call around, also from inside the lambda.
	for mark, want := range map[string]string{
		"lib.Map(|users":         "Map(list []User, f func(User) string) []string: list []User",
		"cmp.Compare(a.Name,| b": "Compare(x string, y string) int: y string",
	} {
		if got := s.signature(use, mark); got != want {
			t.Errorf("signature at %s: %s", mark, got)
		}
	}
	s.stop(served)
}

// TestGoplsLambdaEdits checks what an editor gets while somebody writes a
// lambda.
func TestGoplsLambdaEdits(t *testing.T) {
	s, served := startGotySession(t, maps.Clone(lambdaFiles))
	use := "use.gty"
	s.open(use)
	s.wait(use)

	// Completion in the body, when the rest is not there yet.
	last := "u => u.Title()"
	write := func(text string) {
		t.Helper()
		s.edit(use, "lib.Map(users, "+last, "lib.Map(users, "+text)
		last = text
	}
	for _, c := range []struct {
		code, mark string
		want       []string
	}{
		{"u => u.", "users, u => u.|", []string{"ID", "Name", "Title"}},
		{"u => { return u. }", "{ return u.| }", []string{"ID", "Name", "Title"}},
		{"(u) => strconv.Itoa(u.)", "Itoa(u.|)", []string{"ID", "Name", "Title"}},
		{"u => if u. { 1 } else { 2 }", "if u.| {", []string{"ID", "Name", "Title"}},
		{"u => use", "u => use|", []string{"users", "User"}},
		{"u => fmt.Sprint(u, u.N)", "(u, u.N|)", []string{"Name"}},
	} {
		write(c.code)
		got := s.complete(use, c.mark)
		for _, want := range c.want {
			if !slices.Contains(got, want) {
				t.Errorf("completion in %s: %q, want %q", c.code, got, want)
				break
			}
		}
	}

	// Errors.
	write("u => u.Nam")
	s.wait(use, "use.gty:28:Nam: u.Nam undefined (type User has no field or method Nam)")
	write("(u, i) => u.Name")
	s.wait(use, "use.gty:28:(u, i) => u.Name: the lambda has 2 parameters, but func(User) R has 1")
	write("u =>")
	s.wait(use, "use.gty:28:: expected operand, found ')'")
	write("u => u.Title()")
	s.wait(use)
	s.edit(use, "titles := lib.Map", "f := x => x * 2\n\ttitles := lib.Map")
	s.wait(use, "use.gty:28:f: declared and not used: f", "use.gty:28:x: cannot infer the type of x: write it, as in (x int) => x * 2")
	s.edit(use, "f := x =>", "f := (x int) =>")
	s.wait(use, "use.gty:28:f: declared and not used: f")
	s.edit(use, "f := (x int)", "_ = (x int)")
	s.wait(use)
	s.stop(served)
}

// TestGoplsLambdaFormat checks that the types that goty infers are in the code
// after formatting it.
func TestGoplsLambdaFormat(t *testing.T) {
	files := maps.Clone(lambdaFiles)
	files["opt/opt.gty"] = "package opt\n\nenum Option[T any] { Some(value T); None }\n"
	files["opts.gty"] = "package main\n\nimport \"example.com/m/opt\"\n\nvar (\n\tone = opt.Option.Some(1)\n\tno opt.Option[User] = opt.Option.None\n)\n"
	s, served := startGotySession(t, files)
	use := "use.gty"
	s.open(use)
	s.wait(use)
	if got, want := s.format(use), []string{
		"return slices.IndexFunc(users, (u User) bool => u.ID == id)",
		"slices.SortFunc(users, (a, b User) int => cmp.Compare(a.Name, b.Name))",
		"titles := lib.Map(users, (u User) string => u.Title())",
		`http.HandleFunc("/", (w http.ResponseWriter, r *http.Request) => {`,
		"nums, err := lib.MapErr(titles, (s string) (int, error) => {",
	}; !slices.Equal(got, want) {
		t.Errorf("formatting changes %q, want %q", got, want)
	}
	s.wait(use)
	if got := s.format(use); len(got) > 0 {
		t.Errorf("formatting again changes %q", got)
	}

	// With errors, what is known is there.
	s.edit(use, "(u User) string => u.Title()", "u  => u.Title() + x")
	s.wait(use, "use.gty:28:x: undefined: x")
	if got, want := s.format(use), []string{"titles := lib.Map(users, (u User) => u.Title() + x)"}; !slices.Equal(got, want) {
		t.Errorf("formatting a file with errors changes %q, want %q", got, want)
	}
	s.edit(use, " + x)", ")")
	s.wait(use)

	s.open("opts.gty")
	s.wait("opts.gty")
	if got, want := s.format("opts.gty"), []string{"one                  = opt.Option[int].Some(1)", "no  opt.Option[User] = opt.Option[User].None"}; !slices.Equal(got, want) {
		t.Errorf("formatting enums changes %q, want %q", got, want)
	}
	s.wait("opts.gty")
	s.stop(served)
}

package lsp

import (
	"slices"
	"strings"
	"testing"
)

const goCallsSource = `package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

type store struct{ name string }

// get returns what has that id.
func (s *store) get(id int, times int = 1) (string, error) { return s.name, nil }

func warm(n int) {}

func load(s *store, id int) (string, error) {
	text, data := go (s.get(id), os.ReadFile(s.name))? $"loading {id}"
	first, err, last := go (
		s.get(id, times: 2),
		strings.ToUpper(text), // the last one
	)
	go (warm(id), warm(len(data)))
	go (s.get(id+1), func() { s.name = first }())?
	return last, errors.Join(err, nil)
}

func main() {
	fmt.Println(load(&store{"a"}, 1))
}
`

// TestGoplsGoCalls checks what an editor gets for several calls at the same time.
func TestGoplsGoCalls(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: goCallsSource})
	s.open(name)
	s.wait(name)

	get := []string{"x.gty:13:get", "x.gty:18:get", "x.gty:20:get", "x.gty:24:get"}
	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string // empty: not checked
		refs  []string
	}{
		{"\tte|xt, data", "```go\nvar text string\n```", "x.gty:18:text", []string{"x.gty:18:text", "x.gty:21:text"}},
		{"text, da|ta :=", "```go\nvar data []byte\n```", "x.gty:18:data", []string{"x.gty:18:data", "x.gty:23:data"}},
		{"first, er|r, last", "```go\nvar err error\n```", "x.gty:19:err", []string{"x.gty:19:err", "x.gty:25:err"}},
		{"err, la|st", "```go\nvar last string\n```", "x.gty:19:last", []string{"x.gty:19:last", "x.gty:25:last"}},
		{"go (s.g|et(id),", "```goty\nfunc (s *store) get(id int, times int = 1) (string, error)\n```", "x.gty:13:get", get},
		{"\t\ts.g|et(id", "```goty\nfunc (s *store) get(id int, times int = 1) (string, error)\n```", "x.gty:13:get", get},
		{"get(i|d), os", "```go\nvar id int\n```", "x.gty:17:id", nil},
		{"strings.ToU|pper", "```go\nfunc strings.ToUpper(s string) string\n```", "", nil},
		{"ToUpper(te|xt)", "```go\nvar text string\n```", "x.gty:18:text", nil},
		{"go (wa|rm(id)", "```go\nfunc warm(n int)\n```", "x.gty:15:warm", []string{"x.gty:15:warm", "x.gty:23:warm", "x.gty:23:warm"}},
		{"s.name = fi|rst", "```go\nvar first string\n```", "x.gty:19:first", nil},
		{"$\"loading {i|d}", "```go\nvar id int\n```", "x.gty:17:id", nil},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); c.def != "" && !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		params := s.params(name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); c.refs != nil && !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}
	if got, want := s.rename(name, "\tte|xt, data", "body"), []string{"x.gty:18:text=body", "x.gty:21:text=body"}; !slices.Equal(got, want) {
		t.Errorf("rename: %q", got)
	}
	if got, want := s.rename(name, "\t\ts.g|et(", "read"), []string{"x.gty:12:get=read", "x.gty:13:get=read", "x.gty:18:get=read", "x.gty:20:get=read", "x.gty:24:get=read"}; !slices.Equal(got, want) {
		t.Errorf("rename of a method: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	if got, want := tokens["23"], []string{"23:warm:function", "23:id:parameter", "23:warm:function", "23:len:function", "23:data:variable"}; !slices.Equal(got, want) {
		t.Errorf("semantic tokens: %q", got)
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	// While somebody writes one.
	for _, c := range []struct{ code, has string }{
		{"a, b := go (s.|", "get"},
		{"a, b := go (s.|)", "get"},
		{"a, b := go (warm(1), s.|)", "get"},
		{"a, b := go (warm(1), s.|)?", "get"},
		{"a, b := go (s.get(1), s.ge|(2))?", "get"},
		{"a, b := go (s.get(1), s.get(i|))?", "id"},
		{"go (warm(1), wa|)", "warm"},
		{"go (warm(1), wa|", "warm"},
		{"go (warm(1), |)", "warm"},
		{"go (\n\t\twarm(1),\n\t\ts.|\n\t)?", "get"},
		{"go (warm(1), func() { s.| }())", "name"},
		{"go (warm(1), warm(2), |)", "warm"},
		{"go (|)", "warm"},
	} {
		const before = "\treturn last"
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit(name, before, "\t"+line+rest+"\n"+before)
		if _, all := s.items(name, "\t"+line+"|"+rest+"\n"+before); c.has != "" && !slices.Contains(all, c.has) {
			t.Errorf("completions at %s: %q, want %s", c.code, all, c.has)
		}
		s.edit(name, "\t"+line+rest+"\n"+before, before)
	}

	// Errors, once each.
	s.wait(name)
	for _, c := range []struct{ old, new, want string }{
		{"warm(id), ", "1, ", "x.gty:23:1: go (...) is for calls of functions, and 1 is not one"},
		{"go (warm(id), ", "go (warm(\"a\"), ", "x.gty:23:\"a\": cannot use \"a\" (untyped string constant) as int value in argument to warm"},
		{"text, data := go", "text, data, last := go", "x.gty:18:go (s.get(id), os.ReadFile(s.name))? $\"loading {id}\": assignment mismatch: 3 variables but go (s.get(id), os.ReadFile(s.name))? returns 2 values"},
		{"s.get(id), os", "s.get(id)?, os", "x.gty:18:?: the ? for calls at the same time goes after the parentheses, and is for all of them: go (...)?"},
		{"go (warm(id), warm(len(data)))", "go (warm(id), warm(len(data)))?", "x.gty:23:go (warm(id), warm(len(data))): cannot use ? on calls of which none has an error as its last result: go (warm(id), warm(len(data))) (no value)"},
	} {
		s.edit(name, c.old, c.new)
		s.wait(name, c.want)
		s.edit(name, c.new, c.old)
		s.wait(name)
	}
	s.stop(served)
}

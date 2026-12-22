package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const goForSource = `package main

import (
	"fmt"
	"os"
)

type user struct{ name string }

// get returns the user with that id.
func get(id int, times int = 1) (*user, error) { return &user{"a"}, nil }

func warm(n int) {}

func load(ids []int, limit int) ([]*user, error) {
	users := go(limit) for i, id := range ids {
		if id < 0 {
			return nil
		}
		u := get(id)? $"loading {i}"
		return u
	}?
	names, err := go for _, u := range users { os.ReadFile(u.name) }
	go for _, id := range ids { warm(id) }
	fmt.Println(len(names), err)
	return users, nil
}

func main() {
	fmt.Println(load([]int{1}, 8))
}
`

// TestGoplsGoFor checks what an editor gets for a loop that runs its body for all the elements at
// the same time.
func TestGoplsGoFor(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: goForSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string // empty: not checked
		refs  []string
	}{
		{"\tus|ers :=", "```go\nvar users []*user\n```", "x.gty:16:users", []string{"x.gty:16:users", "x.gty:23:users", "x.gty:26:users"}},
		{"go(li|mit)", "```go\nvar limit int\n```", "x.gty:15:limit", nil},
		{"for i|, id", "```go\nvar i int\n```", "x.gty:16:i", []string{"x.gty:16:i", "x.gty:20:i"}},
		{"i, i|d := range", "```go\nvar id int\n```", "x.gty:16:id", []string{"x.gty:16:id", "x.gty:17:id", "x.gty:20:id"}},
		{"range id|s {\n\t\tif", "```go\nvar ids []int\n```", "x.gty:15:ids", nil},
		{"if i|d < 0", "```go\nvar id int\n```", "x.gty:16:id", nil},
		{"u := ge|t(", "```goty\nfunc get(id int, times int = 1) (*user, error)\n```", "x.gty:11:get", []string{"x.gty:11:get", "x.gty:20:get"}},
		{"loading {i|}", "```go\nvar i int\n```", "x.gty:16:i", nil},
		{"return u|\n", "```go\nvar u *user\n```", "x.gty:20:u", []string{"x.gty:20:u", "x.gty:21:u"}},
		{"\tna|mes, err", "```go\nvar names [][]byte\n```", "x.gty:23:names", nil},
		{"names, er|r", "```go\nvar err error\n```", "x.gty:23:err", nil},
		{"os.Read|File", "```go\nfunc os.ReadFile(name string) ([]byte, error)\n```", "", nil},
		{"(u.na|me)", "```go\nfield name string\n```", "x.gty:8:name", nil},
		{"wa|rm(id)", "```go\nfunc warm(n int)\n```", "x.gty:13:warm", nil},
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
	if got, want := s.rename(name, "i, i|d := range", "n"), []string{"x.gty:16:id=n", "x.gty:17:id=n", "x.gty:20:id=n"}; !slices.Equal(got, want) {
		t.Errorf("rename: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	if got, want := tokens["24"], []string{"24:for:keyword", "24:_:variable", "24:id:variable", "24:range:keyword", "24:ids:parameter", "24:warm:function", "24:id:variable"}; !slices.Equal(got, want) {
		t.Errorf("semantic tokens: %q", got)
	}
	var folds []struct {
		StartLine int `json:"startLine"`
		EndLine   int `json:"endLine"`
	}
	json.Unmarshal(s.call("textDocument/foldingRange", map[string]any{"textDocument": map[string]any{"uri": s.uri(name)}}), &folds)
	lines := make(map[int]int)
	for _, f := range folds {
		lines[f.StartLine+1] = f.EndLine + 1
	}
	if lines[16] != 22 || lines[17] != 19 {
		t.Errorf("folding ranges: %v", lines)
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	// While somebody writes one.
	for _, c := range []struct{ code, has string }{
		{"a := go f|", "for"},
		{"a := go(8) f|", "for"},
		{"a := go for _, u := range us|", "users"},
		{"a := go for _, u := range us| {\n\t}", "users"},
		{"a := go for _, u := range users { u.| }", "name"},
		{"a := go for _, u := range users { u.| }?", "name"},
		{"a := go for _, u := range users { u.|", "name"},
		{"go for _, u := range users { u.| }", "name"},
		{"go for _, u := range users {\n\t\tu.|\n\t}?", "name"},
		{"a := go for _, u := range users {\n\t\tu := get(1)?\n\t\treturn u.|\n\t}?", "name"},
		{"a := go for _, u := range users {\n\t\tif u != nil {\n\t\t\tu.|\n\t\t}\n\t\treturn 1\n\t}", "name"},
		{"a := go(li|) for _, u := range users { u }", "limit"},
		{"a := go(li|", "limit"},
		{"(go for _, u := range users { u })[0].|", "name"},
	} {
		const before = "\treturn users, nil"
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit(name, before, "\t"+line+rest+"\n"+before)
		if _, all := s.items(name, "\t"+line+"|"+rest+"\n"+before); !slices.Contains(all, c.has) {
			t.Errorf("completions at %s: %q, want %s", c.code, all, c.has)
		} else if i := slices.Index(all, "for"); i >= 0 && slices.Contains(all[i+1:], "for") {
			t.Errorf("completions at %s: for is twice in %q", c.code, all)
		}
		s.edit(name, "\t"+line+rest+"\n"+before, before)
	}

	// Errors, once each.
	s.wait(name)
	for _, c := range []struct{ old, new, want string }{
		{"warm(id) }", "warm(id + u) }", "x.gty:24:u: undefined: u"},
		{"warm(id) }", "limit = id }", "x.gty:24:limit: cannot assign to limit in the body of go for: limit is not of the element, and all of them would do it at the same time"},
		{"go(limit)", "go(0)", "x.gty:16:0: the limit of go for must be at least 1, and is 0: no element could run"},
		{"names, err :=", "names, err, _ :=", "x.gty:23:go for _, u := range users { os.ReadFile(u.name) }: assignment mismatch: 3 variables but go for _, u := range users {…} gives 2 values"},
		{"warm(id) }", "warm(id) }?", "x.gty:24:for: cannot use ? on a go for whose body never gives an error"},
		{"return nil\n\t\t}", "break\n\t\t}", "x.gty:18:break: break cannot end a go for, whose elements are all running: return an error for no other one to start"},
		{"go for _, id", "go for id := 0; _, id", "x.gty:24:: go for is only for a loop with range: go for i, x := range list { … }"},
	} {
		s.edit(name, c.old, c.new)
		s.wait(name, c.want)
		s.edit(name, c.new, c.old)
		s.wait(name)
	}
	s.stop(served)
}

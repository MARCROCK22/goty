package lsp

import (
	"slices"
	"strings"
	"testing"
)

const useSource = `package main

import (
	"fmt"
	"io"
	"os"
)

type lock struct{ name string }

func (l *lock) Close() {}

func find(paths []string, word string) (string, error) {
	for _, path := range paths {
		use f := os.Open(path)?
		use l := &lock{path}
		text := io.ReadAll(f)?
		if string(text) == word {
			return l.name, nil
		}
	}
	use  l := &lock{word}
	return l.name, nil
}

func main() {
	fmt.Println(find(nil, "a"))
}
`

// TestGoplsUse checks what an editor gets for the variables of a use.
func TestGoplsUse(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: useSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string // empty: not checked
		refs  []string
	}{
		{"use |f :=", "```go\nvar f *os.File\n```", "x.gty:15:f", []string{"x.gty:15:f", "x.gty:17:f"}},
		{"use f := os.Op|en", "```go\nfunc os.Open(name string) (*os.File, error)\n```", "", nil},
		{"use |l := &lock{path}", "```go\nvar l *lock\n```", "x.gty:16:l", []string{"x.gty:16:l", "x.gty:19:l"}},
		{"return |l.name, nil\n\t\t}", "```go\nvar l *lock\n```", "x.gty:16:l", nil},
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
	if got := s.rename(name, "return |l.name, nil\n\t\t}", "held"); !slices.Equal(got, []string{"x.gty:16:l=held", "x.gty:19:l=held"}) {
		t.Errorf("rename: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	if got, want := tokens["15"], []string{"15:f:variable", "15::=:operator", "15:os:namespace", "15:Open:function", "15:path:variable"}; !slices.Equal(got, want) {
		t.Errorf("semantic tokens: %q", got)
	}
	if got := s.format(name); !slices.Equal(got, []string{"use l := &lock{word}"}) {
		t.Errorf("format: %q", got)
	}

	// While somebody writes one.
	const before = "\t\ttext := "
	for _, c := range []struct {
		code, has string // without the second one, there is nothing
	}{
		{"use g|", ""},
		{"use g := |", "path"},
		{"use g := os.|", "Open"},
		{"use g := os.Op|", "Open"},
		{"use g := os.Open(pa|)?", "path"},
		{"use g := os.Open(pa|", "path"},
	} {
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit(name, before, "\t\t"+line+rest+"\n"+before)
		_, all := s.items(name, "\t\t"+line+"|"+rest+"\n"+before)
		if c.has == "" && len(all) > 0 || c.has != "" && !slices.Contains(all, c.has) {
			t.Errorf("completions at %s: %q, want %s", c.code, all, c.has)
		}
		s.edit(name, "\t\t"+line+rest+"\n"+before, before)
	}

	// Errors, once each.
	s.wait(name)
	for _, c := range []struct {
		old, new string
		want     []string
	}{
		{"use l := &lock{path}", "use l := &lock{path}\n\t\tuse m := word", []string{"x.gty:17:m: use needs a value with a method Close, and m, of type string, has no method Close"}},
		{"use l := &lock{path}", "use l := &locks{path}", []string{"x.gty:16:locks: undefined: locks"}},
		{"use l := &lock{path}", "defer fmt.Println()\n\t\tl := &lock{path}", []string{"x.gty:16:defer: a defer cannot be after a use in a block that is not the body of the function: do it before, or put the block in another function"}},
		{"text := io.ReadAll(f)?", "use m\n\t\ttext := io.ReadAll(f)?", []string{"x.gty:17:: use declares a variable: use f := os.Open(path)?"}},
	} {
		s.edit(name, c.old, c.new)
		s.wait(name, c.want...)
		s.edit(name, c.new, c.old)
		s.wait(name)
	}
	s.stop(served)
}

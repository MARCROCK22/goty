package lsp

import (
	"slices"
	"strings"
	"testing"
)

const errdeferSource = `package main

import (
	"fmt"
	"os"
)

type store struct{ file *os.File }

// undo does nothing.
func (s *store) undo(path string, times int = 1) {}

func create(path string) (*store, error) {
	f := os.Create(path)?
	errdefer f.Close()
	s := &store{f}
	errdefer func() {
		os.Remove(path)
		s.undo(path)
	}()
	errdefer s.undo(times: len(path), path: path)
	f.WriteString("text")? "write"
	return s, nil
}

func main() {
	fmt.Println(create("a"))
}
`

// TestGoplsErrdefer checks what an editor gets for an errdefer.
func TestGoplsErrdefer(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: errdeferSource})
	s.open(name)
	s.wait(name)

	undo := []string{"x.gty:11:undo", "x.gty:19:undo", "x.gty:21:undo"}
	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string // empty: not checked
		refs  []string
	}{
		{"errdefer f.Clo|se()", "```go\nfunc (f *os.File) Close() error\n```", "", nil},
		{"errdefer |f.Close()", "```go\nvar f *os.File\n```", "x.gty:14:f", []string{"x.gty:14:f", "x.gty:15:f", "x.gty:16:f", "x.gty:22:f"}},
		{"\t\ts.un|do(path)", "```goty\nfunc (s *store) undo(path string, times int = 1)\n```", "x.gty:11:undo", undo},
		{"errdefer s.un|do(", "```goty\nfunc (s *store) undo(path string, times int = 1)\n```", "x.gty:11:undo", undo},
		{"os.Remove(pa|th)", "```go\nvar path string\n```", "x.gty:13:path", nil},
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
	if got := s.rename(name, "errdefer s.un|do(", "back"); !slices.Equal(got, []string{"x.gty:10:undo=back", "x.gty:11:undo=back", "x.gty:19:undo=back", "x.gty:21:undo=back"}) {
		t.Errorf("rename: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	if got, want := tokens["15"], []string{"15:f:variable", "15:Close:method"}; !slices.Equal(got, want) {
		t.Errorf("semantic tokens: %q", got)
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	// While somebody writes one.
	for _, c := range []struct{ code, has string }{
		{"errdefer |", "path"},
		{"errdefer |\n", "os"},
		{"errdefer f.|", "Close"},
		{"errdefer f.Cl|", "Close"},
		{"errdefer f.Cl|()", "Close"},
		{"errdefer s.undo(|)", "path"},
		{"errdefer s.undo(pa|", "path"},
		{"errdefer func() { os.Rem| }()", "Remove"},
		{"errdefer func() { os.Rem| }", "Remove"},
		{"errdefer func() {\n\t\tos.|\n\t}", "Remove"},
		{"if path == \"\" { errdefer f.| }", "Close"},
	} {
		const before = "\tf.WriteString("
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit(name, before, "\t"+line+rest+"\n"+before)
		if _, all := s.items(name, "\t"+line+"|"+rest+"\n"+before); !slices.Contains(all, c.has) {
			t.Errorf("completions at %s: %q, want %s", c.code, all, c.has)
		}
		s.edit(name, "\t"+line+rest+"\n"+before, before)
	}

	// Errors, once each.
	s.wait(name)
	for _, c := range []struct{ old, new, want string }{
		{"errdefer f.Close()", "errdefer f.Close", "x.gty:15:: expression in errdefer must be function call"},
		{"errdefer f.Close()", "errdefer f.Clos()", "x.gty:15:Clos: f.Clos undefined (type *os.File has no field or method Clos)"},
		{"errdefer f.Close()", "errdefer recover()", "x.gty:15:recover(): errdefer cannot call recover, because a function that panics does not return an error"},
		{"\tfmt.Println(", "\terrdefer fmt.Println()\n\tfmt.Println(", "x.gty:27:errdefer: cannot use errdefer in a function whose last result is not error"},
	} {
		s.edit(name, c.old, c.new)
		s.wait(name, c.want)
		s.edit(name, c.new, c.old)
		s.wait(name)
	}
	s.stop(served)
}

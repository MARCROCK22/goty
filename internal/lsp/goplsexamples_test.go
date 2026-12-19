package lsp

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestGoplsExamples opens the files of examples in an editor: there is nothing wrong in
// them, and no type that goty fmt would write.
func TestGoplsExamples(t *testing.T) {
	files := map[string]string{}
	root := filepath.Join("..", "..", "examples")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		text, err := os.ReadFile(path)
		files[filepath.ToSlash(name)] = string(text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	s, served := startGotySession(t, files)
	var names []string
	for name := range files {
		if filepath.Ext(name) == ".gty" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(names) < 30 {
		t.Errorf("only %d files", len(names))
	}
	for _, name := range names {
		s.open(name)
		s.wait(name)
	}
	for _, name := range names {
		if lines := s.format(name); len(lines) > 0 {
			t.Errorf("formatting %s changes\n%s", name, strings.Join(lines, "\n"))
		}
	}

	// gopls says more and more about each file. When it says what is wrong in a last one,
	// which only go vet sees, it has seen the rest, or it is about to.
	const last = "last/last.gty"
	s.texts[last] = "package last\n\nfunc F(n string) string { return $\"{n:d}\" }\n"
	s.open(last)
	s.wait(last, "last/last.gty:3:{n:d}: fmt.Sprintf format %d has arg n of wrong type string")
	for quiet := false; !quiet; {
		select {
		case m := <-s.notes:
			var d publishedDiagnostics
			if m.Method == "textDocument/publishDiagnostics" && json.Unmarshal(m.Params, &d) == nil {
				s.seen[d.URI] = d
			}
		case <-time.After(time.Second):
			quiet = true
		}
	}
	for _, d := range s.seen {
		for _, diag := range d.Diagnostics {
			t.Errorf("%s: %s", s.place(d.URI, diag.Range), diag.Message)
		}
	}
	s.stop(served)
}

package lsp

import (
	"slices"
	"strings"
	"testing"
)

const errorsSource = `package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
)

var ErrBad = errors.New("bad")

func describe(err error) string {
	return match err {
		nil => "fine"
		io.EOF, ErrBad => "end"
		(e *fs.PathError) => e.Path
		_ => err.Error()
	}
}

func shadow(err error) string {
	return match err {
		(err *fs.PathError) => err.Path
		_ => "other"
	}
}

func main() {
	err := fmt.Errorf("w: %w", ErrBad)
	if err is (e *fs.PathError) && e.Op != "" {
		fmt.Println(e.Path)
	}
	fmt.Println(describe(err), shadow(err))
}
`

// TestGoplsErrorPatterns checks what an editor gets for the patterns of a match on
// an error, which errors.Is and errors.As look for.
func TestGoplsErrorPatterns(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: errorsSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"io.EOF, Err|Bad =>", "```go\nvar ErrBad error\n```", "x.gty:10:ErrBad", nil},
		{"(|e *fs.PathError) =>", "```go\nvar e *fs.PathError\n```", "x.gty:16:e", []string{"x.gty:16:e", "x.gty:16:e"}},
		{"=> |e.Path", "```go\nvar e *fs.PathError\n```", "x.gty:16:e", []string{"x.gty:16:e", "x.gty:16:e"}},
		{"(|err *fs.PathError) =>", "```go\nvar err *fs.PathError\n```", "x.gty:23:err", []string{"x.gty:23:err", "x.gty:23:err"}},
		{"=> |err.Path", "```go\nvar err *fs.PathError\n```", "x.gty:23:err", []string{"x.gty:23:err", "x.gty:23:err"}},
		{"if err is (|e *fs.PathError)", "```go\nvar e *fs.PathError\n```", "x.gty:30:e", []string{"x.gty:30:e", "x.gty:30:e", "x.gty:31:e"}},
		{"fmt.Println(|e.Path)", "```go\nvar e *fs.PathError\n```", "x.gty:30:e", nil},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		params := s.params(name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); c.refs != nil && !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}
	if got := s.hover(name, "(e *fs.Path|Error) =>"); !strings.HasPrefix(got, "```go\ntype PathError struct") {
		t.Errorf("hover on the type: %q", got)
	}
	if got := s.rename(name, "(|e *fs.PathError) =>", "pe"); !slices.Equal(got, []string{"x.gty:16:e=pe", "x.gty:16:e=pe"}) {
		t.Errorf("rename: %q", got)
	}
	if got := s.rename(name, "(|err *fs.PathError) =>", "pe"); !slices.Equal(got, []string{"x.gty:23:err=pe", "x.gty:23:err=pe"}) {
		t.Errorf("rename of the one with the name of the value: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	want := []string{"16:e:variable", "16:*:operator", "16:fs:namespace", "16:PathError:type", "16:e:variable", "16:Path:property"}
	if !slices.Equal(tokens["16"], want) {
		t.Errorf("semantic tokens: %q", tokens["16"])
	}

	// The code while somebody writes it: the fields of the variable, the types after it,
	// and the variables and constants that errors.Is looks for.
	s.edit(name, "(e *fs.PathError) => e.Path\n", "(e *fs.PathError) => e.\n")
	if items := s.complete(name, "(e *fs.PathError) => e.|"); !slices.Contains(items, "Path") || !slices.Contains(items, "Op") {
		t.Errorf("completion of the variable of errors.As: %q", items)
	}
	s.edit(name, "(e *fs.PathError) => e.\n", "(e *fs.Pa) => e.Path\n")
	if items := s.complete(name, "(e *fs.Pa|) =>"); !slices.Contains(items, "PathError") {
		t.Errorf("completion of the type: %q", items)
	}
	s.edit(name, "(e *fs.Pa) => e.Path\n", "(e *fs.PathError) => e.Path\n")
	s.edit(name, "io.EOF, ErrBad =>", "io.EOF, ErrB =>")
	if items := s.complete(name, "io.EOF, ErrB| =>"); !slices.Contains(items, "ErrBad") {
		t.Errorf("completion of a variable for errors.Is: %q", items)
	}
	s.edit(name, "io.EOF, ErrB =>", "io.EOF, ErrBad =>")
	s.wait(name)

	// The errors of the patterns, once each.
	s.edit(name, "(e *fs.PathError) =>", "(e fs.PathError) =>")
	s.wait(name, "x.gty:16:(e fs.PathError): fs.PathError is not an interface and does not implement error, so errors.As cannot look for it in err")
	s.edit(name, "(e fs.PathError) =>", "(e *fs.PathError) =>")
	s.wait(name)
	s.edit(name, "\t\t_ => err.Error()\n", "")
	s.wait(name, "x.gty:13:match err: match is not exhaustive: missing _")
	action := s.actions(name, "return |match err {\n\t\tnil", "return |match err {\n\t\tnil")["Add the missing cases"]
	if action == nil {
		t.Fatal("no action")
	}
	s.apply(action)
	s.wait(name)
	if want := "\t\t(e *fs.PathError) => e.Path\n\t\t_ => panic(\"unimplemented\"),\n\t}"; !strings.Contains(s.texts[name], want) {
		t.Errorf("no %q in\n%s", want, s.texts[name])
	}
	s.stop(served)
}

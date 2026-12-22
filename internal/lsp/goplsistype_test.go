package lsp

import (
	"slices"
	"strings"
	"testing"
)

const isTypeSource = `package main

import (
	"fmt"
	"io/fs"
	"strings"
)

type Shape interface{ Area() float64 }

type Circle struct{ R float64 }

func (c *Circle) Area() float64 { return c.R }

func kind(v any, err error) string {
	if v is *strings.Builder {
		return "builder"
	} else if v is []Circle || v is map[string]Shape {
		return "several"
	} else if !(v is Circle) {
		return "no"
	}
	if err is *fs.PathError {
		return "path"
	}
	return fmt.Sprint(v is int)
}

func big(s Shape) bool { return s is *Circle && s.Area() > 1 }

func main() {
	fmt.Println(kind(1, nil), big(&Circle{2}))
}
`

// TestGoplsIsType checks what an editor gets for a type alone after "is".
func TestGoplsIsType(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: isTypeSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string // "" if it is in another module
	}{
		{"v is *strings.Buil|der", "```go\ntype Builder struct", ""},
		{"v is []Cir|cle", "```go\ntype Circle struct", "x.gty:11:Circle"},
		{"map[string]Sha|pe", "```go\ntype Shape interface", "x.gty:9:Shape"},
		{"!(v is Cir|cle)", "```go\ntype Circle struct", "x.gty:11:Circle"},
		{"err is *fs.Path|Error", "```go\ntype PathError struct", ""},
		{"s is *Cir|cle", "```go\ntype Circle struct", "x.gty:11:Circle"},
		{"(v is in|t)", "```go\ntype int int", ""},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); c.def != "" && !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	params := s.params(name, "type Cir|cle struct")
	params["context"] = map[string]any{"includeDeclaration": false}
	if got, want := s.places("textDocument/references", params), []string{"x.gty:13:Circle", "x.gty:18:Circle", "x.gty:20:Circle", "x.gty:29:Circle", "x.gty:32:Circle"}; !slices.Equal(got, want) {
		t.Errorf("references: %q", got)
	}
	if got := s.rename(name, "s is *Cir|cle", "Disc"); len(got) != 6 {
		t.Errorf("rename: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	if want := []string{"16:v:parameter", "16:*:operator", "16:strings:namespace", "16:Builder:type"}; !slices.Equal(tokens["16"], want) {
		t.Errorf("semantic tokens: %q", tokens["16"])
	}

	// While somebody writes it.
	for _, c := range []struct {
		before, after string
		at            string
		want          []string
	}{
		{"(v is int)", "(v is )", "(v is |)", []string{"Circle", "Shape", "int", "string"}},
		{"(v is int)", "(v is i)", "(v is i|)", []string{"int", "int64"}},
		{"(v is int)", "(v is Cir)", "(v is Cir|)", []string{"Circle"}},
		{"(v is int)", "(v is *Ci)", "(v is *Ci|)", []string{"Circle"}},
		{"(v is int)", "(v is *strings.Bu)", "(v is *strings.Bu|)", []string{"Builder"}},
		{"(v is int)", "(v is []Ci)", "(v is []Ci|)", []string{"Circle"}},
		{"(v is int)", "(v is map[string]Ci)", "(v is map[string]Ci|)", []string{"Circle"}},
		{"(v is int)", "(v is strings.)", "(v is strings.|)", []string{"Builder"}},
		{"err is *fs.PathError", "err is *fs.Pa", "err is *fs.Pa|", []string{"PathError"}},
		{"err is *fs.PathError", "err is *fs.", "err is *fs.|", []string{"PathError"}},
		{"s is *Circle", "s is *C", "s is *C|", []string{"Circle"}},
		{"v is *strings.Builder {", "v is *strings. {", "v is *strings.| {", []string{"Builder"}},
		{"v is *strings.Builder {", "v is  {", "v is | {", []string{"Circle", "Shape"}},
	} {
		s.edit(name, c.before, c.after)
		items := s.complete(name, c.at)
		for _, want := range c.want {
			if !slices.Contains(items, want) {
				t.Errorf("completion at %s: no %s in %q", c.at, want, items)
			}
		}
		t.Logf("%s: %q", c.at, items[:min(len(items), 12)])
		s.edit(name, c.after, c.before)
	}
	s.wait(name)

	// Errors, once each.
	s.edit(name, "(v is int)", "(v is (int))")
	s.wait(name, "x.gty:26:(int): a type after is has no parentheses: v is int")
	s.edit(name, "(v is (int))", "(v is any)")
	s.wait(name, "x.gty:26:any: v has type any, so there is nothing to ask")
	s.edit(name, "(v is any)", "(v is int)")
	s.edit(name, "s is *Circle", "s is Circle")
	s.wait(name, "x.gty:29:Circle: s cannot have type Circle, which does not implement Shape (method Area has pointer receiver)")
	s.edit(name, "s is Circle", "s is *Nope")
	s.wait(name, "x.gty:29:Nope: undefined: Nope")
	s.edit(name, "s is *Nope", "s is *Circle")
	s.wait(name)
	s.stop(served)
}

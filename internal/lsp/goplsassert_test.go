package lsp

import (
	"slices"
	"strings"
	"testing"
)

const assertSource = `package main

import (
	"strings"
	"testing"
)

enum Shape { Circle(r float64); Empty }

// area returns the area of s.
func area(s Shape, scale float64 = 1) float64 {
	return match s { Shape.Circle(r float64) => r * r * scale, _ => 0 }
}

func check(t *testing.T, s Shape) {
	assert area(s) > 0, $"the area of {s}"
}

func TestArea(t *testing.T) {
	shape := Shape.Circle(2)
	assert area(shape) == 4
	assert area(scale: 2, s: shape) == 8 && len(strings.Fields("a b")) == 2
	assert shape is Shape.Circle(radius float64) && radius == 2
	check(t, shape)
}
`

const notTest = `package main

import "testing"

func positive(t *testing.T, x int) {
	assert x > 0
}
`

// TestGoplsAssert checks what an editor gets for an assert.
func TestGoplsAssert(t *testing.T) {
	const name = "x_test.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: assertSource, "y.gty": notTest})
	s.open(name)
	s.wait(name)

	const area = "```goty\nfunc area(s Shape, scale float64 = 1) float64\n```"
	uses := []string{name + ":11:area", name + ":16:area", name + ":21:area", name + ":22:area"}
	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"assert ar|ea(s) ", area, name + ":11:area", uses},
		{"assert ar|ea(scale", area, name + ":11:area", uses},
		{"the area of {|s}", "```go\nvar s Shape", name + ":15:s", []string{name + ":15:s", name + ":16:s", name + ":16:s"}},
		{"assert sha|pe is", "```go\nvar shape Shape", name + ":20:shape", nil},
		{"rad|ius == 2", "```go\nvar radius float64\n```", name + ":23:radius", []string{name + ":23:radius", name + ":23:radius"}},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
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
	if got := s.rename(name, "assert sha|pe is", "x"); !slices.Equal(got, []string{name + ":20:shape=x", name + ":21:shape=x", name + ":22:shape=x", name + ":23:shape=x", name + ":24:shape=x"}) {
		t.Errorf("rename: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	if got, want := tokens["21"], []string{"21:area:function", "21:shape:variable", "21:==:operator", "21:4:number"}; !slices.Equal(got, want) {
		t.Errorf("semantic tokens: %q", got)
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	// While somebody writes one.
	for _, c := range []struct{ code, has string }{
		{"assert |", "shape"},
		{"assert |\n", "strings"},
		{"assert sha|", "shape"},
		{"assert !strings.|", "Contains"},
		{"assert strings.Cont|", "Contains"},
		{"assert strings.Contains(|)", "shape"},
		{"assert shape is |", "Shape.Circle"},
		{"assert shape is Shape.Cir|", "Circle"},
		{"assert area(shape) == 4 && strings.|", "Contains"},
		{"assert area(shape) == 4, |", "shape"},
		{"assert area(shape) == 4, strings.|", "Repeat"},
		{"assert area(shape) == 4, $\"{sha|}\"", "shape"},
		{"if true { assert strings.| }", "Contains"},
	} {
		const before = "\tcheck(t, shape)"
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
		{"assert area(shape) == 4", "assert area(shape)", name + ":21:area(shape): non-boolean condition in assert statement"},
		{"assert area(shape) == 4", "assert area(shape) == 4, 5", name + ":21:5: cannot use 5 (untyped int constant) as string value in the message of assert"},
		{"assert area(shape) == 4", "assert area(shap) == 4", name + ":21:shap: undefined: shap"},
		{"assert area(shape) == 4", "assert (area(shape))", name + ":21:(area(shape)): non-boolean condition in assert statement"},
		{"\treturn match s", "\tassert scale > 0\n\treturn match s", name + ":12:assert: cannot use assert here: no function around has a parameter such as t *testing.T"},
	} {
		s.edit(name, c.old, c.new)
		s.wait(name, c.want)
		s.edit(name, c.new, c.old)
		s.wait(name)
	}

	// A file that is not for tests.
	s.open("y.gty")
	s.wait("y.gty", "y.gty:6:assert: assert is only for tests, in files such as x_test.gty")
	s.stop(served)
}

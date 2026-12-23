package lsp

import (
	"slices"
	"strings"
	"testing"
)

// TestGoplsHeader checks what an editor gets for composite literals in the header of a
// statement, without the parentheses that Go needs, and after a line that ends in is or in.
func TestGoplsHeader(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"use.gty": `package m

// A Point has where it is.
type Point struct {
	Left int // from the left
	Top  int
}

enum Shape { Circle(at Point), Empty }

func Use(p Point, s Shape, sizes []int) int {
	if p == Point{Left: 1, Top: 2} && len(sizes) > 0 {
		return p.Left
	}
	for _, size := range sizes {
		return size
	}
	if s is
		Shape.Circle(at) {
		return at.Top
	}
	return 0
}
`,
	})
	s.open("use.gty")
	s.wait("use.gty")

	for mark, want := range map[string]string{
		"{Lef|t: 1":        "field Left int",
		"== Poi|nt{":       "A Point has where it is",
		"Shape.Circ|le(at": "Circle(at Point)",
	} {
		if got := s.hover("use.gty", mark); !strings.Contains(got, want) {
			t.Errorf("hover at %s: %q, want %q", mark, got, want)
		}
	}
	if got, want := s.places("textDocument/definition", s.params("use.gty", "To|p: 2")), []string{"use.gty:6:Top"}; !slices.Equal(got, want) {
		t.Errorf("definition: %q, want %q", got, want)
	}
	if got, want := s.rename("use.gty", "To|p: 2", "Y"), []string{"use.gty:12:Top=Y", "use.gty:20:Top=Y", "use.gty:6:Top=Y"}; !slices.Equal(got, want) {
		t.Errorf("rename: %q, want %q", got, want)
	}

	const line = "\treturn 0\n"
	for _, test := range []struct {
		code string
		want []string // the first ones
		not  string   // what is not there
	}{
		{"if p == Point{|} {\n\t}", []string{"Left", "Top"}, "return"},
		{"if p == Point{L|} {\n\t}", []string{"Left"}, "return"},
		{"if p == Point{Left: 1, |} {\n\t}", []string{"Top"}, "Left"},
		{"for p != Point{Left: 1, T|} && true {\n\t}", []string{"Top"}, "Left"},
		{"match Point{T|} {\n\t\t_ => {}\n\t}", []string{"Top"}, "return"},
		{"if p == Point{L|}", []string{"Left"}, "return"}, // the block is not there yet
		{"if s is\n\t\t|\n", []string{"Shape.Circle", "Shape.Empty"}, "return"},
		{"if 1 in\n\t\tsi| {\n\t}", []string{"sizes"}, "return"},
	} {
		code := strings.Replace(test.code, "|", "", 1)
		s.edit("use.gty", line, "\t"+code+"\n"+line)
		got := s.complete("use.gty", test.code)
		if len(got) < len(test.want) || !slices.Equal(got[:len(test.want)], test.want) || slices.Contains(got, test.not) {
			t.Errorf("completions at %s: %q, want %q", test.code, got[:min(len(got), 8)], test.want)
		}
		s.edit("use.gty", "\t"+code+"\n"+line, line)
	}
	s.wait("use.gty")
	s.stop(served)
}

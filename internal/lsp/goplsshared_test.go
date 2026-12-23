package lsp

import (
	"slices"
	"strings"
	"testing"
)

const sharedSource = `package main

import "fmt"

enum Shape { Circle(r int), Square(side int), Rect(w, h int), Empty }

type User struct {
	Name string
	Age  int
}

func size(s Shape, path string, v any) int {
	n := match s {
		Shape.Circle(r), Shape.Square(r) => r * 2
		Shape.Rect(w, 1), Shape.Rect(1, w) if w > 2 => w
		_ => 0
	}
	name := match path {
		$"/users/{id}", $"/people/{id}" => id
		$"{file}.go", file => file
	}
	return match v {
		User{Name: "a", Age: total}, (total int) => {
			total++
			return total + n
		}
		_ => len(name)
	}
}

func main() { fmt.Println(size(Shape.Empty, "", nil)) }

const MaxSide = 3
`

// TestGoplsSharedVariables checks what an editor gets for the variables that the patterns of an arm
// share.
func TestGoplsSharedVariables(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: sharedSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
	}{
		{"Shape.Circle(|r)", "```go\nvar r int\n```", "x.gty:14:r"},
		{"Shape.Square(|r)", "```go\nvar r int\n```", "x.gty:14:r"},
		{"|r * 2", "```go\nvar r int\n```", "x.gty:14:r"},
		{"Shape.Squ|are(r)", "```goty\nShape.Square(side int)\n```", "x.gty:5:Square"},
		{"Rect(1, |w)", "```go\nvar w int\n```", "x.gty:15:w"},
		{"if |w > 2", "```go\nvar w int\n```", "x.gty:15:w"},
		{"people/{i|d}", "```go\nvar id string\n```", "x.gty:19:id"},
		{".go\", fi|le", "```go\nvar file string\n```", "x.gty:20:file"},
		{"(to|tal int)", "```go\nvar total int\n```", "x.gty:23:total"},
		{"to|tal++", "```go\nvar total int\n```", "x.gty:23:total"},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"Shape.Circle(|r)", "radius", []string{"x.gty:14:r=radius", "x.gty:14:r=radius", "x.gty:14:r=radius"}},
		{"Shape.Square(|r)", "radius", []string{"x.gty:14:r=radius", "x.gty:14:r=radius", "x.gty:14:r=radius"}},
		{"=> |id", "user", []string{"x.gty:19:id=user", "x.gty:19:id=user", "x.gty:19:id=user"}},
		{"(to|tal int)", "sum", []string{"x.gty:23:total=sum", "x.gty:23:total=sum", "x.gty:24:total=sum", "x.gty:25:total=sum"}},
	} {
		if got := s.rename(name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"14": {"14:Shape:type", "14:Circle:type", "14:r:variable", "14:Shape:type", "14:Square:type", "14:r:variable", "14:r:variable", "14:*:operator", "14:2:number"},
		"19": {"19:id:variable", "19:id:variable", "19:id:variable"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}
	refs := s.params(name, "Shape.Square(|r)")
	refs["context"] = map[string]any{"includeDeclaration": true}
	if got, want := s.places("textDocument/references", refs), []string{"x.gty:14:r", "x.gty:14:r", "x.gty:14:r"}; !slices.Equal(got, want) {
		t.Errorf("references: %q", got)
	}

	// While somebody writes the second pattern. The first one has its variant already.
	const arm = "Shape.Circle(r), Shape.Square(r) => r * 2"
	for _, c := range []struct {
		to, mark string
		want     []string
	}{
		{"Shape.Circle(r), Shape. => r * 2", "(r), Shape.| =>", []string{"Square: Square(${1:side})", "Rect: Rect(${1:w}, ${2:h})", "Empty: Empty"}},
		{"Shape.Circle(r),  => r * 2", "(r), | =>", []string{"Shape.Square: Shape.Square(${1:side})", "Shape.Rect: Shape.Rect(${1:w}, ${2:h})", "Shape.Empty: Shape.Empty"}},
	} {
		s.edit(name, arm, c.to)
		if own, all := s.items(name, c.mark); !slices.Equal(own, c.want) {
			t.Errorf("completions at %s: %q", c.mark, own)
		} else if slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q", c.mark, all)
		}
		s.edit(name, c.to, arm)
	}
	// The start of a constant is not a variable that the other pattern lacks.
	for _, to := range []string{"Shape.Circle(r), Shape.Rect(r, MaxS) => r * 2", "Shape.Circle(1), Shape.Square(MaxS) => 2", "Shape.Circle(1), Shape.Rect(r, MaxS) => 2"} {
		s.edit(name, arm, to)
		if items := s.complete(name, "MaxS|)"); !slices.Contains(items, "MaxSide") {
			t.Errorf("completions of %s: %q", to, items)
		}
		s.edit(name, to, arm)
	}
	s.wait(name)

	// Errors, once each.
	for _, c := range []struct {
		from, to string
		want     []string
	}{
		{arm, "Shape.Circle(r), Shape.Empty => r * 2", []string{"x.gty:14:r: r is not in Shape.Empty: all the patterns of an arm have the same variables"}},
		{arm, "Shape.Circle(r), Shape.Square(x) => r * 2", []string{"x.gty:14:r: r is not in Shape.Square(x): all the patterns of an arm have the same variables", "x.gty:14:x: x is not in Shape.Circle(r): all the patterns of an arm have the same variables"}},
		{arm, "Shape.Circle(r), Shape.Square(r) => 2", []string{"x.gty:14:r: declared and not used: r"}},
		{"/people/{id}", "/people/{id int}", []string{"x.gty:19:id: id has type int in this pattern, and string in another one of its arm"}},
	} {
		s.edit(name, c.from, c.to)
		s.wait(name, c.want...)
		s.edit(name, c.to, c.from)
		s.wait(name)
	}

	s.stop(served)
}

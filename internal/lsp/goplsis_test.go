package lsp

import (
	"slices"
	"strings"
	"testing"
)

const isSource = `package main

import (
	"fmt"

	"example.com/m/level"
)

enum Shape {
	Circle(r float64) // round
	Rect(w, h float64)
	Empty
}

enum Option[T any] { Some(value T), None }

func (s Shape) Big() bool { return s is Shape.Circle(r) && r > 10 }

func area(s Shape, o Option[Shape]) float64 {
	if s is Shape.Circle(radius) && radius > 2 {
		return 3 * radius
	} else if s is Shape.Empty {
		return 0
	}
	if o is Option.Some(Shape.Rect(w, h float64)) {
		return w * h
	}
	for o is Option.Some(inner) && inner.Big() {
		o = Option.None
	}
	return if o is Option.Some(s) && s is Shape.Rect(side, _) { side } else { 0 }
}

func find() (Shape, error) { return Shape.Empty, nil }

func main() {
	l := level.Level.Low
	fmt.Println(area(Shape.Empty, Option.None), l is level.Level.Low, l is level.Level.High)
}
`

// TestGoplsIs checks what an editor gets for the conditions with "is".
func TestGoplsIs(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{
		"go.mod":          enumFiles["go.mod"],
		name:              isSource,
		"level/level.gty": "package level\n\n// A Level is how much there is.\nenum Level { Low, High }\n",
	})
	s.open(name)
	s.wait(name)

	radius := []string{"x.gty:20:radius", "x.gty:20:radius", "x.gty:21:radius"}
	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"s is Shape.Cir|cle(radius)", "```goty\nShape.Circle(r float64)\n```", "x.gty:10:Circle", []string{"x.gty:10:Circle", "x.gty:17:Circle", "x.gty:20:Circle"}},
		{"Circle(rad|ius)", "```go\nvar radius float64\n```", "x.gty:20:radius", radius},
		{"&& rad|ius > 2", "```go\nvar radius float64\n```", "x.gty:20:radius", radius},
		{"3 * rad|ius", "```go\nvar radius float64\n```", "x.gty:20:radius", radius},
		{"is Shape.Em|pty", "```goty\nShape.Empty\n```", "x.gty:12:Empty", nil},
		{"Some(Shape.Re|ct(w", "```goty\nShape.Rect(w, h float64)\n```", "x.gty:11:Rect", nil},
		{"inn|er.Big()", "```go\nvar inner Shape\n```", "x.gty:28:inner", nil},
		{"&& |s is Shape.Rect(side", "```go\nvar s Shape\n```", "x.gty:31:s", []string{"x.gty:31:s", "x.gty:31:s"}},
		{"|s is Shape.Circle(radius", "```go\nvar s Shape\n```", "x.gty:19:s", []string{"x.gty:19:s", "x.gty:20:s", "x.gty:22:s"}},
		{"l is level.Level.Lo|w", "```goty\nlevel.Level.Low = 0\n```", "level/level.gty:4:Low", nil},
		{"level.Level.Hi|gh", "```goty\nlevel.Level.High = 1\n```", "level/level.gty:4:High", nil},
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
	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"s is Shape.Cir|cle(radius)", "Disk", []string{"x.gty:10:Circle=Disk", "x.gty:17:Circle=Disk", "x.gty:20:Circle=Disk"}},
		{"3 * rad|ius", "r", []string{"x.gty:20:radius=r", "x.gty:20:radius=r", "x.gty:21:radius=r"}},
		{"is Option.Some(in|ner)", "shape", []string{"x.gty:28:inner=shape", "x.gty:28:inner=shape"}},
		{"l is level.Level.Lo|w", "Little", []string{"level/level.gty:4:Low=Little", "x.gty:37:Low=Little", "x.gty:38:Low=Little"}},
	} {
		if got := s.rename(name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"20": {"20:s:parameter", "20:Shape:type", "20:Circle:type", "20:radius:variable", "20:radius:variable", "20:>:operator", "20:2:number"},
		"38": {"38:fmt:namespace", "38:Println:function", "38:area:function"},
	} {
		if got := tokens[line]; !slices.Equal(got[:min(len(got), len(want))], want) {
			t.Errorf("semantic tokens: %q", got)
		}
	}

	// The places where a variant can be.
	shapes := []string{"Shape.Circle: Shape.Circle(${1:r})", "Shape.Rect: Shape.Rect(${1:w}, ${2:h})", "Shape.Empty: Shape.Empty"}
	after := []string{"Circle: Circle(${1:r})", "Rect: Rect(${1:w}, ${2:h})", "Empty: Empty"} // the name of the enum
	for _, c := range []struct {
		code string
		want []string // only the own ones
		has  string   // one of gopls
	}{
		{"if s is | {\n\t}", shapes, ""},
		{"if s is Shape.Ci| {\n\t}", after, ""},
		{"if s is Shape.| {\n\t}", after, ""},
		{"_ = s is |", shapes, ""},
		{"_ = s is Ci|", shapes, ""},
		{"if o is Option.Some(C|) {\n\t}", shapes, ""},
		{"_ = level.Level.Low is |", []string{"level.Level.Low: level.Level.Low", "level.Level.High: level.Level.High"}, ""},
		{"_ = level.Level.Low is level.|", []string{"Level.Low: Level.Low", "Level.High: Level.High"}, ""},
		{"_ = !(s is |)", shapes, ""},
		{"println(s is Shape.E|, 1)", after, ""},
		{"if o is Option.Some(|) {\n\t}", shapes, ""},
		{"if o is Option.Some(Shape.C|) {\n\t}", after, ""},
		{"for o is Option.Some(Shape.|) {\n\t}", after, ""},
		{"if find()? is | {\n\t}", shapes, ""},
		{"_ = find()? is |", shapes, ""},
		{"if find()? is Shape.E| {\n\t}", after, ""},
		{"_ = match s { Shape.Empty if o is | => 1, _ => 2 }", []string{"Option.Some: Option.Some(${1:value})", "Option.None: Option.None"}, ""},
		{"if s is Shape.Circle(radius) && | {\n\t}", nil, "radius"},
		{"if s is Shape.Circle(radius) && ra| {\n\t}", nil, "radius"},
		{"if s is Shape.Circle(radius) {\n\t\t|\n\t}", nil, "radius"},
		{"if s is Shape.Circle(radius) {\n\t\tprintln(ra|)\n\t}", nil, "radius"},
		{"for o is Option.Some(sh) && | {\n\t}", nil, "sh"},
		{"_ = s is Shape.Circle(radius) && |\n\tprintln()", nil, "radius"},
		{"_ = o is Option.Some(sh) && sh.|", nil, "Big"},
		{"println(o is Option.Some(sh) && sh.|)", nil, "Big"},
		{"_ = !(o is Option.Some(sh) && |)", nil, "sh"},
		{"if o is Option.Some(sh) && sh.| {\n\t}", nil, "Big"},
		{"if o is Option.Some(sh) && sh.Big() {\n\t\tsh.|\n\t}", nil, "Big"},
		{"if o is Option.Some(sh) {\n\t\tsh.|\n\t}", nil, "Big"},
		{"if | is Shape.Circle {\n\t}", nil, "s"},
		{"if s.| is Shape.Circle {\n\t}", nil, "Big"},
		{"if s is Shape.Circle(|) {\n\t}", nil, ""},
	} {
		const before = "\tif s is Shape.Circle(radius)"
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit(name, before, "\t"+line+rest+"\n"+before)
		own, all := s.items(name, "\t"+line+"|"+rest+"\n"+before)
		if !slices.Equal(own, c.want) {
			t.Errorf("completions at %s: %q, want %q", c.code, own, c.want)
		}
		if c.has != "" && !slices.Contains(all, c.has) || slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q, want %s", c.code, all, c.has)
		}
		s.edit(name, "\t"+line+rest+"\n"+before, before)
	}

	// Errors, once each.
	s.wait(name)
	s.edit(name, "s is Shape.Empty", "s is Emty")
	s.wait(name, "x.gty:22:Emty: enum Shape has no variant Emty")
	s.edit(name, "s is Emty", "s is nil")
	s.wait(name, "x.gty:22:nil: a variant of Shape must come after is: to compare with nil, use ==")
	s.edit(name, "s is nil", "s is Shape.Circle(other)")
	s.wait(name, "x.gty:22:other: declared and not used: other")
	s.edit(name, "s is Shape.Circle(other)", "1 is Shape.Empty")
	s.wait(name, "x.gty:22:1: 1 (constant of type int) is not of an enum nor an interface, so it cannot be one of its variants nor have another type")
	s.edit(name, "1 is Shape.Empty", "s is Shape.Empty")
	s.edit(name, "\treturn if o", "\tprintln(radius)\n\treturn if o")
	s.wait(name, "x.gty:31:radius: undefined: radius")
	s.edit(name, "\tprintln(radius)\n", "")
	s.wait(name)
	s.stop(served)
}

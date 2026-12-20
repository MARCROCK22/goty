package lsp

import (
	"slices"
	"strings"
	"testing"
)

const nestedSource = `package main

import "fmt"

enum Shape {
	Circle(r float64)
	Rect(w, h float64)
	Empty
}

enum Option[T any] { Some(value T), None }

enum Event {
	Click(at Option[Shape], twice bool)
	Key(name string)
}

const enter = "enter"

func area(o Option[Shape]) float64 {
	return match o {
		Option.Some(Shape.Circle(r)) => 3 * r * r
		Option.Some(Shape.Rect(w, h)) => w * h
		Option.Some(Shape.Empty) => 0
		Option.None => -1
	}
}

func name(e Event) string {
	return match e {
		Event.Click(Option.Some(Shape.Circle(r float64)), true) if r > 1 => fmt.Sprint("big", r)
		Event.Click(Option.Some(s), twice) => fmt.Sprint(s, twice)
		Event.Key(enter) => "end"
		_ => ""
	}
}

func main() { fmt.Println(area(Option.Some(Shape.Empty)), name(Event.Key("a"))) }
`

// TestGoplsNestedPatterns checks what an editor gets for the patterns in other
// patterns.
func TestGoplsNestedPatterns(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: nestedSource})
	s.open(name)
	s.wait(name)

	circle := []string{"x.gty:22:Circle", "x.gty:31:Circle", "x.gty:6:Circle"}
	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"Some(Shape.Cir|cle(r)", "```goty\nShape.Circle(r float64)\n```", "x.gty:6:Circle", circle},
		{"Some(Shape.Cir|cle(r float64)", "```goty\nShape.Circle(r float64)\n```", "x.gty:6:Circle", circle},
		{"Option.Some(Shape.Em|pty) =>", "```goty\nShape.Empty\n```", "x.gty:8:Empty", nil},
		{"Some(Shape.Circle(|r)", "```go\nvar r float64\n```", "x.gty:22:r", []string{"x.gty:22:r", "x.gty:22:r", "x.gty:22:r"}},
		{"Circle(|r float64)), true", "```go\nvar r float64\n```", "x.gty:31:r", []string{"x.gty:31:r", "x.gty:31:r", "x.gty:31:r"}},
		{"=> 3 * |r", "```go\nvar r float64\n```", "x.gty:22:r", []string{"x.gty:22:r", "x.gty:22:r", "x.gty:22:r"}},
		{"if |r > 1", "```go\nvar r float64\n```", "x.gty:31:r", []string{"x.gty:31:r", "x.gty:31:r", "x.gty:31:r"}},
		{"Click(Option.Some(|s)", "```go\nvar s Shape\n```", "x.gty:32:s", []string{"x.gty:32:s", "x.gty:32:s"}},
		{"Key(en|ter)", "```go\nconst enter untyped string = \"enter\"\n```", "x.gty:18:enter", []string{"x.gty:18:enter", "x.gty:33:enter"}},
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
		{"Some(Shape.Cir|cle(r float64)", "Disk", []string{"x.gty:22:Circle=Disk", "x.gty:31:Circle=Disk", "x.gty:6:Circle=Disk"}},
		{"Circle(|r float64)), true", "radius", []string{"x.gty:31:r=radius", "x.gty:31:r=radius", "x.gty:31:r=radius"}},
		{"Click(Option.Some(s), tw|ice)", "two", []string{"x.gty:32:twice=two", "x.gty:32:twice=two"}},
		{"Key(en|ter)", "end", []string{"x.gty:18:enter=end", "x.gty:33:enter=end"}},
	} {
		if got := s.rename(name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"22": {"22:Option:type", "22:Some:type", "22:Shape:type", "22:Circle:type", "22:r:variable", "22:3:number", "22:*:operator", "22:r:variable", "22:*:operator", "22:r:variable"},
		"31": {"31:Event:type", "31:Click:type", "31:Option:type", "31:Some:type", "31:Shape:type", "31:Circle:type", "31:r:variable", "31:float64:type", "31:true:variable", "31:r:variable", "31:>:operator", "31:1:number", "31:fmt:namespace", "31:Sprint:function", "31:\"big\":string", "31:r:variable"},
		"33": {"33:Event:type", "33:Key:type", "33:enter:variable", "33:\"end\":string"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}

	// The places where a variant can be.
	check := func(mark string, want ...string) {
		t.Helper()
		if own, all := s.items(name, mark); !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		} else if slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q", mark, all)
		}
	}
	check("\t\tOption.Some(Shape.Em|pty)", "Empty: Empty")
	check("\t\tOption.Some(|Shape.Empty)", "Shape.Empty: Shape.Empty")
	check("\t\tOption.No|ne => -1", "Some: Some(${1:value})", "None: None") // no pattern has all of Some
	check("Some(Shape.Circle(|r)")
	check("Circle(r fl|oat64)), true")
	check("3 * |r * r")
	s.edit(name, "\t\tOption.Some(Shape.Empty) => 0\n", "\t\tOption.Some()\n")
	check("\t\tOption.Some(|)\n", "Shape.Empty: Shape.Empty")
	s.edit(name, "\t\tOption.Some()\n", "\t\tOption.Some(E)\n")
	check("\t\tOption.Some(E|)\n", "Shape.Empty: Shape.Empty")
	s.edit(name, "\t\tOption.Some(E)\n", "\t\tOption.Some(Shape.)\n")
	check("\t\tOption.Some(Shape.|)\n", "Empty: Empty")
	s.edit(name, "\t\tOption.Some(Shape.)\n", "\t\tOption.Some(Shape.Empty) => 0\n")
	s.edit(name, "\t\tEvent.Key(enter)", "\t\tEvent.Click(, false)\n\t\tEvent.Key(enter)")
	check("\t\tEvent.Click(|, false)", "Option.None: Option.None") // Click(Option.Some(s), twice) has the other one
	check("\t\tEvent.Click(, |false)")
	s.edit(name, "\t\tEvent.Click(, false)", "\t\tEvent.Click(Option.Some(), false)")
	check("\t\tEvent.Click(Option.Some(|), false)", "Shape.Circle: Shape.Circle(${1:r})", "Shape.Rect: Shape.Rect(${1:w}, ${2:h})", "Shape.Empty: Shape.Empty")
	s.edit(name, "\t\tEvent.Click(Option.Some(), false)\n", "")
	s.wait(name)

	// Errors, once each.
	s.edit(name, "Some(Shape.Empty) => 0", "Some(Emty) => 0")
	s.wait(name, "x.gty:24:Emty: enum Shape has no variant Emty")
	s.edit(name, "Some(Emty) => 0\n", "Some(1) => 0\n")
	s.wait(name, "x.gty:24:1: 1 is not a variant of Shape, the type of value")
	s.edit(name, "\t\tOption.Some(1) => 0\n", "")
	s.wait(name, "x.gty:21:match o: match is not exhaustive: missing Option.Some(Shape.Empty)")
	const title = "Add the missing cases"
	action := s.actions(name, "match |o", "match |o")[title]
	if action == nil {
		t.Fatal("no action")
	}
	s.apply(action)
	s.wait(name)
	s.edit(name, "\t\t_ => \"\"\n", "")
	s.wait(name, "x.gty:30:match e: match is not exhaustive: missing Event.Click(Option.None, _), Event.Key(_)")
	s.apply(s.actions(name, "match |e", "match |e")[title])
	s.wait(name)
	text := s.texts[name]
	for _, want := range []string{"\t\tOption.None => -1\n\t\tOption.Some(Shape.Empty) => panic(\"unimplemented\"),\n\t}", "\t\tEvent.Key(enter) => \"end\"\n\t\tEvent.Click(Option.None, _) => panic(\"unimplemented\"),\n\t\tEvent.Key(_) => panic(\"unimplemented\"),\n\t}"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	s.stop(served)
}

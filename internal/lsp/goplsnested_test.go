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
		Some(Circle(r)) => 3 * r * r
		Some(Rect(w, h)) => w * h
		Some(Empty) => 0
		None => -1
	}
}

func name(e Event) string {
	return match e {
		Click(Some(Circle(r float64)), true) if r > 1 => fmt.Sprint("big", r)
		Click(Some(s), twice) => fmt.Sprint(s, twice)
		Key(enter) => "end"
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
		{"Some(Cir|cle(r)", "```goty\nShape.Circle(r float64)\n```", "x.gty:6:Circle", circle},
		{"Some(Cir|cle(r float64)", "```goty\nShape.Circle(r float64)\n```", "x.gty:6:Circle", circle},
		{"Some(Em|pty)", "```goty\nShape.Empty\n```", "x.gty:8:Empty", nil},
		{"Some(Circle(|r)", "```go\nvar r float64\n```", "x.gty:22:r", []string{"x.gty:22:r", "x.gty:22:r", "x.gty:22:r"}},
		{"Circle(|r float64)), true", "```go\nvar r float64\n```", "x.gty:31:r", []string{"x.gty:31:r", "x.gty:31:r", "x.gty:31:r"}},
		{"=> 3 * |r", "```go\nvar r float64\n```", "x.gty:22:r", []string{"x.gty:22:r", "x.gty:22:r", "x.gty:22:r"}},
		{"if |r > 1", "```go\nvar r float64\n```", "x.gty:31:r", []string{"x.gty:31:r", "x.gty:31:r", "x.gty:31:r"}},
		{"Click(Some(|s)", "```go\nvar s Shape\n```", "x.gty:32:s", []string{"x.gty:32:s", "x.gty:32:s"}},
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
		{"Some(Cir|cle(r float64)", "Disk", []string{"x.gty:22:Circle=Disk", "x.gty:31:Circle=Disk", "x.gty:6:Circle=Disk"}},
		{"Circle(|r float64)), true", "radius", []string{"x.gty:31:r=radius", "x.gty:31:r=radius", "x.gty:31:r=radius"}},
		{"Click(Some(s), tw|ice)", "two", []string{"x.gty:32:twice=two", "x.gty:32:twice=two"}},
		{"Key(en|ter)", "end", []string{"x.gty:18:enter=end", "x.gty:33:enter=end"}},
	} {
		if got := s.rename(name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"22": {"22:Some:type", "22:Circle:type", "22:r:variable", "22:3:number", "22:*:operator", "22:r:variable", "22:*:operator", "22:r:variable"},
		"31": {"31:Click:type", "31:Some:type", "31:Circle:type", "31:r:variable", "31:float64:type", "31:true:variable", "31:r:variable", "31:>:operator", "31:1:number", "31:fmt:namespace", "31:Sprint:function", "31:\"big\":string", "31:r:variable"},
		"33": {"33:Key:type", "33:enter:variable", "33:\"end\":string"},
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
	check("\t\tSome(Em|pty)", "Empty: Empty")
	check("\t\tSome(|Empty)", "Empty: Empty")
	check("\t\tNo|ne => -1", "Some: Some(${1:value})", "None: None") // no pattern has all of Some
	check("Some(Circle(|r)")
	check("Circle(r fl|oat64)), true")
	check("3 * |r * r")
	s.edit(name, "\t\tSome(Empty) => 0\n", "\t\tSome()\n")
	check("\t\tSome(|)\n", "Empty: Empty")
	s.edit(name, "\t\tSome()\n", "\t\tSome(E)\n")
	check("\t\tSome(E|)\n", "Empty: Empty")
	s.edit(name, "\t\tSome(E)\n", "\t\tSome(Shape.)\n")
	check("\t\tSome(Shape.|)\n", "Empty: Empty")
	s.edit(name, "\t\tSome(Shape.)\n", "\t\tSome(Empty) => 0\n")
	s.edit(name, "\t\tKey(enter)", "\t\tClick(, false)\n\t\tKey(enter)")
	check("\t\tClick(|, false)", "None: None") // Click(Some(s), twice) has the other one
	check("\t\tClick(, |false)")
	s.edit(name, "\t\tClick(, false)", "\t\tClick(Some(), false)")
	check("\t\tClick(Some(|), false)", "Circle: Circle(${1:r})", "Rect: Rect(${1:w}, ${2:h})", "Empty: Empty")
	s.edit(name, "\t\tClick(Some(), false)\n", "")
	s.wait(name)

	// Errors, once each.
	s.edit(name, "Some(Empty) => 0", "Some(Emty) => 0")
	s.wait(name, "x.gty:24:Emty: enum Shape has no variant Emty")
	s.edit(name, "Some(Emty) => 0\n", "Some(1) => 0\n")
	s.wait(name, "x.gty:24:1: cannot convert 1 (untyped int constant) to type interface{isShape()}")
	s.edit(name, "\t\tSome(1) => 0\n", "")
	s.wait(name, "x.gty:21:match o: match is not exhaustive: missing Some(Empty)")
	const title = "Add the missing cases"
	action := s.actions(name, "match |o", "match |o")[title]
	if action == nil {
		t.Fatal("no action")
	}
	s.apply(action)
	s.wait(name)
	s.edit(name, "\t\t_ => \"\"\n", "")
	s.wait(name, "x.gty:30:match e: match is not exhaustive: missing Click(None, _), Key(_)")
	s.apply(s.actions(name, "match |e", "match |e")[title])
	s.wait(name)
	text := s.texts[name]
	for _, want := range []string{"\t\tNone => -1\n\t\tSome(Empty) => panic(\"unimplemented\"),\n\t}", "\t\tKey(enter) => \"end\"\n\t\tClick(None, _) => panic(\"unimplemented\"),\n\t\tKey(_) => panic(\"unimplemented\"),\n\t}"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	s.stop(served)
}

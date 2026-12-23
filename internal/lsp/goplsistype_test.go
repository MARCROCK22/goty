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
	ok := v is int || v is bool
	return fmt.Sprint(v is int) + fmt.Sprint(ok)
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
		{"ok := |v is int", "```go\nvar v any", ""}, // and not what the translation has there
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
	if got, want := s.places("textDocument/references", params), []string{"x.gty:13:Circle", "x.gty:18:Circle", "x.gty:20:Circle", "x.gty:30:Circle", "x.gty:33:Circle"}; !slices.Equal(got, want) {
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
		{"v is *strings.Builder {", "v is * {", "v is *| {", []string{"Circle", "Shape"}},
		{"(v is int)", "(v is []*)", "(v is []*|)", []string{"Circle", "Shape"}},
	} {
		s.edit(name, c.before, c.after)
		items := s.complete(name, c.at)
		for _, want := range c.want {
			if !slices.Contains(items, want) {
				t.Errorf("completion at %s: no %s in %q", c.at, want, items)
			}
		}
		s.edit(name, c.after, c.before)
	}
	s.wait(name)

	// Errors, once each.
	s.edit(name, "(v is int)", "(v is (int))")
	s.wait(name, "x.gty:28:(int): a type after is has no parentheses: v is int")
	s.edit(name, "(v is (int))", "(v is any)")
	s.wait(name, "x.gty:28:any: v has type any, so there is nothing to ask")
	s.edit(name, "(v is any)", "(v is int)")
	s.edit(name, "s is *Circle", "s is Circle")
	s.wait(name, "x.gty:30:Circle: s cannot have type Circle, which does not implement Shape (method Area has pointer receiver)")
	s.edit(name, "s is Circle", "s is *Nope")
	s.wait(name, "x.gty:30:Nope: undefined: Nope")
	s.edit(name, "s is *Nope", "s is *Circle")
	s.wait(name)
	s.stop(served)
}

const typeNamesSource = `package main

import "fmt"

type User struct {
	Name string
	Data any
}

enum Opt { Some(v any), None }

func kind(v any) int {
	return match v {
		int => 1
		(*User) => 2
		(string) => 3
		_ => 4
	}
}

func some(o Opt, list []any) bool { return o is Opt.Some((int)) || list is [( (*User) ), ...] }

func text(s string) bool { return s is $"/users/{int}" }

func main() { fmt.Println(kind(1), some(Opt.None, nil), text("")) }
`

// TestGoplsTypeNames checks the actions for types that are not well written in a pattern.
func TestGoplsTypeNames(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: typeNamesSource})
	s.open(name)
	const (
		inParens = "a type in a pattern has no parentheses: "
		inText   = "int is a type, and a pattern for its values needs a variable or _ before it: "
	)
	s.wait(name,
		"x.gty:15:(*User): "+inParens+"*User",
		"x.gty:16:(string): "+inParens+"string",
		"x.gty:21:(int): "+inParens+"int",
		"x.gty:21:( (*User) ): "+inParens+"*User",
		"x.gty:23:int: "+inText+"_ int")
	want := typeNamesSource
	for _, c := range []struct{ start, end, message, advice, old, new string }{
		{"\t|(*User) =>", "\t(*User)| =>", inParens, "*User", "\t(*User) =>", "\t*User =>"},
		{"\t|(string) =>", "\t(string)| =>", inParens, "string", "\t(string) =>", "\tstring =>"},
		{"Some(|(int))", "Some((int)|)", inParens, "int", "Some((int))", "Some(int)"},
		{"[|( (*User) )", "[( (*User) )|", inParens, "*User", "[( (*User) )", "[*User"},
		{"{|int}", "{int|}", inText, "_ int", "{int}", "{_ int}"},
	} {
		title := "Write " + c.advice
		diag := map[string]any{"range": textRange{s.at(name, c.start), s.at(name, c.end)}, "code": "InvalidPattern", "source": "compiler", "message": c.message + c.advice}
		list := s.actions(name, c.start, c.start, diag)
		if list[title] == nil {
			t.Errorf("no action for %s: %q", c.old, list)
			continue
		}
		s.apply(list[title])
		want = strings.Replace(want, c.old, c.new, 1)
	}
	if s.texts[name] != want {
		t.Errorf("with the actions:\n%s", s.texts[name])
	}
	s.wait(name)
	s.stop(served)
}

const matchTypeSource = `package main

import (
	"fmt"
	"io/fs"
	"strings"
)

type Shape interface{ Area() float64 }

type Circle struct{ R float64 }

func (c *Circle) Area() float64 { return c.R }

enum Opt { Some(v any), None }

func kind(v any, err error) string {
	return match (v, err) {
		(*strings.Builder, nil) => "builder",
		([]Circle, _), (map[string]Shape, _) => "several",
		(_, *fs.PathError) => "path",
		_ => match v { Circle => "circle", int, bool => "small", _ => "other" },
	}
}

func big(s Shape, o Opt, list []any) int {
	return match s {
		*Circle if s.Area() > 1 => 1,
		_ => match o {
			Opt.Some(Circle) => 2,
			Opt.Some(*Circle) => len(list),
			_ => if list is [Circle, string, ...] { 3 } else { 4 },
		},
	}
}

func main() {
	fmt.Println(kind(1, nil), big(&Circle{2}, Opt.None, nil))
}

type disc struct{}
`

// TestGoplsMatchType checks what an editor gets for a type alone in the patterns of a match, and in
// those that are in others.
func TestGoplsMatchType(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: matchTypeSource})
	s.open(name)
	s.wait(name)

	const circle, shape = "x.gty:11:Circle", "x.gty:9:Shape"
	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string // "" if it is in another module
	}{
		{"(*strings.Buil|der", "```go\ntype Builder struct", ""},
		{"([]Cir|cle, _)", "```go\ntype Circle struct", circle},
		{"(map[string]Sha|pe", "```go\ntype Shape interface", shape},
		{"(_, *fs.Path|Error)", "```go\ntype PathError struct", ""},
		{"{ Cir|cle => ", "```go\ntype Circle struct", circle},
		{"in|t, bool", "```go\ntype int int", ""},
		{"*Cir|cle if", "```go\ntype Circle struct", circle},
		{"Opt.Some(Cir|cle)", "```go\ntype Circle struct", circle},
		{"Opt.Some(*Cir|cle)", "```go\ntype Circle struct", circle},
		{"[Cir|cle, string", "```go\ntype Circle struct", circle},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); c.def != "" && !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	if got := s.rename(name, "*Cir|cle if", "Disc"); len(got) != 9 {
		t.Errorf("rename: %q", got)
	}

	// While somebody writes it.
	for _, c := range []struct {
		before, after string
		at            string
		want          []string
	}{
		{"{ Circle =>", "{ Ci =>", "{ Ci| =>", []string{"Circle"}},
		{"{ Circle =>", "{ *Ci =>", "{ *Ci| =>", []string{"Circle"}},
		{"{ Circle =>", "{ *strings. =>", "{ *strings.| =>", []string{"Builder"}},
		{"{ Circle =>", "{ []Ci =>", "{ []Ci| =>", []string{"Circle"}},
		{"int, bool", "int, bo", "int, bo|", []string{"bool", "Circle", "fs"}}, // the name of a variable, up to here
		{"{ Circle =>", "{ ci =>", "{ ci| =>", []string{"int", "Circle", "Opt", "strings"}},
		{"*Circle if", "ci if", "ci| if", []string{"*Circle", "fs"}},
		{"(_, *fs.PathError)", "(p, *fs.PathError)", "(p|, *fs", []string{"Shape", "strings"}},
		{"Opt.Some(Circle)", "Opt.Some(ci)", "Opt.Some(ci|)", []string{"Circle"}},
		{"*Circle if", "*Ci if", "*Ci| if", []string{"Circle"}},
		{"(_, *fs.PathError)", "(_, *fs.Pa)", "(_, *fs.Pa|)", []string{"PathError"}},
		{"(_, *fs.PathError)", "(Ci, *fs.PathError)", "(Ci|, *fs", []string{"Circle"}},
		{"Opt.Some(Circle)", "Opt.Some(Ci)", "Opt.Some(Ci|)", []string{"Circle"}},
		{"Opt.Some(Circle)", "Opt.Some(*Ci)", "Opt.Some(*Ci|)", []string{"Circle"}},
		{"[Circle, string", "[Ci, string", "[Ci|, string", []string{"Circle"}},
	} {
		s.edit(name, c.before, c.after)
		items := s.complete(name, c.at)
		for _, want := range c.want {
			if !slices.Contains(items, want) {
				t.Errorf("completion at %s: no %s in %q", c.at, want, items)
			}
		}
		s.edit(name, c.after, c.before)
	}
	s.wait(name)

	// Errors, once each.
	s.edit(name, "*Circle if", "Circle if")
	s.wait(name, "x.gty:28:Circle: s cannot have type Circle, which does not implement Shape (method Area has pointer receiver)")
	s.edit(name, "Circle if", "*Nope if")
	s.wait(name, "x.gty:28:Nope: undefined: Nope")
	s.edit(name, "*Nope if", "*Circle if")

	// The name of a type in lower case is a variable.
	s.edit(name, "{ Circle =>", "{ disc =>")
	const unused = "declared and not used: disc; for the type disc, write (_ disc)"
	diag := map[string]any{"range": textRange{s.at(name, "{ |disc =>"), s.at(name, "{ disc| =>")}, "code": "UnusedVar", "source": "compiler", "message": unused}
	list := s.actions(name, "{ |disc =>", "{ |disc =>", diag)
	if list["Write (_ disc)"] == nil {
		t.Fatalf("no action for the name of a type: %q", list)
	}
	s.apply(list["Write (_ disc)"])
	if !strings.Contains(s.texts[name], "{ (_ disc) => \"circle\"") {
		t.Errorf("with the action:\n%s", s.texts[name])
	}
	s.wait(name)
	s.stop(served)
}

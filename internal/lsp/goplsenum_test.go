package lsp

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
)

const enumLib = `// Package shapes has enums.
package shapes

import "fmt"

// A Level says how bad something is.
enum Level {
	Debug // nothing
	// Info is normal.
	Info
	Warn
}

// A Shape is a figure.
enum Shape {
	// Circle has a radius.
	Circle(r float64)
	Rect(w, h float64)
	Empty
}

// Area returns the area.
func (s Shape) Area() float64 {
	return match s {
		Shape.Circle(r) => 3 * r * r
		Shape.Rect(w, h) if w == h => w * w
		Shape.Rect(w, h) => w * h
		Shape.Empty => 0
	}
}

func Name(l Level) string {
	return match l {
		Level.Debug => "debug"
		Level.Info, Level.Warn => fmt.Sprint(l)
	}
}
`

const enumUse = `package main

import (
	"fmt"

	"example.com/m/shapes"
)

func main() {
	l := shapes.Level.Warn
	var s shapes.Shape = shapes.Shape.Circle(2)
	fmt.Println(shapes.Name(l), s.Area(), shapes.Shape.Empty)
}
`

const enumGo = `package main

import "example.com/m/shapes"

var lvl, c = shapes.LevelWarn, shapes.ShapeCircle{R: 1}

func area(s shapes.Shape) float64 { return s.Area() }
`

var enumFiles = map[string]string{
	"go.mod":            "module example.com/m\n\ngo 1.27\n",
	"shapes/shapes.gty": enumLib,
	"use.gty":           enumUse,
	"old.go":            enumGo,
}

// TestGoplsEnum checks what an editor gets for enums, in the file that declares
// them and in others.
func TestGoplsEnum(t *testing.T) {
	s, served := startGotySession(t, maps.Clone(enumFiles))
	lib, use, old := "shapes/shapes.gty", "use.gty", "old.go"
	s.open(use)
	s.open(lib)
	s.open(old)
	s.wait(use)
	s.wait(lib)

	level := []string{"shapes/shapes.gty:32:Level", "shapes/shapes.gty:34:Level", "shapes/shapes.gty:35:Level", "shapes/shapes.gty:35:Level", "shapes/shapes.gty:7:Level", "use.gty:10:Level"}
	warn := []string{"old.go:5:LevelWarn", "shapes/shapes.gty:11:Warn", "shapes/shapes.gty:35:Warn", "use.gty:10:Warn"}
	circle := []string{"old.go:5:ShapeCircle", "shapes/shapes.gty:17:Circle", "shapes/shapes.gty:25:Circle", "use.gty:11:Circle"}
	field := []string{"old.go:5:R", "shapes/shapes.gty:17:r"}
	area := []string{"old.go:7:Area", "shapes/shapes.gty:23:Area", "use.gty:12:Area"}
	const enumLevel = "```goty\nenum Level {\n\tDebug // nothing\n\t// Info is normal.\n\tInfo\n\tWarn\n}\n```\n\n---\n\nA Level says how bad something is."
	const enumShape = "```goty\nenum Shape {\n\t// Circle has a radius.\n\tCircle(r float64)\n\tRect(w, h float64)\n\tEmpty\n}\n```\n\n---\n\nA Shape is a figure.\n\n\n```go\nfunc (Shape) Area() float64\n```"
	for _, c := range []struct {
		name, mark string
		hover      string // the beginning
		def        string
		refs       []string
	}{
		{lib, "enum Le|vel", enumLevel, "shapes/shapes.gty:7:Level", level},
		{use, "shapes.Le|vel", enumLevel, "shapes/shapes.gty:7:Level", level},
		{lib, "\tWa|rn\n}", "```goty\nLevel.Warn = 2\n```", "shapes/shapes.gty:11:Warn", warn},
		{lib, "Level.Info, Lev|el.Warn =>", enumLevel, "shapes/shapes.gty:7:Level", level},
		{lib, "Level.Info, Level.|Warn =>", "```goty\nLevel.Warn = 2\n```", "shapes/shapes.gty:11:Warn", warn},
		{use, "Level.Warn|", "```goty\nshapes.Level.Warn = 2\n```", "shapes/shapes.gty:11:Warn", warn},
		{old, "Level|Warn", "```go\nconst shapes.LevelWarn shapes.Level = 2\n```", "shapes/shapes.gty:11:Warn", warn},
		{lib, "enum Sh|ape", enumShape, "shapes/shapes.gty:15:Shape", nil},
		{lib, "\t|Circle(r float64)", "```goty\nShape.Circle(r float64)\n```\n\n---\n\nCircle has a radius.\n\n---", "shapes/shapes.gty:17:Circle", circle},
		{lib, "\tShape.Cir|cle(r) =>", "```goty\nShape.Circle(r float64)\n```\n\n---\n\nCircle has a radius.\n\n---", "shapes/shapes.gty:17:Circle", circle},
		{use, "Shape.Cir|cle", "```goty\nshapes.Shape.Circle(r float64)\n```\n\n---\n\nCircle has a radius.\n\n---", "shapes/shapes.gty:17:Circle", circle},
		{lib, "Circle(|r float64)", "```go\nfield R float64", "shapes/shapes.gty:17:r", field},
		{lib, "Circle(r| float64)", "```go\nfield R float64", "shapes/shapes.gty:17:r", field},
		{lib, "Circle(|r) =>", "```go\nvar r float64\n```", "shapes/shapes.gty:25:r", []string{"shapes/shapes.gty:25:r", "shapes/shapes.gty:25:r", "shapes/shapes.gty:25:r"}},
		{lib, "Ar|ea() float64 {", "```go\nfunc (Shape) Area() float64\n```", "shapes/shapes.gty:23:Area", area},
		{use, "s.Ar|ea", "```go\nfunc (shapes.Shape) Area() float64\n```", "shapes/shapes.gty:23:Area", area},
		{old, "s.Ar|ea", "```go\nfunc (shapes.Shape) Area() float64\n```", "shapes/shapes.gty:23:Area", area},
		{old, "shapes.Sha|pe)", "```go\ntype Shape interface {\n\tisShape()\n}\n```", "shapes/shapes.gty:15:Shape", nil},
	} {
		if got := s.hover(c.name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s in %s: %q, want %q", c.mark, c.name, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(c.name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s in %s: %q", c.mark, c.name, got)
		}
		params := s.params(c.name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); c.refs != nil && !slices.Equal(got, c.refs) {
			t.Errorf("references at %s in %s: %q", c.mark, c.name, got)
		}
	}

	// New names.
	for _, c := range []struct {
		name, mark, to string
		want           []string
	}{
		{lib, "enum Le|vel", "Grade", []string{
			"old.go:5:LevelWarn=GradeWarn",
			"shapes/shapes.gty:32:Level=Grade", "shapes/shapes.gty:34:Level=Grade", "shapes/shapes.gty:35:Level=Grade", "shapes/shapes.gty:35:Level=Grade", "shapes/shapes.gty:6:Level=Grade", "shapes/shapes.gty:7:Level=Grade", "use.gty:10:Level=Grade",
		}},
		{old, "shapes.Sha|pe)", "Figure", []string{
			"old.go:5:ShapeCircle=FigureCircle", "old.go:7:Shape=Figure",
			"shapes/shapes.gty:14:Shape=Figure", "shapes/shapes.gty:15:Shape=Figure", "shapes/shapes.gty:23:Shape=Figure",
			"shapes/shapes.gty:25:Shape=Figure", "shapes/shapes.gty:26:Shape=Figure", "shapes/shapes.gty:27:Shape=Figure", "shapes/shapes.gty:28:Shape=Figure",
			"use.gty:11:Shape=Figure", "use.gty:11:Shape=Figure", "use.gty:12:Shape=Figure",
		}},
		{lib, "\tWa|rn\n}", "Bad", []string{"old.go:5:LevelWarn=LevelBad", "shapes/shapes.gty:11:Warn=Bad", "shapes/shapes.gty:35:Warn=Bad", "use.gty:10:Warn=Bad"}},
		{use, "Shape.Cir|cle", "Disk", []string{"old.go:5:ShapeCircle=ShapeDisk", "shapes/shapes.gty:17:Circle=Disk", "shapes/shapes.gty:25:Circle=Disk", "use.gty:11:Circle=Disk"}},
		{old, "Level|Warn", "LevelBad", []string{"old.go:5:LevelWarn=LevelBad", "shapes/shapes.gty:11:Warn=Bad", "shapes/shapes.gty:35:Warn=Bad", "use.gty:10:Warn=Bad"}},
		{lib, "Circle(|r float64)", "radius", []string{"old.go:5:R=Radius", "shapes/shapes.gty:17:r=radius"}},
		{lib, "Ar|ea() float64 {", "Size", []string{"old.go:7:Area=Size", "shapes/shapes.gty:23:Area=Size", "use.gty:12:Area=Size"}},
	} {
		if got := s.rename(c.name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s in %s: %q", c.mark, c.name, got)
		}
	}
	for mark, want := range map[string]string{"\tWa|rn\n}": "Warn", "Circle(|r float64)": "r", "enum Le|vel": "Level"} {
		var res struct {
			Range       textRange `json:"range"`
			Placeholder string    `json:"placeholder"`
		}
		json.Unmarshal(s.call("textDocument/prepareRename", s.params(lib, mark)), &res)
		if got := s.place(s.uri(lib), res.Range); res.Placeholder != want || !strings.HasSuffix(got, ":"+want) {
			t.Errorf("prepareRename at %s: %q, %q", mark, got, res.Placeholder)
		}
	}
	for _, c := range [][3]string{
		{old, "Level|Warn", "Bad"},          // not with the name of the enum
		{lib, "\tWa|rn\n}", "bad"},          // a variant begins with an upper case letter
		{lib, "\tWa|rn\n}", "Info"},         // there is another one
		{lib, "enum Le|vel", "ShapeCircle"}, // it is the name of a variant in Go
	} {
		params := s.params(c[0], c[1])
		params["newName"] = c[2]
		if m := s.request("textDocument/rename", params); len(m.Error) == 0 {
			t.Errorf("rename at %s to %s: %s", c[1], c[2], m.Result)
		}
	}

	doc := map[string]any{"uri": s.uri(lib)}
	type symbol struct {
		Name           string    `json:"name"`
		Detail         string    `json:"detail"`
		Kind           int       `json:"kind"`
		Range          textRange `json:"range"`
		SelectionRange textRange `json:"selectionRange"`
		Children       []symbol  `json:"children"`
	}
	var symbols []symbol
	json.Unmarshal(s.call("textDocument/documentSymbol", map[string]any{"textDocument": doc}), &symbols)
	var got []string
	for _, sym := range symbols {
		got = append(got, fmt.Sprintf("%s %q %d %d-%d", sym.Name, sym.Detail, sym.Kind, sym.Range.Start.Line+1, sym.Range.End.Line+1))
		for _, c := range sym.Children {
			got = append(got, fmt.Sprintf("\t%s %q %d %s", c.Name, c.Detail, c.Kind, s.place(s.uri(lib), c.SelectionRange)))
		}
	}
	if want := []string{
		`Level "enum" 10 7-12`,
		"\tDebug \"\" 22 shapes/shapes.gty:8:Debug", "\tInfo \"\" 22 shapes/shapes.gty:10:Info", "\tWarn \"\" 22 shapes/shapes.gty:11:Warn",
		`Shape "enum" 10 15-20`,
		"\tCircle \"(r float64)\" 22 shapes/shapes.gty:17:Circle", "\tRect \"(w, h float64)\" 22 shapes/shapes.gty:18:Rect", "\tEmpty \"\" 22 shapes/shapes.gty:19:Empty",
		`(Shape).Area "func() float64" 6 23-30`,
		`Name "func(l Level) string" 12 32-37`,
	}; !slices.Equal(got, want) {
		t.Errorf("symbols: %s", strings.Join(got, "\n"))
	}

	tokens := s.tokens(lib, doc)
	for line, want := range map[string][]string{
		"11": {"11:Warn:variable"},
		"17": {"17:Circle:type", "17:r:property", "17:float64:type"},
		"23": {"23:func:keyword", "23:s:parameter", "23:Shape:type", "23:Area:method", "23:float64:type"},
		"25": {"25:Shape:type", "25:Circle:type", "25:r:variable", "25:3:number", "25:*:operator", "25:r:variable", "25:*:operator", "25:r:variable"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}
	s.stop(served)
}

// items returns the completions that goty-lsp adds at a place, each one as
// "label: what it inserts", with what is wrong with them, if something is.
func (s *gotySession) items(name, mark string) (own []string, all []string) {
	s.t.Helper()
	var list struct {
		Items []struct {
			Label    string   `json:"label"`
			Kind     int      `json:"kind"`
			TextEdit textEdit `json:"textEdit"`
			Sort     string   `json:"sortText"`
			Select   bool     `json:"preselect"`
		} `json:"items"`
	}
	json.Unmarshal(s.call("textDocument/completion", s.params(name, mark)), &list)
	before, _, _ := strings.Cut(mark, "|")
	written := before[len(strings.TrimRightFunc(before, unicode.IsLetter)):]
	s.sorts, s.keywords = nil, nil
	for _, i := range list.Items {
		all = append(all, i.Label)
		s.sorts = append(s.sorts, i.Sort)
		if i.Kind == 14 {
			s.keywords = append(s.keywords, strings.TrimSpace(i.Label))
		}
		if strings.HasPrefix(i.Sort, "!") {
			own = append(own, i.Label+": "+i.TextEdit.NewText)
			if got := s.place(s.uri(name), i.TextEdit.Range); !strings.HasSuffix(got, ":"+written) {
				s.t.Errorf("at %s, %s replaces %s", mark, i.Label, got)
			}
		}
		if i.Select && len(own) > 0 {
			s.t.Errorf("at %s, %s is selected", mark, i.Label)
		}
	}
	return own, all
}

// TestGoplsEnumCompletion checks the completions for the variants of an enum
// while somebody writes them.
func TestGoplsEnumCompletion(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod":            enumFiles["go.mod"],
		"shapes/shapes.gty": enumLib,
		"use.gty":           enumUse,
		"option.gty": `package main

enum Option[T any] {
	// Some has a value.
	Some(value T)
	None
}

type Figure = Option[int]

func get(o Option[int]) int {
	return match o {
		Option.Some(n) => n
		Option.None => 0
	}
}

var one = Option[int].None
`,
		"old.go": "package main\n\nfunc old() {\n\t\n}\n",
	})
	lib, use, option := "shapes/shapes.gty", "use.gty", "option.gty"
	for _, name := range []string{use, lib, option, "old.go"} {
		s.open(name)
	}
	s.wait(use)
	s.wait(lib)

	check := func(name, mark string, want ...string) {
		t.Helper()
		own, all := s.items(name, mark)
		if !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		}
		for _, label := range all {
			if strings.HasPrefix(label, "gotyTmp") || label == "shapeArea" || label == "isShape" {
				t.Errorf("completions at %s: %s", mark, label)
			}
		}
	}
	level := []string{"Debug: Debug", "Info: Info", "Warn: Warn"}
	shape := []string{"Circle: Circle($1)", "Rect: Rect($1)", "Empty: Empty"}
	check(use, "Level.|Warn", level...)
	check(use, "Level.Warn|", level...)
	check(use, "Shape.|Circle(2)", "Circle: Circle", "Rect: Rect", "Empty: Empty") // it has its data
	s.edit(use, "Level.Warn", "Level.")
	check(use, "Level.|", level...)
	s.edit(use, "Level.", "Level.Wa")
	check(use, "Level.Wa|", level...)
	s.edit(use, "Level.Wa", "Level.Warn")
	s.edit(use, "Shape.Circle(2)", "Shape.")
	check(use, "shapes.Shape.|\n", shape...)
	s.edit(use, "shapes.Shape.\n", "shapes.Shape.Circle(2)\n")
	s.wait(use)
	check(use, "s.Ar|ea()")
	check(use, "shapes.Na|me")

	// The data of a variant, like the parameters of a function.
	s.edit(use, "Circle(2)", "Rect(2, )")
	for mark, want := range map[string]string{
		"Rect(|2, )":            "Rect(w float64, h float64): w float64",
		"Rect(2, |)":            "Rect(w float64, h float64): h float64",
		"shapes.Name(|l)":       "Name(l shapes.Level) string: l shapes.Level",
		"shapes.Shape.Re|ct(2,": "",
	} {
		if got := s.signature(use, mark); got != want {
			t.Errorf("signature at %s: %q, want %q", mark, got, want)
		}
	}
	s.edit(use, "Rect(2, )", "Circle(2)")

	// In the patterns of a match.
	check(lib, "\t\tShape.Em|pty => 0", "Empty: Empty")
	check(lib, "\t\tSh|ape.Empty => 0", "Shape.Empty: Shape.Empty")
	s.edit(lib, "\t\tShape.Empty => 0\n", "\t\t\n")
	check(lib, "=> w * h\n\t\t|\n", "Shape.Empty: Shape.Empty")
	check(lib, "=> w * |h")
	check(lib, "Rect(w, |h) => ")
	check(lib, "if w == |h")
	s.edit(lib, "=> w * h\n\t\t\n", "=> w * h\n\t\tE\n")
	check(lib, "=> w * h\n\t\tE|\n", "Shape.Empty: Shape.Empty")
	s.edit(lib, "=> w * h\n\t\tE\n", "=> w * h\n\t\tShape.\n")
	check(lib, "=> w * h\n\t\tShape.|\n", "Empty: Empty")
	s.edit(lib, "=> w * h\n\t\tShape.\n", "=> w * h\n\t\tShape.Empty => 0\n")
	s.wait(lib)
	s.edit(lib, "\t\tLevel.Debug => \"debug\"\n\t\tLevel.Info, Level.Warn => fmt.Sprint(l)\n", "\t\t\n")
	check(lib, "match l {\n\t\t|\n", "Level.Debug: Level.Debug", "Level.Info: Level.Info", "Level.Warn: Level.Warn")
	s.edit(lib, "match l {\n\t\t\n", "match l {\n\t\tLevel.Debug, \n")
	check(lib, "match l {\n\t\tLevel.Debug, |\n", "Level.Info: Level.Info", "Level.Warn: Level.Warn")

	// A generic one, and an alias.
	s.edit(option, "var one = Option[int].None", "var one = Option[int].")
	check(option, "var one = Option[int].|", "Some: Some($1)", "None: None")
	s.edit(option, "var one = Option[int].", "var one = Figure.")
	check(option, "var one = Figure.|", "Some: Some($1)", "None: None")
	s.edit(option, "var one = Figure.", "var one Option[int] = Option.")
	check(option, "var one Option[int] = Option.|", "Some: Some($1)", "None: None")
	s.edit(option, "\t\tOption.Some(n) => n\n", "\t\t\n")
	check(option, "match o {\n\t\t|\n", "Option.Some: Option.Some(${1:value})")

	s.edit("old.go", "\t\n", "\tshapeA\n")
	check("old.go", "\tshapeA|\n")
	s.stop(served)
}

// TestGoplsEnumActions checks the code action that adds the missing arms to a
// match.
func TestGoplsEnumActions(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod":            enumFiles["go.mod"],
		"shapes/shapes.gty": enumLib,
		"x.gty": `package main

import "example.com/m/shapes"

func main() {
	var s shapes.Shape = shapes.Shape.Empty
	match s {
		shapes.Shape.Empty => {}
	}
	println(size(s), code(shapes.Level.Debug), yes(true), big(3))
}

func size(s shapes.Shape) float64 {
	return match s {
		shapes.Shape.Circle(r) if r > 1 => r
		shapes.Shape.Empty => 0 // nothing
	}
}

func code(l shapes.Level) int { return match l { shapes.Level.Info => 1 } }

func yes(b bool) string {
	return match b {
		true => "yes"}
}

func big(n int) string {
	s := match n {
		1, 2, 3 => "small" }
	return s
}
`,
	})
	name := "x.gty"
	s.open(name)
	s.wait(name,
		"x.gty:7:match s: match is not exhaustive: missing shapes.Shape.Circle, shapes.Shape.Rect",
		"x.gty:14:match s: match is not exhaustive: missing shapes.Shape.Circle (without a guard), shapes.Shape.Rect",
		"x.gty:20:match l: match is not exhaustive: missing shapes.Level.Debug, shapes.Level.Warn",
		"x.gty:23:match b: match is not exhaustive: missing false",
		"x.gty:28:match n: match is not exhaustive: missing _")
	const title = "Add the missing cases"
	if actions := s.actions(name, "return s|\n", "return s|\n"); actions[title] != nil {
		t.Errorf("there are cases to add: %s", actions[title])
	}
	if actions := s.actions(name, "Empty => |0", "Empty => |0"); actions[title] != nil {
		t.Errorf("there are cases to add: %s", actions[title])
	}
	for _, mark := range []string{"|match s {\n\t\tshapes.Shape.Empty", "return ma|tch s", "match |l", "match b| {", "|match n"} {
		diag := map[string]any{"range": textRange{s.at(name, mark), s.at(name, mark)}, "code": "NonExhaustiveMatch", "source": "compiler", "message": "match is not exhaustive"}
		action := s.actions(name, mark, mark, diag)[title]
		if action == nil {
			t.Fatalf("no action at %s", mark)
		}
		if fixes := strings.Contains(string(action), `"diagnostics":[{`); fixes != strings.HasPrefix(mark, "|") {
			t.Errorf("at %s, the action is %s", mark, action)
		}
		s.apply(action)
	}
	s.wait(name)
	if want := `package main

import "example.com/m/shapes"

func main() {
	var s shapes.Shape = shapes.Shape.Empty
	match s {
		shapes.Shape.Empty => {}
		shapes.Shape.Circle(_) => {},
		shapes.Shape.Rect(_, _) => {},
	}
	println(size(s), code(shapes.Level.Debug), yes(true), big(3))
}

func size(s shapes.Shape) float64 {
	return match s {
		shapes.Shape.Circle(r) if r > 1 => r
		shapes.Shape.Empty => 0 // nothing
		shapes.Shape.Circle(_) => panic("unimplemented"),
		shapes.Shape.Rect(_, _) => panic("unimplemented"),
	}
}

func code(l shapes.Level) int { return match l { shapes.Level.Info => 1, shapes.Level.Debug => panic("unimplemented"), shapes.Level.Warn => panic("unimplemented") } }

func yes(b bool) string {
	return match b {
		true => "yes"
		false => panic("unimplemented"),
	}
}

func big(n int) string {
	s := match n {
		1, 2, 3 => "small"
		_ => panic("unimplemented"),
	}
	return s
}
`; s.texts[name] != want {
		t.Errorf("the file is now\n%s", s.texts[name])
	}
	s.stop(served)
}

// TestGoplsEnumNames checks what writes the enum before its variants in patterns, with
// the package and its import.
func TestGoplsEnumNames(t *testing.T) {
	const vars = `package main

import "example.com/m/shapes"

enum Option[T any] { Some(value T), None }

var (
	shape  shapes.Shape
	option Option[shapes.Shape]
	level  shapes.Level
)
`
	s, served := startGotySession(t, map[string]string{
		"go.mod":            enumFiles["go.mod"],
		"shapes/shapes.gty": enumLib,
		"vars.gty":          vars,
		"x.gty": `package main

func main() {
	x := match option {
		Some(Circle(r)) => r
		Option.Some(Shape.Rect(w, _)) => w
		Option.Some(Empty), None => 0
	}
	println(x, level is Info || !(shape is Shape.Circle(2)))
}
`,
		"y.gty": `package main

import fig "example.com/m/shapes"

var circle = if shape is Circle(r) { r } else if shape is fig.Shape.Rect(w, _) { w } else { 0 }
`,
		"z.gty": `package main

func size() float64 {
	return match shape {
		HERE
	}
}
`,
	})
	const title = "Write the enum before its variants"
	for _, test := range []struct {
		name, mark, want string
		diags            []string
	}{
		{"x.gty", "|Some(Circle", `package main

import "example.com/m/shapes"

func main() {
	x := match option {
		Option.Some(shapes.Shape.Circle(r)) => r
		Option.Some(shapes.Shape.Rect(w, _)) => w
		Option.Some(shapes.Shape.Empty), Option.None => 0
	}
	println(x, level is shapes.Level.Info || !(shape is shapes.Shape.Circle(2)))
}
`, []string{
			"x.gty:5:Some: Some needs its enum: Option.Some",
			"x.gty:5:Circle: Circle needs its enum: shapes.Shape.Circle",
			"x.gty:6:Shape: Shape needs its package: shapes.Shape",
			"x.gty:7:Empty: Empty needs its enum: shapes.Shape.Empty",
			"x.gty:7:None: None needs its enum: Option.None",
			"x.gty:9:Info: Info needs its enum: shapes.Level.Info",
			"x.gty:9:Shape: Shape needs its package: shapes.Shape",
		}},
		{"y.gty", "is |Circle", `package main

import fig "example.com/m/shapes"

var circle = if shape is fig.Shape.Circle(r) { r } else if shape is fig.Shape.Rect(w, _) { w } else { 0 }
`, []string{"y.gty:5:Circle: Circle needs its enum: fig.Shape.Circle"}},
	} {
		s.open(test.name)
		s.wait(test.name, test.diags...)
		if s.actions(test.name, "|package", "|package")[title] != nil {
			t.Errorf("%s: the action is also where there is no error", test.name)
		}
		_, message, _ := strings.Cut(test.diags[0], ": ")
		diag := map[string]any{"range": textRange{s.at(test.name, test.mark), s.at(test.name, test.mark)}, "code": "InvalidPattern", "source": "compiler", "message": message}
		action := s.actions(test.name, test.mark, test.mark, diag)[title]
		if action == nil {
			t.Fatalf("%s: no action", test.name)
		}
		s.apply(action)
		if got := s.texts[test.name]; got != test.want {
			t.Errorf("%s is now\n%s", test.name, got)
		}
		s.wait(test.name)
	}

	// The completion of a variant brings the import.
	s.open("z.gty")
	s.edit("z.gty", "HERE", "Circ")
	if !s.accept("z.gty", "\t\tCirc|", "shapes.Shape.Circle") {
		t.Fatalf("no completion: %q", s.complete("z.gty", "\t\tCirc|"))
	}
	const head = "package main\n\nimport \"example.com/m/shapes\"\n\nfunc size() float64 {\n\treturn match shape {\n\t\t"
	if got, want := s.texts["z.gty"], head+"shapes.Shape.Circle(${1:r})\n\t}\n}\n"; got != want {
		t.Errorf("with the completion:\ngot\n%s\nwant\n%s", got, want)
	}

	// So does what organizes the imports.
	s.texts["z.gty"] = `package main

func size() float64 {
	if option is Option.Some(shapes.Shape.Empty) {
		return 0
	}
	return match shape {
		shapes.Shape.Circle(r) => r
		_ => 1
	}
}
`
	s.change("z.gty", nil)
	s.wait("z.gty", "z.gty:4:shapes: undefined: shapes", "z.gty:8:shapes: undefined: shapes")
	s.apply(s.actions("z.gty", "|package", "|package")["Organize Imports"])
	s.wait("z.gty")
	s.stop(served)
}

// TestGoplsEnumChanges checks that the files that use an enum follow the changes
// in the one that declares it, even if they have no other syntax of goty.
func TestGoplsEnumChanges(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": enumFiles["go.mod"],
		"level.gty": `package main

enum Level {
	Debug
	Info
}
`,
		"main.gty": `package main

func main() {
	println(Level.Info, Grade.Debug)
}
`,
		"plain.gty": "package main\n\nfunc plain() int { return 1 }\n",
		"alias.go":  "package main\n\ntype Grade = Level\n\nvar all = []Level{LevelDebug, LevelInfo}\n",
	})
	s.open("level.gty")
	s.open("main.gty")
	s.wait("main.gty")
	s.waitHover("main.gty", "Level.In|fo", "Level.Info = 1")
	s.waitHover("main.gty", "Grade.De|bug", "Level.Debug = 0")

	// A variant with another name, and back.
	s.edit("level.gty", "Info", "Note")
	s.wait("main.gty", "main.gty:4:Info: enum Level has no variant Info")
	s.edit("level.gty", "Note", "Trace\n\tInfo")
	s.wait("main.gty")
	s.waitHover("main.gty", "Level.In|fo", "Level.Info = 2")

	// While somebody writes the enum, some variants are not there.
	s.edit("level.gty", "Trace\n", "Trace(\n")
	s.wait("main.gty", "main.gty:4:Info: enum Level has no variant Info")
	s.edit("level.gty", "Trace(\n", "Trace\n")
	s.wait("main.gty")

	// The enum becomes another type, and an enum again.
	s.edit("level.gty", "enum Level {\n\tDebug\n\tTrace\n\tInfo\n}\n", "type Level struct{ Info int }\n\nconst LevelDebug, LevelInfo = 0, 0\n")
	s.wait("main.gty", "main.gty:4:Level: operand for field selector Info must be value of type Level", "main.gty:4:Debug: Grade.Debug undefined (type Grade has no field or method Debug)")
	s.edit("level.gty", "type Level struct{ Info int }\n\nconst LevelDebug, LevelInfo = 0, 0\n", "enum Level { Debug, Info(text string) }\n")
	s.wait("main.gty", "main.gty:4:Level.Info: Level.Info needs its data: Level.Info(text)")
	s.edit("main.gty", "Level.Info,", "Level.Info(\"x\"),")
	s.wait("main.gty")
	s.waitHover("main.gty", "Level.In|fo", "Level.Info(text string)")

	// The alias is in a .go file that somebody edits.
	s.open("alias.go")
	s.edit("alias.go", "type Grade = Level", "type Step = Level")
	s.wait("main.gty", "main.gty:4:Grade: undefined: Grade")
	s.edit("main.gty", "Grade.Debug", "Step.Debug")
	s.wait("main.gty")
	s.waitHover("main.gty", "Step.De|bug", "Level.Debug")

	// The file with the enum goes away.
	s.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": s.uri("level.gty")}})
	remove(t, filepath.Join(s.dir, "level.gty"))
	s.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": s.uri("level.gty"), "type": 3}}})
	s.wait("main.gty", "main.gty:4:Level: undefined: Level")
	s.stop(served)
}

// TestGoplsTakenNames checks the same where something else has the name of an enum or of
// its package.
func TestGoplsTakenNames(t *testing.T) {
	const ownHidden = `package main

enum level { Low, High }

func name(level level) int {
	return match level {
		Low => 1
		High => 2
	}
}

func missing(level level) int {
	return match level {
		HERE
	}
}
`
	const packageHidden = `package main

import "example.com/m/shapes"

func area(shapes []shapes.Shape) float64 {
	return match shapes[0] {
		Circle(r) => r
		_ => 0
	}
}
`
	s, served := startGotySession(t, map[string]string{
		"go.mod":                enumFiles["go.mod"],
		"shapes/shapes.gty":     enumLib,
		"other/shapes/other.go": "package shapes\n\nfunc Other() int { return 1 }\n",
		"main.gty": `package main

import "example.com/m/shapes"

var shape shapes.Shape

func main() { println(name(level.Low), missing(level.Low), area(nil), other, size(), match shape { shapes.Circle(r) => r, shapes.Empty => 1, _ => 0 }) }
`,
		"own.gty": ownHidden,
		"pkg.gty": packageHidden,
		"other.gty": `package main

import "example.com/m/other/shapes"

var other = shapes.Other()

func size() float64 {
	return match shape {
		Circle(r) => r
	}
}
`,
	})
	const write, add = "Write the enum before its variants", "Add the missing cases"
	fix := func(name, mark, title, code, message string) json.RawMessage {
		diag := map[string]any{"range": textRange{s.at(name, mark), s.at(name, mark)}, "code": code, "source": "compiler", "message": message}
		return s.actions(name, mark, mark, diag)[title]
	}

	s.open("own.gty")
	s.edit("own.gty", "HERE", "0 => 0")
	const needs = "own.gty:7:Low: Low needs its enum: level.Low, but another level hides it here: rename that one"
	s.wait("own.gty", needs, strings.NewReplacer("7", "8", "Low", "High").Replace(needs),
		"own.gty:13:match level: match is not exhaustive: missing level.High")
	if action := fix("own.gty", "|Low =>", write, "InvalidPattern", "Low needs its enum: level.Low, but another level hides it here"); action != nil {
		t.Errorf("an action writes the name of a variable: %s", action)
	}
	if action := fix("own.gty", "|match level {\n\t\t0", add, "NonExhaustiveMatch", "match is not exhaustive"); action != nil {
		t.Errorf("an action writes the name of a variable: %s", action)
	}
	s.edit("own.gty", "0 => 0", "")
	if got, _ := s.items("own.gty", "{\n\t\t|\n"); len(got) > 0 {
		t.Errorf("completions with the name of a variable: %q", got)
	}
	s.wait("own.gty", needs, strings.NewReplacer("7", "8", "Low", "High").Replace(needs),
		"own.gty:13:match level: match is not exhaustive: missing level.Low, level.High") // and level is not unused

	s.open("pkg.gty")
	s.wait("pkg.gty", "pkg.gty:7:Circle: Circle needs its enum: shapes.Shape.Circle, but another shapes hides it here: rename that one")
	if action := fix("pkg.gty", "|Circle(r)", write, "InvalidPattern", "Circle needs its enum: shapes.Shape.Circle"); action != nil {
		t.Errorf("an action writes the name of a variable: %s", action)
	}

	s.open("main.gty")
	s.wait("main.gty", "main.gty:7:Circle: Circle needs its enum: shapes.Shape.Circle", "main.gty:7:Empty: Empty needs its enum: shapes.Shape.Empty")
	s.apply(fix("main.gty", "shapes.|Circle(r)", write, "InvalidPattern", "Circle needs its enum: shapes.Shape.Circle"))
	if want := "shapes.Shape.Circle(r) => r, shapes.Shape.Empty => 1"; !strings.Contains(s.texts["main.gty"], want) {
		t.Errorf("main.gty is now\n%s", s.texts["main.gty"])
	}

	s.open("other.gty")
	s.wait("other.gty",
		`other.gty:8:match shape: match is not exhaustive: missing "example.com/m/shapes".Shape.Rect, "example.com/m/shapes".Shape.Empty`,
		"other.gty:9:Circle: Circle needs its enum: shapes.Shape.Circle")
	s.apply(fix("other.gty", "|match shape", add, "NonExhaustiveMatch", "match is not exhaustive"))
	s.apply(fix("other.gty", "|Circle(r)", write, "InvalidPattern", "Circle needs its enum: shapes.Shape.Circle"))
	s.wait("other.gty")
	if want := `package main

import (
	"example.com/m/other/shapes"
	shapes2 "example.com/m/shapes"
)

var other = shapes.Other()

func size() float64 {
	return match shape {
		shapes2.Shape.Circle(r) => r
		shapes2.Shape.Rect(_, _) => panic("unimplemented"),
		shapes2.Shape.Empty => panic("unimplemented"),
	}
}
`; s.texts["other.gty"] != want {
		t.Errorf("other.gty is now\n%s", s.texts["other.gty"])
	}
	s.stop(served)
}

// TestGoplsGenericEnumNames checks that the editor knows each use of a generic enum, also
// those that do not say its type arguments.
func TestGoplsGenericEnumNames(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": enumFiles["go.mod"],
		"lib/lib.gty": `package lib

enum Option[T any] { Some(v T), None }

func get(o Option[int]) int { return match o { Option.Some(v) => v, Option.None => 0 } }

var zero = get(Option.None) + get(Option.Some(1)) + get(Option[int].None)
`,
		"x.gty": `package main

import "example.com/m/lib"

type List[T any] = lib.Option[[]T]

func take(o lib.Option[int], l List[string]) bool { return o is lib.Option.None || l is List.None || l is List.Some(_) }

func main() { println(take(lib.Option.None, List.None), take(lib.Option.Some(1), List.Some(nil))) }
`,
	})
	s.open("lib/lib.gty")
	s.open("x.gty")
	s.wait("x.gty")
	want := []string{
		"lib/lib.gty:3:Option=Maybe", "lib/lib.gty:5:Option=Maybe", "lib/lib.gty:5:Option=Maybe", "lib/lib.gty:5:Option=Maybe",
		"lib/lib.gty:7:Option=Maybe", "lib/lib.gty:7:Option=Maybe", "lib/lib.gty:7:Option=Maybe",
		"x.gty:5:Option=Maybe", "x.gty:7:Option=Maybe", "x.gty:7:Option=Maybe", "x.gty:9:Option=Maybe", "x.gty:9:Option=Maybe",
	}
	for _, at := range [][2]string{{"lib/lib.gty", "enum Opt|ion"}, {"x.gty", "take(lib.Opt|ion.None"}} {
		if got := s.rename(at[0], at[1], "Maybe"); !slices.Equal(got, want) {
			t.Errorf("rename at %s: %q", at[1], got)
		}
	}
	if got, want := s.rename("x.gty", "type Li|st", "Rows"), []string{"x.gty:5:List=Rows", "x.gty:7:List=Rows", "x.gty:7:List=Rows", "x.gty:7:List=Rows", "x.gty:9:List=Rows", "x.gty:9:List=Rows"}; !slices.Equal(got, want) {
		t.Errorf("rename of the alias: %q", got)
	}
	if got := s.hover("x.gty", "println(take(lib.Opt|ion"); !strings.Contains(got, "enum Option[T any]") {
		t.Errorf("hover: %q", got)
	}
	s.stop(served)
}

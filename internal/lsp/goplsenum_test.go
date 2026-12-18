package lsp

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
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
		Circle(r) => 3 * r * r
		Rect(w, h) if w == h => w * w
		Rect(w, h) => w * h
		Empty => 0
	}
}

func Name(l Level) string {
	return match l {
		Debug => "debug"
		Info, Warn => fmt.Sprint(l)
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
	"go.mod":             "module example.com/m\n\ngo 1.27\n",
	"shapes/shapes.goty": enumLib,
	"use.goty":           enumUse,
	"old.go":             enumGo,
}

// TestGoplsEnum checks what an editor gets for enums, in the file that declares
// them and in others.
func TestGoplsEnum(t *testing.T) {
	s, served := startGotySession(t, maps.Clone(enumFiles))
	lib, use, old := "shapes/shapes.goty", "use.goty", "old.go"
	s.open(use)
	s.open(lib)
	s.open(old)
	s.wait(use)
	s.wait(lib)

	level := []string{"shapes/shapes.goty:32:Level", "shapes/shapes.goty:7:Level", "use.goty:10:Level"}
	warn := []string{"old.go:5:LevelWarn", "shapes/shapes.goty:11:Warn", "shapes/shapes.goty:35:Warn", "use.goty:10:Warn"}
	circle := []string{"old.go:5:ShapeCircle", "shapes/shapes.goty:17:Circle", "shapes/shapes.goty:25:Circle", "use.goty:11:Circle"}
	field := []string{"old.go:5:R", "shapes/shapes.goty:17:r"}
	area := []string{"old.go:7:Area", "shapes/shapes.goty:23:Area", "use.goty:12:Area"}
	const enumLevel = "```goty\nenum Level {\n\tDebug // nothing\n\t// Info is normal.\n\tInfo\n\tWarn\n}\n```\n\n---\n\nA Level says how bad something is."
	const enumShape = "```goty\nenum Shape {\n\t// Circle has a radius.\n\tCircle(r float64)\n\tRect(w, h float64)\n\tEmpty\n}\n```\n\n---\n\nA Shape is a figure.\n\n\n```go\nfunc (Shape) Area() float64\n```"
	for _, c := range []struct {
		name, mark string
		hover      string // the beginning
		def        string
		refs       []string
	}{
		{lib, "enum Le|vel", enumLevel, "shapes/shapes.goty:7:Level", level},
		{use, "shapes.Le|vel", enumLevel, "shapes/shapes.goty:7:Level", level},
		{lib, "\tWa|rn\n}", "```goty\nLevel.Warn = 2\n```", "shapes/shapes.goty:11:Warn", warn},
		{lib, "Info, |Warn =>", "```goty\nLevel.Warn = 2\n```", "shapes/shapes.goty:11:Warn", warn},
		{use, "Level.Warn|", "```goty\nshapes.Level.Warn = 2\n```", "shapes/shapes.goty:11:Warn", warn},
		{old, "Level|Warn", "```go\nconst shapes.LevelWarn shapes.Level = 2\n```", "shapes/shapes.goty:11:Warn", warn},
		{lib, "enum Sh|ape", enumShape, "shapes/shapes.goty:15:Shape", nil},
		{lib, "\t|Circle(r float64)", "```goty\nShape.Circle(r float64)\n```\n\n---\n\nCircle has a radius.\n\n---", "shapes/shapes.goty:17:Circle", circle},
		{lib, "\tCir|cle(r) =>", "```goty\nShape.Circle(r float64)\n```\n\n---\n\nCircle has a radius.\n\n---", "shapes/shapes.goty:17:Circle", circle},
		{use, "Shape.Cir|cle", "```goty\nshapes.Shape.Circle(r float64)\n```\n\n---\n\nCircle has a radius.\n\n---", "shapes/shapes.goty:17:Circle", circle},
		{lib, "Circle(|r float64)", "```go\nfield R float64", "shapes/shapes.goty:17:r", field},
		{lib, "Circle(r| float64)", "```go\nfield R float64", "shapes/shapes.goty:17:r", field},
		{lib, "Circle(|r) =>", "```go\nvar r float64\n```", "shapes/shapes.goty:25:r", []string{"shapes/shapes.goty:25:r", "shapes/shapes.goty:25:r", "shapes/shapes.goty:25:r"}},
		{lib, "Ar|ea() float64 {", "```go\nfunc (Shape) Area() float64\n```", "shapes/shapes.goty:23:Area", area},
		{use, "s.Ar|ea", "```go\nfunc (shapes.Shape) Area() float64\n```", "shapes/shapes.goty:23:Area", area},
		{old, "s.Ar|ea", "```go\nfunc (shapes.Shape) Area() float64\n```", "shapes/shapes.goty:23:Area", area},
		{old, "shapes.Sha|pe)", "```go\ntype Shape interface {\n\tisShape()\n}\n```", "shapes/shapes.goty:15:Shape", nil},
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
			"shapes/shapes.goty:32:Level=Grade", "shapes/shapes.goty:6:Level=Grade", "shapes/shapes.goty:7:Level=Grade", "use.goty:10:Level=Grade",
		}},
		{old, "shapes.Sha|pe)", "Figure", []string{
			"old.go:5:ShapeCircle=FigureCircle", "old.go:7:Shape=Figure",
			"shapes/shapes.goty:14:Shape=Figure", "shapes/shapes.goty:15:Shape=Figure", "shapes/shapes.goty:23:Shape=Figure",
			"use.goty:11:Shape=Figure", "use.goty:11:Shape=Figure", "use.goty:12:Shape=Figure",
		}},
		{lib, "\tWa|rn\n}", "Bad", []string{"old.go:5:LevelWarn=LevelBad", "shapes/shapes.goty:11:Warn=Bad", "shapes/shapes.goty:35:Warn=Bad", "use.goty:10:Warn=Bad"}},
		{use, "Shape.Cir|cle", "Disk", []string{"old.go:5:ShapeCircle=ShapeDisk", "shapes/shapes.goty:17:Circle=Disk", "shapes/shapes.goty:25:Circle=Disk", "use.goty:11:Circle=Disk"}},
		{old, "Level|Warn", "LevelBad", []string{"old.go:5:LevelWarn=LevelBad", "shapes/shapes.goty:11:Warn=Bad", "shapes/shapes.goty:35:Warn=Bad", "use.goty:10:Warn=Bad"}},
		{lib, "Circle(|r float64)", "radius", []string{"old.go:5:R=Radius", "shapes/shapes.goty:17:r=radius"}},
		{lib, "Ar|ea() float64 {", "Size", []string{"old.go:7:Area=Size", "shapes/shapes.goty:23:Area=Size", "use.goty:12:Area=Size"}},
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
		"\tDebug \"\" 22 shapes/shapes.goty:8:Debug", "\tInfo \"\" 22 shapes/shapes.goty:10:Info", "\tWarn \"\" 22 shapes/shapes.goty:11:Warn",
		`Shape "enum" 10 15-20`,
		"\tCircle \"(r float64)\" 22 shapes/shapes.goty:17:Circle", "\tRect \"(w, h float64)\" 22 shapes/shapes.goty:18:Rect", "\tEmpty \"\" 22 shapes/shapes.goty:19:Empty",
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
		"25": {"25:Circle:type", "25:r:variable", "25:3:number", "25:*:operator", "25:r:variable", "25:*:operator", "25:r:variable"},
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
	for _, i := range list.Items {
		all = append(all, i.Label)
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
		"go.mod":             enumFiles["go.mod"],
		"shapes/shapes.goty": enumLib,
		"use.goty":           enumUse,
		"option.goty": `package main

enum Option[T any] {
	// Some has a value.
	Some(value T)
	None
}

type Figure = Option[int]

func get(o Option[int]) int {
	return match o {
		Some(n) => n
		None => 0
	}
}

var one = Option[int].None
`,
		"old.go": "package main\n\nfunc old() {\n\t\n}\n",
	})
	lib, use, option := "shapes/shapes.goty", "use.goty", "option.goty"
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
	signature := func(mark string) string {
		t.Helper()
		var res struct {
			Signatures []struct {
				Label      string `json:"label"`
				Parameters []struct {
					Label string `json:"label"`
				} `json:"parameters"`
			} `json:"signatures"`
			Active int `json:"activeParameter"`
		}
		json.Unmarshal(s.call("textDocument/signatureHelp", s.params(use, mark)), &res)
		if len(res.Signatures) == 0 {
			return ""
		}
		sig := res.Signatures[0]
		return sig.Label + ": " + sig.Parameters[res.Active].Label
	}
	s.edit(use, "Circle(2)", "Rect(2, )")
	for mark, want := range map[string]string{
		"Rect(|2, )":            "Rect(w float64, h float64): w float64",
		"Rect(2, |)":            "Rect(w float64, h float64): h float64",
		"shapes.Name(|l)":       "Name(l shapes.Level) string: l shapes.Level",
		"shapes.Shape.Re|ct(2,": "",
	} {
		if got := signature(mark); got != want {
			t.Errorf("signature at %s: %q, want %q", mark, got, want)
		}
	}
	s.edit(use, "Rect(2, )", "Circle(2)")

	// In the patterns of a match.
	check(lib, "\t\tEm|pty => 0", "Empty: Empty")
	s.edit(lib, "\t\tEmpty => 0\n", "\t\t\n")
	check(lib, "=> w * h\n\t\t|\n", "Empty: Empty")
	check(lib, "=> w * |h")
	check(lib, "Rect(w, |h) => ")
	check(lib, "if w == |h")
	s.edit(lib, "=> w * h\n\t\t\n", "=> w * h\n\t\tE\n")
	check(lib, "=> w * h\n\t\tE|\n", "Empty: Empty")
	s.edit(lib, "=> w * h\n\t\tE\n", "=> w * h\n\t\tShape.\n")
	check(lib, "=> w * h\n\t\tShape.|\n", "Empty: Empty")
	s.edit(lib, "=> w * h\n\t\tShape.\n", "=> w * h\n\t\tEmpty => 0\n")
	s.wait(lib)
	s.edit(lib, "\t\tDebug => \"debug\"\n\t\tInfo, Warn => fmt.Sprint(l)\n", "\t\t\n")
	check(lib, "match l {\n\t\t|\n", level...)
	s.edit(lib, "match l {\n\t\t\n", "match l {\n\t\tDebug, \n")
	check(lib, "match l {\n\t\tDebug, |\n", level[1:]...)

	// A generic one, and an alias.
	s.edit(option, "var one = Option[int].None", "var one = Option[int].")
	check(option, "var one = Option[int].|", "Some: Some($1)", "None: None")
	s.edit(option, "var one = Option[int].", "var one = Figure.")
	check(option, "var one = Figure.|", "Some: Some($1)", "None: None")
	s.edit(option, "var one = Figure.", "var one Option[int] = Option.")
	check(option, "var one Option[int] = Option.|", "Some: Some($1)", "None: None")
	s.edit(option, "\t\tSome(n) => n\n", "\t\t\n")
	check(option, "match o {\n\t\t|\n", "Some: Some(${1:value})")

	s.edit("old.go", "\t\n", "\tshapeA\n")
	check("old.go", "\tshapeA|\n")
	s.stop(served)
}

// TestGoplsEnumActions checks the code action that adds the missing arms to a
// match.
func TestGoplsEnumActions(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod":             enumFiles["go.mod"],
		"shapes/shapes.goty": enumLib,
		"x.goty": `package main

import "example.com/m/shapes"

func main() {
	var s shapes.Shape = shapes.Shape.Empty
	match s {
		Empty => {}
	}
	println(size(s), code(shapes.Level.Debug), yes(true), big(3))
}

func size(s shapes.Shape) float64 {
	return match s {
		Circle(r) if r > 1 => r
		Empty => 0 // nothing
	}
}

func code(l shapes.Level) int { return match l { Info => 1 } }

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
	name := "x.goty"
	s.open(name)
	s.wait(name,
		"x.goty:7:match s: match is not exhaustive: missing Circle, Rect",
		"x.goty:14:match s: match is not exhaustive: missing Circle (without a guard), Rect",
		"x.goty:20:match l: match is not exhaustive: missing Debug, Warn",
		"x.goty:23:match b: match is not exhaustive: missing false",
		"x.goty:28:match n: match is not exhaustive: missing _")
	const title = "Add the missing cases"
	if actions := s.actions(name, "return s|\n", "return s|\n"); actions[title] != nil {
		t.Errorf("there are cases to add: %s", actions[title])
	}
	if actions := s.actions(name, "Empty => |0", "Empty => |0"); actions[title] != nil {
		t.Errorf("there are cases to add: %s", actions[title])
	}
	for _, mark := range []string{"|match s {\n\t\tEmpty", "return ma|tch s", "match |l", "match b| {", "|match n"} {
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
		Empty => {}
		Circle(_) => {},
		Rect(_, _) => {},
	}
	println(size(s), code(shapes.Level.Debug), yes(true), big(3))
}

func size(s shapes.Shape) float64 {
	return match s {
		Circle(r) if r > 1 => r
		Empty => 0 // nothing
		Circle(_) => panic("unimplemented"),
		Rect(_, _) => panic("unimplemented"),
	}
}

func code(l shapes.Level) int { return match l { Info => 1, Debug => panic("unimplemented"), Warn => panic("unimplemented") } }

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

// TestGoplsEnumChanges checks that the files that use an enum follow the changes
// in the one that declares it, even if they have no other syntax of goty.
func TestGoplsEnumChanges(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": enumFiles["go.mod"],
		"level.goty": `package main

enum Level {
	Debug
	Info
}
`,
		"main.goty": `package main

func main() {
	println(Level.Info, Grade.Debug)
}
`,
		"plain.goty": "package main\n\nfunc plain() int { return 1 }\n",
		"alias.go":   "package main\n\ntype Grade = Level\n\nvar all = []Level{LevelDebug, LevelInfo}\n",
	})
	s.open("level.goty")
	s.open("main.goty")
	s.wait("main.goty")
	s.waitHover("main.goty", "Level.In|fo", "Level.Info = 1")
	s.waitHover("main.goty", "Grade.De|bug", "Level.Debug = 0")

	// A variant with another name, and back.
	s.edit("level.goty", "Info", "Note")
	s.wait("main.goty", "main.goty:4:Info: enum Level has no variant Info")
	s.edit("level.goty", "Note", "Trace\n\tInfo")
	s.wait("main.goty")
	s.waitHover("main.goty", "Level.In|fo", "Level.Info = 2")

	// While somebody writes the enum, some variants are not there.
	s.edit("level.goty", "Trace\n", "Trace(\n")
	s.wait("main.goty", "main.goty:4:Info: enum Level has no variant Info")
	s.edit("level.goty", "Trace(\n", "Trace\n")
	s.wait("main.goty")

	// The enum becomes another type, and an enum again.
	s.edit("level.goty", "enum Level {\n\tDebug\n\tTrace\n\tInfo\n}\n", "type Level struct{ Info int }\n\nconst LevelDebug, LevelInfo = 0, 0\n")
	s.wait("main.goty", "main.goty:4:Level: operand for field selector Info must be value of type Level", "main.goty:4:Debug: Grade.Debug undefined (type Grade has no field or method Debug)")
	s.edit("level.goty", "type Level struct{ Info int }\n\nconst LevelDebug, LevelInfo = 0, 0\n", "enum Level { Debug, Info(text string) }\n")
	s.wait("main.goty", "main.goty:4:Level.Info: Level.Info needs its data: Level.Info(text)")
	s.edit("main.goty", "Level.Info,", "Level.Info(\"x\"),")
	s.wait("main.goty")
	s.waitHover("main.goty", "Level.In|fo", "Level.Info(text string)")

	// The alias is in a .go file that somebody edits.
	s.open("alias.go")
	s.edit("alias.go", "type Grade = Level", "type Step = Level")
	s.wait("main.goty", "main.goty:4:Grade: undefined: Grade")
	s.edit("main.goty", "Grade.Debug", "Step.Debug")
	s.wait("main.goty")
	s.waitHover("main.goty", "Step.De|bug", "Level.Debug")

	// The file with the enum goes away.
	s.notify("textDocument/didClose", map[string]any{"textDocument": map[string]any{"uri": s.uri("level.goty")}})
	if err := os.Remove(filepath.Join(s.dir, "level.goty")); err != nil {
		t.Fatal(err)
	}
	s.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": s.uri("level.goty"), "type": 3}}})
	s.wait("main.goty", "main.goty:4:Level: undefined: Level")
	s.stop(served)
}

package lsp

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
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

func TestZZ(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod":             "module example.com/m\n\ngo 1.27\n",
		"shapes/shapes.goty": enumLib,
		"use.goty":           enumUse,
		"old.go":             "package main\n\nimport \"example.com/m/shapes\"\n\nvar lvl, c = shapes.LevelWarn, shapes.ShapeCircle{R: 1}\n",
	})
	lib, use := "shapes/shapes.goty", "use.goty"
	s.wait(lib)
	s.open(use)
	s.open(lib)
	s.wait(use)
	for _, m := range [][2]string{
		{lib, "enum Le|vel"}, {lib, "\tDe|bug //"}, {lib, "\tWa|rn\n}"}, {lib, "enum Sh|ape"}, {lib, "\tCir|cle(r float64)"}, {lib, "Circle(|r float64)"},
		{lib, "\tCir|cle(r) =>"}, {lib, "Circle(|r) =>"}, {lib, "=> 3 * |r"}, {lib, "\tEm|pty =>"}, {lib, "\tDeb|ug =>"}, {lib, "match| l"}, {lib, "match |l"}, {lib, "Ar|ea() float64 {"},
		{use, "Level.Wa|rn"}, {use, "shapes.Le|vel"}, {use, "Shape.Cir|cle"}, {use, "= shapes.Sh|ape.Circle"}, {use, "Shape.Em|pty"}, {use, "s.Ar|ea"},
	} {
		fmt.Printf("== %s\n", m[1])
		fmt.Printf("hover: %q\n", s.hover(m[0], m[1]))
		if testing.Verbose() { continue }
		fmt.Printf("def: %q\n", s.places("textDocument/definition", s.params(m[0], m[1])))
		params := s.params(m[0], m[1])
		params["context"] = map[string]any{"includeDeclaration": true}
		fmt.Printf("refs: %q\n", s.places("textDocument/references", params))
		fmt.Printf("rename: %q\n", s.rename(m[0], m[1], "New"))
	}
	s.open("old.go")
	fmt.Printf("old %q\n", s.hover("old.go", "shapes.Shape|Circle"))
	s.edit("old.go", "{R: 1}\n", "{R: 1}\nvar x shapes.Shape\nvar y = x.Area()\n")
	fmt.Printf("old %q\n", s.hover("old.go", "shapes.Sh|ape\n"))
	fmt.Printf("old %q\n", s.hover("old.go", "x.Ar|ea"))
	doc := map[string]any{"uri": s.uri(lib)}
	tokens := s.tokens(lib, doc)
	for i := range 40 {
		fmt.Printf("%d %q\n", i, tokens[fmt.Sprint(i)])
	}
	for _, m := range []string{"textDocument/documentSymbol", "textDocument/foldingRange", "textDocument/documentHighlight", "textDocument/inlayHint"} {
		params := map[string]any{"textDocument": doc, "position": s.at(lib, "\tCir|cle(r) =>"), "range": textRange{position{0, 0}, position{40, 0}}}
		var out any
		json.Unmarshal(s.call(m, params), &out)
		data, _ := json.Marshal(out)
		fmt.Printf("%s: %.1500s\n", m, data)
	}
	_ = strings.Join
	s.stop(served)
}

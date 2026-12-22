package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestGoplsHiddenNames checks that the names that the variants of enums have in Go are only
// for .go files: in goty they do not exist, whatever the package declares with them.
func TestGoplsHiddenNames(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"level.gty": `package main

enum Level { Debug, Info }

enum Shape { Circle(r float64, R int), Empty }

func (s Shape) Size() int { return 1 }

type LevelDebug struct{ a int }
`,
		"use.gty": `package main

import "example.com/m/shapes"

func see(l Level, s Shape) {
	_ = Level.Info
	switch l {
	}
	println(shapes.Mode.On, s.Size())
}

func local() {
	LevelInfo := 1
	_ = LevelInfo
}
`,
		"plain.gty": "package main\n\nvar plain = 1\n",
		"main.go":   "package main\n\nfunc main() {\n\tprintln(LevelDebug_, LevelInfo, LevelDebug{1}.a, ShapeCircle{R_: 1, R: 2}.R_)\n}\n",
		"shapes/shapes.gty": `package shapes

enum Mode { On, Off }

const Max = 1
`,
	})
	for _, name := range []string{"use.gty", "level.gty", "plain.gty", "main.go"} {
		s.open(name)
	}
	s.wait("use.gty")
	s.wait("level.gty")

	check := func(name, mark string, want, not []string) {
		t.Helper()
		_, all := s.items(name, mark)
		for _, label := range want {
			if !slices.Contains(all, label) {
				t.Errorf("no %s in the completions at %s: %q", label, mark, all)
			}
		}
		for _, label := range not {
			if slices.Contains(all, label) {
				t.Errorf("%s in the completions at %s", label, mark)
			}
		}
	}
	inGo := []string{"LevelDebug_", "LevelInfo"}
	check("use.gty", "_ = Lev|el.Info", []string{"Level", "LevelDebug"}, inGo)
	check("use.gty", "println(sha|pes", []string{"shapes"}, []string{"shapes.ModeOn"})
	check("use.gty", "shapes.Mo|de", []string{"Mode"}, []string{"ModeOn", "ModeOff"})
	check("use.gty", "s.Si|ze()", []string{"Size"}, []string{"isShape"})
	check("use.gty", "_ = LevelI|nfo", []string{"LevelInfo"}, nil)
	s.edit("plain.gty", "= 1", "= Lev")
	check("plain.gty", "= Lev|", []string{"Level", "LevelDebug"}, inGo)
	s.edit("plain.gty", "= Lev", "= shapes.")
	check("plain.gty", "= shapes.|", []string{"Mode", "Max"}, []string{"ModeOn", "ModeOff"})
	s.edit("plain.gty", "= shapes.", "= 1")
	s.edit("main.go", "println(", "println(Lev, ")
	check("main.go", "println(Lev|", append(inGo, "Level", "LevelDebug"), nil)
	s.edit("main.go", "println(Lev, ", "println(")

	// New names do not have the ending that the old ones needed.
	for _, c := range []struct {
		name, mark, to string
		want           []string
	}{
		{"level.gty", "{ De|bug", "Trace", []string{"level.gty:3:Debug=Trace", "main.go:4:LevelDebug_=LevelTrace"}},
		{"main.go", "LevelDeb|ug_", "LevelTrace", []string{"level.gty:3:Debug=Trace", "main.go:4:LevelDebug_=LevelTrace"}},
		{"level.gty", "Circle(|r ", "radius", []string{"level.gty:5:r=radius", "main.go:4:R_=Radius", "main.go:4:R_=Radius"}},
		{"level.gty", "enum Le|vel", "Grade", []string{
			"level.gty:3:Level=Grade", "main.go:4:LevelDebug_=GradeDebug", "main.go:4:LevelInfo=GradeInfo", "use.gty:5:Level=Grade", "use.gty:6:Level=Grade",
		}},
		{"level.gty", "type Level|Debug", "Other", []string{"level.gty:9:LevelDebug=Other", "main.go:4:LevelDebug=Other"}},
	} {
		if got := s.rename(c.name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s in %s: %q", c.mark, c.name, got)
		}
	}
	if got := s.places("textDocument/definition", s.params("main.go", "LevelDeb|ug_")); !slices.Equal(got, []string{"level.gty:3:Debug"}) {
		t.Errorf("definition of LevelDebug_: %q", got)
	}

	// So do the symbols of the workspace, and what is said of a variant.
	for query, want := range map[string][]string{
		"LevelDebug":  {"Level.Debug", "LevelDebug", "LevelDebug.a"},
		"ShapeCircle": {"Shape.Circle", "Shape.Circle.R", "Shape.Circle.r"},
		"ModeOn":      {"Mode.On"},
	} {
		var symbols []struct {
			Name          string `json:"name"`
			ContainerName string `json:"containerName"`
		}
		if err := json.Unmarshal(s.call("workspace/symbol", map[string]any{"query": query}), &symbols); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, symbol := range symbols {
			if strings.HasPrefix(symbol.ContainerName, "example.com/m") {
				got = append(got, symbol.Name)
			}
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("symbols for %s: %q, want %q", query, got, want)
		}
	}
	if got := s.hover("use.gty", "_ = Level.In|fo"); !strings.Contains(got, "[`main.Level.Info` on pkg.go.dev](https://pkg.go.dev/example.com/m#LevelInfo)") {
		t.Errorf("hover of a variant: %q", got)
	}

	// The changes of gopls have the names of goty.
	s.apply(s.actions("use.gty", "swi|tch", "swi|tch")["Add cases for Level"])
	if text := s.texts["use.gty"]; !strings.Contains(text, "\tcase Level.Debug:\n\tcase Level.Info:\n") {
		t.Errorf("after adding the cases:\n%s", text)
	}

	// Something else takes the name of a variant, and leaves it.
	s.edit("main.go", "println(", "println(ShapeE, ")
	waitFor := func(want ...string) {
		t.Helper()
		var all []string
		for range 100 {
			if _, all = s.items("main.go", "println(ShapeE|"); slices.Equal(all, want) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Errorf("completions of ShapeE: %q, want %q", all, want)
	}
	waitFor("ShapeEmpty")
	for _, name := range []string{"plain.gty", "main.go"} {
		old := s.texts[name]
		s.edit(name, old, old+"\ntype ShapeEmpty int\n\nvar empty ShapeEmpty = 1\n")
		waitFor("ShapeEmpty", "ShapeEmpty_")
		if got := s.hover(name, "var emp|ty"); !strings.Contains(got, "var empty ShapeEmpty") {
			t.Errorf("hover in %s: %q", name, got)
		}
		s.edit(name, s.texts[name], old)
		waitFor("ShapeEmpty")
	}
	s.stop(served)
}

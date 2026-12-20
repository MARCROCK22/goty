package lsp

import (
	"strings"
	"testing"
)

// TestNamesInSource checks which names of some code in Go are those of variants, and which
// ones are of something else in the source.
func TestNamesInSource(t *testing.T) {
	names := goNames{
		own: map[string]goName{
			"LevelInfo": {"Level.Info", false}, "LevelDebug_": {"Level.Debug", false}, "ShapeCircle": {"Shape.Circle", true},
		},
		others: map[string]map[string]goName{"shapes": {"ModeOn": {"Mode.On", false}, "BoxFull": {"Box.Full", true}}},
	}
	for _, test := range []struct {
		hidden    string // what the source calls something else there
		code      string
		want      string // "" if it is code
		hasNoName bool
	}{
		{"", "\tcase LevelInfo, LevelDebug_:\n", "\tcase Level.Info, Level.Debug:\n", false},
		{"", "x := f(LevelInfo, 1)\nreturn x == LevelInfo", "x := f(Level.Info, 1)\nreturn x == Level.Info", false},
		{"", "map[Level]int{LevelInfo: 1, LevelDebug_: 2}", "map[Level]int{Level.Info: 1, Level.Debug: 2}", false},
		{"", "shapes.ModeOn + c.ModeOn + c.shapes.ModeOn + c.LevelInfo", "shapes.Mode.On + c.ModeOn + c.shapes.ModeOn + c.LevelInfo", false},
		{"", "f(\"LevelInfo\", `LevelInfo`) // LevelInfo", "", false},
		{"", "LevelInfos + aLevelInfo + LevelInfo_", "", false},
		{"", "LevelInfo * 2", "Level.Info * 2", false},
		{"", "a[LevelInfo]", "a[Level.Info]", false},

		{"", "LevelInfo := n + 1\nreturn LevelInfo * 2", "", false},
		{"", "LevelInfo, err := f()\nreturn LevelInfo", "", false},
		{"", "err, LevelInfo := f()\nreturn LevelInfo", "", false},
		{"", "var LevelInfo int\nf(LevelInfo)", "", false},
		{"", "func newFunction(LevelInfo int) int {\n\treturn LevelInfo * 2\n}", "", false},
		{"", "func newFunction(a, LevelInfo *T, b int) int {\n\treturn LevelInfo.x\n}", "", false},
		{"", "func newFunction(LevelInfo []int) int {\n\treturn LevelInfo[0]\n}", "", false},
		{"LevelInfo", "LevelInfo * 2 + LevelDebug_", "LevelInfo * 2 + Level.Debug", false},
		{"LevelInfo", "map[Level]int{LevelInfo: 1}", "map[Level]int{Level.Info: 1}", false},

		{"", "Shape(ShapeCircle{R: 1})", "Shape(Shape.Circle{R: 1})", true},
		{"", "x.(shapes.BoxFull[int])", "x.(shapes.Box.Full[int])", true},
		{"ShapeCircle", "ShapeCircle(1)", "", false},
	} {
		want := test.want
		if want == "" {
			want = test.code
		}
		got, ok := names.inSource(test.code, func(name string) bool { return name == test.hidden })
		if got != want || ok == test.hasNoName {
			t.Errorf("%s\nis, if something else is called %q,\n%s\nwith all the names: %t; want\n%s", test.code, test.hidden, got, ok, want)
		}
	}
}

// TestGoplsHiddenNamesInEdits checks that the changes of gopls do not touch what the user
// calls as the translation calls a variant.
func TestGoplsHiddenNamesInEdits(t *testing.T) {
	const text = `package main

enum Level { Debug, Info }

type Config struct {
	LevelInfo  string
	LevelDebug int
}

func show(l Level, text any) { println(l, text) }

func local(n int) int {
	LevelInfo := n + 1
	println("LevelInfo")
	return LevelInfo * 2
}

func main() {
	show(Level.Info, Config{})
	local(1)
}
`
	s, served := startGotySession(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n", "main.gty": text})
	s.open("main.gty")
	s.wait("main.gty")
	for _, test := range []struct {
		from, to, action string
		want             []string
	}{
		{"Config{|}", "Config{|}", "Fill Config", []string{"LevelInfo:  \"\",\n", "LevelDebug: 0,\n", "show(Level.Info,"}},
		{
			"|println(\"LevelInfo\")", "return LevelInfo * 2|", "Extract function",
			[]string{"newFunction(LevelInfo)", "(LevelInfo int) int {\n\tprintln(\"LevelInfo\")\n\treturn LevelInfo * 2\n"},
		},
		{"return |LevelInfo * 2", "return LevelInfo * 2|", "Extract variable", []string{":= LevelInfo * 2\n"}},
		{"lo|cal(1)", "lo|cal(1)", "Inline call to local", []string{"LevelInfo := 1 + 1", "println(\"LevelInfo\")", "LevelInfo * 2"}},
	} {
		action := s.actions("main.gty", test.from, test.to)[test.action]
		if action == nil {
			t.Errorf("there is no action %s", test.action)
			continue
		}
		s.apply(action)
		got := s.texts["main.gty"]
		for _, want := range test.want {
			if !strings.Contains(got, want) {
				t.Errorf("there is no %q after %s:\n%s", want, test.action, got)
			}
		}
		s.edit("main.gty", got, text)
		s.wait("main.gty")
	}
	s.stop(served)
}

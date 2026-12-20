package lsp

import (
	"slices"
	"strings"
	"testing"
)

// TestGoplsMatchBlocks checks what an editor gets in the blocks of the arms of a
// match that has a value.
func TestGoplsMatchBlocks(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": enumFiles["go.mod"],
		"main.gty": `package main

import (
	"fmt"
	"strings"
)

enum Shape {
	Circle(r float64)
	Empty
}

func get(name string) (int, error) { return len(name), nil }

func area(value Shape, b *strings.Builder) (string, error) {
	var xd float64 = match value {
		Shape.Circle(r float64) => r,
		Shape.Empty => {
			return 1
		},
	}
	text := match value {
		Shape.Circle(r) => {
			b.WriteString("circle")
			count := get("a")?
			if r > 1 {
				return strings.Repeat("a", count)
			}
			return b.String()
		}
		Shape.Empty => ""
	}
	return fmt.Sprint(xd, text), nil
}

func main() { fmt.Println(area(Shape.Empty, new(strings.Builder))) }
`,
	})
	const main = "main.gty"
	s.open(main)
	s.wait(main)

	for mark, want := range map[string]string{
		"if |r > 1":             "var r float64",
		"Repeat(\"a\", co|unt)": "var count int",
		"return b.Str|ing()":    "func (b *strings.Builder) String() string",
		"te|xt := match":        "var text string",
	} {
		if got := s.hover(main, mark); !strings.Contains(got, want) {
			t.Errorf("hover at %s: %q, want %q", mark, got, want)
		}
	}
	if got := s.places("textDocument/definition", s.params(main, "Repeat(\"a\", co|unt)")); !slices.Equal(got, []string{"main.gty:25:count"}) {
		t.Errorf("definition of count: %q", got)
	}

	// What somebody writes there.
	complete := func(mark string, want ...string) {
		t.Helper()
		_, all := s.items(main, mark)
		for _, label := range want {
			if !slices.Contains(all, label) {
				t.Errorf("completions at %s: %q, want %s", mark, all, label)
			}
		}
		for _, label := range all {
			if strings.HasPrefix(label, "gotyTmp") {
				t.Errorf("completions at %s: %s", mark, label)
			}
		}
	}
	s.edit(main, "\t\t\treturn b.String()\n", "\t\t\treturn b.\n")
	complete("return b.|\n", "String", "Len")
	s.edit(main, "\t\t\treturn b.\n", "\t\t\treturn \n")
	complete("\t\t\treturn |\n", "b", "count", "r")
	s.edit(main, "\t\t\treturn \n", "\t\t\tb.\n\t\t\treturn \"\"\n")
	complete("\t\t\tb.|\n", "String", "Len")

	// Errors.
	s.edit(main, "\t\t\tb.\n\t\t\treturn \"\"\n", "")
	s.wait(main, "main.gty:29:}: missing return")
	s.edit(main, "count)\n\t\t\t}\n", "count)\n\t\t\t}\n\t\t\treturn\n")
	s.wait(main, "main.gty:29:return: a return statement in an arm of match has one value, that of the arm, and not 0")
	s.edit(main, "\t\t\treturn\n", "\t\t\treturn \"\"\n")
	s.wait(main)
	s.edit(main, "\t\t\treturn 1\n", "\t\t\treturn b\n")
	s.wait(main, "main.gty:19:b: cannot use b (variable of type *strings.Builder) as float64 value in variable declaration")
	s.stop(served)
}

package lsp

import (
	"slices"
	"strings"
	"testing"
)

// TestGoplsMultiline checks what an editor gets for strings between """.
func TestGoplsMultiline(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"lib.gty": `package m

import (
	"fmt"
	"strings"
)

// help is what the tool prints.
const help = """
	usage: tool [flags]

	  -v    say "more"
	"""

const line = """
	alone"""

type user struct {
	name string
	age  int
}

func show(u user, list []int) string {
	fmt.Print(help, """
		one
		two
		""", len(list))
	text := $"""
		dear {strings.ToUpper(u.name)},
		  you are {u.age:03d}, {{ok}}
		and {match list { [] => "none", [n int, ...] => $"some {n}" }}
		"""
	after := text + help + line
	return after
}

func raw(n int) string {
	return $` + "`a {n}\n  b\n`" + `
}
`,
		"bad/bad.gty": `package bad

const n = """
	a
	  """ + 1

func bad(s string) string {
	return $"""
		a {s}
		  b {nope} {s:d}
		""" + other
}

var _ = """ one line """
`,
	})
	s.wait("bad/bad.gty",
		`bad/bad.gty:14:: the text of a """ begins on the line after it`)
	s.open("bad/bad.gty")
	s.edit("bad/bad.gty", `var _ = """ one line """`, `var _ int = """`+"\n\ta\n\t\"\"\"")
	s.wait("bad/bad.gty",
		"bad/bad.gty:3:\"\"\"\n\ta\n\t  \"\"\" + 1: invalid operation: \"a\\n\" + 1 (mismatched types untyped string and untyped int)",
		"bad/bad.gty:10:nope: undefined: nope",
		"bad/bad.gty:11:other: undefined: other",
		"bad/bad.gty:14:\"\"\"\n\ta\n\t\"\"\": cannot use \"a\\n\" (untyped string constant) as int value in variable declaration")

	s.open("lib.gty")
	s.wait("lib.gty")
	for mark, want := range map[string]string{
		"he|lp = ":         "say \\\"more\\\"\\n\"",
		"Print(he|lp":      "help is what the tool prints.",
		"strings.ToUp|per": "func strings.ToUpper(s string) string",
		"u.na|me)":         "field name string",
		"u.a|ge:03d":       "field age int",
		"some {|n}":        "var n int",
		"te|xt + help":     "var text string",
		"aft|er\n":         "var after string",
	} {
		if h := s.hover("lib.gty", mark); !strings.Contains(h, want) {
			t.Errorf("hover at %s: %q, want %q", mark, h, want)
		}
	}
	for _, mark := range []string{"say \"mo|re", "dea|r {", "\t\tt|wo"} {
		if h := s.hover("lib.gty", mark); h != "" {
			t.Errorf("hover at %s: %q", mark, h)
		}
		if c := s.complete("lib.gty", mark); len(c) > 0 {
			t.Errorf("completions at %s: %q", mark, c)
		}
	}
	if c := s.complete("lib.gty", "(u.|name)"); !slices.Equal(c, []string{"name", "age"}) {
		t.Errorf("completions in a value: %q", c)
	}
	if got := s.format("lib.gty"); len(got) > 0 {
		t.Errorf("formatting changed: %q", got)
	}
	if got, want := s.places("textDocument/definition", s.params("lib.gty", "u.a|ge:03d")), []string{"lib.gty:20:age"}; !slices.Equal(got, want) {
		t.Errorf("definition: got %q, want %q", got, want)
	}
	if got, want := s.rename("lib.gty", "strings.ToUpper(|u.name", "person"), []string{"lib.gty:23:u=person", "lib.gty:29:u=person", "lib.gty:30:u=person"}; !slices.Equal(got, want) {
		t.Errorf("rename: got %q, want %q", got, want)
	}

	// The actions of gopls for a string would write one of Go.
	for _, mark := range []string{"us|age", "|usage", "al|one", "\t\tt|wo", "dea|r", "|dear", "he|lp = "} {
		for title := range s.actions("lib.gty", mark, mark) {
			if strings.Contains(title, "literal") || strings.Contains(title, `"""`) || strings.Contains(title, "Sprintf") {
				t.Errorf("action at %s: %s", mark, title)
			}
		}
	}
	s.apply(s.actions("lib.gty", "\t\tt|wo", "\t\tt|wo")["Split arguments into separate lines"])
	s.apply(s.actions("lib.gty", "$|`a", "$|`a")[`Convert to """`])
	s.format("lib.gty")
	s.wait("lib.gty")
	for _, want := range []string{
		"\t\t\"\"\"\n\t\t\tone\n\t\t\ttwo\n\t\t\t\"\"\",\n\t\tlen(list),\n",
		"\treturn $\"\"\"\n\t\ta {n}\n\t\t  b\n\t\t\"\"\"\n",
	} {
		if !strings.Contains(s.texts["lib.gty"], want) {
			t.Errorf("after the actions there is no\n%s\nin\n%s", want, s.texts["lib.gty"])
		}
	}
	s.stop(served)
}

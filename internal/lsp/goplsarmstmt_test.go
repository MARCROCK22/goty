package lsp

import (
	"slices"
	"strings"
	"testing"
)

// TestGoplsArmStmt checks what an editor gets for the arms of a match that have a statement without
// braces.
func TestGoplsArmStmt(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"lib.gty": `package m

import "strings"

enum Level { Debug, Warn, Error(code int) }

// Stats counts.
type Stats struct {
	warnings int // those of level Warn
	last     int
	names    []string
}

func (s *Stats) add(l Level, name string, out chan<- int) {
	match l {
		Level.Warn        => s.warnings++,
		Level.Error(code) => s.last = code * 10,
		Level.Debug if name != "" =>
			s.names = append(s.names, strings.ToUpper(name)),
		_ => out <- len(s.names),
	}
}

func count(s *Stats) { s.add(Level.Warn, "a", nil) }
`,
		"bad/bad.gty": `package bad

func bad(n int, s string) int {
	match n {
		0 => s++,
		1 => n = "a",
		_ => m = 2,
	}
	return match n { 0 => n++, _ => 1 }
}
`,
	})
	s.wait("bad/bad.gty",
		`bad/bad.gty:5:s: invalid operation: s++ (non-numeric type string)`,
		`bad/bad.gty:6:"a": cannot use "a" (untyped string constant) as int value in assignment`,
		`bad/bad.gty:7:m: undefined: m`,
		`bad/bad.gty:9:n++: a statement gives no value to the match expression: write a block that returns it, as in { n++; return n }`)

	s.open("lib.gty")
	s.wait("lib.gty")
	for mark, want := range map[string]string{
		"=> s.warn|ings++":       "those of level Warn",
		"=> |s.warnings++":       "var s *Stats",
		"Error(co|de)":           "var code int",
		"s.last = co|de":         "var code int",
		"strings.ToUp|per(name)": "func strings.ToUpper(s string) string",
		"o|ut <- len":            "var out chan<- int",
		"out <- len(s.na|mes)":   "field names []string",
	} {
		if got := s.hover("lib.gty", mark); !strings.Contains(got, want) {
			t.Errorf("hover at %s: %q, want %q", mark, got, want)
		}
	}
	if got, want := s.rename("lib.gty", "Error(co|de) ", "n"), []string{"lib.gty:17:code=n", "lib.gty:17:code=n"}; !slices.Equal(got, want) {
		t.Errorf("rename of code: %q", got)
	}
	if got, want := s.rename("lib.gty", "s.warn|ings++", "n"), []string{"lib.gty:16:warnings=n", "lib.gty:9:warnings=n"}; !slices.Equal(got, want) {
		t.Errorf("rename of warnings: %q", got)
	}

	// An action that adds a statement before the one of the arm cannot, as before a value.
	for _, expr := range []string{"code * 10", "len(s.names)"} {
		refused := false
		for title, action := range s.actions("lib.gty", "|"+expr, expr+"|") {
			if strings.Contains(title, "Extract variable") {
				if m := s.request("codeAction/resolve", action); !strings.Contains(string(m.Error), errAddedCode.Error()) {
					t.Errorf("%s of %s: %s %s", title, expr, m.Result, m.Error)
				}
				refused = true
			}
		}
		if !refused {
			t.Errorf("gopls does not offer to extract %s: the test needs another action", expr)
		}
	}

	// The code while somebody writes it.
	s.edit("lib.gty", "=> s.warnings++,", "=> s.wa,")
	if items := s.complete("lib.gty", "=> s.wa|,"); !slices.Contains(items, "warnings") {
		t.Errorf("completion of a field: %q", items)
	}
	s.edit("lib.gty", "=> s.wa,", "=> s.warnings += le,")
	if items := s.complete("lib.gty", "+= le|,"); !slices.Contains(items, "len") {
		t.Errorf("completion of the right: %q", items)
	}
	s.edit("lib.gty", "=> s.warnings += le,", "=> s.warnings = ,")
	if items := s.complete("lib.gty", "s.warnings = |,"); !slices.Contains(items, "name") {
		t.Errorf("completion of the right, without anything: %q", items)
	}
	s.stop(served)
}

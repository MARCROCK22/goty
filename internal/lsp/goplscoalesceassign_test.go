package lsp

import (
	"slices"
	"strings"
	"testing"
)

// TestGoplsCoalesceAssign checks what an editor gets for a file with "??=".
func TestGoplsCoalesceAssign(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"lib.gty": `package m

import (
	"log/slog"
	"strings"
)

// Options says what the client does.
type Options struct {
	Log     *slog.Logger // where it writes
	Headers map[string]string
	Next    *Options
}

// Fill gives a value to the options that have none.
func Fill(options *Options, name string) *Options {
	options ??= &Options{}
	options.Log ??= slog.Default()
	options.Headers ??= map[string]string{}
	options.Headers[name] ??= strings.ToUpper(name)
	last(options).Log ??= options.Log
	return options
}

func last(options *Options) *Options { return options.Next ?? options }

// Count counts the names.
func Count(ages map[string]*int, n int) {
	if _, ok := ages["a"]; !ok {
		ages["a"] = &n
	}
	if ages["b"] == nil {
		ages["b"] = &n
	}
}
`,
		"main.go": "package m\n\nvar options = Fill(nil, \"a\")\n",
		"bad/bad.gty": `package bad

func bad(p *int, n int, m map[string]int) {
	n ??= 1
	p ??= 2
	m["a"] ??= "b"
	p ??= m.x
	p, n ??= nil, 1
}
`,
	})
	s.wait("bad/bad.gty",
		`bad/bad.gty:4:n: the left of ??= is never missing: n (variable of type int) (for a zero value, there is cmp.Or)`,
		`bad/bad.gty:5:2: cannot use 2 (untyped int constant) as *int value in assignment: the right of ??= has the type of the left (write new(2))`,
		`bad/bad.gty:6:"b": cannot use "b" (untyped string constant) as int value in assignment`,
		`bad/bad.gty:7:x: m.x undefined (type map[string]int has no field or method x)`,
		`bad/bad.gty:8:p, n ??= nil, 1: assignment operation ??= requires single-valued expressions`)

	s.open("main.go")
	s.open("lib.gty")
	s.wait("lib.gty")
	for mark, want := range map[string]string{
		"opt|ions ??= ":          "var options *Options",
		"options.L|og ??= slog":  "where it writes",
		"slog.Def|ault()":        "func slog.Default() *slog.Logger",
		"options.Head|ers[name]": "field Headers map[string]string",
		"Headers[na|me]":         "var name string",
		"ToUp|per(name)":         "func strings.ToUpper(s string) string",
		"la|st(options).Log":     "func last(options *Options) *Options",
		"last(options).L|og":     "field Log *slog.Logger",
		"??= options.L|og":       "field Log *slog.Logger",
	} {
		if h := s.hover("lib.gty", mark); !strings.Contains(h, want) {
			t.Errorf("hover at %s: %q, want %q", mark, h, want)
		}
	}
	for mark, want := range map[string]string{
		"options |??= ":       "```goty\n??= *Options\n```\n\nIt assigns the right to the left if the value is nil. Otherwise, the right does not run.",
		"options.Log ?|?= ":   "```goty\n??= *slog.Logger\n```\n\nIt assigns the right to the left if the value is nil. Otherwise, the right does not run.",
		"Headers[name] ??|= ": "```goty\n??= string\n```\n\nIt assigns the right to the left if the map does not have the key. Otherwise, the right does not run.",
	} {
		if h := s.hover("lib.gty", mark); h != want {
			t.Errorf("hover at %s:\n%q, want\n%q", mark, h, want)
		}
	}
	if got, want := s.rename("lib.gty", "options.L|og ??= slog", "Logger"), []string{"lib.gty:10:Log=Logger", "lib.gty:18:Log=Logger", "lib.gty:21:Log=Logger", "lib.gty:21:Log=Logger"}; !slices.Equal(got, want) {
		t.Errorf("rename of Log: %q, want %q", got, want)
	}
	if got, want := s.rename("lib.gty", "opt|ions ??= ", "o"), []string{"lib.gty:16:options=o", "lib.gty:17:options=o", "lib.gty:18:options=o", "lib.gty:19:options=o", "lib.gty:20:options=o", "lib.gty:21:options=o", "lib.gty:21:options=o", "lib.gty:22:options=o"}; !slices.Equal(got, want) {
		t.Errorf("rename of options: %q, want %q", got, want)
	}
	doc := map[string]any{"uri": s.uri("lib.gty")}
	if got, want := s.tokens("lib.gty", doc)["20"], []string{"20:options:parameter", "20:Headers:property", "20:name:parameter", "20:strings:namespace", "20:ToUpper:function", "20:name:parameter"}; !slices.Equal(got, want) {
		t.Errorf("semantic tokens: %q, want %q", got, want)
	}

	// The action.
	const title = "Convert to ??="
	if a := s.actions("lib.gty", "if| _, ok := ages", "if| _, ok := ages"); a[title] != nil { // the values can be nil
		t.Errorf("a check that cannot be converted: %s", a[title])
	}
	a := s.actions("lib.gty", "ages[\"b\"] == n|il", "ages[\"b\"] == n|il")
	if a[title] == nil {
		t.Fatal("no action for the check")
	}
	s.apply(a[title])
	s.wait("lib.gty")
	if got := s.hover("lib.gty", "\tages[\"b\"] ?|?= &n\n}"); !strings.Contains(got, "??= *int") {
		t.Errorf("hover at the ??= of the action: %q", got)
	}

	// The code while somebody writes it.
	const after = "\treturn options\n}\n\nfunc last"
	for _, c := range []struct{ code, want string }{
		{"options.|", "Log"},
		{"options.Log ??= | // c", "options"},
		{"options.Log = options.Next?.Log ?? |", "options"},
		{"options.| ??= nil", "Log"},
		{"options.Log ??= |", "options"},
		{"options.Log ??= options.|", "Log"},
		{"options.Log ??= slog.|", "Default"},
		{"options.Headers[na|] ??= name", "name"},
		{"options.Next.| ??= options", "Next"},
	} {
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit("lib.gty", after, "\t"+line+rest+"\n"+after)
		if items := s.complete("lib.gty", "\t"+line+"|"+rest+"\n"+after); !slices.Contains(items, c.want) {
			t.Errorf("completion in %s: %q", c.code, items)
		}
		s.edit("lib.gty", "\t"+line+rest+"\n"+after, after)
	}
	s.wait("lib.gty")
	s.stop(served)
}

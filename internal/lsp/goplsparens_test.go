package lsp

import (
	"slices"
	"strings"
	"testing"
)

const parensSource = `package main

import (
	"os"
	"strings"
	"testing"
)

type store struct{ file *os.File }

func (s store) Close() error { return s.file.Close() }

func (s *store) ok() bool { return s.file != nil }

func create(path string, p **store) error {
	errdefer (() => { os.Remove(path) })()
	errdefer (*p).Close()
	os.Remove(path)?
	return nil
}

func TestCreate(t *testing.T) {
	var s *store
	assert (create("a", &s) == nil)
	assert (s).file != nil, strings.ToUpper("text")
	assert (s).ok()
}
`

// TestGoplsParentheses checks what an editor gets for an errdefer and an assert before a
// parenthesis, which are calls if something has that name.
func TestGoplsParentheses(t *testing.T) {
	const name = "x_test.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: parensSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"errdefer (() => { os.Remove(pa|th)", "```go\nvar path string\n```", name + ":15:path", []string{name + ":15:path", name + ":16:path", name + ":18:path"}},
		{"errdefer (*|p)", "```go\nvar p **store\n```", name + ":15:p", []string{name + ":15:p", name + ":17:p"}},
		{"errdefer (*p).Clo|se()", "```go\nfunc (s store) Close() error\n```", name + ":11:Close", []string{name + ":11:Close", name + ":17:Close"}},
		{"assert (cre|ate", "```go\nfunc create(path string, p **store) error\n```", name + ":15:create", []string{name + ":15:create", name + ":24:create"}},
		{"assert (|s).ok", "```go\nvar s *store\n```", name + ":23:s", []string{name + ":23:s", name + ":24:s", name + ":25:s", name + ":26:s"}},
		{"assert (s).o|k()", "```go\nfunc (s *store) ok() bool\n```", name + ":13:ok", []string{name + ":13:ok", name + ":26:ok"}},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		params := s.params(name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"17": {"17:*:operator", "17:p:parameter", "17:Close:method"},
		"26": {"26:s:variable", "26:ok:method"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	// While somebody writes one.
	for _, c := range []struct{ before, code, has string }{
		{"\tos.Remove(path)?", "errdefer (|", "path"},
		{"\tos.Remove(path)?", "errdefer (|)", "path"},
		{"\tos.Remove(path)?", "errdefer (*p|)", "path"},
		{"\tos.Remove(path)?", "errdefer (*p).|", "Close"},
		{"\tos.Remove(path)?", "errdefer (*p).Cl|()", "Close"},
		{"\tos.Remove(path)?", "errdefer (() => { os.| })()", "Remove"},
		{"\tos.Remove(path)?", "errdefer (() => { os.Rem| })", "Remove"},
		{"\tos.Remove(path)?", "errdefer (() => {\n\t\tos.|\n\t})()", "Remove"},
		{"\tassert (s).ok()", "assert (|", "create"},
		{"\tassert (s).ok()", "assert (|)", "create"},
		{"\tassert (s).ok()", "assert (strings.|)", "Contains"},
		{"\tassert (s).ok()", "assert (strings.Cont|", "Contains"},
		{"\tassert (s).ok()", "assert (s.ok() && strings.Cont|)", "Contains"},
		{"\tassert (s).ok()", "assert (s).|", "ok"},
		{"\tassert (s).ok()", "assert (s).fi| == nil", "file"},
	} {
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit(name, c.before, "\t"+line+rest+"\n"+c.before)
		if _, all := s.items(name, "\t"+line+"|"+rest+"\n"+c.before); !slices.Contains(all, c.has) {
			t.Errorf("completions at %s: %q, want %s", c.code, all, c.has)
		}
		s.edit(name, "\t"+line+rest+"\n"+c.before, c.before)
	}

	// Errors, once each.
	s.wait(name)
	for _, c := range []struct{ old, new, want string }{
		{"errdefer (*p).Close()", "errdefer (*p)", name + ":17:(*p): expression in errdefer must be function call"},
		{"errdefer (*p).Close()", "errdefer ((*p).Close())", name + ":17:((*p).Close()): expression in errdefer must not be parenthesized"},
		{"errdefer (*p).Close()", "errdefer (*p).Clos()", name + ":17:Clos: (*p).Clos undefined (type *store has no field or method Clos)"},
		{"assert (s).ok()\n", "assert (s)\n", name + ":26:(s): non-boolean condition in assert statement"},
		{"assert (s).ok()\n", "assert (s, s)\n", name + ":26:assert: undefined: assert"},
	} {
		s.edit(name, c.old, c.new)
		s.wait(name, c.want)
		s.edit(name, c.new, c.old)
		s.wait(name)
	}

	// With something called like that, both are calls to it, at once.
	const main = "func TestCreate("
	s.edit(name, main, "func errdefer(f func()) func() { return f }\n\nfunc assert(ok bool) *store { return nil }\n\n"+main)
	s.wait(name,
		name+":17:*p: cannot use *p (variable of type *store) as func() value in argument to errdefer",
		name+":17:Close: errdefer(*p).Close undefined (type func() has no field or method Close)",
		name+":30:s: cannot use s (variable of type *store) as bool value in argument to assert")
	s.stop(served)
}

const parensAsGoSource = `package main

import "os"

type T struct{ File *os.File }

func (t *T) ok() bool { return t != nil }

func F(text *T) error {
	assert (text == nil)
	assert (text.ok(), text: "it").ok()
	errdefer (() => {})()
	check (text.ok())
	errdefer(() => {})()
	return nil
}
`

const parensNamesSource = `package main

func assert(ok bool, text string = "no text", level int = 3) *T { return nil }

func check(ok bool, text string = "no text", level int = 3) *T { return nil }

func errdefer(f func(), times int = 1) func() { return f }
`

// TestGoplsParenthesesAsGo checks that calls to functions called errdefer and assert have
// what those to others have: the default values, and the names of the arguments.
func TestGoplsParenthesesAsGo(t *testing.T) {
	const name, names = "x.gty", "names.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: parensAsGoSource, names: parensNamesSource})
	s.open(name)
	s.wait(name)

	const params = "(ok bool, text string = \"no text\", level int = 3) *T"
	for _, c := range []struct{ mark, want string }{
		{"ass|ert (text ==", "assert" + params},
		{"assert| (text ==", "assert" + params},
		{"ass|ert (text.ok()", "assert" + params},
		{"ch|eck (", "check" + params},
		{"errde|fer (", "errdefer(f func(), times int = 1) func()"},
		{"errde|fer(", "errdefer(f func(), times int = 1) func()"},
	} {
		if got, want := s.hover(name, c.mark), "```goty\nfunc "+c.want+"\n```"; got != want {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, want)
		}
		if got, want := s.places("textDocument/definition", s.params(name, c.mark)), c.want[:strings.Index(c.want, "(")]; len(got) != 1 || !strings.HasSuffix(got[0], ":"+want) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	for _, c := range []struct{ mark, want string }{
		{"assert (text| ==", "assert" + params},
		{"assert (text == nil|", "assert" + params},
		{"check (text|", "check" + params},
		{"errdefer (() => {}|", "errdefer(f func(), times int = 1) func()"},
	} {
		if got := s.signature(name, c.mark); !strings.HasPrefix(got, c.want) {
			t.Errorf("signature at %s: %q, want %q", c.mark, got, c.want)
		}
	}
	for _, c := range []struct{ code, has string }{
		{"assert (t|)", "text:"},
		{"assert (true, le|)", "level:"},
		{"assert (true, |)", "level:"},
		{"assert (t|).ok()", "text:"},
		{"check (t|)", "text:"},
		{"errdefer (() => {}, t|)()", "times:"},
	} {
		before, after, _ := strings.Cut(c.code, "|")
		const next = "\treturn nil\n}"
		s.edit(name, next, "\t"+before+after+"\n"+next)
		if _, all := s.items(name, "\t"+before+"|"+after+"\n"+next); !slices.Contains(all, c.has) {
			t.Errorf("completions at %s: %q, want %s", c.code, all, c.has)
		}
		s.edit(name, "\t"+before+after+"\n"+next, next)
	}

	// Without those functions they are statements again.
	s.edit(name, "\tassert (text.ok(), text: \"it\").ok()\n", "")
	s.edit(name, "\tcheck (text.ok())\n", "\tassert (text.ok())\n")
	s.wait(name)
	s.open(names)
	s.edit(names, parensNamesSource, "package main\n")
	s.wait(name,
		name+":10:assert: assert is only for tests, in files such as x_test.gty",
		name+":12:assert: assert is only for tests, in files such as x_test.gty")
	for _, mark := range []string{"errde|fer (", "errde|fer("} {
		if got := s.hover(name, mark); got != "" {
			t.Errorf("hover at %s: %q", mark, got)
		}
	}
	s.stop(served)
}

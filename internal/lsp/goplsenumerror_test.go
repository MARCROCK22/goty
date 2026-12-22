package lsp

import (
	"slices"
	"strings"
	"testing"
)

const errorEnumLib = `// Package store has errors.
package store

import "io"

// Error is what goes wrong.
enum Error error {
	// NotFound is for what is not there.
	NotFound(kind string, id int) = $"{kind} {id} does not exist"
	Query(sql string, err error)  = $"{sql:q}: {err:w}"
	Many(list []int)              = $"{run(list, (n) => n > len(list))}"
	Closed                        = "the store is closed"
}

func run(list []int, f func(int) bool) bool { return f(list[0]) }

func (e Error) Temporary() bool { return e is Error.Closed || e.Error() == "" }

// Get has some of them.
func Get(n int) error {
	return if n == 0 { Error.NotFound(kind: "user", id: 1) } else { Error.Query("a", io.EOF) }
}
`

const errorEnumUse = `package main

import (
	"fmt"
	"io"

	"example.com/m/store"
)

enum Local error { Bad(n int) = $"{n}", Worse = "worse" }

enum Other { A(n int), B }

func describe(err error) string {
	return match err {
		nil => "fine"
		store.Error.NotFound(kind, id) if id > 1 => kind
		store.Error.Query(_, Local.Bad(n)) => fmt.Sprint(n)
		store.Error.Closed => "closed"
		_ => err.Error()
	}
}

func main() {
	err := store.Get(1)
	if err is store.Error.Query(sql, _) {
		fmt.Println(sql, err is store.Error.NotFound, err is io.EOF)
	}
	fmt.Println(describe(err))
}
`

const errorEnumOld = `package main

import (
	"errors"

	"example.com/m/store"
)

func old(err error) int {
	var e store.ErrorNotFound
	if errors.As(err, &e) {
		return e.Id
	}
	return len(e.Error())
}
`

// TestGoplsErrorEnums checks what an editor gets for enums of errors: their messages, and
// their variants in the patterns for errors.
func TestGoplsErrorEnums(t *testing.T) {
	const lib, use, old = "store/store.gty", "use.gty", "old.go"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], lib: errorEnumLib, use: errorEnumUse, old: errorEnumOld})
	for _, name := range []string{lib, use, old} {
		s.open(name)
	}
	s.wait(lib)
	s.wait(use)

	id := []string{"old.go:12:Id", "store/store.gty:21:id", "store/store.gty:9:id", "store/store.gty:9:id"}
	notFound := []string{"old.go:10:ErrorNotFound", "store/store.gty:21:NotFound", "store/store.gty:9:NotFound", "use.gty:17:NotFound", "use.gty:27:NotFound"}
	for _, c := range []struct {
		name, mark string
		hover      string // the beginning
		def        string
		refs       []string
	}{
		{lib, "NotFound(kind string, i|d int)", "```go\nfield Id int", "store/store.gty:9:id", id},
		{lib, "{kind} {i|d} does", "```go\nfield Id int", "store/store.gty:9:id", id},
		{lib, "{ki|nd} {id} does", "```go\nfield Kind string", "store/store.gty:9:kind", nil},
		{lib, "{er|r:w}", "```go\nfield Err error", "store/store.gty:10:err", []string{"store/store.gty:10:err", "store/store.gty:10:err"}},
		{lib, "(n) => |n > len(list)", "```go\nvar n int\n```", "store/store.gty:11:n", []string{"store/store.gty:11:n", "store/store.gty:11:n"}},
		{lib, "n > len(li|st)", "```go\nfield List []int", "store/store.gty:11:list", nil},
		{lib, "\tNot|Found(kind", "```goty\nError.NotFound(kind string, id int) = $\"{kind} {id} does not exist\"\n```", "store/store.gty:9:NotFound", notFound},
		{use, "Error.Not|Found(kind", "```goty\nstore.Error.NotFound(kind string, id int) = $\"{kind} {id} does not exist\"\n```", "store/store.gty:9:NotFound", notFound},
		{use, "err is store.Error.Not|Found", "```goty\nstore.Error.NotFound(kind string, id int) = $\"{kind} {id} does not exist\"\n```", "store/store.gty:9:NotFound", notFound},
		{use, "store.Error.Clo|sed =>", "```goty\nstore.Error.Closed = \"the store is closed\"\n```", "store/store.gty:12:Closed", []string{"store/store.gty:12:Closed", "store/store.gty:17:Closed", "use.gty:19:Closed"}},
		{use, "store.Er|ror.Query(_, ", "```goty\nenum Error error {\n", "store/store.gty:7:Error", nil},
		{use, "Loc|al.Bad(n)) =>", "```goty\nenum Local error {", "use.gty:10:Local", []string{"use.gty:10:Local", "use.gty:18:Local"}},
		{use, "Error.NotFound(kind, i|d)", "```go\nvar id int\n```", "use.gty:17:id", []string{"use.gty:17:id", "use.gty:17:id"}},
		{use, "Error.Query(s|ql, _)", "```go\nvar sql string\n```", "use.gty:26:sql", []string{"use.gty:26:sql", "use.gty:27:sql"}},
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
	for _, c := range []struct {
		name, mark, to string
		want           []string
	}{
		{lib, "{kind} {i|d} does", "number", []string{"old.go:12:Id=Number", "store/store.gty:21:id=number", "store/store.gty:9:id=number", "store/store.gty:9:id=number"}},
		{lib, "Query(sql string, er|r error)", "cause", []string{"store/store.gty:10:err=cause", "store/store.gty:10:err=cause"}},
		{use, "store.Error.Clo|sed =>", "Shut", []string{"store/store.gty:12:Closed=Shut", "store/store.gty:17:Closed=Shut", "use.gty:19:Closed=Shut"}},
	} {
		if got := s.rename(c.name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s in %s: %q", c.mark, c.name, got)
		}
	}
	// The names of the data are not fields in the source, so others can hide them.
	for _, c := range []struct{ name, mark, to, not string }{
		{lib, "Many(li|st []int)", "n", "Error.Many"},
		{lib, "n > len(li|st)", "n", "Error.Many"},
		{lib, "(|n) => n >", "list", "Error.Many"},
		{lib, "(n) => |n >", "list", "Error.Many"},
		{lib, "Many(li|st []int)", "run", "Error.Many"},
		{lib, "func ru|n(list", "list", "Error.Many"},
		{lib, "Many(li|st []int)", "items", ""},
		{lib, "Query(s|ql string", "n", ""},
		{lib, "(|n) => n >", "sql", ""},
		{lib, "func run(li|st []int", "n", ""},
	} {
		params := s.params(c.name, c.mark)
		params["newName"] = c.to
		m := s.request("textDocument/rename", params)
		if want := "goty-lsp cannot use the name " + c.to + ": the message of " + c.not; (c.not != "") != strings.Contains(string(m.Error), want) || c.not == "" && len(m.Error) > 0 {
			t.Errorf("rename at %s to %s: %s, %s", c.mark, c.to, m.Result, m.Error)
		}
	}
	tokens := s.tokens(lib, map[string]any{"uri": s.uri(lib)})
	for line, want := range map[string][]string{
		"7": {"7:Error:type", "7:error:type"},
		"9": {"9:NotFound:type", "9:kind:property", "9:string:type", "9:id:property", "9:int:type", "9:$\":string", "9:kind:property", "9: :string", "9:id:property", "9: does not exist\":string"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens of line %s: %q", line, tokens[line])
		}
	}

	// The variants of the enums whose values are errors, in the patterns for errors.
	check := func(name, mark string, want ...string) {
		t.Helper()
		if own, _ := s.items(name, mark); !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		}
	}
	s.edit(use, "\t\tstore.Error.Closed => \"closed\"\n", "\t\t\n")
	bad, worse := "Local.Bad: Local.Bad(${1:n})", "Local.Worse: Local.Worse"
	found, query := "store.Error.NotFound: store.Error.NotFound(${1:kind}, ${2:id})", "store.Error.Query: store.Error.Query(${1:sql}, ${2:err})"
	many, closed := "store.Error.Many: store.Error.Many(${1:list})", "store.Error.Closed: store.Error.Closed"
	check(use, "fmt.Sprint(n)\n\t\t|\n", bad, worse, found, query, many, closed)
	s.edit(use, "fmt.Sprint(n)\n\t\t\n", "fmt.Sprint(n)\n\t\tstore.Error.\n")
	check(use, "fmt.Sprint(n)\n\t\tstore.Error.|\n", "NotFound: NotFound(${1:kind}, ${2:id})", "Query: Query(${1:sql}, ${2:err})", "Many: Many(${1:list})", "Closed: Closed")
	s.edit(use, "fmt.Sprint(n)\n\t\tstore.Error.\n", "fmt.Sprint(n)\n\t\tstore.Error.Closed => \"closed\"\n")
	s.wait(use)
	s.edit(use, "err is store.Error.NotFound,", "err is L,")
	check(use, "err is L|,", bad, worse, found, query, many, closed)
	s.edit(use, "err is L,", "err is store.Error.NotFound,")
	s.wait(use)

	// The data in a message, while somebody writes it, and what is wrong in one.
	s.edit(lib, "{kind} {id} does", "{kind} {i} does")
	if items := s.complete(lib, "{kind} {i|} does"); !slices.Contains(items, "id") {
		t.Errorf("completions in a message: %q", items)
	}
	s.edit(lib, "{kind} {i} does", "{kind} {e} does")
	if items := s.complete(lib, "{kind} {e|} does"); slices.Contains(items, "e") {
		t.Errorf("completions in a message with the receiver: %q", items)
	}
	s.edit(lib, "{kind} {e} does", "{kind} {} does")
	if items := s.complete(lib, "{kind} {|} does"); len(items) < 4 || !slices.Equal(items[:2], []string{"kind", "id"}) || slices.Contains(items, "e") {
		t.Errorf("completions in an empty value of a message: %q", items)
	}
	s.edit(lib, "{kind} {} does", "{kind} {id} does")
	if items := s.complete(lib, "(n) => n > len(l|ist)"); !slices.Contains(items, "list") {
		t.Errorf("completions in a function of a message: %q", items)
	}
	s.edit(lib, "{sql:q}: {err:w}", "{sql:q}: {err.:w}")
	if items := s.complete(lib, "{err.|:w}"); !slices.Contains(items, "Error") {
		t.Errorf("completions of the methods of some data: %q", items)
	}
	s.edit(lib, "{err.:w}", "{err:w}")
	// The text of a string has no names, and the end of the message has.
	const run = `$"{run(list, (n) => n > len(list))}"`
	for _, c := range []struct {
		message, mark string
		want          bool
	}{
		{`li`, `= li|`, true},
		{`"x" + li`, `+ li|`, true},
		{`$"{len(list)}" + li`, `+ li|`, true},
		{`(li)`, `(li|)`, true},
		{`$"{li}"`, `{li|}`, true},
		{`$"{li`, `{li|`, true},
		{`$"a {$"{li}"}"`, `{li|}`, true},
		{`"a li"`, `li|"`, false},
		{`"a li" + "b"`, `li|"`, false},
		{`$"a li{list}"`, `li|{`, false},
		{`$"{list} li"`, `li|"`, false},
		{`$"{list:li}"`, `:li|}`, false},
		{`$"{len("li")}"`, `("li|")`, false},
		{`"li"`, `"li"|`, false},
	} {
		s.edit(lib, run, c.message)
		if items := s.complete(lib, c.mark); slices.Contains(items, "list") != c.want {
			t.Errorf("completions in %s: %q", c.message, items)
		}
		s.edit(lib, c.message+"\n", run+"\n")
	}
	s.edit(lib, "Closed                        = \"the store is closed\"", "Closed")
	s.wait(lib, `store/store.gty:12:Closed: variant Closed needs its message, as others of Error, an enum of errors: Closed = "..."`)
	s.edit(lib, "\tClosed\n", "\tClosed = \"closed\"\n")
	s.wait(lib)
	s.edit(use, "\t\t_ => err.Error()\n", "")
	s.wait(use, "use.gty:15:match err: match is not exhaustive: missing _")
	s.stop(served)
}

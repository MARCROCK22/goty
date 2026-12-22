package lsp

import (
	"slices"
	"strings"
	"testing"
)

const textSource = `package main

import (
	"fmt"
	"time"
)

type Level string

@[json]
enum Kind { Debug, Info }

func route(path string) string {
	return match path {
		"/" => "home"
		$"/users/{id int}" => $"user {id + 1}"
		$"/files/{dir}/{name}.gz" if name != "" => name + dir
		$"{at time.Time} [{kind Kind}] {_}" => fmt.Sprint(at.Year(), kind)
		$"{level Level}: {rest}" => $"{level}{rest}"
		_ => "404"
	}
}

func host(header string) string {
	if header is $"{key}: {value}" && key == "host" {
		return value
	}
	ok := header is $"#{_}"
	return $"{ok}"
}

func main() {
	fmt.Println(route("/users/1"), host("host: a"), time.Second)
}
`

// TestGoplsTexts checks what an editor gets for patterns that take a text apart.
func TestGoplsTexts(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: textSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string // "" if it is in another module
		refs  []string
	}{
		{"{i|d int}", "```go\nvar id int\n```", "x.gty:16:id", []string{"x.gty:16:id", "x.gty:16:id"}},
		{"{i|d + 1}", "```go\nvar id int\n```", "x.gty:16:id", nil},
		{"{id in|t}", "```go\ntype int int", "", nil},
		{"{di|r}", "```go\nvar dir string\n```", "x.gty:17:dir", []string{"x.gty:17:dir", "x.gty:17:dir"}},
		{"if na|me", "```go\nvar name string\n```", "x.gty:17:name", []string{"x.gty:17:name", "x.gty:17:name", "x.gty:17:name"}},
		{"{a|t time", "```go\nvar at time.Time\n```", "x.gty:18:at", []string{"x.gty:18:at", "x.gty:18:at"}},
		{"at time.Ti|me}", "```go\ntype Time struct", "", nil},
		{"{at ti|me.Time}", "```go\npackage time", "", nil},
		{"[{kin|d Kind}", "```go\nvar kind Kind\n```", "x.gty:18:kind", []string{"x.gty:18:kind", "x.gty:18:kind"}},
		{"{kind Ki|nd}", "```goty\n@[json]\nenum Kind", "x.gty:11:Kind", []string{"x.gty:11:Kind", "x.gty:18:Kind"}},
		{"{lev|el Level}", "```go\nvar level Level\n```", "x.gty:19:level", []string{"x.gty:19:level", "x.gty:19:level"}},
		{"{level Lev|el}", "```go\ntype Level string", "x.gty:8:Level", []string{"x.gty:19:Level", "x.gty:8:Level"}},
		{"{ke|y}", "```go\nvar key string\n```", "x.gty:25:key", []string{"x.gty:25:key", "x.gty:25:key"}},
		{"return val|ue", "```go\nvar value string\n```", "x.gty:25:value", []string{"x.gty:25:value", "x.gty:26:value"}},
		{"if hea|der is", "```go\nvar header string\n```", "x.gty:24:header", nil},
		{"o|k := header", "```go\nvar ok bool\n```", "x.gty:28:ok", nil},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); c.def != "" && !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		if c.refs == nil {
			continue
		}
		params := s.params(name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}
	// The text is nothing for an editor.
	for _, mark := range []string{"$|\"/users/{id", "\"/us|ers/{id", "}|/{name", "gz|\" if", "header is |$\"#", "\"#|{_}", "] |{_}"} {
		for _, method := range []string{"hover", "definition", "references", "documentHighlight", "completion", "signatureHelp"} {
			if got := s.call("textDocument/"+method, s.params(name, mark)); string(got) != "null" {
				t.Errorf("%s at %s: %s", method, mark, got)
			}
		}
	}

	for _, c := range []struct {
		mark string
		want []string
	}{
		{"{i|d int}", []string{"x.gty:16:id=other", "x.gty:16:id=other"}},
		{"{name|}", []string{"x.gty:17:name=other", "x.gty:17:name=other", "x.gty:17:name=other"}},
		{"kin|d)", []string{"x.gty:18:kind=other", "x.gty:18:kind=other"}},
		{"{value|}", []string{"x.gty:25:value=other", "x.gty:26:value=other"}},
		{"{level Le|vel}", []string{"x.gty:19:Level=other", "x.gty:8:Level=other"}},
	} {
		if got := s.rename(name, c.mark, "other"); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q, want %q", c.mark, got, c.want)
		}
	}

	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"16": {"16:id:variable", "16:int:type", "16:$\"user :string", "16:id:variable", "16:+:operator", "16:1:number", "16:\":string"},
		"17": {"17:dir:variable", "17:name:variable", "17:name:variable", "17:!=:operator", "17:\"\":string", "17:name:variable", "17:+:operator", "17:dir:variable"},
		"25": {"25:header:parameter", "25:key:variable", "25:value:variable", "25:key:variable", "25:==:operator", "25:\"host\":string"},
	} {
		if got := tokens[line]; !slices.Equal(got, want) {
			t.Errorf("semantic tokens: %q, want %q", got, want)
		}
	}

	// While somebody writes it.
	for _, c := range []struct {
		before, after string
		at            string
		want          []string
	}{
		{"{id int}", "{id i}", "{id i|}", []string{"int", "int64"}},
		{"{id int}", "{id }", "{id |}", []string{"int", "Kind", "Level", "string"}},
		{"{id int}", "{id Ki}", "{id Ki|}", []string{"Kind"}},
		{"{id int}", "{id time.}", "{id time.|}", []string{"Duration", "Time"}},
		{"{id int}", "{id time.Du}", "{id time.Du|}", []string{"Duration"}},
		{"{id int}\" => $\"user {id + 1}\"", "{id int}\" => $\"user {i}\"", "user {i|}", []string{"id"}},
		{"{id int}\" => $\"user {id + 1}\"", "{id int}\" => i", "\" => i|\n", []string{"id"}},
		{"=> name + dir", "=> di", "=> di|\n", []string{"dir"}},
		{"at.Year()", "at.Ye", "at.Ye|", []string{"Year"}},
		{"&& key == \"host\"", "&& ke", "&& ke|", []string{"key"}},
		{"return value\n", "return va\n", "return va|", []string{"value"}},
	} {
		s.edit(name, c.before, c.after)
		items := s.complete(name, c.at)
		for _, want := range c.want {
			if !slices.Contains(items, want) {
				t.Errorf("completion at %s: no %s in %q", c.at, want, items)
			}
		}
		s.edit(name, c.after, c.before)
	}
	s.wait(name)

	// Errors, once each.
	s.edit(name, "{dir}/", "{di}/")
	s.wait(name, "x.gty:17:di: declared and not used: di", "x.gty:17:dir: undefined: dir")
	s.edit(name, "{di}/", "{dir}/")
	s.edit(name, "{id int}", "{id Nope}")
	s.wait(name, "x.gty:16:Nope: undefined: Nope")
	s.edit(name, "{id Nope}", "{id []int}")
	s.wait(name,
		"x.gty:16:[]int: []int cannot be read from a text: it is not a string, a number or a boolean, and *[]int has no method UnmarshalText([]byte) error",
		"x.gty:16:id + 1: invalid operation: id + 1 (mismatched types []int and untyped int)")
	s.edit(name, "{id []int}", "{id int}")
	s.edit(name, "{dir}/", "{dir}")
	s.wait(name, "x.gty:17:{name}.gz\": there is no text between two values of the pattern, so nothing says where the first one ends: $\"/files/{dir}{name}.gz\"")
	s.edit(name, "{dir}", "{dir}/")
	s.wait(name)
	s.stop(served)
}

package lsp

import (
	"slices"
	"strings"
	"testing"
)

const inSource = `package main

import (
	"fmt"
	"strings"
)

enum Level int { Low, High, Max }

type User struct {
	Name  string
	Roles []string
	Seen  map[string]Level
}

func allowed(u *User, level Level) bool {
	if u.Name in []string{"admin", "owner"} || level in []Level{Level.High, Level.Max} {
		return true
	}
	if !(u.Name in u.Seen) {
		return "writer" in u.Roles
	}
	for u.Name in u.Seen && level in []Level{Level.Low} {
		delete(u.Seen, u.Name)
	}
	found := strings.ToLower(u.Name) in u.Seen
	return found && find(1) in []int{2, find(3)}
}

func find(id int) int { return id }

func main() {
	fmt.Println(allowed(&User{}, Level.Low))
}
`

// TestGoplsIn checks what an editor gets for the conditions with "in".
func TestGoplsIn(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: inSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"|level in []Level{Level.High", "```go\nvar level Level\n```", "x.gty:16:level", []string{"x.gty:16:level", "x.gty:17:level", "x.gty:23:level"}},
		{"in []Level{Level.Hi|gh", "```goty\nLevel.High", "x.gty:8:High", nil},
		{"Level.Ma|x}", "```goty\nLevel.Max", "x.gty:8:Max", nil},
		{"!(u.Na|me in", "```go\nfield Name string\n```", "x.gty:11:Name", nil},
		{"in u.Se|en)", "```go\nfield Seen map[string]Level\n```", "x.gty:13:Seen", []string{"x.gty:13:Seen", "x.gty:20:Seen", "x.gty:23:Seen", "x.gty:24:Seen", "x.gty:26:Seen"}},
		{"in u.Ro|les", "```go\nfield Roles []string\n```", "x.gty:12:Roles", []string{"x.gty:12:Roles", "x.gty:21:Roles"}},
		{"fi|nd(1) in", "```go\nfunc find(id int) int\n```", "x.gty:30:find", []string{"x.gty:27:find", "x.gty:27:find", "x.gty:30:find"}},
		{"[]int{2, fi|nd(3)}", "```go\nfunc find(id int) int\n```", "x.gty:30:find", nil},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		params := s.params(name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); c.refs != nil && !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}
	if got := s.rename(name, "|level in []Level{Level.High", "l"); !slices.Equal(got, []string{"x.gty:16:level=l", "x.gty:17:level=l", "x.gty:23:level=l"}) {
		t.Errorf("rename: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"17": {"17:if:keyword", "17:u:parameter", "17:Name:property", "17:string:type", "17:\"admin\":string", "17:\"owner\":string", "17:||:operator", "17:level:parameter"},
		"20": {"20:u:parameter", "20:Name:property", "20:u:parameter", "20:Seen:property"},
		"21": {"21:return:keyword", "21:\"writer\":string", "21:u:parameter", "21:Roles:property"},
	} {
		if got := tokens[line]; !slices.Equal(got[:min(len(got), len(want))], want) {
			t.Errorf("semantic tokens: %q", got)
		}
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	// While somebody writes one.
	for _, c := range []struct{ code, has string }{
		{"_ = level in |", "level"},
		{"_ = u.Name in u.|", "Seen"},
		{"_ = u.Name in u.Se|", "Seen"},
		{"_ = u.Name in strings.|", "Split"},
		{"if u.Name in | {\n\t}", "u"},
		{"if u.Name in u.| {\n\t}", "Roles"},
		{"if u.| in u.Seen {\n\t}", "Name"},
		{"if !(u.Name in u.|) {\n\t}", "Roles"},
		{"_ = level in []Level{|}", "level"},
		{"_ = level in []Level{Level.|}", "High"},
		{"_ = level in []Level{Level.Low, |}", "level"},
		{"_ = level in []Level{Level.Low, Level.|}", "High"},
		{"_ = u.Name in []string{\"a\", u.|}", "Name"},
		{"_ = u.Name in []string{\"a\", strings.| }", "ToLower"},
		{"if u.Name in []string{u.|} {\n\t}", "Name"},
		{"if u.Name in []string{\"a\", u.N|} && level == 1 {\n\t}", "Name"},
		{"if u.Name in u.Seen {\n\t\tu.|\n\t}", "Seen"},
		{"if u.Name in []string{\"a\"} && u.| {\n\t}", "Seen"},
		{"_ = match level { l if l in []Level{Level.|} => 1, _ => 2 }", "High"},
		{"return find(u.|) in []int{1}", "Name"},
	} {
		const before = "\tfound :="
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit(name, before, "\t"+line+rest+"\n"+before)
		if _, all := s.items(name, "\t"+line+"|"+rest+"\n"+before); !slices.Contains(all, c.has) || slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q, want %s", c.code, all, c.has)
		}
		s.edit(name, "\t"+line+rest+"\n"+before, before)
	}

	// Errors, once each.
	s.wait(name)
	for _, c := range []struct{ old, new, want string }{
		{"\"writer\" in u.Roles", "1 in u.Roles", "x.gty:21:1: cannot use 1 (untyped int constant) as string value in the left operand of in"},
		{"\"writer\" in u.Roles", "\"writer\" in u.Name", "x.gty:21:u.Name: cannot use in with u.Name (variable of type string): to look for something in a string, use package strings"},
		{"\"writer\" in u.Roles", "\"writer\" in u.Role", "x.gty:21:Role: u.Role undefined (type *User has no field or method Role)"},
		{"[]int{2, find(3)}", "[2, find(3)]", "x.gty:27:: a list after in is not Go: write a slice, as in x in []int{1, 2}"},
		{"[]int{2, find(3)}", "[]int{2, \"a\"}", "x.gty:27:\"a\": cannot use \"a\" (untyped string constant) as int value in array or slice literal"},
		{"for u.Name in u.Seen && level in []Level{Level.Low}", "for role in u.Roles", "x.gty:23:role: undefined: role (to loop over values, use for _, role := range)"},
	} {
		s.edit(name, c.old, c.new)
		s.wait(name, c.want)
		s.edit(name, c.new, c.old)
		s.wait(name)
	}
	s.stop(served)
}

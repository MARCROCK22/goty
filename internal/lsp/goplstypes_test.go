package lsp

import (
	"slices"
	"strings"
	"testing"
)

const typesUse = `package main

import (
	"fmt"
	"strings"

	"example.com/m/lib"
)

// A User is somebody.
type User struct {
	ID   int
	Name string
}

// Title is for the page.
func (u User) Title() string { return u.Name }

enum Event {
	Join(user User, at lib.Time)
	Leave(user *User, names []string)
	End
}

func main() {
	users := []User{{1, "a"}}
	names := lib.Map(users, (u User) string => u.Title())
	byID := (id int) (user *User, err error) => {
		return &users[id], nil
	}
	e := Event.Join(users[0], 1)
	text := match e {
		Event.Join(user User, at lib.Time) => fmt.Sprint(user.Name, at.Unix())
		Event.Leave(user *User, names []string) if user.ID > 0 => strings.Join(names, ",")
		(rest Event) => fmt.Sprint(rest)
	}
	_, _ = byID(0)
	fmt.Println(names, text)
}
`

var typesFiles = map[string]string{
	"go.mod":     "module example.com/m\n\ngo 1.27\n",
	"use.gty":    typesUse,
	"lib/lib.go": "package lib\n\ntype Time int\n\nfunc (t Time) Unix() int { return int(t) }\n\nfunc Map[T, R any](list []T, f func(T) R) []R { return nil }\n",
}

// TestGoplsWrittenTypes checks what an editor gets for the types that lambdas
// and patterns have, which somebody writes or goty fmt does.
func TestGoplsWrittenTypes(t *testing.T) {
	s, served := startGotySession(t, typesFiles)
	use := "use.gty"
	s.open(use)
	s.wait(use)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
	}{
		{"(|u User) string =>", "```go\nvar u User\n```", "use.gty:27:u"},
		{"(u U|ser) string =>", "```go\ntype User struct", "use.gty:11:User"},
		{"(u User) str|ing =>", "```go\ntype string string", ""},
		{"(user *Us|er, err error) =>", "```go\ntype User struct", "use.gty:11:User"},
		{"Join(|user User, at lib.Time) =>", "```go\nvar user User\n```", "use.gty:33:user"},
		{"Join(user U|ser, at lib.Time) =>", "```go\ntype User struct", "use.gty:11:User"},
		{"Join(user User, |at lib.Time) =>", "```go\nvar at lib.Time\n```", "use.gty:33:at"},
		{"at l|ib.Time) =>", "```go\npackage lib\n```", "use.gty:7:\"example.com/m/lib\""},
		{"at lib.Ti|me) =>", "```go\ntype Time int", "lib/lib.go:3:Time"},
		{"Leave(user *Us|er, names []string) if", "```go\ntype User struct", "use.gty:11:User"},
		{"user.I|D > 0", "```go\nfield ID int", "use.gty:12:ID"},
		{"(|rest Event)", "```go\nvar rest Event\n```", "use.gty:35:rest"},
		{"(rest Ev|ent)", "```goty\nenum Event {", "use.gty:19:Event"},
	} {
		if got := s.hover(use, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if c.def == "" {
			continue
		}
		if got := s.places("textDocument/definition", s.params(use, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}

	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"type U|ser struct", "Person", []string{"use.gty:10:User=Person", "use.gty:11:User=Person", "use.gty:17:User=Person", "use.gty:20:User=Person", "use.gty:21:User=Person", "use.gty:26:User=Person", "use.gty:27:User=Person", "use.gty:28:User=Person", "use.gty:33:User=Person", "use.gty:34:User=Person"}},
		{"Leave(|user *User, names []string) if", "who", []string{"use.gty:34:user=who", "use.gty:34:user=who"}},
		{"(user User, |at lib.Time) =>", "when", []string{"use.gty:33:at=when", "use.gty:33:at=when"}},
		{"(user *User, e|rr error)", "e", []string{"use.gty:28:err=e"}},
	} {
		if got := s.rename(use, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}

	tokens := s.tokens(use, map[string]any{"uri": s.uri(use)})
	for line, want := range map[string][]string{
		"27": {"27:names:variable", "27::=:operator", "27:lib:namespace", "27:Map:function", "27:users:variable", "27:u:parameter", "27:User:type", "27:string:type", "27:u:parameter", "27:Title:method"},
		"33": {"33:Event:type", "33:Join:type", "33:user:variable", "33:User:type", "33:at:variable", "33:lib:namespace", "33:Time:type", "33:fmt:namespace", "33:Sprint:function", "33:user:variable", "33:Name:property", "33:at:variable", "33:Unix:method"},
		"34": {"34:Event:type", "34:Leave:type", "34:user:variable", "34:*:operator", "34:User:type", "34:names:variable", "34:string:type", "34:user:variable", "34:ID:property", "34:>:operator", "34:0:number", "34:strings:namespace", "34:Join:function", "34:names:variable", "34:\",\":string"},
		"35": {"35:rest:variable", "35:Event:type", "35:fmt:namespace", "35:Sprint:function", "35:rest:variable"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}

	// Completion, while somebody writes them.
	for _, c := range []struct {
		code, with, mark string
		want             string
	}{
		{"(u User) string =>", "(u Us) string =>", "(u Us|)", "User"},
		{"(u User) string =>", "(u User) str =>", "(u User) str|", "string"},
		{"(u User) string =>", "(u User) lib. =>", "(u User) lib.|", "Time"},
		{"at lib.Time) =>", "at lib.) =>", "at lib.|)", "Time"},
		{"Join(user User, at lib.Time) =>", "Join(user Us, at lib.Time) =>", "Join(user Us|, at", "User"},
		{"Leave(user *User, names []string) if", "Leave(user *Us, names []string) if", "Leave(user *Us|, names", "User"},
		{"(rest Event)", "(rest Ev)", "(rest Ev|)", "Event"},
	} {
		s.edit(use, c.code, c.with)
		own, all := s.items(use, c.mark)
		if len(own) > 0 || !slices.Contains(all, c.want) {
			t.Errorf("completions at %s: %q and %q", c.mark, own, all)
		}
		s.edit(use, c.with, c.code)
	}
	s.wait(use)

	// Errors.
	s.edit(use, "at lib.Time) =>", "at int) =>")
	s.wait(use, "use.gty:33:int: at has type lib.Time, not int", "use.gty:33:Unix: at.Unix undefined (type int has no field or method Unix)")
	s.edit(use, "at int) =>", "at lib.Time) =>")
	s.edit(use, "(u User) string =>", "(u User) int =>")
	s.wait(use, "use.gty:27:u.Title(): cannot use u.Title() (value of type string) as int value in return statement")
	s.edit(use, "(u User) int =>", "(u User) string =>")
	s.wait(use)
	s.stop(served)
}

// TestGoplsFormatTypes checks that formatting writes all the types that goty
// infers, and that none is missing then.
func TestGoplsFormatTypes(t *testing.T) {
	const code = `package main

import (
	"fmt"
	"strings"

	"example.com/m/lib"
)

enum Level { Low, High }

enum Event {
	Join(name string, at lib.Time)
	Leave(names []string)
	End
}

func main() {
	e := Event.Join("a", 1)
	text := match e {
		Event.Join(name, at) if at > 1 => name
		Event.Join(name, _) => name
		Event.Leave(names) => strings.Join(names, ",")
		Event.End => ""
	}
	n := if text == "" { 1 } else { 2 }
	var f = match n { 1 => (x int) => x, m => (x int) => x + m }
	fmt.Println(text, Level.Low, f(1), lib.Map([]int{1}, x => { return x > n }))
}
`
	files := map[string]string{"go.mod": typesFiles["go.mod"], "lib/lib.go": typesFiles["lib/lib.go"], "use.gty": code}
	s, served := startGotySession(t, files)
	use := "use.gty"
	s.open(use)
	s.wait(use)
	if got, want := s.format(use), []string{
		"enum Level int { Low, High }",
		"var text string = match e {",
		"Event.Join(name string, at lib.Time) if at > 1 => name,",
		"Event.Join(name string, _)                     => name,",
		"Event.Leave(names []string)                    => strings.Join(names, \",\"),",
		"Event.End                                      => \"\",",
		"var n int = if text == \"\" { 1 } else { 2 }",
		"var f func(x int) int = match n { 1 => (x int) int => x, (m int) => (x int) int => x + m }",
		"fmt.Println(text, Level.Low, f(1), lib.Map([]int{1}, (x int) bool => { return x > n }))",
	}; !slices.Equal(got, want) {
		t.Errorf("formatting changes %q, want %q", got, want)
	}
	s.wait(use)
	if got := s.format(use); len(got) > 0 {
		t.Errorf("formatting again changes %q", got)
	}
	s.stop(served)
}

package lsp

import (
	"slices"
	"strings"
	"testing"
)

// TestGoplsNil checks what an editor gets for a file with "?." for values that can
// be nil, and with "??".
func TestGoplsNil(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"lib.gty": `package m

import "strings"

// A User is somebody.
type User struct {
	Name   string // the name
	Age    *int
	Friend *User
	Admin  bool
}

// Upper returns the name in capital letters.
func (u *User) Upper() string { return strings.ToUpper(u.Name) }

// Title returns what to show.
func Title(user *User, names map[string]string) string {
	friend := user?.Friend?.Name ?? "nobody"
	if user?.Admin {
		return user.Name + (names[friend] ?? "admin")
	}
	user?.Friend?.Upper()
	age := user?.Age ?? 18
	if age < 18 {
		return friend
	}
	return find(friend)?.Upper() ?? user?.Upper() ?? strings.Repeat("-", age)
}

// Best returns the first one.
func Best(a, b *User) *User { return a ?? b?.Friend ?? &User{Name: "none"} }

func find(name string) *User { return &User{Name: name} }
`,
		"calls.gty": `package m

import (
	"os"
	"strconv"
)

func (u *User) Parent(n int) (*User, error) { return u, nil }

// Calls has those that say whether there is a value.
func Calls(user *User, text string, file *os.File) string {
	age := strconv.Atoi(text) ?? 1
	shell := os.LookupEnv(text) ?? "sh"
	parent := user?.Parent(1) ?? user
	takes(os.Open(text) ?? file)
	return shell + parent.Name + strconv.Itoa(age)
}

func takes(*os.File) {}
`,
		"main.go": "package m\n\nfunc use(a *User) string { return Title(Best(a, nil), nil) }\n",
		"bad/bad.gty": `package bad

type User struct{ Name string }

func bad(u *User, n int) {
	a := u?.Name
	var b int = u?.Name ?? 1
	c := n ?? 2
	u?.Name = "x"
	u?.Nam()
	d := u ?? "x"
	var e string = u?.Name ?? u
}
`,
		"bad/calls.gty": `package bad

import (
	"strconv"
	"strings"
)

func calls(text string) {
	f := strings.Cut(text, " ") ?? "x"
	var g string = strconv.Atoi(text) ?? 1
	strconv.Atoi(text) ?? 1
	h := strconv.Atoi(text) ?? ""
	_, _, _ = f, g, h
	i := strconv.Atoi(text) ?? 1
}
`,
	})
	s.wait("bad/calls.gty",
		`bad/calls.gty:9:strings.Cut(text, " "): the left of ?? can be one value, or one and an error or a bool, but not strings.Cut(text, " ") (value of type (before string, after string, found bool))`,
		`bad/calls.gty:10:strconv.Atoi(text) ?? 1: cannot use strconv.Atoi(text) ?? 1 (value of type int) as string value in variable declaration`,
		`bad/calls.gty:11:strconv.Atoi(text) ?? 1: strconv.Atoi(text) ?? 1 (value of type int) is not used`,
		`bad/calls.gty:12:strconv.Atoi(text) ?? "": the sides of ?? have different types: int and untyped string`,
		`bad/calls.gty:14:i: declared and not used: i`)
	s.wait("bad/bad.gty",
		`bad/bad.gty:6:a: declared and not used: a`,
		`bad/bad.gty:7:b: declared and not used: b`,
		`bad/bad.gty:7:u?.Name ?? 1: the sides of ?? have different types: string and untyped int`,
		`bad/bad.gty:8:c: declared and not used: c`,
		`bad/bad.gty:8:n: the left of ?? is never missing: n (variable of type int) (for a zero value, there is cmp.Or)`,
		`bad/bad.gty:9:u?.Name: cannot assign to u?.Name: there is no variable if what is before the ?. is nil`,
		`bad/bad.gty:10:Nam: u?.Nam undefined (type *User has no field or method Nam)`,
		`bad/bad.gty:11:d: declared and not used: d`,
		`bad/bad.gty:11:u ?? "x": the sides of ?? have different types: *User and untyped string`,
		`bad/bad.gty:12:e: declared and not used: e`,
		`bad/bad.gty:12:u?.Name ?? u: the sides of ?? have different types: string and *User`)

	s.open("main.go")
	s.open("lib.gty")
	s.wait("lib.gty")

	for mark, want := range map[string]string{
		"fri|end := ":        "var friend string",
		"us|er?.Friend?.Na":  "var user *User",
		"user?.Fri|end?.Na":  "field Friend *User",
		"Friend?.Na|me ":     "field Name string",
		"user?.Adm|in":       "field Admin bool",
		"Friend?.Up|per()":   "func (u *User) Upper() string",
		"a|ge := ":           "var age int",
		"user?.A|ge ?? 18":   "field Age *int",
		"names[fri|end]":     "var friend string",
		"fi|nd(friend)?":     "func find(name string) *User",
		"find(friend)?.Up|p": "Upper returns the name in capital letters.",
		"Rep|eat(":           "func strings.Repeat(s string, count int) string",
		"return |a ?? b":     "var a *User",
		"?? |b?.Friend":      "var b *User",
		"b?.Fri|end":         "field Friend *User",
	} {
		if h := s.hover("lib.gty", mark); !strings.Contains(h, want) {
			t.Errorf("hover at %s: %q, want %q", mark, h, want)
		}
	}
	if h := s.hover("lib.gty", "user|?.Admin"); strings.Contains(h, "gotyTmp") {
		t.Errorf("hover at a ?.: %q", h)
	}
	for mark, want := range map[string]string{
		"Age |?? 18":        "```goty\n?? int\n```\n\nThe value on the left, or the one on the right if there is a nil before a `?.`, or if the value is nil.",
		"a ?|? b":           "```goty\n?? *User\n```\n\nThe value on the left, or the one on the right if the value is nil.",
		"names[friend] |??": "```goty\n?? string\n```\n\nThe value on the left, or the one on the right if the map does not have the key.",
	} {
		if h := s.hover("lib.gty", mark); h != want {
			t.Errorf("hover at %s:\n%q, want\n%q", mark, h, want)
		}
	}
	if got := s.places("textDocument/definition", s.params("lib.gty", "Friend?.Na|me ")); !slices.Equal(got, []string{"lib.gty:7:Name"}) {
		t.Errorf("definition: %q", got)
	}
	params := s.params("lib.gty", "Fri|end *User")
	params["context"] = map[string]any{"includeDeclaration": false}
	if got, want := s.places("textDocument/references", params), []string{"lib.gty:18:Friend", "lib.gty:22:Friend", "lib.gty:31:Friend"}; !slices.Equal(got, want) {
		t.Errorf("references: %q, want %q", got, want)
	}
	if got, want := s.rename("lib.gty", "us|er *User", "u"), []string{"lib.gty:17:user=u", "lib.gty:18:user=u", "lib.gty:19:user=u", "lib.gty:20:user=u", "lib.gty:22:user=u", "lib.gty:23:user=u", "lib.gty:27:user=u"}; !slices.Equal(got, want) {
		t.Errorf("rename of user: %q, want %q", got, want)
	}
	if got, want := s.rename("lib.gty", "fri|end := ", "f"), []string{"lib.gty:18:friend=f", "lib.gty:20:friend=f", "lib.gty:25:friend=f", "lib.gty:27:friend=f"}; !slices.Equal(got, want) {
		t.Errorf("rename of friend: %q, want %q", got, want)
	}
	if got, want := s.rename("lib.gty", "user?.A|ge", "Years"), []string{"lib.gty:23:Age=Years", "lib.gty:8:Age=Years"}; !slices.Equal(got, want) {
		t.Errorf("rename of Age: %q, want %q", got, want)
	}
	doc := map[string]any{"uri": s.uri("lib.gty")}
	tokens := s.tokens("lib.gty", doc)
	for line, want := range map[string][]string{
		"18": {"18:friend:variable", "18:user:parameter", "18:Friend:property", "18:Name:property", `18:"nobody":string`},
		"19": {"19:if:keyword", "19:user:parameter", "19:Admin:property"},
		"27": {"27:return:keyword", "27:find:function", "27:friend:variable", "27:Upper:method", "27:user:parameter", "27:Upper:method", "27:strings:namespace", "27:Repeat:function", `27:"-":string`, "27:age:variable"},
	} {
		if got := tokens[line]; !slices.Equal(got, want) {
			t.Errorf("semantic tokens: %q, want %q", got, want)
		}
	}
	if got := s.signature("lib.gty", `Repeat("-", |age)`); got != "Repeat(s string, count int) string: count int" {
		t.Errorf("signature: %q", got)
	}

	// The code while somebody writes it.
	for _, c := range []struct{ code, want string }{
		{"user?.|", "Friend"},
		{"user?.Fr|", "Friend"},
		{"user?.Friend?.|", "Upper"},
		{"find(friend)?.|", "Name"},
		{"if user?.|", "Admin"},
		{"if user?.| {\n\t}", "Admin"},
		{"age = user?.|", "Age"},
		{"age = user?.| ?? 2", "Age"},
		{"age = user?.Age ?? a|", "age"},
		{"age = user?.Age ?? user.|", "Age"},
		{"friend = user?.Name ?? strings.|", "ToLower"},
		{"names[user?.|]", "Name"},
	} {
		line, _, _ := strings.Cut(c.code, "|")
		code := strings.Replace(c.code, "|", "", 1)
		s.edit("lib.gty", "\tif age < 18 {\n", "\t"+code+"\n\tif age < 18 {\n")
		if items := s.complete("lib.gty", "\t"+line+"|"+strings.TrimPrefix(code, line)+"\n\tif age"); !slices.Contains(items, c.want) {
			t.Errorf("completion in %s: %q", c.code, items)
		}
		s.edit("lib.gty", "\t"+code+"\n\tif age < 18 {\n", "\tif age < 18 {\n")
	}
	s.wait("lib.gty")

	s.open("calls.gty")
	s.wait("calls.gty")
	for mark, want := range map[string]string{
		"Atoi(text) |?? 1":        "```goty\n?? int\n```\n\nThe value on the left, or the one on the right if the call returns an error, which is lost (a `?` returns it).",
		"LookupEnv(text) |??":     "```goty\n?? string\n```\n\nThe value on the left, or the one on the right if the last result of the call is false.",
		"user?.Parent(1) |?? ":    "```goty\n?? *User\n```\n\nThe value on the left, or the one on the right if there is a nil before a `?.`, or if the call returns an error, which is lost (a `?` returns it), or if the value is nil.",
		"os.Open(text) |?? file)": "```goty\n?? *os.File\n```\n\nThe value on the left, or the one on the right if the call returns an error, which is lost (a `?` returns it), or if the value is nil.",
		"a|ge := ":                "```go\nvar age int\n```",
		"strconv.At|oi(text) ??":  "func strconv.Atoi(s string) (int, error)",
		"user?.Par|ent(1)":        "func (u *User) Parent(n int) (*User, error)",
		"par|ent := ":             "var parent *User",
	} {
		if h := s.hover("calls.gty", mark); !strings.Contains(h, want) {
			t.Errorf("hover at %s:\n%q, want\n%q", mark, h, want)
		}
	}
	const last = "\ttakes(os.Open"
	for _, c := range []struct{ code, want string }{
		{"age = strconv.|", "Atoi"},
		{"age = strconv.| ?? 2", "Atoi"},
		{"age = strconv.Atoi(text) ?? a|", "age"},
		{"age = strconv.Atoi(text) ?? user.|", "Age"},
		{"age = strconv.Atoi(user.|) ?? 2", "Name"},
		{"shell = os.LookupEnv(shell) ?? strconv.|", "Itoa"},
		{"shell = (user?.Parent(1) ?? user).|", "Name"},
	} {
		line, rest, _ := strings.Cut(c.code, "|")
		s.edit("calls.gty", last, "\t"+line+rest+"\n"+last)
		if items := s.complete("calls.gty", "\t"+line+"|"+rest+"\n"+last); !slices.Contains(items, c.want) {
			t.Errorf("completion in %s: %q", c.code, items)
		}
		s.edit("calls.gty", "\t"+line+rest+"\n"+last, last)
	}
	s.wait("calls.gty")
	s.stop(served)
}

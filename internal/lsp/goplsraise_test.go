package lsp

import (
	"slices"
	"strings"
	"testing"
)

// TestGoplsRaise checks what an editor gets for a file with a "?" after a variant of an enum of
// errors.
func TestGoplsRaise(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"store/store.gty": `package store

// Error is what goes wrong in the store.
enum Error error {
	// NotFound is for what is not there.
	NotFound(kind string, id int) = $"{kind} {id} does not exist"
	Closed                        = "the store is closed"
}

// Count returns how many there are.
func Count(kind string) (int, Error) { return len(kind), nil }
`,
		"lib.gty": `package m

import (
	"strconv"

	"example.com/m/store"
)

type Item struct{ Name string }

// Get returns an item.
func Get(items map[int]Item, owners map[string]*Item, kind, text string) (string, error) {
	id := strconv.Atoi(text) ?? store.Error.Closed?
	item := items[id] ?? store.Error.NotFound("item", id)? "getting"
	price := match kind {
		"book" => 10,
		_      => store.Error.NotFound(kind, id)?,
	}
	half := if price > 5 { price / 2 } else { store.Error.Closed? }
	owners[kind] ??= store.Error.NotFound(kind, half)?
	count := store.Count(kind)? "counting"
	owner := owners[text] ?? panic($"no owner of {text}: {count}")
	owners[owner.Name] ??= panic("no owner")
	return item.Name, nil
}
`,
		"bad/bad.gty": `package bad

import "example.com/m/store"

type Wrong struct{}

func (*Wrong) Error() string { return "" }

func bad(m map[string]int, p *Wrong) (int, error) {
	n := store.Error.Closed?
	p?
	k := if len(m) > 0 { store.Error.Closed? } else { store.Error.NotFound("a", 1)? }
	return m["a"] ?? store.Error.NotFound("a")?, nil
}
`,
	})
	s.wait("bad/bad.gty",
		`bad/bad.gty:10:n: declared and not used: n`,
		`bad/bad.gty:10:store.Error.Closed?: store.Error.Closed? (no value) used as value`,
		`bad/bad.gty:11:p: cannot use ? on p (variable of type *Wrong): it is not a call, and its type is not error`,
		`bad/bad.gty:12:k: declared and not used: k`,
		`bad/bad.gty:12:if len(m) > 0 { store.Error.Closed? } else { store.Error.NotFound("a", 1)? }: the if expression has no value: none of its branches has one`,
		`bad/bad.gty:13:m["a"] ?? store.Error.NotFound("a")?: unreachable code`,
		`bad/bad.gty:13:: wrong number of data for store.Error.NotFound: have 1, want 2, as in store.Error.NotFound(kind, id)`)

	s.open("lib.gty")
	s.wait("lib.gty")
	for mark, want := range map[string]string{
		"i|d := ":                "var id int",
		"it|em := ":              "var item Item",
		"pri|ce := ":             "var price int",
		"ha|lf := ":              "var half int",
		"cou|nt := ":             "var count int",
		"own|er := ":             "var owner *Item",
		"Not|Found(\"item\"":     "NotFound is for what is not there.",
		"NotFound(\"item\", i|":  "var id int",
		"?? store.Er|ror.Closed": "Error is what goes wrong in the store.",
	} {
		if h := s.hover("lib.gty", mark); !strings.Contains(h, want) {
			t.Errorf("hover at %s: %q, want %q", mark, h, want)
		}
	}
	for mark, want := range map[string]string{
		"Atoi(text) |?? ":         "```goty\n?? int\n```\n\nThe value on the left. If the call returns an error, which is lost, the function returns the error on the right.",
		"items[id] |?? ":          "```goty\n?? Item\n```\n\nThe value on the left. If the map does not have the key, the function returns the error on the right.",
		"owners[kind] |??=":       "```goty\n??= *Item\n```\n\nThe left keeps its value. If the map does not have the key, or if the value is nil, the function returns the error on the right.",
		"owners[text] |?? ":       "```goty\n?? *Item\n```\n\nThe value on the left. If the map does not have the key, or if the value is nil, it panics.",
		"owners[owner.Name] |??=": "```goty\n??= *Item\n```\n\nThe left keeps its value. If the map does not have the key, or if the value is nil, it panics.",
	} {
		if h := s.hover("lib.gty", mark); h != want {
			t.Errorf("hover at %s:\n%q, want\n%q", mark, h, want)
		}
	}
	if got, want := s.rename("lib.gty", "i|d := ", "n"), []string{"lib.gty:13:id=n", "lib.gty:14:id=n", "lib.gty:14:id=n", "lib.gty:17:id=n"}; !slices.Equal(got, want) {
		t.Errorf("rename of id: %q, want %q", got, want)
	}

	// The code while somebody writes it.
	const after = "\treturn item.Name, nil\n"
	for _, c := range []struct{ code, want string }{
		{"_ = items[1] ?? store.Error.|", "NotFound"},
		{"_ = items[1] ?? store.Error.|?", "NotFound"},
		{"_ = items[1] ?? store.Error.NotFound(kind, |)?", "id"},
		{"_ = if id > 1 { id } else { store.Error.|? }", "Closed"},
		{"_ = match id { 1 => 2, _ => store.Error.|? }", "Closed"},
		{"store.Error.Closed? te|", "text"},
		{"store.Error.|?", "Closed"},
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

// TestGoplsEnumResult checks what an editor gets for functions whose last result is an enum of errors.
func TestGoplsEnumResult(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"store/store.gty": `package store

// Error is what goes wrong in the store.
enum Error error {
	Closed         = "the store is closed"
	Bad(err error) = $"bad number: {err:w}"
}

// Count returns how many there are.
func Count(kind string) (int, Error) {
	if kind == "" {
		Error.Closed?
	}
	return len(kind), nil
}

// Check tells whether n is right.
func Check(n int) Error { return nil }
`,
		"lib.gty": `package m

import (
	"strconv"

	"example.com/m/store"
)

// Total counts two kinds.
func Total(a, b, text string) (int, store.Error) {
	first := store.Count(a)?
	second := store.Count(b) ?? 0
	third := store.Count(b) ?? store.Error.Closed?
	limit := strconv.Atoi(text)? err => store.Error.Bad(err)
	store.Check(limit)?
	return first + second + third, nil
}
`,
		"bad/bad.gty": `package bad

import (
	"strconv"

	"example.com/m/store"
)

func bad(text string) (int, store.Error) {
	n := strconv.Atoi(text)?
	store.Check(n)? "checking"
	return n, nil
}
`,
	})
	s.wait("bad/bad.gty",
		`bad/bad.gty:10:strconv.Atoi(text): cannot use ? on strconv.Atoi(text) (value of type (int, error)): the function returns a value of type store.Error, and not any error (to say which one, write a function after the ?: err => ...)`,
		`bad/bad.gty:11:"checking": cannot use a string as the context of ?: it makes another error, and the function returns a value of type store.Error (to say which one, write a function: err => ...)`)

	s.open("lib.gty")
	s.wait("lib.gty")
	for mark, want := range map[string]string{
		"fir|st := ":      "var first int",
		"sec|ond := ":     "var second int",
		"thi|rd := ":      "var third int",
		"lim|it := ":      "var limit int",
		"text)? er|r =>":  "var err error",
		"store.Che|ck(":   "func store.Check(n int) store.Error",
		"store.Error.Ba|": "Bad",
	} {
		if h := s.hover("lib.gty", mark); !strings.Contains(h, want) {
			t.Errorf("hover at %s: %q, want %q", mark, h, want)
		}
	}
	for mark, want := range map[string]string{
		"Count(b) |?? 0":     "```goty\n?? int\n```\n\nThe value on the left, or the one on the right if the call returns an error, which is lost (a `?` returns it).",
		"Count(b) |?? store": "```goty\n?? int\n```\n\nThe value on the left. If the call returns an error, which is lost, the function returns the error on the right.",
	} {
		if h := s.hover("lib.gty", mark); h != want {
			t.Errorf("hover at %s:\n%q, want\n%q", mark, h, want)
		}
	}
	if got, want := s.rename("lib.gty", "fir|st := ", "n"), []string{"lib.gty:11:first=n", "lib.gty:16:first=n"}; !slices.Equal(got, want) {
		t.Errorf("rename of first: %q, want %q", got, want)
	}

	// The code while somebody writes it.
	const after = "\treturn first + "
	for _, c := range []struct{ code, want string }{
		{"store.Error.|?", "Closed"},
		{"_ = store.Count(te|)?", "text"},
		{"_ = store.Count(a) ?? fi|", "first"},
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

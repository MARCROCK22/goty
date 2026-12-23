package lsp

import (
	"slices"
	"strings"
	"testing"
)

const sqlSource = `package main

import "fmt"

// Extra is what a drink can have.
@[json, sql]
enum Extra int {
	Milk  @[json: "milk"] // of a cow
	Syrup @[sql: "syrup"]
	Ice
}

enum Size int { Small, Large }

func main() {
	var e Extra
	err := e.Scan("milk")
	v, _ := e.Value()
	fmt.Println(e, v, err, Size.Small)
}
`

// TestGoplsSQL checks what an editor gets for the enums that a database has as texts, in a file that does
// not import the packages that their methods need.
func TestGoplsSQL(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: sqlSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct{ mark, hover, def string }{
		{"json, sq|l]", "```goty\n@[sql]\n```\n\nIn a database, the values are the names of the variants", ""},
		{"Syrup @[sq|l", "```goty\n@[sql]\n```\n\nThe name of the variant in a database", ""},
		{"e.Sc|an(", "```go\nfunc (e *Extra) Scan(src any) error\n```", "x.gty:7:Extra"},
		{"e.Va|lue(", "```go\nfunc (e Extra) Value() (driver.Value, error)\n```", "x.gty:7:Extra"},
		{"v|, _ :=", "```go\nvar v driver.Value\n```", "x.gty:18:v"},
		{"enum Ex|tra", "```goty\n@[json, sql]\nenum Extra int {\n\tMilk  @[json: \"milk\"] // of a cow\n\tSyrup @[sql: \"syrup\"]\n\tIce\n}\n```", "x.gty:7:Extra"},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if c.def == "" {
			continue
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	if got := s.rename(name, "enum Ex|tra", "Topping"); !slices.Equal(got, []string{"x.gty:16:Extra=Topping", "x.gty:5:Extra=Topping", "x.gty:7:Extra=Topping"}) {
		t.Errorf("rename: %q", got)
	}
	params := s.params(name, "e.Sc|an(")
	params["newName"] = "Read"
	if m := s.request("textDocument/rename", params); !strings.Contains(string(m.Error), "goty-lsp cannot rename Scan: it is a method that the enum has without declaring it") {
		t.Errorf("rename of Scan: %s, %s", m.Result, m.Error)
	}
	if items := s.complete(name, "e.|Scan("); !slices.Contains(items, "Scan") || !slices.Contains(items, "Value") {
		t.Errorf("completions of the methods: %q", items)
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	// The names of a variant, those of the attributes that its enum has.
	for _, c := range []struct{ attrs, want string }{{"@[json, sql]\n", "json sql"}, {"@[sql]\n", "sql"}, {"@[json]\n", "json"}, {"", "json sql"}} {
		s.edit(name, "@[json, sql]\nenum Extra", c.attrs+"enum Extra")
		s.edit(name, "\tIce", "\tIce @[]")
		var got []string
		for _, label := range s.complete(name, "Ice @[|]") {
			if slices.Contains([]string{"json", "sql", "flag", "implements"}, label) {
				got = append(got, label)
			}
		}
		if !slices.Equal(got, strings.Fields(c.want)) {
			t.Errorf("completions of a variant of an enum with %q: %q, want %s", c.attrs, got, c.want)
		}
		s.edit(name, "\tIce @[]", "\tIce")
		s.edit(name, c.attrs+"enum Extra", "@[json, sql]\nenum Extra")
	}
	s.edit(name, "\tIce", "\tIce @[s]")
	if !s.accept(name, "Ice @[s|]", "sql") || !strings.Contains(s.texts[name], `Ice @[sql: "${1:ice}"]`) {
		t.Errorf("completion of sql:\n%s", s.texts[name])
	}
	s.edit(name, "${1:ice}", "syrup")
	s.wait(name, `x.gty:10:"syrup": variants Syrup and Ice have the same name in the database, "syrup"`)
	s.edit(name, "syrup\"]\n}", "ice\"]\n}")
	s.wait(name)

	// The attribute for an enum that did not have it, and away from the one that had it.
	s.edit(name, "enum Size", "@[sql]\nenum Size")
	s.edit(name, "err, Size.Small", "err, new(Size).Scan(1)")
	s.wait(name)
	s.edit(name, "@[json, sql]", "@[json]")
	s.wait(name, `x.gty:9:sql: "syrup": the attribute sql of a variant needs another one before the enum: @[sql]`, `x.gty:10:sql: "ice": the attribute sql of a variant needs another one before the enum: @[sql]`,
		"x.gty:18:Scan: e.Scan undefined (type Extra has no field or method Scan)", "x.gty:19:Value: e.Value undefined (type Extra has no field or method Value)")
	s.stop(served)
}

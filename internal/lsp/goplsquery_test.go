package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const queryFile = `package main

import (
	"context"
	"database/sql"
)

const columns = "id, name"

type user struct{ name string }

func find(ctx context.Context, db *sql.DB, u user, id int, order string) (*sql.Rows, error) {
	return db.QueryContext(ctx, $"select {columns} from users where id = {id:?} and name = {u.name:?} order by {order:s}")
}

func remove(db *sql.DB, id int, name string) error {
	db.Exec($"delete from users where id = {id}")?
	db.Exec($"delete from users where id = {id:$} and name = {name}")?
	return nil
}

func main() {}
`

// TestGoplsQueries checks what an editor gets for the arguments in a query of SQL.
func TestGoplsQueries(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: queryFile})
	s.open(name)
	const needs = "a value in a query needs a format: {%:?}, or {%:$} for Postgres, makes it an argument, and {%:s} writes it in the text"
	message := func(x string) string { return strings.ReplaceAll(needs, "%", x) }
	s.wait(name, "x.gty:17:id: "+message("id"), "x.gty:18:name: "+message("name"))

	for _, c := range []struct {
		mark, hover, def string
	}{
		{"{i|d:?}", "```go\nvar id int\n```", "x.gty:12:id"},
		{"{u.na|me:?}", "```go\nfield name string\n```", "x.gty:10:name"},
		{"{col|umns}", "```go\nconst columns untyped string", "x.gty:8:columns"},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q", c.mark, got)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	if got, want := s.rename(name, "{i|d:?}", "key"), []string{"x.gty:12:id=key", "x.gty:13:id=key"}; !slices.Equal(got, want) {
		t.Errorf("rename: %q", got)
	}
	s.edit(name, "{u.name:?}", "{u.:?}")
	if items := s.complete(name, "{u.|:?}"); !slices.Contains(items, "name") {
		t.Errorf("completions: %q", items)
	}
	s.edit(name, "{u.:?}", "{u.name:?}")

	// The actions that make an argument of a value: with the format of the others.
	const title = "Send the value as an argument: "
	actions := func(mark, x string) map[string]json.RawMessage {
		diag := map[string]any{"range": textRange{s.at(name, mark), s.at(name, mark)}, "code": "InvalidCall", "source": "compiler", "message": message(x)}
		return s.actions(name, mark, mark, diag)
	}
	if list := actions("= {|name}", "name"); list[title+"{name:$}"] == nil || list[title+"{name:?}"] != nil {
		t.Errorf("actions in a query with $: %q", list)
	} else {
		s.apply(list[title+"{name:$}"])
	}
	if list := actions("= {|id}", "id"); list[title+"{id:$}"] == nil || list[title+"{id:?}"] == nil {
		t.Errorf("actions in a query without arguments: %q", list)
	} else {
		s.apply(list[title+"{id:?}"])
	}
	if want := strings.NewReplacer("{id}", "{id:?}", "{name}", "{name:$}").Replace(queryFile); s.texts[name] != want {
		t.Errorf("with the actions:\n%s", s.texts[name])
	}
	s.wait(name)
	s.stop(served)
}

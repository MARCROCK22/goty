package lsp

import (
	"slices"
	"strings"
	"testing"
)

const resultsSource = `package main

import "fmt"

enum State { Idle; Running(speed int); Done }

enum Event { Start; Stop }

func next(s State) (State, Event) { return s, Event.Stop }

func step(s State) State {
	return match next(s) {
		(State.Idle, Event.Start) => State.Running(1)
		(State.Running(n), Event.Start) => State.Running(n + 1)
		(State.Running, Event.Stop) => State.Done
		(state, _) => state
	}
}

func try(s State) (string, error) {
	return match (load(s)? "loading") { (Event.Start, name) => name, (event, _) => fmt.Sprint(event) }, nil
}

func load(s State) (Event, string, error) { return Event.Start, fmt.Sprint(s), nil }

func main() { fmt.Println(step(State.Idle)); fmt.Println(try(State.Done)) }
`

// TestGoplsResults checks what an editor gets for a match on a call with several results.
func TestGoplsResults(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: resultsSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"(State.Id|le, Event.Start) =>", "```goty\nState.Idle\n```", "x.gty:5:Idle", nil},
		{"(State.Idle, Event.St|art) =>", "```goty\nEvent.Start = 0\n```", "x.gty:7:Start", nil},
		{"match ne|xt(s)", "```go\nfunc next(s State) (State, Event)\n```", "x.gty:9:next", nil},
		{"Running(|n)", "```go\nvar n int\n```", "x.gty:14:n", []string{"x.gty:14:n", "x.gty:14:n"}},
		{"=> st|ate\n", "```go\nvar state State\n```", "x.gty:16:state", []string{"x.gty:16:state", "x.gty:16:state"}},
		{"=> na|me,", "```go\nvar name string\n```", "x.gty:21:name", []string{"x.gty:21:name", "x.gty:21:name"}},
		{"(ev|ent, _)", "```go\nvar event Event\n```", "x.gty:21:event", []string{"x.gty:21:event", "x.gty:21:event"}},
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
	if got := s.rename(name, "=> st|ate\n", "old"); !slices.Equal(got, []string{"x.gty:16:state=old", "x.gty:16:state=old"}) {
		t.Errorf("rename: %q", got)
	}

	// The variants for each result, without those that other arms have for any of the others.
	check := func(mark string, want ...string) {
		t.Helper()
		if own, all := s.items(name, mark); !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		} else if slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q", mark, all)
		}
	}
	s.edit(name, "\t\t(state, _) => state\n", "\t\t(state, Event.Stop) => state\n\t\t(, )\n")
	check("\t\t(|, )\n", "State.Idle: State.Idle", "State.Running: State.Running(${1:speed})", "State.Done: State.Done")
	check("\t\t(, |)\n", "Event.Start: Event.Start") // (state, Event.Stop) has the other one
	s.edit(name, "\t\t(, )\n", "\t\t(State., )\n")
	check("\t\t(State.|, )\n", "Idle: Idle", "Running: Running(${1:speed})", "Done: Done")
	s.edit(name, "\t\t(state, Event.Stop) => state\n\t\t(State., )\n", "\t\t_ => s\n")
	s.wait(name)

	// Errors, once each.
	s.edit(name, "\t\t_ => s\n", "\t\t(_, _, _) => s\n")
	s.wait(name, "x.gty:16:(_, _, _): (_, _, _) has 3 patterns, but the match has 2 values")
	s.edit(name, "\t\t(_, _, _) => s\n", "")
	s.wait(name, "x.gty:12:match next(s): match is not exhaustive: missing (State.Idle, Event.Stop), (State.Done, _)")
	const title = "Add the missing cases"
	action := s.actions(name, "match |next(s)", "match |next(s)")[title]
	if action == nil {
		t.Fatal("no action")
	}
	s.apply(action)
	s.wait(name)
	text := s.texts[name]
	if want := "\t\t(State.Running, Event.Stop) => State.Done\n\t\t(State.Idle, Event.Stop) => panic(\"unimplemented\"),\n\t\t(State.Done, _) => panic(\"unimplemented\"),\n\t}"; !strings.Contains(text, want) {
		t.Errorf("no %q in\n%s", want, text)
	}
	s.stop(served)
}

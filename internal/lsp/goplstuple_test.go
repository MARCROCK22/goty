package lsp

import (
	"slices"
	"strings"
	"testing"
)

const tupleSource = `package main

import "fmt"

enum State { Idle; Running(speed int); Done }

enum Event { Start; Stop }

func step(s State, e Event) State {
	return match (s, e) {
		(State.Idle, Event.Start) => State.Running(1)
		(State.Running(n int), Event.Start) => State.Running(n + 1)
		(State.Running, Event.Stop) => State.Done
		(_, _) => s
	}
}

func main() { fmt.Println(step(State.Idle, Event.Start)) }
`

// TestGoplsTuplePatterns checks what an editor gets for a match on several
// values.
func TestGoplsTuplePatterns(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: tupleSource})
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
		{"Running(|n int)", "```go\nvar n int\n```", "x.gty:12:n", []string{"x.gty:12:n", "x.gty:12:n"}},
		{"Running(|n + 1)", "```go\nvar n int\n```", "x.gty:12:n", []string{"x.gty:12:n", "x.gty:12:n"}},
		{"match (|s, e)", "```go\nvar s State\n```", "x.gty:9:s", nil},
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
	if got := s.rename(name, "Running(|n int)", "count"); !slices.Equal(got, []string{"x.gty:12:n=count", "x.gty:12:n=count"}) {
		t.Errorf("rename: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	want := []string{"12:State:type", "12:Running:type", "12:n:variable", "12:int:type", "12:Event:type", "12:Start:variable", "12:State:type", "12:Running:type", "12:n:variable", "12:+:operator", "12:1:number"}
	if !slices.Equal(tokens["12"], want) {
		t.Errorf("semantic tokens: %q", tokens["12"])
	}

	// The variants for each value, without those that other arms have for
	// any of the others.
	check := func(mark string, want ...string) {
		t.Helper()
		if own, all := s.items(name, mark); !slices.Equal(own, want) {
			t.Errorf("completions at %s: %q, want %q", mark, own, want)
		} else if slices.ContainsFunc(all, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q", mark, all)
		}
	}
	check("(State.Id|le, Event.Start) =>", "Idle: Idle", "Running: Running(${1:speed})", "Done: Done")
	s.edit(name, "\t\t(_, _) => s\n", "\t\t(_, Event.Stop) => s\n\t\t(, )\n")
	check("\t\t(|, )\n", "State.Idle: State.Idle", "State.Running: State.Running(${1:speed})", "State.Done: State.Done")
	check("\t\t(, |)\n", "Event.Start: Event.Start") // (_, Event.Stop) has the other one
	s.edit(name, "\t\t(, )\n", "\t\t(State., )\n")
	check("\t\t(State.|, )\n", "Idle: Idle", "Running: Running(${1:speed})", "Done: Done")
	s.edit(name, "\t\t(State., )\n", "\t\t(State.Done, E)\n")
	check("\t\t(State.Done, E|)\n", "Event.Start: Event.Start")
	// Before a comma, a pattern in parentheses is for the first value.
	s.edit(name, "\t\t(State.Done, E)\n", "\t\t(Sta)\n")
	check("\t\t(Sta|)\n", "State.Idle: State.Idle", "State.Running: State.Running(${1:speed})", "State.Done: State.Done")
	s.edit(name, "\t\t(Sta)\n", "\t\t(State.) => s\n")
	check("\t\t(State.|) => s\n", "Idle: Idle", "Running: Running(${1:speed})", "Done: Done")
	s.edit(name, "\t\t(_, Event.Stop) => s\n\t\t(State.) => s\n", "\t\t(_, _) => s\n")
	s.wait(name)

	// An arm whose pattern has an error does not make the others unreachable.
	s.edit(name, "(State.Running, Event.Stop) =>", "(State.Running, Event.Stop, 1) =>")
	s.wait(name, "x.gty:13:(State.Running, Event.Stop, 1): (State.Running, Event.Stop, 1) has 3 patterns, but the match has 2 values")
	s.edit(name, "(State.Running, Event.Stop, 1) =>", "(State.Running, Event.Stop) =>")
	s.wait(name)

	// Errors, once each.
	s.edit(name, "(_, _) => s", "(_, _, _) => s")
	s.wait(name, "x.gty:14:(_, _, _): (_, _, _) has 3 patterns, but the match has 2 values")
	s.edit(name, "(_, _, _) => s", "_ => s")
	s.wait(name)
	s.edit(name, "\t\t_ => s\n", "")
	s.wait(name, "x.gty:10:match (s, e): match is not exhaustive: missing (State.Idle, Event.Stop), (State.Done, _)")
	const title = "Add the missing cases"
	action := s.actions(name, "match |(s, e)", "match |(s, e)")[title]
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

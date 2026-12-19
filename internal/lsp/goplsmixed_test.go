package lsp

import (
	"slices"
	"strings"
	"testing"
)

// TestGoplsMixed checks what an editor gets in a .go file of a Go project for
// what its .gty files declare, and the other way around.
func TestGoplsMixed(t *testing.T) {
	const main = `package main

import (
	"fmt"

	"example.com/shop/store"
)

func main() {
	items := []store.Item{{Name: "pen"}}
	fmt.Println(store.Summary(items), items[0].Status() == store.StatusLow)
}
`
	s, served := startGotySession(t, map[string]string{
		"go.mod":         "module example.com/shop\n\ngo 1.27\n",
		"cmd/app/app.go": main,
		"store/store.go": `package store

// Item is declared in Go.
type Item struct {
	Name  string
	Stock int
}

// Summary calls a function written in goty.
func Summary(items []Item) string { return describe(items) }
`,
		"store/describe.gty": `package store

// Status tells how many there are.
enum Status {
	Empty
	Low
	Plenty
}

// Status returns the one of the item.
func (i Item) Status() Status {
	return if i.Stock == 0 { Status.Empty } else if i.Stock < 5 { Status.Low } else { Status.Plenty }
}

func describe(items []Item) string {
	text := ""
	for _, i := range items {
		text += $"{i.Name}: {i.Status()}\n"
	}
	return text
}
`,
		"greet/greet.gty": `package greet

// Hello greets somebody.
func Hello(name string) string { return $"Hello, {name}!" }
`,
	})
	s.open("cmd/app/app.go")
	s.open("store/store.go")
	s.wait("cmd/app/app.go")

	const call = "\tfmt.Println(store.Summary"
	for _, test := range []struct {
		code string
		want []string
	}{
		{"store.|", []string{"Status", "StatusLow", "StatusPlenty", "Item", "Summary"}},
		{"items[0].|", []string{"Status", "Name", "Stock"}},
		{"_ = items[0].Status() == |", []string{"store.StatusEmpty", "store.StatusLow"}},
		{"fmt.Println(greet.|)", []string{"Hello"}}, // it is not imported yet
	} {
		before, after, _ := strings.Cut(test.code, "|")
		s.edit("cmd/app/app.go", call, "\t"+before+after+"\n"+call)
		items := s.complete("cmd/app/app.go", "\t"+before+"|"+after+"\n"+call)
		for _, want := range test.want {
			if !slices.Contains(items, want) {
				t.Errorf("completion in %s: %q, want %s", test.code, items, want)
			}
		}
		s.edit("cmd/app/app.go", "\t"+before+after+"\n"+call, call)
	}
	if items := s.complete("store/store.go", "return desc|ribe"); !slices.Contains(items, "describe") {
		t.Errorf("completion in a file of the same package: %q", items)
	}
	if h := s.hover("cmd/app/app.go", "items[0].Sta|tus"); !strings.Contains(h, "Status returns the one of the item.") {
		t.Errorf("hover: %q", h)
	}
	for mark, want := range map[string]string{
		"items[0].Sta|tus":   "store/describe.gty:11:Status",
		"store.Status|Low":   "store/describe.gty:6:Low",
		"store.Sum|mary(":    "store/store.go:10:Summary",
		"[]store.It|em{{Nam": "store/store.go:4:Item",
	} {
		if got := s.places("textDocument/definition", s.params("cmd/app/app.go", mark)); !slices.Equal(got, []string{want}) {
			t.Errorf("definition at %s: %q, want %s", mark, got, want)
		}
	}

	// From goty to Go, and a change that is not saved.
	s.open("store/describe.gty")
	s.wait("store/describe.gty")
	if items := s.complete("store/describe.gty", "{i.|Name}"); !slices.Contains(items, "Stock") {
		t.Errorf("completion in a .gty file: %q", items)
	}
	if got, want := s.rename("store/store.go", "Sto|ck int", "Count"), 3; len(got) != want {
		t.Errorf("rename of Stock: %q, want %d places", got, want)
	}
	s.edit("store/describe.gty", "Plenty\n", "Plenty\n\tLots\n")
	s.edit("cmd/app/app.go", "store.StatusLow", "store.StatusLots")
	s.wait("cmd/app/app.go")
	s.stop(served)
}

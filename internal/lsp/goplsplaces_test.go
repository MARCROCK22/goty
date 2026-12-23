package lsp

import (
	"slices"
	"strings"
	"testing"
)

const placesSource = `package main

import (
	"errors"
	"fmt"
	"net/url"
)

enum Shape {
	Circle(rad float64)
	Rect(wid, hei float64)
}

type Conf struct{ On, Off bool }

func area(shape Shape) float64 {
	return match shape {
		Shape.Circle(rr) if rr > 1 => rr * 2,
		Shape.Circle(rr) => rr * 3,
		Shape.Rect(ww, _) if ww > 1 => ww,
		Shape.Rect(ww, hh) => ww * hh,
	}
}

func kind(list []int, conf *Conf, err error) string {
	yes := list is [1, ...]
	if list is [_, 2] || yes {
		return "list"
	}
	if conf?.On && conf != nil && conf.Off {
		return "conf"
	}
	match err {
		errors.ErrUnsupported => { return "unsupported" }
		_ => fmt.Printf($"{err}\n")
	}
	return "other"
}

func link(url string) any {
	u := if url != "" { parse() } else { nil }
	return u
}

func parse() *url.URL { return nil }

func main() {
	fmt.Println(area(Shape.Circle(1)), kind(nil, nil, nil), link(""))
}
`

// TestGoplsPlaces checks what an editor gets for names that the translation has several
// times, or that it does not need: a value that each test reads, what two arms of a variant
// have, a condition that another one says, and a type whose name a parameter hides.
func TestGoplsPlaces(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: placesSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string // "" if it is in another module
	}{
		{"yes := |list is", "```go\nvar list []int", "x.gty:25:list"},
		{"yes := li|st is", "```go\nvar list []int", "x.gty:25:list"},
		{"if li|st is", "```go\nvar list []int", "x.gty:25:list"},
		{"match er|r {", "```go\nvar err error", "x.gty:25:err"},
		{"con|f != nil", "```go\nvar conf *Conf", "x.gty:25:conf"},
		{"Circle(r|r) if", "```go\nvar rr float64", "x.gty:18:rr"},
		{"Circle(r|r) =>", "```go\nvar rr float64", "x.gty:19:rr"},
		{"r|r * 3", "```go\nvar rr float64", "x.gty:19:rr"},
		{"Shape.Re|ct(ww, hh)", "```goty\nShape.Rect(wid, hei float64)", "x.gty:11:Rect"},
		{"fmt.Pri|ntf(", "```go\nfunc fmt.Printf(", ""},
		{"|u := if", "```go\nvar u *url.URL\n", "x.gty:41:u"},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); c.def != "" && !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}

	for _, c := range []struct {
		mark, name string
		want       []string
	}{
		{"yes := li|st is", "xs", []string{"x.gty:25:list=xs", "x.gty:26:list=xs", "x.gty:27:list=xs"}},
		{"con|f *Conf", "c", []string{"x.gty:25:conf=c", "x.gty:30:conf=c", "x.gty:30:conf=c", "x.gty:30:conf=c"}},
		{"Circle(r|r) if", "r", []string{"x.gty:18:rr=r", "x.gty:18:rr=r", "x.gty:18:rr=r"}},
		{"Circle(r|r) =>", "r", []string{"x.gty:19:rr=r", "x.gty:19:rr=r"}},
		{"Cir|cle(rad", "Disc", []string{"x.gty:10:Circle=Disc", "x.gty:18:Circle=Disc", "x.gty:19:Circle=Disc", "x.gty:48:Circle=Disc"}},
		{"Re|ct(wid", "Box", []string{"x.gty:11:Rect=Box", "x.gty:20:Rect=Box", "x.gty:21:Rect=Box"}},
	} {
		if got := s.rename(name, c.mark, c.name); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q, want %q", c.mark, got, c.want)
		}
	}
	s.stop(served)
}

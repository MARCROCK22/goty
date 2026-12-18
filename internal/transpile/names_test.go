package transpile

import (
	"go/token"
	"reflect"
	"testing"
)

func TestNames(t *testing.T) {
	src := Parse(token.NewFileSet(), "/x.goty", []byte(`package p

import (
	"fmt"
	lv "m/levels"
	"m/shapes"
)

enum Color { Red, Green }

type (
	L = lv.Level
	O[T any] = (shapes.Option[T])
	N int
)

func (l *L) Print() { fmt.Println(L.Warn, (lv.Kind).Big, shapes.Opt[int].Some(1), l.name, l.Name) }

func f() {
	type S = shapes.Shape
	var _ = S.Circle(2)
	g().X.Y()
}
`))
	if src.Err != nil {
		t.Fatal(src.Err)
	}
	want := &Names{
		Enums:   []string{"Color"},
		Aliases: []Alias{{"L", "Level"}, {"O", "Option"}, {"S", "Shape"}},
		Uses:    []string{"Kind", "L", "Opt", "S", "l"},
	}
	got := src.Names()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if again := ParseNames(got.String()); !reflect.DeepEqual(again, want) {
		t.Errorf("ParseNames returns %v, want %v", again, want)
	}
	if n := ParseNames(new(Names).String()); n.Enums != nil && len(n.Enums)+len(n.Aliases)+len(n.Uses) > 0 {
		t.Errorf("ParseNames returns %v for nothing", n)
	}
}

func TestEnums(t *testing.T) {
	files := []*Names{
		{Aliases: []Alias{{"C", "B"}, {"X", "Y"}}},
		{Aliases: []Alias{{"B", "A"}}},
		{Enums: []string{"A"}, Uses: []string{"D"}},
		{Uses: []string{"C", "D"}},
	}
	enums := Enums(files)
	if want := map[string]bool{"A": true, "B": true, "C": true}; !reflect.DeepEqual(enums, want) {
		t.Errorf("the enums are %v, want %v", enums, want)
	}
	if files[2].Use(enums) || !files[3].Use(enums) {
		t.Error("only the last file uses enums")
	}
}

func TestGoAliases(t *testing.T) {
	got := GoAliases([]byte(`package p

// The type X = Y is in a comment.
type A = levels.Level // one
type B int
	type C=Level
type (
	D = ( levels.Level )
	E struct {
		mytype = string
	}
	F[T, U any] = Option[T]
)
type G [2]int
type H = []Level
var typed = Level

type`)).Aliases
	want := []Alias{{"A", "Level"}, {"C", "Level"}, {"D", "Level"}, {"mytype", "string"}, {"F", "Option"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

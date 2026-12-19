package transpile

import (
	"go/token"
	"reflect"
	"slices"
	"testing"
)

func TestNames(t *testing.T) {
	src := Parse(token.NewFileSet(), "/x.gty", []byte(`package p

import (
	"fmt"
	lv "m/levels"
	"m/other"
	"m/shapes"
	"m/unused"
)

enum Color { Red, Green }

enum Opt[T any] { Some(v T), None }

type (
	L = lv.Level
	O[T any] = (shapes.Option[T])
	N int
)

func (l *L) Print() { fmt.Println(L.Warn, (lv.Kind).Big, shapes.Opt[int].Some(1), l.name, l.Name) }

func f() {
	type S = shapes.Shape
	var _ = S.Circle(2)
	other.Do()
	g().X.Y()
}
`))
	if src.Err != nil {
		t.Fatal(src.Err)
	}
	want := &Names{
		Enums:   []string{"Color", "Opt"},
		Generic: []string{"Opt"},
		Aliases: []Alias{{"L", "lv", "Level"}, {"O", "shapes", "Option"}, {"S", "shapes", "Shape"}},
		Uses:    []string{"Kind", "L", "Opt", "S", "l"},
		Imports: []string{"m/levels", "m/shapes"},
	}
	got := src.Names()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if again := ParseNames(got.String()); !reflect.DeepEqual(again, want) {
		t.Errorf("ParseNames returns %v, want %v", again, want)
	}
	if n := ParseNames(new(Names).String()); !reflect.DeepEqual(n, new(Names)) {
		t.Errorf("ParseNames returns %v for nothing", n)
	}
}

func TestEnums(t *testing.T) {
	files := []*Names{
		{Aliases: []Alias{{"C", "", "B"}, {"X", "p", "Y"}}},
		{Aliases: []Alias{{"B", "q", "A"}}},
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
	want := []Alias{{"A", "levels", "Level"}, {"C", "", "Level"}, {"D", "levels", "Level"}, {"mytype", "", "string"}, {"F", "", "Option"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestImports checks which imports of a file can name the enums that it uses.
func TestImports(t *testing.T) {
	const header = `package p

import (
	"C"
	"unsafe"
	"m/a"
	"gopkg.in/b.v3"
	c "m/c"
	. "m/d"
	_ "m/e"
)

`
	for _, test := range []struct {
		goty bool
		body string
		want []string
	}{
		{true, "var _ = 1", []string{"m/d"}},
		{true, "var _ = a.Name", []string{"m/d"}},
		{true, "var _ = a.Level.High", []string{"m/a", "m/d"}},
		{true, "var _ = c.Opt[int].Some(1)", []string{"m/c", "m/d"}},
		{true, "var _ = b.Level.High", []string{"gopkg.in/b.v3", "m/a", "m/d"}},
		{true, "type L = (c.Level)", []string{"m/c", "m/d"}},
		{false, "type L = c.Level", []string{"m/c", "m/d"}},
		{false, "type L = b.Level", []string{"gopkg.in/b.v3", "m/a", "m/d"}},
		{false, "type L = Level", []string{"m/d"}},
		{false, "var _ = a.Level.High", nil},
	} {
		var names *Names
		if test.goty {
			names = Parse(token.NewFileSet(), "/x.gty", []byte(header+test.body)).Names()
		} else {
			names = GoAliases([]byte(header + test.body))
		}
		if !slices.Equal(names.Imports, test.want) {
			t.Errorf("%s: the imports are %q, want %q", test.body, names.Imports, test.want)
		}
	}
}

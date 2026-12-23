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
	"m/third"
	"m/unused"
)

enum Color { Red, Green_ }

enum Opt[T any] { Some(v T), None }

type Patch struct { Name? string; Age int; Tags? []string }

type (
	L = lv.Level
	O[T any] = (shapes.Option[T])
	@[implements: fmt.Stringer] N int
)

func (l *L) Print() { fmt.Println(L.Warn, (lv.Kind).Big, shapes.Opt[int].Some(1), l.name, l.Name) }

func f() {
	type S = shapes.Shape
	var _ = S.Circle(2)
	other.Do()
	g().X.Y()
	_, _ = third.LevelWarn__, third.Level
}

func dial(host string, port, retries int, name string = "", wait int = 1, more ...int) {}
func (N) Do(func(int) int, N) {}
func (N) Send(s string, n int = 1) { dial("a", 1, 2); (dial)("b", 1, 2, 3); (N.Do[int])(1)(2); x[0](3); f(xs...) }
`))
	if src.Err != nil {
		t.Fatal(src.Err)
	}
	want := &Names{
		Enums:   []string{"Color", "Opt"},
		Generic: []string{"Opt"},
		Aliases: []Alias{{"L", "lv", "Level"}, {"O", "shapes", "Option"}, {"S", "shapes", "Shape"}},
		Uses:    []string{"Kind", "L", "N", "Opt", "S", "l"},
		Imports: []string{"m/levels", "m/shapes", "m/third"},
		Funcs:   []string{"?Name", "?Tags", "dial/3", "dial/4", "Send/1", FieldsCall, AttributesCall},
		Calls: []string{"?Big", "?Circle", "?Do", "?Kind", "?Level", "?LevelWarn__", "?Name", "?Opt", "?Option", "?Println", "?Shape", "?Some", "?Stringer", "?Warn", "?X", "?Y", "?name",
			"Circle/1", "Do/0", "Do/1", "Println/5", "Some/1", "Y/0", "dial/3", "dial/4", "f/1", "g/0", "x/1"},

		Variants: []string{"ColorRed", "ColorGreen", "isOpt", "OptSome", "OptNone"},
		MayBe:    []string{"LevelWarn"},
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

// TestFieldNames checks which files have to be type-checked for the fields that are
// required or have default values.
func TestFieldNames(t *testing.T) {
	for _, test := range []struct {
		code          string
		declares, has bool
	}{
		{"type T struct { A int }", false, false},
		{"type T struct { A int = 1 }", true, false},
		{"type T struct { A int @[required] }", true, false},
		{"type T struct { A? int }", true, false},
		{"type T []struct { A struct { B int = 1 } }", true, false},
		{"func f(a int = 1) {}", false, false},
		{"func f() { type T struct { A int = 1 } }", true, false},
		{"var t T", false, false},
		{"var t = T{}", false, true},
		{"var t = &p.T{A: 1}", false, true},
		{"var t = T[int]{}", false, true},
		{"var t = []T{{}}", false, true},
		{"var t = map[string]*p.T{}", false, false},
		{"var t = map[string]*p.T{\"a\": {}}", false, true},
		{"var t = map[T]int{{}: 1}", false, true},
		{"var t = [][2](T){{{}}}", false, true},
		{"var t = [][2](T){{x, y}, {0: x}}", false, false},
		{"var t = copy{}", false, true}, // another type in the package can have the name
		{"var t = &error{}", false, true},
		{"var t = []error{{}}", false, true},
		{"var t = []error{nil, e}", false, false},
		{"var t = [][]int{{1}, {2}}", false, false},
		{"var t = struct { T }{}", false, true},
		{"var t = struct { A int = 1 }{}", true, true},
		{"var t = struct { A T }{}", false, false},
		{"var t = []struct { name string; want int }{{}}", false, false},
		{"var t = []string{}", false, false},
		{"var t = map[string][]int{}", false, false},
		{"var t = []func(T){}", false, false},
	} {
		src := Parse(token.NewFileSet(), "/x.gty", []byte("package p\n\n"+test.code))
		if src.Err != nil {
			t.Errorf("%s: %v", test.code, src.Err)
			continue
		}
		n := src.Names()
		if declares, has := slices.Contains(n.Funcs, "{}"), slices.Contains(n.Calls, "{}"); declares != test.declares || has != test.has {
			t.Errorf("%s: it declares fields: %t, it has literals: %t", test.code, declares, has)
		}
		if n.Matter() != (n.Funcs != nil) || n.Use(Enums([]*Names{{Funcs: []string{"{}"}}})) != test.has {
			t.Errorf("%s: it has %v", test.code, n)
		}
	}
}

func TestEnums(t *testing.T) {
	files := []*Names{
		{Aliases: []Alias{{"C", "", "B"}, {"X", "p", "Y"}}},
		{Aliases: []Alias{{"B", "q", "A"}}},
		{Enums: []string{"A"}, Uses: []string{"D"}, Calls: []string{"f/1", "f/4"}},
		{Uses: []string{"C", "D"}},
		{Funcs: []string{"f/2", "f/3"}, Calls: []string{"f/3"}},
		{Variants: []string{"AOne"}, MayBe: []string{"ATwo"}},
		{MayBe: []string{"ATwo", "AOne"}},
	}
	enums := Enums(files)
	if want := map[string]bool{"A": true, "B": true, "C": true, "f/2": true, "f/3": true, "AOne": true}; !reflect.DeepEqual(enums, want) {
		t.Errorf("the enums are %v, want %v", enums, want)
	}
	for i, want := range []bool{false, false, false, true, true, false, true} {
		if files[i].Use(enums) != want {
			t.Errorf("file %d uses enums, or default values: %t", i, !want)
		}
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

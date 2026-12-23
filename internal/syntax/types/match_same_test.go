package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const samePrelude = `package p

enum Shape {
	Circle(r float64)
	Square(side float64)
	Rect(w, h float64)
	Dots(n int)
	Empty
}

enum Option[T any] { Some(value T), None }

enum Fail error {
	Missing(name string) = $"no {name}"
	Taken(name string, by string) = $"{name} is of {by}"
}

type Length float64

type user struct{ Name string; Boss *user }

type list []list

var (
	sh  Shape
	osh Option[Shape]
	v   any
	e   error
	s   string
	ss  []string
	n   int
	f   float64
	c   bool
	u   *user
	l   list
)

`

// TestSameVariables checks the variables of an arm with several patterns: they are the same ones in all of
// them, with the same types.
func TestSameVariables(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`f = match sh { Shape.Circle(r), Shape.Square(r) => r * 2, _ => 0 }`, ""},
		{`f = match sh { Shape.Circle(r), Shape.Square(r), Shape.Rect(r, _) if r > 1 => r * 2, _ => 0 }`, ""},
		{`f = match (sh, osh) { (Shape.Circle(r), _), (_, Option.Some(Shape.Circle(r))) if r > 1 => r, _ => 0 }`, ""},
		{`f = match sh { Shape.Circle(r float64), Shape.Square(r) => r, _ => 0 }`, ""},
		{`f = match osh { Option.Some(Shape.Circle(r)), Option.Some(Shape.Square(r)) => r, _ => 0 }`, ""},
		{`s = match e { Fail.Missing(name), Fail.Taken(name, _) => name, _ => "" }`, ""},
		{`s = match s { $"/users/{id}", $"/people/{id}" => id, _ => "" }`, ""},
		{`s = match ss { ["add", x], ["new", x, ...], [x] => x, _ => "" }`, ""},
		{`s = match (s, ss) { (x, []), ("a", [x]) => x, _ => "" }`, ""},
		{`s = match v { user{Name: x}, (x string), $"{x}" => x, _ => "" }`, "1:42: duplicate pattern $\"{x}\" in match expression; 1:30: \tprevious pattern"},
		{`s = match v { user{Name: x}, (x string) => x, _ => "" }`, ""},
		{`s = match u { user{Boss: user{Name: x}}, user{Name: x} => x, nil => "" }`, ""},
		{`l = match l { [x], x => x }`, ""},
		{`match sh { Shape.Circle(r), Shape.Square(r) => { r := r; _ = r }, _ => {} }`, ""},

		{`f = match sh { Shape.Rect(a, b), Shape.Rect(b, a) if a > b => a, _ => 0 }`, "1:34: duplicate pattern Shape.Rect in match expression; 1:16: \tprevious pattern"}, // the variables are those of the first one
		{`f = match sh { Shape.Circle(r), Shape.Square(s) => 1, _ => 0 }`, `1:29: r is not in Shape.Square(s): all the patterns of an arm have the same variables; 1:46: s is not in Shape.Circle(r): all the patterns of an arm have the same variables`},
		{`f = match sh { Shape.Circle(r), Shape.Square(r), Shape.Empty => r, _ => 0 }`, `1:29: r is not in Shape.Empty: all the patterns of an arm have the same variables`},
		{`f = match sh { Shape.Empty, Shape.Circle(r) => r, _ => 0 }`, `1:42: r is not in Shape.Empty: all the patterns of an arm have the same variables`},
		{`f = match sh { Shape.Circle(r), Shape.Square(_) => r, _ => 0 }`, `1:29: r is not in Shape.Square(_): all the patterns of an arm have the same variables`},
		{`_ = match sh { Shape.Circle(r), Shape.Dots(r) => 1, _ => 0 }`, `1:44: r has type int in this pattern, and float64 in another one of its arm; 1:29: declared and not used: r`},
		{`_ = match sh { Shape.Circle(r), r => 1 }`, `1:33: r has type Shape in this pattern, and float64 in another one of its arm; 1:29: declared and not used: r`},
		{`_ = match v { (n int), (n float64) => n, _ => nil }`, `1:25: n has type float64 in this pattern, and int in another one of its arm; 1:5: the arms of the match expression have different types: int and nil`},
		{`f = match sh { Shape.Circle(r), Shape.Square(r) => 1, _ => 0 }`, `1:29: declared and not used: r`},
		{`f = match sh { Shape.Circle(r), Shape.Rect(r, r) => r, _ => 0 }`, `1:47: r redeclared in this block; 1:29: 	other declaration of r`},
		{`f = match sh { Shape.Rect(r, r), Shape.Circle(r) => r, _ => 0 }`, `1:30: r redeclared in this block; 1:27: 	other declaration of r`},
		{`f = match sh { Shape.Circle(r, 1), Shape.Square(x) => 1, _ => 0 }`, `1:33: Shape.Circle has 1 data, not 2: Shape.Circle(r); 1:49: declared and not used: x`},
		{`_ = match v { string, user => 1, _ => 2 }`, `1:23: user is not in string: all the patterns of an arm have the same variables; for the type user, write (_ user); 1:34: no value gets to this arm of match; 1:23: 	this pattern has them all`},
		{`_ = match (n, s) { (n, s), (_, s) => n, _ => 1 }`, `1:28: no value gets to this pattern: (n, s), before it, has them all; 1:21: n is not in (_, s): all the patterns of an arm have the same variables; 1:41: no value gets to this arm of match; 1:20: 	this pattern has them all; 1:24: declared and not used: s`},
		{`_ = match n { x, x => x }`, `1:18: no value gets to this pattern: x, before it, has them all`},
	} {
		_, errs := checkGotySrc(t, samePrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestSameVariableUses checks what is known of the names of a variable that several patterns have: the
// first one is its definition, and the others are uses.
func TestSameVariableUses(t *testing.T) {
	info, errs := checkGotySrc(t, samePrelude+"func _() {\nf = match sh { Shape.Circle(r), Shape.Square(r), Shape.Rect(_, r) => r, _ => 0 }\n}\n")
	if errs != nil {
		t.Fatal(errs)
	}
	var defs, uses []types.Object
	ast.Inspect(info.file, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == "r" {
			if obj := info.info.Defs[id]; obj != nil && obj.Parent() != nil {
				defs = append(defs, obj)
			} else if obj := info.info.Uses[id]; obj != nil {
				uses = append(uses, obj)
			}
		}
		return true
	})
	if len(defs) != 1 || len(uses) != 3 {
		t.Fatalf("%d definitions and %d uses", len(defs), len(uses))
	}
	for _, obj := range uses {
		if obj != defs[0] {
			t.Errorf("a use of %v, not of %v", obj, defs[0])
		}
	}
}

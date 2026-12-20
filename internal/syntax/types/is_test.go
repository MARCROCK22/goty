package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// TestIs tests the types of the variables in the patterns after "is", and where they
// are.
func TestIs(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`c = l is Debug`, ""},
		{`c = sh is Circle || sh is Shape.Empty || l is Warn == d`, ""},
		{`type B bool; var b B = oi is Some(_); _ = b`, ""},
		{`const n = 1; x := oi is Some(n); c = x`, ""},
		{`c = !(oi is None) && takesShape(sh) is Circle(_)`, ""},
		{`c = oi is Some(x) && x > 1`, "x int"},
		{`c = oi is Some(x) && (x > 1 || x < -1) && x != 5`, "x int"},
		{`c = (oi is Some(x)) && x > 1`, "x int"},
		{`c = d && (c && oi is Some(x)) && x > 1`, "x int"},
		{`c = oi is Some(x) && x > 1 || oi is Some(x) && x < 0`, "x int | x int"},
		{`c = osh is Some(Circle(r float64)) && r > 1`, "r float64"},
		{`c = oi is Some(x) && func() bool { return x > 1 }()`, "x int"},
		{`c = oo is Some(x) && x is Some(x) && x > 1`, "x Option[int] | x int"},
		{`c = pair is Both(Rect(w, _), on) && on && w > 1`, "w float64 | on bool"},
		{`if sh is Circle(r) { f = r }`, "r float64"},
		{`if sh is Circle(r) { r := int(r); i = r }`, "r float64"},
		{`if x := i; oi is Some(y) && x > y { i = x + y } else { i = x }`, "y int"},
		{`if sh is Circle(r) { f = r } else if sh is Rect(w, h) && w > h { f = w }`, "r float64 | w float64 | h float64"},
		{`if c && sh is Circle(r) && r > 1 { f = r }`, "r float64"},
		{`if oi is Some(i) { i++ }; i = 1`, "i int"},
		{`for oi is Some(x) && x > 1 { oi = Option.Some(x - 1) }`, "x int"},
		{`for i := 0; oi is Some(x) && x > i; i++ { i = x }`, "x int"},
		{`for oi is Some(x) { x := x + 1; i = x }`, "x int"},
		{`f = if sh is Circle(r) { r } else if sh is Rect(w, _) { w } else { 0 }`, "r float64 | w float64"},
		{`f = if sh is Circle(r) && r > 1 { r } else { 0 }`, "r float64"},
		{`i = match l { Debug if oi is Some(x) => x; Info if oi is Some(x) && x > 1 => { return x }; _ => 0 }`, "x int | x int"},
		{`i = match oi { Some(x) if os is Some(y) && y != "" => x + len(y); _ => 0 }`, "y string"},
		{`match l { Debug if oi is Some(x) => takesAny(x); _ => {} }`, "x int"},
		{`g := (o Option[int]) => o is Some(x) && x > 1; c = g(oi)`, "x int"},
		{`switch { case oi is Some(x) && x > 1: i = 2 }`, "x int"},
		{`c = [1]Option[int]{oi}[0] is Some(_) && id(oi) is Option[int].Some(_)`, ""},
		{`is := oi; c = is is Some(is) && is > 1`, "is int"},
		{`c = oi is Some(1) && oi is Some(limit) && oi is Some(-1)`, ""},
		{`takesAny(sh is Circle)`, ""},
	} {
		info, errs := checkGotySrc(t, enumPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		decls := info.file.Decls
		var got []string
		ast.Inspect(decls[len(decls)-1], func(n ast.Node) bool {
			if e, ok := n.(*ast.IsExpr); ok {
				ast.Inspect(e.Pattern, func(n ast.Node) bool {
					if id, ok := n.(*ast.Ident); ok && info.info.Defs[id] != nil {
						got = append(got, id.Name+" "+types.TypeString(info.info.Defs[id].Type(), types.RelativeTo(info.pkg)))
					}
					return true
				})
			}
			return true
		})
		if got := strings.Join(got, " | "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestIsErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		// What can be there.
		{`c = i is Debug`, `1:5: i (variable of type int) is not of an enum, so it cannot be one of its variants`},
		{`c = i is 1`, `1:5: i (variable of type int) is not of an enum, so it cannot be one of its variants`},
		{`c = a is Circle(x)`, `1:5: a (variable of interface type any) is not of an enum, so it cannot be one of its variants`},
		{`c = nil is Debug`, `1:5: use of untyped nil in is`},
		{`c = l is Nope`, `1:10: enum Level has no variant Nope`},
		{`c = sh is Nope(x)`, `1:11: enum Shape has no variant Nope`},
		{`c = sh is Shape.Nope(_)`, `1:17: enum Shape has no variant Nope`},
		{`c = sh is Debug`, `1:11: enum Shape has no variant Debug`},
		{`c = sh is Level.Debug`, `1:11: Level.Debug is not a variant of Shape, the type of sh`},
		{`c = l is 1`, `1:10: a variant of Level must come after is: to compare with 1, use ==`},
		{`c = l is Level.Warn + 1`, `1:10: a variant of Level must come after is: to compare with Level.Warn + 1, use ==`},
		{`c = sh is nil`, `1:11: a variant of Shape must come after is: to compare with nil, use ==`},
		{`c = l is _`, `1:10: a variant of Level must come after is: any value is _`},
		{`c = sh is x`, `1:11: enum Shape has no variant x`},
		{`c = sh is Circle{}`, `1:11: undefined: Circle`},
		{`c = sh is id(sh)`, `1:11: a variant of Shape must come after is: to compare with id(sh), use ==`},
		{`c = oi is Some(i + 1)`, `1:16: i + 1 is not a constant, a variant or a name for the value: to compare with it, use a name, and && after the pattern`},
		{`c = sh is Circle | Rect(_, 1) | Empty`, `1:11: only one variant can come after is: for others, use another is after ||`},
		{`c = sh is Circle | nope`, `1:11: undefined: Circle; 1:20: undefined: nope`},
		{`c = oi is Some(x...) && x > 1`, `1:17: cannot use ... in a pattern`},
		{`c = sh is Rect(w)`, `1:17: Shape.Rect has 2 data, not 1: Shape.Rect(w, h)`},
		{`c = sh is Circle(r string) && r > ""`, `1:20: r has type float64, not string`},
		{`const x = l is Debug`, `1:11: l is Debug (untyped bool value) is not constant`},
		{`i = l is Debug`, `1:5: cannot use l is Debug (untyped bool value) as int value in assignment`},
		{`l is Debug`, `1:1: l is Debug (untyped bool value) is not used`},
		{`c = l is Debug is Info`, `1:5: l is Debug (value of type bool) is not of an enum, so it cannot be one of its variants`},

		// Where the variables are.
		{`c = oi is Some(x)`, `1:16: declared and not used: x`},
		{`c = oi is Some(x) || x > 1`, `1:22: undefined: x; 1:16: declared and not used: x`},
		{`c = !(oi is Some(x)) && x > 1`, `1:25: undefined: x; 1:18: declared and not used: x`},
		{`c = !(oi is Some(x) && x > 1) && x > 1`, `1:34: undefined: x`},
		{`c = (oi is Some(x) || d) && x > 1`, `1:29: undefined: x; 1:17: declared and not used: x`},
		{`c = x > 1 && oi is Some(x)`, `1:5: undefined: x; 1:25: declared and not used: x`},
		{`c = oi is Some(x) == (x > 1)`, `1:23: undefined: x; 1:16: declared and not used: x`},
		{`takesAny(oi is Some(x), x)`, `1:25: undefined: x; 1:21: declared and not used: x`},
		{`if oi is Some(x) { i = x }; i = x`, `1:33: undefined: x`},
		{`if oi is Some(x) { i = x } else { i = -x }`, `1:40: undefined: x`},
		{`if oi is Some(x) { i = x } else if x > 1 { }`, `1:36: undefined: x`},
		{`if !(oi is Some(x)) { i = x }`, `1:27: undefined: x; 1:17: declared and not used: x`},
		{`if c || oi is Some(x) { i = x }`, `1:29: undefined: x; 1:20: declared and not used: x`},
		{`if oi is Some(x) { }`, `1:15: declared and not used: x`},
		{`for ; oi is Some(x); i = x { i = x }`, `1:26: undefined: x`},
		{`for oi is Some(x) { }`, `1:16: declared and not used: x`},
		{`i = if oi is Some(x) { x } else { x }`, `1:35: undefined: x`},
		{`i = match l { Debug if oi is Some(x) => 1; _ => x }`, `1:49: undefined: x; 1:35: declared and not used: x`},
		{`switch { case oi is Some(x): i = x }`, `1:34: undefined: x; 1:26: declared and not used: x`},
		{`switch oi is Some(x) { case true: i = x }`, `1:39: undefined: x; 1:19: declared and not used: x`},
		{`c = oo is Some(x) && x is Some(x)`, `1:32: declared and not used: x`},
		{`c = pair is Levels(x, x) && x > 1`, `1:23: x redeclared in this block; 1:20: 	other declaration of x`},
		{`if oi is Some(x) { x = 1 }`, `1:15: declared and not used: x`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestIsOutsideFunctions tests "is" in declarations that are not in a function, and
// whether a function can end in an if statement with one.
func TestIsOutsideFunctions(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`var isCircle = sh is Circle(r) && r > 1`, ``},
		{`var size = if sh is Circle(r) { r } else { 0 }`, ``},
		{`var isCircle = sh is Circle(r)`, ``},
		{`func _() int { if oi is Some(x) { return x } else { return 1 } }`, ``},
		{`func _() int { if oi is Some(x) { return x } }`, `1:46: missing return`},
		{`func _() int { for oi is Some(x) { return x } }`, `1:47: missing return`},
		{`type A [len([1]bool{sh is Circle})]int`, `1:9: array length len([1]bool{…}) (value of type int) must be constant`},
		{`type A [if sh is Circle { 1 } else { 2 }]int`, `1:9: array length if sh is Circle { 1 } else { 2 } (untyped int value) must be constant`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

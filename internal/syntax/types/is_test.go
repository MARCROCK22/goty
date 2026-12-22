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
		{`c = l is Level.Debug`, ""},
		{`c = sh is Shape.Circle || sh is Shape.Empty || l is Level.Warn == d`, ""},
		{`type B bool; var b B = oi is Option.Some(_); _ = b`, ""},
		{`const n = 1; x := oi is Option.Some(n); c = x`, ""},
		{`c = !(oi is Option.None) && takesShape(sh) is Shape.Circle(_)`, ""},
		{`c = oi is Option.Some(x) && x > 1`, "x int"},
		{`c = oi is Option.Some(x) && (x > 1 || x < -1) && x != 5`, "x int"},
		{`c = (oi is Option.Some(x)) && x > 1`, "x int"},
		{`c = d && (c && oi is Option.Some(x)) && x > 1`, "x int"},
		{`c = oi is Option.Some(x) && x > 1 || oi is Option.Some(x) && x < 0`, "x int | x int"},
		{`c = osh is Option.Some(Shape.Circle(r float64)) && r > 1`, "r float64"},
		{`c = oi is Option.Some(x) && func() bool { return x > 1 }()`, "x int"},
		{`c = oo is Option.Some(x) && x is Option.Some(x) && x > 1`, "x Option[int] | x int"},
		{`c = pair is Pair.Both(Shape.Rect(w, _), on) && on && w > 1`, "w float64 | on bool"},
		{`if sh is Shape.Circle(r) { f = r }`, "r float64"},
		{`if sh is Shape.Circle(r) { r := int(r); i = r }`, "r float64"},
		{`if x := i; oi is Option.Some(y) && x > y { i = x + y } else { i = x }`, "y int"},
		{`if sh is Shape.Circle(r) { f = r } else if sh is Shape.Rect(w, h) && w > h { f = w }`, "r float64 | w float64 | h float64"},
		{`if c && sh is Shape.Circle(r) && r > 1 { f = r }`, "r float64"},
		{`if oi is Option.Some(i) { i++ }; i = 1`, "i int"},
		{`for oi is Option.Some(x) && x > 1 { oi = Option.Some(x - 1) }`, "x int"},
		{`for i := 0; oi is Option.Some(x) && x > i; i++ { i = x }`, "x int"},
		{`for oi is Option.Some(x) { x := x + 1; i = x }`, "x int"},
		{`f = if sh is Shape.Circle(r) { r } else if sh is Shape.Rect(w, _) { w } else { 0 }`, "r float64 | w float64"},
		{`f = if sh is Shape.Circle(r) && r > 1 { r } else { 0 }`, "r float64"},
		{`i = match l { Level.Debug if oi is Option.Some(x) => x; Level.Info if oi is Option.Some(x) && x > 1 => { return x }; _ => 0 }`, "x int | x int"},
		{`i = match oi { Option.Some(x) if os is Option.Some(y) && y != "" => x + len(y); _ => 0 }`, "y string"},
		{`match l { Level.Debug if oi is Option.Some(x) => takesAny(x); _ => {} }`, "x int"},
		{`g := (o Option[int]) => o is Option.Some(x) && x > 1; c = g(oi)`, "x int"},
		{`switch { case oi is Option.Some(x) && x > 1: i = 2 }`, "x int"},
		{`c = [1]Option[int]{oi}[0] is Option.Some(_) && id(oi) is Option[int].Some(_)`, ""},
		{`c = oi is Option.Some(1) && oi is Option.Some(limit) && oi is Option.Some(-1)`, ""},
		{`takesAny(sh is Shape.Circle)`, ""},
		{`c = e is (x *MyErr) && x.Error() != ""`, "x *MyErr"},
		{`c = e is (me) || e is (_ *MyErr) || e is (_ interface{ Timeout() bool })`, "Timeout func() bool"},
		{`if e is (x *MyErr) { s = x.Error() }`, "x *MyErr"},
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
		{`c = i is Level.Debug`, `1:5: i (variable of type int) is not of an enum nor an interface, so it cannot be one of its variants nor have another type`},
		{`c = i is 1`, `1:5: i (variable of type int) is not of an enum nor an interface, so it cannot be one of its variants nor have another type`},
		{`c = a is Shape.Circle(x)`, `1:10: Shape.Circle is not a variant of any, the type of a`},
		{`c = nil is Level.Debug`, `1:5: use of untyped nil in is`},
		{`c = l is Nope`, `1:10: enum Level has no variant Nope`},
		{`c = sh is Nope(x)`, `1:11: enum Shape has no variant Nope`},
		{`c = sh is Shape.Nope(_)`, `1:17: enum Shape has no variant Nope`},
		{`c = sh is Debug`, `1:11: enum Shape has no variant Debug`},
		{`c = l is Debug`, `1:10: Debug needs its enum: Level.Debug`},
		{`c = sh is Circle(r) && r > 1`, `1:11: Circle needs its enum: Shape.Circle`},
		{`c = osh is Option.Some(Circle(r)) && r > 1`, `1:24: Circle needs its enum: Shape.Circle`},
		{`const Debug = Level.Info; c = l is Debug`, `1:36: Debug needs its enum: Level.Debug`},
		{`const Other = Level.Info; c = l is Other`, `1:36: a variant of Level must come after is: to compare with Other, use ==`},
		{`c = sh is Level.Debug`, `1:11: Level.Debug is not a variant of Shape, the type of sh`},
		{`c = l is (Level.Info)`, `1:10: a variant in a pattern cannot be in parentheses`},
		{`c = l is 1`, `1:10: a variant of Level must come after is: to compare with 1, use ==`},
		{`c = l is Level.Warn + 1`, `1:10: a variant of Level must come after is: to compare with Level.Warn + 1, use ==`},
		{`c = sh is nil`, `1:11: a variant of Shape must come after is: to compare with nil, use ==`},
		{`c = l is _`, `1:10: a variant of Level must come after is: any value is _`},
		{`c = sh is x`, `1:11: enum Shape has no variant x`},
		{`c = sh is Shape.Circle{}`, `1:11: Shape.Circle is a variant of an enum, whose data are in parentheses: Shape.Circle(r)`},
		{`c = sh is id(sh)`, `1:11: a variant of Shape must come after is: to compare with id(sh), use ==`},
		{`c = oi is Option.Some(i + 1)`, `1:23: i + 1 is not a constant, a variant or a name for the value: to compare with it, use a name, and && after the pattern`},
		{`c = sh is Circle | Rect(_, 1) | Empty`, `1:11: only one variant can come after is: for others, use another is after ||`},
		{`c = l is Level.Debug | Level.Info`, `1:10: only one variant can come after is: for others, use another is after ||`},
		{`c = sh is Shape.Circle | Shape.Rect(_, 1) | Shape.Empty`, `1:11: only one variant can come after is: for others, use another is after ||`},
		{`c = e is x.Y | 1`, `1:10: undefined: x`},
		{`c = a is x.Y | 1`, `1:10: undefined: x`},
		{`c = sh is Shape.Circle | nope`, `1:11: Shape.Circle needs its data: Shape.Circle(r); 1:26: undefined: nope`},
		{`c = oi is Option.Some(x...) && x > 1`, `1:24: cannot use ... in a pattern`},
		{`c = sh is Shape.Rect(w)`, `1:23: Shape.Rect has 2 data, not 1: Shape.Rect(w, h)`},
		{`c = sh is Shape.Circle(r string) && r > ""`, `1:26: r has type float64, not string`},
		{`const x = l is Level.Debug`, `1:11: l is Level.Debug (untyped bool value) is not constant`},
		{`i = l is Level.Debug`, `1:5: cannot use l is Level.Debug (untyped bool value) as int value in assignment`},
		{`l is Level.Debug`, `1:1: l is Level.Debug (untyped bool value) is not used`},
		{`c = l is Level.Debug is Level.Info`, `1:5: l is Level.Debug (value of type bool) is not of an enum nor an interface, so it cannot be one of its variants nor have another type`},

		// Where the variables are.
		{`c = oi is Option.Some(x)`, `1:23: declared and not used: x`},
		{`c = oi is Option.Some(x) || x > 1`, `1:29: undefined: x; 1:23: declared and not used: x`},
		{`c = !(oi is Option.Some(x)) && x > 1`, `1:32: undefined: x; 1:25: declared and not used: x`},
		{`c = !(oi is Option.Some(x) && x > 1) && x > 1`, `1:41: undefined: x`},
		{`c = (oi is Option.Some(x) || d) && x > 1`, `1:36: undefined: x; 1:24: declared and not used: x`},
		{`c = x > 1 && oi is Option.Some(x)`, `1:5: undefined: x; 1:32: declared and not used: x`},
		{`c = oi is Option.Some(x) == (x > 1)`, `1:30: undefined: x; 1:23: declared and not used: x`},
		{`takesAny(oi is Option.Some(x), x)`, `1:32: undefined: x; 1:28: declared and not used: x`},
		{`if oi is Option.Some(x) { i = x }; i = x`, `1:40: undefined: x`},
		{`if oi is Option.Some(x) { i = x } else { i = -x }`, `1:47: undefined: x`},
		{`if oi is Option.Some(x) { i = x } else if x > 1 { }`, `1:43: undefined: x`},
		{`if !(oi is Option.Some(x)) { i = x }`, `1:34: undefined: x; 1:24: declared and not used: x`},
		{`if c || oi is Option.Some(x) { i = x }`, `1:36: undefined: x; 1:27: declared and not used: x`},
		{`if oi is Option.Some(x) { }`, `1:22: declared and not used: x`},
		{`for ; oi is Option.Some(x); i = x { i = x }`, `1:33: undefined: x`},
		{`for oi is Option.Some(x) { }`, `1:23: declared and not used: x`},
		{`i = if oi is Option.Some(x) { x } else { x }`, `1:42: undefined: x`},
		{`i = match l { Level.Debug if oi is Option.Some(x) => 1; _ => x }`, `1:62: undefined: x; 1:48: declared and not used: x`},
		{`switch { case oi is Option.Some(x): i = x }`, `1:41: undefined: x; 1:33: declared and not used: x`},
		{`switch oi is Option.Some(x) { case true: i = x }`, `1:46: undefined: x; 1:26: declared and not used: x`},
		{`c = oo is Option.Some(x) && x is Option.Some(x)`, `1:46: declared and not used: x`},
		{`c = pair is Pair.Levels(x, x) && x > 1`, `1:28: x redeclared in this block; 1:25: 	other declaration of x`},
		{`if oi is Option.Some(x) { x = 1 }`, `1:22: declared and not used: x`},

		// Errors.
		{`c = e is nil`, `1:10: an error, or the type that errors.As looks for, must come after is: to compare with nil, use ==`},
		{`c = e is me`, `1:10: me is a name for any value: after is, an error needs a variable or a constant that errors.Is looks for, as in (me), or a variable of the type that errors.As looks for, as in (e *T)`},
		{`c = e is (x *MyErr)`, `1:11: declared and not used: x`},
		{`c = e is (x MyErr) && x == MyErr{}`, `1:10: MyErr is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`c = e is id(e)`, `1:10: id(e) is not nil, a constant or the name of a variable, which errors.Is can look for in e: to compare with it, call errors.Is(e, id(e))`},
		{`c = e is (x error)`, `1:10: (x error) takes any value: after is, an error needs a variable or a constant that errors.Is looks for, or a variable of another type, which errors.As looks for, as in (e *T)`},
		{`c = e is _`, `1:10: an error, or the type that errors.As looks for, must come after is: any value is _`},
		{`c = e is (_ *Nope)`, `1:14: undefined: Nope`},
		{`c = oi is (x *int)`, `1:14: x has type Option[int], not *int`},
		{`c = oi is (x Option[int])`, `1:11: a variant of Option[int] must come after is: (x Option[int]) takes any value`},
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
		{`var isCircle = sh is Shape.Circle(r) && r > 1`, ``},
		{`var size = if sh is Shape.Circle(r) { r } else { 0 }`, ``},
		{`var isCircle = sh is Shape.Circle(r)`, ``},
		{`func _() int { if oi is Option.Some(x) { return x } else { return 1 } }`, ``},
		{`func _() int { if oi is Option.Some(x) { return x } }`, `1:53: missing return`},
		{`func _() int { for oi is Option.Some(x) { return x } }`, `1:54: missing return`},
		{`type A [len([1]bool{sh is Shape.Circle})]int`, `1:9: array length len([1]bool{…}) (value of type int) must be constant`},
		{`type A [if sh is Shape.Circle { 1 } else { 2 }]int`, `1:9: array length if sh is Shape.Circle { 1 } else { 2 } (untyped int value) must be constant`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

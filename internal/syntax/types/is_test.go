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
		{`c = e is me`, `1:10: me is a name for any value: after is, an error needs a variable or a constant that errors.Is looks for, as in (me), or the type that errors.As looks for, as in *T or (e *T)`},
		{`c = e is (x *MyErr)`, `1:11: declared and not used: x`},
		{`c = e is (x MyErr) && x == MyErr{}`, `1:10: MyErr is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`c = e is id(e)`, `1:10: id(e) is not nil, a constant or the name of a variable, which errors.Is can look for in e: to compare with it, call errors.Is(e, id(e))`},
		{`c = e is (x error)`, `1:10: (x error) takes any value: after is, an error needs a variable or a constant that errors.Is looks for, or another type, which errors.As looks for, as in *T or (e *T)`},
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

// TestIsType tests a type alone after "is".
func TestIsType(t *testing.T) {
	const decls = `type List[T any] struct{ next *List[T] }; type Two[K comparable, V any] map[K]V; type num interface{ ~int | ~float64 }; type use1 int; `
	for _, test := range []struct{ code, want string }{
		{`c = a is int || a is string && s != "" || !(a is error)`, ``},
		{`c = a is *MyErr || a is []any || a is [3]int || a is [limit]*int || a is [][]int || a is map[string]any`, ``},
		{`c = a is chan int || a is <-chan int || a is func() || a is func(int) (string, error) || a is interface{ M() } || a is struct{ a int }`, ``},
		{`c = a is List[int] || a is *List[*MyErr] || a is Two[string, []int] || a is Shape || a is Option[int] || a is use1`, ``},
		{`c = e is *MyErr || e is interface{ Timeout() bool } && c || e is me2`, `1:66: me2 is a name for any value: after is, an error needs a variable or a constant that errors.Is looks for, as in (me2), or the type that errors.As looks for, as in *T or (e *T)`},
		{`if a is int { i = 1 } else if a is []any { i = 2 } else if a is struct{} { i = 3 }`, ``},
		{`for a is *MyErr && c { a = nil }`, ``},
		{`switch a is int { case true: i = 1 }; switch { case a is []int, a is func(): i = 2 }`, ``},
		{`i = match a { _ if a is []int => 1; _ if a is func() => 2; _ => 3 }`, ``},
		{`f := v => v is int; c = f(a)`, `1:6: cannot infer the type of v: write it, as in (v int) => v is int`},
		{`f := (v any) => !(v is int); c = f(a)`, ``},
		{`c = a is Pair && a is int == true`, ``},
		{`type int string; c = a is int`, ``},

		// It only asks: the value still has its type.
		{`if a is int { i = a }`, `1:19: cannot use a (variable of interface type any) as int value in assignment: need type assertion`},

		// Errors.
		{`c = a is any`, `1:10: a has type any, so there is nothing to ask`},
		{`c = a is interface{}`, `1:10: a has type interface{}, so there is nothing to ask`},
		{`c = e is error`, `1:10: e has type error, so there is nothing to ask`},
		{`c = e is MyErr`, `1:10: MyErr is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`c = e is int`, `1:10: int is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`var ar interface{ Area() float64 }; c = ar is int`, `1:47: ar cannot have type int, which does not implement interface{Area() float64} (missing method Area)`},
		{`c = a is (int)`, `1:10: a type after is has no parentheses: a is int`},
		{`c = a is (*MyErr) || a is ([]int)`, `1:10: a type after is has no parentheses: a is *MyErr; 1:27: a type after is has no parentheses: a is []int`},
		{`c = e is (*MyErr)`, `1:10: a type after is has no parentheses: e is *MyErr`},
		{`c = a is *Nope || a is Nope || a is x.Nope || a is []Nope`, `1:11: undefined: Nope; 1:24: undefined: Nope; 1:37: undefined: x; 1:54: undefined: Nope`},
		{`c = a is List`, `1:10: cannot use generic type List[T any] without instantiation`},
		{`c = a is num`, `1:10: cannot use type num outside a type constraint: interface contains type constraints`},
		{`c = a is List[int, int]`, `1:10: too many type arguments for type List: have 2, want 1`},
		{`c = a is [...]int`, `1:11: invalid use of [...] array (outside a composite literal)`},
		{`c = a is *me`, `1:11: me (package-level variable) is not a type`},
		{`c = i is int`, `1:5: i (variable of type int) is not of an enum nor an interface, so it cannot be one of its variants nor have another type`},
		{`c = i is *int || i is []Nope`, `1:5: i (variable of type int) is not of an enum nor an interface, so it cannot be one of its variants nor have another type; 1:18: i (variable of type int) is not of an enum nor an interface, so it cannot be one of its variants nor have another type; 1:25: undefined: Nope`},
		{`c = l is int`, `1:10: a variant of Level must come after is, and int is a type`},
		{`c = sh is *int || sh is Shape || sh is (int)`, `1:11: a variant of Shape must come after is, and *int is a type; 1:25: a variant of Shape must come after is, and Shape is a type; 1:40: a variant of Shape must come after is, and int is a type`},
		{`type Circle int; c = sh is Circle`, `1:28: Circle needs its enum: Shape.Circle`},
		{`c = a is strng || a is **strng || e is strng || e is *strng`, `1:10: undefined: strng; 1:26: undefined: strng; 1:40: undefined: strng; 1:55: undefined: strng`},
		{`c = l is strng`, `1:10: enum Level has no variant strng`},
		{`c = l is *Nope || a is ([]Nope)`, `1:11: undefined: Nope; 1:27: undefined: Nope; 1:24: a type after is has no parentheses: a is []Nope`},
		{`c = e is (*me)`, `1:10: (*me) is not nil, a constant or the name of a variable, which errors.Is can look for in e: to compare with it, call errors.Is(e, (*me))`},
		{`c = a is int | string`, `1:10: int (type) is not an expression; 1:16: string (type) is not an expression`},
	} {
		_, errs := checkGotySrc(t, enumPrelude+decls+"func _(me2 *MyErr) {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
	for _, test := range []struct{ decl, want string }{
		{`func _[T any](v any) bool { return v is T || v is *T || v is []T || v is Option[T] }`, ``},
		{`func _[T any](v T) bool { return v is int }`, `1:34: v (variable of type T constrained by any) is not of an enum nor an interface, so it cannot be one of its variants nor have another type`},
		{`func _[T any](err error) bool { return err is T }`, `1:47: T does not implement error, so errors.As cannot look for it in err: it could be another type than an interface`},
		{`func _[T error](err error) bool { return err is T }`, ``},
		{`var isInt = a is int`, ``},
	} {
		_, errs := checkGotySrc(t, enumPrelude+"//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

// TestTypeNamesInPatterns tests the names of types where the ones of variables can be.
func TestTypeNamesInPatterns(t *testing.T) {
	const decls = `type user struct{ name string }; type Strs []string; `
	for _, test := range []struct{ code, want string }{
		{`i = match a { int => 1; _ => 2 }`, ``},
		{`i = match a { int, string => 1; error if c => 2; any => 3 }`, ``},
		{`i = match e { nil => 0; error => 1 }`, ``},
		{`i = match e { *MyErr => 1; error => 2 }`, ``},
		{`i = match (a, i) { (int, _) => 1; _ => 2 }`, ``},
		{`i = match (a, i) { (int, n int) => n; _ => 2 }`, ``},
		{`i = match (a, s) { (int, n string) => len(n); _ => 2 }`, ``},
		{`i = match (e, e) { (error, y *MyErr) => len(y.Error()); _ => 2 }`, ``},
		{`i = match oi { Option.Some(int) => 1; _ => 2 }`, ``},
		{`c = oi is Option.Some(int)`, ``}, // as Option.Some
		{`c = []string{s} is [string, ...]`, ``},
		{`i = match a { *MyErr => 1; Shape => 2; Option[int] => 3; map[string]int => 4; func() => 5; _ => 6 }`, ``},
		{`i = match a { chan int => 1; <-chan int, chan<- int => 2; struct{ A int } => 3; interface{ F() } => 4; func(int) (int, error) => 5; _ => 6 }`, ``},
		{`i = match a { []int => 1; [2]*MyErr, [][]int => 2; **MyErr => 3; _ => 4 }`, ``},
		{`i = match a { int if i > 1 => int(2) + i; string => len(string("a")); _ => 2 }`, ``}, // they are still the types
		{`i = match (a, a) { (int, int) => len([]int{int(1)}); _ => 2 }`, ``},
		{`i = match pair { Pair.Any(Strs) => 1; _ => 2 }`, ``},

		// A value that is not of an interface has only one type.
		{`i = match i { int => 1 }`, ``},
		{`i = match 1 { int => 1 }`, ``},
		{`i = match s { int => 1; _ => 2 }`, `1:15: s has type string, not int`},
		{`i = match sh { int => 1; _ => 2 }`, `1:16: sh has type Shape, not int`},
		{`i = match oi { Option.Some(string) => 1; _ => 2 }`, `1:28: value has type int, not string`},
		{`i = match e { error => 1; _ => 2 }`, `1:27: no value gets to this arm of match; 1:15: 	this pattern has them all`},
		{`c = user{} is user{name: string}`, `1:15: user{…} takes any value, so there is nothing to ask`},
		{`i = match a { int => 1; (_ int) => 2; _ => 3 }`, `1:25: duplicate pattern (_ int) in match expression; 1:15: 	previous pattern`},
		{`i = match a { int => 1 }`, `1:5: match is not exhaustive: missing _`},

		{`i = match e { int => 1; _ => 2 }`, `1:15: int is not an interface and does not implement error, so errors.As cannot look for it in e`},
		{`var x interface{ M() }; i = match x { int => 1; _ => 2 }`, `1:39: x cannot have type int, which does not implement interface{M()} (missing method M)`},
		{`i = match a { *Nope => 1; _ => 2 }`, `1:16: undefined: Nope`},
		{`i = match a { Option => 1; _ => 2 }`, `1:15: cannot use generic type Option[T any] without instantiation`},
		{`i = match a { (*MyErr) => 1; ((int)) => 2; _ => 4 }`, `1:15: a type in a pattern has no parentheses: *MyErr; 1:30: a type in a pattern has no parentheses: int`},
		{`c = []string{s} is ["a", ...string]`, `1:26: string is a type, and what ... takes needs none: write ... alone, or with a name`},
		{`i = match []string{s} { [...string] => len(string); _ => 1 }`, `1:26: string is a type, and what ... takes needs none: write ... alone, or with a name`},

		// What a pointer has is not a type.
		{`p := new(int); i = match i { *p => 1; _ => 2 }`, `1:30: *p is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == *p`},
		{`p := new(string); i = match []string{s} { [*p] => 1; _ => 2 }`, `1:44: *p is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == *p`},
		{`p := new(error); i = match e { *p => 1; _ => 2 }`, `1:32: *p is not nil, a constant or the name of a variable, which errors.Is can look for in e: to compare with it, use a guard, as in e if errors.Is(e, *p)`},

		// Names of other types, or that are not of a type here, are variables.
		{`i = match a { user => len([]any{user}) }`, ``},
		{`i = match i { len => len }`, ``},
		{`type int string; i = match i { int => 1 }`, `1:32: declared and not used: int; for the type int, write (_ int)`},
		{`i = match a { user => 1 }`, `1:15: declared and not used: user; for the type user, write (_ user)`},
		{`i = match a { user => 1; _ => 2 }`, `1:26: no value gets to this arm of match; 1:15: 	this pattern has them all; 1:15: declared and not used: user; for the type user, write (_ user)`},
		{`var o Option[any]; i = match o { Option.Some(user) => 1; _ => 2 }`, `1:46: declared and not used: user; for the type user, write _ user`},
		{`i = match a { (user int) => 1; _ => 2 }`, `1:16: declared and not used: user`},
		{`string := 1; i = match i { string => string }`, `1:1: declared and not used: string`},
		{`i = match i { (int int) => int }`, ``},
		{`c = oi is Option.Some(int int) && int > 1`, ``},
	} {
		_, errs := checkGotySrc(t, enumPrelude+decls+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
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

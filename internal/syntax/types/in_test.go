package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// TestIn tests the types of the operands of "in".
func TestIn(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`c = i in []int{1, 2, 3}`, "int, []int"},
		{`c = f in []float64{1, 2.5}`, "float64, []float64"},
		{`c = 1 in []int{2, 3}`, "int, []int"},
		{`c = 'a' in []rune{97, 98.0}`, "rune, []rune"},
		{`c = e in []error{nil, me}`, "error, []error"},
		{`c = nil in []error{e, me}`, "untyped nil, []error"},
		{`type S string; var t S; c = "a" in []S{t, "b"}`, "p.S, []p.S"},
		{`c = any(i) in []any{1, "a", nil, me}`, "any, []any"},
		{`c = me in []error{e}`, "*p.MyErr, []error"},
		{`c = c in []bool{c, true, i == j}`, "bool, []bool"},
		{`c = t1 in []T1{{}, {}}`, "p.T1, []p.T1"},
		{`c = i in []int{1}`, "int, []int"},
		{`c = 1 in [3]float64{1}`, "float64, [3]float64"},
		{`c = f in &[3]float64{1}`, "float64, *[3]float64"},
		{`c = me in []error{}`, "*p.MyErr, []error"},
		{`c = nil in []error{}`, "untyped nil, []error"},
		{`c = i in []any{1, "a"}`, "int, []any"},
		{`c = "a" in m`, "string, map[string]int"},
		{`c = i in map[any]bool{}`, "int, map[any]bool"},
		{`c = 1 << u in []int8{i8}`, "int8, []int8"},
		{`c = [2]int{1, 2} in [][2]int{{}, {3, 4}}`, "[2]int, [][2]int"},
		{`type B bool; var b B = i in []int{1}; _ = b`, "int, []int"},
		{`type L []string; c = s in L{"a"}`, "string, p.L"},
		{`const n = 1; x := i in [...]int{n}; c = x`, "int, [1]int"},
		{`if i in []int{1} && c { i = 2 } else if c || i in []int{3} { i = 3 }`, "int, []int | int, []int"},
		{`for i in []int{1, 2} { i++ }; for x := 1; x in []int{1}; x++ { }`, "int, []int | int, []int"},
		{`c = !(i in []int{1}) && (c in []bool{false}) == (s in m)`, "int, []int | bool, []bool | string, map[string]int"},
		{`xs := []int{1}; c = i in xs`, "int, []int"},
		{`c = i in if c { []int{1} } else { nil }`, "int, []int"},
		{`c = f in []float64{if c { 1 } else { 2 }, match i { 1 => 2.5, _ => 3 }}`, "float64, []float64"},
		{`c = i in []int{1} in []bool{true, false}`, "bool, []bool | int, []int"},
		{`g := (x string) => x in m; c = g("a")`, "string, map[string]int"},
		{`c = id(i) in []int{id(1)}`, "int, []int"},
		{`c = (if c { nil } else { e }) in []error{e}`, "error, []error"},
	} {
		info, errs := checkGotySrc(t, ifExprPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		decls := info.file.Decls
		var got []string
		typeOf := func(e ast.Expr) string {
			if t := info.info.TypeOf(e); t != nil {
				return t.String()
			}
			return "none"
		}
		ast.Inspect(decls[len(decls)-1], func(n ast.Node) bool {
			if e, ok := n.(*ast.InExpr); ok {
				got = append(got, typeOf(e.X)+", "+typeOf(e.Y))
			}
			return true
		})
		if got := strings.Join(got, " | "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestInTypeParams tests "in" with values whose type is a type parameter.
func TestInTypeParams(t *testing.T) {
	for _, test := range []struct{ decl, want string }{
		{`func _[T comparable](x T, xs []T) bool { return x in xs || x in []T{x, xs[0]} }`, ``},
		{`func _[S ~[]E, E comparable](x E, xs S) bool { return x in xs }`, ``},
		{`func _[M ~map[K]V, K comparable, V any](x K, m M) bool { return x in m }`, ``},
		{`func _[T ~int | ~string](x T, xs [2]T) bool { return x in xs }`, ``},
		{`func _[T ~int | ~int8](x T) bool { return x in []T{1, 2} }`, ``},
		{`func _[T any](x T, xs []T) bool { return x in xs }`, `1:47: invalid operation: x in xs (incomparable types in type set)`},
		{`func _[T any](x T) bool { return x in []T{x} }`, `1:39: invalid operation: x in []T{…} (incomparable types in type set)`},
		{`func _[S ~[]int | ~[2]int](xs S) bool { return 1 in xs }`, `1:53: cannot use in with xs (variable of type S constrained by ~[]int | ~[2]int): the types that it can be do not have the same map, slice or array under them`},
	} {
		_, errs := checkGotySrc(t, ifExprPrelude+"//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

func TestInErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`c = s in []int{1}`, `1:5: cannot use s (variable of type string) as int value in the left operand of in`},
		{`c = i in m`, `1:5: cannot use i (variable of type int) as string value in the left operand of in`},
		{`c = nil in m`, `1:5: cannot use nil as string value in the left operand of in`},
		{`c = bs in [][]byte{}`, `1:11: invalid operation: bs in [][]byte{} (slice can only be compared to nil)`},
		{`c = fn in []Func{}`, `1:11: invalid operation: fn in []Func{} (func can only be compared to nil)`},
		{`c = any(i) in []int{}`, `1:5: cannot use any(i) (value of interface type any) as int value in the left operand of in: need type assertion`},
		{`c = "a" in "abc"`, `1:12: cannot use in with "abc" (untyped string constant): to look for something in a string, use package strings`},
		{`c = 'a' in s`, `1:12: cannot use in with s (variable of type string): to look for something in a string, use package strings`},
		{`c = i in ch`, `1:10: cannot use in with ch (variable of type chan int): it is not a map, a slice or an array`},
		{`c = i in i`, `1:10: cannot use in with i (variable of type int): it is not a map, a slice or an array`},
		{`c = i in nil`, `1:10: cannot use in with nil: it is not a map, a slice or an array`},
		{`c = i in T1`, `1:10: T1 (type) is not an expression`},
		{`c = T1 in []int{1}`, `1:5: T1 (type) is not an expression`},
		{`c = func() {}() in []int{1}`, `1:5: (func() literal)() (no value) used as value`},
		{`c = nope in []int{1, nope2}`, `1:5: undefined: nope; 1:22: undefined: nope2`},
		{`c = i in nope`, `1:10: undefined: nope`},
		{`c = nope in nope2`, `1:5: undefined: nope; 1:13: undefined: nope2`},
		{`i in []int{1}`, `1:1: i in []int{…} (untyped bool value) is not used`},
		{`i = i in []int{1}`, `1:5: cannot use i in []int{…} (untyped bool value) as int value in assignment`},
		{`const k = 1 in []int{1}`, `1:11: 1 in []int{…} (untyped bool value) is not constant`},
		{`for x in bs { }`, `1:5: undefined: x (to loop over values, use for _, x := range)`},
		{`for x in nope { }`, `1:5: undefined: x (to loop over values, use for _, x := range); 1:10: undefined: nope`},
		{`for x in []int{nope} { }`, `1:5: undefined: x (to loop over values, use for _, x := range); 1:16: undefined: nope`},
		{`for x in bs && c { }`, `1:5: undefined: x`},
		{`c = i in xs; var xs []int; _ = xs`, `1:10: undefined: xs`},
		{`if i in []int{1} { } else if s in m && i { }`, `1:30: invalid operation: s in m && i (mismatched types untyped bool and int)`},
	} {
		_, errs := checkGotySrc(t, ifExprPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

package types_test

import (
	"strings"
	"testing"
)

// These tests check the patterns for the elements of a slice and the fields of a struct.

const partsPrelude = `package p

enum Status {
	Pending
	Paid(total float64)
	Shipped(carrier, tracking string)
}

enum Level { Low; High }

type Customer struct {
	Name string
	VIP  bool
}

type Meta struct {
	Note string
	Tags []string
}

type Order struct {
	Meta
	*Extra
	ID       int
	Status   Status
	Customer Customer
	Items    []string
	Level    Level
	Next     *Order
	Any      any
	Err      error
}

func (Order) Total() int { return 0 }

type Extra struct{ More int }

type Pair[A, B any] struct {
	First  A
	Second B
}

type Tree struct {
	Value int
	Kids  []Tree
}

type IDs []int
type Same = Customer
type MyErr struct{ Code int }
func (*MyErr) Error() string { return "" }

var (
	o    Order
	po   *Order
	cu   Customer
	ss   []string
	nums []int
	ids  IDs
	bs   []bool
	st   []Status
	ls   []Level
	ll   [][]int
	arr  [3]int
	abs  [2]bool
	parr *[3]int
	pss  *[]string
	pair Pair[int, []bool]
	lp   Pair[Level, bool]
	tree Tree
	a    any
	e    error
	es   []error
	as   []any
	s    string
	i    int
	c    bool
	anon struct{ X, Y int }
)
const limit = 3
`

func checkParts(t *testing.T, tests []struct{ code, want string }) {
	t.Helper()
	for _, test := range tests {
		_, errs := checkGotySrc(t, partsPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestListPatterns(t *testing.T) {
	const missing = "1:5: match is not exhaustive: missing "
	checkParts(t, []struct{ code, want string }{
		// The types of the variables.
		{`s = match ss { [] => "", [x] => x, [x, _] => x, [first, ...rest] => first + rest[0] }`, ``},
		{`ids = match ids { [_, ...rest] => rest, _ => nil }`, ``},
		{`ids = match ids { [_, ...rest IDs, x int] => rest[x:], _ => nil }`, ``},
		{`i = match ll { [[x], ...] => x, [_, ...rest] => rest[0][0], [] => 1 }`, ``},
		{`i = match ss { [a, b string, ...rest []string, c, d string] => len(a + b + c + d + rest[0]), _ => 1 }`, ``},
		{`i = match st { [Status.Paid(t), ...] => int(t), [Status.Shipped(_, t)] => len(t), _ => 1 }`, ``},
		{`i = match es { [(e), x *MyErr, ...] => x.Code, [nil, x] if x == nil => 1, _ => 2 }`, ``},
		{`i = match as { [x int, y string, 1, "a", true, nil] => x + len(y), _ => 2 }`, ``},
		{`i = match arr { [x, y, z] => x + y + z }`, ``},
		{`i = match arr { [1, ...] => 1, [..., x] => x }`, ``},
		{`i = match (ss, c) { ([x], true) => len(x), (_, _) => 2 }`, ``},
		{`i = match ss { nil => 1, [] => 2, [_, ...] => 3 }`, ``},
		{`i = match ss { ["a", limit] => len(limit), _ => 2 }`, `1:22: cannot convert limit (untyped int constant 3) to type string; 1:36: invalid argument: limit (untyped int constant 3) for built-in len`},
		{`i = match nums { [limit] => 1, _ => 2 }`, ``},
		{`i = match ss { [...] => 1 }`, ``},
		{`i = match ss { [...rest] => len(rest) }`, ``},
		{`i = match ss { [..._] => 1 }`, ``},
		{`i = match arr { [...] => 1 }`, ``},

		// What is missing.
		{`i = match ss { [] => 1, [_] => 2 }`, missing + `[_, _, ...]`},
		{`i = match ss { [_, ...] => 1 }`, missing + `[]`},
		{`i = match ss { [_, _, ...] => 1 }`, missing + `[], [_]`},
		{`i = match ss { [..., _] => 1, nil => 2 }`, missing + `[]`},
		{`i = match ss { ["a", ..., "b"] => 1, [] => 2 }`, missing + `[_], [_, _, ...]`},
		{`i = match bs { [] => 0, [true, ...] => 1, [..., true] => 2 }`, missing + `[false], [false, ..., false]`},
		{`i = match bs { [] => 0, [true] => 1, [_, _, ...] => 2 }`, missing + `[false]`},
		{`i = match bs { [] => 0, [true, ...] => 1, [false, ...] => 2 }`, ``},
		{`i = match bs { [] => 0, [_] => 1, [true, ..., _] => 1, [false, ..., true] => 2 }`, missing + `[false, ..., false]`},
		{`i = match st { [] => 0, [Status.Paid(_), ...] => 1, [_, _, ...] => 2 }`, missing + `[Status.Pending], [Status.Shipped]`},
		{`i = match ll { [[]] => 0, [] => 1, [_, _, ...] => 2 }`, missing + `[[_, ...]]`},
		{`i = match ll { [[], ...] => 0, [] => 1 }`, missing + `[[_, ...], ...]`},
		{`i = match ss { [] => 1, [x, ...] if x == "" => 2 }`, missing + `[_, ...] (without a guard)`},
		{`i = match ss { ["a"] => 1 }`, missing + `[], [_], [_, _, ...]`},
		{`i = match ss { nil => 1 }`, missing + `_`},
		{`i = match abs { [true, _] => 1, [_, true] => 2 }`, missing + `[false, false]`},
		{`i = match abs { [true, ...] => 1, [..., true] => 2 }`, missing + `[false, false]`},
		{`i = match arr { [1, ...] => 1 }`, missing + `_`},
		{`i = match arr { [..., 1] => 1 }`, missing + `_`},
		{`i = match (bs, c) { ([], _) => 1, ([true, ...], true) => 2, (_, false) => 3 }`, missing + `([false, ...], true)`},
		{`i = match a { ([]int) => 1, _ => 2 }`, `1:15: []int is a type, and a pattern for its values needs a variable or _ before it: (_ []int)`},

		// Patterns that others have.
		{`i = match ss { [...] => 1, [] => 2 }`, `1:28: no value gets to this arm of match; 1:16: 	this pattern has them all`},
		{`i = match ss { ["a", ...] => 1, ["a", "b"] => 2, _ => 3 }`, `1:33: duplicate pattern ["a", "b"] in match expression; 1:16: 	previous pattern`},
		{`i = match ss { ["a", ..., "b"] => 1, ["a", "b"] => 2, ["a", ..., _, "b"] => 2, ["a", _, ...] => 3, _ => 3 }`, `1:38: duplicate pattern ["a", "b"] in match expression; 1:16: 	previous pattern; 1:55: duplicate pattern ["a", ..., _, "b"] in match expression; 1:16: 	previous pattern`},
		{`i = match ss { ["a", ..., "b"] => 1, ["a"] => 2, ["b"] => 3, ["b", ...] => 4, ["b", "c"] => 5, _ => 6 }`, `1:79: duplicate pattern ["b", "c"] in match expression; 1:62: 	previous pattern`},
		{`i = match ss { [] => 1, nil => 2, _ => 3 }`, `1:25: duplicate pattern nil in match expression; 1:16: 	previous pattern`},
		{`i = match ss { [_] => 1, [x] => len(x), [_, ...] => 3, _ => 3 }`, `1:26: duplicate pattern [_] in match expression; 1:16: 	previous pattern`},
		{`i = match arr { [1, ...] => 1, [1, 2, 3] => 2, [..., 3] => 3, [_, _, 3] => 4, [2, 2, 2] => 5, [_, 2, ...] => 5, [_, 2, _] => 6, _ => 7 }`,
			`1:32: duplicate pattern [1, 2, 3] in match expression; 1:17: 	previous pattern; 1:63: duplicate pattern [_, _, 3] in match expression; 1:48: 	previous pattern; 1:113: duplicate pattern [_, 2, _] in match expression; 1:95: 	previous pattern`},

		// Errors.
		{`i = match i { [] => 1, _ => 2 }`, `1:15: a pattern in brackets is for a slice or an array, but i has type int`},
		{`i = match s { [x, ...rest] => x + rest, _ => 2 }`, `1:15: a pattern in brackets is for a slice or an array, but s has type string`},
		{`i = match a { [x, y int] => y, _ => 2 }`, `1:15: a pattern in brackets is for a slice or an array, but a has type any: to know whether it has another type, use a variable of that one, as in (v []T)`},
		{`i = match pss { [] => 1, _ => 2 }`, `1:17: pss is a pointer, which can be nil, and this is a pattern for what it points to: use *pss`},
		{`i = match parr { [...] => 1, _ => 2 }`, `1:18: parr is a pointer, which can be nil, and this is a pattern for what it points to: use *parr`},
		{`i = match (parr, c) { ([...], _) => 1, _ => 2 }`, `1:24: parr is a pointer, which can be nil, and this is a pattern for what it points to: use *parr`},
		{`i = match po { [] => 1, _ => 2 }`, `1:16: a pattern in brackets is for a slice or an array, but po has type *Order`},
		{`i = match nope { [x, y int] => y, _ => 2 }`, `1:11: undefined: nope`},
		{`i = match ss { [..., x, ...] => 1, _ => 2 }`, `1:25: a pattern for a slice can have ... only once; 1:22: declared and not used: x`},
		{`i = match ss { [1] => 1, _ => 2 }`, `1:17: cannot convert 1 (untyped int constant) to type string`},
		{`const x = "a"; i = match ss { [x string, x] => len(x), _ => 2 }`, ``},
		{`i = match ss { [x, x] => len(x), _ => 2 }`, `1:20: x redeclared in this block; 1:17: 	other declaration of x`},
		{`i = match ss { [x, ...x] => len(x), _ => 2 }`, `1:23: x redeclared in this block; 1:17: 	other declaration of x`},
		{`i = match ss { [x, ...rest] => 1, _ => 2 }`, `1:17: declared and not used: x; 1:23: declared and not used: rest`},
		{`i = match ss { [x], [] => 1, _ => 2 }`, `1:17: a pattern with variables must be the only one of its arm: x; 1:17: declared and not used: x`},
		{`i = match ss { [x int] => x, _ => 2 }`, `1:19: x has type string, not int`},
		{`i = match ss { [x, ...rest, y int] => len(x) + y, _ => 2 }`, `1:31: y has type string, not int; 1:23: declared and not used: rest`},
		{`i = match ss { [...rest []int] => rest[0], _ => 2 }`, `1:25: rest has type []string, not []int; 1:44: no value gets to this arm of match; 1:16: 	this pattern has them all`},
		{`i = match ids { [...rest []int] => rest[0], _ => 2 }`, `1:26: rest has type IDs, not []int; 1:45: no value gets to this arm of match; 1:17: 	this pattern has them all`},
		{`i = match ss { [_, ...rest nope] => len(rest), _ => 2 }`, `1:28: undefined: nope`},
		{`i = match st { [Pending] => 1, [Status.Nope] => 2, [Level.Low] => 3, _ => 4 }`, `1:17: Pending needs its enum: Status.Pending; 1:40: enum Status has no variant Nope; 1:53: Level.Low is not a variant of Status, the type of st[0]`},
		{`i = match ls { [..., Status.Paid(_), _] => 1, _ => 4 }`, `1:22: Status.Paid is not a variant of Level, the type of ls[len(ls)-2]`},
		{`i = match arr { [1] => 1, [1, 2, 3, 4] => 2, [_, _, ..., _, _] => 3, _ => 4 }`, `1:17: the pattern has 1 elements, but arr has 3: its type is [3]int; 1:27: the pattern has 4 elements, but arr has 3: its type is [3]int; 1:46: the pattern has 4 elements, but arr has 3: its type is [3]int`},
		{`i = match arr { [_, ...rest] => rest[0], _ => 4 }`, `1:21: the rest of an array has no name in a pattern: for a slice with it, use the array as one, as in arr[:]`},
		{`i = match nil { [] => 1, _ => 4 }`, `1:11: use of untyped nil in match expression`},
		{`i = match nums { [len([x])] => 1, _ => 4 }`, `1:19: len is not a variant of an enum, so it cannot have variables`},
		{`i = match nums { [i + 1] => 1, _ => 4 }`, `1:19: i + 1 is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == i + 1`},
	})
}

func TestStructPatterns(t *testing.T) {
	const missing = "1:5: match is not exhaustive: missing "
	checkParts(t, []struct{ code, want string }{
		{`s = match cu { Customer{VIP: true} => "", Customer{Name: name, VIP: false} => name }`, ``},
		{`s = match cu { Same{VIP: true, Name: n string} => n, Customer{} => "" }`, ``},
		{`i = match o { Order{Items: []} => 1, Order{Status: Status.Paid(t), Customer: Customer{VIP: true}} if t > 1 => 2, Order{Items: [_, ...rest]} => len(rest) }`, ``},
		{`i = match o { Order{Note: "a", Tags: [t]} => len(t), Order{Meta: Meta{Note: n}} => len(n) }`, ``},
		{`i = match pair { Pair{First: 1} => 1, Pair[int, []bool]{Second: [true]} => 2, Pair{First: n} => n }`, ``},
		{`i = match tree { Tree{Kids: [Tree{Value: v}, Tree{Kids: [_, ...]}]} => v, Tree{} => 1 }`, ``},
		{`i = match (cu, c) { (Customer{VIP: true}, true) => 1, _ => 2 }`, ``},
		{`i = match o { Order{Any: n int} => n, Order{Err: x *MyErr, Any: nil} => x.Code, _ => 2 }`, ``},
		{`i = match *po { Order{ID: 1} => 1, _ => 2 }`, ``},

		// What is missing.
		{`i = match cu { Customer{VIP: true} => 1 }`, missing + `Customer{VIP: false}`},
		{`i = match cu { Customer{VIP: true, Name: "a"} => 1 }`, missing + `_`},
		{`i = match o { Order{Status: Status.Paid(_)} => 1, Order{Level: Level.Low} => 2 }`, missing + `Order{Status: Status.Pending, Level: Level.High}, Order{Status: Status.Shipped, Level: Level.High}`},
		{`i = match o { Order{Customer: Customer{VIP: true}} => 1, Order{Items: []} => 2 }`, missing + `Order{Customer: Customer{VIP: false}, Items: [_, ...]}`},
		{`i = match o { Order{Tags: []} => 1 }`, missing + `Order{Tags: [_, ...]}`},
		{`i = match o { Order{Meta: Meta{Tags: []}} => 1, Order{Tags: [_], Note: "a"} => 1 }`, missing + `Order{Meta: Meta{Tags: [_, ...]}}`},
		{`i = match lp { Pair{First: Level.Low} => 1, Pair{Second: true} => 2 }`, missing + `Pair{First: Level.High, Second: false}`},
		{`i = match cu { Customer{VIP: true} => 1, Customer{Name: n, VIP: false} if n != "" => 2 }`, missing + `Customer{VIP: false} (without a guard)`},
		{`i = match cu { Customer{Name: n} if n != "" => 2 }`, missing + `_`},
		{`i = match (cu, c) { (Customer{VIP: true}, true) => 1, (_, false) => 2 }`, missing + `(Customer{VIP: false}, true)`},

		// Patterns that others have.
		{`i = match cu { Customer{} => 1, Customer{VIP: true} => 2 }`, `1:33: no value gets to this arm of match; 1:16: 	this pattern has them all`},
		{`i = match cu { Customer{VIP: true} => 1, Customer{VIP: true, Name: "a"} => 2, _ => 3 }`, `1:42: duplicate pattern Customer{Name: "a", VIP: true} in match expression; 1:16: 	previous pattern`},
		{`i = match o { Order{Note: "a"} => 1, Order{Meta: Meta{Note: "a"}, ID: 1} => 2, _ => 3 }`, `1:38: duplicate pattern Order{Meta: Meta{Note: "a"}, ID: 1} in match expression; 1:15: 	previous pattern`},

		// Errors.
		{`i = match o { Order{Nope: 1} => 1, Order{items: 1} => 2, Order{Total: 1} => 3, _ => 4 }`,
			`1:21: unknown field Nope in struct literal of type Order; 1:42: unknown field items in struct literal of type Order, but does have Items; 1:64: Total is a method of Order, and not a field`},
		{`i = match cu { Customer{VIP: true, VIP: false} => 1, _ => 4 }`, `1:36: duplicate field VIP in a pattern`},
		{`i = match o { Order{Note: "", Meta: Meta{}} => 1, Order{Meta: _, Tags: []} => 2, _ => 4 }`, `1:31: the field Note is in Meta, which has a pattern too; 1:66: the field Tags is in Meta, which has a pattern too`},
		{`i = match o { Order{More: 1} => 1, _ => 4 }`, `1:21: More is in Extra, which is a pointer and can be nil`},
		{`type T struct { Ñu int }; i = match (T{}) { T{x} => 1, _ => 4 }`, `1:48: the pattern for a struct needs the name of each field, as in T{Ñu: ñu}`},
		{`var p Pair[int]; i = match p { Pair{First: 1} => 1, _ => 4 }`, `1:7: not enough type arguments for type Pair: have 1, want 2`},
		{`i = match cu { Customer{name, true} => 1, _ => 4 }`, `1:25: the pattern for a struct needs the name of each field, as in Customer{Name: name}`},
		{`i = match po { Order{ID: id} => id, _ => 4 }`, `1:16: po is a pointer, which can be nil, and this is a pattern for what it points to: use *po`},
		{`i = match o { Order{Next: Order{ID: id}} => id, _ => 4 }`, `1:27: o.Next is a pointer, which can be nil, and this is a pattern for what it points to`},
		{`i = match o { Customer{Name: n} => len(n), _ => 4 }`, `1:15: this is a pattern for Customer, but o has type Order`},
		{`i = match a { Customer{Name: n} => len(n), _ => 4 }`, `1:15: this is a pattern for Customer, but a has type any: to know whether it has type Customer, use a variable, as in (v Customer)`},
		{`i = match pair { Pair[int, int]{First: n} => n, _ => 4 }`, `1:18: this is a pattern for Pair[int, int], but pair has type Pair[int, []bool]`},
		{`i = match cu { Pair{First: n} => n, _ => 4 }`, `1:16: this is a pattern for Pair[A, B any], but cu has type Customer`},
		{`i = match cu { Nope{Name: n} => len(n), _ => 4 }`, `1:16: undefined: Nope`},
		{`i = match cu { cu{Name: n} => len(n), _ => 4 }`, `1:16: cu is not a type`},
		{`i = match cu { Customer{Name: n int, VIP: true} => n, _ => 4 }`, `1:33: n has type string, not int`},
		{`i = match cu { Customer{Name: n, VIP: true} => 1, _ => 4 }`, `1:31: declared and not used: n`},
		{`i = match cu { Customer{Name: 1} => 1, _ => 4 }`, `1:31: cannot convert 1 (untyped int constant) to type string`},
		{`i = match o { Order{Level: Low, Status: Status.Paid} => 1, _ => 4 }`, `1:28: Low needs its enum: Level.Low`},
		{`i = match o.Status { Status.Paid{Total: 1} => 1, Status.Pending{} => 2, _ => 4 }`, `1:22: Status.Paid is a variant of an enum, whose data are in parentheses: Status.Paid(total); 1:50: Status.Pending is a variant of an enum, and has no data: write it without {}`},
		{`i = match o.Status { Paid{Total: 1} => 1, _ => 4 }`, `1:22: Status.Paid is a variant of an enum, whose data are in parentheses: Status.Paid(total)`},
		{`i = match ids { IDs{1, 2} => 1, _ => 4 }`, `1:17: IDs is not a struct: a pattern for a slice or an array has no type, as in [a, b]`},
		{`i = match i { Level{} => 1, _ => 4 }`, `1:15: Level is not a struct, so it has no pattern with fields`},
		{`i = match nope { Customer{Name: n} => len(n), Pair{First: f} => f, _ => 4 }`, `1:11: undefined: nope`},
		{`i = match anon { struct{ X, Y int }{X: 1} => 1, _ => 4 }`, `1:18: struct{X, Y int}{…} is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == struct{X, Y int}{…}`},
	})
}

func TestPartsAfterIs(t *testing.T) {
	checkParts(t, []struct{ code, want string }{
		{`if ss is ["add", name] && name != "" { s = name }`, ``},
		{`if ss is [_, ...rest] { s = rest[0] }`, ``},
		{`if ss is [] { s = "" }`, ``},
		{`if (cu is Customer{VIP: true, Name: n}) && n != "" { s = "" }`, ``},
		{`if (cu is Customer{VIP: true, Name: n} && n != "") { s = n }`, ``},
		{`c = o is Order{Items: [_], Status: Status.Paid(t)} && t > 1`, ``},
		{`c = !(arr is [1, ...])`, ``},

		{`c = ss is [...]`, `1:11: [...] takes any value, so there is nothing to ask`},
		{`c = ss is [...rest] && len(rest) > 1`, `1:11: [...rest] takes any value, so there is nothing to ask`},
		{`c = cu is Customer{Name: n} && n != ""`, `1:11: Customer{…} takes any value, so there is nothing to ask`},
		{`c = i is [1]`, `1:10: a pattern in brackets is for a slice or an array, but i has type int`},
		{`c = i is Customer{VIP: true}`, `1:10: this is a pattern for Customer, but i has type int`},
		{`c = ss is x`, `1:5: ss is a slice or an array: after is, it needs a pattern in brackets, as in [x, ...]`},
		{`c = arr is Level.Low`, `1:5: arr is a slice or an array: after is, it needs a pattern in brackets, as in [x, ...]`},
		{`c = cu is (x string)`, `1:5: cu is a struct: after is, it needs a pattern with some of its fields, as in Customer{Name: name}`},
		{`c = i is 1`, `1:5: i (variable of type int) is not of an enum nor an interface, so it cannot be one of its variants nor have another type`},
		{`c = a is [1]`, `1:10: a pattern in brackets is for a slice or an array, but a has type any: to know whether it has another type, write that one, as in []T or (v []T)`},
		{`c = o.Status is Status.Paid{Total: 1}`, `1:17: Status.Paid is a variant of an enum, whose data are in parentheses: Status.Paid(total)`},
		{`if ss is [x] { }`, `1:11: declared and not used: x`},
	})
}

// TestPartsTypeParams tests the patterns for values whose type is a type parameter.
func TestPartsTypeParams(t *testing.T) {
	for _, test := range []struct{ decl, want string }{
		{`func f[S ~[]E, E any](x S) S { return match x { [_, ...rest] => rest, [] => nil } }`, ``},
		{`func f[E any](x []E, zero E) E { return match x { [v, ...] => v, [] => zero } }`, ``},
		{`func f[A [2]int](x A) int { return match x { [v, w] => v + w } }`, ``},
		{`func f[S []int | []string](x S) int { return match x { [] => 1, _ => 2 } }`, `1:56: a pattern in brackets is for a slice or an array, but x has type S`},
		{`func f[S string | []byte](x S) int { return match x { [] => 1, _ => 2 } }`, `1:55: a pattern in brackets is for a slice or an array, but x has type S`},
		{`func f[T any](x Pair[T, bool]) T { return match x { Pair{First: v} => v } }`, ``},
		{`func f[T any](x Pair[T, bool], z T) T { return match x { Pair[T, bool]{Second: true, First: v} => v, _ => z } }`, ``},
		{`func f[T Customer](x T) int { return match x { Customer{VIP: true} => 1, _ => 2 } }`, `1:48: this is a pattern for Customer, but x has type T`},
	} {
		_, errs := checkGotySrc(t, partsPrelude+"//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

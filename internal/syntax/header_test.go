package syntax_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// TestParseLiteralInHeader parses statements and expressions whose header has composite
// literals without parentheses. In the header of the others, the braces are those of the block.
func TestParseLiteralInHeader(t *testing.T) {
	for _, tt := range []struct {
		src  string // a statement, on the line 3
		want int    // how many literals there are in headers
		err  string // "" if it is valid
	}{
		{src: `if p == Point{1, 2} { }`, want: 1},
		{src: `if Point{1, 2} == p { }`, want: 1},
		{src: `if Point{1, 2} != Point{X: 1} && p == geo.Point{} || q == Pair[int, string]{1, "a"} { }`, want: 4},
		{src: `if p == &Point{1, 2} { } else if p == &geo.Pair[int]{} { } else { }`, want: 2},
		{src: `if p == Point{f(func() { a(); b() }), T{1}} { }`, want: 1},
		{src: `if p == Point{f: x => x} { }`, want: 1},
		{src: `if p == Point{f: $"a{if x := f(); x > 1 { 2 } else { 3 }}"} { }`, want: 1},
		{src: `match Point{$"{x => 1}"} { _ => { } }`, want: 1},
		{src: `if p == Point{X: match n { 1 => 2, _ => 3 }} { }`, want: 1},
		{src: "if p == Point{\n\tX: 1, // one\n\tY: 2,\n} { }", want: 1},
		{src: `if p := Point{1, 2}; p.X > 0 { }`, want: 1},
		{src: `if p, q := (Point{1, 2}), &Point{3, 4}; p != Point{5, 6} { }`, want: 2},
		{src: `if p, q := Point{1, 2}, 3; p.X > q { }`, want: 1},
		{src: `if Point{1, 2}.isZero() { }`, want: 1},
		{src: `if List{1, 2}[0] == 1 && len(List{1}[1:]) > 0 { }`, want: 1},
		{src: `if Point{1, 2} in points && p in Points{q} { }`, want: 2},
		{src: `if Point{1, 2} is Point{X: x} && x > 0 { }`, want: 1},
		{src: `if Options{}?.next?.on ?? false { }`, want: 1},
		{src: `if p ?? Point{1} == q { }`, want: 1},
		{src: `for _, x := range List{1, 2} { }`, want: 1},
		{src: `for range List{1, 2} { }`, want: 1},
		{src: `for _, x = range List{1, 2}[1:] { }`, want: 1},
		{src: `for p := Point{1, 2}; p != Point{3, 4}; p = Point{5, 6} { }`, want: 3},
		{src: `for ; p != Point{3, 4}; { }`, want: 1},
		{src: `for p != Point{3, 4} { }`, want: 1},
		{src: `switch Point{1, 2} { case p: }`, want: 1},
		{src: `switch p := Point{1, 2}; p { case Point{1, 2}: }`, want: 1},
		{src: `switch x := any(p); Point{1, 2}.X { }`, want: 1},
		{src: `switch x := Box{1}.value.(type) { }`, want: 1},
		{src: `match Point{1, 2} { Point{X: 1} => { }, _ => { } }`, want: 1},
		{src: `x := match Point{1, 2}.sum() { 3 => T{1}, _ => T{2} }`, want: 1},
		{src: `x := if p == Point{1, 2} { T{1} } else { T{2} }`, want: 1},
		{src: `x := go for _, x := range List{1, 2} { x * 2 }`, want: 1},
		{src: `go for range List{1, 2} { f(); g() }?`, want: 1},
		{src: `if h == () => { if p == Point{1, 2} { } } { }`, want: 1},

		// A go for in a header: the braces after its own are those of what has it there.
		{src: `match go for _, x := range list { f(x) } { (xs, nil) => xs, _ => nil }`},
		{src: `match go for range pkg.List { f() } { }`},
		{src: `match go for _, x := range list { f(x) } { [] => 1, _ => 2 } + g(1)`},
		{src: `x := match go for _, x := range list { f(x) } { [] => a, _ => b }.c[0]`},
		{src: `for _, x := range match go for _, x := range list { x } { [] => a, _ => b } { g(x) }`},
		{src: `if match go for _, x := range list { x } { [] => 1, _ => 2 } == 2 { g(x) }`},
		{src: `if n := match go for _, x := range list { x } { [] => 1, _ => 2 }; n == 2 { g(x) }`},
		{src: `switch go for _, x := range list { f(x) } { case nil: g(x) }`},
		{src: `for _, x := range go for _, x := range go for _, x := range list { x } { f(x) } { g(x) }`},
		{src: `for _, x := range go for _, x := range list { f(x) } { g(x) }; h()`},
		{src: `x := $"{match go for x := range list { x } { [] => 1, _ => 2 }:03d} {T{1}}"`},
		{src: `match go for x := range match go for x := range list { x } { [] => a, _ => b } { x } { [] => 1, _ => 2 }`},
		{src: `if match go for _, x := range List{1, 2} { x } { [] => 1, _ => 2 } == 2 { g(x) }`, want: 1},
		{src: `for _, x := range go for _, x := range go for _, x := range List{1, 2} { x } { f(x) } { g(x) }`, want: 1},
		{src: `if go for _, x := range List{1, 2} { f(x) } == go for i, x := range List{3} { f(x) } { }`, want: 2},
		{src: "if xs := go for _, x := range List{1, 2} { f(x) }\n\tlen(xs) > 1 { }", want: 1},
		{src: `if go for range List{1, 2} { }; ok { }`, want: 1},
		{src: `if match go for range List{1, 2} { g(1) } { [] => 1, _ => 2 }; ok { }`, want: 1},
		{src: `for _, x := range go for x := range List{1, 2} { y => x + y } { g(x(1)) }`, want: 1},
		{src: `if match go for _, x := range list { x } { [] => 1, _ => 2 } == 2 { g(x) } else if ok { } else { h() }`},
		{src: `n := if match go for _, x := range list { x } { [] => true, _ => false } { 1 } else { 2 }`},
		{src: `if nil == go for _, x := range list { f(x) } { g(x) }`},
		{src: `for i := 0; i < 2; list = go for _, x := range list { f(x) } { g(x) }`},
		{src: `if match go for _, x := range list { x } { [] => 1, _ => 2 } == Point{1, 2}.X { g(x) }`, want: 1},
		{src: `if match go for _, x := range list { x } { [] => a, _ => b } is Order{Paid: true} { g(x) }`},
		{src: `n := match go for _, x := range list { x } { [] => 1, _ => 2 } + Point{1, 2}.X`},
		{src: `if go for range List{1, 2} { f() }; ok { }`, want: 1},
		{src: `x, y := match go for x := range list { x } { [] => 1, _ => 2 }, 3`},
		{src: `f(match go for x := range list { x } { [] => 1, _ => 2 })`},
		{src: `x := () => { match go for x := range list { x } { [] => 1, _ => 2 } }`},
		{src: "match go for _, x := range list {\n\tf(x)\n} {\n\t[] => 1,\n\t_ => 2,\n}"},
		{src: `match go for x := range list { match go for y := range x { y } { [] => 1, _ => 2 } } { [1] => 1, _ => 2 }`},
		{src: `match go for x := range list { f(x) }? $"list" { [] => 1, _ => 2 }`},
		{src: `match go for _, x := range List{1, 2} { f(x) } { (xs, nil) => xs, _ => nil }`, want: 1},
		{src: `match go for _, x := range List{1, 2} { (y int) => x + y } { [g] => g(1), _ => 0 }`, want: 1},
		{src: `match go for _, x := range List{1, 2} { g := y => x + y; g(x) }? { [] => 1, _ => 2 }`, want: 1},
		{src: `match go for _, x := range List{1, 2} { f(x) }[0] { 1 => 1, _ => 2 }`, want: 1},
		{src: `for _, x := range go for _, x := range list { f(x) } { g(x) }`},
		{src: `for _, x := range go for _, x := range list { f(x) }? { g(x) }`},
		{src: `for _, x := range go for _, x := range List{1, 2} { f(x) } { g(x) }`, want: 1},
		{src: `for _, x := range go for _, x := range List{1, 2} { f(x) }? { g(x) }`, want: 1},
		{src: `if xs, err := go for _, x := range list { f(x) }; err != nil { }`},
		{src: `if xs, err := go for _, x := range List{1, 2} { f(x) }; err != nil { }`, want: 1},
		{src: `switch x, y := go for _, x := range List{1, 2} { f(x) }, 1; { }`, want: 1},

		{src: `if p == q { a }; b()`},
		{src: `if p == q { a: for { break a } }`},
		{src: `if p == Max { a }`},
		{src: `if p == Max{ a }; b()`},
		{src: `for i := range n { a }; b()`},
		{src: `for i := range N{ a }; b()`},
		{src: `for i := 0; i < N; i++ { a }; b()`},
		{src: `x := go for _, v := range xs { v }[0]`},
		{src: `x, y := go for _, v := range xs { v }, 1`},
		{src: `x := go for _, v := range xs { v } == nil && ok`},
		{src: `x := go for _, v := range Xs{ v }; b()`},
		{src: `x := match p { 1 => a, _ => b }.c + 1`},
		{src: `x := match p { a => T{1} }; b()`},
		{src: `if ok{ a }`},
		{src: `if ok { }`},
		{src: `if p == Max{}`},
		{src: `switch p { case q: }`},
		{src: `switch p {}`},
		{src: `if (Point{1, 2}) == p && (q == Point{3, 4}) && f(Point{5, 6}) { }`},
		{src: `if (p) { a }`},

		// Somebody is writing it.
		{src: `if p == Point{X: 1}`, want: 1, err: "3:21: expected '{', found "},
		{src: `if p == geo.Point{X}`, want: 1, err: "3:22: expected '{', found "},
		{src: `if p == point{x: 1}`},
		{src: `if p == Point{1, 2}`, err: "3:16: expected"},
	} {
		src := " func f() {\n\n\t" + tt.src + "\n}"
		goty := tt.want > 0 || strings.Contains(tt.src, "=>") || strings.Contains(tt.src, "go for") || strings.Contains(tt.src, " := if ")
		file := checkParseFile(t, src, tt.err, goty)
		if file == nil {
			continue
		}
		got := 0
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.CompositeLit); ok && lit.InHeader {
				got++
			}
			return true
		})
		if got != tt.want {
			t.Errorf("%s: %d literals in headers, want %d", tt.src, got, tt.want)
		}
	}
}

func TestFormatLiteralInHeader(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"if p==Point{1,2}{\n}", "if p == Point{1, 2} {\n}"},
		{"for _,x:=range List{1,2}{f(x)}", "for _, x := range List{1, 2} {\n\tf(x)\n}"},
		{"for _, x := range List{\n1, // one\n2,\n}{\nf(x)}", "for _, x := range List{\n\t1, // one\n\t2,\n} {\n\tf(x)\n}"},
		{"match Point{1, 2}{_=>{}}", "match Point{1, 2} { _ => {} }"},
		{"x := go for range List{1,2}{ 1 }", "x := go for range List{1, 2} { 1 }"},
		{"match go for _,x:=range list{f(x)}{(xs,nil)=>xs,_=>nil}", "match go for _, x := range list { f(x) } { (xs, nil) => xs, _ => nil }"},
		{"for p:=(Point{1,2});p!=Point{3,4};p=Point{5,6} { }", "for p := (Point{1, 2}); p != Point{3, 4}; p = Point{5, 6} {\n}"},

		// The parentheses that are not necessary, but are Go, stay.
		{"if p == (Point{1, 2}) {\n}", ""},
		{"if (p == Point{1, 2}) {\n}", ""},
		{"for range (List{1, 2}) {\n}", ""},
		{"match (Point{1, 2}) { _ => {} }", ""},
		{"x := go for range (List[int]{1, 2}[1:]) { 1 }", ""},
		{"x := go for range (List{1, 2}[1:]) { 1 }", ""},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

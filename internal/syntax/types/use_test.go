package types_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

const usePrelude = `type F struct{ n int }
func (*F) Close() error { return nil }
type Q struct{}
func (Q) Close() {}
type W struct{ *F }
type A struct{ Close func() error }
type B struct{}
func (B) Close(force bool) error { return nil }
type C struct{}
func (C) Close() (int, error) { return 0, nil }
type D struct{}
func (D) Close() int { return 0 }
type E interface{ Close() error }
type G2 struct{ v any }
func (G2) Close() {}
type G[T any] struct{ v T }
func (*G[T]) Close() error { return nil }
func open() (*F, error) { return nil, nil }
func quiet() Q { return Q{} }
func pair() (*F, *F) { return nil, nil }
func run(func() error) {}
//line f:1:1
`

func TestUse(t *testing.T) {
	const (
		lost   = "the error of closing f would be lost: use needs a function whose last result is error"
		inside = " cannot be after a use in a block that is not the body of the function: do it before, or put the block in another function"
		assign = "cannot assign to f: the value that use gives it is the one that is closed"
	)
	for _, test := range []struct{ decl, want string }{
		{`func _() error { use f := open()?; return nil }`, ``},
		{`func _() error { use f := open()?; f.n = 1; return nil }`, ``},
		{`func _() error { use f := F{}; return nil }`, ``},
		{`func _() error { use f := W{}; return nil }`, ``},
		{`func _() error { use f := &G[int]{}; return nil }`, ``},
		{`func _() { use f := quiet() }`, ``},
		{`func _(e E) error { use f := e; return nil }`, ``},
		{`func _[T E](e T) error { use f := e; return nil }`, ``},
		{`func _[T interface{ *F; Close() error }](e T) error { use f := e; return nil }`, ``},
		{`func _() error { for { use f := open()?; use g := quiet(); if f.n > 1 { break } }; return nil }`, ``},
		{`func _() (n int, err error) { if n > 0 { use f := open()?; return f.n, nil } else { return 1, nil } }`, ``},
		{`func _() { run(() => { use f := open()?; return nil }) }`, ``},
		{`func _() error { defer quiet(); use f := open()?; defer quiet(); errdefer f.Close(); recover(); return nil }`, ``},
		{`func _() error { { defer quiet(); recover(); use f := open()?; func() { defer quiet(); recover() }() }; defer quiet(); return nil }`, ``},
		{`func _(n int) error { x := match n { 1 => { use f := open()?; defer quiet(); return f.n }, _ => 2 }; _ = x; return nil }`, ``},
		{`func _() error { goto l; l: ; use f := open()?; return nil }`, ``},
		{`func _() error { l: ; { use f := open()?; goto l } }`, ``},
		{`func _() error { l: for { use f := open()?; continue l; break l } ; return nil }`, ``},
		{`func _() error { use f := open()?; { f := 1; f = 2; _ = f }; return nil }`, ``},

		{`func _() { use f := open() }`, `1:21: assignment mismatch: 1 variable but open returns 2 values`},
		{`func _() { use f := pair() }`, `1:21: assignment mismatch: 1 variable but pair returns 2 values`},
		{`func _() { use f := &F{} }`, `1:16: ` + lost},
		{`func _() int { use f := &F{}; return 1 }`, `1:20: ` + lost},
		{`func _() error { func() { use f := &F{} }(); return nil }`, `1:31: ` + lost},
		{`func _() error { x := () => { use f := &F{} }; x(); return nil }`, `1:35: cannot return the error of closing f from a lambda that nothing gives a type: assign it to a variable declared with one`},
		{`func _() { use _ := quiet() }`, `1:16: no new variables on left side of :=`},
		{`func _() { use f := 1 }`, `1:16: use needs a value with a method Close, and f, of type int, has no method Close`},
		{`func _() { use f := nil }`, `1:21: use of untyped nil in assignment`},
		{`func _() { use f := A{} }`, `1:16: use needs a value with a method Close, and f, of type A, has a field Close, which is not a method`},
		{`func _(e *E) { use f := e }`, `1:20: use needs a value with a method Close, and f, of type *E, has no method Close`},
		{`func _() { use f := B{} }`, `1:16: use needs a method Close without parameters that returns an error or nothing, and that of f is Close(force bool) error`},
		{`func _() { use f := C{} }`, `1:16: use needs a method Close without parameters that returns an error or nothing, and that of f is Close() (int, error)`},
		{`func _() { use f := D{} }`, `1:16: use needs a method Close without parameters that returns an error or nothing, and that of f is Close() int`},
		{`func _() { f := 1; use f := quiet(); _ = f }`, `1:29: cannot use quiet() (value of struct type Q) as int value in assignment; 1:24: no new variables on left side of :=`},
		{`func _() { use f := nope() }`, `1:21: undefined: nope`},
		{`func _() { use a.n := 1 }`, `1:16: undefined: a; 1:16: non-name a.n on left side of :=`},

		{`func _() error { for { use f := open()?; defer quiet() }; return nil }`, `1:42: a defer` + inside},
		{`func _() error { for { use f := open()?; if f.n > 1 { errdefer quiet() } }; return nil }`, `1:55: an errdefer` + inside},
		{`func _() error { if true { use f := open()?; println(recover()) }; return nil }`, `1:54: a recover` + inside},
		{`func _() { if true { use f := G2{recover()} } }`, `1:34: a recover cannot be in a use in a block that is not the body of the function: do it before, or put the block in another function`},
		{`func _() { use f := G2{recover()} }`, ``},
		{`func _() { if true { use f := G2{func() any { return recover() }()}; run(() => { recover(); return nil }) } }`, ``},
		{`func _(n int) error { match n { 1 => { use f := open()?; defer quiet() }, _ => {} }; return nil }`, `1:58: a defer` + inside},
		{`func _(n int) error { x := match n { 1 => { if n > 1 { use f := open()?; defer quiet() }; return 1 }, _ => 2 }; _ = x; return nil }`, `1:74: a defer` + inside},
		{`func _() error { l: use f := open()?; goto l }`, `1:21: a use cannot have a label; 1:44: goto l jumps back over the use at line 1: put what is after the label in a block`},
		{`func _() error { l: ; use f := open()?; { goto l } }`, `1:48: goto l jumps back over the use at line 1: put what is after the label in a block`},
		{`func _() error { goto l; use f := open()?; l: return nil }`, `1:23: goto l jumps over variable declaration at line 1`},
		{`func _() error { use f := open()?; f = nil; return nil }`, `1:36: ` + assign},
		{`func _() error { use f := open()?; func() { f, _ = open() }(); return nil }`, `1:45: ` + assign},
		{`func _() error { use f := open()?; f, g := pair(); _ = g; return nil }`, `1:36: ` + assign},
		{`func _() error { use f := open()?; for _, f = range []*F{} {}; return nil }`, `1:43: ` + assign},
	} {
		_, errs := checkGotyDecl(t, usePrelude+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

// TestClosings checks what the translation knows of each use.
func TestClosings(t *testing.T) {
	f, errs := checkGotyDecl(t, usePrelude+`func _(n int) (int, error) {
	use a := open()?
	if n > 1 {
		use b := quiet()
		return 1, nil
	}
	for {
		use c := open()?
		use d := quiet()
		if n > 2 { break }
	}
	x := match n { 1 => { use e := open()?; { use g := quiet(); panic(1) }; return 1 }, _ => 2 }
	switch n { case 1: use h := quiet(); fallthrough; default: use i := quiet(); for {} }
	return x, nil
}
`)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var got []string
	for s, c := range f.info.Closings {
		text := s.Decl.(*ast.AssignStmt).Lhs[0].(*ast.Ident).Name
		if c.Var.Name() != text {
			t.Errorf("the variable of %s is %s", text, c.Var.Name())
		}
		if c.Err {
			text += " err"
		}
		if c.Inner {
			text += " inner"
		}
		if f.info.Terminating[s] {
			text += " ends"
		}
		got = append(got, text)
	}
	slices.Sort(got)
	if want := "[a err b inner ends c err inner d inner e err g inner ends h inner ends i inner ends]"; fmt.Sprint(got) != want {
		t.Errorf("got  %v\nwant %s", got, want)
	}
}

// TestConverted checks which variables from before a := gives a value that would make a new one
// of another type.
func TestConverted(t *testing.T) {
	f, errs := checkGotyDecl(t, usePrelude+`type H func(int) int
func same[T any](x T) T { return x }
func see(...any) {}
func _(m map[int]int) {
	var a uint8
	a, n1 := 255, 1
	var b any
	b, n2 := 1, 2
	c := 1
	c, n3 := 2, 3
	var d error
	d, n4 := nil, 4
	var e error
	n5, e := open()
	var f E
	f, n6 := open()
	var g func(int) int
	g, n7 := same, 7
	var h H
	h, n8 := (x) => x, 8
	var i bool
	n9, i := m[1]
	var k int8
	k, n11 := 1 << c, 11
	var l func(int) int
	l, n12 := (x) => x, 12 // it has none by itself
	see(a, b, c, d, e, f, g, h, i, k, l, n1, n2, n3, n4, n5, n6, n7, n8, n9, n11, n12)
}
`)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var got []string
	for id := range f.info.Converted {
		got = append(got, id.Name)
	}
	slices.Sort(got)
	if got, want := strings.Join(got, " "), "a b d f g h k l"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

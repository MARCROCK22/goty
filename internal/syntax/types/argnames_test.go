package types_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const namesPrelude = defaultPrelude + `
enum Figure { Circle(r int); Rect(w, h int); Line(from, to int, by int) }
enum Pair[A, B any] { Both(left A, right B) }

func (f Figure) Scale(x, y int, z int = 3) int { return x }
func (p Pair[A, B]) Or(left A, right B, n int = 1) A { return left }

type holder struct{ Figure }

var (
	fig  Figure
	both = Pair.Both("a", 1)
	held holder
)

func sort[E any](xs []E, less func(E, E) bool, stable bool = false) []E { return xs }
func blank(_ int, b int)               {}
func noNames(int, string)              {}
func results() (n int, err error)      { return }
func last(xs ...int)                   {}
`

// TestArgNames tests the arguments of the calls that have names, in the order of the
// parameters.
func TestArgNames(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`one(n: 2)`, "2"},
		{`three(a: "a")`, `"a" =port =true`},
		{`three("a", c: false)`, `"a" =port false`},
		{`three("a", c: false, b: 3)`, `"a" 3 false`},
		{`three(c: false, b: 3, a: "a")`, `"a" 3 false`},
		{`three("a", 3, c: false)`, `"a" 3 false`},
		{`rest(b: "y")`, `=1 "y"`},
		{`rest(b: "y", a: 2)`, `2 "y"`},
		{`rest(2, b: "y")`, `2 "y"`},
		{`blank(1, b: 2)`, "1 2"},
		{`three(a: "a", 3)`, `"a" 3 =true`},
		{`three(a: "a", 3, c: false)`, `"a" 3 false`},
		{`three("a", b: 3, false)`, `"a" 3 false`},
		{`rest(a: 2, "y", "z")`, `2 "y" "z"`},
		{`rest(a: 2, b: "y", "z", "w")`, `2 "y" "z" "w"`},
		{`rest(a: 2, b: "y", []string{"z"}...)`, `2 "y" []string{…}`},
		{`_ = sort(xs: xs, (a, b) => a < b)`, `xs (a, b) => a < b =false`},
		{`_ = gen(x: "a", nil, 4)`, `"a" nil 4`},
		{`t.N(b: 1, a: 2)`, "2 1"},
		{`tp?.N(b: 1, a: 2)`, "2 1"},
		{`_ = fig.Scale(1, y: 2)`, "1 2 =3"},
		{`_ = fig.Scale(z: 1, y: 2, x: 3)`, "3 2 1"},
		{`_ = held.Scale(y: 2, x: 3)`, "3 2 =3"},
		{`_ = Figure.Circle(1).Scale(y: 2, x: 3)`, "3 2 =3"},
		{`_ = both.Or(right: 2, left: "b")`, `"b" 2 =1`},
		{`_ = Pair.Both(1, 2).Or(3, n: 4, right: 5)`, "3 5 4"},
		{`g.Put(x: "a")`, `"a" =nil`},
		{`g.Put(ys: []string{"a"}, x: "a")`, `"a" []string{…}`},
		{`_ = gen("a", n: 4)`, `"a" =nil 4`},
		{`_ = gen(f: x => x > 0, x: 1)`, `1 x => x > 0 =3`},
		{`_ = gen[string](x: "a")`, `"a" =nil =3`},
		{`_ = sort(less: (a, b) => a < b, xs: []int{1})`, `[]int{…} (a, b) => a < b =false`},
		{`_ = sort(stable: true, less: (a, b) => a < b, xs: xs)`, `xs (a, b) => a < b true`},
		{`all(xs: []int{1})`, `[]int{…}`},
		{`lib.Open("a", d: 1)`, `"a" =size 1`},
		{`file.Read(n: 1)?`, "1"},
		{`list.Add(1, n: 4)`, "1 =nil 4"},
		{`go three(c: true, a: "a")`, `"a" =port true`},
		{`anything(e: nil, x: 1)`, `1 nil`},
		{`_ = $"{one(n: 3)}"`, "3"},
		{`_ = one(n: one(n: 4))`, "one(n: 4) 4"},
		{`wait(d: 4)`, "4"},
		{`f := func(x int) int { return three(a: "b", c: true) }; _ = f`, ""},
	} {
		if strings.HasPrefix(test.code, "f := ") {
			continue // three has no results
		}
		info, errs := checkDefaults(t, namesPrelude+"func _() error {\n//line f:1:1\n"+test.code+"\nreturn nil\n}")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		var got []string
		ast.Inspect(info.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			if call.Names != nil && info.info.Defaults[call] != nil {
				t.Errorf("%s: it has its default values twice", test.code)
			}
			for _, arg := range info.info.Arguments[call] {
				if arg.Default != nil {
					got = append(got, "="+types.ExprString(arg.Default.Expr))
				} else {
					got = append(got, types.ExprString(call.Args[arg.Index]))
				}
			}
			for i := range call.Args {
				if name := call.ArgName(i); name != nil {
					if v, ok := info.info.Uses[name.Name].(*types.Var); !ok || v.Name() != name.Name.Name || v.Kind() != types.ParamVar || v.Origin() != v {
						t.Errorf("%s: %s is %v", test.code, name.Name.Name, info.info.Uses[name.Name])
					}
				}
			}
			return true
		})
		if got := strings.Join(got, " "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestDataNames tests the data with names of the variants of enums.
func TestDataNames(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`Figure.Circle(r: 1)`, "p.Figure: R=1 int"},
		{`Figure.Rect(w: 1, h: 2)`, "p.Figure: W=1 int, H=2 int"},
		{`Figure.Rect(h: 1, w: 2)`, "p.Figure: H=1 int, W=2 int"},
		{`Figure.Line(1, by: 2, to: 3)`, "p.Figure: By=2 int, To=3 int"},
		{`Pair[string, int].Both(right: 1, left: "a")`, "p.Pair[string, int]: Right=1 int, Left=\"a\" string"},
		{`Pair.Both(right: 1, left: "a")`, "p.Pair[string, int]: Right=1 B, Left=\"a\" A"},
		{`Pair.Both("a", right: 1)`, "p.Pair[string, int]: Right=1 B"},
		{`Pair.Both(left: "a", 1)`, "p.Pair[string, int]: Left=\"a\" A"},
		{`Figure.Line(from: 1, 2, by: 3)`, "p.Figure: From=1 int, By=3 int"},
	} {
		info, errs := checkDefaults(t, namesPrelude+"var x = "+test.code)
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		x := info.pkg.Scope().Lookup("x")
		var got []string
		ast.Inspect(info.file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				for i, arg := range call.Args {
					if name := call.ArgName(i); name != nil {
						field := info.info.Uses[name.Name].(*types.Var)
						got = append(got, fmt.Sprintf("%s=%s %s", field.Name(), types.ExprString(arg), field.Type()))
					}
				}
			}
			return true
		})
		if got := x.Type().String() + ": " + strings.Join(got, ", "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestArgNameErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`one(m: 1)`, `5: one has no parameter called m`},
		{`one(N: 1)`, `5: one has no parameter called N`},
		{`three(b: 1)`, `11: missing a in call to three`},
		{`t.N()`, `5: not enough arguments in call to t.N`},
		{`t.N(b: 1)`, `9: missing a in call to t.N`},
		{`sort(stable: true)`, `18: missing xs, less in call to sort`},
		{`three("a", a: "b")`, `12: a has two arguments in call to three`},
		{`three("a", b: 1, b: 2)`, `18: b has two arguments in call to three`},
		{`three("a", 1, true, c: false)`, `21: c has two arguments in call to three`},
		{`three("a", 1, true, 4, c: false)`, `21: too many arguments in call to three; 24: c has two arguments in call to three`},
		{`rest(1, "b", "c", a: 2)`, `19: a has two arguments in call to rest`},
		{`rest(rest: "c")`, `6: rest of rest cannot have a name in a call: it can have any number of arguments`},
		{`last(xs: 1)`, `6: xs of last cannot have a name in a call: it can have any number of arguments`},
		{`three(b: 1, "a")`, `13: an argument without a name cannot come after one that is out of its place: b is the argument 2 of three`},
		{`three(a: "a", c: true, 1, 2)`, `24: an argument without a name cannot come after one that is out of its place: c is the argument 3 of three`},
		{`three("a", c: true, b: 1, 2)`, `27: an argument without a name cannot come after one that is out of its place: c is the argument 3 of three`},
		{`three(nope: 1, "a", 1)`, `7: three has no parameter called nope`},
		{`three(a: "a", 1, true, 4)`, `24: too many arguments in call to three`},
		{`three(a: "a", 1, b: 2)`, `18: b has two arguments in call to three`},
		{`three(a: "a", "b")`, `15: cannot use "b" (untyped string constant) as int value in argument to three`},
		{`rest(b: "y", 2, 3)`, `14: an argument without a name cannot come after one that is out of its place: b is the argument 2 of rest`},
		{`blank(_: 1, b: 1)`, `7: blank has no parameter called _`},
		{`blank(b: 1)`, `11: missing the parameter 1 in call to blank`},
		{`noNames(1, b: "a")`, `12: noNames has no parameter called b`},
		{`three(a: 1)`, `10: cannot use 1 (untyped int constant) as string value in argument to three`},
		{`three("a", c: 1, b: "a")`, `21: cannot use "a" (untyped string constant) as int value in argument to three; 15: cannot use 1 (untyped int constant) as bool value in argument to three`},
		{`three(a: pair())`, `10: cannot use a name for the 2 values of pair()`},
		{`three(a: nope)`, `10: undefined: nope`},
		{`three(nope: nope)`, `13: undefined: nope; 7: three has no parameter called nope`},
		{`f := one; f(n: 1)`, `13: cannot use a name for an argument here: f is not a declared function or method`},
		{`T.M(t, n: 1)`, `8: cannot use a name for an argument here: T.M is not a declared function or method`},
		{`iface.M(n: 1)`, `9: cannot use a name for an argument here: iface.M is not a declared function or method`},
		{`func(a int) {}(a: 1)`, `16: cannot use a name for an argument here: (func(a int) literal) is not a declared function or method`},
		{`_ = Kind(x: 1)`, `10: cannot use a name for an argument here: a conversion has no parameters with names`},
		{`_ = len(v: "a")`, `9: cannot use a name for an argument here: the parameters of a built-in function have no names`},
		{`_ = sort(less: (a, b) => a < b, xs: 1)`, `17: cannot infer the type of a: write it, as in (a, b int) => a < b`},
		{`_ = sort(1, (a, b) => a < b)`, `14: cannot infer the type of a: write it, as in (a, b int) => a < b`},
		{`_ = gen(f: nil, n: 1)`, `21: missing x in call to gen`},
		{`all()`, `1: in call to all, cannot infer E (declared at p.gty:37:10)`},
		{`results(n: 1)`, `9: results has no parameter called n`},

		{`_ = Figure.Rect(w: 1)`, `21: missing h in Figure.Rect: Figure.Rect(w, h)`},
		{`_ = Figure.Rect(1, 2, h: 3)`, `26: wrong number of data for Figure.Rect: have 3, want 2, as in Figure.Rect(w, h)`},
		{`_ = Figure.Rect(1, w: 3)`, `20: Figure.Rect has two values for w`},
		{`_ = Figure.Rect(x: 1, w: 3)`, `17: Figure.Rect has no x: Figure.Rect(w, h)`},
		{`_ = Figure.Rect(h: "a", w: 3)`, `20: cannot use "a" (untyped string constant) as int value in h of Figure.Rect`},
		{`_ = Figure.Rect(h: 1, 2)`, `23: an argument without a name cannot come after one that is out of its place: h is the argument 2 of Figure.Rect`},
		{`_ = Figure.Rect(x: 1, 2)`, `17: Figure.Rect has no x: Figure.Rect(w, h)`},
		{`_ = Figure.Rect(w: 1, "a")`, `23: cannot use "a" (untyped string constant) as int value in h of Figure.Rect`},
		{`_ = Pair.Both(right: 1)`, `23: missing left in Pair.Both: Pair.Both(left, right)`},
		{`_ = match Figure.Circle(1) { Figure.Rect(w: a, h: b) => a, _ => 0 }`, `42: cannot use a name for an argument here: the data in a pattern is in order, as in Figure.Rect(w, h)`},
		{`_ = match Figure.Circle(1) { Figure.Rect(a, h: b) => a, _ => 0 }`, `45: cannot use a name for an argument here: the data in a pattern is in order, as in Figure.Rect(w, h)`},
	} {
		_, errs := checkDefaults(t, namesPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}")
		for i, err := range errs {
			err, _, _ = strings.Cut(err, "\n")
			errs[i] = strings.TrimPrefix(err, "1:")
		}
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

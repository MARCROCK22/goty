package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/testutil"
)

// coverModule is a module to measure coverage in. The files ending in .gty
// are .go files for go.
var coverModule = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.22\n",
	"lib/lib.gty": `// Package lib has statements of all kinds.
package lib

import "fmt"

type T struct{ n int }

func (t *T) Add(n int) *T {
	if n == 0 {
		return t
	} else if n < 0 {
		panic("negative")
	}
	for i := range 3 {
		switch i {
		case 0:
			t.n += n
		case 1:
		default:
			func() { t.n++ }()
		}
	}
	return t
}

func Generic[K comparable, V any](m map[K]V) (keys []K) {
	for k := range m { keys = append(keys, k) }
	return
}

func Unused() { fmt.Println("never") }

func Select(c chan int) int {
	select {
	case n := <-c:
		return n
	default:
	}
loop:
	for {
		break loop
	}
	return -1
}
`,
	"cov/README":  "where programs leave their counters\n",
	"lib/empty.s": "",
	// tool cover wants Go in every file of the profile.
	"lib/template.y":     "package lib\n\n\n\n\n\n\n\n\nfunc FromTemplate(b bool) int {\n\tif b {\n\t\treturn 1\n\t}\n\treturn 0\n}\n",
	"lib/asm.gty":        "package lib\n\nfunc NotMeasured() // assembly would go here\n",
	"lib/generated.gty":  "package lib\n\n//line template.y:10\nfunc FromTemplate(b bool) int {\n\tif b {\n\t\treturn 1\n\t}\n\treturn 0\n}\n",
	"lib/plain.go":       "package lib\n\nfunc Plain() int { return 1 }\n",
	"lib/only_plan9.gty": "package lib\n\nfunc Plan9() int { return 1 }\n",
	"lib/lib_test.gty": `package lib

import "testing"

func TestAdd(t *testing.T) {
	if got := new(T).Add(0).Add(2).n; got != 3 {
		t.Errorf("got %d", got)
	}
	FromTemplate(true)
}
`,
	"lib/x_test.gty": `package lib_test

import (
	"testing"

	"example.com/m/lib"
)

func TestGeneric(t *testing.T) {
	if len(lib.Generic(map[string]int{"a": 1})) != 1 || lib.Select(nil) != -1 {
		t.Error("wrong")
	}
}
`,
	"golib/golib.go":      "package golib\n\nfunc F(n int) int {\n\tif n > 0 {\n\t\treturn n\n\t}\n\treturn -n\n}\n",
	"golib/golib_test.go": "package golib\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { F(1) }\n",
	"untested/u.gty":      "package untested\n\nfunc U() int { return 1 }\n",
	"main.gty": `package main

import (
	"fmt"
	"os"

	"example.com/m/golib"
	"example.com/m/lib"
	"example.com/m/untested"
)

func main() {
	if len(os.Args) > 1 {
		fmt.Println(untested.U())
		return
	}
	fmt.Println(golib.F(2), lib.Plain(), lib.FromTemplate(false))
}
`,
	"main_test.gty": "package main\n\nimport \"testing\"\n\nfunc TestMain_(t *testing.T) { main() }\n",
}

var cgoModule = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.22\n",
	"c.gty": `package c

// static int add(int a, int b) { return a + b; }
import "C"

func Add(a, b int) int {
	if a == 0 {
		return b
	}
	return int(C.add(C.int(a), C.int(b)))
}
`,
	"c_test.gty": "package c\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Error(\"wrong\")\n\t}\n}\n",
}

var (
	testDuration = regexp.MustCompile(`\t(\(cached\)|[0-9.]+s)`)
	// tabwriter aligns the columns of tool cover -func, names included.
	blanks = regexp.MustCompile(`[ \t]+`)
)

// cleanCover leaves out of an output what changes from run to run, or with the
// length of the names.
func cleanCover(out string) string {
	out = testDuration.ReplaceAllString(out, "\tTIME")
	out = blanks.ReplaceAllString(out, " ")
	if strings.HasPrefix(out, "mode: ") {
		// go appends to a profile as the tests of the packages end.
		lines := strings.SplitAfter(out, "\n")
		slices.Sort(lines)
		out = strings.Join(lines, "")
	}
	return out
}

// TestCoverageMatchesGo wants go's coverage of a module from goty, with the
// same names, positions and counts.
func TestCoverageMatchesGo(t *testing.T) {
	t.Run("packages", func(t *testing.T) {
		compareWithGo(t, coverModule, cleanCover, []string{
			"test -cover ./...",
			"test -cover ./...", // from the cache
			"test -coverprofile=set.out ./...",
			"test -coverprofile count.out -covermode count ./lib",
			"test -covermode=atomic -coverpkg=./... -coverprofile=all.out ./...",
			"test -coverpkg=example.com/m/golib,example.com/m/untested -coverprofile=some.out . ./lib",
			"GOFLAGS=-cover test ./lib",
			"tool cover -func=set.out",
			"tool cover -func=all.out -o func.txt",
			"tool cover -html=set.out -o set.html",
			"list -cover -f {{.ImportPath}}:{{.Export}} ./golib",
			"! test -cover -run=None ./nowhere",
		}, "set.out", "count.out", "all.out", "some.out", "func.txt", "set.html")
	})
	t.Run("files", func(t *testing.T) {
		compareWithGo(t, coverModule, cleanCover, []string{
			"test -coverprofile=files.out lib/lib.gty lib/generated.gty lib/plain.go lib/lib_test.gty",
		}, "files.out")
	})
	t.Run("program", func(t *testing.T) {
		compareWithGo(t, coverModule, cleanCover, []string{
			"build -cover -coverpkg=./... -o ./app$EXE .",
			"GOCOVERDIR=$WORK/cov ./app$EXE",
			"GOCOVERDIR=$WORK/cov ./app$EXE x",
			"GOCOVERDIR=$WORK/cov run -cover . x",
			"tool covdata percent -i=cov",
			"tool covdata textfmt -i=cov -o=app.out",
			"tool cover -func=app.out",
		}, "app.out")
	})
	t.Run("toolexec", func(t *testing.T) {
		env, err := exec.LookPath("env")
		if err != nil {
			t.Skip(err)
		}
		if strings.Contains(env, " ") {
			t.Skipf("%s has a space in its name", env)
		}
		compareWithGo(t, coverModule, cleanCover, []string{
			"test -toolexec=" + env + " -coverprofile=c.out ./lib",
		}, "c.out")
	})
	t.Run("cgo", func(t *testing.T) {
		if !testutil.CgoWorks() {
			t.Skip("cgo is not available")
		}
		compareWithGo(t, cgoModule, cleanCover, []string{
			"test -coverprofile=c.out .",
			"tool cover -func=c.out",
		}, "c.out")
	})
}

// ifExprCoverage has a call hit(n, v), which returns v, at the beginning of each
// block, with if expressions that the translation moves around in every way.
const ifExprCoverage = `package m

func f(n int, ok bool) (r int, err error) {
	x := if hit(1, ok) { hit(2, n) } else { hit(3, -n) }
	x += if x > 2 { hit(4, 1) } else if x > 1 { hit(5, 2) } else { hit(6, 3) }
	take(hit(7, x), if ok { hit(8, 1) } else { hit(9, 2) }, if n > 2 { hit(10, 1) } else { hit(11, 2) })

	// The condition and the post statement move into the body.
	for i := 0; i < (if ok { hit(12, 2) } else { hit(13, 3) }); i += if ok { hit(14, 1) } else { hit(15, 2) } {
		hit(16, 0)
		if i == 1 {
			hit(17, 0)
			continue
		}
		hit(18, 0)
	}
	for i := if ok { hit(19, 5) } else { hit(20, 0) }; i < 1; i++ {
		hit(21, 0)
	}
	for (if false { hit(22, ok) } else { hit(23, false) }) {
		// It never runs.
	}
	a := []int{1, 2, 3}
	for a[if ok { hit(24, 0) } else { hit(25, 1) }] = range a {
		hit(26, 0)
	}
	for _, v := range if ok { a } else { hit(27, []int(nil)) } {
		hit(28, v)
	}

	if y := if ok { hit(29, 1) } else { hit(30, 2) }; y > 1 && (if n > 1 { hit(31, true) } else { hit(32, false) }) {
		hit(33, 0)
	} else if z := if n > 0 { hit(34, y) } else { hit(35, 0) }; z == 0 {
		hit(36, 0)
	} else if y > 5 {
		hit(37, 0)
	} else {
		hit(38, 0)
	}

	switch w := hit(39, n); w {
	case 7, if ok { hit(40, 1) } else { hit(41, 2) }:
		hit(42, 0)
	case if n > 2 { hit(43, 3) } else { hit(44, 4) }:
		hit(45, 0)
	default:
		hit(46, 0)
	}
	switch if ok { hit(47, 1) } else { hit(48, 2) } {
	case 1:
		hit(49, 0)
	}
	ch := make(chan int, 1)
	select {
	case ch <- if ok { hit(50, 1) } else { hit(51, 2) }:
		hit(52, 0)
	default:
		hit(53, 0)
	}

	count := 0
again:
	count += if ok { hit(54, 2) } else { hit(55, 1) }
	if count < 2 {
		hit(56, 0)
		goto again
	}
outer:
	for i := 0; i < (if ok { hit(57, 1) } else { hit(58, 2) }); i++ {
		hit(59, 0)
		for {
			hit(60, 0)
			continue outer
		}
	}

	switch any(if ok { hit(82, n) } else { hit(83, 0) }).(type) {
	case int:
		hit(84, 0)
	}

	g := if ok { func() int { hit(61, 0); return if n > 1 { hit(62, 1) } else { hit(63, 2) } } } else { func() int { return hit(64, 3) } }
	take(g(), g(), 0)
	v := ok && (if n > 1 { hit(65, true) } else { hit(66, false) }) || (if hit(67, n) > 0 { hit(68, true) } else { hit(69, false) })
	defer func() { r += if v { hit(70, 1) } else { hit(71, 2) } }()
	return if n > 2 { hit(72, 1) } else { if ok { hit(73, 2) } else { hit(74, 3) } }, nil
}

func take(a, b, c int) {}

var top, second = if hit(75, 1) > 2 { hit(76, 1) } else { hit(77, 2) }, f2(if false { hit(78, 1) } else { func() int { hit(79, 0); return if false { hit(80, 1) } else { 1 } }() })

func f2(n int) int { return hit(81, n) }
`

// tryCoverage is like ifExprCoverage, with calls with a "?": what it does with
// an error is a block.
const tryCoverage = `package m

import "errors"

func g(n int) (int, error) {
	if n == 2 {
		return hit(1, 0), errors.New("g")
	}
	return n, nil
}

func h(n int) error { _, err := g(hit(2, n)); return err }

func s(n int) (string, error) { return "s", h(n) }

func f(n int, ok bool) (r int, err error) {
	defer func() { hit(3, 0); raise(n, ok); check(n, ok); must(n, ok); calls(n) }()
	x := g(hit(4, n))? "a" + hit(5, "b")
	hit(6, x)
	h(hit(7, x-1))? hit(8, "c")
	y, z := hit(9, x), hit(10, 1)
	y = g(hit(11, x+1))? if ok { hit(12, "d") } else { hit(13, "e") + s(hit(14, n+1))? hit(15, "f") }
	hit(16, 0)
	if (g(hit(17, y+2))? hit(18, "g")) > 2 {
		hit(19, 0)
	} else if h(hit(20, n+1))? hit(21, "h"); hit(22, ok) {
		hit(23, 0)
	}
	for i := g(hit(24, 0))?; i < g(hit(25, 3))? hit(26, "i"); i += g(hit(27, 1))? {
		hit(28, 0)
	}
	w := func(a int) (int, error) { hit(29, 0); return g(hit(30, a))? hit(31, "j"), nil }(hit(32, n+z))? hit(33, "k")
	take(hit(34, w), (g(hit(35, n))? hit(36, "l")) + hit(37, 1), func() int { return hit(38, 1) }())
	return g(hit(39, n))? hit(40, "m"), nil
}

enum E error { A(n int) = "a"; B = "b" }

func raise(n int, ok bool) (int, error) {
	m := map[int]int{1: hit(41, 1), 2: 2}
	x := m[hit(42, n)] ?? E.A(hit(43, n))? hit(44, "c")
	hit(45, 0)
	x += match hit(46, x) { 1 => hit(47, 1), _ => { if ok { E.A(hit(48, 0))? }; hit(49, 0); return hit(50, 1) } }
	x += if hit(51, ok) { hit(52, 1) } else { E.A(hit(53, 1))? }
	m[3] ??= E.A(hit(54, 1))? err => hit(55, err)
	E.A(hit(56, 1))?
}

func check(n int, ok bool) error {
	var e E
	if ok { e = hit(57, E.B) }
	e? hit(58, "d")
	hit(59, 0)
	each := (n int) error => E.A(hit(60, n))?
	return each(hit(61, n))
}

func must(n int, ok bool) (r int) {
	defer func() { recover() }()
	m := map[int]int{1: hit(62, 1), 2: 2}
	x := m[hit(63, n)] ?? panic(hit(64, "a"))
	hit(65, 0)
	x += if hit(66, ok) { hit(67, 0) } else { panic(hit(68, "b")) }
	return match hit(69, x) { 1 => hit(70, 1), _ => { if ok { panic(hit(71, "c")) }; return hit(72, 1) } }
}

func find(n int) (int, E) { return hit(73, n), if n == 2 { hit(74, E.B) } else { nil } }

func calls(n int) error {
	x := find(hit(75, n))? hit(76, "a")
	hit(77, x)
	y := find(hit(78, x+1))?
	hit(79, y)
	return nil
}

func take(a, b, c int) {}
`

// matchCoverage is like ifExprCoverage, with match expressions: each arm is a
// block. A guard, after the first block of the statement, is outside.
const matchCoverage = `package m

enum Level { Low, Mid, High }

enum Shape {
	Circle(r int)
	Rect(w, h int)
	Empty
}

func (s Shape) Area() int {
	return match s {
		Shape.Circle(r) => hit(1, r*r*3)
		Shape.Rect(w, h) => hit(2, w*h)
		Shape.Empty => hit(3, 0)
	}
}

func f(n int, ok bool) (r int, err error) {
	defer func() { hit(4, 0) }()
	l := hit(5, Level(n%3))
	x := match l { Level.Low => hit(6, 1), Level.Mid => hit(7, 2), Level.High => hit(8, 3) }
	s := match n {
		0 => hit(9, Shape.Empty)
		1, 2 if ok => hit(10, Shape.Circle(n))
		_ if hit(11, n) > 2 => hit(12, Shape.Rect(n, x))
		_ => hit(13, Shape.Rect(1, 1))
	}
	hit(14, s.Area())
	match s {
		Shape.Circle(r) if hit(15, r) > 1 => { hit(16, r) }
		Shape.Circle(_) => {
			hit(17, 0)
			if ok {
				hit(18, 0)
			}
			hit(19, 0)
		}
		Shape.Rect(w, h) if w > 2 && h == 1 => hit(20, 0)
		Shape.Rect(_, h) if h == 1 => {
			hit(21, 0)
		}
		Shape.Rect => {}
		Shape.Empty => hit(22, 0)
	}
	hit(23, 0)
	for i := match ok { true => hit(24, 0), false => hit(25, 1) }; i < (match l { Level.Low => hit(26, 1), _ => hit(27, 2) }); i++ {
		hit(28, 0)
		match i {
			0 => { hit(29, 0); continue }
			_ => {
				hit(30, 0)
				if ok {
					hit(31, 0)
					break
				}
			}
		}
		hit(32, 0)
	}
	g := match ok {
		true => func() int { hit(33, 0); return match n { 3 => hit(34, 1), _ => hit(35, 2) } }
		false => func() int { return hit(36, 3) }
	}
	take(g(), g(), match x { 1 => if ok { hit(37, 1) } else { hit(38, 2) }, 2 => hit(39, 2), _ => hit(40, 0) })
	if (match l { Level.Low => hit(41, true), _ => hit(42, false) }) {
		hit(43, 0)
	} else if n > 4 {
		hit(44, 0)
	}
	switch match s { Shape.Circle(r) => hit(45, r), Shape.Rect(w, _) => hit(46, w), Shape.Empty => hit(47, 0) } {
	case 0:
		hit(48, 0)
	}
	match n { 1 => panicking(hit(49, 1)), 3 => { return hit(57, 1), nil }, _ => {} }
	return match l {
		Level.Low => hit(50, 4)
		_ if ok => hit(51, 5)
		_ => match n { 1 => hit(52, 5), _ => hit(53, 6) }
	}, nil
}

func take(a, b, c int) {}

func panicking(n int) {}

var top = match f2(1) { 1 => hit(54, "a"), _ => hit(55, "b") }

func f2(n int) int { return hit(56, n) }
`

// blockCoverage is like ifExprCoverage, with the blocks of match expressions that
// have a value, in place and in function literals.
const blockCoverage = `package m

enum Level { Low, Mid, High }

func f(n int, ok bool) (r int, err error) {
	l := hit(1, Level(n%3))
	x := match l {
		Level.Low => { return hit(2, 1) }
		Level.Mid => {
			hit(3, 0)
			if ok {
				return hit(4, 2)
			}
			hit(5, 0)
			return hit(6, 3)
		}
		Level.High => { if ok { return hit(7, 4) } else { hit(8, 0) }; return hit(9, 5) }
	}
	hit(10, 0)
	y := hit(11, 1) + match x {
		1 => {
			for i := range 3 {
				hit(12, 0)
				if i == 1 { return hit(13, i) }
			}
			return hit(14, 0)
		}
		2 => { defer hit(15, 0); odd(hit(16, n+x))? hit(17, "a"); hit(18, 0); return hit(19, 2) }
		3 => { hit(20, 0); return odd(hit(21, n+x))? hit(22, "b") }
		_ => match ok { true => { hit(23, 0); return hit(24, 3) }, _ => hit(25, 4) }
	}
	for i := 0; i < (match l { Level.Low => { hit(26, 0); return 1 }, _ => { return hit(27, 2) } }); i++ {
		hit(28, 0)
	}
	if (match l { Level.Low => { return hit(29, true) }, _ => { if ok { return hit(30, false) }; return hit(31, true) } }) {
		hit(32, 0)
	}
	each := (a int) => match a { 1 => { return hit(33, 1) }, _ => { hit(34, 0); return 2 } }
	hit(35, each(1) + each(2) + each(3))
	return match l { Level.Low => { if ok { return hit(36, 1) }; return hit(37, 2) }, _ => { return hit(38, y) } }, nil
}

var top = match take() { 1 => { hit(39, 0); return 1 }, _ => { return hit(40, 2) } }

func take() int { return 1 }

type none struct{}

func (none) Error() string { return "none" }

func odd(n int) (int, error) {
	if n%2 == 0 {
		return 0, none{}
	}
	return hit(41, n), nil
}
`

// lambdaCoverage is like ifExprCoverage, with lambdas: the body of each one is a
// block, whose code runs when the lambda is called.
const lambdaCoverage = `package m

enum Level { Low, High }

func each[T, R any](xs []T, f func(T) R) (rs []R) {
	for _, x := range xs {
		rs = append(rs, f(x))
	}
	return hit(1, rs)
}

func do(f func()) { f() }

func try(f func() (int, error)) (int, error) { return f() }

var add = (a, b int) => hit(2, a+b)

var ops = map[string]func(int) int{
	"neg": x => hit(3, -x),
	"abs": x => if x < 0 { hit(4, -x) } else { hit(5, x) },
	"no":  x => hit(6, x),
}

func f(n int, ok bool) (int, error) {
	xs := each([]int{1, 2, hit(7, 3)}, x => hit(8, x*n))
	ys := each(xs, (x) => {
		hit(9, 0)
		if x > 3 {
			return hit(10, 1)
		}
		return hit(11, 2)
	})
	do(() => { hit(12, 0) }); do(() => take(hit(13, len(ys))))
	do(() => {})
	zs := each(ys, y => (z int) => hit(14, y+z)); hit(15, 0)
	if each(xs, x => hit(16, x) > 2)[0] {
		hit(17, zs[0](1))
	}
	for _, g := range []func() int{() => hit(18, 1), () => hit(19, 2)} {
		if g() == 1 && ok { continue }
		hit(20, 0)
	}
	r := try(() => {
		m := try(() => odd(hit(21, n)))? hit(22, "a")
		return hit(23, m), nil
	})?
	defer () => { hit(24, 0) }()
	go () => {}()
	l := if ok { Level.Low } else { Level.High }
	h := match l { Level.Low => (x int) => hit(25, x), Level.High => x => { return hit(26, x) } }
	do(() => match l { Level.Low => take(hit(27, 1)), Level.High => { hit(28, 0) } })
	hit(29, ops["neg"](1) + ops["abs"](n-2) + add(1, 2))
	each(xs, _ => hit(30, 0)); if ok { return hit(31, h(r)), nil }
	return func() int { return hit(32, 1) }() + h(hit(33, 1)), nil
}

func take(a int) {}

func odd(n int) (int, error) {
	if n%2 == 0 {
		return 0, nil
	}
	return hit(34, n), nil
}
`

func TestCoverageLambda(t *testing.T) { checkCoverage(t, lambdaCoverage, 34, "33") }

func TestCoverageMatchBlocks(t *testing.T) { checkCoverage(t, blockCoverage, 41) }

func TestCoverageMatch(t *testing.T) { checkCoverage(t, matchCoverage, 57, "11", "15") }

// TestCoverageIfExpr checks the coverage of code with if expressions, whose
// branches are blocks: how many times each block of the source has run.
func TestCoverageIfExpr(t *testing.T) {
	checkCoverage(t, ifExprCoverage, 84, "75", "67")
}

func TestCoverageTry(t *testing.T) { checkCoverage(t, tryCoverage, 79, "22", "25", "27", "32", "37") }

// checkCoverage checks the coverage of source, a file m.gty with a function f
// that has calls of hit, as many as it says. Those that are in no block, outside
// functions or after the first block inside the same statement, are outside. It
// checks it too with the types that goty fmt writes.
func checkCoverage(t *testing.T, source string, wantCalls int, outside ...string) {
	for _, formatted := range []bool{false, true} {
		t.Run(fmt.Sprintf("formatted=%v", formatted), func(t *testing.T) {
			testCoverage(t, source, formatted, wantCalls, outside)
		})
	}
}

func testCoverage(t *testing.T, source string, formatted bool, wantCalls int, outside []string) {
	work := t.TempDir()
	for name, text := range map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"m.gty":  source,
		"hit.go": "package m\n\nvar hits = map[int]int{}\n\nfunc hit[T any](n int, v T) T {\n\thits[n]++\n\treturn v\n}\n",
		"m_test.go": `package m

import (
	"fmt"
	"testing"
)

func Test(t *testing.T) {
	for n := range 4 {
		f(n, true)
		f(n, false)
	}
	f(1, true)
	for n, c := range hits {
		fmt.Println("hits", n, c)
	}
}
`,
	} {
		writeFile(t, filepath.Join(work, name), text)
	}
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(gotyBin, args...)
		cmd.Dir = work
		cmd.Env = baseEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("goty %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	if formatted {
		run("fmt", "./...")
		text, err := os.ReadFile(filepath.Join(work, "m.gty"))
		if err != nil {
			t.Fatal(err)
		}
		source = string(text)
	}
	hits := make(map[string]string)
	for _, m := range regexp.MustCompile(`(?m)^hits (\d+) (\d+)$`).FindAllStringSubmatch(run("test", "-v", "-covermode=count", "-coverprofile=c.out", "."), -1) {
		hits[m[1]] = m[2]
	}

	type place struct{ line, col int }
	before := func(a, b place) bool { return a.line < b.line || a.line == b.line && a.col < b.col }
	type block struct {
		start, end  place
		stmts, text string
		used        bool
	}
	data, err := os.ReadFile(filepath.Join(work, "c.out"))
	if err != nil {
		t.Fatal(err)
	}
	var blocks []*block
	for _, m := range regexp.MustCompile(`(?m)^example\.com/m/m\.gty:(\d+)\.(\d+),(\d+)\.(\d+) (\d+) (\d+)$`).FindAllStringSubmatch(string(data), -1) {
		n := make([]int, 4)
		for i := range n {
			n[i], _ = strconv.Atoi(m[i+1])
		}
		blocks = append(blocks, &block{start: place{n[0], n[1]}, end: place{n[2], n[3]}, stmts: m[5], text: m[6]})
	}
	slices.SortFunc(blocks, func(a, b *block) int {
		if before(a.start, b.start) {
			return -1
		}
		return 1
	})
	for i, b := range blocks[1:] {
		if before(b.start, blocks[i].end) {
			t.Errorf("blocks %+v and %+v overlap", *blocks[i], *b)
		}
	}

	calls := 0
	for i, line := range strings.Split(source, "\n") {
		for _, m := range regexp.MustCompile(`hit\((\d+),`).FindAllStringSubmatchIndex(line, -1) {
			calls++
			n, at := line[m[2]:m[3]], place{i + 1, m[0] + 1}
			j := slices.IndexFunc(blocks, func(b *block) bool { return !before(at, b.start) && before(at, b.end) })
			if j < 0 {
				if !slices.Contains(outside, n) {
					t.Errorf("hit(%s) at %v is in no block", n, at)
				}
				continue
			}
			blocks[j].used = true
			want := hits[n]
			if want == "" {
				want = "0"
			}
			if blocks[j].text != want {
				t.Errorf("hit(%s) at %v runs %s times, but its block %+v has %s", n, at, want, *blocks[j], blocks[j].text)
			}
		}
	}
	if calls != wantCalls {
		t.Errorf("there are %d calls", calls)
	}

	if out := run("tool", "cover", "-func=c.out"); !strings.Contains(out, "m.gty:") || !strings.Contains(out, "take") {
		t.Errorf("tool cover -func:\n%s", out)
	}
	run("tool", "cover", "-html=c.out", "-o", "c.html")
	run("test", "-cover", "-covermode=atomic", ".")
}

// TestCoverageCache checks that the positions in a profile are those of the
// source now, and not those of one before with the same translation, whose
// instrumented package is in go's cache.
func TestCoverageCache(t *testing.T) {
	work := t.TempDir()
	writeFile(t, filepath.Join(work, "go.mod"), "module example.com/m\n\ngo 1.27\n")
	writeFile(t, filepath.Join(work, "m_test.go"), "package m\n\nimport \"testing\"\n\nfunc Test(t *testing.T) { f(true) }\n")
	for _, tt := range []struct{ src, block string }{
		{"package m\n\nfunc f(a bool) int {\n\treturn 1 + if a { 1 } else { 2 }\n}\n", "m.gty:4.31,4.34 1 0"},
		{"package m\n\nfunc f(a bool) int {\n\treturn 1 + if a { 1 } else { 2    }\n}\n", "m.gty:4.31,4.37 1 0"},
	} {
		writeFile(t, filepath.Join(work, "m.gty"), tt.src)
		cmd := exec.Command(gotyBin, "test", "-coverprofile=c.out", ".")
		cmd.Dir = work
		cmd.Env = baseEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("goty test: %v\n%s", err, out)
		}
		data, err := os.ReadFile(filepath.Join(work, "c.out"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), tt.block) {
			t.Errorf("%s\nwant a block %s in\n%s", tt.src, tt.block, data)
		}
	}
}

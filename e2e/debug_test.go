package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestDebugIfExpr steps through if expressions. The steps have to be the lines
// that run, in the order in which they do: an if expression in a composite
// literal, for example, comes before the rest of it.
func TestDebugIfExpr(t *testing.T) {
	out := debug(t, "break main.sum", "continue", "next 14", "continue", "next 8", "locals")(`package main

func pick(n int) int { return n * 2 }

func sum(ok bool, xs []int) int {
	total := if ok {
		pick(1)
	} else {
		pick(2)
	}
	total += pick(3) + if total > 2 { pick(4) } else { 5 }
	for i := 0; i < (if ok { len(xs) } else { 0 }); i++ {
		total += xs[i]
	}
	s := struct{ a, b int }{
		a: if ok { 1 } else { 2 },
		b: 3,
	}
	return if total > s.a+s.b {
		total
	} else {
		total + 1
	}
}

func main() {
	println(sum(true, []int{1, 2}), sum(false, nil))
}
`)
	checkSteps(t, out, "sum", "5 6 7 11 12 13 12 13 12 16 15 16 17 19 20 "+"5 6 9 11 12 16 15 16 17")
	if !regexp.MustCompile(`(?m)^total = 18$`).MatchString(out) {
		t.Errorf("no total among the variables:\n%s", out)
	}
}

// TestDebugTry steps through calls with a "?": there is no step in the code that
// returns the error, unless there is one. Then the context is next.
func TestDebugTry(t *testing.T) {
	out := debug(t, "break main.sum", "continue", "next 4", "locals", "next 2", "continue", "next 4")(`package main

import "strconv"

func sum(a, b string) (int, error) {
	n := strconv.Atoi(a)?
	m := strconv.Atoi(b)? "second " +
		b
	total := n + m
	println(
		total,
		strconv.Atoi(a)?,
	)
	return strconv.Atoi(a + b)?, nil
}

func main() {
	sum("1", "2")
	sum("1", "x")
}
`)
	checkSteps(t, out, "sum", "5 6 7 9 12 10 14 "+"5 6 7 8 7")
	if !regexp.MustCompile(`(?m)^total = 3$`).MatchString(out) {
		t.Errorf("no total among the variables:\n%s", out)
	}
}

// TestDebugMatch steps through match expressions: from the value to the arm that
// runs, with the guards that it tries. The variables of the pattern are there.
// After the arm, the step in the first line is the one of a type switch in Go.
func TestDebugMatch(t *testing.T) {
	out := debug(t, "break main.area", "continue", "next 3", "locals", "next 7", "continue", "next 6", "continue", "next 5")(`package main

enum Shape {
	Circle(r int)
	Rect(w, h int)
	Empty
}

func area(s Shape) int {
	size := match s {
		Shape.Circle(r) =>
			3 * r * r
		Shape.Rect(w, h) if w == h => w * w
		Shape.Rect(w, h) =>
			w * h
		Shape.Empty => 0
	}
	match size {
		0 => println("empty")
		n => {
			n++
			println(n)
		}
	}
	return size
}

func main() {
	area(Shape.Circle(2))
	area(Shape.Rect(2, 3))
	area(Shape.Empty)
}
`)
	checkSteps(t, out, "area", "9 10 11 12 10 18 19 20 21 22 25 "+"9 10 13 15 10 18 19 "+"9 10 16 10 18 19")
	if !regexp.MustCompile(`(?m)^r = 2$`).MatchString(out) {
		t.Errorf("no r among the variables:\n%s", out)
	}
}

// TestDebugMatchBlock steps through the blocks of a match that has a value, also
// into one that is a function literal in the translation. The last steps are
// those of a return statement in Go, with a deferred call after it.
func TestDebugMatchBlock(t *testing.T) {
	out := debug(t, "break main.area", "continue", "next 6", "continue", "next 5", "continue", "next 3", "break main.gty:21", "continue", "continue", "locals", "next 3")(`package main

enum Shape {
	Circle(r int)
	Rect(w, h int)
	Empty
}

func area(s Shape) int {
	size := match s {
		Shape.Circle(r) => {
			d := r * 2
			if d > 3 {
				return d
			}
			println(d)
			return 3 * d
		}
		Shape.Rect(w, h) => {
			n := w * h
			defer println(n)
			return n + 1
		}
		Shape.Empty => 0
	}
	println(size)
	return size
}

func main() {
	area(Shape.Circle(2))
	area(Shape.Circle(1))
	area(Shape.Empty)
	area(Shape.Rect(2, 3))
}
`)
	checkSteps(t, out, `area(?:\.func\d+)?`, "9 10 11 12 13 14 26 "+"9 10 11 12 13 16 "+"9 10 24 10 "+"9 21 22 23 22")
	if !regexp.MustCompile(`(?m)^n = \d+$`).MatchString(out) {
		t.Errorf("no n among the variables:\n%s", out)
	}
}

// TestDebugNestedPatterns steps through matches whose patterns have others, in both
// translations: a switch in another, and if statements.
func TestDebugNestedPatterns(t *testing.T) {
	out := debug(t, "break main.area", "continue", "next 3", "locals", "next 10", "continue", "next 11")(`package main

enum Shape {
	Circle(r int)
	Rect(w, h int)
	Empty
}

enum Option {
	Some(value Shape)
	None
}

func area(o Option) int {
	size := match o {
		Option.Some(Shape.Circle(r)) =>
			3 * r * r
		Option.Some(Shape.Rect(w, h)) if w == h => w * w
		Option.Some(Shape.Rect(w, h)) =>
			w * h
		Option.Some(Shape.Empty) => 0
		Option.None => -1
	}
	match o {
		Option.Some(Shape.Circle(1)) => println("one")
		Option.Some(Shape.Circle(r)) => {
			r++
			println(r)
		}
		_ => println("other")
	}
	return size
}

func main() {
	area(Option.Some(Shape.Circle(2)))
	area(Option.Some(Shape.Rect(2, 3)))
}
`)
	checkSteps(t, out, "area", "14 15 16 17 16 15 24 25 26 27 28 29 32 "+"14 15 16 18 19 20 16 15 24 25 26 30")
	if !regexp.MustCompile(`(?m)^r = 2$`).MatchString(out) {
		t.Errorf("no r among the variables:\n%s", out)
	}
}

// TestDebugParts steps through matches whose patterns are for slices and structs, in both
// translations: a switch, and if statements that leave the function.
func TestDebugParts(t *testing.T) {
	out := debug(t, "break main.area", "continue", "next 5", "locals", "next 3", "continue", "next 9")(`package main

enum Status {
	Paid(total int)
	Pending
}

type Order struct {
	Status Status
	Items  []int
}

func area(o Order) int {
	size := match o.Items {
		[] => 0
		[one] => one
		[first, ..., last] =>
			first + last
	}
	if o.Items is [5, ...rest] {
		println(len(rest))
	}
	return match o {
		Order{Status: Status.Paid(total)} if total > 1 =>
			total + size
		Order{Items: [x, _]} => x
		_ => size
	}
}

func main() {
	area(Order{Status.Paid(2), []int{2, 3}})
	area(Order{Status.Pending, []int{5, 3}})
}
`)
	checkSteps(t, out, "area", "13 14 15 16 17 18 20 24 25 "+"13 14 15 16 17 18 20 21 24 26")
	if !regexp.MustCompile(`(?m)^last = 3$`).MatchString(out) {
		t.Errorf("no last among the variables:\n%s", out)
	}
}

// TestDebugIs steps through conditions with is, whose translation can have several if
// statements. The variables of the pattern are in the block.
func TestDebugIs(t *testing.T) {
	out := debug(t, "break main.area", "continue", "next 2", "locals", "continue", "next 5", "continue", "next 14")(`package main

enum Shape {
	Circle(r int)
	Rect(w, h int)
	Empty
}

func area(s Shape, n int) int {
	if s is Shape.Circle(r) && r > n {
		return 3 * r * r
	} else if s is Shape.Rect(w, h) {
		println(w)
		return w * h
	}
	for s is Shape.Circle(r) {
		r--
		s = Shape.Circle(r)
		if s is Shape.Circle(0) { s = Shape.Empty }
	}
	big := s is Shape.Circle(r) &&
		r > 1
	return if big { 1 } else { 0 }
}

func main() {
	area(Shape.Circle(2), 1)
	area(Shape.Rect(2, 3), 1)
	area(Shape.Circle(2), 2)
}
`)
	checkSteps(t, out, "area", "9 10 11 "+"9 10 12 13 14 "+"9 10 12 16 17 18 19 16 17 18 19 16 21 23")
	if !regexp.MustCompile(`(?m)^r = 2$`).MatchString(out) {
		t.Errorf("no r among the variables:\n%s", out)
	}
}

// TestDebugErrdefer steps through a function that returns no error, and stops at the calls
// of errdefer of one that does. The variables that they use are there.
func TestDebugErrdefer(t *testing.T) {
	out := debug(t, "break main.open", "continue", "next 7", "break main.gty:12", "break main.undo", "clear 1", "continue", "print n", "print err", "continue", "stack", "continue", "stack")(`package main

import "errors"

func undo(n int) { println("undo", n) }

func open(n int) (int, error) {
	m := n * 2
	errdefer undo(m)
	errdefer func() {
		println("literal")
		undo(n)
	}()
	if n > 1 {
		return 0, errors.New("big")
	}
	return m, nil
}

func main() {
	open(1)
	open(2)
}
`)
	checkSteps(t, out, "open", "7 8 9 10 14 17 18 17")
	for _, want := range []string{
		`(?m)^> \[Breakpoint 2\] main\.open\.func2\(\) \./main\.gty:12 `,
		`(?m)^2\n(.*\n)?error\(\*errors\.errorString\) \*\{s: "big"\}`,
		`(?s)\[Breakpoint 3\] main\.undo.*\./main\.gty:12\n.*\./main\.gty:18\n.*\[Breakpoint 3\] main\.undo.*\./main\.gty:9\n.*\./main\.gty:18\n`,
	} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("no %s in the output:\n%s", want, out)
		}
	}
}

// TestDebugUse steps through a loop whose body goes into a function literal: Go calls it from
// the line of its end, and the debugger enters it from there. A stop in it has its variables,
// and the end of the block calls Close.
func TestDebugUse(t *testing.T) {
	out := debug(t, "break main.find", "continue", "next 2", "step", "next 3", "print name", "print f.name", "next 3", "break main.(*file).Close", "clear 1", "continue", "stack")(`package main

type file struct{ name string }

func (f *file) Close() error {
	println("close", f.name)
	return nil
}

func find(names []string, word string) (int, error) {
	for i, name := range names {
		use f := &file{name}
		size := len(f.name)
		if name == word {
			return i, nil
		}
		println(size)
	}
	return -1, nil
}

func main() {
	println(find([]string{"a", "b"}, "b"))
}
`)
	checkSteps(t, out, "find", "10 11 18 12 18")
	checkSteps(t, out, `find\.func1`, "12 13 14 17 18")
	for _, want := range []string{
		`(?m)^"a"\n(.*\n)?"a"$`,
		`(?s)\[Breakpoint 2\] main\.\(\*file\)\.Close.*\n0 .* in main\.\(\*file\)\.Close\n.* in main\.find\.func1\n +at \./main\.gty:18\n.* in main\.find\n +at \./main\.gty:18\n`,
	} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("no %s in the output:\n%s", want, out)
		}
	}
}

// TestDebugGoCalls steps through calls at the same time, which are the lines that they have in
// the source, and stops in one of them, that the goroutine calls from its line.
func TestDebugGoCalls(t *testing.T) {
	out := debug(t, "break main.load", "continue", "next 6", "print a", "print b", "clear 1", "break main.get", "continue", "stack")(`package main

import "errors"

func get(n int) (int, error) {
	if n < 0 {
		return 0, errors.New("bad")
	}
	return n * 2, nil
}

func load(n int) (int, error) {
	a, b := go (
		get(n),
		get(n+1),
	)?
	a += b
	return a, nil
}

func main() {
	load(1)
	load(-3)
}
`)
	checkSteps(t, out, "load", "12 13 14 15 16 17 18")
	for _, want := range []string{
		`(?m)^6$`, `(?m)^4$`,
		`(?s)\[Breakpoint 2\] main\.get.*\n0 .* in main\.get\n.*\n1 .* in main\.load\.func[12]\n +at \./main\.gty:1[45]\n`,
	} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("no %s in the output:\n%s", want, out)
		}
	}
}

// TestDebugGoFor steps through a loop for all the elements at the same time, whose lines are those
// of the source, and through the body for one of them, where its variables are.
func TestDebugGoFor(t *testing.T) {
	out := debug(t, "break main.load", "continue", "next 3", "print doubles", "clear 1", "break main.gty:16", "continue", "next 2", "print i", "print n", "print m", "stack")(`package main

import "errors"

func get(n int) (int, error) {
	if n < 0 {
		return 0, errors.New("bad")
	}
	return n * 2, nil
}

func load(list []int) ([]int, error) {
	doubles := go(1) for i, n := range list {
		m := get(n)?
		m++
		if i > 0 {
			return m + i
		}
		println(m)
		return m
	}?
	return doubles, nil
}

func main() {
	load([]int{1})
	load([]int{4, 5})
}
`)
	checkSteps(t, out, "load", "12 13 21 22")
	checkSteps(t, out, `load\.func1\.\d+`, "16 19 20")
	for _, want := range []string{
		`(?m)^\[\]int len: 1, cap: 1, \[3\]$`, `(?m)^0\n(.*\n)?4\n(.*\n)?9$`,
	} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("no %s in the output:\n%s", want, out)
		}
	}
}

// TestDebugAssert steps through a test: each assert is a line, or the lines of its
// condition.
func TestDebugAssert(t *testing.T) {
	out := debug(t, "break main.Test", "continue", "next 7", "print r", "next 2", "print n", "continue")(`package main

import "testing"

enum Shape { Circle(r int), Empty }

func double(n int) int { return n * 2 }

func Test(t *testing.T) {
	n, s := 2, Shape.Circle(3)
	assert n == 2, "a number"
	assert double(n) == 4 && double(n+1) == 6
	assert n > 5 ||
		double(n) == 4
	assert s is Shape.Circle(r) &&
		r == 3
	n++
	assert double(n) == 5, $"n is {n}"
	n++
}
`)
	checkSteps(t, out, "Test", "9 10 11 12 13 14 15 16 17 18")
	if !strings.Contains(out, "\n3\n") || strings.Contains(out, "could not find symbol") {
		t.Errorf("no value of r, or of n:\n%s", out)
	}
	if want := "main_test.gty:18: n is 3: assert double(n) == 5\n        double(n) = 6\n"; !strings.Contains(out, want) {
		t.Errorf("no %q in the output:\n%s", want, out)
	}
}

// TestDebugErrorEnum stops at the messages of an enum of errors: each one is a line of the
// method Error of its variant, whose receiver has the data. The one of a message with the
// format w is also that of Unwrap.
func TestDebugErrorEnum(t *testing.T) {
	out := debug(t, "break main.gty:6", "break main.gty:7", "break main.gty:16", "continue", "print e.Kind", "continue", "print kind", "continue", "print e.Err", "clear 2", "continue")(`package main

import "io"

enum E error {
	NotFound(kind string, id int) = $"{kind} {id} is missing"
	Query(sql string, err error)  = $"{sql}: {err:w}"
	Closed                        = "closed"
}

func main() {
	for _, err := range []error{E.NotFound("user", 1), E.Query("a", io.EOF), E.Closed} {
		println(err.Error())
		println(match err {
			E.NotFound(kind, id) if id > 0 =>
				"no " + kind,
			io.EOF                         => "the end",
			_                              => "other",
		})
	}
}
`)
	for _, want := range []string{
		`main\.ENotFound\.Error.*\./main\.gty:6\b`, `\n"user"\n`, `main\.EQuery\.Error.*\./main\.gty:7\b`,
		`\nerror\(\*errors\.errorString\) \*\{s: "EOF"\}\n`, `main\.main.*\./main\.gty:16\b`,
		`\nuser 1 is missing\n`, `\nno user\n`, `\na: EOF\n`, `\nthe end\n`, `\nclosed\n`, `\nother\n`,
	} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("no %s in the output:\n%s", want, out)
		}
	}
	if strings.Contains(out, "could not find symbol") {
		t.Errorf("a variable is not there:\n%s", out)
	}
}

// TestDebugIn steps through conditions with in: each one is a line, or the lines of the
// values of its slice and then the line of in again, as a call of Go does with its arguments.
func TestDebugIn(t *testing.T) {
	out := debug(t, "break main.main", "continue", "next 14", "print known", "next 1", "continue")(`package main

func double(n int) int { return n * 2 }

func main() {
	n, ns, ages := 2, []int{1, 2}, map[string]int{"ana": 1}
	if n in []int{1, 2} {
		println("a")
	}
	if n in ns && "bo" in ages {
		println("b")
	}
	for n in ns { n++ }
	known := "ana" in ages
	if double(n) in []int{
		5,
		6,
	} {
		println(known)
	}
	known = "bo" in ages || n in []int{4}
	println(known)
}
`)
	checkSteps(t, out, "main", "5 6 7 8 10 13 14 15 16 17 15 19 21 22 23")
	if !strings.Contains(out, "\ntrue\n") || strings.Contains(out, "could not find symbol") {
		t.Errorf("no value of known:\n%s", out)
	}
}

// TestDebugLambda stops at the bodies of lambdas and steps out of them into the
// function that calls them. The parameters are there.
func TestDebugLambda(t *testing.T) {
	out := debug(t, "break main.gty:14", "break main.gty:17", "continue", "continue", "args", "next 3", "continue", "next 2")(`package main

func fold[T, A any](xs []T, a A, f func(A, T) A) A {
	for _, x := range xs {
		a = f(a, x)
	}
	return a
}

func main() {
	words := []string{"ab", "c"}
	total := fold(words, 0,
		(n, word) =>
			n + len(word))
	long := fold(words, "", (best, word) =>
		if len(word) > len(best) {
			word
		} else {
			best
		})
	println(total, long)
}
`)
	for _, want := range []string{"n = 2", `word = "c"`} {
		if !strings.Contains(out, "\n"+want+"\n") {
			t.Errorf("no %s among the parameters:\n%s", want, out)
		}
	}
	checkSteps(t, out, `(?:main|fold)(?:\.func\d+|\[.*\])?`, "14 14 5 4 7 17 5 4")
}

// debug returns a function that debugs the program of a source file with Delve, or its
// tests if it has them, with some commands, and returns what it prints. "next 3" is next three times.
// It needs dlv in the PATH.
func debug(t *testing.T, commands ...string) func(source string) string {
	dlv, err := exec.LookPath("dlv")
	if err != nil {
		if os.Getenv("GOTY_REQUIRE_DLV") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	var script strings.Builder
	for _, c := range append(commands, "exit") {
		times := 1
		if n, ok := strings.CutPrefix(c, "next "); ok {
			c = "next"
			times, _ = strconv.Atoi(n)
		}
		script.WriteString(strings.Repeat(c+"\n", times))
	}
	return func(source string) string {
		t.Helper()
		work := t.TempDir()
		writeFile(t, filepath.Join(work, "go.mod"), "module example.com/m\n\ngo 1.27\n")
		name, build := "main.gty", []string{"build"}
		if strings.Contains(source, `import "testing"`) {
			name, build = "main_test.gty", []string{"test", "-c"}
		}
		writeFile(t, filepath.Join(work, name), source)
		writeFile(t, filepath.Join(work, "commands"), script.String())
		cmd := exec.Command(gotyBin, append(build, "-gcflags=all=-N -l", "-o", "app", ".")...)
		cmd.Dir = work
		cmd.Env = baseEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("goty %s: %v\n%s", build[0], err, out)
		}
		cmd = exec.Command(dlv, "exec", "./app", "--init", "commands", "--allow-non-terminal-interactive")
		cmd.Dir = work
		cmd.Env = append(baseEnv(), "XDG_CONFIG_HOME="+work)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("dlv: %v\n%s", err, out)
		}
		return regexp.MustCompile(`\x1b\[[0-9;]*m`).ReplaceAllString(string(out), "") // without colors
	}
}

// checkSteps checks the lines of a function of package main, or of its tests, where Delve
// stops.
func checkSteps(t *testing.T, out, function, want string) {
	t.Helper()
	var lines []string
	for _, m := range regexp.MustCompile(`(?m)^> .*(?:main|example\.com/m)\.`+function+`\(\) \./main(?:_test)?\.gty:(\d+)`).FindAllStringSubmatch(out, -1) {
		lines = append(lines, m[1])
	}
	if !slices.Equal(lines, strings.Fields(want)) {
		t.Errorf("lines %q, want %s\n%s", lines, want, out)
	}
}

// TestDebugStrings steps through a function with strings that have values inside:
// each is a line, or between back quotes those of its values, also when they call
// functions.
func TestDebugStrings(t *testing.T) {
	out := debug(t, "break main.f", "continue", "next 3", "locals", "next 15", "continue", "next 17")(`package main

import "errors"

func f(name string, n int) (string, error) {
	a := $"{name}: {n + 1:03d}"
	b := $` + "`" + `
{a}
	{double(n)} {if n > 1 {
		"many"
	} else {
		"few"
	}}
` + "`" + `
	c := []string{
		$"{a}",
		$"{b:q}",
	}
	check(n)? $"checking {n}"
	return $"{c[0]} {len(c[1])}", nil
}

func double(n int) int {
	return 2 * n
}

func check(n int) error {
	if n > 2 {
		return errors.New("too many")
	}
	return nil
}

func main() {
	for n := range 2 {
		s, err := f("n", 2*n+1)
		println($"{s}, {err}")
	}
}
`)
	checkSteps(t, out, "f", "5 6 9 12 7 8 7 8 9 8 9 7 16 17 15 19 20 "+"5 6 9 10 7 8 7 8 9 8 9 7 16 17 15 19")
	for _, want := range []string{`(?m)^a = "n: 002"$`, `msg: "checking 3: too many"`} {
		if !regexp.MustCompile(want).MatchString(out) {
			t.Errorf("no %s in the output:\n%s", want, out)
		}
	}
}

// TestDebugNil steps through operands with a "?." and through "??", without those that
// a nil skips. An operand of several lines has a step back to the first one after a
// call, as an assignment has in Go.
func TestDebugNil(t *testing.T) {
	out := debug(t, "break main.show", "continue", "next 9", "locals", "continue", "next 11")(`package main

type user struct {
	name string
	age  *int
	boss *user
}

func (u *user) get() *user { return u.boss }

func show(u *user) int {
	name := u?.boss?.name ??
		"nobody"
	println(name)
	age := u?.age ?? 18
	if u?.boss?.age == nil {
		age++
	}
	u?.
		get()?.
		get()
	println(
		u?.name ?? "none",
	)
	return u?.age ??
		age
}

func main() {
	n := 1
	show(&user{"a", &n, &user{}})
	show(nil)
}
`)
	checkSteps(t, out, "show", "11 12 14 15 16 17 19 20 19 21 "+"11 12 13 14 15 16 17 19 23 22 25 26")
	if !regexp.MustCompile(`(?m)^age = 2$`).MatchString(out) {
		t.Errorf("no age among the variables:\n%s", out)
	}
}

// TestDebugCoalesceAssign steps through "??=": the right is a step only in another line,
// and only if it runs.
func TestDebugCoalesceAssign(t *testing.T) {
	out := debug(t, "break main.fill", "continue", "next 5", "locals", "continue", "next 7")(`package main

type options struct {
	name *string
	tags map[string]int
}

func fill(o *options) *options {
	o ??= &options{}
	o.name ??=
		new("none")
	o.tags ??= map[string]int{}
	size := len(o.tags)
	o.tags["a"] ??= size
	return o
}

func main() {
	n := "a"
	fill(&options{&n, nil})
	fill(nil)
}
`)
	checkSteps(t, out, "fill", "8 9 10 12 13 14 "+"8 9 10 11 10 12 13 14")
	if !regexp.MustCompile(`(?m)^size = 0$`).MatchString(out) {
		t.Errorf("no size among the variables:\n%s", out)
	}
}

// TestDebugNilCall does it with a "??" after a call that returns an error.
func TestDebugNilCall(t *testing.T) {
	out := debug(t, "break main.show", "continue", "next 3", "locals", "continue", "next 5")(`package main

import "strconv"

func show(text string) int {
	n := strconv.Atoi(text) ??
		-1
	println(n)
	return strconv.Atoi(text) ??
		n
}

func main() {
	show("5")
	show("x")
}
`)
	checkSteps(t, out, "show", "5 6 8 9 "+"5 6 7 8 9 10")
	if !regexp.MustCompile(`(?m)^n = 5$`).MatchString(out) {
		t.Errorf("no n among the variables:\n%s", out)
	}
}

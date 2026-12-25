package transpile_test

import (
	"bytes"
	"cmp"
	"flag"
	"fmt"
	"go/token"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/transpile"
)

var (
	seed  = flag.Uint64("seed", 1, "seed of the first program of TestSemantics")
	seeds = flag.Int("programs", 2, "number of programs of TestSemantics")
)

// TestSemantics runs random code in two translations: the real one, which moves
// code out of its place, and one that has a function literal in the place of
// each expression of goty, and so leaves the order of evaluation to Go. They
// must do the same things in the same order. The compiler optimizes the code of
// the real one, as it has crashed with other directives in it: see positioner.
//
// The test does the same with counters for coverage in the code, which must
// count the same.
func TestSemantics(t *testing.T) {
	const funcs = 65
	for i := range *seeds {
		n := *seed + uint64(i)
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			g := &generator{Rand: rand.New(rand.NewPCG(n, 0))}
			src := g.program(funcs)
			dir := t.TempDir()
			write := func(name, text string) {
				t.Helper()
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			write("go.mod", "module m\ngo 1.27\n")
			write("main.go", semanticsMain)
			write("sy/sync.go", semanticsSync)
			for name, mode := range map[string]transpile.Mode{"real": transpile.Plain, "reference": transpile.Reference, "build": transpile.Build} {
				res, _, err := translate("/src/p_test.gty", []byte(src), mode)
				if err != nil {
					t.Fatalf("%s translation: %v\n%s", name, err, numbered(src))
				}
				if mode != transpile.Reference {
					res.Go = bytes.Replace(res.Go, []byte(`"sync"`), []byte(`"m/sy"`), 1) // with the same length, for the marks
				}
				write(name+"/p.go", string(res.Go))
				write(name+"/catch.go", semanticsCatch)
				write(name+"/fields.go", semanticsFields)
				if mode != transpile.Plain {
					write("covered"+name+"/p.go", withCounters(src, res))
					write("covered"+name+"/catch.go", semanticsCatch)
					write("covered"+name+"/fields.go", semanticsFields)
					write("covered"+name+"/count.go", semanticsCount)
				}
			}
			cmd := exec.Command("go", "run", "-gcflags=m/reference=-N -l", "-gcflags=m/coveredbuild=-N -l", "-gcflags=m/coveredreference=-N -l", ".")
			cmd.Dir = dir
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Errorf("%v\n%s\n%s", err, out, numbered(src))
			}
		})
	}
}

// withCounters returns the translation of src with a call of count before each
// statement and in each block, and the offset in the source as its argument.
func withCounters(src string, res *transpile.Result) string {
	f := transpile.Parse(token.NewFileSet(), "/src/p_test.gty", []byte(src))
	points := make(map[int]bool)
	add := func(pos token.Pos) { points[f.File.Offset(pos)] = true }
	elses, ends := make(map[int]bool), make(map[int]int) // where to write braces, as cmd/cover does
	list := func(stmts []ast.Stmt) {
		for _, s := range stmts {
			add(s.Pos())
		}
	}
	ast.Inspect(f.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			return n.Name.Name != "String" && n.Name.Name != "Error" // for the values of an assert, which the reference does not have
		case *ast.Variant: // and its message
			return false
		case *ast.BlockStmt:
			for _, s := range n.List {
				switch s.(type) {
				case *ast.CaseClause, *ast.CommClause:
					return true
				}
			}
			if src[f.File.Offset(n.Lbrace)] != '{' { // the statement of an arm
				add(n.Lbrace)
				return true
			}
			add(n.Lbrace + 1)
			list(n.List)
		case *ast.IfStmt:
			if n.Else != nil {
				at := f.File.Offset(n.Body.End())
				elses[at+strings.Index(src[at:], "else")+len("else")] = true
				ends[f.File.Offset(n.Else.End())]++
			}
		case *ast.CaseClause:
			add(n.Colon + 1)
			list(n.Body)
		case *ast.CommClause:
			add(n.Colon + 1)
			list(n.Body)
		case *ast.SwitchStmt:
			return len(n.Body.List) > 0
		case *ast.Branch:
			add(n.Lbrace + 1)
		case *ast.TryExpr:
			add(n.Question + 1)
		case *ast.CoalesceExpr:
			add(n.OpPos + 2)
		case *ast.Arm:
			if n.X != nil {
				add(n.X.Pos())
			}
		case *ast.LambdaExpr:
			if n.X != nil {
				add(n.X.Pos())
			}
		}
		return true
	})
	type insertion struct {
		at, src int
		text    string
	}
	var all []insertion
	insert := func(p int, text string) {
		for _, at := range res.Insertions(p) {
			all = append(all, insertion{at, p, text})
		}
	}
	for p := range points {
		insert(p, fmt.Sprintf("count(%d);", p))
	}
	for p := range elses {
		insert(p, fmt.Sprintf("{count(%d);", p))
	}
	for p, n := range ends {
		insert(p, strings.Repeat("}", n))
	}
	slices.SortFunc(all, func(x, y insertion) int { return cmp.Or(x.at-y.at, x.src-y.src) })
	var b strings.Builder
	last := 0
	for _, i := range all {
		b.Write(res.Go[last:i.at])
		b.WriteString(i.text)
		last = i.at
	}
	b.Write(res.Go[last:])
	return b.String()
}

func numbered(src string) string {
	var b strings.Builder
	n := 0
	for line := range strings.Lines(src) {
		n++
		fmt.Fprintf(&b, "%4d\t%s", n, line)
	}
	return b.String()
}

// semanticsSync is what the programs have for the package sync: each goroutine ends before the next
// one starts, and its panic goes on. So what they do has always the same order.
const semanticsSync = `package sync

import "sync"

type Mutex = sync.Mutex

type WaitGroup struct{}

func (*WaitGroup) Go(f func()) {
	done := make(chan any)
	go func() {
		defer func() { done <- recover() }()
		f()
	}()
	if r := <-done; r != nil {
		panic(r)
	}
}

func (*WaitGroup) Wait() {}
`

const semanticsMain = `package main

import (
	"fmt"
	"os"

	build "m/build"
	covered "m/coveredbuild"
	coveredReference "m/coveredreference"
	realp "m/real"
	reference "m/reference"
)

func main() {
	failed := false
	for i := range reference.Funcs {
		for n := range 4 {
			want := reference.Run(i, n)
			for name, run := range map[string]func(int, int) string{"real": realp.Run, "build": build.Run, "covered": covered.Run, "covered reference": coveredReference.Run} {
				if got := run(i, n); got != want {
					fmt.Printf("F%d(%d), %s translation:\n\tgot  %s\n\twant %s\n", i, n, name, got, want)
					failed = true
				}
			}
		}
		if got, want := fmt.Sprint(covered.Counts), fmt.Sprint(coveredReference.Counts); got != want {
			fmt.Printf("F%d, counters:\n\tgot  %s\n\twant %s\n", i, got, want)
			failed = true
		}
		if failed {
			os.Exit(1)
		}
	}
}
`

const semanticsPrelude = `package p

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
)

var log []any

func say(x ...any) { log = append(log, x...) }

func Run(i, n int) (s string) {
	log = nil
	steps = 0
	defer func() {
		if r := recover(); r != nil {
			// The panic of a match can have the path of the package, and addresses.
			say("panic", strings.ReplaceAll(withoutAddresses(fmt.Sprint(r)), reflect.TypeFor[N]().PkgPath()+".", "p."))
		}
		s = fmt.Sprint(log...)
	}()
	say("result", fmt.Sprint(Funcs[i](n, n&1 == 0, &Test{})))
	return
}

// A Test is what an assert needs to fail: see semanticsCatch.
type Test struct{}

func (*Test) Helper() {}

// Fatalf ignores what the methods of the values do for the message, which the reference does
// not have.
func (*Test) Fatalf(format string, args ...any) {
	before, stepsBefore := log, steps
	var text string
	uncounted(func() { text = fmt.Sprintf(format, args...) })
	log, steps = before, stepsBefore
	fatalf("%s", []any{text})
}

var fatalf func(format string, args []any)

var withoutAddresses func(string) string

var uncounted = func(do func()) { do() }

var steps int

// t and b are calls that leave a trace.
func t(id, v int) int {
	if steps++; steps > 2000 {
		panic("too long")
	}
	log = append(log, id)
	return v
}

func b(id int, v bool) bool { return t(id, 1) == 1 && v }

// up is a call that changes a variable.
func up(id int, p *int) int { *p++; return t(id, *p) }

func c(id, v int) chan int {
	ch := make(chan int, 2)
	ch <- t(id, v)
	return ch
}

func sum(xs ...int) (s int) {
	for _, x := range xs {
		s += x
	}
	return
}

func pair(x, y int) (int, int) { return x, y }

type S struct {
	f, g int
	p    *S
	c    Ct
}

// A Ct is a number with a text, which a method changes.
@[implements: fmt.Stringer, interface{ up(id int) bool }]
type Ct int

func (c Ct) String() string { return fmt.Sprint("ct", int(c)) }

func (c *Ct) up(id int) bool { *c++; return t(id, int(*c))&3 != 0 }

func (s S) m(x int) int { return s.f*3 + x }

func (s S) vs(x ...int) { say("vs", s.f, s.g); say(x) }

func (s *S) ps(x int) int { say("ps", s.f, s.g); return x }

// df, dm and dg are calls with some arguments for the parameters with a default
// value, given, and check the others.
func df(id, v, given int, x int = Lim + 1, s string = "),", p *Nd = nil) int {
	check(given > 0 || x == 8, given > 1 || s == "),", given > 2 || p == nil)
	return t(id, v) + x + len(s)
}

func (s S) dm(given int, x int = -Lim, l L = Lb, xs ...int) int {
	check(given > 0 || x == -7, given > 1 || l == 1, given > 2 || xs == nil)
	say("dm", x, l)
	return s.f + x + sum(xs...)
}

func dg[T any](v T, given int, n uint8 = 'a' - 95, list []T = nil) T {
	check(given > 0 || n == 2, given > 1 || list == nil)
	return append(list, v)[0]
}

// nf, nm and ng are for calls whose arguments have names. set has a bit for each
// parameter with a default value that has an argument.
func nf(id, a, b int, x int = Lim + 2, s string = "nf", p *Nd = nil, set int = 0, rest ...int) int {
	check(set&1 != 0 || x == 9, set&2 != 0 || s == "nf", set&4 != 0 || p == nil)
	return t(id, a) - 2*b + 3*x + len(s) + sum(rest...)
}

func (s *S) nm(a int, f func(int) int, l L = Lb, set int = 0) int {
	check(set&1 != 0 || l == 1)
	say("nm", a, l)
	return f(a) - s.f
}

// qu and qs have queries of SQL.
func qu(id int, query string, args ...any) int {
	say("qu", query)
	say(args...)
	return t(id, len(args)) + len(query)
}

func (s *S) qs(a int, sql string, args ...any) (int, error) { return f1(a, qu(s.f, sql, args...)) }

func ng[T any](v T, f func(T) T, n uint8 = 3, list []T = nil, set int = 0) (T, error) {
	check(set&1 != 0 || n == 3, set&2 != 0 || list == nil)
	if n == 5 {
		return v, &E{5}
	}
	return f(append(list, v)[0]), nil
}

// Df is for literals without some of the fields that have a default value: set has a bit
// for each one that is there.
type Df struct {
	id, v int @[required]
	x     int = Lim + 3
	s     string = "df"
	Db
	p     *Nd = nil
	set   int
}

type Db struct { l L = Lb; r int @[required]; w, y int }

// A Pt can be compared.
type Pt struct{ a, b int }

func (f Df) sum() int {
	check(f.set&1 != 0 || f.x == 10, f.set&2 != 0 || f.s == "df", f.set&4 != 0 || f.l == 1, f.set&8 != 0 || f.p == nil)
	return t(f.id, f.v) + 2*f.x + len(f.s) - int(f.l) + f.r
}

const (
	Lim = 7
	Lb  = L.B
)

func check(ok ...bool) {
	for _, ok := range ok {
		if !ok {
			fmt.Println("not the default value")
			os.Exit(3)
		}
	}
}

func ptr(id int) *S { t(id, 0); return &S{f: id % 5, g: 1} }

// f0, f1 and f2 are calls that leave a trace, and fail sometimes.
func f0(id, v int) error {
	if t(id, v)&7 == 3 {
		return &E{id}
	}
	return nil
}

// ec is a channel with an error, and ef a field with one.
func ec(id, v int) chan error { c := make(chan error, 1); c <- f0(id, v); return c }
func ef(id, v int) *struct{ err error } { return &struct{ err error }{f0(id, v)} }

func f1(id, v int) (int, error) { return v + 1, f0(id, v) }

func f2(id, v int) (int, int, error) { return v + 1, v + 2, f0(id, v) }

// fe0, fe1 and fe2 are as those, with an enum of errors.
func fe0(id, v int) Ee { return if t(id, v) & 7 == 3 { ee(id, v) } else { nil } }

func fe1(id, v int) (int, Ee) { return v + 1, fe0(id, v) }

func fe2(id, v int) (a, b int, err Ee) { return v + 1, v + 2, fe0(id, v) }

// fe3 has something that can be missing too.
func fe3(id, v int) (int, bool, Ee) { return v, v & 1 == 0, fe0(id, v) }

func optEe(id, v int) (*int, Ee) { return opt(id + 1, v), fe0(id, v) }

// we returns a function for the context of a "?" in a function that returns an Ee.
func we(id int) func(error) Ee {
	t(id, 0)
	return func(err error) Ee { t(id, 1); return Ee.Wr(id & 3, err) }
}

// Those of a use. A Uc can fail when it closes, and a Uv is a value.
@[implements: interface{ Close() error }] type Uc struct{ id, v int }

func (u *Uc) Close() error {
	say("close", u.v)
	return f0(u.id, u.v)
}

type (
	@[implements: Uq] // what a use needs
	Uv struct{ v int }
)

func (u Uv) Close() { say("Close", u.v) }

type Uq interface{ Close() }

type Ue struct{ *Uc; Uv int }

func uc(id, v int) *Uc { return &Uc{id, t(id, v)} }

func uf(id, v int) (*Uc, error) { return uc(id, v), f0(id, v>>1) }

type E struct{ n int }

func (e *E) Error() string { return fmt.Sprint("E", e.n) }

// wrap and wf are functions for the context of a "?".
func (e *E) wrap(err error) error { t(e.n, 2); return fmt.Errorf("%w; %w", e, err) }

func ew(id int) *E { t(id, 3); return &E{id} }

func wf(id int) func(error) error {
	t(id, 0)
	return func(err error) error { t(id, 1); return fmt.Errorf("w%d: %w", id, err) }
}

var ErA, ErB = errors.New("a"), errors.New("b")

type Ve struct{ n int }

func (v Ve) Error() string { return fmt.Sprint("Ve", v.n) }

// er is a call that leaves a trace, and returns one of several errors, which can be
// in others.
func er(id, v int) error {
	switch t(id, v) & 15 {
	case 0:
		return nil
	case 1:
		return ErA
	case 2:
		return fmt.Errorf("w: %w", ErB)
	case 3:
		return &E{id}
	case 4:
		return fmt.Errorf("w: %w", &E{v})
	case 5:
		return Ve{v}
	case 6:
		return errors.Join(ErA, Ve{id})
	case 8, 9:
		return ee(id, v)
	case 10:
		return fmt.Errorf("w: %w", ee(id, v))
	case 11:
		return Ee.Wr(id & 3, ee(id, v))
	case 12:
		return Ee.Tw(nil, Ee.Cl)
	case 13:
		return Ee.Tw(ErB, ee(id, v))
	case 14:
		return Ee.Wr(v & 3, er(id, v >> 1))
	}
	return ErB
}

// The messages of Ee can leave a trace, and have statements.
enum Ee error {
	Mi(kind string, id int) = $"Mi {kind} {t(id, 1)}"
	Wr(id int, err error)   = ($"Wr {id:03d}: {err:w}")
	Tw(a, b error)          = $"{a:w} {ErA:w} {b:w}"
	Cl                      = "Cl"
	Ma(e int)               = match e & 7 { 0 => "none", n if n > 2 => $"{run1(n, (x) => x + e)}", _ => if b(e, e > 3) { $"{e}%" } else { "less" } }
}

func (e Ee) Id() int { return match e { Ee.Mi(_, id) => id, Ee.Wr(id, _) => id, Ee.Tw(_, Ee.Mi(_, id)) => id, Ee.Ma(id) => id, Ee.Tw, Ee.Cl => 7 } }

func ee(id, v int) Ee {
	return match t(id, v) % 8 {
		0 => Ee.Mi("a", id & 3),
		1 => Ee.Mi("b", v & 3),
		2 => Ee.Wr(v & 3, ErA),
		3 => Ee.Wr(1, Ee.Mi("a", v & 3)),
		4 => Ee.Tw(ErA, Ve{v}),
		5 => Ee.Cl,
		6 => Ee.Ma(v & 15),
		_ => nil,
	}
}

// an is a call that leaves a trace, and returns a value of one of several types.
func an(id, v int) any {
	return match t(id, v) % 18 {
		0 => nil, 1 => v, 2 => "s", 3 => &E{id}, 4 => Ve{v}, 5 => L(v & 3), 6 => v & 1 == 0, 7 => Sh.Ci(v), 8 => rc(id, v), 9 => nd(id, v), 10 => tx(id, v),
		11 => Op.So(v & 3), 12 => Ve{v & 3}, 13 => rc(id, v >> 1), 14 => tn(id, v), 15 => pa(id, v), 16 => *pa(id, v), _ => sh(id, v),
	}
}

type Bb bool

func bb(id int, v bool) Bb { return Bb(b(id, v)) }

enum L { A, B, C }

@[implements: interface{ Size() int }]
enum Sh { Ci(r int), Re(w, h int), Em }

@[implements: Or[T], interface{ Or(def T) T }]
enum Op[T any] { So(v T), No }

type Or[T any] interface{ Or(def T) T }

@[flag, json, implements: fmt.Stringer, interface{ Has(Fl) bool }]
enum Fl uint8 { X, Y = 8, XY = Fl.X | Fl.Y @[json: "xy"], Z }

func (s Sh) Size() int { return match s { Sh.Ci(r) => r, Sh.Re(w, h) => w * h, Sh.Em => 0, nil => 9 } }

func (o Op[T]) Or(def T) T { return match o { Op.So(v) => v, Op.No => def } }

// l, fl and sh are calls that leave a trace. Sometimes they return a value that no
// variant has.
func l(id, v int) L { return L(t(id, v) & 3) }

func fl(id, v int) Fl { return Fl(t(id, v) & 57) }

// js returns v as text, and that as a value, which are the same.
func js(v Fl) string {
	text, err := v.MarshalText()
	var back Fl
	if err == nil {
		err = back.UnmarshalText(text)
	}
	check(err == nil || v > 25, back == v || v > 25)
	return string(text)
}

func sh(id, v int) Sh {
	return match t(id, v) & 3 { 0 => Sh.Ci(v), 1 => Sh.Re(v, id & 3), 2 => Sh.Em, _ => nil }
}

// tx, tn and tl return texts for patterns, and Tm reads one of them.
func tx(id, v int) string {
	return []string{"", "1", "12", "a", "a:1", "1:a", "a:b:3", "3:4", "true", "-7:x", "<2>", "<a:1>", "a:", ":", "T3", "T1:2"}[t(id, v) & 15]
}

type Tx string

func tn(id, v int) Tx { return Tx(tx(id, v)) }

func tl(id, v int) []string { return strings.Split(tx(id, v), ":") }

type Tm struct{ n int }

func (m *Tm) UnmarshalText(text []byte) error {
	say("Tm", string(text))
	s, ok := strings.CutPrefix(string(text), "T")
	if !ok || s == "" { return errors.New("no T") }
	m.n = int(s[0] - '0')
	return nil
}

// li and rc are calls that leave a trace, and return a slice and a struct.
func li(id, v int) []int {
	n := t(id, v)
	return if n & 7 == 0 { nil } else { []int{n & 3, v >> 1 & 3, 3, id & 1}[:(n & 7) % 5] }
}

var gx = &[]int{1, 2, 3}

type Rc struct {
	A  int
	S  Sh
	Er error
	Rq
}

type Rq struct {
	Li []int
	Ok bool
	L  L
}

// Lists without a length.
func cl(id, v int) chan int {
	ch := make(chan int, 8)
	for _, x := range li(id, v) {
		ch <- x
	}
	close(ch)
	return ch
}

func sq(id, v int) func(yield func(int) bool) {
	return func(yield func(int) bool) {
		for i, x := range li(id, v) {
			if !yield(x) {
				say("stop", i)
				return
			}
		}
	}
}

func rc(id, v int) Rc { return Rc{v & 3, sh(id, v), er(id, v >> 1), Rq{li(id, v + id), v & 4 == 0, L(id & 3)}} }

// run0, run1, runErr and run call functions.
func run0(f func() int) int { return f() }

// Those that run at the same time write nothing in the log.
func p0(v int) error { return if v & 3 == 0 { &E{v} } else { nil } }
func p1(v int) (int, error) { return v * 3, p0(v) }
func p2(v, w int) (int, int, error) { return v ^ w, v + w, p0(v ^ w) }
func p3(v int) Ee { return if v & 3 == 0 { Ee.Wr(v, nil) } else { nil } }
func p4(v int) (int, Ee) { return v * 5, p3(v) }
func pv(v ...int) (s int) {
	for i, x := range v {
		s += x << i
	}
	return s
}
func pn(v ...any) {}
func pd(a, b int, x int = Lim + 2, s string = "pd", set int = 0) (int, string) { return a - b << 1 + x + set, s }
func (s S) pm(x int) int { return s.f*3 + x }
func (s *S) pp(x int) (int, error) { return s.f - x, p0(s.g) }

func run1[T any](x int, f func(int) T) T { return f(x) }

func runErr(f func(x, y int) (int, error), x int) (int, error) { return f(x, 3) }

func runEe(f func(x, y int) (int, Ee), x int) (int, Ee) { return f(x, 3) }

func run(f func()) int { f(); return len(log) & 3 }

func opErr(id, v int) (Op[int], error) { return op(id, v), f0(id, v) }
func op(id, v int) Op[int] { return if t(id, v) & 1 == 0 { Op.So(v) } else { Op.No } }

enum N { Pr(a L, s Sh), Nx(o Op[Sh]), Bo(b bool, n int), An(x any), Ze }

// These are the names that the translation of the enums would give to what it declares.
type LB struct{ FlX_ int }

type Taken interface { isSh(); isOp() }

var ShEm, NBo, opOr, FlXY_, FlXY = LB{1}, 2, 3, 4, 5

const OpSo, NAn = iota, ""

func shSize() int { return ShEm.FlX_ + NBo + opOr + FlXY_ + FlXY + OpSo + len(NAn) }

// nest is like l and sh, with variants in others.
func nest(id, v int) N {
	n := t(id, v) + id
	return match n % 7 {
		0, 1 => N.Pr(L(n & 3), sh(id, n >> 2)),
		2 => N.Nx(Op.So(sh(id, n >> 1))),
		3 => N.Nx(if n & 1 == 0 { Op.No } else { nil }),
		4 => N.Bo(n & 1 == 0, n & 3),
		5 => N.An(match n >> 3 & 7 { 0 => 1, 1 => "a", 2 => L.B, 3 => Sh.Ci(n & 3), 4 => Ve{n & 3}, 5 => "a1", 6 => nd(id, v), _ => nil }),
		6 => N.Ze,
		_ => nil,
	}
}

type Nd struct {
	v, w int
	ok   bool
	next *Nd
	opt  *int
	tags map[int]int
}

// The methods need a value.
func (d *Nd) add(x int) int           { return d.v + x }
func (d *Nd) self(x int) *Nd          { return if x & 1 == d.w & 1 { nil } else { d } }
func (d *Nd) two(x int) (int, int)    { return d.v, x }
func (d *Nd) do(xs ...any)            { say("do", d.v); say(xs...) }
func (d *Nd) try(id, v int) (int, error) { return f1(id, d.v + v) }
func (d *Nd) tryEe(id, v int) (int, Ee) { return fe1(id, d.v + v) }
func (d *Nd) fail(id, v int) error    { return f0(id, d.v + v) }
func (d *Nd) has(id, v int) (int, bool) { return has(id, d.v + v) }
func (d *Nd) both(id, v int) (int, bool, error) { return both(id, d.v + v) }
func (d *Nd) optErr(id, v int) (*int, error) { return optErr(id, d.v + v) }
func (d *Nd) optEe(id, v int) (*int, Ee) { return optEe(id, d.v + v) }

func (d *Nd) String() string {
	if d == nil {
		return "nil"
	}
	opt := "nil"
	if d.opt != nil {
		opt = fmt.Sprint(*d.opt)
	}
	return fmt.Sprint("N{", d.v, d.w, d.ok, opt, d.tags, d.next, "}")
}

// nd, fd and opt are calls that leave a trace, and return a nil sometimes.
func nd(id, v int) *Nd {
	n := t(id, v) + id
	if n & 3 == 0 {
		return nil
	}
	d := &Nd{v: v, w: id, ok: n & 1 == 0}
	if n & 4 == 0 {
		d.next = &Nd{v: n, opt: &d.v, tags: map[int]int{1: 5}}
	} else {
		d.opt, d.tags = &d.w, map[int]int{0: 1, 2: n}
	}
	return d
}

func fd(id, v int) (*Nd, error) { return nd(id + 1, v), f0(id, v) }

func opt(id, v int) *int { return if t(id, v) & 1 == 0 { nil } else { &v } }

// has, both and optErr say in other ways whether there is a value.
func has(id, v int) (int, bool) { return v, t(id, v) & 1 == 0 }

func both(id, v int) (int, bool, error) { return v, v & 1 == 0, f0(id, v) }

func optErr(id, v int) (*int, error) { return opt(id + 1, v), f0(id, v) }

// Pa and Pq have fields that can be absent. The method String of Pa is in Go: see semanticsFields.
type Pa struct {
	A? int
	P? *Nd
	Q? Pq
	X  int
	S? Sh
	V? any
	R? error
}

type Pq struct {
	B? int
	L? []int
}

func (z *Pa) copy() *Pa { w := *z; return &w }

// pa and pz are calls that leave a trace, and pz returns a nil sometimes.
func pa(id, v int) *Pa {
	n := t(id, v) + id
	z := &Pa{X: n & 3}
	if n & 4 == 0 {
		z.A = v & 3
	}
	if n & 8 == 0 {
		z.P = if n & 1 == 0 { nil } else { &Nd{v: v, w: id} }
	}
	match n >> 4 & 3 {
		0 => z.Q = Pq{B: n & 1},
		1 => z.Q = Pq{L: if n & 1 == 0 { nil } else { []int{v, 1} }},
		2 => z.Q = Pq{v & 1, []int{}},
		_ => {}
	}
	if n & 1 == 0 {
		z.S = match n >> 1 & 3 { 0 => Sh.Ci(v & 3), 1 => Sh.Re(1, v), 2 => Sh.Em, _ => nil }
	}
	if n & 2 == 0 {
		z.V = match n >> 2 & 7 { 0 => v & 3, 1 => "a1", 2 => Sh.Ci(v & 3), 3 => &Nd{v: v}, 4 => Ve{v & 3}, 5 => "1", 6 => nil, _ => Ee.Mi("a", 1) }
	}
	if n & 3 != 0 {
		z.R = match n >> 2 & 7 { 0 => nil, 1 => ErA, 2 => fmt.Errorf("w: %w", &E{v & 3}), 3 => Ve{v & 3}, 4 => Ee.Mi("a", v & 3), 5 => Ee.Wr(v & 3, ErB), 6 => &E{id}, _ => Ee.Cl }
	}
	return z
}

func pz(id, v int) *Pa { return if v & 3 == 0 { nil } else { pa(id, v) } }

`

// semanticsCount has the counters, for the translations with them.
const semanticsCount = `package p

import (
	"maps"
	"sync"
)

var Counts = map[int]int{}

// Calls at the same time count too.
var counting sync.Mutex

func count(n int) {
	counting.Lock()
	defer counting.Unlock()
	Counts[n]++
}

func init() {
	uncounted = func(do func()) {
		before := maps.Clone(Counts)
		do()
		Counts = before
	}
}
`

// semanticsFields has the parts of the random programs that are in Go: the text of the fields
// that can be absent, and a panic without addresses.
const semanticsFields = `package p

import (
	"fmt"
	"regexp"
)

func init() {
	// That of what a field points to, as in Er:(*errors.errorString)(0x14a6800).
	address := regexp.MustCompile("[)][(]0x[0-9a-f]+[)]")
	withoutAddresses = func(s string) string { return address.ReplaceAllString(s, ")(0x)") }
}

func (z *Pa) String() string {
	if z == nil {
		return "no Pa"
	}
	return fmt.Sprint("Pa{", z.A, z.P.Set, z.P.Value, z.Q, z.X, z.S, z.V, z.R, "}")
}
`

// semanticsCatch is for the reference translation, which returns an error with a
// panic with a tryError. It also has what coverage must not count, as it is not the same
// in all the translations.
const semanticsCatch = `package p

import (
	"fmt"
	"os"
	"reflect"
	"strings"
)

func init() { fatalf = fail }

// fail panics with the first line of the message: the reference does not have the values
// that are in the others. If they are those of a comparison, they must make it false.
func fail(format string, args []any) {
	text := fmt.Sprintf(format, args...)
	lines := strings.Split(text, "\n")
	ok := !strings.Contains(text, "%!")
	if op, found := strings.CutPrefix(lines[0], "values "); found && len(lines) == 3 {
		var x, y int
		for i, v := range []*int{&x, &y} {
			_, err := fmt.Sscan(lines[i+1][strings.LastIndex(lines[i+1], " = ")+3:], v)
			ok = ok && err == nil
		}
		switch op, _, _ := strings.Cut(op, ":"); op {
		case "==":
			ok = ok && x != y
		case "!=":
			ok = ok && x == y
		case "<":
			ok = ok && x >= y
		default:
			ok = false
		}
	}
	if !ok {
		fmt.Println("wrong values in the message of a test:", text)
		os.Exit(3)
	}
	panic("failed: " + lines[0])
}

type tryError struct{ error }

// An onErr is for an errdefer.
type onErr struct {
	err    *error // the one that the function returns
	failed bool
}

func onError(err *error) *onErr { return &onErr{err: err} }

// onCall returns f, if it is for the call of an errdefer.
func onCall[F any](e *onErr, f F) F {
	v := reflect.ValueOf(f)
	return reflect.MakeFunc(v.Type(), func(args []reflect.Value) []reflect.Value {
		switch {
		case !e.failed:
			results := make([]reflect.Value, v.Type().NumOut())
			for i := range results {
				results[i] = reflect.Zero(v.Type().Out(i))
			}
			return results
		case v.Type().IsVariadic():
			return v.CallSlice(args)
		}
		return v.Call(args)
	}).Interface().(F)
}

// look looks at whether the function returns an error.
func (e *onErr) look() {
	r := recover()
	if try, ok := r.(tryError); ok { // the call can panic with something else
		*e.err = try.error
	}
	if e.failed = *e.err != nil; r != nil {
		panic(r)
	}
}

// calls has those of a go (...).
type calls []func()

// inGroup returns a function that adds to c a call of f, which stores each result in the
// variable that the pointer for it points to.
func inGroup[F any](c *calls, f F, pointers ...any) F {
	v := reflect.ValueOf(f)
	return reflect.MakeFunc(v.Type(), func(args []reflect.Value) []reflect.Value {
		*c = append(*c, func() {
			call := v.Call
			if v.Type().IsVariadic() {
				call = v.CallSlice
			}
			for i, r := range call(args) {
				if pointers[i] != nil {
					reflect.ValueOf(pointers[i]).Elem().Set(r)
				}
			}
		})
		results := make([]reflect.Value, v.Type().NumOut())
		for i := range results {
			results[i] = reflect.Zero(v.Type().Out(i))
		}
		return results
	}).Interface().(F)
}

func (c calls) Wait() {
	for _, f := range c {
		f()
	}
}

// A closer has what to close at the end of a block with a use.
type closer struct{ list []func() error }

func (c *closer) add(f func() error) { c.list = append(c.list, f) }

// A leaving is a panic for a statement that leaves such a block.
type leaving struct {
	how    string
	values []any // of a return statement
}

func leave(how string, values ...any) { panic(&leaving{how, values}) }

// useBlock calls body, closes the variables, and returns how the statements in body leave the
// block. fails tells whether the last value of a return statement is the error of the function.
func useBlock(fails bool, body func(c *closer)) (how string, values []any) {
	var r any
	do := func(f func()) {
		defer func() {
			if p := recover(); p != nil {
				r = p
			}
		}()
		f()
	}
	c := &closer{}
	do(func() { body(c) })
	for i := range c.list {
		var err error
		do(func() { err = c.list[len(c.list)-1-i]() })
		if err == nil {
			continue
		}
		switch x := r.(type) {
		case nil:
			r = tryError{err}
		case *leaving:
			if x.how != "return" || !fails {
				r = tryError{err}
			} else if n := len(x.values) - 1; x.values[n] == nil {
				x.values[n] = err
			}
		}
	}
	switch x := r.(type) {
	case nil:
		return "", nil
	case *leaving:
		return x.how, x.values
	}
	panic(r)
}

func at[T any](values []any, i int) T {
	v, _ := values[i].(T)
	return v
}

// atEnd closes something at the end of a function, which returns the error in err. If err is
// nil, it is the block of an arm.
func atEnd(err *error, f func() error) {
	r := recover()
	e := f()
	if err != nil && *err == nil {
		*err = e // also with a panic
	}
	switch {
	case r != nil:
		panic(r)
	case err == nil && e != nil:
		panic(tryError{e})
	}
}

func catch1[T any](f func() T) (x T) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case tryError:
			x, _ = any(r.error).(T) // it is nil if what comes after a "?" gives a nil Ee
		default:
			panic(r)
		}
	}()
	return f()
}

// Err is error or Ee.
func catch2[T any, Err error](f func() (T, Err)) (x T, err Err) {
	defer func() {
		switch r := recover().(type) {
		case nil:
		case tryError:
			x = *new(T)
			err, _ = any(r.error).(Err)
		default:
			panic(r)
		}
	}()
	return f()
}
`

// failing says whether the function around returns an error, or one of the enum Ee: only one of them
// is set.
type failing struct{ try, enum bool }

// A generator writes random code.
type generator struct {
	*rand.Rand
	id    int // of the last call
	names int // the number of variables made
	ints  []string
	bools []string
	depth int
	loop  int // the number of loops around
	label []string
	failing
	hidden bool          // tt is something else
	value  func() string // of the arm whose block is around, or nil
	inner  bool          // the block is not the body of a function, nor that of an arm with a value
	using  bool          // there is a use before in an inner block
	copies bool          // the next match is the body of a lambda, and its blocks change copies: see funcLit
}

func (g *generator) program(n int) string {
	var b strings.Builder
	prelude := semanticsPrelude
	if runtime.GOOS == "windows" {
		// Calling a method of a nil Sh is a fault, that Run recovers from. On
		// CPUs with AMX, that can corrupt the heap: go.dev/issue/81238.
		prelude = strings.Replace(prelude, "2 => Sh.Em, _ => nil }", "_ => Sh.Em }", 1)
		if prelude == semanticsPrelude {
			panic("sh can be nil")
		}
	}
	b.WriteString(prelude)
	b.WriteString("var Funcs = []func(int, bool, *Test) (int, error){")
	for i := range n {
		fmt.Fprintf(&b, "F%d, ", i)
	}
	b.WriteString("}\n\n")
	for i := range n {
		g.names = 0
		g.ints, g.bools = []string{"x", "y", "n"}, []string{"p", "q"}
		g.failing = failing{try: true}
		name, typ := "F", "error"
		if g.IntN(4) == 0 {
			g.failing, name, typ = failing{enum: true}, "Fe", "Ee"
			fmt.Fprintf(&b, "func F%d(n int, p bool, tt *Test) (int, error) { return Fe%[1]d(n, p, tt) }\n\n", i)
		}
		results := []string{"int, %s", "res int, err %s", "_ int, err %s", "res int, _ %s"}[g.IntN(4)]
		fmt.Fprintf(&b, "func %s%d(n int, p bool, tt *Test) (%s) {\n", name, i, fmt.Sprintf(results, typ))
		b.WriteString("\tx, y, q, xs, m, s, d, z := 1, 2, !p, []int{1, 2, 3, 4}, map[int]int{1: 2}, S{f: 1}, nd(0, n), pa(0, n)\n")
		if i%3 == 0 {
			b.WriteString("\tLim, Lb := q, y\n\t_, _ = Lim, Lb\n")
		}
		g.block(&b, 1+g.IntN(6), "\t")
		b.WriteString("\tsay(x, y, q, xs, m, s, d, z)\n")
		last := g.error
		if g.enum {
			last = g.enumError
		}
		fmt.Fprintf(&b, "\treturn %s, %s\n}\n\n", g.int(3), last(2))
	}
	return b.String()
}

// pick calls one of the functions, each with the given weight.
func pick[T any](g *generator, choices ...any) T {
	total := 0
	for i := 0; i < len(choices); i += 2 {
		total += choices[i].(int)
	}
	n := g.IntN(total)
	for i := 0; ; i += 2 {
		if n -= choices[i].(int); n < 0 {
			switch f := choices[i+1].(type) {
			case func() T:
				return f()
			case T:
				return f
			default:
				panic(fmt.Sprintf("unexpected %T", f))
			}
		}
	}
}

func (g *generator) call() int { g.id++; return g.id }

// ifExpr returns an if expression with values that f writes.
func (g *generator) ifExpr(d int, f func(d int) string) string {
	init := ""
	saved := len(g.ints)
	cond := ""
	if g.IntN(5) == 0 {
		v := pick[string](g, 2, func() string { return g.newVar("v") }, 1, "x", 1, "y") // x and y hide others
		init = fmt.Sprintf("%s := %s; ", v, g.int(d-1))
		g.ints = append(g.ints, v)
		cond = v + " > 1 && "
	}
	inThen := len(g.ints)
	if g.IntN(4) == 0 {
		is, _ := g.holds(d - 1)
		cond += is
	} else {
		cond += g.boolUnary(d - 1)
	}
	then, leaves := g.orRaise(d-1, f, 14)
	s := fmt.Sprintf("if %s%s { %s } else ", init, cond, then)
	g.ints = g.ints[:inThen]
	switch {
	case g.IntN(4) == 0:
		s += g.ifExpr(d-1, f)
	case leaves:
		s += "{ " + f(d-1) + " }"
	case g.IntN(20) == 0 && (g.fails() || g.IntN(3) == 0): // a branch in which none has a value
		s += pick[string](g,
			1, func() string { return fmt.Sprintf("if %s { %s } else { %s }", g.bool(d-1), g.raise(d-1), g.raise(d-1)) },
			1, func() string {
				say := pick[string](g, 1, "", 1, "defer ") // with a defer, the block is a function literal
				return fmt.Sprintf("{ match %s { 0 => %s; _ => { %ssay(%d); %s } } }", g.int(d-1), g.raise(d-1), say, g.call(), g.raise(d-1))
			})
	default:
		other, _ := g.orRaise(d-1, f, 14)
		s += "{ " + other + " }"
	}
	g.ints = g.ints[:saved]
	return s
}

// raise returns what never has a value: a variant of an enum of errors with a "?", which always
// returns from the function, or a call of panic.
func (g *generator) raise(d int) string {
	if !g.fails() || g.IntN(6) == 0 {
		return g.panicCall(d)
	}
	context := g.context
	if g.enum {
		context = g.enumContext
	}
	return pick[string](g,
		2, "Ee.Cl",
		3, func() string { return fmt.Sprintf(`Ee.Mi("a", %s)`, g.int(d-1)) },
		1, func() string { return fmt.Sprintf(`(Ee.Mi(id: %s, kind: "b"))`, g.int(d-1)) },
		2, func() string { return fmt.Sprintf("Ee.Wr(%s & 3, %s)", g.int(d-1), g.error(d-1)) },
		1, func() string { return fmt.Sprintf("Ee.Tw(er(%d, %s), ErB)", g.call(), g.int(d-1)) },
	) + "?" + pick[string](g, 3, "", 1, func() string { return " " + context(d-1) })
}

// fails reports whether the function around returns an error of some type.
func (g *generator) fails() bool { return g.try || g.enum }

func (g *generator) panicCall(d int) string {
	return fmt.Sprintf(pick[string](g, 4, "panic(%s)", 1, "(panic(%s))", 1, "(panic)(%s)"), pick[string](g,
		3, func() string { return g.int(d - 1) },
		2, func() string { return g.text(d - 1) },
		1, func() string { return fmt.Sprintf("&E{%s}", g.int(d-1)) },
	))
}

// orRaise returns what f does, or, once of n times where there can be a "?", what raise does: then
// leaves is set.
func (g *generator) orRaise(d int, f func(d int) string, n int) (code string, leaves bool) {
	if g.IntN(n) == 0 && (g.fails() || g.IntN(3) == 0) {
		return g.raise(d), true
	}
	return f(d), false
}

// isExpr returns a condition with is, for an operand, and the names of the variables
// of its pattern, if it can have some: first the integers, and then the others.
func (g *generator) isExpr(d int, vars bool) (cond string, ints, others []string) {
	subject, pattern := "", ""
	parens := false
	switch g.IntN(17) {
	case 15, 16: // the fields that can be absent
		subject = g.patch(d - 1)
		if g.IntN(4) == 0 {
			subject = fmt.Sprintf("pz(%d, %s)", g.call(), g.int(d-1))
		}
		pattern = []string{"Pa{A: %}", "Pa{A: 1}", "Pa{A: _}", "Pa{P: nil}", "Pa{P: @}", "Pa{P: Nd{v: %}, A: %}", "Pa{Q: Pq{B: %}}", "Pa{Q: Pq{L: [%, ...]}, X: %}", "Pa{A: %, Q: Pq{L: @, B: 1}}", "Pa{}"}[g.IntN(10)]
		if g.IntN(2) == 0 { // what asks for a type
			pattern = []string{"Pa{S: Sh.Ci(%)}", "Pa{S: Sh.Em}", "Pa{S: Sh.Ci, X: %}", "Pa{S: nil}", "Pa{S: @}", "Pa{S: Sh.Re(1, %), P: @}", "Pa{V: % int}", "Pa{V: string}", "Pa{V: Sh.Ci(%)}", `Pa{V: $"a{% int}"}`,
				"Pa{V: Nd{v: %}}", "Pa{V: @ *Nd}", "Pa{V: nil}", "Pa{V: @ error}", "Pa{R: @ *E}", "Pa{R: ErA}", "Pa{R: *E}", "Pa{R: Ee.Mi(@, %)}", "Pa{R: Ve{n: %}}", "Pa{R: Ee.Wr(_, ErB), S: @}", "Pa{R: nil, A: %}", "Pa{V: *Nd{v: %}}", "Pa{R: *E{n: %}}"}[g.IntN(23)]
		}
	case 13: // what a pointer points to
		subject = pick[string](g, 3, func() string { return g.node(d - 1) }, 1, "d", 1, "d.next")
		pattern = []string{"Nd{}", "Nd{v: %}", "Nd{next: nil}", "Nd{next: Nd{v: %}}", "Nd{v: %, next: Nd{}}", "Nd{ok: true, w: %}", "Nd{next: Nd{next: nil, tags: @}}", "Nd{v: _}"}[g.IntN(8)]
	case 14: // what has a type
		if g.IntN(4) == 0 {
			subject, pattern = fmt.Sprintf("er(%d, %s)", g.call(), g.int(d-1)), []string{"Ve{n: %}", "Ve{}", "Ve{n: 1}", "Ee.Wr(_, Ve{n: %})", "Ee.Tw(_, Ve{n: %})", "*E{n: %}", "*E{}", "*E{n: 1}", "Ee.Wr(_, *E{n: %})", "*Ve{n: %}"}[g.IntN(10)]
			break
		}
		subject = fmt.Sprintf("an(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{"Rc{A: %}", "Rc{A: 1}", "Rc{}", "Rc{S: Sh.Ci(%), Er: @ *E}", "Rc{Li: [%, ...], Ok: true}", "Rc{Er: Ve{n: %}}", "Sh.Ci(%)", "Sh.Ci(1)", "Sh.Ci", "Sh.Em", "Sh.Re(%, 1)",
			"Op[int].So(%)", "Op[int].So(2)", `$"{% int}"`, `$"{@}"`, `$"a{@}"`, `$"<{@}:{% int}>"`, `$"{@ Tm}"`, "Ve{n: %}", "Ve{}", "Nd{v: %}", "Pa{A: %}", "Pa{P: nil}",
			"*Nd{v: %}", "*Nd{}", "*Nd{next: Nd{v: %}, w: %}", "*Nd{next: nil}", "*E{n: %}", "*Rc{A: %}", "Rc{Er: *E{n: %}}"}[g.IntN(30)]
	case 10:
		subject = pick[string](g, 3, "tx", 1, "tn") + fmt.Sprintf("(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{`$"{% int}"`, `$"{@}:{@}"`, `$"{@}:{% int}"`, `$"a{@}"`, `$"<{@}>"`, `$"<{@}:{% int}>"`, `$"{@ Tm}"`, `$"{@ Tm}:{% int}"`, `$"{@ int8}:{@ Tx}"`,
			`$"{@ bool}"`, `$"{@}:{@}:{@ float64}"`, `$"{@}1"`, `$"{@ uint}:{@}"`}[g.IntN(13)]
	case 11:
		subject = fmt.Sprintf("tl(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{`[$"{% int}", ...]`, `[@, $"{% int}"]`, `[$"a{_}", $"{@}"]`, `[..., $"{@}1", $"{% int}"]`, `[$"<{@}", $"{% int}>"]`, `["a", $"{_}1"]`}[g.IntN(6)]
	case 12:
		subject = fmt.Sprintf("er(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{`Ee.Mi($"a{@}", %)`, `Ee.Wr(%, Ee.Mi($"{@}", %))`, `Ee.Mi($"{_ int}", _)`}[g.IntN(3)]
	case 9: // read through a pointer
		parens = g.IntN(2) == 0
		if g.IntN(3) == 0 {
			subject, pattern = "*gx", []string{"[]", "[%, ...]", "[1, %]", "[1, ..., 3]"}[g.IntN(4)]
			break
		}
		subject, pattern = "*d", []string{"Nd{next: nil}", "Nd{v: %, next: nil}", "Nd{v: 1, next: nil}", "Nd{w: %, v: 2}"}[g.IntN(4)]
	case 7:
		subject = fmt.Sprintf("li(%d, %s)", g.call(), g.int(d-1))
		if g.IntN(4) == 0 {
			subject = "xs"
		}
		pattern = []string{"[]", "[%]", "[1, %]", "[%, ...]", "[..., %]", "[%, ..., 3]", "[_, 1, ...]", "[..., 3, _]", "[_, _]"}[g.IntN(9)]
	case 8: // the braces could be those of the statement
		parens = g.IntN(3) == 0
		subject = fmt.Sprintf("rc(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{"Rc{A: 1}", "Rc{A: %, Ok: true}", "Rc{S: Sh.Ci(%), Li: [_, ...]}", "Rc{Er: @ *E, Li: [..., %]}", "Rc{Rq: Rq{L: L.A, Li: []}}",
			"Rc{Li: [%, %]}", "Rc{Er: Ee.Mi(@, %)}", "Rc{S: Sh.Em, A: %}", "Rc{Ok: false}", "Rc{S: Sh.Re(%, _), Er: nil}"}[g.IntN(10)]
	case 0:
		subject = fmt.Sprintf("l(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{"L.A", "L.C", "L.B"}[g.IntN(3)]
	case 5:
		subject = fmt.Sprintf("er(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{"ErA", "ErB", "(@ *E)", "(@ Ve)", "Ee.Cl", "Ee.Wr", "Ee.Mi(@, %)", "Ee.Mi(\"a\", %)", "Ee.Wr(%, Ee.Mi(@, %))", "Ee.Wr(1, @ Ve)",
			"Ee.Tw(ErA, _)", "Ee.Ma(1)", "Ee.Wr(_, Ee.Cl)"}[g.IntN(13)]
	case 6:
		subject = fmt.Sprintf("an(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{"(% int)", "(@ string)", "(@ *E)", "(@ error)", "(@ L)", "(@ Sh)", "(@ bool)", "(@ []int)", "(@ interface{ Error() string })"}[g.IntN(9)]
	case 4:
		subject = fmt.Sprintf("fl(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{"Fl.X", "Fl.XY", "Fl.Z"}[g.IntN(3)]
	case 1:
		subject = fmt.Sprintf("sh(%d, %s)", g.call(), g.int(d-1))
		pattern = []string{"Sh.Ci(%)", "Sh.Re(%, %)", "Sh.Re(1, %)", "Sh.Em"}[g.IntN(4)]
	case 2:
		subject = pick[string](g,
			2, func() string { return fmt.Sprintf("op(%d, %s)", g.call(), g.int(d-1)) },
			1, func() string { return fmt.Sprintf("Op.So(%s)", g.int(d-1)) },
			g.ifTry(1), func() string { return fmt.Sprintf("opErr(%d, %s)?", g.call(), g.int(d-1)) })
		pattern = []string{"Op.So(%)", "Op[int].No", "Op.No", "Op.So(2)"}[g.IntN(4)]
	case 3:
		subject = fmt.Sprintf("nest(%d, %s)", g.call(), g.int(d-1))
		list := g.nested()
		for pattern = list[g.IntN(len(list))]; pattern == "nil"; {
			pattern = list[g.IntN(len(list))]
		}
	}
	for strings.Contains(pattern, "@") {
		v := "_"
		if vars && g.IntN(3) == 0 {
			v = g.newVar("v")
			others = append(others, v)
		}
		pattern = strings.Replace(pattern, "@", v, 1)
	}
	for strings.Contains(pattern, "%") {
		v := "_"
		if vars && g.IntN(4) > 0 {
			v = pick[string](g, 2, func() string { return g.newVar("v") }, 1, "x", 1, "y") // x and y hide others
			if slices.Contains(ints, v) {
				v = g.newVar("v")
			}
			ints = append(ints, v)
		}
		pattern = strings.Replace(pattern, "%", v, 1)
	}
	if cond = subject + " is" + g.space() + g.alone(pattern); parens {
		cond = "(" + cond + ")"
	}
	if subject == "*d" { // Go does not tell when a nil one panics, if there are calls after it
		if cond = "d != nil && " + cond; !vars {
			cond = "(" + cond + ")"
		}
	}
	return cond, ints, others
}

// blankTypes finds the types with a _ in a pattern that can be alone, and not those of a text:
// in the parentheses of the pattern, or in those of the data of another.
var blankTypes = regexp.MustCompile(`(?:^|, )(\(_ (\*?\w+)\))|(?:[(,\[] ?|: )(_ (\*?\w+))[,)}\]]`)

// alone returns pattern with some of the types that have a _ without it: _ *E is *E.
func (g *generator) alone(pattern string) string {
	var b strings.Builder
	last := 0
	for _, m := range blankTypes.FindAllStringSubmatchIndex(pattern, -1) {
		if m[2] < 0 {
			m = m[4:]
		}
		if g.IntN(2) == 0 {
			b.WriteString(pattern[last:m[2]] + pattern[m[4]:m[5]])
			last = m[3]
		}
	}
	return b.String() + pattern[last:]
}

// space returns a blank, or the end of a line that goes on in the next one.
func (g *generator) space() string { return pick[string](g, 7, " ", 1, "\n") }

// holds returns a condition with is, and perhaps others around it, whose variables are
// where it holds. Something uses them there: f if it is not nil, which writes the rest
// of the condition, and otherwise the caller.
func (g *generator) holds(d int) (cond string, vars []string) {
	for i := range 1 + g.IntN(3) {
		if i > 0 {
			cond += " && "
		}
		if i > 0 && g.IntN(3) == 0 {
			cond += pick[string](g, 2, func() string { return g.boolUnary(d - 1) }, 1, func() string { return g.in(1) })
			continue
		}
		is, ints, others := g.isExpr(d, true)
		cond += is
		g.ints = append(g.ints, ints...)
		// The ones of an is that a later one hides are used before it.
		for _, v := range ints {
			cond += fmt.Sprintf(" && %s != 3", v)
		}
		for _, v := range others {
			cond += fmt.Sprintf(" && fmt.Sprint(%s) != \"1\"", v)
		}
		for _, v := range slices.Concat(ints, others) {
			if !slices.Contains(vars, v) {
				vars = append(vars, v)
			}
		}
	}
	return cond, vars
}

// matchExpr returns a match expression with values that f writes. If it is nil,
// the expression is a statement.
func (g *generator) matchExpr(d int, f func(d int) string) string {
	copies := g.copies
	g.copies = false
	valued := false // whether an arm has a value, when f is not nil
	var b strings.Builder
	sep := "; "
	if f == nil {
		sep = "\n"
	}
	subject, patterns := "", []string(nil)
	// open is whether the subject is an error or another interface, whose values the
	// patterns cannot all have.
	isInt, isFlag, open, inOrder, tuple := false, false, false, false, false
	// Names that several arms have, for the values that they take as they are.
	shared, sharedOther, shares := "", "", 0
	header := "match (%s) {"
	switch g.IntN(25) {
	case 23, 24: // the fields that can be absent
		subject, inOrder = g.patch(d-1), true
		patterns = g.some("Pa{A: 1}", "Pa{P: nil, A: %}", "Pa{Q: Pq{L: @, B: 1}}", "Pa{Q: Pq{B: %}}", "Pa{P: Nd{v: %}}", "Pa{Q: Pq{L: []}}", "!nil", "Pa{P: @}", "Pa{A: %}", "Pa{Q: _}", "!Pa{X: %}")
		if g.IntN(2) == 0 { // what asks for a type
			patterns = g.some("Pa{S: Sh.Ci(1)}", "Pa{V: % int}", "Pa{S: Sh.Ci(%), A: 1}", "Pa{R: @ *E}", `Pa{V: $"a{% int}"}`, "Pa{S: Sh.Em, V: nil}", "Pa{R: Ee.Mi(@, %)}", "Pa{V: string}", "Pa{R: ErA}", "!nil", "Pa{V: Nd{v: %}}", "Pa{S: Sh.Ci(%)}",
				"Pa{S: Sh.Re(1, %)}", "Pa{R: Ve{n: %}}", "Pa{V: Sh.Ci(%)}", "Pa{S: nil}", "Pa{R: nil, A: %}", "Pa{V: @ error}", "Pa{S: @}", "!Pa{X: %}")
		}
	case 19, 20:
		subject, inOrder, open = fmt.Sprintf("an(%d, %s)", g.call(), g.int(d-1)), true, true
		patterns = g.some("Rc{A: 1}", "nil", "Rc{A: %, Ok: true}", "Sh.Ci(1)", "Rc{S: Sh.Ci(%)}", "Rc{}", `$"{% int}"`, "(% int)", "Op[int].So(1)", `$"a{@}"`, "Sh.Ci(%)", `"s"`, "Ve{n: 1}", "Sh.Em", `$"{@}:{@}"`,
			"Ve{n: %}", "Pa{A: 1}", "(@ Sh)", "Op[int].So(%)", "Pa{P: @, A: %}", `$"{@}"`, "*Nd{v: 1}", "*Nd{next: Nd{v: %}}",
			"*Nd{}", "*Rc{A: %}", "*E{n: %}", []string{"(@ *Nd)", "*Nd"}[g.IntN(2)], "(@ error)")
	case 21:
		subject, inOrder, open = fmt.Sprintf("er(%d, %s)", g.call(), g.int(d-1)), true, true
		patterns = g.some("Ve{n: 1}", "ErA", "*E{n: 1}", "*E{n: %}", "(@ *E)", "Ee.Tw(_, Ve{n: %})", []string{"(@ Ve)", "Ve{n: %}"}[g.IntN(2)], "nil", "Ee.Wr(%, Ve{})", "Ee.Wr(%, *E{})", "Ee.Mi(@, %)", "(@ Ee)")
	case 22:
		subject, inOrder = pick[string](g, 3, func() string { return g.node(d - 1) }, 1, "d"), true
		patterns = g.some("Nd{v: 1}", "Nd{next: nil, v: %}", "Nd{next: Nd{v: %, w: 2}}", "!nil", "Nd{ok: true}", "Nd{next: Nd{next: Nd{}}}", "Nd{v: 2, opt: nil}", "!Nd{v: %}")
	case 16, 17:
		subject, inOrder, open = pick[string](g, 3, "tx", 1, "tn")+fmt.Sprintf("(%d, %s)", g.call(), g.int(d-1)), true, true
		patterns = g.some(`""`, `$"1"`, `$"{% int}"`, `$"<{@}:{% int}>"`, `$"<{@}>"`, `$"a:{% int}"`, `$"{@ Tm}"`, `$"{@ Tm}:{% int}"`, `$"{@}:{@}:{% int}"`, `$"{% int}:{@}"`, `$"{@}:{% int}"`,
			`"a:"`, `$"{@}:{@}"`, `$"{@ bool}"`, `$"{@}1"`, `$"a{@ Tx}"`)
	case 18:
		subject, inOrder, open = fmt.Sprintf("tl(%d, %s)", g.call(), g.int(d-1)), true, true
		patterns = g.some(`[""]`, `[$"{% int}"]`, `[$"<{@}", $"{% int}>"]`, `[$"{@}"]`, `[$"a{@}", $"{% int}"]`, `[@, $"{@ Tm}"]`, `[@, @, $"{% int}"]`, `[$"{% int}", @]`, `[$"T{@}", ...]`)
	case 14: // the variants of an enum in an error
		subject, inOrder, open = fmt.Sprintf("er(%d, %s)", g.call(), g.int(d-1)), true, true
		patterns = g.some("nil", "Ee.Mi(\"a\", 1)", "Ee.Mi(\"a\", %)", "ErA", `Ee.Wr(%, Ee.Mi($"{@}b", 1))`, "Ee.Wr(%, Ee.Mi(@, %))", "(@ *E)", "Ee.Wr(1, Ee.Cl)", "Ee.Tw(ErA, @ Ve)", "Ee.Ma(1)", "Ee.Cl",
			`Ee.Mi($"a{@}", %)`, "Ee.Mi(@, %)", "Ee.Wr(%, @)", "ErB", "Ee.Tw", "Ee.Ma(%)", "(@ Ee)", "(@ Ve)")
	case 15:
		subject, inOrder = fmt.Sprintf("ee(%d, %s)", g.call(), g.int(d-1)), true
		patterns = g.some("nil", "Ee.Mi(\"a\", 1)", "Ee.Mi(\"a\", %)", `Ee.Mi($"{@}b", %)`, `Ee.Mi($"{% int}", 1)`, "!Ee.Mi(@, %)", "Ee.Wr(%, Ee.Mi(@, %))", "!Ee.Cl", "Ee.Wr(1, Ee.Cl)", "Ee.Tw(ErA, @ Ve)",
			"!Ee.Tw(@, @)", "!Ee.Wr(%, @)", "!Ee.Ma(%)")
	case 13: // as above, but this one has its place in the order
		inOrder = true
		if g.IntN(3) == 0 {
			subject, patterns = "*gx", g.some("[1, 2]", "[0, ...]", "![%]", "[1, %, 3]", "![%, ..., %]", "![]")
			break
		}
		subject, patterns = "*d", g.some("Nd{v: 1}", "Nd{v: 2, next: nil}", "Nd{next: nil, v: 0}", "Nd{v: %, next: nil}", "!Nd{v: %}")
	case 10, 12:
		subject, inOrder = fmt.Sprintf("li(%d, %s)", g.call(), g.int(d-1)), true
		if g.IntN(4) == 0 {
			subject = "xs"
		}
		patterns = g.some("[1, 2]", "[0, ...]", "![%]", "[..., 1 + 2]", "[%, 1, ...]", "![]", "[%, _, %]", "![%, ..., %]")
	case 11:
		subject, inOrder = fmt.Sprintf("rc(%d, %s)", g.call(), g.int(d-1)), true
		patterns = g.some("Rc{A: 0}", "Rc{S: Sh.Ci(%), Li: [_, ...]}", "Rc{Li: [], Er: nil}", "Rc{L: L.A, Ok: true}", "!Rc{S: Sh.Re(%, %)}", "Rc{Er: ErA}",
			"Rc{S: Sh.Em, Li: [%, ...]}", "Rc{Er: @ *E}", "Rc{Er: Ee.Wr(%, Ee.Cl), Li: [%, ...]}", "Rc{Li: [%, %], A: %}", "!Rc{Rq: Rq{Ok: true}, S: Sh.Ci(%)}", "!Rc{S: Sh.Em, A: %}", "!Rc{S: nil}", "!Rc{S: Sh.Ci(1), A: %}", "!Rc{}")
	case 0:
		subject, patterns, isInt = g.int(d-1), []string{"0", "1", "2", "1 + 2"}, true
	case 1:
		subject, patterns = g.boolUnary(d-1), []string{"true", "false"}
	case 2:
		subject, patterns = fmt.Sprintf("l(%d, %s)", g.call(), g.int(d-1)), []string{"L.A", "L.B", "L.C"}
	case 3:
		subject, patterns = fmt.Sprintf("sh(%d, %s)", g.call(), g.int(d-1)), []string{"Sh.Ci(%)", "Sh.Re(%, %)", "Sh.Em"}
		if g.IntN(2) == 0 {
			patterns = append(patterns, "nil")
		}
	case 4:
		subject, patterns = pick[string](g,
			1, func() string { return fmt.Sprintf("op(%d, %s)", g.call(), g.int(d-1)) },
			1, func() string { return fmt.Sprintf("Op.So(%s)", g.int(d-1)) }), []string{"Op.So(%)", "Op.No"}
	case 5:
		subject, patterns, inOrder = fmt.Sprintf("nest(%d, %s)", g.call(), g.int(d-1)), g.nested(), true
	case 6:
		subject, patterns, isFlag = fmt.Sprintf("fl(%d, %s)", g.call(), g.int(d-1)), []string{"Fl.X", "Fl.Y", "Fl.Y | Fl.Z", "Fl.XY"}, true
	case 8:
		subject, patterns, open = fmt.Sprintf("er(%d, %s)", g.call(), g.int(d-1)), []string{"nil", "ErA", "ErB", "(@ *E)", "(@ Ve)"}, true
	case 9:
		subject, patterns, open = fmt.Sprintf("an(%d, %s)", g.call(), g.int(d-1)), []string{"nil", "(% int)", "(@ string)", "(@ *E)", "(@ Ve)", "(@ error)", "(@ L)", "(@ Sh)", "(@ bool)"}, true
	case 7: // several values, and the patterns for all their combinations
		tuple, inOrder = true, true
		if g.IntN(2) == 0 { // the results of a call
			var parts [][]string
			var alone bool
			if subject, parts, alone = g.several(d-1, f == nil); alone && g.IntN(4) > 0 {
				header = "match %s {"
			}
			patterns = combinations(parts)
			shared, sharedOther, shares = g.newVar("v"), g.newVar("v"), 6
			if last := strings.ReplaceAll(patterns[len(patterns)-1], " int", ""); strings.Trim(last, "(%@_, )") != "" { // it does not have all the values
				isInt = true
				if g.IntN(2) == 0 {
					patterns, isInt = append(patterns, "("+strings.Repeat("@, ", len(parts)-1)+"@)"), false
				}
			}
			break
		}
		n := 2
		if g.IntN(4) == 0 {
			n = 3
		}
		var subjects []string
		var parts [][]string
		for range n {
			var values []string
			switch g.IntN(9) {
			case 8:
				subjects, values, open = append(subjects, fmt.Sprintf("tx(%d, %s)", g.call(), g.int(d-1))), []string{`$"{% int}"`, `$"{@}:{% int}"`, `$"a{@}"`}, true
			case 6:
				subjects, values = append(subjects, fmt.Sprintf("li(%d, %s)", g.call(), g.int(d-1))), []string{"[]", "[%]", "[%, ..., _]"}
			case 7:
				subjects, values = append(subjects, fmt.Sprintf("rc(%d, %s)", g.call(), g.int(d-1))), []string{"Rc{Ok: true, A: %}", "Rc{Ok: false}"}
			case 0:
				subjects, values = append(subjects, fmt.Sprintf("l(%d, %s)", g.call(), g.int(d-1))), []string{"L.A", "L.B", "L.C"}
			case 1:
				subjects, values = append(subjects, g.boolUnary(d-1)), []string{"true", "false"}
			case 2:
				subjects, values = append(subjects, fmt.Sprintf("sh(%d, %s)", g.call(), g.int(d-1))), []string{"Sh.Ci(%)", "Sh.Re(%, %)", "Sh.Em", "nil"}
			case 3:
				subjects, values, isInt = append(subjects, g.int(d-1)), []string{"0", "1 + 2"}, true
			case 4:
				subjects, values, open = append(subjects, fmt.Sprintf("er(%d, %s)", g.call(), g.int(d-1))), []string{[]string{"ErA", "Ee.Cl", "Ee.Mi(@, %)"}[g.IntN(3)], "@ *E", "nil"}, true
			case 5:
				subjects, values, open = append(subjects, fmt.Sprintf("an(%d, %s)", g.call(), g.int(d-1))), []string{"% int", []string{"@ string", "Rc{A: %}", "Sh.Ci(%)", `$"a{@}"`, "Ve{n: %}"}[g.IntN(5)], "nil"}, true
			}
			parts = append(parts, values)
		}
		patterns = combinations(parts)
		if g.IntN(2) == 0 { // one for any values, after the others
			patterns = append(patterns, "("+strings.Repeat("@, ", n-1)+"@)")
			isInt, open = false, false
		}
		subject = strings.Join(subjects, ", ")
	}
	fmt.Fprintf(&b, header+"%s", subject, strings.TrimPrefix(sep, ";"))

	// arm writes an arm. If the pattern has variables, something uses them.
	arm := func(pattern string, guarded bool) {
		saved := len(g.ints)
		block := f == nil || g.depth < 2 && g.IntN(8) == 0
		// Those that are integers, and the ones that are not.
		var vars, others []string
		name := func() string {
			v := pick[string](g, 3, func() string { return g.newVar("v") }, 1, "x", 1, "y", shares, shared)
			if slices.Contains(vars, v) {
				v = g.newVar("v")
			}
			return v
		}
		for i := 0; strings.Contains(pattern, "#"); i++ { // see same
			block = block || g.depth < 2
			v := "_"
			if guarded || block {
				v = name()
				vars = append(vars, v)
			}
			pattern = strings.ReplaceAll(pattern, fmt.Sprintf("#%d", i), v)
		}
		for strings.Contains(pattern, "@") {
			v := "_"
			if (guarded || block) && g.IntN(3) == 0 {
				if v = g.newVar("v"); shares > 0 && g.IntN(4) > 0 && !slices.Contains(others, sharedOther) {
					v = sharedOther
				}
				others = append(others, v)
			}
			pattern = strings.Replace(pattern, "@", v, 1)
		}
		for strings.Contains(pattern, "%") {
			v := "_"
			if (guarded || block) && g.IntN(3) > 0 {
				v = name()
				vars = append(vars, v)
			}
			pattern = strings.Replace(pattern, "%", v, 1)
		}
		g.ints = append(g.ints, vars...)
		b.WriteString(g.alone(pattern))
		if guarded {
			b.WriteString(" if ")
			for _, v := range vars {
				if g.IntN(4) == 0 { // the next arms have the value as it was
					fmt.Fprintf(&b, "up(%d, &%s) != 3 && ", g.call(), v)
					continue
				}
				if g.IntN(12) == 0 {
					fmt.Fprintf(&b, "(match %[1]s { 1 => { %[1]s++; return %[1]s != 3 }, _ => { %[1]s = t(%[2]d, 5); return true } }) && ", v, g.call())
					continue
				}
				fmt.Fprintf(&b, "%s != 3 && ", v)
			}
			for _, v := range others {
				fmt.Fprintf(&b, "fmt.Sprint(%s) != \"1\" && ", v)
			}
			if g.IntN(4) == 0 {
				is, _ := g.holds(d - 1)
				b.WriteString(is)
			} else {
				b.WriteString(g.boolUnary(d - 1))
			}
		}
		b.WriteString(" => ")
		vars = append(vars, others...)
		switch {
		case f != nil && !block && !valued:
			b.WriteString(f(d - 1))
			valued = true
		case f != nil && !block && guarded && len(vars) > 0 && g.try && g.IntN(8) == 0:
			// The parameter of the context has the name of a variable of the pattern.
			v := vars[g.IntN(len(vars))]
			fmt.Fprintf(&b, `Ee.Mi("a", len(fmt.Sprint(%s)))? %s => fmt.Errorf("%d: %%w", %s)`, v, v, g.call(), v)
		case f != nil && !block:
			code, _ := g.orRaise(d-1, f, 14)
			b.WriteString(code)
		case f != nil:
			if len(vars) > 0 {
				vars = []string{fmt.Sprintf("say(%s)\n", strings.Join(vars, ", "))}
			}
			if valued && g.IntN(14) == 0 && (g.fails() || g.IntN(3) == 0) {
				b.WriteString("{\n" + strings.Join(vars, "") + g.raise(d-1) + "\n}")
				break
			}
			b.WriteString("{\n" + strings.Join(vars, "") + g.valueBlock(func() string { return f(max(d-1, 0)) }) + "}")
			valued = true
		case len(vars) == 0 && g.IntN(2) == 0:
			fmt.Fprintf(&b, "say(%s)", g.int(d-1))
		case len(vars) > 0 && g.IntN(3) == 0: // a statement without braces, which uses them
			fmt.Fprintf(&b, "%s %s len(fmt.Sprint(%s))", g.lvalue(d-1), pick[string](g, 1, "=", 1, "+="), strings.Join(vars, ", "))
		case len(vars) == 0 && g.IntN(3) == 0:
			b.WriteString(pick[string](g,
				2, func() string { return g.lvalue(d-1) + pick[string](g, 1, "++", 1, "--") },
				3, func() string {
					return fmt.Sprintf("%s %s %s", g.lvalue(d-1), pick[string](g, 2, "=", 1, "+=", 1, "-=", 1, "*="), g.int(d-1))
				},
				1, func() string { return fmt.Sprintf("xs = append(xs, %s)", g.int(d-1)) },
				1, func() string { return fmt.Sprintf("d = %s ?? %s", g.node(d-1), g.node(d-1)) },
				1, func() string { return g.coalesceAssign(d - 1) },
				1, func() string { return fmt.Sprintf("c(%d, %s) <- %s", g.call(), g.int(d-1), g.int(d-1)) },
				g.ifTry(1), func() string { return fmt.Sprintf("%s = f1(%d, %s)?", g.target(d-1), g.call(), g.int(d-1)) },
			))
		default:
			b.WriteString("{\n")
			if len(vars) > 0 {
				fmt.Fprintf(&b, "say(%s)\n", strings.Join(vars, ", "))
			}
			g.depth++
			saved := g.inner
			g.inner = true
			if copies {
				b.WriteString("\t\tx, y, q, xs, m, s, d, z := x, y, q, []int{x, y, 3, 4}, map[int]int{1: y}, s, d, z.copy()\n")
			}
			g.block(&b, g.IntN(3), "\t\t")
			if copies {
				b.WriteString("\t\tsay(x, y, q, xs, m, s, d, z)\n")
			}
			g.inner = saved
			g.depth--
			b.WriteString("}")
		}
		b.WriteString(sep)
		g.ints = g.ints[:saved]
	}

	left := slices.Clone(patterns)
	exhaustive := g.IntN(2) == 0
	for len(left) > 0 && (exhaustive || g.IntN(4) > 0) {
		if isInt && !tuple && g.IntN(5) == 0 {
			arm("%", true)
			continue
		}
		if open && !tuple && g.IntN(5) == 0 {
			arm("@", true)
			continue
		}
		i := 0
		if !inOrder {
			i = g.IntN(len(left))
		}
		list := left[i : i+1]
		if g.IntN(3) == 0 {
			for i+len(list) < len(left) && g.IntN(4) == 0 {
				list = left[i : i+len(list)+1]
			}
			arm(g.same(list), true)
			continue
		}
		list = slices.Clone(list)
		left = slices.Delete(left, i, i+1)
		for len(left) > 0 && g.IntN(3) == 0 { // another pattern in the same arm
			list = append(list, left[0])
			left = left[1:]
		}
		arm(g.same(list), false)
	}
	if len(left) > 0 || isInt || isFlag || open {
		if isInt && !tuple && g.IntN(2) == 0 {
			arm("%", false)
		} else {
			arm("_", false)
		}
	}
	b.WriteString("}")
	return b.String()
}

// combinations returns the patterns for several values, each one with one of those that parts has for it.
func combinations(parts [][]string) []string {
	list := []string{""}
	for _, values := range parts {
		var next []string
		for _, p := range list {
			for _, v := range values {
				next = append(next, strings.TrimPrefix(p+", "+v, ", "))
			}
		}
		list = next
	}
	for i, p := range list {
		list[i] = "(" + p + ")"
	}
	return list
}

// several returns a call with several results for a match, and the patterns for each of them. alone tells
// whether it can be without parentheses in the header, and stmt that nothing else is in its statement.
func (g *generator) several(d int, stmt bool) (code string, parts [][]string, alone bool) {
	results := ""
	call := func(name, rs string) func() string {
		return func() string {
			results = rs
			return fmt.Sprintf("%s(%d, %s)", name, g.call(), g.int(d))
		}
	}
	try := func(name, rs string, context func(int) string) func() string {
		return func() string {
			code := call(name, rs)() + "?"
			if g.IntN(4) == 0 {
				alone = false
				code += " " + context(max(d, 1))
			}
			return code
		}
	}
	for len(results) < 2 {
		alone = true
		code = pick[string](g,
			4, call("f1", "ie"),
			2, call("f2", "iie"),
			2, call("fe1", "iE"),
			1, call("fe2", "iiE"),
			2, call("fe3", "ibE"),
			2, call("optEe", "pE"),
			2, func() string { results = "ii"; return fmt.Sprintf("pair(%s, %s)", g.int(d), g.int(d)) },
			1, func() string { results = "is"; return fmt.Sprintf("pd(b: %s, a: %s)", g.int(d), g.int(d)) },
			1, func() string { results = "ie"; return fmt.Sprintf("ptr(%d).pp(%s)", g.call(), g.int(d)) },
			1, func() string { results = "ie"; return fmt.Sprintf("ng(%s, (a) => a + %s)", g.int(d), g.leaf()) },
			1, func() string {
				results = "ie"
				return fmt.Sprintf("(func(a int) (int, error) { return f1(%d, a) })(%s)", g.call(), g.int(d))
			},
			g.ifTry(2), try("f2", "ii", g.context),
			g.ifTry(1), try("fe3", "ib", g.context),
			g.ifEnum(2), try("fe3", "ib", g.enumContext),
			2, func() string {
				for {
					code, rs := g.goExpr()
					if stmt || !strings.Contains(code, "q = ") {
						results, alone = strings.ReplaceAll(rs, "e", "x"), false
						return code
					}
				}
			},
			1, func() string {
				code, rs := g.goFor(d, false)
				results, alone = strings.ReplaceAll(rs, "e", "x"), false
				return code
			},
		)
	}
	for i, r := range results {
		if i > 2 { // or there would be too many arms
			parts = append(parts, []string{map[bool]string{true: "%", false: "@"}[r == 'i']})
			continue
		}
		parts = append(parts, map[rune]func() []string{
			'i': func() []string { return [][]string{{"%"}, {"0", "%"}, {"1 + 2", "%"}, {"0", "1 + 2"}}[g.IntN(4)] },
			'e': func() []string {
				return [][]string{{"nil", "@"}, {"@ *E", "@"}, {"nil", "@ *E"}, {"@"}, {"ErA", "Ee.Wr(%, @)", "nil"}}[g.IntN(5)]
			},
			'x': func() []string { return [][]string{{"nil", "@"}, {"@"}}[g.IntN(2)] }, // an error or an Ee
			'E': func() []string {
				return [][]string{{"nil", "@"}, {"Ee.Mi(@, %)", "@"}, {"nil", "Ee.Wr(%, _)"}, {"@"}}[g.IntN(4)]
			},
			'b': func() []string { return [][]string{{"true", "false"}, {"true", "@"}}[g.IntN(2)] },
			's': func() []string { return [][]string{{`"pd"`, "@"}, {"@"}, {`$"p{@}"`}}[g.IntN(3)] },
			'p': func() []string { return []string{"nil", "_"} },
			'l': func() []string { return [][]string{{"[]", "[%, ...]"}, {"[%, _]", "@"}, {"@"}}[g.IntN(3)] },
		}[r]())
	}
	for i, list := range parts {
		if i > 0 && slices.Contains(list, "@ *E") { // the integer before it would have that type too
			parts[i-1] = strings.Split(strings.ReplaceAll(strings.Join(parts[i-1], ";"), "%", "% int"), ";")
		}
	}
	return code, parts, alone
}

// same returns the patterns of an arm. If there are several, they have the same variables, which are #0, #1…
func (g *generator) same(list []string) string {
	if len(list) == 1 {
		return list[0]
	}
	n := 9
	for _, p := range list {
		n = min(n, strings.Count(p, "%"))
	}
	if n > 0 && g.IntN(4) > 0 {
		n = 1 + g.IntN(n)
	} else {
		n = 0
	}
	texts := make([]string, len(list))
	for i, p := range list {
		order := g.Perm(strings.Count(p, "%"))
		for _, j := range order {
			v := "_"
			if j < n {
				v = fmt.Sprintf("#%d", j)
			}
			p = strings.Replace(p, "%", v, 1)
		}
		texts[i] = strings.ReplaceAll(p, "@", "_")
	}
	return strings.Join(texts, ", ")
}

// some returns the patterns of list with a "!", and some of the others.
func (g *generator) some(list ...string) []string {
	var chosen []string
	for _, p := range list {
		p, always := strings.CutPrefix(p, "!")
		if always || g.IntN(3) == 0 {
			chosen = append(chosen, p)
		}
	}
	return chosen
}

// nested returns patterns for a value of type N, which have all the variants. If
// one has all the values of another, it is after it.
func (g *generator) nested() []string {
	some := g.some
	groups := [][]string{
		some("N.Pr(L.A, Sh.Ci(%))", "N.Pr(@, Sh.Ci(1))", "N.Pr(L.B, @)", "N.Pr(@, nil)", "N.Pr(@, Sh.Re(%, 0))", "N.Pr(L.C, Sh.Re(1, %))", "!N.Pr(@, @)"),
		pick[[]string](g,
			1, func() []string {
				return some("N.Nx(Op.So(Sh.Ci(0)))", "!N.Nx(Op.So(Sh.Ci(%)))", "!N.Nx(Op.So(Sh.Re(%, %)))", "N.Nx(Op[Sh].No)", "N.Nx(Op.So(nil))", "!N.Nx(Op.So(Sh.Em))")
			},
			1, func() []string {
				return some("N.Nx(Op.So(Sh.Re(1, %)))", "N.Nx(nil)", "N.Nx(Op.So(Sh.Em))", "N.Nx(Op.So(Sh.Re(%, %)))", "!N.Nx(Op.So(@))")
			}),
		pick[[]string](g,
			1, func() []string { return some("N.Bo(true, 1)", "N.Bo(@, 2)", "!N.Bo(false, %)", "!N.Bo(true, %)") },
			1, func() []string { return some("N.Bo(true, %)", "N.Bo(@, 1 + 2)", "!N.Bo(@, %)") }),
		some("N.An(1)", "N.An(\"a\")", "N.An(Sh.Ci(1))", "N.An(L.B)", "N.An(nil)", `N.An($"a{% int}")`, "N.An(Ve{n: 1})", "N.An(true)", "N.An(% int)", "N.An(@ string)", "N.An(Sh.Ci(%))", "N.An(@ L)",
			"N.An(Ve{n: %})", "N.An(Nd{v: %})", "!N.An(@)"),
		{"N.Ze"},
	}
	if !slices.Contains(groups[1], "N.Nx(Op[Sh].No)") {
		groups[1] = append(groups[1], "N.Nx(Op.No)")
	}
	var all []string
	for groups = slices.DeleteFunc(groups, func(g []string) bool { return g == nil }); len(groups) > 0; {
		i := g.IntN(len(groups))
		n := 1 + g.IntN(len(groups[i]))
		all = append(all, groups[i][:n]...)
		if groups[i] = groups[i][n:]; len(groups[i]) == 0 {
			groups = slices.Delete(groups, i, i+1)
		}
	}
	return all
}

// valueBlock returns the statements in the block of an arm, whose values f
// writes.
func (g *generator) valueBlock(f func() string) string {
	saved, savedLoop, savedLabel, savedValue := len(g.ints), g.loop, g.label, g.value
	defer func() { g.ints, g.loop, g.label, g.value = g.ints[:saved], savedLoop, savedLabel, savedValue }()
	g.loop, g.label, g.value = 0, nil, f
	g.depth++
	defer func() { g.depth-- }()
	var b strings.Builder
	if g.IntN(2) == 0 {
		// The other operands of the expression must not change: see funcLit.
		b.WriteString("\t\tx, y, q, xs, m, s, d, z := x, y, q, []int{x, y, 3, 4}, map[int]int{1: y}, s, d, z.copy()\n")
		g.body(&b, 1+g.IntN(2), "\t\t")
		b.WriteString("\t\tsay(x, y, q, xs, m, s, d, z)\n")
	}
	switch g.IntN(4) {
	case 0:
		fmt.Fprintf(&b, "\t\tif %s { return %s } else if %s { return %s }\n", g.bool(1), f(), g.bool(1), f())
	case 1:
		fmt.Fprintf(&b, "\t\tif %s { return %s } else { return %s }\n", g.bool(1), f(), f())
		return b.String()
	case 2:
		fmt.Fprintf(&b, "\t\tswitch %s { case 1: return %s; default: if p { return %s }; return %s }\n", g.int(1), f(), f(), f())
		return b.String()
	}
	fmt.Fprintf(&b, "\t\treturn %s\n", f())
	return b.String()
}

func (g *generator) newVar(prefix string) string {
	g.names++
	return fmt.Sprint(prefix, g.names)
}

func (g *generator) leaf() string {
	return pick[string](g, 1, func() string { return fmt.Sprint(g.IntN(5)) }, 2, func() string { return g.ints[g.IntN(len(g.ints))] })
}

func (g *generator) int(d int) string {
	if d <= 0 {
		return pick[string](g, 3, g.leaf, 1, func() string { return fmt.Sprintf("t(%d, %s)", g.call(), g.leaf()) })
	}
	i := func() string { return g.int(d - 1) }
	return pick[string](g,
		2, g.leaf,
		4, func() string { n := g.call(); return fmt.Sprintf("t(%d, %s)", n, i()) },
		6, func() string { return "(" + g.ifExpr(d, g.int) + ")" },
		4, func() string { return "(" + g.matchExpr(d, g.int) + ")" },
		1, func() string { return fmt.Sprintf("sh(%d, %s).Size()", g.call(), i()) },
		1, func() string { return fmt.Sprintf("Op.So(%s).Or(%s)", i(), i()) },
		1, func() string { return fmt.Sprintf("Sh.Re(%s, %s).Size()", i(), i()) },
		4, func() string { return fmt.Sprintf("(%s %s %s)", i(), []string{"+", "-", "*", "^"}[g.IntN(4)], i()) },
		1, func() string { return fmt.Sprintf("xs[%s&3]", i()) },
		1, func() string { return fmt.Sprintf("m[%s]", i()) },
		1, func() string { return fmt.Sprintf("len(xs[%s&1:%s&1+2])", i(), i()) },
		1, func() string { return fmt.Sprintf("(S{f: %s, g: %s}).g", i(), i()) },
		1, func() string { return fmt.Sprintf("(&S{%s, %s, ptr(%d), 0}).p.f", i(), i(), g.call()) },
		1, func() string { return fmt.Sprintf("<-c(%d, %s)", g.call(), i()) },
		1, func() string { return fmt.Sprintf("sum(%s, %s, %s)", i(), i(), i()) },
		1, func() string { return fmt.Sprintf("min(%s, %s)", i(), i()) },
		4, func() string { // the calls that ran before
			return pick[string](g, 2, "(len(log)&7)", 1, "max(len(log)&3, "+i()+")", 1, "int(real(complex(float64(len(log)&3), 1)))")
		},
		1, func() string { return fmt.Sprintf("int(float64(%s))", i()) },
		1, func() string { return fmt.Sprintf("any(%s).(int)", i()) },
		1, func() string { return fmt.Sprintf("ptr(%d).m(%s)", g.call(), i()) },
		1, func() string { return fmt.Sprintf("sum([]int{%s, %s}...)", i(), i()) },
		1, func() string { return fmt.Sprintf("map[int]int{%s: %s}[%s]", i(), i(), i()) },
		1, func() string { return fmt.Sprintf("(int(1) << (%s & 7))", i()) },
		1, func() string { return g.funcLit(d, "func() int") + "()" },
		4, func() string { return g.lambda(d) },
		3, func() string { return "len(" + g.text(d) + ")" },
		g.ifTry(4), func() string { return fmt.Sprintf("f1(%d, %s)?", g.call(), i()) },
		g.ifTry(2), func() string { return fmt.Sprintf("(f1(%d, %s)? %s)", g.call(), i(), g.context(d-1)) },
		g.ifTry(1), func() string { return fmt.Sprintf("sum(f2(%d, %s)?)", g.call(), i()) },
		g.ifTry(3), func() string { return fmt.Sprintf("fe1(%d, %s)?", g.call(), i()) },
		g.ifTry(1), func() string { return fmt.Sprintf("(fe1(%d, %s)? %s)", g.call(), i(), g.context(d-1)) },
		g.ifTry(1), func() string { return fmt.Sprintf("sum(fe2(%d, %s)?)", g.call(), i()) },
		g.ifEnum(4), func() string { return fmt.Sprintf("fe1(%d, %s)?", g.call(), i()) },
		g.ifEnum(3), func() string {
			return fmt.Sprintf("(%s(%d, %s)? %s)", pick[string](g, 2, "f1", 1, "fe1"), g.call(), i(), g.enumContext(d-1))
		},
		g.ifEnum(2), func() string { return fmt.Sprintf("sum(fe2(%d, %s)?)", g.call(), i()) },
		g.ifEnum(1), func() string { return fmt.Sprintf("sum(f2(%d, %s)? %s)", g.call(), i(), g.enumContext(d-1)) },
		g.ifEnum(1), func() string { return fmt.Sprintf("sum(go (p3(%s), p4(%s), p4(%s))?)", i(), i(), i()) },
		g.ifEnum(1), func() string {
			return fmt.Sprintf("sum(go (p1(%s), p4(%s))? %s)", i(), i(), g.enumContext(d-1))
		},
		g.ifEnum(1), func() string {
			return fmt.Sprintf("sum((go for v := range 3 { %s(%d, v) }? %s)...)", pick[string](g, 1, "f1", 1, "fe1"), g.call(), g.enumContext(d-1))
		},
		1, func() string { // a lambda that returns one
			lambda := g.lambdaOf(2, func() string {
				g.failing = failing{enum: true}
				return pick[string](g,
					1, func() string { return g.raise(d - 1) },
					1, func() string { return "{ return " + g.int(d-1) + ", " + g.enumError(d-1) + " }" },
					1, func() string { return fmt.Sprintf("fe1(%d, %s)", g.call(), g.int(d-1)) },
				)
			})
			call := fmt.Sprintf("runEe(%s, %s)", lambda, i())
			if g.enum && g.IntN(2) == 0 {
				return call + "?"
			}
			return "(" + call + " ?? " + i() + ")"
		},
		g.ifTry(1), func() string { return g.funcLitErr(d) + "()?" },
		g.ifTry(1), func() string {
			return fmt.Sprintf("(go (p0(%s), %s.pp(%s))?)", i(), fmt.Sprintf("ptr(%d)", g.call()), i())
		},
		1, func() string {
			for {
				if code, results := g.goFor(d-1, false); results == "l" {
					return "sum(" + code + "...)"
				}
			}
		},
		1, func() string { return fmt.Sprintf("(go (pn(%s), pv(%s)))", i(), i()) },
		4, func() string { return g.chain(d, "v", "w", "add(%)", "tags[%]") },
		5, func() string { return "(" + g.missing(d) + " ?? " + i() + ")" },
		1, func() string { return "(" + g.missing(d) + " ?? " + g.ifExpr(d, g.int) + ")" },
		g.ifTry(2)+g.ifEnum(2), func() string { return "(" + g.missingInt(d) + " ?? " + g.raise(d) + ")" },
		g.ifTry(1)+g.ifEnum(1), func() string { return fmt.Sprintf("*(opt(%d, %s) ?? %s)", g.call(), i(), g.raise(d)) },
		1, func() string { return "(" + g.missingInt(d) + " ?? " + g.panicCall(d) + ")" },
		1, func() string { return fmt.Sprintf("sum(%s)", g.chain(d, "two(%)")) },
		4, func() string { return g.defaults(d) },
		6, func() string { return g.named(d) },
		3, func() string { return fmt.Sprintf("qu(%d, %s)", g.call(), g.query(d)) },
		g.ifTry(1), func() string { return fmt.Sprintf("ptr(%d).qs(%s, (%s))?", g.call(), i(), g.query(d)) },
		4, func() string { return g.fields(d) },
		1, func() string { return fmt.Sprintf("(%s ?? &Nd{v: %s}).add(%s)", g.node(d-1), i(), i()) },
	)
}

// named returns a call with names for its arguments, in any order.
func (g *generator) named(d int) string {
	i := func() string { return g.int(d - 1) }
	f := func() string { return g.lambdaOf(1, i) }
	// args returns the arguments for the parameters of list, each one the name, " "
	// and the argument. Those that are optional begin with "?".
	args := func(list ...string) string {
		first := 0 // how many have no name
		for first < len(list) && list[first][0] != '?' && g.IntN(3) == 0 {
			first++
		}
		var all, named []string
		set := 0
		// Those that are in their places can have no name after others that have one.
		inPlace := g.IntN(3) == 0
		shuffled := !inPlace
		for i, arg := range list {
			arg, optional := strings.CutPrefix(arg, "?")
			name, value, _ := strings.Cut(arg, " ")
			bit := 0
			if optional {
				if g.IntN(2) == 0 {
					continue
				}
				for _, arg := range list[:i] {
					if arg[0] == '?' {
						bit++
					}
				}
				set |= 1 << bit
			}
			inPlace = inPlace && i == len(all)+len(named)
			switch {
			case i < first:
				all = append(all, value)
			case inPlace && g.IntN(2) == 0:
				named = append(named, value)
			default:
				named = append(named, name+": "+value)
			}
		}
		if set != 0 {
			named = append(named, fmt.Sprintf("set: %d", set))
		}
		if shuffled {
			g.Shuffle(len(named), func(i, j int) { named[i], named[j] = named[j], named[i] })
		}
		return "(" + strings.Join(append(all, named...), []string{", ", ",\n"}[g.IntN(2)]) + []string{")", ",)", ",\n)"}[g.IntN(3)]
	}
	return pick[string](g,
		6, func() string {
			return "nf" + args(fmt.Sprint("id ", g.call()), "a "+i(), "b "+i(), "?x "+i(), "?s "+g.text(d), "?p "+g.node(d-1))
		},
		3, func() string {
			return fmt.Sprintf("ptr(%d).nm", g.call()) + args("a "+i(), "f "+f(), fmt.Sprintf("?l l(%d, %s)", g.call(), i()))
		},
		1, func() string {
			return fmt.Sprintf("Sh.Re(%s%s, %s%s).Size()", pick[string](g, 1, "", 1, "w: "), i(), pick[string](g, 1, "", 1, "h: "), i())
		},
		2, func() string {
			return fmt.Sprintf("Sh.Re(h: %s, w: %s).Size()", i(), i())
		},
		1, func() string { return "qu" + args(fmt.Sprint("id ", g.call()), "query "+g.query(d)) },
		g.ifTry(1), func() string {
			return fmt.Sprintf("ptr(%d).qs", g.call()) + args("a "+i(), "sql "+g.query(d)) + "?"
		},
		g.ifTry(3), func() string {
			return "ng" + args("v "+i(), "f "+f(), "?n "+[]string{"4", "5"}[g.IntN(2)], "?list xs") + "?"
		},
	)
}

// defaults returns a call of a function with default values of parameters, with a
// comma after its arguments sometimes.
func (g *generator) defaults(d int) string {
	given := g.IntN(4)
	i := func() string { return g.int(d - 1) }
	args := func(list ...func() string) string {
		var b strings.Builder
		for _, f := range list[:min(given, len(list))] {
			b.WriteString(", " + f())
		}
		return b.String() + []string{"", "", "", ",", ", "}[g.IntN(5)]
	}
	return pick[string](g,
		3, func() string {
			id := g.call()
			return fmt.Sprintf("df(%d, %s, %d%s)", id, i(), given, args(i, func() string { return g.text(d) }, func() string { return g.node(d - 1) }))
		},
		2, func() string {
			return fmt.Sprintf("ptr(%d).dm(%d%s)", g.call(), given, args(i, func() string { return fmt.Sprintf("l(%d, %s)", g.call(), i()) }, i))
		},
		1, func() string {
			return fmt.Sprintf("dg(%s, %d%s)", i(), given, args(func() string { return "3" }, func() string { return "xs" }))
		},
	)
}

// fields returns an operand with a literal of a struct that has fields with default values.
func (g *generator) fields(d int) string {
	i := func() string { return g.int(d - 1) }
	l := func() string { return fmt.Sprintf("l(%d, %s)", g.call(), i()) }
	set := 0
	fields := []string{fmt.Sprint("id: ", g.call()), "v: " + i()}
	for bit, f := range []func() string{i, func() string { return g.text(d) }, l, func() string { return g.node(d - 1) }} {
		if g.IntN(2) == 0 {
			set |= 1 << bit
			fields = append(fields, []string{"x", "s", "l", "p"}[bit]+": "+f())
		}
	}
	fields = append(fields, "r: "+i())
	if set&4 == 0 && g.IntN(3) == 0 { // the embedded struct has no fields of its own here
		fields[len(fields)-1] = "Db: Db{r: " + i() + "}"
	}
	if set != 0 {
		fields = append(fields, fmt.Sprintf("set: %d", set))
	}
	g.Shuffle(len(fields), func(i, j int) { fields[i], fields[j] = fields[j], fields[i] })
	lit := "{" + strings.Join(fields, []string{", ", ",\n"}[g.IntN(2)]) + []string{"}", ",}", ",\n}"}[g.IntN(3)]
	return pick[string](g,
		2, func() string { return "(Df" + lit + ").sum()" },
		3, func() string { return "Df" + lit + ".sum()" },
		1, func() string { return "(&Df" + lit + ").sum()" },
		1, func() string { return "([]Df{" + lit + "})[0].sum()" },
		1, func() string { return "(map[int]*Df{1: " + lit + "})[1].sum()" },
		1, func() string {
			return fmt.Sprintf("(Df{%d, %s, %s, %s, Db{r: %s}, nil, 3}).sum()", g.call(), i(), i(), g.text(d), i())
		},
	)
}

// node returns a pointer, which can be nil.
func (g *generator) node(d int) string {
	return pick[string](g,
		2, "d",
		2, func() string { return fmt.Sprintf("nd(%d, %s)", g.call(), g.int(d-1)) },
		1, func() string {
			return fmt.Sprintf("(if %s { %s } else { d })", g.boolUnary(d-1), pick[string](g, 1, "nil", 1, "d?.next"))
		},
		g.ifTry(1), func() string { return fmt.Sprintf("fd(%d, %s)?", g.call(), g.int(d-1)) },
	)
}

// patch returns a pointer to a struct with fields that can be absent, which is not nil.
func (g *generator) patch(d int) string {
	return pick[string](g,
		3, "z",
		3, func() string { return fmt.Sprintf("pa(%d, %s)", g.call(), g.int(d-1)) },
		2, func() string { return "(&" + g.patchLit(d) + ")" },
	)
}

// patchLit returns a literal of a struct with fields that can be absent.
func (g *generator) patchLit(d int) string {
	list := func() string {
		return pick[string](g, 1, "nil", 1, "xs", 1, func() string { return fmt.Sprintf("li(%d, %s)", g.call(), g.int(d-1)) })
	}
	return "Pa" + pick[string](g,
		1, "{}",
		2, func() string { return "{A: " + g.int(d-1) + "}" },
		1, func() string { return "{P: " + g.node(d-1) + ", A: " + g.int(d-1) + "}" },
		1, func() string { return "{P: nil, X: " + g.int(d-1) + "}" },
		1, func() string { return "{Q: Pq{L: " + list() + ", B: " + g.int(d-1) + "}}" },
		1, func() string {
			return fmt.Sprintf("{%s, %s, Pq{%s, %s}, %s, sh(%d, %s), %s, er(%d, 1)}", g.int(d-1), g.node(d-1), g.int(d-1), list(), g.int(d-1), g.call(), g.int(d-1), g.int(d-1), g.call())
		},
		1, func() string {
			return fmt.Sprintf("{S: sh(%d, %s), R: er(%d, %s)}", g.call(), g.int(d-1), g.call(), g.int(d-1))
		},
		1, func() string { return fmt.Sprintf("{V: an(%d, %s)}", g.call(), g.int(d-1)) },
	)
}

// target returns something that takes an integer with =, and with no other operator.
func (g *generator) target(d int) string {
	return pick[string](g,
		8, func() string { return g.lvalue(d) },
		2, "z.A",
		1, func() string { return g.patch(d) + ".A" },
	)
}

// give returns an assignment to fields that can be absent.
func (g *generator) give(d int) string {
	return pick[string](g,
		2, func() string { return fmt.Sprintf("z.A = %s", g.int(d)) },
		1, func() string { return fmt.Sprintf("%s.A = %s", g.patch(d), g.int(d)) },
		1, func() string { return fmt.Sprintf("z.P = %s", g.node(d)) },
		1, func() string { return fmt.Sprintf("z.P, z.A = %s, %s", g.node(d), g.int(d)) },
		1, func() string { return fmt.Sprintf("%s.P, %s = %s, %s", g.patch(d), g.target(d), g.node(d), g.int(d)) },
		1, func() string { return fmt.Sprintf("z.Q = Pq{B: %s}", g.int(d)) },
		1, func() string { return fmt.Sprintf("z.S = sh(%d, %s)", g.call(), g.int(d)) },
		1, func() string {
			return fmt.Sprintf("z.R, z.V = er(%d, %s), an(%d, %s)", g.call(), g.int(d), g.call(), g.int(d))
		},
		1, func() string { return fmt.Sprintf("%s, z.X = pair(%s, %s)", g.target(d), g.int(d), g.int(d)) },
		1, func() string { return fmt.Sprintf("*z = %s", g.patchLit(d)) },
		1, func() string {
			return fmt.Sprintf("[]*Pa{z, pa(%d, 1), z, z}[%s&3].A, %s = pair(%s, %s)", g.call(), g.int(d), g.target(d), g.int(d), g.int(d))
		},
		1, func() string { return fmt.Sprintf("z, z.A = %s, %s", g.patch(d), g.int(d)) },
		1, func() string { return fmt.Sprintf("z.A, z = %s, %s", g.int(d), g.patch(d)) },
		g.ifTry(1), func() string { return fmt.Sprintf("z.P = fd(%d, %s)?", g.call(), g.int(d)) },
		g.ifTry(1), func() string {
			return fmt.Sprintf("%s.A, z.X = f2(%d, %s)? %s", g.patch(d), g.call(), g.int(d), g.context(d))
		},
	)
}

// chain returns an operand with some "?.", the last one before one of the
// selectors, in which each "%" is an int.
func (g *generator) chain(d int, selectors ...string) string {
	var b strings.Builder
	ints := func(s string) {
		for i, part := range strings.Split(s, "%") {
			if i > 0 {
				b.WriteString(g.int(d - 1))
			}
			b.WriteString(part)
		}
	}
	b.WriteString(g.node(d))
	for g.IntN(3) == 0 {
		ints("?." + []string{"next", "self(%)"}[g.IntN(2)])
	}
	ints("?." + selectors[g.IntN(len(selectors))])
	return b.String()
}

// conditions returns an && operation that looks several times at whether d is nil,
// and something in it can change d.
func (g *generator) conditions(d int) string {
	var b strings.Builder
	for i := range 2 + g.IntN(3) {
		if i > 0 {
			b.WriteString(" && ")
		}
		b.WriteString(pick[string](g,
			4, "d?.ok",
			2, "d != nil",
			1, "(d?.ok)",
			1, "!d?.ok",
			1, "d?.next?.ok",
			1, "(d?.ok && d?.ok)",
			1, "(d?.ok || d != nil)",
			1, "func() bool { d = d?.next; return true }()",
			1, func() string { return g.boolUnary(d - 1) },
		))
	}
	return "(" + b.String() + ")"
}

// missing returns the left operand of a "??" whose value is an int.
func (g *generator) missing(d int) string {
	return pick[string](g,
		3, func() string { return g.chain(d, "v", "add(%)", "tags[%]", "opt", "opt") },
		1, func() string { return fmt.Sprintf("m[%s]", g.int(d-1)) },
		2, func() string { return g.patch(d) + ".A" },
		1, func() string { return fmt.Sprintf("pz(%d, %s)?.A", g.call(), g.int(d-1)) },
		1, func() string { return fmt.Sprintf("(%s.Q ?? Pq{B: %s}).B", g.patch(d), g.int(d-1)) },
		1, func() string { return fmt.Sprintf("opt(%d, %s)", g.call(), g.int(d-1)) },
		1, func() string { return fmt.Sprintf("opt(%d, %s) ?? %s", g.call(), g.int(d-1), g.missing(d-1)) },
		3, func() string {
			return fmt.Sprintf("%s(%d, %s)", []string{"f1", "has", "optErr", "fe1", "optEe"}[g.IntN(5)], g.call(), g.int(d-1))
		},
		2, func() string {
			return g.chain(d, fmt.Sprintf("%s(%d, %%)", []string{"try", "has", "optErr", "tryEe", "optEe"}[g.IntN(5)], g.call()))
		},
		g.ifTry(1), func() string { return fmt.Sprintf("both(%d, %s)?", g.call(), g.int(d-1)) },
		g.ifEnum(1), func() string { return fmt.Sprintf("fe3(%d, %s)?", g.call(), g.int(d-1)) },
		g.ifTry(1), func() string { return g.chain(d, fmt.Sprintf("both(%d, %%)?", g.call())) },
		g.ifTry(1), func() string { return g.chain(d, fmt.Sprintf("try(%d, %%)?", g.call())) },
		g.ifTry(1), func() string {
			return "(" + g.chain(d, fmt.Sprintf("try(%d, %%)? ", g.call())) + g.context(d-1) + ")"
		},
	)
}

// missingInt is missing without those whose left is a pointer to the int.
func (g *generator) missingInt(d int) string {
	return pick[string](g,
		2, func() string { return g.chain(d, "v", "add(%)", "tags[%]") },
		2, func() string { return fmt.Sprintf("m[%s]", g.int(d-1)) },
		1, func() string { return g.patch(d) + ".A" },
		2, func() string {
			return fmt.Sprintf("%s(%d, %s)", []string{"f1", "has", "fe1"}[g.IntN(3)], g.call(), g.int(d-1))
		},
		1, func() string {
			return g.chain(d, fmt.Sprintf("%s(%d, %%)", []string{"try", "has", "tryEe"}[g.IntN(3)], g.call()))
		},
		g.ifTry(1), func() string { return fmt.Sprintf("both(%d, %s)?", g.call(), g.int(d-1)) },
		g.ifEnum(1), func() string { return fmt.Sprintf("fe3(%d, %s)?", g.call(), g.int(d-1)) },
	)
}

// coalesceAssign returns an assignment with "??=".
func (g *generator) coalesceAssign(d int) string {
	base := func() string { // evaluated once
		return fmt.Sprintf("(%s ?? &Nd{v: %s})", g.node(d-1), g.int(d-1))
	}
	return pick[string](g,
		2, func() string { return fmt.Sprintf("d ??= %s", g.node(d)) },
		2, func() string { return fmt.Sprintf("%s.A ??= %s", g.patch(d-1), g.int(d)) },
		1, func() string { return fmt.Sprintf("%s.A ??= %s ?? %s", g.patch(d-1), g.missing(d-1), g.int(d-1)) },
		1, func() string { return fmt.Sprintf("z.Q ??= Pq{B: %s}", g.int(d)) },
		4, func() string { return fmt.Sprintf("m[%s] ??= %s", g.int(d-1), g.int(d)) },
		1, func() string { return fmt.Sprintf("m[%s] ??= %s", g.int(d-1), g.ifExpr(d, g.int)) },
		1, func() string { return fmt.Sprintf("m[%s] ??= %s", g.int(d-1), g.matchExpr(d, g.int)) },
		g.ifTry(1), func() string {
			return fmt.Sprintf("%s ??= %s", pick[string](g, 1, "d", 2, func() string { return "m[" + g.int(d-1) + "]" }, 1, func() string { return base() + ".opt" }), g.raise(d))
		},
		1, func() string { return fmt.Sprintf("m[%s] ??= %s ?? %s", g.int(d-1), g.missing(d-1), g.int(d-1)) },
		1, func() string { return fmt.Sprintf("%s.next ??= nd(%d, %s)", base(), g.call(), g.int(d-1)) }, // a new one: there are no cycles
		1, func() string {
			return fmt.Sprintf("%s.next ??= if %s { nil } else { nd(%d, %s) }", base(), g.bool(d-1), g.call(), g.int(d-1))
		},
		1, func() string { return fmt.Sprintf("%s.opt ??= %s", base(), g.chain(d, "opt")) },
		1, func() string { return fmt.Sprintf("%s.opt ??= opt(%d, %s)", base(), g.call(), g.int(d-1)) },
		1, func() string { return fmt.Sprintf("%s.tags ??= map[int]int{1: %s}", base(), g.int(d-1)) },
		// The right has other variables with the names of the left, or changes them.
		2, func() string {
			return fmt.Sprintf("m[%s] ??= %s", []string{"x", "y&3", "len(xs)"}[g.IntN(3)], pick[string](g,
				1, func() string {
					return fmt.Sprintf("if x := %s; x > 1 { x } else { %s }", g.int(d-1), g.int(d-1))
				},
				1, func() string {
					return fmt.Sprintf("match (%s) { 0 => y; x if x&1 == 0 => x; y => { xs := []int{y}; return len(xs) } }", g.int(d-1))
				},
				1, func() string {
					return fmt.Sprintf("if li(%d, %s) is [y, ..., x] && x != 3 { x + y } else { y }", g.call(), g.int(d-1))
				},
				1, func() string {
					return fmt.Sprintf("match %d { _ => { x, y = y, %s; xs = append(xs, y); return x } }", g.IntN(2), g.int(d-1))
				}))
		},
		2, func() string {
			list := fmt.Sprintf("[]any{nd(%d, 1), &Nd{v: 1}, %s, &Nd{v: 2}}", g.call(), base())
			return fmt.Sprintf("%s[%s&3].(*Nd).opt ??= match %d { _ => { x++; y += 2; return opt(%d, %s) } }", list, []string{"x", "y", "(x + y)"}[g.IntN(3)], g.IntN(2), g.call(), g.int(d-1))
		},
	)
}

// ifTry returns weight where an expression can have a "?", and 0 elsewhere.
func (g *generator) ifTry(weight int) int {
	if g.try {
		return weight
	}
	return 0
}

// ifEnum is ifTry for a function whose error is an Ee, where a "?" returns only one of them.
func (g *generator) ifEnum(weight int) int {
	if g.enum {
		return weight
	}
	return 0
}

// enumContext is context for such a function: what it returns is an Ee.
func (g *generator) enumContext(d int) string {
	return pick[string](g,
		1, func() string { return fmt.Sprintf("we(%d)", g.call()) },
		3, func() string { return g.enumWrapper(d) },
		1, func() string {
			return fmt.Sprintf("if %s { %s } else { we(%d) }", g.bool(d-1), g.enumWrapper(d-1), g.call())
		},
	)
}

// enumWrapper is wrapper for such a function.
func (g *generator) enumWrapper(d int) string {
	param := pick[string](g, 3, "err", 1, "e", 1, "_")
	use := param
	if param == "_" {
		use = fmt.Sprintf("&E{%d}", g.call())
	}
	head := param
	if g.IntN(4) == 0 {
		head = "(" + param + " error) Ee"
	}
	defer func(saved failing) { g.failing = saved }(g.failing)
	g.failing = failing{enum: true} // the lambda returns one
	return head + " => " + pick[string](g,
		3, func() string { return fmt.Sprintf("Ee.Wr(%s & 3, %s)", g.int(d-1), use) },
		1, func() string { return g.enumError(d - 1) },
		1, func() string {
			value := use
			if param == "_" {
				value = "error(" + use + ")" // a pointer has no patterns for the types of an error
			}
			return fmt.Sprintf("if %s is Ee.Mi(_, id) { Ee.Ma(id) } else { Ee.Tw(%s, ErA) }", value, use)
		},
		1, func() string { return fmt.Sprintf("{ say(%d); return Ee.Tw(ErB, %s) }", g.call(), use) },
	)
}

// enumError returns a value of the enum Ee, or nil.
func (g *generator) enumError(d int) string {
	if d <= 0 {
		return pick[string](g, 1, "nil", 1, "Ee.Cl", 1, func() string { return fmt.Sprintf("Ee.Ma(%s)", g.leaf()) })
	}
	return pick[string](g, 1, "nil", 1, "Ee.Cl",
		2, func() string { return fmt.Sprintf("ee(%d, %s)", g.call(), g.int(d-1)) },
		1, func() string { return fmt.Sprintf("Ee.Mi(\"a\", %s)", g.int(d-1)) },
		1, func() string { return g.ifExpr(d, g.enumError) },
	)
}

// context returns the context of a "?": a string, or a function that takes the error
// and returns another one.
func (g *generator) context(d int) string {
	return pick[string](g,
		6, func() string { return g.string(d) },
		1, func() string { return fmt.Sprintf("wf(%d)", g.call()) },
		1, func() string { return fmt.Sprintf("ew(%d).wrap", g.call()) },
		3, func() string { return g.wrapper(d) },
		1, func() string {
			return fmt.Sprintf("if %s { %s } else { wf(%d) }", g.bool(d-1), g.wrapper(d-1), g.call())
		},
	)
}

// wrapper returns a lambda for the context of a "?".
func (g *generator) wrapper(d int) string {
	param := pick[string](g, 3, "err", 1, "e", 1, "_")
	use := param
	if param == "_" {
		use = fmt.Sprintf("&E{%d}", g.call())
	}
	head := param
	if g.IntN(4) == 0 {
		head = "(" + param + " error) error"
	}
	defer func(saved failing) { g.failing = saved }(g.failing)
	g.failing = failing{try: true} // the lambda returns an error
	return head + " => " + pick[string](g,
		3, func() string { return fmt.Sprintf(`fmt.Errorf("l%%d: %%w", %s, %s)`, g.int(d-1), use) },
		1, func() string { return fmt.Sprintf("&E{%s}", g.int(d-1)) },
		1, func() string { return fmt.Sprintf("if %s { %s } else { &E{%d} }", g.bool(d-1), use, g.call()) },
		1, func() string { return fmt.Sprintf("{ say(%d); return %s }", g.call(), use) },
	)
}

// string returns a string for the context of a "?".
func (g *generator) string(d int) string {
	return pick[string](g,
		2, func() string { return fmt.Sprintf("%q", fmt.Sprint(g.call(), "%")) },
		1, func() string { return fmt.Sprintf("\"\"\"\n\t\t\t%d%% `a`\n\n\t\t\t  \"b\"\"\"\"", g.call()) },
		2, func() string { return fmt.Sprintf("fmt.Sprint(%s)", g.int(d)) },
		1, func() string { return fmt.Sprintf(`"a" + fmt.Sprint(%s)`, g.int(d)) },
		1, func() string { return g.ifExpr(max(d, 0), g.string) },
		1, func() string { return `"" + (` + g.matchExpr(max(d, 1), g.string) + ")" },
		3, func() string { return g.text(max(d, 1)) },
		1, func() string {
			return fmt.Sprintf("fmt.Sprint%s(%s)", pick[string](g, 1, "", 1, "ln", 1, "f"), g.text(max(d, 1)))
		},
		1, func() string {
			return fmt.Sprintf(`string(fmt.Append%s([]byte("b"), %s))`, pick[string](g, 1, "", 1, "ln", 1, "f"), g.text(max(d, 1)))
		},
	)
}

// quoted returns a string whose text is text, which has values: between back quotes or """ if a
// value has several lines, and between """ sometimes if it has not. A query cannot have other
// quotes in its text.
func (g *generator) quoted(text string, isQuery bool) string {
	lines := strings.Contains(text, "\n")
	if !lines && g.IntN(6) > 0 {
		return `$"` + text + `"`
	}
	if lines && g.IntN(2) > 0 {
		return "$`" + text + "`"
	}
	const indent = "\t\t\t"
	begin, end := "\n"+indent, pick[string](g, 2, "", 1, "\n"+indent, 1, "\n"+indent+" 100% ")
	if !isQuery && g.IntN(2) > 0 {
		begin, end = begin+pick[string](g, 1, "  `a`\n\n"+indent, 1, `"`), pick[string](g, 1, end, 1, `"`)
	}
	return `$"""` + begin + text + end + `"""`
}

// errorText returns a string with values inside for errors.New or fmt.Errorf, which
// can wrap errors.
// They are not nil, which would be %!w(<nil>) in the string: see fail.
func (g *generator) errorText(d int) string {
	var b strings.Builder
	for range 1 + g.IntN(2) {
		b.WriteString(pick[string](g, 2, "", 1, "e "))
		b.WriteString("{" + pick[string](g,
			1, func() string { return fmt.Sprintf("&E{%s}:w", g.int(d-1)) },
			1, func() string { return fmt.Sprintf("ew(%d):w", g.call()) },
			max(min(d-1, 1), 0), func() string { return "errors.New(" + g.errorText(d-1) + "):w" },
			1, func() string { return g.int(d - 1) },
		) + "}")
	}
	return g.quoted(b.String(), false)
}

// query returns a query of SQL, with arguments in it.
func (g *generator) query(d int) string {
	var b strings.Builder
	arg := pick[string](g, 1, ":?", 1, ":$")
	for range 1 + g.IntN(4) {
		b.WriteString(pick[string](g, 4, " ", 1, " a ", 1, "{{%d}}", 1, " 100% "))
		b.WriteString("{" + pick[string](g,
			6, func() string { return g.int(d-1) + pick[string](g, 3, arg, 1, ":d") },
			1, func() string { return g.bool(d-1) + arg },
			1, func() string { return g.ifExpr(d-1, g.int) + arg },
			1, func() string {
				return fmt.Sprintf("js(fl(%d, %s))", g.call(), g.int(d-1)) + pick[string](g, 2, arg, 1, ":s")
			},
			g.ifTry(1), func() string { return fmt.Sprintf("f1(%d, %s)?", g.call(), g.int(d-1)) + arg },
			1, func() string { return g.text(d-1) + pick[string](g, 1, arg, 1, ":s") },
			// What makes the text of some is their method, or what they point to.
			1, func() string { return fmt.Sprintf("s.c.up(%d)", g.call()) + arg },
			1, "&s.c"+pick[string](g, 2, ":v", 1, arg),
			1, "m:v",
		) + "}")
	}
	return g.quoted(b.String(), true)
}

// text returns a string with values inside.
func (g *generator) text(d int) string {
	var b strings.Builder
	for range 1 + g.IntN(3) {
		b.WriteString(pick[string](g, 4, "", 1, "a ", 1, "{{%d}}", 1, "100% "))
		b.WriteString("{" + pick[string](g,
			4, func() string { return g.int(d-1) + pick[string](g, 2, "", 1, ":d", 1, ":03d", 1, ":x") },
			2, func() string { return g.bool(d-1) + pick[string](g, 2, "", 1, ":5t", 1, ":-6v") },
			1, func() string { return g.ifExpr(d-1, g.int) },
			1, func() string { return fmt.Sprintf("sh(%d, %s)", g.call(), g.int(d-1)) },
			1, func() string {
				return fmt.Sprintf("fl(%d, %s)", g.call(), g.int(d-1)) + pick[string](g, 1, "", 1, ":d")
			},
			1, func() string { return fmt.Sprintf("js(fl(%d, %s))", g.call(), g.int(d-1)) },
			g.ifTry(1), func() string { return fmt.Sprintf("f1(%d, %s)? %s", g.call(), g.int(d-1), g.context(d-1)) },
			1, func() string {
				if d <= 1 {
					return "x"
				}
				return g.text(d-1) + pick[string](g, 2, "", 1, ":q", 1, ":8s")
			},
		) + "}")
	}
	return g.quoted(b.String(), false)
}

// funcLitErr returns a function literal that returns an error too.
func (g *generator) funcLitErr(d int) string {
	saved := g.failing
	g.failing = failing{try: true}
	lit := "func() (int, error) { return " + g.int(d-1) + ", " + g.error(d-1) + " }"
	g.failing = saved
	return lit
}

// funcLit returns a function literal, or a lambda, that returns an int.
func (g *generator) funcLit(d int, header string) string {
	savedTry := g.failing
	g.failing = failing{}
	defer func() { g.failing = savedTry }()
	if d > 2 {
		return header + " { return " + g.int(d-1) + " }"
	}
	saved, savedLoop, savedLabel, savedValue := len(g.ints), g.loop, g.label, g.value
	g.loop, g.label, g.value = 0, nil, nil
	var b strings.Builder
	b.WriteString(header + " {\n")
	// Go does not say whether a variable is read before or after the calls in
	// the same expression, so they must not change it.
	b.WriteString("\t\tx, y, q, xs, m, s, d, z := x, y, q, []int{x, y, 3, 4}, map[int]int{1: y}, s, d, z.copy()\n")
	g.body(&b, 1, "\t\t")
	b.WriteString("\t\tsay(x, y, q, xs, m, s, d, z)\n")
	fmt.Fprintf(&b, "\t\treturn %s\n\t}", g.int(d-1))
	g.ints, g.loop, g.label, g.value = g.ints[:saved], savedLoop, savedLabel, savedValue
	return b.String()
}

// boolUnary returns a condition that can be an operand.
func (g *generator) boolUnary(d int) string { return "(" + g.bool(d) + ")" }

// in returns a condition that asks whether a value is one of others.
func (g *generator) in(d int) string {
	// slice returns a literal of a slice of typ, with values of f.
	slice := func(typ string, f func(int) string) string {
		s := f(g.IntN(d + 1))
		for range g.IntN(4) {
			s += ", " + f(g.IntN(d+1))
		}
		return "[]" + typ + "{" + s + "}"
	}
	x := func() string { return g.int(d - 1) }
	return pick[string](g,
		6, func() string { return x() + " in" + g.space() + slice("int", g.int) },
		1, func() string { return g.text(1) + " in " + slice("string", g.text) },
		1, func() string {
			return fmt.Sprintf("l(%d, %s) in []L{L.B, l(%d, %s)}", g.call(), x(), g.call(), x())
		},
		1, func() string {
			return fmt.Sprintf("sh(%d, %s) in []Sh{Sh.Ci(%s), sh(%d, %s)}", g.call(), x(), x(), g.call(), x())
		},
		1, func() string { return g.boolUnary(d-1) + " in " + slice("bool", g.boolUnary) },
		1, func() string { return g.boolUnary(d-1) + " in []any{" + g.boolUnary(d-1) + ", " + x() + "}" },
		5, func() string { return x() + " in m" },
		1, func() string { return x() + " in map[int]bool{" + x() + ": true}" },
		4, func() string { return x() + " in xs" },
		1, func() string { return x() + " in xs[" + g.leaf() + "&3:]" },
		1, func() string { return x() + " in []int{" + x() + ", " + x() + "}" },
		1, func() string { return x() + " in [2]int{" + x() + ", " + x() + "}" },
		1, func() string { return x() + " in []any{" + x() + ", nil}" },
	)
}

func (g *generator) bool(d int) string {
	leaf := func() string {
		return pick[string](g, 2, func() string { return g.bools[g.IntN(len(g.bools))] },
			2, func() string { return g.leaf() + []string{" == ", " < "}[g.IntN(2)] + g.leaf() }, 1, "true")
	}
	if d <= 0 {
		return pick[string](g, 2, leaf, 1, func() string { return fmt.Sprintf("b(%d, %s)", g.call(), leaf()) })
	}
	b := func() string { return g.boolUnary(d - 1) }
	return pick[string](g,
		1, leaf,
		3, func() string { n := g.call(); return fmt.Sprintf("b(%d, %s)", n, g.bool(d-1)) },
		4, func() string { return g.ifExpr(d, g.bool) },
		2, func() string { return "(" + g.matchExpr(d, g.bool) + ")" },
		1, func() string { return fmt.Sprintf("l(%d, %s) == L.B", g.call(), g.int(d-1)) },
		1, func() string {
			return fmt.Sprintf("fl(%d, %s).Has(%s)", g.call(), g.int(d-1), []string{"Fl.X", "flags: Fl.XY", "Fl.Z | Fl.X"}[g.IntN(3)])
		},
		1, func() string { return fmt.Sprintf("sh(%d, %s) == Sh.Ci(%s)", g.call(), g.int(d-1), g.int(d-1)) },
		3, func() string { is, _, _ := g.isExpr(d, false); return is },
		1, func() string { // of another boolean type
			is, ints, others := g.isExpr(d, true)
			for _, v := range ints {
				is += fmt.Sprintf(" && %s != 3", v)
			}
			for _, v := range others {
				is += fmt.Sprintf(" && fmt.Sprint(%s) != \"1\"", v)
			}
			return fmt.Sprintf("bool(%s && bb(%d, %s))", is, g.call(), g.bool(d-1))
		},
		2, func() string {
			saved := len(g.ints)
			is, _ := g.holds(d - 1)
			s := is + " && " + g.boolUnary(d-1)
			g.ints = g.ints[:saved]
			if g.IntN(2) == 0 {
				s = "(" + s + ") || " + b()
			}
			return s
		},
		4, func() string { return g.in(d) },
		1, func() string { return g.in(d) + " && " + g.in(d) },
		1, func() string { return "!(" + g.in(d) + ")" },
		3, func() string { return b() + " && " + b() },
		3, func() string { return b() + " || " + b() },
		1, func() string { return "!" + b() },
		2, func() string {
			return fmt.Sprintf("Pt{%s, %s} == Pt{%s, %s}", g.int(d-1), g.leaf(), g.int(d-1), g.leaf())
		},
		1, func() string { return fmt.Sprintf("nd(%d, %s) == &Nd{v: %s}", g.call(), g.leaf(), g.int(d-1)) },
		1, func() string {
			return fmt.Sprintf("Pt{%s, %s} in []Pt{{1, %s}, {%s, 2}}", g.int(d-1), g.leaf(), g.leaf(), g.leaf())
		},
		2, func() string { return g.int(d-1) + []string{" == ", " < ", " != "}[g.IntN(3)] + g.int(d-1) },
		1, func() string { return b() + " == " + b() },
		3, func() string { return g.chain(d, "ok") },
		3, func() string { return g.conditions(d) },
		1, func() string { return g.chain(d, "ok") + " ?? " + b() },
		1, func() string { return g.missing(d) + " ?? " + g.leaf() + " == " + g.leaf() },
		1, func() string { return g.text(d) + []string{" == ", " < "}[g.IntN(2)] + g.text(d) },
		1, func() string {
			return fmt.Sprintf("run1(%s, %s)", g.int(d-1), g.lambdaOf(1, func() string { return g.bool(d - 1) }))
		},
	)
}

// lambda returns a call of a function with a lambda.
func (g *generator) lambda(d int) string {
	i := func() string { return g.int(d - 1) }
	return pick[string](g,
		1, func() string { return fmt.Sprintf("run0(%s)", g.lambdaOf(0, i)) },
		2, func() string { return fmt.Sprintf("run1(%s, %s)", i(), g.lambdaOf(1, i)) },
		1, func() string {
			return fmt.Sprintf("run1(%s, %s)(%s)", i(), g.lambdaOf(1, func() string { return "(" + g.lambdaOf(0, i) + ")" }), "")
		},
		1, func() string { return fmt.Sprintf("(%s)()", g.lambdaOf(0, i)) },
		1, func() string { return g.funcLit(d, "() =>") + "()" },
		1, func() string { return fmt.Sprintf("run0(%s)", g.funcLit(d, "() =>")) },
		1, func() string {
			return fmt.Sprintf("run(%s)", g.lambdaOf(0, func() string { return "say(" + i() + ")" }))
		},
		1, func() string {
			return fmt.Sprintf("run(%s)", g.lambdaOf(0, func() string { g.copies = true; return g.matchExpr(d, nil) }))
		},
		g.ifTry(1), func() string {
			return fmt.Sprintf("runErr(%s, %s)?", g.lambdaOf(2, func() string { return fmt.Sprintf("f1(%d, %s)", g.call(), i()) }), i())
		},
		g.ifTry(1), func() string {
			return fmt.Sprintf("(runErr(%s, %s) ?? %s)", g.lambdaOf(2, func() string { return g.raise(d - 1) }), i(), i())
		},
		g.ifTry(1), func() string {
			return fmt.Sprintf("runErr(%s, %s)?", g.lambdaOf(2, func() string {
				g.failing = failing{try: true}
				first := ""
				if g.IntN(2) == 0 {
					first = "errdefer say(" + i() + "); "
				}
				return "{ " + first + "return " + i() + ", " + g.error(d-1) + " }"
			}), i())
		},
	)
}

// lambdaOf returns a lambda with the given number of parameters and the body
// that f writes.
func (g *generator) lambdaOf(params int, f func() string) string {
	saved, savedTry, savedLoop, savedLabel, savedValue := len(g.ints), g.failing, g.loop, g.label, g.value
	defer func() {
		g.ints, g.failing, g.loop, g.label, g.value = g.ints[:saved], savedTry, savedLoop, savedLabel, savedValue
	}()
	g.failing, g.loop, g.label, g.value = failing{}, 0, nil, nil
	var names []string
	for range params {
		v := pick[string](g, 3, func() string { return g.newVar("v") }, 1, "x", 1, "y")
		if slices.Contains(names, v) {
			v = "_"
		} else {
			g.ints = append(g.ints, v)
		}
		names = append(names, v)
	}
	list := strings.Join(names, ", ")
	if params != 1 || g.IntN(2) == 0 {
		list = "(" + list + ")"
	}
	return list + " => " + f()
}

func (g *generator) error(d int) string {
	if d <= 0 {
		return pick[string](g, 1, "nil", 1, func() string { return fmt.Sprintf("&E{%s}", g.leaf()) })
	}
	return pick[string](g, 1, "nil", 1, func() string { return fmt.Sprintf("&E{%s}", g.int(d-1)) }, 3, func() string { return g.ifExpr(d, g.error) },
		1, func() string { return fmt.Sprintf("Ee.Wr(%s, %s)", g.int(d-1), g.error(d-1)) },
		1, func() string { return fmt.Sprintf("Ee.Mi(id: %s, kind: %s)", g.int(d-1), g.text(d-1)) },
		1, func() string { return g.matchExpr(d, g.error) },
		1, func() string { return pick[string](g, 1, "errors.New(", 1, "fmt.Errorf(") + g.errorText(d) + ")" })
}

// lvalue returns something to assign an int to.
func (g *generator) lvalue(d int) string {
	return pick[string](g,
		3, "x", 3, "y",
		2, func() string { return fmt.Sprintf("xs[%s&3]", g.int(d)) },
		2, func() string { return fmt.Sprintf("m[%s]", g.int(d)) },
		1, "s.f",
		1, func() string { return fmt.Sprintf("ptr(%d).f", g.call()) },
	)
}

// assert writes a condition that has to be true, with p.
func (g *generator) assert(p func(format string, args ...any)) {
	where := g.IntN(6)
	savedTry, savedHidden := g.failing, g.hidden
	defer func() { g.failing, g.hidden = savedTry, savedHidden }()
	switch {
	case where == 0:
		g.hidden = true
	case where == 1 && g.hidden:
		where = 2
	case where == 1: // in a function literal
		g.failing = failing{}
	}
	message := pick[string](g,
		3, "", 1, `, "50%d"`,
		1, func() string { return ", " + g.string(2) },
		1, func() string { return ", " + g.text(2) },
	)
	cond := pick[string](g,
		3, func() string { return g.bool(3) },
		3, func() string {
			saved := len(g.ints)
			is, _ := g.holds(2)
			g.ints = g.ints[:saved] // its variables are only for the condition
			return is
		},
		3, func() string {
			op := []string{"==", "<", "!="}[g.IntN(3)]
			if g.IntN(2) == 0 {
				message = fmt.Sprintf(", \"values %s\"", op)
			}
			return g.int(2) + " " + op + " " + g.int(2)
		},
		4, func() string { return g.logic(3) },
		5, func() string { // more often true
			return fmt.Sprintf("%s || b(%d, true)", g.boolUnary(2), g.call())
		},
	)
	if strings.HasPrefix(cond, "<-") { // a send
		cond = "x == x && " + cond
	}
	switch s := "assert " + cond + message; where {
	case 0: // tt is the name of something else
		p("{\n\t\ttt := %s\n\t\t_ = tt\n\t\t%s\n\t}", g.int(1), s)
	case 1:
		p("func(x int, test interface { Helper(); Fatalf(string, ...any) }) {\n\t\t%s\n\t}(%s, tt)", s, g.int(1))
	default:
		p("%s", s)
	}
}

// logic returns a condition with others inside, with many "!" and parentheses.
func (g *generator) logic(d int) string {
	if d <= 0 {
		return pick[string](g,
			2, func() string { return fmt.Sprintf("s.c.up(%d)", g.call()) },
			2, func() string { return fmt.Sprintf("s.c == %d", g.IntN(4)) },
			3, func() string { return g.int(1) + []string{" == ", " < "}[g.IntN(2)] + g.int(g.IntN(2)) },
			2, func() string { return g.boolUnary(1) },
			2, func() string { return g.in(1) },
			2, func() string {
				saved := len(g.ints)
				is, _ := g.holds(1)
				g.ints = g.ints[:saved]
				return "(" + is + ")"
			},
		)
	}
	list := g.logic(d - 1)
	for range g.IntN(3) {
		list += []string{" && ", " || "}[g.IntN(2)] + g.logic(d-1-g.IntN(2))
	}
	return []string{"", "", "!", "!", "!!"}[g.IntN(5)] + "(" + list + ")"
}

// errdefer writes a call for when the function returns an error, with p.
func (g *generator) errdefer(p func(format string, args ...any)) {
	// call returns one of those that f returns that errdefer can be before: a generic
	// function has no type in the reference.
	call := func(f func() string) string {
		for {
			s := f()
			if !strings.HasPrefix(s, "dg(") && !strings.HasSuffix(s, "?") {
				return s
			}
		}
	}
	receiver := func() string {
		return pick[string](g, 2, "s", 1, func() string { return fmt.Sprintf("ptr(%d)", g.call()) })
	}
	pick[string](g,
		3, func() string { p("errdefer say(%s, %s)", g.int(2), g.int(1)); return "" },
		1, func() string { p("errdefer say(%s, %s)", g.bool(2), g.leaf()); return "" },
		2, func() string {
			p("errdefer %s", call(func() string { return g.chain(2, "do(%)", "add(%)", "do(%, %)") }))
			return ""
		},
		2, func() string { p("errdefer %s.vs(%s, %s)", receiver(), g.leaf(), g.int(1)); return "" },
		1, func() string { p("errdefer %s.vs()", receiver()); return "" },
		2, func() string { p("errdefer %s.ps(%s)", receiver(), g.int(1)); return "" },
		1, func() string { p("errdefer s.p.ps(%s)", g.int(1)); return "" }, // s.p is nil
		1, func() string { p("errdefer (func(x int) { say(x) })(%s)", g.int(1)); return "" },
		1, func() string { p("errdefer (%s).ps(%s)", receiver(), g.int(1)); return "" },
		1, func() string { p("errdefer S.vs(s, xs...)"); return "" },
		4, func() string {
			p("errdefer %s", call(func() string { return pick[string](g, 1, g.defaults(2), 1, g.named(2)) }))
			return ""
		},
		1, func() string { p("errdefer pair(f2(%d, %s)?)", g.call(), g.int(1)); return "" },
		2, func() string { p("errdefer qu(%d, %s)", g.call(), g.query(2)); return "" },
		3, func() string {
			lit := g.funcLit(3, "func() int")
			p("errdefer %s()", lit)
			return ""
		},
		4, func() string {
			// The body of one with neither parameters nor results.
			saved, savedLoop, savedLabel := len(g.ints), g.loop, g.label
			g.failing, g.loop, g.label = failing{}, 0, nil
			var b strings.Builder
			g.depth++
			g.body(&b, 1+g.IntN(2), "\t\t")
			g.depth--
			g.ints, g.failing, g.loop, g.label = g.ints[:saved], failing{try: true}, savedLoop, savedLabel
			p("errdefer func() {\n%s\t\tsay(x, y, q, xs, m, s, d, z)\n\t}()", b.String())
			return ""
		},
		1, func() string {
			p("{\n\t\terr := %s\n\t\t_ = err\n\t\terrdefer say(err, %s)\n\t\terr++\n\t}", g.int(1), g.leaf())
			return ""
		},
	)
}

// use writes a variable whose value is closed at the end of its block, with p.
func (g *generator) use(p func(format string, args ...any)) {
	before, after := "", ""
	if g.IntN(4) == 0 { // a := that does not declare one of its variables
		a, b, f := g.newVar("v"), g.newVar("v"), g.newVar("v")
		before = fmt.Sprintf("%s := %s", a, g.int(1))
		uses := a + ", " + b
		after = fmt.Sprintf("%s, %s := pair(%s, %s); say(", a, b, g.int(1), g.int(1))
		switch g.IntN(5) {
		case 0: // something else has the variable
			before += fmt.Sprintf("; %s := () => %s", f, a)
			uses += ", " + f + "()"
		case 1:
			before += fmt.Sprintf("; %s := &%s", f, a)
			uses += ", *" + f
		case 2: // a new one would be of another type
			before = fmt.Sprintf("var %s uint8 = 1; say(%s)", a, a)
			after = fmt.Sprintf("%s, %s := 255, %s; %s++; say(", a, b, g.int(1), a)
		case 3:
			before = fmt.Sprintf("var %s error; say(%s)", a, a)
			after = fmt.Sprintf("%s, %s := (*E)(nil), %s; say(%s != nil, ", a, b, g.int(1), a)
			uses = b
		}
		after += uses + ")"
	}
	if before != "" {
		p("%s", before)
	}
	v := g.newVar("v")
	n := g.int(2)
	value := pick[string](g,
		2, func() string { return fmt.Sprintf("Uv{%s}", n) },
		1, func() string { return fmt.Sprintf("&Uv{%s}", n) },
		g.ifTry(3), func() string { return fmt.Sprintf("uf(%d, %s)?", g.call(), n) },
		g.ifTry(1), func() string { return fmt.Sprintf("uf(%d, %s)? %s", g.call(), n, g.context(1)) },
		g.ifTry(2), func() string { return fmt.Sprintf("uc(%d, %s)", g.call(), n) },
		g.ifTry(1), func() string { return fmt.Sprintf("Ue{uc(%d, %s), 1}", g.call(), n) },
		g.ifTry(1), func() string {
			return fmt.Sprintf("if %s { uc(%d, %s) } else { uf(%d, %s)? }", g.bool(1), g.call(), n, g.call(), n)
		},
	)
	p("use %s := %s", v, value)
	if g.inner {
		g.using = true
	}
	if after != "" {
		p("%s", after)
	}
	if g.IntN(3) == 0 {
		p("%s.v++", v)
	}
	g.ints = append(g.ints, v+".v")
}

// ifDefer returns n if there can be a deferred call.
func (g *generator) ifDefer(n int) int {
	if g.using {
		return 0
	}
	return n
}

// goCall returns a call for a go (...), and what it returns: an "i" for each int, an "s" for
// a string and an "e" for an error, which is the last one.
func (g *generator) goCall() (call, results string) {
	i := func() string { return g.int(1) }
	receiver := func() string {
		return pick[string](g, 2, "s", 1, func() string { return fmt.Sprintf("ptr(%d)", g.call()) })
	}
	call = pick[string](g,
		2, func() string { results = "e"; return fmt.Sprintf("p0(%s)", i()) },
		4, func() string { results = "ie"; return fmt.Sprintf("p1(%s)", i()) },
		2, func() string { results = "iie"; return fmt.Sprintf("p2(%s, %s)", i(), i()) },
		1, func() string { results = "e"; return fmt.Sprintf("p3(%s)", i()) },
		2, func() string { results = "ie"; return fmt.Sprintf("p4(%s)", i()) },
		g.ifTry(1), func() string { results = "iie"; return fmt.Sprintf("p2(f2(%d, %s)?)", g.call(), i()) },
		1, func() string { results = "i"; return fmt.Sprintf("pv(%s, %s)", i(), i()) },
		1, func() string { results = "i"; return "pv(xs...)" },
		1, func() string { return fmt.Sprintf("pn(%s, %s, %s)", g.leaf(), g.text(1), g.bool(1)) },
		1, func() string { results = "is"; return fmt.Sprintf("pd(%s, %s)", i(), i()) },
		1, func() string { results = "is"; return fmt.Sprintf("pd(b: %s, a: %s)", i(), i()) },
		1, func() string { results = "is"; return fmt.Sprintf("pd(%s, %s, set: %s)", i(), i(), i()) },
		2, func() string { results = "i"; return fmt.Sprintf("%s.pm(%s)", receiver(), i()) },
		2, func() string {
			results = "ie"
			return fmt.Sprintf("%s.pp(%s%s)", receiver(), pick[string](g, 1, "", 1, "x: "), i())
		},
		1, func() string { results = "ie"; return fmt.Sprintf("(*S).pp(&s, %s)", i()) },
		1, func() string { results = "i"; return fmt.Sprintf("(func(a int) int { return a - y })(%s)", i()) },
		1, func() string { results = "i"; return fmt.Sprintf("((a int) int => a + x)(%s)", i()) },
	)
	return call, results
}

// goExpr returns the calls of list at the same time, with or without a "?", and what they
// return.
func (g *generator) goExpr() (code, results string) {
	var calls []string
	for range 2 + g.IntN(3) {
		c, r := g.goCall()
		if g.IntN(6) == 0 {
			c = "(" + c + ")"
		}
		calls = append(calls, c)
		results += r
	}
	if g.IntN(4) == 0 { // one of them changes a variable, which only the operands of the others use
		c := pick[string](g, 1, "func() { q = !q }()", 1, "(() => { q = !q })()", 1, "func(a bool) { q = a }(q && x > y)")
		calls = slices.Insert(calls, g.IntN(len(calls)+1), c)
	}
	code = "go (" + strings.Join(calls, ", ") + ")"
	if strings.Contains(results, "e") && g.try && g.IntN(4) > 0 {
		code, results = code+"?", strings.ReplaceAll(results, "e", "")
		if g.IntN(4) == 0 {
			code += " " + g.context(1)
		}
	}
	return code, results
}

// goCalls writes a statement with calls that run at the same time, with p.
func (g *generator) goCalls(p func(format string, args ...any)) {
	code, results := g.goExpr()
	op, uses := "=", ""
	switch n := g.IntN(8); {
	case n == 0 || results == "":
		p("%s", code)
		return
	case n == 1 && len(results) > 1:
		p("say(%s)", code)
		return
	case n == 2 && g.try && g.value == nil && results == "ie":
		p("if %s { return %s }", g.bool(1), code)
		return
	case n < 6:
		op = ":="
	}
	names := make([]string, len(results))
	for i, r := range results {
		switch {
		case op == "=" && r != 'i' || g.IntN(8) == 0:
			names[i] = "_"
		case op == "=":
			names[i] = g.target(1)
		default:
			names[i] = g.newVar("v")
			uses += ", " + names[i]
			if r == 'i' {
				defer func() { g.ints = append(g.ints, names[i]) }()
			}
		}
	}
	if uses == "" {
		op = "="
	}
	p("%s %s %s", strings.Join(names, ", "), op, code)
	if uses != "" {
		p("say(%s)", uses[2:])
	}
}

// goFor returns a loop that runs its body for all the elements at the same time, with or without a
// "?", and what it returns: an "l" for the values and an "e" for the error. apart tells whether nothing
// else is in its statement, and so its limit can change what others would read.
func (g *generator) goFor(d int, apart bool) (code, results string) {
	changes := 0
	if apart {
		changes = 1
	}
	limit := pick[string](g, 6, "", 1, "(1)", 1, "(2)",
		1, func() string { return fmt.Sprintf("(%s&3 - x&1)", g.int(d)) }, // it is not a constant
		changes, "(func() int { xs = append(xs, y); return 2 }())") // the list has one more then
	i, e := g.newVar("i"), g.newVar("e")
	vars := []string{e}
	list := pick[string](g,
		4, func() string { return fmt.Sprintf("_, %s := range li(%d, %s)", e, g.call(), g.int(d)) },
		2, func() string {
			vars = append(vars, i)
			return fmt.Sprintf("%s, %s := range []int{%s, %s, %s}", i, e, g.int(d), g.int(d), g.int(d))
		},
		2, func() string { vars = append(vars, i); return fmt.Sprintf("%s, %s := range xs", i, e) },
		2, func() string { return fmt.Sprintf("%s := range (%s)&3", e, g.int(d)) },
		1, func() string { vars = nil; return fmt.Sprintf("range len(xs[:%s&3])", g.int(d)) },
		1, func() string {
			vars = append(vars, i)
			return fmt.Sprintf("%s, %s := range map[int]int{%s: %s}", i, e, g.int(d), g.int(d))
		},
		1, func() string { return fmt.Sprintf("%s := range cl(%d, %s)", e, g.call(), g.int(d)) },
		1, func() string { return fmt.Sprintf("%s := range sq(%d, %s)", e, g.call(), g.int(d)) },
		1, func() string { return fmt.Sprintf("%s := range tx(%d, %s)", e, g.call(), g.int(d)) },
	)

	saved, savedTry, savedLoop, savedLabel, savedValue := len(g.ints), g.failing, g.loop, g.label, g.value
	g.loop, g.label, g.value = 0, nil, nil
	g.depth++
	hasValue, fails := g.IntN(3) > 0, g.IntN(2) == 0
	first := "x"
	if len(vars) > 0 {
		first = vars[0]
	}
	some := func() string {
		return pick[string](g, 3, first, 1, func() string { return fmt.Sprintf("t(%d, %s)", g.call(), first) }, 1, "y")
	}
	context := func() string {
		return pick[string](g, 3, "", 1, func() string { return ` $"{` + some() + `}"` }, 1, func() string { return fmt.Sprintf(" wf(%d)", g.call()) })
	}
	var body string
	switch {
	case g.IntN(2) == 0: // an expression, which cannot change variables that are not of the element
		switch {
		case hasValue && fails:
			body = pick[string](g,
				3, func() string { return fmt.Sprintf("f1(%d, %s)", g.call(), some()) },
				1, func() string { return fmt.Sprintf("f1(%d, %s)?%s", g.call(), some(), context()) },
				1, func() string { return fmt.Sprintf("f1(%d, f1(%d, %s)?)", g.call(), g.call(), some()) },
				1, func() string { return fmt.Sprintf("m[%s&3] ?? Ee.Mi(\"a\", %s)?%s", some(), some(), context()) },
				1, func() string { return fmt.Sprintf("sum(f2(%d, %s)?%s)", g.call(), some(), context()) },
				1, func() string { return fmt.Sprintf("ptr(%d).pp(%s)", g.call(), some()) },
				1, func() string {
					return fmt.Sprintf("return if %s > 1 { %s } else { f1(%d, %s)? }", some(), some(), g.call(), some())
				},
				1, func() string {
					return fmt.Sprintf("match %s { 0 => f1(%d, 3)?, 1 | 2 => { say(3); return %s }, _ => %s }", some(), g.call(), some(), some())
				},
			)
		case hasValue:
			body = pick[string](g,
				2, some,
				1, func() string { return some() + " * " + some() },
				1, func() string { return fmt.Sprintf(`len($"{%s}{%s:03d}")`, some(), some()) },
				1, func() string { return fmt.Sprintf("m[%s&3] ?? %s", some(), some()) },
				1, func() string { return fmt.Sprintf("return if %s > 1 { %s } else { %s }", some(), some(), some()) },
				1, func() string {
					return fmt.Sprintf("match %s { 0 => %s, 1 | 2 => { say(3); return %s }, _ => %s }", some(), some(), some(), some())
				},
				1, func() string { return fmt.Sprintf("sum(go for _, z := range xs { z + %s }...)", some()) },
			)
		case fails:
			body = pick[string](g,
				2, func() string { return fmt.Sprintf("f0(%d, %s)", g.call(), some()) },
				1, func() string { return fmt.Sprintf("f0(%d, %s)?%s", g.call(), some(), context()) },
				1, func() string { return fmt.Sprintf("say(f1(%d, %s)?)", g.call(), some()) },
				1, func() string { return fmt.Sprintf("Ee.Mi(\"a\", %s)?%s", some(), context()) },
				1, func() string {
					return fmt.Sprintf("return if %s > 1 { nil } else { f0(%d, %s) }", some(), g.call(), some())
				},
				1, func() string { return fmt.Sprintf("go for range 2 { f0(%d, %s) }", g.call(), some()) },
			)
		default:
			body = pick[string](g,
				2, func() string { return fmt.Sprintf("say(%s, %s)", some(), some()) },
				1, func() string { return fmt.Sprintf("go(2) for range 2 { say(%s) }", some()) },
				1, func() string { return fmt.Sprintf("d?.do(%s)", some()) },
			)
		}
	default:
		g.ints = append(g.ints, vars...)
		g.failing = failing{try: fails && hasValue}
		var b strings.Builder
		p := func(format string, args ...any) { fmt.Fprintf(&b, "\t\t"+format+"\n", args...) }
		p("x, y, q, xs, m, s, d, z := x, y, q, []int{x, y, 3, 4}, map[int]int{1: y}, s, d, z.copy()")
		if fails {
			p("f0(%d, %s)?%s", g.call(), g.int(1), context())
		}
		if len(vars) > 0 && g.IntN(4) == 0 {
			p("%s++", vars[g.IntN(len(vars))])
		}
		value := func() string { return g.int(1) }
		// end writes how the element ends.
		end := func() {
			switch {
			case hasValue && fails:
				p("%s", pick[string](g,
					2, func() string { return "return " + value() },
					1, func() string { return "return " + value() + ", " + g.error(1) },
					1, func() string { return fmt.Sprintf("return f1(%d, %s)", g.call(), value()) },
					1, func() string { return fmt.Sprintf("return error(ew(%d))", g.call()) },
				))
			case hasValue:
				p("return %s", value())
			case fails:
				p("%s", pick[string](g, 2, "return", 1, "return nil", 2, "continue", 1, func() string { return fmt.Sprintf("return f0(%d, %s)", g.call(), value()) }))
			default:
				p("%s", []string{"return", "continue"}[g.IntN(2)])
			}
		}
		for range g.IntN(3) {
			g.body(&b, 1, "\t\t")
			if g.IntN(2) == 0 {
				p("if %s {", g.bool(1))
				end()
				p("}")
			}
			if g.IntN(4) == 0 {
				p("for range 2 {")
				outer, ints := g.failing, len(g.ints)
				g.failing = failing{try: fails}
				g.use(p)
				g.failing = outer
				p("if %s {", g.bool(1))
				if g.IntN(2) == 0 {
					p("continue")
				} else {
					end()
				}
				p("}")
				p("}")
				g.ints = g.ints[:ints]
			}
		}
		p("say(x, y, q, xs, m, s, d, z)")
		if hasValue {
			p("return %s", value()) // so that there is one
		} else if g.IntN(2) == 0 {
			end()
		}
		body = "\n" + b.String() + "\t"
	}
	g.depth--
	g.ints, g.failing, g.loop, g.label, g.value = g.ints[:saved], savedTry, savedLoop, savedLabel, savedValue

	for _, v := range []string{i, e} { // it has to use those that it declares
		if !regexp.MustCompile(`\b` + v + `\b`).MatchString(body) {
			list = strings.Replace(strings.Replace(list, v+", ", "_, ", 1), v+" :=", "_ :=", 1)
			list = strings.TrimPrefix(strings.TrimPrefix(list, "_, _ := "), "_ := ")
		}
	}
	code = fmt.Sprintf("go%s for %s { %s }", limit, list, body)
	if hasValue {
		results = "l"
	}
	if fails {
		if g.try && g.IntN(4) > 0 {
			code += "?"
			if g.IntN(4) == 0 {
				code += " " + g.context(1)
			}
		} else {
			results += "e"
		}
	}
	return code, results
}

// goForStmt writes a statement with a loop that runs its body for all the elements at the same time,
// with p.
func (g *generator) goForStmt(p func(format string, args ...any)) {
	code, results := g.goFor(1, true)
	v, w := g.newVar("v"), g.newVar("v")
	switch results {
	case "":
		p("%s", code)
	case "l":
		switch g.IntN(4) {
		case 0:
			p("_ = %s", code)
		case 1:
			p("say(%s)", code)
		default:
			p("%s := %s", v, code)
			p("say(%s)", v)
		}
	case "e":
		switch {
		case g.IntN(4) == 0 && g.try && g.value == nil:
			p("if %s { return 1, %s }", g.bool(1), code)
		case g.IntN(4) == 0:
			p("say(%s)", code)
		default:
			p("if %s := %s; %s != nil { say(%s) }", v, code, v, v)
		}
	case "le":
		switch g.IntN(4) {
		case 0:
			p("_, %s := %s", w, code)
			p("say(%s)", w)
		case 1:
			p("say(%s)", code)
		default:
			p("%s, %s := %s", v, w, code)
			p("say(%s, %s)", v, w)
		}
	}
}

// body writes n statements at the beginning of the body of a function.
func (g *generator) body(b *strings.Builder, n int, indent string) {
	saved, savedUsing := g.inner, g.using
	g.inner, g.using = false, false
	g.block(b, n, indent)
	g.inner, g.using = saved, savedUsing
}

// block writes n statements.
func (g *generator) block(b *strings.Builder, n int, indent string) {
	ints, bools := len(g.ints), len(g.bools)
	defer func(using bool) { g.using = using }(g.using)
	for range n {
		g.stmt(b, indent)
	}
	if ints > 3 || indent != "\t" { // the return statement can use the rest
		g.ints = g.ints[:ints]
	}
	g.bools = g.bools[:bools]
}

func (g *generator) stmt(b *strings.Builder, indent string) {
	p := func(format string, args ...any) { fmt.Fprintf(b, indent+format+"\n", args...) }
	nested := func() {
		saved := g.inner
		g.inner = true
		g.depth++
		g.block(b, 1+g.IntN(2)+g.IntN(2), indent+"\t")
		g.depth--
		g.inner = saved
	}
	simple := []any{
		4, func() string { p("%s = %s", g.target(2), g.int(3)); return "" },
		2, func() string {
			p("%s %s= %s", g.lvalue(1), []string{"+", "-", "<<"}[g.IntN(3)], "(7&"+g.int(2)+")")
			return ""
		},
		2, func() string { p("%s += %s", g.lvalue(1), g.ifExpr(2, g.int)); return "" },
		2, func() string { p("%s = %s", g.target(1), g.matchExpr(2, g.int)); return "" },
		2, func() string { p("%s, %s = %s, %s", g.target(1), g.target(1), g.int(2), g.int(2)); return "" },
		1, func() string { p("x, y = pair(%s, %s)", g.int(2), g.int(2)); return "" },
		1, func() string { p("%s++", g.lvalue(2)); return "" },
		1, func() string { p("q = %s", g.bool(3)); return "" },
		4, func() string { p("%s", g.give(2)); return "" },
		3, func() string {
			v := g.newVar("v")
			p("%s := %s", v, pick[string](g, 1, func() string { return g.int(3) }, 2, func() string { return g.ifExpr(3, g.int) }, 2, func() string { return g.matchExpr(3, g.int) }))
			p("_ = %s", v)
			g.ints = append(g.ints, v)
			return ""
		},
		1, func() string {
			v, w := g.newVar("v"), g.newVar("v")
			p("var %s, %s int = %s, %s", v, w, g.int(2), g.ifExpr(2, g.int))
			p("_, _ = %s, %s", v, w)
			g.ints = append(g.ints, v, w)
			return ""
		},
		1, func() string { p("say(%s, %s, %s)", g.int(2), g.ifExpr(2, g.int), g.error(2)); return "" },
		2, func() string { p("say(%s, %s)", g.text(3), g.int(1)); return "" },
		5, func() string { g.goCalls(p); return "" },
		5, func() string { g.goForStmt(p); return "" },
		g.ifDefer(1), func() string { p("defer say(%s, %s)", g.int(2), g.int(1)); return "" },
		g.ifDefer(1), func() string { p("defer qu(%d, %s)", g.call(), g.query(2)); return "" },
		6, func() string { g.use(p); return "" },
		1, func() string { p("c(%d, %s) <- %s", g.call(), g.int(1), g.ifExpr(2, g.int)); return "" },
		g.ifTry(2), func() string { p("f%d(%d, %s)?", g.IntN(3), g.call(), g.int(2)); return "" },
		g.ifTry(2), func() string { p("f%d(%d, %s)? %s", g.IntN(3), g.call(), g.int(2), g.context(2)); return "" },
		g.ifTry(2), func() string { p("fe%d(%d, %s)?", g.IntN(3), g.call(), g.int(2)); return "" },
		g.ifTry(2), func() string { p("fe%d(%d, %s)? %s", g.IntN(3), g.call(), g.int(2), g.context(2)); return "" },
		g.ifTry(1), func() string { p("%s, %s = fe2(%d, %s)?", g.target(1), g.target(1), g.call(), g.int(2)); return "" },
		g.ifTry(1), func() string {
			v := g.newVar("v")
			p("x, %s := fe2(%d, x)?%s", v, g.call(), pick[string](g, 1, "", 1, " fmt.Sprint(x)"))
			p("_, _ = x, %s", v)
			g.ints = append(g.ints, v)
			return ""
		},
		g.ifTry(2), func() string {
			v, w := g.newVar("v"), g.newVar("v")
			p("%s, %s := f2(%d, %s)? %s", v, w, g.call(), g.int(2), g.context(1))
			p("_, _ = %s, %s", v, w)
			g.ints = append(g.ints, v, w)
			return ""
		},
		g.ifTry(3), func() string { // an error that is a value
			context := func() string {
				if g.IntN(2) == 0 {
					return ""
				}
				return " " + g.context(1)
			}
			if g.IntN(2) == 0 {
				id := g.call()
				p("%s?%s", pick[string](g,
					2, func() string { return fmt.Sprintf("(<-ec(%d, %s))", id, g.int(1)) },
					1, func() string { return fmt.Sprintf("ef(%d, %s).err", id, g.int(1)) },
					1, func() string { return fmt.Sprintf("[]error{f0(%d, %s)}[0]", id, g.int(1)) },
					1, func() string { return fmt.Sprintf("(if %s { f0(%d, %s) } else { nil })", g.bool(1), id, g.int(1)) },
					1, func() string { return fmt.Sprintf("(f0(%d, %s) ?? nil)", id, g.int(1)) },
				), context())
				return ""
			}
			v := g.newVar("w")
			p("%s := f0(%d, %s)", v, g.call(), g.int(1))
			switch g.IntN(4) {
			case 0: // the context can change it
				g.try = false // the function returns a string
				text := g.string(1)
				g.try = true
				p("%s? func() string { %s = nil; return %s }()", v, v, text)
			case 1:
				p("%s? e => func(x error) error { %s = &E{%d}; return fmt.Errorf(\"%%v %%w\", x, e) }(%s)", v, v, g.call(), v)
			default:
				p("%s?%s", v, context())
			}
			return ""
		},
		g.ifEnum(3), func() string { p("fe%d(%d, %s)?", g.IntN(4), g.call(), g.int(2)); return "" },
		g.ifEnum(3), func() string {
			p("f%s%d(%d, %s)? %s", pick[string](g, 1, "", 1, "e"), g.IntN(3), g.call(), g.int(2), g.enumContext(2))
			return ""
		},
		g.ifEnum(2), func() string { // in the same block, there are variables for both types of errors
			v, w := g.newVar("v"), g.newVar("v")
			p("%s := fe1(%d, %s)?", v, g.call(), g.int(1))
			p("%s := f1(%d, %s)? %s", w, g.call(), g.int(1), g.enumContext(1))
			p("_, _ = %s, %s", v, w)
			g.ints = append(g.ints, v, w)
			return ""
		},
		g.ifEnum(2), func() string {
			v := g.newVar("v")
			p("x, %s := fe2(%d, x)?", v, g.call())
			p("_, _ = x, %s", v)
			g.ints = append(g.ints, v)
			return ""
		},
		g.ifEnum(2), func() string { // values, which can be nil
			v := g.newVar("w")
			if g.IntN(2) == 0 {
				p("%s := f0(%d, %s)", v, g.call(), g.int(1))
				p("%s? %s", v, g.enumContext(1))
				return ""
			}
			p("%s := ee(%d, %s)", v, g.call(), g.int(1))
			p("%s?%s", pick[string](g, 3, v, 1, "Ee("+v+")", 1, func() string { return fmt.Sprintf("[]Ee{%s}[0]", v) }), pick[string](g, 1, "", 1, func() string { return " " + g.enumContext(1) }))
			return ""
		},
		g.ifEnum(1), func() string {
			p("go for v := range 3 { %s(%d, v) }? %s", pick[string](g, 1, "f0", 1, "fe0"), g.call(), g.enumContext(1))
			return ""
		},
		g.ifEnum(1), func() string { p("go (p3(%s), p4(%s))?", g.int(1), g.int(1)); return "" },
		g.ifTry(1), func() string { // a value of the enum, which can be nil
			v := g.newVar("w")
			p("%s := ee(%d, %s)", v, g.call(), g.int(1))
			p("%s?%s", pick[string](g, 3, v, 1, "Ee("+v+")", 1, func() string { return fmt.Sprintf("[]Ee{%s}[0]", v) }), pick[string](g, 1, "", 1, func() string { return " " + g.context(1) }))
			return ""
		},
		g.ifTry(1) + g.ifEnum(1), func() string { p("if %s { %s }", g.bool(1), g.raise(1)); return "" },
		g.ifTry(1), func() string { p("for f1(%d, %s)? > 6 { %s }", g.call(), g.int(1), g.raise(1)); return "" },
		g.ifTry(3) + g.ifEnum(3), func() string { // the function can return before the variable is used
			v := g.newVar("v")
			p("%s := %s ?? %s", v, g.missingInt(1), g.raise(1))
			p("_ = %s", v)
			g.ints = append(g.ints, v)
			return ""
		},
		g.ifTry(1), func() string {
			v := g.newVar("w")
			format := pick[string](g, 2, "%s := %s ?? %s", 1, "%s := (%s ?? %s)")
			p(format, v, pick[string](g, 1, func() string { return g.node(1) }, 1, func() string { return fmt.Sprintf("optErr(%d, %s)", g.call(), g.int(1)) }), g.raise(1))
			p("say(%s != nil)", v)
			return ""
		},
		g.ifTry(1), func() string { p("%s, %s = f2(%d, %s)?", g.target(1), g.target(1), g.call(), g.int(2)); return "" },
		g.ifTry(1), func() string { p("%s = f1(%d, %s)?", g.target(1), g.call(), g.int(2)); return "" },
		g.ifTry(1), func() string {
			v := g.newVar("v")
			p("x, %s := f2(%d, x)? fmt.Sprint(x)", v, g.call())
			p("_, _ = x, %s", v)
			g.ints = append(g.ints, v)
			return ""
		},
	}
	simple = append(simple,
		2, func() string { p("%s", g.chain(2, "do(%)", "do(%, %)", "two(%)")); return "" },
		g.ifDefer(1), func() string { p("defer %s", g.chain(2, "do(%)", "add(%)")); return "" },
		1, func() string { p("%s, %s = %s", g.target(1), g.target(1), g.chain(2, "two(%)")); return "" },
		1, func() string { p("d = %s ?? %s", g.node(2), g.node(1)); return "" },
		4, func() string { p("%s", g.coalesceAssign(2)); return "" },
		1, func() string { p("d = %s", g.chain(1, "next", "self(%)")); return "" },
		1, func() string { p("say(%s, %s, %s)", g.chain(2, "next"), g.chain(2, "ok"), g.int(1)); return "" },
		3, func() string {
			v := g.newVar("v")
			p("%s := %s", v, pick[string](g, 1, func() string { return g.chain(2, "v", "add(%)") }, 1, func() string { return g.missing(2) + " ?? " + g.int(2) }))
			p("_ = %s", v)
			g.ints = append(g.ints, v)
			return ""
		},
		g.ifTry(1), func() string {
			p("%s", g.chain(2, fmt.Sprintf("try(%d, %%)?", g.call()), fmt.Sprintf("fail(%d, %%)?", g.call())))
			return ""
		},
		g.ifTry(1), func() string { p("%s%s", g.chain(2, fmt.Sprintf("fail(%d, %%)? ", g.call())), g.context(1)); return "" },
	)
	if g.try && g.value == nil {
		simple = append(simple,
			1, func() string { p("if %s { return %s, nil }", g.bool(1), g.chain(2, "v", "add(%)")); return "" },
			1, func() string {
				p("if %s { return %s ?? %s, %s }", g.bool(1), g.missing(2), g.int(1), g.error(0))
				return ""
			},
		)
	}
	if g.enum && g.value == nil {
		simple = append(simple, 2, func() string { p("if %s { return %s, %s }", g.bool(1), g.int(1), g.enumError(1)); return "" })
	}
	if g.try && g.value == nil && !g.using {
		simple = append(simple, 5, func() string { g.errdefer(p); return "" })
	}
	simple = append(simple, 4, func() string { g.assert(p); return "" })
	if g.loop > 0 {
		simple = append(simple, 1, func() string {
			word := []string{"break", "continue"}[g.IntN(2)]
			if g.try && g.value == nil && g.IntN(4) == 0 {
				word = fmt.Sprintf("return %s, nil", g.int(1))
			}
			if len(g.label) > 0 && g.IntN(2) == 0 && !strings.HasPrefix(word, "return") {
				word += " " + g.label[g.IntN(len(g.label))]
			}
			p("if %s { %s }", g.bool(2), word)
			return ""
		})
	}
	if g.value != nil {
		simple = append(simple, 3, func() string { p("if %s { return %s }", g.bool(2), g.value()); return "" })
	}
	if g.depth > 2 {
		pick[string](g, simple...)
		return
	}
	// loop writes a loop, sometimes with a label.
	loop := func(head string, tail string) {
		label := ""
		if g.IntN(3) == 0 {
			label = g.newVar("L")
			p("%s:", label)
			g.label = append(g.label, label)
		}
		p("for %s {", head)
		g.loop++
		first := g.IntN(2) == 0
		if label != "" && first {
			p("\tif %s { continue %s }", g.bool(1), label)
		}
		nested()
		if label != "" && !first {
			p("\tif %s { continue %s }", g.bool(1), label)
		}
		g.loop--
		if label != "" {
			g.label = g.label[:len(g.label)-1]
		}
		p("%s}", tail)
	}
	pick[string](g, append(simple,
		5, func() string { p("%s", g.matchExpr(2, nil)); return "" },
		4, func() string {
			saved := len(g.ints)
			holds := func(d int) func() string {
				return func() string {
					is, vars := g.holds(d)
					if len(vars) > 0 && g.IntN(2) == 0 {
						is += " {\n" + indent + "\tsay(" + strings.Join(vars, ", ") + ")"
					} else {
						is += " {"
					}
					return is
				}
			}
			p("if %s", pick[string](g, 2, func() string { return g.bool(3) + " {" }, 1, func() string {
				return "x := " + g.int(2) + "; x != 100 && " + g.boolUnary(3) + " {"
			}, 2, holds(2), 1, func() string { return "x := " + g.int(2) + "; x != 100 && " + holds(2)() }))
			nested()
			g.ints = g.ints[:saved]
			for range g.IntN(3) {
				p("} else if %s", pick[string](g, 2, func() string { return g.bool(2) + " {" }, 1, holds(2)))
				nested()
				g.ints = g.ints[:saved]
			}
			if g.IntN(2) == 0 {
				p("} else {")
				nested()
			}
			p("}")
			return ""
		},
		2, func() string {
			i := g.newVar("i")
			saved := len(g.ints)
			g.ints = append(g.ints, i)
			loop(fmt.Sprintf("%s := 0; %s < 3 && %s; %s += %s", i, i, pick[string](g, 3, func() string { return g.boolUnary(2) }, 1, func() string {
				is, _ := g.holds(2)
				return is
			}), i, pick[string](g, 1, "1", 1, "(if p { 1 } else { 2 })")), "")
			g.ints = g.ints[:saved]
			return ""
		},
		1, func() string {
			i, x := g.newVar("i"), g.int(2)
			saved := len(g.ints)
			g.ints = append(g.ints, i)
			loop(fmt.Sprintf("%s := range (%s)&3", i, x), "\t_ = "+i+"\n"+indent)
			g.ints = g.ints[:saved]
			return ""
		},
		1, func() string { loop(fmt.Sprintf("xs[%s&3] = range 3", g.int(2)), ""); return "" },
		1, func() string { loop(fmt.Sprintf("%s.A = range 3", g.patch(2)), ""); return "" },
		1, func() string {
			loop(fmt.Sprintf("%s, %s = range li(%d, %s)", g.target(1), g.target(1), g.call(), g.int(1)), "")
			return ""
		},
		1, func() string {
			p("if %s; %s {", g.give(2), g.bool(2))
			nested()
			p("}")
			return ""
		},
		1, func() string {
			i := g.newVar("i")
			p("%s := 0", i)
			loop(fmt.Sprintf("%s; %s < 3 && %s; %s", pick[string](g, 1, "", 1, func() string { return g.give(1) }), i, g.boolUnary(1), g.give(2)), "\t"+i+"++\n"+indent)
			return ""
		},
		1, func() string {
			p("if %s; %s {", g.coalesceAssign(2), g.bool(2))
			nested()
			p("}")
			return ""
		},
		1, func() string {
			i := g.newVar("i")
			p("%s := 0", i)
			loop(fmt.Sprintf("%s; %s < 3 && %s; %s", pick[string](g, 1, "", 1, func() string { return g.coalesceAssign(1) }), i, g.boolUnary(1), g.coalesceAssign(2)), "\t"+i+"++\n"+indent)
			return ""
		},
		1, func() string { loop(fmt.Sprintf("_, m[%s] = range xs", g.int(2)), ""); return "" },
		3, func() string {
			tag := pick[string](g, 2, func() string { return g.int(2) }, 1, "")
			expr := func() string {
				if tag == "" {
					return g.bool(2)
				}
				return g.int(2) + " | x&0" // not a constant: they cannot be there twice
			}
			label := ""
			if g.IntN(4) == 0 {
				label = g.newVar("L")
				p("%s:", label)
			}
			if tag != "" && g.IntN(3) == 0 {
				p("switch x := %s; x * %s {", g.int(1), tag)
			} else {
				p("switch %s {", tag)
			}
			n, def := 1+g.IntN(3), g.IntN(4)
			for i := range n {
				if i == def {
					p("default:")
				} else {
					list := []string{"b(0, p)"}
					if tag != "" {
						list[0] = "t(0, 4)"
					}
					for range g.IntN(3) {
						list = append(list, "("+expr()+" )")
					}
					p("case %s:", strings.Join(list, ", "))
				}
				nested()
				if label != "" && i == 0 {
					p("\tfor range 2 { if %s { break %s } }", g.bool(1), label)
				}
				if i < n-1 && g.IntN(4) == 0 {
					p("\tfallthrough")
				}
			}
			p("}")
			return ""
		},
		1, func() string {
			p("switch v := any(%s).(type) {", g.int(2))
			p("case int:\n%s\tx = v", indent)
			p("}")
			return ""
		},
		1, func() string {
			// Only one case is ready.
			p("select {")
			p("case (chan int)(nil) <- %s:", g.int(2))
			p("case %s = <-c(%d, %s):", g.target(2), g.call(), g.int(2))
			nested()
			p("case <-(chan int)(nil):")
			p("}")
			return ""
		},
		1, func() string {
			l, i := g.newVar("G"), g.newVar("i")
			p("%s := 0", i)
			p("%s:", l)
			p("%s = %s", g.target(1), g.ifExpr(2, g.int))
			p("if %s++; %s < 3 && %s { goto %s }", i, i, g.boolUnary(1), l)
			return ""
		},
	)...)
}

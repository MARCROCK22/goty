package transpile_test

import (
	"fmt"
	"go/token"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestNestedPatterns matches random values with random patterns, and compares
// the arm that each one gets to, and the variables there, with what matchArms
// says. It also checks what the type checker says of the values without an arm.
func TestNestedPatterns(t *testing.T) {
	g := &patterns{rand.New(rand.NewPCG(*seed, 0))}
	values := g.values()
	var src, main strings.Builder
	src.WriteString(nestedPrelude)
	src.WriteString("var Funcs = []func(T, int) string{")
	const funcs = 250
	for i := range funcs {
		fmt.Fprintf(&src, "F%d, ", i)
	}
	src.WriteString("}\n\n")

	for i := range funcs {
		on := subjects[i%len(subjects)]
		arms := g.arms(on)
		missing := missingPatterns(t, on, arms)
		for len(missing) >= 100 { // there are more, which the type checker does not say
			arms = g.arms(on)
			missing = missingPatterns(t, on, arms)
		}
		before := arms
		for _, p := range missing {
			for more := range 3 {
				if got := matchArms(before, p.fresh(more), -1); got != "panic" {
					t.Errorf("%s is missing, and it gets to %s:\n%s", p, got, armsString(before, nil))
				}
			}
			arms = append(arms, testArm{patterns: []*pattern{p}, guard: -1})
		}
		if missing := missingPatterns(t, on, arms); missing != nil {
			t.Errorf("with the missing arms, others are missing, %s:\n%s", missing, armsString(arms, nil))
		}
		for _, v := range values {
			if v := on.value(v); !v.isInvalid() && matchArms(arms, v, -1) == "panic" {
				t.Errorf("no value is missing, and nothing matches %s:\n%s", v, armsString(arms, nil))
			}
		}
		all := &pattern{name: "_"}
		if g.IntN(3) == 0 && !slices.ContainsFunc(arms, func(a testArm) bool {
			return a.guard < 0 && slices.ContainsFunc(a.patterns, func(p *pattern) bool { return p.covers(all) })
		}) {
			arms = append(arms, testArm{patterns: []*pattern{all}, guard: -1})
		}
		x := on.code
		fmt.Fprintf(&src, "func F%d(v T, mask int) string {\n", i)
		if g.IntN(2) == 0 && !strings.HasPrefix(x, "(") { // the value is a name
			fmt.Fprintf(&src, "\tx := %s\n", x)
			x = "x"
		}
		fmt.Fprintf(&src, "\treturn match %s {\n%s\t}\n}\n\n", x, armsString(arms, g.Rand))
		main.WriteString("\t{")
		for n, v := range values {
			fmt.Fprintf(&main, "%q, ", matchArms(arms, on.value(v), n))
		}
		main.WriteString("},\n")
	}
	if t.Failed() {
		return
	}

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
	src.WriteString("var Values = []T{\n")
	for _, v := range values {
		src.WriteString("\t" + v.value() + ",\n")
	}
	src.WriteString("}\n")
	write("main.go", strings.Replace(nestedMain, "WANT", main.String(), 1))
	for name, mode := range map[string]transpile.Mode{"plain": transpile.Plain, "build": transpile.Build, "reference": transpile.Reference} {
		res, _, err := translate("/src/p.gty", []byte(src.String()), mode)
		if err != nil {
			t.Fatalf("%s translation: %v\n%s", name, err, numbered(src.String()))
		}
		write(name+"/p.go", string(res.Go))
		write(name+"/catch.go", semanticsCatch)
		write(name+"/show.go", nestedShow)
	}
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("%v\n%s\n%s", err, out, numbered(src.String()))
	}
}

const nestedPrelude = `package p

import "fmt"

// fatalf is given a value by the file that runs the functions.
var fatalf func(format string, args []any)

enum C { R, G, B }

enum T { Leaf(n int), Node(l, r T), Col(c C, t T), On(b bool), Zero, List(ts []T), Rec(p P), Arr(a [2]bool) }

type Q struct {
	N int
	L []bool
}

type P struct {
	A bool
	Q
	B T
}

func listOf(v T) []T { return match v { T.List(ts) => ts, _ => nil } }

func recOf(v T) P { return match v { T.Rec(p) => p, _ => P{B: T.Zero} } }

// Show writes a value as the test does. A file in Go gives it a value.
var Show func(x any) string

func show(arm int, vars ...any) string {
	s := fmt.Sprint(arm)
	for _, v := range vars {
		s += " " + Show(v)
	}
	return s
}

func guard(mask, n int) bool { return mask & (1 << n) != 0 }

`

const nestedShow = `package p

import "fmt"

func init() {
	Show = func(x any) string {
		switch x := x.(type) {
		case TLeaf:
			return fmt.Sprintf("Leaf(%d)", x.N)
		case TNode:
			return fmt.Sprintf("Node(%s, %s)", Show(x.L), Show(x.R))
		case TCol:
			return fmt.Sprintf("Col(%d, %s)", x.C, Show(x.T))
		case TOn:
			return fmt.Sprintf("On(%t)", x.B)
		case TZero:
			return "Zero"
		case TList:
			return "List(" + Show(x.Ts) + ")"
		case TRec:
			return "Rec(" + Show(x.P) + ")"
		case TArr:
			return "Arr(" + Show(x.A[:]) + ")"
		case []T:
			s := "["
			for i, t := range x {
				if i > 0 {
					s += ", "
				}
				s += Show(t)
			}
			return s + "]"
		case []bool:
			s := "["
			for i, b := range x {
				if i > 0 {
					s += ", "
				}
				s += Show(b)
			}
			return s + "]"
		case [2]bool:
			return Show(x[:])
		case Q:
			return fmt.Sprintf("%d, %s", x.N, Show(x.L))
		case P:
			return fmt.Sprintf("P(%t, %s, %s)", x.A, Show(x.Q), Show(x.B))
		case nil:
			return "nil"
		case C:
			return fmt.Sprintf("%d", x)
		}
		return fmt.Sprint(x)
	}
}
`

const nestedMain = `package main

import (
	"fmt"
	"os"

	build "m/build"
	plain "m/plain"
	reference "m/reference"
)

var want = [][]string{
WANT}

func run(f func() string) (s string) {
	defer func() {
		if recover() != nil {
			s = "panic"
		}
	}()
	return f()
}

func main() {
	failed := 0
	for i, results := range want {
		for n, want := range results {
			for name, got := range map[string]string{
				"plain":     run(func() string { return plain.Funcs[i](plain.Values[n], n) }),
				"build":     run(func() string { return build.Funcs[i](build.Values[n], n) }),
				"reference": run(func() string { return reference.Funcs[i](reference.Values[n], n) }),
			} {
				if got != want && failed < 10 {
					fmt.Printf("F%d(%s), %s translation: got %s, want %s\n", i, plain.Show(plain.Values[n]), name, got, want)
					failed++
				}
			}
		}
	}
	if failed > 0 {
		os.Exit(1)
	}
}
`

// A subject is what a function of the test matches, which it gets from a T.
type subject struct {
	typ   string
	code  string
	value func(v *pattern) *pattern
}

var subjects = []subject{
	{"T", "v", func(v *pattern) *pattern { return v }},
	{"[]T", "listOf(v)", listOf},
	{"P", "recOf(v)", recOf},
	{"tuple", "(listOf(v), recOf(v))", func(v *pattern) *pattern { return &pattern{name: "tuple", data: []*pattern{listOf(v), recOf(v)}} }},
}

func listOf(v *pattern) *pattern {
	if v.name == "List" {
		return v.data[0]
	}
	return &pattern{name: "[]"}
}

func recOf(v *pattern) *pattern {
	if v.name == "Rec" {
		return v.data[0]
	}
	return &pattern{name: "P", data: []*pattern{{name: "false"}, {name: "0"}, {name: "[]"}, {name: "Zero"}}}
}

// A pattern of the test, or a value, which is one without variables.
type pattern struct {
	name  string // of a variant; or a constant, a variable, "[]", "P" or "tuple"
	isVar bool
	data  []*pattern // also the elements of a slice, but for the "...", and the fields of a P
	rest  *pattern   // the variable for the "...", or _; or nil if there is none
	at    int        // how many elements are before it
	array bool       // it is the pattern of an array, not that of a slice
	inQ   bool       // the promoted fields of a P are in a pattern for the Q
}

var fieldsOfP = []string{"A", "N", "L", "B"}

// A testArm is an arm whose value is its number and the variables of its
// pattern.
type testArm struct {
	patterns []*pattern
	guard    int // the bit that it needs, or -1 if there is none
}

func (p *pattern) String() string {
	var data []string
	for _, d := range p.data {
		data = append(data, d.String())
	}
	if p.name == "[]" {
		if p.rest != nil {
			data = slices.Insert(data, p.at, "..."+p.rest.name)
		}
		return "[" + strings.Join(data, ", ") + "]"
	}
	if p.data == nil {
		return p.name
	}
	return p.name + "(" + strings.Join(data, ", ") + ")"
}

// code returns the pattern as goty code.
func (p *pattern) code() string {
	var data []string
	for _, d := range p.data {
		data = append(data, d.code())
	}
	switch p.name {
	case "tuple":
		return "(" + strings.Join(data, ", ") + ")"
	case "[]":
		if p.rest != nil {
			rest := "..."
			if p.rest.isVar {
				rest += p.rest.name
			}
			data = slices.Insert(data, p.at, rest)
		}
		return "[" + strings.Join(data, ", ") + "]"
	case "P":
		var fields, inQ []string
		for i, d := range data {
			if f := fieldsOfP[i] + ": " + d; d == "_" {
			} else if p.inQ && (i == 1 || i == 2) {
				inQ = append(inQ, f)
			} else {
				fields = append(fields, f)
			}
		}
		if inQ != nil {
			fields = append(fields, "Q: Q{"+strings.Join(inQ, ", ")+"}")
		}
		return "P{" + strings.Join(fields, ", ") + "}"
	case "Leaf", "Node", "On", "Zero", "Col", "List", "Rec", "Arr":
		if data == nil {
			return "T." + p.name
		}
		return "T." + p.name + "(" + strings.Join(data, ", ") + ")"
	case "R", "G", "B":
		return "C." + p.name
	}
	return p.name
}

// value returns the code for the value p.
func (p *pattern) value() string {
	var data []string
	for _, d := range p.data {
		data = append(data, d.value())
	}
	list := strings.Join(data, ", ")
	switch p.name {
	case "P":
		return fmt.Sprintf("P{%s, Q{%s, []bool{%s}}, %s}", data[0], data[1], strings.Trim(data[2], "{}"), data[3])
	case "[]":
		return "{" + list + "}"
	case "List":
		return "T.List([]T" + data[0] + ")"
	case "Arr":
		return "T.Arr([2]bool" + data[0] + ")"
	}
	if data == nil {
		return p.code()
	}
	return "T." + p.name + "(" + list + ")"
}

// isInvalid reports whether the value has something that no variant is.
func (p *pattern) isInvalid() bool {
	return p.name == "nil" || p.name == "7" || slices.ContainsFunc(p.data, (*pattern).isInvalid)
}

// fresh returns a value that p has. What can be anything there is something that
// no other pattern has, and each "..." is as many elements as more says.
func (p *pattern) fresh(more int) *pattern {
	if p.name == "_" {
		return &pattern{name: "fresh"}
	}
	v := &pattern{name: p.name}
	for _, d := range p.data {
		v.data = append(v.data, d.fresh(more))
	}
	if p.rest != nil {
		v.data = slices.Insert(v.data, p.at, slices.Repeat([]*pattern{{name: "fresh"}}, more)...)
	}
	return v
}

// elements returns the patterns in p, one of a slice, for the elements of one with n, and
// whether p can have that many.
func (p *pattern) elements(n int) ([]*pattern, bool) {
	more := n - len(p.data)
	if more < 0 || more > 0 && p.rest == nil {
		return nil, false
	}
	return slices.Insert(slices.Clone(p.data), min(p.at, len(p.data)), slices.Repeat([]*pattern{{name: "_"}}, more)...), true
}

// match reports whether p has the value v, and adds its variables to vars.
func (p *pattern) match(v *pattern, vars *[]string) bool {
	switch {
	case p.isVar:
		*vars = append(*vars, v.String())
		return true
	case p.name == "_":
		return true
	case constOf(p.name) != constOf(v.name):
		return false
	}
	data := p.data
	if p.name == "[]" {
		var ok bool
		if data, ok = p.elements(len(v.data)); !ok {
			return false
		}
	}
	for i, d := range data {
		if !d.match(v.data[i], vars) {
			return false
		}
	}
	if p.rest != nil {
		p.rest.match(&pattern{name: "[]", data: v.data[p.at : p.at+len(v.data)-len(p.data)]}, vars)
	}
	return true
}

func constOf(name string) string {
	switch name {
	case "R", "G", "B":
		return fmt.Sprint(strings.Index("RGB", name))
	}
	return name
}

// matchArms returns the value of a match, with the given mask for the guards,
// none of which is true if it is negative.
func matchArms(arms []testArm, v *pattern, mask int) string {
	for i, a := range arms {
		for _, p := range a.patterns {
			var vars []string
			if p.match(v, &vars) && (a.guard < 0 || mask >= 0 && mask&(1<<a.guard) != 0) {
				return strings.Join(append([]string{fmt.Sprint(i)}, vars...), " ")
			}
		}
	}
	return "panic"
}

// armsString returns the code for the arms. If r is not nil, some are blocks.
func armsString(arms []testArm, r *rand.Rand) string {
	var b strings.Builder
	for i, a := range arms {
		args := fmt.Sprint(i)
		for j, p := range a.patterns {
			if j > 0 {
				b.WriteString(", ")
			}
			b.WriteString(p.code())
			for _, v := range p.vars() {
				args += ", " + v
			}
		}
		if a.guard >= 0 {
			fmt.Fprintf(&b, " if guard(mask, %d)", a.guard)
		}
		switch {
		case r != nil && r.IntN(4) == 0:
			fmt.Fprintf(&b, " => { if mask < 0 { return %q }; return show(%s) }\n", "", args)
		case r != nil && r.IntN(8) == 0:
			fmt.Fprintf(&b, " => { for mask < 0 { return %q }; return show(%s) }\n", "", args)
		default:
			fmt.Fprintf(&b, " => show(%s)\n", args)
		}
	}
	return b.String()
}

// vars returns the names of the variables of p, in order: that of a "..." is the last one of
// its slice.
func (p *pattern) vars() []string {
	if p.isVar {
		return []string{p.name}
	}
	var list []string
	for _, d := range p.data {
		list = append(list, d.vars()...)
	}
	if p.rest != nil {
		list = append(list, p.rest.vars()...)
	}
	return list
}

type patterns struct{ *rand.Rand }

// values returns many values, also some that no variant is.
func (g *patterns) values() []*pattern {
	level := []*pattern{{name: "Zero"}, {name: "nil"}}
	for _, n := range []string{"0", "1", "2", "-1"} {
		level = append(level, &pattern{name: "Leaf", data: []*pattern{{name: n}}})
	}
	boolean := func() *pattern { return &pattern{name: []string{"true", "false"}[g.IntN(2)]} }
	for _, b := range []string{"true", "false"} {
		level = append(level, &pattern{name: "On", data: []*pattern{{name: b}}})
		for _, c := range []string{"true", "false"} {
			level = append(level, &pattern{name: "Arr", data: []*pattern{{name: "[]", data: []*pattern{{name: b}, {name: c}}}}})
		}
	}
	for range 2 {
		first := level
		some := func() *pattern { return first[g.IntN(len(first))] }
		for range 100 {
			switch g.IntN(4) {
			case 0:
				c := &pattern{name: []string{"0", "1", "2", "7"}[g.IntN(4)]}
				level = append(level, &pattern{name: "Col", data: []*pattern{c, some()}})
			case 1:
				level = append(level, &pattern{name: "Node", data: []*pattern{some(), some()}})
			case 2:
				list := &pattern{name: "[]"}
				for range g.IntN(5) {
					list.data = append(list.data, some())
				}
				level = append(level, &pattern{name: "List", data: []*pattern{list}})
			case 3:
				list := &pattern{name: "[]"}
				for range g.IntN(4) {
					list.data = append(list.data, boolean())
				}
				p := &pattern{name: "P", data: []*pattern{boolean(), {name: fmt.Sprint(g.IntN(3))}, list, some()}}
				level = append(level, &pattern{name: "Rec", data: []*pattern{p}})
			}
		}
	}
	return level
}

// arms returns random arms for on without errors, but for the values that they lack.
func (g *patterns) arms(on subject) []testArm {
	var arms []testArm
	var seen []*pattern // without a guard
	isNew := func(p *pattern) bool {
		return !slices.ContainsFunc(seen, func(q *pattern) bool { return q.covers(p) })
	}
	for range 1 + g.IntN(9) {
		a := testArm{guard: -1}
		if g.IntN(4) == 0 {
			a.guard = g.IntN(8)
		}
		vars := 0
		p := g.patternOf(on.typ, 0, &vars)
		if !isNew(p) {
			continue
		}
		a.patterns = []*pattern{p}
		for vars == 0 && len(a.patterns) < 3 && g.IntN(3) == 0 {
			none := -1
			p := g.patternOf(on.typ, 0, &none)
			if !isNew(p) || slices.ContainsFunc(a.patterns, func(q *pattern) bool { return q.covers(p) }) {
				break
			}
			a.patterns = append(a.patterns, p)
		}
		if a.guard < 0 {
			seen = append(seen, a.patterns...)
		}
		arms = append(arms, a)
	}
	if arms == nil {
		return g.arms(on)
	}
	return arms
}

// covers reports whether p has all the values that q does.
func (p *pattern) covers(q *pattern) bool {
	if p.isVar || p.name == "_" {
		return true
	}
	if p.name == "[]" && p.rest != nil && len(p.data) == 0 {
		return true
	}
	if p.name == "P" || p.name == "tuple" || p.array { // they can have all the values without being a name
		if q.name != p.name {
			q = &pattern{name: p.name, data: slices.Repeat([]*pattern{{name: "_"}}, len(p.data))}
		}
	}
	if q.isVar || constOf(p.name) != constOf(q.name) {
		return false
	}
	if p.name == "[]" {
		// With more elements than those that the patterns have, they are all the same.
		for n := len(q.data); n <= max(len(p.data), len(q.data))+1; n++ {
			b, ok := q.elements(n)
			if !ok {
				break
			}
			a, ok := p.elements(n)
			if !ok {
				return false
			}
			for i := range a {
				if !a[i].covers(b[i]) {
					return false
				}
			}
		}
		return true
	}
	for i, d := range p.data {
		if !d.covers(q.data[i]) {
			return false
		}
	}
	return true
}

// any returns a pattern for any value. It can be a variable if vars is not
// negative.
func (g *patterns) any(vars *int) *pattern {
	if *vars < 0 || g.IntN(3) == 0 {
		return &pattern{name: "_"}
	}
	*vars++
	return &pattern{name: fmt.Sprint("v", *vars), isVar: true}
}

// patternOf returns a pattern for a value of the type typ, as pattern does.
func (g *patterns) patternOf(typ string, depth int, vars *int) *pattern {
	if typ == "T" {
		return g.pattern(depth, vars)
	}
	if depth > 0 && g.IntN(4) == 0 {
		return g.any(vars)
	}
	switch typ {
	case "bool":
		if g.IntN(3) == 0 {
			return g.any(vars)
		}
		return &pattern{name: []string{"true", "false"}[g.IntN(2)]}
	case "tuple":
		return &pattern{name: "tuple", data: []*pattern{g.patternOf("[]T", depth+1, vars), g.patternOf("P", depth+1, vars)}}
	case "P":
		p := &pattern{name: "P", data: slices.Repeat([]*pattern{{name: "_"}}, 4), inQ: g.IntN(3) == 0}
		for i, typ := range []string{"bool", "int", "[]bool", "T"} {
			switch {
			case g.IntN(2) == 0:
			case typ == "int":
				p.data[i] = &pattern{name: fmt.Sprint(g.IntN(3))}
			default:
				p.data[i] = g.patternOf(typ, depth+1, vars)
			}
		}
		return p
	case "[2]bool":
		return &pattern{name: "[]", array: true, data: []*pattern{g.patternOf("bool", depth+1, vars), g.patternOf("bool", depth+1, vars)}}
	}
	p := &pattern{name: "[]"} // []T or []bool
	for range g.IntN(4) {
		p.data = append(p.data, g.patternOf(typ[2:], depth+1, vars))
	}
	if g.IntN(2) == 0 {
		p.at = g.IntN(len(p.data) + 1)
		p.rest = g.any(vars)
	}
	return p
}

// pattern returns a pattern that is not for any value, or one in it.
func (g *patterns) pattern(depth int, vars *int) *pattern {
	if depth > 0 && g.IntN(2+depth) > 0 {
		return g.any(vars)
	}
	constant := func(list ...string) *pattern {
		if g.IntN(2) == 0 {
			return g.any(vars)
		}
		return &pattern{name: list[g.IntN(len(list))]}
	}
	switch g.IntN(17) {
	case 11, 12, 13:
		return &pattern{name: "List", data: []*pattern{g.patternOf("[]T", depth+1, vars)}}
	case 14, 15:
		return &pattern{name: "Rec", data: []*pattern{g.patternOf("P", depth+1, vars)}}
	case 16:
		return &pattern{name: "Arr", data: []*pattern{g.patternOf("[2]bool", depth+1, vars)}}
	case 0:
		return &pattern{name: "nil"}
	case 1:
		return &pattern{name: "Zero"}
	case 2, 3:
		return &pattern{name: "On", data: []*pattern{constant("true", "false")}}
	case 4, 5:
		return &pattern{name: "Leaf", data: []*pattern{constant("0", "1", "2")}}
	case 6, 7:
		return &pattern{name: "Col", data: []*pattern{constant("R", "G", "B", "2"), g.pattern(depth+1, vars)}}
	}
	return &pattern{name: "Node", data: []*pattern{g.pattern(depth+1, vars), g.pattern(depth+1, vars)}}
}

// missingPatterns returns the patterns that the type checker says that the arms
// lack.
func missingPatterns(t *testing.T, on subject, arms []testArm) []*pattern {
	t.Helper()
	src := nestedPrelude + "func f(v T, mask int) string {\n\treturn match " + on.code + " {\n" + armsString(arms, nil) + "\t}\n}\n"
	fset := token.NewFileSet()
	info, err := typecheck(transpile.Parse(fset, "/src/p.gty", []byte(src)), fset)
	var missing []*pattern
	for _, list := range info.Info.Missing {
		for _, p := range list {
			p, rest := parsePattern(p.Text((*types.TypeName).Name))
			if rest != "" {
				t.Fatalf("unexpected pattern: %q", rest)
			}
			missing = append(missing, p)
		}
	}
	if (missing == nil) != (err == nil) || err != nil && !strings.Contains(err.Error(), "match is not exhaustive: missing ") {
		t.Fatalf("missing %s, and the error is %v\n%s", missing, err, armsString(arms, nil))
	}
	return missing
}

// parsePattern returns the pattern at the beginning of s, and the rest of it.
func parsePattern(s string) (*pattern, string) {
	n := strings.IndexAny(s, "(,)[]{}")
	if n < 0 {
		n = len(s)
	}
	switch p := (&pattern{name: "[]"}); {
	case n < len(s) && n == 0 && s[0] == '[':
		for s[0] != ']' {
			s = strings.TrimLeft(s, "[, ")
			if after, ok := strings.CutPrefix(s, "..."); ok {
				p.rest, p.at, s = &pattern{name: "_"}, len(p.data), after
			} else if s[0] != ']' {
				var d *pattern
				d, s = parsePattern(s)
				p.data = append(p.data, d)
			}
		}
		return p, s[1:]
	case n < len(s) && n == 0 && s[0] == '(':
		p.name = "tuple"
		s = "tuple" + s
		n = len(p.name)
	case n < len(s) && s[n] == '{':
		p.name = "P"
		p.data = slices.Repeat([]*pattern{{name: "_"}}, 4)
		for s = s[n:]; s[0] != '}'; {
			name, value, _ := strings.Cut(strings.TrimLeft(s, "{, "), ": ")
			var d *pattern
			d, s = parsePattern(value)
			if name == "Q" {
				p.inQ = true
				p.data[1], p.data[2] = d.data[1], d.data[2]
				continue
			}
			p.data[slices.Index(fieldsOfP, name)] = d
		}
		return p, s[1:]
	}
	_, name, ok := strings.Cut(s[:n], ".") // without the enum
	if !ok {
		name = s[:n]
	}
	p := &pattern{name: name}
	if s = s[n:]; !strings.HasPrefix(s, "(") {
		return p, s
	}
	for s[0] != ')' {
		var d *pattern
		d, s = parsePattern(strings.TrimLeft(s, "(, "))
		p.data = append(p.data, d)
	}
	return p, s[1:]
}

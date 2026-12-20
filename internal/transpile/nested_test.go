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
		arms := g.arms()
		before := arms
		for _, p := range missingPatterns(t, arms) {
			if got := matchArms(before, p.fresh(), -1); got != "panic" {
				t.Errorf("%s is missing, and it gets to %s:\n%s", p, got, armsString(before, nil))
			}
			arms = append(arms, testArm{patterns: []*pattern{p}, guard: -1})
		}
		if missing := missingPatterns(t, arms); missing != nil {
			t.Errorf("with the missing arms, others are missing, %s:\n%s", missing, armsString(arms, nil))
		}
		for _, v := range values {
			if !v.isInvalid() && matchArms(arms, v, -1) == "panic" {
				t.Errorf("no value is missing, and nothing matches %s:\n%s", v, armsString(arms, nil))
			}
		}
		if g.IntN(3) == 0 {
			arms = append(arms, testArm{patterns: []*pattern{{name: "_"}}, guard: -1})
		}
		fmt.Fprintf(&src, "func F%d(v T, mask int) string {\n\treturn match v {\n%s\t}\n}\n\n", i, armsString(arms, g.Rand))
		main.WriteString("\t{")
		for n, v := range values {
			fmt.Fprintf(&main, "%q, ", matchArms(arms, v, n))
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
		src.WriteString("\t" + v.code() + ",\n")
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

enum T { Leaf(n int), Node(l, r T), Col(c C, t T), On(b bool), Zero }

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

// A pattern of the test, or a value, which is one without variables.
type pattern struct {
	name  string // of a variant; or a constant or a variable
	isVar bool
	data  []*pattern
}

// A testArm is an arm whose value is its number and the variables of its
// pattern.
type testArm struct {
	patterns []*pattern
	guard    int // the bit that it needs, or -1 if there is none
}

func (p *pattern) String() string {
	if p.data == nil {
		return p.name
	}
	var data []string
	for _, d := range p.data {
		data = append(data, d.String())
	}
	return p.name + "(" + strings.Join(data, ", ") + ")"
}

// code returns the pattern as goty code.
func (p *pattern) code() string {
	switch p.name {
	case "Leaf", "Node", "On", "Zero", "Col":
		var data []string
		for _, d := range p.data {
			data = append(data, d.code())
		}
		if data == nil {
			return "T." + p.name
		}
		return "T." + p.name + "(" + strings.Join(data, ", ") + ")"
	case "R", "G", "B":
		return "C." + p.name
	}
	return p.name
}

// isInvalid reports whether the value has something that no variant is.
func (p *pattern) isInvalid() bool {
	return p.name == "nil" || p.name == "7" || slices.ContainsFunc(p.data, (*pattern).isInvalid)
}

// fresh returns a value that p has. What can be anything there is something that
// no other pattern has.
func (p *pattern) fresh() *pattern {
	if p.name == "_" {
		return &pattern{name: "fresh"}
	}
	v := &pattern{name: p.name}
	for _, d := range p.data {
		v.data = append(v.data, d.fresh())
	}
	return v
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
	for i, d := range p.data {
		if !d.match(v.data[i], vars) {
			return false
		}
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
			p.walk(func(p *pattern) {
				if p.isVar {
					args += ", " + p.name
				}
			})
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

func (p *pattern) walk(f func(*pattern)) {
	f(p)
	for _, d := range p.data {
		d.walk(f)
	}
}

type patterns struct{ *rand.Rand }

// values returns many values, also some that no variant is.
func (g *patterns) values() []*pattern {
	level := []*pattern{{name: "Zero"}, {name: "nil"}}
	for _, n := range []string{"0", "1", "2", "-1"} {
		level = append(level, &pattern{name: "Leaf", data: []*pattern{{name: n}}})
	}
	for _, b := range []string{"true", "false"} {
		level = append(level, &pattern{name: "On", data: []*pattern{{name: b}}})
	}
	for range 2 {
		first := level
		for range 70 {
			a, b := first[g.IntN(len(first))], first[g.IntN(len(first))]
			if g.IntN(2) == 0 {
				a = &pattern{name: []string{"0", "1", "2", "7"}[g.IntN(4)]}
				level = append(level, &pattern{name: "Col", data: []*pattern{a, b}})
			} else {
				level = append(level, &pattern{name: "Node", data: []*pattern{a, b}})
			}
		}
	}
	return level
}

// arms returns random arms without errors, but for the values that they lack.
func (g *patterns) arms() []testArm {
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
		p := g.pattern(0, &vars)
		if !isNew(p) {
			continue
		}
		a.patterns = []*pattern{p}
		for vars == 0 && len(a.patterns) < 3 && g.IntN(3) == 0 {
			none := -1
			p := g.pattern(0, &none)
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
		return g.arms()
	}
	return arms
}

// covers reports whether p has all the values that q does.
func (p *pattern) covers(q *pattern) bool {
	if p.isVar || p.name == "_" {
		return true
	}
	if q.isVar || constOf(p.name) != constOf(q.name) {
		return false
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
	switch g.IntN(11) {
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
func missingPatterns(t *testing.T, arms []testArm) []*pattern {
	t.Helper()
	src := nestedPrelude + "func f(v T, mask int) string {\n\treturn match v {\n" + armsString(arms, nil) + "\t}\n}\n"
	fset := token.NewFileSet()
	info, err := typecheck(transpile.Parse(fset, "/src/p.gty", []byte(src)), fset)
	var missing []*pattern
	for _, list := range info.Info.Missing {
		for _, p := range list {
			p, rest := parsePattern(p.Text(func(e *types.Enum) string { return e.Obj().Name() }))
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
	n := strings.IndexAny(s, "(,)")
	if n < 0 {
		n = len(s)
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

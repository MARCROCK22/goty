package transpile_test

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestTextPatterns runs random patterns for a text on random texts, and compares what their
// variables get with what other code says: a regular expression finds the parts, and each one is
// read by hand. The patterns are in all the places where one can be.
func TestTextPatterns(t *testing.T) {
	const seed, funcs, texts = 46, 400, 60
	g := &textGenerator{rand.New(rand.NewPCG(seed, 0))}
	var src, calls, want strings.Builder
	src.WriteString(`package main

import (
	"errors"
	"fmt"
	"time"
)

type (
	Path  string
	Upper struct{ text string }
	Pair  struct {
		N    int
		Text string
	}
)

func (u *Upper) UnmarshalText(text []byte) error {
	if len(text) == 0 || text[0] != 'a' { return errors.New("it does not begin with a") }
	u.text = string(text)
	return nil
}

enum Data { Text(n int, text string); None }

func yes(n int) bool { return n == 0 }

var _ time.Duration

func main() {
`)
	for i := range funcs {
		p := g.pattern()
		names := strings.Join(p.names(), ", ")
		value := `"yes"`
		if names != "" {
			value = "fmt.Sprintln(" + names + ")"
		}
		pattern := p.String()
		body := oneOf(g, fmt.Sprintf("return match s { %s => %s, _ => \"no\" }", pattern, value),
			fmt.Sprintf("return match s { %s if yes(0) => %s, _ => \"no\" }", pattern, value),
			fmt.Sprintf("return match s { %s if %s != \"no\" => %s, _ => \"no\" }", pattern, value, value),
			fmt.Sprintf("match s { %s => { return %s }, _ => { } }\nreturn \"no\"", pattern, value),
			fmt.Sprintf("return match Path(s) { %s => %s, _ => \"no\" }", pattern, value),
			fmt.Sprintf("return if s is %s { %s } else { \"no\" }", pattern, value),
			fmt.Sprintf("if s is %s && %s != \"no\" { return %s } else { return \"no\" }", pattern, value, value),
			fmt.Sprintf("for s is %s { return %s }\nreturn \"no\"", pattern, value),
			fmt.Sprintf("return match (1, s) { (2, _) => \"2\", (1, %s) => %s, (_, _) => \"no\" }", pattern, value),
			fmt.Sprintf("return match (s, s) { (%s, x9) if x9 != \"never\" => %s, (_, _) => \"no\" }", pattern, value),
			fmt.Sprintf("return match ([]string{\"x\", s, \"y\"}) { [_, %s, last] if last == \"y\" => %s, _ => \"no\" }", pattern, value),
			fmt.Sprintf("return match (Pair{1, s}) { Pair{Text: %s, N: 1} => %s, _ => \"no\" }", pattern, value),
			fmt.Sprintf("return match Data.Text(3, s) { Data.Text(n9, %s) if n9 == 3 => %s, Data.Text, Data.None => \"no\" }", pattern, value),
			fmt.Sprintf("if (Pair{1, s} is Pair{N: n9, Text: %s}) && n9 == 1 { return %s }\nreturn \"no\"", pattern, value))
		fmt.Fprintf(&src, "\tfor i, s := range texts%d { fmt.Printf(\"%d %%d %%q\\n\", i, F%d(s)) }\n", i, i, i)
		fmt.Fprintf(&calls, "// %q\nfunc F%d(s string) string {\n%s\n}\n\nvar texts%d = []string{", pattern, i, body, i)
		for k := range texts {
			s := g.text(p)
			fmt.Fprintf(&calls, "%q, ", s)
			result := "no"
			if values, ok := p.read(t, s); ok {
				if result = "yes"; names != "" {
					result = fmt.Sprintln(values...)
				}
			}
			fmt.Fprintf(&want, "%d %d %q\n", i, k, result)
		}
		calls.WriteString("}\n\n")
	}
	src.WriteString("}\n\n" + calls.String())

	for _, mode := range []transpile.Mode{transpile.Build, transpile.Plain, transpile.Reference} {
		res, _, err := translate("/src/main.gty", []byte(src.String()), mode)
		if err != nil {
			t.Fatalf("%v\n%s", err, numbered(src.String()))
		}
		dir := t.TempDir()
		files := map[string]string{"go.mod": "module m\ngo 1.27\n", "main.go": string(res.Go)}
		if mode == transpile.Reference {
			files["catch.go"] = strings.Replace(semanticsCatch, "package p", "package main", 1) + "\nvar fatalf func(format string, args []any)\n"
		}
		for name, text := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("go", "run", "-gcflags=-N -l", ".")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%.2000s", err, out)
		}
		got, wanted := strings.Split(string(out), "\n"), strings.Split(want.String(), "\n")
		if len(got) != len(wanted) {
			t.Fatalf("%d lines, not %d", len(got), len(wanted))
		}
		wrong, matched := 0, 0
		for i, line := range got {
			if !strings.HasSuffix(line, `"no"`) {
				matched++
			}
			if line == wanted[i] {
				continue
			}
			if wrong++; wrong < 10 {
				name, _, _ := strings.Cut(line, " ")
				_, code, _ := strings.Cut(calls.String(), "\nfunc F"+name+"(")
				code, _, _ = strings.Cut(code, "\n\nvar ")
				t.Errorf("got  %s\nwant %s\n%s", line, wanted[i], code)
			}
		}
		if wrong > 0 {
			t.Errorf("%d are wrong", wrong)
		}
		if matched < len(got)/4 || matched > len(got)*3/4 {
			t.Errorf("%d of %d texts have their pattern: the test says little", matched, len(got))
		}
	}
}

type textGenerator struct{ *rand.Rand }

func oneOf(g *textGenerator, list ...string) string { return list[g.IntN(len(list))] }

// A randomPattern is a pattern for a text: the texts around its variables, and their types.
type randomPattern struct {
	texts []string
	vars  []randomVar
	raw   bool
}

type randomVar struct{ name, typ string }

// textTypes are the types of the variables, and texts for them.
var textTypes = map[string][]string{
	"":              {"", "a", "b", "é:", "a:"},
	"string":        {"", "a", "ab", "-"},
	"Path":          {"", "a", "/"},
	"int":           {"0", "12", "-3", "+4", "9223372036854775807", "9223372036854775808", "1_0", "0x1", ""},
	"int8":          {"127", "128", "-128", "-129", "a"},
	"int64":         {"-9223372036854775808", "7"},
	"uint":          {"0", "18446744073709551615", "-1", "+1"},
	"uint8":         {"255", "256"},
	"rune":          {"97", "a"},
	"float64":       {"1.5", "1e3", "a", "-0"},
	"float32":       {"0.1", "1e39"},
	"bool":          {"true", "false", "1", "T", "yes"},
	"time.Duration": {"2s", "1h2m", "5", "a", "-1ms"},
	"Upper":         {"a", "ab:", "b", ""},
}

func (g *textGenerator) pattern() *randomPattern {
	types := make([]string, 0, len(textTypes))
	for _, typ := range []string{"", "string", "Path", "int", "int8", "int64", "uint", "uint8", "rune", "float64", "float32", "bool", "time.Duration", "Upper"} {
		types = append(types, typ)
	}
	p := &randomPattern{raw: g.IntN(4) == 0}
	n := 1 + g.IntN(4)
	for i := range n {
		text := oneOf(g, ":", " ", "::", ", ", "a", "é", "{", "}", `\`, `"`, "-", "%d", "\t", ": ")
		if i == 0 && g.IntN(2) == 0 {
			text = ""
		}
		v := randomVar{name: oneOf(g, "_", fmt.Sprint("v", i), []string{"ok", "err", "rest", "tmp1"}[i], []string{"strings", "s", "strconv", "string"}[i]), typ: types[g.IntN(len(types))]}
		if g.IntN(2) == 0 {
			v.typ = oneOf(g, "", "", "int")
		}
		if v.name == "string" && v.typ == "" {
			v.typ = "string" // alone it would be the type
		}
		p.texts, p.vars = append(p.texts, text), append(p.vars, v)
	}
	p.texts = append(p.texts, "")
	if g.IntN(2) == 0 || n == 1 && p.texts[0] == "" && (p.vars[0].typ == "" || p.vars[0].typ == "string" || p.vars[0].typ == "Path") {
		p.texts[n] = oneOf(g, ":", ".gz", "a", "}", " ", "::")
	}
	return p
}

// names returns the names of the variables.
func (p *randomPattern) names() (names []string) {
	for _, v := range p.vars {
		if v.name != "_" {
			names = append(names, v.name)
		}
	}
	return names
}

// String returns the code for the pattern.
func (p *randomPattern) String() string {
	quote := func(s string) string {
		s = strings.NewReplacer("{", "{{", "}", "}}").Replace(s)
		if p.raw {
			return s
		}
		s = strconv.Quote(s)
		return s[1 : len(s)-1]
	}
	var b strings.Builder
	for i, v := range p.vars {
		b.WriteString(quote(p.texts[i]) + "{" + strings.TrimSpace(v.name+" "+v.typ) + "}")
	}
	b.WriteString(quote(p.texts[len(p.vars)]))
	if p.raw {
		return "$`" + b.String() + "`"
	}
	return `$"` + b.String() + `"`
}

// text returns a text that can have the pattern.
func (g *textGenerator) text(p *randomPattern) string {
	var b strings.Builder
	for i, v := range p.vars {
		list := textTypes[v.typ]
		text := p.texts[i]
		if g.IntN(12) == 0 {
			text = oneOf(g, "", "a", ":")
		}
		value := oneOf(g, list...)
		if g.IntN(2) == 0 {
			value = list[g.IntN(2)]
		}
		b.WriteString(text + value)
	}
	b.WriteString(p.texts[len(p.vars)])
	if g.IntN(12) == 0 {
		b.WriteString(oneOf(g, "a", ":", " "))
	}
	return b.String()
}

// read returns the values of the variables of the pattern for s, or false if s does not have it.
func (p *randomPattern) read(t *testing.T, s string) (values []any, ok bool) {
	re := "(?s)^"
	for i := range p.vars {
		re += regexp.QuoteMeta(p.texts[i]) + "(.*?)"
	}
	parts := regexp.MustCompile(re + regexp.QuoteMeta(p.texts[len(p.vars)]) + "$").FindStringSubmatch(s)
	if parts == nil {
		return nil, false
	}
	for i, v := range p.vars {
		part := parts[i+1]
		var value any = part
		integer := func(min, max string) {
			from, _ := new(big.Int).SetString(min, 10)
			to, _ := new(big.Int).SetString(max, 10)
			n, isInt := new(big.Int).SetString(part, 10)
			ok = isInt && regexp.MustCompile(`^[+-]?[0-9]+$`).MatchString(part) && from.Cmp(n) <= 0 && n.Cmp(to) <= 0 && (min != "0" || part[0] != '-' && part[0] != '+')
			value = n
		}
		var err error
		switch ok = true; v.typ {
		case "", "string", "Path":
		case "int", "int64":
			integer("-9223372036854775808", "9223372036854775807")
		case "int8":
			integer("-128", "127")
		case "rune":
			integer("-2147483648", "2147483647")
		case "uint":
			integer("0", "18446744073709551615")
		case "uint8":
			integer("0", "255")
		case "float64":
			value, err = strconv.ParseFloat(part, 64)
		case "float32":
			var f float64
			f, err = strconv.ParseFloat(part, 32)
			value = float32(f)
		case "bool":
			value, err = strconv.ParseBool(part)
		case "time.Duration":
			value, err = time.ParseDuration(part)
		case "Upper":
			ok = strings.HasPrefix(part, "a")
			value = struct{ text string }{part}
		default:
			t.Fatalf("nothing reads a %s", v.typ)
		}
		if !ok || err != nil {
			return nil, false
		}
		if v.name != "_" {
			values = append(values, value)
		}
	}
	return values, true
}

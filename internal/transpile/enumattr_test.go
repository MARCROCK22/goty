package transpile_test

import (
	"fmt"
	"math/bits"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// A randomEnum is an enum with attributes, and what it has to be in Go, which this test
// finds out by itself.
type randomEnum struct {
	name, typ  string
	signed     bool
	bits       int
	flag, json bool
	sql        bool
	variants   []randomVariant
}

type randomVariant struct {
	name, text string // text is its name in JSON
	sql        string // its name in a database
	value      int64
}

// TestRandomEnums runs the methods of random enums with attributes.
func TestRandomEnums(t *testing.T) {
	r := rand.New(rand.NewPCG(*seed, 27))
	src, main, want := new(strings.Builder), new(strings.Builder), new(strings.Builder)
	src.WriteString("package main\n\n")
	main.WriteString("package main\n\nimport (\n\t\"database/sql/driver\"\n\t\"fmt\"\n)\n\nfunc main() {\n")
	for i := range 60 {
		e := newRandomEnum(r, fmt.Sprint([]string{"E", "e", "Ñ", "text", "names", "name", "flags", "rest", "src", "driver"}[r.IntN(10)], i))
		e.declare(r, src)
		for _, v := range e.values(r) {
			fmt.Fprintf(main, "\tfmt.Println(%s(%d).String())\n", e.name, v)
			fmt.Fprintln(want, e.string(v))
			if e.json {
				text, ok := e.text(v)
				fmt.Fprintf(main, "\tfmt.Println(write(%s(%d)))\n", e.name, v)
				fmt.Fprintf(want, "%q %v\n", text, ok)
				if ok {
					fmt.Fprintf(main, "\t{\n\t\tvar x %s\n\t\tfmt.Println(x.UnmarshalText([]byte(%q)), int64(x))\n\t}\n", e.name, text)
					fmt.Fprintln(want, "<nil>", v)
				}
			}
			if e.sql {
				text, ok := e.sqlText(v)
				fmt.Fprintf(main, "\tfmt.Println(value(%s(%d)))\n", e.name, v)
				if !ok {
					fmt.Fprintf(want, "<nil> %d is not a value of %s\n", v, e.name)
				} else {
					fmt.Fprintf(want, "%q <nil>\n", text)
					fmt.Fprintf(main, "\t{\n\t\tvar x %s\n\t\tfmt.Println(x.Scan(%q), int64(x), x.Scan([]byte(%[2]q)), int64(x))\n\t}\n", e.name, text)
					fmt.Fprintln(want, "<nil>", v, "<nil>", v)
				}
			}
			if e.flag {
				other := e.variants[r.IntN(len(e.variants))]
				fmt.Fprintf(main, "\tfmt.Println(%s(%d).Has(%s%s))\n", e.name, v, e.name, other.name)
				fmt.Fprintln(want, v&other.value == other.value)
			}
		}
		if e.json {
			for _, text := range []string{"|", "nope", "a|nope", strings.ToUpper(e.variants[0].text) + "?"} {
				fmt.Fprintf(main, "\tfmt.Println(new(%s).UnmarshalText([]byte(%q)))\n", e.name, text)
				unknown := text
				if e.flag {
					for _, name := range strings.Split(text, "|") {
						if !slices.ContainsFunc(e.variants, func(v randomVariant) bool { return v.text == name && name != "" }) {
							unknown = name
							break
						}
					}
				}
				fmt.Fprintf(want, "unknown %s %q\n", e.name, unknown)
			}
		}
		if e.sql {
			fmt.Fprintf(main, "\t{\n\t\tx := %s(3)\n\t\tfmt.Println(x.Scan(nil), x.Scan(\"nope\"), x.Scan([]byte(\"n\\\"\")), x.Scan(1.5), int64(x))\n\t}\n", e.name)
			fmt.Fprintf(want, "null is not a value of %s unknown %[1]s \"nope\" unknown %[1]s \"n\\\"\" cannot read a value of %[1]s from type float64 3\n", e.name)
		}
	}
	main.WriteString("}\n\nfunc write(v interface{ MarshalText() ([]byte, error) }) string {\n\ttext, err := v.MarshalText()\n\treturn fmt.Sprintf(\"%q %v\", text, err == nil)\n}\n")
	main.WriteString("\nfunc value(v driver.Valuer) string {\n\tx, err := v.Value()\n\tif x == nil {\n\t\treturn fmt.Sprint(x, \" \", err)\n\t}\n\treturn fmt.Sprintf(\"%q %v\", x, err)\n}\n")

	dir := t.TempDir()
	for _, mode := range []transpile.Mode{transpile.Plain, transpile.Build} {
		res, _, err := translate("/src/p.gty", []byte(src.String()), mode)
		if err != nil {
			t.Fatalf("%v\n%s", err, numbered(src.String()))
		}
		for name, text := range map[string]string{"go.mod": "module m\ngo 1.27\n", "main.go": main.String(), "p.go": string(res.Go)} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("go", "run", ".")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s\n%s", err, out, numbered(src.String()))
		}
		got, want := strings.Split(string(out), "\n"), strings.Split(want.String(), "\n")
		lines := strings.Split(main.String(), "\n")
		lines = slices.DeleteFunc(lines[8:], func(line string) bool { return !strings.Contains(line, "Println") })
		for i := range max(len(got), len(want)) {
			if i >= len(got) || i >= len(want) || got[i] != want[i] {
				t.Fatalf("line %d is %q, want %q: %s\n%s", i, got[min(i, len(got)-1)], want[min(i, len(want)-1)], lines[min(i, len(lines)-1)], numbered(src.String()))
			}
		}
	}
}

func newRandomEnum(r *rand.Rand, name string) *randomEnum {
	e := &randomEnum{name: name, flag: r.IntN(3) > 0, json: r.IntN(3) > 0}
	i := r.IntN(7)
	e.typ = []string{"", "int", "int8", "uint8", "int64", "uint32", "int16"}[i]
	e.signed = i != 3 && i != 5
	e.bits = []int{63, 63, 7, 8, 63, 32, 15}[i]
	e.sql = !e.flag && (!e.json || r.IntN(2) == 0)
	return e
}

// declare writes the declaration of e, with the variants that it decides.
func (e *randomEnum) declare(r *rand.Rand, b *strings.Builder) {
	var attrs []string
	if e.flag {
		attrs = append(attrs, "flag")
	}
	if e.json {
		attrs = append(attrs, "json")
	}
	if e.sql {
		attrs = append(attrs, "sql")
	}
	r.Shuffle(len(attrs), func(i, j int) { attrs[i], attrs[j] = attrs[j], attrs[i] })
	fmt.Fprintf(b, "@[%s]\nenum %s %s {\n", strings.Join(attrs, ", "), e.name, e.typ)
	taken := make(map[int64]bool)
	free := func(sql string) bool {
		return !slices.ContainsFunc(e.variants, func(v randomVariant) bool { return v.sql == sql })
	}
	explicit := r.IntN(2) == 0
	for i := range 1 + r.IntN(7) {
		v := randomVariant{name: fmt.Sprint(string(rune('A'+r.IntN(26))), i), value: int64(i)}
		text := ""
		switch {
		case e.flag:
			next := 0
			for _, v := range e.variants {
				next = max(next, bits.Len64(uint64(v.value)))
			}
			v.value = 1 << next
			switch n := r.IntN(6); {
			case n == 0 && !taken[0]:
				v.value, text = 0, " = 0"
			case n == 1 && len(e.variants) > 1:
				a, b := e.variants[0], e.variants[len(e.variants)-1]
				v.value, text = a.value|b.value, fmt.Sprintf(" = %s.%s | %[1]s.%[3]s", e.name, a.name, b.name)
			case n == 2:
				v.value = 1 << r.IntN(e.bits)
				text = fmt.Sprint(" = ", v.value)
			}
			if taken[v.value] || next >= e.bits && text == "" || !e.has(v.value) {
				continue
			}
		case explicit:
			v.value = int64(r.IntN(100))
			if e.signed {
				v.value -= 50
			}
			if text = fmt.Sprint(" = ", v.value); taken[v.value] {
				continue
			}
		}
		taken[v.value] = true
		v.text, v.sql = v.name, v.name
		attr := ""
		if e.json && r.IntN(2) == 0 {
			v.text = []string{"a", "ñ b", `"`, "%d", "\\", ""}[r.IntN(6)]
			if slices.ContainsFunc(e.variants, func(w randomVariant) bool { return w.text == v.text }) || v.text == "" && e.flag && v.value != 0 {
				v.text = v.name
			} else {
				attr = fmt.Sprintf("json: %q", v.text)
				v.sql = v.text
			}
		}
		if e.sql && (r.IntN(2) == 0 || !free(v.sql)) {
			for v.sql = ""; !free(v.sql); {
				v.sql += []string{"a", "ñ b", `"`, "%d", "\\", "B0"}[r.IntN(6)]
			}
			attr += fmt.Sprintf(", sql: %q", v.sql)
		}
		if attr != "" {
			text += " @[" + strings.TrimPrefix(attr, ", ") + "]"
		}
		e.variants = append(e.variants, v)
		fmt.Fprintf(b, "\t%s%s\n", v.name, text)
	}
	if e.variants == nil {
		e.variants = []randomVariant{{"Z", "Z", "Z", 1}}
		b.WriteString("\tZ = 1\n")
	}
	b.WriteString("}\n\n")
}

// has reports whether the bits of a new variant are one, or some that others are.
func (e *randomEnum) has(value int64) bool {
	for _, v := range e.flags() {
		value &^= v.value
	}
	return value&(value-1) == 0
}

func (e *randomEnum) flags() []randomVariant {
	return slices.DeleteFunc(slices.Clone(e.variants), func(v randomVariant) bool { return bits.OnesCount64(uint64(v.value)) != 1 })
}

// values returns some values of the type of e.
func (e *randomEnum) values(r *rand.Rand) []int64 {
	list := []int64{0, 1, int64(1)<<e.bits - 1, r.Int64N(64)}
	if e.signed {
		list = append(list, -1, -int64(1)<<e.bits)
	}
	some := int64(0)
	for _, v := range e.variants {
		list = append(list, v.value)
		if r.IntN(2) == 0 {
			some |= v.value
		}
	}
	return append(list, some)
}

// names returns what name gives for the flags in value, and the bits of the others.
func (e *randomEnum) names(value int64, name func(randomVariant) string) (list []string, rest int64) {
	for _, v := range e.flags() {
		if value&v.value != 0 {
			list = append(list, name(v))
			value &^= v.value
		}
	}
	return list, value
}

func (e *randomEnum) string(value int64) string {
	for _, v := range e.variants {
		if v.value == value {
			return v.name
		}
	}
	if !e.flag {
		return fmt.Sprintf("%s(%d)", e.name, value)
	}
	list, rest := e.names(value, func(v randomVariant) string { return v.name })
	if rest != 0 || value == 0 {
		list = append(list, fmt.Sprintf("%s(%d)", e.name, rest))
	}
	return strings.Join(list, "|")
}

func (e *randomEnum) text(value int64) (string, bool) {
	for _, v := range e.variants {
		if v.value == value {
			return v.text, true
		}
	}
	if !e.flag {
		return "", false
	}
	list, rest := e.names(value, func(v randomVariant) string { return v.text })
	if rest != 0 {
		return "", false
	}
	return strings.Join(list, "|"), true
}

func (e *randomEnum) sqlText(value int64) (string, bool) {
	for _, v := range e.variants {
		if v.value == value {
			return v.sql, true
		}
	}
	return "", false
}

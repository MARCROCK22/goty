package lsp

import (
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestConvertMissingCheck checks the conversion of if statements to a "??=". The cursor is
// at the "|".
func TestConvertMissingCheck(t *testing.T) {
	const same = "" // not converted
	const header = `package p

type T struct {
	p    *T
	s    string
	m    map[string]int
	ps   map[string]*T
	f    func()
	list []*T
}

func get() *T { return nil }
func key() string { return "" }
func number() int { return 1 }
func see(...any) {}

`
	for _, test := range []struct{ name, src, want string }{
		{"a variable", `if| x == nil { x = &T{} }`, `x ??= &T{}`},
		{"a field", "if x.p == nil {\n\tx.p = |get()\n}", `x.p ??= get()`},
		{"an element", `if| x.list[i] == nil { x.list[i] = x }`, `x.list[i] ??= x`},
		{"parentheses", `if| (x.p) == nil { x.p = (x) }`, `x.p ??= (x)`},
		{"a key", `if| _, ok := x.m[k]; !ok { x.m[k] = 1 }`, `x.m[k] ??= 1`},
		{"a key, another name", `if| _, found := x.m[k+"a"]; !found { x.m[k+"a"] = number() }`, `x.m[k+"a"] ??= number()`},
		{"a key whose value can be nil", `if| x.ps[k] == nil { x.ps[k] = x }`, `x.ps[k] ??= x`},
		{"a nil", `if| x == nil { x = nil }`, `x ??= nil`},
		{"an interface", `if| a == nil { a = 1 }`, `a ??= 1`},
		{"a conversion", `if| _, ok := x.m[string(k)]; !ok { x.m[string(k)] = 2 }`, `x.m[string(k)] ??= 2`},
		{"a statement in lines", "if| x == nil {\n\tx = &T{\n\t\ts: \"a\",\n\t}\n}", "x ??= &T{\n\ts: \"a\",\n}"},
		{"a comment after it", "if| x == nil {\n\tx = get()\n} // c", "x ??= get() // c"},
		{"a comment in the value", "if| x == nil {\n\tx = get( /* c */ )\n}", "x ??= get( /* c */ )"},
		{"in another one", `if i > 0 { if| x == nil { x = get() } }`, `if i > 0 { x ??= get() }`},
		{"in a function", `f := func() { if| x == nil { x = get() } }; f()`, `f := func() { x ??= get() }; f()`},
		{"in a case", `switch { case i > 0: if| x == nil { x = get() } }`, `switch { case i > 0: x ??= get() }`},

		{"outside", `if x == nil { x = get() }; |see()`, same},
		{"another variable", `if| x == nil { y = get() }`, same},
		{"another key", `if| _, ok := x.m[k]; !ok { x.m[k+"a"] = 1 }`, same},
		{"another condition", `if| x != nil { x = nil }`, same},
		{"two conditions", `if| x == nil && i > 0 { x = get() }`, same},
		{"found", `if| _, ok := x.m[k]; ok { x.m[k] = 1 }`, same},
		{"the other order", `if| nil == x { x = get() }`, same},
		{"else", `if| x == nil { x = get() } else { see() }`, same},
		{"after an else", `if i > 0 { see() } else if| x == nil { x = get() }`, same},
		{"two statements", `if| x == nil { x = get(); see() }`, same},
		{"a declaration", `if| x == nil { x := get(); see(x) }`, same},
		{"another assignment", `if| i := 1; x == nil { x = get(); see(i) }`, same},
		{"two values", `if| x == nil { x, y = y, x }`, same},
		{"an operation", `if| _, ok := x.m[k]; !ok { x.m[k] += 1 }`, same},
		{"an init statement", `if| y := x; x == nil { x = y }`, same},
		{"a comment", "if| x == nil { // c\n\tx = get()\n}", same},
		{"a comment before the end", "if| x == nil {\n\tx = get() // c\n}", same},
		{"a call", `if| get().p == nil { get().p = x }`, same},
		{"a call in the key", `if| _, ok := x.m[key()]; !ok { x.m[key()] = 1 }`, same},
		{"a nil in a map", `if| _, ok := x.ps[k]; !ok { x.ps[k] = x }`, same},
		{"the value is used", `if| v, ok := x.m[k]; !ok { x.m[k] = v }`, same},
		{"the variable is used", `if| _, ok := x.m[k]; !ok { x.m[k] = len(map[bool]int{ok: 1}) }`, same},
		{"another nil", `nil := y; if| x == nil { x = get() }`, same},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := func(src string) string {
				return header + "func _(x, y *T, a any, i int, k string) {\n" + src + "\n}\n"
			}
			got := editAt(t, file(test.src), func(f *transpile.Source, at token.Pos, info *transpile.Types) []offsetEdit {
				if c := findMissingCheck(f.AST, f.File, f.Src, at, at); c != nil {
					return convertMissingCheck(c, f.File, f.Src, info)
				}
				return nil
			})
			want := ""
			if test.want != "" {
				formatted, err := format.Source([]byte(file(test.want)))
				if err != nil {
					t.Fatal(err)
				}
				want = string(formatted)
			}
			if squeeze(got) != squeeze(want) {
				t.Errorf("got\n%s\nwant\n%s", strings.TrimPrefix(got, header), test.want)
			}
		})
	}
}

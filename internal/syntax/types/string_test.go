package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// TestStringExprType tests that a string with values inside is always a string,
// that it is not a constant, and what can be in it.
func TestStringExprType(t *testing.T) {
	for _, code := range []string{
		`x := $"a"; s = x`,
		`x := $"{i} {s:q} {1 << 3} {'a'} {1.5:.2f} {nil} {e} {fn == nil}"; s = x`,
		`s = $"{m["a"]}{map[string]int{"b": 1}["b"]}{[]int{1, 2}}{S1{1}.n}"`,
		`s += "a" + $"{i}" + s`,
		`s = $"{i}"[1:]; i8 = int8($"{i}"[0])`,
		`i = len($"{i}") + m[$"{s}"]`,
		`for _, r := range $"{i}" { _ = r }`,
		`s = id($"{i}"); bs = []byte($"{i}")`,
		`takesAny($"{i}", $"")`,
		`x := if c { $"{i}" } else { "b" }; s = x`,
		`x := match s { "a" => $"{i}", _ => s }; s = x`,
		`_ = match $"{i}" { "a" => 1, v if v == $"{j}" => 2, _ => 3 }`,
		`s = $"{if c { 1 } else { "a" }} {match i { 1 => "a", _ => 1.5 }:v}"`,
		`s = $"{(x int) => x} {func() int { return 1 }()} {<-ch}"`,
		`s = $"{$"{$"{i}"}"}"`,
		`m[$"{i}"]++; m = map[string]int{$"{i}": 1}`,
		`type id string; _ = id($"{i}")`,
		`switch s { case $"{i}", $"{j}": }`,
		"s = $`\n{i}\n{{`",
		`_ = func(s string) string { return $"{s}" }($"{i}")`,
		`var x any = $"{i}"; _ = x.(string)`,
	} {
		info, errs := checkGoty(t, code)
		if errs != nil {
			t.Errorf("%s:\n\t%v", code, errs)
			continue
		}
		ast.Inspect(info.file, func(n ast.Node) bool {
			if x, ok := n.(*ast.StringExpr); ok {
				if tv := info.info.Types[x]; tv.Type == nil || tv.Type.String() != "string" || !tv.IsValue() || tv.Value != nil || tv.Addressable() {
					t.Errorf("%s: %s is %v", code, x.Text, tv)
				}
			}
			return true
		})
	}
}

func TestStringExprErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`const x = $"a"`, `1:11: $"a" (value of type string) is not constant`},
		{`const x = len($"a")`, `1:11: len($"a") (value of type int) is not constant`},
		{`i = $"{i}"`, `1:5: cannot use $"{i}" (value of type string) as int value in assignment`},
		{`type id string; var x id = $"{i}"; _ = x`, `1:28: cannot use $"{i}" (value of type string) as id value in variable declaration`},
		{`_ = $"{i}" + i`, `1:5: invalid operation: $"{i}" + i (mismatched types string and int)`},
		{`$"{i}"`, `1:1: $"{i}" (value of type string) is not used`},
		{`$"{i}" = s`, `1:1: cannot assign to $"{i}" (neither addressable nor a map index expression)`},
		{`$"{i}"[0] = 1`, `1:1: cannot assign to $"{i}"[0] (neither addressable nor a map index expression)`},
		{`_ = &$"{i}"`, `1:6: invalid operation: cannot take address of $"{i}" (value of type string)`},
		{`$"{i}"()`, `1:1: invalid operation: cannot call $"{i}" (value of type string): string is not a function`},
		{`_ = match s { $"a" => 1, _ => 2 }`, `1:15: $"a" is not a constant, a variant or a name for the value: to compare with it, use a guard, as in v if v == $"a"`},

		// The values.
		{`s = $"{nope} {i} {nope2:d}"`, `1:8: undefined: nope; 1:19: undefined: nope2`},
		{`s = $"{try0}{int}{takesAny()}{try1()}"`, `1:14: int (type) is not an expression; 1:19: takesAny() (no value) used as value; 1:31: multiple-value try1() (value of type (int, error)) in single-value context`},
		{`s = $"{i + s}"`, `1:8: invalid operation: i + s (mismatched types int and string)`},
		{`s = $"{1 << 100}"`, `1:8: cannot use 1 << 100 (untyped int constant 1267650600228229401496703205376) as int value in a string (overflows)`},
		{`s = $"{if c { nope } else { 1 }}"`, `1:15: undefined: nope`},
		{`s = $"{x => 1}"`, `1:8: cannot infer the type of x: write it, as in (x int) => 1`},
		{`s = $"{func() { x := 1 }}"`, `1:17: declared and not used: x`},
		{"s = $`\n{nope}`", `2:2: undefined: nope`},
	} {
		_, errs := checkGoty(t, test.code)
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

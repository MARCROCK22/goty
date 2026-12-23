package syntax_test

import (
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// These tests check the parser and the printer on the patterns for slices, structs and texts.

func TestParseListAndStructPatterns(t *testing.T) {
	const (
		parens    = "a pattern cannot be in parentheses"
		inAnother = "a pattern in another cannot be in parentheses"
		dots      = "in a pattern, ... is only for the elements of a slice, in brackets"
		fields    = "a pattern of a struct needs no ...: the fields that are not in it can have any value"
	)
	for _, tt := range []struct {
		src  string // an expression
		want string // the first pattern, as the parser understands it
		err  string
	}{
		// Slices.
		{src: `match x { [] => 1 }`, want: `list()`},
		{src: `match x { [a] => 1 }`, want: `list(a)`},
		{src: `match x { ["add", name,] => 1 }`, want: `list("add", name)`},
		{src: `match x { [...] => 1 }`, want: `list(rest)`},
		{src: `match x { [..., a] => 1 }`, want: `list(rest, a)`},
		{src: `match x { [a, ...rest] => 1 }`, want: `list(a, rest(rest))`},
		{src: `match x { [a, ...rest []string, b int] if c => 1 }`, want: `list(a, rest(rest []string), var(b int))`},
		{src: `match x { [a *b] => 1 }`, want: `list(var(a *b))`},
		{src: `match x { [(a * b), a.b] => 1 }`, want: `list((a * b), a.b)`},
		{src: `match x { [[], [1, ...]], [_] => 1 }`, want: `list(list(), list(1, rest))`},
		{src: `match x { [Some(r float64), Some([a b])] => 1 }`, want: `list(Some(var(r float64)), Some(list(var(a b))))`},
		{src: `match x { [[]int{1}[0], [2]b(c), len([]int{})] => 1 }`, want: `list([]int{…}[0], [2]b(c), len([]int{}))`},
		{src: "match x {\n[\n1,\n...rest,\n] => 1\n}", want: `list(1, rest(rest))`},
		{src: "match x { [1,\n2] => 1 }", want: `list(1, 2)`},
		{src: `match x { Some([a, b]) => 1 }`, want: `Some(list(a, b))`},
		{src: `match (x, y) { ([], T{a: 1}) => 1 }`, want: `tuple(list(), T{a: 1})`},

		// Structs.
		{src: `match x { T{} => 1 }`, want: `T{}`},
		{src: `match x { T{a: 1, b: c} => 1 }`, want: `T{a: 1, b: c}`},
		{src: `match x { a.T[int]{a: b int} => 1 }`, want: `a.T[int]{a: var(b int)}`},
		{src: `match x { T{a: b *c, d: e * f, } => 1 }`, want: `T{a: var(b *c), d: var(e *f)}`},
		{src: `match x { T{a: []} => 1 }`, want: `T{a: list()}`},
		{src: `match x { T{a: [b, ...], c: U{d: Some(e f)}} if g => 1 }`, want: `T{a: list(b, rest), c: U{d: Some(var(e f))}}`},
		{src: `match x { Some(T{a: 1}), T{a: 2} => 1 }`, want: `Some(T{a: 1})`},
		{src: `match x { T{1, b} => 1 }`, want: `T{1, b}`}, // the checker says that it needs names
		{src: `match x { T{1}.a => 1 }`, want: `T{…}.a`},
		{src: `match x { unsafe.Sizeof(T{a: 1}) => 1 }`, want: `unsafe.Sizeof(T{a: 1})`},
		{src: "match x {\nT{\na: 1,\nb: 2,\n} => 1\n}", want: `T{a: 1, b: 2}`},

		// Pointers to structs.
		{src: `match x { *T{} => 1 }`, want: `*T{}`},
		{src: `match x { *a.T[int]{a: b int}, *T => 1 }`, want: `*a.T[int]{a: var(b int)}`},
		{src: `match x { T{a: *U{b: [c, ...]}, d: e *f} if g => 1 }`, want: `T{a: *U{b: list(c, rest)}, d: var(e *f)}`},
		{src: `match x { Some(*T{a: 1}, b * c) => 1 }`, want: `Some(*T{a: 1}, var(b *c))`},
		{src: `match (x, y) { (*T{a: 1}, [*T{b: c}]) => 1 }`, want: `tuple(*T{a: 1}, list(*T{b: c}))`},
		{src: `x is *T{a: [b]} && b`, want: `*T{a: list(b)}`},
		{src: `func() { if x is *T{a: 1} { } }`, want: `*T{a: 1}`},
		{src: `func() { if x is *T{} { } }`, want: `*T{}`},
		{src: `func() { if x is *a.T { a() } }`, want: `*a.T`},
		{src: `func() { for !(x is *T{a: *U{}}) { } }`, want: `*T{a: *U{}}`},

		// After is.
		{src: `x is []`, want: `list()`},
		{src: `x is [a, ...rest] && a > 1`, want: `list(a, rest(rest))`},
		{src: `x is T{a: [b]} && b`, want: `T{a: list(b)}`},
		{src: `x is T{}.a`, want: `T{}.a`},
		{src: `func() { if x is [a] { } }`, want: `list(a)`},
		{src: `func() { if x is [T{a: 1}] { } }`, want: `list(T{a: 1})`},
		{src: `func() { if (x is T{a: 1}) { } }`, want: `T{a: 1}`},
		{src: `func() { if x is a.B { c: for { } } }`, want: `a.B`},
		{src: `match x is a.B { true => 1, _ => 2 } + 1`, want: `a.B`},

		// In a header, its braces are not those of the block.
		{src: `func() { if x is T{a: 1} { } }`, want: `T{a: 1}`},
		{src: `func() { if x is T{} { } }`, want: `T{}`},
		{src: "func() { if x is T{\n// a\na: 1,\nb: U{c: d int},\n} {\n} }", want: `T{a: 1, b: U{c: var(d int)}}`},
		{src: `func() { for a && x is b.T[int]{} && c { } }`, want: `b.T[int]{}`},
		{src: `func() { for x is T{a: 1} || c { } }`, want: `T{a: 1}`},
		{src: `func() { for i := 0; x is T{a: 1}; i++ { } }`, want: `T{a: 1}`},
		{src: `func() { for ; x is T{}; { } }`, want: `T{}`},
		{src: `func() { for ; ; ok = x is T{a: 1} { } }`, want: `T{a: 1}`},
		{src: `func() { switch x is T{a: 1} { } }`, want: `T{a: 1}`},
		{src: `func() { if x is T{a: 1} == b { } }`, want: `T{a: 1}`},
		{src: `func() { if ok := x is T{a: 1}; ok { } }`, want: `T{a: 1}`},
		{src: `func() { if ok, n = x is T{}, 1; ok { } }`, want: `T{}`},
		{src: `func() { switch ok := x is T{a: 1}; { } }`, want: `T{a: 1}`},
		{src: `func() { for ok := x is T{a: 1}; ok; { } }`, want: `T{a: 1}`},
		{src: `func() { if c <- x is T{a: 1}; ok { } }`, want: `T{a: 1}`},
		{src: `if x is T{a: 1} { 1 } else { 2 }`, want: `T{a: 1}`},
		{src: `match x is T{a: 1} { true => 1, _ => 2 }`, want: `T{a: 1}`},

		// And here they are.
		{src: `func() { if x is T { }; f() }`, want: `T`},
		{src: `func() { if x is T { c: for { } } else { } }`, want: `T`},
		{src: `func() { for x is T { c: for { } }; f() }`, want: `T`},
		{src: `func() { for ; ; ok = x is T { }; f() }`, want: `T`},
		{src: `func() { for ok := func() bool { if x is T { }; return a }(); ok; { } }`, want: `T`},
		{src: `func() { if x is T { }; for y is U{a: 1} { } }`, want: `T`},
		{src: `func() { if match x is T { true => a, _ => b } { } }`, want: `T`},
		{src: `func() { if x is T { a: b(); for { continue a } } }`, want: `T`},
		{src: `func() { if x is T{ a: b(); for { break a } } }`, want: `T`},
		{src: `func() { if x is T{ a() } }`, want: `T`},
		{src: `func() { if x is T{} }`, want: `T`},
		{src: "func() {\nif x is T {\na\n}\nb()\n}", want: `T`},

		// Errors.
		{src: `match x { ([a]) => 1 }`, err: "2:11: " + parens},
		{src: `match x { (T{a: 1}) => 1 }`, err: "2:11: " + parens},
		{src: `match x { (T{a: b int}) => 1 }`, err: "2:11: " + parens},
		{src: `x is ([a])`, err: "2:6: " + parens},
		{src: `match x { Some(([a])) => 1 }`, err: "2:16: " + inAnother},
		{src: `match x { [(a, b)] => 1 }`, err: "2:12: " + inAnother},
		{src: `match x { [(a int)] => 1 }`, err: "2:12: " + inAnother},
		{src: `match x { [a b c] => 1 }`, err: "2:14: missing ',' in pattern"},
		{src: `match x { [1 => 1 }`, err: "2:14: expected ']', found '=>'"},
		{src: `match x { T{a: 1 => 1 }`, err: "2:18: expected '}', found '=>'"},
		{src: `match x { [a) => 1 }`, err: "2:13: expected ']', found ')'"},
		{src: `match x { T{a: } => 1 }`, err: "2:16: expected pattern, found '}'"},
		{src: `match x { T{a: , b: 1} => 1 }`, err: "2:16: expected pattern, found ','"},
		{src: `match x { Some(a, ...) => 1 }`, err: "2:19: " + dots},
		{src: `match (x, y) { (a, ...b) => 1 }`, err: "2:20: " + dots},
		{src: `match x { T{a: 1, ...} => 1 }`, err: "2:19: " + fields},
		{src: `match x { T{a: ...} => 1 }`, err: "2:16: " + fields},
		{src: `match x { ... => 1 }`, err: "2:11: expected operand, found '...'"},
		{src: `match x { T[int][1:]{} => 1 }`, err: "2:11: expected type of a struct"},
		{src: `func() { if x is T[1:2]{a: 1} { } }`, err: "2:18: expected type of a struct"},
		{src: `match x { []int{1} => 1 }`, err: "2:16: expected '=>', found '{'"},
		{src: "match x {\n[\n1\n] => 1\n}", err: "4:2: missing ',' before newline in pattern"},

		// Without its block, somebody is writing it.
		{src: "func() {\nif x is T{a}\nb()\n}", err: "3:13: expected '{', found newline"},
		{src: "func() {\nfor x is T{\na: 1,\n}\nb()\n}", err: "5:2: expected '{', found newline"},
		{src: "func() { if x is T{a: } }", err: "2:23: expected pattern, found '}'"},
	} {
		file := checkParse(t, tt.src, tt.err, true)
		if file == nil {
			continue
		}
		got := ""
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Arm:
				if got == "" {
					got = patternString(n.Patterns[0])
				}
			case *ast.IsExpr:
				if got == "" {
					got = patternString(n.Pattern)
				}
			}
			return true
		})
		if got != tt.want {
			t.Errorf("%s: the pattern is %s, want %s", tt.src, got, tt.want)
		}
	}
}

func TestParseTextPatterns(t *testing.T) {
	const (
		braces = "expected a value in the braces of a string: a brace is written {{"
		format = "a value in a pattern has no format: its type says how it is read, as in {n int}"
	)
	for _, tt := range []struct {
		src  string // an expression
		want string // the first pattern, as the parser understands it
		err  string
	}{
		{src: `match x { $"" => 1 }`, want: `text()`},
		{src: `match x { $"a" => 1 }`, want: `text()`},
		{src: `match x { $"{{a}}" => 1 }`, want: `text()`},
		{src: `match x { $"{a}" => 1 }`, want: `text(a)`},
		{src: `match x { $"{ a }/{b	int}" => 1 }`, want: `text(a, var(b int))`},
		{src: `match x { $"a {_} {_ int}" => 1 }`, want: `text(_, var(_ int))`},
		{src: `match x { $"{a b.C} {d []int} {e *f} {g map[string]int} {h chan int}" => 1 }`, want: `text(var(a b.C), var(d []int), var(e *f), var(g map[string]int), var(h chan int))`},
		{src: "match x { $`{a}\n{b int}` => 1 }", want: `text(a, var(b int))`},
		{src: `match x { $"{a}", $"{b}" => 1 }`, want: `text(a)`},
		{src: `match x { Some($"{a}!") => 1 }`, want: `Some(text(a))`},
		{src: `match (x, y) { ($"{a}", 1) => 1 }`, want: `tuple(text(a), 1)`},
		{src: `match x { [$"{a}", ...] => 1 }`, want: `list(text(a), rest)`},
		{src: `match x { T{A: $"{a int}"} => 1 }`, want: `T{A: text(var(a int))}`},
		{src: `x is $"{a}" && a != ""`, want: `text(a)`},
		{src: `func() { if x is $"{a int}" { } }`, want: `text(var(a int))`},
		{src: `x is T($"{a}")`, want: `T(text(a))`},

		// The checker says that these are no variables.
		{src: `match x { $"{a.b} {f(a)} {1} {a + 1} {(a)}" => 1 }`, want: `text(a.b, f(a), 1, a + 1, (a))`},
		{src: `match x { $"{$"{a}"}" => 1 }`, want: `text(value($"{a}"))`},

		{src: `match x { $"{is}" => 1 }`, err: "2:14: is is a keyword of goty, so it cannot be a name"},
		{src: `match x { $"{match int}" => 1 }`, err: "2:14: match is a keyword of goty, so it cannot be a name"},
		{src: `match x { $"{}" => 1 }`, err: "2:13: " + braces},
		{src: `match x { $"{:d}" => 1 }`, err: "2:13: " + braces},
		{src: `match x { $"{a:d}" => 1 }`, err: "2:15: " + format},
		{src: `match x { $"{a int:d}" => 1 }`, err: "2:19: " + format},
		{src: `match x { $"{a:?}" => 1 }`, err: "2:15: " + format},
		{src: `match x { $"{a int b}" => 1 }`, err: "2:20: expected '}' after a value in a string, found b"},
		{src: `match x { $"{a, b}" => 1 }`, err: "2:15: expected '}' after a value in a string, found ','"},
		{src: `match x { $"{a" => 1 }`, err: "2:13: this { in a string has no }"},
		{src: `match x { ($"{a}") => 1 }`, err: "2:11: a pattern cannot be in parentheses"},
		{src: `x is ($"{a}")`, err: "2:6: a pattern cannot be in parentheses"},
		{src: `match x { $"{a}" + "b" => 1 }`, err: "2:18: expected '=>', found '+'"},
		{src: `match x { $"{...a}" => 1 }`, err: "2:14: expected operand, found '...'"},
	} {
		file := checkParse(t, tt.src, tt.err, true)
		if file == nil {
			continue
		}
		got := ""
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.Arm:
				if got == "" {
					got = patternString(n.Patterns[0])
				}
			case *ast.IsExpr:
				if got == "" {
					got = patternString(n.Pattern)
				}
			}
			return true
		})
		if got != tt.want {
			t.Errorf("%s: the pattern is %s, want %s", tt.src, got, tt.want)
		}
	}
}

// patternString returns p as text, which tells what the parser has seen in it.
func patternString(p ast.Expr) string {
	parts := ""
	for i, part := range ast.PatternParts(p) {
		if i > 0 {
			parts += ", "
		}
		if lit, ok := p.(*ast.CompositeLit); ok {
			if kv, ok := lit.Elts[i].(*ast.KeyValueExpr); ok {
				parts += types.ExprString(kv.Key) + ": "
			}
		}
		parts += patternString(part)
	}
	switch p := p.(type) {
	case *ast.StringExpr:
		if !p.Pattern {
			return "value(" + types.ExprString(p) + ")"
		}
		return "text(" + parts + ")"
	case *ast.ListPattern:
		return "list(" + parts + ")"
	case *ast.TupleExpr:
		return "tuple(" + parts + ")"
	case *ast.CompositeLit:
		return types.ExprString(p.Type) + "{" + parts + "}"
	case *ast.CallExpr:
		return types.ExprString(p.Fun) + "(" + parts + ")"
	case *ast.PatternVar:
		return "var(" + types.ExprString(p) + ")"
	case *ast.RestPattern:
		switch {
		case p.Type != nil:
			return "rest(" + p.Name.Name + " " + types.ExprString(p.Type) + ")"
		case p.Name != nil:
			return "rest(" + p.Name.Name + ")"
		}
		return "rest"
	}
	return types.ExprString(p)
}

func TestFormatListAndStructPatterns(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{"x := match s { [ ]=>1,[a,\"b\" ,... ]=>2,[ ... rest,c  int, ]=>3,[...r  []int]=>4 }",
			"x := match s { [] => 1, [a, \"b\", ...] => 2, [...rest, c int] => 3, [...r []int] => 4 }"},
		{"x := match s { T{ }=>1,T{a:1,b :[c,d  int], }=>2,a.T[int]{ a : Some( b  int ) }=>3 }",
			"x := match s { T{} => 1, T{a: 1, b: [c, d int]} => 2, a.T[int]{a: Some(b int)} => 3 }"},
		{"x := match s {\n[]=>1\n[a, b]=>2\nT{a:b}=>3}", "x := match s {\n\t[]      => 1,\n\t[a, b]  => 2,\n\tT{a: b} => 3,\n}"},
		{"x := match s {\n\t[\n\t\t1, // one\n\t\t...rest,\n\t] => 1,\n\tT{\n\t\ta:   1, // a\n\t\tbcd: 2,\n\t} => 2,\n}", ""},
		{"match (x, y) { ([a],T{ }) => 1 }", "match (x, y) { ([a], T{}) => 1 }"},
		{"if x is [ a,... ]&&a>1 {\n}", "if x is [a, ...] && a > 1 {\n}"},
		{"x := match s { * T{ }=>1,*T{a:* b.U[int]{ c :1}, d:e  *f}=>2 }", "x := match s { *T{} => 1, *T{a: *b.U[int]{c: 1}, d: e *f} => 2 }"},
		{"x := match s {\n*T{a:b}=>1\n*T=>2}", "x := match s {\n\t*T{a: b} => 1,\n\t*T       => 2,\n}"},
		{"if (x is  * T{a:1}) && b {\n}", "if (x is *T{a: 1}) && b {\n}"},
		{"if (x is *T{a: 1}) {\n}", "if x is *T{a: 1} {\n}"},
		{"if (x is [a]) {\n}", "if x is [a] {\n}"},
		{"if (x is T{a:1}) {\n}", "if x is T{a: 1} {\n}"},
		{"if (x is T[int]{a: 1} && c) {\n}", "if x is T[int]{a: 1} && c {\n}"},
		{"for ((x is a.T{})) {\n}", "for x is a.T{} {\n}"},
		{"for i := 0; (x is T{a: 1}); i++ {\n}", "for i := 0; x is T{a: 1}; i++ {\n}"},
		{"switch (x is T{ a:1 }) {\n}", "switch x is T{a: 1} {\n}"},
		{"y := if (x is T{a: 1}) { 1 } else { 2 }", "y := if x is T{a: 1} { 1 } else { 2 }"},
		{"y := match (x is T{a: 1}) { true => 1, _ => 2 }", "y := match x is T{a: 1} { true => 1, _ => 2 }"},
		{"y := match x { a if (x is T{a: 1}) => 1 }", "y := match x { a if x is T{a: 1} => 1 }"},
		{"if x is T{\n// a\na:1,\n} {\n}", "if x is T{\n\t// a\n\ta: 1,\n} {\n}"},
		{"if x is T{a: U{1}}==b {\n}", "if x is T{a: U{1}} == b {\n}"},
		// These need them.
		{"if (T{1} is U{a: 1}) {\n}", ""},
		{"if (x is T{a: 1} && y == U{1}) {\n}", ""},
		{"if (x is T{a: 1}.b) {\n}", ""},
		{"y := x is T{a: 1}", ""},
		// The strings stay as they are.
		{"x := match s { $\"{a}/{ b  int }\"=>1,[$\"{a}\",... ]=>2,Some( $\"{a}\" )=>3 }",
			"x := match s { $\"{a}/{ b  int }\" => 1, [$\"{a}\", ...] => 2, Some($\"{a}\") => 3 }"},
		{"x := match s {\n$\"{a}\"=>1\n\"b\", $\"{c}//\"=>2}", "x := match s {\n\t$\"{a}\"        => 1,\n\t\"b\", $\"{c}//\" => 2,\n}"},
		{"if (s is $\"{a}!\")&&a!=\"\" {\n}", "if (s is $\"{a}!\") && a != \"\" {\n}"},
		{"if (s is $\"{a}!\") {\n}", "if s is $\"{a}!\" {\n}"},
	} {
		checkFormatted(t, tt.src, tt.want)
	}
}

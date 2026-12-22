package lsp

import (
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/transpile"
)

func TestKeywordsAt(t *testing.T) {
	// in is a function with a body.
	in := func(body string) string {
		return "package p\n\nfunc f(x, y int, s Shape) (int, error) {\n\t" + body + "\n}\n\nfunc after() {}\n"
	}
	for _, c := range []struct {
		src  string // | is the cursor
		want string
	}{
		// Declarations.
		{"package p\n\ne|", "enum"},
		{"package p\n\nen|\n", "enum"},
		{"package p\n\nen|\n\nfunc f() {}\n", "enum"},
		{"package p\n\nen|um\n\nfunc f() {}\n", "enum"},
		{"package p\n\nen| Level { A, B }\n", "enum"},
		{"package p\n\nfunc f() {}\n\nen|\n\ntype T int\n", "enum"},
		{"package p\n\n// E is one.\nen|\n", "enum"},
		{"package p\n\n@[flag]\nen|\n", "enum"},
		{"package p\n\n@[flag] en|\n", "enum"},
		{"package p\n\nenum A { B }\n\nen|\n\nenum C { D }\n", "enum"},
		{"package p\n\ntype T struct {\n\tx int\n\n\nen|\n", ""},
		{"package p\n\ntype en|\n", ""},
		{"package p\n\nvar en|\n", ""},
		{"package p\n\nvar x en|\n", ""},
		{"package p\n\nvar (\n\ten|\n)\n", ""},
		{"package p\n\nfunc en|\n", ""},
		{"package p\n\nenum A { en| }\n", ""},
		{"package p\n\n// en|\n", ""},
		{"package p\n\nm|", ""},
		{"package p\n\ni|", ""},
		{"package en|\n", ""},

		// Statements.
		{in("e|"), "errdefer"},
		{in("err|"), "errdefer"},
		{in("Err|"), "errdefer"},
		{in("errd|\n\treturn 1, nil"), "errdefer"},
		{in("f := g()?\n\terrd|\n\tf.x()"), "errdefer"},
		{in("errd| f()"), "errdefer"},
		{in("err|defer f()"), "errdefer"},
		{in("if x == 1 {\n\t\terrd|\n\t}"), "errdefer"},
		{in("if x == 1 { errd| }"), "errdefer"},
		{in("if x == 1 {\n\t\terrd|"), "errdefer"},
		{in("for {\n\t\terrd|\n\t}"), "errdefer"},
		{in("switch x {\n\tcase 1:\n\t\terrd|\n\t}"), "errdefer"},
		{in("a(func() error {\n\t\terrd|\n\t})"), "errdefer"},
		{in("a(y => {\n\t\terrd|\n\t})"), "errdefer"},
		{in("match s {\n\t\tShape.Empty => { errd| }\n\t}"), "errdefer"},
		{"package p\n\nfunc f() (n int, err error) {\n\terrd|\n}\n", "errdefer"},
		{"package p\n\nfunc f() {\n\terrd|\n}\n", ""},
		{"package p\n\nfunc f() (error, int) {\n\terrd|\n}\n", ""},
		{in("a(func() {\n\t\terrd|\n\t})"), ""},
		{in("a(func() {})\n\terrd|"), "errdefer"},
		{in("x := errd|"), ""},
		{in("x.errd|"), ""},
		{in("return errd|"), ""},
		{in("a(errd|)"), ""},
		{in("if errd| {\n\t}"), ""},
		{in("a(); errd|"), "errdefer"},
		{in("switch x {\n\tcase 1: errd|\n\t}"), "errdefer"},
		{in("a() errd|"), ""},
		{in("x = if y == 1 { 1 } else { 2 } errd|"), ""},
		{in("// errd|"), ""},
		{in("us|"), "use"},
		{in("u|\n\treturn 1, nil"), "use"},
		{in("us| f := g()"), "use"},
		{in("for {\n\t\tus|\n\t}"), "use"},
		{in("switch x {\n\tcase 1: us|\n\t}"), "use"},
		{in("a(() => { us| })"), "use"},
		{"package p\n\nfunc f() {\n\tus|\n}\n", "use"},
		{"package p\n\nus|\n", ""},
		{in("x := us|"), ""},
		{in("x.us|"), ""},
		{in("a() us|"), ""},
		{in("use us| := g()"), ""},
		{in("x = \"errd|\""), ""},
		{in("a|"), "assert"},
		{in("ass| x == 1"), "assert"},
		{in("x = ass|"), ""},

		// Where there can be a value.
		{in("m|"), "match"},
		{in("ma|\n\treturn 1, nil"), "match"},
		{in("ma| s {\n\t}"), "match"},
		{in("x = ma|"), "match"},
		{in("var x = ma|"), "match"},
		{in("var x int = ma|\n\tx++"), "match"},
		{in("x := ma|\n\tx++"), "match"},
		{in("return ma|"), "match"},
		{in("return 1, ma|"), "match"},
		{in("a(ma|)"), "match"},
		{in("a(1, ma|"), "match"},
		{in("a(n: ma|)"), "match"},
		{in("x = 1 + ma|"), "match"},
		{in("x = !ma|"), "match"},
		{in("x = T{a: ma|}"), "match"},
		{in("x = []int{ma|}"), "match"},
		{in("x = a[ma|]"), "match"},
		{in("x = y ?? ma|"), "match"},
		{in("x = if y == 1 { ma| } else { 2 }"), "match"},
		{in("x = match s { Shape.Empty => ma| }"), "match"},
		{in("a(y => ma|)"), "match"},
		{in("x = $\"{ma|}\""), "match"},
		{"package p\n\nvar x = ma|\n", "match"},
		{"package p\n\nfunc f(x int = ma|) {}\n", "match"},
		{in("var ma|"), ""},
		{in("var x ma|"), ""},
		{in("x.ma|"), ""},
		{in("x = y.(ma|)"), ""},
		{in("goto ma|"), ""},
		{in("type ma| int"), ""},
		{in("x = func(ma| int) {}"), ""},
		{in("x = match s { ma| }"), ""},
		{"package p\n\nfunc f(ma|) {}\n", ""},
		{"package p\n\nfunc f() ma| {}\n", ""},
		{"package p\n\ntype T struct {\n\tma|\n}\n", ""},

		{in("x = i|"), "if"},
		{in("return i|"), "if"},
		{in("a(i|)"), "if"},
		{in("x = match s { Shape.Empty => i| }"), "if"},
		{in("i|"), ""}, // the one of Go, which gopls offers
		{in("x = i|f y == 1 { 1 } else { 2 }"), "if"},
		{in("x = if y == 1 { 1 } e|"), "else"},
		{in("x = if y == 1 { 1 } el| { 2 }"), "else"},
		{in("x = if y == 1 { 1 } else if y == 2 { 3 } el|"), "else"},
		{in("a(if y == 1 { 1 } el|)"), "else"},
		{in("x = if y == 1 { el| }"), ""},

		{in("x = g|"), "go"},
		{in("x, y := g|"), "go"},
		{in("x, y := g|(a(), b())?"), "go"},
		{in("return g|"), "go"},
		{in("a(g|)"), "go"},
		{in("a(n: g|)"), "go"},
		{in("x = match s { Shape.Empty => g| }"), "go"},
		{in("a(() => g|)"), "go"},
		{in("g|"), ""}, // the one of Go
		{in("if y == 1 { g| }"), ""},
		{in("switch y {\n\tcase 1: g|\n\t}"), ""},
		{in("g| a()"), ""},
		{in("var g|"), ""},
		{in("x := g| for _, y := range xs { y }"), "go"},
		{in("x := g|(8) for _, y := range xs { y }"), "go"},
		{in("g| for _, y := range xs { y }"), ""},

		{in("x := go f|"), "for"},
		{in("x := go(8) f|"), "for"},
		{in("x := go f| _, y := range xs { y }"), "for"},
		{in("go f|"), "for"},
		{in("go(8) f|\n\tx = 1"), "for"},
		{in("return go f|"), "for"},
		{in("f|"), ""}, // the one of Go
		{in("x = f|"), ""},
		{in("x := go for f|"), ""},
		{in("x := go for _, e| := range xs { 1 }"), ""},
		{in("x := go for _, y := range xs { m| }"), "match"},
		{in("x := go for _, y := range xs { return i| }"), "if"},
		{in("go for _, y := range xs { errd| }"), "errdefer"},
		{in("go for _, y := range xs { u| }"), "use"},

		// After a pattern.
		{in("x = match s {\n\t\tShape.Circle(r) i|\n\t}"), "if"},
		{in("x = match s {\n\t\tShape.Circle(r) i| => 1\n\t\tShape.Empty => 2\n\t}"), "if"},
		{in("x = match s {\n\t\tShape.Rect, Circle i| => 1\n\t}"), "if"},
		{in("x = match s { i| }"), ""},

		// After an operand.
		{in("if s i|"), "is in"},
		{in("if s i| {\n\t}"), "is in"},
		{in("if s i|s Circle {\n\t}"), "is in"},
		{in("if s is| {\n\t}"), "is"},
		{in("if s in| {\n\t}"), "in"},
		{in("if !x && s i| {\n\t}"), "is in"},
		{in("if s i| && x == 1 {\n\t}"), "is in"},
		{in("if x := a(); x i| {\n\t}"), "is in"},
		{in("ok := s.a.b i|"), "is in"},
		{in("ok := a(1) i|"), "is in"},
		{in("ok := a()? i|\n\tok = true"), "if is in"}, // the context of the error can be an if
		{in("a()? i|"), "if is in"},
		{in("ok := a[1] i|"), "is in"},
		{in("ok := 1 i|"), "is in"},
		{in("ok := \"a\" i|"), "is in"},
		{in("return s i|"), "is in"},
		{in("a(s i|)"), "is in"},
		{in("a(s i|"), "is in"},
		{in("for x < 1 && s i| {\n\t}"), "is in"},
		{in("for s.a i| {\n\t}"), "is in"},
		{in("x = match s { l if l i| => 1 }"), "is in"},
		{in("x = if s i| { 1 } else { 2 }"), "is in"},
		{in("a(s => s i|)"), "is in"},
		{in("for s i| {\n\t}"), "is?"},
		{in("for s i|"), "is?"},
		{in("for s, t i|"), ""},
		{in("var s i|"), ""},
		{in("s\n\ti|"), ""},
		{in("a(s, func(x i|))"), ""},
		{in("if s.i| {\n\t}"), ""},
		{"package p\n\nfunc f(x i|) {}\n", ""},
		{"package p\n\nfunc f(x, y i|", ""},
		{"package p\n\nfunc (x i|) f() {}\n", ""},
		{"package p\n\nfunc f[T i|]() {}\n", ""},
		{"package p\n\nfunc f() i|\n", ""},
		{"package p\n\ntype T i|\n", ""},
		{"package p\n\ntype T struct {\n\tx i|\n}\n", ""},
		{"package p\n\nenum A {\n\tB(x i|)\n}\n", ""},

		{in("for x := 0; s i|; x++ {\n\t}"), "is in"},
		{in("for x := 0; x < 1 && s i|; x++ {\n\t}"), "is in"},
		{in("for ; s i|; {\n\t}"), "is in"},
		{in("x = if y == 1 { 1 } else i|"), "if"},
		{in("match i|"), "if"},
		{in("match i| {\n\t}"), "if"},
		{in("x = s.match i|"), "is in"},
		{in("assert i|"), "if"},
		{in("assert s i|"), "is in"},
		{in("a(() i| => 1)"), ""},

		// Where there is another name.
		{in("er|r := a()"), ""},
		{in("m| := 1"), ""},
		{in("x, m| := 1, 2"), ""},
		{in("m|, x := 1, 2"), ""},
		{in("m| = 1"), "match"},
		{in("for i| := 0; i < 1; i++ {\n\t}"), ""},
		{in("for _, m| := range xs {\n\t}"), ""},
		{in("if m|, ok := a(); ok {\n\t}"), ""},
		{in("e|: for {\n\t}"), ""},
		{in("a((i| int) => 1)"), ""},
		{in("a(i| => 1)"), ""},
		{"package p\n\ntype Box[i| any] struct{}\n", ""},
		{"package p\n\n@[e|]\nenum A { B }\n", ""},
		{"package p\n\n@[flag, e|]\nenum A { B }\n", ""},
		{in("x = match s { Shape.i| => 1 }"), ""},
		{in("x = match s { Shape.Circle(m|) => 1 }"), ""},
		{in("ok := s is m|"), ""},
		{in("ok := s is Shape.Circle(m|)"), ""},
		{in("ok := s is Shape.Circle(i|)"), ""},
		{in("ok := s is Shape.Circle(x) && m|"), "match"},

		// An arm and a lambda without braces have a value, and not a statement.
		{in("match s { Shape.Circle(x) => e| }"), ""},
		{in("a(() => e|)"), ""},
		{in("x = if y == 1 { 1 }\n\te|"), "errdefer"},

		// Nothing is written.
		{in("|"), ""},
		{in("x |"), ""},
		{in("x = |"), ""},
	} {
		before, after, _ := strings.Cut(c.src, "|")
		start, end := len(before), len(before)
		for start > 0 && isNameByte(before[start-1]) {
			start--
		}
		src := before + after
		for end < len(src) && isNameByte(src[end]) {
			end++
		}
		for _, name := range []string{"/x/x_test.gty", "/x/x.gty"} {
			want := c.want
			if want == "assert" && name == "/x/x.gty" {
				want = "" // it is only for the tests
			}
			var got []string
			for _, k := range keywordsAt(name, transpile.Parse(token.NewFileSet(), name, []byte(src)), start, end, before[start:]) {
				if k.unlikely {
					k.name += "?"
				}
				got = append(got, k.name)
				if x := src[k.before[0]:k.before[1]]; k.before[1] > 0 && !strings.HasPrefix(src[k.before[0]:start], x) {
					t.Errorf("%s in %q: the operand is %q", k.name, c.src, x)
				}
			}
			if got := strings.Join(got, " "); got != want {
				t.Errorf("in %s, %q: %q, want %q", name, c.src, got, want)
			}
		}
	}
}

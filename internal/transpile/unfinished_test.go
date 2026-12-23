package transpile_test

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestUnfinished checks that code that somebody has not finished does not hide
// from gopls what comes next, in the translation for the editor.
func TestUnfinished(t *testing.T) {
	const enums = "enum Level { Debug, Info }\n\n"
	const patch = "type P struct {\n\tA? int\n\tB? int\n}\n\n"
	for _, src := range []string{
		// Enums.
		"enum E {}",
		"enum E {\n\tA(r)\n\tB\n}",
		"enum E {\n\tA(r, b\n\tB\n}",
		"enum E {\n\tA(r float64\n\tB(\n}",
		"enum E {\n\tA(r float64,\n\tB\n}",
		"enum E {\n\tA(r []\n\tB\n}",
		"enum E {\n\tA(r.)\n\tB = \n}",
		"enum E {\n\tA(r struct {\n}",
		"enum E {\n\tA(",
		"enum E {\n\tA,\n",
		"enum E",
		"enum E error {}",
		"enum E error {\n\tA(r int)\n\tB\n}",
		"enum E error {\n\tA(r int) =\n\tB = \"b\"\n}",
		"enum E error {\n\tA(r int) = $\"{r.} {}\"\n\tB = \n}",
		"enum E error {\n\tA(r int) = $\"{r\n\tB = \"b\"\n}",
		"enum E error {\n\tA(r int = \"a\"\n\tB = \"b\"\n}",
		"enum E error {\n\tA(r int) = \"a\"\n\tB( = \"b\"\n}",
		"enum E error {\n\tA(r int) = \"a",
		"enum E error",

		// Fields that can be absent.
		"type P struct {\n\tA?\n\tB int\n}",
		"type P struct {\n\tA? \n}",
		"type P struct {\n\tA? []\n\tB? int `json:\"b\"`\n}",
		"type P struct {\n\tA? struct {\n\t\tB?\n\t}\n}",
		patch + "func f(p P) {\n\t{\n\t\tp.A =\n\t}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\t{\n\t\tp.A = // it\n\t}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\t{\n\t\tp.A, p.B = 1,\n\t}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\t{\n\t\tp.A, p.B =\n\t}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\t{\n\t\tp.A ??=\n\t}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\t{\n\t\t_ = p.A ??\n\t}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\tif p.A = ; p.B > 1 {}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\tq := P{A: p.}\n\tlast(q)\n}",
		patch + "func f(p P) {\n\tq := P{A}\n\tlast(q)\n}",
		patch + "func f(p P) {\n\tif p is P{A: } {}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\tif p is P{A: a, } { last(a) }\n\tlast(p)\n}",
		patch + "func f(p P) {\n\tif p is P{A} {}\n\tlast(p)\n}",
		patch + "func f(p P) {\n\tx := match p {\n\t\tP{A: } => 1\n\t\tP{A: a} =>\n\t\t_ => 3\n\t}\n\tlast(x)\n}",

		// Statements, which go before another one.
		"func f(n int) {\n\tx := if n > 0 { } else { 1 }\n\tlast(x)\n}",
		"func f(n int) {\n\tx := if n > 0 { 1 } else {}\n\tlast(x)\n}",
		"func f(n int) {\n\tx := if n > 0 { 1 }\n\tlast(x)\n}",
		"func f(n int) {\n\tx := if { 1 } else { 2 }\n\tlast(x)\n}",
		enums + "func f(l Level) {\n\tx := match l {\n\t\tLevel.Debug => ,\n\t\tLevel.Info => 1,\n\t}\n\tlast(x)\n}",
		enums + "func f(l Level) {\n\tx := match l {\n\t\tLevel.Debug\n\t}\n\tlast(x)\n}",
		enums + "func f(l Level) {\n\tx := match l {}\n\tlast(x)\n}",
		enums + "func f(l Level) {\n\tx := match l {\n\t\tLevel.Debug => {}\n\t\tLevel.Info => {\n\t\t\treturn\n\t\t}\n\t}\n\tlast(x)\n}",
		enums + "func f(l Level, n int) {\n\tmatch l {\n\t\tLevel.Debug => n =\n\t\tLevel.Info => n +=\n\t}\n\tlast(n)\n}",
		enums + "func f(l Level, n int) {\n\tmatch l {\n\t\tLevel.Debug => n = ,\n\t\t_ => n.x++,\n\t}\n\tlast(n)\n}",
		enums + "func f(l Level, n int, m map[int]int) error {\n\tmatch l {\n\t\tLevel.Debug => m[g(1)?] = ,\n\t\t_ => m[1] ??= ,\n\t}\n\tlast(n)\n}\n\nfunc g(n int) (int, error)",
		"func f(v any) {\n\tx := match v {\n\t\t*strings. => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\t* => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\t*Us => 1\n\t\t[]Us => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\t[]\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\tmap[string] => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\tmap[ => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\tchan => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\tint, => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\tint, st => 1\n\t\t*Us, *strings.Bu => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\tint\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\tint if => 1\n\t\tstring\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\t(int) => 1\n\t\t(*Us => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(v any) {\n\tx := match v {\n\t\tstruct{ => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(v any, n int) {\n\tx := match (v, n) {\n\t\t(Us, 1) => 1\n\t\t(*Us, => 2\n\t\t(int, 2) => 3\n\t\t(_, st) => 4\n\t}\n\tlast(x)\n}",
		"enum O { A(x any), B }\n\nfunc f(o O) {\n\tx := match o {\n\t\tO.A(Us) => 1\n\t\tO.A(*Us => 2\n\t\tO.A([] => 3\n\t}\n\tlast(x)\n}",
		enums + "func f(l Level, n int) {\n\tx := match l {\n\t\tLevel.Debug => 1 + ,\n\t\t_ => -,\n\t}\n\tlast(x)\n}",
		"func f(n int) {\n\tx := if n > 1 { n + } else { 1 }\n\tlast(x)\n}",
		"func f(n int) {\n\tx := if n > { 1 } else { n * }\n\tlast(x)\n}",
		"func f(p *int) {\n\tif x := p ?? 1 +; x > {\n\t\tx = 1\n\t}\n\tlast(p)\n}",
		"func f(p *int, n int) {\n\tx := if n > 1 { p ?? 1 + } else { p ?? *p - - }\n\tlast(x)\n}",
		enums + "func f(l Level, n int, c chan int) {\n\tmatch l {\n\t\tLevel.Debug => n = 1 + ,\n\t\t_ => c <- ,\n\t}\n\tlast(n)\n}",
		enums + "func f(l Level, s string) {\n\tmatch l {\n\t\tLevel.Debug => s = \"a,\n\t\t_ => s = $\"a{\n\t}\n\tlast(s)\n}",
		enums + "func f(l Level, n int) {\n\tmatch l {\n\t\tLevel.Debug => n := 1,\n\t\t_ => n, n = 1, 2,\n\t}\n\tlast(n)\n}",
		enums + "func f(l Level, n int) {\n\tx := match l {\n\t\tLevel.Debug => n++,\n\t\t_ => n = 1,\n\t}\n\tlast(x)\n}",
		"func f(s []int) {\n\tx := match s {\n\t\t[] => 1\n\t\t[a, => 2\n\t}\n\tlast(x)\n}",
		"func f(s []int) {\n\tx := match s {\n\t\t[a, ..., => a\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"func f(s []int) {\n\tx := match s {\n\t\t[a, ...rest\n\t}\n\tlast(x)\n}",
		"func f(p P) {\n\tx := match p {\n\t\tP{} => 1\n\t\tP{A: } => 2\n\t}\n\tlast(x)\n}\n\ntype P struct { A int }",
		"func f(p P) {\n\tx := match p {\n\t\tP{A} => 1\n\t\tP{A: 1, B => 2\n\t}\n\tlast(x)\n}\n\ntype P struct { A int }",
		"func f(p P) {\n\tx := match p {\n\t\tP{A: 1, } if => 1\n\t\tP{}\n\t}\n\tlast(x)\n}\n\ntype P struct { A int }",
		"func f(s []int) {\n\tif s is [ {\n\t}\n\tlast(s)\n}",
		"func f(s []int) {\n\tx := s is [1,\n\tlast(x)\n}",
		"func f(s []int) {\n\tif s is [a, {\n\t}\n\tlast(s)\n}",
		"func f(s []int) {\n\tif s is [a, ...rest {\n\t}\n\tlast(s)\n}",
		"func f(s []int) {\n\tx := s is [1, \t// the first\n\tlast(x)\n}",
		"type P struct{ A int }\n\nfunc f(p P) {\n\tx := match p {\n\t\tP{A: 1, \n\t\tP{A: 2} => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct{ A int }\n\nfunc f(p P) {\n\tx := match p {\n\t\tP{\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\tP{} => 1\n\t\tP{A: } => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\tP{A => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\tP{A: 1, \n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\tP{V: O. => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\tP{V: O.A( => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\tO.A(x, => 1\n\t\tO. => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\t$\"/a/{ => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\t$\"/a/{id => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\tP{Next: P{A: a, => a\n\t\tP{Next: => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\tP{A: 1} if => 1\n\t\tP{}\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any) {\n\tx := match v {\n\t\t(P{A: a}, => 1\n\t\tP{A: a} => a\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(p *P) {\n\tx := match p {\n\t\tP{} => 1\n\t\tP{A: } => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(p *P) {\n\tx := match p {\n\t\tnil\n\t\tP{A => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(p *P) {\n\tx := match p {\n\t\tP{Next: P{ => 1\n\t\t_ => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(p *P) {\n\tx := match p {\n\t\tP{Next: P{A: a, => a\n\t\tnil => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(p *P) {\n\tx := match p {\n\t\t!nil => 1\n\t\tP => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(p *P) {\n\tx := match p {\n\t\tP{A: 1, \n\t\tnil => 2\n\t}\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif v is O.A( {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P) {\n\tx := v is O.A(x\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P) {\n\tx := v is $\"/a/{id\n\tlast(x)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif v is P{A: 1} {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif v is P{A: 1, B} {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif v is P{A: } && p != nil {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif v is P{A: a} && {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif p is P{A: 1} {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif p is P{Next: P{A: }} {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif err is F{A: } {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif v is $\"/a/{id\" {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif (v is P{}) {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif (p is P{}) {\n\t}\n\tlast(p)\n}",
		"type P struct {\n\tA int\n\tV any\n\tNext *P\n}\n\nenum O { A(x int), B }\n\nfunc f(v any, p *P, err error) {\n\tif p is P{V: O.} {\n\t}\n\tlast(p)\n}",
		"enum O { A(x int), B }\n\nfunc f(o O) {\n\tx := o is O.A(x\n\tlast(x)\n}",
		enums + "func f(l Level, s []int) {\n\tx := match (l, s) {\n\t\t(Level.Debug, => 1\n\t\t(_, [1, => 2\n\t\t(_, _) if => 2\n\t}\n\tlast(x)\n}",
		"enum O { A(x int), B }\n\nfunc f(o O) {\n\tx := match o {\n\t\tO.A( => 1\n\t\tO.A(x => 1\n\t\tO.A(x, => 1\n\t}\n\tlast(x)\n}",
		"enum O { A(x int), B }\n\nfunc f(o O) {\n\tif o is O.A( {\n\t}\n\tif o is O.A(x {\n\t}\n\tlast(o)\n}",
		"func f(p P) {\n\tif (p is P{A: }) {\n\t}\n\tlast(p)\n}\n\ntype P struct { A int }",
		"func f(p P) {\n\tif p is P{A: 1} {\n\t}\n\tlast(p)\n}\n\ntype P struct { A int }",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{ => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{}\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{}\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{id\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id }\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{id }\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id time.\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{id time.\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id time.}\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{id time.}\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id int => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id []}\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{id []}\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{n.}\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{n.}\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id}{\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{id}{\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a/{id}{name}\" => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{id}{name}\" {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t\"a\" => 1\n\t\t$\"/a => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tx := s is $\"/a/{id }\"\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tx := s is $\"/a/{id\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tif s is $\"/a/{id int}/\" && id. > 1 {\n\t}\n\tlast(s)\n}",
		"func f(s string, n int) {\n\tx := match (s, n) {\n\t\t($\"a{\", 1) => 1\n\t\t($\"a{b }\", => 2\n\t\t(_, _) => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tx := match []string{s} {\n\t\t[$\"a{b }\", ...] => 1\n\t\t[$\"a{b, ...] => 2\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tx := match s {\n\t\t$`a\n{b }\n` => 1\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string, n int) {\n\tx := match n {\n\t\t$\"a{b}\" => 1\n\t\t$\"a{b int}\" => b\n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func g() (int, error)\n\nfunc f() error {\n\tx := g()? \"a\n\tlast(x)\n\treturn nil\n}",
		"func g() (int, error)\n\nfunc f() error {\n\tx := g()? \"a\\\n\tlast(x)\n\treturn nil\n}",
		"func g() (int, error)\n\nfunc f() error {\n\tx := g()? $\"a {\n\tlast(x)\n\treturn nil\n}",
		"func f(n int) {\n\tx := $\"a {} {n}\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"\n\t\ta\n\t\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"\n\t\ta\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"a\n\t\tb\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"a\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"\n\t\ta\n        b\n\t\t\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\t\ta {}\n\t\t{n}\n\t\t\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\t\ta {n.}\n\t\t{n:}\n\t\t\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\t\ta {n\n\t\t\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\t\ta {\n\t\t\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\t\ta {n\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\t\ta {n}\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\t\ta {n:\n\t\t\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\t\ta {n\n\t\tb\n\n\t\t\"\"\"\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\n\t\ta {\n\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"\n\n\t\ta\n\n\t\t\tb\n\tlast(x)\n}",
		"func f(n int) {\n\tx := \"\"\"\n\t\ta\n\t\t\"\"\"\n\ty := $\"\"\"\n\t\ta {n\n\n\t\tb {n\n\tlast(x)\n}",
		"func f(n int) {\n\tx := $\"\"\"\n\tlast(x)\n}",
		"func f(s string) {\n\tx := match s {\n\t\t$\"\"\"\n\t\t\ta {b }\n\t\t\t\"\"\" => 1\n\t\t\"\"\"\n\t\t\ta\"\"\" => \n\t\t_ => 3\n\t}\n\tlast(x)\n}",
		"func f(s string) {\n\tif s is $\"\"\"\n\t\ta {b time.}\n\t\t\"\"\" {\n\t}\n\tlast(s)\n}",
		"func f(n int) {\n\tx := $\"a {n\n\tlast(x)\n}",
		"type DB struct{}\n\nfunc (DB) Query(query string, args ...any) int { return 0 }\n\nfunc f(db DB, n int) {\n\tx := db.Query($\"a = {n:\")\n\tlast(x)\n}",
		"type DB struct{}\n\nfunc (DB) Query(query string, args ...any) int { return 0 }\n\nfunc f(db DB, n int) {\n\tx := db.Query($\"a = {n:?\")\n\tlast(x)\n}",
		"type DB struct{}\n\nfunc (DB) Query(query string, args ...any) int { return 0 }\n\nfunc f(db DB, n int) {\n\tx := db.Query($\"a = {n:$\")\n\tlast(x)\n}",
		"type DB struct{}\n\nfunc (DB) Query(query string, args ...any) int { return 0 }\n\nfunc f(db DB, n int) {\n\tx := db.Query($\"a = {:?}\")\n\tlast(x)\n}",
		"type DB struct{}\n\nfunc (DB) Query(query string, args ...any) int { return 0 }\n\nfunc f(db DB, n int) {\n\tx := db.Query($\"a = {n:?} {n:$} {n}\")\n\tlast(x)\n}",
		"type DB struct{}\n\nfunc (DB) Query(query string, args ...any) int { return 0 }\n\nfunc f(db DB, n int) {\n\tx := db.Query($\"a = {n:?} '{n:?}'\", n)\n\tlast(x)\n}",
		"func g(f func(int) int) int\n\nfunc f() {\n\tx := g((a) => )\n\tlast(x)\n}",
		"func g(a int, b int = ) int\n\nfunc f() {\n\tx := g(1)\n\tlast(x)\n}",
		"func f(p *int) {\n\tif p == nil {\n\t\tp ??= \n\t}\n\tlast(p)\n}",
		"func f(p *int) {\n\tif p == nil {\n\t\tp ??= p.\n\t}\n\tlast(p)\n}",
		"func f(p *int) {\n\tif p ??= ; p != nil {\n\t}\n\tlast(p)\n}",
		"func f(m map[string]int) {\n\tm[] ??= 1\n\tlast(m)\n}",
		"func f(m map[string]int) {\n\tm[\"a\"] ??= \"a\n\tlast(m)\n}",
		"func f(p, q *int) {\n\tp, q ??= p\n\tlast(p)\n}",
		"func f(p, q *int) {\n\tp, q ??= p ?? q, if p == q { p } else { q }\n\tlast(p)\n}",
		"func f(p, q *int) {\n\tif p == nil {\n\t\tp, q ??= p, \n\t}\n\tlast(p)\n}",
		"func f(p *P) {\n\tx := p. ?? 1\n\tlast(p)\n}\n\ntype P struct { A *int }",
		"func f(p *P) {\n\tif p. ?? true {\n\t}\n\tlast(p)\n}\n\ntype P struct { A *int }",
		"func f(p *P) {\n\tif p?. ?? true {\n\t}\n\tlast(p)\n}\n\ntype P struct { A *int }",
		"func f(p *P) {\n\tp. ??= 1\n\tlast(p)\n}\n\ntype P struct { A *int }",
		"func f(n int) error {\n\terrdefer\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) error {\n\terrdefer n\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) error {\n\terrdefer func() {\n\t}\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) error {\n\terrdefer func() {\n\t\tn.\n\t}()\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) {\n\terrdefer last(n)\n\tlast(n)\n}",
		"func f(n int) error {\n\terrdefer (n)\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) error {\n\terrdefer (() => { n. })()\n\tlast(n)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int) error {\n\tif n > 0 {\n\t\tx, y := go (g(n), g(n)\n\t}\n\tlast(n)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int) error {\n\tx, y := go (g(n), )?\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int) error {\n\tx, y := go (g(n), g)?\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int) error {\n\tx := go (g(n), n)?\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int) error {\n\tx, y := go (g(n), g(n.a))? $\"a {\"\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int) {\n\tx := go (g(n))\n\tlast(x)\n}",
		"func f(n int) {\n\tx := go ()\n\tlast(x)\n}",
		"func f(n int) {\n\tgo (f(n), n.x)\n\tlast(n)\n}",
		"func f(n int) {\n\tgo (f(n),\n\tlast(n)\n}",
		"func f(n int) {\n\tgo (f(n), last(n)}",
		"func f(n int) {\n\tlast(n)\n\tgo (f(n), }",
		"func f(n int) {\n\tgo (func() {\n\t\tn.\n\t}(), f(n))\n\tlast(n)\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := \n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := range xs\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := range xs {\n\t}\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := range xs { n. }\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := range xs { g(n)? }?\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := range xs { g(n) }? $\"a {\"\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := range xs {\n\t\tif n > 0 {\n\t\t\treturn\n\t\t}\n\t\treturn n\n\t}\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := range xs {\n\t\ty := g(n)?\n\t\treturn y.\n\t}?\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go for _, n := range xs {\n\t\ty := match n {\n\t\t\t1 =>\n\t\t}\n\t\treturn y\n\t}\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go() for _, n := range xs { n }\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go(n for _, n := range xs { n }\n\tlast(x)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tx := go(n) for _,\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tgo for _, n := range xs { return n, }\n\tlast(n)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tgo for _, n := range xs { break }\n\tlast(n)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tgo for _, n := range nope { f(n, nil) }\n\tlast(n)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tgo for n := 0; n < 1; n++ { f(n) }\n\tlast(n)\n\treturn nil\n}",
		"func g(n int) (int, error)\n\nfunc f(n int, xs []int) error {\n\tgo for _, n := range xs { go for _, m := range xs { m. } }\n\tlast(n)\n\treturn nil\n}",
		"func f(n int) {\n\tx := n in\n\tif x {\n\t\tlast(n)\n\t}\n}", // a call can be the operand
		"func f(n int) {\n\tx := n in [\n\tlast(n)\n}",
		"func f(n int) {\n\tx := n in [1, \n\tlast(n)\n}",
		"func f(n int) {\n\tx := n in []\n\tlast(x)\n}",
		"func f(n int) {\n\tx := n in [1, ]\n\tlast(x)\n}",
		"func f(n int, m map[int]bool) {\n\tif n in m {\n\t}\n\tif n in {\n\t}\n\tlast(n)\n}",
		"func f(n int) {\n\tif n in [1 {\n\t}\n\tlast(n)\n}",
		"func f(n int) {\n\tfor n in [1, 2] {\n\t\tn.\n\t}\n\tlast(n)\n}",
		"func f(n int) {\n\tassert\n\tlast(n)\n}",
		"func f(n int) {\n\tassert n == 1\n\tlast(n)\n}",
		"import \"testing\"\n\nfunc f(t *testing.T, n int) {\n\tassert n == 1, \"a\n\tlast(n)\n}",
		"import \"testing\"\n\nfunc f(t *testing.T, n int) {\n\tassert n\n\tlast(n)\n}",
		"import \"testing\"\n\nfunc f(t *testing.T, n int) {\n\tassert $\"a\" == \"a\", n\n\tlast(n)\n}",
		"import \"testing\"\n\n" + enums + "func f(t *testing.T, l Level) {\n\tassert l is\n\tfor {\n\t\tlast(l)\n\t}\n}",
		"import \"testing\"\n\n" + enums + "func f(t *testing.T, l Level) {\n\tassert l is\n\tl = Level.Info\n\tlast(l)\n}",
	} {
		checkAfter(t, src, "")
		if strings.Contains(src, `"""`) { // its last quotes, if it has none, are not the first ones of another text
			checkAfter(t, src, "\n\nconst usage = \"\"\"\n\tusage\n\t\"\"\"")
			checkAfter(t, src, "\n\nconst usage = $\"\"\"\n\tusage {1}\n\t  \"\"\"\n\nvar other = f(\"\"\"\n\ta \"b\"\"\"\", 1)")
		}
	}
}

// checkAfter checks that src does not hide what is after it, with something in between, from
// gopls.
func checkAfter(t *testing.T, src, between string) {
	t.Helper()
	text := "package p\n\n" + src + "\n\n// after has a comment.\nfunc after() {}\n\ntype T int\n\nvar v = 1" + between + "\n\nvar end = 1\n"
	res, _, err := translate("x.gty", []byte(text), transpile.Editor)
	if res == nil {
		t.Errorf("%s:\n%v", src, err)
		return
	}
	if errors.Is(err, transpile.ErrTypes) {
		t.Errorf("%s: no translation: %v", src, err)
		return
	}
	file, _ := parser.ParseFile(token.NewFileSet(), "", res.Go, parser.ParseComments|parser.SkipObjectResolution)
	found := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Name.Name == "after" && n.Doc.Text() == "after has a comment.\n" {
				found["after"] = true
			}
		case *ast.TypeSpec:
			found[n.Name.Name] = true
		case *ast.ValueSpec:
			found[n.Names[0].Name] = true
		case *ast.ExprStmt:
			if call, ok := n.X.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok {
					found[id.Name] = true
				}
			}
		}
		return true
	})
	want := []string{"after", "T", "v", "end"}
	if strings.Contains(src, "last(") {
		want = append(want, "last")
	}
	for _, name := range want {
		if !found[name] {
			t.Errorf("%s:\ngo/parser does not find %s in the translation:\n%s", src, name, res.Go)
			break
		}
	}
}

// TestUnfinishedEnd checks that a file that ends anywhere in the code has a translation for the
// editor: the syntax tree puts what is not there, as a ")", after the end.
func TestUnfinishedEnd(t *testing.T) {
	const decls = "package p\n\nenum E { A, B(x int) }\n\ntype P struct { A int; V any; N? int }\n\nfunc g(a int, b int = 2) (int, error) { return a, nil }\n\nfunc h(f func(int) int) bool { return f(1) > 0 }\n\n" +
		"func f(v any, e E, p *P, m map[int]int, s string, l []int) error {\n\t"
	for _, code := range []string{
		"if v is (n int) && !(1 in m /* it */) || !(2 in m) { last(n) }",
		"for e is E.B(x) && !(p is P{A: 1, V: w}) { last(x) }",
		"ok := !(s is $\"a{n int}\") && l is [a, ...b] || (g(b: 2 /* c */, a: 1)? > 0)",
		"x := match e { E.B(x) if !(x in m) => p?.A ?? 1, E.A, E.B(_) => { return nil } }",
		"last(h(n => if !(n in m) { n } else { p.N ?? 2 }), $\"{g(1, b: 3)?:03d}\")",
	} {
		src := decls + code + "\n}\n"
		for end := len(decls); end <= len(src); end++ {
			if res, _, err := translate("x.gty", []byte(src[:end]), transpile.Editor); res == nil {
				t.Errorf("%s:\n%v", src[len(decls):end], err)
				break
			}
		}
	}
}

// TestTupleArmErrors checks that an arm of a match on several values whose patterns
// have errors does not take every value in the translation for the editor, where the
// arms after it would be unreachable code.
func TestTupleArmErrors(t *testing.T) {
	const enums = "enum Level { Debug, Info }\n\n"
	for _, arms := range []string{
		"(Level.Debug, true, 1) => 1\n\t\t(_, false) => 2\n\t\t_ => 3",
		"(Level.Debug, true) => 1\n\t\tLevel.Info => 2\n\t\t(_, false) => 3\n\t\t_ => 4",
		"(Level.Debug, true) => 1\n\t\t(Level.Info, _, _), (_, true, 2) => 2\n\t\t(_, _) => 3",
		"(Level.Debug, true) => 1\n\t\t(Level.Info, _, _), (_, true) => 2\n\t\t(_, _) => 3",
		"(Level.Debug, true, 1) => 1\n\t\t(x Level, y bool) if y && x == Level.Info => 2\n\t\t(_, _) => 3",
	} {
		src := "package p\n\n" + enums + "func f(l Level, b bool) int {\n\treturn match (l, b) {\n\t\t" + arms + "\n\t}\n}\n"
		res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
		if res == nil {
			t.Errorf("%s:\n%v", arms, err)
			continue
		}
		file := filepath.Join(t.TempDir(), "p.go")
		if err := os.WriteFile(file, res.Go, 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("go", "vet", file).CombinedOutput(); err != nil {
			t.Errorf("%s:\ngo vet: %v\n%s\n%s", arms, err, out, numbered(string(res.Go)))
		}
	}
}

// TestPartsErrors checks that errors in the patterns for slices and structs do not take the
// variables of the others from the translation for the editor, nor the arms after them.
func TestPartsErrors(t *testing.T) {
	const decls = "type P struct {\n\tA int\n\tL []string\n\tQ\n}\n\ntype Q struct{ E error; O Option }\n\nfunc (*Q) Error() string { return \"\" }\n\nenum Option { Some(p *P, l []int), None }\n\n"
	for _, arms := range []string{
		"P{A: 1} => 1\n\t\tP{Nope: 2} => 2\n\t\tP{A: 3} => 3",
		"P{A: 1, L: [\"a\", 2]} => 1\n\t\tP{L: [a, ...rest], A: n} => len(a) + len(rest) + n",
		"P{A: 1, A: 2} => 1\n\t\tP{L: 3} => 2\n\t\tP{Q: Q{O: Option.Some(p, [x])}} => p.A + x",
		"P{Q: P{}} => 1\n\t\tP{E: e *Q} => 2\n\t\tP{O: Option.Some(_, [...l]), L: []} => len(l)",
		"[a, b] => a + b\n\t\tP{L: [..., last]} => len(last)\n\t\tP{L: []} => 2",
		"Q{E: nil} => 1\n\t\t(1, 2) => 1\n\t\tP{O: Option.Some(p, [_, ...])} => p.A\n\t\tP{O: Option.None} => 1",
		"P{1, nil} => 1\n\t\tP{L: [...a, ...b], A: n} => n + len(a) + len(b)\n\t\tP{L: [x]} => len(x)",
		"P{L: [x], A: y} => len(x) + y\n\t\tP{E: nil, A: n} => n",
	} {
		for _, code := range []string{
			"func f(p P) int {\n\treturn match p {\n\t\t" + arms + "\n\t}\n}\n",
			"func f(p P, ok bool) int {\n\treturn match p {\n\t\t" + strings.ReplaceAll(arms, " => ", " if ok => ") + "\n\t\t_ => 0\n\t}\n}\n",
			"func f(l []P) int {\n\treturn match l {\n\t\t[" + strings.ReplaceAll(strings.ReplaceAll(arms, " => ", ", ...] => "), "\n\t\t", "\n\t\t[") + "\n\t\t_ => 0\n\t}\n}\n",
		} {
			src := "package p\n\n" + decls + code
			res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
			if res == nil {
				t.Errorf("%s:\n%v", code, err)
				continue
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "p.go", res.Go, 0)
			if err != nil {
				t.Errorf("%s:\n%v\n%s", code, err, numbered(string(res.Go)))
				continue
			}
			conf := types.Config{Error: func(err error) {
				if s := err.Error(); strings.Contains(s, "undefined: ") || strings.Contains(s, "declared and not used") || strings.Contains(s, "missing return") {
					t.Errorf("%s:\n%v\n%s", code, err, numbered(string(res.Go)))
				}
			}}
			conf.Check("p", fset, []*ast.File{file}, nil)
		}
	}
}

// TestUnfinishedTypes checks that in a match on a value of an interface that is missing
// the arm for any other value, as it is while somebody writes it, the last arm keeps its
// type in the translation for the editor, where gopls reads its variables.
func TestUnfinishedTypes(t *testing.T) {
	for _, match := range []string{
		"match v { (n int) => n, (s string) => len(s) }",
		"match v { (n int) if n > 0 => n, (s string) => len(s) }",
		"match (v, v) { (n int, s string) => n + len(s) }",
		"match v { 1 => 1, (s string) => len(s) }",
		"match v { (n int) => n, (s fmt.Stringer) => len(s.String()) }",
	} {
		src := "package p\n\nimport \"fmt\"\n\nvar _ fmt.Stringer\n\nfunc f(v any) int {\n\treturn " + match + "\n}\n"
		res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
		if res == nil || err == nil || !strings.Contains(err.Error(), "match is not exhaustive: missing ") {
			t.Errorf("%s:\n%v", match, err)
			continue
		}
		file := filepath.Join(t.TempDir(), "p.go")
		if err := os.WriteFile(file, res.Go, 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("go", "vet", file).CombinedOutput(); err != nil {
			t.Errorf("%s:\ngo vet: %v\n%s\n%s", match, err, out, numbered(string(res.Go)))
		}
	}
}

// TestInvalidPatternTypes checks that a variable whose type in a pattern does not exist, as
// while somebody writes it, is still declared in the translation for the editor, with the
// type of the value, where that is not an error nor another interface.
func TestInvalidPatternTypes(t *testing.T) {
	for _, fn := range []string{
		"func f(o Option[int]) int {\n\treturn match o {\n\t\tOption.Some(x Nope) => x + 1\n\t\tOption.None => 0\n\t}\n}",
		"func f(n int) int {\n\treturn match n { (y Nope) if y > 0 => y, _ => 0 }\n}",
		"func f(n int) int {\n\treturn match n { (y Nope,) if y > 0 => 1, (y Nope,\n\t) if y > 1 => 2, (y Nope /* a */) => y, _ => 0 }\n}",
		"func f(o Option[int]) bool {\n\treturn o is Option.Some(x Nope) && x > 0\n}",
		"func f(o Option[int], n int) int {\n\treturn match (o, n) { (Option.Some(x Nope), y) => x + y, _ => 0 }\n}",
		"func f(s []int) int {\n\treturn match s { [x Nope, ...rest] => x + len(rest), [] => 0 }\n}",
		"func f(s []int) int {\n\treturn match s { [_, ...rest Nope] => len(rest), [] => 0 }\n}",
		"func f(s struct{ N int; O Option[int] }) int {\n\treturn match s { struct{ N int; O Option[int] }{N: 1} => 1, _ => 0 }\n}\n\ntype P struct{ N int }\n\nfunc g(p P) int {\n\treturn match p { P{N: x Nope} => x }\n}",
	} {
		src := "package p\n\nenum Option[T any] { Some(value T), None }\n\n" + fn + "\n"
		res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
		if res == nil || err == nil || !strings.Contains(err.Error(), "undefined: Nope") {
			t.Errorf("%s:\n%v", fn, err)
			continue
		}
		// The type is still there, for the editor: it is the only thing that is wrong.
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "p.go", res.Go, 0)
		if err != nil {
			t.Errorf("%s: %v", fn, err)
			continue
		}
		var errs []string
		conf := types.Config{Error: func(err error) {
			if !strings.Contains(err.Error(), "undefined: Nope") {
				errs = append(errs, err.Error())
			}
		}}
		conf.Check("p", fset, []*ast.File{file}, nil)
		if len(errs) > 0 {
			t.Errorf("%s:\n%s\n%s", fn, strings.Join(errs, "\n"), numbered(string(res.Go)))
		}
	}
}

// TestInvalidIs checks that the translation for the editor of a condition with an error after "is" is
// still Go, with and without an "else": the error can leave it with nothing to ask.
func TestInvalidIs(t *testing.T) {
	for _, cond := range []string{
		"e is (_ int)", "e is (x int)", "e is int", "e is _", "e is x", "e is E", "e is *E", "e is [...]", "e is ",
		"v is [...]", "v is [x]", "v is any", "v is (_ any)", "v is (int)", "v is _", "v is x", "v is Nope", "v is *Nope", "v is ", "v is []", "v is [3]", "v is *", "v is []*", "v is **", "v is chan", "v is map[string]", "v is *[]", "v is (_ )",
		"n is int", "n is _", "n is x", "n is (_ int)", "n is *int", "s is [...]", "s is int", "s is [...x]", "p is P{}", "(p is P{})", "(p is P{A: x})", "p is int",
		"err is _", "err is error", "err is int", "err is nope", "err is *nope", "err is ",
		"v is P{}", "v is P{A: 1}", "v is P{A: }", "v is P{A: x}", "v is P{B: x}", "v is Nope{A: 1}", "v is Nope{A: x}", "v is E.B(1)", "v is E.B(x)", "v is E.B(x, 1)", "v is E.C(x)", "v is E.C",
		"v is $\"a{x}\"", "v is $\"a{x int}\"", "v is $\"a{x Nope}\"", "v is $\"a{}\"", "v is \"a\"", "v is E{A: 1}", "v is P{V: P{A: x}}", "v is P{V: Nope{A: x}}", "v is P{V: $\"{x}{y}\"}",
		"q is P", "q is *P", "q is P{}", "q is P{A: 1}", "q is P{A: }", "q is P{A: x}", "q is P{B: x}", "q is Nope{A: 1}", "q is Nope{A: x}", "q is P{V: E.B(x)}", "q is E.B(x)", "q is $\"a{x}\"", "q is nil",
		"err is P{}", "err is P{A: x}", "err is F{}", "err is F{A: x}", "err is F{A: }", "err is F{B: x}", "err is *F{A: x}", "err is $\"a{x}\"", "err is E.B(x)", "err is Nope{A: x}",
	} {
		for _, code := range []string{
			"if %s { n = 1 }", "if %s { n = 1 } else { n = 2 }", "if %s && c { n = 1 } else { n = 2 }", "if c && %s { n = 1 } else if %s { n = 2 } else { n = 3 }",
			"n = if %s { 1 } else { 2 }", "n = if c && %s && c { 1 } else { 2 }", "for %s { n = 1 }", "for %s && c { n = 1 }", "c = %s || c", "c = !(%s) == c",
			"n = match n { 1 if %s => 1, _ => 2 }", "switch { case %s: n = 1; case c, %s: n = 2 }",
		} {
			code = strings.ReplaceAll(code, "%s", cond)
			src := "package p\n\nenum E { A, B(x int) }\n\ntype P struct {\n\tA int\n\tV any\n}\n\ntype F struct{ A int }\n\nfunc (f F) Error() string { return \"f\" }\n\nfunc f(v any, e E, n int, s []int, p P, q *P, err error, c bool) {\n\t" + code + "\n}\n"
			res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
			if res == nil {
				t.Errorf("%s: no translation: %v", code, err)
				continue
			}
			if _, err := parser.ParseFile(token.NewFileSet(), "p.go", res.Go, 0); err != nil {
				t.Errorf("%s: %v\n%s", code, err, numbered(string(res.Go)))
			}
		}
	}
}

// TestInvalidShared checks that the editor gets Go for the arms whose patterns do not have the
// same variables, or are not complete.
func TestInvalidShared(t *testing.T) {
	for subject, arms := range map[string][]string{
		"e": {
			"E.B(x), E.A => x", "E.A, E.B(x) => x", "E.B(x), E.C(y, _) => x", "E.B(x), E.C(x, y) => x", "E.B(x), E.C(_, x) => x", "E.B(x), E.C(x, _) => x",
			"E.Nope([]), E.Nope([x, ...]) => x", "E.Nope([1, ...x]), E.B(x) => x", "E.B([..., x]) => x", "E.Nope(P{V: [_, ...], A: x}) => x", "E.Nope(P{V: E.B(int)}), E.A => 1", "(P{A: 1}, E.A), (P{V: E.B(_), A: 2}, (_ P)) => 1", "E.B(x), => x", "E.B(x), E. => x", "E.B(x), E.C( => x", "E.B(x), E.C(x => x", "E.B(x), E.C(x, => x", "E.B(x), x => x", "x, E.B(x) => x", "x, y => x", "x, x => x",
			"E.B(x), E.Nope(x) => x", "Nope.B(x), E.B(x) => x", "Nope.B(x), Nope.C(x) => x", "E.B(x, x), E.C(x) => x", "E.B(x), E.C(x, _)", "E.B(x), E.C(x, _) if", "E.B(x), E.C(x, _) if x",
			"E.B(x), E.C(x, _) if x => ", "E.B(x), E.C(x, _) if x > 1 => x", "E.B(x), E.C(x, _) if n is 1 => { x }", "E.B(x int), E.C(x string, _) => x", "E.B(x int), E.C(_ x, _) => x", "(E.B(x)), (E.C(x, _)) => x",
			"E.B(x), E.B(1) => x", "E.B(x), E.B(x) => x", "E.B(x), _ => x", "_, E.B(x) => x", "E.B(x), nil => x", "E.C(x, x), E.B(x) => x", "E.B(x),\nE.C(x, _) => x",
		},
		"v": {
			"E.B(x), P{A: x} => x", "P{A: x}, (x int) => x", "(x int), (x string) => x", "(x int), int => x", "P{A: x}, P{B: x} => x", "P{A: x}, P{ => x", "P{A: }, P{A: x} => x", "(x Nope), P{A: x} => x", "(x Nope), (x Nope) => x",
			"$\"a{x}\", (x string) => x", "$\"a{x}\", $\"b{x int}\" => x", "$\"a{x\", $\"b{x}\" => x", "$\"a{x}\", x => x",
			"(int, x), (nope) => 0", "(x, y), (y, x) => x", "(x, y), (x int) => x", "(x int), (int, x) => x", "(x int, _), (x, y) => x", "((x, y)), (x) => x", "P{V: (x, y)}, P{V: x} => x", "P{V: (x, y)}, P{A: x, V: y} => x",
			"[x, y], (x int) => x", "[x, (x, y)], [x, y] => x", "[...x], (1, x) => x", "nope{x}, (x int) => x", "nope{A: (x, y)}, P{A: x, V: y} => x", "Nope((x, y)), (x int) => x", "E.B((x, y)), E.C(x, y) => x",
		},
		"n": {
			"[x, y], [y, x] => x", "[x, ...y], (x int) => x", "P{A: x}, (x int) => x", "$\"a{x}\", $\"b{x}\" => x", "$\"a{x}\", (x int) => x", "(x, 1), (1, x) => x", "E.B(x), (x int) => x", "[x, [y, x]], P{A: y, V: x} => x",
			"P{V: [x]}, P{A: [x]} => x", "P{A: P{A: x}}, P{A: x} => x", "P{A: $\"{x}\"}, P{A: x} => x", "P{V: E.B(x)}, P{A: E.B(x)} => x",
		},
		"(e, n)": {
			"(E.B(x), _), (_, x) => x", "(E.B(x), y), (_, x) => x", "(E.B(x), 1), (E.A, x), => x", "(E.B(x), 1), (E.C(x => x", "(E.B(x), 1), E.B(x) => x", "(E.B(x), _), _ => x", "(E.B(x)), (E.C(_, x), 1) => x",
			"((x, y), 1), (E.B(x), y) => x", "((x, y), 1), ((x, y), 2) => x", "(E.B(x), (y, 1)), (E.B(x), y) => x", "(E.B(x), n, y), (E.B(x), y) => x", "(x, y, 1), (y, x, 2) => x", "([x], y), (E.B(x), y) => x", "(P{A: x}, y), (E.B(x), y) => x",
			"($\"{x}\", y), (E.B(x), $\"{y}\") => x", "(E.B((x, y)), _), (E.C(x, y), _) => x", "[x, y], (E.B(x), y) => x", "P{A: x, V: y}, (E.B(x), y) => x",
		},
		"err": {"F{A: x}, F{B: x} => x", "(x F), (x P) => x", "F{A: x}, E.B(x) => x", "F{A: x}, nil => x"},
	} {
		for _, arm := range arms {
			for _, code := range []string{
				"match %v { %s, _ => 0 }", "match %v {\n%s\n_ => 0 }", "n = match %v { %s, _ => 0 }", "return match %v { %s; _ if c => 1; _ => 0 }", "match %v { E.A => 0, %s }",
				"match %v { E.B(1) if c => {}, %s, E.A => {} }", "x := match %v { %s, x => 0 }; n = x",
			} {
				code = strings.ReplaceAll(strings.ReplaceAll(code, "%v", subject), "%s", arm)
				src := "package p\n\nenum E { A, B(x int), C(x int, y string) }\n\ntype P struct {\n\tA int\n\tV any\n}\n\ntype F struct{ A int }\n\nfunc (f F) Error() string { return \"f\" }\n\nfunc f(v any, e E, n int, err error, c bool) int {\n\t" + code + "\n}\n"
				res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
				if res == nil {
					t.Errorf("%s: no translation: %v", code, err)
					continue
				}
				if parsed := transpile.Parse(token.NewFileSet(), "x.gty", []byte(src)); parsed.Err == nil {
					t.Run(code, func(t *testing.T) { checkMap(t, []byte(src), res, false, false) })
				}
				if _, err := parser.ParseFile(token.NewFileSet(), "p.go", res.Go, 0); err != nil {
					t.Errorf("%s: %v\n%s", code, err, numbered(string(res.Go)))
				}
			}
		}
	}
}

// TestInvalidValues checks that the translation for the editor is Go where what should be a value is
// something else, as a type that somebody is going to use: `match Option` before the `.Some(1)`.
func TestInvalidValues(t *testing.T) {
	for _, value := range []string{
		"Option", "Box", "Pair", "Alias", "id", "Option.Some", "Option.None", "E", "E.B", "P", "fmt", "fmt.Println", "nope", "nope.X", "int", "[]Box", "[]Option", "map[string]Box",
		"nil", "len", "none()", "two()", "(Box)", "*Box", "&Box", "Box{}", "Box{V: 1}", "Pair[int]", "Pair[int]{}", "[]Box{}", "func() Box { return Box{} }", "func(b Box) {}", "func() (o Option) { return }()", "struct{ B Box }{}",
	} {
		for _, code := range []string{
			"_ = match %s { _ => 1 }", "match %s { x => { n = x } }", "x := match n { 1 => %s, _ => %s }; _ = x", "n = match n { 1 => %s, _ => 2 }", "n = 1 + match n { 1 => 1, y if y == %s => 2, _ => 3 }",
			"a, b := match %s { _ => 1 }, %s; _, _ = a, b", "match (%s, n) { (x, 1) => { n = x }, _ => {} }", "x := match (n, %s) { (1, y) => y, (_, z) => z }; _ = x", "return match %s { _ => %s }",
			"x := if n > 0 { %s } else { %s }; _ = x", "return if n > 0 { %s } else { 1 }", "x := if n > 0 { %s } else if n < 0 { 2 } else { %s }; g(x)", "g(if n > 0 { 1 } else { %s })", "g(1 + if n > 0 { 1 } else { %s }, match %s { _ => n })",
			"if %s is (x int) { n = x }", "if %s is x { n = x }", "if %s is P{A: x} { n = x }", "if %s is Option.Some(x) { n = x }", "if %s is [x, ...y] { n = x }", "ok := %s is int; _ = ok", "if n is %s { n = 1 }", "for %s is Option.None && n > 1 { n = 2 }",
			"x := %s ?? 1; _ = x", "x := q ?? %s; _ = x", "x := %s?.V; _ = x", "x := %s?.f(1)?.V ?? n; _ = x", "%s ??= 1", "q ??= %s", "q?.V = %s", "x := q?.f(%s); _ = x",
			"x := %s?; _ = x", "x := h(%s)?; _ = x", "x := h(n)? %s; _ = x", "x := h(n)? (e => %s); _ = x", "return %s?", "x := g(%s, h(n)?); _ = x",
			"x := $\"{%s}\"; _ = x", "x := $\"{%s:d} {n}\"; _ = x", "g(a: %s)", "x := (y) => %s; _ = x", "each(%s, x => x)", "var x func(int) int = y => %s; _ = x",
			"use x := %s", "use x := %s?; _ = x", "errdefer g(%s)", "x, y := go (h(%s)?, %s); _, _ = x, y", "go for _, x := range %s { g(x) }", "go for x := range %s { h(x)? }", "x := go for y := range %s { y }; _ = x", "x := go for y := range 3 { %s }; _ = x",
			"if n in %s { n = 1 }", "if %s in ([]int{1, n}) { n = 1 }", "ok := n in []int{1, %s}; _ = ok", "x := Q{A: %s}; _ = x", "if (Q{}) is Q{A: %s} { n = 1 }", "x := Q{}.A ?? %s; _ = x", "assert %s == n", "assert %s", "db.Query($\"a = {%s:?}\")",
			// Where a value needs a function, with the type of what it returns.
			"n = match n { %s? => 1, _ => 2 }", "match n { 1, %s? => { n = 1 }, _ => {} }", "n = match n { h(%s)? => 1, _ => 2 }", "match (n, 1) { (%s?, 1) => {}, _ => {} }", "n = match n { (%s ?? 1) => 1, (%s?.V) => 2, _ => 3 }",
			"n = match n { (if n > 1 { %s } else { %s }) => 1, _ => 2 }", "n = match n { (match n { _ => %s }) => 1, _ => 2 }", "n = match n { 1 if %s? == 1 => 1, _ => 2 }", "for n > 0 && %s? == n { n = 1 }", "for ; ; n = %s? { n = 1 }",
			"ok := n > 0 && %s? == 1 || (%s ?? n) == 2 || %s?.V == 3; _ = ok", "switch n { case %s?, h(%s)?: n = 1 }", "switch { case n > 1, %s? == 1: n = 1 }", "if n > 1 { n = 1 } else if %s? == n { n = 2 }", "x := func() int { return %s? }; _ = x", "defer g(%s?)", "go g(%s ?? 1)",
			"if %s { n = 1 }", "if %s? { n = 1 } else if (%s) { n = 2 }", "if !%s? { n = 1 }", "for %s? { n = 1 }", "switch %s? { case 1: n = 1 }", "if x := %s?; x > n { n = x }", "for x := range %s? { n = x }", "switch x := %s?; { case x > 1: n = 1 }",
		} {
			code = strings.ReplaceAll(code, "%s", value)
			src := "package p\n\nimport \"fmt\"\n\nenum Option[T any] { Some(v T), None }\n\nenum E { A, B(x int) }\n\ntype Box[T any] struct{ V T }\n\ntype Pair[A, B any] struct {\n\tX A\n\tY B\n}\n\ntype Alias[T any] = Box[T]\n\ntype P struct{ A int }\n\ntype Q struct{ A? int }\n\n" +
				"func id[T any](x T) T { return x }\n\nfunc none() {}\n\nfunc two() (int, string) { return 1, \"\" }\n\nfunc g(a int, b int = 2) int { return a }\n\nfunc h(n int) (int, error) { return n, nil }\n\nfunc each[T any](x T, f func(T) T) {}\n\nfunc (b *Box[T]) f(n int) *Box[T] { return b }\n\n" +
				"func f(n int, q *Box[int]) (r int, err error) {\n\t" + code + "\n\treturn\n}\n\nvar _ = fmt.Sprint\n"
			if transpile.Parse(token.NewFileSet(), "x.gty", []byte(src)).Err != nil {
				continue // as []Box before a block
			}
			res, _, err := translate(filepath.Join(t.TempDir(), "x.gty"), []byte(src), transpile.Editor)
			if res == nil {
				t.Errorf("%s: no translation: %v", code, err)
				continue
			}
			checkMap(t, []byte(src), res, false, false)
			if _, err := parser.ParseFile(token.NewFileSet(), "p.go", res.Go, 0); err != nil {
				t.Errorf("%s: %v\n%s", code, err, numbered(string(res.Go)))
			}
		}
	}
}

// TestNothingToAsk checks the translation for the editor of a condition whose pattern has every value,
// an error: its variables have their type, and the code after it can be reached.
func TestNothingToAsk(t *testing.T) {
	const decls = "package p\n\ntype P struct {\n\tA int\n\tL []int\n}\n\nfunc g() P { return P{} }\n\nfunc f(p P, l []int, ok bool) int {\n\t"
	for code, want := range map[string]string{
		"if p is P{A: a} && ok { return a }":                 "if true { var _ P; _ = P{}.A; a := p.A; if  ok {  return a  } }",
		"if g() is P{A: a} { return a }":                     "if gotyTmp1 := g(); true { var _ P; _ = P{}.A; a := gotyTmp1.A;  return a  }",
		"if l is [...x] { return len(x) } else { return 2 }": "if true { x := l;  return len(x)  } else { return 2 }",
		"return if p is P{A: a} { a } else { 1 }":            "if true { var _ P; _ = P{}.A; a := p.A; return a  } else { return 1 }",
		"if !(p is P{}) { return 1 }":                        "if true { var _ P; gotyTmp1 = true }; if !gotyTmp1 { return 1 }",
	} {
		src := decls + code + "\n\treturn 0\n}\n"
		res, _, err := translate("x.gty", []byte(src), transpile.Editor)
		if err == nil || !strings.Contains(err.Error(), "takes any value, so there is nothing to ask") {
			t.Errorf("%s: %v", code, err)
		}
		if !strings.Contains(string(res.Go), want) {
			t.Errorf("%s: no %q in\n%s", code, want, res.Go)
		}
	}
}

// TestInvalidNested checks the translation for the editor of each pattern in each other, where most are
// errors: it is Go, and has nothing of the source twice.
func TestInvalidNested(t *testing.T) {
	const decls = "package p\n\nenum E { A, B(x int), C(x int, y string) }\n\ntype P struct {\n\tA int\n\tV any\n\tN? int\n\tQ *P\n}\n\n"
	outer := []string{
		"E.Nope(%s)", "E.B(%s)", "E.C(1, 2, %s)", "Nope(%s)", "P{V: %s}", "P{Nope: %s}", "P{N: %s}", "P{Q: %s}", "Nope{A: %s}", "*P{V: %s}", "**P{A: %s}", "*Nope{A: %s}", "[%s]", "[..., %s]", "(%s, y)", "(%s)", "[]int{%s}", "E.Nope(P{V: %s})", "(P{V: %s}, 1)",
	}
	inner := []string{
		"x", "(x int)", "int", "*P", "1", "E.A", "E.B(x)", "E.B(int)", "E.Nope(x)", "(x, y)", "P{A: x}", "P{V: E.B(x)}", "P{Q: P{A: x}}", "P{x}", "*P{A: x}", "*P{V: E.B(x)}", "*P{}", "*nope{x}", "[x, ...]", "[..., x]", "[1, ...x]", "[]", "$\"a{x}\"", "nope{A: x}", "p?.A",
	}
	for _, code := range []string{"match e { %s if n > 0 => { n++ }, _ => {} }", "return match v { E.A, %s => 1, _ => 0 }", "return match (e, v) { (%s, 1) => 1, %s => 2, _ => 0 }", "if v is %s { return 1 }"} {
		for _, o := range outer {
			for _, i := range inner {
				code := strings.ReplaceAll(code, "%s", strings.ReplaceAll(o, "%s", i))
				src := decls + "func f(v any, e E, p *P, n int) int {\n\t" + code + "\n\treturn 0\n}\n"
				if transpile.Parse(token.NewFileSet(), "x.gty", []byte(src)).Err != nil {
					continue
				}
				res, _, err := translate("x.gty", []byte(src), transpile.Editor)
				if res == nil {
					t.Errorf("%s: no translation: %v", code, err)
					continue
				}
				if !t.Run(code, func(t *testing.T) { checkMap(t, []byte(src), res, false, false) }) {
					continue
				}
				if _, err := parser.ParseFile(token.NewFileSet(), "p.go", res.Go, 0); err != nil {
					t.Errorf("%s: %v\n%s", code, err, numbered(string(res.Go)))
				}
			}
		}
	}
}

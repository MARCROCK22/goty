package transpile_test

import (
	"bytes"
	"cmp"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/srcmap"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// FuzzTranslate checks the translations of any input:
//   - the ones of Go files are copies of them, but for line directives;
//   - the ones of valid goty files are valid Go;
//   - there is always an Editor translation;
//   - the maps copy bytes faithfully.
func FuzzTranslate(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		const name = "/proj/dir/a.gty"
		fset := token.NewFileSet()
		src := transpile.Parse(fset, name, data)
		var typeErr error
		types := func() *transpile.Types {
			var types *transpile.Types
			types, typeErr = typecheck(src, fset)
			return types
		}

		r, err := src.Translate(transpile.Build, nil)
		if errors.Is(err, transpile.ErrNeedTypes) {
			r, err = src.Translate(transpile.Build, types())
		}
		var list scanner.ErrorList
		switch {
		case err == nil:
			checkMap(t, data, r, !src.HasGoty(), false)
			if src.HasGoty() {
				checkGo(t, r.Go)
			}
		case !src.HasGoty():
			t.Fatalf("Build translation of a Go file: %v", err)
		case !errors.Is(err, transpile.ErrTypes) && !errors.As(err, &list):
			t.Fatalf("Build translation: %v", err)
		case src.Err == nil && typeErr == nil && strings.Contains(err.Error(), "the format w here"):
			// The type checker only lets the format be where the translation can have it.
			t.Fatalf("Build translation of a valid file: %v", err)
		}

		r, err = src.Translate(transpile.Editor, nil)
		if errors.Is(err, transpile.ErrNeedTypes) {
			r, err = src.Translate(transpile.Editor, types())
		}
		if err != nil {
			t.Fatalf("Editor translation: %v", err)
		}
		checkMap(t, data, r, !src.HasGoty(), src.Err != nil)
		if src.Err == nil {
			checkGo(t, r.Go)
		}
	})
}

// addSeeds adds code with goty's syntax.
func addSeeds(f *testing.F) {
	for _, s := range []string{
		"package p\nimport \"io/fs\"\nenum S { C(r int); E }\nenum X error { B(n int) = $\"{n}\" }\ntype T struct { S? S; V? any; R? error; X? X }\nfunc f(p T, q *T) int { if p is T{S: S.C(r)} || q is T{V: string, S: S.E} { return 1 }; if p is T{R: e *fs.PathError} && e != nil { return 2 }; return match p { T{S: S.C(r)} => r, T{V: n int} => n, T{V: T{S: S.E}} => 3, T{V: $\"a{n int}\"} => n, T{R: fs.ErrExist, X: X.B(n)} => n, T{X: nil} => 4, _ => 5 } }\n",
		"package p\ntype T struct { A? int `json:\"a,omitempty\"`; b? *T; C? struct { D? []T; E int }; F? any `x`; G? func() }\nfunc f(p T, q *T, xs []T, g func() (*T, error)) (n int) { p.A = 1; q.b, n = nil, p.A ?? 2; xs[g()?.b ?? q == nil].A ??= n; p.b, _ = g(); p.C = struct { D? []T; E int }{D: xs}; for q.A = range 3 {}; for p.A, n = range xs[0].C ?? {} {}; select { case p.F = <-c: case q.A, ok = <-d: }; if p is T{A: a, b: nil} && a > 0 { return a }; return match *q { T{A: 1} => 1, T{A: x} if x > 2 => x, T{C: _} => 3, T{b: T{A: y}} => y, _ => xs[0].A ?? q?.A ?? 4 } }\n",
		"package p\ntype Field int\ntype T struct { A?, B int; C? int = 1; _? int; D? int @[required]; E?; F? *F }\nfunc f[Field any](p T, x struct { a? Field }) { _ = p.A; p.A++; _ = &p.A; p.A, p.B += 1; x.a = Field(nil); type T struct { A? T }; T{A: }.A = ; _ = T{1, 2}; any := 1; x.a ??= any }\n",
		"package p\nimport \"io/fs\"\nenum S { C(r int); E }\ntype T struct { S S; V any; A int; N *T }\nfunc (*T) Error() string { return \"\" }\nfunc f(v any, err error, p *T, l []any) int { if v is *T{A: a, V: *T{N: T{A: 1}}} && a > 1 || err is *fs.PathError{Op: \"a\", Err: *T{S: S.C(1)}} { return 1 }; if v is *T{} { return 2 }; _ = p is *T{A: 1}; _ = v is **T{}; return match err { *T{A: 1} => 1, *T{V: $\"{n int}\"}, *T{A: n} if n > 1 => n, *T => 2, T{A: n} => n, _ => match (v, l) { (*T{A: x}, [*T{V: S.C(y)}, ...]) => x + y, _ => 0 } } }\n",
		"package p\nfunc f(x int, ok bool, xs []int) error { errdefer g(nope(nope)); ok = x in []int{g(nope), len(nope)} && nil in []any{g, xs} && 1 in []any{any(x), x}; _ = h()? in if ok { xs } else { nil }; return nil }\nfunc g(int) int\nfunc h() (int, error)\n",
		"package p\nvar T = 0\nvar a = 0 in map[T]T\n",
		"package p\nenum E { _(x int) }\nfunc (E) M() {}\n",
		"package p\nimport (\"strings\"; \"testing\")\nfunc f(t *testing.T, i int, s []string) { assert i == 1 && s == nil, $\"{none(s)}\"; assert strings.Contains(none, s[0]) || i == 2 }\n",
		"package p\ntype T struct { a int = 1 `t` @[required]; b, c string @[a: 1, b]; U; *V @[x] }\ntype U struct { d = 2; e, f int = 3; g L = \"\" }\nvar t = []T{{}, {a: 1, \n}, {1, 2}}; var u = T{d: 1,}\n",
		"package p\nimport \"math\"\nfunc f() { const n = 1; type T struct { a int = n + m; b float64 = math.Pi; c struct { d int = math.MaxInt8 } }; n := T{}; _ = struct { T; e int = 2 }{} ; switch { case true: type W struct { x int = n } } }\nconst m = 1\n",
		"package p\ntype A [if func() A { return 1 }; true { 1 } else { 2 }]int\ntype B struct { x [if func(B); true { 1 } else { 2 }]int }\nenum C([if func(C); true { 1 } else { 2 }]int)\n",
		"package p\n@[flag, json]\nenum P uint8 { No = 0 @[json: \"-\"]; A; B @[json: `b`]; AB = P.A | P.B; C }\n@[json] enum R { X, Y @[json: \"y\"] }\nvar p = P.A.Has(P.B); func f(p P) int { return match p { P.A => 1, _ if p is P.AB => 2, _ => 3 } }\n",
		"package p\n@[flag]\n@[json]\nenum P { @[a]; A @[; B = P.C @[json]; C = 1 << 70 @[json: 1] @[json: \"\"] }\n@[\nenum Q { D(x int) @[json: \"d\"] }\n@[flag, json] enum R { A, B }; func (R) Has() {}; func (r *R) String() string { return r. }\n",
		"package p\n@[json, sql]\nenum driver uint8 { Src = 0 @[json: \"-\"]; Text @[json: `t`, sql: \"%\"] }\n@[sql] enum R { X, Y @[sql: \"y\"] }\ntype sql struct { R; E error }\nfunc f(r R) (any, error) { (&r).Scan(nil); return r.Value() }\n",
		"package p\n@[sql: ]\nenum P { A @[sql: ]; B @[sql: 1, sql: \"\"]; C @[sql: \"A\"] }\n@[flag, sql] enum Q { A }\n@[sql] enum R { D(x int) @[sql: \"d\"] }\n@[sql] enum S { A }; func (S) Value() {}; func (s *S) Scan(x int) {}\n@[sql,",
		"package p\ntype T struct { a int @[\nrequired,\n]; b int @[; c int = ; @[a]; d int @[a] @[b] }\n@[c]\nfunc f(a int @[b]) { @[c]; _ = T{ }; T{a: \n",
		"package p\nfunc f(a int, b = 1) int { return f(1, b: 2) }\nfunc g(a = 1, b ...int, c = f(1), d int) (x int, y = 2; z\n",
		"package p\nfunc f() { if ~(0); 0()? {}; switch ~a = 1; 0()? {} }\n",
		"package p\n//line parser.y:12\nvar x = 1\n",
		"\uFEFFpackage p\n/*line a.y:1:2*/ var y = 2\n",
		"//line :1\n/*line \nx.y:3*/",
		"package p\nfunc f(x int, c bool) int { return g(x, if c { x } else if x > 0 { 1 } else { 2 }) }\nfunc g(x, y int) int { return x }\n",
		"package p\nfunc f(c bool) { for i := 0; i < if c { 1 } else { 2 }; i++ { x := if c { i } else { i + 1 }; _ = x } }\n",
		"package p\nfunc f(c bool) { x := if c { 1 } ; y := if c { } else { 2 }; z := if c { x. } else\n_ = if }\n",
		"package p\nvar x = if true { nil } else { &T{} }\ntype T struct { a [if c { 1 } else { 2 }]int }\nconst c = if 1 { 2 } else { \"\" }\n",
		"package p\nfunc f() (x int, err error) { x = f()? \"a\"; y, z := f()?; if x := f()?; x > 0 { f()? } ; for f()? > 0 { return f()?, nil }; return f()? + y, nil }\n",
		"package p\nfunc f() (T[int], error) { defer f()?; f()? if true { \"a\" } else { g()? }; f()?.a[f()?]()?; x? ; g(f()?...)?; return }\nfunc g() (string, int, error)\n",
		"package p\nfunc f(c chan int) error { select { case x := <-g()?: case g()? <- 1: }; L: x, y := g()? 1; goto L; _ = func() { f()? }; return nil }\nfunc g() (chan int, error)\n",
		"package p\nfunc f(c chan int, b bool) { L: switch x := <-c; (if b { x } else { 2 }) { case if b { 1 } else { 2 }: break L; default: select { case c <- if b { 1 } else { 2 }: } } }\n",
		"package p\nfunc f(e error, c chan error, m map[int]error, s *struct { e error }) (n int, _ error) { e?; e? \"a\"; (<-c)? e => e; m[1]? $\"{n}\"; s.e?; s?.e?; (e ?? m[2])?; defer func() { e = nil }(); e? f(e); if e?; n > 0 { return n, e? }; x := e?; n?; <-c?; x?[1]; (f()?)?; return }\n",
		"package p\ntype T struct{}\ntype t []T\nenum E { A(v any), B }\nfunc f(v any, e E, l []any, err error) int { return match v { int, []T => 1; *T if v != nil => 2; map[string][]int, func(T) (int, error), <-chan T => 3; struct{ a T }, interface{ M() } => 4; t => 5; [2]T => 6; (T) => 7; nope, *nope => match (v, err) { (T, *T) => 1; (_, interface{ Is(error) bool }) => 2; _ => match e { E.A(T), E.A(*[]T) => 1; E.A(t) => 2; _ => if l is [T, *T, ...int] { 1 } else { 2 } } } } }\n",
		"package p\nvar x = f[0?, A](1)\nfunc f[T, U any](n int) int { f[if true { 1 } else { 2 }, [x ?? 1]int](n)?; return f[int, T in []int{1}](n) }\n",
		"package p\nfunc f() (int, int, error) { f()?(); x := f()? + 1; f()?.x, y = (f()?), []int{f()?}; g(f()?, 1); return (f()?), nil }\n",
		"package p\nfunc f(w func(error) error, c bool) (int, error) { g()? err => err; g()? w; g()? (e error) error => { return e }; x := g()? if c { w } else { _ => nil }; g()? (e) => h(e)? err => err; return x, nil }\nfunc g() (int, error)\nfunc h(error) (error, error)\n",
		"package p\nfunc f() error { g()? (; g()? (x int) =>; g()? err => ; g()? () => nil; g()? (a, b) => a; g()? nil; return g()? err\n => err }\nfunc g() error\n",
		"package p\nenum L { A, B = 2; C }\nenum S[T any, _ any] { X(a, b T), Y(c []L)\n Z }\nfunc (s S[_, T]) M(T) T { match s { S.X(a, _) if a == nil => { break }; S.Y(c) => c, nil => 1; _ => {} }; return L.A }\nvar x = match L.A { L.A => S.Z, L.B if x => S.X(1, 2), v => v.A }\n",
		"package p\nenum L { A, \nenum (M) { _, b(x) }\nenum N int {}\nfunc f() { for { match x { => 1; 2 => ; A() { break } } }; match L. { A }; enum P { A } }\nfunc (L) String()\n",
		"package p\ntype O func(a, b int) int\nvar m = map[string]O{\"a\": (a, b) => a + b, \"b\": (_, b) => { return b }}\nfunc M[T, R any](xs []T, f func(T) R) []R { return M(xs, x => f(x)) }\nvar x = M([]int{1}, x => M([]string{}, y => len(y) + x)), () => {}\n",
		"package p\nfunc f(g func(int) (int, error)) error { return f(n => { x := g(n)? \"a\"; defer () => { g(x) }(); L: for { break L }; return if x > 1 { x } else { g(x)? }, nil }) }\n",
		"package p\nfunc f(c bool) { a := if c { (x int) => x } else { x => -x }; b := a => ; d := (x, => x.; e := match c { true => x => x, false => a, _ if c => () => panic(1) }(1); _ = (x => x)(1); f(u => u.) }\n",
		"package p\nenum L { A, B }\nvar x = match L.A { L.A => { return }; L.B if { for { break } } => { L: for { if true { break L }; continue L; goto L } }; _ => { switch { case true: break; fallthrough; default: }; goto M; M: } }\n",
		"package p\nvar x = match 1 { 1 => { f()?; y := f()? \"a\"; if y := f()?; y > 0 { return y, nil }; defer f()?; go f()?; return f()? }, _ => { x = match x { _ => { return match 1 { _ => return } } } } }\nfunc f() (int, error)\n",
		"package p\nvar x = match 1 { 1 => { for x := f()?; x < (if true { 1 } else { f()? }); x++ { break }; for i := range f()? { L: switch i { case f()?: break L; default: goto L } }; select { case <-f()?: }; var y = f()?; y, x = f()?, 1; y++ }, _ => break, _ => continue }\nfunc f() (int, error)\n",
		"package p\nenum E[T [len(x)]int] { A(y T), B }\nenum F[T any] { C(y [len(x)]T), D }\nvar x = [...]any{E.A(1), E[int].B, F.C(1), F.D}\ntype T struct { f [match F[int].D { F.C(y) => { return }, _ => 1 }]int }\n",
		"package p\nenum L { A = match 0 {}, B = if true { 1 } else { 2 }, C = f()?, D = match f() { 1, 2 => 1, _ if f()? => { return } } }\nenum M { X(a [match 0 { _ => 1 }]int, b [if true { 1 } else { f()? }]int), Y(c func(x [f()?]int)) }\nfunc f() (int, error)\n",
		"package p\nenum O[T any] { S(f func(T) T), N }\nvar a O[int] = O.S(x => x)\nvar b = O.S((x, y int, z ...string) => { if true { return nil }; return z })\nconst c = [1]int{() => 1}\ntype T struct { f func(int) = x => x }\n",
		"package p\nimport b \"bytes\"\nenum S[T any] { A(x, y T), B(p *L, r b.Buffer), C }\nenum L { X, Y = 2 }\nfunc f(s S[int], g func(int) (int, error)) (string, error) { x := match s { S.A(x, _ int) if x > 0 => (n int) int => n + x, S.B(p *L, r b.Buffer) => { g(1)?; return r.String(), nil }, (s S[int]) => (_ int) int => 1 }; return match x(1) { 1 => \"\", (n int) if n > 1 => \"a\", _ => \"b\" }, nil }\n",
		"package p\nenum S { A(x int, y string), B }\nfunc f(s S) { g := (x int, y ...string) (n int, err error) => { n = 1; return }; h := () (func(int) int) => (x int) int => x; x := match s { S.A(x string, y int) => x, S.A(x b.) => 1, S.B(x) => 2, S.A(x *, y) => 3, S.A( => 4, (s) => 5, (s int, t string) => 6, (a * b) => 7, c, (a * b) => 8 }; i := (x) int => x; j := (x int) lib. => 1; k := (x int) () => 2; l := (x int) [ => 3 }\n",
		"package p\nenum O[T any] { S(v T), N }\nvar a = match O.S(1) { O.S(v) if v > 1 => v, O[int].S(v int) => -v, O.N => 0 }\nvar b, c = if true { 1 } else { 2 }, 3\nfunc f() { for i := if true { 1 } else { 2 }; ; { var x = match i { 1 => nil, _ => &i }; y := if x == nil { y => y } else { (y float64) => 1 }; switch z := match x { p => p }; z { case nil: w := if true { \"a\" } else { \"b\" }; _ = w } } }\n",
		"package p\nenum S { C(r float64), R(w, h float64), E }\nenum O[T any] { S(v T), N }\nenum L { A, B }\nenum P { X(a, b O[S]), Y(l L, v any, f func()), Z(p *P, on bool) }\nconst k = 2\nfunc f(p P, o O[O[int]]) int { x := match p { P.X(O.S(S.C(r)), O.S(S.C(q))) if r > q => r, P.X(O.S(S.R(w, _)), _) => w, P.X(O.S(S.E), O.N), P.X(O.N, O.N) => 0, P.X(_, b) => match b { O.S(S.C(1)) => 1, _ => 2 }, P.Y(L.A, nil, _) => { return 3 }, P.Y(L.B, k, nil), P.Y(_, 1.5, _) => 4, P.Y(1, v, g) => { g(); return len(v.(string)) }, P.Y => 5, P.Z(nil, true) => 6, P.Z(q *P, false) => { if q == p { return 1 }; return 7 }, P.Z(q, on) if on => 8, P.Z => 9 }; match o { O.S(O.S(n)) if n > k => { break }, O.S(O.N), O.N => {}; O.S(O.S(n int)) => println(n) }; return int(x) }\n",
		"package p\nenum S { C(r float64), E }\nenum O[T any] { S(v T), N }\nfunc f(o O[S]) { match o { O.S(S.C(a, b)) => {}, O.S(O.S(x)) => {}, O.N(x) => {}, O.S((S.C(r))) => {}, O.S((x S)) => {}, O.S(S.C(r) => {}, O.S(x S => {} }\nmatch o { O.S(S.C(r string)) => r, O.S(x + 1) => x, O.S(S.C(x)), O.S(S.E) => x, O.S(S.C(nil)) => {} }\nmatch 1 { O.S(S.C(x)) => x, (O.S(y)) => 2, f(x int) => {}, O.S(O.S(O.S( => {} } }\n",
		"package p\nimport \"fmt\"\nenum S { A(x string), B }\nfunc f(x int, c bool, g func(int) (string, error)) (string, error) { s := $\"a{{}} {x} 100% {x + 1:03d} \\\"\\x25{if c { 1 } else { x }}\" + $`{g(x)? $\"b{x:x}{fmt.Sprint(x)}\"}\n{func() int {\n return 1 }():v} \\`; g(len($\"{g(x)?}{g(1)?}\"))?; return match S.A($\"{s:q}\") { A(x) if x == $\"{c}{$\"{x}\"}\" => $\"\", _ => $\"{s}\" }, nil }\nvar v = $\"{if true { 1 } else { 2 }}{x => x}\"\n",
		"package p\nfunc f(x int, c bool) string { return $`{\nx +\n1\n} {if c {\n$\"{x}\"\n} else {\n2\n}\n:d}\n{f\n(f(1, c))} {x\n}` }\n",
		"package p\nfunc f(x int, c bool) string { return $`{f(\nx,\nc,\n)} {if c { x } else { 2 }}\n{[]int{\nx,\n}}` }\n",
		"package p\nfunc f(x int) { a := $\"{} {x}\"; b := $\"{x:} {:d} { }{x:{y}} } {x.}\"; c := $\"a {x\n d := $\"\\q {x +}\"; e := $\"abc\\\n g := $\"{x:dd} {f(x}\"; const h = $\"a\"; type T [len($\"{x}\")]int; match 1 { $\"a\" => 1 }; i := $`{x\n y} {\" }\n",
		"package p\ntype U struct { n string; p *int; u *U; m map[string]*U; f func(int) (int, error); ok bool }\nfunc (u *U) get(int) *U { return u.u }\nfunc (u U) two() (int, string) { return 1, u.n }\nfunc f(u *U, m map[string]int, e error) (int, error) { a := u?.u?.n ?? \"a\"; if u?.ok && !(u?.u?.ok) { u?.get(1)?.get(m[a] ?? 2) }; b, c := u?.two(); defer u?.get(b)?.two(); for u?.ok { break }; var d = u?.m[\"a\"]?.n ?? c; e?.Error(); println(d ?? \"x\", (u ?? &U{}).n, u?.p ?? 1, u?.p ?? u.p); switch u?.n { case u?.u?.n: }; return u?.f(1)?, nil }\n",
		"package p\ntype U struct { n string; u *U }\nvar a = (*U)(nil)?.u?.n ?? b\nvar b = map[int]string{}[1] ?? if true { \"a\" } else { \"b\" } ?? \"c\"\nfunc f(u *U) (*U, error) { x := match u?.n { \"a\" => u?.u ?? u, _ => { return u ?? nil } }; go f(x); g := v => v?.u?.n; var h func(*U) string = g; return f(h(u) ?? u)??.u ?? f(x)? ?? x, nil }\nfunc h[T any, P interface { *T; get() T }](p P, q *T) T { return q ?? p?.get() ?? *q }\n",
		"package p\nfunc f(u *U, x any) { u?. ; x?; u?.n. ; u?.(int); u ?? ; ?? u; u?.[1]; u?.n = 1; &u?.n; a ?? b.; u?.f( ; x ?? { }; if u?. { } ; for u ?? { } ; f()?? ; f()??.x ?? 1 ; f()???x; u??.n ?? if ; u?.\n if x { }; u?.T{1}.n; u?.T[int]{}}\ntype U struct { n int }\n",
		"package p\ntype U struct { l *int; u *U; m map[string]int; n map[int]*U }\nfunc g() (*U, error) { return nil, nil }\nfunc f(u *U, i int, x any) error { u ??= &U{}; u.l ??= new(i); u.m[\"a\"] ??= i; u.n[i] ??= g()?; g()?.u ??= u.u?.u; u.n[i+1] ??= match i { 1 => { i++; return u }, _ => nil }; if x ??= i; x != nil { goto L }; for x ??= 1; ; x ??= u { }; L: (u.u) ??= u; u.m[$\"{i}\"] ??= if i > 0 { 1 } else { 2 }; return nil }",
		"package p\nfunc f(p *int, i int, m map[string]int) { p ??= ; i ??= 1; p, i ??= 1, 2; p?.x ??= 1; m[] ??= 1; m[\"a\"] ??= p; f() ??= 1; p ??= 1; _ ??= p; x ??= y; ??= p; if p ??= nil { }; func() { p ??= p }(); m[(func() string { i++; return \"\" })()] ??= i }",
		"package p\nvar x = a ?? b ?? c + 1 == d ?? e && f ?? g * 2 < -h ?? *i\nvar y = (a ?? b).c?.d[e ?? f](g?.h...) ?? []int{1: j ?? 2}\ntype T [n ?? 1]int\nconst k = l?.m ?? 1\nenum E { A = u?.n, B(x [v ?? 1]int) }\n",
		"package p\nfunc f(a int, b string = \"x\", c ...int) (int, error) { return f(b: g(y: 1, x: f(1)?), a: 2) }\nfunc g(x, y int) string { go g(y: x, x: y); defer g(x: 1, y: 2); for g(y: 1, x: x) != \"\" { }; return g(x, y: if x > 0 { g(y: 1, x: 2) } else { \"\" }) }\nvar v, w = f(a: 1), g(y: w, x: 1)\n",
		"package p\nenum S { R(w, h float64), C(in S), E }\nfunc (s S) m(a, b int, f func(int) int = x => x) int { return s.m(f: x => x + 1, b: 1, a: S.m(S.E, b: 1, a: 2)) }\nvar x = S.C(in: S.R(h: 1, w: 2))\nfunc f[T any](a T, b []T) T { match S.R(h: 1, 2) { S.R(w: a, h: 1) => {} }; return f(b: []T{a}, a: f[T](b: nil, a: a)) }\n",
		"package p\nfunc f(a, b int) { f(a: , b: ); f(b: 1, 2); f(a: 1, a: 2); f(c: 1); f(b: f(a: ; f(: 1); f(a.b: 1); f(a: b: 1); f(a: 1...); g(a: 1)(b: 2); int(x: 1); len(v: nil); func(a int) {}(a: 1); $\"{f(b: 1, a: 2):d}\"; f(b\n: 1) }\n",
		"package p\nfunc f(u *U) (U, U) { return 0?.n(0) % 1 }\nfunc g() { _ = 1.5?.n; _ = 0x1?.n; _ = u1?.n }\ntype U struct { a, b V }\n",
		"package p\nenum S { C(r float64), R(w, h float64), E }\nenum O[T any] { S(v T), N }\nenum L { A, B }\nfunc f(s S, o O[S], l L, is bool) (int, error) { if s is S.C(r) && r > 1 && o is O.S(S.R(w, h)) && w > h { return 1, nil } else if is := o is O.N; is { return 2, nil } else if l is L.A && s is S.E { is = l is L.B } else { for o is O.S(v) && v is S.C(q) && q > 0 { if q > 2 { break }; continue }; for i := 0; i < 2 && o is O.S(v); i++ { _ = v } }; x := if s is S.R(_, h float64) && is { h } else if o is O.S(S.E) { 2 } else { 3 }; b := !(s is S.C(r) && r > x) || o is O.S(v) && v is S.C(v) && v > 1 && l is L.B; return match o { O.S(v) if v is S.C(r) && r > 1 => { return 1, nil }, _ if s is S.C => 2, _ => g(s is S.C(1) == is, b)? }, nil }\nfunc g(x, y bool) (int, error) { switch { case x is L.A: } ; return 0, nil }\nvar v = S.E is S.C(r) && r > 2\n",
		"package p\nenum S { C(r float64), E }\nfunc f(s, is S) { _ = is is S.C(is) && is > 1; _ = s is ; _ = s is S.C( && s; if s is { }; if s is S.C(r) && { }; _ = s is S.; if s is S.C(r) && r. { } else if s is S.E { } else\n _ = s is 3; _ = s is nil; _ = s is x; _ = s is\nE; _ = s is S.E is S.C(r) is S.E; s is S.E; for s is S.C(r); r > 1; r++ { _ = r }; for ; s is S.C(r) && r > 1; println(r) { r := 1 }; switch s is S.C(r) { case r > 1: }; match s is S.E { true => { } }; go s is S.E; const c = s is S.E; s is S.E = 1; is(s); s.is; x is; is: goto is }\ntype T[P is] struct { is }\nvar a [s is S.E]int\n",
		"package p\ntype S struct { n int; in In; p *S; f func(...int) error; i I }\ntype In struct{ n int }\ntype I interface{ m(int, ...string) }\nfunc (s S) val(a, b int) {}\nfunc (i *In) ptr() int { return 0 }\nfunc g(int) (int, error) { return 0, nil }\nfunc f(s S, p *S, errs ...error) (n int, err error) { errdefer s.val(1, n); errdefer p.val(b: n << 1, a: g(1)?); errdefer p.p.in.ptr(); errdefer func() { err = nil; println(n) }(); errdefer func(a int) int { return a }(n); if n > 0 { err := 1; _ = err; errdefer s.f(1, 2); errdefer s.i.m(n, \"a\") }; for i := range 3 { errdefer println(i, n == 1, errs); continue }; errdefer close(make(chan int)); errdefer In.ptr(); errdefer (*In).ptr(&s.in); errdefer delete(map[string]int{}, $\"{n}\"); errdefer struct{ f func() }{}.f(); errdefer s.f([]int{}...); return g(2) }\nfunc h[T any](v T) (_ T, _ error) { errdefer h(v); errdefer h[int](1); l := func() (T, error) { errdefer println(v); return h(v) }; errdefer l(); return v, nil }\n",
		"package p\nfunc f() error { errdefer; errdefer x; errdefer f; errdefer f.; errdefer func() {}; errdefer func() { f. }(); errdefer (f)(); errdefer f(; errdefer recover(); errdefer int(1); errdefer len(\"\"); errdefer := 1; errdefer.x(); errdefer(1); errdefer\nf(); errdefer 1(); errdefer \"a\"; errdefer map[int]int{}(); errdefer chan int(nil); errdefer interface{ m() }(nil).m(); x := match 1 { 1 => { errdefer f(); return 1 }, _ => 2 }; errdefer: goto errdefer }\nfunc g(n int) int { errdefer f(); if n > 1 { errdefer g(n) }; return 1 }\nfunc h() (err error) { errdefer func() { recover() }(); go func() { errdefer f() }(); defer func() { errdefer f() }(); return }\ntype errdefer struct{ errdefer }\n",
		"package p\ntype T struct{ a, b *T }\nfunc f(x *T, xs []int) error { errdefer (0); errdefer (f); errdefer (f(x, xs)); errdefer (*x).a; errdefer (xs)[1:]; errdefer (f(x, xs))?; errdefer (x)?.a?.b; errdefer (x)?; errdefer (if x == nil { 1 } else { 2 }); errdefer (y => y); errdefer (f(x, xs)?); errdefer (T{}); errdefer (any(x)).(int); errdefer (f)(x, xs); errdefer (x ?? x).a; errdefer (xs,); L: errdefer (L); if errdefer (f)(); true { }; for errdefer (f); ; errdefer (f)() { }; g := () => errdefer (f)(); match 1 { 1 => errdefer (f), _ => errdefer (f)() }; errdefer (f,)(x, xs); assert (x == nil); assert (xs).x; assert (x)?.a; return nil }\n",
		"package p\ntype A A\nfunc (A) A() { errdefer 0() }\nfunc f() { errdefer f(); l := () => { errdefer f() }; l() }\nvar x = () => errdefer\nvar y = func() (err int) { errdefer f(); return }\n",
		"package p\ntype T struct{}\nfunc (*T) Helper() {}\nfunc (*T) Fatalf(string, ...any) {}\nfunc f(t *T, n int) (error, int) { assert; assert n; assert n == ; assert n ==\n1; assert , \"a\"; assert n == 1, ; assert n == 1, n; assert (n); assert (n == 1), \"a\"; assert -n; assert *t == t; assert []int; assert []int{1}[; assert !; assert n is A(x) && x; assert nope(, \"a\"; assert func() { assert n }; assert () => { assert false }; assert n == 1 { }; assert := 1; assert++; assert.x = 1; assert: goto assert; assert <-n; assert match n { _ => { assert n > 1; return } }, $\"{assert}\"; x := match n { _ => { assert n == 1, \"%\"; return 1 } }; return nil, x }\nfunc g(t *T) { for assert := range 3 { assert assert == 1 }; { t := 1; assert t == 2 }; func(t int) { assert true }(1); l := t => { assert t }; defer func() { assert recover() == nil }(); if assert { } }\nfunc h(t *T, t2 T) { _ = t => assert; assert 1 << 2 == 4.5; assert 1 == \"a\"; assert len(assert) }\nvar x = func(T) { assert true }\ntype assert struct{ assert *assert }\n",
		"package p\nenum S { C(r float64), E }\nenum L { A, B }\ntype B bool\nfunc f(x, y int, m map[int]B, xs []int, a [2]int, s S, l L, v any, in bool) (int, error) { ok := x in []int{1, y} && l in []L{L.A} || !(x in m) && m[x]; if x in m && s is S.C(r) && r in []float64{1, 2} { return 1, nil } else if !(y in m) { _ = y } else { _ = x }; for x in xs && y in a { x++ }; for !(x in []int{g(1)?, 2,}) { }; _ = g(1)? in []int{1, 2} in []bool{ok, in}; var b B = x in m; b = x in xs; _ = b || y in []int{x}; switch { case x in []int{1, 2}, x in m: }; f := k => k in m; return match x { y if y in xs => 1, _ if v in []any{nil, 1, \"a\"} => { return 2, nil }, _ => g(if x in m { 1 } else { x })? }, nil }\nfunc g(x int) (int, error) { defer func(in bool) { _ = in in []bool{in} }(x in [3]int{x}); return x, nil }\nvar v = 1 in []int{1} && 1 in map[int]int{}\n",
		"package p\nfunc f(x int, m map[string]int, in []int) { _ = x in; _ = x in [; _ = x in []; _ = x in [1; _ = x in [1,; _ = x in [1 2]; _ = x in m; _ = in in in; _ = x in [m, in]; _ = nil in [1]; _ = x in nil; _ = x in y; _ = y in [x]; _ = x in \"a\"; _ = x in x; for v in in { }; for i, v in in { }; if x in { }; if x in [1] { } else if x in [ { }; x in in; x in [1] = true; x in [1]++; in(x); in.x; go x in [1]; _ = x in\n[1]; _ = [1, 2]; _ = x in [1...]; _ = x in [a: 1]; _ = x in struct{}{}; const c = 1 in [1]; match x in in { true => {} }; in: goto in }\nvar a [1 in [1]]int\ntype T[P in] struct{ in int }\n",
		"package p\ntype T struct{}\nfunc (*T) Helper() {}\nfunc (*T) Fatalf(string, ...any) {}\nfunc f(t *T, x int, m map[int]bool, xs []int) { assert x in []int{1, 2}; assert x in m, \"a\"; assert !(x in m) || x in xs && x == 1; assert f2(1) in []int{f2(2), x, f2(3)} || x in [2]int{}; assert !(f2(1) in []int{1, f2(2)} && x in xs); assert x in; assert x in [; assert x in [] }\nfunc f2(x int) int { return x }\n",
		"package p\nenum S { C(r float64), E }\nenum L { A, B }\nfunc f(s S, l L, ok bool, n int, g func(int) (int, error)) (int, error) { x := match (s, l, ok) { (S.C(r), L.A, true) if r > 1 => 1, (S.C(_), _, x) => if x { 2 } else { 3 }, (S.E, L.B, _), (_, L.A, false) => 4, (S.E, L.A, true) => { return 5, nil } }; for { match (n, g(n)?) { (1, m int) => { n = m; continue }, (_, 2) => { break }, _ => {} }; break }; return match (l, ok) { (L.A, true) => x, (L.B, _), (_, false) => g(x)? }, nil }\n",
		"package p\nenum S { C(r float64), E }\nenum L { A, B }\nfunc f(s S, l L, n int, v any) { _ = match l { (L.A, L.B) => 1, _ => 2 }; _ = match s { (0, 0) => 1, S.C((a, b float64)) => 2, _ => 3 }; _ = match n { (1, 2) if n > 0 => 1, (a, b int) => a }; _ = match v { (nil, 1) => 1, _ => 2 }; _ = s is S.C((1, 2)); _ = l is (L.A, L.B) }\n",
		"package p\nenum L { A, B }\nfunc f(l L, ok bool) { _ = match (l, ok) { (L.A) => 1, (L.A, true, 1) => 2, L.B => 3, (x, y bool) => 4, ((L.A, true)) => 5, (L.A, ) => 6, _ => 7 }; _ = match (l,) { _ => 1 }; _ = match l { (L.A, true) => 1 }; match (l, ok) { }; match (nil, f()) { (a, b) => {} }; _ = (l, ok) }\n",
		"package p\nimport (\"errors\"; \"io\"; \"io/fs\")\nvar errX = errors.New(\"x\")\ntype C string\nfunc (C) Error() string { return \"\" }\nconst cE C = \"c\"\nenum R { Ok(n int), Bad(err error) }\nfunc f(err error, r R, n int, ok bool) (int, error) { x := match err { nil => 0, io.EOF, (errX), cE => 1, (e *fs.PathError) if e.Op != \"\" => 2, (err *fs.PathError) if ok => len(err.Path), (_ *fs.PathError), (_ C) => 3, (t interface{ Timeout() bool }) if t.Timeout() => 5, _ => 4 }; y := match (err, n) { (io.EOF, 0) => 1, (e *fs.PathError, m) => m + len(e.Path), _ => 2 }; z := match r { R.Bad(e *fs.PathError) => len(e.Op), R.Bad(io.EOF) => 1, _ => 0 }; if err is (e *fs.PathError) && e.Op != \"\" || err is io.EOF { return x + y + z, err }; b := !(err is (_ C)) && err is cE; _ = b; return x, nil }\n",
		"package p\nimport \"io\"\nfunc f(err error, a any) { _ = match err { io.EOF => 1 }; _ = match err { (e int) => 1, 1 => 2, f() => 3, e => 4, _ => 5 }; _ = err is nil; _ = err is e; _ = err is (e io.Reader); _ = a is (e *int); _ = err is (x *T, y); _ = match err { (_ *T), io.EOF => 1, (e *T), io.EOF => 2, _ => 3 }; _ = match err { (e *T) => 1, (e *U) => 2 } }\n",
		"package p\nimport (\"fmt\"; \"io\"; \"strings\")\nenum O { S(v any), N }\ntype c float64\nfunc (c) String() string { return \"\" }\nfunc f(v any, s fmt.Stringer, o O, r io.Reader, n int) int { x := match v { (n int) => n, (n string) => len(n), nil => 0, _ => 1 }; y := match v { (i int) if i > n => i, 1, \"a\" => 2, (_ []int), (_ map[int]int) => 3, (s fmt.Stringer) => len(s.String()), _ => 4 }; z := match s { (k c) => int(k), (b *strings.Builder) => b.Len(), (t fmt.Stringer) => len(t.String()) }; w := match o { O.S(i int) => i, O.S(_ string), O.N => 1, O.S(_) => 2 }; u := match (v, r) { (i int, w io.Writer) => i + len(fmt.Sprint(w)), (_, _ *strings.Reader) => 1, _ => 2 }; if v is (i int) && i > 0 { return i }; ok := v is (_ string) && !(r is (_ io.Writer)); _ = ok; return x + y + z + w + u }\n",
		"package p\nimport \"fmt\"\nfunc f(v any, s fmt.Stringer, n int) { _ = match v { (n int) => n }; _ = match s { (n int) => n, _ => 0 }; _ = match v { (n Nope) => 1, _ => 0 }; _ = match (v, v) { (x, y int) => y, _ => 0 }; _ = v is nil; _ = v is y; _ = v is (x any); _ = n is (m int); _ = match v { (n int), (s string) => 1, _ => 0 }; _ = match v { _ => 0, (n int) => n } }\n",
		// Patterns for slices and structs.
		"package p\nimport \"errors\"\nvar errX = errors.New(\"x\")\nenum S { C(r float64), L(xs []int), E }\ntype Q struct { L []string; Err error; V any }\ntype P struct { A int; Ok bool; S S; Q; Arr [2]bool; Next *P }\nfunc g() ([]string, error)\nfunc f(p P, xs []string, ps []P, is bool) (int, error) { x := match p { P{A: 1, Ok: true} => 1, P{L: [\"a\", b, ...rest]} if len(rest) > 1 => len(b), P{S: S.C(r), Arr: [true, _]} => int(r), P{Q: Q{Err: errX}} => 2, P{Err: e *E} => e.n, P{V: n int, Next: nil} => n, P{S: S.L([..., last])} => last, P{A: a} => a }; y := match g()? { [] => 0, [\"x\", ...] => { return 1 }, [a, _, b string, ...c []string] => len(a + b) + len(c), [_], [_, _] => 2, [...all] => len(all) }; z := match (xs, p) { ([a], P{Ok: true}) => len(a), ([_, ...], _) if is => 1, _ => 3 }; match ps { [P{A: 1}, ..., P{A: 2}] => {}, [] => { return x, nil }, _ => {} }; if xs is [\"a\", b, ...] && b != \"\" { return y, nil } else if (p is P{A: 1, Ok: false}) || xs is [] { return z, nil }; for g()? is [_, ...c] { _ = c }; ok := (p is P{L: [], Err: nil}) == (xs is [\"a\", \"b\"]); _ = !(xs is [_]) && ok; return if (p is P{S: S.L([1, ...])}) { 1 } else { 2 }, nil }\ntype E struct { n int }\nfunc (*E) Error() string { return \"\" }\n",
		"package p\ntype P[T any] struct { V T; L []T; a [3]T }\nfunc f[T comparable](p P[T], q P[P[int]], v T) T { _ = match p.a { [x, ...] if x == v => 1, [_, _, z] => 2 }; _ = match q { P[P[int]]{V: P[int]{V: 1}} => 1, P{V: P{L: [2, ...]}} => 2, _ => 3 }; return match p { P{L: [..., x, _]} => x, P[T]{V: y} => y } }\n",
		"package p\nenum S { C(r float64), E }\ntype P struct { A int; S S; L []int }\nfunc f(p P, q *P, s []int, a [2]int, t S) { _ = match s { [ => 1; _ => 2 }; _ = match s { [a b] => 1, [...] => 2 }; _ = match s { [..., ...x] => 1, [x, x] => 2, [x..., y] => 3 }; _ = match s { [... x, 1:2] => 1 }; _ = match a { [_] => 1, [_, _, _] => 2, [...r] => 3 }; _ = match p { P{1, S.E, nil} => 1, P{A: 1, A: 2}, P{B: 1} => 2, P{A: , S} => 3, P{a.b: 1} => 4, P{A: x, L: x} => 5 }; _ = match q { P{A: 1} => 1, _ => 2 }; _ = match t { P{} => 1, [] => 2, S.C([r]) => 3, S.C{r: 1} => 4, S.C(...) => 5 }; _ = s is [...]; _ = s is [1, x]; _ = !(s is [x]); _ = p is P{}; if p is P{A: 1} { }; if s is [ { }; if (p is P{A: }) { }; _ = p is P; _ = p is (P{A: 1}); _ = [1, 2]; _ = [a, ...b]; x := []int{...s}; _ = match s { []int{1} => 1, [2]int{} => 2, _ => 3 }; _ = match p { struct { A int }{A: 1} => 1, (P{A: 1}) => 2, P{A: (1)}, P{A: 1 + 2, S: (S.E)} => 3 }; _ = 1 in [1, ...s]; _ = match p { P{A: 1, L: [1, 2 => 1 } }\n",
		// Statements without braces in arms.
		"package p\nimport \"errors\"\nenum L { A, B, C(n int) }\ntype S struct{ a, b int; l []string; m map[int]int; p *int }\nfunc g(n int) (int, error) { return n, errors.New(\"x\") }\nfunc f(s *S, l L, n int, c chan int, v any) (x int, err error) { match l { L.A => s.a++, L.C(k) if k > 1 => s.m[k] -= 2, L.C(k) => x = g(k)? $\"{k}\", _ => c <- n }; match n { 1 => s.p ??= new(1), 2 => x = if n > 1 { g(1)? } else { 2 }, m if m > 3 => s.l[g(m)?] = $\"{m}\"; _ => (s.b) <<= 1 }; match v { (k int) => x = match k { 0 => 1, _ => { x++; return k } }, (e error) => err = e, _ => {} }; match (n, l) { (1, L.C(k)) => x = k, _ => x-- }; return x, err }\nfunc h(l L, n int, s string) { x := match l { L.A => n++, _ => 1 }; _ = (k int) => match k { 0 => n++, _ => n = k }; var y func(int) = k => match k { 0 => n++, _ => n = k }; match n { 0 => s++, 1 => n = \"a\", 2 => z = 1, 3 => 1 = n, 4 => n = , 5 => n += , 6 => n := 1, 7 => a, b = b, a; 8 => /* a */ n /* b */ ++ /* c */, // d\n_ => // e\nn--\n}; for { match n { 0 => n++, _ => n = go (g(1), g(2)) } } }\nvar w = match 1 { 1 => q++, _ => 2 }\nvar q = 1\n",
		// Enums of errors.
		"package p\nimport \"io\"\nenum E error { A(kind string, id int) = $\"{kind} {id:03d}\", B(err, e error) = $\"b: {err:w} {e:w} {io.EOF:w}\", C = \"c\", D(e E, error string) = e.Error() + func() string { return $\"{error}\" }(), F(err error) = ($\"{err:w}\") }\nenum G[T any] error { A(v T) = $\"{[]T{v}}\"; B = \"\" }\nenum H { A(x int), B }\nfunc (h H) Error() string { return match h { H.A(x) => $\"{x}\", H.B => \"b\" } }\nfunc (e E) Is(err error) bool { return err is E.A(_, 1) }\nfunc f(err error, v E) int { if err is E.A(k, _) && k != \"\" || err is E.C { return 1 }; for err is E.B(E.A(k, _), _) && k != \"\" { }; ok := err is H.A(1) == (v is E.D); _ = ok; return match err { E.A(k, id) if id > 1 => len(k), E.B(E.A(_, 2), E.C) => 1, E.C, E.B => 3, G[int].A(v) => v, H.A(x) => x, H.B => 4, nil => 2, _ => match (v, err) { (E.A(_, id), E.A(_, n)) => id + n, (_, E.C) => 1, _ => 2 } } }\n",
		"package p\nconst e = 1\nenum E error { A, B(x int), C(x int) = x, D(x, y int) = $\"{x:w} {z} {e}\", F(, G(err error) = \"\" + $\"{err:w}\", H = , I(x int) = $\"{}\", J(x int) = $\"{x.}\" }\nenum G[T any] error { A(v T) = v, B(f func(T) error) = $\"{f(nil)?}\" }\nenum H { A(x int) = $\"{x}\", B }\nfunc (e E) Error() string { return \"\" }\nfunc f(err error) { _ = match err { E.A() => 1, E.B(x, y) => 2, E.C(x string) => 3, (E.D(_, _)) => 4, G.A(v) => 5, H.B => 6, E.Z => 7 }; if err is E.B( { }; _ = err is E. }\n",
		// Types where there are values, before the brace of an if statement.
		"package p\nimport \"fmt\"\nenum E { X(v any), Y }\nfunc f(v any, e E, n int) { _ = match v { ([]int), (s fmt.Stringer) => 0, []E, *[]int, func() => 1, (struct{}) if n > 0 => 2, _ if ([2]int) => 3, (m int) if -(map[int]int) => m, _ => 4 }; _ = match e { E.X(([]E)), E.Y => 0, _ => 1 }; _ = v is ([]int) && !(v is -(struct{})) }\n",
		// Calls that become those of the functions with a format.
		"package p\nimport (\"errors\"; \"fmt\"; \"log\"; \"os\")\ntype U struct{ l *log.Logger; u *U }\nfunc f(u *U, err error, n int, g func() (int, error)) (_ int, e error) { u?.l.Println($\"{n}\"); u?.u?.l.Print($\"{g()?}\"); (u ?? u.u).l.Panicln($\"{u?.u}\"); fmt.Fprintln(os.Stdout, $\"{g()?} {n}\"); _ = errors.New($\"{err:w} {u?.u ?? u}\"); _ = (errors.New($\"{err:w}\")).Error(); defer fmt.Println(errors.New($\"{err:w}\")); go fmt.Print($\"{n}\"); errdefer fmt.Println($\"{e}\"); errdefer log.Print(errors.New($\"{e:w}\")); _ = errors.New(text: $\"{err:w}\"); _ = (errors.New)(($\"{if n > 0 { err } else { nil }:w}\")); x := match n { 1 => errors.New($\"{g()?}: {err:w}\"), _ => fmt.Errorf(\"%w\", err) }; log.Fatalln($`{n}\n{x}`); return n, errors.New($\"{err:w}{fmt.Sprint($\"{n}\")}\") }\n",
		"package p\nimport (\"fmt\"; \"io\"; \"log\"; \"testing\")\nfunc f(t *testing.T, tb testing.TB, lg *log.Logger, w io.Writer, err error, n int, g func() (int, error)) (_ int, e error) { fmt.Printf($\"{n}%\\n\"); _ = fmt.Sprintf(($\"{g()?}\")); fmt.Fprintf(w, $\"{n} {g()?}\"); _ = fmt.Appendf(nil, $\"{n:x}\"); lg.Printf($\"{n}\"); (*log.Logger).Printf(lg, $\"{n}\"); t.Errorf($\"{n}\"); tb.Logf($\"{n}\"); testing.TB.Skipf(tb, $\"{n}\"); defer t.Logf($\"{n}\"); go fmt.Printf($\"{n}\"); errdefer log.Printf($\"{e}\"); fmt.Printf($\"{n}\", n); _ = fmt.Errorf(format: $\"{err:w}\"); fmt.Fprintf(format: $\"{g()?}\", w: w); defer fmt.Fprintf(format: ($\"{n}\"), w: w); return n, fmt.Errorf($\"{g()?}: {err:w} {fmt.Errorf($\"{n}\")}\") }\n",
		"package p\nimport \"fmt\"\nfunc f(err error) { _ = fmt.Errorf($\"{err:w}\" + \"\"); defer fmt.Errorf($\"{err:w}\"); fmt.Printf($\"{err:w}\"); _ = fmt.Errorf($\"{err:w}\", 1) }\n",
		"package p\nimport (\"errors\"; \"fmt\")\nfunc f(err error, n int) { _ = $\"{err:w}\"; _ = errors.New($\"{err:w}\" + \"\"); _ = errors.New($\"{n:w}\"); defer errors.New($\"{err:w}\"); go errors.New($\"{err:+w}\"); fmt.Println($\"{err:w}\"); _ = errors.New($\"{$\"{err:w}\"}\"); g := errors.New; _ = g($\"{err:w}\"); _ = errors.New($\"{err:5w}{nope:w}\") }\n",
		// Interfaces that types have to implement.
		"package p\nimport (\"fmt\"; \"io\")\n@[implements: S[K, V], fmt.Stringer, // why\nio.Closer]\ntype C[K comparable, V any] struct{ m map[K]V }\ntype S[K comparable, V any] interface { Get(K) V }\nfunc (c *C[K, V]) Get(k K) V { return c.m[k] }\nfunc (C[_, _]) String() string { return \"\" }\nfunc (*C[K, V]) Close() error { return nil }\ntype (\n\t@[implements: error] F func() // a\n\t@[implements: io.Reader,\n]\n\tR struct{ io.Reader }\n)\nfunc (F) Error() string { return \"\" }\n@[flag, json, implements: fmt.Stringer] enum P { A @[json: \"a\"], B }\n@[implements: interface{ m(x O[T]) T }] enum O[T any] { V(v T), N }\nfunc (o O[T]) m(x O[T]) T { return match o { O.V(v) => v, _ => x.m(o) } }\n",
		"package p\nimport \"io\"\n@[implements: ] type A int\n@[implements] type B int\n@[implements: io., C, [] type C int\n@[implements: io.Reader, io.Reader, D, int, nope] type D int\n@[implements: json: 1, error] type E = int\n@[implements: T] type G[T any, io any] struct{ io T }\n@[implements: error, json] enum H { X }\n@[json, implements: interface{ m( ] enum I { X @[implements: error] }\nfunc f() { @[implements: error] type J int; @[implements: error] x := 1 }\n@[implements: error] var x int\n@[implements: error] type ( K int; @[flag] L int )\n@[implements: error",
		// Values that are arguments in queries of SQL.
		"package p\ntype DB struct{}\nfunc (*DB) Query(query string, args ...any) (int, error) { return 0, nil }\nfunc (DB) Exec(ctx, sql string, args ...interface{}) error { return nil }\nconst t = \"it's\"\nenum K { A, B }\nfunc f(db *DB, id int, name string, m map[string]*DB) (n int, err error) { n = db.Query($\"select {t:s} {t} {K.A:$} {id:$} 100% {if id > 1 { name } else { t }:$}\")?; errdefer db.Query($\"{id:?} {err:?}\"); defer db.Exec(sql: $\"{f(db, 1, name, nil)?:$} {name:q}\", ctx: $\"{name}\"); go db.Exec(name, ($\"{{{id:?}}} {name:s}\")); x := m[$\"{id}\"]?.Query($`{match id { 1 => name, _ => { return 1, nil } }:?}\n{func(query string, a ...any) int { return len(a) }($\"{id:?}{id:?}\"):?}`)? $\"{id}\"; q := db.Query; return q($\"{x:?} {DB.Exec(*db, name, $\"{n:?}\"):?} {q($\"{x:s}\") ?? 1:?}\") }\n",
		"package p\nfunc q(query string, args ...any) string { return query }\nfunc f(id int, s string, as []any) { q($\"{id} {nope:?} {id:$}\"); q($\"{id:?} ?\", 1); q($\"'{id:?}' {id:$}\", as...); _ = $\"{id:?}\"; q(\"a\" + $\"{s:$}\"); q($\"$1 {id:$} -- {id:$}\"); q($\"{q:?} {q(1):?} {:?} {id:?d} {id:??}\"); q(args: $\"{id:?}\", query: s); q(query: $\"{id:?}\", query: $\"{id:$}\"); q($\"/* {id:?} */ $a$ {s} {id:?} {q($\"{id:?}\", 1)}\") }\n",
		// Variables that are closed at the end of their block.
		"package p\nimport \"io\"\ntype F struct{ n int; p *F }\nfunc (f *F) Close() error { return nil }\ntype L struct{ n int }\nfunc (L) Close() {}\nfunc open(n int) (*F, error) { return &F{n: n}, nil }\nfunc f(xs []int, v any, c chan int) (n int, _ string, err error) { use a := open(1)?; for i, x := range xs { use b := open(x)? $\"{i}\"; if x == 1 { continue }; if x == 2 { break }; if b.n > 3 { return x, \"\", nil }; use l := L{x}; l.n++ }; outer: for { for { use l := &L{1}; select { case <-c: break outer; default: continue outer } } }; { use l := L{2}; return 1, \"\", nil } }\nfunc g[T io.Closer](t T, xs ...T) (err1 error) { use a := t; for _, x := range xs { use b := x; done, next := 1, 2; _, _ = done, next }; h := () => { use c := L{1}; return c.n }; _ = h(); return match xs { [] => nil, _ => { use d := t; return a.Close() } } }\n",
		"package p\ntype L struct{ n int }\nfunc (L) Close() {}\ntype F struct{ *L }\nfunc (F) Close() error { return nil }\nfunc pair() (int, error) { return 1, nil }\nfunc f(xs []int) (n int, err error) { for _, x := range xs { n, err := pair(); g := () => n; p := &err; use l := L{n}; n, m := x, g(); _, _, _ = n, m, p; switch { case x > 1: use f := F{&l}; fallthrough; case x > 2: use k := l; goto end; default: use k := F{}; panic(1) }; end: } ; if m := 1; n > m { use l := L{1}; return pair() } else if n > 2 { use f := F{}; return pair()? + 1, nil } ; for { use l := L{3}; if n > 1 { return } } }\nfunc h(n int) int { for i := 0; i < n; i++ { use l := L{i}; if l.n > 3 { return i }; func() { println(i) }() }; { use l := L{0}; n = l.n }; return n }\n",
		"package p\ntype L struct{ n int }\nfunc (L) Close() {}\nfunc (l *L) Reset() error { return nil }\nfunc f(l L) error { use l; use a, b := l, l; use a = l; use l.n := 1; use; use _ := l; use a := 1; use b := nope(); use c := l; c = l; c, d := l, 1; { use e := l; defer c.Close(); errdefer c.Close(); recover(); k: use e := l; goto k; defer func() { recover() }() }; if use e := l; true { }; for use e := l; ; { }; use (e) := l; use e := l.Reset()?; use g := (l); return nil }\nfunc use(use int) { use := 1; use(use) }\nvar x = () => { use f := L{} }\nvar y = match 1 { 1 => { use f := L{}; return f.n }, _ => 2 }\n",
		"package p\ntype L struct{ n int }\nfunc (L) Close() {}\nfunc (l *L) Reset() error { return nil }\nfunc f(l L) error { use _ := l; use a := 1; use b := nope(); use c := l; c = l; c, d := l, 1; { use e := l; defer c.Close(); errdefer c.Close(); recover(); k: use e := l; goto k; defer func() { recover() }() }; use g := (l); use e := l.Reset()?; return nil }\nfunc g(xs []L) { for i, x := range xs { n, m := 1, 2; h := () => n; defer h(); use l := x; n, k := m, 2; _, _ = k, i; break; }; use r := (&L{}).Reset; use s := &L{}; s.Reset()? }\nvar x = () => { use f := L{} }\nvar y = match 1 { 1 => { use f := L{}; return f.n }, _ => 2 }\n",
		"package p\ntype P[T any] struct{ a [2]T; b T }\nfunc f(p P[int], q P[P[int]]) int { return match p { P[int][0]{} => 0, p.a.b{b: 1} => 2, P[int].b{} => 3, nope.b.c{} => 4, P[int]{b: 1} => 5, _ => 6 } + match q { P[P[int]][0]{} => 0, P{b: P[int][0]{}} => 1, P{b: P[int]{b: 2}} => 2, _ => 3 } + (if p is P[int][0]{} && q is P[P[int]][nope][1]{} { 1 } else { 2 }) }\n",
		"package p\ntype P[T any] struct{ b T }\nfunc f(p P[int]) int { if p is P[int][1:]{b: 2} { return 3 }; return match p { P[int][1:]{} => 1, P[1:2:3]{b: 1}, _ => 2 } }\n",
		"package p\ntype P[T any] struct{ a [0]T }\nfunc f() int { return match 0 { P[P[int]][0]{} => 0, P[int].a.b{} => 1, P{} => 2 } }\n",
		"package p\ntype P[T any] struct{ v T; l []T }\nenum E[T any] { V(x T), N }\nfunc f(p P[P[int]], e E[int]) int { return match p { P{l: [x]} => 0, P[0]{v: P[1]{}} => 1, P[[]int]{} => 2, P[*(P[2])]{} => 3, P[(int)]{} => 4, _ => 5 } + match e { E[0].V(x) => x, E[int][1].N => 1, E[*int].V(_) => 2, E[1, 2].V(E[3].N) => 3, E.N => 4, _ => 5 } + (if e is E[0].N && e is E[int, string].V(y) { y } else { len(E[0].N, E[1].V(2)) }) }\n",
		"package p\nimport (\"fmt\"; \"io/fs\"; \"strings\")\ntype P[K comparable, V any] map[K]V\nenum E { X(v any), Y }\nfunc f(v any, err error, s fmt.Stringer, e E, xs []int) (int, error) { if v is int || v is *P[string, []int] && xs is [] || xs is [_, ...] { return 1, nil } else if !(v is []any) && err is *fs.PathError && err is fs.ErrExist { v = 1 } else { for v is map[string]any || e is E.X(w) && w is [2]int { v = nil } }; g := (v any) => v is func(int) (string, error) || v is <-chan int; n := if s is *strings.Builder && s.String() != \"\" { 1 } else if e is E.X(_ int) { 2 } else { 3 }; switch { case v is struct{ a int }, v is interface{ M() }: n++ }; return match v { (n int) if !(v is string) => n, _ if g(v) == v is P[int, int] => n, _ => h(v is E)? }, nil }\nfunc h(b bool) (int, error) { return 0, nil }\nvar ok = any(1) is int\n",
		"package p\nenum E { X(v any), Y }\ntype T struct{ a any }\nfunc f(v any, err error, n int, e E, t T) { _ = v is (int); _ = v is any; _ = v is *; _ = v is []; _ = v is [3]; _ = v is [] T; _ = v is []\nint; _ = v is map[int]; _ = v is chan; _ = v is func; _ = v is struct{; _ = n is int; _ = e is int; _ = e is *E; _ = err is int; _ = v is Nope; _ = v is *Nope; _ = v is nope.T; _ = v is ; if v is { }; if v is *T { }; if v is T{} { }; _ = v is P[int]; _ = v is int | string; _ = v is [...]int; _ = match v { int => 1, *T, string => 2, E => 3, _ => 4 }; _ = match (v, v) { (int, n int) => n, (any, _) => 1 }; _ = match e { E.X(int) => 1, int => 2 }; _ = []any{} is [int, ...string]; _ = t is T{a: []int}; _ = v is int.x; _ = v is int(1); _ = v is int is bool }\n",
		"package p\ntype P[T A] struct{ v T; l []T; a [1]A }\nfunc A[A A](p, q P[P[int]]) A { match p { P{l: [x]} => x, A[0]{a} => 0 } }\n",
		// Texts that a pattern takes apart.
		"package p\nimport (\"time\"; \"encoding\"; \"net/netip\")\ntype Path string\n@[json] enum L { A, B }\nenum E { T(n int, s string), Q }\ntype H struct { N string; V Path }\ntype P struct { a string }\nfunc (p *P) UnmarshalText(b []byte) error { if string(b) is $\"{a}-{_}\" { p.a = a }; return nil }\nfunc g() (string, error) { return \"\", nil }\nfunc f(s string, q Path, e E, h H, xs []string, n int) (int, error) { x := match s { \"\" => 0, $\"a{i int}\" if i > n => i, $\"{_}/{l L}/{t time.Time}\" => t.Year() + int(l), $\"{{{a}}} {b bool}{{\" if b => len(a), $`{p P}\\{k uint8}` => len(p.a) + int(k), $\"{_ netip.Addr}:{_ uint16}\", $\"{_}/x\" if n > 1 => 2, r => len(r) }; y := match e { E.T(1, $\"{a} {b}\") => a + b, E.T(_, $\"{_ float64}%\") => \"\", _ => g()? }; if (h is H{N: \"h\", V: $\"{v}:{_ int}\"}) && v != \"\" || xs is [$\"-{_}\", ..., $\"{_ rune}\"] { return 1, nil } else if q is $\"/{d time.Duration}\" { return int(d), nil }; for s is $\"{h},{t}\" && h != \"\" { s = t }; z := match (s, n) { ($\"{a}={b}\", 1) => { if a == b { return b }; return a }, ($\"x{_}\", _) => y, _ => \"\" }; f := (t string) => t is $\"{_}!\"; _ = f(z); return match g()? { $\"{n int}\" => n, _ => x }, nil }\nvar _ encoding.TextUnmarshaler = &P{}\n",
		"package p\nenum L { A }\nfunc f(s string, n int, b []byte, v any) int { _ = match s { $\"{a}{b}\" => a, $\"{a}\" => a, $\"{int}\" => 1, $\"{a L}\" => 1, $\"{a []int}/\" => 1, $\"{n.x}/\" => 1, $\"{f(1)}\" => 1, $\"{a}/{a}\" => a, $\"{a}\", $\"b{a}\" => 1, $\"{_}/\", $\"{_}/\" => 1 }; _ = n is $\"{a}\"; _ = b is $\"a{_}\"; _ = v is $\"a{_}\"; _ = s is $\"{a}\"; _ = s is $\"a\"; _ = s is $\"\"; _ = match v { $\"{a}!\" => 1, _ => 2 }; _ = match s { $\"{a nope}\" => a, $\"{a *int}!\" => a, $\"{a}b\" => 1 }; if s is $\"{a}!\" { } else { a }; return a }\n",
		"package p\nfunc f(s string) { _ = match s { $\"{\" => 1, $\"{a\" => 1, $\"{}\" => 1, $\"{a }b{\" => 1, $\"{a:d}\" => a, ($\"{a}/\") => a, $\"{a b c}\" => 1, $\"{...a}\" => 1, $\"\\q{a}\" => a, $\"{a.}\" => 1, $\"{a x.}\" => 1, $\"{[]}\" => 1, $\"{$\"{a}\"}/\" => 1, $`{\na\nb}` => 1 }; if s is $\"{ { }; s is $\"{a}/\" && a. ; for s is $\"{a int\n}\n",
		// Texts of several lines.
		"package p\nimport (\"fmt\"; \"errors\")\nconst a = \"\"\"\n\tx `y` {z} %d\n\t  \"q\"\n\n\t\\n\"\"\"\nconst b, c = \"\"\"\n\t\"\"\", len(\"\"\"\n a\n  b\n \"\"\")\ntype T struct { s string = \"\"\"\n\td\n\t\"\"\" }\nfunc f(s string, n int, err error) (string, error) { fmt.Printf(\"\"\"\n\t%d {}\n\t\"\"\", n); if err != nil { return \"\", errors.New($\"\"\"\n\t\tno {s}: {err:w}\n\t\t\"\"\") }; x := $\"\"\"\n\ta {n:03d} {{b}} `c` {match n { 0 => \"\"\"\n\t\tzero\"\"\", _ => $\"\"\"\n\t\t{n}\"\"\"\" }}\n\t 100% {max(\nn, 1)}\"\"\"; _ = \"\"\"\n\tab\"\"\"[1:]; if s is $\"\"\"\n\tk {v int}\n\t\"\"\" { return $\"{v}\", nil }; return x + s, nil }\n",
		"package p\nconst a = \"\"\" x\n\ty\"\"\"\nconst b = \"\"\"\"\"\"\nconst c = \"\"\"\n\tx\n  y\n\t\"\"\"\nconst d = \"\"\"a\"\"\"\nimport \"\"\"\n\tfmt\"\"\"\ntype T struct { a int \"\"\"\n\tjson\"\"\" }\nfunc f(n int) { _ = $\"\"\"\n\t{n\n\t} {\"\"\"\n\ta\"\"\" + $\"\"\"\n  {n}\"\"\"} { \"\"\"\n}\nvar x = \"\"\"\n\tnever ends\nfunc g() {}\n",
		"package p\r\nconst a = \"\"\"\r\n\tx\r\n\r\n\t y\r\n\t\"\"\"\r\nfunc f(n int) string { return $\"\"\"\r\n\t{n}\r\n\t  a\r\n\t\"\"\" }\r\n",
		"package p\nfunc f(n int) { g(\"\"\"\n\ta\n\t\"\"\", $\"\"\"\n\tb {n\n\tc\"\"\"); _ = $\"\"\"\n\t{f(}\n\t\"\"\"; _ = \"\"\"\"\n",
		// Several calls at the same time.
		"package p\nimport \"context\"\ntype T struct{ t *T; n int }\nfunc (t *T) get(ctx context.Context, n int = 1) (int, error) { return t.n, nil }\nfunc one() int { return 1 }\nfunc none() {}\nfunc f(ctx context.Context, t *T, m map[int]func() (*T, error)) (n int, err error) { a, b := go (t.get(ctx), t.t.get(n: t.n, ctx: ctx))? $\"{n}\"; go (none(), func() { a++ }(), one()); go (m[a](), func() error { return nil }())? e => e; x, err, y := go (m[b](), one()); a, b = go (x.get(ctx, y), one())?; n = go (one(), none()) + go (none(), m[one()]())?.n; println(go (one(), one())); errdefer println(go (one(), none())); return match n { 1 => go (one(), none()), _ if go (one(), none()) > 1 => 2, _ => 3 }, go (none(), func() error { return nil }()) }\nvar v, _ = go (one(), one())\n",
		"package p\nfunc one() int { return 1 }\nfunc f(xs []int) (int, error) { go (0, 0); go (one(), xs)?; a, b := go (one(), (1)); c := go ((2), xs)?; go (int(a), len(xs)); d, e := go (xs, nope()); return go (1, nil) }\n",
		"package p\nfunc g[T any](x T) (T, error) { return x, nil }\nfunc one() int { return 1 }\nfunc f(p *int, c chan int, err1, wg string) (cmp, sync int, _ error) { err2, tmp1 := go (g(<-c), g(err1 + wg))?; { error, nil := go (g(*p), g(cmp))?; _, _ = error, nil }; for i := range go (one(), g(cmp))? { sync, _ = go (one(), one()); go (g(i), g(&i))? }; h := () => go (one(), g(err2))?; if x, y := go (one(), one()); x > y { return go (one(), g(tmp1), h())? }; l: go (one(), one()); goto l; switch go (one(), func() {}()) { case 1: go (one(), one()) }; return go (one(), g(1)) }\n",
		"package p\nfunc g() (int, error) { return 1, nil }\nfunc one() int { return 1 }\nfunc f(p *int) error { go (g()?, g())?; go (one(), one())?; a := go (g(), g()); go (one(), 1, int(2), len(\"a\"), nope()); go (g()); x := go (); y := go (g(), g())? + 1; _ = go (go (g(), g()), one()) ?? 1; go (p?.x(), one()); z := go (nope(), g())?; defer go (one(), one()); go go (one(), one()); return go (g(), g())? }\n",
		"package p\nfunc one() int { return 1 }\ntype T [go (0, one())]int\nvar a, b = go (0, 1.5)\nvar c = go (nil, 'a')\nvar d = go (a == b, \"a\", one)\nfunc f(x [go (2, nil)]int) { a, b := go (0, 1 == 2); go (nil, one()); c := go (nil, nil); for range go (1, 2) {} }\n",
		"package p\nimport \"context\"\ntype T struct{ t *T; n int }\nfunc (t *T) get(ctx context.Context, n int = 1) (int, error) { return t.n, nil }\nfunc (t *T) Close() error { return nil }\nfunc one() int { return 1 }\nfunc none() {}\nfunc f(ctx context.Context, ts []*T, m map[string]func() (*T, error)) (n int, err error) { a := go(one()) for i, t := range ts { if t == nil { continue }; b := t.get(ctx)? $\"{i}\"; use u := t.t; errdefer none(); return match b { 1 => u.n, _ => { c := t.t?.n ?? 2; return c } } }?; go for { none() }; go for k, g := range m { t := g()?; m[k] = nil; t.n = len(a) }? e => e; x, err := go(2) for range one() { one() }; for range go for _, v := range x { v } {}; errdefer println(go for range x { none() }); h := () => go for _, v := range a { go for range v { m[\"a\"]() } }?; return go for _, v := range a { v }[0], go for range h() { none(); return err } }\nvar v = go for i := range 3 { i }\n",
		"package p\nfunc one() (int, error) { return 1, nil }\nfunc f(xs []int, c chan string, s func(func(int, string) bool), str string) ([]string, error) { go for i, x := range xs { xs[i] = x; if x > 1 { return }; for { if x > 2 { break }; continue } }; a, b := go for v := range c { v }, 1; go(b) for i, r := range str { switch i { case 1: return r, nil; default: return 0, nil } }; for i, v := range s { d := go for range i { v }; _ = d }; go for i, v := range s { if i > 1 { return \"\", nil }; one()?; return v }?; l: go for range [3]int{} { m: for { continue m } }; goto l; go for _, x := range &[2]int{} { assert x == 1 }; return go for errs := range 2 { limit := errs; wg, failed := limit, one()?; $\"{wg}{failed}\" }, nil }\n",
		"package p\nfunc one() (int, error) { return 1, nil }\nfunc f(xs []int) error { n := 0; go for n = range xs { n++ }; go for _, x := range xs { n = x; break }; go(0) for range xs {}; go(nope) for range nope { nope() }; go for x := range xs { return x; return; return nil; return 1, 2, 3 }?; go for i := 0; i < 1; i++ { one() }; go for { one() }; go for x in xs { one()? }; go() for range xs { one() }; go(1, 2) for range xs { one() }; go (one(), one()) for; a := go for range xs { continue }?; go for range xs { return one() }?; go go for range xs { one() }; defer go for range xs { one() }; b := go for _, x := range xs { match x { 1 => \"a\", 2 => 1, _ => { return } } }; return go for range xs { nil } }\n",
		"package p\ntype T [go for range 2 { 1 }]int\nvar a, b = go for i := range 2 { i, nil }\nvar c = go for _, r := range \"a\" { if r == 'a' { return nil }; return &r }\nfunc g[T any](xs []T, f func(T) error) error { go(8) for _, x := range xs { f(x) }?; return go for x := range func(yield func(T) bool) {} { f(x) } }\nfunc f(x [go for range 2 { 1 }]int) { d := go for range 3 { 1.5 }; e := go for range 3 { nil }; h := go for range 3 { () => 1 }; go for _, w := range h { w() } }\n",
		"package p\nfunc f(A)\nfunc f(a []A) A { go for 0 % A := range b { 0()? } }\n",
		// Composite literals in headers, lines that end in is or in, and names of arguments that are in their places.
		"package p\ntype P struct{ X, Y int; f func(int) int }\ntype L []int\ntype G[A any] struct{ A A }\nfunc f(p P, v any, c bool) (int, error) { if p.X == 1 && v == P{X: 1} { return 1, nil } else if G[int]{1}.A == 1 || c { a: for { break a } }; for _, x := range L{1, 2,} { _ = x }; for q := (&P{X: 1}); *q != P{X: f2(1)?, f: x => x}; q = &P{} { }; if q := P{}; q == P{Y: 1} { }; switch P{X: 1}.X { }; switch q := P{}; q { case P{}: }; x := match P{X: 1} { P{X: 1} => 1, _ => 2 }; y := go for _, v := range L{1}{ v }; z := go for range L{1} { 1 }[0]; if v is\nP { }; if v is // c\n\n*P || x in\nL{1} && P{X: 1} in []P{p} { return x + y[0] + z, nil }; return if v == P{X: 1} { 1 } else { 2 }, nil }\nfunc f2(x int, y ...int) (int, error) { return f2(x: 1, 2, 3)?, nil }\n",
		"package p\ntype P struct{ X, Y int }\nfunc f(p P, x int, ok bool) { if p == P{X: 1}\n if p == P{X}; if p == P{1, }; if ok{x}; if p == P{} ; for P{1 { }; for range P{1}{2}; if p == P{1}.X.{ }; if p == P{1}[ { }; switch P{1} ; match P{a => b}; match P{} ; go for range P{1}.X { x }; for i := P{1}; { }; for ; P{1}; { }; if P{;} { }; x is\n; x in\n; if x is\n{ }; f(x: 1, p, ok: true, 2, 3); f(p: p, x, ok: ok, 1, x...); f(p: , 1) }\n",
		// Several patterns in an arm with the same variables.
		"package p\nenum S { C(r float64), Q(w float64), R(w, h float64), N }\ntype P struct{ X int; S S }\nfunc (P) Error() string { return \"\" }\nfunc f(s S, v any, err error, t string, n int) float64 { match s { S.C(r), S.Q(r) => println(r), S.R(w, 1), /* a */ S.R(2, w) if w > 1 => println(w), _ => {} }; match (s, n) { (S.C(s), _), (S.N, 1), (S.Q(s), 2) => {}, (S.C(s), 1), (S.Q(s), n) if s > 1 => println(s), _ => {} }; match v { P{X: x}, (x int), $\"{x int}\" => println(x), _ => {} }; x := match err { P{X: x}, P{X: x, S: nil} => x, _ => 1 }; match t { $\"a{t}\", $\"b{t}\", t => println(t, x) }; return match s { S.C(r), S.Q(r), S.R(r, _) => r, S.N => 0 } }\n",
		"package p\nenum S { C(r float64), Q(w float64), N }\nfunc f(s S, v any) { match s { S.C(r), S. => r; S.C(r), S.Q( => r; S.C(r), S.N => r; r, S.C(r) => r; S.C(r), S.Q(w) if => w; S.C(r),\n S.Q(r\n }; match v { (x int), (x string) => x; (x int), => x; x, y } }\n",
		// Patterns that ask an interface or a pointer for the type that they have.
		"package p\ntype P struct{ X int; V any; Next *P }\nfunc (P) Error() string { return \"\" }\nenum O[T any] { S(v T), N }\nfunc f(v any, p *P, err error, pp **P) int { if v is P{X: 1, V: P{X: x}} && x > 1 { return x } else if v is O[int].S(n) { return n } else if !(v is $\"a{_}\") { return 1 }; if p is P{Next: P{Next: nil, V: O[P].N}} || *pp is P{} { return 2 }; for err is P{X: x} && x > 1 { return x }; ok := v is P{} == (p is P{X: 1}); _ = ok; _ = match p { P{X: 1} => 1, nil => 2, P{V: $\"{s}\"} => len(s), !nil => 3 }; return match (v, err) { (P{X: x}, P{Next: P{}}) => x, (O[int].S(1), nil) => 1, ($\"{a int8}\", _) => int(a), (O[int].N, _), (P{}, _) => 2, _ => 0 } }\n",
		"package p\ntype P struct{ X int; V any; Next *P }\nenum O { S(v int), N }\nfunc f(v any, p *P, err error) { if v is P{; v is P{X: ; v is P{X: 1, {}; if p is P{Y: }; p is *P{X: x}; if v is **P{X: 1} { }; err is O.S(; v is O.; v is O.S(x\n; v is $\"{; x := match v { P{X: => 1; *P{} => 2; P => 3; $\"{x y}\" if => 4 }; match p { P{X: 1; nil, P => 1; [*P{X: a}] => a; P{Next: *P{ => 2 } }\n",
	} {
		f.Add([]byte(s))
	}
	files, _ := filepath.Glob("testdata/lower/*.gty")
	for _, name := range files {
		src, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(src)
	}
}

// FuzzAddTypes checks that the types that goty infers can be added to any code
// without syntax errors, that it does the same then, and that doing it again
// changes nothing.
func FuzzAddTypes(f *testing.F) {
	addSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		src := transpile.Parse(token.NewFileSet(), "/src/p.gty", data)
		if src.Err != nil || !src.HasGoty() {
			return
		}
		typed, _ := addTypes(data)
		if again, _ := addTypes(typed); !bytes.Equal(again, typed) {
			t.Errorf("adding types again to\n%s\ngives\n%s", typed, again)
		}
		plain := func(src []byte) string {
			// Without the type checker's, if it needs none, it is not the same.
			fset := token.NewFileSet()
			f := transpile.Parse(fset, "/src/p.gty", src)
			types, errs := typecheck(f, fset)
			res, err := f.Translate(transpile.Plain, types)
			if err != nil || errs != nil {
				return "error"
			}
			return withoutVarTypes(t, res.Go)
		}
		if got, want := plain(typed), plain(data); got != want {
			t.Errorf("the translation with types is\n%s\nand without them\n%s", got, want)
		}
	})
}

// checkGo checks that the syntax of a translation is right.
func checkGo(t *testing.T, code []byte) {
	t.Helper()
	if _, err := parser.ParseFile(token.NewFileSet(), "a.go", code, parser.SkipObjectResolution); err != nil {
		t.Fatalf("the translation is not Go: %v\n%s", err, code)
	}
}

// checkMap checks the map of a translation of src. If inOrder is set, the
// translation must have all of the source once, in its order. In the translation
// of a broken file, nodes can overlap.
func checkMap(t *testing.T, src []byte, r *transpile.Result, inOrder, broken bool) {
	t.Helper()
	srcPos, outPos := 0, 0
	var copies []srcmap.Segment
	for _, s := range r.Map.Segments() {
		if s.Out != outPos || inOrder && s.Src != srcPos {
			t.Fatalf("segment %+v does not follow the previous one", s)
		}
		if s.Copied && !bytes.Equal(src[s.Src:s.Src+s.SrcLen], r.Go[s.Out:s.Out+s.OutLen]) {
			t.Fatalf("copied segment %+v holds different bytes", s)
		}
		if s.Copied && !s.Again {
			copies = append(copies, s)
		}
		srcPos += s.SrcLen
		outPos += s.OutLen
	}
	if outPos != len(r.Go) || inOrder && srcPos != len(src) {
		t.Fatalf("segments cover %d and %d bytes, want %d and %d", srcPos, outPos, len(src), len(r.Go))
	}
	slices.SortFunc(copies, func(a, b srcmap.Segment) int { return cmp.Compare(a.Src, b.Src) })
	for i, s := range copies {
		if !broken && i > 0 && copies[i-1].Src+copies[i-1].SrcLen > s.Src {
			t.Fatalf("segments %+v and %+v copy the same", copies[i-1], s)
		}
	}
}

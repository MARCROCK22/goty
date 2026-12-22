package types_test

import (
	"strings"
	"testing"
)

// TestErrorEnumDecl tests the objects that an enum of errors declares.
func TestErrorEnumDecl(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`enum E error { A = "a", B = "b" }`, `
			type E interface{isE(); error}
			type EA struct{}
			func (EA).isE()
			func (EA).Error() string
			type EB struct{}
			func (EB).isE()
			func (EB).Error() string`},
		{`enum E error { A(kind string, id int) = $"{kind} {id}", B(err error) = $"b: {err:w}", C(a, b error) = ($"{a:w} {b:w}"), D(e E) = e.Error() }; func (e E) Code() int { return len(e.Error()) }`, `
			type E interface{Code() int; isE(); error}
			type EA struct{Kind string; Id int}
			func (EA).isE()
			func (EA).Error() string
			func (EA).Code() int
			type EB struct{Err error}
			func (EB).isE()
			func (EB).Error() string
			func (EB).Unwrap() error
			func (EB).Code() int
			type EC struct{A error; B error}
			func (EC).isE()
			func (EC).Error() string
			func (EC).Unwrap() []error
			func (EC).Code() int
			type ED struct{E E}
			func (ED).isE()
			func (ED).Error() string
			func (ED).Code() int`},
		{`enum E[T any] error { A(v T) = $"{v} {[]T{v}}", B = "b" }; var x, y error = E.A(1), E[int].B`, `
			type E[T any] interface{isE(T); error}
			type EA[T any] struct{V T}
			func (EA[T]).isE(T)
			func (EA[T]).Error() string
			type EB[T any] struct{}
			func (EB[T]).isE(T)
			func (EB[T]).Error() string`},
		// The fields have not the names of the methods.
		{`enum E error { A(error string, unwrap int) = $"{error} {unwrap}" }`, `
			type E interface{isE(); error}
			type EA struct{Error_ string; Unwrap_ int}
			func (EA).isE()
			func (EA).Error() string`},
	} {
		info, errs := checkGotySrc(t, "package p\n"+test.code+"\n")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		want := strings.ReplaceAll(strings.TrimSpace(test.want), "\t\t\t", "")
		if got := declared(info.pkg); !strings.HasSuffix(got, want) {
			t.Errorf("%s:\ngot:\n%s\nwant:\n%s", test.code, got, want)
		}
	}
}

// TestErrorEnumErrors tests the errors in the declarations of enums of errors.
func TestErrorEnumErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`enum E error { A(x int, y string) = f(x) + y + z }; func f(n int) string { x := n; return "" }; const z = "z"`, `1:76: declared and not used: x`},
		{`enum E error { A = "a" + b() }; func b() string { return E.A.Error() }; var e error = E.A`, ``},
		{`enum E error { A(x int) = match x { 1 => "one", n if n > 3 => $"{n}", _ => if x < 0 { "less" } else { "more" } } }`, ``},
		{`enum E error { A(fs []func() int) = $"{fs[0]()} {run(() => len(fs))}" }; func run(f func() int) int { return f() }`, ``},
		{`enum E error { A, B(x, y int), C = "c" }`, `1:16: variant A needs its message, as others of E, an enum of errors: A = "..."; 1:19: variant B needs its message, as others of E, an enum of errors: B(x, y) = $"{x} {y}"`},
		{`enum E error { A(x int) = x, B = nil, C = 'c', D = e, e = "e" }`, `1:55: the name of a variant must begin with an upper case letter: E; 1:27: cannot use x (variable of type int) as string value in the message of E.A; 1:34: cannot use nil as string value in the message of E.B; 1:43: cannot use 'c' (untyped rune constant 99) as string value in the message of E.C; 1:52: undefined: e`},
		{`enum E error { A(x int) = $"{X} {y}", B = $"{x}" }`, `1:30: undefined: X; 1:34: undefined: y; 1:46: undefined: x`},
		{`enum E error { A(x int, err error) = $"{x:w} {err:w} {f()?}" }; func f() (int, error) { return 0, nil }`, `1:41: cannot use x (variable of type int) as error value in a string, with the format w: int does not implement error (missing method Error); 1:58: cannot use ? in a function whose last result is not error`},
		{`enum E error { A(err error) = "a: " + $"{err:w}" }`, "1:46: the format w is only for a string that is the whole argument of errors.New or fmt.Errorf, or the message of an enum of errors, as in errors.New($\"read: {err:w}\")"},
		{`enum E error { A = "a" }; func (e E) Error() string { return "" }; func (e E) Unwrap() error { return nil }; func (e E) Is(error) bool { return false }`, `1:38: E cannot have a method Error: the messages of its variants give it to them; 1:79: E cannot have a method Unwrap: the messages of its variants give it to them`},
		{`enum E error { A = "a" }; type error int`, `1:8: the type of an enum of errors must be the predeclared error, but the package declares another error`},
		{`@[json] enum E error { A = "a" @[json: "b"] }`, `1:3: an enum with data cannot have the attribute json: in Go, it is an interface; 1:34: a variant of an enum with data cannot have the attribute json: in Go, it is a struct`},
		{`enum E error { A(x int) = $"{x}" }; var x = E.A(1).Unwrap()`, `1:52: E.A(1).Unwrap undefined (type E has no field or method Unwrap)`},
		{`enum E error { A(x E) = x.Error(), B = "b" }; var x error = E.A(E.B); var y string = E.B`, `1:86: cannot use E.B (value of interface type E) as string value in variable declaration`},
		{`enum E error { A(x int) = func() string { return $"{x}" }() }`, ``},
	} {
		_, errs := checkGotySrc(t, "package p\n//line f:1:1\n"+test.code+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestMatchErrorVariants tests the patterns for variants with data of enums that are errors,
// which errors.As looks for in an error.
func TestMatchErrorVariants(t *testing.T) {
	const decls = `; enum E error { A(kind string, id int) = kind, B(err error) = $"{err:w}", C = "c" }; enum G[T any] error { A(v T) = "a", B = "b" }; ` +
		`enum H { A(x int), B }; func (h H) Error() string { return "h" }; enum S { A(x int), B }; type T interface { Code() int }; var err error; var n int; var e E`
	for _, test := range []struct{ code, want string }{
		{`n = match err { nil => 0, E.A(kind, id) if id > 1 => len(kind), E.A("x", id) => id, E.B(E.A(_, 2)) => 1, E.B(E.C) => 2, E.C => 3, E.A => 4, _ => 5 }`, ``},
		{`n = match err { H.A(x) => x, H.B, G[int].B, G[string].A => 2, G[int].A(v) => v, G[string].B => 1, _ => 4 }`, ``},
		{`n = match (err, e) { (E.A(_, id), E.B(E.C)) => id, (E.B(E.A(_, id)), E.A) => id, _ => 1 }`, ``},
		{`if err is E.A(kind, id) && id > len(kind) { n = id }; _ = err is E.C || err is E.B(G[int].A(3))`, ``},
		{`n = match e { E.A(_, id) => id, E.B(E.A(_, id)) => id, E.B => 1, E.C => 2 }`, ``},
		{`n = match err { E.A => 1, E.A(_, 1) => 2, E.B(E.C) => 3, E.B(E.C) if n > 1 => 4, E.B(_) => 5, E.B(io) => 6, _ => 7 }`,
			`1:38: duplicate pattern E.A(_, 1) in match expression; 1:28: 	previous pattern; 1:69: duplicate pattern E.B(E.C) in match expression; 1:54: 	previous pattern; 1:106: duplicate pattern E.B in match expression; 1:93: 	previous pattern; 1:110: declared and not used: io`},
		{`n = match err { (_ E) => 1, E.C => 2, E.C => 3, _ => 7 }`, `1:50: duplicate pattern E.C in match expression; 1:40: 	previous pattern`}, // the first one is for errors.Is, which can call a method of the user
		{`n = match err { (_ E) => 1, E.A => 2, (_ T) => 3, E.B => 4, H.A => 5, _ => 7 }`, `1:40: duplicate pattern E.A in match expression; 1:28: 	previous pattern; 1:62: duplicate pattern E.B in match expression; 1:28: 	previous pattern`},
		{`n = match err { G.A(v) => 1, G.B => 2, _ => 7 }`, `1:28: G.A needs its type arguments, which an error does not say: G[int].A; 1:41: G.B needs its type arguments, which an error does not say: G[int].B`},
		{`n = match err { S.A(x) => x, S.B => 2, _ => 7 }`, `1:28: S.A is not an error, so errors.As cannot look for it in err: the enum needs a method Error, or the type error; 1:41: S.B is not an error, so errors.As cannot look for it in err: the enum needs a method Error, or the type error`},
		{`n = match err { E.A(x) => 1, E.C() => 2, E.D(x) => 3, E.A(x int, y) => x + y, (E.C) => 4, _ => 7 }`, `1:33: E.A has 2 data, not 1: E.A(kind, id); 1:44: E.C has no data: write it without (); 1:55: enum E has no variant D; 1:72: x has type string, not int; 1:90: a variant in a pattern cannot be in parentheses`},
		{`n = match err { E.A(_, id) => id }`, `1:16: match is not exhaustive: missing _`},
		{`n = match err { A(kind, id) => id, E.X => 1, Nope.A(x) => x, _ => 1 }`, `1:28: undefined: A; 1:49: enum E has no variant X; 1:57: undefined: Nope`},
	} {
		_, errs := checkGotySrc(t, "package p\n//line f:1:1\nfunc _() { "+test.code+" }"+decls+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

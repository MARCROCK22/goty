package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const nilPrelude = ifExprPrelude + `
type (
	User struct {
		Name    string
		Age     *int
		Address *Address
		Self    *User
		Tags    map[string]int
		Friends []*User
		Array   [4]int
		Any     any
		Run     func(int) int
		Err     error
		Home    Address
	}
	Address struct{ City string; Zip *string }
	Values  map[string]*int
	List    []int
	Hook    func()
	Opt[T any] struct{ V T; P *T }
	Ptr[T any] interface{ *T; Get() T }
	PUser   *User
)

func (*User) Hello() string                     { return "" }
func (*User) Do()                               {}
func (*User) Two() (int, string)                { return 0, "" }
func (*User) Find(string) (*User, error)        { return nil, nil }
func (*User) Close() error                      { return nil }
func (*User) With(*User) *User                  { return nil }
func (User) Val() int                           { return 0 }
func (Values) Len() int                         { return 0 }
func (*Values) Set()                            {}
func (List) Len() int                           { return 0 }
func (Hook) Call() int                          { return 0 }
func (*Opt[T]) Get() T                          { var x T; return x }
func (*Address) Error() string                  { return "" }

func user() *User                  { return nil }
func users() (*User, *User)        { return nil, nil }
func find() (*User, error)         { return nil, nil }
func number() int                  { return 0 }
func identity[T any](x T) T { return x }
func count() (int, bool)           { return 0, false }
func atoi(string) (int, error)     { return 0, nil }
func half(int) (float64, error)    { return 0, nil }
func lookup(string) (string, bool) { return "", false }
func flagged() (string, Flagged)   { return "", false }
func failed() (error, bool)        { return nil, false }
func generic[T any](x T) (T, error) { return x, nil }
func cut(string) (string, string, bool) { return "", "", false }
func wrapped() (int, *Address)     { return 0, nil }
func three() (int, bool, error)    { return 0, false, nil }

type Flagged bool

var (
	a, b *User
	v    User
	p, q *int
	p8   *int8
	ps   *string
	pa   *any
	pp   **int
	ad   *Address
	x    any
	vs   Values
	li   List
	hk   Hook
	us   map[string]*User
	ms   map[string]User
	mp   map[string]*int
	mf   map[string]float64
	o    *Opt[string]
	pu   PUser
)
`

// TestChainType tests the type of the operands with a "?.", and that of each
// "??" after them, as TestIfExprType does.
func TestChainType(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`_ = a?.Name`, "string"},
		{`_ = a?.Age`, "*int"},
		{`_ = (a)?.Name`, "string"},
		{`_ = (a?.Address).City`, "*Address"},
		{`_ = a?.Address?.City`, "string"},
		{`_ = a?.Address.City + s`, "string"},
		{`_ = a.Self?.Address`, "*Address"},
		{`_ = a?.Self.Self?.Friends[0].Tags["a"]`, "int"},
		{`_ = a?.Friends[1:2]`, "[]*User"},
		{`_ = a?.Any.(int)`, "int"},
		{`_ = a?.Run(1)`, "int"},
		{`_ = a?.Hello()`, "string"},
		{`_ = a?.Val()`, "int"},
		{`_ = a?.Hello`, "func() string"},
		{`a?.Do()`, "novalue"},
		{`a?.Hello()`, "string"},
		{`defer a?.Do()`, "novalue"},
		{`defer a?.Close()`, "error"},
		{`go a?.Do()`, "novalue"},
		{`i, s = a?.Two()`, "(int, string)"},
		{`two2(a?.Two())`, "(int, string)"},
		{`_ = a?.With(b?.Self)`, "*User *User"},
		{`_ = user()?.Name`, "string"},
		{`_ = us["a"]?.Name`, "string"},
		{`_ = e?.Error()`, "string"},
		{`_ = if1?.M`, "func()"},
		{`if1?.M()`, "novalue"},
		{`_ = vs?.Len()`, "int"},
		{`_ = li?.Len()`, "int"},
		{`_ = hk?.Call()`, "int"},
		{`_ = o?.V + o?.Get() + *o?.P`, "string string *string"},
		{`_ = pu?.Name`, "string"},
		{`_ = (if c { a } else { b })?.Name`, "string"},
		{`_ = len(a?.Array)`, "[4]int"},
		{`_ = [...]int{len(a?.Array): 1}`, ""}, // it is not a constant
		{`for range a?.Friends {}`, "[]*User"},
		{`switch a?.Any.(type) { case nil: }`, "any"},
		{`switch x := a?.Any.(type) { case int: _ = x }`, "any"},
		{`if n := a?.Tags["a"]; n > 0 {}`, "int"},
		{`f := a?.Run; f(1)`, "func(int) int"},
		{`_ = $"{a?.Name}"`, "string"},
		{`_ = func() *User { return a?.Self }`, "*User"},
		{`e = a?.Address`, "*Address"},
	} {
		info, errs := checkNil(t, "func _() {\n//line f:1:1\n"+test.code+"\n}")
		if test.want == "" {
			if errs == nil {
				t.Errorf("%s: no error", test.code)
			}
			continue
		}
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		if got := chainTypes(info); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// chainTypes is like nodeTypes for the operands with a "?.".
func chainTypes(f checkedFile) string {
	var list []string
	ast.Inspect(f.file, func(n ast.Node) bool {
		if x, ok := n.(ast.Expr); ok && f.info.Chains[x] != nil {
			if tv := f.info.Types[x]; tv.IsValue() {
				list = append(list, types.TypeString(tv.Type, func(*types.Package) string { return "" }))
			} else {
				list = append(list, "novalue")
			}
		}
		return true
	})
	return strings.Join(list, " ")
}

func checkNil(t *testing.T, code string) (checkedFile, []string) {
	t.Helper()
	return checkGotySrc(t, nilPrelude+code)
}

// TestChainOrder tests the order of the chains in an operand, and that a "?" for
// an error is not one.
func TestChainOrder(t *testing.T) {
	const code = `func _() error { _ = find()??.Address?.City; a?.Find("")??.Do(); _ = find()?.Name; _ = a?.Find("")?; return nil }`
	info, errs := checkNil(t, code)
	if errs != nil {
		t.Fatal(errs)
	}
	var got []string
	ast.Inspect(info.file, func(n ast.Node) bool {
		if x, ok := n.(ast.Expr); ok {
			for _, t := range info.info.Chains[x] {
				got = append(got, types.ExprString(t))
			}
		}
		return true
	})
	const want = `find()?? find()??.Address? a? a?.Find("")?? a?`
	if got := strings.Join(got, " "); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestChainErrors(t *testing.T) {
	for _, test := range []struct{ decl, want string }{
		{`func _() { _ = v?.Name }`, `1:16: cannot use ?. on a value that is never nil: v (variable of struct type User)`},
		{`func _() { _ = s?.Name }`, `1:16: cannot use ?. on a value that is never nil: s (variable of type string)`},
		{`func _() { _ = a?.Home?.City }`, `1:16: cannot use ?. on a value that is never nil: a?.Home (variable of struct type Address)`},
		{`func _() { _ = number()?.Name }`, `1:16: cannot use ? on number() (value of type int): its last result is not error, and it is never nil`},
		{`func _() { _ = users()?.Name }`, `1:16: multiple-value users() (value of type (*User, *User)) in single-value context`},
		{`func _() { _ = takesAny()?.Name }`, `1:16: takesAny() (no value) used as value`},
		{`func _() { _ = nil?.Name }`, `1:16: cannot use ?. on nil`},
		{`func _() { _ = User?.Name }`, `1:16: User (type) is not an expression`},
		{`func _() { _ = len?.Name }`, `1:16: len (built-in) must be called`},
		{`func _() { _ = unsafe?.Name }`, `1:16: use of package unsafe not in selector`},
		{`func _() { _ = nope?.Name }`, `1:16: undefined: nope`},
		{`func _() { _ = a?.Nope }`, `1:19: a?.Nope undefined (type *User has no field or method Nope)`},
		{`func _() { _ = a?.Nope?.Name }`, `1:19: a?.Nope undefined (type *User has no field or method Nope)`},
		{`func _() { _ = find()?.Name }`, `1:22: cannot use ? in a function whose last result is not error`},
		{`func _() { vs?.Set() }`, `1:16: cannot call pointer method Set on Values`},
		{`func _[T any](x T) { _ = x?.Name }`, `1:26: cannot use ?. on a value that is never nil: x (variable of type T constrained by any)`},
		{`func _[T any, P Ptr[T]](x P) { _ = x?.Get() }`, ``},

		{`func _() { a?.Name = s }`, `1:12: cannot assign to a?.Name: there is no variable if what is before the ?. is nil`},
		{`func _() { a?.Tags["a"]++ }`, `1:12: cannot assign to a?.Tags["a"]: there is no variable if what is before the ?. is nil`},
		{`func _() { a?.Self.Name += s }`, `1:12: cannot assign to a?.Self.Name: there is no variable if what is before the ?. is nil`},
		{`func _() { (a?.Name), i = s, 1 }`, `1:12: cannot assign to (a?.Name): there is no variable if what is before the ?. is nil`},
		{`func _() { (a?.Self).Name = s; *a?.Age = 1 }`, ``}, // as in Go, they panic
		{`func _() { _ = &a?.Name }`, `1:17: invalid operation: cannot take address of a?.Name (value of type string)`},
		{`func _() { _, _ = a?.Tags["a"] }`, `1:19: assignment mismatch: 2 variables but 1 value`},
		{`func _() { a?.Name }`, `1:12: a?.Name (value of type string) is not used`},
		{`func _() { _ = a?.Do() }`, `1:16: a?.Do() (no value) used as value`},
		{`func _() { defer a?.Run }`, `f:1:24: expression in defer must be function call`},
		{`const _ = len(a?.Array)`, `1:11: len(a?.Array) (value of type int) is not constant`},
		{`func _() { _ = a?.Name{1} }`, `1:19: a?.Name is not a type`},
		{`var _ a?.Name`, `f:1:8: expected ';', found '?'`},
		{`var _ = a?.Name`, ``},
	} {
		_, errs := checkNil(t, "//line f:1:1\n"+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

// TestCoalesceType is like TestIfExprType.
func TestCoalesceType(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		// A chain.
		{`_ = a?.Name ?? "nobody"`, "string"},
		{`_ = (a?.Name) ?? "nobody"`, "string"},
		{`_ = a?.Home ?? v.Home`, "Address"},
		{`_ = a?.Array ?? [4]int{}`, "[4]int"},
		{`_ = a?.Tags["a"] ?? 1`, "int"},
		{`f = a?.Home.City ?? "" == s`, ""},
		{`c = a?.Home.City ?? "" == s`, "string"},

		// A nil.
		{`_ = a ?? b`, "*User"},
		{`_ = a ?? nil`, "*User"},
		{`_ = a ?? &User{}`, "*User"},
		{`_ = e ?? me`, "error"},
		{`_ = me ?? e`, "error"},
		{`_ = x ?? 1`, "any"},
		{`_ = x ?? s`, "any"},
		{`_ = bs ?? []byte("a")`, "[]byte"},
		{`_ = m ?? map[string]int{}`, "map[string]int"},
		{`_ = fn ?? func() {}`, "Func"},
		{`_ = fn ?? () => {}`, "Func"},
		{`_ = a.Run ?? n => n + 1`, "func(int) int"},
		{`_ = a.Run ?? id`, "func(int) int"},
		{`_ = a ?? b ?? user()`, "*User *User"},
		{`_ = (a ?? b) ?? user()`, "*User *User"},
		{`_ = (a ?? b).Name`, "*User"},
		{`_ = (a ?? b)?.Name`, "*User"},
		{`_ = a ?? if c { b } else { nil }`, "*User"},
		{`_ = user() ?? &v`, "*User"},
		{`_ = pu ?? a`, "PUser"},
		{`_ = a ?? pu`, "*User"},

		// What a pointer points to.
		{`i = p ?? 1`, "int"},
		{`i = p ?? i`, "int"},
		{`i = p ?? q ?? 1`, "int int"},
		{`i8 = p8 ?? 1`, "int8"},
		{`_ = a ?? v`, "User"},
		{`_ = a ?? User{}`, "User"},
		{`_ = a?.Age ?? 18`, "int"},
		{`_ = a?.Age ?? 18 >= 18`, "int"},
		{`_ = pa ?? 1`, "any"},
		{`_ = pa ?? x`, "any"},
		{`_ = pp ?? p`, "*int"},
		{`_ = pp ?? nil`, "**int"},
		{`_ = p ?? if c { 1 } else { 2 }`, "int"},
		{`_ = p ?? if c { i } else { 2 }`, "int"},
		{`_ = p ?? 2.0`, "int"},
		{`_ = pu ?? v`, "User"},
		{`f := func(int) int { return 1 }; pf := &f; _ = pf ?? identity`, "func(int) int"},

		// A map.
		{`_ = m["a"] ?? 1`, "int"},
		{`_ = (m["a"]) ?? 1`, "int"},
		{`_ = mf["a"] ?? 1`, "float64"},
		{`_ = ms["a"] ?? v`, "User"},
		{`_ = us["a"] ?? a`, "*User"},
		{`_ = us["a"]?.Name ?? s`, "string"},
		{`i = mp["a"] ?? 1`, "int"},
		{`_ = vs["a"] ?? p`, "*int"},

		// A call with an error or a bool.
		{`_ = atoi(s) ?? 1`, "int"},
		{`_ = (atoi(s)) ?? 1`, "int"},
		{`_ = lookup(s) ?? "a"`, "string"},
		{`_ = flagged() ?? s`, "string"},
		{`_ = find() ?? a`, "*User"},
		{`_ = find() ?? nil`, "*User"},
		{`_ = find() ?? v`, "User"},
		{`_ = find() ?? x => x`, ""},
		{`_ = count() ?? 1`, "int"},
		{`_ = failed() ?? nil`, "error"},
		{`_ = generic(s) ?? "a"`, "string"},
		{`_ = generic(() => 1) ?? () => 2`, "func() int"},
		{`_ = atoi(s) ?? atoi(s) ?? 1`, "int int"},
		{`_ = atoi(s) ?? m["a"] ?? p ?? 1`, "int int int"},
		{`_ = atoi(s) ?? 1 >= 18`, "int"},
		{`_ = atoi(s) ?? if c { 1 } else { 2 }`, "int"},
		{`_ = a?.Find("a") ?? v`, "User"},
		{`_ = a?.Find(lookup(s) ?? "b") ?? b`, "*User string"},
		{`_ = find() ?? a?.Self`, "*User"},
		{`_ = (find() ?? a)?.Name ?? "a"`, "string *User"},
		{`var y float64 = half(1) ?? 1; _ = y`, "float64"},

		{`takesAny(p ?? 1, m["a"] ?? 1)`, "int int"},
		{`var y float64 = mf["a"] ?? 1; _ = y`, "float64"},
		{`var y error = ad ?? e; _ = y`, "error"},
		{`_ = [...]int{len(a?.Array ?? [4]int{}): 1}`, ""},
		{`switch m["a"] ?? 1 { case 1: }`, "int"},
		{`_ = $"{p ?? 1}"`, "int"},
	} {
		info, errs := checkNil(t, "func _() {\n//line f:1:1\n"+test.code+"\n}")
		if test.want == "" {
			if errs == nil {
				t.Errorf("%s: no error", test.code)
			}
			continue
		}
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		if got := nodeTypes[*ast.CoalesceExpr](info.info, info.file); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestCoalesceErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`_ = s ?? "a"`, `1:5: the left of ?? is never missing: s (variable of type string) (for a zero value, there is cmp.Or)`},
		{`_ = number() ?? 1`, `1:5: the left of ?? is never missing: number() (value of type int) (for a zero value, there is cmp.Or)`},
		{`_ = 1 ?? 2`, `1:5: the left of ?? is never missing: 1 (untyped int constant) (for a zero value, there is cmp.Or)`},
		{`_ = (c == d) ?? c`, `1:5: the left of ?? is never missing: (c == d) (untyped bool value) (for a zero value, there is cmp.Or)`},
		{`_ = v ?? v`, `1:5: the left of ?? is never missing: v (variable of struct type User)`},
		{`_ = (p ?? 1) ?? 2`, `1:5: the left of ?? is never missing: (p ?? 1) (value of type int) (for a zero value, there is cmp.Or)`},
		{`_ = (m["a"] + 1) ?? 2`, `1:5: the left of ?? is never missing: (m["a"] + 1) (value of type int) (for a zero value, there is cmp.Or)`},
		{`_ = nil ?? a`, `1:5: the left of ?? is nil`},
		{`_ = x.(*User) ?? a`, `1:5: the left of ?? cannot be a type assertion, which panics if the value has another type: x.(*User) (comma, ok expression of type *User)`},
		{`_ = takesAny() ?? a`, `1:5: takesAny() (no value) used as value`},
		{`_ = cut(s) ?? "a"`, `1:5: the left of ?? can be one value, or one and an error or a bool, but not cut(s) (value of type (string, string, bool))`},
		{`_ = a?.Two() ?? 1`, `1:5: the left of ?? can be one value, or one and an error or a bool, but not a?.Two() (value of type (int, string))`},
		{`_ = wrapped() ?? 1`, `1:5: the left of ?? can be one value, or one and an error or a bool, but not wrapped() (value of type (int, *Address))`},
		{`_ = three() ?? 1`, `1:5: the left of ?? can be one value, or one and an error or a bool, but not three() (value of type (int, bool, error))`},
		{`_ = atoi(s) ?? "a"`, `1:5: the sides of ?? have different types: int and untyped string`},
		{`_ = atoi(s) ?? nil`, `1:5: the sides of ?? have different types: int and nil`},
		{`_ = atoi(s) ?? nope`, `1:16: undefined: nope`},
		{`_ = atoi(nope) ?? 1`, `1:10: undefined: nope`},
		{`_ = atoi(s) + 1 ?? 2`, `1:5: multiple-value atoi(s) (value of type (int, error)) in single-value context`},
		{`_ = a ?? find()`, `1:10: multiple-value find() (value of type (*User, error)) in single-value context`},
		{`atoi(s) ?? 1`, `1:1: atoi(s) ?? 1 (value of type int) is not used`},
		{`_ = three()? ?? 1`, `1:12: cannot use ? in a function whose last result is not error`},
		{`_ = User ?? a`, `1:5: User (type) is not an expression`},
		{`_ = a ?? User`, `1:10: User (type) is not an expression`},
		{`_ = a ?? takesAny()`, `1:10: takesAny() (no value) used as value`},
		{`_ = nope ?? nope2`, `1:5: undefined: nope; 1:13: undefined: nope2`},
		{`_ = s ?? x => x`, `1:5: the left of ?? is never missing: s (variable of type string) (for a zero value, there is cmp.Or)`},

		{`var y int = p ?? nope; _ = y`, `1:18: undefined: nope`},
		{`y := a?.Age ?? nope; y.z()`, `1:16: undefined: nope`},
		{`s = m["a"] ?? nope`, `1:15: undefined: nope; 1:5: cannot use m["a"] ?? nope (value of type int) as string value in assignment`},

		{`_ = p ?? "a"`, `1:5: the sides of ?? have different types: *int and untyped string`},
		{`_ = p ?? i8`, `1:5: the sides of ?? have different types: *int and int8`},
		{`takesAny(p ?? "a")`, `1:10: the sides of ?? have different types: *int and untyped string`},
		{`_ = m["a"] ?? nil`, `1:5: the sides of ?? have different types: int and nil`},
		{`_ = m["a"] ?? s`, `1:5: the sides of ?? have different types: int and string`},
		{`_ = a?.Name ?? 1`, `1:5: the sides of ?? have different types: string and untyped int`},
		{`_ = a ?? x => x`, `1:5: the sides of ?? have different types: *User and a lambda`},
		{`_ = a ?? if c { i } else { s }`, `1:10: the branches of the if expression have different types: int and string`},
		{`_ = m["a"] ?? 1.5`, `1:15: cannot use 1.5 (untyped float constant) as int value in the right of ?? (truncated)`},
		{`_ = p8 ?? 1000`, `1:11: cannot use 1000 (untyped int constant) as int8 value in the right of ?? (overflows)`},
		{`i8 = p ?? 1`, `1:6: cannot use p ?? 1 (value of type int) as int8 value in assignment`},
		{`var r Iface = ad ?? t1; _ = r`, `1:15: the sides of ?? have different types: *Address and T1`},

		{`p ?? 1`, `1:1: p ?? 1 (value of type int) is not used`},
		{`(a ?? b).Name = s; *(p ?? q) = 1`, ``},
		{`p ?? q = q`, `1:1: cannot assign to p ?? q (neither addressable nor a map index expression)`},
		{`const y = m["a"] ?? 1`, `1:11: m["a"] ?? 1 (value of type int) is not constant`},
	} {
		_, errs := checkNil(t, "func _() {\n//line f:1:1\n"+test.code+"\n}")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestCoalesceAssign tests the statements with "??=".
func TestCoalesceAssign(t *testing.T) {
	const missing = " (for a zero value, there is cmp.Or)"
	for _, test := range []struct{ code, want string }{
		{`a ??= b`, ``},
		{`a ??= nil`, ``},
		{`a ??= &User{}; a.Self ??= a; (a.Address) ??= &Address{}; a.Friends[0] ??= a`, ``},
		{`a.Tags ??= map[string]int{}; a.Tags["a"] ??= 1`, ``},
		{`a.Run ??= n => n + 1; a.Run ??= identity`, ``},
		{`a.Any ??= 1; a.Err ??= a.Address; x ??= a; x ??= nil`, ``},
		{`e ??= a?.Address; e ??= a.Close()`, ``},
		{`p ??= &i; p ??= new(i); p ??= new(1); *pp ??= p; pp ??= &p`, ``},
		{`m["a"] ??= 1; (m["b"]) ??= m["a"]; mf["a"] ??= 1; ms["a"] ??= v; us["a"] ??= a; vs["a"] ??= p`, ``},
		{`m[s + "a"] ??= us["b"]?.Tags["c"] ?? 2`, ``},
		{`m["a"] ??= if c { 1 } else { 2 }; a ??= if c { b } else { nil }`, ``},
		{`mf["a"] ??= match i { 1 => 1, _ => 2.5 }`, ``},
		{`user().Self ??= a; find; `, `1:20: find (value of type func() (*User, error)) is not used`},
		{`var f *User; f ??= a`, ``}, // the statement reads it
		{`if a ??= b; a.Name == s { }; for a ??= b; c; b ??= a { }; switch a ??= b; { }`, ``},
		{`x ??= x => x`, `1:7: cannot infer the type of x: write it, as in (x int) => x`},

		{`s ??= "a"`, `1:1: the left of ??= is never missing: s (variable of type string)` + missing},
		{`a.Name ??= s`, `1:1: the left of ??= is never missing: a.Name (variable of type string)` + missing},
		{`v ??= v`, `1:1: the left of ??= is never missing: v (variable of struct type User)`},
		{`a.Array[0] ??= 1`, `1:1: the left of ??= is never missing: a.Array[0] (variable of type int)` + missing},
		{`*p ??= 1`, `1:1: the left of ??= is never missing: *p (variable of type int)` + missing},
		{`nil ??= a`, `1:1: cannot assign to nil (neither addressable nor a map index expression)`},
		{`_ ??= a`, `1:1: cannot use _ as value or type`},
		{`user() ??= a`, `1:1: cannot assign to user() (neither addressable nor a map index expression)`},
		{`a ?? b ??= a`, `1:1: cannot assign to a ?? b (neither addressable nor a map index expression)`},
		{`x.(*User) ??= a`, `1:1: cannot assign to x.(*User) (neither addressable nor a map index expression)`},
		{`a?.Self ??= b`, `1:1: cannot assign to a?.Self: there is no variable if what is before the ?. is nil`},
		{`ms["a"].Self ??= b`, `1:1: cannot assign to struct field ms["a"].Self in map`},
		{`User ??= a`, `1:1: User (type) is not an expression`},
		{`number ??= nil`, `1:1: cannot assign to number (neither addressable nor a map index expression)`},
		{`nope ??= nope2`, `1:1: undefined: nope; 1:10: undefined: nope2`},
		{`a ??= nope`, `1:7: undefined: nope`},
		{`a, b ??= b, a`, `1:6: assignment operation ??= requires single-valued expressions`},
		{`a, b ??= users()`, `1:6: assignment operation ??= requires single-valued expressions`},
		{`a ??= users()`, `1:7: multiple-value users() (value of type (*User, *User)) in single-value context`},
		{`a ??= takesAny()`, `1:7: takesAny() (no value) used as value`},
		{`a ??= find()?`, `1:13: cannot use ? in a function whose last result is not error`},

		{`p ??= 1`, `1:7: cannot use 1 (untyped int constant) as *int value in assignment: the right of ??= has the type of the left (write new(1))`},
		{`p8 ??= 1`, `1:8: cannot use 1 (untyped int constant) as *int8 value in assignment: the right of ??= has the type of the left (write new(int8(1)))`},
		{`p ??= i + 1`, `1:7: cannot use i + 1 (value of type int) as *int value in assignment: the right of ??= has the type of the left (write new(i + 1))`},
		{`a ??= v`, `1:7: cannot use v (variable of struct type User) as *User value in assignment: the right of ??= has the type of the left (write new(v))`},
		{`p ??= 1.5`, `1:7: cannot use 1.5 (untyped float constant) as *int value in assignment`},
		{`p8 ??= 300`, `1:8: cannot use 300 (untyped int constant) as *int8 value in assignment`},
		{`p8 ??= 3.0`, `1:8: cannot use 3.0 (untyped float constant 3) as *int8 value in assignment: the right of ??= has the type of the left (write new(int8(3.0)))`},
		{`p ??= "a"`, `1:7: cannot use "a" (untyped string constant) as *int value in assignment`},
		{`p ??= i8`, `1:7: cannot use i8 (variable of type int8) as *int value in assignment`},
		{`m["a"] ??= "a"`, `1:12: cannot use "a" (untyped string constant) as int value in assignment`},
		{`m["a"] ??= nil`, `1:12: cannot use nil as int value in assignment`},
		{`a ??= if c { i } else { b }`, `1:14: cannot use i (variable of type int) as *User value in assignment`},
	} {
		_, errs := checkNil(t, "func _() {\n//line f:1:1\n"+test.code+"\n}")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
	for _, test := range []struct{ code, want string }{
		{`func _[K comparable, V any](m map[K]V, k K, v V) { m[k] ??= v }`, ``},
		{`func _[T any, P *T](p P, x T) { p ??= &x }`, ``},
		{`func _[T any](x, y T) { x ??= y }`, `1:25: the left of ??= is never missing: x (variable of type T constrained by any)`},
		{`func _() error { a ??= find()?; us["a"] ??= find()? "b"; return nil }`, ``},
	} {
		_, errs := checkNil(t, "\n//line f:1:1\n"+test.code)
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

package types_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const optionalPrelude = `package p

type Str interface { String() string }

type Patch struct {
	Name?  string  ` + "`json:\"name\"`" + `
	Email? *string ` + "`json:\"email\"`" + `
	Age?   int
	Tags?  []string
	Type?  Str
	ID     int
}

type Outer struct {
	Patch
	In? Patch
	P   *Patch
}

type G[T any] struct {
	V? T
	L? []T
}

type Lit struct{ s string }

func (Lit) String() string { return "" }

func two() (string, error) { return "", nil }

func try() (Patch, error) { return Patch{}, nil }

enum Two { P(a, b Patch) }

func show(...any) {}

func f(p Patch, ptr *Patch, o Outer, g G[int], h G[*int], un struct{ A? int ` + "`x:\"y\"`" + ` }) {
//line f:1:1
`

// TestOptional checks the code that uses fields that can be absent.
func TestOptional(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		// What gives them a value.
		{"p.Name = `x`; p.Email = nil; p.Email = new(string); p.Age = 3; ptr.Tags = nil; (p.Type) = Lit{}; o.Name, o.In = `x`, p", ""},
		{"var err error; p.Name, err = two(); show(err); for p.Age = range 10 {}; select { case p.Age = <-make(chan int): }", ""},
		{"show(Patch{Name: `x`, Email: nil, Age: 2, ID: 1}, Patch{`x`, nil, 1, nil, nil, 1}, []Patch{{Tags: []string{}}, {}}[0], &Outer{In: Patch{}})", ""},
		{"g.V = 1; g.L = nil; show(G[int]{V: 1, L: nil}, G[*int]{V: nil})", ""},
		{"p.Name = 1; p.Age = nil", "1:10: cannot use 1 (untyped int constant) as string value in assignment; 1:21: cannot use nil as int value in assignment"},
		{"p.Age = none; p.Age = two()", "1:9: undefined: none; 1:23: assignment mismatch: 1 variable but two returns 2 values"},
		{"show(Patch{Name: 2}, G[int]{V: `x`}, Patch{1, nil, 1, nil, nil, 1})", "1:18: cannot use 2 (untyped int constant) as string value in struct literal; 1:32: cannot use `x` (untyped string constant \"x\") as int value in struct literal; 1:44: cannot use 1 (untyped int constant) as string value in struct literal"},
		{"p.Name, err := two(); show(err)", "1:1: non-name p.Name on left side of :="},

		// To read them without asking is an error.
		{"show(p.Name)", "1:8: p.Name can be absent: ask for it with p is Patch{Name: name}, or say what to use without it: p.Name ?? v"},
		{"show(&ptr.Email, p.Type)", "1:11: ptr.Email can be absent: ask for it with ptr is Patch{Email: email}; 1:20: p.Type can be absent: ask for it with p is Patch{Type: v}"},
		{"p.Age++; p.Name += `x`; p.Tags[0] = `a`; *p.Email = `x`; delete(p.Tags, 1)", "1:3: p.Age can be absent: ask for it with p is Patch{Age: age}, or say what to use without it: p.Age ?? v; " +
			"1:12: p.Name can be absent: ask for it with p is Patch{Name: name}, or say what to use without it: p.Name ?? v; " +
			"1:27: p.Tags can be absent: ask for it with p is Patch{Tags: tags}; 1:45: p.Email can be absent: ask for it with p is Patch{Email: email}; " +
			"1:67: p.Tags can be absent: ask for it with p is Patch{Tags: tags}"},
		{"show(o.Name, o.In.Name, o.P.ID, h.V)", "1:8: o.Name can be absent: ask for it with o is Outer{Name: name}, or say what to use without it: o.Name ?? v; " +
			"1:16: o.In can be absent: ask for it with o is Outer{In: v}, or say what to use without it: o.In ?? v; 1:35: h.V can be absent: ask for it with h is G[*int]{V: v}"},
		{"un.A = 1; show(un.A ?? 2, un.A)", "1:30: un.A can be absent: ask for it with is, which needs a name for the type of un, or say what to use without it: un.A ?? v"},
		{"show(ptr?.Name, o.P?.Email, map[int]*Patch{}[1]?.Type)", "1:11: ptr?.Name can be absent: ask for it with ptr is Patch{Name: name}, or say what to use without it: ptr?.Name ?? v; " +
			"1:22: o.P?.Email can be absent: ask for it with o.P is Patch{Email: email}; 1:50: map[int]*Patch{}[1]?.Type can be absent: ask for it with map[int]*Patch{}[1] is Patch{Type: v}"},
		{"_ = func() error { show(try()?.Name); return nil }", "1:32: try()?.Name can be absent: ask for it with try()? is Patch{Name: name}, or say what to use without it: try()?.Name ?? v"},
		{"show(p == p, Patch{} == p, o == o)", "1:6: invalid operation: p == p (struct containing []string cannot be compared); 1:14: invalid operation: Patch{} == p (struct containing []string cannot be compared); " +
			"1:28: invalid operation: o == o (struct containing Patch cannot be compared)"},
		{"var q = p; show(q.Email?.x)", "1:19: q.Email can be absent: ask for it with q is Patch{Email: email}"},

		// ?? and ??=.
		{"show(p.Name ?? `x`, p.Age ?? 2, (ptr.Age) ?? p.Age ?? 1, g.V ?? 1); var s string = p.Name ?? `x`; show(s)", ""},
		{"show(ptr?.Name ?? `x`, (o.In ?? Patch{}).Name ?? `x`, o.P?.ID)", ""},
		{"p.Age ??= 3; o.In ??= Patch{}", ""},
		{"show(p.Name ?? 1); p.Age ??= `x`", "1:6: the sides of ?? have different types: string and untyped int; 1:30: cannot use `x` (untyped string constant \"x\") as int value in assignment"},
		{"show(p.Email ?? nil); p.Tags ??= nil", "1:6: the left of ?? can be absent, or present and nil, which would be the same for it: ask for it with p is Patch{Email: email}; " +
			"1:23: the left of ??= can be absent, or present and nil, which would be the same for it: ask for it with p is Patch{Tags: tags}"},

		// Patterns.
		{"if p is Patch{Name: name} { show(name + `x`) }; if p is Patch{Email: nil} {}; if ptr is Patch{Email: e} { show(*e) }; if p is Patch{Email: _} {}", ""},
		{"if p is Patch{Name: `x`, Age: 1 } {}; if o is Outer{Name: `x`} {}; if g is G[int]{V: v} { show(v + 1) }; if h is G[*int]{V: v} { show(*v) }", ""},
		{"if p is Patch{Name: 1} {}; if p is Patch{Name: nil} {}; if p is Patch{Tags: [a, ...]} { show(a + 1) }", "1:21: cannot convert 1 (untyped int constant) to type string; 1:48: cannot convert nil to type string; 1:94: invalid operation: a + 1 (mismatched types string and untyped int)"},
		{"show(match p { Patch{Email: nil} => 1, Patch{Email: e} => len(*e), _ => 2 })", ""},
		{"show(match p { Patch{Email: nil} => 1, Patch{Email: e} => len(*e), Patch{} => 2 })", ""},
		{"show(match p { Patch{Email: nil} => 1, Patch{Email: e} => len(*e) })", "1:6: match is not exhaustive: missing Patch{} (where Email is absent)"},
		{"show(match p { Patch{Email: nil} => 1 })", "1:6: match is not exhaustive: missing Patch{} (where Email is absent), Patch{Email: _}"},
		{"show(match p { Patch{Email: _} => 1, Patch{Name: _} => 2 })", "1:6: match is not exhaustive: missing Patch{} (where Name and Email are absent)"},
		{"show(match p { Patch{Email: _} => 1, Patch{Name: _} => 2, Patch{Age: 1} => 3 })", "1:6: match is not exhaustive: missing Patch{} (where Name, Email and Age are absent), Patch{Age: _} (where Name and Email are absent)"},
		{"show(match p { Patch{Email: _} => 1, Patch{Email: nil} => 2, _ => 3 })", "1:38: duplicate pattern Patch{Email: nil} in match expression; 1:16: \tprevious pattern"},
		{"show(match p { Patch{} => 1, Patch{Email: nil} => 2 })", "1:30: no value gets to this arm of match; 1:16: \tthis pattern has them all"},
		{"show(match ptr { Patch{Email: nil} => 1, Patch{Email: _} => 3, nil => 2 })", "1:6: match is not exhaustive: missing Patch{} (where Email is absent)"},
		{"show(match o { Outer{In: Patch{Age: 1}} => 1 })", "1:6: match is not exhaustive: missing Outer{} (where In is absent), Outer{In: Patch{}} (where In.Age is absent), Outer{In: Patch{Age: _}}"},
		{"show(match o { Outer{Age: _} => 1 })", "1:6: match is not exhaustive: missing Outer{} (where Age is absent)"},
		{"show(match (p, p.ID > 2) { (Patch{Name: _}, true) => 1, (_, false) => 2 })", "1:6: match is not exhaustive: missing (Patch{}, true) (where Name is absent)"},
		{"show(match (p, *ptr) { (Patch{Age: _}, _) => 1, (_, Patch{Age: _}) => 2 })", "1:6: match is not exhaustive: missing (Patch{}, Patch{}) (where p.Age and *ptr.Age are absent)"},
		{"show(match (p, *ptr) { (Patch{Age: _}, _) => 1, (_, Patch{ID: 1}) => 2 })", "1:6: match is not exhaustive: missing (Patch{}, _) (where Age is absent)"},
		{"show(match [2]Patch{} { [Patch{Age: _}, _] => 1, [_, Patch{Age: _}] => 2 })", "1:6: match is not exhaustive: missing [Patch{}, Patch{}] (where [0].Age and [1].Age are absent)"},
		{"show(match Two.P(p, p) { Two.P(Patch{Age: _}, _) => 1, Two.P(_, Patch{Age: _}) => 2 })", "1:6: match is not exhaustive: missing Two.P(Patch{}, Patch{}) (where a.Age and b.Age are absent)"},
		{"show(match p { Patch{Name: _} if p.ID == 1 => 1, Patch{Name: `x`} => 2 })", "1:6: match is not exhaustive: missing Patch{} (where Name is absent), Patch{Name: _} (without a guard)"},

		// Their type in Go.
		{"var x Field[string]; show(x)", "1:7: undefined: Field"},
		{"un = 1; un = struct{ A? int `x:\"y\"` }{A: 1}; un = struct{ A int `x:\"y\"` }{A: 1}", "1:6: cannot use 1 (untyped int constant) as struct{A? int \"x:\\\"y\\\"\"} value in assignment; " +
			"1:51: cannot use struct{A int}{…} (value of type struct{A int \"x:\\\"y\\\"\"}) as struct{A? int \"x:\\\"y\\\"\"} value in assignment"},
	} {
		_, errs := checkGotySrc(t, optionalPrelude+test.code+"\n}\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestOptionalDecl checks the declarations of fields that can be absent.
func TestOptionalDecl(t *testing.T) {
	const taken = "a field that can be absent has in Go a type called Field, so the package cannot have something else with that name"
	const quoted = "encoding/json does not see the option string in a field that can be absent, and would write a value without quotes"
	for _, test := range []struct{ code, want string }{
		{"type T struct { A? *T; b? []T; C? struct{ D? int } }; type G[P any] struct { A? *G[P]; B? P }; var _ G[int]", ""},
		{"func f() { type T struct { A? int }; var t T; t.A = 1; Field := 1; _ = Field }", ""},
		{"type T struct { A? T }", "1:17: invalid recursive type: T refers to itself"},
		{"type T struct { A? U }; type U struct { B? T; C? int }", "1:17: invalid recursive type T; 1:17: \tT refers to U; 1:41: \tU refers to T"},
		{"type T struct { A? int @[required]; B? int = 1 + x; _? int }", "1:37: a field that can be absent cannot be required; " +
			"1:57: a field that can be absent cannot have a default value: with it, the field would never be absent; 1:61: undefined: x; " +
			"1:64: a field called _ cannot be absent, since no pattern can ask for it"},
		{"type Field int; type T struct { A? int }", "1:45: " + taken + "; 1:17: \tother declaration of Field"},
		{"func Field() {}; type T struct { A? int }; func f(t T) { t.A = 1 }", "1:46: " + taken + "; 1:17: \tother declaration of Field"},
		{"type T struct { A? int; Field int }; func (T) M() (Field int) { return 0 }", ""},
		{"type T struct { A? none; B? [none]int }; func f(t T) { t.A = 1 }", "1:31: undefined: none; 1:41: undefined array length none or missing type constraint"},
		{"type I int; type T struct { A? int `json:\",string\"`; B? *string `json:\"b,omitempty,string\"`; C? []int `json:\",string\"`; D? I `json:\"string\"`; E? I `x:\",string\"`; F int `json:\",string\"` }",
			"1:47: " + quoted + "; 1:76: " + quoted},
		{"type T[P any, N ~int | *string, S ~[]int | struct{}, L any] struct { A? P `json:\",string\"`; B? N `json:\",string\"`; C? S `json:\",string\"`; D? *P `json:\",string\"`; E? []L `json:\",string\"` }",
			"1:86: " + quoted + "; 1:109: " + quoted + "; 1:156: " + quoted},
		{"type T struct { A? int; A? string }", "1:36: A redeclared; 1:28: \tother declaration of A"},
	} {
		_, errs := checkGotySrc(t, "package p; "+test.code)
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestOptionalInGo checks what a file in Go sees of the fields that can be absent.
func TestOptionalInGo(t *testing.T) {
	_, errs := checkGotySrc(t, optionalPrelude+`
	show(p)
}

var _ = "the rest is in Go"
`)
	if errs != nil {
		t.Fatal(errs)
	}
	pkg, errs := checkGotySrc(t, optionalPrelude+"}\n")
	if errs != nil {
		t.Fatal(errs)
	}
	typ := pkg.pkg.Scope().Lookup(types.OptionalName)
	if typ == nil {
		t.Fatal("the package has no type for the fields that can be absent")
	}
	var methods []string
	for m := range types.NewMethodSet(types.NewPointer(typ.Type())).Methods() {
		methods = append(methods, m.Obj().Name())
	}
	if want := []string{"IsZero", "MarshalJSON", "UnmarshalJSON"}; !reflect.DeepEqual(methods, want) {
		t.Errorf("methods %v, want %v", methods, want)
	}
	field, _, _ := types.LookupFieldOrMethod(pkg.pkg.Scope().Lookup("Patch").Type(), true, pkg.pkg, "Email")
	if got, want := field.String(), "field Email? *string"; got != want {
		t.Errorf("the field is %s, want %s", got, want)
	}
	if got, want := field.Type().String(), "p.Field[*string]"; got != want {
		t.Errorf("the type of the field is %s, want %s", got, want)
	}
}

// TestOmitZero checks the tags of the fields that can be absent.
func TestOmitZero(t *testing.T) {
	for _, test := range []struct{ tag, want string }{
		{``, `json:",omitzero"`},
		{`json:"a"`, `json:"a,omitzero"`},
		{`json:""`, `json:",omitzero"`},
		{`json:"a,"`, `json:"a,omitzero"`},
		{`json:"a,omitempty"`, `json:"a,omitempty,omitzero"`},
		{`json:",omitempty"`, `json:",omitempty,omitzero"`},
		{`json:"a,omitzero"`, `json:"a,omitzero"`},
		{`json:"a,omitzero,string"`, `json:"a,omitzero,string"`},
		{`json:"omitzero"`, `json:"omitzero,omitzero"`},
		{`json:"-"`, `json:"-"`},
		{`json:"-,"`, `json:"-,omitzero"`},
		{`form:"a" json:"b" x:"y"`, `form:"a" json:"b,omitzero" x:"y"`},
		{`form:"a\" json:\"b"  x:"y"`, `form:"a\" json:\"b"  x:"y" json:",omitzero"`},
		{`  json:"b"`, `  json:"b,omitzero"`},
		{`form:"json"`, `form:"json" json:",omitzero"`},
		{`form:"a" `, `form:"a"  json:",omitzero"`},
		{`xjson:"a"`, `xjson:"a" json:",omitzero"`},
		{`some text`, `json:",omitzero" some text`},
		{`json:a`, `json:",omitzero" json:a`},
		{`json:"a`, `json:",omitzero" json:"a`},
		{`json`, `json:",omitzero" json`},
		{`:"a"`, `json:",omitzero" :"a"`},
	} {
		got := types.OmitZero(test.tag)
		if got != test.want {
			t.Errorf("%s: %s, want %s", test.tag, got, test.want)
		}
		before, there := reflect.StructTag(test.tag).Lookup("json")
		after := reflect.StructTag(got).Get("json")
		if want := strings.TrimSuffix(before, ",") + ",omitzero"; there && before != "-" && !strings.Contains(before, ",omitzero") && after != want {
			t.Errorf("%s: %s in JSON, want %s", got, after, want)
		} else if !there && after != ",omitzero" {
			t.Errorf("%s: %s in JSON", got, after)
		}
	}
}

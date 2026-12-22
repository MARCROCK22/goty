package types_test

import (
	"fmt"
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"

	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// These tests check the patterns for a text, strings whose values are variables.

const textPrelude = `package p

import (
	"net/netip"
	"time"
)

@[json]
enum Level { Low; High }

enum Plain { One; Two }

enum Line {
	Text(text string)
	Empty
}

type (
	Path  string
	ID    int
	Small uint8
	Wait  time.Duration
	On    bool
	Ratio float32
	Upper struct{ s string }
	Tags  map[string]bool
	Wrong struct{}
	Self  = netip.Addr
	User  struct {
		Name string
		Tags []string
	}
	wrapper struct{ Upper }
	Inter   struct{ unmarshaler }
	Pointer struct{ *Upper }
	deeper  struct{ Pointer }

	unmarshaler interface{ UnmarshalText(text []byte) error }
)

func (u *Upper) UnmarshalText(text []byte) error { u.s = string(text); return nil }
func (t Tags) UnmarshalText(text []byte) error { return nil }
func (*Wrong) UnmarshalText(text string) error { return nil }

func do(...any) {}

func _[T any, S ~string, N int | int8](s string, i int, p Path, l Line, pl Plain, u User, list []string, v any, err error, bs []byte, t T, st S) {
	var _, _ = time.Now, netip.ParseAddr
	const c = "c"
`

// checkTexts type-checks code, the statements of a function, with a package time and another
// one net/netip, and returns the errors.
func checkTexts(t *testing.T, code string) (checkedFile, string) {
	t.Helper()
	fset := token.NewFileSet()
	imported := make(packages)
	check := func(path, src string) (checkedFile, string) {
		file, err := parser.ParseFile(fset, path+".gty", src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%v\n%s", err, src)
		}
		info := &types.Info{Defs: make(map[*ast.Ident]types.Object), Patterns: make(map[ast.Expr]*types.Pattern)}
		var errs []string
		conf := types.Config{
			Importer: imported,
			Error: func(err error) {
				e := err.(types.Error)
				if strings.HasPrefix(e.Msg, "\t") {
					return // where the other one is
				}
				pos := fset.Position(e.Pos)
				errs = append(errs, fmt.Sprintf("%d:%d: %s", pos.Line, pos.Column, e.Msg))
			},
		}
		imported[path], _ = conf.Check(path, fset, []*ast.File{file}, info)
		return checkedFile{file, info, imported[path]}, strings.Join(errs, "; ")
	}
	const text = "func (*%s) UnmarshalText(text []byte) error { return nil }"
	for path, src := range map[string]string{
		"time":      "package time\ntype Duration int64\ntype Time struct{}\nfunc Now() Time { return Time{} }\n" + fmt.Sprintf(text, "Time"),
		"net/netip": "package netip\ntype Addr struct{}\nfunc ParseAddr(s string) (Addr, error) { return Addr{}, nil }\n" + fmt.Sprintf(text, "Addr"),
	} {
		if _, errs := check(path, src); errs != "" {
			t.Fatalf("%s: %s", path, errs)
		}
	}
	return check("p", textPrelude+"//line f:1:1\n"+code+"\n}\n")
}

func textErrors(t *testing.T, code string) string {
	t.Helper()
	_, errs := checkTexts(t, code)
	return errs
}

func TestTextPatternType(t *testing.T) {
	for _, test := range []struct{ pattern, want string }{
		{`$"/users/{id}"`, "id string"},
		{`$"/users/{id string}/{n int}"`, "id string, n int"},
		{`$"{a int8} {b int16} {c int32} {d int64} {e rune} {f byte}"`, "a int8, b int16, c int32, d int64, e rune, f byte"},
		{`$"{a uint} {b uint8} {c uint16} {d uint32} {e uint64} {f uintptr}"`, "a uint, b uint8, c uint16, d uint32, e uint64, f uintptr"},
		{`$"{a float64} {b float32} {c bool}"`, "a float64, b float32, c bool"},
		{`$"{a Path} {b ID} {c Small} {d Wait} {e On} {f Ratio}"`, "a Path, b ID, c Small, d Wait, e On, f Ratio"},
		{`$"{at time.Time} {wait time.Duration} {ip netip.Addr} {self Self}"`, "at time.Time, wait time.Duration, ip netip.Addr, self Self"},
		{`$"{level Level} {upper Upper} {tags Tags} {w wrapper}"`, "level Level, upper Upper, tags Tags, w wrapper"},
		{`$"{_} {_ int} {_ time.Time} {x}"`, "x string"},
		{`$"{{{x}}}"`, "x string"},
		{"$`{x int}\n\\{y}`", "x int, y string"},
		{`$"{c}!"`, "c string"},
		{`$"{user}!"`, "user string"},
	} {
		info, errs := checkTexts(t, `match s { `+test.pattern+` => do(`+strings.Join(namesOf(test.want), ", ")+`), _ => do() }`)
		if errs != "" {
			t.Errorf("%s: %s", test.pattern, errs)
			continue
		}
		var got []string
		ast.Inspect(info.file, func(n ast.Node) bool {
			p, ok := n.(*ast.StringExpr)
			if !ok {
				return true
			}
			if known := info.info.Patterns[p]; known == nil || known.Kind != types.TextPattern {
				t.Errorf("%s: the pattern is %v", test.pattern, known)
			}
			for _, part := range ast.PatternParts(p) {
				if obj := info.info.Defs[ast.PatternName(part)]; obj != nil {
					got = append(got, obj.Name()+" "+types.TypeString(obj.Type(), func(p *types.Package) string {
						if p.Name() == "p" {
							return ""
						}
						return p.Name()
					}))
				}
			}
			return true
		})
		if got := strings.Join(got, ", "); got != test.want {
			t.Errorf("%s declares %s, not %s", test.pattern, got, test.want)
		}
	}
}

// namesOf returns the names in vars, each one with its type.
func namesOf(vars string) (names []string) {
	for v := range strings.SplitSeq(vars, ", ") {
		name, _, _ := strings.Cut(v, " ")
		names = append(names, name)
	}
	return names
}

func TestTextPattern(t *testing.T) {
	for _, code := range []string{
		// The places that a pattern can have.
		`_ = match s { $"a{x}" if x != "" => x, "b", $"c", $"d{_}", $"{_ int}" => "", other => other }`,
		`_ = match p { $"/{x}" => x, "a", $"b" => "", _ => string(p) }`,
		`_ = match st { $"/{x}" => x, _ => "" }`,
		`_ = match (s, i) { ($"a{x}", 1) => x, (_, _) => "" }`,
		`_ = match l { Line.Text($"a{x}") => x, Line.Text(_), Line.Empty => "" }`,
		`_ = match u { User{Name: $"a{x}", Tags: [$"b{y}", ...]} => x + y, _ => "" }`,
		`_ = match list { [$"a{x}", ...rest] => x + rest[0], _ => "" }`,
		`if s is $"a{x int}" && x > 2 { do(x) } else if s is $"{x}: {y}" { do(x, y) }`,
		`ok := s is $"a{_}" || !(s is $"{_ int}"); do(ok)`,
		`_ = match s { $"{x}" => x }`,
		`_ = match s { $"{_}" => 1 }`,
		`_ = match s { $"{x Path}" => x }`,

		// What a pattern does not have.
		`_ = match s { $"/users/me" => 1, $"/users/{_}" => 2, _ => 3 }`,
		`_ = match s { $"/users/{_}/a" => 1, $"/users/{_}" => 2, _ => 3 }`,
		`_ = match s { $"{_ int}" => 1, "a", "1_0", "" => 2, _ => 3 }`,
		`_ = match s { $"{_ int8}" => 1, "128", "-129" => 2, _ => 3 }`,
		`_ = match s { $"{_ int}" => 1, "2147483648" => 2, _ => 3 }`,
		`_ = match s { $"{_ Level}" => 1, "Low" => 2, _ => 3 }`,
		`_ = match s { $"{_ int}" => 1, $"{_}" => 2 }`,
		`_ = match s { $"{_ int} {_}" => 1, $"{_} {_ int}" => 2, $"{_} {_}" => 3, _ => 4 }`,
		`_ = match s { $"({_})" => 1, "(" => 2, _ => 3 }`,
		`_ = match s { $"{_} {_ int}" => 1, "a b 2" => 2, _ => 3 }`,
		`_ = match s { $"a{x}" if x != "b" => 1, "ab" => 2, $"a{_}" => 3, _ => 4 }`,
	} {
		if errs := textErrors(t, code); errs != "" {
			t.Errorf("%s:\n\t%s", code, errs)
		}
	}
}

func TestTextPatternErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		// The value.
		{`_ = match i { $"a{x}" => x, _ => "" }`, `1:15: this is a pattern for a string, but i has type int`},
		{`_ = match bs { $"a{x}" => x, _ => "" }`, `1:16: this is a pattern for a string, but bs has type []byte`},
		{`_ = match v { $"a{x}" => x, _ => "" }`, `1:15: this is a pattern for a string, but v has type any: to know whether it has type string, use a variable, as in (s string)`},
		{`_ = match err { $"a{x}" => x, _ => "" }`, `1:17: this is a pattern for a string, but err has type error: to know whether it has type string, use a variable, as in (s string)`},
		{`_ = match pl { $"a{x}" => x, _ => "" }`, `1:16: this is a pattern for a string, but pl has type Plain`},
		{`_ = match l { $"a{x}" => x, _ => "" }`, `1:15: this is a pattern for a string, but l has type Line`},
		{`_ = match t { $"a{x}" => x, _ => "" }`, `1:15: this is a pattern for a string, but t has type T`},
		{`_ = match list { $"a{x}" => x, _ => "" }`, `1:18: this is a pattern for a string, but list has type []string`},
		{`_ = match (s, i) { ($"a{x}", $"b{y}") => x + y, _ => "" }`, `1:30: this is a pattern for a string, but i has type int`},
		{`if i is $"a{x}" { do(x) }`, `1:9: this is a pattern for a string, but i has type int`},

		// The variables.
		{`_ = match s { $"{x}{y}" => x + y, _ => "" }`, `1:20: there is no text between two values of the pattern, so nothing says where the first one ends: $"{x}{y}"`},
		{`_ = match s { $"{x int}{_}" => x, _ => 1 }`, `1:24: there is no text between two values of the pattern, so nothing says where the first one ends: $"{x int}{_}"`},
		{`_ = match s { $"{x} {x}" => x, _ => "" }`, `1:22: x redeclared in this block`},
		{`_ = match s { $"{x}!" => "", _ => "" }`, `1:18: declared and not used: x`},
		{`_ = match s { $"{x}!", "a" => x, _ => "" }`, `1:18: a pattern with variables must be the only one of its arm: x`},
		{`_ = match s { $"{int}!" => 1, _ => 2 }`, `1:18: int is a type, and a pattern for its values needs a variable or _ before it: _ int`},
		{`_ = match s { $"{Level}!" => 1, _ => 2 }`, `1:18: Level is a type, and a pattern for its values needs a variable or _ before it: _ Level`},
		{`_ = match s { $"{u.Name}!" => 1, _ => 2 }`, `1:18: u.Name is not a variable, and a value in a pattern is one that takes a part of the text, as in {id} or {id int}`},
		{`_ = match s { $"{s + c}!" => 1, _ => 2 }`, `1:18: s + c is not a variable, and a value in a pattern is one that takes a part of the text, as in {id} or {id int}`},
		{`_ = match s { $"{nope.Name}!" => 1, _ => 2 }`, `1:18: undefined: nope; 1:18: nope.Name is not a variable, and a value in a pattern is one that takes a part of the text, as in {id} or {id int}`},

		// Their types.
		{`_ = match s { $"{x nope}!" => x, _ => 1 }`, `1:20: undefined: nope`},
		{`_ = match s { $"{x []int}!" => x, _ => nil }`, `1:20: []int cannot be read from a text: it is not a string, a number or a boolean, and *[]int has no method UnmarshalText([]byte) error`},
		{`_ = match s { $"{x []byte}!" => x, _ => nil }`, `1:20: []byte cannot be read from a text: it is not a string, a number or a boolean, and *[]byte has no method UnmarshalText([]byte) error`},
		{`_ = match s { $"{x complex128}!" => x, _ => 1 }`, `1:20: complex128 cannot be read from a text: it is a complex number, and *complex128 has no method UnmarshalText([]byte) error`},
		{`_ = match s { $"{x User}!" => x, _ => u }`, `1:20: User cannot be read from a text: it is not a string, a number or a boolean, and *User has no method UnmarshalText([]byte) error`},
		{`_ = match s { $"{_ Wrong}!" => 1, _ => 2 }`, `1:20: Wrong cannot be read from a text: it is not a string, a number or a boolean, and *Wrong has no method UnmarshalText([]byte) error`},
		{`_ = match s { $"{x Plain}!" => x, _ => pl }`, `1:20: Plain cannot be read from a text: the enum needs the attribute json, @[json] enum Plain`},
		{`_ = match s { $"{_ Line}!" => 1, _ => 2 }`, `1:20: Line cannot be read from a text`},
		{`_ = match s { $"{_ *netip.Addr}!" => 1, _ => 2 }`, `1:20: *netip.Addr cannot be read from a text, but netip.Addr can`},
		{`_ = match s { $"{_ *User}!" => 1, _ => 2 }`, `1:20: *User cannot be read from a text: it is not a string, a number or a boolean, and **User has no method UnmarshalText([]byte) error`},
		{`_ = match s { $"{_ Inter}!" => 1, _ => 2 }`, `1:20: Inter cannot be read from a text: the method UnmarshalText of *Inter is that of something embedded that is nil in a new Inter`},
		{`_ = match s { $"{_ Pointer}!" => 1, _ => 2 }`, `1:20: Pointer cannot be read from a text: the method UnmarshalText of *Pointer is that of something embedded that is nil in a new Pointer`},
		{`_ = match s { $"{_ deeper}!" => 1, _ => 2 }`, `1:20: deeper cannot be read from a text: the method UnmarshalText of *deeper is that of something embedded that is nil in a new deeper`},
		{`_ = match s { $"{_ any}!" => 1, _ => 2 }`, `1:20: any cannot be read from a text`},
		{`_ = match s { $"{_ N}!" => 1, _ => 2 }`, `1:20: N cannot be read from a text: it could be any type`},

		// The arms.
		{`_ = match s { $"a{x}" => x }`, `1:5: match is not exhaustive: missing _`},
		{`_ = match s { $"{_ int}" => 1 }`, `1:5: match is not exhaustive: missing _`},
		{`_ = match (s, i) { ($"a{x}", _) => x }`, `1:5: match is not exhaustive: missing (_, _)`},
		{`_ = match s { $"{x}" => x, "a" => "" }`, `1:28: no value gets to this arm of match`},
		{`_ = match s { $"/users/{_}" => 1, $"/users/{_}/posts" => 2, _ => 3 }`, `1:35: duplicate pattern $"/users/{_}/posts" in match expression`},
		{`_ = match s { $"/users/{_}" => 1, "/users/me" => 2, _ => 3 }`, `1:35: duplicate pattern "/users/me" in match expression`},
		{`_ = match s { $"{_}.go" => 1, $"a/{_ int}_test.go" => 2, _ => 3 }`, `1:31: duplicate pattern $"a/{_ int}_test.go" in match expression`},
		{`_ = match s { $"{_} {_}" => 1, $"{_ int} {_}" => 2, _ => 3 }`, `1:32: duplicate pattern $"{_ int} {_}" in match expression`},
		{`_ = match s { $"{_ int} {_}" => 1, $"{_ int} {_ bool}" => 2, _ => 3 }`, `1:36: duplicate pattern $"{_ int} {_ bool}" in match expression`},
		{`_ = match s { $"{_ int}" => 1, "12" => 2, _ => 3 }`, `1:32: duplicate pattern "12" in match expression`},
		{`_ = match s { $"{_ uint8} {_ bool} {_ float64} {_ time.Duration}" => 1, "1 true 1.5 2s" => 2, _ => 3 }`, `1:73: duplicate pattern "1 true 1.5 2s" in match expression`},
		{`_ = match s { "a", $"a" => 2, _ => 3 }`, `1:20: duplicate pattern $"a" in match expression`},
		{`_ = match list { [$"a{_}"] => 1, ["ab"] => 2, _ => 3 }`, `1:34: duplicate pattern ["ab"] in match expression`},

		// After is.
		{`if s is $"{x}" { do(x) }`, `1:9: $"{x}" takes any value, so there is nothing to ask`},
		{`if s is $"a" { }`, `1:9: $"a" has no variables: to compare with it, use ==`},
		{`if s is $"a{x}" || x == "" { }`, `1:20: undefined: x; 1:13: declared and not used: x`},
	} {
		if errs := textErrors(t, test.code); errs != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, errs, test.want)
		}
	}
}

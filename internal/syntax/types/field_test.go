package types_test

import (
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const fieldPrelude = `package p

import (
	"lib"
	"time"
)

enum Level { Info; Warn }

const port = 80

type (
	Server struct {
		Host  string @[required]
		Port  int = port
		Wait  time.Duration = 3*time.Second
		Level Level = Level.Warn
		Tags  []string = nil
		Any   any = 'a'
	}
	Proxy Server
	Alias = Server
	Servers []Server
	Key struct { K int = 7 }
	Table map[Key]*Server

	Base struct { ID string @[required]; Size int = 1 }
	Mid  struct { Base; Name string = "m" }
	User struct { Base; Age int }
	Deep struct { Mid; X, Y int @[required] }
	Ptr  struct { *Base; *Level; A int = 1 }
	Both struct { Base; Size int = 2 }
	Own  struct { Base @[required]; N int }
	List[T any] struct { Head T @[required]; Rest []T = nil; Max int = 9 }
	Ints struct { List[int] }
	Opts struct { lib.Options }
	Net  struct { lib.Client; N int }
	Point struct { X, Y int }
	Plain struct { Server *Server; Inner Server }
	Open = struct { A int = 4 }
	In   struct { Open }

	Kind  struct { Kind string }
	Kinds struct { Kind string = "b" }
	Same  struct { Amb; Kinds }
	Amb   struct { Kind string }
	Ptrs  struct { *Amb; Kinds }
	Getter struct { Kinds; N int }
	Needs struct { Kind string @[required] }
	NeedsGetter struct { Needs }
)

func (Getter) Kind() string { return "" }

func (NeedsGetter) Kind() string { return "" }
`

// TestFields tests the values that the composite literals of the code get.
func TestFields(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`_ = Server{Host: "a"}`, "port 3 * time.Second Level.Warn 'a'"},
		{`_ = Server{Host: "a", Port: 1, Any: nil}`, "3 * time.Second Level.Warn"},
		{`_ = Server{"a", 1, 2, 0, nil, nil}`, ""},
		{`_ = &Server{Host: "a", Wait: 1, Level: 0, Any: 1}`, "port"},
		{`_ = []Server{{Host: "a", Wait: 1, Level: 0, Any: 1}}`, "port"},
		{`_ = Servers{{Host: "a", Wait: 1, Level: 0, Any: 1}}`, "port"},
		{`_ = []*Server{{Host: "a", Wait: 1, Level: 0, Any: 1}}`, "port"},
		{`_ = Table{{}: {Host: "b", Port: 2, Wait: 1, Level: 0}}`, "7 'a'"},
		{`_ = Proxy{Host: "a", Wait: 1, Level: 0, Any: 1}`, "port"},
		{`_ = Alias{Host: "a", Wait: 1, Level: 0, Any: 1}`, "port"},
		{`var s Server; _ = s; _ = new(Server)`, ""},
		{`_ = Plain{}; _ = Point{}; _ = Point{X: 1}`, ""},
		{`_ = struct{ A int = 1; B struct{ C int = 2 } }{}`, "1"},
		{`_ = struct{ A int = 1; B struct{ C int = 2 } }{B: struct{ C int = 2 }{}}`, "1 2"},
		{`type S struct { A int = 1 }; _ = S{}`, "1"},
		{`const n = 5; type S struct { A int = n }; _ = S{}`, "n"},
		{`type S struct { next *S = nil; A int = 1 }; _ = S{}`, "1"},
		{`_ = []struct{ src string @[required]; want int = 5 }{{src: "a"}, {"b", 1}, {src: "c", want: 2}}`, "5"},

		{`_ = User{ID: "a"}`, "1"},
		{`_ = User{ID: "a", Size: 2}`, ""},
		{`_ = User{Base: Base{ID: "a"}}`, "1"},
		{`var b Base; _ = User{Base: b}`, ""},
		{`_ = Mid{ID: "a"}`, `1 "m"`},
		{`_ = Deep{ID: "a", X: 1, Y: 2}`, `1 "m"`},
		{`_ = Deep{Base: Base{"a", 2}, X: 1, Y: 2}`, `"m"`},
		{`_ = Ptr{}`, "1"},
		{`var b Base; _ = Both{Base: b}`, "2"},
		{`_ = Own{ID: "a"}`, "1"},
		{`_ = Own{Base: Base{"a", 2}}`, ""},
		{`_ = List[string]{Head: "a"}`, "9"},
		{`_ = List[[]int]{Head: nil, Max: 1}`, ""},
		{`_ = Ints{Head: 1}`, "9"},
		{`_ = In{}`, "4"},
		{`_ = Getter{Kinds: Kinds{Kind: "a"}}`, ""},
		{`_ = Getter{Kinds: Kinds{}}`, `"b"`},
		{`_ = NeedsGetter{Needs: Needs{"a"}}`, ""},

		// Instances of a generic type with types that are the same in Go.
		{`type L[T any] []T; _ = L[struct{ X int = 5 }]{{}}; _ = L[struct{ X int }]{{}}; _ = L[struct{ X int = 6 }]{{}}`, "5 6"},
		{`type L[T any] []T; _ = L[struct{ X int }]{{}}; _ = L[struct{ X int = 5 }]{{}}`, "5"},
		{`type L[T any] []T; var a L[struct{ X int = 5 }] = L[struct{ X int }]{{}}; a = L[struct{ X int = 5 }](a); _ = a`, ""},

		{`_ = lib.Options{Name: "a"}`, "size 2 * time.Second"},
		{`_ = Opts{Name: "a"}`, "size 2 * time.Second"},
		{`_ = lib.Box[int]{V: 1}`, "1"},
		{`_ = lib.Conn{ID: "a"}`, `"k"`},
		{`var c lib.Client; _ = Net{Client: c}`, ""},
	} {
		info, errs := checkDefaults(t, fieldPrelude+"func _() {\n//line f:1:1\n"+test.code+"\n}")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		var got []string
		ast.Inspect(info.file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.CompositeLit); ok {
				for _, d := range info.info.Fields[lit] {
					got = append(got, types.ExprString(d.Expr))
				}
			}
			return true
		})
		if got := strings.Join(got, " "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

func TestFieldErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`var _ = Server{}`, `1:16: missing required field Host in struct literal of type Server`},
		{`var _ = Server{Port: 1}`, `1:23: missing required field Host in struct literal of type Server`},
		{`var _ = []Server{{}}`, `1:19: missing required field Host in struct literal of type Server`},
		{`var _ = Proxy{}`, `1:15: missing required field Host in struct literal of type Proxy`},
		{`var _ = Server{Nope: 1}`, `1:16: unknown field Nope in struct literal of type Server; 1:23: missing required field Host in struct literal of type Server`},
		{`var _ = Server{"a"}`, `1:19: too few values in struct literal of type Server`},
		{`var _ = User{}`, `1:14: missing required field Base.ID in struct literal of type User`},
		{`var _ = User{Size: 1}`, `1:21: missing required field Base.ID in struct literal of type User`},
		{`var _ = Deep{}`, `1:14: missing required fields Mid.Base.ID, X, Y in struct literal of type Deep`},
		{`var _ = Deep{Mid: Mid{}, X: 1, Y: 2}`, `1:23: missing required field Base.ID in struct literal of type Mid`},
		{`var _ = Ptr{ID: "a"}`, `1:13: invalid implicit pointer indirection to reach ID`},
		{`var _ = Own{}`, `1:13: missing required field Base in struct literal of type Own`},
		{`var _ = Own{Size: 1}`, `1:20: missing required field Base.ID in struct literal of type Own`},
		{`var _ = Both{ID: "a"}`, `1:21: missing field Base in struct literal of type Both: its field Size, which has a default value, is hidden by another with the same name`},
		{`var _ = Same{}`, `1:14: missing field Kinds in struct literal of type Same: its field Kind, which has a default value, is hidden by another with the same name`},
		{`var _ = Ptrs{}`, `1:14: missing field Kinds in struct literal of type Ptrs: its field Kind, which has a default value, is hidden by another with the same name`},
		{`var _ = Getter{N: 1}`, `1:20: missing field Kinds in struct literal of type Getter: its field Kind, which has a default value, is hidden by another with the same name`},
		{`var _ = NeedsGetter{}`, `1:21: missing required field Needs.Kind in struct literal of type NeedsGetter`},
		{`func _[T Server | Proxy]() any { return T{} }`, `1:43: missing field Host in struct literal of type T, a type parameter: it is required in Server`},
		{`func _[T Server | Proxy]() any { return T{Host: "a", Port: 1, Wait: 1, Any: nil} }`, `1:80: missing field Level in struct literal of type T, a type parameter: it has a default value in Server`},
		{`func _[T Server | Proxy]() any { return []T{{Host: "a", Port: 1, Wait: 1, Any: nil, Level: 1}} }`, ``},
		{`func _[T Point | Kind]() any { return new(T) }`, ``},
		{`func _[T ~[]Server]() any { return T{} }`, ``},
		{`func _[T interface{ Point; ~struct { X, Y int } }]() any { return T{} }`, ``},
		{`type B int; type C struct { X int }; type D struct { X int = 1 }; func _[T C | D]() any { return T{} }`, `1:100: missing field X in struct literal of type T, a type parameter: it has a default value in D`},
		{`var _ = List[int]{}`, `1:19: missing required field Head in struct literal of type List[int]`},
		{`func _() { for _, s := range []Server{{}} { _ = s } }`, `1:40: missing required field Host in struct literal of type Server`},

		{`var _ = lib.Client{URL: "a"}`, `1:28: only package lib can have a struct literal of type lib.Client: its field retries, which has a default value, is not exported`},
		{`var _ = lib.Token{}`, `1:19: only package lib can have a struct literal of type lib.Token: its field kind, which is required, is not exported`},
		{`var _ = Net{}`, `1:13: missing field Client in struct literal of type Net: its field retries, which has a default value, is not exported by package lib`},
		{`var _ = lib.Conn{}`, `1:18: missing required field base.ID in struct literal of type lib.Conn`},
		{`var _ = lib.Pool{Kind: "a", ID: "b"}`, `1:36: only package lib can have a struct literal of type lib.Pool: its field secret.key, which is required, is not exported`},
		{`var _ = struct { lib.Pool }{}`, `1:29: missing field Pool in struct literal of type struct{lib.Pool}: its field secret.key, which is required, is not exported by package lib`},
		{`var _ = lib.Hidden{}`, `1:20: only package lib can have a struct literal of type lib.Hidden: its field base.ID, which is required, is hidden by another with the same name`},
		{`var _ = lib.Options{}`, `1:21: missing required field Name in struct literal of type lib.Options`},

		{`type S struct { A int = "a" }`, `1:25: cannot use "a" (untyped string constant) as int value in default value`},
		{`type S struct { A []int = []int{1} }`, `1:27: the default value of a field must be a constant or nil: []int{…}`},
		{`type S struct { A any = Level.Warn }`, `1:25: the default value of a field of an interface type must be an untyped constant or nil: Level.Warn (constant 1 of int type Level)`},
		{`type S[T any] struct { A T = nil }`, `1:30: field A cannot have a default value: its type is a type parameter`},
		{`type S struct { A int; B int = A }`, `1:32: undefined: A`},
		{`type S struct { A int = 1 @[required] }`, `1:29: a required field cannot have a default value, since all the literals have the field`},
		{`type S struct { _ int = 1; _ int @[required] }`, `1:17: a field called _ cannot have a default value, since no literal can give it one; 1:28: a field called _ cannot be required, since no literal can give it one`},
		{`type S struct { A, _ int @[required] }; var _ = S{}`, `1:20: a field called _ cannot be required, since no literal can give it one; 1:51: missing required field A in struct literal of type S`},
		{`type S struct { A int @[requierd] }`, `1:25: unknown attribute requierd: a field can have required`},
		{`type S struct { A int @[flag, required] }`, `1:25: unknown attribute flag: a field can have required`},
		{`type S struct { A int @[required, required] }`, `1:35: the attribute required is there twice`},
		{`type S struct { A int @[required: true] }`, `1:35: the attribute required has no value`},
		{`type S struct { S; A int @[required] }; var _ = S{}`, `1:51: missing required field A in struct literal of type S; 1:6: invalid recursive type: S refers to itself`},
		{`type R[T any] struct { R[[]T]; A int = 1 }; var _ = R[int]{}`, `1:24: invalid recursive type: R[[]T] refers to itself`},
	} {
		_, errs := checkDefaults(t, fieldPrelude+"//line f:1:1\n"+test.code)
		for i, err := range errs {
			errs[i], _, _ = strings.Cut(err, "\n")
		}
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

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

// defaultPackages are the ones that the code of the tests can import.
var defaultPackages = []struct{ path, src string }{
	{"time", `package time
type Duration int64
const Second Duration = 1e9
`},
	{"lib", `package lib
import "time"
const size = 4
const Size = 8
func Open(name string, n int = size, d time.Duration = 2*time.Second) {}
type File struct{}
func (*File) Read(n int = Size) error { return nil }
type List[T any] struct{}
func (List[T]) Add(x T, tags []T = nil, n int = 1) {}

type Options struct {
	Name string @[required]
	Size int = size
	Wait time.Duration = 2*time.Second
}
type Client struct { URL string; retries int = 3 }
type Token  struct { Text string; kind int @[required] }
type Box[T any] struct { V T @[required]; Tags []T = nil; N int = 1 }

type base   struct { ID string @[required]; Kind string = "k" }
type Conn   struct { base; N int }
type secret struct { key string @[required] }
type Pool   struct { base; secret }
type Hidden struct { base; Other struct{}; ids }
type ids    struct { ID, Kind string }
`},
}

const defaultPrelude = `package p

import (
	"lib"
	"time"
)

type (
	Kind  int
	T     struct{}
	Iface interface { M(int); N(int, int) }
	G[E any] struct{}
	ID[E any] int
	Name[E any] string
	Rate[E any] float64
	Flag[E any] bool
	Wave[E any] complex128
)

enum Shape { Dot; Line(n int) }
enum Level { Info; Warn }

func (Shape) Draw(n int = 1) {}
func (Level) Set(n int = 1)  {}

const port = 80

func (T) M(n int = 1)                  {}
func (*T) N(a int, b int = 2)          {}
func (G[E]) Put(x E, ys []E = nil)     {}

func one(n int = 1) int                              { return n }
func three(a string, b int = port, c bool = true)    {}
func rest(a int = 1, b string = "x", rest ...string) {}
func pair() (string, int)                            { return "", 0 }
func gen[E any](x E, f func(E) bool = nil, n int = 3) E { return x }
func all[E any](xs []E = nil)                        {}
func ids[E any](x E, id ID[E] = 3, s Name[E] = "s", r Rate[E] = 1, f Flag[E] = true, w Wave[E] = 2i, p *ID[E] = nil) ID[E] { return id }
func wait(d time.Duration = 3*time.Second) error     { return nil }
func anything(x any = 'a', e error = nil)            {}

var (
	t  T
	tp *T
	g  G[string]
	xs []string
	iface Iface
	file lib.File
	list lib.List[int]
)
`

type packages map[string]*types.Package

func (p packages) Import(path string) (*types.Package, error) {
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	if pkg := p[path]; pkg != nil {
		return pkg, nil
	}
	return nil, fmt.Errorf("no package %s", path)
}

// checkDefaults type-checks src and returns the errors, with the positions.
func checkDefaults(t *testing.T, src string) (checkedFile, []string) {
	t.Helper()
	fset := token.NewFileSet()
	imported := make(packages)
	check := func(path, src string, light bool) (checkedFile, []string) {
		file, err := parser.ParseFile(fset, path+".gty", src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%v\n%s", err, src)
		}
		info := &types.Info{
			Types:    make(map[ast.Expr]types.TypeAndValue),
			Uses:     make(map[*ast.Ident]types.Object),
			Scopes:   make(map[ast.Node]*types.Scope),
			Defaults: make(map[*ast.CallExpr][]*types.DefaultValue),
			Fields:   make(map[*ast.CompositeLit][]*types.DefaultValue),

			Arguments: make(map[*ast.CallExpr][]types.Argument),
		}
		var errs []string
		conf := types.Config{
			Importer:         imported,
			IgnoreFuncBodies: light,
			Error: func(err error) {
				e := err.(types.Error)
				pos := fset.Position(e.Pos)
				errs = append(errs, fmt.Sprintf("%d:%d: %s", pos.Line, pos.Column, e.Msg))
			},
		}
		imported[path], _ = conf.Check(path, fset, []*ast.File{file}, info)
		return checkedFile{file, info, imported[path]}, errs
	}
	for _, pkg := range defaultPackages {
		if _, errs := check(pkg.path, pkg.src, true); errs != nil {
			t.Fatalf("%s: %v", pkg.path, errs)
		}
	}
	return check("p", src, false)
}

// TestDefaults tests the values that the calls of the code get.
func TestDefaults(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`one()`, "1"},
		{`one(2)`, ""},
		{`_ = (one)()`, "1"},
		{`go one()`, "1"},
		{`defer one()`, "1"},
		{`one(one())`, "1"},
		{`three("a")`, "port true"},
		{`three("a", 1)`, "true"},
		{`three("a", 1, false)`, ""},
		{`rest()`, `1 "x"`},
		{`rest(2)`, `"x"`},
		{`rest(2, "a")`, ""},
		{`rest(2, "a", "b", "c")`, ""},
		{`rest(2, "a", xs...)`, ""},
		{`wait()`, "3 * time.Second"},
		{`anything()`, "'a' nil"},
		{`anything(nil)`, "nil"},
		{`t.M()`, "1"},
		{`tp.M()`, "1"},
		{`t.N(1)`, "2"},
		{`T{}.M()`, "1"},
		{`g.Put("a")`, "nil"},
		{`_ = gen("a")`, "nil 3"},
		{`_ = gen[string]("a")`, "nil 3"},
		{`_ = gen(1, nil)`, "3"},
		{`_ = gen(1, x => x > 0)`, "3"},
		{`all[int]()`, "nil"},
		{`_ = ids(1)`, `3 "s" 1 true 2i nil`},
		{`_ = ids[string]("a", 4)`, `"s" 1 true 2i nil`},
		{`var id ID[bool] = ids(true); _ = id`, `3 "s" 1 true 2i nil`},
		{`lib.Open("a")`, "size 2 * time.Second"},
		{`lib.Open("a", 1)`, "2 * time.Second"},
		{`file.Read()`, "Size"},
		{`file.Read()?`, "Size"},
		{`list.Add(1)`, "nil 1"},
		{`struct{ *T }{}.N(1)`, "2"},
		{`func() { one() }()`, "1"},
		{`_ = $"{one()}"`, "1"},
		{`_ = match one() { 1 => one(), _ => 0 }`, "1 1"},
		{`tp?.N(1)`, "2"},
		{`Shape.Dot.Draw()`, "1"},
		{`Shape(Shape.Dot).Draw()`, "1"},
		{`Level.Info.Set()`, "1"},
	} {
		info, errs := checkDefaults(t, defaultPrelude+"func _() error {\n//line f:1:1\n"+test.code+"\nreturn nil\n}")
		if errs != nil {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		var got []string
		ast.Inspect(info.file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			for _, d := range info.info.Defaults[call] {
				got = append(got, types.ExprString(d.Expr))
			}
			return true
		})
		if got := strings.Join(got, " "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// TestDefaultValue tests the values of the parameters of declarations.
func TestDefaultValue(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`func f(a int = 1)`, "1 int"},
		{`func f(a int = port + 1, b Kind = port)`, "81 int, 80 p.Kind"},
		{`func f(port int = port)`, "80 int"},
		{`func f(a float64 = 1)`, "1 float64"},
		{`func f(a float32 = 0.1)`, "0.1 float32"},
		{`func f(a string = "a" + "b", b []byte = nil)`, `"ab" string, nil`},
		{`func f(a any = 1, b any = 'a', c any = 1.5, d any = nil, e any = true, f any = "s")`, `1 int, 97 rune, 1.5 float64, nil, true bool, "s" string`},
		{`func f(a lib.List[int], b *T = nil, c func() = nil, d chan int = nil, e map[int]int = nil, f Iface = nil)`, "nil, nil, nil, nil, nil"},
		{`func f(d time.Duration = 5*time.Second)`, "5000000000 time.Duration"},
		{`func f(n uintptr = size); const size = unsafe.Sizeof(f)`, "8 uintptr"},
		{`func f(a int, b ...int)`, ""},
		{`func f(a Level = Level.Warn, b Level = 0)`, "1 p.Level, 0 p.Level"},
		{`func f[E any](a E, b []E = nil, c *E = nil)`, "nil, nil"},
		{`func (Kind) f(a int = 1)`, "1 int"},
		{`func f(_ int = 1)`, "1 int"},
	} {
		info, errs := checkDefaults(t, strings.Replace(defaultPrelude, "import (", `import ("unsafe";`, 1)+"var _ unsafe.Pointer\n//line f:1:1\n"+test.code)
		if len(errs) > 0 && !strings.Contains(strings.Join(errs, ""), "missing function body") {
			t.Errorf("%s:\n\t%v", test.code, errs)
			continue
		}
		var got []string
		for _, d := range declaredDefaults(info) {
			if d.Value == nil {
				got = append(got, "nil")
			} else {
				got = append(got, d.Value.String()+" "+d.Type.String())
			}
		}
		if got := strings.Join(got, ", "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

// declaredDefaults returns the default values of the function or method f.
func declaredDefaults(info checkedFile) []*types.DefaultValue {
	if f, ok := info.pkg.Scope().Lookup("f").(*types.Func); ok {
		return f.Defaults()
	}
	for m := range info.pkg.Scope().Lookup("Kind").Type().(*types.Named).Methods() {
		if m.Name() == "f" {
			return m.Defaults()
		}
	}
	return nil
}

func TestDefaultErrors(t *testing.T) {
	for _, test := range []struct{ code, want string }{
		{`func f(a int = 1, b int) {}`, `1:19: parameter b needs a default value, since the parameter before it has one`},
		{`func f(a int = 1, b int) {}; func _() { f() }`, `1:19: parameter b needs a default value, since the parameter before it has one`},
		{`func f(a ...int = nil) {}`, `1:19: the last parameter of a variadic function has no default value: it can already be missing`},
		{`func f(a int = "a") {}`, `1:16: cannot use "a" (untyped string constant) as int value in default value`},
		{`func f(a int8 = 1000) {}`, `1:17: cannot use 1000 (untyped int constant) as int8 value in default value (overflows)`},
		{`func f(a int = 1.5) {}`, `1:16: cannot use 1.5 (untyped float constant) as int value in default value (truncated)`},
		{`func f(a int = nil) {}`, `1:16: cannot use nil as int value in default value`},
		{`func f(a int = one()) {}`, `1:16: the default value of a parameter must be a constant or nil: one()`},
		{`func f(a []int = []int{1}) {}`, `1:18: the default value of a parameter must be a constant or nil: []int{…}`},
		{`func f(a int, b int = a) {}`, `1:23: undefined: a`},
		{`func f(a int = if true { 1 } else { 2 }) {}`, `1:16: the default value of a parameter must be a constant or nil: if true { 1 } else { 2 }`},
		{`func f(a func(int) int = x => x) {}`, `1:26: the default value of a parameter must be a constant or nil: x => x`},
		{`func f(a Shape = Shape.Dot) {}`, `1:18: the default value of a parameter must be a constant or nil: Shape.Dot`},
		{`func f(a string = $"{port}") {}`, `1:19: the default value of a parameter must be a constant or nil: $"{port}"`},
		{`func f(a any = Kind(1)) {}`, `1:16: the default value of a parameter of an interface type must be an untyped constant or nil: Kind(1) (constant 1 of int type Kind)`},
		{`func f(a Iface = 1) {}`, `1:18: cannot use 1 (constant of type int) as Iface value in default value: int does not implement Iface (missing method M)`},
		{`func f(a any = 1 << 100) {}`, `1:16: 1 << 100 (untyped int constant 1267650600228229401496703205376) overflows int`},
		{`func f[E any](a E = nil) {}`, `1:21: parameter a cannot have a default value: its type is a type parameter`},
		{`func f[E ~int](a E = 1) {}`, `1:22: parameter a cannot have a default value: its type is a type parameter`},
		{`func f(a nope = 1) {}`, `1:10: undefined: nope`},
		{`func f(a int = nope) {}`, `1:16: undefined: nope`},

		{`func _() { three() }`, `1:18: not enough arguments in call to three`},
		{`func _() { three(pair()) }`, `1:24: not enough arguments in call to three`},
		{`func _() { f := one; f() }`, `1:24: not enough arguments in call to f`},
		{`func _() { T.M(t) }`, `1:17: not enough arguments in call to T.M`},
		{`func _() { iface.M() }`, `1:20: not enough arguments in call to iface.M`},
		{`func _() { iface.N(1) }`, `1:21: not enough arguments in call to iface.N`},
		{`func _() { rest(xs...) }`, `1:22: not enough arguments in call to rest`},
		{`func _() { one(1, 2) }`, `1:19: too many arguments in call to one`},
		{`func _() { three(1) }`, `1:18: cannot use 1 (untyped int constant) as string value in argument to three`},
		{`func _() { all() }`, `1:12: in call to all, cannot infer E (declared at p.gty:37:10)`},
		{`func _() { lib.Open() }`, `1:21: not enough arguments in call to lib.Open`},
		{`var _ = one() + "a"`, `1:9: invalid operation: one() + "a" (mismatched types int and untyped string)`},
	} {
		_, errs := checkDefaults(t, defaultPrelude+"//line f:1:1\n"+test.code)
		for i, err := range errs {
			errs[i], _, _ = strings.Cut(err, "\n")
		}
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.code, got, test.want)
		}
	}
}

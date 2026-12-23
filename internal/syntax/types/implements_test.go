package types_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/types"
)

const implementsPrelude = `type Rd interface{ Read([]byte) (int, error) }
type RF interface{ ReadFrom(Rd) (int, error) }
type M interface{ M() }
type N interface{ M(); N(int) string }
type St[K comparable, V any] interface{ Get(K) (V, bool); Set(K, V) }
type Ca[K comparable, V any] struct{ m map[K]V }
func (c *Ca[K, V]) Get(k K) (V, bool) { v, ok := c.m[k]; return v, ok }
func (c *Ca[K, V]) Set(k K, v V) { c.m[k] = v }
type S struct{}
func (S) M() {}
type P struct{}
func (*P) M() {}
type Nu interface{ ~int | ~string }
type Al = M
type Nn interface{ N }
//line f:1:1
`

// TestImplements checks the attributes of types, and what the attribute implements says.
func TestImplements(t *testing.T) {
	for _, test := range []struct{ decl, want string }{
		{"@[implements: M]\ntype T struct{}\nfunc (T) M() {}", ""},
		{"@[implements: M]\ntype T struct{}\nfunc (*T) M() {}", ""},
		{"@[implements: M]\ntype T struct{ S }", ""},
		{"@[implements: M]\ntype T struct{ P }", ""},
		{"@[implements: M]\ntype T struct{ *P }", ""},
		{"@[implements: Rd]\ntype T struct{ Rd }", ""},
		{"@[implements: M]\ntype T int\nfunc (*T) M() {}", ""},
		{"@[implements: M]\ntype T func()\nfunc (T) M() {}", ""},
		{"@[implements: M]\ntype T []int\nfunc (*T) M() {}", ""},
		{"@[implements: M, any, interface{ M() string }]\ntype T struct{}\nfunc (T) M() {}", "1:23: *T does not implement interface{M() string} (wrong type for method M)\n\t\thave M()\n\t\twant M() string"},
		{"@[implements: M]\ntype T interface{ N }", ""},
		{"@[implements: N]\ntype T interface{ M }", "1:15: T does not implement N (missing method N)"},
		{"@[implements: N]\ntype T struct{}\nfunc (T) M() {}", "1:15: *T does not implement N (missing method N)"},
		{"@[implements: M, N]\ntype T struct{}\nfunc (T) m() {}", "1:15: *T does not implement M (missing method M)\n\t\thave m()\n\t\twant M(); 1:18: *T does not implement N (missing method M)\n\t\thave m()\n\t\twant M()"},
		{"@[implements: M]\ntype T *S", "1:15: T does not implement M (missing method M)"},
		{"@[implements: Rd, RF]\ntype T struct{ Rd }", "1:19: *T does not implement RF (missing method ReadFrom)"},
		{"@[implements: J[T]]\ntype T struct{}\nfunc (T) Less(T) bool { return true }\ntype J[X any] interface{ Less(X) bool }", ""},
		{"@[implements: J]\ntype T struct{}\nfunc (T) F(T) *T { return nil }\ntype J interface{ F(T) *T }", ""},

		// Generic types.
		{"@[implements: St[K, V], M]\ntype T[K comparable, V any] struct{ Ca[K, V] }", "1:25: *T[K, V] does not implement M (missing method M)"},
		{"@[implements: St[K, int]]\ntype T[K comparable, V any] struct{ Ca[K, V] }", "1:15: *T[K, V] does not implement St[K, int] (wrong type for method Get)\n\t\thave Get(K) (V, bool)\n\t\twant Get(K) (int, bool)"},
		{"@[implements: St[V, V]]\ntype T[K comparable, V any] struct{ Ca[K, V] }", "1:15: *T[K, V] does not implement St[V, V] (wrong type for method Get)\n\t\thave Get(K) (V, bool)\n\t\twant Get(V) (V, bool); 1:18: V does not satisfy comparable"},
		{"@[implements: St[int, K]]\ntype T[K, _ any] struct{ Ca[int, K] }", ""},
		{"@[implements: V]\ntype T[V M] struct{}", "1:15: T cannot implement V: it is a type parameter, not an interface"},
		{"@[implements: M]\ntype T[T any] struct{}", "1:3: T cannot have the attribute implements, because its type parameter T hides it"},
		{"@[implements: St]\ntype T struct{}", "1:15: cannot use generic type St[K comparable, V any] without instantiation"},

		// In a group, and enums.
		{"type (\n@[implements: M]\nT int\n@[implements: M]\nU int\n)\nfunc (T) M() {}", "4:15: *U does not implement M (missing method M)"},
		{"@[implements: M]\nenum E { A }\nfunc (E) M() {}", ""},
		{"@[implements: M]\nenum E { A }", "1:15: *E does not implement M (missing method M)"},
		{"@[json, implements: interface{ MarshalText() ([]byte, error); UnmarshalText([]byte) error }, interface{ String() string }]\nenum E { A }", ""},
		{"@[implements: M, error]\nenum E error { A = \"a\", B(n int) = $\"{n}\" }\nfunc (E) M() {}", ""},
		{"@[implements: M]\nenum E { A(n int), B }", "1:15: E does not implement M (missing method M)"},
		{"@[implements: interface{ Get() V }]\nenum E[_, V any] { A(n V), B }\nfunc (e E[_, V]) Get() V { return match e { E.A(n) => n, E.B => panic(1) } }", ""},
		{"@[flag, implements: M, json]\nenum E { A }\nfunc (E) M() {}", "1:24: undefined: json: the attribute implements must be the last one, because all that is after it are interfaces"},
		{"@[implements: M, json]\nenum E { A }\nfunc (E) M() {}\ntype json = any", ""},

		// Errors.
		{"@[implements]\ntype T int", "1:3: the attribute implements needs interfaces: @[implements: io.Reader]"},
		{"@[implements]\nenum E { A }", "1:3: the attribute implements needs interfaces: @[implements: io.Reader]"},
		{"@[implements: M, N, Al]\ntype T struct{ Nn }", "1:21: the interface Al is there twice"},
		{"@[implements: S, *M, func()]\ntype T int", "1:15: T cannot implement S: it is not an interface; 1:18: T cannot implement *M: it is not an interface; 1:22: T cannot implement func(): it is not an interface"},
		{"@[implements: Nu]\ntype T int", "1:15: cannot use type Nu outside a type constraint: interface contains type constraints"},
		{"@[implements: comparable]\ntype T int", "1:15: cannot use type comparable outside a type constraint: interface is (or embeds) comparable"},
		{"@[implements: M]\ntype T interface{ ~int; M() }", "1:3: T cannot have the attribute implements, because it is a constraint"},
		{"@[implements: M]\ntype T = S", "1:3: the attribute implements is for the declaration of a type, and T is an alias"},
		{"@[implements: Rd, x]\ntype T = S", "1:3: the attribute implements is for the declaration of a type, and T is an alias; 1:19: undefined: x"},
		{"@[implements: x]\ntype T int", "1:15: undefined: x"},
		{"@[implements: M]\ntype T x", "2:8: undefined: x"},
		{"@[implements: M]\ntype _ struct{ Nn }", "1:3: _ cannot have the attribute implements, because nothing can name it"},
		{"@[implements: x]\ntype _[T any] int", "1:15: undefined: x; 1:3: _ cannot have the attribute implements, because nothing can name it"},
		{"@[implements: any]\nenum _ { A(n int) }", "1:3: _ cannot have the attribute implements, because nothing can name it"},
		{"@[json]\ntype T int", "1:3: unknown attribute json: a type can have implements"},
		{"@[json, implements: M]\ntype T int", "1:3: unknown attribute json: a type can have implements; 1:21: *T does not implement M (missing method M)"},
		{"@[implements, implements: M]\ntype T int", "1:15: the attribute implements is there twice; 1:3: the attribute implements needs interfaces: @[implements: io.Reader]"},
		{"type T struct{ a int @[implements: M] }", "1:24: unknown attribute implements: a field can have required"},
		{"enum E { A @[implements: M] }", "1:14: unknown attribute implements: a variant can have json, sql"},
	} {
		_, errs := checkGotyDecl(t, implementsPrelude+test.decl+"\n")
		if got := strings.Join(errs, "; "); got != test.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", test.decl, got, test.want)
		}
	}
}

// TestImplementations checks which type implements each interface: the type or a pointer to it.
func TestImplementations(t *testing.T) {
	f, errs := checkGotyDecl(t, implementsPrelude+`
@[implements: M, any]
type I1 struct{}
func (I1) M() {}
@[implements: M, any]
type I2 func()
func (I2) M() {}
@[implements: M, any]
type I3 []int
func (*I3) M() {}
@[implements: M, any]
type I4 interface{ N }
@[implements: any]
type I5 *int
@[implements: interface{ Get(K) V }]
type I6[K comparable, _, V any] map[K]V
func (t I6[K, _, V]) Get(k K) V { return t[k] }
@[implements: M]
enum I7 { A(n int) }
func (I7) M() {}
@[implements: M]
enum I8 { A }
func (I8) M() {}
`)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var got []string
	for e, typ := range f.info.Implementations {
		got = append(got, types.TypeString(typ, func(*types.Package) string { return "" })+": "+types.ExprString(e))
	}
	slices.Sort(got)
	if got, want := strings.Join(got, "; "), "*I1: M; *I1: any; *I3: M; *I8: M; I2: M; I2: any; I3: any; I4: M; I4: any; I5: any; I6[K, _, V]: interface{Get(K) V}; I7: M"; got != want {
		t.Errorf("got  %v\nwant %s", got, want)
	}
}

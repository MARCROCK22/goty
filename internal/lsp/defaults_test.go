package lsp

import "testing"

func TestWithDefaults(t *testing.T) {
	values := []defaultValue{{param: "título", code: `"menú"`}, {param: "n", code: "f(1)"}}
	for _, tt := range []struct{ code, name, want string }{
		{"func Menú(título string, n int)", "Menú", `func Menú(título string = "menú", n int = f(1))`},
		{"Menú(título string, n int) error", "Menú", `Menú(título string = "menú", n int = f(1)) error`},
		{"func (m *Menús) Menú(x int, n int)", "Menú", `func (m *Menús) Menú(x int, n int = f(1))`},
		{"func lib.Open[T any, P interface{ m([]T) }](x T, n int) (n int)", "Open", `func lib.Open[T any, P interface{ m([]T) }](x T, n int = f(1)) (n int)`},
		{"func Open(a, n int)", "Open", "func Open(a, n int)"},
		{"func OpenAll(n int)", "Open", "func OpenAll(n int)"},
		{"var f func(n int)", "f", "var f func(n int)"},
	} {
		if got := withDefaults(tt.code, tt.name, values); got != tt.want {
			t.Errorf("%s:\n\tgot  %s\n\twant %s", tt.code, got, tt.want)
		}
	}
}

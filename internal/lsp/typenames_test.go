package lsp

import "testing"

// TestSourceText checks how the types that only the translation declares are shown.
func TestSourceText(t *testing.T) {
	const out = `package p

type gotyTmpType1_x = *url.URL

type gotyTmpType2_x[T any] = OptionNone[T]

type gotyTmpType3_x[T1 fmt.Stringer, T2 interface{ M() T1 }] = map[T1]pair[T2, int]

type gotyTmpType4_año = int
`
	tr := &translation{out: newIndexedText([]byte(out))}
	for _, test := range []struct{ text, want string }{
		{"var u gotyTmpType1_x", "var u *url.URL"},
		{"func(a, b gotyTmpType1_x) gotyTmpType4_año", "func(a, b *url.URL) int"},
		{"var u gotyTmpType2_x[T]", "var u OptionNone[T]"},
		{"var u []gotyTmpType3_x[K, V]", "var u []map[K]pair[V, int]"},
		{"var u gotyTmpType2_x[*T], v int", "var u OptionNone[*T], v int"},
		{"var u gotyTmpType2_x[struct{A gotyTmpType2_x[gotyTmpType1_x] \"b:\\\"],\\\"\"}]", "var u OptionNone[struct{A OptionNone[*url.URL] \"b:\\\"],\\\"\"}]"},
		{"var u gotyTmpType3_x[map[K]V, func(a, b int)]", "var u map[map[K]V]pair[func(a, b int), int]"},
		{"var u gotyTmpType2_x[T", "var u OptionNone[T][T"},
		{"var u gotyTmpType9_x", "var u gotyTmpType9_x"},
		{"var u int", "var u int"},
	} {
		if got := tr.sourceText(test.text); got != test.want {
			t.Errorf("%s: %q, want %q", test.text, got, test.want)
		}
	}
	if s := (*translation)(nil).sourceText("gotyTmpType1_x"); s != "gotyTmpType1_x" {
		t.Errorf("without a translation: %q", s)
	}
	if !addedName.MatchString("func f(u gotyTmpType4_año)") {
		t.Error("an edit can have a type that only the translation declares")
	}
}

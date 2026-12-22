package srcmap

import (
	"bytes"
	"math/rand/v2"
	"strings"
	"testing"
)

func TestApply(t *testing.T) {
	src := []byte("package p\n\nvar x = f()?\n")
	edits := []Edit{
		{Start: 0, End: 0, New: "//line a.gty:1\n"}, // header
		{Start: 19, End: 23, New: "tmp"},            // "f()?" -> "tmp"
	}
	out, m, err := Apply(src, edits)
	if err != nil {
		t.Fatal(err)
	}
	want := "//line a.gty:1\npackage p\n\nvar x = tmp\n"
	if string(out) != want {
		t.Fatalf("out = %q, want %q", out, want)
	}
	header := len("//line a.gty:1\n")
	tests := []struct {
		name      string
		src       int
		out       int
		exact     bool
		back      int
		backExact bool
	}{
		{"start of file follows header", 0, header, true, 0, true},
		{"inside copied text", 4, header + 4, true, 4, true},
		{"just before replaced span", 19, header + 19, true, 19, true},
		{"inside replaced span", 21, header + 19, false, 19, true},
		{"just after replaced span", 23, header + 22, true, 23, true},
		{"end of file", len(src), len(out), true, len(src), true},
	}
	for _, tt := range tests {
		got, exact := m.ToOut(tt.src)
		if got != tt.out || exact != tt.exact {
			t.Errorf("%s: ToOut(%d) = %d, %v; want %d, %v", tt.name, tt.src, got, exact, tt.out, tt.exact)
		}
		back, backExact := m.ToSrc(got)
		if back != tt.back || backExact != tt.backExact {
			t.Errorf("%s: ToSrc(%d) = %d, %v; want %d, %v", tt.name, got, back, backExact, tt.back, tt.backExact)
		}
	}
	// Generated text maps to the start of the span it replaced.
	if got, exact := m.ToSrc(3); got != 0 || exact {
		t.Errorf("ToSrc(inside header) = %d, %v; want 0, false", got, exact)
	}
	if got, exact := m.ToSrc(header + 20); got != 19 || exact {
		t.Errorf("ToSrc(inside replacement) = %d, %v; want 19, false", got, exact)
	}
}

func TestApplyEdgeCases(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		edits []Edit
		want  string
	}{
		{"no edits", "abc", nil, "abc"},
		{"empty source", "", []Edit{{0, 0, "x"}}, "x"},
		{"deletion", "abcdef", []Edit{{1, 3, ""}}, "adef"},
		{"replace all", "abc", []Edit{{0, 3, "xyz!"}}, "xyz!"},
		{"adjacent replacements", "abcd", []Edit{{0, 2, "X"}, {2, 4, "Y"}}, "XY"},
		{"insertions at one offset", "ab", []Edit{{1, 1, "1"}, {1, 1, "2"}}, "a12b"},
		{"insertion at end", "ab", []Edit{{2, 2, "!"}}, "ab!"},
	}
	for _, tt := range tests {
		out, m, err := Apply([]byte(tt.src), tt.edits)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
			continue
		}
		if string(out) != tt.want {
			t.Errorf("%s: out = %q, want %q", tt.name, out, tt.want)
		}
		checkMap(t, []byte(tt.src), out, m)
	}

	bad := [][]Edit{
		{{2, 1, ""}},             // reversed
		{{0, 4, ""}},             // past the end
		{{1, 2, ""}, {0, 1, ""}}, // out of order
		{{0, 2, ""}, {1, 3, ""}}, // overlapping
	}
	for _, edits := range bad {
		if _, _, err := Apply([]byte("abc"), edits); err == nil {
			t.Errorf("Apply(%v) succeeded, want an error", edits)
		}
	}
}

func TestIdentity(t *testing.T) {
	m := Identity(10)
	for off := 0; off <= 10; off++ {
		if got, exact := m.ToOut(off); got != off || !exact {
			t.Errorf("ToOut(%d) = %d, %v", off, got, exact)
		}
		if got, exact := m.ToSrc(off); got != off || !exact {
			t.Errorf("ToSrc(%d) = %d, %v", off, got, exact)
		}
	}
	if got, exact := Identity(0).ToOut(0); got != 0 || !exact {
		t.Errorf("empty identity: ToOut(0) = %d, %v", got, exact)
	}
}

// checkMap checks the properties every map must have: segments cover both
// files in order, copied segments hold equal bytes, copied offsets map
// exactly and back, mapping never goes backwards, and results stay inside
// the files.
func checkMap(t *testing.T, src, out []byte, m *Map) {
	t.Helper()
	srcPos, outPos := 0, 0
	for _, s := range m.Segments() {
		if s.Src != srcPos || s.Out != outPos {
			t.Fatalf("segment %+v does not start where the previous one ended (%d, %d)", s, srcPos, outPos)
		}
		if s.Copied && !bytes.Equal(src[s.Src:s.Src+s.SrcLen], out[s.Out:s.Out+s.OutLen]) {
			t.Fatalf("copied segment %+v holds different bytes", s)
		}
		srcPos += s.SrcLen
		outPos += s.OutLen
	}
	if srcPos != len(src) || outPos != len(out) {
		t.Fatalf("segments cover %d and %d bytes, want %d and %d", srcPos, outPos, len(src), len(out))
	}
	prev := 0
	for off := 0; off <= len(src); off++ {
		got, exact := m.ToOut(off)
		if got < prev || got > len(out) {
			t.Fatalf("ToOut(%d) = %d, previous %d, out length %d", off, got, prev, len(out))
		}
		prev = got
		if exact {
			// Around a deletion two source offsets meet at one output
			// offset, so the way back may land on the other one; it must
			// still be exact and lead to the same output offset.
			back, backExact := m.ToSrc(got)
			if again, _ := m.ToOut(back); !backExact || again != got {
				t.Fatalf("ToOut(%d) = %d, but ToSrc(%d) = %d, %v and ToOut(%d) = %d", off, got, got, back, backExact, back, again)
			}
			if inCopied(m, off) && src[off] != out[got] {
				t.Fatalf("ToOut(%d) = %d maps %q to %q", off, got, src[off], out[got])
			}
		}
	}
	prev = 0
	for off := 0; off <= len(out); off++ {
		got, _ := m.ToSrc(off)
		if got < prev || got > len(src) {
			t.Fatalf("ToSrc(%d) = %d, previous %d, source length %d", off, got, prev, len(src))
		}
		prev = got
	}
}

func inCopied(m *Map, off int) bool {
	for _, s := range m.Segments() {
		if s.Copied && s.Src <= off && off < s.Src+s.SrcLen {
			return true
		}
	}
	return false
}

func FuzzApply(f *testing.F) {
	f.Add([]byte("package p\n\nfunc f() {}\n"), uint64(1))
	f.Add([]byte(""), uint64(2))
	f.Add([]byte("x"), uint64(3))
	f.Fuzz(func(t *testing.T, src []byte, seed uint64) {
		r := rand.New(rand.NewPCG(seed, seed>>1))
		var edits []Edit
		pos := 0
		for r.IntN(4) != 0 {
			start := pos + r.IntN(len(src)-pos+1)
			end := start + r.IntN(len(src)-start+1)
			if r.IntN(3) == 0 {
				end = start
			}
			edits = append(edits, Edit{Start: start, End: end, New: "XYZ"[:r.IntN(4)]})
			pos = end
		}
		out, m, err := Apply(src, edits)
		if err != nil {
			t.Fatal(err)
		}
		var want []byte
		last := 0
		for _, e := range edits {
			want = append(want, src[last:e.Start]...)
			want = append(want, e.New...)
			last = e.End
		}
		want = append(want, src[last:]...)
		if !bytes.Equal(out, want) {
			t.Fatalf("out = %q, want %q", out, want)
		}
		checkMap(t, src, out, m)
	})
}

// TestBuilder tests a translation that moves text, drops some and copies some
// twice:
//
//	x = f(if c { a } else { b })
//	var t int; if c { t = a } else { t = b }; x = f(t)
func TestBuilder(t *testing.T) {
	src := "x = f(if c { a } else { b })"
	b := NewBuilder([]byte(src))
	b.Generate("var t int; ", 6, 6)
	b.Copy(6, 13)
	b.Generate("t = ", 6, 6)
	b.Copy(13, 24)
	b.Generate("t = ", 6, 6)
	b.Copy(24, 27)
	b.Generate("; ", 27, 27)
	b.Copy(0, 6)
	b.Generate("t", 6, 27)
	b.Copy(27, 28)
	b.Generate("; _ = ", 0, 0)
	b.CopyAgain(0, 1)
	out, m := b.Result()
	want := "var t int; if c { t = a } else { t = b }; x = f(t); _ = x"
	if string(out) != want {
		t.Fatalf("out = %q, want %q", out, want)
	}
	for _, test := range []struct {
		src, out int
		exact    bool
	}{
		{0, 42, true},  // x: not the second one
		{1, 43, true},  // after it
		{4, 46, true},  // f
		{6, 11, true},  // if
		{9, 14, true},  // c
		{13, 22, true}, // a
		{14, 23, true}, // after a
		{24, 37, true}, // b
		{27, 49, true}, // )
		{28, 50, true}, // the end
	} {
		out, exact := m.ToOut(test.src)
		if out != test.out || exact != test.exact {
			t.Errorf("ToOut(%d) = %d, %v; want %d, %v", test.src, out, exact, test.out, test.exact)
		}
		if src, exact := m.ToSrc(out); src != test.src || !exact {
			t.Errorf("ToSrc(%d) = %d, %v; want %d, true", out, src, exact, test.src)
		}
	}
	for _, test := range []struct {
		out, src int
		exact    bool
	}{
		{0, 6, false},  // var
		{19, 6, false}, // the first t = ...
		{48, 6, true},  // after f(, where the if was
		{len(want) - 1, 0, true},
		{len(want), 1, true},
	} {
		if src, exact := m.ToSrc(test.out); src != test.src || exact != test.exact {
			t.Errorf("ToSrc(%d) = %d, %v; want %d, %v", test.out, src, exact, test.src, test.exact)
		}
	}

	// Text that is only there again: the first one counts, unless something else copies it.
	b = NewBuilder([]byte("x is y"))
	b.Generate("len(", 0, 0)
	b.CopyAgain(0, 1)
	b.Generate(") > 0 && ", 0, 0)
	b.CopyAgain(0, 1)
	b.Generate(" == ", 2, 4)
	b.CopyAgain(5, 6)
	b.Generate(" || ", 2, 4)
	b.Copy(5, 6)
	_, m = b.Result()
	for _, test := range []struct{ src, end, out int }{{0, 1, 4}, {5, 6, 24}} {
		if out, _, exact := m.OutRange(test.src, test.end); out != test.out || !exact {
			t.Errorf("OutRange(%d, %d) = %d, %v; want %d, true", test.src, test.end, out, exact, test.out)
		}
	}

	// Text that is not in the translation.
	b = NewBuilder([]byte("0123456789"))
	b.Copy(4, 5)
	b.Generate("t", 2, 8)
	b.Copy(9, 10)
	_, m = b.Result()
	for src, out := range []int{0, 0, 1, 1, 0, 1, 1, 1, 2, 2, 3} {
		if got, _ := m.ToOut(src); got != out {
			t.Errorf("ToOut(%d) = %d, want %d", src, got, out)
		}
	}
}

// TestRanges tests the ranges of the translation of TestBuilder.
func TestRanges(t *testing.T) {
	src := "x = f(if c { a } else { b })"
	b := NewBuilder([]byte(src))
	b.Generate("var t int; ", 6, 6)
	b.Copy(6, 13)
	b.Generate("t = ", 6, 6)
	b.Copy(13, 24)
	b.Generate("t = ", 6, 6)
	b.Copy(24, 27)
	b.Generate("; ", 27, 27)
	b.Copy(0, 6)
	b.Generate("t", 6, 27)
	b.Copy(27, 28)
	out, m := b.Result()
	const whole = "var t int; if c { t = a } else { t = b }; x = f(t)"
	if string(out) != whole {
		t.Fatalf("out = %q", out)
	}
	for _, test := range []struct {
		out, src string
		exact    bool
	}{
		{"if c", "if c", true},
		{"a } else {", "a } else {", true},
		{"x = f", "x = f", true},
		{"f(t)", "f(if c { a } else { b })", true},
		{"(t", "(if c { a } else { b }", false},
		{"t)", "if c { a } else { b })", false},
	} {
		i, j := strings.Index(whole, test.out), strings.Index(src, test.src)
		a, b, exact := m.SrcRange(i, i+len(test.out))
		if a != j || b != j+len(test.src) || exact != test.exact {
			t.Errorf("SrcRange of %q = %q, %v; want %q, %v", test.out, src[a:b], exact, test.src, test.exact)
		}
		if !test.exact {
			continue
		}
		if a, b, exact := m.OutRange(j, j+len(test.src)); a != i || b != i+len(test.out) || !exact {
			t.Errorf("OutRange of %q = %q, %v; want %q", test.src, whole[a:b], exact, test.out)
		}
	}
	for text, want := range map[string]bool{"var": true, "if c": false, " c": true, "t = a": false, "x = f": false, "= f": true, "t)": false, ")": false} {
		if got := m.Inside(strings.Index(whole, text)); got != want {
			t.Errorf("Inside before %q = %v, want %v", text, got, want)
		}
	}
	if !m.Inside(len(whole)) {
		t.Error("the end is not inside")
	}
}

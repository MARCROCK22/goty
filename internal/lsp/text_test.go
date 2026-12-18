package lsp

import (
	"bytes"
	"math/rand/v2"
	"testing"
	"unicode/utf8"
)

func TestOffsetAndPosition(t *testing.T) {
	// "é" is 2 bytes and 1 UTF-16 unit; "😀" is 4 bytes and 2 units.
	text := []byte("ab\né😀x\n\nend")
	tests := []struct {
		pos  position
		enc  encoding
		want int
	}{
		{position{0, 0}, utf16Enc, 0},
		{position{0, 2}, utf16Enc, 2},
		{position{0, 9}, utf16Enc, 2}, // past the end of the line
		{position{1, 1}, utf16Enc, 5},
		{position{1, 3}, utf16Enc, 9},
		{position{1, 2}, utf16Enc, 5}, // inside the surrogate pair: before it
		{position{1, 4}, utf16Enc, 10},
		{position{1, 2}, utf32Enc, 9},
		{position{1, 6}, utf8Enc, 9},
		{position{2, 0}, utf16Enc, 11},
		{position{3, 3}, utf16Enc, 15},
		{position{9, 0}, utf16Enc, len(text)}, // past the last line
	}
	for _, tt := range tests {
		if got := offset(text, tt.pos, tt.enc); got != tt.want {
			t.Errorf("offset(%v, enc %d) = %d, want %d", tt.pos, tt.enc, got, tt.want)
		}
	}
	for _, enc := range []encoding{utf16Enc, utf8Enc, utf32Enc} {
		for off := 0; off <= len(text); off++ {
			pos := positionOf(text, off, enc)
			// Offsets inside a character map to its start.
			want := off
			for want > 0 && want < len(text) && !utf8.RuneStart(text[want]) {
				want--
			}
			if got := offset(text, pos, enc); got != want {
				t.Errorf("enc %d: offset(positionOf(%d) = %v) = %d, want %d", enc, off, pos, got, want)
			}
		}
	}
}

func TestApplyChanges(t *testing.T) {
	text := []byte("package p\n\nvar x = 1\n")
	got, err := applyChanges(text, []contentChange{
		{Range: &textRange{position{2, 8}, position{2, 9}}, Text: "42"},
		{Range: &textRange{position{0, 8}, position{0, 9}}, Text: "q"},
		{Range: &textRange{position{3, 0}, position{3, 0}}, Text: "// end\n"},
	}, utf16Enc)
	if err != nil {
		t.Fatal(err)
	}
	if want := "package q\n\nvar x = 42\n// end\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
	got, err = applyChanges(text, []contentChange{{Text: "whole"}}, utf16Enc)
	if err != nil || string(got) != "whole" {
		t.Errorf("full change: got %q, %v", got, err)
	}
	if _, err := applyChanges(text, []contentChange{{Range: &textRange{position{1, 0}, position{0, 0}}}}, utf16Enc); err == nil {
		t.Error("a reversed range was accepted")
	}
}

func TestDiff(t *testing.T) {
	tests := []struct{ old, new string }{
		{"", ""},
		{"abc", "abc"},
		{"abc", "abXc"},
		{"abc", ""},
		{"", "abc"},
		{"aaa", "aa"},
		{"x é y", "x è y"}, // differ in the second byte of a character
		{"😀😁", "😀😂"},       // differ in the last byte of a 4-byte character
		{"a\nb\nc", "a\nB\nc"},
	}
	for _, tt := range tests {
		for _, enc := range []encoding{utf16Enc, utf8Enc, utf32Enc} {
			c := contentDiff([]byte(tt.old), []byte(tt.new), enc)
			got, err := applyChanges([]byte(tt.old), []contentChange{c}, enc)
			if err != nil || string(got) != tt.new {
				t.Errorf("contentDiff(%q, %q, enc %d) = %+v: applied gives %q, %v", tt.old, tt.new, enc, c, got, err)
			}
		}
	}
}

func TestDiffRandomEdits(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	alphabet := []string{"a", "\n", "é", "😀", " "}
	for range 2000 {
		var old []byte
		for range r.IntN(12) {
			old = append(old, alphabet[r.IntN(len(alphabet))]...)
		}
		new := bytes.Clone(old)
		for range r.IntN(3) {
			i := r.IntN(len(new) + 1)
			for i > 0 && i < len(new) && !utf8.RuneStart(new[i]) {
				i--
			}
			new = append(new[:i:i], append([]byte(alphabet[r.IntN(len(alphabet))]), new[i:]...)...)
		}
		for _, enc := range []encoding{utf16Enc, utf8Enc, utf32Enc} {
			c := contentDiff(old, new, enc)
			got, err := applyChanges(old, []contentChange{c}, enc)
			if err != nil || !bytes.Equal(got, new) {
				t.Fatalf("contentDiff(%q, %q, enc %d) = %+v: applied gives %q, %v", old, new, enc, c, got, err)
			}
		}
	}
}

func FuzzDiff(f *testing.F) {
	f.Add([]byte("package p\n"), []byte("package q\n"), uint8(0))
	f.Add([]byte("é😀"), []byte("è😀x"), uint8(1))
	f.Fuzz(func(t *testing.T, old, new []byte, e uint8) {
		enc := encoding(e % 3)
		c := contentDiff(old, new, enc)
		got, err := applyChanges(old, []contentChange{c}, enc)
		if err != nil {
			t.Fatal(err)
		}
		// Invalid UTF-8 has no well-defined positions; only valid text
		// must round-trip.
		if utf8.Valid(old) && utf8.Valid(new) && !bytes.Equal(got, new) {
			t.Fatalf("contentDiff(%q, %q) = %+v: applied gives %q", old, new, c, got)
		}
	})
}

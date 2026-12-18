package diff

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func apply(old []string, edits []Edit) []string {
	var out []string
	last := 0
	for _, e := range edits {
		out = append(out, old[last:e.Start]...)
		out = append(out, e.New...)
		last = e.End
	}
	return append(out, old[last:]...)
}

func TestEdits(t *testing.T) {
	for _, tt := range []struct {
		name, old, new string
		want           []Edit
	}{
		{"equal", "a\nb\n", "a\nb\n", nil},
		{"empty", "", "", nil},
		{"change a line", "a\nb\nc\n", "a\nB\nc\n", []Edit{{1, 2, []string{"B\n"}}}},
		{"insert", "a\nc\n", "a\nb\nc\n", []Edit{{1, 1, []string{"b\n"}}}},
		{"delete", "a\nb\nc\n", "a\nc\n", []Edit{{1, 2, []string{}}}},
		{"from nothing", "", "a\n", []Edit{{0, 0, []string{"a\n"}}}},
		{"to nothing", "a\n", "", []Edit{{0, 1, []string{}}}},
		{"add the last newline", "a\nb", "a\nb\n", []Edit{{1, 2, []string{"b\n"}}}},
		{"two places", "a\n b\nc\n d\ne\n", "a\nb\nc\nd\ne\n", []Edit{{1, 2, []string{"b\n"}}, {3, 4, []string{"d\n"}}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			old, new := Split(tt.old), Split(tt.new)
			got := Edits(old, new)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Edits = %+v, want %+v", got, tt.want)
			}
			if out := strings.Join(apply(old, got), ""); out != tt.new {
				t.Errorf("applied edits give %q, want %q", out, tt.new)
			}
		})
	}
}

// TestEditsRandom checks that the edits are in order and turn one text into
// the other, on texts with many repeated lines.
func TestEditsRandom(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	text := func() []string {
		lines := make([]string, rnd.IntN(12))
		for i := range lines {
			lines[i] = string(rune('a'+rnd.IntN(8))) + "\n"
		}
		return lines
	}
	for range 20000 {
		old, new := text(), text()
		edits := Edits(old, new)
		last := -1
		for _, e := range edits {
			if e.Start <= last || e.End < e.Start {
				t.Fatalf("Edits(%q, %q) = %v: not in order, or touching", old, new, edits)
			}
			last = e.End
		}
		if got := apply(old, edits); !slices.Equal(got, new) {
			t.Fatalf("Edits(%q, %q) = %+v, which give %q", old, new, edits, got)
		}
	}
}

package stock

import "testing"

// A test in Go of code in goty. They can also be in .gty files: see ../../testing.
func TestLevel(t *testing.T) {
	for units, want := range map[int]Level{0: LevelOut, 4: LevelLow, 5: LevelEnough} {
		if got := (Item{"pen", units}).Level(); got != want {
			t.Errorf("%d units: got %v, want %v", units, got, want)
		}
	}
}

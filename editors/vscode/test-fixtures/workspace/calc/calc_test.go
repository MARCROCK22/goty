package calc

import "testing"

func TestMax(t *testing.T) {
	for _, name := range []string{"one", "two words"} {
		t.Run(name, func(t *testing.T) {
			if Max(1, 2) != 2 {
				t.Error("no")
			}
		})
	}
}

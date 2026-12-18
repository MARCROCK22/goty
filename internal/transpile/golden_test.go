package transpile

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the .go.golden files with the current output")

// TestGolden translates every testdata/golden/NAME.goty file and compares the
// result with testdata/golden/NAME.go.golden. Run
//
//	go test ./internal/transpile -run TestGolden -update
//
// to regenerate the expected files after an intended change, then review the
// diff. Each new piece of goty syntax should come with golden cases here.
func TestGolden(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "golden", "*.goty"))
	if err != nil {
		t.Fatal(err)
	}
	if len(inputs) == 0 {
		t.Fatal("no testdata/golden/*.goty files found")
	}
	for _, in := range inputs {
		name := strings.TrimSuffix(filepath.Base(in), ".goty")
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			// The base name keeps the //line header independent of where the
			// repository is checked out.
			got, err := File(filepath.Base(in), src)
			if err != nil {
				t.Fatalf("File: %v", err)
			}
			goldenPath := strings.TrimSuffix(in, ".goty") + ".go.golden"
			if *update {
				if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(goldenPath)
			if err != nil {
				t.Fatalf("%v (run with -update to create it)", err)
			}
			if string(got) != string(want) {
				t.Errorf("output differs from %s (run with -update to accept)\n--- got ---\n%s\n--- want ---\n%s", goldenPath, got, want)
			}
		})
	}
}

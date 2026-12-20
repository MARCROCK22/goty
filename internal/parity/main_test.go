package main

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/scanner"
)

// TestKeywords checks that the patch of gopls's harness knows goty's keywords.
func TestKeywords(t *testing.T) {
	data, err := patchFiles.ReadFile("patch/fake.go.txt")
	if err != nil {
		t.Fatal(err)
	}
	quoted := make([]string, len(scanner.Keywords))
	for i, k := range scanner.Keywords {
		quoted[i] = strconv.Quote(k)
	}
	if want := "var keywords = []string{" + strings.Join(quoted, ", ") + "}\n"; !strings.Contains(string(data), want) {
		t.Errorf("patch/fake.go.txt does not have %q", want)
	}
}

// TestWorkflowPackages checks that the parity jobs of the CI workflow run
// exactly the default packages, each once.
func TestWorkflowPackages(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "test.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "pkgs: "); ok {
			got = append(got, strings.Split(rest, ",")...)
		}
	}
	slices.Sort(got)
	want := slices.Sorted(slices.Values(defaultPackages))
	if !slices.Equal(got, want) {
		t.Errorf("parity jobs run %q\nwant the default packages %q", got, want)
	}
}

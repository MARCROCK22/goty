package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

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

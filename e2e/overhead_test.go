package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestOverhead measures what goty adds to go build and go test. It runs the
// same commands with go on a module, with goty on the same module, and with
// goty on a copy of the module where every file is a .goty file, and on another
// where the translation of each one depends on types too, taking turns, and
// prints the median times. It runs only with GOTY_OVERHEAD=1;
// GOTY_OVERHEAD_N sets the number of rounds.
func TestOverhead(t *testing.T) {
	if os.Getenv("GOTY_OVERHEAD") != "1" {
		t.Skip("set GOTY_OVERHEAD=1 to measure goty's overhead")
	}
	rounds := 10
	if n, err := strconv.Atoi(os.Getenv("GOTY_OVERHEAD_N")); err == nil && n > 0 {
		rounds = n
	}
	const packages, filesPerPackage = 50, 10
	runs := []struct {
		name, tool, ext string
		typed           bool
		dir             string
	}{
		{name: "go, .go", tool: "go", ext: ".go"},
		{name: "goty, .go", tool: gotyBin, ext: ".go"},
		{name: "goty, .goty", tool: gotyBin, ext: ".goty"},
		{name: "goty, .goty with types", tool: gotyBin, ext: ".goty", typed: true},
	}
	for i := range runs {
		runs[i].dir = t.TempDir()
		writeOverheadModule(t, runs[i].dir, runs[i].ext, runs[i].typed, packages, filesPerPackage)
	}

	ops := []struct {
		name string
		args []string
		edit bool // change a file of the last package first
	}{
		{"build, nothing changed", []string{"build", "-o", "app", "."}, false},
		{"build, one file changed", []string{"build", "-o", "app", "."}, true},
		{"vet, nothing changed", []string{"vet", "./..."}, false},
		{"test, from the cache", []string{"test", "./..."}, false},
		{"test of one package, one file changed", []string{"test", "./p49"}, true},
		{"test -cover of one package, one file changed", []string{"test", "-cover", "./p49"}, true},
	}
	var report strings.Builder
	fmt.Fprintf(&report, "## goty against go\n\nMedian of %d rounds on a module of %d packages and %d files.\n\n| Command |", rounds, packages, packages*filesPerPackage)
	for _, r := range runs {
		fmt.Fprintf(&report, " %s |", r.name)
	}
	report.WriteString("\n|---|" + strings.Repeat("---:|", len(runs)) + "\n")
	edits := 0
	for _, op := range ops {
		times := make([][]time.Duration, len(runs))
		for round := -2; round < rounds; round++ { // two rounds to warm up
			for k := range runs {
				i := (round + 2 + k) % len(runs) // who goes first takes turns
				if op.edit {
					edits++
					writeFile(t, filepath.Join(runs[i].dir, "p49", "edited"+runs[i].ext), fmt.Sprintf("package p49\n\nconst edited = %d\n", edits))
				}
				cmd := exec.Command(runs[i].tool, op.args...)
				cmd.Dir, cmd.Env = runs[i].dir, baseEnv()
				start := time.Now()
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s: %s: %v\n%s", runs[i].name, op.name, err, out)
				}
				if round >= 0 {
					times[i] = append(times[i], time.Since(start))
				}
			}
		}
		fmt.Fprintf(&report, "| %s |", op.name)
		var base time.Duration
		for i := range runs {
			slices.Sort(times[i])
			median := times[i][rounds/2]
			if i == 0 {
				base = median
				fmt.Fprintf(&report, " %v |", median.Round(time.Millisecond))
			} else {
				fmt.Fprintf(&report, " %v (%+.0f ms) |", median.Round(time.Millisecond), float64(median-base)/float64(time.Millisecond))
			}
		}
		report.WriteString("\n")
	}
	t.Log("\n" + report.String())
	if summary := os.Getenv("GITHUB_STEP_SUMMARY"); summary != "" {
		f, err := os.OpenFile(summary, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(report.String()); err != nil {
			t.Fatal(err)
		}
	}
}

// writeOverheadModule writes a module of packages that import the one before,
// with a test each, and a program that imports the last. If typed, each file has
// an if expression whose translation depends on types.
func writeOverheadModule(t *testing.T, dir, ext string, typed bool, packages, files int) {
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/m\n\ngo 1.22\n")
	writeFile(t, filepath.Join(dir, "main"+ext), fmt.Sprintf("package main\n\nimport \"example.com/m/p%d\"\n\nfunc main() { println(p%d.F0(1)) }\n", packages-1, packages-1))
	for p := range packages {
		pkgDir := filepath.Join(dir, fmt.Sprintf("p%d", p))
		if err := os.Mkdir(pkgDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := range files {
			var b strings.Builder
			fmt.Fprintf(&b, "package p%d\n\n", p)
			if f == 0 && p > 0 {
				fmt.Fprintf(&b, "import \"example.com/m/p%d\"\n\nfunc F0(n int) int { return p%d.F0(n) + 1 }\n", p-1, p-1)
			} else {
				fmt.Fprintf(&b, "func F%d(n int) int { return n }\n", f)
			}
			for i := range 50 {
				body := "sum += i"
				if typed && i == 0 {
					body = "n := if i > 5 { n } else { 5 }\n\t\t\tsum += i + n - n"
				}
				fmt.Fprintf(&b, "\n// G%d_%d adds up to n.\nfunc G%d_%d(n int) (sum int) {\n\tfor i := 0; i < n; i++ {\n\t\tif i%%2 == 0 {\n\t\t\t%s\n\t\t}\n\t}\n\treturn sum\n}\n", f, i, f, i, body)
			}
			writeFile(t, filepath.Join(pkgDir, fmt.Sprintf("f%d%s", f, ext)), b.String())
		}
		writeFile(t, filepath.Join(pkgDir, "p_test"+ext), fmt.Sprintf("package p%d\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) {\n\tif G0_0(3) != 2 {\n\t\tt.Fatal(\"wrong\")\n\t}\n}\n", p))
	}
}

package conformance

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"goty/internal/testutil"
)

// curatedStdPackages run in sample mode. Their tests import no internal
// packages, so a copy outside GOROOT can run them; each one must pass.
//
// Packages that other standard packages used by their own tests depend on
// cannot be copied: go/token's examples hand a copied token.FileSet to the
// real go/parser, which expects the original type.
var curatedStdPackages = []string{
	"container/heap",
	"container/list",
	"container/ring",
	"encoding/base32",
	"encoding/csv",
	"encoding/hex",
	"go/scanner",
	"html",
	"math/bits",
	"regexp/syntax",
	"text/tabwriter",
	"text/template/parse",
}

// copyModule is the module path the copied packages live under.
const copyModule = "example.com/stdcopy"

// TestStdPackagesAsGoty copies standard library packages into a module, once
// as they are and once with every .go file renamed to .goty, and runs their
// own tests: go test on the plain copy, goty test on the goty copy. Both must
// pass and run the same tests with the same outcomes.
//
// In full mode it tries every standard library package. Packages whose tests
// cannot run outside GOROOT (they import internal packages, for example) fail
// on the plain copy and are skipped.
func TestStdPackagesAsGoty(t *testing.T) {
	m := mode(t)
	goroot, err := testutil.GOROOT()
	if err != nil {
		t.Fatal(err)
	}
	goVersion := goVersion(t)
	known := loadKnownDifferences(t)

	pkgs := curatedStdPackages
	if m == "full" {
		pkgs = allStdPackages(t)
	}
	t.Logf("checking %d standard library packages (GOTY_CONFORMANCE=%s)", len(pkgs), m)
	for _, pkg := range pkgs {
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()
			checkStdPackage(t, goroot, goVersion, pkg, m == "sample", known)
		})
	}
}

func checkStdPackage(t *testing.T, goroot, goVersion, pkg string, mustRun bool, known map[string]string) {
	srcDir := filepath.Join(goroot, "src", filepath.FromSlash(pkg))
	tmp := t.TempDir()
	goMod, gotyMod := filepath.Join(tmp, "go"), filepath.Join(tmp, "goty")
	for _, mod := range []struct {
		dir    string
		rename bool
	}{{goMod, false}, {gotyMod, true}} {
		gomod := fmt.Sprintf("module %s\n\ngo %s\n", copyModule, goVersion)
		if err := os.MkdirAll(mod.dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(mod.dir, "go.mod"), []byte(gomod), 0o644); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(mod.dir, filepath.FromSlash(pkg))
		if err := copyStdPackage(srcDir, dst, pkg, copyModule+"/"+pkg, mod.rename); err != nil {
			if mustRun {
				t.Fatalf("copying %s: %v", pkg, err)
			}
			t.Skipf("cannot copy %s outside GOROOT: %v", pkg, err)
		}
	}

	const timeout = 10 * time.Minute
	args := []string{"test", "-short", "-count=1", "-v", "./" + pkg}
	want := run(t, timeout, goMod, "go", args...)
	if want.timedOut || want.exit != 0 {
		msg := fmt.Sprintf("go test fails on the plain copy, so goty cannot be compared (timed out: %v):\n%s",
			want.timedOut, firstLines(want.stdout+want.stderr, 20))
		if mustRun {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	got := run(t, timeout, gotyMod, gotyBin, args...)

	var problems []string
	if got.timedOut {
		problems = append(problems, "goty test timed out")
	} else if got.exit != 0 {
		problems = append(problems, fmt.Sprintf("goty test exit code %d, go test 0:\n%s", got.exit, clip(got.stdout+got.stderr)))
	}
	if g, w := testOutcomes(got.stdout), testOutcomes(want.stdout); !slices.Equal(g, w) {
		problems = append(problems, fmt.Sprintf("test outcomes differ\n--- goty ---\n%s\n--- go ---\n%s",
			strings.Join(g, "\n"), strings.Join(w, "\n")))
	}

	key := "std:" + pkg
	reason, isKnown := known[key]
	switch {
	case isKnown && len(problems) == 0:
		t.Errorf("known_differences.txt lists %s (%s), but goty now matches go: remove the entry", key, reason)
	case isKnown:
		t.Skipf("known difference: %s", reason)
	case len(problems) > 0:
		t.Error(strings.Join(problems, "\n"))
	}
}

// copyStdPackage copies the package in src to dst: its files, without the
// subdirectories (other packages) except testdata, which tests read. In the
// .go files, imports of the package itself (from external test packages) are
// rewritten from oldPath to newPath. With rename, .go files become .goty
// files; files under testdata keep their names because tests read them.
func copyStdPackage(src, dst, oldPath, newPath string, rename bool) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, e := range entries {
		from := filepath.Join(src, e.Name())
		if e.IsDir() {
			if e.Name() == "testdata" {
				if err := os.CopyFS(filepath.Join(dst, "testdata"), os.DirFS(from)); err != nil {
					return err
				}
			}
			continue
		}
		if !e.Type().IsRegular() {
			continue
		}
		data, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		name := e.Name()
		if strings.HasSuffix(name, ".go") {
			if data, err = rewriteImport(data, oldPath, newPath); err != nil {
				return fmt.Errorf("%s: %v", from, err)
			}
			if rename {
				name = strings.TrimSuffix(name, ".go") + ".goty"
			}
		}
		if err := os.WriteFile(filepath.Join(dst, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// rewriteImport replaces the import path oldPath with newPath in the import
// declarations of src, leaving every other byte as it is.
func rewriteImport(src []byte, oldPath, newPath string) ([]byte, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "", src, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		return nil, err
	}
	type span struct{ start, end int }
	var spans []span
	for _, imp := range f.Imports {
		if p, err := strconv.Unquote(imp.Path.Value); err == nil && p == oldPath {
			spans = append(spans, span{fset.Position(imp.Path.Pos()).Offset, fset.Position(imp.Path.End()).Offset})
		}
	}
	out := src
	for i := len(spans) - 1; i >= 0; i-- {
		s := spans[i]
		out = slices.Concat(out[:s.start], []byte(strconv.Quote(newPath)), out[s.end:])
	}
	return out, nil
}

var outcomeRE = regexp.MustCompile(`^\s*--- (PASS|FAIL|SKIP): (\S+)`)

// testOutcomes extracts the sorted "RESULT TestName" lines from go test -v
// output, ignoring durations.
func testOutcomes(out string) []string {
	var outcomes []string
	for _, line := range strings.Split(out, "\n") {
		if m := outcomeRE.FindStringSubmatch(line); m != nil {
			outcomes = append(outcomes, m[1]+" "+m[2])
		}
	}
	sort.Strings(outcomes)
	return outcomes
}

// allStdPackages lists the standard library packages that a module outside
// GOROOT could import: everything but internal and vendored packages.
func allStdPackages(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("go", "list", "std").Output()
	if err != nil {
		t.Fatalf("go list std: %v", err)
	}
	var pkgs []string
	for _, p := range strings.Fields(string(out)) {
		if strings.HasPrefix(p, "vendor/") || p == "internal" || strings.HasPrefix(p, "internal/") ||
			strings.Contains(p, "/internal/") || strings.HasSuffix(p, "/internal") {
			continue
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// goVersion returns the go version of the toolchain, such as "1.27.4", for
// the go line of the copied modules.
func goVersion(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOVERSION").Output()
	if err != nil {
		t.Fatalf("go env GOVERSION: %v", err)
	}
	v := strings.TrimPrefix(strings.TrimSpace(string(out)), "go")
	if i := strings.IndexAny(v, " -"); i >= 0 {
		v = v[:i] // drop suffixes such as " X:nocoverageredesign" or "-devel"
	}
	return v
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = append(lines[:n], "[...]")
	}
	return strings.Join(lines, "\n")
}

func TestRewriteImport(t *testing.T) {
	src := "package list_test\n\nimport (\n\t\"container/list\"\n\t. \"container/list\"\n\t\"fmt\"\n)\n\nvar s = \"container/list\"\n"
	want := "package list_test\n\nimport (\n\t\"example.com/x/container/list\"\n\t. \"example.com/x/container/list\"\n\t\"fmt\"\n)\n\nvar s = \"container/list\"\n"
	got, err := rewriteImport([]byte(src), "container/list", "example.com/x/container/list")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("rewriteImport:\n got %q\nwant %q", got, want)
	}
}

func TestTestOutcomes(t *testing.T) {
	out := "=== RUN   TestB\n--- PASS: TestB (0.01s)\n=== RUN   TestA\n    --- SKIP: TestA/sub (0.00s)\n--- FAIL: TestA (0.00s)\nok\n"
	want := []string{"FAIL TestA", "PASS TestB", "SKIP TestA/sub"}
	if got := testOutcomes(out); !slices.Equal(got, want) {
		t.Errorf("testOutcomes = %q, want %q", got, want)
	}
}

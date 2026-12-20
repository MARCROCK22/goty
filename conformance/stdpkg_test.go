package conformance

import (
	"encoding/json"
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

	"github.com/MARCROCK22/goty/internal/testutil"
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

// sampleGOROOTPackages run in place in sample mode (TestStdPackagesInGOROOT).
// Their tests import internal packages, so TestStdPackagesAsGoty cannot run
// them; each one must pass. os/user uses cgo, so go test's vet step reads its
// sources again from disk.
var sampleGOROOTPackages = []string{
	"fmt",
	"os/user",
	"path",
	"sort",
}

// copyModule is the module path the copied packages live under.
const copyModule = "example.com/stdcopy"

// TestStdPackagesAsGoty copies standard library packages into a module, once
// as they are and once with every .go file renamed to .gty (but for those that
// have one of goty's keywords as a name), and runs their
// own tests: go test on the plain copy, goty test on the goty copy. Both must
// pass and run the same tests with the same outcomes.
//
// In full mode it tries every standard library package. Packages whose tests
// cannot run outside GOROOT (they import internal packages, for example) fail
// on the plain copy and are skipped; TestStdPackagesInGOROOT runs them.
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

// TestStdPackagesInGOROOT runs the tests of standard library packages where
// they are, in GOROOT, twice: go test on the package as it is, and goty test
// with a -overlay that turns every .go file of the package into a .gty file
// with the same contents (the overlay deletes NAME.go and adds NAME.gty,
// backed by NAME.go). goty finds .gty files in an overlay as go finds any
// overlaid file, so this runs all of goty without writing into GOROOT. Unlike
// TestStdPackagesAsGoty, the packages keep their import paths, their internal
// imports and the files around them, so every package can run. Both runs must
// end with the same exit code and the same test outcomes, apart from
// TestGotyOverlayMarker (see gotyOverlay). If they do not, both run again, up
// to three times, and the difference counts only if it comes back each time:
// some tests depend on timing (see checkStdPackageInGOROOT).
//
// goty translates a .gty file from an overlay under its backing file's name,
// as go compiles a .go file from an overlay, so positions here name NAME.go:
// the NAME.gty positions of .gty files on disk are not compared here (the
// corpus and TestStdPackagesAsGoty cover them).
func TestStdPackagesInGOROOT(t *testing.T) {
	m := mode(t)
	goroot, err := testutil.GOROOT()
	if err != nil {
		t.Fatal(err)
	}
	known := loadKnownDifferences(t)

	pkgs := sampleGOROOTPackages
	if m == "full" {
		pkgs = allStdPackages(t)
		for key := range known {
			if pkg, ok := strings.CutPrefix(key, "goroot:"); ok && !slices.Contains(pkgs, pkg) {
				t.Errorf("known_differences.txt lists %s, which is not a standard library package", key)
			}
		}
	}
	t.Logf("checking %d standard library packages in GOROOT (GOTY_CONFORMANCE=%s)", len(pkgs), m)
	for _, pkg := range pkgs {
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()
			checkStdPackageInGOROOT(t, goroot, pkg, m == "sample", known)
		})
	}
}

func checkStdPackageInGOROOT(t *testing.T, goroot, pkg string, mustPass bool, known map[string]string) {
	dir := filepath.Join(goroot, "src", filepath.FromSlash(pkg))
	list := run(t, time.Minute, dir, "go", "list", "-f", "{{.Name}}", ".")
	name := strings.TrimSpace(list.stdout)
	if list.exit != 0 || name == "" {
		t.Fatalf("go list %s: exit %d\n%s", pkg, list.exit, list.stderr)
	}
	overlay, n, err := gotyOverlay(dir, name, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Skipf("%s has no .go files", pkg)
	}

	// The tests of some packages (runtime, net/http) take minutes; leave
	// room for go test's own timeout.
	const timeout = 25 * time.Minute
	flags := []string{"-short", "-count=1", "-v", "-timeout=20m"}
	goTest := func() result {
		return run(t, timeout, dir, "go", append(append([]string{"test"}, flags...), ".")...)
	}
	gotyTest := func() result {
		return run(t, timeout, dir, gotyBin, append(append([]string{"test", "-overlay=" + overlay}, flags...), ".")...)
	}
	want := goTest()
	if want.timedOut || (mustPass && want.exit != 0) {
		msg := fmt.Sprintf("go test %s fails in GOROOT (timed out: %v):\n%s", pkg, want.timedOut, firstLines(want.stdout+want.stderr, 20))
		if mustPass {
			t.Fatal(msg)
		}
		t.Skip(msg)
	}
	got := gotyTest()
	problems := compareInGOROOT(got, want)

	// goty only changes what go builds, and the same .gty files always
	// build the same test binary, so a difference that goty causes is there
	// between any two runs. Tests that depend on timing (net/http/pprof's
	// TestDeltaProfile skips itself if a 20ms burst of lock contention leaves
	// no trace in the mutex profile) can still differ between two runs on a
	// busy machine, now in one and then in the other. So run both again,
	// goty first the first time, until a run of goty is like any of go.
	if len(problems) > 0 && !got.timedOut {
		all := append([]string{"go test, then goty test:"}, problems...)
		gots, wants := []result{got}, []result{want}
		for try := 0; len(problems) > 0 && !got.timedOut && try < 3; try++ {
			var order string
			if try%2 == 0 {
				order = "again, goty test first, then go test:"
				got = gotyTest()
				want = goTest()
			} else {
				order = "again, go test first, then goty test:"
				want = goTest()
				got = gotyTest()
			}
			gots, wants = append(gots, got), append(wants, want)
			problems = compareInGOROOT(got, want)
			all = append(append(all, order), problems...)
			for _, g := range gots {
				for _, w := range wants {
					if len(compareInGOROOT(g, w)) == 0 {
						problems = nil
					}
				}
			}
		}
		if len(problems) > 0 {
			problems = all
		} else {
			t.Logf("goty test and go test differed, but a run of each is like one of the other; the difference depends on timing:\n%s", strings.Join(all, "\n"))
		}
	}

	key := "goroot:" + pkg
	reason, isKnown := known[key]
	switch {
	case isKnown && strings.HasPrefix(reason, "flaky:"):
		if len(problems) > 0 {
			t.Skipf("known flaky package (%s):\n%s", reason, strings.Join(problems, "\n"))
		}
	case isKnown && len(problems) == 0:
		t.Errorf("known_differences.txt lists %s (%s), but goty now matches go: remove the entry", key, reason)
	case isKnown:
		t.Skipf("known difference: %s", reason)
	case len(problems) > 0:
		t.Error(strings.Join(problems, "\n"))
	}
}

// compareInGOROOT compares a goty test run with a go test run of the same
// package and describes each difference.
func compareInGOROOT(got, want result) []string {
	var problems []string
	switch {
	case got.timedOut:
		problems = append(problems, "goty test timed out")
	case want.timedOut:
		problems = append(problems, "go test timed out")
	case got.exit != want.exit:
		problems = append(problems, fmt.Sprintf("goty test exit code %d, go test %d:\n%s", got.exit, want.exit, clip(got.stdout+got.stderr)))
	}
	gotOutcomes := testOutcomes(got.stdout)
	if i := slices.Index(gotOutcomes, "PASS "+markerTest); i >= 0 {
		gotOutcomes = slices.Delete(gotOutcomes, i, i+1)
	} else if !got.timedOut {
		problems = append(problems, fmt.Sprintf("goty test did not pass %s, which exists only as a .gty file in the overlay: were the overlay's .gty files translated?", markerTest))
	}
	if g, w := gotOutcomes, testOutcomes(want.stdout); !slices.Equal(g, w) {
		onlyGoty, onlyGo := difference(g, w), difference(w, g)
		problems = append(problems, fmt.Sprintf("test outcomes differ\n--- only goty ---\n%s\n--- only go ---\n%s\n--- goty output for those ---\n%s\n--- go output for those ---\n%s",
			strings.Join(onlyGoty, "\n"), strings.Join(onlyGo, "\n"),
			clip(outcomeContext(got.stdout, onlyGoty)), clip(outcomeContext(want.stdout, onlyGo))))
	}
	return problems
}

// markerTest is the test that gotyOverlay adds as a .gty file. go test does
// not see it; goty test runs it if it translates the overlay's .gty files, so
// a goty that ignored them, which would compare go with go, cannot pass.
const markerTest = "TestGotyOverlayMarker"

// gotyOverlay writes into tmp a -overlay file that turns the package in dir,
// whose name is pkgName, into a goty package: it deletes each NAME.go file and
// adds NAME.gty in its place, backed by NAME.go itself. Files go ignores
// (names beginning with "." or "_"), those that have one of goty's keywords as a
// name and subdirectories (testdata, other packages) stay as they are. It also adds zz_goty_overlay_marker_test.gty,
// an external test file with markerTest. It returns the overlay's path and the
// number of files turned into .gty files.
func gotyOverlay(dir, pkgName, tmp string) (string, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", 0, err
	}
	replace := make(map[string]string)
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
			continue
		}
		goPath := filepath.Join(dir, name)
		if src, err := os.ReadFile(goPath); err != nil {
			return "", 0, err
		} else if testutil.UsesKeywords(src) {
			continue
		}
		replace[goPath] = ""
		replace[strings.TrimSuffix(goPath, ".go")+".gty"] = goPath
		n++
	}
	marker := filepath.Join(tmp, "marker_test.gty.txt")
	src := fmt.Sprintf("package %s_test\n\nimport \"testing\"\n\nfunc %s(t *testing.T) {}\n", pkgName, markerTest)
	if err := os.WriteFile(marker, []byte(src), 0o644); err != nil {
		return "", 0, err
	}
	replace[filepath.Join(dir, "zz_goty_overlay_marker_test.gty")] = marker

	data, err := json.Marshal(map[string]map[string]string{"Replace": replace})
	if err != nil {
		return "", 0, err
	}
	path := filepath.Join(tmp, "overlay.json")
	return path, n, os.WriteFile(path, data, 0o644)
}

// copyStdPackage copies the package in src to dst: its files, without the
// subdirectories (other packages) except testdata, which tests read. In the
// .go files, imports of the package itself (from external test packages) are
// rewritten from oldPath to newPath. With rename, .go files become .gty
// files, but for those that have one of goty's keywords as a name; files under
// testdata keep their names because tests read them.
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
			if rename && !testutil.UsesKeywords(data) {
				name = strings.TrimSuffix(name, ".go") + ".gty"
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

var (
	outcomeRE  = regexp.MustCompile(`^\s*--- (PASS|FAIL|SKIP): (\S+)`)
	progressRE = regexp.MustCompile(`^=== (?:RUN|PAUSE|CONT|NAME) +(\S+)`)
	addressRE  = regexp.MustCompile(`0x[0-9a-f]{6,}`)
)

// testOutcomes extracts the sorted "RESULT TestName" lines from go test -v
// output, ignoring durations. Memory addresses in subtest names, such as
// errors' TestAs/0:As(Errorf(...,_<nil>),_0xc000012070), differ from one
// binary to another and become 0xADDR.
func testOutcomes(out string) []string {
	var outcomes []string
	for _, line := range strings.Split(out, "\n") {
		if m := outcomeRE.FindStringSubmatch(line); m != nil {
			outcomes = append(outcomes, m[1]+" "+addressRE.ReplaceAllString(m[2], "0xADDR"))
		}
	}
	sort.Strings(outcomes)
	return outcomes
}

// difference returns the elements of the sorted list a that are not in the
// sorted list b.
func difference(a, b []string) []string {
	var d []string
	for _, x := range a {
		if _, found := slices.BinarySearch(b, x); !found {
			d = append(d, x)
		}
	}
	return d
}

// outcomeContext returns the lines of go test -v output that belong to the
// tests of the given outcomes ("RESULT TestName", as testOutcomes makes them):
// the === lines that name one of those tests, its result line, and the
// indented lines after either, where go test prints what the test logged. With
// -v, go test prints log lines as the test runs, before its result line.
func outcomeContext(out string, outcomes []string) string {
	tests := make(map[string]bool, len(outcomes))
	for _, o := range outcomes {
		_, name, _ := strings.Cut(o, " ")
		tests[name] = true
	}
	var b strings.Builder
	current := ""
	for _, line := range strings.Split(out, "\n") {
		if m := progressRE.FindStringSubmatch(line); m != nil {
			current = addressRE.ReplaceAllString(m[1], "0xADDR")
		} else if m := outcomeRE.FindStringSubmatch(line); m != nil {
			current = addressRE.ReplaceAllString(m[2], "0xADDR")
		} else if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			current = ""
		}
		if tests[current] {
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func TestOutcomeContext(t *testing.T) {
	out := "=== RUN   TestA\n    a_test.go:3: why it failed\n        second line\n--- FAIL: TestA (0.00s)\n" +
		"=== RUN   TestB\n    b_test.go:5: mutex profile is not working\n--- SKIP: TestB (0.00s)\n" +
		"=== RUN   TestC\n    c_test.go:1: fine\n--- PASS: TestC (0.00s)\n" +
		"=== RUN   TestD\n=== PAUSE TestD\n=== RUN   TestE\n=== CONT  TestD\n    d_test.go:2: paused\n" +
		"=== NAME  TestE\n    e_test.go:4: e\n--- PASS: TestE (0.00s)\n--- FAIL: TestD (0.00s)\n" +
		"=== RUN   TestF\n=== RUN   TestF/sub\n    f_test.go:7: sub\n--- FAIL: TestF (0.00s)\n    --- FAIL: TestF/sub (0.00s)\n" +
		"FAIL\nexit status 1\n"
	got := outcomeContext(out, []string{"FAIL TestA", "SKIP TestB", "FAIL TestD", "FAIL TestF/sub"})
	want := "=== RUN   TestA\n    a_test.go:3: why it failed\n        second line\n--- FAIL: TestA (0.00s)\n" +
		"=== RUN   TestB\n    b_test.go:5: mutex profile is not working\n--- SKIP: TestB (0.00s)\n" +
		"=== RUN   TestD\n=== PAUSE TestD\n=== CONT  TestD\n    d_test.go:2: paused\n--- FAIL: TestD (0.00s)\n" +
		"=== RUN   TestF/sub\n    f_test.go:7: sub\n    --- FAIL: TestF/sub (0.00s)\n"
	if got != want {
		t.Errorf("outcomeContext:\n got %q\nwant %q", got, want)
	}
	if d := difference([]string{"a", "b", "c"}, []string{"b"}); !slices.Equal(d, []string{"a", "c"}) {
		t.Errorf("difference = %q", d)
	}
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
	out := "=== RUN   TestB\n--- PASS: TestB (0.01s)\n=== RUN   TestA\n    --- SKIP: TestA/sub (0.00s)\n--- FAIL: TestA (0.00s)\n" +
		"    --- PASS: TestAs/7:As(Errorf(...,_oh_no),_0x1dc46e80a098) (0.00s)\n    --- PASS: TestHex/0x1f (0.00s)\nok\n"
	want := []string{"FAIL TestA", "PASS TestAs/7:As(Errorf(...,_oh_no),_0xADDR)", "PASS TestB", "PASS TestHex/0x1f", "SKIP TestA/sub"}
	if got := testOutcomes(out); !slices.Equal(got, want) {
		t.Errorf("testOutcomes = %q, want %q", got, want)
	}
}

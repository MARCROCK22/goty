package conformance

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/MARCROCK22/goty/internal/testutil"
)

// corpusSampleSize is how many corpus programs run in sample mode.
const corpusSampleSize = 60

// corpusGroupSize is how many corpus programs run between two prunings of the
// executables go run caches (see testutil.PruneExecutables). Each program
// leaves one or two of a few megabytes each.
const corpusGroupSize = 250

// corpusDirectives are the GOROOT/test directives for single-file programs
// that can be checked with plain go run / go build. Directives with flags
// (such as "// run -gcflags=-l") need the compiler test driver and are left
// out, as are the multi-file kinds (rundir, compiledir, ...).
var corpusDirectives = map[string]bool{
	"run":        true, // go run must succeed and print the expected output
	"runoutput":  true, // like run; the output is itself a Go program
	"compile":    true, // must compile
	"build":      true, // must build
	"errorcheck": true, // must fail to compile with specific errors
}

// corpusCase is one single-file program from GOROOT/test.
type corpusCase struct {
	rel       string // path relative to GOROOT/test, with forward slashes
	path      string // absolute path
	directive string
}

// corpusDirective returns the test directive of a GOROOT/test file: the first
// line that is not blank or a build constraint, if it is one of
// corpusDirectives. It returns "" otherwise.
func corpusDirective(src []byte) string {
	for _, line := range strings.Split(string(src), "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" || strings.HasPrefix(line, "//go:build") || strings.HasPrefix(line, "// +build") {
			continue
		}
		if d, ok := strings.CutPrefix(line, "// "); ok && corpusDirectives[d] {
			return d
		}
		return ""
	}
	return ""
}

func collectCorpus(t *testing.T) []corpusCase {
	t.Helper()
	root, err := testutil.GoTests()
	if err != nil {
		t.Fatal(err)
	}
	if root == "" {
		t.Skip("there is no GOROOT/test: install this version of Go from go.dev/dl")
	}
	var cases []corpusCase
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// NAME.dir directories hold the packages of multi-file tests.
			if path != root && (strings.HasSuffix(d.Name(), ".dir") || d.Name() == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if dir := corpusDirective(src); dir != "" {
			rel, _ := filepath.Rel(root, path)
			cases = append(cases, corpusCase{rel: filepath.ToSlash(rel), path: path, directive: dir})
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking %s: %v", root, err)
	}
	if len(cases) < 100 {
		t.Fatalf("found only %d programs under %s; is GOROOT/test complete?", len(cases), root)
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].rel < cases[j].rel })
	return cases
}

// TestGoCorpus runs single-file programs from the Go compiler's test corpus
// (GOROOT/test) three ways and requires identical results:
//
//  1. go run (or go build) on the .go file: the reference;
//  2. goty on the same .go file: goty as a plain go replacement;
//  3. goty on a copy renamed to .gty: the goty translation path. A program
//     that has one of goty's keywords as a name is not renamed.
//
// For the .gty copy, mentions of NAME.gty in the output are compared as
// NAME.go: reporting the .gty name is the intended difference.
func TestGoCorpus(t *testing.T) {
	m := mode(t)
	cases := collectCorpus(t)
	known := loadKnownDifferences(t)

	inCorpus := make(map[string]bool, len(cases))
	for _, c := range cases {
		inCorpus[c.rel] = true
	}
	for key := range known {
		if !strings.HasPrefix(key, "std:") && !strings.HasPrefix(key, "goroot:") && !inCorpus[key] {
			t.Errorf("known_differences.txt lists %s, which is not in the corpus", key)
		}
	}

	selected := cases
	if m == "sample" {
		selected = sample(cases, corpusSampleSize)
	}
	t.Logf("running %d of %d corpus programs (GOTY_CONFORMANCE=%s)", len(selected), len(cases), m)
	// Run the programs in groups and prune the build cache after each: t.Run
	// returns once a group's parallel subtests are done, so no go command is
	// using the cache then.
	for start := 0; start < len(selected); start += corpusGroupSize {
		group := selected[start:min(start+corpusGroupSize, len(selected))]
		t.Run(fmt.Sprintf("group%02d", start/corpusGroupSize), func(t *testing.T) {
			for _, c := range group {
				t.Run(c.rel, func(t *testing.T) {
					t.Parallel()
					checkCorpusCase(t, c, known)
				})
			}
		})
		testutil.PruneExecutables(gocache)
	}
}

func checkCorpusCase(t *testing.T, c corpusCase, known map[string]string) {
	src, err := os.ReadFile(c.path)
	if err != nil {
		t.Fatal(err)
	}
	base := strings.TrimSuffix(filepath.Base(c.path), ".go")
	gotyName := base + ".gty"
	if testutil.UsesKeywords(src) {
		gotyName = base + ".go"
	}
	tmp := t.TempDir()
	goDir, gotyDir := filepath.Join(tmp, "go"), filepath.Join(tmp, "goty")
	for _, f := range []string{filepath.Join(goDir, base+".go"), filepath.Join(gotyDir, gotyName)} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, src, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	sub := "build"
	if c.directive == "run" || c.directive == "runoutput" {
		sub = "run"
	}
	const timeout = 2 * time.Minute
	want := run(t, timeout, goDir, "go", sub, base+".go")
	if want.timedOut {
		t.Skip("go itself timed out")
	}
	want = normalizeCorpus(want, goDir, base)
	passthrough := normalizeCorpus(run(t, timeout, goDir, gotyBin, sub, base+".go"), goDir, base)
	translated := normalizeCorpus(run(t, timeout, gotyDir, gotyBin, sub, gotyName), gotyDir, base)

	passDiff := diff(passthrough, want)
	transDiff := diff(translated, want)
	if passthrough.timedOut {
		passDiff = "goty timed out\n" + passDiff
	}
	if translated.timedOut {
		transDiff = "goty timed out\n" + transDiff
	}

	reason, isKnown := known[c.rel]
	if isKnown && strings.HasPrefix(reason, "flaky:") {
		if passDiff != "" || transDiff != "" {
			t.Skipf("known flaky program (%s)", reason)
		}
		return
	}
	if passDiff != "" {
		t.Errorf("goty %s %s.go differs from go %s:\n%s", sub, base, sub, passDiff)
	}
	if isKnown {
		if transDiff == "" {
			t.Errorf("known_differences.txt lists this program (%s), but goty now matches go: remove the entry", reason)
			return
		}
		t.Skipf("known difference: %s", reason)
	}
	if transDiff != "" {
		t.Errorf("goty %s %s.gty differs from go %s %s.go:\n%s", sub, base, sub, base, transDiff)
	}
}

var (
	hexRE     = regexp.MustCompile(`0x[0-9a-f]+`)
	goBuildRE = regexp.MustCompile(`go-build[0-9]+`)
	// logTimeRE matches the timestamp the log package prints by default.
	logTimeRE = regexp.MustCompile(`\b\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}(\.\d+)?\b`)
	// tmpEntryRE matches a randomly named entry directly under the system
	// temporary directory, such as the one os.MkdirTemp("", "") creates.
	tmpEntryRE = regexp.MustCompile(regexp.QuoteMeta(os.TempDir()) + `/[^/\s"'\]]+`)
)

// normalizeCorpus removes the differences between two runs that have nothing
// to do with goty: the test directory, the .gty file name, addresses in
// panic traces, log timestamps and randomly named temporary directories.
// $DIR is substituted first, so the test directory never reaches tmpEntryRE.
func normalizeCorpus(r result, dir, base string) result {
	fix := func(s string) string {
		if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
			s = strings.ReplaceAll(s, real, "$DIR")
		}
		s = strings.ReplaceAll(s, dir, "$DIR")
		s = strings.ReplaceAll(s, base+".gty", base+".go")
		s = hexRE.ReplaceAllString(s, "0x?")
		s = goBuildRE.ReplaceAllString(s, "go-build?")
		s = logTimeRE.ReplaceAllString(s, "TIME")
		return tmpEntryRE.ReplaceAllString(s, "$$TMP/?")
	}
	r.stdout = fix(r.stdout)
	r.stderr = fix(r.stderr)
	return r
}

// loadKnownDifferences reads testdata/known_differences.txt: one entry per
// line, "KEY REASON", where KEY is a corpus path such as fixedbugs/issue1.go
// or std:IMPORTPATH for a standard library package. A reason starting with
// "flaky:" marks output that varies between runs even with go alone.
func loadKnownDifferences(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "known_differences.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	known := make(map[string]string)
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, reason, _ := strings.Cut(line, " ")
		if reason = strings.TrimSpace(reason); reason == "" {
			t.Fatalf("known_differences.txt:%d: entry %q has no reason", n, key)
		}
		if _, dup := known[key]; dup {
			t.Fatalf("known_differences.txt:%d: duplicate entry %q", n, key)
		}
		known[key] = reason
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return known
}

func TestCorpusDirective(t *testing.T) {
	tests := map[string]string{
		"// run\n\npackage main\n":                    "run",
		"// runoutput\npackage main\n":                "runoutput",
		"// errorcheck\n":                             "errorcheck",
		"//go:build linux\n\n// compile\npackage p\n": "compile",
		"// +build linux\n\n// build\npackage p\n":    "build",
		"// run -gcflags=-l\npackage main\n":          "",
		"// rundir\n":                                 "",
		"// skip\n":                                   "",
		"package main\n// run\n":                      "",
		"// run   \r\n":                               "run",
		"":                                            "",
	}
	for src, want := range tests {
		if got := corpusDirective([]byte(src)); got != want {
			t.Errorf("corpusDirective(%q) = %q, want %q", src, got, want)
		}
	}
}

func TestSample(t *testing.T) {
	items := make([]int, 100)
	for i := range items {
		items[i] = i
	}
	got := sample(items, 10)
	want := []int{0, 10, 20, 30, 40, 50, 60, 70, 80, 90}
	if len(got) != len(want) {
		t.Fatalf("sample = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sample = %v, want %v", got, want)
		}
	}
	if got := sample(items[:5], 10); len(got) != 5 {
		t.Errorf("sample of 5 items with n=10 returned %d items, want 5", len(got))
	}
}

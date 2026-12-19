package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/lsp"
)

// A testID names a test, or a subtest, of a package.
type testID struct {
	pkg, test string
}

func (id testID) String() string {
	return strings.TrimPrefix(id.pkg, goplsModule+"/") + " " + id.test
}

// results holds the outcome of each test of a go test run: "pass", "fail"
// or "skip". A test that started and never ended counts as failed.
type results map[testID]string

// readResults reads the results in the output of go test -json. A package
// that does not build is an error: the suite would compare nothing.
func readResults(path string) (results, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseResults(f)
}

func parseResults(r io.Reader) (results, error) {
	res := results{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 || line[0] != '{' {
			continue // go test's own messages, such as build errors
		}
		var e struct {
			Action, Package, Test, Output string
		}
		if err := json.Unmarshal(line, &e); err != nil {
			return nil, fmt.Errorf("go test -json output: %v", err)
		}
		if e.Test == "" {
			if e.Action == "output" && (strings.Contains(e.Output, "[build failed]") || strings.Contains(e.Output, "[setup failed]")) {
				return nil, fmt.Errorf("%s: %s", e.Package, strings.TrimSpace(e.Output))
			}
			continue
		}
		id := testID{e.Package, e.Test}
		switch e.Action {
		case "run":
			if _, ok := res[id]; !ok {
				res[id] = "fail"
			}
		case "pass", "fail", "skip":
			res[id] = e.Action
		}
	}
	return res, sc.Err()
}

// A knownDiff is an entry of known.txt: tests that may fail with goty-lsp
// while they pass with gopls, and why.
type knownDiff struct {
	pkg, pattern, reason string
	line                 int
	used                 bool
}

// matches reports whether the entry covers id: its pattern is the test's
// name, or ends in "..." and is a prefix of it.
func (k *knownDiff) matches(id testID) bool {
	if strings.TrimPrefix(id.pkg, goplsModule+"/") != k.pkg {
		return false
	}
	if prefix, ok := strings.CutSuffix(k.pattern, "..."); ok {
		return strings.HasPrefix(id.test, prefix)
	}
	return id.test == k.pattern
}

// readKnown reads a known differences file. Each line is
//
//	package test-pattern # reason
//
// with the package relative to the gopls module. Empty lines and lines
// starting with # are comments.
func readKnown(path string) ([]*knownDiff, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseKnown(path, string(data))
}

func parseKnown(name, data string) ([]*knownDiff, error) {
	var known []*knownDiff
	for i, line := range strings.Split(data, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entry, reason, _ := strings.Cut(line, "#")
		fields := strings.Fields(entry)
		reason = strings.TrimSpace(reason)
		if len(fields) != 2 || reason == "" {
			return nil, fmt.Errorf("%s:%d: want \"package test-pattern # reason\"", name, i+1)
		}
		known = append(known, &knownDiff{pkg: fields[0], pattern: fields[1], reason: reason, line: i + 1})
	}
	return known, nil
}

// A comparison is the outcome of comparing goty-lsp's results with gopls's.
// It compares leaf tests: tests without subtests.
type comparison struct {
	compared   int // leaf tests that pass with gopls
	same       int // of those, the ones that pass with goty-lsp too
	notPassing int // leaf tests that fail or are skipped with gopls
	unexpected []testID
	flaky      []testID
	known      map[*knownDiff][]testID
	all        []*knownDiff
}

func compare(gopls, goty results, known []*knownDiff) *comparison {
	c := &comparison{known: map[*knownDiff][]testID{}, all: known}
	for _, id := range leaves(gopls) {
		if gopls[id] != "pass" {
			c.notPassing++
			continue
		}
		c.compared++
		if goty[id] == "pass" {
			c.same++
			continue
		}
		if k := matchKnown(known, id); k != nil {
			k.used = true
			c.known[k] = append(c.known[k], id)
			continue
		}
		c.unexpected = append(c.unexpected, id)
	}
	return c
}

func matchKnown(known []*knownDiff, id testID) *knownDiff {
	for _, k := range known {
		if k.matches(id) {
			return k
		}
	}
	return nil
}

// retry moves the unexpected differences that pass when run again to flaky.
func (c *comparison) retry(again results) {
	var still []testID
	for _, id := range c.unexpected {
		if again[id] == "pass" {
			c.flaky = append(c.flaky, id)
		} else {
			still = append(still, id)
		}
	}
	c.unexpected = still
}

// leaves returns the tests of r that have no subtests in r, sorted.
func leaves(r results) []testID {
	parents := map[testID]bool{}
	for id := range r {
		for i := len(id.test) - 1; i > 0; i-- {
			if id.test[i] == '/' {
				parents[testID{id.pkg, id.test[:i]}] = true
			}
		}
	}
	var out []testID
	for id := range r {
		if !parents[id] {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b testID) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// rerunPattern returns a go test -run pattern that runs at least the tests
// ids of one package. go test matches each element of a test's name,
// split at slashes, with the element of the pattern at the same level.
func rerunPattern(ids []testID) string {
	depth := -1
	for _, id := range ids {
		if n := strings.Count(id.test, "/") + 1; depth < 0 || n < depth {
			depth = n
		}
	}
	levels := make([][]string, depth)
	for _, id := range ids {
		for i, name := range strings.Split(id.test, "/")[:depth] {
			levels[i] = appendNew(levels[i], name)
		}
	}
	var pattern []string
	for _, names := range levels {
		var quoted []string
		for _, n := range names {
			quoted = append(quoted, regexp.QuoteMeta(n))
		}
		pattern = append(pattern, "^("+strings.Join(quoted, "|")+")$")
	}
	return strings.Join(pattern, "/")
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// report describes the comparison in Markdown.
func (c *comparison) report() string {
	var b strings.Builder
	knownCount := 0
	for _, ids := range c.known {
		knownCount += len(ids)
	}
	fmt.Fprintf(&b, "## Parity of goty-lsp with gopls %s\n\n", lsp.GoplsVersion)
	fmt.Fprintf(&b, "| Tests (without subtests) | |\n|---|---:|\n")
	fmt.Fprintf(&b, "| Pass with gopls: compared | %d |\n", c.compared)
	fmt.Fprintf(&b, "| Pass with goty-lsp too | %d |\n", c.same)
	fmt.Fprintf(&b, "| Known differences | %d |\n", knownCount)
	fmt.Fprintf(&b, "| Flaky: passed when run again | %d |\n", len(c.flaky))
	fmt.Fprintf(&b, "| **Unexpected differences** | **%d** |\n", len(c.unexpected))
	fmt.Fprintf(&b, "| Not compared: fail or skipped with gopls | %d |\n\n", c.notPassing)

	if len(c.unexpected) > 0 {
		fmt.Fprintf(&b, "### Unexpected differences\n\nThese pass with gopls and fail with goty-lsp. Fix them or add them to internal/parity/known.txt with the reason.\n\n")
		for _, id := range c.unexpected {
			fmt.Fprintf(&b, "- `%s`\n", id)
		}
		b.WriteString("\n")
	}
	if len(c.flaky) > 0 {
		fmt.Fprintf(&b, "### Flaky\n\nThese failed with goty-lsp and passed when run again.\n\n")
		for _, id := range c.flaky {
			fmt.Fprintf(&b, "- `%s`\n", id)
		}
		b.WriteString("\n")
	}
	if knownCount > 0 {
		fmt.Fprintf(&b, "### Known differences\n\n")
		for _, k := range c.all {
			if ids := c.known[k]; len(ids) > 0 {
				fmt.Fprintf(&b, "- `%s %s` (%d): %s\n", k.pkg, k.pattern, len(ids), k.reason)
			}
		}
		b.WriteString("\n")
	}
	var stale []*knownDiff
	for _, k := range c.all {
		if !k.used {
			stale = append(stale, k)
		}
	}
	if len(stale) > 0 {
		fmt.Fprintf(&b, "### Known differences that did not differ\n\nThey passed with goty-lsp, or did not pass with gopls, or did not run.\n\n")
		for _, k := range stale {
			fmt.Fprintf(&b, "- known.txt:%d `%s %s`\n", k.line, k.pkg, k.pattern)
		}
		b.WriteString("\n")
	}
	return b.String()
}

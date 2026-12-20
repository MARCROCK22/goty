// Package conformance checks that goty behaves exactly like go on real Go
// code: the Go compiler's own test corpus and standard library packages.
//
// The suites run differentially. Each program or package is built and run
// with go, then again with goty after renaming its .go files to .gty, and
// the results (exit code, stdout, stderr) must match. A file that has one of
// goty's keywords as a name stays a .go file: see testutil.UsesKeywords.
//
// How much runs is controlled by the GOTY_CONFORMANCE environment variable:
//
//	(unset) or "sample"  a fixed, evenly spread sample (about a minute)
//	"full"               everything (several minutes)
//	"off"                nothing
//
// The suites are skipped with -short.
package conformance

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/MARCROCK22/goty/internal/testutil"
)

var (
	gotyBin string
	gocache string // private build cache; see testutil.Workspace
)

func TestMain(m *testing.M) {
	ws, err := testutil.NewWorkspace("conformance")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	gotyBin, gocache = ws.Goty, ws.GOCACHE
	code := m.Run()
	if err := ws.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}

// mode returns the GOTY_CONFORMANCE setting, skipping t when the suites
// should not run.
func mode(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("conformance suites are skipped with -short")
	}
	switch m := os.Getenv("GOTY_CONFORMANCE"); m {
	case "", "sample":
		return "sample"
	case "full":
		return "full"
	case "off":
		t.Skip("GOTY_CONFORMANCE=off")
	default:
		t.Fatalf("GOTY_CONFORMANCE=%q: want sample, full or off", m)
	}
	return ""
}

// sample returns about n items spread evenly over items, always the same ones
// for the same input.
func sample[T any](items []T, n int) []T {
	if len(items) <= n {
		return items
	}
	out := make([]T, 0, n)
	step := float64(len(items)) / float64(n)
	for i := 0; i < n; i++ {
		out = append(out, items[int(float64(i)*step)])
	}
	return out
}

// result is the outcome of one command.
type result struct {
	exit     int
	stdout   string
	stderr   string
	timedOut bool
}

// env pins down settings that could make go and goty behave differently for
// reasons unrelated to goty, and points both at the private build cache.
func env() []string {
	return append(os.Environ(),
		"GOFLAGS=",
		"GOTOOLCHAIN=local",
		"GOWORK=off",
		"GOCACHE="+gocache,
	)
}

// run runs bin with args in dir.
func run(t *testing.T, timeout time.Duration, dir, bin string, args ...string) result {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	r := result{stdout: stdout.String(), stderr: stderr.String()}
	if ctx.Err() != nil {
		r.timedOut = true
		return r
	}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		r.exit = exitErr.ExitCode()
	default:
		t.Fatalf("running %s %s: %v", bin, strings.Join(args, " "), err)
	}
	return r
}

// diff describes how got differs from want, or returns "" if they match.
func diff(got, want result) string {
	var b strings.Builder
	if got.exit != want.exit {
		fmt.Fprintf(&b, "exit code: goty %d, go %d\n", got.exit, want.exit)
	}
	if got.stdout != want.stdout {
		fmt.Fprintf(&b, "stdout differs\n--- goty ---\n%s\n--- go ---\n%s\n", clip(got.stdout), clip(want.stdout))
	}
	if got.stderr != want.stderr {
		fmt.Fprintf(&b, "stderr differs\n--- goty ---\n%s\n--- go ---\n%s\n", clip(got.stderr), clip(want.stderr))
	}
	return b.String()
}

func clip(s string) string {
	const max = 2000
	if len(s) > max {
		return s[:max] + "\n[... output clipped ...]"
	}
	return s
}

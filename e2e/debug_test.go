package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// TestDebugIfExpr steps through if expressions with Delve. The steps have to be
// the lines that run, in the order in which they do: an if expression in a
// composite literal, for example, comes before the rest of it. It needs dlv in
// the PATH.
func TestDebugIfExpr(t *testing.T) {
	dlv, err := exec.LookPath("dlv")
	if err != nil {
		if os.Getenv("GOTY_REQUIRE_DLV") != "" {
			t.Fatal(err)
		}
		t.Skip(err)
	}
	const source = `package main

func pick(n int) int { return n * 2 }

func sum(ok bool, xs []int) int {
	total := if ok {
		pick(1)
	} else {
		pick(2)
	}
	total += pick(3) + if total > 2 { pick(4) } else { 5 }
	for i := 0; i < (if ok { len(xs) } else { 0 }); i++ {
		total += xs[i]
	}
	s := struct{ a, b int }{
		a: if ok { 1 } else { 2 },
		b: 3,
	}
	return if total > s.a+s.b {
		total
	} else {
		total + 1
	}
}

func main() {
	println(sum(true, []int{1, 2}), sum(false, nil))
}
`
	work := t.TempDir()
	writeFile(t, filepath.Join(work, "go.mod"), "module example.com/m\n\ngo 1.27\n")
	writeFile(t, filepath.Join(work, "main.goty"), source)
	writeFile(t, filepath.Join(work, "commands"), "break main.sum\ncontinue\n"+strings.Repeat("next\n", 14)+"continue\n"+strings.Repeat("next\n", 8)+"locals\nexit\n")
	build := exec.Command(gotyBin, "build", "-gcflags=all=-N -l", "-o", "app", ".")
	build.Dir = work
	build.Env = baseEnv()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("goty build: %v\n%s", err, out)
	}
	cmd := exec.Command(dlv, "exec", "./app", "--init", "commands", "--allow-non-terminal-interactive")
	cmd.Dir = work
	cmd.Env = append(baseEnv(), "XDG_CONFIG_HOME="+work)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("dlv: %v\n%s", err, out)
	}
	var lines []string
	for _, m := range regexp.MustCompile(`(?m)^> .*main\.sum\(\) \./main\.goty:(\d+)`).FindAllStringSubmatch(string(out), -1) {
		lines = append(lines, m[1])
	}
	want := strings.Fields("5 6 7 11 12 13 12 13 12 16 15 16 17 19 20 " + "5 6 9 11 12 16 15 16 17")
	if !slices.Equal(lines, want) {
		t.Errorf("lines %q, want %q\n%s", lines, want, out)
	}
	if !regexp.MustCompile(`(?m)^total = 18$`).Match(out) {
		t.Errorf("no total among the variables:\n%s", out)
	}
}

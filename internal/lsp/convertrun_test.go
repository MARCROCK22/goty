package lsp

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/testutil"
)

// TestConvertedRuns converts all the calls with a format of a program and of what a
// test calls, and runs them: they must write the same as before.
func TestConvertedRuns(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	t.Parallel()
	const program = `package main

import (
	"errors"
	"fmt"
	"log"
	"os"
)

var errNone = errors.New("none")

type celsius float64

func (c celsius) String() string { return fmt.Sprintf("%.1f°C", float64(c)) }

type user struct {
	Name string
	Tags []string
}

func find(name string) error { return fmt.Errorf("no user %s: {%q}", name, name) }

func catch(f func()) {
	defer func() { fmt.Println("caught", recover()) }()
	f()
}

func main() {
	t, u, name := celsius(21.55), &user{"Ana", []string{"a", "b"}}, "x\n"
	fmt.Printf("%v %s %5.1f|%-8s|%08b\n", t, t, float64(t), "left", 5)
	fmt.Printf("%v %+v %#v %T %t 100%%\n", *u, u, *u, u, true)
	fmt.Printf("%d, ", 1)
	fmt.Printf("%s", name)
	n, err := fmt.Printf("%c%U\n", 'é', 'é')
	fmt.Println(n, err, find(name))
	fmt.Printf("\t%x\n\n", "hex")
	fmt.Printf(` + "`raw {%s}\n`" + `, "\t")
	fmt.Fprintf(os.Stderr, "to stderr %v\n", []any{nil, 1, "a"})
	fmt.Fprintf(os.Stdout, "%v %d", nil, "not a number")
	fmt.Println(string(fmt.Appendf([]byte("append "), "%6.2f\n", 3.14159)))

	log.SetFlags(log.Lshortfile)
	log.Printf("%d without a line break", 1)
	log.Printf("%d with one\n", 1)
	log.Printf("%s", name)
	logger := log.New(os.Stdout, "[own] ", log.Lshortfile|log.Lmsgprefix)
	logger.Printf("%v", u.Tags)
	catch(func() { logger.Panicf("%d\n", 2) })
	catch(func() { log.Panicf("%q", name) })
	log.Fatalf("the end: %v", find("y"))
}
`
	const checks = `package checks

import "testing"

func Check(t *testing.T, tb testing.TB) {
	t.Helper()
	t.Logf("one line: %d", 1)
	t.Logf("with a line break: %d\n", 2)
	t.Logf("%d with two\n\n", 3)
	t.Logf("several\nlines %q\n", "x")
	tb.Errorf("got %v, want %v", 1.5, []int{2})
	t.Run("skips", func(t *testing.T) { t.Skipf("not %s", "now") })
	t.Run("fails", func(t *testing.T) { t.Fatalf("%v", nil) })
}
`
	dir := t.TempDir()
	write := func(files map[string]string) {
		t.Helper()
		for name, text := range files {
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(map[string]string{
		"go.mod":                "module m\n\ngo 1.27\n",
		"main.go":               program,
		"checks/checks.go":      checks,
		"checks/checks_test.go": "package checks\n\nimport \"testing\"\n\nfunc Test(t *testing.T) { Check(t, t) }\n",
	})
	ws, err := testutil.NewWorkspace("lsp")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	times := regexp.MustCompile(`\d+\.\d\ds|\d+\.\d\d\ds`)
	run := func(args ...string) string {
		cmd := exec.Command(ws.Goty, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOCACHE="+ws.GOCACHE, "XDG_CACHE_HOME="+ws.GOCACHE, "LocalAppData="+ws.GOCACHE, "GOFLAGS=", "GOWORK=off")
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err == nil {
			t.Errorf("goty %s: no error", strings.Join(args, " "))
		}
		text := string(out) + "stderr:\n" + stderr.String()
		return strings.ReplaceAll(times.ReplaceAllString(text, "0s"), ".gty:", ".go:")
	}
	runAll := func() string { return run("run", ".") + run("test", "-v", "./checks") }
	want := runAll()

	files, _, n, _ := convertPackages(t, dir, []string{"./..."})
	if want := strings.Count(program, `f("`) + strings.Count(program, "f(`") + strings.Count(program, `f([]byte`) + strings.Count(program, "f(os.Std") + strings.Count(checks, `f("`); n != want {
		t.Errorf("%d calls converted, want %d", n, want)
	}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if strings.Contains(string(files[path]), `f("`) || strings.Contains(string(files[path]), "fmt.Errorf") {
			t.Errorf("not converted:\n%s", files[path])
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(strings.TrimSuffix(path, ".go")+".gty", files[path], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := runAll(); got != want {
		t.Errorf("after the conversion:\n%s\nbefore:\n%s", got, want)
		for _, text := range files {
			t.Logf("%s", text)
		}
	}
}

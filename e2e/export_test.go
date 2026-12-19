package e2e

import (
	"archive/zip"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"goty/internal/testutil"
)

// run runs a command in dir and returns its output and its exit code.
func run(t *testing.T, dir string, env []string, name string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(baseEnv(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), exitCode(t, err)
}

// TestExportedModules checks that the modules of the other tests that have goty's
// syntax do the same for go, once goty has exported them, as for goty.
func TestExportedModules(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	archives, err := filepath.Glob(filepath.Join("testdata", "*.txtar"))
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`^(enum|hidden_types|if_expr|lambda|match|try)`)
	var exported atomic.Int32
	t.Cleanup(func() {
		if n := exported.Load(); n < 10 && !t.Failed() {
			t.Errorf("only %d modules", n)
		}
	})
	for _, archive := range archives {
		name := strings.TrimSuffix(filepath.Base(archive), ".txtar")
		data, err := os.ReadFile(archive)
		if err != nil {
			t.Fatal(err)
		}
		sc, err := parseScenario(data)
		if err != nil {
			t.Fatal(err)
		}
		if !named.MatchString(name) || !slices.ContainsFunc(sc.files, func(f txtarFile) bool { return f.name == "go.mod" }) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if len(sc.requires) > 0 && !testutil.CgoWorks() {
				t.Skip("cgo is not available")
			}
			work := t.TempDir()
			for _, f := range sc.files {
				path := filepath.Join(work, filepath.FromSlash(f.name))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, path, string(f.data))
			}
			var env []string
			for _, kv := range sc.env {
				env = append(env, strings.ReplaceAll(kv, "$WORK", work))
			}
			if _, code := run(t, work, env, gotyBin, "vet", "./..."); code != 0 {
				t.Skip("it has errors")
			}
			if out, code := run(t, work, env, gotyBin, "export", "./..."); code != 0 {
				t.Fatalf("goty export: exit code %d\n%s", code, out)
			}
			exported.Add(1)
			if out, code := run(t, work, env, gotyBin, "export", "-check", "./..."); out != "" || code != 0 {
				t.Errorf("goty export -check: exit code %d\n%s", code, out)
			}
			if out, code := run(t, work, env, "go", "vet", "./..."); code != 0 {
				t.Errorf("go vet: exit code %d\n%s", code, out)
			}
			want, wantCode := run(t, work, env, gotyBin, "test", "./...")
			if got, code := run(t, work, env, "go", "test", "./..."); code != wantCode {
				t.Errorf("go test: exit code %d\n%s\nand goty test: exit code %d\n%s", code, got, wantCode, want)
			}
		})
	}
}

// library is a module with an enum of each kind.
var library = map[string]string{
	"go.mod": "module example.com/shapes\n\ngo 1.21\n",
	"shapes.gty": `// Package shapes has shapes.
package shapes

import "math"

// A Shape is a shape.
enum Shape {
	// Circle is round.
	Circle(r float64)
	Rect(w, h float64)
	Empty
}

// Level says how much.
enum Level { Low, High }

// An Option has a value or not.
enum Option[T any] { Some(value T), None }

// Area returns the area of s.
func Area(s Shape) float64 {
	return match s {
		Circle(r) => math.Pi * r * r
		Rect(w, h) => w * h
		Empty => 0
	}
}

// Biggest returns the shape with more area.
func Biggest(list []Shape) Option[Shape] {
	best := Option[Shape].None
	for _, s := range list {
		best = match best {
			Some(b) if Area(b) >= Area(s) => best
			_ => Option.Some(s)
		}
	}
	return best
}

// How says how big s is.
func How(s Shape) Level { return if Area(s) > 10 { Level.High } else { Level.Low } }
`,
}

// publish writes a version of the module in dir, which has no directories, to a
// module proxy in a directory.
func publish(t *testing.T, proxy, dir, module, version string) {
	t.Helper()
	at := filepath.Join(proxy, filepath.FromSlash(module), "@v")
	if err := os.MkdirAll(at, 0o755); err != nil {
		t.Fatal(err)
	}
	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(at, "list"), version+"\n")
	writeFile(t, filepath.Join(at, version+".info"), `{"Version": "`+version+`"}`)
	writeFile(t, filepath.Join(at, version+".mod"), string(mod))
	file, err := os.Create(filepath.Join(at, version+".zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	w := zip.NewWriter(file)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		text, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		f, err := w.Create(module + "@" + version + "/" + e.Name())
		if err == nil {
			_, err = f.Write(text)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestPublishedLibrary exports a library written in goty, publishes it and uses
// it from a module of go.
func TestPublishedLibrary(t *testing.T) {
	lib := t.TempDir()
	for name, text := range library {
		writeFile(t, filepath.Join(lib, name), text)
	}
	if out, code := run(t, lib, nil, gotyBin, "export", "./..."); out != "shapes.go\n" || code != 0 {
		t.Fatalf("goty export: exit code %d\n%s", code, out)
	}
	proxy := t.TempDir()
	publish(t, proxy, lib, "example.com/shapes", "v1.0.0")
	env := []string{
		"GOPROXY=file://" + path.Join("/", filepath.ToSlash(proxy)), "GONOSUMDB=*", "GONOSUMCHECK=1", "GOFLAGS=-modcacherw", "GOMODCACHE=" + t.TempDir(),
	}

	user := t.TempDir()
	writeFile(t, filepath.Join(user, "go.mod"), "module example.com/user\n\ngo 1.21\n\nrequire example.com/shapes v1.0.0\n")
	writeFile(t, filepath.Join(user, "main.go"), `package main

import (
	"fmt"

	"example.com/shapes"
)

func main() {
	list := []shapes.Shape{shapes.ShapeEmpty{}, shapes.ShapeRect{W: 2, H: 3}, shapes.ShapeCircle{R: 1}}
	switch s := shapes.Biggest(list).(type) {
	case shapes.OptionSome[shapes.Shape]:
		fmt.Println(s.Value, shapes.How(s.Value) == shapes.LevelHigh, shapes.LevelLow)
	case shapes.OptionNone[shapes.Shape]:
		fmt.Println("none")
	}
}
`)
	if out, code := run(t, user, env, "go", "mod", "tidy"); code != 0 {
		t.Fatalf("go mod tidy: exit code %d\n%s", code, out)
	}
	for _, args := range [][]string{{"vet", "."}, {"run", "."}} {
		out, code := run(t, user, env, "go", args...)
		if want := map[string]string{"run": "{2 3} false Low\n"}[args[0]]; out != want || code != 0 {
			t.Errorf("go %s: exit code %d\n%s", args[0], code, out)
		}
	}
}

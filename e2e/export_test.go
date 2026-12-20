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

	"github.com/MARCROCK22/goty/internal/testutil"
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
// syntax do the same for go, once goty has exported them, as for goty, and their
// copies too.
func TestExportedModules(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	archives, err := filepath.Glob(filepath.Join("testdata", "*.txtar"))
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`^(default|enum|hidden_types|if_expr|lambda|match|names|nil|string|try)`)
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
			copied := filepath.Join(t.TempDir(), "copy")
			if out, code := run(t, work, env, gotyBin, "export", "-o", copied); code != 0 {
				t.Errorf("goty export -o: exit code %d\n%s", code, out)
			}
			if out, code := run(t, work, env, gotyBin, "export", "./..."); code != 0 {
				t.Fatalf("goty export: exit code %d\n%s", code, out)
			}
			exported.Add(1)
			if out, code := run(t, work, env, gotyBin, "export", "-check", "./..."); out != "" || code != 0 {
				t.Errorf("goty export -check: exit code %d\n%s", code, out)
			}
			want, wantCode := run(t, work, env, gotyBin, "test", "./...")
			for _, dir := range []string{work, copied} {
				if out, code := run(t, dir, env, "go", "vet", "./..."); code != 0 {
					t.Errorf("go vet in %s: exit code %d\n%s", dir, code, out)
				}
				if got, code := run(t, dir, env, "go", "test", "./..."); code != wantCode {
					t.Errorf("go test in %s: exit code %d\n%s\nand goty test: exit code %d\n%s", dir, code, got, wantCode, want)
				}
			}
		})
	}
}

// library is a module with an enum of each kind, and with default values of
// parameters.
var library = map[string]string{
	"go.mod": "module example.com/shapes\n\ngo 1.21\n",
	"shapes.gty": `// Package shapes has shapes.
package shapes

import (
	"math"
	"strings"
)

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
		Shape.Circle(r) => math.Pi * r * r
		Shape.Rect(w, h) => w * h
		Shape.Empty => 0
	}
}

// Biggest returns the shape with more area.
func Biggest(list []Shape) Option[Shape] {
	best := Option[Shape].None
	for _, s := range list {
		best = match best {
			Option.Some(b) if Area(b) >= Area(s) => best
			_ => Option.Some(s)
		}
	}
	return best
}

// How says how big s is.
func How(s Shape) Level { return if Area(s) > 10 { Level.High } else { Level.Low } }

const mark = ">"

// Quote returns text between two marks.
func Quote(text string, open string = "<", end string = mark) string { return open + text + end }

// A Writer writes lines.
type Writer struct{ Indent string }

// Line returns text, indented some times.
func (w *Writer) Line(text string, level Level = Level.High, times int = int(Level.High) * 2) string {
	return strings.Repeat(w.Indent, times) + text
}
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

// published exports the library, publishes it and returns its directory and the
// environment to use it from other modules.
func published(t *testing.T) (dir string, env []string) {
	t.Helper()
	dir = t.TempDir()
	for name, text := range library {
		writeFile(t, filepath.Join(dir, name), text)
	}
	if out, code := run(t, dir, nil, gotyBin, "export", "./..."); out != "shapes.go\n" || code != 0 {
		t.Fatalf("goty export: exit code %d\n%s", code, out)
	}
	proxy := t.TempDir()
	publish(t, proxy, dir, "example.com/shapes", "v1.0.0")
	return dir, []string{
		"GOPROXY=file://" + path.Join("/", filepath.ToSlash(proxy)), "GONOSUMDB=*", "GOFLAGS=-modcacherw", "GOMODCACHE=" + t.TempDir(),
	}
}

// TestPublishedLibrary uses a library written in goty from a module of go.
func TestPublishedLibrary(t *testing.T) {
	_, env := published(t)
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

// consumer is a module of goty that uses the enums and the default values of the
// library.
var consumer = map[string]string{
	"go.mod": "module example.com/user\n\ngo 1.21\n\nrequire example.com/shapes v1.0.0\n",
	"main.gty": `package main

import (
	"fmt"

	"example.com/shapes"
	"example.com/user/names"
)

func main() {
	list := []shapes.Shape{shapes.Shape.Empty, shapes.Shape.Rect(2, 3), circle()}
	fmt.Println(match shapes.Biggest(list) {
		shapes.Option.Some(s) => describe(s)
		shapes.Option.None => "none"
	}, high(), names.Small, quoted(), line())
}

func describe(s shapes.Shape) string {
	return match s {
		shapes.Shape.Circle(r) => fmt.Sprint("circle ", r)
		shapes.Shape.Rect(w, h) if w == h => fmt.Sprint("square ", w)
		shapes.Shape.Rect(w, h) => fmt.Sprint("rectangle ", w, " ", h)
		shapes.Shape.Empty => "empty"
	}
}
`,
	// These have no syntax of goty: only the names say that they use enums.
	"high.gty": `package main

import s "example.com/shapes"

func high() s.Level { return s.Level.High }
`,
	"circle.gty": `package main

import "example.com/user/names"

func circle() names.Figure { return names.Figure.Circle(1) }
`,
	"lucky.gty": `package main

import "example.com/shapes"

func lucky() shapes.Option[int] { return shapes.Option.Some(7) }
`,
	"quoted.gty": `package main

import "example.com/shapes"

func quoted() string { return shapes.Quote("a") + shapes.Quote("b", "[") + shapes.Quote("c", "[", "]") }
`,
	// This one does not even import the package of the method.
	"line.gty": `package main

import "example.com/user/names"

func line() string { return names.Writer.Line("line") }
`,
	"names/names.go": `package names

import "example.com/shapes"

type Figure = shapes.Shape

var Writer = shapes.Writer{Indent: "."}
`,
	"names/small.gty": `package names

import "example.com/shapes"

const Small = shapes.Level.Low
`,
}

// TestLibraryInGoty uses a library written in goty from a module of goty, for each
// way in which go can find the library.
func TestLibraryInGoty(t *testing.T) {
	lib, env := published(t)
	const want = "rectangle 2 3 High Low <a>[b>[c] ..line\n"
	for _, test := range []struct {
		name    string
		prepare func(t *testing.T, dir string)
	}{
		{"module cache", func(t *testing.T, dir string) {
			tidy(t, dir, env)
			if out, code := run(t, dir, env, "go", "clean", "-modcache"); code != 0 {
				t.Fatalf("go clean -modcache: %s", out)
			}
		}},
		{"vendor", func(t *testing.T, dir string) {
			tidy(t, dir, env)
			if out, code := run(t, dir, env, gotyBin, "mod", "vendor"); code != 0 {
				t.Fatalf("goty mod vendor: %s", out)
			}
		}},
		{"replace", func(t *testing.T, dir string) {
			mod := consumer["go.mod"] + "\nreplace example.com/shapes => " + filepath.ToSlash(lib) + "\n"
			writeFile(t, filepath.Join(dir, "go.mod"), mod)
		}},
		{"workspace", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "go.work"), "go 1.21\n\nuse .\n\nreplace example.com/shapes => "+filepath.ToSlash(lib)+"\n")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, text := range consumer {
				path := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				writeFile(t, path, text)
			}
			test.prepare(t, dir)
			env := append(slices.Clip(env), "XDG_CACHE_HOME="+t.TempDir(), "LocalAppData="+t.TempDir())
			for _, args := range [][]string{{"run", "."}, {"run", "."}, {"vet", "./..."}, {"fmt", "./..."}, {"export", "./..."}, {"export", "-check", "./..."}} {
				out, code := run(t, dir, env, gotyBin, args...)
				if args[0] == "run" && !strings.HasSuffix(out, want) || code != 0 {
					t.Errorf("goty %s: exit code %d\n%s", strings.Join(args, " "), code, out)
				}
			}
			if text, err := os.ReadFile(filepath.Join(dir, "lucky.gty")); err != nil || !strings.Contains(string(text), "return shapes.Option[int].Some(7)") {
				t.Errorf("after goty fmt, lucky.gty is\n%s", text)
			}
			if t.Failed() {
				return
			}
			if out, code := run(t, dir, env, "go", "run", "."); out != want || code != 0 {
				t.Errorf("go run after goty export: exit code %d\n%s", code, out)
			}
		})
	}
}

// tidy runs goty mod tidy in dir.
func tidy(t *testing.T, dir string, env []string) {
	t.Helper()
	if out, code := run(t, dir, env, gotyBin, "mod", "tidy"); code != 0 {
		t.Fatalf("goty mod tidy: exit code %d\n%s", code, out)
	}
}

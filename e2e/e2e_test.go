// Package e2e runs the goty binary end to end against small projects.
//
// Each testdata/*.txtar file is one scenario: a txtar archive whose comment
// holds directives and whose files are written into a fresh directory.
//
// Directives (one per line in the archive comment; # starts a comment):
//
//	goty ARGS...     the goty command line to run (required, exactly once)
//	exit N           expected exit code (default 0)
//	cd DIR           run in DIR, relative to the scenario directory
//	env KEY=VALUE    extra environment variable (repeatable)
//	requires cgo     skip the scenario unless cgo works
//	exists PATH      PATH must exist after the command
//	absent GLOB      nothing may match GLOB after the command
//
// $WORK in arguments, env values and paths expands to the scenario directory,
// and $EXE to the extension of programs.
//
// Expected output lives in special archive files:
//
//	want/stdout, want/stderr     exact content
//	match/stdout, match/stderr   every non-empty line is a regexp that must
//	                             match some line of the output
//
// A stream with neither file must be empty. Before comparing, the scenario
// directory in the output is replaced by $WORK and, on Windows, the rest of the
// output is changed to what it would be elsewhere: see normalizeOutput. The errors
// of several packages can come in any order: see byPackage.
//
// Two more kinds of archive files are not written into the directory either:
//
//	stdin         the standard input, empty if absent
//	after/PATH    the content PATH must have after the command
package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MARCROCK22/goty/internal/testutil"
)

var (
	gotyBin string
	gocache string // private build cache; see testutil.Workspace
)

// exe is the extension of programs.
var exe = map[bool]string{true: ".exe"}[runtime.GOOS == "windows"]

func TestMain(m *testing.M) {
	ws, err := testutil.NewWorkspace("e2e")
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

type scenario struct {
	args     []string
	exit     int
	dir      string
	env      []string
	requires []string
	exists   []string
	absent   []string
	files    []txtarFile
	stdin    string
	want     map[string]string   // stream -> exact content
	match    map[string][]string // stream -> regexps
	after    map[string]string   // path -> exact content after the command
}

func parseScenario(data []byte) (*scenario, error) {
	comment, files := parseTxtar(data)
	sc := &scenario{want: map[string]string{}, match: map[string][]string{}, after: map[string]string{}}
	for _, line := range strings.Split(string(comment), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		directive, rest, _ := strings.Cut(line, " ")
		rest = strings.TrimSpace(rest)
		switch directive {
		case "goty":
			if sc.args != nil {
				return nil, errors.New("more than one goty line")
			}
			sc.args = strings.Fields(rest)
			if sc.args == nil {
				sc.args = []string{}
			}
		case "exit":
			n, err := strconv.Atoi(rest)
			if err != nil {
				return nil, fmt.Errorf("exit: %v", err)
			}
			sc.exit = n
		case "cd":
			sc.dir = rest
		case "env":
			if !strings.Contains(rest, "=") {
				return nil, fmt.Errorf("env %q: want KEY=VALUE", rest)
			}
			sc.env = append(sc.env, rest)
		case "requires":
			sc.requires = append(sc.requires, rest)
		case "exists":
			sc.exists = append(sc.exists, rest)
		case "absent":
			sc.absent = append(sc.absent, rest)
		default:
			return nil, fmt.Errorf("unknown directive %q", directive)
		}
	}
	if sc.args == nil {
		return nil, errors.New("missing goty line")
	}
	for _, f := range files {
		switch f.name {
		case "want/stdout", "want/stderr":
			sc.want[strings.TrimPrefix(f.name, "want/")] = string(f.data)
		case "match/stdout", "match/stderr":
			stream := strings.TrimPrefix(f.name, "match/")
			for _, re := range strings.Split(string(f.data), "\n") {
				if re = strings.TrimSpace(re); re != "" {
					sc.match[stream] = append(sc.match[stream], re)
				}
			}
		case "stdin":
			sc.stdin = string(f.data)
		default:
			if path, ok := strings.CutPrefix(f.name, "after/"); ok {
				sc.after[path] = string(f.data)
				continue
			}
			sc.files = append(sc.files, f)
		}
	}
	return sc, nil
}

func TestScenarios(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("testdata", "*.txtar"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no testdata/*.txtar scenarios found")
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".txtar")
		run := func(name string, change func(data []byte) []byte) {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				sc, err := parseScenario(change(data))
				if err != nil {
					t.Fatalf("%s: %v", path, err)
				}
				runScenario(t, sc)
			})
		}
		run(name, func(data []byte) []byte { return data })
		// Again with the other extension of the files of goty. Once is enough: it has
		// nothing to do with the platform.
		if runtime.GOOS == "linux" && !strings.HasPrefix(name, "help_") && !strings.HasPrefix(name, "conflict_goty") {
			run(name+".goty", func(data []byte) []byte { return gtyName.ReplaceAll(data, []byte("$1.goty")) })
		}
	}
}

// gtyName matches the end of the names of files, and not what the messages say of
// "a .gty file".
var gtyName = regexp.MustCompile(`([\w*]\\?)\.gty\b`)

func runScenario(t *testing.T, sc *scenario) {
	for _, req := range sc.requires {
		switch req {
		case "cgo":
			if !testutil.CgoWorks() {
				t.Skip("cgo is not available")
			}
		default:
			t.Fatalf("unknown requirement %q", req)
		}
	}

	work := t.TempDir()
	expand := strings.NewReplacer("$WORK", work, "$EXE", exe).Replace
	for _, f := range sc.files {
		path := filepath.Join(work, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, f.data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	args := make([]string, len(sc.args))
	for i, a := range sc.args {
		args[i] = expand(a)
	}
	env := baseEnv()
	for _, e := range sc.env {
		env = append(env, expand(e))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, gotyBin, args...)
	cmd.Dir = filepath.Join(work, filepath.FromSlash(sc.dir))
	cmd.Env = env
	cmd.Stdin = strings.NewReader(sc.stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	exit := exitCode(t, cmd.Run())

	outputs := map[string]string{
		"stdout": normalizeOutput(stdout.String(), work),
		"stderr": normalizeOutput(stderr.String(), work),
	}
	failed := false
	if exit != sc.exit {
		t.Errorf("exit code %d, want %d", exit, sc.exit)
		failed = true
	}
	for _, stream := range []string{"stdout", "stderr"} {
		got := outputs[stream]
		if want, ok := sc.want[stream]; ok {
			if byPackage(got) != byPackage(want) {
				t.Errorf("%s:\n--- got ---\n%s--- want ---\n%s", stream, got, want)
				failed = true
			}
			continue
		}
		if res, ok := sc.match[stream]; ok {
			for _, re := range res {
				if !regexp.MustCompile("(?m)" + re).MatchString(got) {
					t.Errorf("%s does not match %q", stream, re)
					failed = true
				}
			}
			continue
		}
		if got != "" {
			t.Errorf("%s should be empty, got:\n%s", stream, got)
			failed = true
		}
	}
	for p, want := range sc.after {
		got, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(p)))
		if err != nil || normalize(string(got), work) != want {
			t.Errorf("%s after the command (%v):\n--- got ---\n%s--- want ---\n%s", p, err, got, want)
			failed = true
		}
	}
	for _, p := range sc.exists {
		if _, err := os.Stat(filepath.Join(work, filepath.FromSlash(expand(p)))); err != nil {
			t.Errorf("exists %s: %v", p, err)
			failed = true
		}
	}
	for _, g := range sc.absent {
		matches, err := filepath.Glob(filepath.Join(work, filepath.FromSlash(expand(g))))
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) > 0 {
			t.Errorf("absent %s: found %q", g, matches)
			failed = true
		}
	}
	if failed {
		t.Logf("command: goty %s\n--- stdout ---\n%s--- stderr ---\n%s", strings.Join(args, " "), outputs["stdout"], outputs["stderr"])
	}
}

// baseEnv is the environment for goty: the test's own environment with the
// settings that could change go's behaviour pinned down and private caches.
func baseEnv() []string {
	return append(os.Environ(),
		"GOFLAGS=",
		"GOTOOLCHAIN=local",
		"GOWORK=",
		"GOCACHE="+gocache,
		"XDG_CACHE_HOME="+gocache, // for goty's own cache
		"LocalAppData="+gocache,   // the same on Windows
	)
}

func exitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	t.Fatalf("running goty: %v", err)
	return -1
}

// normalize replaces the scenario directory with $WORK, including the form
// with symbolic links resolved (on macOS, /var is a link to /private/var).
func normalize(s, work string) string {
	if real, err := filepath.EvalSymlinks(work); err == nil && real != work {
		s = strings.ReplaceAll(s, real, "$WORK")
	}
	s = strings.ReplaceAll(s, work, "$WORK")
	return strings.ReplaceAll(s, filepath.ToSlash(work), "$WORK") // in stack traces on Windows
}

var windowsPath = regexp.MustCompile(`[\w$.-]+(\\{1,2}[\w.-]+)+\.\w+\b`)

// normalizeOutput is normalize for what a command prints: on Windows it also
// writes paths to files with slashes, and vet for vet.exe.
func normalizeOutput(s, work string) string {
	s = normalize(s, work)
	if runtime.GOOS != "windows" {
		return s
	}
	s = windowsPath.ReplaceAllStringFunc(s, func(path string) string {
		return strings.ReplaceAll(strings.ReplaceAll(path, `\\`, `/`), `\`, `/`)
	})
	return strings.ReplaceAll(s, "vet.exe: ", "vet: ")
}

// byPackage sorts what go says of each package in out, which begins with "# " and
// its path: go compiles those that do not import each other at the same time, and
// writes first the one that ends first.
func byPackage(out string) string {
	var head string    // what is before the first package
	var parts []string // one for each package
	inHeader := false  // go vet has two lines for it: "# p" and "# [p]"
	for line := range strings.Lines(out) {
		isHeader := strings.HasPrefix(line, "# ")
		switch {
		case isHeader && !inHeader:
			parts = append(parts, line)
		case len(parts) == 0:
			head += line
		default:
			parts[len(parts)-1] += line
		}
		inHeader = isHeader
	}
	slices.Sort(parts)
	return head + strings.Join(parts, "")
}

func TestByPackage(t *testing.T) {
	for _, test := range []struct{ out, want string }{
		{"", ""},
		{"b\na\n", "b\na\n"},
		{"# m/a\n2\n1\n# m/b\n\t3\n", "# m/a\n2\n1\n# m/b\n\t3\n"},
		{"go: x\n# m/b\n\t3\n# m/a\n2\n1\n", "go: x\n# m/a\n2\n1\n# m/b\n\t3\n"},
		{"# m/b\n# [m/b]\n3\n# m/a\n# [m/a]\n1\n", "# m/a\n# [m/a]\n1\n# m/b\n# [m/b]\n3\n"},
	} {
		if got := byPackage(test.out); got != test.want {
			t.Errorf("byPackage(%q) = %q, want %q", test.out, got, test.want)
		}
	}
}

// TestBuildThenRunBinary checks that a binary built by goty runs and that its
// panics point at the .gty source.
func TestBuildThenRunBinary(t *testing.T) {
	work := t.TempDir()
	writeFile(t, filepath.Join(work, "go.mod"), "module example.com/app\n\ngo 1.21\n")
	writeFile(t, filepath.Join(work, "main.gty"), "package main\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tif len(os.Args) > 1 {\n\t\tpanic(\"asked to panic\")\n\t}\n\tfmt.Println(\"built by goty\")\n}\n")
	app := filepath.Join(work, "app"+exe)

	cmd := exec.Command(gotyBin, "build", "-o", app, ".")
	cmd.Dir = work
	cmd.Env = baseEnv()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("goty build: %v\n%s", err, out)
	}

	out, err := exec.Command(app).CombinedOutput()
	if err != nil || string(out) != "built by goty\n" {
		t.Errorf("running the binary: err=%v, output %q, want %q", err, out, "built by goty\n")
	}

	out, err = exec.Command(app, "panic").CombinedOutput()
	if err == nil {
		t.Fatal("binary did not panic")
	}
	want := filepath.ToSlash(filepath.Join(work, "main.gty")) + ":10"
	if !strings.Contains(string(out), want) {
		t.Errorf("panic trace does not mention %s:\n%s", want, out)
	}
}

// TestGotyNamedGo checks goty installed on PATH as go, as the VS Code
// extension sets it up for Delve: a go build that finds goty as go builds
// the .gty files with the real go.
func TestGotyNamedGo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a symbolic link")
	}
	work := t.TempDir()
	writeFile(t, filepath.Join(work, "go.mod"), "module example.com/app\n\ngo 1.21\n")
	writeFile(t, filepath.Join(work, "main.go"), "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(add(1, 2)) }\n")
	writeFile(t, filepath.Join(work, "add.gty"), "package main\n\nfunc add(a, b int) int { return a + b }\n")
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gotyBin, filepath.Join(bin, "go")); err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(work, "app")

	// The timeout stops goty if it runs itself as go, forever.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "go"), "build", "-o", app, ".")
	cmd.Dir = work
	cmd.Env = append(baseEnv(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build through goty: %v\n%s", err, out)
	}
	out, err = exec.Command(app).CombinedOutput()
	if err != nil || string(out) != "3\n" {
		t.Errorf("running the binary: err=%v, output %q, want %q", err, out, "3\n")
	}
}

// TestDogfood builds and vets goty's own module with goty.
func TestDogfood(t *testing.T) {
	root, err := testutil.ModuleRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"build", "./..."}, {"vet", "./..."}} {
		cmd := exec.Command(gotyBin, args...)
		cmd.Dir = root
		cmd.Env = baseEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("goty %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

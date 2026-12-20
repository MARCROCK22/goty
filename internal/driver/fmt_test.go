package driver

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/gofmt"
)

func TestParseFmt(t *testing.T) {
	for _, tt := range []struct {
		args, goflags string
		want          fmtFlags
		names         []string
		err           string
	}{
		{args: "", want: fmtFlags{}},
		{args: "./... x.gty", names: []string{"./...", "x.gty"}},
		{args: "-n a -x", want: fmtFlags{n: true}, names: []string{"a", "-x"}},
		{args: "-x -mod=mod -modfile x.mod -modcacherw -overlay o.json .",
			want:  fmtFlags{x: true, overlay: "o.json", list: []string{"-mod=mod", "-modfile=x.mod", "-modcacherw"}},
			names: []string{"."}},
		{args: "-C sub -l", want: fmtFlags{chdir: "sub", options: gofmt.Options{List: true}, extended: true}},
		{args: "-w -d -e -s -r a->b .",
			want:  fmtFlags{options: gofmt.Options{Write: true, Diff: true, AllErrors: true, Simplify: true, Rewrite: "a->b"}, extended: true},
			names: []string{"."}},
		{args: ".", goflags: "-x -v -tags=a -overlay=o.json -mod=mod", want: fmtFlags{x: true, overlay: "o.json"}, names: []string{"."}},
		{args: "-overlay=mine.json", goflags: "-overlay=o.json", want: fmtFlags{overlay: "mine.json"}},
		{args: "-l -C sub", err: "-C flag must be first"},
		{args: "-v", err: "flag provided but not defined: -v"},
		{args: "-h", err: "help requested"},
	} {
		f, names, err := parseFmt(strings.Fields(tt.args), strings.Fields(tt.goflags))
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("parseFmt(%q): %v, want an error with %q", tt.args, err, tt.err)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseFmt(%q): %v", tt.args, err)
			continue
		}
		if f.n != tt.want.n || f.x != tt.want.x || f.chdir != tt.want.chdir || f.overlay != tt.want.overlay ||
			!slices.Equal(f.list, tt.want.list) || f.options != tt.want.options || f.extended != tt.want.extended {
			t.Errorf("parseFmt(%q) = %+v, want %+v", tt.args, *f, tt.want)
		}
		if !slices.Equal(names, tt.names) {
			t.Errorf("parseFmt(%q): names %q, want %q", tt.args, names, tt.names)
		}
	}
}

const (
	badFormat  = "package a\nvar  X = 1\n"
	goodFormat = "package a\n\nvar X = 1\n"
)

// runFmtIn runs goty fmt in dir.
func runFmtIn(t *testing.T, dir, stdin string, args ...string) (stdout, stderr string, code int, handled bool) {
	t.Helper()
	t.Chdir(dir)
	var out, errOut bytes.Buffer
	code, handled = runFmt(goBinary(t), args, nil, os.Environ(), strings.NewReader(stdin), &out, &errOut)
	return out.String(), errOut.String(), code, handled
}

func TestRunFmtStdin(t *testing.T) {
	dir := t.TempDir()
	if out, errOut, code, handled := runFmtIn(t, dir, badFormat, "-"); out != goodFormat || errOut != "" || code != 0 || !handled {
		t.Errorf("fmt -: %q, %q, %d, %v", out, errOut, code, handled)
	}
	if out, errOut, code, _ := runFmtIn(t, dir, "enum L { A, B }\nvar f = x => x", "-"); out != "enum L int { A, B }\n\nvar f = x => x" || errOut != "" || code != 0 {
		t.Errorf("fmt - without types: %q, %q, %d", out, errOut, code)
	}
	if out, errOut, code, _ := runFmtIn(t, dir, badFormat, "-l", "-"); out != "<standard input>\n" || errOut != "" || code != 0 {
		t.Errorf("fmt -l -: %q, %q, %d", out, errOut, code)
	}
	if _, errOut, code, _ := runFmtIn(t, dir, "package", "-"); !strings.Contains(errOut, "<standard input>:1:") || code != 1 {
		t.Errorf("fmt - with an error: %q, %d", errOut, code)
	}
}

// TestRunFmtChdirAndConstraints checks which files of a module goty fmt takes.
func TestRunFmtChdirAndConstraints(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"m/go.mod":             "module example.com/m\n",
		"m/a.gty":              badFormat,
		"m/b_plan9_arm.gty":    badFormat, // not built here
		"m/c.go":               goodFormat,
		"m/d_test.go":          badFormat,
		"m/testdata/x.gty":     badFormat, // not in ./...
		"m/sub/only_plan9.go":  "//go:build plan9\n\n" + badFormat,
		"m/sub/e.gty":          "//go:build plan9\n\n" + badFormat,
		"m/_skipped/f.gty":     badFormat,
		"m/vendor/v/v.gty":     badFormat,
		"outside/not_in_m.gty": badFormat,
	})
	out, errOut, code, handled := runFmtIn(t, dir, "", "-C", "m", "./...", "./sub")
	want := strings.ReplaceAll("a.gty\nb_plan9_arm.gty\nd_test.go\nsub/e.gty\nsub/only_plan9.go\n", "/", string(filepath.Separator))
	if out != want || errOut != "" || code != 0 || !handled {
		t.Errorf("got:\n%s%s\ncode %d, handled %v; want:\n%s", out, errOut, code, handled, want)
	}
	for name, want := range map[string]string{
		"m/a.gty":          goodFormat,
		"m/d_test.go":      goodFormat,
		"m/testdata/x.gty": badFormat,
		"m/sub/e.gty":      "//go:build plan9\n\n" + goodFormat,
		"m/_skipped/f.gty": badFormat,
	} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, want)
		}
	}
}

func TestRunFmtLeavesGoFmt(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"go.mod": "module example.com/m\n", "a.go": badFormat})
	for _, args := range [][]string{nil, {"./..."}, {"a.go"}, {"-n", "."}} {
		if out, errOut, _, handled := runFmtIn(t, dir, "", args...); handled || out != "" || errOut != "" {
			t.Errorf("fmt %q without .gty files: handled %v, %q, %q", args, handled, out, errOut)
		}
	}
	// A flag of gofmt, which go fmt does not have.
	if out, errOut, code, handled := runFmtIn(t, dir, "", "-l", "."); out != "a.go\n" || errOut != "" || code != 0 || !handled {
		t.Errorf("fmt -l: %q, %q, %d, %v", out, errOut, code, handled)
	}
}

// TestRunFmtTypes checks for which files goty fmt knows the types.
func TestRunFmtTypes(t *testing.T) {
	const (
		lambda  = "package a\n\nvar F func(int) int = x => x\n"
		typed   = "package a\n\nvar F func(int) int = (x int) int => x\n"
		enum    = "package b\n\nenum Option[T any] { Some(value T); None }\n"
		variant = "package a\n\nimport \"example.com/b\"\n\nvar O = b.Option.Some(1)\n"
	)
	typedVariant := strings.Replace(variant, ".Some", "[int].Some", 1)
	dir := t.TempDir()
	tree := map[string]string{
		// A workspace with two modules, and a module out of it.
		"work/go.work":              "go 1.27\n\nuse (\n\t./a\n\t./b\n)\n",
		"work/a/go.mod":             "module example.com/a\n\ngo 1.27\n",
		"work/a/lambda.gty":         lambda,
		"work/a/variant.gty":        variant,
		"work/b/go.mod":             "module example.com/b\n\ngo 1.27\n",
		"work/b/enum.gty":           enum,
		"work/a/testdata/x.gty":     strings.Replace(lambda, "F", "G", 1),
		"work/a/testdata/_skip.gty": lambda,
		"out/go.mod":                "module example.com/out\n\ngo 1.27\n\nrequire example.com/missing v1.0.0\n",
		"out/lambda.gty":            lambda,
		"out/missing/missing.gty":   "package a\n\nimport \"example.com/missing\"\n\nvar F func(int) int = x => x\n\nvar G func(missing.T) = x => {}\n",
		"out/plan9/plan9.gty":       "//go:build plan9\n\n" + lambda,
		"out/both/both.go":          "package a\n",
		"out/both/both.gty":         strings.Replace(lambda, "var ", "var  ", 1),
		"none/lambda.gty":           lambda,
		"none/level.gty":            "package a\n\nenum Level { Low, High }\n\nvar l = match Level.Low { Level.Low => F, h => func(int) int { return int(h) } }\n",
		"out/plan9/level.gty":       "//go:build plan9\n\npackage a\n\nenum Level { Low, High }\n\nvar x int = \"\"\n",
	}
	writeTree(t, dir, tree)
	var files []string
	for name := range tree {
		if strings.HasSuffix(name, ".gty") {
			files = append(files, filepath.FromSlash(name))
		}
	}
	slices.Sort(files)
	if _, errOut, code, _ := runFmtIn(t, dir, "", append([]string{"-w"}, files...)...); errOut != "" || code != 0 {
		t.Errorf("%q, code %d", errOut, code)
	}
	for name, want := range map[string]string{
		"work/a/lambda.gty":         typed,
		"work/a/variant.gty":        typedVariant,
		"work/b/enum.gty":           enum,
		"work/a/testdata/x.gty":     strings.Replace(typed, "F", "G", 1),
		"work/a/testdata/_skip.gty": lambda,
		"out/lambda.gty":            typed,
		"out/missing/missing.gty":   strings.Replace(tree["out/missing/missing.gty"], "int = x", "int = (x int) int", 1),
		"out/plan9/plan9.gty":       tree["out/plan9/plan9.gty"],
		"out/both/both.gty":         lambda,
		"none/lambda.gty":           typed,
		"none/level.gty":            "package a\n\nenum Level int { Low, High }\n\nvar l func(int) int = match Level.Low { Level.Low => F, (h Level) => func(int) int { return int(h) } }\n",
		"out/plan9/level.gty":       strings.Replace(tree["out/plan9/level.gty"], "Level", "Level int", 1),
	} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v, want %q", name, got, err, want)
		}
	}
}

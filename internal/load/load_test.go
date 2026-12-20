package load

import (
	"fmt"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/testutil"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// A tree is a directory with .go files, some of which stand for .gty files: the
// tests use the same text for both.
type tree struct {
	t    *testing.T
	dir  string
	goty map[string]*transpile.Source // by .go name
	cfg  Config
}

func newTree(t *testing.T, files map[string]string) *tree {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr := &tree{t: t, dir: dir, goty: make(map[string]*transpile.Source)}
	tr.cfg = Config{
		Go:       "go",
		Dir:      tr.dir,
		Env:      append(os.Environ(), "GOWORK=off", "GOFLAGS=", "GOPROXY=off"),
		Overlay:  filepath.Join(tr.dir, "overlay.json"),
		Fset:     token.NewFileSet(),
		IsGoty:   func(path string) bool { return tr.goty[path] != nil },
		Source:   func(path string) *transpile.Source { return tr.goty[path] },
		ReadFile: os.ReadFile,
	}
	replace := []string{}
	for name, text := range files {
		path := filepath.Join(tr.dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		tr.write(name, text)
		if goName, ok := strings.CutSuffix(path, ".gty"); ok {
			replace = append(replace, fmt.Sprintf("%q: %q", goName+".go", path))
		}
	}
	if err := os.WriteFile(tr.cfg.Overlay, []byte(`{"Replace": {`+strings.Join(replace, ", ")+`}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return tr
}

// write gives a file another content.
func (tr *tree) write(name, text string) {
	tr.t.Helper()
	path := filepath.Join(tr.dir, filepath.FromSlash(name))
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		tr.t.Fatal(err)
	}
	if goName, ok := strings.CutSuffix(path, ".gty"); ok {
		tr.goty[goName+".go"] = transpile.Parse(tr.cfg.Fset, path, []byte(text))
	}
}

func (tr *tree) path(name string) string { return filepath.Join(tr.dir, filepath.FromSlash(name)) }

// load lists the packages that patterns name and loads what the files called
// names need.
func (tr *tree) load(patterns []string, tests bool, names ...string) *Packages {
	tr.t.Helper()
	ps, err := List(tr.cfg, patterns, tests)
	if err != nil {
		tr.t.Fatal(err)
	}
	var targets []*Package
	for _, name := range names {
		p := ps.Find(tr.path(name))
		if p == nil {
			tr.t.Fatalf("%s is in no package", name)
		}
		targets = append(targets, p)
	}
	if err := ps.Load(targets); err != nil {
		tr.t.Fatal(err)
	}
	return ps
}

// errors returns the errors in the package of a file.
func (tr *tree) errors(ps *Packages, name string) []string {
	var list []string
	for _, e := range ps.Check(ps.Find(tr.path(name))).Errors {
		list = append(list, filepath.ToSlash(strings.ReplaceAll(fmt.Sprintf("%s: %s", e.Pos, e.Msg), tr.dir+string(filepath.Separator), "")))
	}
	return list
}

// typeOf returns the type of a name at the top level of the package of a file.
func (tr *tree) typeOf(ps *Packages, file, name string) string {
	obj := ps.Check(ps.Find(tr.path(file))).Pkg.Scope().Lookup(name)
	if obj == nil {
		return ""
	}
	return obj.Type().String()
}

var module = map[string]string{
	"go.mod":  "module example.com/m\n\ngo 1.27\n\nrequire example.com/dep v1.0.0\n\nreplace example.com/dep => ./dep\n",
	"main.go": "package main\n\nimport \"example.com/m/b\"\n\nvar x = b.B\n\nfunc main() {}\n",
	"a/a.gty": `package a

import (
	"net/url"

	"example.com/dep"
)

var A = if dep.D > 0 { dep.D } else { 1 }

var U = if A > 0 { &url.URL{} } else { nil }

func hidden() { undefined() }
`,
	"a/a_test.go":        "package a\n\nvar T = A + 1\n",
	"a/x_test.gty":       "package a_test\n\nimport \"example.com/m/a\"\n\nvar X = if a.T > 1 { a.T } else { 2 }\n",
	"b/b.go":             "package b\n\nimport \"example.com/m/a\"\n\nvar B = a.U\n",
	"excluded/x.gty":     "//go:build ignore\n\npackage excluded\n",
	"dep/go.mod":         "module example.com/dep\n\ngo 1.20\n",
	"dep/dep.go":         "package dep\n\nvar D uint16\n",
	"loop/loop.go":       "package loop\n\nfunc F() {\n\tfor range 3 {\n\t}\n}\n",
	"broken/broken.gty":  "package broken\n\nvar a = if true { 1 } else { }\n",
	"broken/other.go":    "package broken\n\nvar b int = \"b\"\n",
	"missing/missing.go": "package missing\n\nimport \"example.com/none\"\n\nvar M = none.N\n",
	"missing/second.gty": "package missing\n\nvar S = if true { M } else { M }\n",
}

func TestCheck(t *testing.T) {
	tr := newTree(t, module)
	ps := tr.load([]string{"./..."}, true, "main.go", "a/a.go", "a/x_test.go", "broken/other.go", "missing/missing.go")

	// Types go through packages checked from source, of which the importers do
	// not get the errors in function bodies, and export data.
	if got := tr.typeOf(ps, "main.go", "x"); got != "*net/url.URL" {
		t.Errorf("type of x: %q", got)
	}
	if errs := tr.errors(ps, "main.go"); errs != nil {
		t.Errorf("errors in main: %q", errs)
	}
	if got := tr.typeOf(ps, "a/a.go", "A"); got != "uint16" {
		t.Errorf("type of A: %q", got)
	}
	if got, want := tr.errors(ps, "a/a.go"), []string{"a/a.gty:13:17: undefined: undefined"}; !slices.Equal(got, want) {
		t.Errorf("errors in a: %q, want %q", got, want)
	}

	// The package of a file is the one for a build, if it has one. Tests get the
	// other variant when they import it.
	if p := ps.Find(tr.path("a/a.go")); p.ID != "example.com/m/a" {
		t.Errorf("a.go is in %s", p.ID)
	}
	if got := tr.typeOf(ps, "a/x_test.go", "X"); got != "uint16" {
		t.Errorf("type of X: %q", got)
	}
	if p := ps.Find(tr.path("excluded/x.go")); p != nil {
		t.Errorf("excluded/x.go is in %s", p.ID)
	}

	if got, want := tr.errors(ps, "broken/other.go"), []string{
		"broken/broken.gty:3:30: syntax error: missing expression in {}",
		`broken/other.go:3:13: cannot use "b" (untyped string constant) as int value in variable declaration`,
	}; !slices.Equal(got, want) {
		t.Errorf("errors in broken: %q, want %q", got, want)
	}
	if got := tr.errors(ps, "missing/missing.go"); len(got) != 1 || !strings.HasPrefix(got[0], `missing/missing.go:3:8: could not import example.com/none`) {
		t.Errorf("errors in missing: %q", got)
	}

	want := []string{tr.dir, tr.path("a"), tr.path("b"), tr.path("dep")}
	if got, ok := ps.Inputs(ps.Find(tr.path("main.go"))); !ok || !slices.Equal(got, want) {
		t.Errorf("inputs of main: %q, %t, want %q", got, ok, want)
	}
	if got, ok := ps.Inputs(ps.Find(tr.path("missing/missing.go"))); ok {
		t.Errorf("inputs of missing: %q, but nobody knows where example.com/none is", got)
	}
}

func TestChanged(t *testing.T) {
	tr := newTree(t, module)
	ps := tr.load([]string{"./..."}, false, "main.go", "broken/other.go")
	tr.typeOf(ps, "main.go", "x")
	broken := ps.Check(ps.Find(tr.path("broken/other.go")))

	tr.write("a/a.gty", "package a\n\nvar U = 1\n")
	if !ps.Changed(tr.path("a/a.go")) {
		t.Error("a/a.go is in no package")
	}
	if got := tr.typeOf(ps, "main.go", "x"); got != "int" {
		t.Errorf("type of x after a change in a: %q", got)
	}
	if ps.Check(ps.Find(tr.path("broken/other.go"))) != broken {
		t.Error("another package was checked again")
	}
	tr.write("b/b.go", "package b\n\nvar B = 'b'\n")
	ps.Changed(tr.path("b/b.go"))
	if got := tr.typeOf(ps, "main.go", "x"); got != "rune" {
		t.Errorf("type of x after a change in b: %q", got)
	}
	if ps.Changed(tr.path("none.go")) {
		t.Error("none.go is in a package")
	}

	// New imports are unknown until somebody lists the packages again.
	tr.write("main.go", "package main\n\nimport (\n\t\"example.com/m/loop\"\n\t\"example.com/m/b\"\n\t\"net/http\"\n)\n\nvar x = http.Server{}\nvar y = b.B\nfunc main() { loop.F() }\n")
	ps.Changed(tr.path("main.go"))
	if got, want := ps.Unknown(ps.Find(tr.path("main.go"))), []string{"net/http"}; !slices.Equal(got, want) {
		t.Errorf("unknown imports: %q, want %q", got, want)
	}
	again := tr.load([]string{"./..."}, false, "main.go")
	again.TakeFiles(ps)
	if got := again.Unknown(again.Find(tr.path("main.go"))); got != nil {
		t.Errorf("unknown imports after loading: %q", got)
	}
	if got := tr.typeOf(again, "main.go", "x"); got != "net/http.Server" {
		t.Errorf("type of x: %q", got)
	}
}

func TestFiles(t *testing.T) {
	tr := newTree(t, map[string]string{
		"one.go":   "package main\n\nfunc main() { println(x) }\n",
		"two.gty":  "package main\n\nvar x = if true { \"a\" } else { \"b\" }\n",
		"three.go": "package main\n\nvar x int\n",
	})
	ps := tr.load([]string{"one.go", "two.go"}, false, "two.go")
	if got := tr.typeOf(ps, "two.go", "x"); got != "string" {
		t.Errorf("type of x: %q", got)
	}
	if errs := tr.errors(ps, "two.go"); errs != nil {
		t.Errorf("errors: %q", errs)
	}
}

func TestListError(t *testing.T) {
	tr := newTree(t, map[string]string{"go.mod": "modul\n"})
	if _, err := List(tr.cfg, []string{"."}, false); err == nil || !strings.Contains(err.Error(), "go.mod:1: unknown directive: modul") {
		t.Errorf("error: %v", err)
	}
}

func TestCgo(t *testing.T) {
	if !testutil.CgoWorks() {
		t.Skip("cgo is not available")
	}
	files := map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"c/c.gty": `package c

// typedef struct { int x; } point;
// static point get(void) { point p = {1}; return p; }
import "C"

type Point = C.point

var P = if true { C.get() } else { C.point{} }
`,
		"main.gty": "package main\n\nimport \"example.com/m/c\"\n\nvar p = if true { c.P } else { c.P }\n\nvar n int = c.P\n\nfunc main() {}\n",
	}
	tr := newTree(t, files)
	ps := tr.load([]string{"./..."}, false, "main.go")
	if got := tr.typeOf(ps, "main.go", "p"); got != "example.com/m/c._Ctype_struct___0" && got != "example.com/m/c._Ctype_point" {
		t.Errorf("type of p: %q", got)
	}
	if got, want := tr.errors(ps, "main.go"), []string{"main.gty:7:13: cannot use c.P (variable of struct type c.C.struct___0) as int value in variable declaration"}; !slices.Equal(got, want) {
		t.Errorf("errors: %q, want %q", got, want)
	}
	if ps.CgoFails(ps.Find(tr.path("main.go"))) {
		t.Error("cgo fails")
	}

	tr.write("c/c.gty", strings.Replace(files["c/c.gty"], "C.point{}", "C.none", 1))
	ps.Changed(tr.path("c/c.go"))
	if got, want := ps.Unknown(ps.Find(tr.path("c/c.go"))), []string{"C.none"}; !slices.Equal(got, want) {
		t.Errorf("unknown: %q, want %q", got, want)
	}
	again := tr.load([]string{"./..."}, false, "main.go")
	if !again.CgoFails(again.Find(tr.path("main.go"))) {
		t.Error("cgo does not fail")
	}
	again.TakeFiles(ps)
	if got, want := tr.errors(again, "c/c.go"), []string{"c/c.gty:9:38: undefined: C.none"}; !slices.Equal(got, want) {
		t.Errorf("errors: %q, want %q", got, want)
	}
}

func TestGoVersion(t *testing.T) {
	for v, want := range map[string]string{"": "", "1.20": "go1.20", "1.27": "go1.27", "1.27.4": "go1.27.4", "1.28": "", "2.0": ""} {
		if got := goVersion(v); got != want {
			t.Errorf("goVersion(%q) = %q, want %q", v, got, want)
		}
	}
}

func TestDownloads(t *testing.T) {
	var b strings.Builder
	d := &downloads{w: &b}
	for _, s := range []string{"go: down", "loading example.com/a v1.0.0\ngo: warn", "ing\ngo: downloading b v1\nrest"} {
		d.Write([]byte(s))
	}
	if got, want := b.String(), "go: downloading example.com/a v1.0.0\ngo: downloading b v1\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The names of an enum in Go are the same with the tests, without them and in all the
// platforms.
func TestNamesOfVariants(t *testing.T) {
	other := "windows"
	if runtime.GOOS == other {
		other = "linux"
	}
	tr := newTree(t, map[string]string{
		"go.mod":                      "module example.com/m\n\ngo 1.27\n",
		"level.gty":                   "package m\n\nenum Level { Debug, Info, Warn, Error, Off }\n\nvar L = Level.Debug\n",
		"level_test.gty":              "package m\n\ntype LevelDebug int\n",
		"out_test.go":                 "package m_test\n\ntype LevelInfo int\n",
		"level_" + other + ".go":      "package m\n\nconst LevelWarn = \"mine\"\n",
		"level_" + other + "_test.go": "package m\n\nimport LevelError \"fmt\"\n\nvar _ = LevelError.Sprint()\n",
		"tool.go":                     "//go:build ignore\n\npackage main\n\nfunc LevelOff() {}\n",
		// Another enum for the other platform, which common.go uses too.
		"mode.gty":               "//go:build !" + other + "\n\npackage m\n\nenum Mode { On }\n",
		"mode_" + other + ".go":  "package m\n\ntype Mode int\n\nconst ModeOn Mode = 1\n",
		"common.go":              "package m\n\nvar M = ModeOn\n",
		"user/user.go":           "package user\n\nimport \"example.com/m\"\n\nvar D = m.LevelDebug_\n",
		"user/broken/broken.gty": "package broken\n\nimport \"example.com/m\"\n\nvar D, W = m.LevelDebug, m.LevelWarn_\n",
	})
	names := func(ps *Packages, p *Package) string {
		var names []string
		scope := ps.Check(p).Pkg.Scope()
		for _, name := range scope.Names() {
			if v := types.VariantOf(scope.Lookup(name)); v != nil {
				names = append(names, v.Name()+":"+name)
			}
		}
		return strings.Join(names, " ")
	}
	const want = "Debug:LevelDebug_ Error:LevelError_ Info:LevelInfo Off:LevelOff Warn:LevelWarn_ On:ModeOn"
	for _, tests := range []bool{false, true} {
		ps := tr.load([]string{"./..."}, tests, "level.go", "user/user.go", "user/broken/broken.go")
		for _, p := range ps.list {
			if p.name != "m" || !slices.Contains(p.GoFiles, tr.path("level.go")) {
				continue
			}
			if got := names(ps, p); got != want {
				t.Errorf("the names in %s are %s\nwant %s", p.ID, got, want)
			}
			if errs := ps.Check(p).Errors; errs != nil {
				t.Errorf("the errors of %s are %v", p.ID, errs)
			}
		}
		if errs := tr.errors(ps, "user/user.go"); errs != nil {
			t.Errorf("the errors of user are %q", errs)
		}
		wantErrs := []string{
			"user/broken/broken.gty:5:14: undefined: m.LevelDebug (in goty, it is m.Level.Debug)",
			"user/broken/broken.gty:5:28: undefined: m.LevelWarn_ (in goty, it is m.Level.Warn)",
		}
		if errs := tr.errors(ps, "user/broken/broken.go"); !slices.Equal(errs, wantErrs) {
			t.Errorf("the errors of broken are %q\nwant %q", errs, wantErrs)
		}
	}

	ps := tr.load([]string{"./..."}, false, "level.go", "user/user.go")
	m := ps.Find(tr.path("level.go"))
	first := ps.Check(m)
	tr.write("level_test.gty", "package m\n\ntype LevelDebug uint\n")
	ps.Changed(tr.path("level_test.go"))
	if ps.Check(m) != first {
		t.Error("the package was checked again for a change in its test that has nothing to do with it")
	}
	tr.write("level_test.gty", "package m\n\ntype LevelInfo uint\n")
	ps.Changed(tr.path("level_test.go"))
	if got, want := names(ps, m), "Debug:LevelDebug Error:LevelError_ Info:LevelInfo_ Off:LevelOff Warn:LevelWarn_ On:ModeOn"; got != want {
		t.Errorf("the names after a change in the test are %s\nwant %s", got, want)
	}
	if errs := tr.errors(ps, "user/user.go"); len(errs) != 1 {
		t.Errorf("the errors of user after a change in the test of m are %q", errs)
	}
}

// Two enums can want the same name, and the files that decide who has it may not be in what
// is checked: all the platforms and the tests have to agree.
func TestNamesInAllPlatforms(t *testing.T) {
	tr := newTree(t, map[string]string{
		"go.mod":                  "module example.com/m\n\ngo 1.27\n",
		"ab.gty":                  "package m\n\nenum AB { C, D }\n",
		"a_windows.gty":           "package m\n\nenum A { BC, X }\n",
		"de_test.gty":             "package m\n\nenum D { EF }\n",
		"de.gty":                  "package m\n\nenum DE { F }\n",
		"shape.gty":               "package m\n\nenum Shape { Circle(r float64, area, size int), Empty }\n\nfunc (s Shape) Draw() {}\n",
		"area_windows.gty":        "package m\n\nfunc (s Shape) Area() int { return 1 }\n",
		"flags.go":                "package m\n\ntype Flags struct{ isShape bool }\n",
		"other_test.go":           "package m\n\ntype Other interface{ isShape_() }\n\nfunc shapeDraw() {}\n",
		"box.gty":                 "package m\n\nenum Box[T any] { Full(v T) }\n\nfunc (b Box[T]) Get(v T) T { return v }\n",
		"box_darwin.gty":          "package m\n\nfunc (b Box[boxGet]) Or(v boxGet) boxGet { return v }\n",
		"out/out.go":              "package out\n",
		"out/level_test.gty":      "package out_test\n\nenum Level { Debug }\n",
		"out/out_windows_test.go": "package out_test\n\nconst LevelDebug = 1\n",
	})
	want := []string{
		"AB.C=ABC_", "AB.D=ABD", "A.BC=ABC", "A.X=AX", "D.EF=DEF", "DE.F=DEF_",
		"Shape.Circle=ShapeCircle(R, Area_, Size)", "Shape.Empty=ShapeEmpty()", "Shape.isShape__", "Shape.Draw=shapeDraw_", "Shape.Area=shapeArea",
		"Box.Full=BoxFull(V)", "Box.isBox", "Box.Get=boxGet_", "Box.Or=boxOr", "Level.Debug=LevelDebug_",
	}
	found := make(map[string]bool)
	for _, system := range []string{"linux", "windows", "darwin"} {
		tr.cfg.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=", "GOPROXY=off", "GOOS="+system, "CGO_ENABLED=0")
		for _, tests := range []bool{false, true} {
			ps := tr.load([]string{"./..."}, tests)
			for _, p := range ps.list {
				if p.standard || p.name == "main" {
					continue
				}
				info := ps.Check(p)
				for _, err := range info.Errors {
					t.Errorf("%s, %s: %v", system, p.ID, err)
				}
				if info.Pkg == nil {
					continue
				}
				scope := info.Pkg.Scope()
				for _, name := range scope.Names() {
					obj, _ := scope.Lookup(name).(*types.TypeName)
					if obj == nil || types.EnumOf(obj.Type()) == nil {
						continue
					}
					enum := types.EnumOf(obj.Type())
					for _, v := range enum.Variants() {
						text := v.String() + "=" + v.Obj().Name()
						if enum.HasData() {
							text += "(" + strings.Join(v.Fields(), ", ") + ")"
						}
						found[text] = true
					}
					if enum.HasData() {
						found[name+"."+enum.Marker()] = true
					}
					for _, m := range enum.Methods() {
						found[name+"."+m.Func().Name()+"="+m.Name()] = true
					}
				}
			}
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(found)); !slices.Equal(got, want) {
		t.Errorf("the names are %q\nwant %q", got, want)
	}
}

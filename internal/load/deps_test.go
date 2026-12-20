package load

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/gotyfile"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// libraries are two modules: one written in goty and exported, and one of go that
// uses it.
var libraries = map[string]string{
	"go.mod":     "module example.com/figures\n\ngo 1.21\n",
	"figure.gty": "package figures\n\nenum Figure { Circle(r float64), Empty }\n\nfunc (f Figure) Big() bool { return false }\n",
	"figure.go": transpile.ExportHeader("figure.gty") + `

package figures

type Figure interface {
	Big() bool
	isFigure()
}

type (
	FigureCircle struct{ R float64 }
	FigureEmpty  struct{}
)

func (f FigureCircle) Big() bool { return false }
func (f FigureEmpty) Big() bool  { return false }

func (FigureCircle) isFigure() {}
func (FigureEmpty) isFigure()  {}
`,
	// Its test, which is not here, has the first name of a variant.
	"levels/level.gty": "package levels\n\nenum Level { Low, High }\n",
	"levels/level.go":  transpile.ExportHeader("level.gty") + "\n\npackage levels\n\ntype Level int\n\nconst (\n\tLevelLow_ Level = iota\n\tLevelHigh\n)\n",

	// Only the first one is of goty export.
	"other.gty":     "package figures\n\nenum Other { A }\n",
	"other.go":      "package figures\n\ntype Other int\n",
	"opt/opt.gty":   "package opt\n\nenum Opt[T any] { Some(v T), None }\n",
	"opt/opt.go":    transpile.ExportHeader("opt.gty") + "\n\npackage opt\n\ntype Opt[T any] interface{ isOpt(T) }\n",
	"opt/o_test.go": "package opt\n\ntype T = int\n",
	"broken/b.gty":  "package broken\n\nenum B { A\n",
	"broken/b.go":   transpile.ExportHeader("b.gty") + "\n\npackage broken\n\ntype B int\n",

	"user/go.mod": "module example.com/user\n\ngo 1.21\n\nrequire example.com/figures v1.0.0\n",
	"user/user.go": `package user

import f "example.com/figures"

type Alias = f.Figure

var Default f.Figure = f.FigureCircle{R: 1}
`,
}

// withLibraries returns a tree with files, in a module that can use libraries.
func withLibraries(t *testing.T, files map[string]string) (tr *tree, lib string) {
	t.Helper()
	lib, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range libraries {
		path := filepath.Join(lib, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files = maps.Clone(files)
	files["go.mod"] = "module example.com/m\n\ngo 1.21\n\nrequire (\n\texample.com/figures v1.0.0\n\texample.com/user v1.0.0\n)\n\nreplace (\n\texample.com/figures => " +
		filepath.ToSlash(lib) + "\n\texample.com/user => " + filepath.ToSlash(lib) + "/user\n)\n"
	return newTree(t, files), lib
}

func TestEnumsOfLibraries(t *testing.T) {
	tr, _ := withLibraries(t, map[string]string{
		"a/a.gty": `package a

import (
	"example.com/figures"
	"example.com/figures/levels"
	"example.com/figures/opt"
	"example.com/user"
)

func radius(f figures.Figure) float64 {
	return match f {
		figures.Figure.Circle(r) => r
		figures.Figure.Empty => 0
	}
}

var (
	big     = figures.Figure.Circle(2).Big()
	def     = match user.Default { figures.Figure.Circle(r) => r, _ => 0 }
	some    = opt.Opt.Some(user.Alias.Empty)
	another = figures.Other(1)
	low     = levels.Level.Low
)
`,
		"a/c.go":  "package a\n\nimport \"example.com/figures/levels\"\n\nvar high = levels.LevelLow_ + levels.LevelHigh\n",
		"b/b.gty": "package b\n\nimport \"example.com/figures/broken\"\n\nvar b broken.B = 1\n",
	})
	ps := tr.load([]string{"./..."}, false, "a/a.go", "a/c.go", "b/b.go")
	for _, name := range []string{"a/a.go", "b/b.go"} {
		if errs := tr.errors(ps, name); errs != nil {
			t.Errorf("the errors in %s are %q", name, errs)
		}
	}
	for name, want := range map[string]string{
		"big": "bool", "def": "float64", "some": "example.com/figures/opt.Opt[example.com/user.Alias]", "another": "example.com/figures.Other",
		"low": "example.com/figures/levels.Level", "high": "example.com/figures/levels.Level",
	} {
		if got := tr.typeOf(ps, "a/a.go", name); got != want {
			t.Errorf("the type of %s is %s, want %s", name, got, want)
		}
	}
}

// newFinder returns a finder for the module of tr, and the names in its .gty
// files.
func newFinder(tr *tree) (*EnumFinder, map[string]*transpile.Names) {
	f := &EnumFinder{
		Config: tr.cfg, Modules: []string{tr.dir},
		Files: func(dir string) []string {
			var names []string
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				names = append(names, e.Name())
			}
			return names
		},
	}
	f.Overlay = ""
	names := make(map[string]*transpile.Names)
	for path, src := range tr.goty {
		names[gotyfile.Names(path)[0]] = src.Names()
	}
	return f, names
}

func TestEnumFinder(t *testing.T) {
	for _, test := range []struct {
		name    string
		files   map[string]string
		enums   []string // with the names that only their translation has
		generic []string
		missing []string // before asking
		lacking []string // after it
	}{
		{"nothing", map[string]string{"a.gty": "package m\n\nimport \"net/http\"\n\nvar _ = http.DefaultClient.Do\n"}, nil, nil, nil, nil},
		{"call", map[string]string{"a.gty": "package m\n\nimport \"example.com/figures\"\n\nvar _ = figures.New()\n"}, nil, nil, nil, nil},
		{
			"import", map[string]string{"a.gty": "package m\n\nimport \"example.com/figures\"\n\nvar _ = figures.Figure.Empty\n"},
			[]string{"Figure", "FigureCircle", "FigureEmpty", "isFigure"}, nil, []string{"example.com/figures"}, nil,
		},
		{
			"generic", map[string]string{"a.gty": "package m\n\nimport \"example.com/figures/opt\"\n\nvar _ = opt.Opt.Some(1)\n"},
			[]string{"Opt", "OptNone", "OptSome", "isOpt"}, []string{"Opt"}, []string{"example.com/figures/opt"}, nil,
		},
		{
			"alias of another module", map[string]string{"a.gty": "package m\n\nimport \"example.com/user\"\n\nvar _ = user.Alias.Empty\n"},
			[]string{"Alias", "Figure", "FigureCircle", "FigureEmpty", "isFigure"}, nil, []string{"example.com/user"}, nil,
		},
		{
			"alias in a package", map[string]string{
				"a.gty":    "package m\n\nimport \"example.com/m/b\"\n\nvar _ = b.Two.Empty\n",
				"b/b.go":   "package b\n\nimport \"example.com/m/b/c\"\n\ntype Two = c.One\n",
				"b/c/c.go": "package c\n\nimport \"example.com/figures\"\n\ntype One = figures.Figure\n",
			},
			[]string{"Figure", "FigureCircle", "FigureEmpty", "One", "Two", "isFigure"}, nil, []string{"example.com/figures"}, nil,
		},
		{
			"alias that is missing", map[string]string{
				"a.gty": "package m\n\nvar _ = One.Empty\n",
				"b.go":  "package m\n\nimport \"example.com/none\"\n\ntype One = none.Figure\n",
			},
			[]string{"One"}, nil, []string{"example.com/none"}, []string{"example.com/none"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			tr, _ := withLibraries(t, test.files)
			f, files := newFinder(tr)
			_, missing := f.Find(files)
			if !missing[AllModules] {
				t.Error("nothing asks for the modules that go.mod requires")
			}
			delete(missing, AllModules)
			if got := slices.Sorted(maps.Keys(missing)); !slices.Equal(got, test.missing) {
				t.Errorf("the missing packages are %q, want %q", got, test.missing)
			}
			var names []*transpile.Names
			for range 3 {
				if names, missing = f.Find(files); len(missing) > 0 {
					f.Resolve(slices.Collect(maps.Keys(missing)))
				}
			}
			if got := slices.Sorted(maps.Keys(missing)); !slices.Equal(got, test.lacking) {
				t.Errorf("then, the missing packages are %q, want %q", got, test.lacking)
			}
			enums := transpile.Enums(names)
			if got := slices.Sorted(maps.Keys(enums)); !slices.Equal(got, test.enums) {
				t.Errorf("the enums are %q, want %q", got, test.enums)
			}
			if got := slices.Sorted(maps.Keys(transpile.GenericEnums(names))); !slices.Equal(got, test.generic) {
				t.Errorf("the generic enums are %q, want %q", got, test.generic)
			}
			if uses := UsesEnums(files[tr.path("a.gty")], enums, missing); test.name != "alias in a package" && uses != (test.enums != nil) {
				t.Errorf("a.gty uses enums: %v", uses)
			}
		})
	}
}

// TestEnumFinderWithoutGo checks that nothing runs the go command for the files
// that cannot use enums of other modules.
func TestEnumFinderWithoutGo(t *testing.T) {
	tr := newTree(t, map[string]string{
		"go.mod": "module m\n",
		"a.gty":  "package m\n\nimport (\n\t\"m/b\"\n\t\"net/http\"\n\t\"os\"\n)\n\nvar _, _, _ = http.DefaultClient.Timeout, os.Args, b.Level.Low\n",
		"b/b.go": "package b\n",
	})
	f, files := newFinder(tr)
	if names, missing := f.Find(files); len(names)+len(missing) > 0 {
		t.Errorf("Find returns %v and %v", names, missing)
	}
}

// TestNestedModule checks that a module inside the main one, with a path that
// begins like its own, is another one.
func TestNestedModule(t *testing.T) {
	tr := newTree(t, map[string]string{
		"go.mod":     "module example.com/m\n\ngo 1.21\n\nrequire example.com/m/lib v1.0.0\n\nreplace example.com/m/lib => ./lib\n",
		"a.gty":      "package m\n\nimport (\n\t\"example.com/m/lib/sub\"\n\t\"example.com/m/own\"\n)\n\nvar _, _ = sub.Level.Low, own.X.Y\n",
		"own/own.go": "package own\n",
		"lib/go.mod": "module example.com/m/lib\n\ngo 1.21\n",
	})
	sub := tr.path("lib/sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"sub.gty": "package sub\n\nenum Level { Low }\n",
		"sub.go":  transpile.ExportHeader("sub.gty") + "\n\npackage sub\n",
	} {
		if err := os.WriteFile(filepath.Join(sub, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	f, files := newFinder(tr)
	_, missing := f.Find(files)
	if got := slices.Sorted(maps.Keys(missing)); !slices.Equal(got, []string{AllModules, "example.com/m/lib/sub"}) {
		t.Errorf("the missing packages are %q", got)
	}
	f.Resolve(slices.Collect(maps.Keys(missing)))
	names, missing := f.Find(files)
	if enums := transpile.Enums(names); !enums["Level"] || len(missing) > 0 {
		t.Errorf("the enums are %v, and the missing packages %v", enums, missing)
	}
}

func TestModulePath(t *testing.T) {
	for mod, want := range map[string]string{
		"module m\n": "m",
		"// module no\n\nmodule example.com/a/v2 // it is\ngo 1.21": "example.com/a/v2",
		"go 1.21\r\nmodule \"example.com/q\"\r\n":                   "example.com/q",
		"module`example.com/q`":                                     "example.com/q",
		"modules x\n":                                               "",
		"":                                                          "",
	} {
		if got := modulePath(mod); got != want {
			t.Errorf("modulePath(%q) = %q, want %q", mod, got, want)
		}
	}
}

// TestEnumPackageFixed checks what is known of a package whose files never
// change.
func TestEnumPackageFixed(t *testing.T) {
	tr, lib := withLibraries(t, map[string]string{"a.gty": "package m\n"})
	f, _ := newFinder(tr)
	names := f.namesIn(lib)
	if want := []*transpile.Names{{Enums: []string{"Figure"}, Variants: []string{"isFigure", "FigureCircle", "FigureEmpty"}}}; !reflect.DeepEqual(names, want) {
		t.Errorf("the names are %v, want %v", names, want)
	}
	if names := f.namesIn(filepath.Join(lib, "opt")); len(names) != 1 || strings.Join(names[0].Generic, " ") != "Opt" {
		t.Errorf("the names are %v", names)
	}
}

func TestRequirements(t *testing.T) {
	for mod, want := range map[string]string{
		"module m\n": "",
		"module m\n\nrequire example.com/a v1.0.0\nrequire \"example.com/b\" v1.2.0 // indirect\r\n":                                                         "-example.com/b example.com/a",
		"require (\n\texample.com/a v1.0.0 // require (\n\n\t// example.com/no v1.0.0\n\t`example.com/b/v2` v2.0.0\n)\nrequire example.com/c v1.0.0":         "example.com/a example.com/b/v2 example.com/c",
		"require(\n\texample.com/a v1.0.0 // indirect; why\n)\nreplace (\n\texample.com/a v1.0.0\n\texample.com/b => ./b\n)\nexclude example.com/c v1.0.0\n": "-example.com/a",
		"require":   "",
		"require (": "",
	} {
		var got []string
		for path, direct := range requirements(mod) {
			if !direct {
				path = "-" + path
			}
			got = append(got, path)
		}
		slices.Sort(got)
		if got := strings.Join(got, " "); got != want {
			t.Errorf("requirements(%q) = %q, want %q", mod, got, want)
		}
	}
}

// TestFunctionsOfModules checks that the functions and the structs with default values of
// the modules that go.mod requires are found even if nobody imports their packages: their
// methods can be called anyway, and other structs can have theirs embedded.
func TestFunctionsOfModules(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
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
	// with returns the two files of a package with a function with default values.
	with := func(dir, function string) map[string]string {
		return map[string]string{
			dir + "/a.gty": "package p\n\nenum E { A }\n\ntype T struct { A int = 1 }\n\nfunc (T) " + function + "(a, b int, c int = 1, d int = 2) {}\n",
			dir + "/a.go":  transpile.ExportHeader("a.gty") + "\n\npackage p\n",
		}
	}
	write(map[string]string{
		"main/go.mod":      "module main\n\ngo 1.21\n\nrequire (\n\texample.com/lib v1.0.0\n\texample.com/no v1.0.0\n)\n\nreplace (\n\texample.com/lib => ../lib\n\texample.com/no => ../no\n)\n",
		"main/a.gty":       "package main\n",
		"lib/go.mod":       "module example.com/lib\n\ngo 1.21\n",
		"lib/plain/x.gty":  "package plain\n\nfunc NotExported(a int = 1) {}\n",
		"lib/plain/x.go":   "package plain\n",
		"lib/broken/x.gty": "package broken\n\nfunc Broken(a int = 1",
	})
	write(with("lib", "Root"))
	write(with("lib/deep/er", "Deep"))
	write(with("lib/testdata/p", "InTestdata"))
	write(with("lib/_p", "Ignored"))
	tr := &tree{dir: filepath.Join(dir, "main"), cfg: Config{Go: "go", Dir: filepath.Join(dir, "main"), Env: append(os.Environ(), "GOFLAGS=", "GOWORK=off"), ReadFile: os.ReadFile}}
	files := map[string]*transpile.Names{filepath.Join(tr.dir, "a.gty"): new(transpile.Names)}

	// find returns what f finds, after asking go if there is something to ask.
	find := func(f *EnumFinder, asks bool) []string {
		t.Helper()
		names, missing := f.Find(files)
		if missing[AllModules] != asks {
			t.Errorf("the missing packages are %v", missing)
		}
		if asks {
			f.Resolve([]string{AllModules})
			names, _ = f.Find(files)
		}
		for _, n := range names {
			if n.Enums != nil {
				t.Errorf("there are enums of packages that nobody imports: %q", n.Enums)
			}
		}
		return slices.Sorted(maps.Keys(transpile.Enums(names)))
	}
	expect := func(got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("the functions are %q, want %q", got, want)
		}
	}
	f, _ := newFinder(tr)
	expect(find(f, true), "Deep/2", "Deep/3", "Root/2", "Root/3", "{}")

	// The files of this module can change.
	write(with("lib/deep/er", "Deeper"))
	write(with("lib/new", "New"))
	expect(find(f, false), "Deeper/2", "Deeper/3", "New/2", "New/3", "Root/2", "Root/3", "{}")

	write(with("main/vendor/example.com/lib", "Vendored"))
	f, _ = newFinder(tr)
	f.Flags = []string{"-mod=vendor"}
	if got := find(f, true); !slices.Contains(got, "Vendored/2") {
		t.Errorf("with a vendor directory, the functions are %q", got)
	}
}

// TestAbsentModules checks that any call or literal counts while go has not downloaded a
// module that the main one imports, and that the functions of all the modules
// count once they are there.
func TestAbsentModules(t *testing.T) {
	tr := newTree(t, map[string]string{
		"go.mod": "module m\n\ngo 1.21\n\nrequire example.com/Lib v1.0.0-Beta\n\nrequire example.com/old v1.0.0 // indirect\n\nreplace example.com/old => example.com/new v1.1.0\n",
		"a.gty":  "package m\n\nvar _ = f(1)\n",
		"b.gty":  "package m\n\nvar _ = 1\n",
		"c.gty":  "package m\n\nvar _ = T{}\n",
	})
	cache := t.TempDir()
	tr.cfg.Env = append(slices.Clip(tr.cfg.Env), "GOMODCACHE="+cache, "GOFLAGS=")
	f, files := newFinder(tr)
	unsure := func(outdated bool) {
		t.Helper()
		_, missing := f.Find(files)
		if !maps.Equal(missing, map[string]bool{AllModules: true}) || f.Outdated() != outdated {
			t.Errorf("the missing packages are %v, and outdated is %v", missing, f.Outdated())
		}
		if !UsesEnums(files[tr.path("a.gty")], nil, missing) || UsesEnums(files[tr.path("b.gty")], nil, missing) || !UsesEnums(files[tr.path("c.gty")], nil, missing) {
			t.Error("it is not the files with a call or a literal that may need default values")
		}
	}
	unsure(false)
	f.Resolve([]string{AllModules})
	unsure(false)
	lib, other := filepath.Join(cache, "example.com", "!lib@v1.0.0-!beta"), filepath.Join(cache, "example.com", "new@v1.1.0")
	for _, dir := range []string{lib, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		unsure(true)
		f.Resolve([]string{AllModules})
		if f.Outdated() {
			t.Error("there is something new to find right after looking")
		}
	}
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	f.Resolve([]string{AllModules})
	if _, missing := f.Find(files); len(missing) > 0 || len(f.Packages[AllModules].Absent) != 1 {
		t.Errorf("without the indirect one, the missing packages are %v, and %+v", missing, f.Packages[AllModules])
	}
}

package load

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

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
	"example.com/figures/opt"
	"example.com/user"
)

func radius(f figures.Figure) float64 {
	return match f {
		Circle(r) => r
		Empty => 0
	}
}

var (
	big     = figures.Figure.Circle(2).Big()
	def     = match user.Default { Circle(r) => r, _ => 0 }
	some    = opt.Opt.Some(user.Alias.Empty)
	another = figures.Other(1)
)
`,
		"b/b.gty": "package b\n\nimport \"example.com/figures/broken\"\n\nvar b broken.B = 1\n",
	})
	ps := tr.load([]string{"./..."}, false, "a/a.go", "b/b.go")
	for _, name := range []string{"a/a.go", "b/b.go"} {
		if errs := tr.errors(ps, name); errs != nil {
			t.Errorf("the errors in %s are %q", name, errs)
		}
	}
	for name, want := range map[string]string{
		"big": "bool", "def": "float64", "some": "example.com/figures/opt.Opt[example.com/user.Alias]", "another": "example.com/figures.Other",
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
		names[gotyPath(path)] = src.Names()
	}
	return f, names
}

func TestEnumFinder(t *testing.T) {
	for _, test := range []struct {
		name    string
		files   map[string]string
		enums   []string
		generic []string
		missing []string // before asking
		lacking []string // after it
	}{
		{"nothing", map[string]string{"a.gty": "package m\n\nimport \"net/http\"\n\nvar _ = http.DefaultClient.Do\n"}, nil, nil, nil, nil},
		{"call", map[string]string{"a.gty": "package m\n\nimport \"example.com/figures\"\n\nvar _ = figures.New()\n"}, nil, nil, nil, nil},
		{
			"import", map[string]string{"a.gty": "package m\n\nimport \"example.com/figures\"\n\nvar _ = figures.Figure.Empty\n"},
			[]string{"Figure"}, nil, []string{"example.com/figures"}, nil,
		},
		{
			"generic", map[string]string{"a.gty": "package m\n\nimport \"example.com/figures/opt\"\n\nvar _ = opt.Opt.Some(1)\n"},
			[]string{"Opt"}, []string{"Opt"}, []string{"example.com/figures/opt"}, nil,
		},
		{
			"alias of another module", map[string]string{"a.gty": "package m\n\nimport \"example.com/user\"\n\nvar _ = user.Alias.Empty\n"},
			[]string{"Alias", "Figure"}, nil, []string{"example.com/user"}, nil,
		},
		{
			"alias in a package", map[string]string{
				"a.gty":    "package m\n\nimport \"example.com/m/b\"\n\nvar _ = b.Two.Empty\n",
				"b/b.go":   "package b\n\nimport \"example.com/m/b/c\"\n\ntype Two = c.One\n",
				"b/c/c.go": "package c\n\nimport \"example.com/figures\"\n\ntype One = figures.Figure\n",
			},
			[]string{"Figure", "One", "Two"}, nil, []string{"example.com/figures"}, nil,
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
	if got := slices.Sorted(maps.Keys(missing)); !slices.Equal(got, []string{"example.com/m/lib/sub"}) {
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
	if want := []*transpile.Names{{Enums: []string{"Figure"}}}; !reflect.DeepEqual(names, want) {
		t.Errorf("the names are %v, want %v", names, want)
	}
	if names := f.namesIn(filepath.Join(lib, "opt")); len(names) != 1 || strings.Join(names[0].Generic, " ") != "Opt" {
		t.Errorf("the names are %v", names)
	}
}

package driver

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestPackageCache checks that goty remembers where the packages of other modules
// are, and looks again at what is in those that can change.
func TestPackageCache(t *testing.T) {
	ownCache(t)
	t.Setenv("GOFLAGS", "")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	level := func(name string) map[string]string {
		return map[string]string{
			"lib/l.gty": "package lib\n\nenum " + name + " { Low }\n",
			"lib/l.go":  transpile.ExportHeader("l.gty") + "\n\npackage lib\n",
		}
	}
	writeTree(t, dir, level("Level"))
	writeTree(t, dir, map[string]string{
		"go.mod":     "module example.com/m\n\ngo 1.21\n\nrequire example.com/lib v1.0.0\n\nreplace example.com/lib => ./lib\n",
		"lib/go.mod": "module example.com/lib\n",
	})
	path := filepath.Join(dir, "a.gty")
	files := map[string]*transpile.Names{path: {Uses: []string{"Level"}, Imports: []string{"example.com/lib"}}}
	set := &sources{paths: []string{path}, modules: []string{dir}}
	find := func() (*load.EnumFinder, []string) {
		t.Helper()
		finder := set.finder(goBinary(t), dir, nil, "", os.Environ())
		enums := set.findEnums(finder, files, nil)
		if len(enums.missing) > 0 {
			t.Errorf("missing packages: %v", enums.missing)
		}
		return finder, slices.Sorted(maps.Keys(enums.enums))
	}
	cached := func() int {
		finder := set.finder(goBinary(t), dir, nil, "", os.Environ())
		set.openPackages(finder)
		return len(finder.Packages)
	}

	if n := cached(); n != 0 {
		t.Errorf("there are %d packages at the beginning", n)
	}
	if _, got := find(); !slices.Equal(got, []string{"Level", "LevelLow"}) {
		t.Errorf("the enums are %q", got)
	}
	if n := cached(); n != 2 { // with the one for all the modules
		t.Errorf("then there are %d packages", n)
	}
	writeTree(t, dir, level("Grade"))
	finder, got := find()
	if !slices.Equal(got, []string{"Grade", "GradeLow"}) {
		t.Errorf("after the change, the enums are %q", got)
	}
	if p := finder.Packages["example.com/lib"]; p == nil || p.Fixed || p.Dir != filepath.Join(dir, "lib") {
		t.Errorf("the package is %+v", p)
	}
	writeTree(t, dir, map[string]string{"go.sum": "\n"})
	if n := cached(); n != 0 {
		t.Errorf("with another go.sum, there are %d packages", n)
	}
}

// TestFilesIn checks that the user's -overlay counts.
func TestFilesIn(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"a.go": "", "b.go": "", "c/d.go": ""})
	set := &sources{user: userOverlay{
		filepath.Join(dir, "b.go"): "", filepath.Join(dir, "e.go"): "/x", filepath.Join(dir, "c", "f.go"): "/y", filepath.Join(dir, "a.go"): "/z",
	}}
	if got := slices.Sorted(slices.Values(set.filesIn(dir))); !slices.Equal(got, []string{"a.go", "e.go"}) {
		t.Errorf("the files are %q", got)
	}
}

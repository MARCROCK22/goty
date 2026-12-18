package driver

import (
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"goty/internal/load"
	"goty/internal/srcmap"
	"goty/internal/transpile"
)

func TestErrorFilter(t *testing.T) {
	f := &errorFilter{messages: []string{
		"undefined: x",
		"missing return",
		"a redeclared in this block\n\t./a.goty:1:2: other declaration of a",
		`cannot use "a" as int value`,
	}}
	for _, test := range []struct {
		name, in, want string
		json           bool
	}{
		{"no marker", "# m\n./a.goty:1:2: syntax error: x\n", "# m\n./a.goty:1:2: syntax error: x\n", false},
		{"compiler", "# m\n./a.goty:3:4: syntax error: unexpected name goty_error_0 at end of statement\n./a.goty:5:6: syntax error: unexpected name goty_error_1 at end of statement\n",
			"# m\n./a.goty:3:4: undefined: x\n./a.goty:5:6: missing return\n", false},
		{"go/parser", "a.goty:3:4: expected ';', found goty_error_1\n", "a.goty:3:4: missing return\n", false},
		{"vet", "vet: ./a.goty:3:4: expected ';', found goty_error_1\n", "vet: ./a.goty:3:4: missing return\n", false},
		{"several lines", "./a.goty:3:4: syntax error: unexpected name goty_error_2 at end of statement\n",
			"./a.goty:3:4: a redeclared in this block\n\t./a.goty:1:2: other declaration of a\n", false},
		{"unknown number", "./a.goty:3:4: unexpected goty_error_9\n", "./a.goty:3:4: unexpected goty_error_9\n", false},
		{"no line break", "./a.goty:3:4: unexpected name goty_error_0", "./a.goty:3:4: undefined: x", false},
		{"Windows path", `C:\m\a.goty:3:4: unexpected name goty_error_0 at` + "\n", `C:\m\a.goty:3:4: undefined: x` + "\n", false},
		{"no position", "go: unexpected name goty_error_0\n", "go: undefined: x\n", false},
		{"JSON", `{"Action":"output","Output":"./a.goty:3:4: syntax error: unexpected name goty_error_3 at end of statement\n"}` + "\n",
			`{"Action":"output","Output":"./a.goty:3:4: cannot use \"a\" as int value\n"}` + "\n", true},
		{"JSON with two", `"Err": "# m\n./a.goty:3:4: unexpected name goty_error_0 at\n./a.goty:5:6: unexpected name goty_error_2 at\n"` + "\n",
			`"Err": "# m\n./a.goty:3:4: undefined: x\n./a.goty:5:6: a redeclared in this block\n\t./a.goty:1:2: other declaration of a\n"` + "\n", true},
		{"not JSON", "./a.goty:3:4: unexpected name goty_error_3 at\n", "./a.goty:3:4: cannot use \"a\" as int value\n", true},
	} {
		if got := string(f.replace([]byte(test.in), test.json)); got != test.want {
			t.Errorf("%s:\n\tgot  %q\n\twant %q", test.name, got, test.want)
		}
	}
}

func TestShortenPaths(t *testing.T) {
	dir := filepath.FromSlash("/w/m")
	in := "m\n\t" + filepath.FromSlash("/w/m/a.goty") + ":1:2: a\n\t" + filepath.FromSlash("/w/m/sub/b.goty") + ":1:2: b\n\t" + filepath.FromSlash("/w/c.goty") + ":1:2: c\n\thave (int)"
	want := "m\n\t" + filepath.FromSlash("./a.goty") + ":1:2: a\n\t" + filepath.FromSlash("sub/b.goty") + ":1:2: b\n\t" + filepath.FromSlash("/w/c.goty") + ":1:2: c\n\thave (int)"
	if got := shortenPaths(dir, in); got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestLoadArgs(t *testing.T) {
	for _, test := range []struct {
		args          string
		flags, source []string
		types, tests  bool
	}{
		{"build ./...", nil, nil, true, false},
		{"build -tags x,y -race -o out -v ./a", []string{"-tags=x,y", "-race"}, nil, true, false},
		{"build -C dir --tags=x .", []string{"-tags=x"}, nil, true, false},
		{"run -trimpath a.goty b.go c.txt d.go -tags x", []string{"-trimpath"}, []string{"a.go", "b.go"}, true, false},
		{"test -run -race ./a -mod=mod", []string{"-mod=mod"}, nil, true, true},
		{"test -test.run X -tags x", []string{"-tags=x"}, nil, true, true},
		{"test a.goty a_test.goty -args -race", nil, []string{"a.go", "a_test.go"}, true, true},
		{"vet -tags x ./...", []string{"-tags=x"}, nil, true, true},
		{"list ./...", nil, nil, false, false},
		{"list -test ./...", nil, nil, false, true},
		{"list -export -f {{.Export}} ./...", nil, nil, true, false},
		{"list -compiled=true ./...", nil, nil, true, false},
		{"fix ./...", nil, nil, false, false},
	} {
		args := strings.Fields(test.args)
		inv := parse(args[0], args[1:])
		if got := inv.loadArgs(); !slices.Equal(got, test.flags) {
			t.Errorf("%s: loadArgs %q, want %q", test.args, got, test.flags)
		}
		if got := inv.sourceArgs(); !slices.Equal(got, test.source) {
			t.Errorf("%s: sourceArgs %q, want %q", test.args, got, test.source)
		}
		if inv.wantsTypes() != test.types || inv.wantsTests() != test.tests {
			t.Errorf("%s: types %v, tests %v", test.args, inv.wantsTypes(), inv.wantsTests())
		}
	}
}

func TestTypeCache(t *testing.T) {
	for _, env := range []string{"XDG_CACHE_HOME", "LocalAppData", "HOME"} { // see os.UserCacheDir
		t.Setenv(env, t.TempDir())
	}
	dir := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		writeTree(t, dir, map[string]string{name: text})
	}
	write("go.mod", "module m\n")
	write("a.goty", "package m\n")
	write("sub/b.go", "package sub\n")
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	open := func(args ...string) *typeCache {
		typer := &typer{goBin: goBin, workDir: dir, inv: parse("build", append(args, ".")), env: os.Environ(), set: &sources{modules: []string{dir}}}
		return typer.openCache()
	}
	src := &transpile.Source{Name: filepath.Join(dir, "a.goty"), Src: []byte("package m\n")}
	b := srcmap.NewBuilder(src.Src)
	b.Copy(0, len(src.Src))
	code, m := b.Result()
	good := typed{Result: &transpile.Result{Go: code, Map: m, Marks: []transpile.Mark{{Src: 1, Out: 2}}}}
	dirs := []string{dir, filepath.Join(dir, "sub")}

	if _, ok := open().get(src); ok {
		t.Error("the empty cache has the file")
	}
	open().put(src, good, dirs)
	if got, ok := open().get(src); !ok || !reflect.DeepEqual(got, good) {
		t.Errorf("got %+v, %v", got, ok)
	}
	if _, ok := open().get(&transpile.Source{Name: src.Name, Src: []byte("package n\n")}); ok {
		t.Error("the cache has a file with other contents")
	}

	// What makes an entry useless.
	for _, test := range []struct {
		name   string
		change func()
	}{
		{"a source", func() { write("sub/b.go", "package sub\n\nvar B int\n") }},
		{"a new source", func() { write("sub/c.goty", "package sub\n") }},
		{"a header", func() { write("sub/c.h", "int f(void);\n") }},
		{"go.mod", func() { write("go.mod", "module m\n\ngo 1.27\n") }},
		{"the environment", func() { t.Setenv("CGO_CFLAGS", "-DX") }},
		{"the C compiler", func() { t.Setenv("CC", "other") }},
		{"GOFLAGS", func() { t.Setenv("GOFLAGS", "-tags=x") }},
	} {
		open().put(src, good, dirs)
		test.change()
		if _, ok := open().get(src); ok {
			t.Errorf("the entry is still valid after a change in %s", test.name)
		}
	}
	if _, ok := open("-race").get(src); ok {
		t.Error("the entry is valid with other flags")
	}
	open().put(src, good, dirs)
	write("sub/notes.txt", "x")
	t.Setenv("OTHER", "x")
	if _, ok := open().get(src); !ok {
		t.Error("the entry is not valid after a change that does not matter")
	}

	// Errors, and files without a package.
	bad := typed{Errors: []load.Error{{Pos: token.Position{Filename: src.Name, Line: 1, Column: 2}, Msg: "bad\n\tmore"}}}
	for _, want := range []typed{bad, {}} {
		open().put(src, want, dirs)
		if got, ok := open().get(src); !ok || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, %v, want %+v", got, ok, want)
		}
	}

	// A broken entry, and old ones.
	c := open()
	if err := os.WriteFile(c.path(src), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.get(src); ok {
		t.Error("the cache has an entry that is not valid JSON")
	}
	c.put(src, good, dirs)
	old := time.Now().Add(-2 * cacheAge)
	for _, name := range []string{"old", "trim"} {
		path := filepath.Join(c.dir, name)
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	c.trim()
	if _, err := os.Stat(filepath.Join(c.dir, "old")); err == nil {
		t.Error("trim left an old entry")
	}
	if _, ok := c.get(src); !ok {
		t.Error("trim removed an entry in use")
	}

	// The user's -overlay gives files that are not on disk.
	none := (&typer{goBin: goBin, workDir: dir, inv: parse("build", nil), set: &sources{user: userOverlay{"x": "y"}}}).openCache()
	none.put(src, good, dirs)
	if _, ok := none.get(src); ok {
		t.Error("there is a cache with an overlay")
	}
}

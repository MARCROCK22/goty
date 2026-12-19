package driver

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// newTree returns a tree with files that goes to dir.
func newTree(dir string, files map[string]string) *tree {
	t := &tree{e: &exporter{workDir: filepath.Dir(dir)}, dir: dir, files: make(map[string]treeFile)}
	for name, text := range files {
		t.files[name] = treeFile{text: []byte(text)}
	}
	return t
}

// TestWriteTree checks what each run changes in the directory, and that files that are
// not of goty stay as they are.
func TestWriteTree(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	write := func(check bool, files map[string]string, want ...string) {
		t.Helper()
		changes, err := newTree(dir, files).write(check)
		for i, c := range changes {
			changes[i] = strings.TrimPrefix(filepath.ToSlash(c), "out/")
		}
		if err != nil || !slices.Equal(changes, want) {
			t.Errorf("write: %q, %v, want %q", changes, err, want)
		}
	}
	read := func(name string) string {
		text, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if errors.Is(err, fs.ErrNotExist) {
			return "none"
		}
		return string(text)
	}

	first := map[string]string{"a.go": "a", "x/y/b.go": "b", "x/c.go": "c"}
	write(true, first, "a.go is missing", "x/c.go is missing", "x/y/b.go is missing")
	if _, err := os.Stat(dir); err == nil {
		t.Error("-check makes the directory")
	}
	write(false, first, "a.go", "x/c.go", "x/y/b.go")
	write(false, first)
	write(true, first)

	// Of the user.
	for name, text := range map[string]string{"notes.txt": "mine", "x/notes.txt": "mine", "same.go": "same"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	second := map[string]string{"a.go": "a2", "d.go": "d", "same.go": "same"}
	write(true, second, "a.go is not up to date", "d.go is missing", "x/c.go is not necessary anymore", "x/y/b.go is not necessary anymore")
	write(false, second, "x/c.go (removed)", "x/y/b.go (removed)", "a.go", "d.go")
	for name, want := range map[string]string{"a.go": "a2", "d.go": "d", "notes.txt": "mine", "x/notes.txt": "mine", "x/c.go": "none"} {
		if got := read(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "x", "y")); err == nil {
		t.Error("there is an empty directory")
	}

	// A file that somebody has removed is not a problem, and one that is there is not
	// written over, nor removed if it was the same once.
	if err := os.Remove(filepath.Join(dir, "d.go")); err != nil {
		t.Fatal(err)
	}
	write(true, map[string]string{"a.go": "a2"})
	write(false, map[string]string{"a.go": "a2"})
	if got := read("same.go"); got != "same" {
		t.Errorf("same.go: %q", got)
	}
	if _, err := newTree(dir, map[string]string{"a.go": "a2", "same.go": "other"}).write(false); err == nil || !strings.Contains(err.Error(), "goty export did not write it") {
		t.Errorf("writing over a file that was the same: %v", err)
	}
	if _, err := newTree(dir, map[string]string{"a.go": "a3", "notes.txt": "goty's"}).write(false); err == nil || !strings.Contains(err.Error(), "goty export did not write it") {
		t.Errorf("writing over a file: %v", err)
	}
	if got := read("notes.txt") + read("a.go"); got != "minea2" {
		t.Errorf("after the error, the files have %q", got)
	}
}

// TestWriteTreeNames checks the changes between files and directories, and names that are
// not like the others.
func TestWriteTreeNames(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	write := func(files map[string]string) {
		t.Helper()
		if _, err := newTree(dir, files).write(false); err != nil {
			t.Fatalf("write %q: %v", files, err)
		}
		got := make(map[string]string)
		err := filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && d.Name() != manifestName {
				text, _ := os.ReadFile(file)
				got[slashRel(dir, file)] = string(text)
			}
			return err
		})
		if err != nil || !maps.Equal(got, files) {
			t.Errorf("there is %q, %v, want %q", got, err, files)
		}
		if changes, err := newTree(dir, files).write(true); err != nil || len(changes) > 0 {
			t.Errorf("after it, there are changes: %q, %v", changes, err)
		}
	}
	write(map[string]string{"data/a/x.txt": "x", "data/y.txt": "y", "z": "z"})
	if err := os.Mkdir(filepath.Join(dir, "data", "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(map[string]string{"data": "a file", "z": "z"})
	write(map[string]string{"data/a/x.txt": "x", "z/z/z": "z"})
	write(map[string]string{"#a.go": "1", "Name.go": "2", "A/a.go": "3", "é ñ.txt": "4", "'a'": "5"})
	write(map[string]string{"#a.go": "2", "name.go": "2", "a/a.go": "3"})
	if runtime.GOOS != "windows" {
		write(map[string]string{"a\nb": "1", "\"a\"": "2", "b\r": "4", "a\\nb": "5"})
		write(map[string]string{"a\nb": "2"})
	}
	if runtime.GOOS == "linux" { // others want UTF-8
		write(map[string]string{"\xff": "1", "\uFFFD": "2"})
		write(map[string]string{"\xff": "2"})
	}

	// What is in the place of a directory, or in it, can be of somebody.
	write(map[string]string{"data/x.txt": "x"})
	mine := filepath.Join(dir, "data", "mine.txt")
	if err := os.WriteFile(mine, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if changes, err := newTree(dir, map[string]string{"data": "a file"}).write(false); err == nil || !strings.Contains(err.Error(), "mine.txt is there") {
		t.Errorf("a file in the place of a directory: %q, %v", changes, err)
	}
	if changes, err := newTree(dir, map[string]string{"data/mine.txt/x": "x"}).write(false); err == nil || !strings.Contains(err.Error(), "mine.txt is there") {
		t.Errorf("a directory in the place of a file: %q, %v", changes, err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error(err)
	}
}

// TestWriteTreeOrder checks that the packages of the copy are never without a go.mod.
func TestWriteTreeOrder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "out")
	first := newTree(dir, map[string]string{"a.go": "", "go.mod": "", "x/a.go": "", "x/go.mod": ""})
	u, err := first.compare(nil)
	if want := []string{"go.mod", "x/go.mod", "a.go", "x/a.go"}; err != nil || !slices.Equal(u.write, want) {
		t.Errorf("writes %q, %v, want %q", u.write, err, want)
	}
	if _, err := first.write(false); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	u, err = newTree(dir, map[string]string{"y.go": "", "y/go.mod": ""}).compare(root)
	if want := []string{"x/a.go", "a.go", "x/go.mod", "go.mod"}; err != nil || !slices.Equal(u.remove, want) {
		t.Errorf("removes %q, %v, want %q", u.remove, err, want)
	}
}

// TestWriteTreeModes checks that the copy of a program can run.
func TestWriteTreeModes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there are no such permissions")
	}
	top := t.TempDir()
	dir, script := filepath.Join(top, "out"), filepath.Join(top, "script")
	tr := newTree(dir, nil)
	tr.files["script"] = treeFile{from: script}
	for _, mode := range []fs.FileMode{0o600, 0o755, 0o444} {
		os.Remove(script)
		if err := os.WriteFile(script, nil, mode); err != nil {
			t.Fatal(err)
		}
		for _, want := range []int{1, 0} {
			if changes, err := tr.write(want == 0); err != nil || len(changes) != want {
				t.Errorf("%v: changes %q, %v", mode, changes, err)
			}
		}
		info, err := os.Stat(filepath.Join(dir, "script"))
		if err != nil || info.Mode()&0o300 != mode&0o100|0o200 {
			t.Errorf("%v: the copy has %v, %v", mode, info.Mode(), err)
		}
	}
}

// TestWriteTreeLinks checks that nothing is written or removed outside of the directory.
func TestWriteTreeLinks(t *testing.T) {
	top := t.TempDir()
	dir, outside := filepath.Join(top, "out"), filepath.Join(top, "outside")
	for _, d := range []string{dir, outside} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(outside, "keep.go")
	for file, text := range map[string]string{keep: "keep", filepath.Join(dir, manifestName): "link/keep.go\n../outside/keep.go\n" + filepath.ToSlash(keep) + "\n"} {
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	// A link in the place of a file of goty is not a way to write in another file.
	inside := filepath.Join(dir, "inside.go")
	if err := os.WriteFile(inside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := newTree(dir, map[string]string{"a.go": "a", "b.go": "b"}).write(false); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"a.go": "inside.go", "b.go": keep} {
		os.Remove(filepath.Join(dir, name))
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if changes, err := newTree(dir, map[string]string{"a.go": "keep", "b.go": "b2"}).write(false); err != nil || len(changes) != 2 {
		t.Errorf("changes %q, %v", changes, err)
	}
	for file, want := range map[string]string{inside: "keep", keep: "keep", filepath.Join(dir, "b.go"): "b2"} {
		if text, err := os.ReadFile(file); string(text) != want {
			t.Errorf("%s has %q, %v", file, text, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, manifestName), []byte("link/keep.go\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, files := range []map[string]string{{}, {"link/keep.go": "changed"}} {
		if changes, err := newTree(dir, files).write(false); len(changes) > 0 {
			t.Errorf("changes %q, %v", changes, err)
		}
		if text, err := os.ReadFile(keep); string(text) != "keep" {
			t.Fatalf("the file outside has %q, %v", text, err)
		}
	}
}

func TestIsIn(t *testing.T) {
	for _, tt := range []struct {
		dir, file string
		want      bool
	}{
		{"/a/b", "/a/b", true},
		{"/a/b", "/a/b/c/d", true},
		{"/a/b", "/a/bc", false},
		{"/a/b", "/a", false},
		{"/a/b", "/a/b/..c", true},
	} {
		if got := isIn(filepath.FromSlash(tt.dir), filepath.FromSlash(tt.file)); got != tt.want {
			t.Errorf("isIn(%s, %s) = %v", tt.dir, tt.file, got)
		}
	}
}

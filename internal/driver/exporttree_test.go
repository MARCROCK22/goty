package driver

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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
	// written over.
	if err := os.Remove(filepath.Join(dir, "d.go")); err != nil {
		t.Fatal(err)
	}
	write(false, map[string]string{"a.go": "a2"}, "same.go (removed)")
	if _, err := newTree(dir, map[string]string{"a.go": "a3", "notes.txt": "goty's"}).write(false); err == nil || !strings.Contains(err.Error(), "goty export did not write it") {
		t.Errorf("writing over a file: %v", err)
	}
	if got := read("notes.txt") + read("a.go"); got != "minea2" {
		t.Errorf("after the error, the files have %q", got)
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

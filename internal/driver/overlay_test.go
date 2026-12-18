package driver

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"goty/internal/transpile"
)

// writeTree creates the given files (path -> content) under dir.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func goBinary(t *testing.T) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go command not found")
	}
	return goBin
}

func readOverlay(t *testing.T, ov *overlay) map[string]string {
	t.Helper()
	data, err := os.ReadFile(ov.path)
	if err != nil {
		t.Fatal(err)
	}
	var o overlayJSON
	if err := json.Unmarshal(data, &o); err != nil {
		t.Fatal(err)
	}
	return o.Replace
}

func TestFindGotyFilesSkipsWhatGoSkips(t *testing.T) {
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":                  "module example.com/m\n",
		"main.goty":               "",
		"pkg/a.goty":              "",
		"pkg/deep/b_test.goty":    "",
		"pkg/c.go":                "",
		"pkg/notes.txt":           "",
		"_hidden/x.goty":          "",
		".git/y.goty":             "",
		"testdata/z.goty":         "",
		"vendor/v/w.goty":         "",
		"nested/go.mod":           "module example.com/nested\n",
		"nested/n.goty":           "",
		"pkg/_ignored.goty":       "",
		"pkg/.dotfile.goty":       "",
		"pkg/dir.goty/inside.txt": "",
	})
	files := make(map[string]bool)
	if err := findGotyFiles(root, files); err != nil {
		t.Fatal(err)
	}
	var got []string
	for f := range files {
		rel, _ := filepath.Rel(root, f)
		got = append(got, filepath.ToSlash(rel))
	}
	sort.Strings(got)
	want := []string{"main.goty", "pkg/a.goty", "pkg/deep/b_test.goty"}
	if !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}

func TestPrepareOverlayTranslatesModuleFiles(t *testing.T) {
	goBin := goBinary(t)
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.21\n",
		"main.goty":    "package main\n\nfunc main() {}\n",
		"lib/lib.goty": "\xEF\xBB\xBFpackage lib\n",
		"lib/plain.go": "package lib\n",
	})
	inv := parse("build", []string{"./..."})
	ov, err := prepareOverlay(goBin, filepath.Join(root, "lib"), inv, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if ov == nil {
		t.Fatal("got no overlay, want one for the two .goty files")
	}
	defer ov.remove()

	replace := readOverlay(t, ov)
	if len(replace) != 2 {
		t.Fatalf("overlay has %d entries, want 2: %v", len(replace), replace)
	}
	for _, name := range []string{"main", "lib/lib"} {
		gotyPath := filepath.Join(root, filepath.FromSlash(name)+".goty")
		goPath := filepath.Join(root, filepath.FromSlash(name)+".go")
		translated, ok := replace[goPath]
		if !ok {
			t.Errorf("overlay has no entry for %s", goPath)
			continue
		}
		got, err := os.ReadFile(translated)
		if err != nil {
			t.Fatal(err)
		}
		src, _ := os.ReadFile(gotyPath)
		want, _ := transpile.File(gotyPath, src)
		if string(got) != string(want) {
			t.Errorf("translation of %s:\n got %q\nwant %q", gotyPath, got, want)
		}
	}

	dir := ov.dir
	ov.remove()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("remove left %s behind (stat error: %v)", dir, err)
	}
}

func TestPrepareOverlayNothingToDo(t *testing.T) {
	goBin := goBinary(t)
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.21\n",
		"main.go": "package main\n\nfunc main() {}\n",
	})
	ov, err := prepareOverlay(goBin, root, parse("build", []string{"."}), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if ov != nil {
		ov.remove()
		t.Fatal("got an overlay for a module without .goty files")
	}
}

func TestPrepareOverlayFileArgOutsideModule(t *testing.T) {
	goBin := goBinary(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"hello.goty": "package main\n\nfunc main() {}\n"})
	ov, err := prepareOverlay(goBin, dir, parse("run", []string{"hello.goty"}), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if ov == nil {
		t.Fatal("got no overlay")
	}
	defer ov.remove()
	if _, ok := readOverlay(t, ov)[filepath.Join(dir, "hello.go")]; !ok {
		t.Errorf("overlay has no entry for hello.go")
	}
}

func TestPrepareOverlayErrors(t *testing.T) {
	goBin := goBinary(t)
	tests := []struct {
		name    string
		files   map[string]string
		cmdline []string
		wantErr string
	}{
		{
			name:    "go and goty file with the same name",
			files:   map[string]string{"go.mod": "module example.com/m\n", "a.goty": "package m\n", "a.go": "package m\n"},
			cmdline: []string{"build", "."},
			wantErr: "both a.goty and a.go exist",
		},
		{
			name:    "missing file argument",
			files:   map[string]string{"x.txt": ""},
			cmdline: []string{"run", "nope.goty"},
			wantErr: "stat nope.goty: no such file or directory",
		},
		{
			name:    "directory as file argument",
			files:   map[string]string{"dir.goty/x.txt": ""},
			cmdline: []string{"run", "dir.goty"},
			wantErr: "dir.goty is not a regular file",
		},
		{
			name: "user overlay replaces a translated path",
			files: map[string]string{
				"go.mod":   "module example.com/m\n",
				"a.goty":   "package m\n",
				"ov.json":  `{"Replace": {"a.go": "other.go"}}`,
				"other.go": "package m\n",
			},
			cmdline: []string{"build", "-overlay=ov.json", "."},
			wantErr: "-overlay file also replaces a.go, the translation of a.goty",
		},
		{
			name:    "unreadable user overlay",
			files:   map[string]string{"go.mod": "module example.com/m\n", "a.goty": "package m\n"},
			cmdline: []string{"build", "-overlay=missing.json", "."},
			wantErr: "reading -overlay file",
		},
		{
			name:    "invalid user overlay",
			files:   map[string]string{"go.mod": "module example.com/m\n", "a.goty": "package m\n", "ov.json": "{"},
			cmdline: []string{"build", "-overlay=ov.json", "."},
			wantErr: "parsing -overlay file ov.json",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTree(t, dir, tt.files)
			ov, err := prepareOverlay(goBin, dir, parse(tt.cmdline[0], tt.cmdline[1:]), os.Environ())
			if ov != nil {
				ov.remove()
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestPrepareOverlayMergesUserOverlay(t *testing.T) {
	goBin := goBinary(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"go.mod":      "module example.com/m\n",
		"a.goty":      "package m\n",
		"b.go":        "package m\n",
		"b_alt.go.in": "package m\n\nvar Alt = true\n",
		"ov.json":     `{"Replace": {"b.go": "b_alt.go.in", "gone.go": ""}}`,
	})
	ov, err := prepareOverlay(goBin, dir, parse("build", []string{"-overlay", "ov.json", "."}), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	defer ov.remove()
	replace := readOverlay(t, ov)
	if got, want := replace[filepath.Join(dir, "b.go")], filepath.Join(dir, "b_alt.go.in"); got != want {
		t.Errorf("user entry b.go -> %q, want %q", got, want)
	}
	if got, ok := replace[filepath.Join(dir, "gone.go")]; !ok || got != "" {
		t.Errorf("user deletion entry gone.go -> %q (present %v), want empty", got, ok)
	}
	if _, ok := replace[filepath.Join(dir, "a.go")]; !ok {
		t.Errorf("overlay has no entry for a.go")
	}
}

func TestDisplayPath(t *testing.T) {
	sep := string(filepath.Separator)
	dir := sep + filepath.Join("work", "proj")
	tests := map[string]string{
		filepath.Join(dir, "a.goty"):           "a.goty",
		filepath.Join(dir, "sub", "b.goty"):    filepath.Join("sub", "b.goty"),
		sep + filepath.Join("other", "c.goty"): sep + filepath.Join("other", "c.goty"),
	}
	for in, want := range tests {
		if got := displayPath(dir, in); got != want {
			t.Errorf("displayPath(%q, %q) = %q, want %q", dir, in, got, want)
		}
	}
}

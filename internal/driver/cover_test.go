package driver

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"goty/internal/srcmap"
	"goty/internal/transpile"
)

func TestRunToolBadArguments(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"dir", "0"},
		{"dir", "x", "cover"},
		{"dir", "-1", "cover"},
		{"dir", "1", "cover"}, // the user's command, and no tool
	} {
		var stderr bytes.Buffer
		if code := runTool(args, nil, &stderr, &stderr); code != 1 || !strings.HasPrefix(stderr.String(), "cover: goty: ") {
			t.Errorf("runTool(%q) = %d, %s", args, code, &stderr)
		}
	}
}

// TestCoverSources checks what the toolexec mode reads back from the files
// that coverWith writes: the translation without its //line directive, and the
// positions of its offsets in the .goty file.
func TestCoverSources(t *testing.T) {
	goty := filepath.Join(t.TempDir(), "a.goty")
	virtual := goName(goty)
	const src = "package a\n\nfunc f() {\n\tx? // why\n}\n"
	x := strings.Index(src, "x?")
	out, m, err := srcmap.Apply([]byte(src), []srcmap.Edit{
		{New: transpile.LineDirective(goty)},
		{Start: x, End: x + 2, New: "x\n\ty"},
	})
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	ov := &overlay{dir: dir, files: []translated{{
		goty:   goty,
		source: goty,
		text:   []byte(src),
		result: &transpile.Result{Go: out, Map: m},
		path:   filepath.Join(dir, "0_a.go"),
	}}}
	overlayData, err := json.Marshal(overlayJSON{Replace: map[string]string{
		virtual: ov.files[0].path,
		goName(filepath.Join(filepath.Dir(goty), "user.goty")): filepath.Join(filepath.Dir(goty), "elsewhere.go"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{
		ov.files[0].path:                out,
		filepath.Join(dir, overlayName): overlayData,
	} {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	inv := parse("test", []string{"-cover", "-toolexec", "wrap 'a b'"})
	if err := ov.coverWith(inv, nil); err != nil {
		t.Fatal(err)
	}

	// goty is the toolexec command, and has the user's.
	command, err := splitQuoted(*inv.toolexec)
	if err != nil || len(command) != 6 || !slices.Equal(command[1:], []string{toolexecCommand, dir, "2", "wrap", "a b"}) {
		t.Errorf("-toolexec=%s (%q, %v)", *inv.toolexec, command, err)
	}

	other := filepath.Join(filepath.Dir(goty), "user.go")
	if s, err := readCoverSources(dir, []string{"-mode", "set", other}); s != nil || err != nil {
		t.Errorf("sources without translations: %v, %v", s, err)
	}
	sources, err := readCoverSources(dir, []string{"-mode", "set", virtual, other})
	if err != nil || len(sources) != 1 {
		t.Fatalf("sources: %v, %v", sources, err)
	}
	s, err := sources.get(virtual)
	if err != nil {
		t.Fatal(err)
	}
	if want := "package a\n\nfunc f() {\n\tx\n\ty // why\n}\n"; string(s.Content) != want {
		t.Errorf("content:\n%s\nwant:\n%s", s.Content, want)
	}
	if s.Name != goty || s.LineName != goty {
		t.Errorf("names %s and %s, want %s", s.Name, s.LineName, goty)
	}
	for _, tt := range []struct {
		at           string
		line, column int
	}{
		{"package", 1, 1},
		{"func", 3, 1},
		{"{", 3, 10},
		{"x", 4, 2},
		{"y", 4, 2}, // generated: where what it replaces starts
		{"// why", 4, 5},
		{"}", 5, 1},
	} {
		if line, column := s.Position(strings.Index(string(s.Content), tt.at)); line != tt.line || column != tt.column {
			t.Errorf("position of %q: %d:%d, want %d:%d", tt.at, line, column, tt.line, tt.column)
		}
	}
	if line, column := s.Position(len(s.Content)); line != 6 || column != 1 {
		t.Errorf("position of the end: %d:%d, want 6:1", line, column)
	}
}

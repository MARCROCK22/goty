package driver

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFindGo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses symbolic links and executables without .exe")
	}
	root := t.TempDir()
	mkexe := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	self := filepath.Join(root, "bin", "goty")
	mkexe(self)
	selfInfo, err := os.Stat(self)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")   // go is a symbolic link to goty
	hard := filepath.Join(root, "hard")   // go is a hard link to goty
	real := filepath.Join(root, "real")   // go is another program
	empty := filepath.Join(root, "empty") // no go
	for _, dir := range []string{link, hard, empty} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(self, filepath.Join(link, "go")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(self, filepath.Join(hard, "go")); err != nil {
		t.Fatal(err)
	}
	mkexe(filepath.Join(real, "go"))
	list := func(dirs ...string) string { return strings.Join(dirs, string(os.PathListSeparator)) }
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	relReal, err := filepath.Rel(wd, real)
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		path string
		want string // "" for not found
	}{
		{list(link, hard, empty, real), filepath.Join(real, "go")},
		{list(real, link), filepath.Join(real, "go")},
		{list(link, hard), ""},
		{list(relReal, link), ""}, // relative: ignored, as by exec.LookPath
		{"", ""},
	} {
		got, err := findGo(tt.path, selfInfo)
		if tt.want == "" {
			if !errors.Is(err, exec.ErrNotFound) {
				t.Errorf("findGo(%q) = %q, %v; want ErrNotFound", tt.path, got, err)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("findGo(%q) = %q, %v; want %q", tt.path, got, err, tt.want)
		}
	}
}

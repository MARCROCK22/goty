package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestLinkedDirectory checks the commands in a project that is reached through a
// symbolic link, from a shell that is in it and with -C.
func TestLinkedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need a privilege")
	}
	base := t.TempDir()
	link := filepath.Join(base, "link")
	proj := filepath.Join(base, "real", "proj")
	if err := os.MkdirAll(filepath.Join(proj, "sub"), 0o777); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(proj, "go.mod"), "module example.com/p\n\ngo 1.27\n")
	writeFile(t, filepath.Join(proj, "main.gty"), `package main

import "example.com/p/sub"

func main() { x := if true { 1 } else { 2 }; println(x + sub.N) }
`)
	writeFile(t, filepath.Join(proj, "sub", "s.gty"), "package sub\n\nvar N = if true { 1 } else { 2 }\n")
	if err := os.Symlink(filepath.Join(base, "real"), link); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(link, "proj")
	for _, tt := range []struct {
		dir, args, want string
	}{
		{inside, "run .", "2\n"},
		{inside, "run main.gty", "2\n"},
		{inside, "vet ./...", ""},
		{inside, "fmt -l ./...", "main.gty\nsub/s.gty\n"},
		{inside, "export main.gty", "main.go\n"},
		{inside, "export ./...", "main.go\nsub/s.go\n"},
		{base, "run -C link/proj .", "2\n"},
		{base, "run -C link/proj main.gty", "2\n"},
		{base, "run -C " + inside + " main.gty", "2\n"},
		{base, "run -C link/../real/proj main.gty", "2\n"},
		{base, "vet -C link/proj ./...", ""},
		{base, "fmt -C link/proj -l ./...", "main.gty\nsub/s.gty\n"},
		{base, "export -C link/proj main.gty", "main.go\n"},
		{base, "export -C link/proj ./...", "main.go\nsub/s.go\n"},
	} {
		// A shell says in PWD how it got to the directory.
		got, code := run(t, tt.dir, []string{"PWD=" + tt.dir}, gotyBin, strings.Fields(tt.args)...)
		if got != tt.want || code != 0 {
			t.Errorf("in %s, goty %s: exit code %d\ngot:\n%s\nwant:\n%s", tt.dir, tt.args, code, got, tt.want)
		}
		// The exported files would be there twice, with the .gty ones.
		for _, name := range []string{"main.go", "sub/s.go"} {
			if err := os.Remove(filepath.Join(proj, name)); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
	}
}

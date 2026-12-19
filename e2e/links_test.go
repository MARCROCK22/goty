package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

// TestProjectLink checks that the .gty files of a project are found if its directory is
// reached by a link.
func TestProjectLink(t *testing.T) {
	top := t.TempDir()
	writeTree(t, top, map[string]string{
		"real/go.mod":      "module example.com/m\n\ngo 1.21\n",
		"real/main.go":     "package main\n\nimport \"example.com/m/lib\"\n\nfunc main() { println(lib.Pick(true)) }\n",
		"real/lib/lib.gty": "package lib\n\nfunc Pick(c bool) string { return if c { \"ok\" } else { \"\" } }\n",
	})
	link := filepath.Join(top, "link")
	if err := os.Symlink("real", link); err != nil {
		t.Skip(err)
	}
	for _, dir := range []string{link, filepath.Join(link, "lib")} {
		if out, code := run(t, dir, []string{"PWD=" + dir}, gotyBin, "run", "example.com/m"); out != "ok\n" || code != 0 {
			t.Errorf("goty run in %s: exit code %d\n%s", dir, code, out)
		}
	}
	if out, code := run(t, link, []string{"PWD=" + link}, gotyBin, "export", "-check", "./..."); out != filepath.Join("lib", "lib.go")+" is missing\n" || code != 1 {
		t.Errorf("goty export -check: exit code %d\n%s", code, out)
	}
}

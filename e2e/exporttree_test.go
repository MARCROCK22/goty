package e2e

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeTree writes files, by their names with slashes, in dir.
func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, text)
	}
}

// treeNames returns the names of the files in dir, with slashes.
func treeNames(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			names = append(names, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// TestExportTree checks which files goty export -o copies, and that go builds them.
func TestExportTree(t *testing.T) {
	const (
		mod = "module example.com/m\n\ngo 1.21\n"
		lib = "package lib\n\n// Pick returns a or b.\nfunc Pick(c bool, a, b string) string { return if c { a } else { b } }\n"
	)
	use := func(path string) string {
		return "package main\n\nimport lib " + `"` + path + `"` + "\n\nfunc main() { println(lib.Pick(true, \"ok\", \"\")) }\n"
	}
	for _, test := range []struct {
		name  string
		dir   string // where the command runs, "" for the first directory
		files map[string]string
		git   bool     // it is in a repository
		args  []string // besides -o
		env   []string
		out   string   // the directory of the copy, "" for dist in dir
		want  []string // the files of the copy
		texts map[string]string
		in    string // the directory of the main package, in the copy
	}{
		{
			name: "git",
			git:  true,
			files: map[string]string{
				"go.mod": mod, "main.go": use("example.com/m/lib"), "lib/lib.gty": lib,
				".gitignore": "*.log\n/build/\n/page/gen.txt\n/dist/\n", "a.log": "", "build/out.txt": "", "notes.txt": "",
				// go needs these.
				"build/gen/gen.go": "package gen\n",
				"page/page.gty":    "package page\n\nimport _ \"embed\"\n\n//go:embed gen.txt\nvar Gen string\n", "page/gen.txt": "gen",
				"page/template.gty": "package page\n\nvar Other = if Gen == \"\" { 1 } else { 2 }\n",
			},
			want: []string{"build/gen/gen.go", "go.mod", "lib/lib.go", "main.go", "notes.txt", "page/gen.txt", "page/page.go", "page/template.go"},
		},
		{
			name: "no git",
			files: map[string]string{
				"go.mod": mod, "go.sum": "", "main.go": use("example.com/m/lib"), "lib/lib.gty": lib, "lib/lib_windows.gty": "package lib\n\nconst Name = \"w\"\n",
				"lib/testdata/x.gty": "not goty", "lib/lib_test.gty": "package lib\n\nimport \"testing\"\n\nfunc TestPick(t *testing.T) { _ = if t != nil { 1 } else { 2 } }\n",
				"sub/go.mod": "module example.com/sub\n", "sub/sub.gty": "package sub",
			},
			want: []string{"go.mod", "go.sum", "lib/lib.go", "lib/lib_test.go", "lib/lib_windows.go", "lib/testdata/x.gty", "main.go"},
		},
		{
			name: "subdirectory",
			dir:  "cmd/tool",
			files: map[string]string{
				"go.mod": mod, "cmd/tool/main.gty": strings.ReplaceAll(use("example.com/m/lib"), "\"ok\"", "$\"o{\"k\"}\""), "lib/lib.gty": lib,
			},
			out:  "out/go",
			want: []string{"cmd/tool/main.go", "go.mod", "lib/lib.go"},
			in:   "cmd/tool",
		},
		{
			name: "an embedded .gty file",
			files: map[string]string{
				"go.mod":   mod,
				"main.gty": "package main\n\nimport _ \"embed\"\n\n//go:embed main.gty\nvar source string\n\nfunc main() { println(if len(source) > 10 { \"ok\" } else { source }) }\n",
			},
			want: []string{"go.mod", "main.go", "main.gty"},
		},
		{
			name: "replaced modules",
			dir:  "app",
			files: map[string]string{
				"app/go.mod":    mod + "\nrequire (\n\texample.com/in v0.0.0\n\texample.com/lib v1.2.3\n)\n\nreplace (\n\texample.com/in => ./in\n\texample.com/lib v1.2.3 => ../lib\n)\n",
				"app/main.go":   "package main\n\nimport (\n\t\"example.com/in\"\n\t\"example.com/lib\"\n)\n\nfunc main() { println(lib.Text[:1] + in.Text) }\n",
				"app/a.gty":     "package main\n\nvar _ = if true { 1 } else { 2 }\n",
				"app/in/go.mod": "module example.com/in\n", "app/in/in.go": "package in\n\nconst Text = \"k\"\n", "app/in/other/go.mod": "module other\n",
				"lib/go.mod": "module example.com/lib\n", "lib/lib.go": "package lib\n\nconst Text = \"ok\"\n", "lib/README.md": "",
			},
			want: []string{"_modules/example.com/lib/README.md", "_modules/example.com/lib/go.mod", "_modules/example.com/lib/lib.go", "a.go", "go.mod", "in/go.mod", "in/in.go", "main.go"},
			texts: map[string]string{
				"go.mod": mod + "\nrequire (\n\texample.com/in v0.0.0\n\texample.com/lib v1.2.3\n)\n\nreplace (\n\texample.com/in => ./in\n\texample.com/lib v1.2.3 => ./_modules/example.com/lib\n)\n",
			},
		},
		{
			name: "workspace",
			dir:  "ws",
			files: map[string]string{
				"ws/go.work": "go 1.21\n\nuse (\n\t./app\n\t../lib\n)\n\nreplace example.com/x => ../x\n", "ws/README.md": "",
				"ws/app/go.mod": mod + "\nrequire example.com/x v0.0.0\n", "ws/app/main.gty": use("example.com/lib") + "\nvar _ = if true { 1 } else { 2 }\n", "ws/app/x.go": "package main\n\nimport _ \"example.com/x\"\n",
				"lib/go.mod": "module example.com/lib\n\ngo 1.21\n", "lib/lib.gty": lib,
				"x/go.mod": "module example.com/x\n\ngo 1.21\n", "x/x.go": "package x\n",
			},
			want:  []string{"_modules/example.com/x/go.mod", "_modules/example.com/x/x.go", "_modules/lib/go.mod", "_modules/lib/lib.go", "app/go.mod", "app/main.go", "app/x.go", "go.work"},
			texts: map[string]string{"go.work": "go 1.21\n\nuse (\n\t./_modules/lib\n\t./app\n)\n\nreplace example.com/x => ./_modules/example.com/x\n"},
			in:    "app",
		},
		{
			name: "one module of a workspace",
			dir:  "ws/app",
			env:  []string{"GOWORK=off"},
			files: map[string]string{
				"ws/go.work": "go 1.21\n\nuse (\n\t./app\n\t./lib\n)\n", "ws/lib/go.mod": "module example.com/lib\n", "ws/lib/lib.go": "package lib\n",
				"ws/app/go.mod": mod, "ws/app/main.gty": "package main\n\nfunc main() { println(if true { \"ok\" } else { \"\" }) }\n",
			},
			want: []string{"go.mod", "main.go"},
		},
		{
			name: "vendor",
			files: map[string]string{
				"go.mod":  mod + "\nrequire example.com/lib v1.2.3\n\nreplace example.com/lib => ../lib\n",
				"main.go": "package main\n\nimport \"example.com/lib\"\n\nfunc main() { println(lib.Text) }\n", "a.gty": "package main\n\nvar _ = if true { 1 } else { 2 }\n",
				"vendor/modules.txt":            "# example.com/lib v1.2.3 => ../lib\n## explicit\nexample.com/lib\n# example.com/lib => ../lib\n",
				"vendor/example.com/lib/lib.go": "package lib\n\nconst Text = \"ok\"\n",
			},
			want: []string{"a.go", "go.mod", "main.go", "vendor/example.com/lib/lib.go", "vendor/modules.txt"},
		},
		{
			name: "-modfile",
			args: []string{"-modfile=other.mod"},
			files: map[string]string{
				"go.mod": "module example.com/m\n\nrequire example.com/none v1.0.0\n", "other.mod": mod, "other.sum": "",
				"main.gty": "package main\n\nfunc main() { println(if true { \"ok\" } else { \"\" }) }\n",
			},
			want:  []string{"go.mod", "go.sum", "main.go", "other.mod", "other.sum"},
			texts: map[string]string{"go.mod": mod},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			top := t.TempDir()
			writeTree(t, top, test.files)
			if test.git {
				if out, code := run(t, top, nil, "git", "init", "-q"); code != 0 {
					t.Skipf("git: %s", out)
				}
				run(t, top, nil, "git", "add", "main.go")
			}
			dir := filepath.Join(top, filepath.FromSlash(test.dir))
			if test.out == "" {
				test.out = "dist"
			}
			copied := filepath.Join(dir, filepath.FromSlash(test.out))
			args := append([]string{"export", "-o", test.out}, test.args...)
			out, code := run(t, dir, test.env, gotyBin, args...)
			if lines := strings.Count(out, "\n"); code != 0 || lines != len(test.want) {
				t.Fatalf("goty export -o: exit code %d\n%s", code, out)
			}
			names := treeNames(t, copied)
			if names = slices.DeleteFunc(names, func(name string) bool { return name == ".goty-export" }); !slices.Equal(names, test.want) {
				t.Errorf("the files are\n%q\nwant\n%q", names, test.want)
			}
			for _, name := range slices.Sorted(maps.Keys(test.texts)) {
				text, err := os.ReadFile(filepath.Join(copied, filepath.FromSlash(name)))
				if err != nil || strings.ReplaceAll(string(text), "\r\n", "\n") != test.texts[name] {
					t.Errorf("%s:\n%s\n%v\nwant\n%s", name, text, err, test.texts[name])
				}
			}
			for _, again := range [][]string{args, append(slices.Clone(args), "-check")} {
				if out, code := run(t, dir, test.env, gotyBin, again...); out != "" || code != 0 {
					t.Errorf("goty %s again: exit code %d\n%s", strings.Join(again, " "), code, out)
				}
			}

			// The copy does not need anything of the project, nor is it in its packages.
			in := filepath.Join(dir, filepath.FromSlash(test.in)) // a workspace can have no packages in its directory
			if _, err := os.Stat(in); err != nil {
				in = dir
			}
			if list, code := run(t, in, test.env, gotyBin, append([]string{"list"}, append(test.args, "./...")...)...); code != 0 || strings.Contains(list, "dist") {
				t.Errorf("goty list: exit code %d\n%s", code, list)
			}
			moved := filepath.Join(t.TempDir(), "moved")
			if err := os.Rename(copied, moved); err != nil {
				t.Fatal(err)
			}
			main := filepath.Join(moved, filepath.FromSlash(test.in))
			if out, code := run(t, main, nil, "go", "run", "."); out != "ok\n" || code != 0 {
				t.Errorf("go run: exit code %d\n%s", code, out)
			}
			if out, code := run(t, main, nil, "go", "vet", "./..."); code != 0 {
				t.Errorf("go vet: exit code %d\n%s", code, out)
			}
		})
	}
}

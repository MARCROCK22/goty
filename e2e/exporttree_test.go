package e2e

import (
	"fmt"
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
		links map[string]string // by name, with what they say
		in    string            // the directory of the main package, in the copy
		build [][]string        // environments to build all the packages of the copy
	}{
		{
			name: "git",
			git:  true,
			files: map[string]string{
				"go.mod": mod, "main.go": use("example.com/m/lib"), "lib/lib.gty": lib,
				".gitignore": "*.log\n/build/\n/page/gen.txt\n/dist/\n", "a.log": "", "build/out.txt": "", "notes.txt": "",
				"build/gen/gen.go": "package gen\n", "build/gen/other.gty": "package gen\n\nvar x int = if true { \"\" } else { 1 }\n", // nothing imports it
				// go needs this one.
				"page/page.gty": "package page\n\nimport _ \"embed\"\n\n//go:embed gen.txt\nvar Gen string\n", "page/gen.txt": "gen",
				"page/template.gty": "package page\n\nvar Other = if Gen == \"\" { 1 } else { 2 }\n",
			},
			want: []string{"go.mod", "lib/lib.go", "main.go", "notes.txt", "page/gen.txt", "page/page.go", "page/template.go"},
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
		{
			name: "packages that go leaves out of ./...",
			git:  true,
			files: map[string]string{
				"go.mod": "module example.com/m\n\ngo 1.25\n\nignore ./extra\n", "main.go": use("example.com/m/extra"), "main_windows.go": "package main\n\nimport _ \"example.com/m/win\"\n",
				".gitignore": "gen.go\ngen.txt\n", "extra/extra.gty": lib, "extra/gen.go": "package lib\n",
				"win/w_windows.gty": "package win\n\nimport _ \"embed\"\n\n//go:embed .cfg\nvar X string\n\n//go:embed gen.txt\nvar Z string\n\nvar Y = if X == \"\" { 1 } else { 2 }\n", "win/.cfg": "", "win/gen.txt": "", "win/.other": "",
				"data/d_windows.go": "package data\n\nimport _ \"embed\"\n\n//go:embed .cfg\nvar X string\n", "data/.cfg": "", "data/d.gty": "package data\n",
				"tagged/t_test.gty": "//go:build integration\n\npackage tagged\n\nvar x = if true { 1 } else { 2 }\n", "gen/main.gty": "//go:build ignore\n\npackage main\n\nfunc main() { println(if true { 1 } else { 2 }) }\n",
			},
			want: []string{
				"data/.cfg", "data/d.go", "data/d_windows.go", "extra/extra.go", "extra/gen.go", "gen/main.go", "go.mod", "main.go", "main_windows.go",
				"tagged/t_test.go", "win/.cfg", "win/gen.txt", "win/w_windows.go",
			},
			build: [][]string{{"GOOS=windows"}},
		},
		{
			name:  "a directory that go skips",
			dir:   "_examples/a...b",
			files: map[string]string{"_examples/a...b/go.mod": mod, "_examples/a...b/main.go": use("example.com/m/lib"), "_examples/a...b/lib/lib.gty": lib},
			want:  []string{"go.mod", "lib/lib.go", "main.go"},
		},
		{
			name: "testdata",
			files: map[string]string{
				"go.mod": mod, "main.go": use("example.com/m/lib"), "lib/lib.gty": lib, "go.work": "go 1.21\n\nuse .\n", "sub/go.work": "go 1.21\n",
				"testdata/mod/go.mod": "module x\n", "testdata/mod/.hidden": "", "testdata/go.work": "", "lib/testdata/.git/config": "", "lib/.hidden/x": "",
			},
			env:  []string{"GOWORK=off"},
			want: []string{"go.mod", "lib/lib.go", "lib/testdata/.git/config", "main.go", "sub/go.work", "testdata/go.work", "testdata/mod/.hidden", "testdata/mod/go.mod"},
		},
		{
			name: "links",
			dir:  "m",
			files: map[string]string{
				"m/go.mod":    mod + "\nrequire example.com/lib v1.2.3\n\nreplace example.com/lib => ../link\n",
				"m/main.go":   "package main\n\nimport (\n\t\"example.com/lib\"\n\t\"example.com/m/alias\"\n)\n\nfunc main() { println(lib.Text[:1] + real.Text) }\n",
				"m/a.gty":     "package main\n\nvar _ = if true { 1 } else { 2 }\n",
				"real/r.go":   "package real\n\nconst Text = \"k\"\n",
				"real2/r2.go": "package real2\n",
				"lib/go.mod":  "module example.com/lib\n", "lib/lib.go": "package lib\n\nconst Text = \"ok\"\n",
			},
			links: map[string]string{"link": "lib", "m/alias": "../real", "m/none": "../none", "m/file.txt": "../real/r.go", "real/two": "../real2"},
			want:  []string{"_modules/example.com/lib/go.mod", "_modules/example.com/lib/lib.go", "a.go", "alias/r.go", "alias/two/r2.go", "file.txt", "go.mod", "main.go"},
		},
		{
			name: "links in git",
			git:  true,
			files: map[string]string{
				"go.mod": mod, "main.go": use("example.com/m/alias"), "a.gty": "package main\n\nvar _ = if true { 1 } else { 2 }\n", ".gitignore": "secret\n",
				"internal/real/r.go": "package lib\n\nfunc Pick(c bool, a, b string) string { return a }\n", "internal/real/secret": "",
			},
			links: map[string]string{"alias": "internal/real"},
			want:  []string{"a.go", "alias/r.go", "go.mod", "internal/real/r.go", "main.go"},
		},
		{
			name: "vendor with links",
			files: map[string]string{
				"go.mod":  mod + "\nrequire example.com/lib v1.2.3\n",
				"main.go": "package main\n\nimport \"example.com/lib\"\n\nfunc main() { println(lib.Text) }\n", "a.gty": "package main\n\nvar _ = if true { 1 } else { 2 }\n",
				"third/modules.txt": "# example.com/lib v1.2.3\n## explicit\nexample.com/lib\n",
				"lib/go.mod":        "module lib\n", "lib/lib.go": "package lib\n\nimport _ \"embed\"\n\n//go:embed .dir/text\nvar Text string\n", "lib/.dir/text": "ok",
			},
			links: map[string]string{"vendor": "third", "third/example.com/lib": "../../lib"},
			want: []string{
				"a.go", "go.mod", "main.go", "third/modules.txt",
				"vendor/example.com/lib/.dir/text", "vendor/example.com/lib/go.mod", "vendor/example.com/lib/lib.go", "vendor/modules.txt",
			},
		},
		{
			name: "vendor of a workspace",
			dir:  "ws",
			files: map[string]string{
				"ws/go.work":    "go 1.22\n\nuse (\n\t./app\n\t../more/ext\n)\n",
				"ws/app/go.mod": "module example.com/m\n\ngo 1.22\n", "ws/app/main.gty": "package main\n\nimport \"example.com/ext\"\n\nfunc main() { println(if true { ext.Text() } else { \"\" }) }\n",
				"more/ext/go.mod": "module example.com/ext\n\ngo 1.22\n\nrequire example.com/z v0.0.0\n\nreplace example.com/z => ../z\n",
				"more/ext/ext.go": "package ext\n\nimport \"example.com/z\"\n\nfunc Text() string { return z.Text }\n",
				"more/z/go.mod":   "module example.com/z\n\ngo 1.22\n", "more/z/z.go": "package z\n\nconst Text = \"ok\"\n",
				"ws/vendor/modules.txt":        strings.ReplaceAll("## workspace\n# example.com/z v0.0.0 => DIR\n## explicit; go 1.22\nexample.com/z\n# example.com/z => DIR\n", "DIR", filepath.FromSlash("../more/z")),
				"ws/vendor/example.com/z/z.go": "package z\n\nconst Text = \"ok\"\n",
			},
			want: []string{"_modules/ext/ext.go", "_modules/ext/go.mod", "app/go.mod", "app/main.go", "go.work", "vendor/example.com/z/z.go", "vendor/modules.txt"},
			texts: map[string]string{
				"_modules/ext/go.mod": "module example.com/ext\n\ngo 1.22\n\nrequire example.com/z v0.0.0\n\nreplace example.com/z => ../../../more/z\n",
			},
			in: "app",
		},
		{
			name: "what packages need and git ignores",
			git:  true,
			files: map[string]string{
				".gitignore": "gen*\nsecret*\n",
				"go.mod":     mod, "main.go": "package main\n\nimport lib \"example.com/m/_lib\"\n\nfunc main() { println(lib.Pick(true, \"ok\", \"\")) }\n",
				"_lib/gen.go": "package lib\n\nimport \"example.com/m/.hidden/b\"\n\nfunc Pick(c bool, a, _ string) string { return b.Same(a) }\n", "_lib/secret.txt": "",
				".hidden/b/b.go": "package b\n\nfunc Same(s string) string { return s }\n", ".hidden/b/b_test.go": "package b\n\nimport _ \"example.com/m/.hidden/c\"\n", ".hidden/c/c.go": "package c\n", ".hidden/d/d.go": "package d\n",
				"a.gty": "package main\n\nvar _ = if true { 1 } else { 2 }\n", "a_test.go": "package main\n\nimport _ \"embed\"\n\n//go:embed a.gty\nvar _ string\n\n//go:embed gen.txt\nvar _ string\n", "gen.txt": "",
				"x_windows_test.go": "package main_test\n\nimport _ \"embed\"\n\n//go:embed all:data\nvar _ string\n", "data/.x/y": "", "data/gen": "", "data/.git/config": "", "data/m/go.mod": "", "data/m/gen": "", "data/secret.go": "package data\n",
				"gen_tool.go": "//go:build ignore\n\npackage main\n\nimport _ \"example.com/m/genlib\"\n", "genlib/lib.go": "package genlib\n", "gen_x.gty": "package main\n\nvar _ = if true { 1 } else { 2 }\n",
			},
			want: []string{
				".hidden/b/b.go", ".hidden/b/b_test.go", ".hidden/c/c.go", "_lib/gen.go", "a.go", "a.gty", "a_test.go", "data/.x/y", "data/gen", "data/secret.go",
				"gen.txt", "gen_x.go", "go.mod", "main.go", "x_windows_test.go",
			},
		},
		{
			name: "what a replaced module needs and git ignores",
			git:  true,
			dir:  "app",
			files: map[string]string{
				".gitignore":   "gen*\n",
				"app/go.mod":   mod + "\nrequire example.com/lib v1.2.3\n\nreplace example.com/lib => ../lib\n",
				"app/main.gty": "package main\n\nimport \"example.com/lib/text\"\n\nfunc main() { println(if true { text.Text } else { \"\" }) }\n",
				"lib/go.mod":   "module example.com/lib\n\ngo 1.21\n", "lib/text/text.go": "package text\n\nimport \"example.com/lib/gen\"\n\nconst Text = gen.Text\n", "lib/gen/gen.go": "package gen\n\nimport _ \"embed\"\n\n//go:embed .x\nvar X string\n\nconst Text = \"ok\"\n", "lib/gen/.x": "",
				"lib/gen/gen_test.go": "package gen\n\nimport _ \"example.com/lib/gen2\"\n", "lib/gen2/gen.go": "package gen2\n",
			},
			want: []string{"_modules/example.com/lib/gen/.x", "_modules/example.com/lib/gen/gen.go", "_modules/example.com/lib/go.mod", "_modules/example.com/lib/text/text.go", "go.mod", "main.go"},
		},
		{
			name: "vendor of a module in a workspace",
			dir:  "app",
			files: map[string]string{
				"app/go.work": "go 1.22\n\nuse (\n\t.\n\t../x\n)\n", "x/go.mod": "module example.com/x\n\ngo 1.22\n", "x/x.go": "package x\n",
				"app/go.mod":                        "module example.com/m\n\ngo 1.22\n\nrequire example.com/lib v1.2.3\n\nreplace example.com/lib => ../lib\n",
				"app/main.gty":                      "package main\n\nimport \"example.com/lib\"\n\nfunc main() { println(if true { lib.Text } else { \"\" }) }\n",
				"app/vendor/modules.txt":            "# example.com/lib v1.2.3 => ../lib\n## explicit; go 1.22\nexample.com/lib\n# example.com/lib => ../lib\n",
				"app/vendor/example.com/lib/lib.go": "package lib\n\nconst Text = \"old\"\n",
				"lib/go.mod":                        "module example.com/lib\n\ngo 1.22\n", "lib/lib.go": "package lib\n\nconst Text = \"ok\"\n",
			},
			want: []string{"_modules/example.com/lib/go.mod", "_modules/example.com/lib/lib.go", "_modules/x/go.mod", "_modules/x/x.go", "go.mod", "go.work", "main.go"},
		},
		{
			name: "vendor of a workspace without it",
			dir:  "app",
			env:  []string{"GOWORK=off"},
			files: map[string]string{
				"app/go.work": "go 1.22\n\nuse .\n", "app/vendor/modules.txt": "## workspace\n# example.com/lib v1.2.3 => ../lib\n## explicit; go 1.22\nexample.com/lib\n# example.com/lib => ../lib\n",
				"app/vendor/example.com/lib/lib.go": "package lib\n\nconst Text = \"old\"\n",
				"app/go.mod":                        "module example.com/m\n\ngo 1.22\n\nrequire example.com/lib v1.2.3\n\nreplace example.com/lib => ../lib\n",
				"app/main.gty":                      "package main\n\nimport \"example.com/lib\"\n\nfunc main() { println(if true { lib.Text } else { \"\" }) }\n",
				"lib/go.mod":                        "module example.com/lib\n\ngo 1.22\n", "lib/lib.go": "package lib\n\nconst Text = \"ok\"\n",
			},
			want: []string{"_modules/example.com/lib/go.mod", "_modules/example.com/lib/lib.go", "go.mod", "main.go"},
		},
		{
			name: "an old vendor with -mod=mod",
			args: []string{"-mod=mod"},
			files: map[string]string{
				"go.mod":             mod + "\nrequire example.com/lib v1.2.3\n\nreplace example.com/lib => ./lib\n",
				"main.gty":           "package main\n\nimport \"example.com/lib\"\n\nfunc main() { println(if true { lib.Text } else { \"\" }) }\n",
				"vendor/modules.txt": "# example.com/old v1.2.3\n## explicit\nexample.com/old\n",
				"lib/go.mod":         "module example.com/lib\n", "lib/lib.go": "package lib\n\nconst Text = \"ok\"\n",
			},
			want: []string{"go.mod", "lib/go.mod", "lib/lib.go", "main.go"},
		},
		{
			name: "its own _modules",
			dir:  "app",
			files: map[string]string{
				"app/go.mod": mod + "\nrequire example.com/lib v1.2.3\n\nreplace example.com/lib => ../lib\n", "app/_modules/example.com/lib/notes.txt": "",
				"app/main.gty": "package main\n\nimport \"example.com/lib\"\n\nfunc main() { println(if true { lib.Text } else { \"\" }) }\n",
				"lib/go.mod":   "module example.com/lib\n", "lib/lib.go": "package lib\n\nconst Text = \"ok\"\n",
			},
			want: []string{"_modules/example.com/lib/notes.txt", "_modules/example.com/lib-2/go.mod", "_modules/example.com/lib-2/lib.go", "go.mod", "main.go"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			top := t.TempDir()
			writeTree(t, top, test.files)
			for name, target := range test.links {
				name = filepath.Join(top, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.FromSlash(target), name); err != nil {
					t.Skip(err)
				}
			}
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
			for _, env := range test.build {
				if out, code := run(t, main, env, "go", "build", "./..."); code != 0 {
					t.Errorf("go build with %q: exit code %d\n%s", env, code, out)
				}
			}
		})
	}
}

// exportProject writes a small project in dir.
func exportProject(t *testing.T, dir string) {
	writeTree(t, dir, map[string]string{
		"go.mod":     "module example.com/m\n\ngo 1.21\n",
		"main.go":    "package main\n\nimport \"example.com/m/api\"\n\nfunc main() { println(api.V) }\n",
		"api/v.gty":  "package api\n\nvar V = if len(\"a\") > 0 { \"ok\" } else { \"no\" }\n",
		".gitignore": "secret.txt\n", "secret.txt": "",
	})
}

// TestExportTreeLinkToProject checks that goty export -o does not write in the project, by
// whatever name.
func TestExportTreeLinkToProject(t *testing.T) {
	top := t.TempDir()
	dir := filepath.Join(top, "m")
	exportProject(t, dir)
	writeFile(t, filepath.Join(dir, ".goty-export"), "secret.txt\n") // the project began as a copy
	for name, target := range map[string]string{"link": "m", "up": "."} {
		if err := os.Symlink(target, filepath.Join(top, name)); err != nil {
			t.Skip(err)
		}
	}
	names := treeNames(t, dir)
	for _, out := range []string{".", "..", "../link", "../up", "../up/m", filepath.Join(top, "link")} {
		msg, code := run(t, dir, nil, gotyBin, "export", "-o", out)
		if code != 1 || !strings.Contains(msg, "needs a directory for the copy alone") {
			t.Errorf("-o %s: exit code %d\n%s", out, code, msg)
		}
	}
	if got := treeNames(t, dir); !slices.Equal(got, names) {
		t.Errorf("the project has %q", got)
	}

	// In it, the copy has a place of its own, by any name.
	for _, out := range []string{"../link/dist", "dist"} {
		if msg, code := run(t, dir, nil, gotyBin, "export", "-o", out); code != 0 {
			t.Errorf("-o %s: exit code %d\n%s", out, code, msg)
		}
	}
	if got, want := treeNames(t, filepath.Join(dir, "dist")), []string{".goty-export", "api/v.go", "go.mod", "main.go", "secret.txt"}; !slices.Equal(got, want) {
		t.Errorf("the copy has %q, want %q", got, want)
	}
}

// TestExportTreeStopped checks that a copy that is not complete, or the one of a project
// without a go.mod, is not a part of the next one.
func TestExportTreeStopped(t *testing.T) {
	dir := t.TempDir()
	exportProject(t, dir)
	if out, code := run(t, dir, nil, gotyBin, "export", "-o", "dist"); code != 0 {
		t.Fatalf("exit code %d\n%s", code, out)
	}
	if err := os.Remove(filepath.Join(dir, "dist", "go.mod")); err != nil {
		t.Fatal(err)
	}
	out, code := run(t, dir, nil, gotyBin, "export", "-o", "dist")
	if want := filepath.Join("dist", "go.mod") + "\n"; out != want || code != 0 {
		t.Errorf("exit code %d\n%s\nwant\n%s", code, out, want)
	}
}

// TestExportTreeGitFails checks that the files that git ignores are not in the copy because
// git does not work.
func TestExportTreeGitFails(t *testing.T) {
	dir := t.TempDir()
	exportProject(t, dir)
	if out, code := run(t, dir, nil, "git", "init", "-q"); code != 0 {
		t.Skipf("git: %s", out)
	}
	// As with a directory of another owner, which some machines allow.
	writeFile(t, filepath.Join(dir, ".git", "config"), "[wrong\n")
	out, code := run(t, dir, []string{"GOFLAGS=-buildvcs=false"}, gotyBin, "export", "-o", "dist")
	if code != 1 || !strings.Contains(out, "git does not say which files of . it ignores: ") {
		t.Errorf("exit code %d\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "dist")); err == nil {
		t.Error("there is a copy")
	}
}

// TestExportTreeLinksToIgnored checks that what git ignores is not in the copy by other
// names.
func TestExportTreeLinksToIgnored(t *testing.T) {
	top := t.TempDir()
	exportProject(t, top)
	writeTree(t, top, map[string]string{".gitignore": "secret*\n.env\n", ".env": "", "secrets/key": "", "data/a": "", "outside": ""})
	outside := t.TempDir()
	writeTree(t, outside, map[string]string{"b": ""})
	for name, target := range map[string]string{
		"env.txt": ".env", "certs": "secrets", "key": "secrets/key", "a": "data/a", "more": "data", "outside.txt": filepath.Join(outside, "b"), "outside.d": outside,
	} {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(top, name)); err != nil {
			t.Skip(err)
		}
	}
	if out, code := run(t, top, nil, "git", "init", "-q"); code != 0 {
		t.Skipf("git: %s", out)
	}
	out, code := run(t, top, nil, gotyBin, "export", "-o", "dist")
	want := []string{".goty-export", "a", "api/v.go", "data/a", "go.mod", "main.go", "more/a", "outside", "outside.d/b", "outside.txt"}
	if got := treeNames(t, filepath.Join(top, "dist")); code != 0 || !slices.Equal(got, want) {
		t.Errorf("exit code %d\n%s\nthe copy has\n%q\nwant\n%q", code, out, got, want)
	}
	for _, name := range []string{"env.txt", "certs", "key"} {
		if !strings.Contains(out, "goty: "+name+" is not in the copy: it is a link to a ") {
			t.Errorf("goty does not say that %s is not in the copy:\n%s", name, out)
		}
	}
}

// TestExportTreeGitHook checks that git tells what it ignores in the directory of the
// module, also from a hook, where its variables are for another one.
func TestExportTreeGitHook(t *testing.T) {
	top := t.TempDir()
	exportProject(t, filepath.Join(top, "m"))
	writeTree(t, top, map[string]string{".gitignore": "m/*.log\n", "m/a.log": "", "other/x": ""})
	if out, code := run(t, top, nil, "git", "init", "-q"); code != 0 {
		t.Skipf("git: %s", out)
	}
	env := []string{"GIT_DIR=" + filepath.Join(top, ".git"), "GIT_WORK_TREE=" + filepath.Join(top, "other"), "GOFLAGS=-buildvcs=false"}
	out, code := run(t, filepath.Join(top, "m"), env, gotyBin, "export", "-o", "dist")
	if got, want := treeNames(t, filepath.Join(top, "m", "dist")), []string{".goty-export", "api/v.go", "go.mod", "main.go"}; code != 0 || !slices.Equal(got, want) {
		t.Errorf("exit code %d\n%s\nthe copy has %q, want %q", code, out, got, want)
	}
}

// TestExportTreeCheckout checks the copy that git has written on Windows, and one that is
// in a directory of the project and does not have its go.mod.
func TestExportTreeCheckout(t *testing.T) {
	dir := t.TempDir()
	exportProject(t, dir)
	if out, code := run(t, dir, nil, gotyBin, "export", "-o", "dist"); code != 0 {
		t.Fatalf("exit code %d\n%s", code, out)
	}
	for _, name := range []string{"api/v.go", ".goty-export"} {
		name = filepath.Join(dir, "dist", filepath.FromSlash(name))
		text, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, name, strings.ReplaceAll(string(text), "\n", "\r\n"))
	}
	if out, code := run(t, dir, nil, gotyBin, "export", "-check", "-o", "dist"); out != "" || code != 0 {
		t.Errorf("-check: exit code %d\n%s", code, out)
	}

	writeFile(t, filepath.Join(dir, "api", ".goty-export"), "")
	out, _ := run(t, dir, nil, gotyBin, "export", "-o", filepath.Join(t.TempDir(), "other"))
	if !strings.Contains(out, "goty: api is not in the copy: it has a .goty-export, as the copies\n") {
		t.Errorf("goty does not say that a directory is not in the copy:\n%s", out)
	}
}

// TestExportTreeNotFound checks that goty says which .gty files it does not use.
func TestExportTreeNotFound(t *testing.T) {
	dir := t.TempDir()
	exportProject(t, dir)
	if err := os.Symlink("api", filepath.Join(dir, "link")); err != nil {
		t.Skip(err)
	}
	out, code := run(t, dir, nil, gotyBin, "export", "-o", "dist")
	if want := "goty: " + filepath.Join("link", "v.gty") + " is copied without a translation, because goty does not find it\n"; code != 0 || !strings.Contains(out, want) {
		t.Errorf("exit code %d\n%s\nwant\n%s", code, out, want)
	}
}

// TestExportTreeManyLinks checks that it ends in a reasonable time with directories that
// have links to all the others.
func TestExportTreeManyLinks(t *testing.T) {
	dir := t.TempDir()
	exportProject(t, dir)
	const n = 12
	for i := range n {
		writeTree(t, dir, map[string]string{fmt.Sprintf("d%d/x", i): ""})
		for j := range n {
			if i == j {
				continue
			}
			if err := os.Symlink(filepath.Join("..", fmt.Sprint("d", j)), filepath.Join(dir, fmt.Sprint("d", i), fmt.Sprint("d", j))); err != nil {
				t.Skip(err)
			}
		}
	}
	out, code := run(t, dir, nil, gotyBin, "export", "-o", "dist")
	if code != 0 || strings.Count(out, " is not in the copy: ") > n*n {
		t.Errorf("exit code %d\n%.4000s", code, out)
	}
}

// TestExportTreeLinkCycle checks that goty export -o ends if links lead to directories that
// have them, and that it says which ones are not in the copy.
func TestExportTreeLinkCycle(t *testing.T) {
	for _, git := range []bool{false, true} {
		dir := filepath.Join(t.TempDir(), "m")
		exportProject(t, dir)
		writeTree(t, dir, map[string]string{"a/a.txt": "", "b/b.txt": ""})
		for name, target := range map[string]string{"up": "..", "a/self": ".", "a/b": "../b", "b/a": "../a"} {
			if err := os.Symlink(filepath.FromSlash(target), filepath.Join(dir, filepath.FromSlash(name))); err != nil {
				t.Skip(err)
			}
		}
		if git {
			if out, code := run(t, dir, nil, "git", "init", "-q"); code != 0 {
				t.Skipf("git: %s", out)
			}
		}
		out, code := run(t, dir, nil, gotyBin, "export", "-o", "../copy")
		for _, name := range []string{"up", "a/self", "a/b/a", "b/a/b"} {
			if !strings.Contains(out, "goty: "+filepath.FromSlash(name)+" is not in the copy: ") {
				t.Errorf("goty does not say that %s is not there", name)
			}
		}
		if code != 0 || t.Failed() {
			t.Fatalf("git %v: exit code %d\n%s", git, code, out)
		}
		got := treeNames(t, filepath.Join(filepath.Dir(dir), "copy"))
		want := []string{".goty-export", "a/a.txt", "a/b/b.txt", "api/v.go", "b/a/a.txt", "b/b.txt", "go.mod", "main.go"}
		if !git {
			want = append(want, "secret.txt")
		}
		if !slices.Equal(got, want) {
			t.Errorf("git %v: the copy has %q, want %q", git, got, want)
		}
	}
}

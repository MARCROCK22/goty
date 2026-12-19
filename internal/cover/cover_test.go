package cover

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/testutil"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// goPackage is the part of go list -json the tests use.
type goPackage struct {
	Dir, ImportPath, Name string
	GoFiles, CgoFiles     []string
}

func listPackages(t *testing.T, patterns ...string) []goPackage {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-json=Dir,ImportPath,Name,GoFiles,CgoFiles"}, patterns...)...)
	goroot, err := testutil.GOROOT()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir = filepath.Join(goroot, "src")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var pkgs []goPackage
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var p goPackage
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		if len(p.GoFiles)+len(p.CgoFiles) > 0 {
			pkgs = append(pkgs, p)
		}
	}
	return pkgs
}

// coverTool returns the path of go's cover tool.
func coverTool(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "tool", "-n", "cover").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// setup writes the files go gives its cover tool to instrument files into
// dir, and returns the tool's arguments.
func setup(t *testing.T, dir, mode string, cfg CoverPkgConfig, files []string) []string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.OutConfig = filepath.Join(dir, "coveragecfg")
	cfg.EmitMetaFile = filepath.Join(dir, "meta")
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	outs := filepath.Join(dir, "covervars.go") + "\n"
	for i, f := range files {
		outs += filepath.Join(dir, fmt.Sprintf("%d_%s", i, strings.TrimSuffix(filepath.Base(f), ".go")+".cover.go")) + "\n"
	}
	for name, data := range map[string]string{"pkgcfg.txt": string(data), "outfiles.txt": outs} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return append([]string{
		"-pkgcfg", filepath.Join(dir, "pkgcfg.txt"), "-mode", mode, "-var", "goCover_0123456789ab_",
		"-outfilelist", filepath.Join(dir, "outfiles.txt"),
	}, files...)
}

// compareDirs checks that the two directories have the same files with the
// same contents, after fix changes those of want.
func compareDirs(t *testing.T, got, want string, fix func(string) string) {
	t.Helper()
	entries, err := os.ReadDir(want)
	if err != nil {
		t.Fatal(err)
	}
	if gotEntries, _ := os.ReadDir(got); len(gotEntries) != len(entries) {
		t.Errorf("got %d files, want %d", len(gotEntries), len(entries))
	}
	for _, e := range entries {
		if e.Name() == "pkgcfg.txt" || e.Name() == "outfiles.txt" {
			continue // the input
		}
		w, err := os.ReadFile(filepath.Join(want, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		g, err := os.ReadFile(filepath.Join(got, e.Name()))
		if err != nil {
			t.Error(err)
			continue
		}
		if string(g) != fix(string(w)) {
			i := 0
			f := fix(string(w))
			for i < len(g) && i < len(f) && g[i] == f[i] {
				i++
			}
			t.Errorf("%s differs from what go's cover tool writes, at offset %d:\ngot  %.200q\nwant %.200q", e.Name(), i, g[max(0, i-50):], f[max(0, i-50):])
		}
	}
}

// TestMatchesGoCover checks that, on .go files, the output is the one of go's
// cover tool, byte for byte: the instrumented files, the meta-data and the
// configuration for the compiler. It tries every package of the standard
// library and the go command's tree, in the three modes.
func TestMatchesGoCover(t *testing.T) {
	tool := coverTool(t)
	pkgs := listPackages(t, "std", "cmd")
	if len(pkgs) < 300 {
		t.Fatalf("found only %d packages", len(pkgs))
	}
	modes := []string{"set", "count", "atomic"}
	slots := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, pkg := range pkgs {
		if testing.Short() && i%20 != 0 {
			continue
		}
		t.Run(pkg.ImportPath, func(t *testing.T) {
			t.Parallel()
			slots <- struct{}{}
			defer func() { <-slots }()
			var files []string
			for _, f := range append(pkg.GoFiles, pkg.CgoFiles...) {
				files = append(files, filepath.Join(pkg.Dir, f))
			}
			mode := modes[i%len(modes)]
			cfg := CoverPkgConfig{
				PkgPath: pkg.ImportPath, PkgName: pkg.Name, ModulePath: "std",
				Granularity: "perblock", Local: i%7 == 0,
			}
			if i%5 == 0 {
				cfg.Granularity = "perfunc"
			}
			tmp := t.TempDir()
			goDir, gotyDir := filepath.Join(tmp, "go"), filepath.Join(tmp, "goty")
			if out, err := exec.Command(tool, setup(t, goDir, mode, cfg, files)...).CombinedOutput(); err != nil {
				t.Fatalf("go's cover tool: %v\n%s", err, out)
			}
			if err := Main(setup(t, gotyDir, mode, cfg, files), ReadSource); err != nil {
				t.Fatal(err)
			}
			compareDirs(t, gotyDir, goDir, func(s string) string { return strings.ReplaceAll(s, goDir, gotyDir) })
		})
	}
}

// TestTranslation checks that instrumenting the translation of a .gty file
// gives what go's cover tool gives for a .go file with the same text: the
// meta-data has the positions of the .gty file, although the translation has
// a header and longer //line directives. The source keeps the .go file's name,
// so that the meta-data can be equal.
func TestTranslation(t *testing.T) {
	src := []byte(`package p

func A(n int) int {
	if n < 0 {
		return -1
	}
	/*line x.go:7:1*/ n++; n++
	return func() int { return n }()
}

//line rel/y.go:100
func B(a []int) (s int) {
	for _, v := range a {
		switch {
		case v > 0:
			s += v

		// a comment
		default:
			s--
		}
	}
	return
}
`)
	tmp := t.TempDir()
	goFile, gotyFile := filepath.Join(tmp, "p.go"), filepath.Join(tmp, "p.gty")
	if err := os.WriteFile(goFile, src, 0o644); err != nil {
		t.Fatal(err)
	}
	translation, err := transpile.Translate(gotyFile, src, transpile.Build)
	if err != nil {
		t.Fatal(err)
	}
	header := len(transpile.LineDirective(gotyFile))
	source := func(name string) (*Source, error) {
		if name != goFile {
			return nil, fmt.Errorf("unexpected file %s", name)
		}
		return &Source{
			Name: goFile, LineName: gotyFile, Content: src,
			Translation: &Translation{
				Content: translation.Go[header:],
				Insertions: func(off int) []int {
					list := translation.Insertions(off)
					for i := range list {
						list[i] -= header
					}
					return list
				},
			},
		}, nil
	}

	cfg := CoverPkgConfig{PkgPath: "example.com/p", PkgName: "p", ModulePath: "example.com", Granularity: "perblock"}
	goDir, gotyDir := filepath.Join(tmp, "go"), filepath.Join(tmp, "goty")
	if out, err := exec.Command(coverTool(t), setup(t, goDir, "set", cfg, []string{goFile})...).CombinedOutput(); err != nil {
		t.Fatalf("go's cover tool: %v\n%s", err, out)
	}
	if err := Main(setup(t, gotyDir, "set", cfg, []string{goFile}), source); err != nil {
		t.Fatal(err)
	}
	compareDirs(t, gotyDir, goDir, strings.NewReplacer(
		goDir, gotyDir,
		"//line "+goFile, "//line "+gotyFile,
		"//line rel/y.go", "//line "+filepath.Join(tmp, "rel", "y.go"),
		"/*line x.go", "/*line "+filepath.Join(tmp, "x.go"),
	).Replace)
}

func TestMainErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "p.go")
	if err := os.WriteFile(file, []byte("package p\n\nfunc f() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := CoverPkgConfig{PkgPath: "p", PkgName: "p", Granularity: "perblock"}
	for _, tt := range []struct {
		name, mode string
		cfg        CoverPkgConfig
		change     func(args []string) []string
		want       string
	}{
		{"mode", "other", cfg, nil, "unknown -mode other"},
		{"granularity", "set", CoverPkgConfig{PkgPath: "p", PkgName: "p"}, nil, "requires perblock/perfunc"},
		{"no files", "set", cfg, func(args []string) []string { return args[:len(args)-1] }, "only instruments the files of a package"},
		{"more files than outputs", "set", cfg, func(args []string) []string { return append(args, file) }, "number of output files (1)"},
		{"missing file", "set", cfg, func(args []string) []string { args[len(args)-1] += "x"; return args }, testutil.NotExist()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := setup(t, t.TempDir(), tt.mode, tt.cfg, []string{file})
			if tt.change != nil {
				args = tt.change(args)
			}
			err := Main(args, ReadSource)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want one with %q", err, tt.want)
			}
		})
	}
}

package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/testutil"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// sampleConverted are the packages that TestConvertStd converts if
// GOTY_CONFORMANCE is not full.
var sampleConverted = []string{"archive/tar", "encoding/csv", "encoding/pem", "encoding/xml", "os/exec", "os/user"}

// TestConvertStd converts to "?" every error check that it can in packages of
// the standard library, and to strings with values the calls of fmt.Sprintf, with
// the edits of the code actions, and runs their own tests with goty: they must
// pass as they do with go. The files are .gty files
// of an overlay, since nothing can write into GOROOT.
func TestConvertStd(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	t.Parallel()
	goroot, err := testutil.GOROOT()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(filepath.ToSlash(goroot), "/golang.org/toolchain@") {
		t.Skip("go does not accept an overlay of a GOROOT that is in the module cache")
	}
	src := filepath.Join(goroot, "src")
	patterns, want, wantStrings := sampleConverted, 100, 10
	if os.Getenv("GOTY_CONFORMANCE") == "full" {
		patterns, want, wantStrings = []string{"std"}, 2000, 300
	}
	files, n, texts := convertPackages(t, src, patterns)
	t.Logf("%d error checks and %d strings converted in %d files", n, texts, len(files))
	if n < want || texts < wantStrings {
		t.Errorf("want %d and %d or more", want, wantStrings)
	}

	tmp := t.TempDir()
	replace := map[string]string{}
	dirs := map[string]bool{}
	for path, text := range files {
		file := filepath.Join(tmp, fmt.Sprintf("%d.gty", len(dirs)+len(replace)))
		if err := os.WriteFile(file, text, 0o644); err != nil {
			t.Fatal(err)
		}
		replace[path] = ""
		replace[strings.TrimSuffix(path, ".go")+".gty"] = file
		dirs[filepath.Dir(path)] = true
	}
	overlay := filepath.Join(tmp, "overlay.json")
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(overlay, data, 0o644); err != nil {
		t.Fatal(err)
	}

	ws, err := testutil.NewWorkspace("lsp")
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	env := append(os.Environ(), "GOCACHE="+ws.GOCACHE, "XDG_CACHE_HOME="+ws.GOCACHE, "LocalAppData="+ws.GOCACHE, "GOFLAGS=", "GOWORK=")
	// failed runs the tests of packages, and returns those that fail.
	failed := func(pkgs []string, tool string, args ...string) (list []string, out string) {
		cmd := exec.Command(tool, slices.Concat([]string{"test", "-short", "-timeout=20m"}, args, pkgs)...)
		cmd.Dir, cmd.Env = src, env
		text, err := cmd.CombinedOutput()
		for _, m := range regexp.MustCompile(`(?m)^FAIL\s+(\S+)`).FindAllStringSubmatch(string(text), -1) {
			list = append(list, m[1])
		}
		if err != nil && list == nil {
			t.Fatalf("%s test: %v\n%s", tool, err, text)
		}
		return list, string(text)
	}
	var pkgs []string
	for dir := range dirs {
		rel, err := filepath.Rel(src, dir)
		if err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, filepath.ToSlash(rel))
	}
	slices.Sort(pkgs)
	bad, _ := failed(pkgs, ws.Goty, "-overlay="+overlay)
	if bad == nil {
		return
	}
	// Some fail with go too, or sometimes.
	alsoGo, _ := failed(bad, "go")
	bad = slices.DeleteFunc(bad, func(pkg string) bool { return slices.Contains(alsoGo, pkg) })
	if len(bad) == 0 {
		return
	}
	if bad, out := failed(bad, ws.Goty, "-overlay="+overlay); bad != nil {
		t.Errorf("these packages fail: %s\n%s", strings.Join(bad, " "), out)
	}
}

// convertPackages converts to "?" the error checks of the packages that match
// patterns in dir, and to strings with values their calls of fmt.Sprintf. It
// returns the new text of the files that change, and how many checks and strings
// it converted.
func convertPackages(t *testing.T, dir string, patterns []string) (files map[string][]byte, checks, strs int) {
	t.Helper()
	fset := token.NewFileSet()
	texts := map[string][]byte{}
	sources := map[string]*transpile.Source{}
	var mu sync.Mutex
	source := func(path string) *transpile.Source {
		mu.Lock()
		defer mu.Unlock()
		if sources[path] == nil {
			if texts[path] == nil {
				texts[path], _ = os.ReadFile(path) // an empty file is a syntax error
			}
			sources[path] = transpile.Parse(fset, strings.TrimSuffix(path, ".go")+".gty", texts[path])
		}
		return sources[path]
	}

	overlay := filepath.Join(t.TempDir(), "empty.json")
	if err := os.WriteFile(overlay, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	targets := map[string]bool{}
	cfg := load.Config{
		Go: "go", Dir: dir, Env: os.Environ(), Overlay: overlay, Fset: fset,
		IsGoty:   func(path string) bool { return targets[path] },
		Source:   source,
		ReadFile: os.ReadFile,
	}
	cmd := exec.Command("go", append([]string{"list", "-f", `{{$d := .Dir}}{{range .GoFiles}}{{$d}}{{"\t"}}{{.}}{{"\n"}}{{end}}{{range .CgoFiles}}{{$d}}{{"\t"}}{{.}}{{"\n"}}{{end}}`}, patterns...)...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(out)) {
		if dir, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && !strings.Contains(dir, "vendor") { // goty does not look there
			targets[filepath.Join(dir, name)] = true
		}
	}
	packages, err := load.List(cfg, patterns, false)
	if err != nil {
		t.Fatal(err)
	}
	var list []*load.Package
	for path := range targets {
		if p := packages.Find(path); p != nil && !slices.Contains(list, p) {
			list = append(list, p)
		}
	}
	if err := packages.Load(list); err != nil {
		t.Fatal(err)
	}

	// Each round converts at most one thing of each declaration, the types of
	// the rest of which are not right after that, and one that uses fmt of each
	// file: it removes the import if nothing else uses it.
	files = map[string][]byte{}
	for {
		edits := map[string][]offsetEdit{}
		for _, p := range list {
			info := packages.Check(p)
			for _, e := range info.Errors {
				t.Errorf("%v: %s", e.Pos, e.Msg)
			}
			for _, path := range p.GoFiles {
				src := source(path)
				if src.Err != nil {
					t.Fatal(src.Err)
				}
				fmtDone := false
				for _, d := range src.AST.Decls {
					done := false
					ast.Inspect(d, func(node ast.Node) bool {
						if done || node == nil {
							return false
						}
						usesFmt := bytes.Contains(src.Src[src.File.Offset(node.Pos()):src.File.Offset(node.End())], []byte("fmt."))
						if fmtDone && usesFmt {
							return true
						}
						var e []offsetEdit
						switch n := node.(type) {
						case *ast.IfStmt:
							if c := findErrorCheck(src.AST, n.If, n.If); c != nil && c.check == n {
								if e = c.convert(src.File, src.Src, &info.Types); e != nil {
									checks++
								}
							}
						case *ast.CallExpr:
							if c := findSprintf(src.AST, n.Lparen, n.Lparen); c != nil && c.call == n {
								if e = c.convert(src.File, src.Src, &info.Types); e != nil {
									strs++
								}
							}
						}
						if e != nil {
							edits[path] = append(edits[path], e...)
							done = true
							fmtDone = fmtDone || usesFmt
						}
						return !done
					})
				}
			}
		}
		if t.Failed() {
			t.FailNow()
		}
		if len(edits) == 0 {
			return files, checks, strs
		}
		for path, list := range edits {
			slices.SortStableFunc(list, func(a, b offsetEdit) int { return a.start - b.start })
			list = slices.Compact(list) // two conversions can drop the same import
			text := string(texts[path])
			for _, e := range slices.Backward(list) {
				text = text[:e.start] + e.text + text[e.end:]
			}
			texts[path], files[path] = []byte(text), []byte(text)
			delete(sources, path)
			packages.Changed(path)
		}
	}
}

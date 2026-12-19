package types_test

import (
	"encoding/json"
	"errors"
	"fmt"
	goast "go/ast"
	goimporter "go/importer"
	goparser "go/parser"
	"go/token"
	gotypes "go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/importer"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/testutil"
)

// The tests of this file compare the fork with go/types: on Go code it must
// find the same types, objects and values, and report the same errors.

// exports finds the export data of packages.
type exports map[string]string

func (e exports) open(path string) (io.ReadCloser, error) {
	if e[path] == "" {
		return nil, fmt.Errorf("no export data for %q", path)
	}
	return os.Open(e[path])
}

// forkImporter imports with the fork of the importer.
type forkImporter struct {
	exports   exports
	importMap map[string]string
	fset      *token.FileSet
	packages  map[string]*types.Package
}

func (i *forkImporter) Import(path string) (*types.Package, error) {
	if p, ok := i.importMap[path]; ok {
		path = p
	}
	if path == "unsafe" {
		return types.Unsafe, nil
	}
	f, err := i.exports.open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return importer.Import(i.fset, i.packages, path, f)
}

// check type-checks files with go/types and with the fork and compares what
// they find.
func check(path string, files []string, e exports, importMap map[string]string, goVersion string) error {
	var gotErrs, wantErrs []string

	wantFset := token.NewFileSet()
	var wantFiles []*goast.File
	gotFset := token.NewFileSet()
	var gotFiles []*ast.File
	for _, name := range files {
		wf, err := goparser.ParseFile(wantFset, name, nil, goparser.SkipObjectResolution)
		if err != nil {
			return nil // the parser's tests compare this
		}
		gf, err := parser.ParseFile(gotFset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		wantFiles, gotFiles = append(wantFiles, wf), append(gotFiles, gf)
	}

	wantImporter := goimporter.ForCompiler(wantFset, "gc", func(path string) (io.ReadCloser, error) {
		if p, ok := importMap[path]; ok {
			path = p
		}
		return e.open(path)
	})
	wantConf := gotypes.Config{
		Importer: wantImporter, FakeImportC: true, GoVersion: goVersion,
		Sizes: gotypes.SizesFor("gc", runtime.GOARCH),
		Error: func(err error) { wantErrs = append(wantErrs, err.Error()) },
	}
	wantInfo := &gotypes.Info{
		Types: map[goast.Expr]gotypes.TypeAndValue{}, Defs: map[*goast.Ident]gotypes.Object{}, Uses: map[*goast.Ident]gotypes.Object{},
		Implicits: map[goast.Node]gotypes.Object{}, Instances: map[*goast.Ident]gotypes.Instance{}, Selections: map[*goast.SelectorExpr]*gotypes.Selection{},
	}
	wantConf.Check(path, wantFset, wantFiles, wantInfo)

	gotConf := types.Config{
		Importer:    &forkImporter{e, importMap, gotFset, map[string]*types.Package{}},
		FakeImportC: true, GoVersion: goVersion,
		Sizes: types.SizesFor("gc", runtime.GOARCH),
		Error: func(err error) { gotErrs = append(gotErrs, err.Error()) },
	}
	gotInfo := &types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
		Implicits: map[ast.Node]types.Object{}, Instances: map[*ast.Ident]types.Instance{}, Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	gotConf.Check(path, gotFset, gotFiles, gotInfo)

	// Both report some errors in the order of a map.
	slices.Sort(gotErrs)
	slices.Sort(wantErrs)
	if g, w := strings.Join(gotErrs, "\n"), strings.Join(wantErrs, "\n"); g != w {
		return fmt.Errorf("errors differ:\ngoty: %s\ngo:   %s", g, w)
	}
	// A type's string does not tell the kind it has underneath, but that comes
	// from its declaration, which is compared too.
	var want []string
	for _, f := range wantFiles {
		goast.Inspect(f, func(n goast.Node) bool {
			fact := fmt.Sprintf("%T", n)
			if x, ok := n.(goast.Expr); ok {
				if tv, ok := wantInfo.Types[x]; ok {
					fact += fmt.Sprintf(" type %v value %v %v%v%v%v%v%v%v", tv.Type, tv.Value, tv.IsVoid(), tv.IsType(), tv.IsBuiltin(), tv.IsNil(), tv.Addressable(), tv.Assignable(), tv.HasOk())
				}
			}
			if id, ok := n.(*goast.Ident); ok {
				fact += fmt.Sprintf(" %v %v", wantInfo.Defs[id], wantInfo.Uses[id])
				if inst, ok := wantInfo.Instances[id]; ok {
					fact += fmt.Sprintf(" instance %v", inst.Type)
				}
			}
			if sel, ok := n.(*goast.SelectorExpr); ok {
				// fmt recovers from the fault of printing a nil Selection, but on some
				// CPUs a fault corrupts the heap on Windows: go.dev/issue/81238.
				if s := wantInfo.Selections[sel]; s != nil {
					fact += fmt.Sprintf(" %v", s)
				}
			}
			if n != nil {
				fact += fmt.Sprintf(" %v", wantInfo.Implicits[n])
			}
			want = append(want, fact)
			return true
		})
	}
	i := 0
	var diff error
	for _, f := range gotFiles {
		ast.Inspect(f, func(n ast.Node) bool {
			fact := fmt.Sprintf("%T", n)
			if x, ok := n.(ast.Expr); ok {
				if tv, ok := gotInfo.Types[x]; ok {
					fact += fmt.Sprintf(" type %v value %v %v%v%v%v%v%v%v", tv.Type, tv.Value, tv.IsVoid(), tv.IsType(), tv.IsBuiltin(), tv.IsNil(), tv.Addressable(), tv.Assignable(), tv.HasOk())
				}
			}
			if id, ok := n.(*ast.Ident); ok {
				fact += fmt.Sprintf(" %v %v", gotInfo.Defs[id], gotInfo.Uses[id])
				if inst, ok := gotInfo.Instances[id]; ok {
					fact += fmt.Sprintf(" instance %v", inst.Type)
				}
			}
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if s := gotInfo.Selections[sel]; s != nil {
					fact += fmt.Sprintf(" %v", s)
				}
			}
			if n != nil {
				fact += fmt.Sprintf(" %v", gotInfo.Implicits[n])
			}
			if diff == nil && (i >= len(want) || fact != want[i]) {
				w := "nothing"
				if i < len(want) {
					w = want[i]
				}
				diff = fmt.Errorf("%v: found\n%s\ngo/types finds\n%s", gotFset.Position(n.Pos()), fact, w)
			}
			i++
			return diff == nil
		})
	}
	if diff == nil && i != len(want) {
		diff = fmt.Errorf("compared %d nodes of %d", i, len(want))
	}
	return diff
}

type listedPackage struct {
	ImportPath, Dir, Export string
	GoFiles, CgoFiles       []string
	ImportMap               map[string]string
}

// listExports returns the packages that patterns name and their dependencies,
// with their export data.
func listExports(t *testing.T, patterns ...string) ([]listedPackage, exports) {
	t.Helper()
	cmd := exec.Command("go", append([]string{"list", "-deps", "-export", "-json=ImportPath,Dir,Export,GoFiles,CgoFiles,ImportMap"}, patterns...)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var pkgs []listedPackage
	e := exports{}
	for dec := json.NewDecoder(out); ; {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		pkgs = append(pkgs, p)
		e[p.ImportPath] = p.Export
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	return pkgs, e
}

// parallel runs f with each item and reports the errors.
func parallel[T any](t *testing.T, items []T, f func(T) error) {
	t.Helper()
	var wg sync.WaitGroup
	work := make(chan T)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for item := range work {
				if err := f(item); err != nil {
					t.Errorf("%v: %v", item, err)
				}
			}
		})
	}
	for _, item := range items {
		work <- item
	}
	close(work)
	wg.Wait()
}

// TestStd checks every package of the standard library.
func TestStd(t *testing.T) {
	patterns := []string{"std"}
	if testing.Short() {
		patterns = []string{"net/http", "go/types"}
	}
	pkgs, e := listExports(t, patterns...)
	parallel(t, pkgs, func(p listedPackage) error {
		if p.ImportPath == "unsafe" {
			return nil
		}
		var files []string
		for _, name := range append(p.GoFiles, p.CgoFiles...) {
			files = append(files, filepath.Join(p.Dir, name))
		}
		return check(p.ImportPath, files, e, p.ImportMap, "")
	})
	t.Logf("checked %d packages", len(pkgs))
}

// TestErrors checks the test programs of go's type checkers, most of them with
// errors.
func TestErrors(t *testing.T) {
	goroot, err := testutil.GOROOT()
	if err != nil {
		t.Fatal(err)
	}
	_, e := listExports(t, "std")
	var programs [][]string
	for _, dir := range []string{"check", "examples", "fixedbugs", "spec"} {
		entries, err := os.ReadDir(filepath.Join(goroot, "src/internal/types/testdata", dir))
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range entries {
			path := filepath.Join(goroot, "src/internal/types/testdata", dir, entry.Name())
			if entry.Name() == "issue78346.go" {
				continue // go does not run it either: it takes minutes and gigabytes
			}
			files := []string{path}
			if entry.IsDir() {
				files, _ = filepath.Glob(filepath.Join(path, "*.go"))
			}
			programs = append(programs, files)
		}
	}
	if len(programs) < 300 {
		t.Fatalf("found %d programs", len(programs))
	}
	parallel(t, programs, func(files []string) error { return check("p", files, e, nil, "") })
	t.Logf("checked %d programs", len(programs))
}

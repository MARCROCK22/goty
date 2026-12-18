package transpile_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/importer"
	"goty/internal/syntax/types"
	"goty/internal/transpile"
)

// stdImporter imports the packages of the standard library that the tests use.
type stdImporter struct {
	fset     *token.FileSet
	packages map[string]*types.Package
}

var stdExports = sync.OnceValues(func() (map[string]string, error) {
	cmd := exec.Command("go", "list", "-deps", "-export", "-json=ImportPath,Export", "errors", "fmt", "net/url", "os", "strings")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	exports := make(map[string]string)
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var p struct{ ImportPath, Export string }
		if err := dec.Decode(&p); err == io.EOF {
			return exports, nil
		} else if err != nil {
			return nil, err
		}
		exports[p.ImportPath] = p.Export
	}
})

func (i *stdImporter) Import(path string) (*types.Package, error) {
	exports, err := stdExports()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(exports[path])
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return importer.Import(i.fset, i.packages, path, f)
}

// typecheck type-checks a package of one file.
func typecheck(src *transpile.Source, fset *token.FileSet) (*transpile.Types, error) {
	info := &types.Info{
		Types:     make(map[ast.Expr]types.TypeAndValue),
		Defs:      make(map[*ast.Ident]types.Object),
		Uses:      make(map[*ast.Ident]types.Object),
		Implicits: make(map[ast.Node]types.Object),
		Scopes:    make(map[ast.Node]*types.Scope),
	}
	var errs []error
	conf := types.Config{
		Importer: &stdImporter{fset, make(map[string]*types.Package)},
		Sizes:    types.SizesFor("gc", runtime.GOARCH),
		Error:    func(err error) { errs = append(errs, err) },
	}
	pkg, _ := conf.Check("example.com/p", fset, []*ast.File{src.AST}, info)
	return &transpile.Types{Pkg: pkg, Info: info}, errors.Join(errs...)
}

// translate translates a package of one file, with types if it needs them.
func translate(name string, src []byte, mode transpile.Mode) (res *transpile.Result, typed bool, err error) {
	fset := token.NewFileSet()
	f := transpile.Parse(fset, name, src)
	res, err = f.Translate(mode, nil)
	if !errors.Is(err, transpile.ErrNeedTypes) {
		return res, false, err
	}
	t, typeErrs := typecheck(f, fset)
	res, err = f.Translate(mode, t)
	if errors.Is(err, transpile.ErrTypes) {
		err = fmt.Errorf("%w:\n%w", err, typeErrs)
	} else if err == nil {
		err = typeErrs
	}
	return res, true, err
}

// TestLower translates every testdata/lower/NAME.goty file and compares the
// result, formatted with gofmt, with testdata/lower/NAME.go.golden. The files
// called *_typed.goty need types, and the others do not. The translations must
// compile. The -update flag rewrites the expected files.
func TestLower(t *testing.T) {
	inputs, err := filepath.Glob(filepath.Join("testdata", "lower", "*.goty"))
	if err != nil || len(inputs) == 0 {
		t.Fatalf("no input files (%v)", err)
	}
	for _, in := range inputs {
		base := strings.TrimSuffix(in, ".goty")
		t.Run(filepath.Base(base), func(t *testing.T) {
			src, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			res, typed, err := translate(filepath.Base(in), src, transpile.Plain)
			if err != nil {
				t.Fatal(err)
			}
			if want := strings.HasSuffix(base, "_typed"); typed != want {
				t.Errorf("the translation needs types: %v, want %v", typed, want)
			}
			got, err := format.Source(res.Go)
			if err != nil {
				t.Fatalf("%v\n%s", err, res.Go)
			}
			compare(t, base+".go.golden", got)

			// The translation for a build has the same code, and the one for
			// the editor does the same. Compile them.
			for _, mode := range []transpile.Mode{transpile.Build, transpile.Editor} {
				res, _, err = translate(filepath.Join(t.TempDir(), filepath.Base(in)), src, mode)
				if err != nil {
					t.Fatal(err)
				}
				file := filepath.Join(t.TempDir(), "p.go")
				if err := os.WriteFile(file, res.Go, 0o644); err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command("go", "vet", file).CombinedOutput(); err != nil {
					t.Errorf("go vet (mode %d): %v\n%s\n%s", mode, err, out, numbered(string(res.Go)))
				}
			}
		})
	}
}

// compare compares got with the file path, or writes it there with the -update
// flag.
func compare(t *testing.T, path string, got []byte) {
	t.Helper()
	if *transpile.Update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("the output differs from %s (run with -update to accept it)\n%s", path, got)
	}
}

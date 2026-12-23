package lsp

import (
	"encoding/json"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// A usedName is a name in a file, which means obj there.
type usedName struct {
	id    *ast.Ident
	off   int
	obj   types.Object
	isDef bool
}

// TestGoplsNames asks for each name in some files with much of the syntax of goty what it is,
// where its declaration is, and, for each declaration, which names another one changes. It
// compares that with what the type checker of goty says.
func TestGoplsNames(t *testing.T) {
	files := map[string]string{"go.mod": "module example.com/m\n\ngo 1.27\n"}
	var names []string
	for _, name := range []string{"enum_error_typed", "enum_typed", "places_typed"} {
		text, err := os.ReadFile(filepath.Join("..", "transpile", "testdata", "lower", name+".gty"))
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, name+"/x.gty")
		files[name+"/x.gty"] = string(text)
	}
	s, served := startGotySession(t, files)
	for _, name := range names {
		s.open(name)
	}
	for name, list := range usedNames(t, s.dir, names) {
		s.checkNames(name, list)
	}
	s.stop(served)
}

// usedNames returns the names in each one of files, which are of a module in dir, but for those
// that gopls has in another way: "_", those of embedded fields and those before an argument.
func usedNames(t *testing.T, dir string, files []string) map[string][]usedName {
	t.Helper()
	fset := token.NewFileSet()
	sources := make(map[string]*transpile.Source)
	replace := make(map[string]string)
	for _, name := range files {
		path := filepath.Join(dir, name)
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		goPath := strings.TrimSuffix(path, ".gty") + ".go"
		sources[goPath], replace[goPath] = transpile.Parse(fset, path, text), path
	}
	data, err := json.Marshal(map[string]any{"Replace": replace})
	if err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(t.TempDir(), "overlay.json")
	if err := os.WriteFile(overlay, data, 0o644); err != nil {
		t.Fatal(err)
	}
	pkgs, err := load.List(load.Config{
		Go: "go", Dir: dir, Env: os.Environ(), Overlay: overlay, Fset: fset,
		IsGoty:   func(path string) bool { return sources[path] != nil },
		Source:   func(path string) *transpile.Source { return sources[path] },
		ReadFile: os.ReadFile,
	}, []string{"./..."}, false)
	if err != nil {
		t.Fatal(err)
	}
	all := make(map[string][]usedName)
	for goPath, src := range sources {
		pkg := pkgs.Find(goPath)
		if pkg == nil {
			t.Fatalf("no package for %s", goPath)
		}
		if err := pkgs.Load([]*load.Package{pkg}); err != nil {
			t.Fatal(err)
		}
		info := pkgs.Check(pkg)
		for _, e := range info.Errors {
			t.Errorf("%v: %s", e.Pos, e.Msg)
		}
		name, err := filepath.Rel(dir, replace[goPath])
		if err != nil {
			t.Fatal(err)
		}
		args := make(map[*ast.Ident]bool)
		var list []usedName
		ast.Inspect(src.AST, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				for _, arg := range n.Names {
					if arg != nil {
						args[arg.Name] = true
					}
				}
			case *ast.Ident:
				obj := info.Info.ObjectOf(n)
				if v, ok := obj.(*types.Var); ok {
					if obj = v.Origin(); v.Embedded() {
						obj = nil
					}
				} else if f, ok := obj.(*types.Func); ok {
					obj = f.Origin()
				}
				if obj != nil && n.Name != "_" && !args[n] {
					list = append(list, usedName{n, src.File.Offset(n.Pos()), obj, info.Info.Defs[n] != nil})
				}
			}
			return true
		})
		all[filepath.ToSlash(name)] = list
	}
	return all
}

// checkNames checks what an editor gets for list, the names in a file.
func (s *gotySession) checkNames(file string, list []usedName) {
	text := []byte(s.texts[file])
	at := func(off int) map[string]any {
		return map[string]any{"textDocument": map[string]any{"uri": s.uri(file)}, "position": positionOf(text, off, utf16Enc)}
	}
	where := func(off int) string {
		line := 1 + strings.Count(string(text[:off]), "\n")
		return fmt.Sprintf("%s:%d:%d", file, line, off-strings.LastIndexByte(string(text[:off]), '\n'))
	}
	hover := func(off int) string { return hoverText(s.request("textDocument/hover", at(off)).Result) }
	// gopls has the whole translation, which needs types, when it knows the variants.
	i := slices.IndexFunc(list, func(n usedName) bool { return !n.isDef && types.VariantOf(n.obj) != nil })
	for end := time.Now().Add(30 * time.Second); hover(list[i].off) == ""; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			s.t.Fatalf("%s: no hover on %s", where(list[i].off), list[i].id.Name)
		}
	}

	uses := make(map[types.Object][]int)
	defs := make(map[types.Object]int)
	for _, n := range list {
		uses[n.obj] = append(uses[n.obj], n.off)
		if n.isDef {
			defs[n.obj] = n.off
		}
	}
	for _, n := range list {
		if h := hover(n.off); h == "" || strings.Contains(h, transpile.EditorPrefix) {
			s.t.Errorf("%s: hover on %s: %q", where(n.off), n.id.Name, h)
		}
		def, ok := defs[n.obj]
		if !ok {
			continue // it is in another package
		}
		var locs []location
		json.Unmarshal(s.request("textDocument/definition", at(n.off)).Result, &locs)
		if len(locs) != 1 || locs[0].URI != s.uri(file) || offset(text, locs[0].Range.Start, utf16Enc) != def {
			s.t.Errorf("%s: the definition of %s is at %+v, not at %s", where(n.off), n.id.Name, locs, where(def))
		}
	}
	for obj, def := range defs {
		params := at(def)
		params["newName"] = obj.Name() + "Qz"
		if v := types.VariantOf(obj); v != nil {
			params["newName"] = v.Name() + "Qz"
		}
		m := s.request("textDocument/rename", params)
		if len(m.Error) > 0 {
			// Another package needs it to be called so, as the String of an fmt.Stringer.
			if f, ok := obj.(*types.Func); !ok || f.Signature().Recv() == nil {
				s.t.Errorf("%s: rename of %s: %s", where(def), obj.Name(), m.Error)
			}
			continue
		}
		var edit struct {
			DocumentChanges []struct{ Edits []textEdit }
		}
		json.Unmarshal(m.Result, &edit)
		var got []int
		for _, dc := range edit.DocumentChanges {
			for _, e := range dc.Edits {
				got = append(got, offset(text, e.Range.Start, utf16Enc))
			}
		}
		for _, off := range uses[obj] {
			if !slices.Contains(got, off) {
				s.t.Errorf("%s: the rename of %s misses %s", where(def), obj.Name(), where(off))
			}
		}
	}
}

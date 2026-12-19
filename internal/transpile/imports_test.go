package transpile_test

import (
	"bytes"
	"fmt"
	"go/format"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/transpile"
)

func TestEditImports(t *testing.T) {
	list := func(s string) (list []transpile.Import) {
		for _, f := range strings.Fields(s) {
			name, path, ok := strings.Cut(f, "=")
			if !ok {
				name, path = "", f
			}
			list = append(list, transpile.Import{Name: name, Path: path})
		}
		return list
	}
	for _, test := range []struct{ src, remove, add, want string }{
		// The first one.
		{"package p", "", "fmt", "package p\n\nimport \"fmt\"\n"},
		{"package p\n", "", "fmt", "package p\n\nimport \"fmt\"\n"},
		{"package p\n\nenum E { A }\n", "", "fmt", "package p\n\nimport \"fmt\"\n\nenum E { A }\n"},
		{"package p\nenum E { A }\n", "", "fmt", "package p\n\nimport \"fmt\"\n\nenum E { A }\n"},
		{"package p // a\n\nvar x = if\n", "", "fmt", "package p // a\n\nimport \"fmt\"\n\nvar x = if\n"},
		{"package p /* a */\n// b\nvar x int\n", "", "fmt", "package p /* a */\n\nimport \"fmt\"\n\n// b\nvar x int\n"},
		{"// a\npackage p; var x int\n", "", "fmt", "// a\npackage p;\n\nimport \"fmt\"\n\n var x int\n"},
		{"package p;\n", "", "fmt", "package p;\n\nimport \"fmt\"\n"},
		{"package p\n\nimport \"C\"\n\nvar x int\n", "", "fmt", "package p\n\nimport \"C\"\n\nimport \"fmt\"\n\nvar x int\n"},
		{"package p\n\nimport ()\n", "", "fmt", "package p\n\nimport (\n\t\"fmt\"\n)\n"},
		{"package p\n\nimport (\n)\n", "", "fmt", "package p\n\nimport (\n\t\"fmt\"\n)\n"},
		{"package p\n\nenum E { A }\n", "", "fmt os a.com/b", "package p\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\n\t\"a.com/b\"\n)\n\nenum E { A }\n"},

		// Next to others.
		{"package p\n\nimport \"fmt\"\n", "", "os", "package p\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n"},
		{"package p\n\nimport \"fmt\" // a\n", "", "a=bytes", "package p\n\nimport (\n\ta \"bytes\"\n\t\"fmt\" // a\n)\n"},
		{"package p\n\nimport \"fmt\"\n", "", "a.com/b", "package p\n\nimport (\n\t\"fmt\"\n\n\t\"a.com/b\"\n)\n"},
		{"package p\n\nimport b \"a.com/b\"\n", "", "fmt", "package p\n\nimport (\n\t\"fmt\"\n\n\tb \"a.com/b\"\n)\n"},
		{"package p\n\nimport \"fmt\"; var x int\n", "", "os", "package p\n\nimport \"fmt\"; import \"os\"; var x int\n"},
		{"package p; import \"fmt\"\n", "", "os", "package p; import \"fmt\"; import \"os\"\n"},
		{"package p\n\nimport \"fmt\"\nimport \"os\"\n", "", "io", "package p\n\nimport \"fmt\"\nimport \"io\"\nimport \"os\"\n"},
		{"package p\n\nimport \"fmt\"\nimport \"os\"\n", "", "bytes", "package p\n\nimport \"bytes\"\nimport \"fmt\"\nimport \"os\"\n"},
		{"package p\n\nimport (\n\t\"fmt\"\n\t// a\n\t\"os\" // b\n)\n", "", "io", "package p\n\nimport (\n\t\"fmt\"\n\t\"io\"\n\t// a\n\t\"os\" // b\n)\n"},
		{"package p\n\nimport (\n\t\"fmt\"\n\t// a\n\t\"os\" // b\n)\n", "", "strings", "package p\n\nimport (\n\t\"fmt\"\n\t// a\n\t\"os\" // b\n\t\"strings\"\n)\n"},
		{"package p\n\nimport (\n\t\"fmt\"\n\n\t\"a.com/c\"\n)\n", "", "os a.com/b a.com/d", "package p\n\nimport (\n\t\"fmt\"\n\t\"os\"\n\n\t\"a.com/b\"\n\t\"a.com/c\"\n\t\"a.com/d\"\n)\n"},
		{"package p\n\nimport (\n\t\"a.com/x/y\"\n\n\t\"b.com/x/y\"\n)\n", "", "b.com/x/z c.com fmt", "package p\n\nimport (\n\t\"fmt\"\n\n\t\"a.com/x/y\"\n\t\"c.com\"\n\n\t\"b.com/x/y\"\n\t\"b.com/x/z\"\n)\n"},
		{"package p\n\nimport (\"a\"; \"c\")\n", "", "b", "package p\n\nimport (\"a\"; \"b\"; \"c\")\n"},
		{"package p\n\nimport (\"a\"\n\"c\")\n", "", "b", "package p\n\nimport (\"a\"; \"b\"\n\"c\")\n"},
		{"package p\n\nimport \"C\"\nimport \"fmt\"\n", "", "os", "package p\n\nimport \"C\"\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n"},

		// Those that are there.
		{"package p\n\nimport \"fmt\"\n", "os", "fmt", "package p\n\nimport \"fmt\"\n"},
		{"package p\n\nimport \"a.com/b\" // c\n", "a.com/b", "c=a.com/b", "package p\n\nimport c \"a.com/b\" // c\n"},
		{"package p\n\nimport \"fmt\"\n", "", "f=fmt", "package p\n\nimport (\n\t\"fmt\"\n\tf \"fmt\"\n)\n"},

		// Without some.
		{"package p\n\nimport \"fmt\"\n\nvar x int\n", "fmt", "", "package p\n\nvar x int\n"},
		{"package p\n\nimport (\n\t\"fmt\"\n)\n\nvar x int\n", "fmt", "", "package p\n\nvar x int\n"},
		{"package p\n\nimport \"fmt\"\n", "fmt", "os", "package p\n\nimport (\n\t\"os\"\n)\n"},
		{"package p; import \"fmt\"; var x int\n", "fmt", "", "package p;  var x int\n"},
		{"package p\n\nimport (\n\t\"fmt\"\n\n\t\"a.com/b\"\n)\n", "fmt", "", "package p\n\nimport (\n\t\"a.com/b\"\n)\n"},
		{"package p\n\nimport (\n\t\"fmt\"\n\n\t\"a.com/b\"\n)\n", "a.com/b", "", "package p\n\nimport (\n\t\"fmt\"\n)\n"},
		{"package p\n\nimport (\n\t\"fmt\"\n\n\t\"a\"\n\n\t\"os\"\n)\n", "a", "", "package p\n\nimport (\n\t\"fmt\"\n\n\t\"os\"\n)\n"},
		{"package p\n\nimport (\n\t\"fmt\" // a\n\t// b\n\t\"os\"\n)\n", "fmt os", "io", "package p\n\nimport (\n\t\"io\"\n)\n"},
		{"package p\n\nimport (\"a\"; \"b\"; \"c\")\n", "a c", "", "package p\n\nimport (\"b\")\n"},

		// What it cannot do.
		{"package\n", "", "fmt", ""},
		{"package p\n\nimport fmt\n", "", "os", ""},
		{"package p\n\nimport \"fmt\" /* a\nb */\n\nvar x int\n", "", "os", "package p\n\nimport \"fmt\"; import \"os\" /* a\nb */\n\nvar x int\n"},
	} {
		for _, nl := range []string{"\n", "\r\n"} {
			src := strings.ReplaceAll(test.src, "\n", nl)
			if nl == "\r\n" && !strings.Contains(src, nl) {
				continue
			}
			got, ok := transpile.EditImports([]byte(src), list(test.remove), list(test.add))
			if want := strings.ReplaceAll(test.want, "\n", nl); ok != (want != "") || ok && string(got) != want {
				t.Errorf("%q - %q + %q:\ngot  %q %v\nwant %q", src, test.remove, test.add, got, ok, want)
			}
		}
	}
}

// TestEditImportsRandom tests that a file that gofmt formats stays so, and that
// it has the imports that it should.
func TestEditImportsRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	paths := []string{"bytes", "fmt", "go/ast", "go/token", "os", "strings", "a.com/b", "a.com/b/c", "a.com/z", "m.org/x", "m.org/x/y"}
	random := func() transpile.Import {
		imp := transpile.Import{Path: paths[r.IntN(len(paths))]}
		if r.IntN(5) == 0 {
			imp.Name = "n"
		}
		return imp
	}
	for range 5000 {
		var src strings.Builder
		src.WriteString("package p\n")
		if r.IntN(4) == 0 {
			src.WriteString("\n// #include <stdio.h>\nimport \"C\"\n")
		}
		var old []transpile.Import
		for range r.IntN(3) {
			src.WriteString("\nimport ")
			group := r.IntN(3) > 0
			if group {
				src.WriteString("(\n")
			}
			for i := range 1 + r.IntN(5) {
				imp := random()
				if i > 0 && !group {
					break
				}
				if slices.Contains(old, imp) {
					imp = transpile.Import{Name: fmt.Sprint("m", len(old)), Path: imp.Path}
				}
				if i > 0 && r.IntN(3) == 0 {
					src.WriteString("\n")
				}
				src.WriteString("\t" + imp.String())
				if r.IntN(6) == 0 {
					src.WriteString(" // b")
				}
				src.WriteString("\n")
				old = append(old, imp)
			}
			if group {
				src.WriteString(")\n")
			}
		}
		if r.IntN(5) > 0 {
			src.WriteString("\n// x\nvar x int\n")
		}
		text, err := format.Source([]byte(src.String()))
		if err != nil {
			t.Fatal(err, src.String())
		}

		want := slices.Clone(old)
		var add, remove []transpile.Import
		for range r.IntN(4) {
			if imp := random(); !slices.Contains(want, imp) {
				add, want = append(add, imp), append(want, imp)
			}
		}
		for _, imp := range old {
			if r.IntN(4) == 0 {
				remove = append(remove, imp)
				want = slices.DeleteFunc(want, func(i transpile.Import) bool { return i == imp })
			}
		}
		got, ok := transpile.EditImports(text, remove, add)
		if !ok {
			t.Fatalf("cannot remove %v and add %v in\n%s", remove, add, text)
		}
		imps, _ := transpile.Imports(got)
		imps = slices.DeleteFunc(imps, func(i transpile.Import) bool { return i.Path == "C" })
		key := func(a, b transpile.Import) int { return strings.Compare(a.String(), b.String()) }
		slices.SortFunc(imps, key)
		slices.SortFunc(want, key)
		if !slices.Equal(imps, want) {
			t.Fatalf("got the imports %v, want %v, in\n%s", imps, want, got)
		}
		if slices.ContainsFunc(add, func(a transpile.Import) bool {
			return slices.ContainsFunc(remove, func(b transpile.Import) bool { return a.Path == b.Path })
		}) {
			continue // the one with another name stays in its place
		}
		again, err := format.Source(got)
		comments := regexp.MustCompile(` +//`) // their alignment can change
		if err != nil || !bytes.Equal(comments.ReplaceAll(again, nil), comments.ReplaceAll(got, nil)) {
			t.Fatalf("it is not formatted without %v and with %v:\n%s\nbefore:\n%s\nformatted:\n%s", remove, add, got, text, again)
		}
	}
}

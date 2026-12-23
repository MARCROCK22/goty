package syntax_test

import (
	"bytes"
	"fmt"
	stdformat "go/format"
	stdparser "go/parser"
	"go/token"
	"os"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"unicode"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/format"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/testutil"
)

// goFiles returns the .go files of Go, or every 20th one in -short mode.
func goFiles(t *testing.T) []string {
	t.Helper()
	files, err := testutil.GoFiles()
	if err != nil {
		t.Fatal(err)
	}
	if testing.Short() {
		var sample []string
		for i := 0; i < len(files); i += 20 {
			sample = append(sample, files[i])
		}
		files = sample
	}
	return files
}

// forEachFile runs check on every file in parallel and reports each failure.
func forEachFile(t *testing.T, files []string, check func(path string, src []byte) error) {
	t.Helper()
	var (
		mu       sync.Mutex
		failures []string
		wg       sync.WaitGroup
	)
	work := make(chan string)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for path := range work {
				src, err := os.ReadFile(path)
				if err == nil {
					err = check(path, src)
				}
				if err != nil {
					mu.Lock()
					failures = append(failures, fmt.Sprintf("%s: %v", path, err))
					mu.Unlock()
				}
			}
		})
	}
	for _, f := range files {
		work <- f
	}
	close(work)
	wg.Wait()
	for i, f := range failures {
		if i == 20 {
			t.Errorf("... and %d more", len(failures)-20)
			break
		}
		t.Error(f)
	}
}

// TestParserMatchesGoParser checks that, on Go code, goty's parser builds the
// same syntax tree and reports the same errors as go/parser. Every .go file
// in GOROOT is tried, including files that are meant not to compile; those
// that goty's parser takes for goty (an error of Go can be goty's syntax) must
// not be Go.
func TestParserMatchesGoParser(t *testing.T) {
	files := goFiles(t)
	forEachFile(t, files, func(path string, src []byte) error {
		_, err := compareParsers(path, src)
		return err
	})
	t.Logf("compared %d files", len(files))
}

// compareParsers parses src with both parsers and compares what they give. It
// reports whether src uses goty's syntax, and then there is nothing to compare.
func compareParsers(path string, src []byte) (isGoty bool, err error) {
	want, wantErr := stdparser.ParseFile(token.NewFileSet(), path, src, stdparser.ParseComments|stdparser.AllErrors)
	got, gotErr := parser.ParseFile(token.NewFileSet(), path, src, parser.ParseComments|parser.AllErrors)
	if got.Goty {
		if wantErr == nil {
			return true, fmt.Errorf("goty's parser found goty syntax in valid Go: %v", gotErr)
		}
		return true, nil
	}
	if g, w := errString(gotErr), errString(wantErr); g != w {
		return false, fmt.Errorf("errors differ:\ngoty: %s\ngo:   %s", g, w)
	}
	if err := equalTrees(reflect.ValueOf(got), reflect.ValueOf(want), map[[2]uintptr]bool{}); err != nil {
		return false, fmt.Errorf("syntax trees differ at File%w", err)
	}
	return false, nil
}

// TestFormatMatchesGofmt checks that goty's format.Source formats Go code
// exactly as go/format does, and fails on the same inputs with the same
// errors.
func TestFormatMatchesGofmt(t *testing.T) {
	files := goFiles(t)
	forEachFile(t, files, func(path string, src []byte) error {
		if isGoty, _ := compareParsers(path, src); isGoty {
			return nil
		}
		want, wantErr := stdformat.Source(src)
		// As a .go file, where goty's keywords are names. go/format gives the file no name: this
		// one has no directory either, and comes before any other, so that the errors of a file
		// with //line directives have the same names and order.
		got, gotErr := formatSource(".go", src)
		if g, w := strings.TrimPrefix(errString(gotErr), ".go:"), errString(wantErr); g != w {
			return fmt.Errorf("errors differ:\ngoty: %s\ngo:   %s", g, w)
		}
		if !bytes.Equal(got, want) {
			return fmt.Errorf("formatted output differs from gofmt")
		}

		// Without the name of the file, it can be a source of goty.
		got, gotErr = format.Source(src)
		if f, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution); f != nil && f.Goty && (err == nil || wantErr != nil) {
			return nil
		}
		if g, w := errString(gotErr), errString(wantErr); g != w || !bytes.Equal(got, want) {
			return fmt.Errorf("format.Source differs from that of go/format:\ngoty: %s\ngo:   %s", g, w)
		}
		return nil
	})
	t.Logf("compared %d files", len(files))
}

// formatSource formats src, a file called name, as goty fmt does.
func formatSource(name string, src []byte) ([]byte, error) {
	f, err := format.Parse(name, src, true, false)
	if err != nil {
		return nil, err
	}
	if f.Complete() {
		ast.SortImports(f.Fset, f.AST)
	}
	return f.Bytes()
}

func errString(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

// equalTrees compares two syntax trees built by different packages with the
// same shape (goty's fork of go/ast and go/ast itself): types must have the
// same names and fields, except for those that go/ast does not have, such as File.Goty and
// Field.Default, and every value must be equal. A pair of pointers is compared
// once: the resolver's objects and scopes point back into the tree.
func equalTrees(a, b reflect.Value, seen map[[2]uintptr]bool) error {
	if a.Kind() != b.Kind() {
		return fmt.Errorf(": kind %v, want %v", a.Kind(), b.Kind())
	}
	switch a.Kind() {
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			if a.IsNil() != b.IsNil() {
				return fmt.Errorf(": nil %v, want nil %v", a.IsNil(), b.IsNil())
			}
			return nil
		}
		key := [2]uintptr{a.Pointer(), b.Pointer()}
		if seen[key] {
			return nil
		}
		seen[key] = true
		return equalTrees(a.Elem(), b.Elem(), seen)
	case reflect.Interface:
		if a.IsNil() || b.IsNil() {
			if a.IsNil() != b.IsNil() {
				return fmt.Errorf(": nil %v, want nil %v", a.IsNil(), b.IsNil())
			}
			return nil
		}
		return equalTrees(a.Elem(), b.Elem(), seen)
	case reflect.Struct:
		if an, bn := typeName(a.Type()), typeName(b.Type()); an != bn {
			return fmt.Errorf(": type %s, want %s", an, bn)
		}
		fields := a.NumField()
		switch typeName(a.Type()) {
		case "AssignStmt", "BasicLit", "CallExpr", "CompositeLit", "DeferStmt":
			fields-- // the last one: Coalesce, Block, Names, InHeader, OnError
		case "File":
			fields -= 2 // Goty and Optional
		case "Field":
			fields -= 3 // Default, Attrs and Optional
		case "GenDecl", "TypeSpec":
			fields-- // Attrs
		}
		if fields != b.NumField() {
			return fmt.Errorf(": %s has %d fields, want %d", typeName(a.Type()), fields, b.NumField())
		}
		for i := range fields {
			if err := equalTrees(a.Field(i), b.Field(i), seen); err != nil {
				return fmt.Errorf(".%s%w", a.Type().Field(i).Name, err)
			}
		}
		return nil
	case reflect.Slice, reflect.Array:
		if a.Len() != b.Len() {
			return fmt.Errorf(": length %d, want %d", a.Len(), b.Len())
		}
		for i := range a.Len() {
			if err := equalTrees(a.Index(i), b.Index(i), seen); err != nil {
				return fmt.Errorf("[%d]%w", i, err)
			}
		}
		return nil
	case reflect.Map:
		if a.Len() != b.Len() {
			return fmt.Errorf(": %d entries, want %d", a.Len(), b.Len())
		}
		for _, k := range a.MapKeys() {
			bv := b.MapIndex(k)
			if !bv.IsValid() {
				return fmt.Errorf("[%v]: missing", k)
			}
			if err := equalTrees(a.MapIndex(k), bv, seen); err != nil {
				return fmt.Errorf("[%v]%w", k, err)
			}
		}
		return nil
	case reflect.String:
		if a.String() != b.String() {
			return fmt.Errorf(": %q, want %q", a.String(), b.String())
		}
	case reflect.Bool:
		if a.Bool() != b.Bool() {
			return fmt.Errorf(": %v, want %v", a.Bool(), b.Bool())
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if a.Int() != b.Int() {
			return fmt.Errorf(": %d, want %d", a.Int(), b.Int())
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if a.Uint() != b.Uint() {
			return fmt.Errorf(": %d, want %d", a.Uint(), b.Uint())
		}
	default:
		return fmt.Errorf(": cannot compare kind %v", a.Kind())
	}
	return nil
}

// typeName is a type's name without its package, so that goty's ast.Ident
// and go/ast's ast.Ident match. Unnamed types (pointers, slices, maps) have
// no name and are compared through their elements.
func typeName(t reflect.Type) string {
	if t.Name() == "" {
		return t.Kind().String()
	}
	return t.Name()
}

// FuzzParserMatchesGoParser compares goty's parser and format.Source with
// go/parser and go/format on arbitrary input. With goty's own syntax there is
// nothing to compare with: see checkFormat. The seeds are small programs; the
// fuzzer mutates them into broken and unusual code.
func FuzzParserMatchesGoParser(f *testing.F) {
	for _, seed := range []string{
		"package p\n",
		"package p\n\nfunc f() { x := 1; _ = x }\n",
		"package p\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hi\") }\n",
		"package p\n\ntype T[P any] struct{ f P }\n\nfunc (t *T[P]) M() P { return t.f }\n",
		"package p\n\nfunc f(ch chan int) { select { case v := <-ch: _ = v; default: } }\n",
		"package p\n\nvar _ = func() int { if a := 1; a > 0 { return a } else { return -a } }()\n",
		"package p\n\n//line foo.go:10\nvar x = []int{1, 2, 3}[1:2:3]\n",
		"package p\n\nfunc f() { for i := range 10 { switch { case i > 1: goto L }; L: } }\n",
		"package p\n\nfunc f() int { return if a := 1; a > 0 { a } else { -a } }\n",
		"package p\n\nvar x = if c { // no\n\t1 } else if d { T{2}.f } else {\n\n\t(if e { 3 } else { 4 }) /* yes */ }\n",
		"package p\n\nfunc f() { if (if c { a } else { b }) == 1 { g(1, if c { func() { h() } } else { nil }, 2) } }\n",
		"package p\n\nfunc f() error { x := g()? \"a\" + b // c\n\tg(h()?, h()?...)?\n\treturn g()?.f()?[1], nil }\n",
		"package p\n\nfunc f() error { g()? func() string { return `a` }(); switch g()? { case 1: g()? }; return x? }\n",
		"package p\n\nvar f = (a, b *T, c ...int) (x int, err error) => { return }\n\nvar g = () []T => (x func(int) int) func() => { x => x }\n",
		"package p\n\nvar x = match s { A(a, _ *T) if a != b => 1; b.E[int].B(c []T) => 2; (d func() int) => d(), (e) => 3\n}\n",
		"package p\n\nenum E[T any] { A(a, b T) // c\nB }\n\nvar x = match s { (a * b) => 1 }\n\nvar y = match s { c, T(a * b) => 1; (a * b) + c => 2 }\n",
		"package p\n\nvar x = match s { A(B(a, b *T), 1, C) if a != b => 1; b.E[int].B(c.D(_, x []T)) => 2; A(B(x*y)), A((z)) => 3; A((b T)) => 4\n}\n",
		"package p\n\nvar x = $\"a {b} {{ {c[1:2] :+05.2f}\\n{ func() int { return 1 }() }\" + $\"\"\n",
		"package p\n\nfunc f() { x := $`\n{g(`a`, \"b\",\n\tc)? $\"{d}\"}\n\t{if y := 1; y > 0 { $\"{$`{z}`}\" } else { T{1} }:q}}}\n` }\n",
		"package p\n\nvar x = u?.a ?. b(1)?.c[2] ?? // no\n\td ?? f()??.g ?? h()???i + 1 == 2\n",
		"package p\n\nfunc f() { if u?.a { u?.b() }; defer u?.\n\tb()?.\n\tc(); x := (a ?? b).c + -(d ??\n\te); switch u?.(type) {}; u?.; a ?? }\n",
		"package p\n\nfunc f() { a??=b; if a.b[c] ??= // d\n\te; f()???=g { }; for a??=1;;b ??= 2 { }; a, b ??= c; a ??=\n\t}\n",
		"package p\n\nvar x = f(1, b: 2 /* no */, c: g(d: 1, // yes\n\te: (a, b *T) => a)...)(f /* a */ : 1, g: []int{1: 2}[a:b])\n",
		"package p\n\nfunc f() { errdefer (f)(); assert (a); assert(a); errdefer(f) }\n",
		"errdefer (f)(); assert (a)\n",
		"func f() { assert (a) }\n",
		"package p\n\nfunc f() { errdefer (f)(); assert (a).b?.c(); errdefer(a, b)(); { assert(a || /* b */ c) }; l: errdefer (*p).c[1]() }\n",
		"package p\n\nvar x = match (a, f(b, c), T{1}) { (A.B(r float64), 1, _), (_, x, T{2}) if x > r => 1; (_, _, _) => 2\n}\n",
		"package p\n\nvar x = match (\n\ta, // a\n\tb,\n) { (A(x, _), (y)) => 1; ((1, 2), 3) => 2; (a,) => 3 }\n\nvar y = match (a,) { _ => 1 }\n",
		"package p\n\nfunc f() { x.f(\n\tlong: 1,\n\tb: 2, // c\n); go f(a:1,b :2); f(a: ); f(a: , b); f(: 1, a: b: c, a.b: 1); switch { case f(a: 1): } }\n",
		"package p\n\nenum E error { A(a, b T) = $\"{a} {b:w}\", B = \"b\" + c // d\n\tC(x int) = (x) }\n\nvar x = match err { E.A(a, _) => 1; E.B, p.E.C => 2 }\n",
		"package p\n\nvar x = db.Query($`a = {x:?} {f(1,2)? \"a\":$}\n{y\n:?} {$\"{z :$}\"} $1 ?`, a :$\"{ x:?}\") // b\n",
		"package p\n\nfunc f() error { use f := open(a)? // a\n\tfor { use /* b */ g := T{f}; use (x) := 1; use a.b := c }; l: use h := h(); use\n\ti := 1; use f, g := 1, 2; use = 1 }\n",
		"package p\n\n@[implements: I[K, V], p.J, // a\n\tinterface{ F() }] type T[K, V any] struct { a int @[required, b: 1] // b\n}\n\ntype ( // c\n\t@[implements: I,\n]\n\n\tU = int; @[a] V T )\n\n@[flag, implements: I] enum E { A @[json: \"a\"], B }\n",
		"package p\n\n@[\n\ta, // a\n\timplements: I\n\t\tJ\n]\ntype T int\n\n@[implements: ] type U int\n@[implements: I, 1 + 2, []I, a: b]\n// b\ntype V int\n@[implements: I] func f() { @[implements: I] type W int }\n@[a",
		"package p\n\nfunc f() { a, b := go (g(1), /* a */ h()? \"b\", // c\n\t)? \"d\"; go(g(), h()); go (g)(1, 2); x := 1 + go(\n\tg(), func() { go (h(), g())? }()).y[1] ?? 2; go (g()); return go (), go (g(),) }\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		isGoty, err := compareParsers("fuzz.go", src)
		if err != nil {
			t.Fatal(err)
		}
		if isGoty {
			if err := checkFormat(src); err != nil {
				t.Fatal(err)
			}
			return
		}
		// For format.Source, it can be a source of goty, such as assert(a). It takes declarations
		// and statements too.
		for _, text := range []string{string(src), "package p;" + string(src), "package p; func _() {" + string(src) + "\n}"} {
			if f, _ := parser.ParseFile(token.NewFileSet(), "", text, parser.AllErrors); f.Goty {
				return
			}
		}
		wantFmt, wantFmtErr := stdformat.Source(src)
		gotFmt, gotFmtErr := format.Source(src)
		if g, w := errString(gotFmtErr), errString(wantFmtErr); g != w {
			t.Fatalf("format errors differ:\ngoty: %s\ngo:   %s", g, w)
		}
		if !bytes.Equal(gotFmt, wantFmt) {
			t.Fatalf("formatted output differs:\ngoty: %q\ngo:   %q", gotFmt, wantFmt)
		}
	})
}

// checkFormat checks that format.Source, for a file with goty's syntax and
// without errors, returns the same program, which it does not change again.
func checkFormat(src []byte) error {
	parse := func(src []byte) (string, error) {
		f, err := parser.ParseFile(token.NewFileSet(), "", src, 0)
		if err != nil {
			return "", err
		}
		return outline(f), nil
	}
	want, err := parse(src)
	if err != nil {
		return nil
	}
	formatted, err := format.Source(src)
	if err != nil {
		return fmt.Errorf("format: %v", err)
	}
	got, err := parse(formatted)
	if err != nil {
		return fmt.Errorf("the formatted source does not parse: %v\n%s", err, formatted)
	}
	if got != want {
		return fmt.Errorf("the formatted source is another program:\n%s", formatted)
	}
	again, err := format.Source(formatted)
	if err != nil {
		return fmt.Errorf("format again: %v", err)
	}
	// gofmt can need to run twice too, for the space before some comments.
	spaces := func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}
	if hasComments := bytes.Contains(src, []byte("//")) || bytes.Contains(src, []byte("/*")); hasComments {
		again, formatted = bytes.Map(spaces, again), bytes.Map(spaces, formatted)
	}
	if !bytes.Equal(again, formatted) {
		return fmt.Errorf("formatted twice, the source changes:\n%s\n%s", formatted, again)
	}
	return nil
}

// outline describes a syntax tree without positions nor what the formatter
// changes: it drops parentheses, also those without results in them, and empty
// statements, and sorts imports.
func outline(f *ast.File) string {
	var b strings.Builder
	var ends []string
	ast.Inspect(f, func(n ast.Node) bool {
		text, end := "", "end\n"
		defer func() {
			if n != nil && end != "none" {
				ends = append(ends, end)
			}
		}()
		switch n := n.(type) {
		case nil:
			b.WriteString(ends[len(ends)-1])
			ends = ends[:len(ends)-1]
			return true
		case *ast.ParenExpr, *ast.EmptyStmt:
			end = ""
			return true
		case *ast.FieldList:
			if n.List == nil { // the () of no results
				end = ""
				return true
			}
		case *ast.GenDecl:
			if n.Tok == token.IMPORT {
				end = "none" // Inspect does not go on
				return false
			}
			text = n.Tok.String()
		case *ast.Ident:
			text = n.Name
		case *ast.BasicLit:
			text = n.Kind.String()
		case *ast.BinaryExpr:
			text = n.Op.String()
		case *ast.UnaryExpr:
			text = n.Op.String()
		case *ast.AssignStmt:
			text = n.Tok.String()
		case *ast.IncDecStmt:
			text = n.Tok.String()
		case *ast.BranchStmt:
			text = n.Tok.String()
		}
		fmt.Fprintf(&b, "%T %s\n", n, text)
		return true
	})
	return b.String()
}

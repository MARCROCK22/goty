package transpile

import (
	"bytes"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"goty/internal/srcmap"
	"goty/internal/testutil"
)

func TestFileIdentity(t *testing.T) {
	const name = "/work/main.goty"
	header := LineDirective(name)

	tests := []struct {
		name string
		src  string
		want string // expected output after the header
	}{
		{name: "empty", src: "", want: ""},
		{name: "hello", src: "package main\n\nfunc main() {}\n", want: "package main\n\nfunc main() {}\n"},
		{name: "no trailing newline", src: "package p", want: "package p"},
		{name: "crlf kept", src: "package p\r\n\r\nvar x = 1\r\n", want: "package p\r\n\r\nvar x = 1\r\n"},
		{name: "bom stripped", src: "\xEF\xBB\xBFpackage p\n", want: "package p\n"},
		{name: "bom only at start", src: "package p\n\nvar s = \"\xEF\xBB\xBF\"\n", want: "package p\n\nvar s = \"\xEF\xBB\xBF\"\n"},
		{name: "build constraint", src: "//go:build linux\n\npackage p\n", want: "//go:build linux\n\npackage p\n"},
		{name: "existing line directive without file name", src: "//line :10:1\npackage p\n", want: "//line :10:1\npackage p\n"},
		{name: "cgo preamble", src: "package p\n\n/*\nint x;\n*/\nimport \"C\"\n", want: "package p\n\n/*\nint x;\n*/\nimport \"C\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := File(name, []byte(tt.src))
			if err != nil {
				t.Fatalf("File: %v", err)
			}
			if want := header + tt.want; string(got) != want {
				t.Errorf("File(%q)\n got: %q\nwant: %q", tt.src, got, want)
			}
		})
	}
}

func TestFileDoesNotModifyInput(t *testing.T) {
	src := []byte("\xEF\xBB\xBFpackage p\n")
	orig := bytes.Clone(src)
	if _, err := File("x.goty", src); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(src, orig) {
		t.Errorf("File modified its input: %q, want %q", src, orig)
	}
}

func TestFileRejectsLineBreakInName(t *testing.T) {
	for _, name := range []string{"a\nb.goty", "a\rb.goty"} {
		if _, err := File(name, []byte("package p\n")); err == nil {
			t.Errorf("File(%q): got nil error, want an error", name)
		}
	}
}

func TestLineDirective(t *testing.T) {
	tests := map[string]string{
		"/abs/main.goty":          "//line /abs/main.goty:1:1\n",
		"rel/main.goty":           "//line rel/main.goty:1:1\n",
		"/with space/a b.goty":    "//line /with space/a b.goty:1:1\n",
		"/odd:colon/dir/x.goty":   "//line /odd:colon/dir/x.goty:1:1\n",
		`C:\Users\me\x\main.goty`: "//line C:\\Users\\me\\x\\main.goty:1:1\n",
	}
	for in, want := range tests {
		if got := LineDirective(in); got != want {
			t.Errorf("LineDirective(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestPureGoUntouched checks the property that keeps goty a superset of Go:
// for any Go file, the translation is the //line header followed by the file
// unchanged, apart from a leading BOM and the file names of relative line
// directives (see absLineDirectives). It runs over every .go file shipped
// with the Go toolchain in GOROOT/src and GOROOT/test (11,494 files in
// go1.27.4).
//
// Later phases add goty syntax; this test must keep passing, because valid Go
// must never be rewritten.
func TestPureGoUntouched(t *testing.T) {
	if testing.Short() {
		t.Skip("walks the whole Go source tree")
	}
	goroot, err := testutil.GOROOT()
	if err != nil {
		t.Fatal(err)
	}
	var n, rewritten, withDirectives int
	for _, sub := range []string{"src", "test"} {
		root := filepath.Join(goroot, sub)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") {
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			got, err := File(path, src)
			if err != nil {
				t.Errorf("%s: %v", path, err)
				return nil
			}
			if directiveCandidateRE.Match(src) {
				withDirectives++
				for _, d := range relativeDirectives(path, got) {
					t.Errorf("%s: translation keeps the relative line directive %q", path, d)
				}
			}
			header := LineDirective(path)
			if !strings.HasPrefix(string(got), header) {
				t.Errorf("%s: translation does not start with %q", path, header)
				return nil
			}
			body, orig := string(got[len(header):]), string(bytes.TrimPrefix(src, bom))
			if body != orig {
				rewritten++
				gotLines, origLines := strings.Split(body, "\n"), strings.Split(orig, "\n")
				if len(gotLines) != len(origLines) {
					t.Errorf("%s: translation has %d lines, source %d", path, len(gotLines), len(origLines))
					return nil
				}
				for i := range origLines {
					if gotLines[i] != origLines[i] && !strings.Contains(origLines[i], "line ") {
						t.Errorf("%s:%d: translation changed a line that holds no line directive:\n got %q\nwant %q",
							path, i+1, gotLines[i], origLines[i])
					}
				}
			}
			n++
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", root, err)
		}
	}
	if n < 1000 {
		t.Fatalf("checked only %d files under %s; is GOROOT complete?", n, goroot)
	}
	t.Logf("checked %d Go files; %d may hold line directives; %d have relative ones made absolute", n, withDirectives, rewritten)
}

// directiveCandidateRE matches sources that may hold line directives; only
// those are parsed by relativeDirectives.
var directiveCandidateRE = regexp.MustCompile(`(?m)^//line |/\*line `)

// The two forms of a line directive's text, the comment without delimiters.
var (
	lineColRE = regexp.MustCompile(`(?s)^line (.*):([0-9]+):([0-9]+)$`)
	lineRE    = regexp.MustCompile(`(?s)^line (.*):([0-9]+)$`)
)

// relativeDirectives parses src, the output of File, and returns the line
// directives in it that the compiler would resolve against the directory of
// the file because their name is relative. It checks absLineDirectives with
// nothing of it: the comments come from go/parser, and the rules are written
// again from updateBase in cmd/compile/internal/syntax.
func relativeDirectives(filename string, src []byte) []string {
	fset := token.NewFileSet()
	f, _ := parser.ParseFile(fset, filename, src, parser.ParseComments|parser.SkipObjectResolution)
	if f == nil {
		return nil
	}
	var found []string
	for _, group := range f.Comments {
		for _, c := range group.List {
			text := strings.TrimSuffix(c.Text[2:], "*/")
			if strings.HasPrefix(c.Text, "//") {
				// go/parser applies line directives too: ask for the
				// physical column.
				if fset.PositionFor(c.Slash, false).Column != 1 {
					continue
				}
				text = c.Text[2:]
			}
			var name string
			var valid bool
			if m := lineColRE.FindStringSubmatch(text); m != nil {
				name, valid = m[1], validPos(m[2]) && validPos(m[3])
			} else if m := lineRE.FindStringSubmatch(text); m != nil {
				name, valid = m[1], validPos(m[2])
			}
			if valid && name != "" && !filepath.IsAbs(filepath.Clean(name)) {
				found = append(found, c.Text)
			}
		}
	}
	return found
}

// validPos reports whether digits is a line or column the compiler accepts.
func validPos(digits string) bool {
	n, err := strconv.ParseUint(digits, 10, 64)
	return err == nil && n >= 1 && n <= 1<<30
}

func TestAbsLineDirectives(t *testing.T) {
	dir := filepath.Join(string(filepath.Separator)+"src", "pkg")
	abs := func(name string) string { return filepath.Join(dir, name) }
	absName := filepath.Join(string(filepath.Separator)+"elsewhere", "x.y")
	tests := []struct {
		name string
		src  string
		want string
	}{
		{name: "line form", src: "//line gen.y:10\nx", want: "//line " + abs("gen.y") + ":10\nx"},
		{name: "line col form", src: "//line gen.y:10:5\nx", want: "//line " + abs("gen.y") + ":10:5\nx"},
		{name: "subdirectory and cleaning", src: "//line ./a/../b/gen.y:3\n", want: "//line " + abs("b/gen.y") + ":3\n"},
		{name: "block comment anywhere", src: "x := /*line gen.y:7:2*/ 1\n", want: "x := /*line " + abs("gen.y") + ":7:2*/ 1\n"},
		{name: "crlf", src: "//line gen.y:10\r\nx", want: "//line " + abs("gen.y") + ":10\r\nx"},
		{name: "two directives", src: "//line a.y:1\n//line b.y:2\n", want: "//line " + abs("a.y") + ":1\n//line " + abs("b.y") + ":2\n"},
		{name: "absolute name kept", src: "//line " + absName + ":1\n", want: "//line " + absName + ":1\n"},
		{name: "empty name kept", src: "//line :10:5\n", want: "//line :10:5\n"},
		{name: "not at column 1", src: "\t//line gen.y:1\n", want: "\t//line gen.y:1\n"},
		{name: "no number", src: "//line gen.y\n", want: "//line gen.y\n"},
		{name: "invalid number", src: "//line gen.y:x\n", want: "//line gen.y:x\n"},
		{name: "zero line", src: "//line gen.y:0\n", want: "//line gen.y:0\n"},
		{name: "zero line with column", src: "//line gen.y:0:4\n", want: "//line gen.y:0:4\n"},
		{name: "space after slashes", src: "// line gen.y:1\n", want: "// line gen.y:1\n"},
		{name: "inside a string", src: "var s = `\n//line gen.y:1\n`\n", want: "var s = `\n//line gen.y:1\n`\n"},
		{name: "multi-line block comment", src: "/*line gen.y:1\n*/\n", want: "/*line gen.y:1\n*/\n"},
		// The compiler accepts a block comment over several lines if its text
		// still ends in :line, so the newline becomes part of the name.
		{name: "newline inside the name", src: "/*line \ngen.y:1*/ x\n", want: "/*line " + abs("\ngen.y") + ":1*/ x\n"},
		{name: "colon in name", src: "//line a:b.y:4\n", want: "//line " + abs("a:b.y") + ":4\n"},
		// The compiler rejects lines and columns above 1<<30 and reports the
		// error at a column after the name, so invalid directives stay as is.
		{name: "largest line", src: "//line gen.y:1073741824\n", want: "//line " + abs("gen.y") + ":1073741824\n"},
		{name: "line too large", src: "//line gen.y:1073741825\n", want: "//line gen.y:1073741825\n"},
		{name: "line too large with column", src: "//line gen.y:1073741825:1\n", want: "//line gen.y:1073741825:1\n"},
		{name: "line beyond 32 bits with column", src: "//line gen.y:4294967296:1\n", want: "//line gen.y:4294967296:1\n"},
		{name: "column too large", src: "//line gen.y:1:1073741825\n", want: "//line gen.y:1:1073741825\n"},
		{name: "zero column", src: "//line gen.y:1:0\n", want: "//line gen.y:1:0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := applyAbs(t, tt.src, dir); got != tt.want {
				t.Errorf("absLineDirectives(%q)\n got %q\nwant %q", tt.src, got, tt.want)
			}
		})
	}
}

// applyAbs returns src with the edits of absLineDirectives applied.
func applyAbs(t *testing.T, src, dir string) string {
	t.Helper()
	out, _, err := srcmap.Apply([]byte(src), absLineDirectives([]byte(src), dir))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func TestAbsLineDirectivesDotDir(t *testing.T) {
	src := "//line ./gen.y:1\n"
	if got := applyAbs(t, src, "."); got != src {
		t.Errorf("with dir \".\": got %q, want the source unchanged", got)
	}
}

func TestFileMakesRelativeLineDirectivesAbsolute(t *testing.T) {
	name := filepath.Join(string(filepath.Separator)+"proj", "parser.goty")
	got, err := File(name, []byte("package p\n//line parser.y:12\nvar x = 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := LineDirective(name) + "package p\n//line " + filepath.Join(filepath.Dir(name), "parser.y") + ":12\nvar x = 1\n"
	if string(got) != want {
		t.Errorf("File:\n got %q\nwant %q", got, want)
	}
}

func TestTranslateBuildMap(t *testing.T) {
	name := filepath.Join(string(filepath.Separator)+"proj", "parser.goty")
	for _, bomPrefix := range []string{"", "\uFEFF"} {
		src := bomPrefix + "package p\n//line parser.y:12\nvar x = 1\n"
		r, err := Translate(name, []byte(src), Build)
		if err != nil {
			t.Fatal(err)
		}
		header := LineDirective(name)
		// "package" maps to the byte after the header.
		pkg := strings.Index(src, "package")
		if got, exact := r.Map.ToOut(pkg); got != len(header) || !exact {
			t.Errorf("bom %q: ToOut(package) = %d, %v; want %d, true", bomPrefix, got, exact, len(header))
		}
		// "var" is copied after the rewritten directive.
		v := strings.Index(src, "var")
		got, exact := r.Map.ToOut(v)
		if !exact || !bytes.HasPrefix(r.Go[got:], []byte("var x")) {
			t.Errorf("bom %q: ToOut(var) = %d, %v, at %q", bomPrefix, got, exact, r.Go[got:])
		}
		if back, exact := r.Map.ToSrc(got); back != v || !exact {
			t.Errorf("bom %q: ToSrc(%d) = %d, %v; want %d, true", bomPrefix, got, back, exact, v)
		}
		// The header and the rewritten name map to what they replaced.
		if back, exact := r.Map.ToSrc(2); back != 0 || exact {
			t.Errorf("bom %q: ToSrc(inside header) = %d, %v; want 0, false", bomPrefix, back, exact)
		}
		nameOut := bytes.Index(r.Go, []byte("/proj/parser.y")) + 3
		if back, exact := r.Map.ToSrc(nameOut); back != strings.Index(src, "parser.y") || exact {
			t.Errorf("bom %q: ToSrc(inside rewritten name) = %d, %v", bomPrefix, back, exact)
		}
		file, err := File(name, []byte(src))
		if err != nil || !bytes.Equal(file, r.Go) {
			t.Errorf("bom %q: File differs from Translate(Build): %q, %v", bomPrefix, file, err)
		}
	}
}

func TestTranslateEditorIsIdentity(t *testing.T) {
	src := []byte("\uFEFFpackage p\n//line parser.y:12\nvar x = 1\n")
	r, err := Translate("/proj/a.goty", src, Editor)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(r.Go, src) {
		t.Errorf("Editor translation = %q, want the source", r.Go)
	}
	for off := 0; off <= len(src); off++ {
		if got, exact := r.Map.ToOut(off); got != off || !exact {
			t.Fatalf("ToOut(%d) = %d, %v", off, got, exact)
		}
	}
	r.Go[0] = 'X'
	if src[0] == 'X' {
		t.Error("the Editor translation shares memory with the source")
	}
}

// FuzzTranslate checks that a Build translation of any input succeeds and
// that its map copies bytes faithfully.
func FuzzTranslate(f *testing.F) {
	f.Add([]byte("package p\n//line parser.y:12\nvar x = 1\n"))
	f.Add([]byte("\uFEFFpackage p\n/*line a.y:1:2*/ var y = 2\n"))
	f.Add([]byte("//line :1\n/*line \nx.y:3*/"))
	f.Fuzz(func(t *testing.T, src []byte) {
		r, err := Translate("/proj/dir/a.goty", src, Build)
		if err != nil {
			t.Fatal(err)
		}
		srcPos, outPos := 0, 0
		for _, s := range r.Map.Segments() {
			if s.Src != srcPos || s.Out != outPos {
				t.Fatalf("segment %+v does not follow the previous one", s)
			}
			if s.Copied && !bytes.Equal(src[s.Src:s.Src+s.SrcLen], r.Go[s.Out:s.Out+s.OutLen]) {
				t.Fatalf("copied segment %+v holds different bytes", s)
			}
			srcPos += s.SrcLen
			outPos += s.OutLen
		}
		if srcPos != len(src) || outPos != len(r.Go) {
			t.Fatalf("segments cover %d and %d bytes, want %d and %d", srcPos, outPos, len(src), len(r.Go))
		}
	})
}

package transpile

import (
	"bytes"
	"go/token"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/srcmap"
)

// ErrorMarker begins the names that a stub uses for errors. A number follows.
const ErrorMarker = "goty_error_"

// A StubError is an error for a stub to have.
type StubError struct {
	Pos    token.Position
	Number int
}

// Stub returns a translation for a file that cannot be translated because of
// some errors. When go loads the package, it finds a file with the same imports
// and build constraints. When it compiles the package, it reports a syntax
// error at the position of each error, with ErrorMarker and its number in the
// message: whoever runs go has to put the real message in its place. So go
// reports these errors as it does those in Go files, only if the package is
// part of what it builds, and does what it has to do after them.
func (f *Source) Stub(errors []StubError) *Result {
	b := srcmap.NewBuilder(f.Src)
	b.Generate(LineDirective(f.Name), 0, f.skip())
	off := f.File.Offset(f.importsEnd())
	if f.lacksImportPath() {
		// go reports it by itself, and has to find what is there.
		if i := bytes.IndexByte(f.Src[off:], '\n'); i >= 0 {
			off += i
		} else {
			off = len(f.Src)
		}
	}
	from := f.skip()
	for _, spec := range f.AST.Imports {
		if spec.Path.Block != nil { // an error, and not a literal of Go
			start, end := f.File.Offset(spec.Path.Pos()), f.File.Offset(spec.Path.End())
			b.Copy(from, start)
			b.Generate(spec.Path.Value, start, end)
			from = end
		}
	}
	b.Copy(from, off)
	var s strings.Builder
	s.WriteString("\nfunc _() {\n")
	for _, e := range errors {
		// The compiler reports the second name. In a file that imports "C",
		// cgo does it before, with go/parser, which after an error goes on at
		// the next keyword, and has only one error for each line of the source.
		s.WriteString("return x /*line " + directivePosition(e.Pos) + "*/" + ErrorMarker + strconv.Itoa(e.Number) + "\n")
	}
	s.WriteString("return\n}\n")
	b.Generate(s.String(), off, len(f.Src))
	out, m := b.Result()
	return &Result{Go: out, Map: m}
}

// lacksImportPath reports whether there is something else in the place of the path
// of the last import.
func (f *Source) lacksImportPath() bool {
	n := len(f.AST.Imports)
	return n > 0 && f.AST.Imports[n-1].Path.Value == ""
}

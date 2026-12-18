package transpile

import (
	"go/token"
	"strconv"
	"strings"

	"goty/internal/srcmap"
	"goty/internal/syntax/ast"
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
	end := f.AST.Name.End()
	for _, d := range f.AST.Decls {
		if d, ok := d.(*ast.GenDecl); ok && d.Tok == token.IMPORT {
			end = d.End()
		}
	}
	off := f.File.Offset(end)
	b.Copy(f.skip(), off)
	var s strings.Builder
	s.WriteString("\nfunc _() {\n")
	for _, e := range errors {
		// The compiler reports the second name.
		s.WriteString("x /*line " + directivePosition(e.Pos) + "*/" + ErrorMarker + strconv.Itoa(e.Number) + "\n")
	}
	s.WriteString("}\n")
	b.Generate(s.String(), off, len(f.Src))
	out, m := b.Result()
	return &Result{Go: out, Map: m}
}

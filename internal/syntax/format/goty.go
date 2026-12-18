package format

import (
	"go/token"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/parser"
)

// This file is goty's addition to the fork of go/format: the two steps of
// Source, for callers that work on the syntax tree in between, as cmd/gofmt
// does with its own copy of internal.go.

// A File is a parsed source file, or a list of declarations or statements
// parsed as if it were one.
type File struct {
	Fset *token.FileSet
	AST  *ast.File

	src       []byte
	sourceAdj func(src []byte, indent int) []byte
	indentAdj int
}

// Parse parses src, which was read from the named file. If fragmentOk is set,
// src may be a list of declarations or statements instead of a source file.
// With allErrors, the error lists every syntax error and not just the first
// ten on different lines.
func Parse(filename string, src []byte, fragmentOk, allErrors bool) (*File, error) {
	mode := parserMode
	if allErrors {
		mode |= parser.AllErrors
	}
	f := &File{Fset: token.NewFileSet(), src: src}
	var err error
	f.AST, f.sourceAdj, f.indentAdj, err = parse(f.Fset, filename, src, fragmentOk, mode)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// Complete reports whether f is a source file and not a fragment of one.
func (f *File) Complete() bool { return f.sourceAdj == nil }

// Bytes returns the source of f.AST in gofmt style.
func (f *File) Bytes() ([]byte, error) {
	return format(f.Fset, f.AST, f.sourceAdj, f.indentAdj, f.src, config)
}

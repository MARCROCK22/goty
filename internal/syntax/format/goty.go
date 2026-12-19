package format

import (
	"go/token"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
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

// SetEnumTypes writes in f the type of the enums that do not say it, int. The
// ones with data have none.
func (f *File) SetEnumTypes() {
	if slices.ContainsFunc(f.AST.Decls, declaresInt) {
		return // int is something else
	}
	for _, d := range f.AST.Decls {
		if d, ok := d.(*ast.EnumDecl); ok && d.Type == nil && d.TypeParams == nil && !d.HasData() {
			d.Type = &ast.Ident{NamePos: d.Name.End(), Name: "int"}
		}
	}
}

// declaresInt reports whether d declares something called int.
func declaresInt(d ast.Decl) bool {
	is := func(name *ast.Ident) bool { return name != nil && name.Name == "int" }
	switch d := d.(type) {
	case *ast.FuncDecl:
		return d.Recv == nil && is(d.Name)
	case *ast.EnumDecl:
		return is(d.Name)
	case *ast.GenDecl:
		return slices.ContainsFunc(d.Specs, func(s ast.Spec) bool {
			switch s := s.(type) {
			case *ast.ImportSpec:
				return is(s.Name)
			case *ast.TypeSpec:
				return is(s.Name)
			case *ast.ValueSpec:
				return slices.ContainsFunc(s.Names, is)
			}
			return false
		})
	}
	return false
}

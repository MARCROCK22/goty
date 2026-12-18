// Package syntax holds goty's parser, printer and type checker: forks of
// go/scanner, go/ast, go/parser, go/printer, go/format and go/types from
// Go 1.27.4 (see LICENSE), in the subdirectories of the same names, and of
// go/internal/gcimporter in importer. go/token is used as is.
//
// goty source is Go plus goty's own syntax, so the parser must build exactly
// the tree go/parser builds, and report the same errors, for any input that
// is not goty syntax; the printer must format Go exactly as gofmt does, and the
// type checker must find the same types and errors as go/types. The tests check
// that on the Go files in GOROOT, and the parser by differential fuzzing too.
//
// Every change goty makes to the copied files carries a "goty:" comment, so
// that the fork can be brought up to a new Go release: copy the new files,
// rewrite the import paths, and apply the marked changes again.
package syntax

// Package syntax holds goty's parser and printer: forks of go/scanner,
// go/ast, go/parser, go/printer and go/format from Go 1.27.4 (see LICENSE),
// in the subdirectories of the same names. go/token is used as is.
//
// goty source is Go plus goty's own syntax, so the parser must build exactly
// the tree go/parser builds, and report the same errors, for any input that
// is not goty syntax; the printer must format Go exactly as gofmt does. The
// tests in this directory check both on every .go file in GOROOT and by
// differential fuzzing.
//
// Every change goty makes to the copied files carries a "goty:" comment, so
// that the fork can be brought up to a new Go release: copy the new files,
// rewrite the import paths, and apply the marked changes again.
package syntax

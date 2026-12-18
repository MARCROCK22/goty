# The goty specification

goty is Go plus syntax of its own. This document defines that syntax, how it is
translated to Go and what errors it gives. It grows with each feature of the
[plan](PLAN.md).

## Relation to Go

Every valid Go program is a valid goty program and means the same. A `.goty`
file that contains only Go compiles as if it were called `.go`. goty's own
syntax only takes constructs that are syntax errors in Go, so it never changes
the meaning of Go code.

## Translation

Each `NAME.goty` is translated to a virtual `NAME.go` in the same directory;
goty passes it to go with `-overlay` and never writes it to disk (except for
`goty export`). A package cannot have both `NAME.goty` and `NAME.go`.

The translation copies, byte for byte, all the text that is not goty syntax, and
replaces only the constructs of goty. Each replacement is recorded in a position
map (`internal/srcmap`) between the `.goty` and the `.go` file:

- A position in copied text corresponds exactly to the same one in the other
  file.
- A position inside generated text corresponds to the start of the goty
  construct that produced it.

There are two translations of the same file:

- **Build**, the one go compiles. It starts with `//line PATH.goty:1:1`, so that
  compiler errors, panics, stack traces and test logs name the `.goty` file. The
  relative `//line` and `/*line*/` directives of the file become absolute,
  relative to the directory of the `.goty` file, because go compiles the
  translation from a temporary directory.
- **Editor**, the one goty-lsp gives gopls. It adds no header and rewrites
  nothing but goty's syntax; gopls reports positions in it, and the map takes
  them to the `.goty` file.

## Syntax

None yet: it will come in milestones 5 to 8 of the plan.

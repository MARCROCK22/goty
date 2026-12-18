// Package transpile converts goty source code into Go source code.
//
// goty has no syntax of its own yet, so every goty file is a Go file and the
// translation copies it. A translation is built from edits to the source
// (package srcmap), so it comes with a map between offsets in the .goty file
// and in the Go file.
//
// There are two kinds of translation. A Build translation is what go
// compiles: it starts with a //line directive that points back at the .goty
// file, so compiler errors, panics, stack traces and test logs report
// positions in the file the user wrote. Its one rewrite concerns line
// directives already present in the source. The compiler resolves a relative
// file name in a line directive against the directory of the file it
// compiles. The translation is compiled from a temporary directory, so
// relative names are made absolute against the directory of the .goty file:
// the result is the path go would compute for a .go file in the same place.
//
// An Editor translation is what goty-lsp gives gopls as the .go file next to
// the .goty file. It has no header and no rewrites: gopls reports positions
// in it, and the map takes them back to the .goty file.
package transpile

import (
	"bytes"
	"fmt"
	"go/scanner"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"

	"goty/internal/srcmap"
)

// bom is the UTF-8 byte order mark. The Go compiler accepts it only as the
// very first bytes of a file, so it must not end up after the //line header.
var bom = []byte{0xEF, 0xBB, 0xBF}

// Mode selects the kind of translation.
type Mode int

const (
	// Build translations are compiled by go.
	Build Mode = iota
	// Editor translations are given to gopls.
	Editor
)

// A Result is a translation and its map.
type Result struct {
	Go  []byte
	Map *srcmap.Map // between offsets in the goty source and in Go
}

// Translate translates the goty source src into Go source.
//
// filename is the absolute path of the .goty file. A Build translation writes
// it into its //line directive, so that tools can locate the file. The error
// result is part of the API for goty's own syntax, which can contain errors.
func Translate(filename string, src []byte, mode Mode) (*Result, error) {
	if mode == Editor {
		return &Result{Go: bytes.Clone(src), Map: srcmap.Identity(len(src))}, nil
	}
	if strings.ContainsAny(filename, "\r\n") {
		return nil, fmt.Errorf("transpile: file name %q contains a line break", filename)
	}
	// The compiler accepts a byte order mark only as the very first bytes of
	// a file, so the header replaces it.
	skip := 0
	if bytes.HasPrefix(src, bom) {
		skip = len(bom)
	}
	edits := []srcmap.Edit{{Start: 0, End: skip, New: LineDirective(filename)}}
	for _, e := range absLineDirectives(src[skip:], filepath.Dir(filename)) {
		e.Start += skip
		e.End += skip
		edits = append(edits, e)
	}
	out, m, err := srcmap.Apply(src, edits)
	if err != nil {
		return nil, err
	}
	return &Result{Go: out, Map: m}, nil
}

// File returns the Build translation of the goty source src.
func File(filename string, src []byte) ([]byte, error) {
	r, err := Translate(filename, src, Build)
	if err != nil {
		return nil, err
	}
	return r.Go, nil
}

// absLineDirectives returns the edits that join the relative file names of
// the line directives in src to dir, following the compiler's rules
// (cmd/compile/internal/syntax): a //line comment must start at column 1, a
// /*line*/ comment may appear anywhere, even over several lines, and the
// directive must end in a valid :line or :line:col. Like the compiler, it
// leaves names alone when dir is ".".
func absLineDirectives(src []byte, dir string) []srcmap.Edit {
	if dir == "." || !bytes.Contains(src, []byte("line ")) {
		return nil
	}
	var edits []srcmap.Edit

	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, func(token.Position, string) {}, scanner.ScanComments)
	for {
		pos, tok, _ := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		start := file.Offset(pos)
		var text string // the comment without its delimiters
		switch {
		case bytes.HasPrefix(src[start:], []byte("//")):
			// go/scanner applies line directives too; ask for the physical
			// column, not the one a previous directive would report.
			if fset.PositionFor(pos, false).Column != 1 {
				continue
			}
			end := len(src)
			if i := bytes.IndexByte(src[start:], '\n'); i >= 0 {
				end = start + i
			}
			text = strings.TrimSuffix(string(src[start+2:end]), "\r")
		case bytes.HasPrefix(src[start:], []byte("/*")):
			i := bytes.Index(src[start+2:], []byte("*/"))
			if i < 0 {
				continue
			}
			text = string(src[start+2 : start+2+i])
		default:
			continue
		}
		rest, ok := strings.CutPrefix(text, "line ")
		if !ok {
			continue
		}
		name, ok := directiveFilename(rest)
		if !ok || name == "" || filepath.IsAbs(filepath.Clean(name)) {
			continue
		}
		nameStart := start + len("//line ")
		edits = append(edits, srcmap.Edit{Start: nameStart, End: nameStart + len(name), New: filepath.Join(dir, name)})
	}
	return edits
}

// directiveFilename returns the file name of a line directive's text (what
// follows "line "), which must end in :line or :line:col with numbers in
// 1..posMax. ok is false when the text is not a valid line directive; the
// compiler then ignores it or reports it at a column after the name, and goty
// leaves it unchanged. The checks follow updateBase in
// cmd/compile/internal/syntax.
func directiveFilename(text string) (name string, ok bool) {
	name, n, ok := trailingNumber(text)
	if !ok || n == 0 || n > posMax {
		return "", false
	}
	if rest, line, ok := trailingNumber(name); ok {
		// :line:col form; n was the column.
		if line == 0 || line > posMax {
			return "", false
		}
		name = rest
	}
	return name, true
}

// posMax is the largest line and column the compiler accepts
// (cmd/compile/internal/syntax.PosMax).
const posMax = 1 << 30

// trailingNumber splits text at its last colon and parses what follows as
// the compiler does: ok is false if there is no colon or no number after it.
func trailingNumber(text string) (rest string, n uint, ok bool) {
	i := strings.LastIndexByte(text, ':')
	if i < 0 {
		return "", 0, false
	}
	n64, err := strconv.ParseUint(text[i+1:], 10, 0)
	return text[:i], uint(n64), err == nil
}

// LineDirective returns the header that a Build translation puts before the
// source: a //line directive that maps the next line to line 1, column 1 of
// filename. The column is included on purpose; without it the compiler drops
// column numbers from its messages.
func LineDirective(filename string) string {
	return "//line " + filename + ":1:1\n"
}

// Package transpile converts goty source code into Go source code.
//
// A file without goty's own syntax is a Go file, and its translation copies it.
// In the others, the statements and declarations with some of it are lowered to
// Go (see lower.go), and the rest is copied. A translation comes with a map
// between offsets in the .gty file and in the Go file (package srcmap). See
// docs/spec.md for the rules.
//
// There are two main kinds of translation. A Build translation is what go
// compiles: it starts with a //line directive that points back at the .gty
// file, so compiler errors, panics, stack traces and test logs report
// positions in the file the user wrote. Code that moves gets directives of its
// own. The directives already present in the source change too. The compiler
// resolves a relative file name in a line directive against the directory of
// the file it compiles. The translation is compiled from a temporary directory,
// so relative names are made absolute against the directory of the .gty file:
// the result is the path go would compute for a .go file in the same place.
//
// An Editor translation is what goty-lsp gives gopls as the .go file next to
// the .gty file. It has no directives: gopls reports positions in it, and the
// map takes them back to the .gty file. It is there for files with errors too.
package transpile

import (
	"bytes"
	"errors"
	"fmt"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/srcmap"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/parser"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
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
	// Plain translations are to be read: they have nothing but the code.
	Plain
	// reference translations are Plain ones that make no effort to be good
	// code, for a test: they have a function literal for each expression that
	// is not Go, in its place.
	reference
)

// A Result is a translation and its map.
type Result struct {
	Go  []byte
	Map *srcmap.Map // between offsets in the goty source and in Go

	// Marks has the places that Insertions cannot find with Map.
	Marks []Mark

	// Added has, for an Editor translation, the names of functions and methods
	// that are not in the source.
	Added []string

	// Variants has, for an Editor translation, how the source writes the variants of the
	// enums that it declares, by their names in Go: Level.Debug for LevelDebug.
	Variants map[string]string

	// Errors has, for an Editor translation, what makes a Build translation
	// fail and is neither a syntax error nor one of the type checker.
	Errors scanner.ErrorList
}

// A Mark tells that a statement that has to run before the code at the offset
// Src of the source goes at the offset Out of its translation. If Out is negative, there is no
// place for it.
type Mark struct{ Src, Out int }

// Insertions returns the offsets in the translation where to write a
// statement that has to run before the code at an offset of the source: that of
// a statement of a block, that of the expression of an arm of match, or the one
// after "{", ":" or "else". There are several if the translation repeats the
// code. For an if or match expression outside functions, the statement goes at
// the beginning of the function that the translation has for it.
func (r *Result) Insertions(off int) []int {
	var list []int
	for _, m := range r.Marks {
		if m.Src == off {
			if m.Out < 0 {
				return nil
			}
			list = append(list, m.Out)
		}
	}
	if list == nil {
		list = r.Map.Copies(off - 1)
		for i := range list {
			list[i]++
		}
	}
	return list
}

// EditorPrefix is the prefix of the names of the variables that an Editor
// translation adds.
const EditorPrefix = "gotyTmp"

// A Source is a parsed .gty file.
type Source struct {
	Name string // absolute path
	Src  []byte
	File *token.File
	AST  *ast.File
	Err  error // the syntax errors, a scanner.ErrorList; nil if there are none

	// canonical is for an Editor translation to compare, which must be the same
	// for the same code whether it says the types that goty infers or not.
	canonical bool
	// imports, if it is not nil, gets the imports that the translation adds,
	// which are not in it then.
	imports *[]Import
}

// Parse parses the goty source src. filename is the absolute path of the file:
// a Build translation writes it into its //line directive, so that tools can
// locate the file.
func Parse(fset *token.FileSet, filename string, src []byte) *Source {
	// Without AllErrors, the parser gives up after ten errors, and returns no
	// tree at all. Like it does then, this takes only the first error of a line.
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution|parser.AllErrors|parser.LineErrors)
	if list, ok := err.(scanner.ErrorList); ok {
		list.RemoveMultiples()
		err = list
	}
	s := &Source{Name: filename, Src: src, AST: f, Err: err}
	if f != nil {
		s.File = fset.File(f.FileStart)
	}
	return s
}

// HasGoty reports whether the file uses goty's own syntax. Other files are Go,
// valid or not.
func (f *Source) HasGoty() bool { return f.AST != nil && (f.AST.Goty || f.AST.Unsure) }

// ErrNeedTypes is the error of Translate for a file whose translation depends
// on the types of the package, when it does not get them.
var ErrNeedTypes = errNeedTypes

// ErrTypes is the error of Translate for a file that does not have the type of
// some expression that its translation depends on, because the type checker has
// found errors in the package.
var ErrTypes = errTypes

// Translate translates the file into Go. t is what the type checker knows of
// its package, or nil: most files do not need it. Besides ErrNeedTypes and
// ErrTypes, the error can be a scanner.ErrorList, with the syntax errors of the
// file or what is wrong with something that the translation has to do.
//
// An Editor translation fails only with ErrNeedTypes, or if goty has a bug. It
// takes files with errors, and t can lack the types of anything.
func (f *Source) Translate(mode Mode, t *Types) (*Result, error) {
	if mode == Build {
		if strings.ContainsAny(f.Name, "\r\n") {
			return nil, fmt.Errorf("transpile: file name %q contains a line break", f.Name)
		}
		if f.HasGoty() && strings.Contains(f.Name, "*/") {
			return nil, fmt.Errorf("transpile: file name %q contains */", f.Name)
		}
	}
	if !f.HasGoty() && (t == nil || f.Err != nil && mode != Editor) {
		return f.render(code{{kind: copied, start: f.skipFor(mode), end: len(f.Src)}}, mode), nil
	}
	if f.Err != nil && mode != Editor {
		return nil, f.Err
	}
	pieces, l, err := f.lower(mode, t)
	var le *lowerError
	if errors.As(err, &le) {
		return nil, f.errorList([]*lowerError{le})
	}
	if err != nil {
		return nil, err
	}
	r := f.render(pieces, mode)
	r.Errors = f.errorList(l.problems)
	r.Added, r.Variants = l.added, l.variantNames
	if mode == Build { // for the coverage
		for _, s := range l.calls {
			r.Marks = append(r.Marks, Mark{f.File.Offset(s.Pos()) + len(errdefer), -1})
		}
	}
	return r, nil
}

func (f *Source) errorList(problems []*lowerError) scanner.ErrorList {
	var list scanner.ErrorList
	for _, p := range problems {
		list = append(list, &scanner.Error{Pos: f.position(f.File.Offset(p.pos)), Msg: p.msg})
	}
	return list
}

// skipFor returns where a translation that copies the whole file starts.
func (f *Source) skipFor(mode Mode) int {
	if mode == Build {
		return f.skip()
	}
	return 0
}

// Translate translates the goty source src into Go, if it can do it without
// types: see Source.Translate.
func Translate(filename string, src []byte, mode Mode) (*Result, error) {
	return Parse(token.NewFileSet(), filename, src).Translate(mode, nil)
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

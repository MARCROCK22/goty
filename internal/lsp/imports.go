package lsp

import (
	"bytes"
	"cmp"
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/diff"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The changes to the imports of a file.
//
// A translation has in the line of its package clause the imports that only it
// needs, and the declarations that goty translates are not as gofmt leaves them.
// When gopls adds an import, or removes one, it joins all the declarations, or
// formats the whole file. So the edits are about code that is not in the source.
// What they mean is clear, though: goty-lsp looks at which imports they add and
// remove, and makes its own edits in the source.

// A fileHeader is what a translation and its source have before the declarations.
type fileHeader struct {
	out, text []transpile.Import
	end       int // where the declarations of the translation start
	ok        bool
}

func headerOf(out, text []byte) func() fileHeader {
	return sync.OnceValue(func() (h fileHeader) {
		var ok1, ok2, ok3 bool
		h.out, ok1 = transpile.Imports(out)
		h.text, ok2 = transpile.Imports(text)
		h.end, ok3 = transpile.ImportsEnd(out)
		h.ok = ok1 && ok2 && ok3
		return h
	})
}

// gopls writes the names that packages have in the translation. Some are not those
// of the source: a package that goty needs can have there a name of its own, and
// then gopls uses it for anything of that package.

// addedPackage matches the name of a package that the translation gives, with the
// dot after it.
var addedPackage = regexp.MustCompile(`\b` + transpile.EditorPrefix + `Pkg\d+\b\.?`)

// sourceNames returns text, code that gopls wrote for the translation, with the
// names that packages have in the source.
func (t *translation) sourceNames(text string) string {
	if t == nil || !strings.Contains(text, transpile.EditorPrefix+"Pkg") {
		return text
	}
	h := t.header()
	return addedPackage.ReplaceAllStringFunc(text, func(s string) string {
		name, dot := strings.CutSuffix(s, ".")
		i := slices.IndexFunc(h.out, func(imp transpile.Import) bool { return imp.Name == name })
		if i < 0 {
			return s
		}
		path := h.out[i].Path
		name = packageName(path)
		if imp, ok := h.inSource(path); ok && imp.Name != "" {
			name = imp.Name
		}
		switch {
		case !dot:
			return name
		case name == ".":
			return ""
		}
		return name + "."
	})
}

// inSource returns the import of the source that gives a name to what is in the
// package at path.
func (h fileHeader) inSource(path string) (transpile.Import, bool) {
	i := slices.IndexFunc(h.text, func(imp transpile.Import) bool { return imp.Path == path && imp.Name != "_" })
	if i < 0 {
		return transpile.Import{}, false
	}
	return h.text[i], true
}

// missingImports returns the imports that some code of gopls for the translation
// needs, and that the source does not have.
func (t *translation) missingImports(code string) []transpile.Import {
	var list []transpile.Import
	h := t.header()
	for _, imp := range h.out {
		if _, ok := h.inSource(imp.Path); ok || !namesPackage(code, cmp.Or(imp.Name, packageName(imp.Path))) {
			continue
		}
		if strings.HasPrefix(imp.Name, transpile.EditorPrefix) {
			imp.Name = ""
		}
		list = append(list, imp)
	}
	return list
}

// namesPackage reports whether code has name with a dot after it, as in fmt.Print.
func namesPackage(code, name string) bool {
	for i := 0; ; {
		n := strings.Index(code[i:], name+".")
		if n < 0 {
			return false
		}
		before, _ := utf8.DecodeLastRuneInString(code[:i+n])
		if before != '.' && before != '_' && !unicode.IsLetter(before) && !unicode.IsDigit(before) {
			return true
		}
		i += n + len(name)
	}
}

// packageName returns the name that a package probably has, from its path.
func packageName(importPath string) string {
	base := path.Base(importPath)
	if strings.HasPrefix(base, "v") && len(base) > 1 && strings.Trim(base[1:], "0123456789") == "" && path.Dir(importPath) != "." {
		base = path.Base(path.Dir(importPath))
	}
	base = strings.TrimPrefix(base, "go-")
	if i := strings.IndexFunc(base, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }); i > 0 {
		base = base[:i]
	}
	return base
}

// An outEdit is an edit of a translation.
type outEdit struct {
	m          any // as gopls sends it
	start, end int
	text       string
}

// outEdits returns the edits in list, or false if one does not have the form of
// an edit.
func (w *mapper) outEdits(list []any, tr *translation) ([]outEdit, bool) {
	var edits []outEdit
	for _, e := range list {
		r, ok1 := rangeIn(object(object(e)["range"]))
		text, ok2 := object(e)["newText"].(string)
		edit := outEdit{e, tr.out.offset(r.Start, w.enc), tr.out.offset(r.End, w.enc), text}
		if !ok1 || !ok2 || edit.end < edit.start {
			return nil, false
		}
		edits = append(edits, edit)
	}
	return edits, true
}

// applyOut returns the translation with some edits, or false if they are not in
// order.
func applyOut(tr *translation, edits []outEdit) ([]byte, bool) {
	var text []byte
	last := 0
	for _, e := range edits {
		if e.start < last || e.end < e.start {
			return nil, false
		}
		text = append(append(text, tr.out.text[last:e.start]...), e.text...)
		last = e.end
	}
	return append(text, tr.out.text[last:]...), true
}

// fits reports whether the mapper can make an edit in the source as it is.
func (w *mapper) fits(e outEdit, tr *translation) bool {
	r := textRange{tr.out.position(e.start, w.enc), tr.out.position(e.end, w.enc)}
	to, exact := tr.toText(r, w.enc)
	same, _ := tr.text.slice(to, w.enc)
	return exact && w.canEdit(tr.out.text[e.start:e.end], same, e.start, e.text, tr)
}

// An importChange is what some edits do to the imports of a file.
type importChange struct{ add, remove []transpile.Import }

// importChange returns the difference between the imports of text, which is the
// translation with some edits, and those that the translation has, as far as the
// source goes.
func (h fileHeader) importChange(text []byte) (c importChange, ok bool) {
	now, ok := transpile.Imports(text)
	if !ok {
		return c, false
	}
	for _, imp := range now {
		if !slices.Contains(h.out, imp) && !slices.Contains(h.text, imp) {
			c.add = append(c.add, imp)
		}
	}
	for _, imp := range h.out {
		if !slices.Contains(now, imp) && slices.Contains(h.text, imp) {
			c.remove = append(c.remove, imp)
		}
	}
	return c, true
}

// editImports returns the edits that make a change in the source, for the
// editor. Many completions have the same.
func (w *mapper) editImports(c importChange, tr *translation) ([]any, bool) {
	key := fmt.Sprintf("%p %q", tr, c)
	if edits, ok := w.imports[key]; ok {
		return edits, edits != nil
	}
	if w.imports == nil {
		w.imports = make(map[string][]any)
	}
	w.imports[key] = nil
	text, ok := transpile.EditImports(tr.text.text, c.remove, c.add)
	if !ok {
		return nil, false
	}
	edits := []any{}
	if change := contentDiff(tr.text.text, text, w.enc); !bytes.Equal(tr.text.text, text) {
		edits = append(edits, textEdit{Range: *change.Range, NewText: change.Text})
	}
	w.imports[key] = edits
	return edits, true
}

// completionItem maps a completion. The additional edits of one are those of the
// imports that it needs, and one at the cursor, before what it replaces.
func (w *mapper) completionItem(item any, tr *translation) any {
	obj := object(item)
	if tr != nil && obj != nil {
		code, _ := object(obj["textEdit"])["newText"].(string)
		if own, ok := w.completionImports(obj, tr.missingImports(code), tr); ok {
			w.value(obj, tr)
			rest, _ := obj["additionalTextEdits"].([]any)
			obj["additionalTextEdits"] = slices.Concat(own, rest)
			return obj
		}
	}
	item, _ = w.value(item, tr)
	return item
}

// completionImports returns the edits that add to the source the imports of a
// completion, and those that it needs from missing, and takes out of it those of
// gopls. It reports false if it leaves it as it is.
func (w *mapper) completionImports(item map[string]any, missing []transpile.Import, tr *translation) ([]any, bool) {
	if fmt.Sprint(item["kind"]) == "9" { // a package, which the translation can have
		for _, imp := range tr.header().out {
			if strconv.Quote(imp.Path) == item["detail"] && !slices.Contains(tr.header().text, imp) {
				if strings.HasPrefix(imp.Name, transpile.EditorPrefix) {
					imp.Name = ""
				}
				missing = append(missing, imp)
			}
		}
	}
	list, _ := item["additionalTextEdits"].([]any)
	if len(list) == 0 {
		if len(missing) == 0 {
			return nil, false
		}
		return w.editImports(importChange{add: missing}, tr)
	}
	edits, ok := w.outEdits(list, tr)
	h := tr.header()
	if !ok || !h.ok {
		return nil, false
	}

	// That of the cursor is either the first one, which removes the operand, or
	// the last one, which adds something before it.
	isBlank := func(s string) bool { return strings.TrimSpace(s) == "" }
	rest := []any{}
	if e := edits[0]; e.start >= h.end && e.text == "" && !isBlank(string(tr.out.text[e.start:e.end])) {
		rest, edits = append(rest, e.m), edits[1:]
	}
	if n := len(edits); n > 0 {
		if e := edits[n-1]; e.start >= h.end && e.start == e.end && !isBlank(e.text) && !strings.Contains(e.text, "\n") {
			rest, edits = append(rest, e.m), edits[:n-1]
		}
	}
	if len(missing) == 0 && !slices.ContainsFunc(edits, func(e outEdit) bool { return e.start > h.end || !w.fits(e, tr) }) {
		return nil, false
	}

	all := importChange{add: missing}
	for len(edits) > 0 { // each import can have its own edits
		n := 1
		for n < len(edits) && edits[n].start >= edits[n-1].end {
			n++
		}
		text, ok := applyOut(tr, edits[:n])
		if !ok {
			return nil, false
		}
		c, ok := h.importChange(text)
		if !ok {
			return nil, false
		}
		all.add, all.remove = append(all.add, c.add...), append(all.remove, c.remove...)
		edits = edits[n:]
	}
	own, ok := w.editImports(all, tr)
	if !ok {
		return nil, false
	}
	item["additionalTextEdits"] = rest
	return own, true
}

// addsPackage reports whether item, a completion for the source, is a package that it does not import, where nothing
// is written. gopls does not offer them there, but for it, those that the translation needs are imported.
func addsPackage(item map[string]any) bool {
	edits, _ := item["additionalTextEdits"].([]any)
	if fmt.Sprint(item["kind"]) != "9" || len(edits) == 0 {
		return false
	}
	edit := object(item["textEdit"])
	r, ok := rangeIn(object(edit["range"]))
	if !ok {
		r, ok = rangeIn(object(edit["insert"]))
	}
	return ok && r.Start == r.End
}

// inAddedPackage reports whether label, that of a completion of gopls, is something in a package that the source does
// not import, with the name of the package before: gopls offers it because the translation imports it.
func (t *translation) inAddedPackage(label string) bool {
	pkg, _, ok := strings.Cut(label, ".")
	if t == nil || !ok {
		return false
	}
	h := t.header()
	return slices.ContainsFunc(h.out, func(imp transpile.Import) bool {
		_, isThere := h.inSource(imp.Path)
		return !isThere && cmp.Or(imp.Name, packageName(imp.Path)) == pkg
	})
}

// documentEdits maps the edits of the document at uri, which change the translation to
// what gopls wants.
func (w *mapper) documentEdits(list []any, tr *translation, uri string) any {
	if w.optionals != nil && w.toText && !w.names {
		if o := w.optionals(pathFromURI(uri)); o != nil {
			for _, e := range list {
				if text, ok := object(e)["newText"].(string); ok {
					text = o.code(text)
					object(e)["newText"] = text
					w.inexact = w.inexact || tr == nil && o.names(text)
				}
			}
		}
	}
	mapped := func(list []any) []any {
		out, _ := w.value(list, tr)
		return out.([]any)
	}
	if tr == nil || !w.toText || w.names {
		return mapped(list)
	}
	edits, ok := w.outEdits(list, tr)
	h := tr.header()
	if !ok || !h.ok {
		return mapped(list)
	}
	slices.SortStableFunc(edits, func(a, b outEdit) int { return a.start - b.start })
	missing := func(edits []outEdit) (list []transpile.Import) {
		for _, e := range edits {
			list = append(list, tr.missingImports(e.text)...)
		}
		return list
	}
	if !slices.ContainsFunc(edits, func(e outEdit) bool { return !w.fits(e, tr) }) {
		add := missing(edits)
		if len(add) == 0 {
			return mapped(list)
		}
		n := sort.Search(len(edits), func(i int) bool { return edits[i].start >= h.end })
		text, ok1 := applyOut(tr, edits[:n])
		c, ok2 := h.importChange(text)
		c.add = append(c.add, add...)
		own, ok3 := w.editImports(c, tr)
		if !ok1 || !ok2 || !ok3 {
			return mapped(list)
		}
		list = nil
		for _, e := range edits[n:] {
			list = append(list, e.m)
		}
		return slices.Concat(own, mapped(list))
	}
	text, ok := applyOut(tr, edits)
	if !ok {
		return mapped(list)
	}
	c, ok1 := h.importChange(text)
	end, ok2 := transpile.ImportsEnd(text)
	if !ok1 || !ok2 {
		return mapped(list)
	}
	code, ok := w.codeEdits(text, end, tr)
	if !ok || len(c.add)+len(c.remove)+len(code) == 0 || len(code) > 0 && !isFormatted(text) {
		return mapped(list)
	}
	c.add = append(c.add, missing(code)...)
	own, ok := w.editImports(c, tr)
	if !ok {
		return mapped(list)
	}
	list = nil
	for _, e := range code {
		point := func(off int) map[string]any {
			p := tr.out.position(off, w.enc)
			return map[string]any{"line": p.Line, "character": p.Character}
		}
		list = append(list, map[string]any{"range": map[string]any{"start": point(e.start), "end": point(e.end)}, "newText": e.text})
	}
	return slices.Concat(own, mapped(list))
}

// isFormatted reports whether text is as gofmt leaves it, which is how gopls
// leaves a file when its edits are not only what changes.
func isFormatted(text []byte) bool {
	formatted, err := format.Source(text)
	return err == nil && bytes.Equal(formatted, bytes.ReplaceAll(text, []byte("\r"), nil))
}

// A lexeme is a token of some code, or a comment.
type lexeme struct {
	start, end int
	text       string // without what gofmt changes
	depth      int    // in how many brackets it is
}

// lexemes returns the tokens that text has from off on, but for semicolons, which
// gofmt writes or not.
func lexemes(text []byte, off int) []lexeme {
	var list []lexeme
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(text)-off)
	s.Init(file, text[off:], func(token.Position, string) {}, scanner.ScanComments)
	depth := 0
	for {
		pos, tok, lit := s.Scan()
		l := lexeme{start: off + file.Offset(pos), text: lit}
		switch tok {
		case token.EOF:
			return list
		case token.SEMICOLON:
			continue
		case token.INT, token.FLOAT, token.IMAG:
			l.text = strings.ToLower(lit)
		case token.STRING:
			l.text = strings.ReplaceAll(lit, "\r", "")
		case token.COMMENT:
			l.text = strings.Join(strings.Fields(lit), " ")
			if n := bytes.IndexByte(text[l.start:], '\n'); lit[1] == '*' {
				l.end = l.start + 4 + bytes.Index(text[l.start+2:], []byte("*/"))
			} else if n >= 0 {
				l.end = l.start + len(bytes.TrimRight(text[l.start:l.start+n], "\r"))
			} else {
				l.end = len(text)
			}
		case token.RPAREN, token.RBRACK, token.RBRACE:
			depth--
		}
		if !tok.IsLiteral() && tok != token.COMMENT && tok != token.ILLEGAL {
			l.text = tok.String()
		}
		if l.end == 0 { // the scanner takes the \r out of the literals
			l.end = l.start + len(l.text)
			if tok == token.STRING && lit[0] == '`' {
				l.end = l.start + 2 + bytes.IndexByte(text[l.start+1:], '`')
			}
		}
		l.end, l.depth = min(l.end, len(text)), depth
		list = append(list, l)
		switch tok {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		}
	}
}

// codeEdits returns the edits that turn the code of the translation into that of
// text, which starts at end, without those that only give it another format. It
// reports false if one is in a place that the source does not have.
func (w *mapper) codeEdits(text []byte, end int, tr *translation) ([]outEdit, bool) {
	out := tr.out.text
	old, now := lexemes(out, tr.header().end), lexemes(text, end)
	words := func(list []lexeme) []string {
		words := make([]string, len(list))
		for i, l := range list {
			words[i] = l.text
		}
		return words
	}
	// between returns where what is between two tokens starts and ends.
	between := func(list []lexeme, i int, first, last int) (int, int) {
		if i > 0 {
			first = list[i-1].end
		}
		if i < len(list) {
			last = list[i].start
		}
		return first, last
	}
	var edits []outEdit
	shift := 0 // how many more tokens text has before the edit
	for _, e := range diff.Edits(words(old), words(now)) {
		newStart := e.Start + shift
		newEnd := newStart + len(e.New)
		shift += len(e.New) - (e.End - e.Start)
		if e.Start < e.End {
			edit := outEdit{start: old[e.Start].start, end: old[e.End-1].end}
			if newStart < newEnd {
				edit.text = string(text[now[newStart].start:now[newEnd-1].end])
			} else {
				edit.start, _ = between(old, e.Start, tr.header().end, len(out))
			}
			edits = append(edits, edit)
			continue
		}

		// The new tokens go between two, after the first one or before the second.
		// Inside a declaration both have to be in the source: next to added code
		// can be a statement where goty has an expression.
		a, b := between(old, e.Start, tr.header().end, len(out))
		from, _ := between(now, newStart, end, len(text))
		_, to := between(now, newEnd, end, len(text))
		after := outEdit{start: a, end: a, text: string(text[from:now[newEnd-1].end])}
		before := outEdit{start: b, end: b, text: string(text[now[newStart].start:to])}
		if e.Start > 0 && e.Start < len(old) && max(old[e.Start-1].depth, old[e.Start].depth) > 0 {
			whole := outEdit{start: old[e.Start-1].start, end: old[e.Start].end}
			if !w.fits(whole, tr) {
				return nil, false
			}
		}
		switch {
		case w.fits(after, tr):
			edits = append(edits, after)
		case w.fits(before, tr):
			edits = append(edits, before)
		default:
			return nil, false
		}
	}
	return edits, true
}

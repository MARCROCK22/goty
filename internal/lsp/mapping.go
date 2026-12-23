package lsp

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/srcmap"
	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Positions in .gty files with syntax of goty.
//
// The virtual file that gopls has for most .gty files is a copy, with the same
// positions. For a file with syntax of goty it is another text, and the
// positions in messages about the file have to change on their way. LSP has
// them in dozens of kinds of messages, but always in the same form: a position,
// or a range, in an object that names its document, or in the answer to a
// request about one. A mapper finds them without knowing each kind.

// A translation relates the text of a .gty file with the one gopls has.
//
// It does not change once made, so that both loops of the proxy can use it.
type translation struct {
	text, out *indexedText // what the editor has, and what gopls has
	m         *srcmap.Map  // from src to out
	header    func() fileHeader

	// src is the text that out is the translation of. If it is not text,
	// because goty could not translate that one, they have the same first head
	// bytes and the same last tail bytes.
	src        []byte
	head, tail int
	names      []changedName // in the order of out

	file *transpile.Source // whose text is src, or nil if it is not

	args     []namedArg // see argNames
	argsOnce sync.Once

	types     map[string]typeName // see typeNames
	typesOnce sync.Once

	added    []string          // the functions and methods that are only in out
	variants map[string]string // see transpile.Result
	path     string            // the .go name of the file
	marks    []transpile.Mark  // see missingValue

	version int32        // the document's, if it is open in the editor
	typed   bool         // the translation depends on types
	broken  bool         // the file has syntax errors
	own     []diagnostic // what goty-lsp itself finds in the file
}

func newTranslation(text, src, out []byte, m *srcmap.Map) *translation {
	t := &translation{text: newIndexedText(text), out: newIndexedText(out), m: m, src: src, header: headerOf(out, text)}
	t.names = changedNames(src, out, m)
	if bytes.Equal(text, src) {
		t.head = len(src)
		return t
	}
	n := min(len(text), len(src))
	for t.head < n && text[t.head] == src[t.head] {
		t.head++
	}
	for t.tail < n-t.head && text[len(text)-1-t.tail] == src[len(src)-1-t.tail] {
		t.tail++
	}
	return t
}

// A changedName is a name of the source that has another one in the translation,
// which ends in it: that of a variant of an enum has the one of the enum before,
// and the data of a variant begin with an upper case letter. If the package has something
// else called so, there is something after it.
type changedName struct {
	src, srcEnd int
	out, outEnd int
	tail        int // the length of what is after
}

// withoutTail returns the name in the translation, without what is after it.
func (t *translation) withoutTail(n *changedName) string {
	return string(t.out.text[n.out : n.outEnd-n.tail])
}

// changedNames returns the names that are another one in out, the translation of
// src.
func changedNames(src, out []byte, m *srcmap.Map) []changedName {
	var list []changedName
	segs := m.Segments()
	// tailAt returns the length of what the segment i adds to the name before it.
	tailAt := func(i int) int {
		n := 0
		if i < len(segs) && !segs[i].Copied {
			for n < segs[i].OutLen && out[segs[i].Out+n] == '_' {
				n++
			}
		}
		return n
	}
	for i, s := range segs {
		if tail := tailAt(i); tail > 0 && i > 0 && segs[i-1].Copied && segs[i-1].OutLen > 0 && isNameByte(out[s.Out-1]) {
			prev := segs[i-1]
			n := changedName{out: s.Out, outEnd: s.Out + tail, srcEnd: prev.Src + prev.SrcLen, tail: tail}
			for n.out > prev.Out && isNameByte(out[n.out-1]) {
				n.out--
			}
			n.src = n.srcEnd - (s.Out - n.out)
			if isWholeName(src, n.src, n.srcEnd) && isWholeName(out, n.out, n.outEnd) {
				list = append(list, n)
			}
			continue
		}
		if s.Copied || s.OutLen == 0 || !isNameByte(out[s.Out+s.OutLen-1]) {
			continue
		}
		n := changedName{out: s.Out + s.OutLen, outEnd: s.Out + s.OutLen}
		for n.out > s.Out && isNameByte(out[n.out-1]) {
			n.out--
		}
		whole := n.out == s.Out // the segment is only part of a name
		if i+1 < len(segs) && segs[i+1].Copied && segs[i+1].OutLen > 0 && isNameByte(out[segs[i+1].Out]) {
			next := segs[i+1]
			for n.outEnd < next.Out+next.OutLen && isNameByte(out[n.outEnd]) {
				n.outEnd++
			}
			n.src, n.srcEnd = next.Src, next.Src+n.outEnd-next.Out
			if whole && s.SrcLen > 0 && s.Src+s.SrcLen == next.Src {
				n.src = s.Src
			}
			if n.outEnd == next.Out+next.OutLen {
				n.tail = tailAt(i + 2)
				n.outEnd += n.tail
			}
		} else if whole && s.SrcLen > 0 && exportedName(string(src[s.Src:s.Src+s.SrcLen])) == string(out[s.Out:n.outEnd]) {
			n.src, n.srcEnd, n.tail = s.Src, s.Src+s.SrcLen, tailAt(i+1)
			n.outEnd += n.tail
		} else {
			continue
		}
		if isWholeName(src, n.src, n.srcEnd) && isWholeName(out, n.out, n.outEnd) {
			list = append(list, n)
		}
	}
	return list
}

// isWholeName reports whether the bytes of text from start to end are a name,
// and not a part of one.
func isWholeName(text []byte, start, end int) bool {
	return start < end && !bytes.ContainsFunc(text[start:end], func(r rune) bool { return r < utf8.RuneSelf && !isNameByte(byte(r)) }) &&
		(start == 0 || !isNameByte(text[start-1])) && (end == len(text) || !isNameByte(text[end]))
}

// isNameByte reports whether b can be in a name.
func isNameByte(b byte) bool {
	return b == '_' || b >= utf8.RuneSelf || '0' <= b && b <= '9' || 'a' <= b|0x20 && b|0x20 <= 'z'
}

func isNameRune(r rune) bool { return r >= 0x80 || isNameByte(byte(r)) }

// exportedName returns name with its first letter in upper case.
func exportedName(name string) string {
	_, n := utf8.DecodeRuneInString(name)
	return strings.ToUpper(name[:n]) + name[n:]
}

// nameInOut returns the name whose range in the translation is r, or nil.
func (t *translation) nameInOut(r textRange, enc encoding) *changedName {
	return t.nameIn(t.out.offset(r.Start, enc), t.out.offset(r.End, enc))
}

// nameIn returns the name that is in the translation from start to end, or nil.
func (t *translation) nameIn(start, end int) *changedName {
	i := sort.Search(len(t.names), func(i int) bool { return t.names[i].out >= start })
	if i < len(t.names) && t.names[i].out == start && t.names[i].outEnd == end {
		return &t.names[i]
	}
	return nil
}

// nameAt returns the name around a position of the editor's text, or at one of
// its ends, or nil.
func (t *translation) nameAt(pos position, enc encoding) *changedName {
	off, ok := shift(t.text.offset(pos, enc), t.head, t.tail, len(t.text.text), len(t.src))
	if !ok {
		return nil
	}
	return t.nameAround(off, off)
}

// nameAround returns the name that has the bytes of src from start to end, or
// nil.
func (t *translation) nameAround(start, end int) *changedName {
	for i, n := range t.names {
		if n.src <= start && end <= n.srcEnd {
			return &t.names[i]
		}
	}
	return nil
}

// renamed returns the new name in the translation if name is the one in the
// source.
func (t *translation) renamed(n *changedName, name string) string {
	old, long := string(t.src[n.src:n.srcEnd]), t.withoutTail(n)
	if prefix, ok := strings.CutSuffix(long, old); ok {
		return prefix + name
	}
	return exportedName(name)
}

// renamedInSource is the opposite of renamed. It reports false if name cannot be
// the one in the translation, whatever it is in the source.
func (t *translation) renamedInSource(n *changedName, name string) (string, bool) {
	old, long := string(t.src[n.src:n.srcEnd]), t.withoutTail(n)
	if prefix, ok := strings.CutSuffix(long, old); ok {
		rest, ok := strings.CutPrefix(name, prefix)
		return rest, ok && rest != "" && exportedName(rest) == rest
	}
	_, size := utf8.DecodeRuneInString(name)
	return strings.ToLower(name[:size]) + name[size:], exportedName(name) == name
}

// toOut maps a range of the editor's text to gopls's.
func (t *translation) toOut(r textRange, enc encoding) (textRange, bool) {
	start, ok1 := shift(t.text.offset(r.Start, enc), t.head, t.tail, len(t.text.text), len(t.src))
	end, ok2 := shift(t.text.offset(r.End, enc), t.head, t.tail, len(t.text.text), len(t.src))
	a, b, exact := t.m.OutRange(start, end)
	if start == end && (atNameEnd(t.src, start) || atValue(t.src, start) && (start == len(t.src) || !isNameByte(t.src[start]))) {
		// What comes next in the translation can be something else.
		if _, after, ok := t.m.OutRange(start-1, start); ok {
			a, b, exact = after, after, true
		}
	} else if at, ok := t.missingValue(start); ok && start == end {
		a, b, exact = at, at, true
	}
	if !exact && ok1 && ok2 {
		if n := t.nameAround(start, end); n != nil {
			if a = n.out; start > n.src {
				a = n.outEnd - n.tail - (n.srcEnd - start)
			}
			b, exact = a, true
			if start < end {
				b = n.outEnd - n.tail - (n.srcEnd - end)
			}
		}
	}
	return textRange{Start: t.out.position(a, enc), End: t.out.position(b, enc)}, exact && ok1 && ok2
}

// nameToOut is toOut for the position of something that is there, and not of what somebody is
// going to write: the start of a name is in that name, and not at the end of what is before it,
// after which the translation can have something else, as in f(gotyTmp1.E) for f(e).
func (t *translation) nameToOut(pos position, enc encoding) (textRange, bool) {
	start, ok := shift(t.text.offset(pos, enc), t.head, t.tail, len(t.text.text), len(t.src))
	if ok && start < len(t.src) && isNameByte(t.src[start]) && (start == 0 || !isNameByte(t.src[start-1])) {
		at, _, exact := t.m.OutRange(start, start+1)
		if n := t.nameAround(start, start+1); !exact && n != nil {
			at, exact = n.out, true
		}
		if exact {
			p := t.out.position(at, enc)
			return textRange{p, p}, true
		}
	}
	return t.toOut(textRange{pos, pos}, enc)
}

// atNameEnd reports whether off is the end of a name in text, or of the dot before
// one that somebody is going to write.
func atNameEnd(text []byte, off int) bool {
	inName := func(i int) bool { return i >= 0 && i < len(text) && isNameByte(text[i]) }
	return (inName(off-1) || off > 0 && off <= len(text) && text[off-1] == '.') && !inName(off)
}

// atValue reports whether off is after an "=" in text, where somebody is going to write
// a value.
func atValue(text []byte, off int) bool {
	return off <= len(text) && bytes.HasSuffix(bytes.TrimRight(text[:off], " \t"), []byte("="))
}

// toText maps a range of gopls's text to the editor's.
func (t *translation) toText(r textRange, enc encoding) (textRange, bool) {
	from, to := t.out.offset(r.Start, enc), t.out.offset(r.End, enc)
	a, b, exact := t.m.SrcRange(from, to)
	if from == to && (atNameEnd(t.out.text, from) || atValue(t.out.text, from)) {
		if _, after, ok := t.m.SrcRange(from-1, from); ok { // and not what comes next in the translation
			a, b, exact = after, after, true
		}
	}
	if n := t.nameIn(from, to); n != nil {
		a, b, exact = n.src, n.srcEnd, true
	} else if i := slices.IndexFunc(t.marks, func(m transpile.Mark) bool { return m.Out == from }); i >= 0 && from == to {
		// The name of the argument, which the translation does not have, can be before it.
		if _, ok := t.missingValue(t.marks[i].Src); ok {
			a, b, exact = t.marks[i].Src, t.marks[i].Src, true
		}
	}
	start, ok1 := shift(a, t.head, t.tail, len(t.src), len(t.text.text))
	end, ok2 := shift(b, t.head, t.tail, len(t.src), len(t.text.text))
	return t.rangeOf(start, end, enc), exact && ok1 && ok2
}

// cover maps a range of the editor's text to the one of gopls's that has all that
// comes from it, for requests about a region.
func (t *translation) cover(r textRange, enc encoding) textRange {
	start, _ := shift(t.text.offset(r.Start, enc), t.head, t.tail, len(t.text.text), len(t.src))
	end, _ := shift(t.text.offset(r.End, enc), t.head, t.tail, len(t.text.text), len(t.src))
	a, b := len(t.out.text), 0
	for _, s := range t.m.Segments() {
		if s.Src > end || s.Src+s.SrcLen < start {
			continue
		}
		from, to := s.Out, s.Out+s.OutLen
		if s.Copied {
			from = s.Out + max(0, start-s.Src)
			to = s.Out + min(s.SrcLen, end-s.Src)
		}
		a, b = min(a, from), max(b, to)
	}
	return textRange{Start: t.out.position(min(a, b), enc), End: t.out.position(b, enc)}
}

// rangeOf returns the range of the editor's text from one offset to another.
func (t *translation) rangeOf(start, end int, enc encoding) textRange {
	return textRange{Start: t.text.position(start, enc), End: t.text.position(end, enc)}
}

// shift maps off from a text of length from to one of length to which has the
// same first head and last tail bytes. In what is different, it reports false.
func shift(off, head, tail, from, to int) (int, bool) {
	switch {
	case off <= head:
		return off, true
	case off >= from-tail:
		return off - from + to, true
	default:
		return head, false
	}
}

var addedName = regexp.MustCompile(`\b` + transpile.EditorPrefix + `(?:Type\d+_[\pL\pN_]*|(?:Pkg)?\d+\b)`)

// describe returns msg, a message for the user, with the source in the place of
// the variables that the translation adds.
func (t *translation) describe(msg string) string {
	msg = t.sourceText(msg)
	if !strings.Contains(msg, transpile.EditorPrefix) {
		return msg
	}
	return addedName.ReplaceAllStringFunc(msg, func(name string) string {
		for _, s := range t.m.Segments() {
			// A call with a "?" can have several values.
			names := strings.Split(string(t.out.text[s.Out:s.Out+s.OutLen]), ", ")
			if s.Copied || s.SrcLen == 0 || !slices.Contains(names, name) {
				continue
			}
			src := string(t.src[s.Src : s.Src+s.SrcLen])
			if len(src) <= 60 && !strings.Contains(src, "\n") {
				return src
			}
			return "expression"
		}
		return name
	})
}

// An indexedText is a text with an index of its lines, to map many positions.
type indexedText struct {
	text  []byte
	lines []int // the offsets where they start
}

func newIndexedText(text []byte) *indexedText {
	d := &indexedText{text: text, lines: []int{0}}
	for i, b := range text {
		if b == '\n' {
			d.lines = append(d.lines, i+1)
		}
	}
	return d
}

// offset is the function offset for the text.
func (d *indexedText) offset(pos position, enc encoding) int {
	if pos.Line < 0 {
		return 0
	}
	if pos.Line >= len(d.lines) {
		return len(d.text)
	}
	start := d.lines[pos.Line]
	return start + offset(d.text[start:], position{Character: pos.Character}, enc)
}

// position is the function positionOf for the text.
func (d *indexedText) position(off int, enc encoding) position {
	off = min(max(off, 0), len(d.text))
	for off > 0 && off < len(d.text) && !utf8.RuneStart(d.text[off]) {
		off--
	}
	line := sort.SearchInts(d.lines, off+1) - 1
	return position{Line: line, Character: positionOf(d.text[d.lines[line]:off], off-d.lines[line], enc).Character}
}

// slice returns the text in a range, and the offset where it starts.
func (d *indexedText) slice(r textRange, enc encoding) ([]byte, int) {
	start, end := d.offset(r.Start, enc), d.offset(r.End, enc)
	return d.text[start:max(start, end)], start
}

// A mapper maps the positions in messages.
type mapper struct {
	enc  encoding
	find func(uri string) *translation // nil if the positions of the document stay
	// toText says the direction: from gopls to the editor, or the other way.
	toText bool
	// names is set for the edits of a rename. The translation will have the new
	// name where it added the old one.
	names bool
	// badName is a new name in the edits of a rename that cannot be the one of
	// something that has another name in the source.
	badName string
	// given is the name in the edits of a rename that only the translation declares, if any, and
	// why: see translation.given.
	given string
	// enum is the enum that gets another name in the edits of a rename, if any.
	// goNames is set for the edits of its variants.
	enum    *enumRename
	goNames bool
	// completion is set for a request for a completion, which is about what comes next at
	// the cursor, and for its edits, which are there.
	completion bool
	// variants returns the names that only Go has for the file of tr. It can be nil.
	variants func(tr *translation) goNames
	// optionals returns what the file at path needs for the fields that can be absent, which can be
	// nil. It can be nil too.
	optionals func(path string) *optionals
	// inexact is set when an edit changes something that the translation added.
	// Nobody can apply it.
	inexact bool
	// breaksString is set too when it would put a line break in a string that
	// cannot have it.
	breaksString bool
	mapped       bool // some position is mapped
	// imports are the results of editImports.
	imports map[string][]any
}

// refusal returns why nobody can apply the edits, if so.
func (w *mapper) refusal() error {
	switch {
	case w.breaksString:
		return errBreaksString
	case w.inexact:
		return errAddedCode
	}
	return nil
}

// value maps the positions in v, decoded JSON about a document whose
// translation is tr, or nil if they stay as they are. It reports false if v is
// about something that is not in the document.
func (w *mapper) value(v any, tr *translation) (any, bool) {
	switch v := v.(type) {
	case string:
		if w.toText {
			return tr.sourceText(v), true
		}
	case []any:
		return w.list(v, tr), true
	case map[string]any:
		if r, ok := rangeIn(v); ok {
			return w.textRange(r, tr)
		}
		if p, ok := positionIn(v); ok {
			r, exact := w.textRange(textRange{p, p}, tr)
			return r["start"], exact
		}
		return v, w.object(v, tr)
	}
	return v, true
}

// textRange maps a range.
func (w *mapper) textRange(r textRange, tr *translation) (map[string]any, bool) {
	exact := true
	if tr != nil {
		w.mapped = true
		switch {
		case w.toText:
			r, exact = tr.toText(r, w.enc)
		case r.Start == r.End && !w.completion:
			r, exact = tr.nameToOut(r.Start, w.enc)
		default:
			r, exact = tr.toOut(r, w.enc)
		}
	}
	return r.object(), exact
}

// list maps the elements of a list. It removes the ones that are not in the
// document, and the repeated ones, which come from code that is there twice in
// the translation.
func (w *mapper) list(list []any, tr *translation) []any {
	saved := w.mapped
	w.mapped = false
	out := make([]any, 0, len(list))
	for _, e := range list {
		if e, ok := w.value(e, tr); ok || !w.toText {
			out = append(out, e)
		}
	}
	if w.mapped && w.toText && len(out) > 1 {
		seen := make(map[string]bool)
		out = slices.DeleteFunc(out, func(e any) bool {
			m, ok := e.(map[string]any)
			if !ok || m["label"] != nil { // completion items
				return false
			}
			if r, ok := m["range"].(map[string]any); ok && m["newText"] != nil && reflect.DeepEqual(r["start"], r["end"]) {
				return false // an insertion can be there twice
			}
			data, err := json.Marshal(m)
			again := err == nil && seen[string(data)]
			seen[string(data)] = true
			return again
		})
	}
	w.mapped = w.mapped || saved
	return out
}

// object maps the positions in m. It reports false if what m is about, judging
// by its range, is not in the document.
func (w *mapper) object(m map[string]any, tr *translation) bool {
	for _, key := range []string{"uri", "URI"} {
		if uri, ok := m[key].(string); ok {
			tr = w.find(uri)
		}
	}
	if doc, ok := m["textDocument"].(map[string]any); ok {
		if uri, ok := doc["uri"].(string); ok {
			tr = w.find(uri)
		}
	}
	_, isEdit := m["newText"].(string)
	if isEdit && tr != nil {
		return w.edit(m, tr)
	}
	if start, ok := m["startLine"].(json.Number); ok && tr != nil { // a folding range
		return w.folding(m, start, tr)
	}

	keep := true
	_, hasSelection := m["selectionRange"]
	for k, v := range m {
		child := tr
		switch k {
		case "data", "arguments":
			continue // gopls's own, which the editor sends back as they are
		case "targetRange", "targetSelectionRange":
			uri, _ := m["targetUri"].(string)
			child = w.find(uri)
		case "fromRanges": // of calls, in the caller
			if from, ok := m["from"].(map[string]any); ok {
				uri, _ := from["uri"].(string)
				child = w.find(uri)
			}
		case "changes":
			if changes, ok := v.(map[string]any); ok {
				for uri, edits := range changes {
					list, _ := edits.([]any)
					changes[uri] = w.documentEdits(list, w.find(uri), uri)
				}
				continue
			}
		case "edits":
			if list, ok := v.([]any); ok && m["textDocument"] != nil {
				uri, _ := object(m["textDocument"])["uri"].(string)
				m[k] = w.documentEdits(list, tr, uri)
				continue
			}
		}
		mapped, ok := w.value(v, child)
		m[k] = mapped
		if k == "location" && !ok && m["value"] != nil { // a part of an inlay hint
			delete(m, k)
			continue
		}
		switch k {
		case "range":
			keep = keep && (ok || hasSelection)
		case "selectionRange", "targetSelectionRange", "position", "location":
			keep = keep && ok
		}
	}
	return keep
}

// edit maps the range of a text edit. An edit must replace text that is the
// same on both sides.
func (w *mapper) edit(m map[string]any, tr *translation) bool {
	text := m["newText"].(string)
	for _, k := range []string{"range", "insert", "replace"} { // the last two, in completion items
		v, _ := m[k].(map[string]any)
		r, ok := rangeIn(v)
		if !ok {
			continue
		}
		mapped, exact := w.textRange(r, tr)
		m[k] = mapped
		if !w.toText {
			continue
		}
		to, _ := rangeIn(mapped)
		old, start := tr.out.slice(r, w.enc)
		same, _ := tr.text.slice(to, w.enc)
		if n := tr.nameInOut(r, w.enc); n != nil && w.names && exact {
			if w.goNames {
				return false
			}
			name, ok := tr.renamedInSource(n, text)
			if !ok {
				w.badName = text
			}
			m["newText"] = name
			continue
		}
		if w.names && exact && w.enum == nil {
			a, b, _ := tr.m.SrcRange(tr.out.offset(r.Start, w.enc), tr.out.offset(r.End, w.enc))
			w.enum = tr.renamedEnum(a, b, text)
		}
		text = tr.sourceNames(text)
		if o := w.optionalsOf(tr); o != nil && !w.names {
			text = o.code(text)
			w.inexact = w.inexact || o.names(text) && !o.names(string(old))
		}
		if w.variants != nil && !w.names {
			var ok bool
			hides := func(name string) bool {
				at, _, _ := tr.m.SrcRange(tr.out.offset(r.Start, w.enc), tr.out.offset(r.End, w.enc))
				return tr.usesName(at, name)
			}
			if text, ok = w.variants(tr).inSource(text, hides); !ok {
				w.inexact = true
			}
		}
		m["newText"] = text
		switch {
		case w.names && !exact && len(old) > 0:
			if why := tr.given(r, w.enc); why != "" {
				w.given = string(old) + ": " + why
			}
			return false // the translation will have the new name
		case !exact, !w.canEdit(old, same, start, text, tr):
			w.inexact = true
		case strings.Contains(text, "\n"):
			off, ok := shift(tr.text.offset(to.Start, w.enc), tr.head, tr.tail, len(tr.text.text), len(tr.src))
			if ok && tr.inOneLine(off) {
				w.inexact, w.breaksString = true, true
			}
		}
	}
	return true
}

// optionalsOf returns optionals for the file of tr.
func (w *mapper) optionalsOf(tr *translation) *optionals {
	if w.optionals == nil {
		return nil
	}
	return w.optionals(tr.path)
}

// canEdit reports whether an edit that replaces old, which is at start in the
// translation, with text can replace same in the source.
func (w *mapper) canEdit(old, same []byte, start int, text string, tr *translation) bool {
	if !bytes.Equal(old, same) && w.optionalsOf(tr).code(string(old)) != string(same) || addedName.MatchString(tr.sourceNames(text)) {
		return false
	}
	// What goes next to added code can be a statement, in a place where goty has
	// an expression.
	return len(old) > 0 || w.completion || tr.m.Inside(start)
}

// folding maps a folding range, whose positions have another form.
func (w *mapper) folding(m map[string]any, start json.Number, tr *translation) bool {
	number := func(key string, or int) int {
		n, ok := m[key].(json.Number)
		if !ok {
			return or
		}
		i, _ := n.Int64()
		return int(i)
	}
	line, _ := start.Int64()
	const lineEnd = 1 << 30
	r := textRange{
		Start: position{int(line), number("startCharacter", lineEnd)},
		End:   position{number("endLine", int(line)), number("endCharacter", lineEnd)},
	}
	mapped, _ := w.textRange(r, tr)
	r, _ = rangeIn(mapped)
	set := func(key string, n int) {
		if _, ok := m[key]; ok {
			m[key] = n
		}
	}
	set("startLine", r.Start.Line)
	set("startCharacter", r.Start.Character)
	set("endLine", r.End.Line)
	set("endCharacter", r.End.Character)
	return r.Start.Line < r.End.Line
}

// object returns the object that rangeIn returns r for.
func (r textRange) object() map[string]any {
	point := func(p position) map[string]any { return map[string]any{"line": p.Line, "character": p.Character} }
	return map[string]any{"start": point(r.Start), "end": point(r.End)}
}

// rangeIn returns the range that m is, if it is one.
func rangeIn(m map[string]any) (textRange, bool) {
	if len(m) != 2 {
		return textRange{}, false
	}
	start, ok1 := m["start"].(map[string]any)
	end, ok2 := m["end"].(map[string]any)
	if !ok1 || !ok2 {
		return textRange{}, false
	}
	a, ok1 := positionIn(start)
	b, ok2 := positionIn(end)
	return textRange{a, b}, ok1 && ok2
}

// positionIn returns the position that m is, if it is one.
func positionIn(m map[string]any) (position, bool) {
	if len(m) != 2 {
		return position{}, false
	}
	number := func(v any) (int, bool) {
		switch v := v.(type) {
		case json.Number:
			n, err := v.Int64()
			return int(n), err == nil
		case int:
			return v, true
		}
		return 0, false
	}
	line, ok1 := number(m["line"])
	character, ok2 := number(m["character"])
	return position{line, character}, ok1 && ok2
}

// semanticTokens maps the data of a semanticTokens response, five numbers for
// each token with its position relative to the one before.
func (w *mapper) semanticTokens(data []any, tr *translation) []any {
	type token struct {
		pos  position
		rest [3]int // length, type and modifiers
	}
	var tokens []token
	texts := tr.stringTexts()
	done := make(map[*ast.StringExpr]bool)
	var at position
	for ; len(data) >= 5; data = data[5:] {
		var n [5]int
		for i := range n {
			v, _ := data[i].(json.Number)
			x, _ := v.Int64()
			n[i] = int(x)
		}
		if n[0] > 0 {
			at = position{at.Line + n[0], 0}
		}
		at.Character += n[1]
		if i := tr.textOfToken(texts, at, w.enc); i >= 0 {
			// All the text at once, instead of what gopls finds in the format.
			of := texts[i].of
			for _, text := range texts {
				if text.of != of || done[of] {
					continue
				}
				for _, r := range tr.linesOf(text, w.enc) {
					tokens = append(tokens, token{r.Start, [3]int{r.End.Character - r.Start.Character, n[3], n[4]}})
				}
			}
			done[of] = true
			continue
		}
		r, exact := tr.toText(textRange{at, position{at.Line, at.Character + n[2]}}, w.enc)
		length := r.End.Character - r.Start.Character
		if exact && (length == n[2] || tr.nameInOut(textRange{at, position{at.Line, at.Character + n[2]}}, w.enc) != nil) {
			tokens = append(tokens, token{r.Start, [3]int{length, n[3], n[4]}})
		}
	}
	sort.SliceStable(tokens, func(i, j int) bool { return before(tokens[i].pos, tokens[j].pos) })
	out := make([]any, 0, 5*len(tokens))
	at = position{}
	for i, t := range tokens {
		if i > 0 && !before(at, t.pos) {
			continue // the same token again
		}
		line, character := t.pos.Line-at.Line, t.pos.Character
		if line == 0 {
			character -= at.Character
		}
		out = append(out, line, character, t.rest[0], t.rest[1], t.rest[2])
		at = t.pos
	}
	return out
}

// decode decodes JSON keeping the numbers as they are.
func decode(data []byte) (v any, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return v, dec.Decode(&v) == nil
}

package lsp

import (
	"bytes"
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"goty/internal/srcmap"
	"goty/internal/transpile"
)

// Positions in .goty files with syntax of goty.
//
// The virtual file that gopls has for most .goty files is a copy, with the same
// positions. For a file with syntax of goty it is another text, and the
// positions in messages about the file have to change on their way. LSP has
// them in dozens of kinds of messages, but always in the same form: a position,
// or a range, in an object that names its document, or in the answer to a
// request about one. A mapper finds them without knowing each kind.

// A translation relates the text of a .goty file with the one gopls has.
//
// It does not change once made, so that both loops of the proxy can use it.
type translation struct {
	text, out *indexedText // what the editor has, and what gopls has
	m         *srcmap.Map  // from src to out

	// src is the text that out is the translation of. If it is not text,
	// because goty could not translate that one, they have the same first head
	// bytes and the same last tail bytes.
	src        []byte
	head, tail int

	version int32        // the document's, if it is open in the editor
	typed   bool         // the translation depends on types
	broken  bool         // the file has syntax errors
	own     []diagnostic // what goty-lsp itself finds in the file
}

func newTranslation(text, src, out []byte, m *srcmap.Map) *translation {
	t := &translation{text: newIndexedText(text), out: newIndexedText(out), m: m, src: src}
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

// toOut maps a range of the editor's text to gopls's.
func (t *translation) toOut(r textRange, enc encoding) (textRange, bool) {
	start, ok1 := shift(t.text.offset(r.Start, enc), t.head, t.tail, len(t.text.text), len(t.src))
	end, ok2 := shift(t.text.offset(r.End, enc), t.head, t.tail, len(t.text.text), len(t.src))
	a, b, exact := t.m.OutRange(start, end)
	if start == end && t.atNameEnd(start) {
		// What comes next in the translation can be something else.
		if _, after, ok := t.m.OutRange(start-1, start); ok {
			a, b, exact = after, after, true
		}
	}
	return textRange{Start: t.out.position(a, enc), End: t.out.position(b, enc)}, exact && ok1 && ok2
}

// atNameEnd reports whether off is the end of a name in src.
func (t *translation) atNameEnd(off int) bool {
	inName := func(i int) bool {
		if i < 0 || i >= len(t.src) {
			return false
		}
		b := t.src[i]
		return b == '_' || b >= utf8.RuneSelf || '0' <= b && b <= '9' || 'a' <= b|0x20 && b|0x20 <= 'z'
	}
	return inName(off-1) && !inName(off)
}

// toText maps a range of gopls's text to the editor's.
func (t *translation) toText(r textRange, enc encoding) (textRange, bool) {
	a, b, exact := t.m.SrcRange(t.out.offset(r.Start, enc), t.out.offset(r.End, enc))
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

var addedName = regexp.MustCompile(`\b` + transpile.EditorPrefix + `(Type|Pkg)?\d+\b`)

// describe returns msg, a message for the user, with the source in the place of
// the variables that the translation adds.
func (t *translation) describe(msg string) string {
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
	// completion is set for the edits of a completion, which are at the cursor.
	completion bool
	// inexact is set when an edit changes something that the translation added.
	// Nobody can apply it.
	inexact bool
	mapped  bool // some position is mapped
}

// value maps the positions in v, decoded JSON about a document whose
// translation is tr, or nil if they stay as they are. It reports false if v is
// about something that is not in the document.
func (w *mapper) value(v any, tr *translation) (any, bool) {
	switch v := v.(type) {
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
		if w.toText {
			r, exact = tr.toText(r, w.enc)
		} else {
			r, exact = tr.toOut(r, w.enc)
		}
	}
	point := func(p position) map[string]any { return map[string]any{"line": p.Line, "character": p.Character} }
	return map[string]any{"start": point(r.Start), "end": point(r.End)}, exact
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
					changes[uri], _ = w.value(edits, w.find(uri))
				}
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
		switch {
		case w.names && !exact && len(old) > 0:
			return false // the translation will have the new name
		case !exact, !bytes.Equal(old, same), addedName.MatchString(text):
			w.inexact = true
		case len(old) == 0 && !w.completion && !tr.m.Inside(start):
			// What goes next to added code can be a statement, in a place where
			// goty has an expression.
			w.inexact = true
		}
	}
	return true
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
		r, exact := tr.toText(textRange{at, position{at.Line, at.Character + n[2]}}, w.enc)
		if exact && r.End.Character-r.Start.Character == n[2] {
			tokens = append(tokens, token{r.Start, [3]int{n[2], n[3], n[4]}})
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

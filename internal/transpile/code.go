package transpile

import (
	"bytes"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/srcmap"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
)

// A piece is a stretch of a translation: text of the source, or text the
// translation adds.
type piece struct {
	kind       pieceKind
	start, end int    // offsets in the source: the text, or what the added text stands for
	text       string // the added text
	goesOn     bool   // it goes on with the name that the piece before ends with
	label      string // the name of the label that it is, if nothing may use it: see withLabel
}

type pieceKind int

const (
	copied    pieceKind = iota
	again               // text of the source that another piece holds too
	elsewhere           // as again, but Insertions does not find it: see messageMethods
	generated           // text that is not in the source
	marked              // a Mark for the offset start
)

// code is Go code: pieces in order.
type code []piece

// gen returns the code for text, which stands for nothing in the source but
// belongs at the offset at.
func gen(text string, at int) code {
	return code{{kind: generated, start: at, end: at, text: text}}
}

// before returns the code of c that comes from what is before the offset at in the source.
func (c code) before(at int) code {
	for i, p := range c {
		if p.start >= at {
			return c[:i]
		}
		if p.end > at && p.kind != generated {
			p.end = at
			return append(slices.Clone(c[:i]), p)
		}
	}
	return c
}

// ending returns the code for text that goes on with the name that ends at the offset at.
func ending(text string, at int) code {
	return code{{kind: generated, start: at, end: at, text: text, goesOn: true}}
}

// mark returns the code for a Mark of the offset at.
func mark(at int) code { return code{{kind: marked, start: at, end: at}} }

// repeat returns the code to write c once more.
func (c code) repeat() code {
	r := make(code, len(c))
	for i, p := range c {
		if p.kind == copied {
			p.kind = again
		}
		r[i] = p
	}
	return r
}

// render returns the translation that pieces make, the whole file but for a
// byte order mark.
func (f *Source) render(pieces code, mode Mode) *Result {
	b := srcmap.NewBuilder(f.Src)
	before := make(map[int][]int) // the offsets of the marks before a piece
	if slices.ContainsFunc(pieces, func(p piece) bool { return p.kind == marked }) {
		var rest code
		for _, p := range pieces {
			if p.kind == marked {
				before[len(rest)] = append(before[len(rest)], p.start)
			} else {
				rest = append(rest, p)
			}
		}
		pieces = rest
	}
	var marks []Mark
	addMarks := func(piece int) {
		for _, off := range before[piece] {
			marks = append(marks, Mark{Src: off, Out: b.Len()})
		}
	}
	if mode != Build {
		for i, p := range pieces {
			addMarks(i)
			if f.needsSpace(pieces, i) {
				b.Generate(" ", p.start, p.start)
			}
			switch p.kind {
			case copied:
				b.Copy(p.start, p.end)
			case again:
				b.CopyAgain(p.start, p.end)
			case elsewhere:
				b.Generate(string(f.Src[p.start:p.end]), p.start, p.end)
			case generated:
				b.Generate(p.text, p.start, p.end)
			}
		}
		out, m := b.Result()
		return &Result{Go: out, Map: m, Marks: marks}
	}

	skip := f.skip()
	b.Generate(LineDirective(f.Name), 0, skip)
	var edits []srcmap.Edit // to the source
	for _, e := range absLineDirectives(f.Src[skip:], filepath.Dir(f.Name)) {
		e.Start += skip
		e.End += skip
		edits = append(edits, e)
	}
	if len(pieces) == 1 && pieces[0].kind == copied { // a Go file
		f.copyRange(b.Copy, b, edits, pieces[0].start, pieces[0].end)
		out, m := b.Result()
		return &Result{Go: out, Map: m}
	}
	p := &positioner{f: f, b: b, tokens: f.tokens(), now: f.position(skip), canBreak: true}
	p.write = func(start, end int, kind pieceKind) {
		write := b.Copy
		switch kind {
		case again:
			write = b.CopyAgain
		case elsewhere:
			write = func(start, end int) { b.Generate(string(f.Src[start:end]), start, end) }
		}
		f.copyRange(write, b, edits, start, end)
	}
	for i, c := range pieces {
		addMarks(i)
		if c.kind == generated && !c.isRef() && i > 0 && pieces[i-1].kind != generated && pieces[i-1].end == c.start {
			// The text goes on from the source before it, which is not where the source
			// has it if a name before it stands for something longer, as in a[tmp1][T.V(x)].
			p.sync(c.start)
		}
		if f.needsSpace(pieces, i) {
			p.add(" ", c.start)
		}
		switch {
		case c.kind != generated:
			p.copy(c.start, c.end, c.kind)
		case c.isRef():
			p.sync(c.start)
			p.generate(c)
		default:
			p.syncLine(pieces[i:])
			p.generate(c)
		}
	}
	out, m := b.Result()
	return &Result{Go: out, Map: m, Marks: marks}
}

// needsSpace reports whether there must be a space before the piece i for it not
// to go on with the name or keyword at the end of the one before, which is from
// another place in the source: in "if(f()?)", what takes the place of the call
// has no parentheses. The same goes for a number before a selector, as in "0?.x",
// which is an error, but not one of the syntax.
func (f *Source) needsSpace(pieces code, i int) bool {
	text := func(p piece) []byte {
		if p.kind == generated {
			return []byte(p.text)
		}
		return f.Src[p.start:p.end]
	}
	next := pieces[i]
	if next.goesOn {
		return false
	}
	for i--; i >= 0 && len(text(pieces[i])) == 0; i-- {
	}
	if i < 0 || pieces[i].kind == generated || next.kind != generated && pieces[i].end == next.start {
		return false
	}
	inName := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	before, _ := utf8.DecodeLastRune(text(pieces[i]))
	after, _ := utf8.DecodeRune(text(next))
	if after == '.' { // after a number, it would be a part of it
		last := text(pieces[i])
		word := last[bytes.LastIndexFunc(last, func(r rune) bool { return !inName(r) })+1:]
		first, _ := utf8.DecodeRune(word)
		return unicode.IsDigit(first)
	}
	return inName(before) && inName(after)
}

// copyRange copies a range of the source to b with write, after edits.
func (f *Source) copyRange(write func(start, end int), b *srcmap.Builder, edits []srcmap.Edit, start, end int) {
	for _, e := range edits {
		if start <= e.Start && e.End <= end {
			write(start, e.Start)
			b.Generate(e.New, e.Start, e.End)
			start = e.End
		}
	}
	write(start, end)
}

// isRef reports whether the piece is added text that takes the place of
// something in the source, and not text between other pieces.
func (p piece) isRef() bool { return p.kind == generated && p.end > p.start }

// A positioner writes a Build translation so that go finds in it the positions
// of the source.
//
// When a piece is not where the source has it, spaces, line breaks or a //line
// directive before it put that right. This is only possible where Go does not
// take a line break for the end of a statement. Elsewhere, for example after a
// variable that stands for an expression of several lines, positions are wrong
// until the next such place, a token or two later.
//
// A /*line*/ directive can be anywhere, but go's compiler does not cope with
// two of them in a line: cmd/compile/internal/ssa/cse.go compares the lines of
// two values in the file that it compiles as if they said that both are under
// the same directive, and the compiler crashes soon after, on rare occasions.
// It also loses the columns after the 255th byte of a line.
type positioner struct {
	f        *Source
	b        *srcmap.Builder
	write    func(start, end int, kind pieceKind) // copies source
	tokens   []sourceToken
	now      token.Position // the position that go will give to what comes next
	canBreak bool           // a line break here does not end a statement
}

// A sourceToken is a token of the source.
type sourceToken struct {
	start    int
	canBreak int // the end of the token, if there can be a line break there; otherwise 0
}

// tokens returns the tokens of the source, without comments.
func (f *Source) tokens() []sourceToken {
	var list []sourceToken
	file := token.NewFileSet().AddFile("", -1, len(f.Src))
	var s scanner.Scanner
	s.Init(file, f.Src, func(token.Position, string) {}, 0)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return list
		}
		t := sourceToken{start: file.Offset(pos)}
		switch {
		case tok == token.SEMICOLON && lit == "\n":
			if t.start >= len(f.Src) || f.Src[t.start] != '\n' {
				continue // the line break is in a comment
			}
			t.canBreak = t.start + 1
		case breaksLine(tok):
			t.canBreak = t.start + len(tok.String())
		}
		list = append(list, t)
	}
}

// breaksLine reports whether there can be a line break after tok in the middle
// of a statement.
func breaksLine(tok token.Token) bool {
	switch tok {
	case token.BREAK, token.CONTINUE, token.FALLTHROUGH, token.RETURN,
		token.INC, token.DEC, token.RPAREN, token.RBRACK, token.RBRACE:
		return false
	}
	return tok.IsKeyword() || tok.IsOperator()
}

// sync makes what comes next have the position of the source at offset off, if
// it can.
func (p *positioner) sync(off int) bool {
	at := p.f.position(off)
	if at.Filename == p.now.Filename && at.Line == p.now.Line {
		if at.Column == p.now.Column {
			return true
		}
		if p.now.Column > 0 && p.now.Column < at.Column {
			p.add(strings.Repeat(" ", at.Column-p.now.Column), off)
			return true
		}
	}
	if !p.canBreak {
		return false
	}
	const near = 5
	if at.Filename == p.now.Filename && p.now.Column > 0 && at.Column > 0 && p.now.Line < at.Line && at.Line <= p.now.Line+near {
		p.add(strings.Repeat("\n", at.Line-p.now.Line)+strings.Repeat(" ", at.Column-1), off)
		return true
	}
	p.jump(at, off)
	return true
}

// syncLine makes pieces[0], which is text between others, have the line of
// where it belongs, if it can. If it can also make the pieces after it have
// their position, it does.
func (p *positioner) syncLine(pieces code) {
	if !p.canBreak || pieces[0].text == "" {
		return
	}
	off := pieces[0].start
	at := p.f.position(off)
	sameLine := func(x, y token.Position) bool { return x.Filename == y.Filename && x.Line == y.Line }
	n, canBreak := 0, true // after the text up to the next piece of the source
	for _, c := range pieces {
		if c.kind != generated || c.isRef() {
			next := p.f.position(c.start)
			if !canBreak && (!sameLine(next, at) || p.now.Column+n > next.Column) {
				// This is the last chance to put it right.
				at, p.now.Line = next, 0
			}
			if at.Column > 0 && sameLine(next, at) {
				at.Column = max(1, next.Column-n)
			}
			break
		}
		n += len(c.text)
		canBreak = breakAfter(c.text, canBreak)
	}
	if !sameLine(at, p.now) {
		p.jump(at, off)
	}
}

// jump writes a directive that gives what comes next the position at.
func (p *positioner) jump(at token.Position, off int) {
	p.b.Generate("\n//line "+directivePosition(at)+"\n", off, off)
	p.now = at
}

// add writes white space.
func (p *positioner) add(space string, off int) {
	p.b.Generate(space, off, off)
	p.advance([]byte(space))
}

// advance moves the position after text.
func (p *positioner) advance(text []byte) {
	n := bytes.Count(text, []byte("\n"))
	p.now.Line += n
	if p.now.Column == 0 { // there are none under the last directive
		return
	}
	if n > 0 {
		p.now.Column = 1
		text = text[bytes.LastIndexByte(text, '\n')+1:]
	}
	p.now.Column += len(text)
}

// generate writes added text.
func (p *positioner) generate(c piece) {
	p.b.Generate(c.text, c.start, c.end)
	p.advance([]byte(c.text))
	p.canBreak = breakAfter(c.text, p.canBreak)
}

// breakAfter reports whether there can be a line break after text, code that
// the translation adds. before says if there can be one before it.
func breakAfter(text string, before bool) bool {
	code := strings.TrimRight(text, " \n")
	if code == "" {
		return before || text != strings.TrimRight(text, "\n")
	}
	if word := code[strings.LastIndexFunc(code, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) })+1:]; word != "" {
		return breaksLine(token.Lookup(word))
	}
	return strings.IndexByte(")]}\"`'", code[len(code)-1]) < 0 && !strings.HasSuffix(code, "++") && !strings.HasSuffix(code, "--")
}

// copy writes the source from start to end.
func (p *positioner) copy(start, end int, kind pieceKind) {
	next, _ := slices.BinarySearchFunc(p.tokens, start, func(t sourceToken, off int) int { return t.start - off })
	for start < end {
		inSync := p.sync(start)
		to := end
		for ; next < len(p.tokens) && p.tokens[next].start < to; next++ {
			t := p.tokens[next]
			p.canBreak = t.canBreak > 0 && t.canBreak <= end
			if p.canBreak && !inSync {
				to = t.canBreak
			}
		}
		p.write(start, to, kind)
		if inSync {
			p.now = p.f.position(to)
		} else {
			p.advance(p.f.Src[start:to])
		}
		start = to
	}
}

// position returns the position that the compiler gives to the byte at offset
// off of a .go file with this source: the line directives in it count.
func (f *Source) position(off int) token.Position {
	return f.File.PositionFor(f.File.Pos(off), true)
}

// directivePosition returns at as a line directive has it.
func directivePosition(at token.Position) string {
	s := at.Filename + ":" + strconv.Itoa(at.Line)
	if at.Column > 0 { // 0 after a directive without a column
		s += ":" + strconv.Itoa(at.Column)
	}
	return s
}

// skip returns the length of the byte order mark of the file, which a
// translation must not have after its header.
func (f *Source) skip() int {
	if bytes.HasPrefix(f.Src, bom) {
		return len(bom)
	}
	return 0
}

package scanner

import (
	"bytes"
	"go/token"
	"slices"
)

// This file has the tokens of goty that go/token does not have, but for the
// arrow: each one is a [token.ILLEGAL].

// Keywords has the keywords that goty adds to those of Go. Nothing can have one as its name
// in a file of goty, but they are names for the scanner in the source of a file whose name
// ends in .go.
var Keywords = []string{"assert", "enum", "errdefer", "in", "is", "match", "use"}

// IsKeyword reports whether name is one of the Keywords.
func IsKeyword(name string) bool {
	_, found := slices.BinarySearch(Keywords, name)
	return found
}

// scanQuestion returns the token that the "?" before the current character
// begins, "?", "??" or "??=". In several of them together, the ones that come first are
// those of the calls that they follow:
//
//	f()??.name // f()? ?.name
//	f()???x    // f()? ?? x
func (s *Scanner) scanQuestion() (lit string, insertSemi bool) {
	rest := s.src[s.offset:]
	n := 0
	for n < len(rest) && rest[n] == '?' {
		n++
	}
	rest = rest[n:]
	selects := len(rest) > 0 && rest[0] == '.' && (len(rest) == 1 || !isDecimal(rune(rest[1])))
	if n != 1 || selects {
		return "?", true
	}
	s.next()
	if s.ch == '=' {
		s.next()
		return "??=", false
	}
	return "??", false
}

// The other tokens are those of strings with values inside, such as
//
//	$"hello {name}, pi is {math.Pi:.2f}"
//
// The scanner goes through the text, and returns the tokens of each value as it
// does those of any expression. Each piece of text is a [token.ILLEGAL], whose
// literal string is all the source that is not a value: in this one, they are
//
//	$"hello {
//	}, pi is {
//	:.2f}"
//
// After an error, the last one can be empty, or only a quote.

// Between """, a literal has several lines. It is a [token.STRING], whose literal string is as it
// is in the source. With values inside, as in $"""...""", it is as the other strings.
const blockQuotes = `"""`

// atQuotes reports whether the next n characters, from the current one on, are quotes.
func (s *Scanner) atQuotes(n int) bool {
	return bytes.HasPrefix(s.src[s.offset:], []byte(blockQuotes[:n]))
}

// skip goes on to n characters after the current one, which are of one byte each.
func (s *Scanner) skip(n int) {
	for range n {
		s.next()
	}
}

// scanBlock goes through the rest of a literal that begins with """ at the offset start,
// after its first quote.
func (s *Scanner) scanBlock(start int) string {
	s.skip(2)
	s.goOnBlock(start)
	return string(s.src[start:s.offset])
}

// goOnBlock goes from some place of the literal between """ that begins at the offset start to
// its end.
func (s *Scanner) goOnBlock(start int) {
	for !s.closesBlock() && !s.breaksBlock(start, func(s *Scanner) { s.goOnBlock(start) }) {
		s.next()
	}
}

// closesBlock goes over the last quotes of a literal between """, if they are here. Of more
// than three, the first ones are the end of its text.
func (s *Scanner) closesBlock() bool {
	if !s.atQuotes(3) {
		return false
	}
	s.skip(3)
	for n := 0; n < 2 && s.ch == '"'; n++ {
		s.next()
	}
	return true
}

// breaksBlock reports whether the literal between """ that begins at the offset begin has no
// last quotes, which is an error, and what comes next is not its text. goOn goes to the end of
// the literal.
func (s *Scanner) breaksBlock(begin int, goOn func(*Scanner)) bool {
	if s.ch >= 0 && !s.leavesBlock(s.offset, begin, func(s *Scanner) { goOn(s); s.insertSemi = true }, func(s *Scanner) { s.insertSemi = true }) {
		return false
	}
	s.error(begin, `string literal between """ not terminated`)
	return true
}

// leavesBlock reports whether there is a line break at the offset off, and code after it, for
// the literal between """ that begins at the offset begin. If it has no last quotes, not all the
// rest of the file is in the literal, as somebody can be writing it: only the lines with more
// indentation than the one where it begins. If there are others after, those can be the ones of
// another literal: see guessBreak, which gets stay and leave.
func (s *Scanner) leavesBlock(off, begin int, stay, leave func(*Scanner)) bool {
	if s.src[off] != '\n' {
		return false
	}
	indent := func(line []byte) int { return len(line) - len(bytes.TrimLeft(line, " \t")) }
	first := s.src[bytes.LastIndexByte(s.src[:begin], '\n')+1:]
	next := s.src[off+1:]
	n := indent(next)
	if n == len(next) || next[n] == '\n' || next[n] == '\r' || n > indent(first) {
		return false
	}
	return off > s.lastQuotes || s.guessBreak(begin, stay, leave)
}

// A guess is what guessBreak knows of a place.
type guess struct {
	breaks bool // the literal ends there
	right  bool // the rest of the source has no errors then
}

// maxGuesses is how many there can be in a source with errors: each one looks at all the rest.
const maxGuesses = 16

// guessBreak reports whether there is an error at the offset at, where a literal between """
// can lack its last quotes, or the } of a value in it: the next ones are then those of another
// literal. Without it, the scanner takes for text the code that there is up to those, and for
// code the text after them. So there is one if the rest of the source has fewer errors with it.
// stay and leave change a copy of the scanner for it to go on without the error and with it.
// A source without errors has no guesses that change it.
func (s *Scanner) guessBreak(at int, stay, leave func(*Scanner)) bool {
	if s.noGuess {
		return false
	}
	g, ok := s.guesses[at]
	if !ok {
		if len(s.guesses) == maxGuesses {
			return false
		}
		errors := func(goOn func(*Scanner)) int {
			t := *s
			t.noGuess, t.err, t.ErrorCount = true, nil, 0
			t.file = token.NewFileSet().AddFile(s.file.Name(), -1, len(s.src)) // the lines in the other one stay as they are
			goOn(&t)
			for tok := token.ILLEGAL; tok != token.EOF; {
				_, tok, _ = t.Scan()
			}
			return t.ErrorCount
		}
		if n := errors(stay); n == 0 {
			g.right = true
		} else if m := errors(leave); m < n {
			g = guess{breaks: true, right: m == 0}
		}
		s.guesses[at] = g
	}
	s.noGuess = g.right
	return g.breaks
}

// A value is one in the braces of a string, while the scanner is in it. It does
// not change, because the parser copies the scanner to look ahead.
type value struct {
	open   int    // offset of the brace
	begin  int    // that of the string
	quotes string // those of the string: `"`, "`" or `"""`
	depth  int    // how many parentheses, brackets and braces are open in it
	braces int    // how many of them are braces
	level  int    // 1 for a value that is not in another
	around *value // the one where the string is, or nil
}

// lines reports whether the string can have several lines, and so can the value.
func (v *value) lines() bool { return v.quotes != `"` }

// ValueLevel returns how many values in strings the scanner is in, one in
// another.
func (s *Scanner) ValueLevel() int {
	if s.value == nil {
		return 0
	}
	return s.value.level
}

// OpensValue reports whether the last token that Scan returned is a piece of a
// string, and what comes after it is a value.
func (s *Scanner) OpensValue() bool { return s.opensValue }

// scanText goes through the text of a string with values inside from the current
// character on, up to the end of it or the brace that begins a value. start is
// the offset of the token, which can have more before, begin that of the string, and
// quotes are those of the string.
func (s *Scanner) scanText(start, begin int, quotes string) (lit string, insertSemi bool) {
	for {
		ch, offs := s.ch, s.offset
		switch {
		case quotes == blockQuotes:
			goOn := func(s *Scanner) { s.scanText(start, begin, quotes) }
			if s.closesBlock() || s.breaksBlock(begin, goOn) {
				return string(s.src[start:s.offset]), true
			}
		case ch < 0 || ch == '\n' && quotes == `"`:
			msg := "string literal not terminated"
			if quotes == "`" {
				msg = "raw " + msg
			}
			s.error(start, msg)
			return string(s.src[start:s.offset]), true
		case ch == rune(quotes[0]):
			s.next()
			return string(s.src[start:s.offset]), true
		}
		s.next()
		switch {
		case ch == '\\' && quotes == `"`:
			s.scanEscape('"')
		case ch == '{' && s.ch != '{':
			s.value = &value{open: offs, begin: begin, quotes: quotes, level: s.ValueLevel() + 1, around: s.value}
			s.opensValue = true
			return string(s.src[start:s.offset]), false
		case ch == '}' && s.ch != '}':
			s.error(offs, "a } in a string with values is written }}")
		case ch == '{' || ch == '}':
			s.next()
		}
	}
}

// endValue goes on with the string that the current value is in, after the brace
// that closes it or the colon before its format.
func (s *Scanner) endValue(start int, colon bool) (lit string, insertSemi bool) {
	v := s.value
	s.value = v.around
	braces := 0
	for colon {
		switch ch := s.ch; {
		case ch == '{':
			if braces++; braces == 1 {
				s.error(s.offset, "the format of a value in a string cannot have braces")
			}
			s.next()
		case ch == '}':
			colon = braces > 0
			braces--
			s.next()
		case ch < 0, ch == '\n', ch == '"', ch == '`':
			s.error(v.open, "this { in a string has no }")
			if v.quotes == blockQuotes { // the text goes on
				return s.scanText(start, v.begin, v.quotes)
			}
			if ch == rune(v.quotes[0]) {
				s.next()
			}
			return string(s.src[start:s.offset]), true
		default:
			s.next()
		}
	}
	return s.scanText(start, v.begin, v.quotes)
}

// inValue changes what the scanner knows of the value that it is in after the
// token tok.
func (s *Scanner) inValue(tok token.Token) {
	v := *s.value
	switch tok {
	case token.LPAREN, token.LBRACK:
		v.depth++
	case token.LBRACE:
		v.depth++
		v.braces++
	case token.RBRACE:
		v.depth--
		v.braces--
	case token.RPAREN, token.RBRACK:
		if v.depth == v.braces {
			return
		}
		v.depth--
	default:
		return
	}
	s.value = &v
}

// breaksValue reports whether the string that the current value is in ends in
// it, which is an error: the source ends, or its line if the string is between
// single quotes, or there are quotes that do not begin a string. Then lit
// is what there is for the rest of the string.
func (s *Scanner) breaksValue() (lit string, breaks bool) {
	switch start := s.offset; {
	case s.value.quotes == blockQuotes && s.breaksValueOfBlock():
		lit = string(bytes.TrimLeft(s.src[start:s.offset], " \t\r\n"))
	case s.value.lines():
		s.insertSemi = s.insertSemi && !s.endsValue()
		if s.skipWhitespace(); s.ch >= 0 {
			return "", false
		}
	default:
		for s.ch == ' ' || s.ch == '\t' || s.ch == '\r' {
			s.next()
		}
		if s.ch >= 0 && s.ch != '\n' && (s.ch != '"' || s.closesString()) {
			return "", false
		}
		if s.ch == '"' {
			s.next()
			lit = `"`
		}
	}
	s.error(s.value.open, "this { in a string has no }")
	s.value = s.value.around
	return lit, true
}

// breaksValueOfBlock is breaksValue for a string between """, and goes on to its end if it is
// here: after its last quotes, if they are next and cannot be the first ones of another
// literal, or before code. See leavesBlock.
func (s *Scanner) breaksValueOfBlock() bool {
	stay := func(*Scanner) {}
	leave := func(to int) func(*Scanner) {
		return func(s *Scanner) {
			s.skip(to - s.offset)
			s.closesBlock()
			s.value = s.value.around
			s.insertSemi = s.value == nil
		}
	}
	next := s.afterSpace()
	for off := s.offset; off < next; off++ {
		if s.leavesBlock(off, s.value.begin, stay, leave(off)) {
			s.skip(off - s.offset)
			return true
		}
	}
	if !bytes.HasPrefix(s.src[next:], []byte(blockQuotes)) {
		return false
	}
	// A message can come after a "?", in its line.
	operand := s.insertSemi && s.value.braces == 0 && (s.src[s.offset-1] != '?' || bytes.Contains(s.src[s.offset:next], []byte("\n")))
	if !operand && next < s.lastQuotes && !s.guessBreak(next, stay, leave(next)) {
		return false
	}
	s.skip(next - s.offset)
	return s.closesBlock()
}

// afterSpace returns the offset of the first character from the current one on that is not
// white space.
func (s *Scanner) afterSpace() int {
	return len(s.src) - len(bytes.TrimLeft(s.src[s.offset:], " \t\r\n"))
}

// endsValue reports whether there is only white space before the end of the value
// that the scanner is in, which has no semicolon before it. Other line breaks
// in a value have the semicolon that they would have in Go, which has them where
// the translation puts the value.
func (s *Scanner) endsValue() bool {
	if s.value.depth > 0 {
		return false
	}
	for i := s.offset; i < len(s.src); i++ {
		switch s.src[i] {
		case ' ', '\t', '\r', '\n':
		case '}', ':':
			return true
		default:
			return false
		}
	}
	return true
}

// closesString reports whether there is another quote on the line after the
// current one.
func (s *Scanner) closesString() bool {
	for i := s.rdOffset; i < len(s.src) && s.src[i] != '\n'; i++ {
		switch s.src[i] {
		case '"':
			return true
		case '\\':
			i++
		}
	}
	return false
}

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
	return s.ch == '"' && bytes.HasPrefix(s.src[s.offset:], []byte(blockQuotes[:n]))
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
	for !s.closesBlock() && !s.breaksBlock(start) {
		s.next()
	}
	return string(s.src[start:s.offset])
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

// breaksBlock reports whether the literal between """ that begins at the offset start has no
// last quotes, which is an error. Then it ends with its line, for the rest of the file to be code.
func (s *Scanner) breaksBlock(start int) bool {
	if s.lastQuotes == 0 {
		s.lastQuotes = 1 + bytes.LastIndex(s.src, []byte(blockQuotes))
	}
	if s.ch >= 0 && (s.ch != '\n' || s.offset < s.lastQuotes) {
		return false
	}
	s.error(start, `string literal between """ not terminated`)
	return true
}

// A value is one in the braces of a string, while the scanner is in it. It does
// not change, because the parser copies the scanner to look ahead.
type value struct {
	open   int    // offset of the brace
	quotes string // those of the string: `"`, "`" or `"""`
	depth  int    // how many parentheses, brackets and braces are open in it
	braces int    // how many of them are braces
	ended  bool   // there is a line break where only the end of the value could be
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
// the offset of the token, which can have more before, and quotes are those of the string.
func (s *Scanner) scanText(start int, quotes string) (lit string, insertSemi bool) {
	for {
		ch, offs := s.ch, s.offset
		switch {
		case quotes == blockQuotes:
			if s.closesBlock() || s.breaksBlock(start) {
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
			s.value = &value{open: offs, quotes: quotes, level: s.ValueLevel() + 1, around: s.value}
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
			if v.quotes == blockQuotes {
				s.closesBlock()
			} else if ch == rune(v.quotes[0]) {
				s.next()
			}
			return string(s.src[start:s.offset]), true
		default:
			s.next()
		}
	}
	return s.scanText(start, v.quotes)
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
	case token.SEMICOLON:
		if v.braces > 0 || v.ended {
			return
		}
		v.ended = true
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
	if s.value.lines() {
		s.insertSemi = s.insertSemi && !s.endsValue()
		s.skipWhitespace()
		if s.value.quotes == blockQuotes && s.atQuotes(3) && (s.insertSemi || s.value.ended) {
			// They cannot be the first ones of another literal here.
			start := s.offset
			s.closesBlock()
			lit = string(s.src[start:s.offset])
		} else if s.ch >= 0 {
			return "", false
		}
	} else {
		for s.ch == ' ' || s.ch == '\t' || s.ch == '\r' {
			s.next()
		}
		if s.ch >= 0 && s.ch != '\n' && (s.ch != '"' || s.closesString()) {
			return "", false
		}
	}
	s.error(s.value.open, "this { in a string has no }")
	if s.ch == '"' && lit == "" {
		s.next()
		lit = `"`
	}
	s.value = s.value.around
	return lit, true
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

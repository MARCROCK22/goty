package scanner

import (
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

// A value is one in the braces of a string, while the scanner is in it. It does
// not change, because the parser copies the scanner to look ahead.
type value struct {
	open   int    // offset of the brace
	raw    bool   // the string is between back quotes
	depth  int    // how many parentheses, brackets and braces are open in it
	braces int    // how many of them are braces
	level  int    // 1 for a value that is not in another
	around *value // the one where the string is, or nil
}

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
// the offset of the token, which can have more before.
func (s *Scanner) scanText(start int, raw bool) (lit string, insertSemi bool) {
	quote := '"'
	if raw {
		quote = '`'
	}
	for {
		ch, offs := s.ch, s.offset
		if ch < 0 || ch == '\n' && !raw {
			msg := "string literal not terminated"
			if raw {
				msg = "raw " + msg
			}
			s.error(start, msg)
			break
		}
		s.next()
		if ch == quote {
			break
		}
		switch {
		case ch == '\\' && !raw:
			s.scanEscape(quote)
		case ch == '{' && s.ch != '{':
			s.value = &value{open: offs, raw: raw, level: s.ValueLevel() + 1, around: s.value}
			s.opensValue = true
			return string(s.src[start:s.offset]), false
		case ch == '}' && s.ch != '}':
			s.error(offs, "a } in a string with values is written }}")
		case ch == '{' || ch == '}':
			s.next()
		}
	}
	return string(s.src[start:s.offset]), true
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
			if ch == '"' && !v.raw || ch == '`' && v.raw {
				s.next()
			}
			return string(s.src[start:s.offset]), true
		default:
			s.next()
		}
	}
	return s.scanText(start, v.raw)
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
// it, which is an error: the source ends, or its line if the string is not
// between back quotes, or there is a quote that does not begin a string. Then lit
// is what there is for the rest of the string.
func (s *Scanner) breaksValue() (lit string, breaks bool) {
	if s.value.raw {
		s.insertSemi = s.insertSemi && !s.endsValue()
		if s.skipWhitespace(); s.ch >= 0 {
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
	if s.ch == '"' {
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

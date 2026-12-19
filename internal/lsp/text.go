package lsp

import (
	"bytes"
	"fmt"
	"unicode/utf8"
)

// An encoding is the unit in which LSP positions count characters within a
// line: UTF-16 code units unless client and server agree otherwise.
type encoding int

const (
	utf16Enc encoding = iota
	utf8Enc
	utf32Enc
)

func parseEncoding(s string) encoding {
	switch s {
	case "utf-8":
		return utf8Enc
	case "utf-32":
		return utf32Enc
	default:
		return utf16Enc
	}
}

// A position is an LSP position: a zero-based line and a character offset
// within it.
type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type textRange struct {
	Start position `json:"start"`
	End   position `json:"end"`
}

// offset returns the byte offset of pos in text. A character past the end of
// a line counts as the end of the line, and a line past the end of the text
// as the end of the text.
func offset(text []byte, pos position, enc encoding) int {
	start := 0
	for line := 0; line < pos.Line; line++ {
		i := bytes.IndexByte(text[start:], '\n')
		if i < 0 {
			return len(text)
		}
		start += i + 1
	}
	end := len(text)
	if i := bytes.IndexByte(text[start:], '\n'); i >= 0 {
		end = start + i
	}
	off, units := start, 0
	for off < end && units < pos.Character {
		r, size := utf8.DecodeRune(text[off:end])
		units += runeUnits(r, size, enc)
		if units > pos.Character {
			// The position falls inside a character (between the two
			// halves of a surrogate pair); stop before it.
			break
		}
		off += size
	}
	return off
}

// positionOf returns the position of the byte offset off in text. An offset
// inside a character is the position of the character.
func positionOf(text []byte, off int, enc encoding) position {
	off = min(max(off, 0), len(text))
	for off > 0 && off < len(text) && !utf8.RuneStart(text[off]) {
		off--
	}
	line := bytes.Count(text[:off], []byte("\n"))
	units := 0
	for i := bytes.LastIndexByte(text[:off], '\n') + 1; i < off; {
		r, size := utf8.DecodeRune(text[i:off])
		units += runeUnits(r, size, enc)
		i += size
	}
	return position{Line: line, Character: units}
}

// runeUnits returns how many units of enc the character r, size bytes long
// in UTF-8, takes. An invalid byte counts as one unit, as U+FFFD would.
func runeUnits(r rune, size int, enc encoding) int {
	switch enc {
	case utf8Enc:
		return size
	case utf32Enc:
		return 1
	default:
		if r >= 0x10000 {
			return 2
		}
		return 1
	}
}

// A contentChange is an element of didChange's contentChanges: a range and
// its replacement, or, without a range, the whole new text.
type contentChange struct {
	Range *textRange `json:"range,omitempty"`
	Text  string     `json:"text"`
}

// applyChanges applies didChange content changes to text, in order.
func applyChanges(text []byte, changes []contentChange, enc encoding) ([]byte, error) {
	for _, c := range changes {
		if c.Range == nil {
			text = []byte(c.Text)
			continue
		}
		start := offset(text, c.Range.Start, enc)
		end := offset(text, c.Range.End, enc)
		if end < start {
			return nil, fmt.Errorf("change range %v ends before it starts", *c.Range)
		}
		next := make([]byte, 0, len(text)-(end-start)+len(c.Text))
		next = append(next, text[:start]...)
		next = append(next, c.Text...)
		text = append(next, text[end:]...)
	}
	return text, nil
}

// contentDiff returns the content change that diffSpan finds between old and new.
func contentDiff(old, new []byte, enc encoding) contentChange {
	e := diffSpan(old, new)
	r := textRange{Start: positionOf(old, e.start, enc), End: positionOf(old, e.end, enc)}
	return contentChange{Range: &r, Text: e.text}
}

// diffSpan returns one edit that turns old into new: the span between their common
// prefix and suffix, widened to whole characters.
func diffSpan(old, new []byte) offsetEdit {
	midRune := func(b []byte, i int) bool { return i < len(b) && !utf8.RuneStart(b[i]) }
	prefix := 0
	for prefix < len(old) && prefix < len(new) && old[prefix] == new[prefix] {
		prefix++
	}
	for prefix > 0 && (midRune(old, prefix) || midRune(new, prefix)) {
		prefix--
	}
	suffix := 0
	for suffix < len(old)-prefix && suffix < len(new)-prefix && old[len(old)-1-suffix] == new[len(new)-1-suffix] {
		suffix++
	}
	for suffix > 0 && (midRune(old, len(old)-suffix) || midRune(new, len(new)-suffix)) {
		suffix--
	}
	return offsetEdit{prefix, len(old) - suffix, string(new[prefix : len(new)-suffix])}
}

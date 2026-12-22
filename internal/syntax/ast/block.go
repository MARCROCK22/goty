package ast

import (
	"sort"
	"strings"
)

// A Block is what is between the quotes of a literal of several lines,
//
//	"""
//		select id
//		from orders
//		"""
//
// maybe with values inside, as in $"""...""". Its text begins in the line after the first
// quotes, and does not have the indentation that all its lines have.
type Block struct {
	Source string      // the literal as it is in the source, with its quotes
	Close  int         // where the last quotes begin, or the length of Source if there are none
	Indent string      // the indentation that is not in the text
	Lines  []BlockLine // those of the text, and that of the last quotes; at least one
}

// A BlockLine is a line of a [Block], with its offsets in the source of the block. If a line
// break is in a value, what comes after it is a part of the line where the value begins.
type BlockLine struct {
	Start int // where it begins
	Text  int // where what the text has of it begins, after its indentation
}

// A BlockError is what is wrong at an offset of the source of a [Block].
type BlockError struct {
	Offset int
	Msg    string
}

const blockQuotes = `"""`

// NewBlock returns the block of source, a literal that begins with """ or $""", and what is
// wrong in it. There is a value between the two offsets of each element of values.
func NewBlock(source string, values [][2]int) (b *Block, errs []BlockError) {
	open := strings.Index(source, blockQuotes) + len(blockQuotes)
	b = &Block{Source: source, Close: len(source)}
	if strings.HasSuffix(source[open:], blockQuotes) {
		b.Close -= len(blockQuotes)
	}

	for off := open; off < b.Close; off++ {
		if len(values) > 0 && off >= values[0][0] {
			off = max(off, values[0][1])
			values = values[1:]
			off--
		} else if source[off] == '\n' {
			b.Lines = append(b.Lines, BlockLine{Start: off + 1})
		}
	}
	end := func(i int) int { // of a line, before its line break
		if i+1 < len(b.Lines) {
			return b.Lines[i+1].Start - 1
		}
		return b.Close
	}

	var indented []int // the lines whose indentation counts
	for i := range b.Lines {
		line, end := &b.Lines[i], end(i)
		text := strings.TrimLeft(source[line.Start:end], " \t")
		if line.Text = end - len(text); strings.Trim(text, "\r") != "" {
			indented = append(indented, i)
		} else if line.Text = end; i == len(b.Lines)-1 && b.Close < len(source) {
			indented = append(indented, i)
		}
	}
	// All of them have the indentation of the one that has the least, or there is an error. What
	// is after it is text.
	indents := make([]string, len(indented))
	least := len(source)
	for n, i := range indented {
		start := b.Lines[i].Start
		indents[n] = source[start : len(source)-len(strings.TrimLeft(source[start:], " \t"))]
		least = min(least, len(indents[n]))
	}
	for n, indent := range indents {
		indent = indent[:least]
		if n == 0 {
			b.Indent = indent
			continue
		}
		same := 0
		for same < len(b.Indent) && indent[same] == b.Indent[same] {
			same++
		}
		if same < len(b.Indent) {
			has, had := "a space", "a tab"
			if indent[same] == '\t' {
				has, had = had, has
			}
			errs = append(errs, BlockError{b.Lines[indented[n]].Start + same, "the indentation of this line has " + has + " where that of the lines before it has " + had})
			b.Indent = b.Indent[:same]
		}
	}
	for _, i := range indented {
		if line := &b.Lines[i]; i < len(b.Lines)-1 || line.Text < b.Close {
			line.Text = line.Start + len(b.Indent)
		}
	}

	first := b.Close // where the line of the first quotes ends
	if len(b.Lines) > 0 {
		first = b.Lines[0].Start - 1
	}
	if text := strings.TrimLeft(source[open:first], " \t\r"); text != "" || len(b.Lines) == 0 {
		errs = append([]BlockError{{first - len(text), `the text of a """ begins on the line after it`}}, errs...)
		b.Lines = append([]BlockLine{{open, first - len(text)}}, b.Lines...)
	}
	return b, errs
}

// Skip returns where the text goes on at the offset off of the source: there, or after the
// indentation that is not in it.
func (b *Block) Skip(off int) int {
	i := sort.Search(len(b.Lines), func(i int) bool { return b.Lines[i].Start > off })
	if i == 0 {
		return b.Lines[0].Text
	}
	return max(off, b.Lines[i-1].Text)
}

// Text returns the text of a block without values.
func (b *Block) Text() string {
	var text strings.Builder
	for i, line := range b.Lines {
		end := b.Close
		if i+1 < len(b.Lines) {
			end = b.Lines[i+1].Start
		}
		text.WriteString(b.Source[line.Text:end])
	}
	return strings.ReplaceAll(text.String(), "\r", "")
}

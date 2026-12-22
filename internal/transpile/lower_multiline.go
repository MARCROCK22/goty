package transpile

import (
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// Literals of several lines. Go has the text of
//
//	const query = """
//		select id
//		from `orders`
//		"""
//
// between back quotes, where all of it counts:
//
//	const query = `select id
//	from ` + "`orders`" + `
//	`
//
// and in a Build translation in one line, as everything after it has its place in the source.

// inspectBlock records e, the last one of stack, if it is a literal between """.
func (l *lowerer) inspectBlock(stack []ast.Node, e *ast.BasicLit) {
	if e.Block == nil {
		return
	}
	l.literals = append(l.literals, e)
	if len(stack) < 2 {
		return
	}
	switch around := stack[len(stack)-2].(type) {
	case *ast.IndexExpr:
		l.isOperand[e] = around.X == e
	case *ast.SliceExpr:
		l.isOperand[e] = around.X == e
	}
}

// blockLiteral returns the code for e, a literal between """.
func (l *lowerer) blockLiteral(e *ast.BasicLit) code {
	var c code
	if l.mode == Editor {
		c = l.blockText(e.Pos(), e.Block, 0, len(e.Block.Source), nil)
	} else {
		c = code{{kind: generated, start: l.offset(e.Pos()), end: l.offset(e.End()), text: l.literalOf(e.Block.Text())}}
	}
	if l.isOperand[e] { // the text can be in several literals
		c = slices.Concat(gen("(", l.offset(e.Pos())), c, gen(")", l.offset(e.End())))
	}
	return c
}

// blockFormat is stringLiteral for a string between """, with tail at the end of its text.
func (l *lowerer) blockFormat(e *ast.StringExpr, texts []string, isFormat bool, tail string) code {
	if l.mode != Editor {
		return code{{kind: generated, start: l.offset(e.Dollar + 1), end: l.offset(e.End()), text: l.literalOf(textWith(e, texts, isFormat) + tail)}}
	}
	percent := "%"
	if isFormat {
		percent = "%%"
	}
	change := strings.NewReplacer("{{", "{", "}}", "}", "%", percent)
	var c code
	from := 0
	for i, v := range e.Values {
		c = append(c, l.blockText(e.Dollar, e.Block, from, int(v.Lbrace-e.Dollar), change)...)
		if from = int(v.Rbrace + 1 - e.Dollar); !v.Rbrace.IsValid() {
			from = len(e.Text)
		}
		c = append(c, piece{kind: generated, start: l.offset(v.Lbrace), end: l.offset(e.Dollar) + from, text: texts[i]})
	}
	if from < len(e.Text) {
		return append(c, l.blockText(e.Dollar, e.Block, from, len(e.Text), change)...)
	}
	return append(c, gen("`", l.offset(e.End()))...)
}

// textWith returns the text of e with that of texts in the place of each value. isFormat tells
// whether it is a format, where a "%" is written twice.
func textWith(e *ast.StringExpr, texts []string, isFormat bool) string {
	var b strings.Builder
	for i := range len(e.Values) + 1 {
		text := e.TextBefore(i)
		if isFormat {
			text = strings.ReplaceAll(text, "%", "%%")
		}
		b.WriteString(text)
		if i < len(e.Values) {
			b.WriteString(texts[i])
		}
	}
	return b.String()
}

// literalOf returns the code of a string with text: a literal, or a sum of them.
func (l *lowerer) literalOf(text string) string {
	if l.mode != Plain {
		return strconv.Quote(text)
	} else if !strings.Contains(text, "\n") {
		if strings.ContainsAny(text, `"\`) && strconv.CanBackquote(text) {
			return "`" + text + "`"
		}
		return strconv.Quote(text)
	}
	var b strings.Builder
	raw := false // the last literal goes on
	write := func(text string) {
		if text == "" {
			return
		}
		if !raw {
			if b.Len() > 0 {
				b.WriteString(" + ")
			}
			b.WriteByte('`')
			raw = true
		}
		b.WriteString(text)
	}
	for line := range strings.Lines(text) {
		line, end := strings.TrimSuffix(line, "\n"), line[len(strings.TrimSuffix(line, "\n")):]
		if !strconv.CanBackquote(strings.ReplaceAll(line, "`", "")) {
			return strconv.Quote(text)
		}
		if first, last := strings.IndexByte(line, '`'), strings.LastIndexByte(line, '`'); first >= 0 {
			write(line[:first])
			if raw {
				b.WriteByte('`')
				raw = false
			}
			if b.Len() > 0 {
				b.WriteString(" + ")
			}
			b.WriteString(strconv.Quote(line[first : last+1]))
			line = line[last+1:]
		}
		write(line + end)
	}
	if raw {
		b.WriteByte('`')
	}
	return b.String()
}

// blockText returns the code for what is from from to to in the source of the block b, which is
// at pos, with its quotes if they are there, as part of a literal between back quotes of an
// Editor translation. change has what the text needs in it, or is nil.
func (l *lowerer) blockText(pos token.Pos, b *ast.Block, from, to int, change *strings.Replacer) code {
	var c code
	at := l.offset(pos)
	begin := from
	// replace puts new in the place of what is from i to end.
	replace := func(i, end int, new string) {
		if begin < i {
			c = append(c, l.source(pos+token.Pos(begin), pos+token.Pos(i))...)
		}
		c = append(c, piece{kind: generated, start: at + i, end: at + end, text: new})
		begin = end
	}
	if from == 0 {
		begin = min(b.Skip(0), to)
		replace(0, begin, "`")
	}
	for i := begin; i < min(to, b.Close); {
		if skip := min(b.Skip(i), to); skip > i {
			replace(i, skip, "")
			i = skip
			continue
		}
		n := 1
		if ch := b.Source[i]; ch == '`' {
			replace(i, i+1, "` + \"`\" + `")
		} else if change != nil {
			if (ch == '{' || ch == '}') && i+1 < to && b.Source[i+1] == ch {
				n = 2
			}
			if new := change.Replace(b.Source[i : i+n]); new != b.Source[i:i+n] {
				replace(i, i+n, new)
			}
		}
		i += n
	}
	if to == len(b.Source) {
		replace(max(begin, b.Close), to, "`")
	} else if begin < to {
		c = append(c, l.source(pos+token.Pos(begin), pos+token.Pos(to))...)
	}
	return c
}

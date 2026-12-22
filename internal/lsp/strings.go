package lsp

import (
	"bytes"
	"go/token"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Strings with values inside, such as $"hello {name}". For gopls each one is a
// call of fmt.Sprintf: it knows what the values are, but the call and its format
// are not for the user.

// A stringText is a stretch of the text of a string, up to the brace of a value or
// the end: the offsets in the source.
type stringText struct {
	start, end int
	of         *ast.StringExpr
}

// stringTexts returns the text of the strings with values inside in the source
// of t, in order.
func (t *translation) stringTexts() []stringText {
	if t.file == nil {
		return nil
	}
	var list []stringText
	ast.Inspect(t.file.AST, func(n ast.Node) bool {
		if e, ok := n.(*ast.StringExpr); ok {
			add := func(from, to token.Pos) {
				if from < to {
					list = append(list, stringText{t.file.File.Offset(from), t.file.File.Offset(to), e})
				}
			}
			from := e.Pos()
			for _, v := range e.Values {
				add(from, v.Lbrace)
				if from = v.Rbrace + 1; !v.Rbrace.IsValid() {
					from = e.End()
				}
			}
			add(from, e.End())
		}
		return true
	})
	sort.Slice(list, func(i, j int) bool { return list[i].start < list[j].start })
	return list
}

// textAt returns the index in list of the text that has off, or -1.
func textAt(list []stringText, off int) int {
	i := sort.Search(len(list), func(i int) bool { return list[i].end > off })
	if i < len(list) && list[i].start <= off {
		return i
	}
	return -1
}

// addedSprintf matches the beginning of the call that makes a string with values.
var addedSprintf = regexp.MustCompile(`\b` + transpile.EditorPrefix + `Pkg\d+\.Sprintf\(`)

// isSprintfAdvice reports whether msg, a diagnostic of gopls for the range r of its
// text, is advice against the call that makes a string with values, as in
// fmt.Println($"a {b}"), where it wants a fmt.Printf. What is wrong in a format is
// not advice.
func (t *translation) isSprintfAdvice(msg string, r textRange, enc encoding) bool {
	return strings.Contains(msg, "fmt.Sprintf") && !strings.Contains(msg, "fmt.Sprintf format ") &&
		addedSprintf.Match(t.out.text[t.out.offset(r.Start, enc):t.out.offset(r.End, enc)])
}

// isSprintfAction reports whether a code action of gopls at pos, in the editor's
// text, is for the call that makes a string with values, or for its format; or
// breaks the lines of a string that can only have one.
func (t *translation) isSprintfAction(title, kind string, pos position, enc encoding) bool {
	off, ok := shift(t.text.offset(pos, enc), t.head, t.tail, len(t.text.text), len(t.src))
	if !ok || t.file == nil {
		return false
	}
	at := t.file.File.Pos(off)
	var of *ast.StringExpr // the innermost one
	inCall := false        // in a call in one of its values
	ast.Inspect(t.file.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.StringExpr:
			if n.Pos() <= at && at <= n.End() {
				of, inCall = n, false
			}
		case *ast.CallExpr:
			if n.Lparen < at && at <= n.Rparen {
				inCall = true
			}
		}
		return true
	})
	if of == nil {
		return false
	}
	switch kind {
	case "refactor.inline.call":
		return !inCall && strings.HasSuffix(title, " Sprintf")
	case "refactor.rewrite.changeQuote":
		return len(of.Values) > 0 && textAt(t.stringTexts(), off) >= 0
	case "refactor.rewrite.splitLines", "refactor.rewrite.joinLines":
		return t.inOneLine(off) || !inCall && strings.Contains(title, " arguments ")
	}
	return false
}

// inOneLine reports whether the offset off of the source is in a string that
// cannot have line breaks, and neither can its values.
func (t *translation) inOneLine(off int) (in bool) {
	if t.file == nil {
		return false
	}
	at := t.file.File.Pos(off)
	ast.Inspect(t.file.AST, func(n ast.Node) bool {
		if e, ok := n.(*ast.StringExpr); ok && e.Pos() < at && at < e.End() && !e.IsRaw() {
			in = true
		}
		return !in
	})
	return in
}

// inString reports whether pos, in the editor's text, is in the text of a string
// with values inside; or in one of the values, but not in a call there: then
// for gopls it is in the call that makes the string.
func (t *translation) inString(pos position, enc encoding) (inText, inValue bool) {
	off, ok := shift(t.text.offset(pos, enc), t.head, t.tail, len(t.text.text), len(t.src))
	if !ok || t.file == nil {
		return false, false
	}
	if textAt(t.stringTexts(), off) >= 0 {
		return true, false
	}
	at := t.file.File.Pos(off)
	ast.Inspect(t.file.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.StringExpr:
			if n.Pos() < at && at < n.End() {
				inValue = true
			}
		case *ast.CallExpr:
			if n.Lparen < at && at <= n.Rparen {
				inValue = false
			}
		}
		return true
	})
	return false, inValue
}

// missingValue returns where the translation has the value to write at the offset
// off of the source, if it is between the braces of a string that have nothing, after
// the name of an argument, at the end of a call that uses default values, where an
// attribute can have another interface, after "is", or after the name of a variable in a
// pattern for a text.
func (t *translation) missingValue(off int) (out int, ok bool) {
	if t.file == nil || off == 0 || off >= len(t.src) || !strings.ContainsRune("{:, ", rune(t.src[off-1])) && !strings.ContainsRune("),", rune(t.src[off])) {
		return 0, false
	}
	at := t.file.File.Pos(off)
	ast.Inspect(t.file.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.StringExpr:
			ok = ok || slices.ContainsFunc(n.Values, func(v *ast.StringValue) bool { return v.X.Pos() == at && v.X.End() == at })
			for _, v := range n.Values {
				if end, missing := transpile.MissingType(v); n.Pattern && missing && v.X.End() < at && at <= end {
					ok, off = true, t.file.File.Offset(end)
				}
			}
		case *ast.CallExpr:
			ok = ok || n.Rparen == at || n.Names != nil && slices.ContainsFunc(n.Args, func(arg ast.Expr) bool { return arg.Pos() == at && arg.End() == at })
		case *ast.Attributes:
			ok = ok || slices.ContainsFunc(n.List, func(a *ast.Attribute) bool { return a.Colon+1 == at || slices.Contains(a.Commas, at-1) })
		case *ast.IsExpr:
			if p, isBad := n.Pattern.(*ast.BadExpr); isBad && p.Pos() == p.End() && n.Is+token.Pos(len("is")) < at && at <= p.Pos() {
				ok, off = true, t.file.File.Offset(p.Pos()) // there can be more blanks before what comes next
			}
		}
		return !ok
	})
	i := slices.IndexFunc(t.marks, func(m transpile.Mark) bool { return m.Src == off })
	if !ok || i < 0 {
		return 0, false
	}
	return t.marks[i].Out, true
}

// isStringValue reports whether r, a range of gopls's text, is a value in a string,
// and not only a name.
func (t *translation) isStringValue(r textRange, enc encoding) (is bool) {
	start, end, exact := t.m.SrcRange(t.out.offset(r.Start, enc), t.out.offset(r.End, enc))
	if t.file == nil || !exact {
		return false
	}
	ast.Inspect(t.file.AST, func(n ast.Node) bool {
		if e, ok := n.(*ast.StringExpr); ok {
			for _, v := range e.Values {
				if _, isName := v.X.(*ast.Ident); !isName && t.file.File.Offset(v.X.Pos()) == start && t.file.File.Offset(v.X.End()) == end {
					is = true
				}
			}
		}
		return !is
	})
	return is
}

// isFormatArgument reports whether pos, a position of gopls's text, is the
// beginning of an argument of the call that makes a string. There gopls shows the
// names of the parameters of fmt.Sprintf.
func (t *translation) isFormatArgument(pos position, enc encoding) (is bool) {
	off, exact := t.m.ToSrc(t.out.offset(pos, enc))
	if t.file == nil || !exact {
		return false
	}
	at := t.file.File.Pos(off)
	ast.Inspect(t.file.AST, func(n ast.Node) bool {
		if e, ok := n.(*ast.StringExpr); ok {
			is = is || at == e.Dollar+1 || slices.ContainsFunc(e.Values, func(v *ast.StringValue) bool { return v.X.Pos() == at })
		}
		return !is
	})
	return is
}

// textOfToken returns the index in texts of the one where the translation has the
// token at pos in the format, or -1.
func (t *translation) textOfToken(texts []stringText, pos position, enc encoding) int {
	if len(texts) == 0 {
		return -1
	}
	off := t.out.offset(pos, enc)
	segs := t.m.Segments()
	i := sort.Search(len(segs), func(i int) bool { return segs[i].Out+segs[i].OutLen > off })
	if i == len(segs) || segs[i].SrcLen == 0 {
		return -1
	}
	if s := segs[i]; s.Copied {
		return textAt(texts, s.Src+off-s.Out)
	}
	return textAt(texts, segs[i].Src)
}

// linesOf returns the ranges of the editor's text with the parts of text in each
// line.
func (t *translation) linesOf(text stringText, enc encoding) []textRange {
	var list []textRange
	for off := text.start; off < text.end; {
		line := t.src[off:text.end]
		if i := bytes.IndexByte(line, '\n'); i >= 0 {
			line = line[:i+1]
		}
		start, ok1 := shift(off, t.head, t.tail, len(t.src), len(t.text.text))
		end, ok2 := shift(off+len(bytes.TrimRight(line, "\r\n")), t.head, t.tail, len(t.src), len(t.text.text))
		if ok1 && ok2 && start < end {
			list = append(list, t.rangeOf(start, end, enc))
		}
		off += len(line)
	}
	return list
}

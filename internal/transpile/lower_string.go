package transpile

import (
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// Strings with values inside. Each one is a call of fmt.Sprintf:
//
//	$"hello {name}, pi is {math.Pi:.2f}"
//
//	fmt.Sprintf("hello %v, pi is %.2f", name, math.Pi)
//
// It is so even if the string has no values: a constant in its place would mean
// something else to Go, which for example looks for wrong indexes in it.

// stringExpr returns the code for e. The first piece is the beginning of the
// call, up to its parenthesis, and the last one is the other parenthesis. What is
// between them is as in stringArgs.
func (l *lowerer) stringExpr(e *ast.StringExpr) code {
	if e.Pattern && len(e.Values) == 0 {
		return l.stringLiteral(e, nil, false) // a constant
	}
	if l.mode != Editor && wraps(e) && !l.messages.strings[e] {
		// Out of a message, the type checker only lets it be in a call of errors.New or fmt.Errorf,
		// which is one of fmt.Errorf with the format: see formatCall.
		l.problem(&lowerError{e.Pos(), "goty cannot translate this string with the format w here: write the call of errors.New where it is apart"})
	}
	if l.mode != Editor && isQuery(e) { // the code for its call has it
		l.fail(e)
	}
	args := l.stringArgs(e)
	return slices.Concat(gen(l.stdPackage("fmt", e.Pos())+".Sprintf(", l.offset(e.Pos())), args, gen(")", l.offset(e.End())))
}

// stringArgs returns the code for the format of e and its values. In any translation
// but an Editor one, the first piece is the format.
func (l *lowerer) stringArgs(e *ast.StringExpr) code {
	list := make([]ast.Expr, len(e.Values))
	for i, v := range e.Values {
		list[i] = v.X
	}
	values := l.values(list)

	return append(l.stringFormat(e), l.stringValues(e, values)...)
}

// stringValues returns the code for the values of e, each one after a comma. values
// has the code of each one.
func (l *lowerer) stringValues(e *ast.StringExpr, values []code) code {
	var c code
	for i, v := range e.Values {
		c = append(c, gen(", ", l.offset(v.Lbrace))...)
		c = append(c, l.source(v.Lbrace+1, v.X.Pos())...)
		if v.X.Pos() < v.X.End() {
			c = append(c, values[i]...)
			continue
		}
		// It is missing, in an Editor translation. Somebody can be about to write it.
		c = append(c, mark(l.offset(v.X.Pos()))...)
		if i < len(e.Values)-1 {
			c = append(c, gen(" nil", l.offset(v.X.Pos()))...)
		}
	}
	return c
}

// stdPackage returns the name of a package of the standard library, such as fmt, for the code
// that the translation adds at pos.
func (l *lowerer) stdPackage(path string, pos token.Pos) string {
	if l.mode != Editor {
		return l.importName(path, path[strings.LastIndex(path, "/")+1:], pos)
	}
	// With the name that the file has for the package, if any, an import that the
	// file does not use would not be an error.
	if l.stdNames[path] == "" {
		l.stdNames[path] = l.unusedName(l.prefix() + "Pkg")
		l.imports = append(l.imports, addedImport{l.stdNames[path], path})
	}
	return l.stdNames[path]
}

// stringFormat returns the code for the format of e, a literal with a verb in
// the place of each value.
func (l *lowerer) stringFormat(e *ast.StringExpr) code {
	return l.stringLiteral(e, l.stringVerbs(e), true)
}

// stringVerbs returns the verb of each value of e.
func (l *lowerer) stringVerbs(e *ast.StringExpr) []string {
	verbs := make([]string, len(e.Values))
	for i, v := range e.Values {
		verb, ok := v.Verb()
		if !ok { // in an Editor translation
			verb = "%v"
		} else if (l.mode == Editor || l.messages.strings[e]) && strings.HasSuffix(verb, "w") {
			// The call of errors.New stays, and the string is for fmt.Sprintf, as that of a message.
			verb = verb[:len(verb)-1] + "v"
		}
		verbs[i] = verb
	}
	return verbs
}

// stringLiteral returns the code for e, as a literal with the text of texts in the place of each
// value. isFormat tells whether it is a format, where a "%" is written twice.
func (l *lowerer) stringLiteral(e *ast.StringExpr, texts []string, isFormat bool) code {
	if e.Block != nil {
		return l.blockFormat(e, texts, isFormat, "")
	}
	open := e.Dollar + 1
	c := l.source(open, open+1) // its quote
	from := open + 1
	for i, v := range e.Values {
		text, _ := l.formatText(e, from, v.Lbrace, isFormat)
		c = append(c, text...)
		if from = v.Rbrace + 1; !v.Rbrace.IsValid() { // in an Editor translation
			from = e.End()
		}
		c = append(c, piece{kind: generated, start: l.offset(v.Lbrace), end: l.offset(from), text: texts[i]})
	}
	text, closed := l.formatText(e, from, e.End(), isFormat)
	c = append(c, text...)
	if !closed {
		c = append(c, gen(string(l.Src[l.offset(open)]), l.offset(e.End()))...)
	}
	if l.mode == Editor {
		return c
	}

	// In one piece, for nothing to get between its parts.
	var b strings.Builder
	for _, p := range c {
		if p.kind == generated {
			b.WriteString(p.text)
		} else {
			b.Write(l.Src[p.start:p.end])
		}
	}
	format := b.String()
	if l.mode == Build && strings.Contains(format, "\n") {
		// The values come after it, but they are in the lines of the string.
		value, err := strconv.Unquote(format)
		if err != nil {
			panic(err) // the parser would have reported it
		}
		format = strconv.Quote(value)
	}
	return code{{kind: generated, start: l.offset(open), end: l.offset(e.End()), text: format}}
}

// formatText returns the code for the text of e from from to to as part of a literal, or of
// a format if isFormat is set. closed reports whether it has the quote at the end of the
// string.
func (l *lowerer) formatText(e *ast.StringExpr, from, to token.Pos, isFormat bool) (c code, closed bool) {
	if from >= to {
		return nil, false
	}
	text := string(l.Src[l.offset(from):l.offset(to)])
	begin := 0
	// replace puts new in the place of n bytes from i on.
	replace := func(i, n int, new string) {
		c = append(c, l.source(from+token.Pos(begin), from+token.Pos(i))...)
		begin = i + n
		c = append(c, piece{kind: generated, start: l.offset(from) + i, end: l.offset(from) + begin, text: new})
	}
	quote := l.Src[l.offset(e.Dollar)+1]
	for i := 0; i < len(text); {
		n := 1
		switch ch := text[i]; {
		case ch == quote:
			closed = true
		case ch == '%' && isFormat:
			replace(i, n, "%%")
		case (ch == '{' || ch == '}') && i+1 < len(text) && text[i+1] == ch:
			n = 2
			replace(i, n, text[i:i+1])
		case ch == '\\' && !e.IsRaw():
			value, _, rest, err := strconv.UnquoteChar(text[i:], quote)
			if err != nil { // in an Editor translation
				replace(i, n, `\\`)
				break
			}
			if n = len(text) - i - len(rest); value == '%' && isFormat {
				replace(i, n, "%%")
			}
		}
		i += n
	}
	return append(c, l.source(from+token.Pos(begin), to)...), closed
}

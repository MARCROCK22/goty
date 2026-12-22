package types

import (
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// Queries of SQL. A string with values is one if it is the whole argument of a parameter
// called query or sql, of type string, before a last one ...any, as those of the methods of
// database/sql and pgx:
//
//	db.Query($"select * from users where id = {id:?} order by {order:s}")
//
// There, a value with the format "?" or "$" is one of those last arguments, and the text has
// the ? or the $1 that stands for it. One without a format would be a part of the text, which
// is how somebody can write a query of their own in it, so it must be a constant, or have a
// format of package fmt, which says that it is on purpose.

// A query is a string with values that is one.
type query struct {
	more bool // whether the call has other arguments after it
}

// queryParam returns the index of the parameter of sig that is a query of SQL, or -1.
func queryParam(sig *Signature) int {
	i := sig.Params().Len() - 2
	if !sig.Variadic() || i < 0 {
		return -1
	}
	args, _ := sig.Params().At(i + 1).Type().(*Slice)
	if args == nil || !Identical(args.Elem(), universeAny.Type()) {
		return -1
	}
	switch p := sig.Params().At(i); p.Name() {
	case "query", "sql":
		if Identical(p.Type(), Typ[String]) {
			return i
		}
	}
	return -1
}

// QueryArg returns the argument of call, a call of a function of type sig, that is a query of
// SQL, without parentheses, and whether the call has others after it. It is nil if there is none.
func QueryArg(call *ast.CallExpr, sig *Signature) (arg ast.Expr, more bool) {
	i := queryParam(sig)
	if i < 0 {
		return nil, false
	}
	for j, arg := range call.Args {
		if name := call.ArgName(j); name == nil && i == j || name != nil && name.Name.Name == sig.Params().At(i).Name() {
			return ast.Unparen(arg), len(call.Args) > i+1
		}
	}
	return nil, false
}

// findQuery notes the string with values that is a query in call, a call of a function of
// type sig, for stringExpr.
func (check *Checker) findQuery(call *ast.CallExpr, sig *Signature) {
	arg, more := QueryArg(call, sig)
	if s, ok := arg.(*ast.StringExpr); ok {
		if check.queries == nil {
			check.queries = make(map[*ast.StringExpr]query)
		}
		check.queries[s] = query{more: more}
	}
}

// inQuery checks x, that of v, a value without a format, or with that of an argument, in a
// string that is a query if isQuery is set.
func (check *Checker) inQuery(v *ast.StringValue, x *operand, isQuery bool) {
	switch {
	case !isQuery && v.IsArg():
		check.errorf(atPos(v.Colon+1), InvalidCall, "the format %s is only for a query of SQL: a string that is the whole argument of a parameter called query or sql, before a last one ...any", v.Format)
	case isQuery && !v.Colon.IsValid() && x.isValid() && x.mode() != constant_:
		name := nameInQuery(v)
		check.errorf(x, InvalidCall, "a value in a query needs a format: {%[1]s:?}, or {%[1]s:$} for Postgres, makes it an argument, and {%[1]s:s} writes it in the text", name)
	}
}

// nameInQuery returns v for the example of an error, or x if it is long.
func nameInQuery(v *ast.StringValue) string {
	if s := ExprString(v.X); len(s) <= 20 {
		return s
	}
	return "x"
}

// query checks the text of e, which is q, with its values, those of which that are constants
// without a format, or with the one of a text or of a number, are in consts.
func (check *Checker) query(e *ast.StringExpr, q query, consts map[*ast.StringValue]string) {
	var first *ast.StringValue // the first argument
	for _, v := range e.Values {
		if !v.IsArg() {
			continue
		}
		if first == nil {
			first = v
		} else if v.Format != first.Format {
			check.errorf(atPos(v.Colon+1), InvalidCall, "the arguments of a query have the same format: {%s:%s}, as the ones before", nameInQuery(v), first.Format)
			return
		}
	}
	if first == nil {
		return
	}
	if q.more {
		check.errorf(atPos(first.Colon+1), InvalidCall, "a query with {%s:%s} cannot have other arguments after it: write them in the query too", nameInQuery(first), first.Format)
		return
	}

	// goty does not know which database it is: what is an error is so in all those that take
	// arguments with that format.
	text, at := textOfQuery(e, consts)
	dialects := []*dialect{sqlite, mysql, postgres}
	if first.Format == "$" {
		dialects = []*dialect{postgres}
	}
	scans := make([]*scannedQuery, len(dialects))
	for i, d := range dialects {
		scans[i] = d.scan(text, first.Format, at)
	}
	n := 0 // how many arguments there are before
	for i, v := range e.Values {
		if !v.IsArg() {
			continue
		}
		name, start := nameInQuery(v), at[v]
		n++
		placeholder := v.Format
		if placeholder == "$" {
			placeholder += strconv.Itoa(n)
		}
		switch end := start + len(argument); {
		case !slices.ContainsFunc(scans, func(q *scannedQuery) bool { return q.inside[v] == "" }):
			in, advice := scans[0].inside[v], ""
			if in == "a text" {
				advice = ": write it outside, as in '%' || {" + name + ":" + v.Format + "} || '%'"
				if strings.HasSuffix(e.TextBefore(i), "'") && strings.HasPrefix(e.TextBefore(i+1), "'") {
					advice = ": write it without the quotes"
				}
			}
			check.errorf(v.X, InvalidCall, "%s is in %s of the query, where the database takes %s as such, and not as an argument%s", name, in, placeholder, advice)
			return
		case end < len(text) && isDigit(text[end]):
			check.errorf(v.X, InvalidCall, "the %c after {%s:%s} would be a part of its %s: write a space between them", text[end], name, v.Format, placeholder)
			return
		case v.Format == "$" && start > 0 && isInName(text[start-1]):
			check.errorf(v.X, InvalidCall, "the %s of {%s:%s} would be a part of the word before it: write a space between them", placeholder, name, v.Format)
			return
		}
	}
	if !slices.ContainsFunc(scans, func(q *scannedQuery) bool { return q.other == "" }) {
		check.errorf(e, InvalidCall, "the text of the query has a %s too: write the value that it stands for there, as in {%s:%s}", scans[0].other, nameInQuery(first), first.Format)
	}
}

// These are nothing in SQL, and stand in the text of a query for its values.
const (
	argument = "\x01"
	unknown  = "\x02" // one that goty does not know
)

// textOfQuery returns the text of e, a query, and where each of its arguments is there. The
// constants are in consts.
func textOfQuery(e *ast.StringExpr, consts map[*ast.StringValue]string) (text string, at map[*ast.StringValue]int) {
	var b strings.Builder
	at = make(map[*ast.StringValue]int)
	for i, v := range e.Values {
		b.WriteString(e.TextBefore(i))
		if v.IsArg() {
			at[v] = b.Len()
			b.WriteString(argument)
		} else if c, ok := consts[v]; ok {
			b.WriteString(c)
		} else {
			b.WriteString(unknown)
		}
	}
	b.WriteString(e.TextBefore(len(e.Values)))
	return b.String(), at
}

// A dialect is what is particular to the SQL of a database in its texts and comments.
type dialect struct {
	backslash bool   // a backslash in a text changes what the character after it is
	hash      bool   // a # begins a comment
	dashes    string // what can go after the -- of a comment; anything if it is empty
	endOfLine string // the characters that end the comment of a --
	nested    bool   // a comment can have others inside
	brackets  bool   // a name can be in [ ]
	dollars   bool   // a text can be in $tag$
	quotes    string // what is in "" is this
}

var (
	sqlite   = &dialect{endOfLine: "\n", brackets: true, quotes: "a name in quotes"}
	mysql    = &dialect{endOfLine: "\n", backslash: true, hash: true, dashes: " \t\r\n\v\f", quotes: "a text"}
	postgres = &dialect{endOfLine: "\n\r", nested: true, dollars: true, quotes: "a name in quotes"}
)

// A scannedQuery is what a query has for a database.
type scannedQuery struct {
	inside map[*ast.StringValue]string // the arguments that are in quotes or in a comment, and which one it is
	other  string                      // the first ? or $1 of the text, if the format is that one
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// isInName reports whether c can be in a name of SQL without quotes, but for a $.
func isInName(c byte) bool {
	return c == '_' || c >= 0x80 || 'a' <= c|0x20 && c|0x20 <= 'z' || isDigit(c)
}

// scan looks for what is in quotes and in comments in text, the one of a query whose
// arguments have that format, and are at at.
func (d *dialect) scan(text, format string, at map[*ast.StringValue]int) *scannedQuery {
	q := &scannedQuery{inside: make(map[*ast.StringValue]string)}
	// to notes the arguments from i to the end of what is in quotes or in a comment there.
	to := func(i, end int, in string) int {
		for v, at := range at {
			if i <= at && at < end {
				q.inside[v] = in
			}
		}
		return end
	}
	// after returns the place after the first end of text[i:], or the end of text.
	after := func(i int, end string) int {
		if n := strings.Index(text[i:], end); n >= 0 {
			return i + n + len(end)
		}
		return len(text)
	}
	for i := 0; i < len(text); {
		rest := text[i:]
		switch c := rest[0]; {
		case strings.HasPrefix(rest, "--") && (d.dashes == "" || len(rest) == 2 || strings.IndexByte(d.dashes, rest[2]) >= 0), c == '#' && d.hash:
			end := len(text)
			if n := strings.IndexAny(rest, d.endOfLine); n >= 0 {
				end = i + n
			}
			i = to(i, end, "a comment")
		case strings.HasPrefix(rest, "/*!") && d == mysql: // what follows is not a comment there
			i += 3
		case strings.HasPrefix(rest, "/*"):
			i = to(i, d.endOfComment(text, i), "a comment")
		case c == '\'':
			// In Postgres, only those of an e'…' have escapes.
			escapes := d.backslash || d == postgres && i > 0 && text[i-1]|0x20 == 'e' && (i == 1 || !isInName(text[i-2]))
			i = to(i, endOfQuotes(text, i, escapes), "a text")
		case c == '"':
			i = to(i, endOfQuotes(text, i, d.backslash), d.quotes)
		case c == '`':
			i = to(i, endOfQuotes(text, i, false), "a name in quotes")
		case c == '[' && d.brackets:
			i = to(i, after(i, "]"), "a name in quotes")
		case c == '?' && format == "?" && q.other == "":
			q.other = "?"
			i++
		case c == '$' && (i == 0 || !isInName(text[i-1])):
			n := 1
			for n < len(rest) && isInName(rest[n]) {
				n++
			}
			switch {
			case n > 1 && isDigit(rest[1]):
				if format == "$" && q.other == "" {
					q.other = rest[:n]
				}
				i += n
			case d.dollars && n < len(rest) && rest[n] == '$':
				i = to(i, after(i+n+1, rest[:n+1]), "a text")
			default:
				i++
			}
		default:
			i++
		}
	}
	return q
}

// endOfComment returns the place after the comment that is at i in text.
func (d *dialect) endOfComment(text string, i int) int {
	depth := 0
	for i < len(text) {
		switch rest := text[i:]; {
		case strings.HasPrefix(rest, "/*") && (depth == 0 || d.nested):
			depth++
			i += 2
		case strings.HasPrefix(rest, "*/"):
			i += 2
			if depth--; depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return i
}

// endOfQuotes returns the place after what is in quotes at i in text. Two of them are one in
// there, which is as if others came next. escapes tells whether a backslash changes what the
// character after it is.
func endOfQuotes(text string, i int, escapes bool) int {
	for j := i + 1; j < len(text); j++ {
		switch {
		case text[j] == text[i]:
			return j + 1
		case text[j] == '\\' && escapes:
			j++
		}
	}
	return len(text)
}

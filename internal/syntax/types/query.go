package types

import (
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
// without a format or with the format s are in consts.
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

	// In MySQL, a quote after a backslash is a part of the text, and in the others it is not.
	// What is an error is so in both.
	plain := scanQuery(e, first.Format, consts, false)
	escaped := scanQuery(e, first.Format, consts, true)
	for i, v := range e.Values {
		if in := plain.inside[v]; in != "" && escaped.inside[v] != "" {
			advice := ""
			if in == "a text" {
				advice = ": write it outside, as in '%' || {" + nameInQuery(v) + ":" + v.Format + "} || '%'"
				if strings.HasSuffix(e.TextBefore(i), "'") && strings.HasPrefix(e.TextBefore(i+1), "'") {
					advice = ": write it without the quotes"
				}
			}
			check.errorf(v.X, InvalidCall, "%s is in %s of the query, where the database takes %s as such, and not as an argument%s", nameInQuery(v), in, plain.placeholder(v), advice)
			return
		}
	}
	if plain.other != "" && escaped.other != "" {
		check.errorf(e, InvalidCall, "the text of the query has a %s too: write the value that it stands for there, as in {%s:%s}", plain.other, nameInQuery(first), first.Format)
	}
}

// A scannedQuery is what a query has.
type scannedQuery struct {
	format string
	inside map[*ast.StringValue]string // the arguments that are in quotes or in a comment, and which one it is
	other  string                      // the first ? or $1 of the text, if the format is that one
}

// placeholder returns what the text has in the place of v.
func (q *scannedQuery) placeholder(v *ast.StringValue) string {
	if v.Format == "$" {
		return "$1"
	}
	return "?"
}

// scanQuery looks for what is in quotes and in comments in the text of e, which has arguments
// with that format. escapes tells whether a backslash changes what the character after it is.
func scanQuery(e *ast.StringExpr, format string, consts map[*ast.StringValue]string, escapes bool) *scannedQuery {
	q := &scannedQuery{format: format, inside: make(map[*ast.StringValue]string)}
	end, in := "", "" // of the quotes or the comment that the text is in
	isLetter := func(c byte) bool { return c == '_' || c >= 0x80 || 'a' <= c|0x20 && c|0x20 <= 'z' }
	isDigit := func(c byte) bool { return '0' <= c && c <= '9' }
	scan := func(text string) {
		for i := 0; i < len(text); {
			rest := text[i:]
			switch {
			case end != "":
				if strings.HasPrefix(rest, end) {
					i += len(end)
					end, in = "", ""
				} else if escapes && in == "a text" && rest[0] == '\\' {
					i += 2
				} else {
					i++
				}
				continue
			case strings.HasPrefix(rest, "--"):
				end, in = "\n", "a comment"
			case strings.HasPrefix(rest, "/*"):
				end, in = "*/", "a comment"
				i++
			case rest[0] == '\'':
				end, in = "'", "a text"
			case rest[0] == '"', rest[0] == '`':
				end, in = rest[:1], "a name in quotes"
			case rest[0] == '?':
				if format == "?" && q.other == "" {
					q.other = "?"
				}
			case rest[0] == '$' && (i == 0 || !isLetter(text[i-1]) && !isDigit(text[i-1])):
				n := 1
				for n < len(rest) && (isLetter(rest[n]) || isDigit(rest[n])) {
					n++
				}
				if n > 1 && isDigit(rest[1]) {
					if format == "$" && q.other == "" {
						q.other = rest[:n]
					}
				} else if n < len(rest) && rest[n] == '$' {
					end, in = rest[:n+1], "a text"
					i += n
				}
			}
			i++
		}
	}
	for i, v := range e.Values {
		scan(e.TextBefore(i))
		if v.IsArg() {
			if in != "" {
				q.inside[v] = in
			}
		} else {
			scan(consts[v])
		}
	}
	scan(e.TextBefore(len(e.Values)))
	return q
}

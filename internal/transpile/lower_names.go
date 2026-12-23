package transpile

import (
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Names of arguments: Go does not have them, so the arguments go where their
// parameters are, with the default values of those between them.
//
//	connect("localhost", timeout: 5)
//
//	connect("localhost", 80, 5)
//
// What the arguments do, they do it in the order in which the source has them:
//
//	draw(y: next(), x: next())
//
//	tmp1 := next(); draw(next(), tmp1)

// inspectNames looks for the names of the arguments of the call at the end of
// stack. Those of the data of variants become the ones of fields: see variant.
func (l *lowerer) inspectNames(stack []ast.Node, call *ast.CallExpr) {
	if call.Names == nil {
		return
	}
	info := l.needTypes()
	if l.isVariant(call) {
		return
	}
	args := info.Arguments[call]
	if args == nil {
		l.fail(call)
	}
	before := make([][]*types.DefaultValue, len(call.Args)) // those that go before each one
	if l.isReordered(call) {
		l.named = append(l.named, slices.Clone(stack))
	} else {
		var values []*types.DefaultValue
		for _, arg := range args {
			if arg.Default != nil {
				values = append(values, arg.Default)
			} else {
				before[arg.Index], values = values, nil
			}
		}
	}
	for i, name := range call.Names {
		if name == nil {
			continue
		}
		e := edit{span: span{name.Pos(), l.afterName(name)}, values: before[i]}
		if i > 0 {
			e.prev = call.Args[i-1].End()
		} else {
			e.prev = call.Lparen + 1
		}
		if i < len(call.Args)-1 || l.trailing(call) != nil {
			e.missing = call.Args[i] // what follows would be part of it
		}
		if l.mode == Plain {
			e.comments = l.allComments(name.Name.End(), name.Colon)
		}
		l.defaults.edits = append(l.defaults.edits, e)
	}
}

// afterName returns the position after name, its colon and the blanks that follow it.
func (l *lowerer) afterName(name *ast.ArgName) token.Pos {
	end := name.End()
	for off := l.offset(end); off < len(l.Src) && (l.Src[off] == ' ' || l.Src[off] == '\t'); off++ {
		end++
	}
	return end
}

// isReordered reports whether the arguments of call are not in the order of its
// parameters.
func (l *lowerer) isReordered(call *ast.CallExpr) bool {
	if call.Names == nil || l.types == nil {
		return false
	}
	last := -1
	for _, arg := range l.types.Info.Arguments[call] {
		if arg.Default != nil {
			continue
		}
		if arg.Index < last {
			return true
		}
		last = arg.Index
	}
	return false
}

// markNamed records the calls in l.named, as mark does. It is for when all the names
// that the file declares are known.
func (l *lowerer) markNamed() {
	for _, stack := range l.named {
		call := stack[len(stack)-1].(*ast.CallExpr)
		if len(stack) > 1 {
			switch s := stack[len(stack)-2].(type) {
			case *ast.DeferStmt:
				l.suspended[call] = s.Call == call
			case *ast.GoStmt:
				l.suspended[call] = s.Call == call
			}
		}
		l.markAs(stack, l.mode != Editor && l.mode != reference && l.early(call) > 0)
	}
}

// early returns how many of the first operands of call must run in statements before
// it, since the code has them after others that run something too. In an Editor
// translation there are none: the order in which things run is the same for the
// editor.
func (l *lowerer) early(call *ast.CallExpr) int {
	n, _ := l.earlyText(call)
	return n
}

// earlyText returns what early does, and whether the text of the query of call must be in a
// statement too, after the values that it has.
func (l *lowerer) earlyText(call *ast.CallExpr) (n int, text bool) {
	if l.mode == Editor {
		return 0, false
	}
	order := l.orderOf(call)
	if order == nil {
		return 0, false
	}
	list := l.operandsOf(call)
	start, end := l.placeOfQuery(call)
	inText := -1 // the last value that is in the text of the query, if when it is made matters
	if s := l.queries[call]; s != nil && l.textCanChange(s) {
		for i, v := range s.Values {
			if !v.IsArg() {
				inText = start + i
			}
		}
	}
	last := 0
	for _, i := range order {
		if l.ordered(list[i]) {
			if i < last {
				n = max(n, i+1) // with what it calls
			}
			last = max(last, i)
		}
		if i == inText { // the code makes the text here, and the source after all its values
			if text = last >= end; text {
				n = max(n, end)
			}
			last = max(last, end)
		}
	}
	return n, text
}

// trailing returns the default values that go after the last argument of call.
func (l *lowerer) trailing(call *ast.CallExpr) []*types.DefaultValue {
	if call.Names == nil {
		return l.types.Info.Defaults[call]
	}
	if l.isReordered(call) {
		return nil // reorderedCall writes them
	}
	var values []*types.DefaultValue
	for _, arg := range l.types.Info.Arguments[call] {
		if values = append(values, arg.Default); arg.Default == nil {
			values = nil
		}
	}
	return values
}

// reorderedCall returns the code for call, whose arguments are not in the order of its
// parameters, or which has a query with arguments.
func (l *lowerer) reorderedCall(call *ast.CallExpr) code {
	if (l.closures || l.mode == reference) && l.early(call) > 0 {
		return l.callClosure(call)
	}
	return l.withOperands(call, l.valuesOfCall(call))
}

// callClosure is reorderedCall for a call that needs statements before it where there
// are none: it returns the call of a function literal that has them.
func (l *lowerer) callClosure(call *ast.CallExpr) code {
	list, ok := l.chainTypes(call)
	if !ok {
		l.fail(call)
	}
	texts := make([]string, len(list))
	for i, t := range list {
		var err *lowerError
		texts[i], err = l.typeText(t, call.Pos(), "cannot name the type of the result of this call", "write its arguments in the order of its parameters")
		if err != nil {
			l.problem(err)
		} else if texts[i] == "" {
			l.failed()
		}
	}
	results, giveBack := strings.Join(texts, ", "), "return "
	switch len(list) {
	case 0:
		giveBack = ""
	case 1:
		results += " "
	default:
		results = "(" + results + ") "
	}
	return l.capture(func() {
		defer func(fn *function, closures bool) { l.fn, l.closures = fn, closures }(l.fn, l.closures)
		l.fn, l.closures = &function{results: len(list)}, false
		if l.mode == reference {
			// A go or defer statement evaluates the arguments, and then this one
			// does the call.
			l.gen("func() func() "+results+"{ ", call.Pos())
			values := make([]code, 0, 1+len(call.Args))
			start, end := l.placeOfQuery(call)
			store := func(i int, e ast.Expr, c code) code {
				name := l.newName()
				l.gen("var "+name+" ", e.Pos())
				if i > 0 {
					l.add(l.typeOf(e))
				}
				l.gen(" = ", e.Pos())
				l.add(c)
				l.gen("; ", e.End())
				return l.ref(name, e)
			}
			operands := l.operandsOf(call)
			for i, e := range operands {
				c := l.expr(e)
				if l.ordered(e) {
					c = store(i, e, c)
				}
				if values = append(values, c); i == end-1 {
					l.keepQuery(call, values)
				}
			}
			for i, e := range operands { // what the others have can change before the call
				if start <= i && i < end && !l.queries[call].Values[i-start].IsArg() {
					continue // it is in the text already
				}
				if tv := l.types.Info.Types[e]; l.suspended[call] && i > 0 && !l.ordered(e) && tv.IsValue() && tv.Value == nil && !tv.IsNil() {
					values[i] = store(i, e, values[i])
				}
			}
			l.gen("return func() "+results+"{ "+giveBack, call.Pos())
			l.add(l.withOperands(call, values))
			l.gen(" } }()()", call.End())
			return
		}
		l.gen("func() "+results+"{ ", call.Pos())
		c := l.withOperands(call, l.valuesOfCall(call))
		l.gen(giveBack, call.Pos())
		l.add(c)
		l.gen(" }()", call.End())
	})
}

// argsInOrder returns the code for call with its arguments in the order of its
// parameters. values has the code for its operands. The comments of each argument go
// with it, and the line breaks stay.
func (l *lowerer) argsInOrder(call *ast.CallExpr, values []code) code {
	values = l.withQuery(call, values)
	c := append(values[0], l.source(call.Fun.End(), call.Lparen+1)...)
	args := l.types.Info.Arguments[call]
	text := func(arg types.Argument) code {
		if arg.Default != nil {
			return gen(l.defaultValue(arg.Default, call.Rparen), l.offset(call.Rparen))
		}
		return append(l.textFormat(call, call.Args[arg.Index]), values[1+arg.Index]...)
	}
	if l.mode == Build || l.mode == reference {
		for _, arg := range args {
			c = append(c, text(arg)...)
			at := call.Rparen
			if arg.Default == nil {
				at = call.Args[arg.Index].End()
			}
			c = append(c, gen(", ", l.offset(at))...) // also after the last one: see defaultArgs
		}
		return append(c, l.source(call.Rparen, call.End())...)
	}

	newLine := false // the code ends in a line break
	space := func(line bool, at token.Pos) {
		switch {
		case newLine:
		case line:
			c = append(c, gen("\n", l.offset(at))...)
		default:
			c = append(c, gen(" ", l.offset(at))...)
		}
		newLine = line || newLine
	}
	write := func(comments []comment) {
		for _, s := range comments {
			c = append(c, l.source(s.from, s.to)...)
			newLine = false
			space(s.line, s.to)
		}
	}
	n := len(call.Args)
	before, after := make([][]comment, n), make([][]comment, n) // of each argument
	lines := make([]bool, n+1)                                  // whether there is a line break before it
	pos := call.Lparen + 1
	var first, last []comment // after the "(" and before the ")"
	for i, arg := range call.Args {
		start := arg.Pos()
		if name := call.ArgName(i); name != nil {
			start = name.Pos()
		}
		var previous []comment
		previous, before[i], lines[i] = l.commentsIn(pos, start, i == 0)
		if i == 0 {
			first = previous
		} else {
			after[i-1] = previous
		}
		if name := call.ArgName(i); name != nil {
			before[i] = slices.Concat(before[i], l.allComments(name.Name.End(), name.Colon), l.allComments(name.End(), arg.Pos()))
		}
		pos = arg.End()
	}
	after[n-1], last, lines[n] = l.commentsIn(pos, call.Rparen, false)

	write(first)
	var previous []comment // those of the argument before
	written := 0           // the arguments of the source
	for i, arg := range args {
		at := call.Rparen
		if arg.Default == nil {
			at = call.Args[arg.Index].Pos()
		}
		if i > 0 {
			c = append(c, gen(", ", l.offset(at))...)
			newLine = false
			write(previous)
			previous = nil
		}
		if written < n {
			space(lines[written], at)
		} else {
			space(lines[n], at)
		}
		if arg.Default == nil {
			write(before[arg.Index])
			previous = after[arg.Index]
			written++
		}
		c = append(c, text(arg)...)
		newLine = false
	}
	if lines[n] || slices.ContainsFunc(previous, func(s comment) bool { return s.line }) {
		c = append(c, gen(",", l.offset(call.Rparen))...)
	}
	if previous != nil {
		space(false, call.Rparen)
	}
	write(previous)
	if lines[n] {
		space(true, call.Rparen)
	}
	if last != nil {
		c = append(c, gen("\t", l.offset(call.Rparen))...) // for gofmt, the column of the ")" is another thing
	}
	write(last)
	if l.lacks(call.Rparen, ')') {
		return c
	}
	return append(c, l.source(call.Rparen, call.End())...)
}

// A comment is a comment in the source.
type comment struct {
	span
	line bool // goes on to the end of the line
}

// allComments returns the comments from from to to, where there is nothing else.
func (l *lowerer) allComments(from, to token.Pos) []comment {
	before, after, _ := l.commentsIn(from, to, true)
	return append(before, after...)
}

// commentsIn returns the comments from from to to, where there is nothing else but a
// comma: those of what is before, and those of what is after. lines tells whether there
// are line breaks. comma tells whether the comma is before from.
func (l *lowerer) commentsIn(from, to token.Pos, comma bool) (before, after []comment, lines bool) {
	first := 0                    // the number of those before the comma
	to = l.File.Pos(l.offset(to)) // that of a ")" that is not there can be after the end of the file
	for pos := from; pos < to; {
		text := string(l.Src[l.offset(pos):l.offset(to)])
		n := 1
		switch {
		case strings.HasPrefix(text, "//"), strings.HasPrefix(text, "/*"):
			c := comment{line: text[1] == '/'}
			if c.line {
				n = len(text)
				if i := strings.IndexByte(text, '\n'); i >= 0 {
					n = i
				}
			} else if i := strings.Index(text[2:], "*/"); i >= 0 {
				n = 2 + i + 2
			}
			c.span = span{pos, pos + token.Pos(n)}
			if lines {
				after = append(after, c)
			} else {
				before = append(before, c)
			}
			lines = lines || strings.Contains(text[:n], "\n")
		case text[0] == '\n':
			lines = true
		case text[0] == ',':
			comma = true
		}
		if !comma {
			first = len(before)
		}
		pos += token.Pos(n)
	}
	if !lines {
		before, after = before[:first:first], before[first:]
	}
	return before, after, lines
}

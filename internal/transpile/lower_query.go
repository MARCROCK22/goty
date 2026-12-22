package transpile

import (
	"slices"
	"strconv"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Queries of SQL. The values with the format "?" or "$" of a string that is one are
// arguments of the call, after the query, which is its last argument in the source:
//
//	db.Query($"select * from users where id = {id:?} order by {order:s}")
//
//	db.Query(fmt.Sprintf("select * from users where id = ? order by %s", order), id)
//
// Without other values, it is a literal. What the values do, they do it in the order in
// which the source has them, as the arguments with names: see early.
//
// An Editor translation has the string as any other, with all the values in it.

// isQuery reports whether e has values that are arguments of a query.
func isQuery(e *ast.StringExpr) bool { return slices.ContainsFunc(e.Values, (*ast.StringValue).IsArg) }

// inspectQuery looks for the call that has the string at the end of stack as its query.
func (l *lowerer) inspectQuery(stack []ast.Node) {
	s := stack[len(stack)-1].(*ast.StringExpr)
	if l.mode == Editor || !isQuery(s) {
		return
	}
	i := len(stack) - 2
	for i >= 0 && isParen(stack[i]) {
		i--
	}
	if i < 0 {
		return
	}
	call, ok := stack[i].(*ast.CallExpr)
	if !ok {
		return
	}
	if l.queries == nil {
		l.queries = make(map[*ast.CallExpr]*ast.StringExpr)
	}
	l.queries[call] = s
	if !l.isReordered(call) { // or else inspectNames did it
		l.named = append(l.named, slices.Clone(stack[:i+1]))
	}
}

// operandsOf is the function operandsOf, with the values of the query of a call in the place
// of the query.
func (l *lowerer) operandsOf(e ast.Expr) []ast.Expr {
	call, _ := e.(*ast.CallExpr)
	s := l.queries[call]
	if s == nil {
		return operandsOf(e)
	}
	list := []ast.Expr{call.Fun}
	for _, arg := range call.Args {
		if ast.Unparen(arg) != s {
			list = append(list, arg)
			continue
		}
		for _, v := range s.Values {
			list = append(list, v.X)
		}
	}
	return list
}

// orderOf returns the operands of call, but for what it calls, in the order in which the code
// has them, by their places in operandsOf. It is nil if that is the order of the source.
func (l *lowerer) orderOf(call *ast.CallExpr) []int {
	s, reordered := l.queries[call], l.isReordered(call)
	if s == nil && !reordered {
		return nil
	}
	places := make([][]int, len(call.Args)) // of each argument
	n := 1
	for i, arg := range call.Args {
		if s == nil || ast.Unparen(arg) != s {
			places[i] = []int{n}
			n++
			continue
		}
		var args []int
		for _, v := range s.Values {
			if v.IsArg() {
				args = append(args, n)
			} else {
				places[i] = append(places[i], n)
			}
			n++
		}
		places[i] = append(places[i], args...)
	}
	if !reordered {
		return slices.Concat(places...)
	}
	var order []int
	for _, arg := range l.types.Info.Arguments[call] {
		if arg.Default == nil {
			order = append(order, places[arg.Index]...)
		}
	}
	return order
}

// withQuery returns the code for what call calls and for its arguments. values has that of
// operandsOf. The arguments that are in the query come after it.
func (l *lowerer) withQuery(call *ast.CallExpr, values []code) []code {
	s := l.queries[call]
	if s == nil {
		return values
	}
	list, rest := values[:1:1], values[1:]
	for _, arg := range call.Args {
		n := 1
		if c := rest[0]; ast.Unparen(arg) != s {
			list = append(list, c)
		} else {
			n = len(s.Values)
			var c code
			if lost := l.lostComments(arg.Pos(), s.Pos()); lost != "" { // in the parentheses around the string
				c = gen(lost+" ", l.offset(s.Pos()))
			}
			if text := l.queryTexts[s]; text != nil {
				c = append(c, text...)
			} else {
				c = append(c, l.queryText(s, rest[:n])...)
			}
			for i, v := range s.Values {
				if v.IsArg() {
					c = append(c, l.valueAfterComma(v, rest[i])...)
				}
			}
			if lost := l.lostComments(s.End(), arg.End()); lost != "" {
				c = append(c, gen(lost, l.offset(s.End()))...)
			}
			list = append(list, c)
		}
		rest = rest[n:]
	}
	return list
}

// queryText returns the code for the text of e, a query whose values have the given code.
func (l *lowerer) queryText(e *ast.StringExpr, values []code) code {
	texts := make([]string, len(e.Values))
	var others code
	n := 0 // how many arguments there are
	for i, v := range e.Values {
		if verb, ok := v.Verb(); ok {
			texts[i] = verb
			others = append(others, l.valueAfterComma(v, values[i])...)
			continue
		}
		n++
		if texts[i] = v.Format; v.Format == "$" {
			texts[i] += strconv.Itoa(n)
		}
	}
	if others == nil {
		return l.stringLiteral(e, texts, false)
	}
	return slices.Concat(gen(l.stdPackage("fmt", e.Pos())+".Sprintf(", l.offset(e.Pos())), l.stringLiteral(e, texts, true), others, gen(")", l.offset(e.End())))
}

// valueAfterComma returns c, the code for the value v of a string, after a comma.
func (l *lowerer) valueAfterComma(v *ast.StringValue, c code) code {
	return slices.Concat(gen(", ", l.offset(v.Lbrace)), l.source(v.Lbrace+1, v.X.Pos()), c)
}

// placeOfQuery returns where the values of the query of call are in operandsOf, from start up
// to end, without it. Both are 0 if it has none.
func (l *lowerer) placeOfQuery(call *ast.CallExpr) (start, end int) {
	s := l.queries[call]
	if s == nil {
		return 0, 0
	}
	start = 1
	for _, arg := range call.Args {
		if ast.Unparen(arg) == s {
			break
		}
		start++
	}
	return start, start + len(s.Values)
}

// textCanChange reports whether the text of s, a query, can depend on when it is made, and
// not only on when its values are evaluated: whether one that is in it has a method that
// makes its text, or points to something.
func (l *lowerer) textCanChange(s *ast.StringExpr) bool {
	return slices.ContainsFunc(s.Values, func(v *ast.StringValue) bool {
		if v.IsArg() {
			return false
		}
		if l.mode == reference {
			return true
		}
		t := l.types.Info.TypeOf(v.X)
		if t == nil {
			return true // there is an error
		}
		if enum := types.EnumOf(t); enum != nil && !enum.HasData() {
			return false // its method String is that of goty
		}
		_, isBasic := t.Underlying().(*types.Basic)
		return !isBasic || hasMethod(t, "Error") || hasMethod(t, "String") || hasMethod(t, "Format")
	})
}

// valuesOfCall returns the code for the operands of call, and writes the statements that must
// run before.
func (l *lowerer) valuesOfCall(call *ast.CallExpr) []code {
	early, text := l.earlyText(call)
	_, end := l.placeOfQuery(call)
	return l.valuesWith(l.operandsOf(call), early, func(i int, codes []code) {
		if text && i == end-1 {
			l.keepQuery(call, codes)
		}
	})
}

// keepQuery writes a statement that stores the text of the query of call, if it has some value
// in it. values has the code for the operands of call up to those of the query.
func (l *lowerer) keepQuery(call *ast.CallExpr, values []code) {
	s := l.queries[call]
	if s == nil || !slices.ContainsFunc(s.Values, func(v *ast.StringValue) bool { return !v.IsArg() }) {
		return
	}
	start, end := l.placeOfQuery(call)
	if l.queryTexts == nil {
		l.queryTexts = make(map[*ast.StringExpr]code)
	}
	l.queryTexts[s] = l.define(s, l.queryText(s, values[start:end]))
}

package transpile

import (
	"go/token"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// The "?" after a variant of an enum of errors, which is a return statement. Where the others have
// a value, that statement is in its place:
//
//	price := if kind == "book" { 10 } else { StoreError.NotFound(kind, id)? }
//
//	var price int
//	if kind == "book" {
//		price = 10
//	} else {
//		return 0, StoreErrorNotFound{Kind: kind, ID: id}
//	}

// raises reports whether e is the "?" after a variant of an enum of errors, which always returns.
func (l *lowerer) raises(e ast.Expr) bool {
	try, ok := ast.Unparen(e).(*ast.TryExpr)
	return ok && l.types != nil && l.types.Info.Raises[try]
}

// isPanicCall reports whether e is a call of the predeclared function panic.
func (l *lowerer) isPanicCall(e ast.Expr) bool {
	return l.types != nil && IsPanicCall(e, l.types.Info)
}

// IsPanicCall reports whether e, which has the types in info, is a call of the predeclared function
// panic.
func IsPanicCall(e ast.Expr, info *types.Info) bool {
	call, _ := ast.Unparen(e).(*ast.CallExpr)
	if call == nil {
		return false
	}
	id, _ := ast.Unparen(call.Fun).(*ast.Ident)
	return id != nil && id.Name == "panic" && info.Types[id].IsBuiltin()
}

// neverGoesOn reports whether e never has a value because nothing runs after it: see raises and
// isPanicCall.
func (l *lowerer) neverGoesOn(e ast.Expr) bool { return l.raises(e) || l.isPanicCall(e) }

// lastStmt writes the statement for e, for which see neverGoesOn, without its parentheses.
func (l *lowerer) lastStmt(e ast.Expr) {
	l.keepComments(e, func() {
		if try, ok := ast.Unparen(e).(*ast.TryExpr); ok {
			l.raise(try)
		} else {
			l.add(l.expr(ast.Unparen(e)))
		}
	})
}

// raise writes the statement for e, for which see raises: it returns the variant. For coverage, it
// has no mark after the "?": it is not a block, as nothing chooses it.
//
//	return Item{}, StoreErrorNotFound{ID: id}
func (l *lowerer) raise(e *ast.TryExpr) {
	first, hasVars := l.first == e, l.hasVars
	l.first = nil
	x := l.errorOf(e)
	before := len(*l.out)
	c := l.expr(x)
	first = first && len(*l.out) == before && l.mode != Editor
	if e.Context == nil || !l.isWrapper(e) && !l.ordered(x) && !l.ordersContext(e.Context) {
		l.returnVariant(e, c)
		return
	}
	// The context comes after the error, and a function takes it as an error. The variable has the
	// name that a lambda gives it, also if the data has another one with it. It has a block of its
	// own, unless the one that it is in has no variable with its name.
	err := l.errorName()
	start, end := "{ ", " }"
	if name := l.wrapperParam(e); name != "" && name != err {
		err = name
		first = first && !hasVars
	}
	if first {
		start, end = "", ""
	}
	reads := false
	statement := l.capture(func() { reads = l.returnVariable(e, err) })
	switch {
	case reads:
		l.gen(start+"var "+err+" "+l.builtin("error", e.Pos())+" = ", e.Pos())
	case l.mode == Editor || !l.canSkip(x):
		start, end = "", ""
		l.gen("_ = ", e.Pos())
	default:
		l.add(statement)
		return
	}
	l.add(c)
	l.gen("; ", e.X.End())
	l.add(statement)
	l.gen(end, e.End())
}

// begins says that the code of e, all there is in a block, comes just after what begins the block.
// hasVars says whether variables that the program declares can be in it already, but not those that
// have the names of errorName.
func (l *lowerer) begins(e ast.Expr, hasVars bool) {
	l.first, l.hasVars = ast.Unparen(e), hasVars
}

// beginsBlock is begins for a block with the statements of list.
func (l *lowerer) beginsBlock(list []ast.Stmt) {
	if len(list) == 1 {
		if s, ok := list[0].(*ast.ExprStmt); ok {
			l.begins(s.X, true)
		}
	}
}

// wrapperParam returns the name of the parameter of the lambda that is the context of e, if
// inlineWrapper can write it and it uses the parameter, or "".
func (l *lowerer) wrapperParam(e *ast.TryExpr) string {
	x, _ := ast.Unparen(e.Context).(*ast.LambdaExpr)
	if x == nil || l.mode == Editor || !l.canInline(x) {
		return ""
	}
	param := x.Params.List[0].Names[0]
	if head, end := l.errorReturn(e); !l.usesObject(x.X, l.types.Info.Defs[param]) || hasWord(head+end, param.Name) {
		return ""
	}
	return param.Name
}

// canSkip reports whether the program does the same, and compiles, without x, a variant whose value
// nothing uses: it has no data but constants, and names no variable and nothing of another package.
func (l *lowerer) canSkip(x ast.Expr) bool {
	x = ast.Unparen(x)
	if call, ok := x.(*ast.CallExpr); ok {
		for _, arg := range call.Args {
			if l.types.Info.Types[arg].Value == nil {
				return false
			}
		}
	}
	can := true
	ast.Inspect(x, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			switch obj := l.types.Info.Uses[id].(type) {
			case nil: // the name of the variant, or of its data
			case *types.PkgName, *types.Var:
				can = false
			default:
				can = can && (obj.Pkg() == nil || obj.Pkg() == l.types.Pkg)
			}
		}
		return can
	})
	return can
}

// ordersContext reports whether something in e, a string that is the context of a "?", has a place
// in the order of evaluation, other than the string itself.
func (l *lowerer) ordersContext(e ast.Expr) bool {
	if s, ok := ast.Unparen(e).(*ast.StringExpr); ok {
		return slices.ContainsFunc(s.Values, func(v *ast.StringValue) bool { return l.ordered(v.X) })
	}
	return l.ordered(e)
}

// returnVariant writes the statement that returns the variant of e, for which see raises, whose
// code is c. If there is a context, it is a string.
func (l *lowerer) returnVariant(e *ast.TryExpr, c code) {
	l.looseComments(e.X.End(), e.Question)
	head, end := l.errorReturn(e)
	write := func(before, after string, pos token.Pos) {
		l.gen(before, pos)
		l.add(c)
		l.gen(after, pos)
		c = c.repeat() // the context can have branches
	}
	if e.Context == nil {
		write(head, end, e.Pos())
		return
	}
	defer l.inContext()()
	l.errorWithText(e, head, end, write)
}

// declareOrReturn writes the code for s, which declares a variable with a ?? b, if b is a "?" that
// always returns, or a call of panic, and the variable can have the value of a before the program
// looks whether there is one:
//
//	item := s.items[id] ?? StoreError.NotFound(id)?
//
//	item, ok := s.items[id]
//	if !ok {
//		return Item{}, StoreErrorNotFound{ID: id}
//	}
//
// It reports whether it has.
func (l *lowerer) declareOrReturn(s *ast.AssignStmt) bool {
	if s.Tok != token.DEFINE || len(s.Lhs) != 1 || len(s.Rhs) != 1 || l.mode == reference {
		return false
	}
	id, _ := s.Lhs[0].(*ast.Ident)
	e, _ := ast.Unparen(s.Rhs[0]).(*ast.CoalesceExpr)
	if id == nil || e == nil || !l.raises(e.Y) && !l.isPanicCall(e.Y) || l.types.Info.Defs[id] == nil || mentions(e.Y, id.Name) || l.mentionsResults(id.Name) {
		return false // the name would have another meaning in the return statement
	}
	x := ast.Unparen(e.X)
	left := l.types.Info.TypeOf(x)
	value, last := types.Fallible(left)
	index, _ := x.(*ast.IndexExpr)
	other := "" // the variable that says whether there is a value
	switch {
	case left == nil || l.optionalOf(x) != nil:
		return false
	case value != nil && isFailure(last):
		if l.fn.failure != "" {
			return false // the function does not return the error: see panics
		}
		other = l.errorNameFor(last)
	case value != nil:
		if last != types.Typ[types.Bool] || l.chainOf(x) != nil {
			return false
		}
		other = l.okName()
	case types.HasNil(left):
		if s.Rhs[0] != e {
			return false // the statement without the right would have its parentheses
		}
	case index != nil && l.chainOf(x) == nil && types.IsMap(l.types.Info.TypeOf(index.X)):
		other = l.okName()
	default:
		return false
	}
	if value != nil && l.chainOf(x) != nil {
		return false
	}

	defer func(saved []string) { l.hiding = saved }(l.hiding)
	missing := ""
	if other == "" {
		l.assignAll(&ast.AssignStmt{Lhs: s.Lhs, TokPos: s.TokPos, Tok: s.Tok, Rhs: []ast.Expr{e.X}})
	} else {
		c := l.expr(x)
		l.copy(s.Pos(), id.End())
		l.gen(", "+other, id.End())
		l.copy(id.End(), s.Rhs[0].Pos())
		l.add(c)
		missing = "!" + other
		if value != nil && isFailure(last) {
			missing = other + " != " + l.builtin("nil", e.OpPos)
		}
	}
	l.hiding = append(l.hiding[:len(l.hiding):len(l.hiding)], id.Name)
	if value != nil {
		left = value
	}
	if types.HasNil(left) {
		if missing != "" {
			missing += " || "
		}
		missing += id.Name + " == " + l.builtin("nil", e.OpPos)
	}
	l.gen("; if "+missing+" { ", e.OpPos)
	l.markAt(e.OpPos + token.Pos(len("??")))
	l.comments(e.X.End(), e.OpPos)
	l.right(e.OpPos+token.Pos(len("??")), e.Y, sink{returns: true})
	l.gen(" }", e.End())
	return true
}

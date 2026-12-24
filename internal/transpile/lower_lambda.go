package transpile

import (
	"go/token"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Lambdas. They become function literals:
//
//	slices.SortFunc(users, (a, b) => cmp.Compare(a.Age, b.Age))
//
//	slices.SortFunc(users, func(a, b User) int { return cmp.Compare(a.Age, b.Age) })

// hasParamTypes reports whether e says the types of its parameters, if it has any.
func hasParamTypes(e *ast.LambdaExpr) bool {
	return len(e.Params.List) == 0 || e.Params.List[0].Type != nil
}

// hasResults reports whether e says the types of its results.
func hasResults(e *ast.LambdaExpr) bool { return e.Results != nil && hasParamTypes(e) }

// lambda returns the code for e.
func (l *lowerer) lambda(e *ast.LambdaExpr) code {
	sig, _ := l.needTypes().TypeOf(e).(*types.Signature)
	if sig == nil {
		l.fail(e)
	}
	return l.capture(func() {
		l.gen("func", e.Pos())
		fn := &function{sig: sig}
		if hasResults(e) {
			fn = l.newFunction(&ast.FuncType{Params: e.Params, Results: e.Results}, e.Body)
			l.add(l.results(fn, e.Params.Pos(), e.Results.End()))
		} else {
			l.nameError(fn, e.Body)
			l.lambdaParams(e)
		}
		if hasResults(e) {
			l.gen(" ", e.Arrow)
		} else if sig != nil {
			fn.results = sig.Results().Len()
			l.lambdaResults(e, sig, fn)
		} else if e.X != nil { // in an Editor translation
			fn.results = 1
			l.gen("any ", e.Arrow)
		}
		l.comments(e.Signature(), e.Arrow)
		if e.Body != nil {
			l.comments(e.Arrow+2, e.Body.Pos())
			if l.lacks(e.Body.Lbrace, '{') {
				l.inFunction(fn, e.Body, func() {
					l.gen("{ ", e.Body.Pos())
					l.stmts(e.Body.List, e.Body.Lbrace, e.Body.End())
					l.gen(" }", e.End())
				})
				return
			}
			l.body(fn, e.Body)
			return
		}
		l.inFunction(fn, nil, func() {
			block := func() {
				l.gen("{ ", e.Arrow)
				l.comments(e.Arrow+2, e.X.Pos())
				l.begins(e.X, true)
				l.lambdaValue(e, fn)
				l.gen(" }", e.End())
			}
			if l.mode == reference && fn.results > 0 && l.changes[e.X] {
				l.caught(fn, e.X, block)
				return
			}
			block()
		})
	})
}

// lambdaParams writes the parameters of e.
func (l *lowerer) lambdaParams(e *ast.LambdaExpr) {
	if hasParamTypes(e) {
		l.copy(e.Params.Pos(), e.Params.End())
		return
	}
	var names []*ast.Ident
	for _, f := range e.Params.List {
		names = append(names, f.Names...)
	}
	sig, _ := l.types.Info.TypeOf(e).(*types.Signature)
	texts := make([]string, len(names))
	for i, name := range names {
		texts[i] = l.paramType(name, sig != nil && sig.Variadic() && i == len(names)-1)
	}

	pos := names[0].Pos()
	if e.Params.Opening.IsValid() {
		pos = e.Params.Opening
	} else {
		l.gen("(", pos)
	}
	for i, name := range names {
		l.copy(pos, name.End())
		if i == len(names)-1 || texts[i] != texts[i+1] {
			l.gen(" "+texts[i], name.End())
		}
		pos = name.End()
	}
	if e.Params.Closing.IsValid() {
		l.copy(pos, e.Params.Closing+1)
	} else {
		l.gen(")", pos)
	}
}

// paramType returns the code for the type of a parameter of a lambda that does
// not say it. variadic tells whether it is one of those with "...".
func (l *lowerer) paramType(name *ast.Ident, variadic bool) string {
	obj := l.types.Info.Defs[name]
	if obj == nil || obj.Type() == nil {
		l.fail(name)
		return "any"
	}
	t, dots := obj.Type(), ""
	if s, ok := t.(*types.Slice); ok && variadic {
		t, dots = s.Elem(), "..."
	}
	return dots + l.lambdaType(t, name.Pos(), "cannot name the type of the parameter "+name.Name)
}

// lambdaType returns the code for the type t in the signature of a lambda. what
// is the error if there is none.
func (l *lowerer) lambdaType(t types.Type, pos token.Pos, what string) string {
	text, err := l.typeText(t, pos, what, "in Go, a function literal needs it")
	if err != nil {
		l.problem(err)
	} else if text == "" {
		l.failed()
	}
	if text == "" {
		return "any"
	}
	return text
}

// lambdaResults writes the results of e, whose type is sig, and a space.
func (l *lowerer) lambdaResults(e *ast.LambdaExpr, sig *types.Signature, fn *function) {
	var texts []string
	for v := range sig.Results().Variables() {
		texts = append(texts, l.lambdaType(v.Type(), e.Pos(), "cannot name the type that the lambda returns"))
	}
	texts = fn.withName(texts)
	switch {
	case len(texts) == 0:
		l.gen(" ", e.Arrow)
	case len(texts) == 1 && fn.failure == "":
		l.gen(" "+texts[0]+" ", e.Arrow)
	default:
		l.gen(" ("+strings.Join(texts, ", ")+") ", e.Arrow)
	}
}

// lambdaValue writes the statement that a lambda whose body is an expression
// does, in the function fn.
func (l *lowerer) lambdaValue(e *ast.LambdaExpr, fn *function) {
	tv, ok := l.types.Info.Types[e.X]
	if fn.results == 0 || ok && tv.IsVoid() {
		if !l.changes[e.X] { // otherwise, stmt writes the mark
			l.markAt(e.X.Pos())
		}
		s := &ast.ExprStmt{X: e.X}
		l.changes[s] = l.changes[e.X]
		l.hoists[s] = l.hoists[e.X]
		l.stmt(s)
		return
	}
	l.markAt(e.X.Pos())
	var typ types.Type
	if list := l.resultTypes(); len(list) == 1 {
		typ = list[0]
	}
	l.store(e.X, sink{returns: true, typ: typ, use: func(v ast.Expr, c code) {
		l.gen("return ", v.Pos())
		if fn.results == 1 {
			c = l.returned(v, c)
		}
		l.add(c)
	}})
}

package transpile

import (
	"go/token"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// The blocks of the arms of a match expression that has a value. They are like
// the body of a function, whose return statements give the arm its value. Most of
// the time, the statements go where the arm is:
//
//	x := match s { Shape.Circle(r) => { log.Println(r); return r * 2 }, Shape.Empty => 0 }
//
//	var x float64
//	switch tmp1 := s.(type) {
//	case ShapeCircle:
//		r := tmp1.R
//		log.Println(r)
//		x = r * 2
//	case ShapeEmpty:
//		x = 0
//	}
//
// A return statement that is not the last thing that the block does is an
// assignment too, and a break statement. If that is not enough, the block is the
// body of a function literal: one has labels of its own, and runs the deferred
// calls at its end, and a return statement leaves the loops that are around it.
//
// A "?" returns from the function around, as in any other arm. If it is in a
// function literal, that has an error as its second result.

// An armBlock is what the code in the block of an arm needs to know of it.
type armBlock struct {
	to      sink                     // what its return statements do with the value
	inPlace bool                     // it is not a function literal
	last    map[*ast.ReturnStmt]bool // those after which the code goes on after the block
	tries   bool                     // it is a function literal that has an error as its second result
}

// newArmBlock returns what there is to know of body, the block of an arm whose
// value goes to a sink.
func (l *lowerer) newArmBlock(body *ast.BlockStmt, to sink) *armBlock {
	b := &armBlock{to: to, last: make(map[*ast.ReturnStmt]bool)}
	if !to.returns {
		lastReturns(body.List, b.last)
	}
	// In the editor, gopls knows more of what a function returns.
	b.inPlace = l.mode != Editor && !l.needsFunction(body, b)
	return b
}

// lastReturns adds to m the return statements in list, the last one or in it,
// after which nothing else in list runs.
func lastReturns(list []ast.Stmt, m map[*ast.ReturnStmt]bool) {
	for len(list) > 0 {
		if _, ok := list[len(list)-1].(*ast.EmptyStmt); !ok {
			break
		}
		list = list[:len(list)-1]
	}
	if len(list) == 0 {
		return
	}
	switch s := list[len(list)-1].(type) {
	case *ast.ReturnStmt:
		m[s] = true
	case *ast.BlockStmt:
		lastReturns(s.List, m)
	case *ast.IfStmt:
		lastReturns(s.Body.List, m)
		if s.Else != nil {
			lastReturns([]ast.Stmt{s.Else}, m)
		}
	case *ast.SwitchStmt:
		for _, c := range s.Body.List {
			lastReturns(c.(*ast.CaseClause).Body, m)
		}
	case *ast.TypeSwitchStmt:
		for _, c := range s.Body.List {
			lastReturns(c.(*ast.CaseClause).Body, m)
		}
	case *ast.SelectStmt:
		for _, c := range s.Body.List {
			lastReturns(c.(*ast.CommClause).Body, m)
		}
	case *ast.ExprStmt:
		if e, ok := ast.Unparen(s.X).(*ast.MatchExpr); ok {
			for _, a := range e.Arms {
				if a.Body != nil {
					lastReturns(a.Body.List, m)
				} else {
					lastReturns([]ast.Stmt{&ast.ExprStmt{X: a.X}}, m)
				}
			}
		}
	}
}

// needsFunction reports whether body, the block of b, has to be in a function
// literal to do what it does.
func (l *lowerer) needsFunction(body *ast.BlockStmt, b *armBlock) bool {
	needs := false
	around := 0 // the statements around that a break statement would leave
	var stack []ast.Node
	leaves := func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ForStmt, *ast.RangeStmt, *ast.SelectStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
			return true
		case *ast.MatchExpr:
			return l.isMatchStmt(n)
		}
		return false
	}
	ast.Inspect(body, func(n ast.Node) bool {
		if n == nil {
			if leaves(stack[len(stack)-1]) {
				around--
			}
			stack = stack[:len(stack)-1]
			return true
		}
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.BlockStmt:
			if l.blocks[n] && n != body {
				return false
			}
		case *ast.DeferStmt, *ast.LabeledStmt, *ast.UseStmt:
			needs = true
		case *ast.BranchStmt:
			needs = needs || n.Label != nil
		case *ast.CallExpr:
			id, ok := ast.Unparen(n.Fun).(*ast.Ident)
			needs = needs || ok && id.Name == "recover" && !l.declared[id.Name]
		case *ast.ReturnStmt:
			needs = needs || !b.to.returns && !b.last[n] && around > 0
		}
		if leaves(n) {
			around++
		}
		stack = append(stack, n)
		return true
	})
	return needs
}

// reachesEnd reports whether, in the block of an arm with a value that the code
// is in, one of the return statements in n, which has no value, goes on after it.
func (l *lowerer) reachesEnd(n ast.Node) bool {
	if l.arm == nil || len(l.arm.last) == 0 {
		return false
	}
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		s, ok := n.(*ast.ReturnStmt)
		found = found || ok && l.arm.last[s]
		return !found
	})
	return found
}

// armReturn writes the code for s, a return statement in the block of an arm.
func (l *lowerer) armReturn(s *ast.ReturnStmt) {
	if len(s.Results) != 1 {
		l.fail(s)
		l.add(l.simpleStmt(s))
		return
	}
	b, v := l.arm, s.Results[0]
	l.comments(s.Return+token.Pos(len("return")), v.Pos())
	l.store(v, b.to)
	if !b.to.returns && !b.last[s] {
		l.gen("; break", s.End())
	}
}

// callBlock writes the arm a, whose block is a function literal.
func (m *matcher) callBlock(a *matchArm) {
	l, body := m.l, a.Body
	// A "?" in the reference translation is a panic.
	tries := l.mode != reference && l.hasTry(body)
	typ := l.typeAt(m.e, body.Pos())
	results := []types.Type{types.Typ[types.Invalid]}
	if t := l.types.Info.TypeOf(m.e); t != nil {
		results[0] = types.Default(t)
	}
	if tries {
		results = append(results, types.Universe.Lookup("error").Type())
	}
	vars := make([]*types.Var, len(results))
	for i, t := range results {
		vars[i] = types.NewParam(body.Pos(), l.types.Pkg, "", t)
	}
	fn := &function{
		sig:     types.NewSignatureType(nil, nil, nil, nil, types.NewTuple(vars...), false),
		results: len(results),
	}
	if tries {
		l.nameError(fn, body)
		name, err := "", l.builtin("error", body.Pos())
		if fn.failure != "" {
			name, err = "_ ", fn.failure+" "+err
		}
		typ = slices.Concat(gen("("+name, l.offset(body.Pos())), typ, gen(", "+err+")", l.offset(body.Pos())))
	}

	c := l.capture(func() {
		l.gen("func() ", body.Pos())
		l.add(typ)
		l.gen(" ", body.Pos())
		l.inFunction(fn, body, func() {
			l.arm = &armBlock{inPlace: true, tries: tries, to: sink{returns: true, typ: results[0], use: func(v ast.Expr, c code) {
				l.gen("return ", v.Pos())
				l.add(l.returned(v, c))
				if tries {
					l.gen(", "+l.builtin("nil", v.End()), v.End())
				}
			}}}
			if l.lacks(body.Lbrace, '{') {
				l.gen("{ ", body.Pos())
				l.stmts(body.List, body.Lbrace, body.End())
				l.gen(" }", body.End())
				return
			}
			l.copy(body.Lbrace, body.Lbrace+1)
			l.markHelper(body.Lbrace + 1)
			l.blockEnd(body)
		})
		l.gen("()", body.End())
	})
	value := &ast.BadExpr{From: body.Pos(), To: body.End()} // something in its place
	if tries {
		name, err := l.newName(), l.errorName()
		l.gen(name+", "+err+" := ", body.Pos())
		l.add(c)
		l.gen("; ", body.End())
		l.checkError(&ast.TryExpr{X: value, Question: body.End() - 1}, err)
		l.gen("; ", body.End())
		c = l.ref(name, value)
	}
	m.to.use(value, c)
}

// hasTry reports whether something in body, the block of an arm, can return an error from
// the function around the block: a call with a "?", or closing the variable of a use.
func (l *lowerer) hasTry(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.TryExpr:
			found = found || !l.isNilSafe(n)
		case *ast.UseStmt:
			c := l.needTypes().Closings[n]
			found = found || c != nil && c.Err
		}
		return !found
	})
	return found
}

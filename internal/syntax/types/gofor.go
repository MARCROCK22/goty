package types

import (
	"go/constant"
	"go/token"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// A loop that runs its body for all the elements at the same time:
//
//	users := go(8) for _, id := range ids { api.User(ctx, id) }?
//
// Its value is a slice with those of the body, and an error, the first one in the order of the
// list, if the body can fail. The body is a function for each element: a return statement and a
// "?" in it end that element. So it has a signature, whose results are known once all of it is
// checked: see lambdaResults.

// A GoFor is what a loop for all the elements at the same time does.
type GoFor struct {
	Elem   Type                     // of the value of the body, or nil if it has none
	Fails  bool                     // the body can give an error
	Unused bool                     // the loop is a statement, which has no use for the values
	Errors map[*ast.ReturnStmt]bool // those in the body whose only value is the error
}

// An eachBody is what the checker learns of the body of such a loop while it checks it.
type eachBody struct {
	GoFor
	lost      bool         // nobody looks at the error of the loop
	tried     bool         // the loop has a "?"
	reported  bool         // that it is lost
	errdefers []positioner // they need that the body can fail
	values    []*operand
	nils      []*operand   // alone in a return statement: a value, or an error if there are no values
	none      []positioner // what ends the body without a value
	isStmt    bool         // the body is an expression alone that is a statement
}

// goForExpr type-checks e.
func (check *Checker) goForExpr(x *operand, e *ast.GoForExpr) {
	tried := check.triedFor == e
	each := &eachBody{tried: tried}
	if each.Unused = check.unusedFor == e; each.Unused {
		each.lost = !tried
	}
	check.unusedFor, check.triedFor = nil, nil

	if e.Limit != nil {
		check.goForLimit(e.Limit)
	}
	at := positioner(atPos(e.For))
	if e.TokPos.IsValid() {
		at = atPos(e.TokPos)
	}
	ok := false
	check.rangeClause(e, e.Body.Pos(), func() { ok = check.goForBody(e, each) }, at, e.Key, e.Value, nil, e.X, e.Key != nil)
	check.hasCallOrRecv = true
	if check.GoFors != nil {
		check.GoFors[e] = &each.GoFor
	}
	if tried && !each.Fails && ok {
		check.errorf(atPos(e.For), InvalidCall, "cannot use ? on a go for whose body never gives an error")
	}
	if !ok && (each.Elem == nil || !each.Fails && !tried) {
		x.invalidate() // there can be a value, or an error
		return
	}
	var results []*Var
	if each.Elem != nil {
		results = append(results, NewParam(nopos, check.pkg, "", NewSlice(each.Elem)))
	}
	if each.Fails || tried {
		results = append(results, NewParam(nopos, check.pkg, "", universeError))
	}
	x.setResults([][]*Var{results})
}

// loopOf returns the loop for all the elements at the same time that e is, with or without a
// "?" after it, or nil.
func loopOf(e ast.Expr) *ast.GoForExpr {
	e = ast.Unparen(e)
	if try, ok := e.(*ast.TryExpr); ok && try.Chain == nil {
		e = ast.Unparen(try.X)
	}
	loop, _ := e.(*ast.GoForExpr)
	return loop
}

// goForLimit type-checks how many elements can be running.
func (check *Checker) goForLimit(e ast.Expr) {
	var x operand
	check.expr(nil, &x, e)
	if !x.isValid() || !isValid(x.typ()) {
		return
	}
	if check.convertUntyped(&x, Typ[Int]); !x.isValid() {
		return
	}
	if !allInteger(x.typ()) {
		check.errorf(&x, InvalidGo, "the limit of go for is how many elements can run at the same time, an integer, and not %s", &x)
		return
	}
	if x.mode() == constant_ && x.val.Kind() == constant.Int && constant.Sign(x.val) <= 0 {
		check.errorf(&x, InvalidGo, "the limit of go for must be at least 1, and is %s: no element could run", x.val)
	} else if x.mode() == constant_ {
		check.representable(&x, Typ[Int])
	}
}

// goForBody type-checks the body of e, in the scope with its variables, and leaves in each what
// it gives. It reports whether there are no errors that can change that.
func (check *Checker) goForBody(e *ast.GoForExpr, each *eachBody) bool {
	vars := check.scope
	vars.isFunc = true // so that nobody else looks for its unused variables
	vars.isEach = true
	check.openScope(e.Body, "go for")
	sig := &Signature{scope: check.scope}
	r := &lambdaResults{each: each}

	// As in funcBody.
	outer, indent := check.environment, check.indent
	check.environment = environment{decl: check.decl, scope: sig.scope, version: check.version, iota: check.iota, sig: sig}
	check.indent = 0
	if check.lambdaResults == nil {
		check.lambdaResults = make(map[*Signature]*lambdaResults)
	}
	check.lambdaResults[sig] = r
	if list := ifForValue(e.Body.Body); list != nil && !each.Unused {
		check.error(e.Body.Body.List[0], UnusedExpr, "an if that begins a statement has no value: write return if … for the value of the element")
		check.use(list...)
		r.failed = true
	} else if e.Body.Body != nil {
		check.stmtList(isBody, e.Body.Body.List)
		if check.hasLabel {
			check.labels(e.Body.Body)
		}
	} else {
		check.goForValue(e.Body.X, r)
	}
	delete(check.lambdaResults, sig)
	check.goForResults(e, sig, r)
	check.usage(vars)
	check.environment, check.indent = outer, indent
	check.closeScope()
	check.recordTypeAndValue(e.Body, value, sig, nil)
	return !r.failed
}

// ifForValue returns the conditions and the values of the only statement of body if it is an if
// statement that can only be there as an expression: each branch is one, and some of them cannot be
// a statement. If not, it returns nil.
func ifForValue(body *ast.BlockStmt) (list []ast.Expr) {
	if body == nil || len(body.List) != 1 {
		return nil
	}
	first, _ := body.List[0].(*ast.IfStmt)
	isValue := false
	branch := func(b *ast.BlockStmt) bool {
		if len(b.List) != 1 {
			return false
		}
		s, ok := b.List[0].(*ast.ExprStmt)
		if !ok {
			return false
		}
		switch x := ast.Unparen(s.X).(type) {
		case *ast.CallExpr, *ast.TryExpr, *ast.GoExpr, *ast.GoForExpr, *ast.MatchExpr:
		case *ast.UnaryExpr:
			isValue = isValue || x.Op != token.ARROW
		default:
			isValue = true
		}
		list = append(list, s.X)
		return true
	}
	for s := first; s != nil; {
		if s.Init != nil || !branch(s.Body) {
			return nil
		}
		list = append(list, s.Cond)
		switch other := s.Else.(type) {
		case *ast.IfStmt:
			s = other
		case *ast.BlockStmt:
			if branch(other) && isValue {
				return list
			}
			return nil
		default:
			return nil
		}
	}
	return nil
}

// goForValue checks a body that is the expression e alone. If the loop is a statement, so is e.
func (check *Checker) goForValue(e ast.Expr, r *lambdaResults) {
	_, isMatch := e.(*ast.MatchExpr)
	if r.each.lost || r.each.Unused && isMatch || check.neverGoesOn(e) {
		r.each.isStmt = true
		check.stmt(isBody, &ast.ExprStmt{X: e})
		return
	}
	defer check.finishStmt(len(check.delayed), len(check.openExprList), check.errors)
	var x operand
	kind := check.rawExpr(nil, &x, e, nil, false)
	check.exclude(&x, 1<<builtin|1<<typexpr)
	check.settle(&x)
	if r.each.Unused && kind != statement && x.isValid() {
		check.errorf(&x, UnusedExpr, "%s %s", &x, "is not used")
		x.invalidate()
	}
	if x.mode() == novalue {
		return
	}
	values := []*operand{&x}
	if t, ok := x.typ().(*Tuple); ok && x.isValid() {
		values = nil
		for _, v := range t.vars {
			values = append(values, &operand{mode_: value, expr: e, typ_: v.typ})
		}
	}
	check.addEach(r, nil, e, values)
}

// eachReturn checks a return statement in the body of a go for, whose function is not that around
// the loop.
func (check *Checker) eachReturn(r *lambdaResults, s *ast.ReturnStmt) {
	values := check.exprList(s.Results)
	if len(s.Results) == 0 {
		r.each.none = append(r.each.none, s)
		return
	}
	check.addEach(r, s, s.Results[0], values)
}

// addEach adds the values that the statement s, or the body if it is the expression e alone,
// gives for an element: its value, its error or both.
func (check *Checker) addEach(r *lambdaResults, s *ast.ReturnStmt, e ast.Expr, values []*operand) {
	for _, v := range values {
		check.settle(v)
		if !v.isValid() {
			r.failed = true
			return
		}
	}
	n := len(values)
	last := values[n-1]
	alone := n == 1 && last.isNil()
	hasError := !alone && isValid(last.typ()) && (isError(last.typ()) || n == 2 && last.isNil() && len(s.Results) == 2)
	if IsErrorEnum(last.typ()) && (n > 1 || r.each.tried || r.each.lost) {
		hasError = true // alone, it can be the value too, if something uses it
	}
	if n == 2 && !hasError && s != nil && len(s.Results) == 2 && isValid(last.typ()) && check.canAssign(last, universeError) {
		hasError = true // its type is one that implements error
	}
	if hasError {
		if last.isNil() {
			r.each.Fails = true
		} else {
			check.eachFails(last)
		}
		check.assignment(last, universeError, "return statement")
		r.failed = r.failed || !last.isValid()
		values = values[:n-1]
		if n == 1 && s != nil {
			if r.each.Errors == nil {
				r.each.Errors = make(map[*ast.ReturnStmt]bool)
			}
			r.each.Errors[s] = true
		}
	}
	switch {
	case alone:
		r.each.nils = append(r.each.nils, last)
	case len(values) > 1 && r.each.Unused && s == nil:
		// As those of a call that is a statement.
	case len(values) > 1:
		check.errorf(e, WrongResultCount, "each element of go for has one value, or one and an error, and not %d", n)
		r.failed = true
	case len(values) == 1 && isValid(values[0].typ()) && isError(values[0].typ()):
		check.errorf(values[0], WrongResultCount, "the value of an element of go for cannot be an error, which is that of the element")
		r.failed = true
	case len(values) == 1:
		r.each.values = append(r.each.values, values[0])
	case s != nil:
		// An error, which can come with no value even if other statements have one.
	}
}

// eachFails notes that what is at at gives the element an error, which the loop has to give to
// somebody.
func (check *Checker) eachFails(at positioner) {
	each := check.lambdaResults[check.sig].each
	each.Fails = true
	if each.lost && !each.reported {
		each.reported = true
		check.error(at, InvalidCall, "the error would be lost: put a ? after the body of go for, or give its error to a variable")
	}
}

// eachOf returns what is known of the body of a go for around, if it is in the same function, or
// nil.
func (check *Checker) eachOf() *eachBody {
	if r := check.lambdaResults[check.sig]; r != nil {
		return r.each
	}
	return nil
}

// goForResults gives sig the results of the body of e, once it is checked.
func (check *Checker) goForResults(e *ast.GoForExpr, sig *Signature, r *lambdaResults) {
	each := r.each
	if len(each.values) > 0 {
		each.values = append(each.values, each.nils...)
	} else if each.Fails {
		for _, v := range each.nils {
			check.assignment(v, universeError, "return statement")
		}
	} else if len(each.nils) > 0 {
		each.values = each.nils
	}
	var results []*Var
	if len(each.values) > 0 {
		info := &openExpr{expr: e.Body, values: each.values}
		if !r.failed && check.givesErrorAlone(each) {
			r.failed = true
		}
		typ := check.returnType(info, r.failed, "the body of go for")
		if typ == nil {
			r.failed = true
		} else {
			each.Elem = typ
			results = append(results, newVar(ResultVar, e.Body.Pos(), check.pkg, "", typ))
			for _, v := range each.values {
				check.assignment(v, typ, "return statement")
				r.failed = r.failed || !v.isValid()
			}
		}
		for _, at := range each.none {
			check.errorf(at, WrongResultCount, "the element has no value here, and others have one: return it")
		}
		body := ast.Stmt(&ast.ExprStmt{X: e.Body.X})
		if e.Body.Body != nil {
			body = e.Body.Body
		}
		if (e.Body.Body != nil || each.isStmt) && len(each.none) == 0 && e.Rbrace.IsValid() && !check.isTerminating(body, "") {
			check.error(atPos(e.Rbrace), MissingReturn, "missing return")
		}
	}
	if each.Fails {
		results = append(results, newVar(ResultVar, e.Body.Pos(), check.pkg, "", universeError))
	} else if !r.failed {
		for _, at := range each.errdefers {
			check.error(at, InvalidDefer, "cannot use errdefer in the body of a go for that never gives an error")
		}
	}
	sig.results = NewTuple(results...)
}

// givesErrorAlone reports the error of a return statement in the body of a go for that has only an
// error of a type that is not error itself, which is a value there, if others have a value of another
// type. It reports whether there is one.
func (check *Checker) givesErrorAlone(each *eachBody) bool {
	for _, v := range each.values {
		if isUntyped(v.typ()) || !check.canAssign(v, universeError) {
			continue
		}
		for _, other := range each.values {
			if isValid(other.typ()) && !check.canAssign(other, universeError) {
				check.errorf(v, MismatchedTypes, "%s is an error, and others give a value of type %s: return it after a value, or convert it to error", v, Default(other.typ()))
				return true
			}
		}
	}
	return false
}

// notShared reports an error if lhs, to which the source assigns, is a variable, or a part of
// one, that is not of an element in the body of a go for: all of them would do it at the same
// time. It reports whether it is not.
func (check *Checker) notShared(lhs ast.Expr) bool {
	e := ast.Unparen(lhs)
	for {
		sel, ok := e.(*ast.SelectorExpr)
		if !ok {
			break
		}
		if id, ok := sel.X.(*ast.Ident); ok {
			if _, ok := check.lookup(id.Name).(*PkgName); ok {
				if check.inEach(nil) {
					check.sharedVar(lhs, lhs)
					return false
				}
				return true
			}
		}
		if tv, ok := check.Types[sel.X]; !ok || check.throughPointer(sel, tv.Type) {
			return true
		}
		e = ast.Unparen(sel.X)
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return true
	}
	if v, ok := check.lookup(id.Name).(*Var); ok && check.inEach(v) {
		check.sharedVar(lhs, id)
		return false
	}
	return true
}

// throughPointer reports whether e, a field of a value of type T, is in what a pointer points to:
// the value, or a struct that it embeds.
func (check *Checker) throughPointer(e *ast.SelectorExpr, T Type) bool {
	_, index, _ := lookupFieldOrMethod(T, true, check.pkg, e.Sel.Name, false)
	for i := range index {
		u, _ := commonUnder(T, nil)
		s, ok := u.(*Struct)
		if !ok {
			return true
		}
		if i < len(index)-1 {
			T = s.fields[index[i]].typ
		}
	}
	return len(index) == 0
}

func (check *Checker) sharedVar(lhs, name ast.Expr) {
	check.errorf(lhs, UnassignableOperand, "cannot assign to %s in the body of go for: %s is not of the element, and all of them would do it at the same time", ExprString(lhs), ExprString(name))
}

// inEach reports whether the code is in the body of a go for, which can be that of a function
// around it, that does not have v. If it is nil, no body has it.
func (check *Checker) inEach(v *Var) bool {
	for s := check.scope; s != nil && (v == nil || s != v.parent); s = s.parent {
		if s.isEach {
			return true
		}
	}
	return false
}

// leavesEach reports the error of s, a break or continue that is not for a loop in the body of
// a go for, and reports whether it is there. A continue ends the element, if it is not in the
// block of an arm.
func (check *Checker) leavesEach(s *ast.BranchStmt) bool {
	each := check.eachOf()
	switch {
	case each == nil:
		return false
	case s.Tok == token.BREAK:
		check.error(s, MisplacedBreak, "break cannot end a go for, whose elements are all running: return an error for no other one to start")
	case check.arm != nil:
		check.error(s, MisplacedContinue, "continue cannot be in a block that gives an arm of match its value")
	default:
		each.none = append(each.none, s)
	}
	return true
}

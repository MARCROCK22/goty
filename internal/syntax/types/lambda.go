package types

import (
	"bytes"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks lambdas.
//
// The types of the parameters of a lambda, if it does not say them, and those of
// its results are the ones of the function type it is assigned to, as defined by
// the assignment method. So a lambda is an openExpr: its body is checked once
// that type is known. Where there is none, the types of the results are those of
// the values it returns.
//
// One that says the types of its parameters and those of its results is as a
// function literal.
//
// In a call of a generic function, the other arguments give the type parameters
// that the parameters of the lambda need, and then what it returns gives others:
// see inferLambdas.

// A lambda is what the checker knows of a lambda.
type lambda struct {
	expr     *ast.LambdaExpr
	env      environment // where it is
	scope    *Scope
	names    []*ast.Ident
	params   []*Var // without types, if it does not say them, until they are known
	typed    bool   // it says the types of its parameters
	variadic bool
	panics   bool // its body is a call of panic, which has no value
}

// lambdaExpr type-checks the parameters of a lambda, and its results if it says
// their types. The rest comes later.
func (check *Checker) lambdaExpr(x *operand, e *ast.LambdaExpr) {
	l := &lambda{expr: e, env: check.environment}
	l.typed = len(e.Params.List) == 0 || e.Params.List[0].Type != nil
	check.openScope(e, "lambda")
	check.scope.isFunc = true
	l.scope = check.scope
	if l.typed && e.Results != nil {
		check.typedLambda(x, l)
		check.closeScope()
		return
	}
	if l.typed {
		l.names, l.params, l.variadic = check.collectParams(ParamVar, e.Params)
	} else {
		for _, f := range e.Params.List {
			for _, name := range f.Names {
				l.names = append(l.names, name)
				l.params = append(l.params, newVar(ParamVar, name.Pos(), check.pkg, name.Name, nil))
			}
		}
	}
	check.closeScope()
	check.addOpenExpr(x, &openExpr{expr: e, lambda: l})
}

// typedLambda type-checks a lambda that says all its types, in its scope: see
// funcLit.
func (check *Checker) typedLambda(x *operand, l *lambda) {
	sig := &Signature{scope: l.scope}
	names, params, variadic := check.collectParams(ParamVar, l.expr.Params)
	resultNames, results, _ := check.collectParams(ResultVar, l.expr.Results)
	start := l.bodyPos()
	check.declareParams(names, params, start)
	check.declareParams(resultNames, results, start)
	sig.params, sig.results, sig.variadic = NewTuple(params...), NewTuple(results...), variadic
	l.panics = l.expr.X != nil && check.neverGoesOn(l.expr.X)
	if !check.conf.IgnoreFuncBodies {
		check.later(func() {
			check.funcBody(l.env.decl, "<lambda>", sig, l.block(true), l.env.iota)
		}).describef(l.expr, "lambda")
	}
	x.mode_ = value
	x.typ_ = sig
}

// bodyPos returns where the body of the lambda starts.
func (l *lambda) bodyPos() token.Pos {
	if l.expr.X != nil {
		return l.expr.X.Pos()
	}
	return l.expr.Body.Pos()
}

// decideLambda gives x, a lambda, its final type, that of a function that can be
// assigned to T. If T is nil or not the type of a function, the lambda decides
// by itself; if it is not valid, an error was reported. T can have the type
// parameters tparams, whose types are not known.
func (check *Checker) decideLambda(x *operand, info *openExpr, T Type, tparams []*TypeParam) {
	if !info.done {
		info.done = true
		if sig := check.lambdaType(info.lambda, T, tparams); sig != nil {
			info.typ = sig
		}
	}
	if info.typ == nil {
		x.invalidate()
		return
	}
	x.mode_ = value
	x.typ_ = info.typ
	check.recordOpenExpr(x.expr, info.typ)
	check.recordOpenExpr(info.expr, info.typ)
}

// lambdaType type-checks a lambda that is assigned to T: see decideLambda. It
// returns nil if there is an error that leaves the lambda without a type.
func (check *Checker) lambdaType(l *lambda, T Type, tparams []*TypeParam) *Signature {
	var want *Signature
	if T != nil && isValid(T) {
		want = signatureOf(T)
	}
	if check.Lambdas != nil && want != nil {
		check.Lambdas[l.expr] = want
	}
	ok := true
	if !l.typed {
		ok = check.giveParams(l, T, want)
	}

	// The body belongs to the place of the lambda, not to this one.
	defer func(env environment) { check.environment = env }(check.environment)
	check.environment = l.env
	check.scope = l.scope
	check.declareParams(l.names, l.params, l.bodyPos())
	l.panics = l.expr.X != nil && check.neverGoesOn(l.expr.X)
	check.scope = l.env.scope

	sig := &Signature{scope: l.scope, params: NewTuple(l.params...), variadic: l.variadic}
	if want == nil || isParameterized(tparams, want.results) {
		if !check.inferResults(l, sig, want, tparams, T != nil && !isValid(T)) {
			return nil
		}
	} else {
		if want != nil {
			var results []*Var
			for _, v := range want.results.list() {
				results = append(results, newVar(ResultVar, v.pos, v.pkg, "", v.typ))
			}
			sig.results = NewTuple(results...)
		}
		if !check.conf.IgnoreFuncBodies {
			// As that of a function literal: see funcLit.
			env := check.environment
			check.later(func() {
				check.funcBody(env.decl, "<lambda>", sig, l.block(sig.results.Len() > 0), env.iota)
			}).describef(l.expr, "lambda")
		}
	}
	if !ok {
		return nil
	}
	return sig
}

// signatureOf returns the function type that a variable of type T holds, or nil.
func signatureOf(T Type) *Signature {
	u, _ := commonUnder(T, nil)
	sig, _ := u.(*Signature)
	return sig
}

// list returns the variables of t, which can be nil.
func (t *Tuple) list() []*Var {
	if t == nil {
		return nil
	}
	return t.vars
}

// block returns the body of the lambda as that of a function. returns tells
// whether the function has results.
func (l *lambda) block(returns bool) *ast.BlockStmt {
	e := l.expr
	if e.Body != nil {
		return e.Body
	}
	var s ast.Stmt = &ast.ExprStmt{X: e.X}
	if returns && !l.panics {
		s = &ast.ReturnStmt{Return: e.X.Pos(), Results: []ast.Expr{e.X}}
	}
	return &ast.BlockStmt{Lbrace: e.X.Pos(), List: []ast.Stmt{s}, Rbrace: e.X.End()}
}

// giveParams gives the parameters of the lambda, which does not say their types,
// those of want, the function type of T. It reports whether it can.
func (check *Checker) giveParams(l *lambda, T Type, want *Signature) bool {
	ok := true
	switch {
	case want != nil:
		l.variadic = want.variadic
		if n := want.params.Len(); n != len(l.params) {
			what := "parameters"
			if len(l.params) == 1 {
				what = "parameter"
			}
			hint := ""
			if len(l.params) < n {
				hint = " (use _ for one that is not necessary)"
			}
			check.errorf(l.expr, WrongArgCount, "the lambda has %d %s, but %s has %d%s", len(l.params), what, T, n, hint)
			ok = false
		}
	case T != nil && !isValid(T):
		ok = false // an error was reported
	case T != nil && !isInterfaceOrParam(T):
		check.errorf(l.expr, IncompatibleAssign, "cannot use %s, a function, as %s value", ast.Expr(l.expr), T)
		ok = false
	default:
		check.cannotInferParam(l)
		ok = false
	}
	for i, v := range l.params {
		v.typ = Typ[Invalid]
		if want != nil && i < want.params.Len() {
			v.typ = want.params.vars[i].typ
		}
	}
	return ok
}

func isInterfaceOrParam(T Type) bool { return isTypeParam(T) || IsInterface(T) }

// cannotInferParam reports that nothing gives a lambda the types of its
// parameters.
func (check *Checker) cannotInferParam(l *lambda) {
	var names []string
	first := l.names[0]
	for _, name := range l.names {
		names = append(names, name.Name)
		if first.Name == "_" {
			first = name
		}
	}
	body := "{…}"
	if l.expr.X != nil {
		body = ExprString(l.expr.X)
	}
	check.errorf(first, CannotInferTypeArgs, "cannot infer the type of %s: write it, as in (%s int) => %s", first.Name, strings.Join(names, ", "), body)
}

// The results.

// lambdaResults is what the checker learns of the results of a lambda while it
// checks its body.
type lambdaResults struct {
	want    []*Var       // those of the type it is assigned to, or nil if there is none
	counted bool         // want tells how many there are
	tparams []*TypeParam // the ones in want whose types are not known
	stmts   []ast.Stmt   // the return statements
	values  [][]*operand // what each one returns
	failed  bool         // an error was reported
	quiet   bool         // because of another error, they can have no types
	each    *eachBody    // if it is the body of a go for, or nil: the rest is not used then, but failed
}

// knows reports whether the type of the result i is known.
func (r *lambdaResults) knows(i int) bool {
	return r.counted && i < len(r.want) && !isParameterized(r.tparams, r.want[i].typ)
}

// mayFail reports whether the last result, whose type is not known, can be an error or one of an enum
// of errors: its type is such an enum, or a type parameter for errors of any type.
func (r *lambdaResults) mayFail() bool {
	n := len(r.want)
	if !r.counted || n == 0 || r.knows(n-1) {
		return false
	}
	t := r.want[n-1].typ
	if isTypeParam(t) {
		constraint := t.Underlying().(*Interface)
		return Implements(constraint, universeError.Underlying().(*Interface)) && !constraint.typeSet().hasTerms()
	}
	return IsErrorEnum(t)
}

// inferResults checks the body of a lambda, whose type but for the results is
// sig, and gives sig the results: those of want if it knows them, and otherwise
// the ones of the values that the lambda returns. It reports whether it can. If
// quiet is set, there is an error already that can be why it cannot.
func (check *Checker) inferResults(l *lambda, sig, want *Signature, tparams []*TypeParam, quiet bool) bool {
	r := &lambdaResults{tparams: tparams, quiet: quiet}
	if want != nil {
		r.counted = true
		var results []*Var
		for i, v := range want.results.list() {
			r.want = append(r.want, v)
			result := newVar(ResultVar, v.pos, v.pkg, "", Typ[Invalid])
			if r.knows(i) {
				result.typ = v.typ
			}
			results = append(results, result)
		}
		sig.results = NewTuple(results...)
	}

	// As in funcBody.
	defer func(env environment, indent int) {
		check.environment, check.indent = env, indent
	}(check.environment, check.indent)
	check.environment = environment{decl: check.decl, scope: sig.scope, version: check.version, iota: check.iota, sig: sig}
	check.indent = 0
	if check.lambdaResults == nil {
		check.lambdaResults = make(map[*Signature]*lambdaResults)
	}
	check.lambdaResults[sig] = r
	defer delete(check.lambdaResults, sig)

	if l.expr.Body != nil {
		check.stmtList(isBody, l.expr.Body.List)
		if check.hasLabel {
			check.labels(l.expr.Body)
		}
	} else {
		check.lambdaValue(l, r)
	}
	check.giveResults(l, sig, r)
	if l.expr.Body != nil && l.expr.Body.Rbrace.IsValid() && sig.results.Len() > 0 && !check.isTerminating(l.expr.Body, "") {
		check.error(atPos(l.expr.Body.Rbrace), MissingReturn, "missing return")
	}
	check.usage(sig.scope)
	return !r.failed
}

// lambdaValue checks the value of a lambda that is an expression.
func (check *Checker) lambdaValue(l *lambda, r *lambdaResults) {
	e := l.expr.X
	if l.panics {
		check.stmt(0, &ast.ExprStmt{X: e})
		return
	}
	s := &ast.ReturnStmt{Return: e.Pos(), Results: []ast.Expr{e}}
	defer check.finishStmt(len(check.delayed), len(check.openExprList), check.errors)
	if r.counted {
		check.lambdaReturn(r, s)
		return
	}
	var x operand
	check.rawExpr(nil, &x, e, nil, false)
	if x.mode() == novalue {
		return // the lambda has no results
	}
	check.exclude(&x, 1<<builtin|1<<typexpr)
	values := []*operand{&x}
	if t, ok := x.typ().(*Tuple); ok && x.isValid() {
		values = nil
		for _, v := range t.vars {
			values = append(values, &operand{mode_: value, expr: e, typ_: v.typ})
		}
	}
	check.addReturn(r, s, values)
}

// lambdaReturn checks a return statement of a lambda the types of whose results
// are not known.
func (check *Checker) lambdaReturn(r *lambdaResults, s *ast.ReturnStmt) {
	values := check.exprList(s.Results)
	if r.counted && len(values) != len(r.want) {
		if !slices.ContainsFunc(values, func(v *operand) bool { return !v.isValid() }) {
			check.returnError(s, r.want, values)
		}
		r.failed = true
		r.quiet = true
		return
	}
	check.addReturn(r, s, values)
}

func (check *Checker) addReturn(r *lambdaResults, s ast.Stmt, values []*operand) {
	for i, v := range values {
		switch info := check.openExprOf(v.expr); {
		case r.knows(i):
			check.assignment(v, r.want[i].typ, "return statement")
		case r.counted && info != nil && info.lambda != nil:
			check.decideLambda(v, info, r.want[i].typ, r.tparams)
		default:
			check.settle(v)
		}
		r.failed = r.failed || !v.isValid()
	}
	r.stmts = append(r.stmts, s)
	r.values = append(r.values, values)
}

// giveResults gives sig the types of its results that r does not know, from the
// values that the lambda returns.
func (check *Checker) giveResults(l *lambda, sig *Signature, r *lambdaResults) {
	if !r.counted {
		var results []*Var
		for i, values := range r.values {
			if i > 0 && len(values) != len(r.values[0]) {
				err := check.newError(WrongResultCount)
				err.addf(r.stmts[i], "the return statements of the lambda have a different number of values: %d and %d", len(r.values[0]), len(values))
				err.report()
				r.failed = true
				return
			}
		}
		if len(r.values) > 0 {
			for range r.values[0] {
				results = append(results, newVar(ResultVar, l.expr.Pos(), check.pkg, "", Typ[Invalid]))
			}
		}
		sig.results = NewTuple(results...)
	}
	for i, result := range sig.results.list() {
		if r.knows(i) {
			continue
		}
		info := &openExpr{expr: l.expr}
		for _, values := range r.values {
			info.values = append(info.values, values[i])
		}
		typ := check.returnType(info, r.quiet, "the lambda")
		if typ == nil {
			r.failed = true
			continue
		}
		result.typ = typ
		for _, v := range info.values {
			check.assignment(v, typ, "return statement")
			r.failed = r.failed || !v.isValid()
		}
	}
}

// returnType returns the type that the values of info, those of a result of a
// lambda or of what has the given name, give it. If there is none, it reports the
// error, unless quiet is set, and returns nil.
func (check *Checker) returnType(info *openExpr, quiet bool, name string) Type {
	if slices.ContainsFunc(info.values, func(v *operand) bool { return !v.isValid() }) {
		return nil // an error was reported
	}
	if quiet {
		if typ := check.commonType(info.leaves(check, nil)); typ != nil && typ != Typ[UntypedNil] {
			return Default(typ)
		}
		return nil
	}
	if len(info.values) == 0 { // the lambda never returns
		check.errorf(info.expr, CannotInferTypeArgs, "cannot infer the type that %s returns, because it never does", name)
		return nil
	}
	leaves := info.leaves(check, nil)
	switch typ := check.commonType(leaves); {
	case typ == nil:
		if len(leaves) == 0 || slices.ContainsFunc(leaves, check.hasNoType) {
			return nil // an error was reported, or will be
		}
		first, other := leaves[0], leaves[0]
		for _, v := range leaves[1:] {
			if check.commonType([]*operand{first, v}) == nil {
				other = v
				break
			}
		}
		if first == other {
			return nil
		}
		check.errorf(other.expr, MismatchedTypes, "%s returns values of different types: %s and %s", name, check.kindOfBranch(first), check.kindOfBranch(other))
		return nil
	case typ == Typ[UntypedNil]:
		check.errorf(leaves[0], UntypedNilUse, "cannot infer the type that %s returns from nil", name)
		return nil
	default:
		return Default(typ)
	}
}

// Where nothing gives a lambda a type.

// settle gives x, if it is an expression that has no type because of the lambdas
// in it, the type that it has by itself.
func (check *Checker) settle(x *operand) {
	info := check.openExprOf(x.expr)
	if info == nil || !x.isValid() || !info.hasLambdas(check) {
		return
	}
	if info.lambda != nil {
		check.decideLambda(x, info, nil, nil)
		return
	}
	if info.hasBranches() {
		leaves := info.leaves(check, nil)
		lambdas := func(f func(v *operand, info *openExpr)) {
			for _, v := range leaves {
				if inner := check.openExprOf(v.expr); inner != nil && inner.lambda != nil {
					f(v, inner)
				}
			}
		}
		if info.typ == nil {
			// Those that say the types of their parameters can give the others theirs.
			lambdas(func(v *operand, inner *openExpr) {
				if inner.lambda.typed {
					check.decideLambda(v, inner, nil, nil)
				}
			})
			info.typ = check.commonType(leaves)
		}
		if info.typ != nil {
			x.typ_ = info.typ
			lambdas(func(v *operand, inner *openExpr) { check.decideLambda(v, inner, info.typ, nil) })
			return
		}
	}
	for _, v := range info.values {
		check.settle(v)
		if !v.isValid() { // an error was reported
			info.markDone(check)
			x.invalidate()
			return
		}
	}
	if info.variant != nil {
		info.typ = check.inferVariant(info, check.newError(CannotInferTypeArgs))
	} else {
		info.typ = check.commonType(info.leaves(check, nil))
	}
	if info.typ != nil {
		x.typ_ = info.typ
	}
}

// hasLambdas reports whether a lambda without a type is one of the values of
// the expression, or of one of those.
func (info *openExpr) hasLambdas(check *Checker) bool {
	if info.lambda != nil {
		return !info.done
	}
	return !info.done && slices.ContainsFunc(info.values, func(v *operand) bool {
		inner := check.openExprOf(v.expr)
		return inner != nil && inner.hasLambdas(check)
	})
}

// finishStmt is called at the end of a statement, with the number of delayed
// actions, expressions and errors that there were before it. It gives a type to
// the lambdas that nothing in the statement has given one.
func (check *Checker) finishStmt(delayed, exprs, errors int) {
	// If there are errors in the statement, that can be why they have none.
	check.finishLambdas(exprs, check.errors > errors)
	// The statement can be in an if expression for the length of an array, in the
	// declaration of a type that the actions need complete.
	if !slices.ContainsFunc(check.objPath, func(obj Object) bool { _, ok := obj.(*TypeName); return ok }) {
		check.processDelayed(delayed)
	}
}

// finishLambdas gives a type to the lambdas without one among the expressions
// from the given one on. failed tells whether an error was reported that can be
// why they have none.
func (check *Checker) finishLambdas(from int, failed bool) {
	for from < len(check.openExprList) {
		exprs := check.openExprList[from:]
		from = len(check.openExprList) // there can be more lambdas in them
		// An expression comes after the ones in its branches or its data.
		for _, info := range slices.Backward(exprs) {
			if check.openExprs[info.expr] != info {
				continue
			}
			x := operand{mode_: value, expr: info.expr, typ_: Typ[Invalid]}
			if failed && info.lambda != nil && !info.done {
				check.decideLambda(&x, info, Typ[Invalid], nil)
			} else if !failed {
				check.settle(&x)
			}
		}
	}
}

// Calls of generic functions.

// inferLambdas gives a type to the lambdas among the arguments of a call of a
// generic function, with type parameters tparams and the type arguments targs,
// which can be nil. A lambda has to wait for the arguments that give the types of
// its parameters. What it returns can give other type arguments.
func (check *Checker) inferLambdas(call *ast.CallExpr, tparams []*TypeParam, targs []Type, params *Tuple, args []*operand) {
	type argument struct {
		index int
		x     *operand // the lambda, which can be a branch of the argument
		info  *openExpr
	}
	var lambdas []argument
	for i, arg := range args {
		info := check.openExprOf(arg.expr)
		if info == nil || !info.hasLambdas(check) {
			continue
		}
		values := []*operand{arg}
		if info.lambda == nil {
			values = info.leaves(check, nil)
		}
		for _, v := range values {
			if inner := check.openExprOf(v.expr); inner != nil && inner.lambda != nil && !inner.done {
				lambdas = append(lambdas, argument{i, v, inner})
			}
		}
	}
	if lambdas == nil {
		return
	}

	// refresh gives the arguments with branches the type of those.
	refresh := func() {
		for _, arg := range args {
			info := check.openExprOf(arg.expr)
			if info == nil || info.done || info.typ != nil || info.variant != nil || info.lambda != nil || info.hasLambdas(check) {
				continue
			}
			if info.typ = check.commonType(info.leaves(check, nil)); info.typ != nil {
				arg.typ_ = info.typ
			}
		}
	}

	untyped := false // use the untyped constants, which count last
	for len(lambdas) > 0 {
		known := check.inferSome(call, tparams, targs, params, args, untyped)
		if known == nil {
			break // infer will report the error
		}
		next := slices.IndexFunc(lambdas, func(a argument) bool {
			T := check.partialType(params.At(a.index).typ, tparams, known)
			sig := signatureOf(T)
			if sig == nil || !a.info.lambda.typed && isParameterized(tparams, sig.params) {
				return false
			}
			check.decideLambda(a.x, a.info, T, tparams)
			return true
		})
		if next >= 0 {
			lambdas = slices.Delete(lambdas, next, next+1)
			refresh()
		} else if !untyped {
			untyped = true
		} else {
			break
		}
	}
	// If an argument has an error, that can be why they have none.
	failed := slices.ContainsFunc(args, func(arg *operand) bool {
		return !arg.isValid() || !isValid(arg.typ()) && check.openExprOf(arg.expr) == nil
	})
	for _, a := range lambdas {
		T := params.At(a.index).typ
		if failed { // the rest of the type is still good to know
			known := slices.Clone(check.inferSome(call, tparams, targs, params, args, true))
			if known == nil {
				known = make([]Type, len(tparams))
			}
			for i, t := range known {
				if t == nil {
					known[i] = Typ[Invalid]
				}
			}
			T = check.partialType(T, tparams, known)
		} else if _, ok := T.(*TypeParam); ok || signatureOf(T) != nil {
			T = nil
		}
		check.decideLambda(a.x, a.info, T, nil)
	}
	refresh()
}

// partialType returns the type T with the known type arguments. A type parameter
// without one is the function type in its constraint, if there is one.
func (check *Checker) partialType(T Type, tparams []*TypeParam, known []Type) Type {
	smap := makeSubstMap(tparams, known)
	if t, ok := T.(*TypeParam); ok {
		if i := slices.Index(tparams, t); i >= 0 && known[i] == nil {
			if core, _ := coreTerm(t); core != nil {
				T = core.typ
			}
		}
	}
	return check.subst(nopos, T, smap, nil, check.context())
}

// inferSome is like infer, for the type arguments that the arguments with a type
// give, and those that are untyped constants if untyped is set. The others are
// nil. It returns nil if there is an error, which infer would report.
func (check *Checker) inferSome(call *ast.CallExpr, tparams []*TypeParam, targs []Type, params *Tuple, args []*operand, untyped bool) []Type {
	var vars []*Var
	var known []*operand
	for i, arg := range args {
		if arg.isValid() && isValid(arg.typ()) && !check.hasNoType(arg) && (untyped || isTyped(arg.typ())) {
			vars = append(vars, params.At(i))
			known = append(known, arg)
		}
	}
	err := check.newError(CannotInferTypeArgs)
	err.partial = true
	return check.infer(call, tparams, targs, NewTuple(vars...), known, false, err)
}

// giveLambdas gives the lambdas among the arguments of a call with a wrong number
// of them the types of the parameters, if they are known, so that the editor
// knows what their bodies are about while somebody writes the call.
func (check *Checker) giveLambdas(call *ast.CallExpr, sig *Signature, targs []Type, args []*operand) {
	if !slices.ContainsFunc(args, func(arg *operand) bool {
		info := check.openExprOf(arg.expr)
		return info != nil && info.lambda != nil
	}) {
		return
	}
	n := min(len(args), sig.params.Len())
	params := NewTuple(sig.params.list()[:n]...)
	tparams := sig.TypeParams().list()
	var known []Type
	if len(tparams) > 0 && n > 0 {
		known = check.inferSome(call, tparams, targs, params, args[:n], true)
	}
	for i, arg := range args[:n] {
		info := check.openExprOf(arg.expr)
		if info == nil || info.lambda == nil || info.done {
			continue
		}
		typ := params.At(i).typ
		if known != nil {
			typ = check.partialType(typ, tparams, known)
		}
		if want := signatureOf(typ); want != nil && (info.lambda.typed || !isParameterized(tparams, want.params)) {
			check.decideLambda(arg, info, typ, tparams)
		}
	}
}

// writeLambda writes the lambda x to buf: see WriteExpr.
func writeLambda(buf *bytes.Buffer, x *ast.LambdaExpr) {
	if x.Params.Opening.IsValid() {
		buf.WriteByte('(')
	}
	writeFields(buf, x.Params)
	if x.Params.Opening.IsValid() {
		buf.WriteByte(')')
	}
	if r := x.Results; r != nil {
		buf.WriteByte(' ')
		if one := len(r.List) == 1 && r.List[0].Names == nil; one {
			WriteExpr(buf, r.List[0].Type)
		} else {
			buf.WriteByte('(')
			writeFields(buf, r)
			buf.WriteByte(')')
		}
	}
	buf.WriteString(" => ")
	if x.X != nil {
		WriteExpr(buf, x.X)
	} else {
		buf.WriteString("{…}")
	}
}

// writeFields writes the parameters or results of a lambda to buf.
func writeFields(buf *bytes.Buffer, list *ast.FieldList) {
	for i, f := range list.List {
		if i > 0 {
			buf.WriteString(", ")
		}
		for j, name := range f.Names {
			if j > 0 {
				buf.WriteString(", ")
			}
			buf.WriteString(name.Name)
		}
		if f.Type != nil {
			if f.Names != nil {
				buf.WriteByte(' ')
			}
			WriteExpr(buf, f.Type)
		}
	}
}

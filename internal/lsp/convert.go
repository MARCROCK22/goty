package lsp

import (
	"bytes"
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// The change of
//
//	x, err := f()
//	if err != nil {
//		return 0, fmt.Errorf("context: %w", err)
//	}
//
// to
//
//	x := f()? "context"
//
// and that of a check of an error that is already in a variable, or in a field, to err?.
//
// It is offered only if the code goes on doing the same. For example, the call stays in its
// statement, with the "?" after the variable, if it gives a field of a variable its value,
// because the field keeps the one that it has if there is an error.

// An errorCheck is code that could be a call, or another value, with a "?".
type errorCheck struct {
	list   []ast.Stmt      // the statements among which it is
	assign *ast.AssignStmt // of the results of the call; or nil if the error is not for this check alone
	call   ast.Expr        // the call, perhaps in parentheses, or the error
	check  *ast.IfStmt     // the assignment is its init statement, or the statement before
	ret    *ast.ReturnStmt // of the error
	stack  []ast.Node      // what there is around, from the file to the innermost
}

// findErrorCheck returns the error check in the code from start to end, by its
// form alone.
func findErrorCheck(file *ast.File, start, end token.Pos) *errorCheck {
	var found *errorCheck
	ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
		if n != file && (end < n.Pos() || n.End() < start) {
			return false
		}
		for i, s := range stmtList(n) {
			check, ok := s.(*ast.IfStmt)
			if !ok {
				continue
			}
			c := &errorCheck{list: stmtList(n), check: check}
			from := check.Pos()
			if check.Init != nil {
				c.assign, _ = check.Init.(*ast.AssignStmt)
			} else if i > 0 {
				c.assign, _ = c.list[i-1].(*ast.AssignStmt)
				from = c.list[i-1].Pos()
			}
			switch {
			case from <= start && end <= check.End() && c.assign != nil && c.complete():
			case check.Pos() <= start && end <= check.End() && check.Init == nil && c.completeValue():
			default:
				continue
			}
			c.stack = append(slices.Clone(stack), n)
			found = c
		}
		return true
	})
	return found
}

func stmtList(n ast.Node) []ast.Stmt {
	switch n := n.(type) {
	case *ast.BlockStmt:
		return n.List
	case *ast.CaseClause:
		return n.Body
	case *ast.CommClause:
		return n.Body
	}
	return nil
}

// complete looks at the statements of c, and reports whether they have the form
// of an error check.
func (c *errorCheck) complete() bool {
	x := c.checked()
	if x == nil || len(c.assign.Rhs) != 1 {
		return false
	}
	c.call = c.assign.Rhs[0]
	switch v := ast.Unparen(c.call).(type) {
	case *ast.CallExpr:
	case *ast.UnaryExpr:
		if v.Op != token.ARROW || len(c.assign.Lhs) != 1 {
			return false
		}
	case *ast.IndexExpr, *ast.TypeAssertExpr:
		if len(c.assign.Lhs) != 1 {
			return false
		}
	default:
		return false
	}
	err, ok := c.err().(*ast.Ident)
	if x, isIdent := x.(*ast.Ident); !ok || !isIdent || x.Name != err.Name {
		return false
	}
	return (c.assign.Tok == token.DEFINE || c.assign.Tok == token.ASSIGN) && !c.assign.Coalesce
}

// completeValue is complete for an error that is in a variable or in a field, without the
// statement that stores it there.
func (c *errorCheck) completeValue() bool {
	x := c.checked()
	for e := x; ; {
		switch v := e.(type) {
		case *ast.Ident:
			c.assign, c.call = nil, x
			return true
		case *ast.SelectorExpr:
			e = v.X
		default:
			return false
		}
	}
}

// checked returns what the if statement of c compares with nil, if its block only returns
// something, or nil.
func (c *errorCheck) checked() ast.Expr {
	cond, ok := c.check.Cond.(*ast.BinaryExpr)
	if !ok || cond.Op != token.NEQ || c.check.Else != nil || len(c.check.Body.List) != 1 {
		return nil
	}
	if y, ok := cond.Y.(*ast.Ident); !ok || y.Name != "nil" {
		return nil
	}
	if c.ret, ok = c.check.Body.List[0].(*ast.ReturnStmt); !ok || len(c.ret.Results) == 0 {
		return nil
	}
	return cond.X
}

// err returns what the assignment stores the error in, or the error.
func (c *errorCheck) err() ast.Expr {
	if c.assign == nil {
		return c.call
	}
	return c.assign.Lhs[len(c.assign.Lhs)-1]
}

// others returns what the assignment stores the other results of the call in.
func (c *errorCheck) others() []ast.Expr {
	if c.assign == nil {
		return nil
	}
	return c.assign.Lhs[:len(c.assign.Lhs)-1]
}

// An offsetEdit replaces the bytes from start to end.
type offsetEdit struct {
	start, end int
	text       string
}

// convert returns the edits that put a "?" in the place of the error check, or
// nil if it would not be the same.
func (c *errorCheck) convert(file *token.File, src []byte, t *transpile.Types) []offsetEdit {
	if c.assign != nil {
		if edits := c.convertCall(file, src, t); edits != nil || c.check.Init != nil {
			return edits
		}
		if value := *c; value.completeValue() {
			return value.convertValue(file, src, t)
		}
		return nil
	}
	return c.convertValue(file, src, t)
}

// convertValue is convert for an error that is in a variable or in a field.
func (c *errorCheck) convertValue(file *token.File, src []byte, t *transpile.Types) []offsetEdit {
	info := t.Info
	if !isFailure(info.TypeOf(c.call)) || c.inValue(info) || !c.returnsZeros(info) {
		return nil
	}
	source := func(n ast.Node) string { return string(src[file.Offset(n.Pos()):file.Offset(n.End())]) }
	start, end := file.Offset(c.check.Pos()), file.Offset(c.check.End())
	if hasComment(src[start:end]) {
		return nil
	}
	x, context, wraps := source(c.call), "", false
	if id, ok := c.call.(*ast.Ident); ok {
		err, ok := info.ObjectOf(id).(*types.Var)
		if !ok {
			return nil
		}
		if context, ok = c.context(info, file, src, err); !ok {
			if !uses(info, c.ret.Results[len(c.ret.Results)-1], err) {
				return nil // it reads better as it is
			}
			if context, ok = c.wrapper(info, file, src, err); !ok {
				return nil
			}
			wraps = true
		}
	} else if source(c.ret.Results[len(c.ret.Results)-1]) != x {
		return nil
	}
	if !c.canReturn(file, t, info.TypeOf(c.call), context, wraps) {
		return nil
	}
	return c.withoutImport([]offsetEdit{{start, end, x + "?" + context}}, context, wraps, info, file, src)
}

// convertCall is convert for what the statement before stores in a variable.
func (c *errorCheck) convertCall(file *token.File, src []byte, t *transpile.Types) []offsetEdit {
	info := t.Info
	err, ok := info.ObjectOf(c.err().(*ast.Ident)).(*types.Var)
	if !ok || !isFailure(err.Type()) || err.Parent() == t.Pkg.Scope() || err.Parent() == types.Universe ||
		!c.callReturnsError(info) || c.inValue(info) || !c.returnsZeros(info) || !c.canDrop(info, err) {
		return nil
	}
	context, ok := c.context(info, file, src, err)
	wraps := false
	if !ok {
		if context, ok = c.wrapper(info, file, src, err); !ok {
			return nil
		}
		wraps = true
	}
	if !c.canReturn(file, t, err.Type(), context, wraps) {
		return nil
	}

	off := file.Offset
	start := off(c.assign.Pos())
	if c.check.Init != nil {
		start = off(c.check.Pos())
	}
	callStart, callEnd := off(c.call.Pos()), off(c.call.End())
	rest, end := callEnd, off(c.check.End())
	if c.check.Init == nil {
		// A comment in the line of the call stays there.
		line, _, _ := strings.Cut(string(src[callEnd:off(c.check.Pos())]), "\n")
		if strings.HasPrefix(strings.TrimSpace(line), "//") {
			rest += len(strings.TrimRight(line, " \t\r"))
		}
	}
	if hasComment(src[start:callStart]) || hasComment(src[rest:end]) {
		return nil
	}

	left, tok, isNew := []string{}, token.ASSIGN, false
	for _, v := range c.others() {
		if !c.canKeep(info, v) {
			return nil
		}
		id, ok := v.(*ast.Ident)
		if !ok || id.Name != "_" {
			isNew = true
		}
		if ok && info.Defs[id] != nil && id.Name != "_" {
			tok = token.DEFINE
		}
		left = append(left, string(src[off(v.Pos()):off(v.End())]))
	}
	text := ""
	switch {
	case !isNew:
	case c.check.Init != nil && tok == token.DEFINE:
		return nil // the variables are for the if statement
	default:
		text = strings.Join(left, ", ") + " " + tok.String() + " "
	}
	try := "?" + context
	if u, ok := c.call.(*ast.UnaryExpr); ok { // <-errs? is another thing
		if text += "("; hasComment(src[off(u.Pos()):callEnd]) {
			return nil
		}
		try = ")" + try
	}
	edits := []offsetEdit{{start, callStart, text}, {callEnd, callEnd, try}, {rest, end, ""}}
	if rest == callEnd {
		edits = append(edits[:1], offsetEdit{rest, end, try})
	}
	return c.withoutImport(edits, context, wraps, info, file, src)
}

// withoutImport returns edits, which put context in the place of what the return statement
// does, and the one that removes the import of fmt if nothing else uses it. wraps tells
// whether the context is a function, with all that there is in the statement.
func (c *errorCheck) withoutImport(edits []offsetEdit, context string, wraps bool, info *types.Info, file *token.File, src []byte) []offsetEdit {
	if call, ok := ast.Unparen(c.ret.Results[len(c.ret.Results)-1]).(*ast.CallExpr); ok && !wraps {
		name := call.Fun.(*ast.SelectorExpr).X.(*ast.Ident)
		drop, ok := unusedImport(c.stack[0].(*ast.File), name, info, file, src)
		if ok && !strings.HasPrefix(context, " "+name.Name+".") {
			edits = slices.Insert(edits, 0, drop)
		}
	}
	return edits
}

func isErrorType(t types.Type) bool {
	return t != nil && types.Identical(t, types.Universe.Lookup("error").Type())
}

// isFailure reports whether t is what "?" takes: error, or an enum of errors.
func isFailure(t types.Type) bool { return isErrorType(t) || types.IsErrorEnum(t) }

// canReturn reports whether the function around, which returns an error, can return what a "?" gives
// for one of type typ: the error, or another one if there is a context. wraps tells whether that is a
// function, whose parameter is of type error whatever typ is.
func (c *errorCheck) canReturn(file *token.File, t *transpile.Types, typ types.Type, context string, wraps bool) bool {
	results := c.results(t.Info)
	result := results[len(results)-1]
	switch {
	case wraps:
		return isErrorType(typ) || strings.HasPrefix(context, " _ ") || c.takesError(file, t, result)
	case context != "":
		return isErrorType(result)
	}
	return isErrorType(result) || types.Identical(typ, result)
}

// takesError reports whether the value of the return statement for the error, whose type is an enum of
// errors, is the same in a lambda whose parameter is an error. result is the type of what the function
// returns.
//
// The code can only pass the error on, or call its method: a match and an is, for example, look for the
// errors inside of an error, and not in the ones of an enum. Nothing else can have another type.
func (c *errorCheck) takesError(file *token.File, t *transpile.Types, result types.Type) bool {
	x := c.ret.Results[len(c.ret.Results)-1]
	obj := t.Info.ObjectOf(ast.Unparen(c.err()).(*ast.Ident))
	uses, passed := make(map[*ast.Ident]bool), 0
	isUse := func(e ast.Expr) bool {
		id, ok := ast.Unparen(e).(*ast.Ident)
		return ok && t.Info.Uses[id] == obj
	}
	pass := func(list ...ast.Expr) {
		for _, e := range list {
			if isUse(e) {
				passed++
			}
		}
	}
	ast.Inspect(x, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if isUse(n) {
				uses[n] = true
			}
		case *ast.CallExpr:
			pass(n.Args...)
		case *ast.CompositeLit:
			pass(n.Elts...)
		case *ast.KeyValueExpr:
			pass(n.Value)
		case *ast.StringExpr:
			for _, v := range n.Values {
				pass(v.X)
			}
		case *ast.SelectorExpr:
			pass(n.X)
		}
		return true
	})
	if passed != len(uses) {
		return false
	}
	name := &ast.Ident{NamePos: x.Pos(), Name: ast.Unparen(c.err()).(*ast.Ident).Name}
	lambda := &ast.LambdaExpr{
		Params: &ast.FieldList{Opening: x.Pos(), List: []*ast.Field{{Names: []*ast.Ident{name}, Type: &ast.Ident{NamePos: x.Pos(), Name: "error"}}}, Closing: x.Pos()},
		Arrow:  x.Pos(),
		X:      x,
	}
	fset := token.NewFileSet()
	fset.AddExistingFiles(file)
	info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	if types.CheckExpr(fset, t.Pkg, x.End(), lambda, info) != nil {
		return false
	}
	sig, _ := info.TypeOf(lambda).(*types.Signature)
	if sig == nil || sig.Results().Len() != 1 || !types.AssignableTo(sig.Results().At(0).Type(), result) {
		return false
	}
	same := true
	ast.Inspect(x, func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return same
		}
		if isUse(e) {
			return false
		}
		before, after := t.Info.Types[e].Type, info.Types[e].Type
		same = same && (before == nil) == (after == nil) && (before == nil || types.Identical(before, after))
		return same
	})
	return same
}

// callReturnsError reports whether the last result of the call is an error, as
// "?" wants it, or whether what is there instead is one.
func (c *errorCheck) callReturnsError(info *types.Info) bool {
	call, ok := ast.Unparen(c.call).(*ast.CallExpr)
	if !ok {
		return isFailure(info.TypeOf(c.call))
	}
	if fun, ok := info.Types[call.Fun]; !ok || fun.IsType() {
		return false
	}
	switch t := info.TypeOf(c.call).(type) {
	case *types.Tuple:
		return t.Len() == len(c.assign.Lhs) && isFailure(t.At(t.Len()-1).Type())
	default:
		return len(c.assign.Lhs) == 1 && isFailure(t)
	}
}

// inValue reports whether the code is in the block of an arm whose match has a
// value: its return statements do not leave the function, as a "?" does.
func (c *errorCheck) inValue(info *types.Info) bool {
	for _, n := range slices.Backward(c.stack) {
		switch n := n.(type) {
		case *ast.FuncDecl, *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.MatchExpr:
			if stmt, ok := info.Matches[n]; ok && !stmt {
				return true
			}
		}
	}
	return false
}

// function returns the innermost function around the code, with its results, if
// it says them, and its body.
func (c *errorCheck) function() (fn ast.Node, results *ast.FieldList, body ast.Node) {
	for _, n := range slices.Backward(c.stack) {
		switch n := n.(type) {
		case *ast.FuncDecl:
			return n.Type, n.Type.Results, n.Body
		case *ast.FuncLit:
			return n, n.Type.Results, n.Body
		case *ast.LambdaExpr:
			if n.X != nil {
				return n, n.Results, n.X
			}
			return n, n.Results, n.Body
		}
	}
	return nil, nil, nil
}

// results returns the types of the results of the function around the code, or
// nil if the last one is not an error.
func (c *errorCheck) results(info *types.Info) (list []types.Type) {
	fn, results, _ := c.function()
	if lambda, ok := fn.(*ast.LambdaExpr); ok && lambda.IsBody() {
		if sig := signature(info, lambda); sig != nil {
			list = tupleTypes(sig.Results())
		}
	} else if ok && results == nil {
		// What the lambda is assigned to must say that there is an error.
		want, sig := info.Lambdas[lambda], signature(info, lambda)
		if want == nil || sig == nil {
			return nil
		}
		list = tupleTypes(sig.Results())
		if place := tupleTypes(want.Results()); !endsInError(place) || !endsInError(list) || !types.Identical(place[len(place)-1], list[len(list)-1]) {
			return nil
		}
	} else if results != nil {
		for _, f := range results.List {
			list = append(list, slices.Repeat([]types.Type{info.TypeOf(f.Type)}, max(1, len(f.Names)))...)
		}
	}
	if !endsInError(list) {
		return nil
	}
	return list
}

func signature(info *types.Info, e ast.Expr) *types.Signature {
	sig, _ := info.TypeOf(e).(*types.Signature)
	return sig
}

func tupleTypes(t *types.Tuple) (list []types.Type) {
	for v := range t.Variables() {
		list = append(list, v.Type())
	}
	return list
}

func endsInError(list []types.Type) bool {
	return len(list) > 0 && isFailure(list[len(list)-1])
}

// returnsZeros reports whether the function returns an error, and the return
// statement has zero values for the other results.
func (c *errorCheck) returnsZeros(info *types.Info) bool {
	results := c.results(info)
	if results != nil {
		if loop := c.loop(); loop != nil {
			if info.GoFors[loop].Errors[c.ret] {
				return true // without a value
			}
			if len(results) == 1 || !c.keepsType(info, loop) { // or an enum of errors that is the value
				return false
			}
		}
	}
	if results == nil || len(c.ret.Results) != len(results) {
		return false
	}
	for i, t := range results[:len(results)-1] {
		if !isZero(info, c.ret.Results[i], t) {
			return false
		}
	}
	return true
}

// loop returns the loop for all the elements at the same time whose body is the innermost
// function around the code, or nil.
func (c *errorCheck) loop() *ast.GoForExpr {
	for i, n := range slices.Backward(c.stack) {
		switch n := n.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return nil
		case *ast.LambdaExpr:
			if n.IsBody() {
				return c.stack[i-1].(*ast.GoForExpr)
			}
			return nil
		}
	}
	return nil
}

// keepsType reports whether the values that the body of e gives for the elements have the same
// type without the return statement of the error, which has one too.
func (c *errorCheck) keepsType(info *types.Info, e *ast.GoForExpr) bool {
	if len(c.ret.Results) != 2 {
		return true
	}
	switch v := ast.Unparen(c.ret.Results[0]).(type) {
	case *ast.BasicLit:
		if v.Kind != token.INT && v.Kind != token.STRING {
			return false // a 1 in other statement would be an int
		}
	case *ast.CompositeLit:
	default:
		if tv := info.Types[v]; !tv.IsNil() && (tv.Value == nil || tv.Value.Kind() != constant.Bool) {
			return false
		}
	}
	others := false
	ast.Inspect(e.Body.Body, func(n ast.Node) bool {
		if s, ok := n.(*ast.ReturnStmt); ok && s != c.ret && len(s.Results) > 0 && !info.GoFors[e].Errors[s] {
			others = true
		}
		return !others && (n == nil || !isFunction(n))
	})
	return others
}

// isZero reports whether e is for sure the zero value of type t.
func isZero(info *types.Info, e ast.Expr, t types.Type) bool {
	e = ast.Unparen(e)
	tv, ok := info.Types[e]
	if !ok || t == nil {
		return false
	}
	if tv.IsNil() {
		return true
	}
	if tv.Value != nil {
		if _, ok := t.Underlying().(*types.Basic); !ok {
			return false
		}
		switch tv.Value.Kind() {
		case constant.Bool:
			return !constant.BoolVal(tv.Value)
		case constant.String:
			return constant.StringVal(tv.Value) == ""
		default:
			return constant.Sign(tv.Value) == 0
		}
	}
	if !types.Identical(tv.Type, t) {
		return false
	}
	switch e := e.(type) {
	case *ast.CompositeLit:
		switch t.Underlying().(type) {
		case *types.Struct, *types.Array:
			return len(e.Elts) == 0
		}
	case *ast.StarExpr: // *new(T)
		call, ok := ast.Unparen(e.X).(*ast.CallExpr)
		if !ok {
			return false
		}
		fun, ok := call.Fun.(*ast.Ident)
		return ok && info.Uses[fun] == types.Universe.Lookup("new") && info.Types[call.Args[0]].IsType()
	}
	return false
}

// canDrop reports whether the rest of the function does not notice that the
// variable err does not become nil here, or that it does not exist. It is
// strict: either nothing reads it, or the same list of statements sets it again
// before.
func (c *errorCheck) canDrop(info *types.Info, err *types.Var) bool {
	start, end, listEnd := c.assign.Pos(), c.check.End(), c.list[len(c.list)-1].End()
	isNew := info.Defs[c.err().(*ast.Ident)] != nil
	fn, results, body := c.function()
	isResult := results != nil && results.Pos() <= err.Pos() && err.Pos() < results.End()
	isParam := !isResult && err.Pos() < body.Pos()
	if err.Pos() < fn.Pos() || err.Pos() > body.End() {
		return false // another function can read it
	}

	again := listEnd // where the list sets it again
	for _, s := range c.list {
		if a, ok := s.(*ast.AssignStmt); ok && s.Pos() >= end && setsError(info, a, err) && (!isNew || a.Tok == token.DEFINE) {
			again = a.Pos()
			break
		}
	}
	// The outermost loop that can come back here with the same variable.
	loop := token.NoPos
	for _, n := range c.stack {
		switch n.(type) {
		case *ast.ForStmt, *ast.RangeStmt:
			if n.Pos() > err.Pos() && !loop.IsValid() {
				loop = n.Pos()
			}
		}
	}

	ok, used := true, isParam || isResult
	ast.PreorderStack(body, nil, func(n ast.Node, stack []ast.Node) bool {
		if start <= n.Pos() && n.Pos() < end {
			return true
		}
		switch n := n.(type) {
		case *ast.Ident:
			if info.Uses[n] != err {
				return true
			}
			if a, isAssign := stack[len(stack)-1].(*ast.AssignStmt); !isAssign || a.Coalesce || !slices.Contains(a.Lhs, ast.Expr(n)) {
				used = true
			} else if !isNew || a.Pos() == again {
				return true // it does not read it, nor need that it exists
			}
		case *ast.ReturnStmt:
			if !isResult || n.Results != nil {
				return true
			}
		case *ast.BranchStmt:
			ok = ok && n.Tok != token.GOTO // it could come from anywhere
			return true
		case *ast.CallExpr:
			// After a panic, the function returns what the variable has.
			id, isIdent := n.Fun.(*ast.Ident)
			ok = ok && !(isResult && isIdent && info.Uses[id] == types.Universe.Lookup("recover"))
			return true
		default:
			return true
		}

		// Something reads it here. But in a function, or with its address,
		// who knows when.
		later := slices.ContainsFunc(stack, func(n ast.Node) bool {
			u, isUnary := n.(*ast.UnaryExpr)
			return isFunction(n) || isUnary && u.Op == token.AND
		})
		switch pos := n.Pos(); {
		case pos < start:
			ok = ok && !later && (!loop.IsValid() || pos < loop)
		case again <= pos && pos < listEnd:
			ok = ok && !(later && loop.IsValid())
		default:
			ok = false
		}
		return true
	})
	return ok && (used || isNew && again == listEnd)
}

// canKeep reports whether nobody notices that v, to which the assignment
// assigns, keeps its value if there is an error.
func (c *errorCheck) canKeep(info *types.Info, v ast.Expr) bool {
	id, ok := v.(*ast.Ident)
	if !ok {
		return false
	}
	if id.Name == "_" || info.Defs[id] != nil {
		return true
	}
	fn, _, body := c.function()
	obj := info.Uses[id]
	if obj == nil || obj.Pos() < fn.Pos() || obj.Pos() > body.End() {
		return false
	}
	ok = true
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			ok = ok && !uses(info, n, obj)
		case *ast.UnaryExpr:
			ok = ok && !(n.Op == token.AND && uses(info, n, obj))
		case *ast.SliceExpr:
			if t := info.TypeOf(n.X); t != nil {
				_, isArray := t.Underlying().(*types.Array)
				ok = ok && !(isArray && uses(info, n.X, obj))
			}
		case *ast.SelectorExpr:
			// A method can have a pointer to it.
			m, isFunc := info.Uses[n.Sel].(*types.Func)
			if !isFunc || m.Signature().Recv() == nil {
				break
			}
			_, toPointer := types.Unalias(m.Signature().Recv().Type()).(*types.Pointer)
			_, fromPointer := types.Unalias(info.TypeOf(n.X)).(*types.Pointer)
			ok = ok && !(toPointer && !fromPointer && uses(info, n.X, obj))
		}
		return ok
	})
	return ok
}

// isFunction reports whether n is a function in an expression.
func isFunction(n ast.Node) bool {
	switch n.(type) {
	case *ast.FuncLit, *ast.LambdaExpr:
		return true
	}
	return false
}

// setsError is like sets, for an assignment that gives err the type that it has
// if it declares it.
func setsError(info *types.Info, s *ast.AssignStmt, err *types.Var) bool {
	if !sets(info, s, err) {
		return false
	}
	i := slices.IndexFunc(s.Lhs, func(v ast.Expr) bool {
		id, ok := v.(*ast.Ident)
		return ok && info.Uses[id] == err
	})
	if len(s.Lhs) == len(s.Rhs) {
		return types.Identical(info.TypeOf(s.Rhs[i]), err.Type())
	}
	t, ok := info.TypeOf(s.Rhs[0]).(*types.Tuple)
	return ok && i < t.Len() && types.Identical(t.At(i).Type(), err.Type())
}

// sets reports whether s assigns to err without reading it.
func sets(info *types.Info, s *ast.AssignStmt, err *types.Var) bool {
	if s.Tok != token.ASSIGN && s.Tok != token.DEFINE || s.Coalesce {
		return false
	}
	found := false
	for _, v := range s.Lhs {
		if id, ok := v.(*ast.Ident); ok && info.Uses[id] == err {
			found = true
		} else if uses(info, v, err) {
			return false
		}
	}
	return found && !slices.ContainsFunc(s.Rhs, func(e ast.Expr) bool { return uses(info, e, err) })
}

// uses reports whether obj is in n.
func uses(info *types.Info, n ast.Node, obj types.Object) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && info.Uses[id] == obj
		return !found
	})
	return found
}

// context returns the source code for the context that the return statement adds
// to the error, with a space before it, or nothing if it returns the error as
// it is. ok is false if it does something else with it.
func (c *errorCheck) context(info *types.Info, file *token.File, src []byte, err *types.Var) (text string, ok bool) {
	result := ast.Unparen(c.ret.Results[len(c.ret.Results)-1])
	if id, ok := result.(*ast.Ident); ok {
		return "", info.Uses[id] == err
	}
	call, ok := result.(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() || len(call.Args) < 2 {
		return "", false
	}
	fun, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	if f, ok := info.Uses[fun.Sel].(*types.Func); !ok || f.FullName() != "fmt.Errorf" {
		return "", false
	}
	format, ok := call.Args[0].(*ast.BasicLit)
	if !ok {
		return "", false
	}
	value, e := strconv.Unquote(format.Value)
	value, ok = strings.CutSuffix(value, ": %w")
	last, isIdent := call.Args[len(call.Args)-1].(*ast.Ident)
	if e != nil || !ok || !isIdent || info.Uses[last] != err {
		return "", false
	}
	args := call.Args[1 : len(call.Args)-1]
	for _, a := range args {
		if uses(info, a, err) {
			return "", false
		}
		for _, v := range c.others() {
			if id, ok := v.(*ast.Ident); ok && id.Name != "_" && uses(info, a, info.ObjectOf(id)) {
				return "", false // it does not have the value of the call yet
			}
		}
	}

	verbs := strings.ReplaceAll(value, "%%", "")
	source := func(n ast.Node) string { return string(src[file.Offset(n.Pos()):file.Offset(n.End())]) }
	switch {
	case !strings.Contains(verbs, "%") && len(args) == 0:
		if verbs == value {
			if text, ok := cutContext(sourceOf(format)); ok {
				return " " + text, true
			}
		}
		return " " + strconv.Quote(strings.ReplaceAll(value, "%%", "%")), true
	case len(formatVerb.FindAllString(verbs, -1)) != len(args) || strings.Count(verbs, "%") != len(args) || strings.Contains(verbs, "%w"):
		return "", false
	case value == "%s" && len(args) == 1 && canBeContext(args[0]) && types.Identical(types.Default(info.TypeOf(args[0])), types.Typ[types.String]):
		return " " + source(args[0]), true
	}
	text, ok = cutContext(sourceOf(format))
	if !ok {
		text = strconv.Quote(value)
	}
	if s, ok := interpolate(info, source, text, args, false, false); ok {
		return " " + s, true
	}
	text = " " + source(fun.X) + ".Sprintf(" + text
	for _, a := range args {
		text += ", " + source(a)
	}
	return text + ")", true
}

// wrapper returns the source code for a lambda that returns what the return statement
// returns for the error, with a space before it: the context of the "?" when it is not
// the error, nor the error with a context in front of it. ok is false if the value
// cannot be there.
func (c *errorCheck) wrapper(info *types.Info, file *token.File, src []byte, err *types.Var) (text string, ok bool) {
	result := c.ret.Results[len(c.ret.Results)-1]
	for _, v := range c.others() {
		if id, ok := v.(*ast.Ident); ok && id.Name != "_" && uses(info, result, info.ObjectOf(id)) {
			return "", false // it does not have the value of the call yet
		}
	}
	name := err.Name()
	if !uses(info, result, err) {
		name = "_"
	}
	return " " + name + " => " + string(src[file.Offset(result.Pos()):file.Offset(result.End())]), true
}

// unusedImport returns the edit that removes the import of a package if name is
// the only use of it in the file f.
func unusedImport(f *ast.File, name *ast.Ident, info *types.Info, file *token.File, src []byte) (edit offsetEdit, ok bool) {
	for _, spec := range unusedImports(f, []*ast.Ident{name}, info) {
		return cutImport(f, spec, file, src)
	}
	return edit, false
}

// unusedImports returns the imports of f that only names use, which are uses of
// packages.
func unusedImports(f *ast.File, names []*ast.Ident, info *types.Info) (unused []*ast.ImportSpec) {
	left := make(map[types.Object]int) // the uses of each package that are not in names
	for _, name := range names {
		if pkg, ok := info.Uses[name].(*types.PkgName); ok {
			left[pkg]--
		}
	}
	for _, obj := range info.Uses {
		if _, ok := left[obj]; ok {
			left[obj]++
		}
	}
	for _, spec := range f.Imports {
		pkg := info.Implicits[spec]
		if spec.Name != nil {
			pkg = info.Defs[spec.Name]
		}
		if n, ok := left[pkg]; ok && n == 0 {
			unused = append(unused, spec)
		}
	}
	return unused
}

// cutImport returns the edit that removes the lines of an import of f. ok is false if
// there is something else in them.
func cutImport(f *ast.File, spec *ast.ImportSpec, file *token.File, src []byte) (edit offsetEdit, ok bool) {
	for _, d := range f.Decls {
		d, isGen := d.(*ast.GenDecl)
		if !isGen || d.Tok != token.IMPORT {
			break
		}
		if !slices.Contains(d.Specs, ast.Spec(spec)) {
			continue
		}
		var n ast.Node = spec
		if len(d.Specs) == 1 {
			n = d
		}
		before, after := src[:file.Offset(n.Pos())], src[file.Offset(n.End()):]
		start := bytes.LastIndexByte(before, '\n') + 1
		rest, _, isLine := bytes.Cut(after, []byte("\n"))
		if !isLine || len(bytes.TrimSpace(before[start:])) > 0 || len(bytes.TrimSpace(rest)) > 0 ||
			hasComment(src[len(before):len(src)-len(after)]) || d.Doc != nil && n == ast.Node(d) || spec.Doc != nil {
			return edit, false
		}
		end := len(src) - len(after) + len(rest) + 1
		if n == ast.Node(d) && bytes.HasPrefix(src[end:], []byte("\n")) {
			end++
		}
		return offsetEdit{start, end, ""}, true
	}
	return edit, false
}

// cutContext returns the literal without the ": %w" at the end of the string.
func cutContext(lit string) (string, bool) {
	quote := lit[len(lit)-1:]
	b := blockOf(lit)
	if b != nil {
		quote = blockQuotes
	}
	text, ok := strings.CutSuffix(lit[:len(lit)-len(quote)], ": %w")
	text += quote
	if b != nil && ok { // the blanks before it could be the only thing in the line
		cut := blockOf(text)
		ok = cut != nil && cut.Text()+": %w" == b.Text()
	}
	return text, ok
}

// canBeContext reports whether e, after a "?", is its context: see
// parser.parseTry.
func canBeContext(e ast.Expr) bool {
	for {
		switch x := e.(type) {
		case *ast.Ident, *ast.BasicLit, *ast.StringExpr, *ast.FuncLit, *ast.IfExpr:
			return true
		case *ast.BinaryExpr:
			e = x.X
		case *ast.CoalesceExpr:
			e = x.X
		case *ast.CallExpr:
			e = x.Fun
		case *ast.IndexExpr:
			e = x.X
		case *ast.SelectorExpr:
			e = x.X
		case *ast.SliceExpr:
			e = x.X
		case *ast.TypeAssertExpr:
			e = x.X
		case *ast.TryExpr:
			e = x.X
		default:
			return false
		}
	}
}

// hasComment reports whether there is a comment in a piece of source.
func hasComment(src []byte) bool {
	var s scanner.Scanner
	s.Init(token.NewFileSet().AddFile("", -1, len(src)), src, func(token.Position, string) {}, scanner.ScanComments)
	for {
		switch _, tok, _ := s.Scan(); tok {
		case token.COMMENT:
			return true
		case token.EOF:
			return false
		}
	}
}

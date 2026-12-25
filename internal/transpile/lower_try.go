package transpile

import (
	"bytes"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Calls with a "?". The function returns the error of the call, if there is
// one:
//
//	x := f()? "reading"
//
//	x, err := f(); if err != nil { return 0, fmt.Errorf("reading: %w", err) }
//
// How many results f has, and the zero values of those of the function around,
// take types.

// tryResults returns the types of the results of the call of e without the last
// one, the error. If it has none, which the type checker has reported, ok is
// false.
func (l *lowerer) tryResults(e *ast.TryExpr) (results []types.Type, ok bool) {
	if calls, isGo := ast.Unparen(e.X).(*ast.GoExpr); isGo {
		groups, ok := l.goResults(calls, true)
		if !ok {
			l.fail(e)
		}
		return resultTypes(valueResults(groups)), ok
	}
	switch t := l.needTypes().TypeOf(e.X).(type) {
	case nil:
	case *types.Tuple:
		for v := range t.Variables() {
			results = append(results, v.Type())
		}
	default:
		results = append(results, t)
	}
	n := len(results) - 1
	if !endsInError(results) {
		l.fail(e)
		return nil, false
	}
	return results[:n], true
}

// endsInError reports whether the last one of results, those of a call, is for its error: a "?"
// returns it.
func endsInError(results []types.Type) bool {
	n := len(results) - 1
	return n >= 0 && isFailure(results[n])
}

// isFailure reports whether a result of type t is for an error: it is one, or an enum of them.
func isFailure(t types.Type) bool { return isError(t) || types.IsErrorEnum(t) }

func isError(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

// tryExpr writes statements that do the call of e and return its error, if
// there is one, and returns the code for its other results: variables, with
// commas between them.
func (l *lowerer) tryExpr(e *ast.TryExpr) code {
	if calls, ok := ast.Unparen(e.X).(*ast.GoExpr); ok {
		return l.goTry(e, calls)
	}
	if loop, ok := ast.Unparen(e.X).(*ast.GoForExpr); ok {
		return l.goForExpr(loop, e)
	}
	results, ok := l.tryResults(e)
	if ok && len(results) == 0 {
		l.fail(e) // it has no value
		ok = false
	}
	if !ok { // an Editor translation
		return l.notTry(e)
	}
	c := l.expr(e.X)
	names := make([]string, len(results))
	for i := range names {
		names[i] = l.newName()
	}
	if len(names) > 1 && !l.several[e] { // an Editor translation
		names = append(names[:1], slices.Repeat([]string{"_"}, len(names)-1)...)
	}
	vars := strings.Join(names, ", ")
	err := l.errorNameOf(e)
	l.gen(vars+", "+err+" := ", e.Pos())
	l.add(c)
	l.gen("; ", e.X.End())
	l.checkError(e, err)
	l.gen("; ", e.End())
	if len(names) > 1 && !l.several[e] {
		vars = names[0]
	}
	return l.ref(vars, e)
}

// takesSeveral reports whether the last node of stack, an expression, is where
// Go takes a call with several results.
func takesSeveral(stack []ast.Node) bool {
	i := len(stack) - 2
	for ; i >= 0; i-- {
		if _, ok := stack[i].(*ast.ParenExpr); !ok {
			break
		}
	}
	switch n := stack[i].(type) {
	case *ast.AssignStmt:
		return len(n.Rhs) == 1 && n.Rhs[0] == stack[i+1]
	case *ast.CallExpr:
		return len(n.Args) == 1 && n.Args[0] == stack[i+1]
	case *ast.CoalesceExpr: // see fallible
		return n.X == stack[i+1]
	case *ast.ReturnStmt:
		return len(n.Results) == 1
	case *ast.LambdaExpr:
		return n.X == stack[i+1]
	case *ast.MatchExpr:
		return n.X == stack[i+1]
	case *ast.ValueSpec:
		return len(n.Values) == 1 && n.Values[0] == stack[i+1]
	case *ast.TryExpr:
		return n.X == stack[i+1]
	case *ast.ExprStmt:
		return true
	}
	return false
}

// tryStmt writes an if statement that does the call of e, whose results
// nothing uses, and returns the error, if there is one.
func (l *lowerer) tryStmt(e *ast.TryExpr) {
	if calls, ok := ast.Unparen(e.X).(*ast.GoExpr); ok {
		l.goStmt(calls, e)
		return
	}
	if loop, ok := ast.Unparen(e.X).(*ast.GoForExpr); ok {
		l.goForStmt(loop, e)
		return
	}
	if l.raises(e) {
		l.raise(e)
		return
	}
	results, ok := l.tryResults(e)
	if !ok {
		l.add(l.notTry(e))
		return
	}
	x := l.errorOf(e)
	c := l.expr(x)
	name := ""
	if t := l.types.Info.TypeOf(e.X); e.Context != nil && types.IsErrorEnum(t) && l.isWrapper(e) && !l.takesEnum(e.Context) {
		// The variable has to be an error, as what the function takes.
		c = slices.Concat(gen(l.builtin("error", e.Pos())+"(", l.offset(e.Pos())), c, gen(")", l.offset(e.X.End())))
	} else if isName(c) && token.IsIdentifier(c[0].text) { // the value of an expression of goty
		name = c[0].text
	} else if l.readsAgain(e) {
		name = ast.Unparen(x).(*ast.Ident).Name
	}
	if name != "" {
		l.gen("if ", e.Pos())
		l.add(c)
		l.gen(" != "+l.builtin("nil", e.Question)+" { ", e.X.End())
		l.returnError(e, name)
		l.gen(" }", e.End())
		return
	}
	c = l.inHeader(x, c)
	err := l.errorNameInIf(l.enumErrorOf(e))
	l.gen("if "+strings.Repeat("_, ", len(results))+err+" := ", e.Pos())
	l.add(c)
	l.gen("; "+err+" != "+l.builtin("nil", e.Question)+" { ", e.X.End())
	l.returnError(e, err)
	l.gen(" }", e.End())
}

// errorOf returns what is before the "?" of e, without the parentheses that an operation needs
// there, (<-errs)?, if there is nothing else in them.
func (l *lowerer) errorOf(e *ast.TryExpr) ast.Expr {
	p, ok := e.X.(*ast.ParenExpr)
	if !ok || p.X.Pos() != p.Lparen+1 || p.X.End() != p.Rparen {
		return e.X
	}
	return p.X
}

// readsAgain reports whether e is for a variable with an error that has the same one when the
// function returns it, after its context: if it is not nil, the code returns the variable.
func (l *lowerer) readsAgain(e *ast.TryExpr) bool {
	if !l.isLocal(e.X) {
		return false
	}
	switch x := ast.Unparen(e.Context).(type) {
	case nil, *ast.BasicLit, *ast.Ident, *ast.FuncLit:
		return true
	case *ast.StringExpr:
		if !slices.ContainsFunc(x.Values, func(v *ast.StringValue) bool {
			_, isBasic := l.types.Info.TypeOf(v.X).(*types.Basic) // the others can have methods
			return !isBasic || l.ordered(v.X)
		}) {
			return true
		}
	case *ast.LambdaExpr:
		if x.X == nil {
			return true // it gets the error as an argument
		}
	default:
		if !l.ordered(e.Context) {
			return true
		}
	}
	return l.isPrivate(e.X)
}

// assignTry writes the code for s, which assigns the results of e, if the
// variables on its left side can have them without being written when there is
// an error. Those must be new.
func (l *lowerer) assignTry(s *ast.AssignStmt, e *ast.TryExpr) bool {
	if calls, ok := ast.Unparen(e.X).(*ast.GoExpr); ok {
		return l.assignGo(s, calls, e)
	}
	if loop, ok := ast.Unparen(e.X).(*ast.GoForExpr); ok {
		return l.assignGoFor(s, loop, e)
	}
	results, ok := l.tryResults(e)
	if !ok || len(results) != len(s.Lhs) {
		return false
	}
	blank := true
	for _, v := range s.Lhs {
		id, ok := v.(*ast.Ident)
		switch {
		case !ok:
			return false
		case id.Name == "_":
		case s.Tok != token.DEFINE || l.types.Info.Defs[id] == nil:
			return false
		case e.Context != nil && mentions(e.Context, id.Name), l.mentionsResults(id.Name):
			return false // it would have another meaning there
		default:
			blank = false
		}
	}
	if blank {
		l.looseComments(s.Rhs[0].Pos(), e.Pos())
		l.tryStmt(e)
		return true
	}
	end := s.Lhs[len(s.Lhs)-1].End()
	c := l.expr(e.X)
	err := l.errorNameOf(e)
	l.copy(s.Pos(), end)
	l.gen(", "+err, end)
	l.copy(end, s.Rhs[0].Pos())
	l.looseComments(s.Rhs[0].Pos(), e.Pos())
	l.add(c)
	l.gen("; ", e.X.End())
	defer func(saved []string) { l.hiding = saved }(l.hiding)
	for _, v := range s.Lhs {
		l.hiding = append(l.hiding[:len(l.hiding):len(l.hiding)], v.(*ast.Ident).Name)
	}
	l.checkError(e, err)
	return true
}

// notTry returns the code for e in an Editor translation, if it is not valid:
// the call alone. If it is a type, which can be before the brace of a statement, as in
// for []T? { ... }, it is in parentheses: see endsInType.
func (l *lowerer) notTry(e *ast.TryExpr) code {
	l.notTries[e] = true
	if e.Context != nil {
		c := l.expr(e.Context)
		l.gen("_ = ", e.Context.Pos())
		l.add(c)
		l.gen("; ", e.Context.End())
	}
	c := l.expr(e.X)
	if endsInType(e.X) {
		c = l.notType(e.X, c)
	}
	return c
}

// mentionsErr reports whether the name err is in n, other than as that of a field or a method,
// or as a parameter of a lambda in the context of a "?", and its uses. Inside the lambda, the parameter hides
// the variable of the error, and the calls with a "?" in a context have other names
// for theirs: see returnError. So the variable can be err, and the lambda can use it
// for its parameter, as in the code that people write.
func (l *lowerer) mentionsErr(n ast.Node) bool {
	params := make(map[types.Object]bool)
	if l.types != nil {
		ast.Inspect(n, func(n ast.Node) bool {
			if t, ok := n.(*ast.TryExpr); ok && t.Context != nil {
				ast.Inspect(t.Context, func(n ast.Node) bool {
					if x, ok := n.(*ast.LambdaExpr); ok && !x.IsBody() {
						for _, f := range x.Params.List {
							for _, name := range f.Names {
								if obj := l.types.Info.Defs[name]; obj != nil && name.Name == "err" {
									params[obj] = true
								}
							}
						}
					}
					return true
				})
			}
			return true
		})
	}
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && id.Name == "err" && (l.types == nil || !isMember(l.types.Info.ObjectOf(id)) && !params[l.types.Info.ObjectOf(id)])
		return !found
	})
	return found
}

// isMember reports whether obj is a field or a method, whose name comes after a value.
func isMember(obj types.Object) bool {
	switch obj := obj.(type) {
	case *types.Var:
		return obj.IsField()
	case *types.Func:
		return obj.Signature().Recv() != nil
	}
	return false
}

// errorName returns the name for a variable that holds an error. It is always
// the same one in a declaration, as in the code that people write, unless
// another one has to stay visible: see returnError.
func (l *lowerer) errorName() string {
	if l.mode == Editor {
		return l.newName()
	}
	if l.errName == "" && !l.errTaken {
		l.errName = "err"
	}
	for l.errName == "" {
		l.errs++
		if name := "err" + strconv.Itoa(l.errs); !l.names[name] && !l.isGlobal(name) {
			l.errName = name
		}
	}
	return l.errName
}

// An enumErr is the name for the variables with an error whose type is typ, an enum.
type enumErr struct {
	typ  types.Type
	name string
}

// errorNameOf returns the name for the variable with the error of the call of e.
func (l *lowerer) errorNameOf(e *ast.TryExpr) string { return l.errorNameFor(l.enumErrorOf(e)) }

// errorNameFor returns the name for a variable with an error whose type is typ, or error if it is
// nil. One with the type of an enum of errors cannot be the same as that of the others: in a second
// declaration of it in the same block, Go assigns to it, and it takes no other error. The name that
// people write is for the first one.
func (l *lowerer) errorNameFor(typ types.Type) string {
	if typ == nil || isError(typ) || l.mode == Editor {
		return l.errorName()
	}
	for _, known := range l.enumErrs {
		if types.Identical(known.typ, typ) {
			return known.name
		}
	}
	name := "err"
	if l.errName != "" || l.errTaken {
		name = l.newError()
	}
	l.errTaken = true
	l.enumErrs = append(l.enumErrs, enumErr{typ, name})
	return name
}

// errorNameInIf returns the name for a variable with an error whose type is typ, or error if it is
// nil, that only an if statement has. That of the others is good for it with any type, as it is
// another variable.
func (l *lowerer) errorNameInIf(typ types.Type) string {
	switch {
	case l.mode == Editor:
	case l.errName != "":
		return l.errName
	case len(l.enumErrs) > 0:
		return l.enumErrs[0].name
	case !l.errTaken:
		return "err"
	}
	return l.errorNameFor(typ)
}

// enumErrorOf returns the type of the variable that has the error of the call of e, if it is an
// enum of errors, or nil. After a call without other results, it is as good as an error for the
// function after the "?": see tryStmt.
func (l *lowerer) enumErrorOf(e *ast.TryExpr) types.Type {
	if _, ok := ast.Unparen(e.X).(*ast.CallExpr); !ok || l.types == nil {
		return nil
	}
	typ := l.types.Info.TypeOf(e.X)
	if t, ok := typ.(*types.Tuple); ok && t.Len() > 0 {
		typ = t.At(t.Len() - 1).Type()
	} else if e.Context != nil && l.isWrapper(e) {
		return nil
	}
	if !types.IsErrorEnum(typ) {
		return nil
	}
	return typ
}

// checkError writes an if statement that returns the error in the variable
// err, that of the call of e, if there is one.
func (l *lowerer) checkError(e *ast.TryExpr, err string) {
	l.gen("if "+err+" != "+l.builtin("nil", e.Question)+" { ", e.Question)
	l.returnError(e, err)
	l.gen(" }", e.End())
}

// returnError writes the statement that returns the error in the variable err,
// that of the call of e.
func (l *lowerer) returnError(e *ast.TryExpr, err string) {
	l.markAt(e.Question + 1)
	l.returnVariable(e, err)
}

// returnVariable is returnError without the mark that makes a block of the statement. It reports
// whether the statement reads the variable: a lambda after the "?" can do without it.
func (l *lowerer) returnVariable(e *ast.TryExpr, err string) (reads bool) {
	l.looseComments(e.X.End(), e.Question)
	head, end := l.errorReturn(e)
	if e.Context == nil {
		l.gen(head+err+end, e.Question)
		return true
	}
	defer l.inContext()()
	if l.isWrapper(e) {
		return l.wrapError(e, head, end, err)
	}
	l.errorWithText(e, head, end, func(before, after string, pos token.Pos) { l.gen(before+err+after, pos) })
	return true
}

// errorReturn returns what goes around the error of e in the statement that returns it.
func (l *lowerer) errorReturn(e *ast.TryExpr) (head, end string) {
	if l.mode == reference {
		return "panic(tryError{", "})"
	}
	if zeros, ok := l.zeros(e); ok {
		return "return " + zeros, ""
	}
	return "panic(", ")" // an Editor translation
}

// inContext gives another name to the errors of the calls with a "?" that the context of a "?" can
// have too, until what it returns is called.
func (l *lowerer) inContext() (end func()) {
	name, taken, enums := l.errName, l.errTaken, l.enumErrs
	l.errName, l.errTaken, l.enumErrs = "", true, nil
	return func() { l.errName, l.errTaken, l.enumErrs = name, taken, enums }
}

// errorWithText writes the statement that returns the error of e after its context, a string: head,
// the error and end. write writes the error with what it gets around it.
func (l *lowerer) errorWithText(e *ast.TryExpr, head, end string, write func(before, after string, pos token.Pos)) {
	if l.mode == Editor {
		c := l.expr(e.Context)
		l.gen("var _ string = ", e.Context.Pos())
		l.add(c)
		write("; "+head, end, e.Context.End())
		return
	}
	l.comments(e.Question+1, e.Context.Pos())
	pkg := l.importName("fmt", "fmt", e.Pos())
	l.store(e.Context, sink{returns: true, typ: types.Typ[types.String], use: func(v ast.Expr, c code) {
		if format, ok := errorFormat(v); ok {
			write(head+pkg+".Errorf("+format+", ", ")"+end, v.Pos())
			return
		}
		if _, ok := v.(*ast.StringExpr); ok { // one call for both
			format := &c[1]
			n := len(format.text) - 1
			format.text = format.text[:n] + ": %w" + format.text[n:]
			l.gen(head+pkg+".Errorf(", v.Pos())
			l.add(c[1 : len(c)-1])
			write(", ", ")"+end, v.End())
			return
		}
		l.gen(head+pkg+`.Errorf("%s: %w", `, v.Pos())
		l.add(c)
		write(", ", ")"+end, v.End())
	}})
}

// isWrapper reports whether the context of e is a function, which takes the error
// and returns another one, rather than a string.
func (l *lowerer) isWrapper(e *ast.TryExpr) bool {
	t := l.needTypes().TypeOf(e.Context)
	if t == nil {
		return false
	}
	_, ok := types.CommonUnder(t).(*types.Signature) // as the type checker sees it
	return ok
}

// wrapError writes the statement that returns what the function that is the context of
// e returns for the error in the variable err: head, the call, and end. It reports whether
// something in it reads the variable.
func (l *lowerer) wrapError(e *ast.TryExpr, head, end, err string) (reads bool) {
	if l.mode == Editor {
		c := l.instantiated(e.Context, l.expr(e.Context))
		switch e.Context.(type) {
		case *ast.Ident, *ast.SelectorExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.CallExpr:
			// Without parentheses, which a generic function cannot have for its type arguments.
		default:
			c = slices.Concat(gen("(", l.offset(e.Context.Pos())), c, gen(")", l.offset(e.Context.End())))
		}
		l.gen(head, e.Context.Pos())
		l.add(c)
		if l.enumErrorOf(e) != nil && l.infersFromError(e.Context) {
			err = l.builtin("error", e.Context.End()) + "(" + err + ")"
		}
		l.gen("("+err+")"+end, e.Context.End())
		return true
	}
	l.comments(e.Question+1, e.Context.Pos())
	isEnum := l.enumErrorOf(e) != nil
	l.store(e.Context, sink{returns: true, typ: l.placeOf(e.Context), lambda: func(x *ast.LambdaExpr, value ast.Expr) bool {
		inline := l.inlineWrapper(x, value, head, end, err, isEnum)
		reads = reads || inline && l.usesObject(x.X, l.types.Info.Defs[x.Params.List[0].Names[0]])
		return inline
	}, use: func(v ast.Expr, c code) {
		reads = true
		switch ast.Unparen(v).(type) {
		case *ast.StarExpr, *ast.UnaryExpr:
			c = slices.Concat(gen("(", l.offset(v.Pos())), c, gen(")", l.offset(v.End())))
		}
		arg := err
		if isEnum && l.infersFromError(v) {
			arg = l.builtin("error", v.Pos()) + "(" + err + ")" // the type that it has the argument for
		}
		l.gen(head, v.Pos())
		l.add(l.instantiated(v, c))
		l.gen("("+arg+")"+end, v.End())
	}})
	return reads
}

// infersFromError reports whether v, a function that is called with an error, is a generic one whose
// parameter is not an error, so its type arguments can depend on the type of what it gets.
func (l *lowerer) infersFromError(v ast.Expr) bool {
	sig, _ := l.genericFunc(v)
	return sig != nil && sig.Params().Len() == 1 && !isError(sig.Params().At(0).Type())
}

// genericFunc returns the type of the generic function that v is, with some type arguments or without
// them, and all those that it has there. If v is another function, sig is nil.
func (l *lowerer) genericFunc(v ast.Expr) (sig *types.Signature, args []types.Type) {
	id, _ := withoutIndex(v).(*ast.Ident)
	if sel, ok := withoutIndex(v).(*ast.SelectorExpr); ok {
		id = sel.Sel
	}
	if id == nil {
		return nil, nil
	}
	f, _ := l.types.Info.Uses[id].(*types.Func)
	if f == nil || l.types.Info.Instances[id].Type == nil {
		return nil, nil
	}
	return f.Origin().Signature(), slices.Collect(l.types.Info.Instances[id].TypeArgs.Types())
}

// instantiated returns c, the code for v, a function that is called with an error, with the type
// arguments that v does not have if it is a generic one and Go cannot infer them from the error: here
// they come from what the function around returns.
func (l *lowerer) instantiated(v ast.Expr, c code) code {
	given, last, bracket := 0, token.NoPos, token.NoPos
	switch x := ast.Unparen(v).(type) {
	case *ast.IndexExpr:
		given, last, bracket = 1, x.Index.End(), x.Rbrack
	case *ast.IndexListExpr:
		given, last, bracket = len(x.Indices), x.Indices[len(x.Indices)-1].End(), x.Rbrack
	}
	sig, all := l.genericFunc(v)
	needed := given
	for needed < len(all) && !types.InfersFromError(sig, all[:needed]) {
		needed++
	}
	if needed == given {
		return c
	}
	var texts []string
	for _, t := range all[given:needed] {
		text, err := l.typeText(t, v.Pos(), "cannot name a type argument of the function after ?", "declare a type alias for it, or rename what hides it")
		if err != nil {
			l.problem(err)
			return c
		}
		if text == "" {
			return c
		}
		texts = append(texts, text)
	}
	start := "["
	if given > 0 { // before the ]: as in Go, there are no parentheses around it
		c = c.before(l.offset(bracket))
		start = ", "
		if hasComma(l.Src[l.offset(last):l.offset(bracket)]) {
			start = " "
		}
	}
	return slices.Concat(c, gen(start+strings.Join(texts, ", ")+"]", l.offset(v.End())))
}

// hasComma reports whether there is a comma in src, which has nothing else but comments.
func hasComma(src []byte) bool {
	for len(src) > 0 {
		switch {
		case src[0] == ',':
			return true
		case bytes.HasPrefix(src, []byte("//")):
			_, src, _ = bytes.Cut(src, []byte("\n"))
		case bytes.HasPrefix(src, []byte("/*")):
			_, src, _ = bytes.Cut(src[2:], []byte("*/"))
		default:
			src = src[1:]
		}
	}
	return false
}

// inlineWrapper writes the statements that return the value of x, a lambda that is the
// context of a "?", for the error in the variable err, without a function literal: the
// statements that people write. head and end go around the value. It reports whether it
// could: a lambda with a block, or with other types than error, is called.
// isEnum tells whether the type of the variable is an enum of errors, and not error.
// value is x with its parentheses.
func (l *lowerer) inlineWrapper(x *ast.LambdaExpr, value ast.Expr, head, end, err string, isEnum bool) bool {
	if !l.canInline(x) {
		return false
	}
	// With the name of the variable, the lambda uses that one. A closure in it can see the
	// variable later, but nothing changes it, as it is not the one that the function
	// returns: with a function after the "?", the errors of the calls do not go there
	// (see panics).
	param := x.Params.List[0].Names[0]
	isEnum = isEnum && !l.onlyPasses(x.X, l.types.Info.Defs[param]) // the lambda has an error
	rename := param.Name != "_" && (param.Name != err || isEnum) && l.usesObject(x.X, l.types.Info.Defs[param])
	if rename && hasWord(head+end, param.Name) {
		return false // the zero values, for example, need the name for something else
	}
	l.looseComments(value.Pos(), x.Arrow)
	l.comments(x.Arrow+2, x.X.Pos())
	switch {
	case rename && isEnum:
		l.gen("var "+param.Name+" "+l.builtin("error", param.Pos())+" = "+err+"; ", param.Pos())
	case rename:
		l.gen(param.Name+" := "+err+"; ", param.Pos())
	}
	l.markAt(x.X.Pos()) // where the body of the lambda begins, for coverage
	l.store(x.X, sink{returns: true, typ: l.types.Info.TypeOf(x).(*types.Signature).Results().At(0).Type(), use: func(v ast.Expr, c code) {
		l.gen(head, v.Pos())
		l.add(c)
		l.gen(end, v.End())
	}})
	l.looseComments(x.End(), value.End())
	return true
}

// canInline reports whether x, a lambda that is the context of a "?", can be the statements that
// return its value: it has no block, it takes an error, and gives one of the type that the function
// around returns.
func (l *lowerer) canInline(x *ast.LambdaExpr) bool {
	sig, _ := l.types.Info.TypeOf(x).(*types.Signature)
	return x.X != nil && l.mode != reference && sig != nil && sig.Params().Len() == 1 && sig.Results().Len() == 1 &&
		isError(sig.Params().At(0).Type()) && types.Identical(sig.Results().At(0).Type(), l.errorResult())
}

// errorResult returns the type of the error that the function around the code returns: that of its
// last result, which is error or an enum of errors. If it is neither, which the type checker has
// reported, it is error.
func (l *lowerer) errorResult() types.Type {
	if list := l.resultTypes(); endsInError(list) {
		return list[len(list)-1]
	}
	return types.Universe.Lookup("error").Type()
}

// errorResultText returns the code for errorResult at pos, for a function literal there.
func (l *lowerer) errorResultText(pos token.Pos) string {
	t := l.errorResult()
	if isError(t) {
		return l.builtin("error", pos)
	}
	text, err := l.typeText(t, pos, "cannot use ? here: cannot name the type of a result of the function", "declare it with another name")
	if err != nil {
		l.problem(err)
	}
	if text == "" {
		l.failed()
		return "any"
	}
	return text
}

// takesEnum reports whether e, a function after a "?", does the same with a variable whose type is
// an enum of errors as with an error.
func (l *lowerer) takesEnum(e ast.Expr) bool {
	if l.mode == Editor { // it shows the types
		return false
	}
	switch e := ast.Unparen(e).(type) {
	case *ast.IfExpr:
		return l.takesEnum(e.Then) && l.takesEnum(e.Else)
	case *ast.Branch:
		return l.takesEnum(e.X)
	case *ast.LambdaExpr:
		return !l.canInline(e) || l.onlyPasses(e.X, l.types.Info.Defs[e.Params.List[0].Names[0]])
	case *ast.MatchExpr, *ast.CoalesceExpr:
		return false
	default:
		return !l.isGeneric(e)
	}
}

// onlyPasses reports whether e does with obj, a variable with an error, only what does not depend on
// its type: it is an argument of a call, a part of a composite literal or of a string, or the value
// of e, or the code compares it with another error or with nil, or calls its method.
func (l *lowerer) onlyPasses(e ast.Expr, obj types.Object) bool {
	uses, passed := 0, 0
	isUse := func(e ast.Expr) bool {
		id, ok := ast.Unparen(e).(*ast.Ident)
		return ok && obj != nil && l.types.Info.Uses[id] == obj
	}
	pass := func(list ...ast.Expr) {
		for _, e := range list {
			if isUse(e) {
				passed++
			}
		}
	}
	var values func(e ast.Expr)
	values = func(e ast.Expr) {
		switch e := ast.Unparen(e).(type) {
		case *ast.IfExpr:
			values(e.Then)
			values(e.Else)
		case *ast.Branch:
			values(e.X)
		default:
			pass(e)
		}
	}
	values(e)
	isErrorOrNil := func(e ast.Expr) bool {
		tv := l.types.Info.Types[ast.Unparen(e)]
		return tv.IsNil() || tv.Type != nil && isError(tv.Type)
	}
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			if isUse(n) {
				uses++
			}
		case *ast.StringExpr:
			for _, v := range n.Values {
				pass(v.X)
			}
		case *ast.CallExpr:
			if !l.infers(n) {
				pass(n.Args...)
			}
		case *ast.CompositeLit:
			for _, elt := range n.Elts {
				if pair, ok := elt.(*ast.KeyValueExpr); ok {
					elt = pair.Value
				}
				pass(elt)
			}
		case *ast.SelectorExpr:
			pass(n.X)
		case *ast.BinaryExpr:
			if isErrorOrNil(n.X) && isErrorOrNil(n.Y) && (n.Op == token.EQL || n.Op == token.NEQ) {
				pass(n.X, n.Y)
			}
		}
		return true
	})
	return uses == passed
}

// infers reports whether what call does can depend on the types of its arguments: it is a conversion,
// or a call of a predeclared or a generic function.
func (l *lowerer) infers(call *ast.CallExpr) bool {
	if use := l.types.Info.Variants[call]; use != nil {
		named, _ := use.Enum.(*types.Named)
		return named == nil || named.TypeArgs().Len() > 0
	}
	fun := ast.Unparen(call.Fun)
	if tv := l.types.Info.Types[fun]; tv.IsType() || tv.IsBuiltin() {
		return true
	}
	return l.isGeneric(fun)
}

// isGeneric reports whether fun is a generic function, without its type arguments or with some.
func (l *lowerer) isGeneric(fun ast.Expr) bool {
	switch f := ast.Unparen(fun).(type) {
	case *ast.Ident:
		return l.types.Info.Instances[f].Type != nil
	case *ast.SelectorExpr:
		return l.types.Info.Instances[f.Sel].Type != nil
	case *ast.IndexExpr:
		return l.isGeneric(f.X)
	case *ast.IndexListExpr:
		return true
	}
	return false
}

// usesObject reports whether e uses obj.
func (l *lowerer) usesObject(e ast.Expr, obj types.Object) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && obj != nil && l.types.Info.Uses[id] == obj
		return !found
	})
	return found
}

// comments writes the comments between from and to, where there is nothing else.
func (l *lowerer) comments(from, to token.Pos) {
	if from >= to {
		return
	}
	text := string(l.Src[l.offset(from):l.offset(to)])
	if strings.TrimSpace(text) == "" {
		return
	}
	from += token.Pos(len(text) - len(strings.TrimLeft(text, " \t")))
	to -= token.Pos(len(text) - len(strings.TrimRight(text, " \t")))
	l.copy(from, to)
	l.gen(" ", to)
}

// looseComments writes the comments between from and to, and not what else there is, none
// of which is a string.
func (l *lowerer) looseComments(from, to token.Pos) {
	for _, c := range l.allComments(from, to) {
		l.copy(c.from, c.to)
		end := " "
		if c.line {
			end = "\n"
		}
		l.gen(end, c.to)
	}
}

// keepComments writes what write does, for e without its parentheses, and the comments in them.
func (l *lowerer) keepComments(e ast.Expr, write func()) {
	x := ast.Unparen(e)
	l.looseComments(e.Pos(), x.Pos())
	write()
	l.looseComments(x.End(), e.End())
}

// errorFormat returns the format, as source code, that puts the value of e
// before an error, if e is a literal.
func errorFormat(e ast.Expr) (format string, ok bool) {
	lit, ok := ast.Unparen(e).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	if strings.Contains(value, "%") {
		return strconv.Quote(strings.ReplaceAll(value, "%", "%%") + ": %w"), true
	}
	end := len(lit.Value) - 1
	return lit.Value[:end] + ": %w" + lit.Value[end:], true
}

// zeros returns the code for the zero values of the results of the function
// around e, without the last one, an error or an enum of them, and with a comma
// after each one. If the last one is something else, which the type checker has
// reported, ok is false.
func (l *lowerer) zeros(e *ast.TryExpr) (text string, ok bool) {
	results := l.resultTypes()
	n := len(results) - 1
	if !endsInError(results) {
		l.fail(e)
		return "", false
	}
	for _, t := range results[:n] {
		z := l.knownZero(t, e.Pos())
		if z == "" {
			l.fail(e)
			return "", false
		}
		text += z + ", "
	}
	return text, true
}

// resultTypes returns the types of the results of the function around the code.
func (l *lowerer) resultTypes() []types.Type {
	var list []types.Type
	if l.fn != nil && l.fn.sig != nil {
		for v := range l.fn.sig.Results().Variables() {
			list = append(list, v.Type())
		}
		return list
	}
	if l.fn == nil || l.fn.typ == nil || l.fn.typ.Results == nil {
		return nil
	}
	for _, f := range l.fn.typ.Results.List {
		t := l.needTypes().TypeOf(f.Type)
		if t == nil {
			return nil
		}
		list = append(list, slices.Repeat([]types.Type{t}, max(1, len(f.Names)))...)
	}
	return list
}

// tryType returns the code for the type of the results of e without the error, as
// that of the results of a function.
func (l *lowerer) tryType(e *ast.TryExpr) code {
	results, ok := l.tryResults(e)
	if !ok { // see notTry
		switch t := l.types.Info.TypeOf(e.X).(type) {
		case nil:
		case *types.Tuple:
			for v := range t.Variables() {
				results = append(results, v.Type())
			}
		default:
			results = append(results, types.Default(t))
		}
	}
	return l.typeList(results, e.Pos())
}

// typeList returns the code for list as the types of the results of a function,
// at pos.
func (l *lowerer) typeList(list []types.Type, pos token.Pos) code {
	if len(list) == 0 {
		return nil
	}
	return gen("("+strings.Join(l.typeTexts(list, pos), ", ")+")", l.offset(pos))
}

// typeTexts returns the code for the types in list.
func (l *lowerer) typeTexts(list []types.Type, pos token.Pos) []string {
	texts := make([]string, len(list))
	for i, t := range list {
		texts[i], _ = l.typeText(t, pos, "", "")
		if texts[i] == "" {
			texts[i] = "any"
		}
	}
	return texts
}

// mentionsResults reports whether name appears in the types of the results of
// the function around the code.
func (l *lowerer) mentionsResults(name string) bool {
	if l.fn.sig != nil {
		return hasWord(types.GoTypeString(l.fn.sig.Results(), nil), name)
	}
	return l.fn.typ != nil && l.fn.typ.Results != nil &&
		slices.ContainsFunc(l.fn.typ.Results.List, func(f *ast.Field) bool { return mentions(f.Type, name) })
}

// zero returns the code for the zero value of type t at pos. If the type has
// errors, it is a nil in an Editor translation.
func (l *lowerer) zero(t types.Type, pos token.Pos) string {
	if text := l.knownZero(t, pos); text != "" {
		return text
	}
	l.failed()
	return l.builtin("nil", pos)
}

// knownZero is zero, but if the type has errors, the code is empty.
func (l *lowerer) knownZero(t types.Type, pos token.Pos) string {
	open, end := "", "{}"
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		open, end = "*new(", ")"
	} else {
		switch u := t.Underlying().(type) {
		case *types.Basic:
			switch info := u.Info(); {
			case u.Kind() == types.Invalid:
				return ""
			case info&types.IsNumeric != 0:
				return "0"
			case info&types.IsString != 0:
				return `""`
			case info&types.IsBoolean != 0:
				return l.builtin("false", pos)
			}
			return l.builtin("nil", pos)
		case *types.Struct, *types.Array:
		default:
			return l.builtin("nil", pos)
		}
	}
	text, err := l.typeText(t, pos, "cannot use ? here: cannot name the type of a result of the function", "declare it with another name")
	if err != nil {
		l.problem(err)
	}
	if text == "" {
		return ""
	}
	return open + text + end
}

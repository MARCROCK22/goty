package transpile

import (
	"go/token"
	"go/version"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Calls for when the function returns an error. They are in a deferred function that
// looks at that error, so the result needs a name:
//
//	func open() (*os.File, error) {
//		...
//		errdefer f.Close()
//
//	func open() (_ *os.File, err error) {
//		...
//		defer func() { if err != nil { f.Close() } }()
//
// What the call needs is evaluated where the statement is, as Go does in a defer
// statement: what can change until the function returns goes into a variable.

const errdefer = "errdefer"

// isErrdefer reports whether s is an errdefer statement without the call.
func (l *lowerer) isErrdefer(s *ast.BadStmt) bool {
	return strings.HasPrefix(string(l.Src[l.offset(s.From):l.offset(s.To)]), errdefer)
}

// errdefers returns the errdefer statements of the function with the given body. all
// tells whether each one is in the list of statements of the body, and nothing of it has
// to move out of it.
func (l *lowerer) errdefers(body *ast.BlockStmt) (list []*ast.DeferStmt, all bool) {
	direct := 0
	for _, s := range body.List {
		if s, ok := s.(*ast.DeferStmt); ok && s.OnError && !l.hoists[s.Call] {
			direct++
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.DeferStmt:
			if n.OnError {
				list = append(list, n)
			}
		}
		return true
	})
	return list, len(list) == direct
}

// nameError gives a name to the error that the function fn returns, whose body is body, if
// it has an errdefer, or closes the variable of a use with an error.
func (l *lowerer) nameError(fn *function, body *ast.BlockStmt) {
	if body == nil || l.mode == Editor {
		return
	}
	list, direct := l.errdefers(body)
	if len(list) == 0 && !l.closes(body) || fn.typ != nil && fn.typ.Results.NumFields() == 0 || fn.typ == nil && (fn.sig == nil || fn.sig.Results().Len() == 0) {
		return // none, or it cannot have them: see errdefer and useStmt
	}
	if id := fn.lastResult(); id != nil && id.Name != "_" {
		fn.failure, fn.isNamed = id.Name, true
		result := l.types.Info.Defs[id]
		if slices.ContainsFunc(list, func(s *ast.DeferStmt) bool { return l.lookup(id.Name, s.Pos()) != result }) {
			fn.pointer = l.newName()
		}
		return
	}
	if direct && !hasGoto(body) && !l.panics(body) {
		// The errors of the calls with a "?" can be in the same variable, as in the code
		// that people write: no block between them has another one with that name, and the
		// function returns them, whatever comes next.
		fn.failure = l.errorName()
		return
	}
	if l.errName == "" && !l.errTaken {
		fn.failure, l.errTaken = "err", true
		return
	}
	for fn.failure == "" {
		l.errs++
		if name := "err" + strconv.Itoa(l.errs); name != l.errName && !l.names[name] && !l.isGlobal(name) {
			fn.failure = name
		}
	}
}

// panics reports whether the context of a call with a "?" can panic when the variable for
// the errors of the function with the given body has the one of the call. Then the function
// does not return it.
func (l *lowerer) panics(body *ast.BlockStmt) bool {
	var isSafe func(e ast.Expr) bool
	isSafe = func(e ast.Expr) bool {
		if l.types.Info.Types[e].Value != nil {
			return true
		}
		switch e := ast.Unparen(e).(type) {
		case *ast.BasicLit, *ast.Ident:
			return true
		case *ast.BinaryExpr:
			return e.Op == token.ADD && isSafe(e.X) && isSafe(e.Y)
		case *ast.SelectorExpr:
			sel := l.types.Info.Selections[e]
			if sel == nil { // a name of a package
				return true
			}
			through, _ := pointers(sel)
			return sel.Kind() == types.FieldVal && !through && isSafe(e.X)
		case *ast.StringExpr:
			return !slices.ContainsFunc(e.Values, func(v *ast.StringValue) bool { return !isSafe(v.X) })
		}
		return false
	}
	found := false
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.BlockStmt: // its variables are others
			return n == body
		case *ast.ExprStmt:
			if try, ok := ast.Unparen(n.X).(*ast.TryExpr); ok { // and that of an if statement
				ast.Inspect(try.X, visit)
				return false
			}
		case *ast.TryExpr:
			found = found || n.Context != nil && (l.isWrapper(n) || !isSafe(n.Context)) // a function can panic
		}
		return !found
	}
	ast.Inspect(body, visit)
	return found
}

// lastResult returns the name of the last result of the function in the source, or nil if
// it has none.
func (fn *function) lastResult() *ast.Ident {
	if fn.typ == nil || fn.typ.Results == nil || len(fn.typ.Results.List) == 0 {
		return nil
	}
	names := fn.typ.Results.List[len(fn.typ.Results.List)-1].Names
	if len(names) == 0 {
		return nil
	}
	return names[len(names)-1]
}

// hasGoto reports whether the function with the given body has goto statements.
func hasGoto(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.BranchStmt:
			found = found || n.Tok == token.GOTO
		}
		return !found
	})
	return found
}

// results returns the code for the results of the function fn, from from to to, with the
// name of the error if the translation needs one.
func (l *lowerer) results(fn *function, from, to token.Pos) code {
	if fn.failure == "" || fn.isNamed {
		return l.source(from, to)
	}
	if id := fn.lastResult(); id != nil { // it is _
		return slices.Concat(l.source(from, id.Pos()), l.ref(fn.failure, id), l.source(id.End(), to))
	}
	var c code
	list := fn.typ.Results
	for i, f := range list.List {
		c = append(c, l.source(from, f.Pos())...)
		name := "_ "
		if i == len(list.List)-1 {
			name = fn.failure + " "
		}
		if i == 0 && !list.Opening.IsValid() {
			name = "(" + name
		}
		c = append(c, gen(name, l.offset(f.Pos()))...)
		c = append(c, l.typeAfterName(f.Type)...)
		from = f.End()
	}
	if !list.Opening.IsValid() {
		c = append(c, gen(")", l.offset(from))...)
	}
	return append(c, l.source(from, to)...)
}

// typeAfterName returns the code for t, the type of a parameter or of a result that has no name
// in the source, but has one in the translation. Without it, Go's parser takes any expression
// as a type argument, as the 0 of T[0], which the type checker reports.
func (l *lowerer) typeAfterName(t ast.Expr) code {
	switch t.(type) {
	case *ast.IndexExpr, *ast.IndexListExpr:
		if l.Err == nil && !isType(t) {
			l.fail(t)
			return gen("any", l.offset(t.Pos()))
		}
	}
	return l.source(t.Pos(), t.End())
}

// withName returns text, the code for the types of the results of fn, with their names if
// the translation needs the one of the error.
func (fn *function) withName(types []string) []string {
	if fn.failure == "" {
		return types
	}
	named := make([]string, len(types))
	for i, t := range types {
		named[i] = "_ " + t
	}
	if n := len(types) - 1; n >= 0 {
		named[n] = fn.failure + " " + types[n]
	}
	return named
}

// errdefer returns the code for s. It writes the statements that must run before.
func (l *lowerer) errdefer(s *ast.DeferStmt) code {
	after := s.Defer + token.Pos(len(errdefer))
	if l.mode == Editor { // gopls only has to know that the call is deferred
		return append(code{{kind: generated, start: l.offset(s.Defer), end: l.offset(after), text: "defer"}},
			l.operands(after, s.End(), []ast.Expr{s.Call})...)
	}
	if l.fn.failure == "" {
		l.fail(s) // the function does not return an error
	}
	if l.mode == reference {
		return l.onError(s)
	}

	var c code
	if body := l.inlined(s.Call); body != nil {
		c = body
	} else {
		c = l.later(s.Call, "errdefer")
	}
	failure := l.fn.failure
	if l.isHidden(s) {
		failure = "*" + l.fn.pointer
	}
	head := gen("defer func() { if "+failure+" != "+l.builtin("nil", s.Defer)+" { ", l.offset(s.Defer))
	head = append(head, mark(l.offset(after))...)
	head = append(head, l.capture(func() { l.comments(after, s.Call.Pos()) })...)
	return slices.Concat(head, c, gen(" } }()", l.offset(s.End())))
}

// isHidden reports whether another variable hides the error of the function where s is.
func (l *lowerer) isHidden(s *ast.DeferStmt) bool {
	return l.fn.pointer != "" && l.lookup(l.fn.failure, s.Pos()) != l.types.Info.Defs[l.fn.lastResult()]
}

// onError returns the code for s in a reference translation. Go evaluates what the call
// needs, and two functions of the test do the rest: the last one that the function defers
// looks at whether it returns an error, and the other does the call then.
func (l *lowerer) onError(s *ast.DeferStmt) code {
	name, address := l.newName(), "&"+l.fn.failure
	if l.isHidden(s) {
		address = l.fn.pointer
	}
	head := gen(name+" := onError("+address+"); defer onCall("+name+", ", l.offset(s.Defer))
	end := gen("; defer "+name+".look()", l.offset(s.End()))
	if l.early(s.Call) > 0 { // see callClosure
		c := l.expr(s.Call)
		last := &c[len(c)-1]
		last.text = strings.TrimSuffix(last.text, "()") + ")()"
		return slices.Concat(head, c, end)
	}
	var values []code
	for _, e := range l.operandsOf(s.Call) {
		values = append(values, l.expr(e))
	}
	values[0] = append(values[0], gen(")", l.offset(s.Call.Fun.End()))...)
	return slices.Concat(head, l.withOperands(s.Call, values), end)
}

// inlined returns the statements of the function literal or lambda that call calls, if
// they can be where the call is:
//
//	errdefer func() { f.Close(); os.Remove(path) }()
//
// Otherwise, it returns nil. Where the statements are, recover would work, and it does not
// in the functions that they call.
func (l *lowerer) inlined(call *ast.CallExpr) code {
	if len(call.Args) > 0 {
		return nil
	}
	var body *ast.BlockStmt
	var fn *function
	switch f := ast.Unparen(call.Fun).(type) {
	case *ast.FuncLit:
		if f.Type.Params.NumFields() > 0 || f.Type.Results.NumFields() > 0 {
			return nil
		}
		body, fn = f.Body, l.newFunction(f.Type, f.Body)
	case *ast.LambdaExpr:
		sig, _ := l.needTypes().TypeOf(f).(*types.Signature)
		if sig == nil || sig.Params().Len() > 0 || sig.Results().Len() > 0 {
			return nil
		}
		body, fn = f.Body, &function{sig: sig}
	}
	if body == nil || len(body.List) == 0 {
		return nil
	}
	recovers := false
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.Ident:
			recovers = recovers || n.Name == "recover"
		}
		return !recovers
	})
	if recovers {
		return nil
	}
	return l.capture(func() {
		l.looseComments(call.Pos(), body.Lbrace)
		defer l.looseComments(body.End(), call.End())
		l.markAt(body.Lbrace + 1)
		l.inFunction(fn, body, func() {
			l.stmts(body.List, body.Lbrace+1, body.Rbrace)
		})
	})
}

// later returns the code for a call that runs after other things, and that does what it
// would do now. It writes the statements that keep in variables what can change. of is what
// has the call, for the errors.
func (l *lowerer) later(call *ast.CallExpr, of string) code {
	list := l.operandsOf(call)
	recv := l.receiver(call)
	instances := make([]string, len(list))
	for i, e := range list {
		if recv != nil && i == 0 {
			list[0] = recv.x
		} else {
			list[i], instances[i] = l.instance(e)
		}
	}
	_, end := l.placeOfQuery(call)
	values := l.valuesWith(list, l.early(call), func(i int, values []code) {
		switch e := list[i]; {
		case recv != nil && i == 0:
			if !recv.settled && (recv.op+recv.path != "" || !isName(values[0])) {
				at := l.offset(e.Pos())
				values[0] = l.define(e, slices.Concat(gen(recv.op, at), values[0], gen(recv.path, l.offset(e.End()))))
			}
		case instances[i] != "":
			values[i] = l.define(e, append(values[i], gen(instances[i], l.offset(e.End()))...))
		case isName(values[i]):
		case !l.isSettled(e):
			values[i] = l.keep(e, values[i], of, "do the call in a function literal")
		}
		if i == end-1 {
			l.keepQuery(call, values)
		}
	})
	if recv != nil {
		values[0] = slices.Concat(l.source(call.Pos(), recv.x.Pos()), values[0], l.source(recv.x.End(), call.Fun.End()))
	}
	return l.withOperands(call, values)
}

// withOperands returns the code for call, whose operands have the given code. The
// string of a function that takes a format is its text: see formatCall.
func (l *lowerer) withOperands(call *ast.CallExpr, values []code) code {
	if l.isReordered(call) {
		return l.argsInOrder(call, values)
	}
	values = l.withQuery(call, values)
	c, pos := values[0], call.Fun.End()
	for i, e := range call.Args {
		c = append(c, l.source(pos, e.Pos())...)
		c = append(c, l.textFormat(call, e)...)
		c = append(c, values[1+i]...)
		pos = e.End()
	}
	return append(c, l.source(pos, call.End())...)
}

// keep writes a statement that stores the values of e, whose code is c, in new variables,
// and returns the code for them. If its type cannot be in the code, the error says that e is an
// operand of of, and gives advice.
func (l *lowerer) keep(e ast.Expr, c code, of, advice string) code {
	if t, ok := l.types.Info.TypeOf(e).(*types.Tuple); ok && t.Len() > 1 { // f(g())
		names := make([]string, t.Len())
		for i := range names {
			names[i] = l.newName()
		}
		vars := strings.Join(names, ", ")
		l.gen(vars+" := ", e.Pos())
		l.add(c)
		l.gen("; ", e.End())
		return l.ref(vars, e)
	}
	if !takesType(e) {
		return l.define(e, c)
	}
	return l.defineTyped(e, l.typeNamed(e, e.Pos(), "cannot name the type of this operand of "+of, advice), c)
}

// instance returns the x.M of e, if it is a generic method, and the code for its type
// arguments, that Go needs when there is no call. Otherwise, the code is empty.
func (l *lowerer) instance(e ast.Expr) (method ast.Expr, args string) {
	sel, ok := withoutIndex(e).(*ast.SelectorExpr)
	if !ok || l.types.Info.Selections[sel] == nil {
		return e, ""
	}
	list := l.types.Info.Instances[sel.Sel].TypeArgs
	if list.Len() == 0 {
		return e, ""
	}
	return sel, "[" + strings.Join(l.typeTexts(slices.Collect(list.Types()), e.Pos()), ", ") + "]"
}

// withoutIndex returns the x of e if it has the form x[y], with the type arguments of x.
func withoutIndex(e ast.Expr) ast.Expr {
	switch x := ast.Unparen(e).(type) {
	case *ast.IndexExpr:
		return ast.Unparen(x.X)
	case *ast.IndexListExpr:
		return ast.Unparen(x.X)
	default:
		return x
	}
}

// takesType reports whether the type of e may be that of the parameter it is for, and not
// one that its operands have: a comparison or a shift.
func takesType(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.IsExpr, *ast.InExpr:
		return true
	case *ast.UnaryExpr:
		return e.Op != token.AND && e.Op != token.ARROW && takesType(e.X)
	case *ast.BinaryExpr:
		switch e.Op {
		case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ, token.SHL, token.SHR:
			return true
		}
		return takesType(e.X) || takesType(e.Y)
	}
	return false
}

// A receiver is what a call with the form x.M(), where M is a method, needs of x.
type receiver struct {
	x       ast.Expr
	settled bool // x is the same until the call
	// Otherwise, what the method gets: op x path, where op can be "&" or "*", and path are
	// the embedded fields up to the one that has the method.
	op, path string
}

// receiver returns the one of call, or nil if it does not have that form. It is also nil if
// the method is of an embedded field whose name cannot be in the code.
func (l *lowerer) receiver(call *ast.CallExpr) *receiver {
	fun, ok := withoutIndex(call.Fun).(*ast.SelectorExpr)
	if !ok {
		return nil
	}
	sel := l.types.Info.Selections[fun]
	if sel == nil || sel.Kind() != types.MethodVal {
		return nil
	}

	r := &receiver{x: fun.X}
	t, named := sel.Recv(), true
	before, twice := false, false // whether there is a pointer, or two, before the last type
	for _, i := range sel.Index()[:len(sel.Index())-1] {
		if p, ok := t.Underlying().(*types.Pointer); ok {
			before, twice = true, before
			t = p.Elem()
		}
		f := t.Underlying().(*types.Struct).Field(i)
		named = named && (f.Exported() || f.Pkg() == l.types.Pkg)
		r.path += "." + f.Name()
		t = f.Type()
	}
	switch {
	case !isPointer(t) && hasPointerReceiver(sel): // a variable
		r.op = "&"
		if before {
			r.settled = !twice && l.isSettled(fun.X)
		} else {
			r.settled, r.path = l.isFixed(fun.X), ""
		}
	case isPointer(t) && !hasPointerReceiver(sel):
		r.op = "*"
	default:
		r.settled = !before && l.isSettled(fun.X)
	}
	if !r.settled && r.path != "" && !named {
		return nil
	}
	return r
}

// takesAddress reports whether sel, the x.M of a method, is for the address of x, which is
// a variable.
func takesAddress(sel *types.Selection) bool {
	through, _ := pointers(sel)
	return hasPointerReceiver(sel) && !through
}

// hasPointerReceiver reports whether the method of sel is of a pointer.
func hasPointerReceiver(sel *types.Selection) bool {
	recv := sel.Obj().(*types.Func).Signature().Recv()
	return recv != nil && isPointer(types.Unalias(recv.Type()))
}

func isPointer(t types.Type) bool {
	_, ok := t.Underlying().(*types.Pointer)
	return ok
}

// pointers reports whether there is a pointer between the x of sel, the x.f of a field or
// the x.M of a method, and what has the field or the method: x, or an embedded field.
// twice reports whether there is another one after the first.
func pointers(sel *types.Selection) (through, twice bool) {
	t := sel.Recv()
	through = isPointer(t)
	index := sel.Index()
	for _, i := range index[:len(index)-1] {
		if p, ok := t.Underlying().(*types.Pointer); ok {
			t = p.Elem()
		}
		t = t.Underlying().(*types.Struct).Field(i).Type()
		if isPointer(t) {
			through, twice = true, through
		}
	}
	return through, twice
}

// isSettled reports whether the value of e cannot change, nor its evaluation do anything:
// it can be evaluated at any time after now.
func (l *lowerer) isSettled(e ast.Expr) bool { return l.isSame(e, l.changing()) }

// isSame is isSettled if changing has the variables that can change.
func (l *lowerer) isSame(e ast.Expr, changing map[types.Object]bool) bool {
	e = ast.Unparen(e)
	info := l.types.Info
	if tv, ok := info.Types[e]; ok && (tv.Value != nil || tv.IsNil() || tv.IsType() || tv.IsBuiltin()) {
		return true
	}
	switch e := e.(type) {
	case *ast.FuncLit, *ast.LambdaExpr:
		return true
	case *ast.Ident:
		switch obj := info.Uses[e].(type) {
		case *types.Func:
			return true
		case *types.Var:
			return obj.Parent() != nil && obj.Parent() != obj.Pkg().Scope() && !changing[obj]
		}
	case *ast.SelectorExpr:
		sel := info.Selections[e]
		switch {
		case sel == nil: // a name of a package
			_, isVar := info.Uses[e.Sel].(*types.Var)
			return !isVar
		case sel.Kind() == types.MethodExpr:
			return true
		case sel.Kind() == types.FieldVal:
			through, _ := pointers(sel)
			return !through && l.isSame(e.X, changing)
		}
	case *ast.IndexExpr: // an instance of a generic function
		return l.isInstance(e.X)
	case *ast.IndexListExpr:
		return l.isInstance(e.X)
	case *ast.CompositeLit: // a new value each time, but with the same elements
		t := info.TypeOf(e)
		if t == nil {
			return false
		}
		// Only a struct has no elements: also one whose & is left out, or a type parameter.
		_, under := types.Elements(t)
		_, isMap := under.(*types.Map)
		isStruct := under == nil
		for _, elt := range e.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				if !isStruct && !l.isSame(kv.Key, changing) { // the key of a struct is the name of a field
					return false
				}
				if isMap && canFailHash(info.TypeOf(kv.Key)) { // the literal can panic now
					return false
				}
				elt = kv.Value
			}
			if !l.isSame(elt, changing) {
				return false
			}
		}
		return true
	case *ast.UnaryExpr:
		switch e.Op {
		case token.AND:
			return l.isFixed(e.X)
		case token.ADD, token.SUB, token.XOR, token.NOT:
			return l.isSame(e.X, changing)
		}
	case *ast.BinaryExpr:
		switch e.Op {
		case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT, token.LAND, token.LOR:
			return l.isSame(e.X, changing) && l.isSame(e.Y, changing)
		}
	case *ast.CallExpr:
		if len(e.Args) != 1 {
			break
		}
		fun, t := ast.Unparen(e.Fun), info.TypeOf(e.Args[0])
		if t == nil { // it has an error
			break
		}
		t = t.Underlying()
		_, isBasic := t.(*types.Basic)
		_, isSlice := t.(*types.Slice)
		id, ok := fun.(*ast.Ident)
		if info.Types[fun].IsType() && (isBasic || isPointer(t)) || // a conversion
			ok && info.Types[fun].IsBuiltin() && (id.Name == "len" || id.Name == "cap") && (isBasic || isSlice) {
			return l.isSame(e.Args[0], changing)
		}
	case *ast.TryExpr: // the x of x?.f, which is not nil here
		return l.isNilSafe(e) && l.isSame(e.X, changing)
	}
	return false
}

// canFailHash reports whether hashing a value of type t, as a key of a map, can panic: an
// interface can have a value whose type cannot be compared. The underlying type of a type
// parameter is an interface.
func canFailHash(t types.Type) bool {
	if t == nil {
		return false
	}
	switch u := t.Underlying().(type) {
	case *types.Interface:
		return true
	case *types.Array:
		return canFailHash(u.Elem())
	case *types.Struct:
		for i := range u.NumFields() {
			if canFailHash(u.Field(i).Type()) {
				return true
			}
		}
	}
	return false
}

// isInstance reports whether e, which has an index, is a generic function.
func (l *lowerer) isInstance(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		_, ok := l.types.Info.Uses[e].(*types.Func)
		return ok
	case *ast.SelectorExpr:
		_, ok := l.types.Info.Uses[e.Sel].(*types.Func)
		return ok && l.types.Info.Selections[e] == nil
	}
	return false
}

// isFixed reports whether e is always the same variable.
func (l *lowerer) isFixed(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		v, ok := l.types.Info.Uses[e].(*types.Var)
		l.changing()
		return ok && !l.shared[v]
	case *ast.SelectorExpr:
		sel := l.types.Info.Selections[e]
		if sel == nil { // a name of a package
			_, ok := l.types.Info.Uses[e.Sel].(*types.Var)
			return ok
		}
		if sel.Kind() != types.FieldVal {
			return false
		}
		through, twice := pointers(sel)
		if through {
			return !twice && l.isSettled(e.X)
		}
		return l.isFixed(e.X)
	}
	return false
}

// hasElements reports whether the elements of a value of type t, if it has them, are part of
// it: those of an array are, and those of a slice are not.
func hasElements(t types.Type) bool {
	if t == nil {
		return false
	}
	switch t.Underlying().(type) {
	case *types.Array, *types.Interface: // a type parameter can be an array
		return true
	}
	return false
}

// variableOf returns the variable that has e inside, or that is e. It is nil if there is
// none, or it is not known which one it is.
func (l *lowerer) variableOf(e ast.Expr) *types.Var {
	info := l.types.Info
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		v, _ := info.Uses[e].(*types.Var)
		return v
	case *ast.SelectorExpr:
		if sel := info.Selections[e]; sel != nil && sel.Kind() == types.FieldVal && !isPointer(sel.Recv()) {
			return l.variableOf(e.X)
		}
	case *ast.IndexExpr:
		if hasElements(info.TypeOf(e.X)) {
			return l.variableOf(e.X)
		}
	}
	return nil
}

// changing returns the variables of the file that something can give another value after
// their declaration.
func (l *lowerer) changing() map[types.Object]bool {
	if l.changed != nil {
		return l.changed
	}
	l.changed = make(map[types.Object]bool)
	info := l.types.Info
	change := func(e ast.Expr) { // e, or a part of it, changes
		if v := l.variableOf(e); v != nil {
			l.changed[v] = true
		}
	}
	define := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok && info.Defs[id] != nil {
			l.changed[info.Defs[id]] = true
		}
	}
	results := func(list *ast.FieldList) { // a return statement gives them values
		if list != nil {
			for _, f := range list.List {
				for _, id := range f.Names {
					define(id)
				}
			}
		}
	}
	// Until Go 1.22, all the iterations of a loop had the same variables. go vet does not
	// like a function that has one of them, even if it is for its address.
	v := l.goVersion()
	shared := v != "" && version.Compare(v, "go1.22") < 0
	l.shared = make(map[types.Object]bool)
	share := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok && shared && info.Defs[id] != nil {
			define(id)
			l.shared[info.Defs[id]] = true
		}
	}
	ast.Inspect(l.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			for _, e := range n.Lhs {
				change(e)
			}
		case *ast.IncDecStmt:
			change(n.X)
		case *ast.ForStmt:
			if s, ok := n.Init.(*ast.AssignStmt); ok {
				for _, e := range s.Lhs {
					share(e)
				}
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{n.Key, n.Value} {
				if e == nil {
					continue
				}
				change(e)
				share(e)
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				change(n.X)
			}
		case *ast.SliceExpr:
			if hasElements(info.TypeOf(n.X)) {
				change(n.X)
			}
		case *ast.SelectorExpr:
			if sel := info.Selections[n]; sel != nil && sel.Kind() == types.MethodVal && takesAddress(sel) {
				change(n.X)
			}
		case *ast.FuncType:
			results(n.Results)
		case *ast.LambdaExpr:
			results(n.Results)
		}
		return true
	})
	return l.changed
}

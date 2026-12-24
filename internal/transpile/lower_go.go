package transpile

import (
	"bytes"
	"cmp"
	"go/token"
	"go/version"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Several calls at the same time:
//
//	user, orders := go (api.User(ctx, id), api.Orders(ctx, id))?
//
//	var (
//		user       *User
//		orders     []Order
//		err1, err2 error
//		wg         sync.WaitGroup
//	)
//	wg.Go(func() { user, err1 = api.User(ctx, id) })
//	wg.Go(func() { orders, err2 = api.Orders(ctx, id) })
//	wg.Wait()
//	if err := cmp.Or(err1, err2); err != nil {
//		return nil, err
//	}
//
// What the calls need is evaluated before any of them runs, as Go does in a go statement: what
// can change goes into a variable, as in an errdefer (see later). So a goroutine only reads
// what nothing changes.
//
// An Editor translation does the calls one after the other, which has the same types.

// A goResult is a result of one of the calls of a GoExpr.
type goResult struct {
	typ   types.Type
	isErr bool       // it is for the "?" after the calls
	name  string     // of the variable; "_" if the source has it, and empty if nothing uses it
	id    *ast.Ident // the one in the source that declares the variable, or nil
}

// goResults returns the results of each call of e. tried tells whether there is a "?" after
// them. If they are not known, because of an error, ok is false.
func (l *lowerer) goResults(e *ast.GoExpr, tried bool) (groups [][]*goResult, ok bool) {
	info := l.needTypes()
	for _, call := range e.Calls {
		if _, ok := ast.Unparen(call).(*ast.CallExpr); !ok && l.mode != Editor {
			return nil, false
		}
		var list []*goResult
		tv, known := info.Types[ast.Unparen(call)]
		switch t := tv.Type.(type) {
		case nil:
			if !known || !tv.IsVoid() {
				return nil, false
			}
		case *types.Tuple:
			for v := range t.Variables() {
				list = append(list, &goResult{typ: v.Type()})
			}
		default:
			if t == types.Typ[types.Invalid] {
				return nil, false
			}
			if !tv.IsVoid() {
				list = append(list, &goResult{typ: types.Default(t)}) // a constant, in the code for the editor
			}
		}
		if n := len(list) - 1; tried && n >= 0 && endsInError([]types.Type{list[n].typ}) {
			list[n].isErr = true
		}
		groups = append(groups, list)
	}
	return groups, len(groups) > 1
}

// valueResults returns the results that are not for the "?".
func valueResults(groups [][]*goResult) []*goResult {
	var list []*goResult
	for _, g := range groups {
		for _, r := range g {
			if !r.isErr {
				list = append(list, r)
			}
		}
	}
	return list
}

// goExpr writes statements that do the calls of e, and returns the code for their results.
func (l *lowerer) goExpr(e *ast.GoExpr) code {
	groups, ok := l.goResults(e, false)
	if !ok {
		return l.notGo(e)
	}
	list := valueResults(groups)
	if len(list) == 0 {
		l.fail(e) // it has no value
		return l.notGo(e)
	}
	names := l.nameResults(list, e)
	l.together(e, nil, groups)
	l.gen("; ", e.End())
	return l.ref(names, e)
}

// nameResults gives names to the results in list, and returns the code for the value of e,
// which has them.
func (l *lowerer) nameResults(list []*goResult, e ast.Expr) string {
	for i, r := range list {
		if i > 0 && !l.several[e] { // an Editor translation
			continue
		}
		r.name = l.newName()
	}
	if !l.several[e] {
		list = list[:1]
	}
	return resultNames(list)
}

// resultNames returns the variables for the results in list, or nothing if there are none.
func resultNames(list []*goResult) string {
	names := make([]string, len(list))
	hasName := false
	for i, r := range list {
		names[i] = cmp.Or(r.name, "_")
		hasName = hasName || r.name != ""
	}
	if !hasName {
		return ""
	}
	return strings.Join(names, ", ")
}

// goStmt writes the calls of e, whose results nothing uses. try is the "?" after them, or nil.
func (l *lowerer) goStmt(e *ast.GoExpr, try *ast.TryExpr) {
	groups, ok := l.goResults(e, try != nil)
	if !ok {
		l.add(l.notGo(e))
		return
	}
	l.together(e, try, groups)
	if try != nil {
		l.gen("; ", e.End())
		l.checkErrors(try, groups)
	}
}

// goTry is goExpr for calls that have a "?".
func (l *lowerer) goTry(try *ast.TryExpr, e *ast.GoExpr) code {
	groups, ok := l.goResults(e, true)
	if !ok {
		return l.notGo(e)
	}
	list := valueResults(groups)
	if len(list) == 0 {
		l.fail(e)
		return l.notGo(e)
	}
	names := l.nameResults(list, try)
	l.together(e, try, groups)
	l.gen("; ", e.End())
	l.checkErrors(try, groups)
	l.gen("; ", try.End())
	return l.ref(names, try)
}

// assignGo writes the code for s, which declares variables for the results of e, if they can
// be those of the calls. It reports whether they can. try is the "?" after the calls, or nil.
func (l *lowerer) assignGo(s *ast.AssignStmt, e *ast.GoExpr, try *ast.TryExpr) bool {
	groups, ok := l.goResults(e, try != nil)
	list := valueResults(groups)
	if !ok || l.mode == Editor || len(list) != len(s.Lhs) {
		return false
	}
	for i, v := range s.Lhs {
		id, ok := v.(*ast.Ident)
		if !ok {
			return false
		}
		if id.Name == "_" {
			list[i].name = "_"
			continue
		}
		if s.Tok != token.DEFINE || l.types.Info.Defs[id] == nil || mentions(e, id.Name) ||
			try != nil && (try.Context != nil && mentions(try.Context, id.Name) || l.mentionsResults(id.Name) || id.Name == "error" || id.Name == "nil") {
			return false // it would have another meaning there
		}
		for _, g := range groups {
			for _, r := range g {
				if text, _ := l.typeText(r.typ, id.Pos(), "", ""); hasWord(text, id.Name) {
					return false
				}
			}
		}
		list[i].name, list[i].id = id.Name, id
	}
	defer func(saved []string) { l.hiding = saved }(l.hiding)
	for _, r := range list {
		if r.id != nil {
			l.hiding = append(l.hiding[:len(l.hiding):len(l.hiding)], r.name)
		}
	}
	if from := s.Lhs[0].Pos(); l.mode == Plain {
		l.looseComments(from, e.Lparen)
	}
	l.together(e, try, groups)
	if try != nil {
		l.gen("; ", e.End())
		l.checkErrors(try, groups)
	}
	return true
}

// together writes the statements that do the calls of e at the same time and wait for them.
// groups has the results of each one, whose variables it declares. try is the "?" after them, or nil.
func (l *lowerer) together(e *ast.GoExpr, try *ast.TryExpr, groups [][]*goResult) {
	if l.mode == Editor {
		l.oneByOne(e, groups)
		return
	}
	var errs []*goResult
	for _, g := range groups {
		for _, r := range g {
			if r.isErr {
				errs = append(errs, r)
			}
		}
	}
	for _, r := range errs {
		r.name = l.newError()
	}

	// What can change is evaluated first.
	calls := make([]code, len(e.Calls))
	for i, arg := range e.Calls {
		call := ast.Unparen(arg).(*ast.CallExpr)
		if l.mode == reference {
			continue // grouped writes it, after the variables
		}
		if calls[i] = l.inlined(call); calls[i] == nil {
			calls[i] = l.later(call, "a call of go (...)")
		}
	}

	group := l.numbered("wg")
	l.declareResults(e, try, groups, errs, group)
	from := e.Lparen + 1
	for i, c := range calls {
		at := e.Calls[i].Pos()
		if l.mode == Plain {
			l.looseComments(from, at)
		}
		from = e.Calls[i].End()
		if l.mode == reference {
			l.add(l.grouped(ast.Unparen(e.Calls[i]).(*ast.CallExpr), groups[i], group))
			l.gen("; ", from)
			continue
		}
		names := resultNames(groups[i])
		if names != "" {
			names += " = "
		}
		if l.hasGroups() {
			l.gen(group+".Go(func() { "+names, at)
			l.add(c)
			l.gen(" }); ", from)
		} else {
			l.gen(group+".Add(1); go func() { defer "+group+".Done(); "+names, at)
			l.add(c)
			l.gen(" }(); ", from)
		}
	}
	if l.mode == Plain {
		l.looseComments(from, e.End()-1)
	}
	l.gen(group+".Wait()", e.End())
}

// declareResults writes the declaration of the variables for the results in groups, and of
// the sync.WaitGroup called group. errs are those for the "?", which is try.
func (l *lowerer) declareResults(e *ast.GoExpr, try *ast.TryExpr, groups [][]*goResult, errs []*goResult, group string) {
	var specs []code
	add := func(name code, typ string) {
		specs = append(specs, append(name, gen(" "+typ, l.offset(e.Go))...))
	}
	for i, g := range groups {
		for _, r := range g {
			if r.isErr || r.name == "_" || r.name == "" {
				continue
			}
			text, err := l.typeText(r.typ, e.Calls[i].Pos(), "cannot name the type of a result of this call", "do the call in a function literal whose results have types that you can name")
			if err != nil {
				l.problem(err)
			}
			if text == "" {
				l.fail(e)
				text = "any"
			}
			name := gen(r.name, l.offset(e.Calls[i].Pos()))
			if r.id != nil {
				name = l.source(r.id.Pos(), r.id.End())
			}
			add(name, text)
		}
	}
	if len(errs) > 0 {
		typ := ""
		if try.Context == nil { // the function returns one of them
			typ = l.errorResultText(e.Go)
		} else {
			typ = l.builtin("error", e.Go)
		}
		add(gen(resultNames(errs), l.offset(e.Go)), typ)
	}
	if l.mode == reference {
		add(gen(group, l.offset(e.Go)), "calls")
	} else {
		add(gen(group, l.offset(e.Go)), l.stdPackage("sync", e.Go)+".WaitGroup")
	}
	l.declareAll(specs, e.Go)
}

// grouped returns the statement that adds call to those that group does, in a reference
// translation. Go evaluates what the call needs, and a function of the test does the rest:
// see onError.
func (l *lowerer) grouped(call *ast.CallExpr, results []*goResult, group string) code {
	pointers := ""
	for _, r := range results {
		if r.name == "_" || r.name == "" {
			pointers += ", nil"
		} else {
			pointers += ", &" + r.name
		}
	}
	head := gen("inGroup(&"+group+", ", l.offset(call.Pos()))
	if l.early(call) > 0 { // see callClosure
		c := l.expr(call)
		last := &c[len(c)-1]
		last.text = strings.TrimSuffix(last.text, "()") + pointers + ")()"
		return append(head, c...)
	}
	var values []code
	for _, e := range l.operandsOf(call) {
		values = append(values, l.expr(e))
	}
	values[0] = append(values[0], gen(pointers+")", l.offset(call.Fun.End()))...)
	return append(head, l.withOperands(call, values)...)
}

// checkErrors writes an if statement that returns the first error of the calls with the "?"
// try, if there is one. groups has their results.
func (l *lowerer) checkErrors(try *ast.TryExpr, groups [][]*goResult) {
	var names []string
	for _, g := range groups {
		for _, r := range g {
			if r.isErr && l.mode == Editor && !isError(r.typ) && (try.Context != nil || isError(l.errorResult())) { // the variable has the type of the call
				names = append(names, l.builtin("error", try.Question)+"("+r.name+")")
			} else if r.isErr {
				names = append(names, r.name)
			}
		}
	}
	at := try.Question
	if len(names) == 0 {
		l.fail(try)
		return
	}
	err := names[0]
	if len(names) > 1 && l.mode != reference && (l.mode == Editor || l.isSince("go1.22")) {
		err = l.errorName()
		l.gen("if "+err+" := "+l.stdPackage("cmp", at)+".Or("+strings.Join(names, ", ")+"); "+err+" != "+l.builtin("nil", at)+" { ", at)
		l.returnError(try, err)
		l.gen(" }", try.End())
		return
	}
	for _, name := range names[1:] {
		l.gen("if "+err+" == "+l.builtin("nil", at)+" { "+err+" = "+name+" }; ", at)
	}
	l.checkError(try, err)
}

// oneByOne writes the calls of e in an Editor translation.
func (l *lowerer) oneByOne(e *ast.GoExpr, groups [][]*goResult) {
	l.nextCall(e)
	for i, call := range e.Calls {
		if i > 0 {
			l.gen("; ", call.Pos())
		}
		for _, r := range groups[i] {
			if r.isErr {
				r.name = l.newName()
			}
		}
		c := l.expr(call)
		if names := resultNames(groups[i]); strings.Trim(names, "_, ") != "" {
			l.gen(names+" := ", call.Pos())
		} else if names != "" {
			l.gen(names+" = ", call.Pos())
		}
		l.add(c)
	}
}

// notGo returns the code for e in an Editor translation, if it is not valid: the last one of
// the calls, after the others. If it is not a call, somebody can be writing it, and what comes
// next would be a part of it without parentheses.
func (l *lowerer) notGo(e *ast.GoExpr) code {
	l.failed()
	l.nextCall(e)
	if len(e.Calls) == 0 {
		return gen("nil", l.offset(e.Go))
	}
	last := len(e.Calls) - 1
	for _, call := range e.Calls[:last] {
		c := l.expr(call)
		l.gen("_ = ", call.Pos())
		l.add(c)
		l.gen("; ", call.End())
	}
	c := l.expr(e.Calls[last])
	if _, ok := e.Calls[last].(*ast.CallExpr); !ok {
		at := e.Calls[last]
		c = append(append(gen("(", l.offset(at.Pos())), c...), gen(")", l.offset(at.End()))...)
	}
	return c
}

// nextCall writes, in an Editor translation, a statement with what is after the last comma of
// e, if there is no call yet: where somebody is writing one, gopls has what can be there.
func (l *lowerer) nextCall(e *ast.GoExpr) {
	from := e.Lparen + 1
	if n := len(e.Calls); n > 0 {
		if from = e.Calls[n-1].End(); from > e.Rparen {
			return // there is no ")"
		}
		between := l.Src[l.offset(from):l.offset(e.Rparen)]
		comma := len(between) - len(bytes.TrimLeft(between, " \t\r\n"))
		if comma == len(between) || between[comma] != ',' {
			return
		}
		from += token.Pos(comma) + 1
	}
	if from <= e.Rparen && len(bytes.TrimSpace(l.Src[l.offset(from):l.offset(e.Rparen)])) == 0 {
		l.copy(from, e.Rparen)
		l.gen("; ", e.Rparen)
	}
}

// newError returns a new name for a variable that holds an error.
func (l *lowerer) newError() string {
	for {
		l.errs++
		if name := "err" + strconv.Itoa(l.errs); name != l.errName && !l.names[name] && !l.isGlobal(name) {
			return name
		}
	}
}

// hasGroups reports whether sync.WaitGroup has the method Go in the version of the file.
func (l *lowerer) hasGroups() bool { return l.isSince("go1.25") }

// isSince reports whether the version of Go of the file is v or one after it.
func (l *lowerer) isSince(v string) bool {
	of := l.goVersion()
	return of == "" || version.Compare(of, v) >= 0
}

// resultTypes returns the types in list.
func resultTypes(list []*goResult) []types.Type {
	all := make([]types.Type, len(list))
	for i, r := range list {
		all[i] = r.typ
	}
	return all
}

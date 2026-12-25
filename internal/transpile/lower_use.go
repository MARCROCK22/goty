package transpile

import (
	"fmt"
	goast "go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Variables whose value is closed at the end of their block. In the body of a function, a
// deferred call closes it:
//
//	use f := os.Create(path)?
//
//	f, err := os.Create(path)
//	if err != nil {
//		return err
//	}
//	defer func() { err = cmp.Or(err, f.Close()) }()
//
// In another block, what comes from the use to the end of the block goes into a function
// literal, whose end is that of the block. If something leaves the block, such as a return or
// a break statement, the first result says what:
//
//	for _, path := range paths {
//		use f := os.Open(path)?
//		if isEmpty(f) { continue }
//		if has(f, word) { return path, nil }
//	}
//
//	for _, path := range paths {
//		if done, tmp1, err := func() (_ bool, _ string, err error) {
//			f, err := os.Open(path)
//			if err != nil {
//				return false, "", err
//			}
//			defer func() { err = cmp.Or(err, f.Close()) }()
//			if isEmpty(f) { return false, "", nil }
//			if has(f, word) { return true, path, nil }
//			return false, "", nil
//		}(); done || err != nil {
//			return tmp1, err
//		}
//	}
//
// If nothing goes on after the block, the function around can return what the literal does.

// A region is the statements of an inner block that go into a function literal.
type region struct {
	uses   map[*ast.UseStmt]bool      // those in its list of statements
	typ    types.Type                 // of the code that says how the block ends; nil if it has none
	prefix string                     // what a return statement has before the values
	exits  map[*ast.BranchStmt]string // the code for the statements that leave the block, in Go
	source *ast.FuncType              // the type of the function around in the source, or nil
	closer string                     // in a reference translation, the variable for what to close
}

func (r *region) holds(s *ast.UseStmt) bool { return r != nil && r.uses[s] }

// A usePlace is where the list of statements of a use is.
type usePlace struct {
	loop   bool   // it is the body of a loop
	clause bool   // it is that of a clause of a switch or select statement
	label  string // of the loop, or of the switch or select statement
}

// inspectUse looks at the last node of stack, a use statement.
func (l *lowerer) inspectUse(stack []ast.Node) {
	l.needTypes()
	for _, n := range stack {
		l.changes[n] = true
	}
	s := stack[len(stack)-1].(*ast.UseStmt)
	closing := l.types.Info.Closings[s]
	if closing == nil || l.mode == Editor || !closing.Inner {
		return
	}
	// The statements that leave the block are others in a function literal.
	at := len(stack) - 2
	var place usePlace
	var list []ast.Stmt
	switch n := stack[at].(type) {
	case *ast.BlockStmt:
		list = n.List
		switch loop := stack[at-1].(type) {
		case *ast.ForStmt:
			place.loop = loop.Body == n
		case *ast.RangeStmt:
			place.loop = loop.Body == n
		}
		at--
	case *ast.CaseClause:
		list, place.clause = n.Body, true
		at -= 2
	case *ast.CommClause:
		list, place.clause = n.Body, true
		at -= 2
	}
	if labeled, ok := stack[at-1].(*ast.LabeledStmt); ok && (place.loop || place.clause) {
		place.label = labeled.Label.Name
	}
	l.usePlaces[s] = place
	for _, s := range list {
		l.changeLeaving(s)
	}
}

// changeLeaving records that the statements in s that can leave its block change, and those
// around them.
func (l *lowerer) changeLeaving(s ast.Stmt) {
	var stack []ast.Node
	ast.Inspect(s, func(n ast.Node) bool {
		switch n.(type) {
		case nil:
			stack = stack[:len(stack)-1]
			return true
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		}
		stack = append(stack, n)
		switch n.(type) {
		case *ast.ReturnStmt, *ast.BranchStmt:
			for _, n := range stack {
				l.changes[n] = true
			}
		}
		return true
	})
}

// useStmt writes the code for s.
func (l *lowerer) useStmt(s *ast.UseStmt) {
	l.looseComments(s.Use+token.Pos(len("use")), s.Decl.Pos())
	if e, ok := s.Decl.(*ast.ExprStmt); ok && l.mode == Editor {
		if id, ok := e.X.(*ast.Ident); ok { // somebody is writing its name, which is a new one
			l.gen("var ", id.Pos())
			l.copy(id.Pos(), id.End())
			l.gen(" any; _ = "+id.Name, id.End())
			return
		}
	}
	l.stmt(s.Decl)
	var id *ast.Ident
	if d, ok := s.Decl.(*ast.AssignStmt); ok && len(d.Lhs) == 1 {
		id, _ = d.Lhs[0].(*ast.Ident)
	}
	if l.mode == Editor { // the variable is used
		if id != nil && id.Name != "_" {
			l.gen("; _ = "+id.Name, s.End())
		}
		return
	}
	closing := l.needTypes().Closings[s]
	if closing == nil || id == nil {
		l.fail(s)
		return
	}
	end, name := s.End(), id.Name
	switch {
	case l.mode == reference:
		l.gen("; "+l.referenceClose(s), end)
		l.gen(ifElse(closing.Err, "return "+name+".Close() })", name+".Close(); return nil })"), end)
	case !closing.Err && l.closesNow(closing.Var):
		l.gen("; defer "+name+".Close()", end)
	case !closing.Err:
		l.gen("; defer func() { "+name+".Close() }()", end)
	default:
		if l.fn.failure == "" {
			l.fail(s) // the function does not return an error
		}
		failure := l.fn.failure // nothing hides it in the list of statements of the function
		if l.isSince("go1.22") {
			l.gen("; defer func() { "+failure+" = "+l.stdPackage("cmp", end)+".Or("+failure+", "+name+".Close()) }()", end)
			return
		}
		err, null := l.newError(), l.builtin("nil", end)
		l.gen("; defer func() { if "+err+" := "+name+".Close(); "+failure+" == "+null+" { "+failure+" = "+err+" } }()", end)
	}
}

// closesNow reports whether a deferred call of the method Close of v, which evaluates the
// receiver before, closes the value that v has when the block ends.
func (l *lowerer) closesNow(v *types.Var) bool {
	if types.IsInterface(v.Type()) {
		_, param := types.Unalias(v.Type()).(*types.TypeParam)
		return !param || !l.changing()[v]
	}
	obj, index, indirect := types.LookupFieldOrMethod(v.Type(), true, v.Pkg(), "Close")
	f, ok := obj.(*types.Func)
	if !ok || f.Signature().Recv() == nil {
		return false
	}
	byPointer := isPointer(f.Signature().Recv().Type())
	if isPointer(v.Type()) {
		return byPointer && len(index) == 1
	}
	return !indirect && (byPointer || !l.changing()[v]) // of a part of the variable
}

// closes reports whether there is a use statement whose method Close returns an error in the
// list of the block body, that of a function.
func (l *lowerer) closes(body *ast.BlockStmt) bool {
	return slices.ContainsFunc(body.List, func(s ast.Stmt) bool {
		u, ok := s.(*ast.UseStmt)
		if !ok {
			return false
		}
		c := l.needTypes().Closings[u]
		return c != nil && c.Err
	})
}

// useStart returns the index in list, the statements of a block, of the first one that goes
// into a function literal, or -1 if there is none.
func (l *lowerer) useStart(list []ast.Stmt) int {
	if l.mode == Editor || l.fn == nil {
		return -1
	}
	first := slices.IndexFunc(list, func(s ast.Stmt) bool {
		u, ok := s.(*ast.UseStmt)
		if !ok || l.fn.region.holds(u) {
			return false
		}
		c := l.needTypes().Closings[u]
		return c != nil && c.Inner
	})
	if first <= 0 {
		return first
	}
	// In the literal, a := declares all its variables. One that the block declares before
	// has to go with it, if something can tell the difference, such as its type.
	start := first
	for k := first + 1; k < len(list); k++ {
		s := list[k]
		if labeled, ok := s.(*ast.LabeledStmt); ok {
			s = labeled.Stmt
		}
		d, ok := s.(*ast.AssignStmt)
		if !ok || d.Tok != token.DEFINE {
			continue
		}
		for _, v := range d.Lhs {
			id, ok := v.(*ast.Ident)
			if !ok {
				continue
			}
			old, ok := l.types.Info.Uses[id].(*types.Var)
			if !ok || old.Pos() >= list[start].Pos() || !l.types.Info.Converted[id] && !l.isMissed(old, list[:k], d.Rhs) {
				continue
			}
			from := slices.IndexFunc(list, func(s ast.Stmt) bool { return s.Pos() <= old.Pos() && old.Pos() < s.End() })
			if from < 0 || slices.ContainsFunc(list[from:first], l.isForFunction) {
				l.problem(&lowerError{id.Pos(), fmt.Sprintf("cannot assign to %s with := here, because the block declares it before its first use: declare the other variables with var, and assign with =", id.Name)})
				continue
			}
			start = from
			k = start // those that are now in it can have others
			break
		}
	}
	return start
}

// isForFunction reports whether s has something that is for the function around: a deferred
// call or recover.
func (l *lowerer) isForFunction(s ast.Stmt) bool {
	found := false
	ast.Inspect(s, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.BlockStmt:
			return !l.blocks[n]
		case *ast.DeferStmt:
			found = true
		case *ast.Ident:
			found = found || n.Name == "recover"
		}
		return !found
	})
	return found
}

// isMissed reports whether something can tell that the code after the statements in before,
// and rest, has another variable instead of v: something else has it, or nothing uses it.
func (l *lowerer) isMissed(v *types.Var, before []ast.Stmt, rest []ast.Expr) bool {
	if l.fn.hasGoto {
		return true
	}
	missed, used := false, false
	info := l.types.Info
	is := func(e ast.Expr) bool {
		for {
			switch x := ast.Unparen(e).(type) {
			case *ast.Ident:
				return info.Uses[x] == v
			case *ast.SelectorExpr:
				e = x.X
			case *ast.IndexExpr:
				e = x.X
			default:
				return false
			}
		}
	}
	assigned := make(map[ast.Expr]bool)
	visit := func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			missed = missed || l.usesObject(&ast.ParenExpr{X: n}, v)
			return false
		case *ast.LambdaExpr:
			missed = missed || l.usesObject(&ast.ParenExpr{X: n}, v)
			return false
		case *ast.UnaryExpr:
			missed = missed || n.Op == token.AND && is(n.X)
		case *ast.SliceExpr:
			missed = missed || is(n.X)
		case *ast.SelectorExpr:
			if sel := info.Selections[n]; sel != nil && sel.Kind() != types.FieldVal {
				missed = missed || is(n.X) // it can have the address of the variable
			}
		case *ast.AssignStmt:
			for _, e := range n.Lhs {
				assigned[e] = !n.Coalesce // that one reads it too
			}
		case *ast.IncDecStmt:
			assigned[n.X] = true
		case *ast.Ident:
			used = used || info.Uses[n] == v && !assigned[n]
		}
		return !missed
	}
	for _, s := range before {
		ast.Inspect(s, visit)
	}
	for _, e := range rest {
		ast.Inspect(e, visit)
	}
	return missed || !used
}

// An exit is a way to leave a block other than its end or a return statement.
type exit struct {
	stmt *ast.BranchStmt // one of the statements that do it
	name string          // of the way: its code, with the label
}

// exits returns how the statements of list, those from a use to the end of its block, can
// leave the block: whether some return statement does it, and the other ways, in the order of
// the source. ways has the name of the way for each statement that does it, which is empty for
// those that only go to the end of the block. falls tells whether the next clause of a switch
// statement comes after the block.
func (l *lowerer) exits(list []ast.Stmt, place usePlace, falls bool) (returns bool, others []exit, ways map[*ast.BranchStmt]string) {
	labels := make(map[string]bool)
	for _, s := range list {
		ast.Inspect(s, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit, *ast.LambdaExpr:
				return false
			case *ast.LabeledStmt:
				labels[n.Label.Name] = true
			}
			return true
		})
	}
	ways = make(map[*ast.BranchStmt]string)
	leave := func(s *ast.BranchStmt, name string) {
		ways[s] = name
		if name == "" && s.Label != nil {
			l.unlabeled[s.Label.Name] = true
		} else if name == "" {
			l.unlabeled[l.breaks[s]] = true
		}
		if name != "" && !slices.ContainsFunc(others, func(e exit) bool { return e.name == name }) {
			others = append(others, exit{s, name})
		}
	}
	loopLabel := "" // of the statement that a break without a label leaves
	branch := func(s *ast.BranchStmt, loops, breaks int) {
		switch {
		case l.ends[s]:
			returns = true
		case s.Tok == token.FALLTHROUGH:
		case s.Label != nil && labels[s.Label.Name]:
		case s.Tok == token.GOTO:
			leave(s, l.branchText(s))
		case s.Tok == token.CONTINUE && s.Label == nil:
			if loops == 0 {
				leave(s, ifElse(place.loop, "", "continue"))
			}
		case s.Tok == token.CONTINUE:
			leave(s, ifElse(place.loop && place.label == s.Label.Name, "", l.branchText(s)))
		case s.Label != nil:
			leave(s, ifElse(place.clause && !falls && place.label == s.Label.Name, "", l.branchText(s)))
		case breaks == 0:
			leave(s, ifElse(place.clause && !falls, "", "break"+loopLabel))
		}
	}
	for _, pass := range []bool{false, true} { // the first one looks for the label
		var stack []ast.Node
		loops, breaks := 0, 0
		count := func(n ast.Node, by int) {
			switch n.(type) {
			case *ast.ForStmt, *ast.RangeStmt:
				loops += by
				breaks += by
			case *ast.SelectStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
				breaks += by
			}
		}
		for _, s := range list {
			ast.Inspect(s, func(n ast.Node) bool {
				switch n := n.(type) {
				case nil:
					count(stack[len(stack)-1], -1)
					stack = stack[:len(stack)-1]
					return true
				case *ast.FuncLit, *ast.LambdaExpr:
					return false
				case *ast.BlockStmt:
					if l.blocks[n] {
						return false
					}
				case *ast.ReturnStmt:
					returns = true
				case *ast.BranchStmt:
					if pass {
						branch(n, loops, breaks)
					} else if n.Tok == token.BREAK && breaks == 0 && l.breaks[n] != "" {
						loopLabel = " " + l.breaks[n]
					}
				}
				count(n, 1)
				stack = append(stack, n)
				return true
			})
		}
	}
	return returns, others, ways
}

func ifElse[T any](c bool, x, y T) T {
	if c {
		return x
	}
	return y
}

// branchText returns the code for s, a statement with a label.
func (l *lowerer) branchText(s *ast.BranchStmt) string {
	label := s.Label.Name
	if name := l.gotos[s]; name != "" {
		label = name
	}
	return s.Tok.String() + " " + label
}

// branchStmt writes the code for s.
func (l *lowerer) branchStmt(s *ast.BranchStmt) {
	if l.ends[s] {
		l.endElement(s)
		return
	}
	if r := l.fn.region; r != nil {
		if text, ok := r.exits[s]; ok {
			l.add(code{{kind: generated, start: l.offset(s.Pos()), end: l.offset(s.End()), text: text}})
			return
		}
	}
	l.placeLabels(s)
	switch {
	case s.Label != nil && l.gotos[s] != "":
		l.copy(s.Pos(), s.Label.Pos())
		l.gen(l.gotos[s], s.Label.Pos())
	case s.Label == nil && l.breaks[s] != "":
		l.copy(s.Pos(), s.End())
		l.gen(" "+l.breaks[s], s.End())
	default:
		l.copy(s.Pos(), s.End())
	}
}

// returnTypes returns the types of the values of a return statement where the code is.
func (l *lowerer) returnTypes() []types.Type {
	list := l.resultTypes()
	if l.fn != nil && l.fn.region != nil && l.fn.region.typ != nil {
		list = list[1:]
	}
	return list
}

// returnHead returns the beginning of a return statement where the code is, up to its values.
func (l *lowerer) returnHead() string {
	if l.fn != nil && l.fn.region != nil {
		return "return " + l.fn.region.prefix
	}
	return "return "
}

// returnText returns a return statement with values where the code is.
func (l *lowerer) returnText(values ...string) string {
	return strings.TrimRight(l.returnHead()+strings.Join(values, ", "), ", ")
}

// useBlock writes list, the statements of a block from the first one that goes into a function
// literal (see useStart), and that literal ends at to.
func (l *lowerer) useBlock(list []ast.Stmt, to token.Pos, falls bool) {
	at := list[0].Pos()
	first := list[slices.IndexFunc(list, func(s ast.Stmt) bool { _, ok := s.(*ast.UseStmt); return ok })].(*ast.UseStmt)
	returns, others, ways := l.exits(list, l.usePlaces[first], falls)
	// Whether something goes on after the block, other than what leaves it: its last statement
	// can end, or some other one goes there.
	goesOn := falls || !l.types.Info.Terminating[first]
	if s, ok := list[len(list)-1].(*ast.BranchStmt); ok && ways[s] != "" {
		i := slices.IndexFunc(others, func(e exit) bool { return e.name == ways[s] })
		last := others[i]
		others = append(slices.Delete(others, i, i+1), last)
		goesOn = falls
	}
	for _, name := range ways {
		goesOn = goesOn || name == ""
	}
	uses := make(map[*ast.UseStmt]bool)
	for _, s := range list {
		if s, ok := s.(*ast.UseStmt); ok {
			uses[s] = true
		}
	}
	block := &ast.BlockStmt{Lbrace: at, List: list, Rbrace: to}
	r := &region{uses: uses, exits: make(map[*ast.BranchStmt]string), source: l.fn.typ}
	if l.fn.region != nil {
		r.source = l.fn.region.source
	}
	if l.mode == reference {
		l.referenceUse(r, block, returns, others, ways, goesOn)
		return
	}

	outer, arm, values := l.fn, l.arm, l.returnTypes()
	fails := endsInError(values) // the last value is the error
	if arm != nil {
		fails = arm.tries
	}
	hasErr := l.hasTry(block)
	if hasErr && !fails {
		l.fail(first)
	}

	// The last way to leave the block needs no code if nothing else is left.
	last := -1
	if !goesOn {
		last = len(others) - 1
	}
	direct := !goesOn && len(others) == 0
	kinds := len(others)
	if returns {
		kinds++
	}
	if last >= 0 {
		kinds--
	}

	var results []types.Type
	zero, isBool := "", kinds == 1
	yes := func(name string) string { return strconv.Quote(name) }
	switch {
	case direct || kinds == 0:
	case isBool:
		r.typ, zero = types.Typ[types.Bool], l.builtin("false", to)
		yes = func(string) string { return l.builtin("true", to) }
	default:
		r.typ, zero = types.Typ[types.String], `""`
	}
	if r.typ != nil {
		results = append(results, r.typ)
		r.prefix = zero + ", "
		if returns {
			r.prefix = yes("return") + ", "
		}
	}
	hasValues := direct || returns
	switch {
	case hasValues:
		results = append(results, values...)
	case hasErr:
		results = append(results, l.errorResult())
	}
	hasResultErr := fails && hasValues || hasErr

	vars := make([]*types.Var, len(results))
	for i, t := range results {
		vars[i] = types.NewParam(at, l.types.Pkg, "", t)
	}
	fn := &function{sig: types.NewSignatureType(nil, nil, nil, nil, types.NewTuple(vars...), false), region: r, each: l.fn.each}
	if hasValues {
		fn.results = len(values)
	}
	l.nameError(fn, block)

	// What a statement that leaves the block returns, for each way.
	rest, n := "", len(results)
	if hasResultErr {
		n--
	}
	for _, t := range results[ifElse(r.typ != nil, 1, 0):n] {
		rest += ", " + l.zero(t, to)
	}
	if hasResultErr {
		rest += ", " + l.builtin("nil", to)
	}
	giveBack := func(code string) string {
		if r.typ == nil {
			code = ""
		}
		return strings.TrimSpace("return " + strings.TrimPrefix(code+rest, ", "))
	}
	for s, name := range ways {
		code := zero
		if name != "" && (last < 0 || name != others[last].name) {
			code = yes(name)
		}
		r.exits[s] = giveBack(code)
	}

	c := l.capture(func() {
		l.gen("func() "+l.useResults(fn, results, at)+"{ ", at)
		l.markHelper(at)
		l.inFunction(fn, block, func() {
			if arm != nil {
				l.arm = &armBlock{inPlace: true, tries: arm.tries, to: sink{returns: true, typ: arm.to.typ, use: func(v ast.Expr, c code) {
					l.gen(l.returnHead(), v.Pos())
					if r.prefix == "" {
						c = l.returned(v, c)
					}
					l.add(c)
					if arm.tries {
						l.gen(", "+l.builtin("nil", v.End()), v.End())
					}
				}}}
			}
			c := l.capture(func() { l.stmts(list, at, to) })
			l.add(c)
			if len(results) > 0 && !endsBlock(l.text(c)) {
				l.gen("; "+giveBack(zero), to)
			}
		})
		l.gen(" }()", to)
	})
	l.fn, l.arm = outer, arm

	if direct {
		switch head := l.returnHead(); {
		case len(results) == 0:
			l.add(c)
			l.gen("; "+l.returnText(), to)
		case len(results) == 1 || head == "return ":
			l.gen(head, at)
			l.add(c)
		default:
			names := make([]string, len(results))
			for i := range names {
				names[i] = l.newName()
			}
			l.gen(strings.Join(names, ", ")+" := ", at)
			l.add(c)
			l.gen("; "+l.returnText(names...), to)
		}
		return
	}

	// What the function around does then.
	type way struct {
		cond string // empty for the last one of all
		do   func()
	}
	var then []way
	var names []string
	code := ""
	if r.typ != nil {
		code = l.useName(ifElse(isBool, "done", "next"))
		names = append(names, code)
	}
	test := func(name string) string {
		if isBool {
			return code
		}
		return code + " == " + yes(name)
	}
	err := ""
	if hasResultErr {
		err = l.errorNameInIf(l.errorResult())
	}
	if returns {
		var given []string
		for range len(values) - ifElse(fails, 1, 0) {
			given = append(given, l.newName())
		}
		if fails {
			given = append(given, err)
		}
		names = append(names, given...)
		cond := test("return")
		if hasErr {
			cond += " || " + err + " != " + l.builtin("nil", to)
		}
		then = append(then, way{cond, func() { l.gen(l.returnText(given...), to) }})
	} else if hasErr {
		names = append(names, err)
		then = append(then, way{err + " != " + l.builtin("nil", to), func() {
			value := &ast.BadExpr{From: to, To: to} // something in its place
			zeros, _ := l.zeros(&ast.TryExpr{X: value, Question: to})
			l.gen("return "+zeros+err, to)
		}})
	}
	for i, e := range others {
		cond := ""
		if i != last {
			cond = test(e.name)
		}
		then = append(then, way{cond, func() { l.leave(e) }})
	}
	switch {
	case len(then) == 0:
		l.add(c)
		return
	case then[0].cond == "":
		l.add(c)
		l.gen("; ", to)
		then[0].do()
		return
	}
	l.gen("if "+strings.Join(names, ", ")+" := ", at)
	l.add(c)
	l.gen("; ", to)
	for i, w := range then {
		if w.cond == "" {
			l.gen("; ", to)
			w.do()
			break
		}
		if i > 0 {
			l.gen(" else if ", to)
		}
		l.gen(w.cond+" { ", to)
		w.do()
		l.gen(" }", to)
	}
}

// markHelper writes, at the beginning of a function literal for the code at at, the calls of the
// method Helper of package testing that the function around always does before: what a test says
// of a failure has the line of the call of that function, and not one inside of it.
func (l *lowerer) markHelper(at token.Pos) {
	for _, name := range l.helpers(at) {
		l.gen(name+".Helper(); ", at)
	}
}

// helpers returns the names of the variables whose method Helper markHelper calls.
func (l *lowerer) helpers(at token.Pos) (names []string) {
	if l.mode == Editor || !slices.ContainsFunc(l.AST.Imports, func(s *ast.ImportSpec) bool { return s.Path.Value == `"testing"` }) {
		return nil
	}
	var body *ast.BlockStmt // of the innermost function
	ast.Inspect(l.AST, func(n ast.Node) bool {
		if n == nil || at < n.Pos() || n.End() <= at {
			return n == l.AST
		}
		switch n := n.(type) {
		case *ast.FuncDecl:
			body = n.Body
		case *ast.FuncLit:
			body = n.Body
		case *ast.LambdaExpr:
			body = n.Body
		}
		return true
	})
	if body == nil {
		return nil
	}
	info := l.types.Info
	for _, s := range body.List {
		if s.End() > at {
			break
		}
		e, ok := s.(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := ast.Unparen(e.X).(*ast.CallExpr)
		if !ok {
			continue
		}
		sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Helper" {
			continue
		}
		f, _ := info.Uses[sel.Sel].(*types.Func)
		if id, ok := ast.Unparen(sel.X).(*ast.Ident); ok && f != nil && f.Pkg() != nil && f.Pkg().Path() == "testing" && l.lookup(id.Name, at) == info.Uses[id] {
			names = append(names, id.Name)
		}
	}
	return names
}

// hasRegions reports whether the statements of some block go into a function literal.
func (l *lowerer) hasRegions() bool { return len(l.usePlaces) > 0 }

// withLabel writes with write a statement that has the label name, that of s, or one that the
// translation adds if s is nil. It leaves the label out if nothing uses it in the code, since
// what goes to it can be a return statement there.
func (l *lowerer) withLabel(name string, s *ast.LabeledStmt, write func()) {
	if !l.hasRegions() {
		write()
		return
	}
	c := l.capture(write)
	isUsed := !l.unlabeled[name] || l.goesTo(name, c) || s != nil && l.starts[s] == "" && l.hasGotoTo(s)
	for i := range c {
		if c[i].label != name {
			continue
		}
		if c[i].label = ""; !isUsed {
			c[i] = piece{kind: generated, start: c[i].start, end: c[i].start}
		}
	}
	l.add(c)
}

// goesTo reports whether c, the code for a statement, has a break or continue statement with the
// given label.
func (l *lowerer) goesTo(label string, c code) bool {
	f, err := parser.ParseFile(token.NewFileSet(), "", "package p; func _() {"+l.text(c)+"\n}", parser.SkipObjectResolution)
	if err != nil {
		return true
	}
	found := false
	goast.Inspect(f, func(n goast.Node) bool {
		switch n := n.(type) {
		case *goast.FuncLit:
			return false
		case *goast.BranchStmt:
			found = found || n.Label != nil && n.Label.Name == label
		}
		return !found
	})
	return found
}

// hasGotoTo reports whether there is a goto statement to s.
func (l *lowerer) hasGotoTo(s *ast.LabeledStmt) bool {
	info := l.needTypes()
	found := false
	ast.Inspect(l.AST, func(n ast.Node) bool {
		if n, ok := n.(*ast.BranchStmt); ok && n.Tok == token.GOTO && n.Label != nil {
			found = found || info.Uses[n.Label] == info.Defs[s.Label]
		}
		return !found
	})
	return found
}

// leave writes the statement that leaves a block as e, after the function literal with its
// statements.
func (l *lowerer) leave(e exit) {
	text := e.name
	if r := l.fn.region; r != nil {
		if t, ok := r.exits[e.stmt]; ok { // the block around is in one too
			text = t
		}
	}
	l.gen(text, e.stmt.End())
}

// useName returns name, or another one if the file has something with it.
func (l *lowerer) useName(name string) string {
	if l.names[name] || l.isGlobal(name) {
		return l.newName()
	}
	return name
}

// useResults returns the code for the results of fn, a function literal for a block, whose
// types are results.
func (l *lowerer) useResults(fn *function, results []types.Type, at token.Pos) string {
	if len(results) == 0 {
		return ""
	}
	texts := make([]string, len(results))
	for i, t := range results {
		if i == 0 && t == fn.region.typ {
			texts[i] = l.builtin(t.(*types.Basic).Name(), at)
			continue
		}
		text, err := l.typeText(t, at, "cannot name the type of a result of the function around this use", "do it in another function")
		if err != nil {
			l.problem(err)
		}
		if text == "" {
			l.failed()
			text = "any"
		}
		texts[i] = text
	}
	if len(texts) == 1 && fn.failure == "" {
		return texts[0] + " "
	}
	return "(" + strings.Join(fn.withName(texts), ", ") + ") "
}

// useReturn writes the code for s in the function literal of a block. The literal can have a
// result before those of the function around.
func (l *lowerer) useReturn(s *ast.ReturnStmt) {
	head, types := l.returnHead(), l.returnTypes()
	if l.mode == reference && len(s.Results) > 0 {
		c := l.operands(s.Results[0].Pos(), s.End(), s.Results)
		l.gen(l.referenceLeave(types, nil, s.Pos()), s.Pos())
		l.add(c)
		l.gen(")", s.End())
		return
	}
	if len(s.Results) == 0 {
		var values []string
		if len(types) > 0 {
			values = l.namedResults(s.Pos())
		}
		text := l.returnText(values...)
		if l.mode == reference {
			text = l.referenceLeave(types, gen(strings.Join(values, ", "), l.offset(s.Pos())), s.Pos())
		}
		l.add(code{{kind: generated, start: l.offset(s.Pos()), end: l.offset(s.End()), text: text}})
		return
	}
	first := s.Results[0]
	l.comments(s.Return+token.Pos(len("return")), first.Pos())
	if len(s.Results) == 1 && len(types) > 1 {
		c := l.operands(first.Pos(), s.End(), s.Results)
		// They are in variables already, unless it is a call and only its arguments need statements.
		x, isCall := ast.Unparen(first).(*ast.CallExpr)
		inVars := l.hoists[first] && !(isCall && l.chainOf(x) == nil)
		if inVars || head == "return " {
			l.gen(head, s.Pos())
			l.add(c)
			return
		}
		names := make([]string, len(types))
		for i := range names {
			names[i] = l.newName()
		}
		open, end := "", ""
		if l.fn.hasGoto {
			open, end = "{ ", " }"
		}
		l.gen(open+strings.Join(names, ", ")+" := ", s.Pos())
		l.add(c)
		l.gen("; "+l.returnText(names...)+end, s.End())
		return
	}
	if l.distribute(s, s.Results) {
		return
	}
	c := l.operands(first.Pos(), s.End(), s.Results)
	l.gen(head, s.Pos())
	l.add(c)
}

// namedResults returns the values of the results of the function around, those that it returns
// at pos with a return statement without values.
func (l *lowerer) namedResults(pos token.Pos) []string {
	var values []string
	for _, f := range l.fn.region.source.Results.List {
		if len(f.Names) == 0 {
			l.fail(f)
			return nil
		}
		for _, id := range f.Names {
			value := id.Name
			if value == "_" {
				value = l.zero(l.returnTypes()[len(values)], pos)
			}
			values = append(values, value)
		}
	}
	return values
}

// referenceUse writes the statements of block in a reference translation, where a function of
// the test calls what they do and closes the variables. What leaves the block is a panic.
func (l *lowerer) referenceUse(r *region, block *ast.BlockStmt, returns bool, others []exit, ways map[*ast.BranchStmt]string, goesOn bool) {
	at, to := block.Lbrace, block.Rbrace
	outer, arm, values := l.fn, l.arm, l.returnTypes()
	fails := arm == nil && len(values) > 0 && isError(values[len(values)-1])
	how, given := l.newName(), l.newName()
	r.closer = l.newName()
	for s, name := range ways {
		r.exits[s] = "leave(" + strconv.Quote(name) + ")"
	}
	fn := *outer
	fn.region = r
	l.fn = &fn
	if arm != nil {
		inner := *arm
		inner.to.use = func(v ast.Expr, c code) {
			l.gen(l.referenceLeave(values, nil, v.Pos()), v.Pos())
			l.add(c)
			l.gen(")", v.End())
		}
		l.arm = &inner
	}
	if !returns || len(values) == 0 {
		given = "_"
	}
	l.gen(fmt.Sprintf("if %s, %s := useBlock(%t, func(%s *closer) { ", how, given, fails, r.closer), at)
	l.stmts(block.List, at, to)
	l.fn, l.arm = outer, arm
	l.gen(" }); ", to)
	if returns {
		texts := l.typeTexts(values, at)
		for i, t := range texts {
			texts[i] = fmt.Sprintf("at[%s](%s, %d)", t, given, i)
		}
		text := "return " + strings.Join(texts, ", ")
		if l.fn.region != nil {
			text = `leave("return", ` + strings.Join(texts, ", ") + ")"
		}
		l.gen(how+` == "return" { `+text+" } else if ", to)
	}
	for _, e := range others {
		l.gen(how+" == "+strconv.Quote(e.name)+" { ", to)
		l.leave(e)
		l.gen(" } else if ", to)
	}
	l.gen(how+` != "" { panic("another end") }`, to)
	if len(values) > 0 && !goesOn {
		l.gen(`; panic("unreachable")`, to)
	}
}

// referenceClose returns the code that a reference translation has to close the variable of s,
// up to what does it.
func (l *lowerer) referenceClose(s *ast.UseStmt) string {
	switch {
	case l.fn.region.holds(s):
		return l.fn.region.closer + ".add(func() error { "
	case l.fn.failure == "":
		return "defer atEnd(nil, func() error { "
	}
	return "defer atEnd(&" + l.fn.failure + ", func() error { "
}

// referenceLeave returns the code to leave a block with the values of a return statement,
// whose types are list, in a reference translation. If values is nil, it is the code up to
// them.
func (l *lowerer) referenceLeave(list []types.Type, values code, pos token.Pos) string {
	var params, names []string
	for i, t := range l.typeTexts(list, pos) {
		name := "r" + strconv.Itoa(i)
		params, names = append(params, name+" "+t), append(names, name)
	}
	text := fmt.Sprintf(`func(%s) { leave("return", %s) }(`, strings.Join(params, ", "), strings.Join(names, ", "))
	if values != nil {
		text += l.text(values) + ")"
	}
	return text
}

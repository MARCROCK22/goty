package transpile

import (
	"bytes"
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// stmts writes the code from from to to, which holds the statements of list.
func (l *lowerer) stmts(list []ast.Stmt, from, to token.Pos) {
	start := l.useStart(list)
	for i, s := range list {
		l.copy(from, s.Pos())
		if i == start {
			end, last := to, len(list)-1
			for isEmpty(list[last]) { // its ';' can be what separates two clauses
				last--
				list, end = list[:last+1], list[last].End()
			}
			b, ok := list[last].(*ast.BranchStmt)
			falls := ok && b.Tok == token.FALLTHROUGH
			if falls {
				list, end = list[:last], b.Pos()
			}
			l.useBlock(list[i:], end, falls)
			if falls {
				l.gen("; ", end)
			}
			l.copy(end, to)
			return
		}
		l.keepLocals(s)
		l.stmt(s)
		from = s.End()
	}
	l.copy(from, to)
}

// isEmpty reports whether s is a statement without anything, which is only its ';' if it has one.
func isEmpty(s ast.Stmt) bool {
	_, ok := s.(*ast.EmptyStmt)
	return ok
}

func (l *lowerer) block(b *ast.BlockStmt) {
	l.copy(b.Lbrace, b.Lbrace+1)
	l.beginsBlock(b.List)
	l.blockEnd(b)
}

// blockEnd writes what is in a block after its "{".
func (l *lowerer) blockEnd(b *ast.BlockStmt) {
	end := b.Rbrace
	if !end.IsValid() {
		end = b.End()
	}
	l.stmts(b.List, b.Lbrace+1, end)
	l.copy(end, b.End())
}

// stmt writes the code for s.
func (l *lowerer) stmt(s ast.Stmt) {
	if bytes.HasPrefix(l.Src[l.offset(s.Pos()):], []byte("~")) {
		// Go parses it as the initial statement of a header, where its type checker
		// finds the error, and nowhere else.
		l.gen("{}", s.Pos())
		return
	}
	if !l.changes[s] {
		l.copy(s.Pos(), s.End())
		return
	}
	l.markAt(s.Pos())
	if name := l.labels[s]; name != "" {
		label := gen(name+": ", l.offset(s.Pos()))
		label[0].label = name
		l.pending[s.Pos()] = label
		l.withLabel(name, nil, func() { l.changedStmt(s) })
		return
	}
	l.changedStmt(s)
}

// changedStmt writes the code for s, which changes.
func (l *lowerer) changedStmt(s ast.Stmt) {
	if l.fn.hasGoto && l.hoists[s] && !declares(s) && !l.isTryStmt(s) && !l.isSimpleAssert(s) && !isCoalesce(s) {
		// A goto statement cannot jump over the variables that the code adds,
		// except where one that s declares is in the way already.
		l.gen("{ ", s.Pos())
		defer l.gen(" }", s.End())
	}
	switch s := s.(type) {
	case *ast.AssertStmt:
		l.assert(s)
	case *ast.AssignStmt:
		if s.Coalesce {
			l.coalesceAssign(s)
			return
		}
		l.assign(s)
	case *ast.BadStmt: // an errdefer, in an Editor translation
		l.add(code{{kind: generated, start: l.offset(s.From), end: l.offset(s.To), text: "defer"}})
	case *ast.BlockStmt:
		l.block(s)
	case *ast.BranchStmt:
		l.branchStmt(s)
	case *ast.DeclStmt:
		l.declStmt(s.Decl.(*ast.GenDecl))
	case *ast.ExprStmt:
		switch x := ast.Unparen(s.X).(type) {
		case *ast.IfExpr:
			l.fail(s) // not used
		case *ast.MatchExpr:
			if l.isMatchStmt(x) {
				l.match(x, sink{}, true)
				return
			}
			l.fail(s)
		case *ast.TryExpr:
			if l.hoists[x] && l.chainOf(x) == nil || l.raises(x) {
				l.keepComments(s.X, func() { l.tryStmt(x) })
				return
			}
		case *ast.GoExpr:
			if l.hoists[x] {
				l.keepComments(s.X, func() { l.goStmt(x, nil) })
				return
			}
		case *ast.GoForExpr:
			if l.hoists[x] {
				l.keepComments(s.X, func() { l.goForStmt(x, nil) })
				return
			}
		}
		if !l.chainStmt(s) {
			l.add(l.simpleStmt(s))
		}
	case *ast.DeferStmt, *ast.GoStmt:
		if !l.chainStmt(s) {
			l.add(l.simpleStmt(s))
		}
	case *ast.ForStmt:
		l.forStmt(s)
	case *ast.IfStmt:
		l.ifStmt(s, false)
	case *ast.LabeledStmt:
		l.labeled(s)
	case *ast.RangeStmt:
		l.rangeStmt(s)
	case *ast.ReturnStmt:
		if l.arm != nil {
			l.armReturn(s)
			return
		}
		if l.fn.each != nil && l.eachReturn(s) {
			return
		}
		if l.fn.region != nil {
			l.useReturn(s)
			return
		}
		if l.fn.results != len(s.Results) || !l.distribute(s, s.Results) {
			l.add(l.simpleStmt(s))
		}
	case *ast.SelectStmt:
		l.selectStmt(s)
	case *ast.SendStmt:
		if !l.distribute(s, []ast.Expr{s.Chan, s.Value}) {
			l.add(l.simpleStmt(s))
		}
	case *ast.SwitchStmt:
		l.switchStmt(s)
	case *ast.TypeSwitchStmt:
		l.typeSwitch(s)
	case *ast.UseStmt:
		l.useStmt(s)
	default:
		l.add(l.simpleStmt(s))
	}
}

// declares reports whether s declares variables in the block where it is.
func declares(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.AssignStmt:
		return s.Tok == token.DEFINE
	case *ast.DeclStmt, *ast.UseStmt:
		return true
	}
	return false
}

// isTryStmt reports whether s is a call with a "?" that becomes an if statement,
// without more variables.
func (l *lowerer) isTryStmt(s ast.Stmt) bool {
	e, ok := s.(*ast.ExprStmt)
	if !ok {
		return false
	}
	t, ok := ast.Unparen(e.X).(*ast.TryExpr)
	return ok && !l.hoists[t.X]
}

// simpleStmt returns the code for s, which evaluates its operands in order and
// then does something with them. It writes the statements that must run before.
func (l *lowerer) simpleStmt(s ast.Stmt) code {
	var list []ast.Expr
	switch s := s.(type) {
	case *ast.AssignStmt:
		if s.Coalesce || l.inParts[s] { // in the header of a statement
			return l.assignInHeader(s)
		}
		list = append(append(list, s.Lhs...), s.Rhs...)
	case *ast.DeferStmt:
		if s.OnError {
			return l.errdefer(s)
		}
		list = append(list, s.Call)
	case *ast.ExprStmt:
		switch x := ast.Unparen(s.X).(type) { // in the header of a statement
		case *ast.MatchExpr:
			if l.isMatchStmt(x) {
				l.match(x, sink{}, true)
				l.gen("; ", s.End())
				return nil
			}
		case *ast.TryExpr:
			if l.hoists[x] && l.chainOf(x) == nil {
				l.keepComments(s.X, func() { l.tryStmt(x) })
				l.gen("; ", s.End())
				return nil
			}
		case *ast.GoExpr:
			if l.hoists[x] {
				l.keepComments(s.X, func() { l.goStmt(x, nil) })
				l.gen("; ", s.End())
				return nil
			}
		case *ast.GoForExpr:
			if l.hoists[x] {
				l.keepComments(s.X, func() { l.goForStmt(x, nil) })
				l.gen("; ", s.End())
				return nil
			}
		}
		if l.hoists[s.X] && l.chainStmt(s) {
			l.gen("; ", s.End())
			return nil
		}
		list = append(list, s.X)
	case *ast.GoStmt:
		list = append(list, s.Call)
	case *ast.IncDecStmt:
		list = append(list, s.X)
	case *ast.ReturnStmt:
		list = s.Results
	case *ast.SendStmt:
		list = append(list, s.Chan, s.Value)
	}
	return l.givenOperands(s, list)
}

// distribute writes the code for s, a statement that evaluates its operands,
// those in list, and then uses them, if it can do it with an if statement that
// has s in each branch:
//
//	return if c { x } else { y }, nil
//
//	if c { return x, nil } else { return y, nil }
//
// That needs no types. It reports whether it has.
func (l *lowerer) distribute(s ast.Stmt, list []ast.Expr) bool {
	last := -1
	for i, e := range list {
		if l.hoists[e] {
			last = i
		}
	}
	if last < 0 {
		return false
	}
	_, returns := s.(*ast.ReturnStmt)
	to := sink{returns: returns, typ: l.operandType(s, last)}
	e := branching(list[last])
	if e == nil && returns && l.storesChain(ast.Unparen(list[last]), to) {
		e = ast.Unparen(list[last])
	}
	if e == nil {
		return false
	}
	for _, x := range list[last+1:] {
		if !isShort(x) {
			return false // it would be there twice
		}
	}
	if a, ok := s.(*ast.AssignStmt); ok {
		switch a.Tok {
		case token.QUO_ASSIGN, token.REM_ASSIGN, token.SHL_ASSIGN, token.SHR_ASSIGN:
			if l.mayBeZero(e) {
				return false // as a constant, it would be an error: x /= 0
			}
		}
	}
	for name := range l.declaredIn(e) {
		for i, x := range list {
			if i != last && l.needsName(x, name) {
				return false // it would have another meaning there
			}
		}
	}

	var head code
	pos := s.Pos()
	returnHead := l.returnHead()
	isReturn := returns && (l.mode == Build || returnHead != "return ")
	if isReturn {
		pos = list[0].Pos()
	}
	for i, x := range list[:last] {
		head = append(head, l.source(pos, x.Pos())...)
		head = append(head, l.operandTo(s, i, x, l.evaluate(x))...)
		pos = x.End()
	}
	head = append(head, l.source(pos, list[last].Pos())...)
	var tail code
	pos = list[last].End()
	for i, x := range list[last+1:] {
		tail = append(tail, l.source(pos, x.Pos())...)
		tail = append(tail, l.operandTo(s, last+1+i, x, l.source(x.Pos(), x.End()))...)
		pos = x.End()
	}
	tail = append(tail, l.source(pos, s.End())...)
	to.use = func(v ast.Expr, c code) {
		if l.givenField(s, last) != nil {
			c = l.operandTo(s, last, v, c)
		} else if a, ok := s.(*ast.AssignStmt); ok && a.Tok == token.ASSIGN && len(list) == 2 && (l.same(a.Lhs[0], v) || strings.TrimRight(l.text(head), " \t=") == l.text(c)) {
			// x = if c { x } else { y }. go vet would not like x = x. See notItself.
			if _, ok := a.Lhs[0].(*ast.Ident); ok {
				l.gen("_ = ", v.Pos())
				l.add(c)
				return
			}
			c = slices.Concat(gen("(", l.offset(v.Pos())), c, gen(")", l.offset(v.End())))
		}
		if isReturn {
			l.gen(returnHead, v.Pos())
			if last == 0 && returnHead == "return " {
				c = l.returned(v, c)
			}
		}
		l.add(head)
		l.add(c)
		l.add(tail)
		head, tail = head.repeat(), tail.repeat()
	}
	l.store(list[last], to)
	return true
}

// mayBeZero reports whether the value of some branch of e, for which see
// branching, can be a constant that is zero or negative.
func (l *lowerer) mayBeZero(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.Branch:
		return l.mayBeZero(e.X)
	case *ast.CoalesceExpr:
		return l.mayBeZero(e.Y)
	case *ast.IfExpr:
		return e.Then == nil || l.mayBeZero(e.Then) || l.mayBeZero(e.Else)
	case *ast.MatchExpr:
		return slices.ContainsFunc(e.Arms, func(a *ast.Arm) bool { return a.X == nil || l.mayBeZero(a.X) })
	case *ast.BasicLit:
		return !isPositive(constant.MakeFromLiteral(e.Value, e.Kind, 0))
	case nil, *ast.BadExpr:
		return true
	}
	v := l.needTypes().Types[e].Value
	return v != nil && !isPositive(v)
}

func isPositive(v constant.Value) bool {
	switch v.Kind() {
	case constant.Int, constant.Float, constant.Complex:
		return constant.Sign(v) > 0
	}
	return false // an error
}

// operandType returns the type of the place where the operand i of s goes: see
// distribute. It is nil if it is not known.
func (l *lowerer) operandType(s ast.Stmt, i int) types.Type {
	if l.types == nil {
		return nil
	}
	info := l.types.Info
	switch s := s.(type) {
	case *ast.AssignStmt:
		if i -= len(s.Lhs); i >= 0 {
			return info.TypeOf(s.Lhs[i])
		}
	case *ast.ReturnStmt:
		if list := l.returnTypes(); len(list) == len(s.Results) {
			return list[i]
		}
	case *ast.SendStmt:
		if t := info.TypeOf(s.Chan); t != nil && i == 1 {
			if ch, ok := t.Underlying().(*types.Chan); ok {
				return ch.Elem()
			}
		}
	}
	return nil
}

// returned returns the code to write after "return " for the value v, whose code
// is c. For a debugger, the statement is where the value is. If there is no room
// for the keyword before it, it goes on another line, which takes a parenthesis.
func (l *lowerer) returned(v ast.Expr, c code) code {
	if col := l.position(l.offset(v.Pos())).Column; l.mode != Build || col == 0 || col > len("return ") {
		return c
	}
	return slices.Concat(gen("(", l.offset(v.Pos())), c, gen(")", l.offset(v.End())))
}

// declaredIn returns the names of the variables that e declares and that the
// code to use one of its values could see.
func (l *lowerer) declaredIn(e ast.Expr) map[string]bool {
	names := make(map[string]bool)
	var add func(ast.Expr)
	add = func(e ast.Expr) {
		switch e := ast.Unparen(e).(type) {
		case *ast.Branch:
			add(e.X)
		case *ast.IfExpr:
			for _, id := range l.isVars(e.Cond) {
				names[id.Name] = true
			}
			if s, ok := e.Init.(*ast.AssignStmt); ok && s.Tok == token.DEFINE {
				for _, v := range s.Lhs {
					if id, ok := v.(*ast.Ident); ok {
						names[id.Name] = true
					}
				}
			}
			if e.Then != nil {
				add(e.Then)
			}
			add(e.Else)
		case *ast.CoalesceExpr:
			add(e.Y)
		case *ast.MatchExpr:
			for _, a := range e.Arms {
				for _, id := range append(l.patternVars(a), l.isVars(a.Guard)...) {
					names[id.Name] = true
				}
				if a.X != nil {
					add(a.X)
				} else {
					l.addBlock(a.Body, names)
				}
			}
		}
	}
	add(e)
	return names
}

// addBlock adds to names those that the statements in b declare.
func (l *lowerer) addBlock(b *ast.BlockStmt, names map[string]bool) {
	add := func(e ast.Expr) {
		if id, ok := e.(*ast.Ident); ok {
			names[id.Name] = true
		}
	}
	ast.Inspect(b, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, v := range n.Lhs {
					add(v)
				}
			}
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				add(n.Key)
				add(n.Value)
			}
		case *ast.GoForExpr:
			add(n.Key)
			add(n.Value)
		case *ast.ValueSpec:
			for _, id := range n.Names {
				add(id)
			}
		case *ast.TypeSpec:
			add(n.Name)
		case *ast.Arm:
			for _, id := range l.patternVars(n) {
				add(id)
			}
		case *ast.IsExpr:
			for _, id := range l.patternNames(n.Pattern) {
				add(id)
			}
		}
		return true
	})
}

// patternVars returns the names in the patterns of a that can be variables.
func (l *lowerer) patternVars(a *ast.Arm) []*ast.Ident { return l.patternNames(a.Patterns...) }

// isConstant reports whether p, a pattern, is the name of something that is not a variable of
// the pattern, such as nil.
func (l *lowerer) isConstant(p ast.Expr) bool {
	if _, ok := p.(*ast.Ident); !ok || l.types == nil {
		return false
	}
	known := l.types.Info.Patterns[p]
	return known != nil && known.Kind != types.VarPattern
}

// patternNames returns the names in the patterns that can be variables.
func (l *lowerer) patternNames(patterns ...ast.Expr) []*ast.Ident {
	var list []*ast.Ident
	var add func(ast.Expr)
	add = func(p ast.Expr) {
		if id := ast.PatternName(p); id != nil && id.Name != "_" && !l.isConstant(p) {
			list = append(list, id)
		}
		for _, d := range l.pointerVars(ast.PatternParts(p)) {
			add(d)
		}
	}
	for _, p := range l.pointerVars(patterns) {
		add(p)
	}
	return list
}

// same reports whether x and y are written in the same way.
func (l *lowerer) same(x, y ast.Expr) bool {
	return bytes.Equal(l.Src[l.offset(x.Pos()):l.offset(x.End())], l.Src[l.offset(y.Pos()):l.offset(y.End())])
}

// text returns c as text.
func (l *lowerer) text(c code) string {
	var b strings.Builder
	for _, p := range c {
		if p.kind == copied || p.kind == again {
			b.Write(l.Src[p.start:p.end])
		} else {
			b.WriteString(p.text)
		}
	}
	return b.String()
}

// isShort reports whether e is a name or a literal.
func isShort(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.BasicLit, *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return isShort(e.X)
	case *ast.UnaryExpr:
		return e.Op == token.SUB && isShort(e.X)
	}
	return false
}

func (l *lowerer) assign(s *ast.AssignStmt) {
	if l.inParts[s] {
		l.assignParts(s)
		return
	}
	l.assignAll(s)
}

// assignAll writes the code for s, as one statement if nothing moves out of it.
func (l *lowerer) assignAll(s *ast.AssignStmt) {
	if len(s.Rhs) == 1 && l.hoists[s.Rhs[0]] {
		if e, ok := ast.Unparen(s.Rhs[0]).(*ast.TryExpr); ok && l.chainOf(e) == nil && l.assignTry(s, e) {
			l.looseComments(e.End(), s.Rhs[0].End())
			return
		}
		if l.declareOrReturn(s) {
			l.keepComments(s.Rhs[0], func() {})
			return
		}
		if e, ok := ast.Unparen(s.Rhs[0]).(*ast.GoExpr); ok && l.assignGo(s, e, nil) {
			l.looseComments(e.End(), s.Rhs[0].End())
			return
		}
		if e, ok := ast.Unparen(s.Rhs[0]).(*ast.GoForExpr); ok && l.assignGoFor(s, e, nil) {
			l.looseComments(e.End(), s.Rhs[0].End())
			return
		}
		if l.assignOk(s) {
			return
		}
	}
	if len(s.Lhs) == len(s.Rhs) {
		switch s.Tok {
		case token.DEFINE:
			if id, ok := s.Lhs[0].(*ast.Ident); ok && len(s.Lhs) == 1 {
				if l.declareVar(id, nil, s.Rhs[0]) {
					return
				}
				if e := l.canonicalVar([]*ast.Ident{id}, s.Rhs); e != nil {
					l.addVar(gen("var ", l.offset(s.Pos())), id, e)
					return
				}
			}
		case token.SHL_ASSIGN, token.SHR_ASSIGN:
			// The type of the value has nothing to do with the variable.
		default:
			if s.Tok == token.ASSIGN && l.dropsBranches(s) {
				break
			}
			if l.distribute(s, append(s.Lhs[:len(s.Lhs):len(s.Lhs)], s.Rhs...)) {
				return
			}
		}
	}
	l.add(l.givenOperands(s, append(s.Lhs[:len(s.Lhs):len(s.Lhs)], s.Rhs...)))
}

// dropsBranches reports whether s assigns to the blank identifier an expression
// with branches of which one can need the type that the others have, such as
// nil or a constant too large for an int.
func (l *lowerer) dropsBranches(s *ast.AssignStmt) bool {
	var needsType func(e ast.Expr) bool
	needsType = func(e ast.Expr) bool {
		switch e := ast.Unparen(e).(type) {
		case *ast.IfExpr:
			other := e.Else
			if b, ok := other.(*ast.Branch); ok {
				other = b.X
			}
			return needsType(e.Then.X) || needsType(other)
		case *ast.MatchExpr:
			return slices.ContainsFunc(e.Arms, func(arm *ast.Arm) bool { return arm.Body != nil || needsType(arm.X) })
		case *ast.BasicLit:
			return e.Kind != token.STRING && len(e.Value) > len("1000000000")
		case *ast.CallExpr, *ast.CompositeLit, *ast.FuncLit, *ast.TryExpr, *ast.GoExpr, *ast.GoForExpr:
			return false
		}
		return true
	}
	for i, e := range s.Rhs {
		id, _ := ast.Unparen(s.Lhs[i]).(*ast.Ident)
		if id != nil && id.Name == "_" && l.hoists[e] && branching(e) != nil && needsType(e) {
			return true
		}
	}
	return false
}

// declareVar writes the declaration of the variable id with the value of e, if
// it can store the value in the variable itself:
//
//	x := if c { a } else { b }
//
//	var x T; if c { x = a } else { x = b }
//
// typ is the code for its type if the source has it. declareVar reports whether
// it has written the declaration.
func (l *lowerer) declareVar(id *ast.Ident, typ code, e ast.Expr) bool {
	to := sink{zeroed: true}
	if l.types != nil {
		if obj := l.types.Info.Defs[id]; obj != nil {
			to.typ = obj.Type()
		}
	}
	x := branching(e)
	if x == nil && l.storesChain(ast.Unparen(e), to) {
		x = ast.Unparen(e)
	}
	if x == nil || !l.hoists[x] || id.Name == "_" || mentions(x, id.Name) {
		return false
	}
	known := typ != nil
	if !known {
		typ = l.typeOf(x)
	}
	if (!known || l.canonical) && l.textMentions(typ, id.Name) {
		return false
	}
	l.gen("var ", id.Pos())
	name := l.source(id.Pos(), id.End())
	l.add(name)
	l.gen(" ", id.End())
	l.add(typ)
	l.gen("; ", id.End())
	defer func(saved []string) { l.hiding = saved }(l.hiding)
	l.hiding = append(l.hiding[:len(l.hiding):len(l.hiding)], id.Name)
	to.use = func(v ast.Expr, c code) {
		if l.mode == Build {
			// For a debugger, the assignment is where the value is.
			l.gen(id.Name, v.Pos())
		} else {
			l.add(name.repeat())
		}
		l.gen(" = ", v.Pos())
		l.add(c)
	}
	l.store(e, to)
	return true
}

// mentions reports whether name appears in e, where it can be something other
// than a field or method.
func mentions(e ast.Expr, name string) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			found = found || n.Name == name
		case *ast.SelectorExpr:
			found = found || mentions(n.X, name)
			return false
		}
		return !found
	})
	return found
}

// hasIdent reports whether name appears in n.
func hasIdent(n ast.Node, name string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && id.Name == name
		return !found
	})
	return found
}

// needsName reports whether name appears in n, or in what the translation of n has and n does not:
// the default values of its calls and of its composite literals, and what statementsNeed looks for.
func (l *lowerer) needsName(n ast.Node, name string) bool {
	return hasIdent(n, name) || l.defaultsNeed(n, name) || l.statementsNeed(n, name)
}

// statementsNeed reports whether name is that of a variable of the function which some statement in n
// needs, but does not have in the source: a result, for a return without values and for an errdefer,
// what makes a test fail, for an assert, or what has the method Helper, for a block that goes into a
// function literal.
func (l *lowerer) statementsNeed(n ast.Node, name string) bool {
	if l.types == nil {
		return false
	}
	found := false
	var visit func(n ast.Node, inner bool)
	visit = func(n ast.Node, inner bool) {
		ast.Inspect(n, func(child ast.Node) bool {
			switch s := child.(type) {
			case *ast.FuncLit, *ast.LambdaExpr:
				if !inner && child != n { // its return statements are those of another function
					visit(child, true)
					return false
				}
			case *ast.ReturnStmt:
				found = found || !inner && len(s.Results) == 0 && l.isResult(name, s.Pos())
			case *ast.DeferStmt:
				found = found || !inner && s.OnError && l.isResult(name, s.Pos())
			case *ast.AssertStmt:
				t := l.types.Info.Asserts[s]
				found = found || t != nil && t.Name() == name && l.lookup(name, s.Pos()) == t
			case *ast.BlockStmt:
				if _, isVar := l.lookup(name, s.Lbrace).(*types.Var); isVar {
					found = found || slices.Contains(l.helpers(s.Lbrace+1), name)
				}
			}
			return !found
		})
	}
	visit(n, false)
	return found
}

// isResult reports whether name is that of a result of a function at pos.
func (l *lowerer) isResult(name string, pos token.Pos) bool {
	v, ok := l.lookup(name, pos).(*types.Var)
	return ok && v.Kind() == types.ResultVar
}

// defaultsNeed reports whether name appears in the default values that the calls and the composite
// literals in n get.
func (l *lowerer) defaultsNeed(n ast.Node, name string) bool {
	if l.types == nil {
		return false
	}
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		var values []*types.DefaultValue
		switch n := n.(type) {
		case *ast.CallExpr:
			values = l.types.Info.DefaultsOf(n)
		case *ast.CompositeLit:
			values = l.types.Info.Fields[n]
		}
		found = found || slices.ContainsFunc(values, func(d *types.DefaultValue) bool { return d.Expr != nil && hasIdent(d.Expr, name) })
		return !found
	})
	return found
}

func (l *lowerer) textMentions(c code, name string) bool {
	for _, p := range c {
		text := p.text
		if p.kind != generated {
			text = string(l.Src[p.start:p.end])
		}
		if hasWord(text, name) {
			return true
		}
	}
	return false
}

// declStmt writes the code for d, a declaration in a function.
func (l *lowerer) declStmt(d *ast.GenDecl) {
	if d.Tok != token.VAR {
		l.fail(d) // what has to be a constant is not
	}
	if d.Tok == token.TYPE {
		l.copy(d.Pos(), d.End())
		return
	}
	if !d.Lparen.IsValid() {
		l.varSpec(d.Specs[0].(*ast.ValueSpec), l.source(d.Pos(), d.Specs[0].Pos()))
		return
	}
	// The values in a specification can use the variables of the one before:
	// each one gets a declaration of its own.
	pos := d.Lparen + 1
	for _, s := range d.Specs {
		l.copy(pos, s.Pos())
		l.varSpec(s.(*ast.ValueSpec), gen("var ", l.offset(s.Pos())))
		pos = s.End()
	}
	l.copy(pos, d.Rparen)
}

// varSpec writes the code for the declaration s in a function. keyword is the
// code for "var ".
func (l *lowerer) varSpec(s *ast.ValueSpec, keyword code) {
	if l.hoists[s] {
		l.knowTypes(s)
		if len(s.Names) == 1 && len(s.Values) == 1 {
			var typ code
			if s.Type != nil {
				typ = l.source(s.Type.Pos(), s.Type.End())
			}
			if l.declareVar(s.Names[0], typ, s.Values[0]) {
				return
			}
		}
	}
	if e := l.canonicalVar(s.Names, s.Values); e != nil {
		l.addVar(keyword, s.Names[0], e)
		return
	}
	c := l.operands(s.Pos(), s.End(), s.Values)
	l.add(keyword)
	l.add(c)
}

// ifStmt writes the code for s. inBlock tells whether it is alone in a block.
func (l *lowerer) ifStmt(s *ast.IfStmt, inBlock bool) {
	e, chain := s.Else.(*ast.IfStmt)
	if chain && l.takesMore(e.Init, e.Cond, e.Else != nil, l.hoists[e]) {
		chain = false
	}
	otherwise := func() {
		if e != nil && !chain {
			l.gen("{ ", e.Pos())
			l.ifStmt(e, true)
			l.gen(" }", e.End())
		} else {
			l.stmt(s.Else)
		}
	}
	if l.testsIs(s.Cond, s.Else != nil) {
		c := &ifCode{pos: s.If, init: s.Init, cond: s.Cond, then: func() { l.held(s.Cond, s.Body) }, from: s.Body.End(), to: s.Body.End()}
		if s.Else != nil {
			c.leaves, c.otherwise, c.chain, c.to = l.leaves(s.Body), otherwise, chain, s.Else.Pos()
			if b, ok := s.Else.(*ast.BlockStmt); ok && !slices.ContainsFunc(b.List, func(s ast.Stmt) bool { return l.changes[s] || declares(s) }) {
				c.flat = func() { l.stmts(b.List, b.Lbrace+1, l.contentEnd(b)) }
			}
		}
		l.ifHolds(c, inBlock)
		return
	}
	closing := l.ifHeader(s.If, s.Init, s.Cond, s.Body.Lbrace, inBlock)
	l.block(s.Body)
	if s.Else != nil {
		l.copy(s.Body.End(), s.Else.Pos())
		otherwise()
	}
	l.gen(closing, s.End())
}

// contentEnd returns the end of what is in b, without the blanks before its brace.
func (l *lowerer) contentEnd(b *ast.BlockStmt) token.Pos {
	if n := len(b.List); n > 0 {
		last := b.List[n-1].End()
		if last < b.Rbrace && len(bytes.TrimSpace(l.Src[l.offset(last):l.offset(b.Rbrace)])) == 0 {
			return last
		}
	}
	return b.Rbrace
}

// labeled writes the code for a statement with a label.
func (l *lowerer) labeled(s *ast.LabeledStmt) {
	if !isLoop(s.Stmt) || !l.hasRegions() {
		l.labeledStmt(s, l.source(s.Pos(), s.Stmt.Pos()))
		return
	}
	label := l.source(s.Pos(), s.Colon+1)
	for i := range label {
		label[i].label = s.Label.Name
	}
	label = append(label, l.source(s.Colon+1, s.Stmt.Pos())...)
	l.withLabel(s.Label.Name, s, func() { l.labeledStmt(s, label) })
}

// labeledStmt writes the code for s. label is that for what is before its statement.
func (l *lowerer) labeledStmt(s *ast.LabeledStmt, label code) {
	if !l.hoists[s.Stmt] || !isLoop(s.Stmt) {
		l.add(label)
		l.keepLocals(s.Stmt)
		l.stmt(s.Stmt)
		return
	}
	// The label of a loop, for break and continue statements, must be right
	// before it, so it goes after what moves out. One for goto statements goes
	// before.
	if name := l.starts[s]; name != "" {
		l.gen(name+": ", s.Pos())
	} else if l.fn.hasGoto && !l.jumpsTo(s) {
		l.add(label)
		l.stmt(s.Stmt)
		return
	}
	l.pending[s.Stmt.Pos()] = label
	l.stmt(s.Stmt)
}

// isLoop reports whether s can be the target of a break or continue statement
// with a label.
func isLoop(s ast.Stmt) bool {
	switch s.(type) {
	case *ast.ForStmt, *ast.RangeStmt, *ast.SelectStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
		return true
	}
	return false
}

// jumpsTo reports whether there is a break or continue statement in s with its
// label.
func (l *lowerer) jumpsTo(s *ast.LabeledStmt) bool {
	found := false
	ast.Inspect(s.Stmt, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.BranchStmt:
			found = found || n.Tok != token.GOTO && n.Label != nil && n.Label.Name == s.Label.Name
		}
		return !found
	})
	return found
}

// keyword writes the keyword of a statement, at pos, after its label.
func (l *lowerer) keyword(pos token.Pos, tok token.Token) {
	l.add(l.pending[pos])
	delete(l.pending, pos)
	l.copy(pos, pos+token.Pos(len(tok.String())))
}

func (l *lowerer) forStmt(s *ast.ForStmt) {
	condBinds := s.Cond != nil && l.binds(s.Cond)
	condHoists := s.Cond != nil && l.hoists[s.Cond] || condBinds
	postHoists := s.Post != nil && l.hoists[s.Post]
	if !condHoists && !postHoists {
		var init code
		if s.Init != nil {
			init = l.simpleStmt(s.Init)
		}
		l.keyword(s.For, token.FOR)
		pos := s.For + 3
		if s.Init != nil {
			l.copy(pos, s.Init.Pos())
			l.add(init)
			pos = s.Init.End()
		}
		if s.Cond != nil {
			l.copy(pos, s.Cond.Pos())
			l.add(l.expr(s.Cond))
			pos = s.Cond.End()
		}
		if s.Post != nil {
			l.copy(pos, s.Post.Pos())
			l.add(l.simpleStmt(s.Post))
			pos = s.Post.End()
		}
		l.copy(pos, s.Body.Lbrace)
		l.block(s.Body)
		return
	}

	// The condition, and the post statement before it, move into the body:
	//
	//	for i := 0; cond; post { ... }
	//
	//	first := true
	//	for i := 0; ; {
	//		if first { first = false } else { post }
	//		if !cond { break }
	//		...
	//	}
	first := ""
	if postHoists {
		first = l.newName()
		l.gen(first+" := "+l.builtin("true", s.For)+"; ", s.For)
	}
	var init, post code
	if s.Init != nil {
		init = l.simpleStmt(s.Init)
	}
	l.keyword(s.For, token.FOR)
	l.gen(" ", s.For)
	if s.Post != nil && !postHoists {
		post = l.simpleStmt(s.Post)
	}
	if init != nil || post != nil {
		l.add(init)
		l.gen("; ; ", s.For)
		l.add(post)
		l.gen(" ", s.For)
	}
	l.copy(s.Body.Lbrace, s.Body.Lbrace+1)
	open, end := " ", ""
	if l.fn.hasGoto {
		open, end = " { ", "}; "
	}
	l.gen(open, s.Body.Lbrace)
	if postHoists {
		l.gen("if "+first+" { "+first+" = "+l.builtin("false", s.Post.Pos())+" } else { ", s.Post.Pos())
		l.stmt(s.Post)
		l.gen(" }; ", s.Post.End())
	}
	if condBinds {
		// Its variables are in the if statements, and so is the body:
		//
		//	for {
		//		if tmp1, ok := x.(T); ok { v := tmp1.V; ...; continue }
		//		break
		//	}
		jump := func(text string) {
			l.gen("; ", s.Body.End())
			if l.mode == Build { // a debugger goes from the body to the condition, as in Go
				l.gen(text+";", s.Cond.End())
			} else {
				l.gen(text, s.Body.End())
			}
		}
		l.hold(l.steps(conditions(s.Cond)), func() {
			l.held(s.Cond, s.Body)
			if !l.leaves(s.Body) {
				jump("continue")
			}
		})
		jump("break")
		l.gen(" ", s.Body.End())
		l.gen(end, s.Body.End())
		if s.Body.Rbrace.IsValid() {
			l.copy(s.Body.Rbrace, s.Body.End())
		} else {
			l.gen("}", s.Body.End())
		}
		return
	}
	if s.Cond != nil {
		not, ok := s.Cond.(*ast.UnaryExpr)
		if ok && not.Op == token.NOT {
			if l.mode == Plain {
				l.looseComments(not.OpPos+1, not.X.Pos())
			}
			c := l.inHeader(not.X, l.cond(not.X))
			l.gen("if ", s.Cond.Pos())
			l.add(c)
		} else if c := l.cond(s.Cond); isName(c) {
			l.gen("if !", s.Cond.Pos())
			l.add(c)
		} else {
			l.gen("if !(", s.Cond.Pos())
			l.add(c)
			l.gen(")", s.Cond.End())
		}
		l.gen(" { break }; ", s.Cond.End())
	}
	l.gen(end, s.Body.Lbrace)
	l.markAt(s.Body.Lbrace + 1)
	l.blockEnd(s.Body)
}

func (l *lowerer) rangeStmt(s *ast.RangeStmt) {
	x := l.expr(s.X)
	if !(s.Key != nil && l.hoists[s.Key] || s.Value != nil && l.hoists[s.Value]) {
		l.keyword(s.For, token.FOR)
		pos := s.For + 3
		for _, v := range []ast.Expr{s.Key, s.Value} {
			if v != nil {
				l.copy(pos, v.Pos())
				l.add(l.expr(v))
				pos = v.End()
			}
		}
		l.copy(pos, s.X.Pos())
		l.add(x)
		l.copy(s.X.End(), s.Body.Lbrace)
		l.block(s.Body)
		return
	}

	// What is in the variables is evaluated for each element.
	//
	//	for a[f()], b = range x { ... }
	//
	//	for t1, t2 := range x { a[f()], b = t1, t2; ... }
	//
	// With a constant, the first variable says the type of what the loop counts: see the
	// declaration of t1 in
	//
	//	var t1 int8; for t1 = range 10 { a[f()] = t1; ... }
	isConst := l.needTypes().Types[s.X].Value != nil
	vars := []ast.Expr{s.Key}
	if s.Value != nil {
		vars = append(vars, s.Value)
	}
	names := ""
	for i, v := range vars {
		name := l.newName()
		if id, ok := v.(*ast.Ident); ok && id.Name == "_" {
			name = "_"
		} else if isConst {
			typ := l.typeOf(v)
			l.gen("var "+name+" ", v.Pos())
			l.add(typ)
			l.gen("; ", v.Pos())
		}
		if i > 0 {
			names += ", "
		}
		names += name
	}
	l.keyword(s.For, token.FOR)
	if isConst {
		l.gen(" "+names+" = range ", s.For)
	} else {
		l.gen(" "+names+" := range ", s.For)
	}
	l.add(x)
	l.copy(s.X.End(), s.Body.Lbrace+1)
	open, end := " ", "; "
	if l.fn.hasGoto {
		open, end = " { ", " }; "
	}
	l.gen(open, s.Body.Lbrace)
	if len(vars) == 2 && names[:1] == "_" { // only the value
		vars, names = vars[1:], names[3:]
	} else if len(vars) == 2 && names[len(names)-1:] == "_" {
		vars, names = vars[:1], names[:len(names)-3]
	}
	l.giveNames(vars, names, s.TokPos)
	l.gen(end, s.TokPos)
	l.markAt(s.Body.Lbrace + 1)
	l.blockEnd(s.Body)
}

func (l *lowerer) switchStmt(s *ast.SwitchStmt) {
	casesHoist := false
	for _, c := range s.Body.List {
		for _, e := range c.(*ast.CaseClause).List {
			casesHoist = casesHoist || l.hoists[e]
		}
	}
	closing := ""
	var init code
	if s.Init != nil {
		if casesHoist || s.Tag != nil && l.hoists[s.Tag] {
			// What moves out can use the variables of the init statement.
			l.gen("{ ", s.Init.Pos())
			closing = " }"
			l.stmt(s.Init)
			l.gen("; ", s.Init.End())
		} else {
			init = l.simpleStmt(s.Init)
		}
	}
	defer func() { l.gen(closing, s.End()) }()

	if !casesHoist {
		var tag code
		if s.Tag != nil {
			tag = l.expr(s.Tag)
		}
		l.keyword(s.Switch, token.SWITCH)
		pos := s.Switch + 6
		if s.Init != nil {
			if init != nil {
				l.copy(pos, s.Init.Pos())
				l.add(init)
			} else {
				l.gen(" ", pos)
			}
			pos = s.Init.End()
		}
		if s.Tag != nil {
			if closing == "" {
				l.copy(pos, s.Tag.Pos())
			}
			l.add(tag)
			pos = s.Tag.End()
		}
		l.copy(pos, s.Body.Lbrace)
		l.clauses(s.Body, func(c *ast.CaseClause, pos token.Pos) token.Pos {
			for _, e := range c.List {
				l.copy(pos, e.Pos())
				l.add(l.expr(e))
				pos = e.End()
			}
			return pos
		})
		return
	}

	// The expressions of the cases are evaluated one by one until one matches.
	//
	//	switch x { case a, b: ...; case f(if c { d } else { e }): ... }
	//
	//	t := x; n := 0
	//	if t == a || t == b { n = 1 }
	//	if n == 0 { var t2 int; if c { t2 = d } else { t2 = e }; if t == f(t2) { n = 2 } }
	//	switch n { case 1: ...; case 2: ... }
	var tag code
	if s.Tag != nil {
		tag = l.define(s.Tag, l.expr(s.Tag))
	}
	// test returns the code of the test that a case does with e.
	test := func(e ast.Expr) code {
		if s.Tag == nil {
			if l.types != nil && l.hoists[e] {
				if t := l.types.Info.TypeOf(e); t != nil && types.IsInterface(t) && !isTypeParam(t) {
					// Go compares any other value with true.
					return append(gen(l.builtin("true", e.Pos())+" == ", l.offset(e.Pos())), l.inHeader(e, l.expr(e))...)
				}
			}
			return l.inHeader(e, l.cond(e))
		}
		v := l.inHeader(e, l.expr(e))
		c := append(tag.repeat(), gen(" == ", l.offset(e.Pos()))...)
		switch ast.Unparen(e).(type) {
		case *ast.BinaryExpr, *ast.IsExpr, *ast.InExpr:
			if !isName(v) {
				c = append(c, gen("(", l.offset(e.Pos()))...)
				v = append(v, gen(")", l.offset(e.End()))...)
			}
		}
		return append(c, v...)
	}
	n := l.newName()
	l.gen(n+" := 0; ", s.Switch)
	started := false
	for i, c := range s.Body.List {
		c := c.(*ast.CaseClause)
		set := " { " + n + " = " + strconv.Itoa(i+1) + " }"
		for list := c.List; len(list) > 0; {
			e := list[0]
			if l.hoists[e] {
				l.gen("if "+n+" == 0 { ", e.Pos())
				t := test(e)
				l.gen("if ", e.Pos())
				l.add(t)
				l.gen(set+" }; ", e.End())
				list = list[1:]
				started = true
				continue
			}
			count := 1
			for count < len(list) && !l.hoists[list[count]] {
				count++
			}
			l.gen("if ", e.Pos())
			parens := started && (count > 1 || s.Tag == nil && isOr(ast.Unparen(e)))
			if started {
				l.gen(n+" == 0 && ", e.Pos())
			}
			if parens {
				l.gen("(", e.Pos())
			}
			for j, e := range list[:count] {
				if j > 0 {
					l.gen(" || ", e.Pos())
				}
				l.add(test(e))
			}
			if parens {
				l.gen(")", e.Pos())
			}
			l.gen(set+"; ", e.End())
			list = list[count:]
			started = true
		}
	}
	l.keyword(s.Switch, token.SWITCH)
	l.gen(" "+n+" ", s.Switch)
	i := 0
	l.clauses(s.Body, func(c *ast.CaseClause, pos token.Pos) token.Pos {
		i++
		if c.List == nil {
			return pos
		}
		l.copy(pos, c.Case+4)
		l.gen(" "+strconv.Itoa(i), c.Case)
		return c.Colon
	})
}

// clauses writes the body of a switch statement. head writes the code of a
// clause from pos, and returns the position that it has reached, up to the
// colon.
func (l *lowerer) clauses(body *ast.BlockStmt, head func(c *ast.CaseClause, pos token.Pos) token.Pos) {
	pos := body.Lbrace
	for _, c := range body.List {
		c := c.(*ast.CaseClause)
		pos = head(c, pos)
		l.copy(pos, c.Colon+1)
		l.stmts(c.Body, c.Colon+1, c.End())
		pos = c.End()
	}
	l.copy(pos, body.End())
}

func (l *lowerer) typeSwitch(s *ast.TypeSwitchStmt) {
	closing := ""
	var init code
	if s.Init != nil {
		if l.hoists[s.Assign] {
			l.gen("{ ", s.Init.Pos())
			closing = " }"
			l.stmt(s.Init)
			l.gen("; ", s.Init.End())
		} else {
			init = l.simpleStmt(s.Init)
		}
	}
	guard := l.simpleStmt(s.Assign)
	l.keyword(s.Switch, token.SWITCH)
	pos := s.Switch + 6
	switch {
	case init != nil:
		l.copy(pos, s.Init.Pos())
		l.add(init)
		l.copy(s.Init.End(), s.Assign.Pos())
	case s.Init != nil:
		l.gen(" ", pos)
	default:
		l.copy(pos, s.Assign.Pos())
	}
	l.add(guard)
	l.copy(s.Assign.End(), s.Body.Lbrace)
	l.clauses(s.Body, func(c *ast.CaseClause, pos token.Pos) token.Pos { return pos })
	l.gen(closing, s.End())
}

// selectStmt writes the code for s. A select statement evaluates the channels
// of all its cases, and the values to send, before it chooses one; but what is
// on the left of a receive operation, after it has.
func (l *lowerer) selectStmt(s *ast.SelectStmt) {
	// operands returns the expressions of a case that are evaluated first, and
	// the position where they end.
	operands := func(c *ast.CommClause) ([]ast.Expr, token.Pos) {
		receive := func(e ast.Expr) []ast.Expr {
			if u, ok := ast.Unparen(e).(*ast.UnaryExpr); ok && u.Op == token.ARROW {
				return []ast.Expr{u.X}
			}
			l.fail(e)
			return []ast.Expr{e}
		}
		switch comm := c.Comm.(type) {
		case *ast.SendStmt:
			return []ast.Expr{comm.Chan, comm.Value}, comm.End()
		case *ast.ExprStmt:
			return receive(comm.X), comm.End()
		case *ast.AssignStmt:
			return receive(comm.Rhs[0]), comm.End()
		}
		return nil, c.Colon
	}

	last := -1 // the last clause with an operand that moves something out
	for i, c := range s.Body.List {
		list, _ := operands(c.(*ast.CommClause))
		for _, e := range list {
			if l.hoists[e] {
				last = i
			}
		}
	}
	codes := make([]code, len(s.Body.List)) // of each case, from the beginning of the operands
	starts := make([]token.Pos, len(s.Body.List))
	for i, c := range s.Body.List {
		c := c.(*ast.CommClause)
		list, end := operands(c)
		if len(list) == 0 {
			continue
		}
		starts[i] = list[0].Pos()
		if i < last {
			pos := starts[i]
			for _, e := range list {
				codes[i] = append(codes[i], l.source(pos, e.Pos())...)
				codes[i] = append(codes[i], l.evaluate(e)...)
				pos = e.End()
			}
			codes[i] = append(codes[i], l.source(pos, end)...)
		} else {
			codes[i] = l.operands(starts[i], end, list)
		}
	}

	l.keyword(s.Select, token.SELECT)
	pos := s.Select + 6
	for i, c := range s.Body.List {
		c := c.(*ast.CommClause)
		before := func() {}
		if codes[i] != nil {
			a, ok := c.Comm.(*ast.AssignStmt)
			if ok && a.Tok == token.ASSIGN && (l.hoists[a] && l.anyHoists(a.Lhs) || slices.ContainsFunc(a.Lhs, func(e ast.Expr) bool { return l.optionalOf(e) != nil })) {
				// case a[f()] = <-ch: becomes case t := <-ch: a[f()] = t
				l.copy(pos, a.Pos())
				names := ""
				for j := range a.Lhs {
					if j > 0 {
						names += ", "
					}
					names += l.newName()
				}
				l.gen(names+" := ", a.Pos())
				l.copy(a.Rhs[0].Pos(), starts[i])
				before = func() {
					open, end := " ", ";"
					if l.fn.hasGoto {
						open, end = " { ", " };"
					}
					l.gen(open, a.Pos())
					l.giveNames(a.Lhs, names, a.TokPos)
					l.gen(end, a.TokPos)
					l.markAt(c.Colon + 1)
				}
			} else if ok {
				for _, e := range a.Lhs {
					l.copy(pos, e.Pos())
					l.add(l.expr(e))
					pos = e.End()
				}
				l.copy(pos, starts[i])
			} else {
				l.copy(pos, starts[i])
			}
			l.add(codes[i])
			pos = c.Comm.End()
		}
		l.copy(pos, c.Colon+1)
		before()
		l.stmts(c.Body, c.Colon+1, c.End())
		pos = c.End()
	}
	l.copy(pos, s.End())
}

func (l *lowerer) anyHoists(list []ast.Expr) bool {
	for _, e := range list {
		if l.hoists[e] {
			return true
		}
	}
	return false
}

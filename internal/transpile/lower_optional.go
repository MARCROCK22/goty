package transpile

import (
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Fields that can be absent. In Go, each one is a struct that says whether it is there:
//
//	type Patch struct { Email? *string `json:"email"` }
//
//	type Patch struct { Email Field[*string] `json:"email,omitzero"` }
//
// What gives it a value writes that struct, and what asks for the value looks at Set before:
//
//	Patch{Email: nil}
//	p.Email = &text
//	if p is Patch{Email: email} { use(email) }
//	name := p.Name ?? "nobody"
//
//	Patch{Email: Field[*string]{Set: true, Value: nil}}
//	p.Email = Field[*string]{Set: true, Value: &text}
//	if p.Email.Set { email := p.Email.Value; use(email) }
//	var name string; if p.Name.Set { name = p.Name.Value } else { name = "nobody" }
//
// The package has the type once: see optionalType.

// optionalOf returns the field that e reads or sets, if it is one that can be absent, or nil.
func (l *lowerer) optionalOf(e ast.Expr) *types.Var {
	s, ok := ast.Unparen(e).(*ast.SelectorExpr)
	if !ok || l.types == nil || !l.types.Info.Optionals[s] {
		return nil
	}
	v, _ := l.types.Info.Uses[s.Sel].(*types.Var)
	return v
}

// The type.

// OptionalFile returns the file of a package that has in Go the type of the fields that can be absent: the first
// one with such a field, but for those with tests, which isTest reports, unless only they have them. The package
// has the type without its tests too. It returns nil if there is no such field.
func OptionalFile(files []*ast.File, isTest func(*ast.File) bool) *ast.File {
	var found *ast.File
	for _, f := range files {
		switch {
		case !f.Optional.IsValid():
		case !isTest(f):
			return f
		case found == nil:
			found = f
		}
	}
	return found
}

// optionalType writes the type of the fields that can be absent at the end of the file, if this is the one that has
// it. In the source, it is the first "?".
//
// For encoding/json, a field is absent if there is nothing for it in the object. It calls UnmarshalJSON with null
// too, which is an error unless the type of the value has nil: without it, the field would be there with
// a value that nobody gave it. The option omitzero, which the tags of the fields have, asks IsZero.
func (l *lowerer) optionalType() {
	if !l.AST.Optional.IsValid() || l.types == nil || l.types.Optional != l.AST {
		return
	}
	w := &enumWriter{l: l, name: types.OptionalName}
	jsonName, reflectName := w.pkg("encoding/json"), w.pkg("reflect")
	b := l.packageBuiltin
	T, f, data, t, err := w.local("T"), w.local("f"), w.local("data"), w.local("t"), w.local("err")
	result := "([]" + b("byte") + ", " + b("error") + ")"

	decls := []string{
		"type Field[" + T + " " + b("any") + "] struct { Set " + b("bool") + "; Value " + T + " }",

		"func (" + f + " *Field[" + T + "]) UnmarshalJSON(" + data + " []" + b("byte") + ") " + b("error") + " { " +
			"if " + b("string") + "(" + data + `) == "null" { ` +
			"switch " + t + " := " + reflectName + ".TypeFor[" + T + "](); " + t + ".Kind() { " +
			"case " + reflectName + ".Interface, " + reflectName + ".Map, " + reflectName + ".Pointer, " + reflectName + ".Slice: " +
			"default: return &" + jsonName + `.UnmarshalTypeError{Value: "null", Type: ` + t + "} } }; " +
			"if " + err + " := " + jsonName + ".Unmarshal(" + data + ", &" + f + ".Value); " + err + " != " + b("nil") + " { return " + err + " }; " +
			f + ".Set = " + b("true") + "; return " + b("nil") + " }",

		"func (" + f + " Field[" + T + "]) MarshalJSON() " + result + " { return " + jsonName + ".Marshal(&" + f + ".Value) }",

		"func (" + f + " Field[" + T + "]) IsZero() " + b("bool") + " { return !" + f + ".Set }",
	}
	docs := []string{
		"A Field is a field that can be absent: Set says whether it is there.",
		"UnmarshalJSON is not called for a field that the object does not have. It fails for a null if T\n// has no nil.",
		"MarshalJSON writes the value, since omitzero leaves out a field that is absent. It passes a\n// pointer because T can be a type whose own MarshalJSON needs one.",
		"IsZero is what omitzero asks.",
	}
	l.gen("\n", l.AST.FileEnd)
	for i, d := range decls {
		switch {
		case l.mode == Plain:
			d = "\n// " + docs[i] + "\n" + d + "\n"
		case i < len(decls)-1:
			d += "; "
		default:
			d += "\n"
		}
		l.gen(d, l.AST.Optional)
	}
}

// packageBuiltin returns name, something predeclared that the code for the fields that can be absent has outside of
// functions.
func (l *lowerer) packageBuiltin(name string) string {
	if obj := l.lookup(name, token.NoPos); obj != nil && obj != types.Universe.Lookup(name) {
		l.problem(&lowerError{l.AST.Optional, "a field that can be absent needs the predeclared " + name + ", but the package declares another " + name})
	}
	return name
}

// The declaration of the field.

// optionalEdit returns the edit for what is between the name and the type of f.
func (l *lowerer) optionalEdit(f *ast.Field) edit {
	e := l.removed(f.Optional, f.Type.Pos())
	at := l.offset(f.Optional)
	e.code = func() code { return gen(e.lost+" "+l.optionalName(f)+"[", at) }
	return e
}

// optionalName returns the name of the type of the fields that can be absent, where f is.
func (l *lowerer) optionalName(f *ast.Field) string {
	info := l.needTypes()
	v, _ := info.Defs[f.Names[0]].(*types.Var)
	if v == nil {
		return types.OptionalName
	}
	named, ok := types.Unalias(v.Type()).(*types.Named)
	if !ok { // there is an error in it
		return types.OptionalName
	}
	if l.lookup(types.OptionalName, f.Pos()) == named.Obj() {
		return types.OptionalName
	}
	return l.alias("[T "+l.packageBuiltin("any")+"]", types.OptionalName+"[T]")
}

// optionalEnd returns the code for what comes after the type of f, a field that can be absent, up to its tag
// if it has one: the end of the type, and the tag that it has in Go.
func (l *lowerer) optionalEnd(f *ast.Field) code {
	at := l.offset(f.Type.End())
	c := gen("]", at)
	if f.Tag == nil {
		if token.IsExported(f.Names[0].Name) {
			c = append(c, gen(" `"+types.OmitZero("")+"`", at)...)
		}
		return c
	}
	c = append(c, l.copied(f.Type.End(), f.Tag.Pos())...)
	old, err := strconv.Unquote(f.Tag.Value)
	if err != nil || !token.IsExported(f.Names[0].Name) || types.OmitZero(old) == old {
		return append(c, l.copied(f.Tag.Pos(), f.Tag.End())...)
	}
	tag := types.OmitZero(old)
	if strings.HasPrefix(f.Tag.Value, "`") {
		tag = "`" + tag + "`"
	} else {
		tag = strconv.Quote(tag)
	}
	return append(c, gen(tag, l.offset(f.Tag.Pos()))...)
}

// Giving a value.

// inspectPresent looks for the fields that can be absent and lit, the last node of stack, has.
func (l *lowerer) inspectPresent(stack []ast.Node, lit *ast.CompositeLit) {
	if l.types == nil || len(lit.Elts) == 0 || inPattern(stack) {
		return
	}
	info := l.types.Info
	typ := info.TypeOf(lit)
	if typ == nil {
		return
	}
	if p, ok := typ.Underlying().(*types.Pointer); ok { // of a slice of pointers, for example
		typ = p.Elem()
	}
	fields, ok := typ.Underlying().(*types.Struct)
	if !ok {
		return
	}
	from := lit.Lbrace
	for i, elt := range lit.Elts {
		var v *types.Var
		value := elt
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if key, ok := kv.Key.(*ast.Ident); ok {
				v, _ = info.Uses[key].(*types.Var)
			}
			from, value = kv.Colon, kv.Value
		} else if i < fields.NumFields() {
			v = fields.Field(i)
		}
		if v != nil && v.IsOptional() {
			start := from
			l.defaults.edits = append(l.defaults.edits, edit{span: span{start, value.Pos()}, code: func() code {
				return append(l.copied(start, value.Pos()), l.openField(v, value)...)
			}})
			l.defaults.ends = append(l.defaults.ends, listEnd{value.End(), func() code { return gen("}", l.offset(value.End())) }})
		}
		from = elt.End()
	}
}

// inPattern reports whether the last node of stack is in a pattern.
func inPattern(stack []ast.Node) bool {
	for i := len(stack) - 2; i >= 0; i-- {
		switch n := stack[i].(type) {
		case *ast.IsExpr:
			if stack[i+1] == n.Pattern {
				return true
			}
		case *ast.Arm:
			e, ok := stack[i+1].(ast.Expr)
			return ok && slices.Contains(n.Patterns, e)
		case ast.Stmt, *ast.FuncLit, *ast.LambdaExpr:
			return false
		}
	}
	return false
}

// openField returns the beginning of the code that gives v, a field that can be absent, the value of e.
// There is a "}" after the one of e.
func (l *lowerer) openField(v *types.Var, e ast.Expr) code {
	at := l.offset(e.Pos())
	text, err := l.typeText(v.Type(), e.Pos(), "cannot name the type of the field "+v.Name()+", which can be absent",
		"give it the value with an assignment, "+v.Name()+" = …")
	if err != nil {
		l.problem(err)
	} else if text == "" {
		l.failed()
	}
	if text == "" {
		text = types.OptionalName
	}
	return gen(text+"{Set: "+l.builtin("true", e.Pos())+", Value: ", at)
}

// A given is an assignment to fields that can be absent, and the nodes around it.
type given struct {
	stack []ast.Node
	s     *ast.AssignStmt
}

// inspectGiven looks for fields that can be absent on the left side of s, the last node of stack.
func (l *lowerer) inspectGiven(stack []ast.Node, s *ast.AssignStmt) {
	if slices.ContainsFunc(s.Lhs, func(e ast.Expr) bool { return l.optionalOf(e) != nil }) {
		l.givens = append(l.givens, given{slices.Clone(stack), s})
	}
}

// markGivens records what changes for the assignments to fields that can be absent. One with a value for each
// variable has it in the struct of the field. With several values that come from one expression, or if there is no
// way to write the type of that struct, there is another statement:
//
//	p.Name, err = read()
//
//	p.Name.Value, err = read(); p.Name.Set = true
func (l *lowerer) markGivens() {
	for _, g := range l.givens {
		s := g.s
		switch around := g.stack[len(g.stack)-2].(type) {
		case *ast.CommClause:
			if around.Comm == s { // see selectStmt
				l.changeAll(g.stack)
				continue
			}
		case *ast.ForStmt, *ast.IfExpr, *ast.IfStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt:
			l.inHeaders[s] = true
		}
		if l.mode == reference || len(s.Lhs) != len(s.Rhs) || slices.ContainsFunc(s.Lhs, l.lacksName) {
			l.inParts[s] = true
			l.markAs(g.stack, l.mode != reference)
			continue
		}
		l.changeAll(g.stack)
	}
}

// lacksName reports whether e is a field that can be absent and there is no code for the type that it has in Go.
func (l *lowerer) lacksName(e ast.Expr) bool {
	f := l.optionalOf(e)
	if f == nil {
		return false
	}
	imports, aliases := len(l.imports), len(l.aliases)
	_, err := l.typeText(f.Type(), e.Pos(), "", "")
	if err != nil {
		l.imports, l.aliases = l.imports[:imports], l.aliases[:aliases]
	}
	return err != nil
}

// inspectRange looks for fields that can be absent among the variables of s, the last node of stack, which get
// their values in its body.
func (l *lowerer) inspectRange(stack []ast.Node, s *ast.RangeStmt) {
	for _, e := range []ast.Expr{s.Key, s.Value} {
		if e != nil && l.optionalOf(e) != nil {
			l.markAs(append(stack[:len(stack):len(stack)], e), true)
		}
	}
}

// givenTo returns the code to assign the value of v, whose code is c, to left.
func (l *lowerer) givenTo(left, v ast.Expr, c code) code {
	f := l.optionalOf(left)
	if f == nil {
		return c
	}
	return slices.Concat(l.openField(f, v), l.outOfHeader(v, c), gen("}", l.offset(v.End())))
}

// givenField returns the field that can be absent to which s, an assignment of one value to each variable, gives
// its operand i as a struct, or nil.
func (l *lowerer) givenField(s ast.Stmt, i int) ast.Expr {
	a, ok := s.(*ast.AssignStmt)
	if !ok || l.inParts[a] || i < len(a.Lhs) || len(a.Lhs) != len(a.Rhs) || l.optionalOf(a.Lhs[i-len(a.Lhs)]) == nil {
		return nil
	}
	return a.Lhs[i-len(a.Lhs)]
}

// operandTo returns the code for the operand i of s, whose value is that of v and has the code c.
func (l *lowerer) operandTo(s ast.Stmt, i int, v ast.Expr, c code) code {
	left := l.givenField(s, i)
	if left == nil {
		return c
	}
	c = l.givenTo(left, v, c)
	if l.inHeaders[s.(*ast.AssignStmt)] { // a composite literal needs them there
		c = slices.Concat(gen("(", l.offset(v.Pos())), c, gen(")", l.offset(v.End())))
	}
	return c
}

// givenOperands returns the code for s, which evaluates its operands, those of list, in order. It writes
// the statements that must run before.
func (l *lowerer) givenOperands(s ast.Stmt, list []ast.Expr) code {
	if c := l.missingOperand(s, list); c != nil {
		return c
	}
	return l.operandsWith(s.Pos(), s.End(), list, func(i int, c code) code { return l.operandTo(s, i, list[i], c) })
}

// missingOperand is givenOperands for an assignment that does not have its last value yet, which is for a field that can be
// absent, in the translation for an editor, or nil for any other: after the operator, gopls has to find where the value goes.
func (l *lowerer) missingOperand(s ast.Stmt, list []ast.Expr) code {
	last := len(list) - 1
	if l.mode != Editor || last < 0 {
		return nil
	}
	v, ok := list[last].(*ast.BadExpr)
	if !ok || l.givenField(s, last) == nil || slices.ContainsFunc(list, func(e ast.Expr) bool { return l.hoists[e] }) {
		return nil
	}
	from := list[last-1].End()
	between := string(l.Src[l.offset(from):l.offset(v.Pos())])
	operator := strings.TrimSpace(between)
	if operator != "=" && operator != "," { // there is a comment
		return nil
	}
	at := from + token.Pos(strings.Index(between, operator)+len(operator))
	c := l.operandsWith(s.Pos(), at, list[:last], func(i int, c code) code { return l.operandTo(s, i, list[i], c) })
	open, end := "", "}"
	if l.inHeaders[s.(*ast.AssignStmt)] { // see operandTo
		open, end = "(", "})"
	}
	c = append(c, gen(open, l.offset(at))...)
	c = append(c, l.openField(l.optionalOf(l.givenField(s, last)), &ast.BadExpr{From: at, To: at})...)
	return slices.Concat(c, l.source(at, v.Pos()), l.expr(v), gen(end, l.offset(v.End())), l.source(v.End(), s.End()))
}

// assignParts writes the code for s, an assignment of those of inParts.
func (l *lowerer) assignParts(s *ast.AssignStmt) {
	set := l.parts(s.Lhs, l.changedBy(s.Rhs[0]), len(s.Rhs) > 1, func() { l.assignAll(s) })
	l.add(set)
}

// parts calls write with the fields of list that can be absent as places for their values alone, and returns the
// code for the statements that say that they are there. isChanged is for the values: see changedBy. If several is
// set, there are others, which can also change something.
func (l *lowerer) parts(list []ast.Expr, isChanged func(ast.Expr) bool, several bool, write func()) (set code) {
	saved := l.evaluated
	defer func() { l.evaluated = saved }()
	l.evaluated = make(map[ast.Expr]code)
	for e, c := range saved {
		l.evaluated[e] = c
	}
	last := -1 // the last one whose place needs a variable
	for i, e := range list {
		if l.optionalOf(e) != nil && !l.staysThere(e, list, isChanged, several) {
			last = i
		}
	}
	for i, e := range list {
		end := l.offset(e.End())
		switch {
		case l.optionalOf(e) == nil:
			if i < last {
				l.evaluated[e] = l.evaluate(e)
			}
			continue
		case i <= last:
			c := l.expr(e) // the & evaluates it
			name := l.newName()
			l.gen(name+" := &", e.Pos())
			l.add(c)
			l.gen("; ", e.End())
			c = l.ref(name, e)
			l.evaluated[e] = append(c, gen(".Value", end)...)
			set = append(append(append(set, gen("; ", end)...), c.repeat()...), gen(".Set = "+l.builtin("true", e.End()), end)...)
		default:
			c := l.expr(e)
			l.evaluated[e] = append(c[:len(c):len(c)], gen(".Value", end)...)
			set = append(append(append(set, gen("; ", end)...), c.repeat()...), gen(".Set = "+l.builtin("true", e.End()), end)...)
		}
	}
	write()
	return set
}

// staysThere reports whether e, a field that is in list, the left side of an assignment, is the same one after it: see
// parts.
func (l *lowerer) staysThere(e ast.Expr, list []ast.Expr, isChanged func(ast.Expr) bool, several bool) bool {
	x := ast.Unparen(e).(*ast.SelectorExpr).X
	if several || l.mode == reference || !isPath(x) || isChanged != nil && isChanged(x) {
		return false
	}
	for ; ; x = ast.Unparen(x).(*ast.SelectorExpr).X {
		if slices.ContainsFunc(list, func(e ast.Expr) bool { return l.same(ast.Unparen(e), ast.Unparen(x)) }) {
			return false
		}
		if _, ok := ast.Unparen(x).(*ast.SelectorExpr); !ok {
			return true
		}
	}
}

// isPath reports whether e has only the names of a variable and of fields.
func isPath(e ast.Expr) bool {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return isPath(e.X)
	}
	return false
}

// giveNames writes the assignment to the expressions of vars of the variables in names, which has commas between
// them. pos is the position of the operator.
func (l *lowerer) giveNames(vars []ast.Expr, names string, pos token.Pos) {
	write := func() {
		c := l.operands(vars[0].Pos(), vars[len(vars)-1].End(), vars)
		l.add(c)
		l.gen(" = "+names, pos)
	}
	if slices.ContainsFunc(vars, l.lacksName) {
		l.add(l.parts(vars, nil, true, write))
		return
	}
	value := &ast.BadExpr{From: pos, To: pos}
	list := strings.Split(names, ", ")
	for i, v := range vars {
		list[i] = l.text(l.givenTo(v, value, gen(list[i], 0)))
	}
	names = strings.Join(list, ", ")
	write()
}

// giveField writes the assignment of the value of v, whose code is c, to left, a field that can be absent whose code
// is place.
func (l *lowerer) giveField(left ast.Expr, place code, v ast.Expr, c code) {
	l.add(place)
	if l.lacksName(left) {
		l.gen(".Value = ", v.Pos())
		l.add(c)
		l.gen("; ", v.End())
		l.add(place.repeat())
		l.gen(".Set = "+l.builtin("true", v.End()), v.End())
		return
	}
	l.gen(" = ", v.Pos())
	l.add(l.givenTo(left, v, c))
}

// Asking for the value.

// isPresent writes the beginning of an if statement for when e, a field that can be absent and the left of a "??" at
// pos, is there, up to its brace. It returns the code for its value.
func (l *lowerer) isPresent(e ast.Expr, pos token.Pos) code {
	c := l.expr(e)
	l.gen("if ", e.Pos())
	if x := ast.Unparen(e).(*ast.SelectorExpr).X; l.mode == reference || !isPath(x) {
		name := l.newName()
		l.gen(name+" := ", e.Pos())
		l.add(l.inHeader(e, c))
		l.gen("; ", e.End())
		c = l.ref(name, e)
	}
	l.add(c)
	l.gen(".Set { ", pos)
	return append(c.repeat(), gen(".Value", l.offset(e.End()))...)
}

// foundValue writes the end of the condition of the if statement for e, x ?? y, once it says that what is before the
// last "?." of x is not nil, and the brace. It returns the code for the value of x.
func (l *lowerer) foundValue(e *ast.CoalesceExpr, x ast.Expr) code {
	if l.optionalOf(x) == nil {
		l.gen(" { ", e.OpPos)
		return l.expr(x) // it can have statements before
	}
	c := l.expr(x)
	l.gen(" && ", e.OpPos)
	l.add(c)
	l.gen(".Set { ", e.OpPos)
	return append(c.repeat(), gen(".Value", l.offset(x.End()))...)
}

// isPathAfter reports whether x, an operand whose last "?." is t, has only names of fields after it.
func isPathAfter(t *ast.TryExpr, x ast.Expr) bool {
	return !slices.ContainsFunc(pathTo(t, x), func(e ast.Expr) bool {
		switch e.(type) {
		case *ast.SelectorExpr, *ast.ParenExpr:
			return false
		}
		return true
	})
}

// asksPresent reports whether p, a pattern of a struct, has fields that can be absent, which it asks for.
func (l *lowerer) asksPresent(p ast.Expr) bool {
	lit, ok := p.(*ast.CompositeLit)
	return ok && slices.ContainsFunc(lit.Elts, func(elt ast.Expr) bool {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			return false
		}
		key, _ := kv.Key.(*ast.Ident)
		v, _ := l.types.Info.Uses[key].(*types.Var)
		return v != nil && v.IsOptional()
	})
}

// presentTest returns the code for the condition that a field that can be absent, whose code is v, is there, or
// that it is not if not is set.
func (m *matcher) presentTest(t test, v code, not, untyped bool) code {
	l := m.l
	at := l.offset(t.Pos())
	c := append(v, gen(".Set", at)...)
	switch {
	case untyped || t.other:
		return append(c, gen(" == "+l.builtin(strconv.FormatBool(!not), t.Pos()), at)...)
	case not:
		return slices.Concat(gen("!", at), c)
	}
	return c
}

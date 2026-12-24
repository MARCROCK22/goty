package transpile

import (
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Patterns for a text, strings whose values are variables that take parts of it. The code
// takes it apart from left to right, and then reads each part as what its variable is:
//
//	match path {
//		$"/users/{id int}" => user(id)
//		$"/files/{dir}/{name}.gz" => file(dir, name)
//		_ => other()
//	}
//
//	if tmp1, ok := strings.CutPrefix(path, "/users/"); ok {
//		if id, err := strconv.Atoi(tmp1); err == nil {
//			user(id)
//			break
//		}
//	}
//	if tmp2, ok := strings.CutPrefix(path, "/files/"); ok {
//		if dir, tmp3, ok := strings.Cut(tmp2, "/"); ok {
//			if name, ok := strings.CutSuffix(tmp3, ".gz"); ok {
//				file(dir, name)
//				break
//			}
//		}
//	}
//	other()
//
// Each step is an if statement if it gives something that another one or the arm needs, or
// else a condition: $"#{_}" is strings.HasPrefix(path, "#").

// A textStep is one of those that say whether a text has a pattern. A step takes the part that
// another one gives, or the whole text, and gives others.
type textStep struct {
	kind  textStepKind
	of    *textPart // or nil: the whole text
	fixed string    // the text that it looks for
	gives []*textPart

	// Of what reads a part, how it does, and as what.
	reading types.Reading
	typ     ast.Expr
}

type textStepKind int

const (
	cutPrefix textStepKind = iota // gives what is after it
	cutText                       // gives what is before it, and what is after it
	cutSuffix                     // gives what is before it
	readPart                      // gives the value
)

// A textPart is a part of a text, or the value that it is read as.
type textPart struct {
	needed bool
	v      *textVar // the variable of the pattern that it is for, or nil
	name   code     // the variable that has it, once the step that gives it is written
}

// A textVar is a variable of a pattern for a text.
type textVar struct {
	id *ast.Ident
	as varValue
}

// A varValue is how the value of a variable is that of its place.
type varValue struct {
	conv    ast.Expr // the type to convert it to, or nil
	pointer bool     // it is what the one there points to
	text    bool     // the place is that of a text, whose type can be other than string
	zero    code     // or it is this code, that of a type with an error
}

// isText reports whether p is a pattern for a text that has values. Any other is a constant.
func isText(p ast.Expr) bool {
	s, ok := p.(*ast.StringExpr)
	return ok && s.Pattern && len(s.Values) > 0
}

// isText reports whether t is the test of a pattern for a text.
func (t test) isText() bool { return len(t.text) > 0 }

// addText adds to the row the pattern p, for the text at at.
func (r *row) addText(l *lowerer, p *ast.StringExpr, known *types.Pattern, at *place) {
	r.wrong = r.wrong || known == nil
	if t := l.newTest(p, known, at); t.isText() {
		r.tests = append(r.tests, t)
	} else if v := l.wholeText(p); v != nil {
		r.vars = append(r.vars, patternVar{id: v.id, at: at, as: v.as})
	}
	// In an Editor translation, a variable whose type has an error is there too, for the code
	// that uses it.
	for _, e := range ast.PatternParts(p) {
		if v, ok := e.(*ast.PatternVar); ok && v.Name.Name != "_" && l.readingOf(v) == types.NoReading {
			start, end := l.offset(v.Type.Pos()), l.offset(v.Type.End())
			// In new(T), gopls would offer values too.
			zero := slices.Concat(gen(l.builtin("any", v.Pos())+"("+l.builtin("nil", v.Pos())+").(", start), l.expr(v.Type), gen(")", end))
			r.vars = append(r.vars, patternVar{id: v.Name, at: &place{elem: zero}, as: varValue{zero: zero}})
		}
	}
}

// readingOf returns how the part of a text that e takes, a variable, is read.
func (l *lowerer) readingOf(e ast.Expr) types.Reading {
	v, ok := e.(*ast.PatternVar)
	if !ok {
		return types.AsString
	}
	if t := l.types.Info.TypeOf(v.Type); t != nil {
		return types.ReadingOf(t)
	}
	return types.NoReading
}

// unmarshals reports whether p is a pattern for a text that calls the method UnmarshalText of some
// of its variables.
func (l *lowerer) unmarshals(p *ast.StringExpr) bool {
	return slices.ContainsFunc(ast.PatternParts(p), func(e ast.Expr) bool { return l.readingOf(e) == types.WithUnmarshal })
}

// anyText reports whether p, a pattern for a text, has all of them.
func (l *lowerer) anyText(p *ast.StringExpr) bool {
	return len(p.Values) == 1 && p.TextBefore(0) == "" && p.TextBefore(1) == "" && l.readingOf(p.Values[0].X) == types.AsString
}

// wholeText returns the variable of p, a pattern for a text that has all of them, or nil if it
// has none.
func (l *lowerer) wholeText(p *ast.StringExpr) *textVar {
	if !l.anyText(p) {
		return nil
	}
	return l.textVar(p.Values[0].X)
}

// textVar returns the variable e of a pattern for a text, or nil if it is "_" or an error.
func (l *lowerer) textVar(e ast.Expr) *textVar {
	id := ast.PatternName(e)
	if id == nil || id.Name == "_" {
		return nil
	}
	v := &textVar{id: id, as: varValue{text: true}}
	if e, ok := e.(*ast.PatternVar); ok {
		v.as.conv = l.textConv(e)
		switch l.readingOf(e) {
		case types.WithUnmarshal:
			v.as.pointer = true
		case types.NoReading:
			return nil
		}
	}
	return v
}

// textConv returns the type of v, a variable of a pattern for a text, if what the code reads has
// another one, or nil.
func (l *lowerer) textConv(v *ast.PatternVar) ast.Expr {
	T := l.types.Info.TypeOf(v.Type)
	var has types.BasicKind
	switch l.readingOf(v) {
	case types.AsString:
		has = types.String
	case types.AsInt:
		has = types.Int64
		if types.Identical(T, types.Typ[types.Int]) {
			return nil // strconv.Atoi
		}
	case types.AsUint:
		has = types.Uint64
	case types.AsFloat:
		has = types.Float64
	case types.AsBool:
		has = types.Bool
	default:
		return nil
	}
	if types.Identical(T, types.Typ[has]) {
		return nil
	}
	return v.Type
}

// textSteps returns the steps for the pattern p. There are none if it has all the texts.
func (l *lowerer) textSteps(p *ast.StringExpr) []*textStep {
	if l.anyText(p) {
		return nil
	}
	var steps, reads []*textStep
	var rest *textPart
	add := func(kind textStepKind, fixed string, gives ...*textPart) {
		if rest != nil {
			rest.needed = true
		}
		steps = append(steps, &textStep{kind: kind, of: rest, fixed: fixed, gives: gives})
	}
	if fixed := p.TextBefore(0); fixed != "" {
		next := new(textPart)
		add(cutPrefix, fixed, next)
		rest = next
	}
	for i, v := range p.Values {
		part := rest
		if fixed := p.TextBefore(i + 1); i < len(p.Values)-1 {
			next := new(textPart)
			part = new(textPart)
			add(cutText, fixed, part, next)
			rest = next
		} else if fixed != "" {
			part = new(textPart)
			add(cutSuffix, fixed, part)
		}
		reading := l.readingOf(v.X)
		if reading != types.AsString && reading != types.NoReading {
			if part != nil { // or else it is the whole text
				part.needed = true
			}
			value := new(textPart)
			reads = append(reads, &textStep{kind: readPart, of: part, gives: []*textPart{value}, reading: reading, typ: v.X.(*ast.PatternVar).Type})
			part = value
		}
		if of := l.textVar(v.X); of != nil && part != nil {
			part.v, part.needed = of, true
		}
	}
	return append(steps, reads...)
}

// needsIf reports whether the step needs an if statement for what it gives.
func (s *textStep) needsIf() bool {
	return s.kind == readPart && s.reading != types.WithUnmarshal || slices.ContainsFunc(s.gives, func(p *textPart) bool { return p.needed })
}

// textIf writes the header of an if statement up to the condition that the first step of the
// test i of r is true, and returns what is left of r. nested tells whether it is in another one.
func (m *matcher) textIf(r *row, i int, nested bool) *row {
	l := m.l
	t := r.tests[i]
	pos := t.Pos()
	step := t.text[0]
	next := &row{arm: r.arm, wrong: r.wrong, vars: slices.Clone(r.vars), tests: slices.Clone(r.tests)}
	if next.tests[i].text = t.text[1:]; len(t.text) == 1 {
		next.tests = slices.Delete(next.tests, i, i+1)
	}

	var names code
	direct := false
	for k, part := range step.gives {
		if k > 0 {
			names = append(names, gen(", ", l.offset(pos))...)
		}
		direct = part.needed && m.isDirect(part, r, i)
		switch {
		case !part.needed:
			part.name = gen("_", l.offset(pos))
		case direct:
			part.name = l.source(part.v.id.Pos(), part.v.id.End())
		default:
			part.name = gen(l.newName(), l.offset(pos))
			if part.v != nil {
				next.vars = append(next.vars, patternVar{id: part.v.id, at: &place{elem: part.name.repeat()}, as: part.v.as})
			}
		}
		names = append(names, part.name...)
	}

	if step.reading == types.WithUnmarshal {
		start, end := l.offset(step.typ.Pos()), l.offset(step.typ.End())
		if direct && nested {
			l.gen("var ", pos)
			l.add(names)
			l.gen(" ", pos)
			l.add(l.expr(step.typ))
			l.gen("; if ", pos)
		} else {
			assign := " := "
			if direct { // the variable cannot be a copy of what is read, which can have a lock
				assign += "*"
			}
			l.gen("if ", pos)
			l.add(names)
			l.add(slices.Concat(gen(assign+l.builtin("new", pos)+"(", start), l.expr(step.typ), gen("); ", end)))
		}
		l.add(m.unmarshal(m.again(step.gives[0].name, pos), step, t, false))
		return next
	}
	x := m.textOf(step, t)
	l.gen("if ", pos)
	l.add(names)
	if step.kind == readPart {
		err := l.errorNameInIf(nil)
		l.gen(", "+err+" := ", pos)
		l.add(m.readText(step, x, pos))
		l.gen("; "+err+" == "+l.builtin("nil", pos), pos)
		return next
	}
	f := map[textStepKind]string{cutPrefix: "CutPrefix", cutText: "Cut", cutSuffix: "CutSuffix"}[step.kind]
	ok := l.okName()
	l.gen(", "+ok+" := ", pos)
	l.add(m.callStrings(f, x, step, t.Expr))
	l.gen("; "+ok, pos)
	return next
}

// textCondition returns the code for the condition that the first step of t is true, or false if
// not is set, for a step that needs no if statement. If untyped is set, that condition cannot
// have the type bool.
func (m *matcher) textCondition(t test, not, untyped bool) code {
	l := m.l
	step := t.text[0]
	at := l.offset(t.Pos())
	if step.kind == readPart {
		start, end := l.offset(step.typ.Pos()), l.offset(step.typ.End())
		value := slices.Concat(gen(l.builtin("new", t.Pos())+"(", start), l.expr(step.typ), gen(")", end))
		return m.unmarshal(value, step, t, not)
	}
	f := map[textStepKind]string{cutPrefix: "HasPrefix", cutText: "Contains", cutSuffix: "HasSuffix"}[step.kind]
	c := m.callStrings(f, m.textOf(step, t), step, t.Expr)
	switch {
	case untyped:
		return append(c, gen(" == "+l.builtin(strconv.FormatBool(!not), t.Pos()), at)...)
	case not:
		return slices.Concat(gen("!", at), c)
	}
	return c
}

// textOf returns the code for what the step of t takes, whose type is string.
func (m *matcher) textOf(step *textStep, t test) code {
	if step.of != nil {
		return m.again(step.of.name, t.Pos())
	}
	return m.textAt(t.at, t.Pos())
}

// textAt returns the code for the text at p as a string, to write it at pos.
func (m *matcher) textAt(p *place, pos token.Pos) code {
	l := m.l
	c := m.at(p, pos)
	if p.typ == nil || types.Identical(p.typ, types.Typ[types.String]) {
		return c
	}
	if b, ok := p.typ.Underlying().(*types.Basic); !isTypeParam(p.typ) && (!ok || b.Info()&types.IsString == 0) {
		return c // an error
	}
	return slices.Concat(gen(l.builtin("string", pos)+"(", l.offset(pos)), c, gen(")", l.offset(pos)))
}

// callStrings returns the call of the function f of strings for x and the text that step looks
// for, which is in the pattern p.
func (m *matcher) callStrings(f string, x code, step *textStep, p ast.Expr) code {
	at := m.l.offset(p.Pos())
	quoted := strconv.Quote(step.fixed)
	if p.(*ast.StringExpr).IsRaw() && strings.ContainsAny(step.fixed, `"\\`) && strconv.CanBackquote(step.fixed) {
		quoted = "`" + step.fixed + "`"
	}
	return slices.Concat(gen(m.l.stdPackage("strings", p.Pos())+"."+f+"(", at), x, gen(", "+quoted+")", at))
}

// readText returns the call that reads x, the code for a text, as step says.
func (m *matcher) readText(step *textStep, x code, pos token.Pos) code {
	l := m.l
	at := l.offset(pos)
	T := l.types.Info.TypeOf(step.typ)
	size := func() string {
		switch T.Underlying().(*types.Basic).Kind() {
		case types.Int8, types.Uint8:
			return "8"
		case types.Int16, types.Uint16:
			return "16"
		case types.Int32, types.Uint32, types.Float32:
			return "32"
		case types.Int, types.Uint, types.Uintptr:
			return "0"
		}
		return "64"
	}
	pkg, f, args := "strconv", "", ""
	switch step.reading {
	case types.AsInt:
		if f = "Atoi"; T.Underlying().(*types.Basic).Kind() != types.Int {
			f, args = "ParseInt", ", 10, "+size()
		}
	case types.AsUint:
		f, args = "ParseUint", ", 10, "+size()
	case types.AsFloat:
		f, args = "ParseFloat", ", "+size()
	case types.AsBool:
		f = "ParseBool"
	case types.AsDuration:
		pkg, f = "time", "ParseDuration"
	}
	return slices.Concat(gen(l.stdPackage(pkg, pos)+"."+f+"(", at), x, gen(args+")", at))
}

// unmarshal returns the code for the condition that value, the code for one whose type has the
// method UnmarshalText, can be read from what the step of t takes, or that it cannot if not is
// set.
func (m *matcher) unmarshal(value code, step *textStep, t test, not bool) code {
	l := m.l
	pos := t.Pos()
	at := l.offset(pos)
	var x code
	if step.of == nil {
		x = m.at(t.at, pos) // the conversion is the same from any type of string
	} else {
		x = m.textOf(step, t)
	}
	return slices.Concat(value, gen(".UnmarshalText([]"+l.builtin("byte", pos)+"(", at), x, gen("))"+equals(not)+l.builtin("nil", pos), at))
}

// isDirect reports whether the variable of a pattern is the one that has the part in the header
// of the if statement of its step, for the test i of r: its value is that of the part, and the
// code after it cannot need something else with its name.
func (m *matcher) isDirect(part *textPart, r *row, i int) bool {
	l := m.l
	if part.v == nil || part.v.as.conv != nil || m.sharing != nil {
		return false
	}
	name := part.v.id.Name
	if l.codeNeeds(name) || m.elseNeeds(name) {
		return false
	}
	if part.v.as.pointer && hasIdent(m.e.X, name) {
		return false // its declaration is before what reads the text
	}
	has := func(e ast.Expr) bool { return e != nil && hasIdent(e, name) }
	if slices.ContainsFunc(ast.PatternParts(r.tests[i].Expr), func(e ast.Expr) bool {
		v, ok := e.(*ast.PatternVar)
		return ok && has(v.Type)
	}) {
		return false
	}
	if len(r.tests) == 1 && !slices.ContainsFunc(r.vars, func(v patternVar) bool {
		return v.at.elem == nil || l.textMentions(v.at.elem, name) || has(v.as.conv)
	}) {
		return true // nothing reads the value again
	}
	return !slices.ContainsFunc(m.reads(), func(c code) bool { return l.textMentions(c, name) }) &&
		!slices.ContainsFunc(r.tests, func(t test) bool { return t.Expr != r.tests[i].Expr && has(t.Expr) }) &&
		!slices.ContainsFunc(r.vars, func(v patternVar) bool { return has(v.as.conv) })
}

// callsStrings reports whether the code for e, whose pattern is for a text, is a call of a function
// of package strings.
func (l *lowerer) callsStrings(e *ast.IsExpr) bool {
	if !isText(e.Pattern) || !l.isComparison(e) || l.isOtherBool(e) {
		return false
	}
	return l.textSteps(e.Pattern.(*ast.StringExpr))[0].kind != readPart
}

// inHeaders reports whether the pattern of the only test of r is for a text, and all its variables
// are those of the headers of its if statements. Then what is after the pattern can be in the last
// one.
func (m *matcher) inHeaders(r *row) bool {
	if m.l.mode == Editor || m.l.mode == reference || len(r.tests) != 1 || !r.tests[0].isText() || len(r.vars) > 0 {
		return false
	}
	for _, step := range r.tests[0].text {
		for _, part := range step.gives {
			if part.v != nil && !m.isDirect(part, r, 0) {
				return false
			}
		}
	}
	return true
}

// writesType reports whether the code for a pattern for a text has the type of v, one of its
// variables.
func (l *lowerer) writesType(v *ast.PatternVar) bool {
	switch l.readingOf(v) {
	case types.WithUnmarshal:
		return true
	case types.AsDuration:
		_, isSelector := ast.Unparen(v.Type).(*ast.SelectorExpr)
		return isSelector && l.mode != Editor // that of time.ParseDuration is the same package
	case types.NoReading:
		return v.Name.Name != "_"
	}
	return v.Name.Name != "_" && l.textConv(v) != nil
}

// missingTypes writes, for an Editor translation, a place for the types of the variables in the
// patterns for a text in p that have a blank after their name, as in {id }: somebody is going to
// write them.
func (l *lowerer) missingTypes(p ast.Expr) {
	parts := ast.PatternParts(p)
	if call, ok := p.(*ast.CallExpr); ok {
		parts = call.Args
	}
	for _, part := range parts {
		l.missingTypes(part)
	}
	if !isText(p) {
		return
	}
	for _, v := range p.(*ast.StringExpr).Values {
		if at, ok := MissingType(v); ok {
			l.gen("var _ (", at)
			l.add(l.rest(&ast.BadExpr{From: at, To: at}))
			l.gen("); ", at)
		}
	}
}

// MissingType returns where the type of v, a value in a pattern for a text, can go, if there is
// a blank for it after the name of its variable, and none before.
func MissingType(v *ast.StringValue) (at token.Pos, ok bool) {
	id, ok := v.X.(*ast.Ident)
	return v.Rbrace, ok && v.Rbrace.IsValid() && !v.Colon.IsValid() && id.Pos() == v.Lbrace+1 && id.End() < v.Rbrace
}

// elseNeeds reports whether what is in the "else" of the statement of the matcher, for which what
// its header declares is too, needs something else with that name.
func (m *matcher) elseNeeds(name string) bool {
	if m.other == nil {
		return false
	}
	l := m.l
	info := l.types.Info
	if _, isType := l.lookup(name, m.other.Pos()).(*types.TypeName); isType {
		return true // the translation can write it
	}
	if l.defaultsNeed(m.other, name) {
		return true
	}
	needs := false
	ast.Inspect(m.other, func(n ast.Node) bool {
		if s, ok := n.(*ast.ReturnStmt); ok && len(s.Results) == 0 { // it returns those with a name
			result, ok := l.lookup(name, m.other.Pos()).(*types.Var)
			needs = needs || ok && result.Kind() == types.ResultVar
		}
		id, ok := n.(*ast.Ident)
		if !ok || id.Name != name || needs {
			return !needs
		}
		if _, isDef := info.Defs[id]; isDef {
			return true
		}
		switch obj := info.Uses[id].(type) {
		case nil:
			needs = true
		case *types.Label:
		case *types.Var:
			needs = !obj.IsField() && (obj.Pos() < m.other.Pos() || m.other.End() <= obj.Pos())
		case *types.Func:
			needs = obj.Signature().Recv() == nil
		default:
			needs = obj.Pos() < m.other.Pos() || m.other.End() <= obj.Pos()
		}
		return !needs
	})
	return needs
}

// valueOf returns the code for the value of the variable v, to write it at pos.
func (m *matcher) valueOf(v patternVar, pos token.Pos) code {
	l := m.l
	if v.as.zero != nil {
		return v.as.zero // the editor needs to know where its type is
	}
	c := m.at
	if v.as.text && v.as.conv == nil {
		c = m.textAt
	}
	value := c(v.at, pos)
	switch {
	case v.as.pointer:
		return slices.Concat(gen("*", l.offset(pos)), value)
	case v.as.conv != nil:
		return slices.Concat(l.expr(v.as.conv), gen("(", l.offset(pos)), value, gen(")", l.offset(pos)))
	}
	return value
}

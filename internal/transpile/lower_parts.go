package transpile

import (
	"go/token"
	"slices"
	"strconv"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// This file writes the code for the patterns of the parts of a value: the elements of a
// slice or an array, and the fields of a struct. Each part has its place, and the length
// of a slice is a test too, which comes before those of its elements:
//
//	match args {
//		[] => 0
//		["add", name, ...rest] => add(name, rest)
//		[..., last] => use(last)
//	}
//
//	switch {
//	case len(args) == 0:
//		tmp1 = 0
//	case len(args) >= 2 && args[0] == "add":
//		name, rest := args[1], args[2:]
//		tmp1 = add(name, rest)
//	default:
//		last := args[len(args)-1]
//		tmp1 = use(last)
//	}
//
// The match is as one on several values, each one of which is a part. A variant with data
// needs an if statement for its variable, as there. See tupleMatch.

// A part is where a place is in the value that has it: a field, or something of a slice or
// an array.
type part struct {
	kind  partKind
	field string
	// The index of an element; or how many elements are before the "...", and after it.
	i, n int
}

type partKind int

const (
	fieldPart partKind = iota
	elemPart           // x[i]
	lastPart           // x[len(x)-n]
	restPart           // x[i:len(x)-n]
)

// child returns the place of a part of the value at p, whose type is typ. There is only one
// for each part, so that the tests of several patterns are of the same place.
func (p *place) child(at part, typ types.Type) *place {
	if c := p.parts[at]; c != nil {
		return c
	}
	if p.parts == nil {
		p.parts = make(map[part]*place)
	}
	c := &place{typ: typ, of: p.of, in: p, part: at}
	p.parts[at] = c
	return c
}

// root returns the place that has p, which no other has.
func (p *place) root() *place {
	for p.in != nil {
		p = p.in
	}
	return p
}

// partCode returns the code for p, a part of a value, whose code whole returns.
func (m *matcher) partCode(p *place, pos token.Pos, whole func() code) code {
	l := m.l
	at := l.offset(pos)
	length := func(n int) code {
		return slices.Concat(gen(l.builtin("len", pos)+"(", at), whole().repeat(), gen(")-"+strconv.Itoa(n), at))
	}
	c := whole()
	if m.pointer != nil && p.in.in == nil && !p.in.asked {
		if p.part.kind == fieldPart {
			return append(m.again(m.pointer, pos), gen("."+p.part.field, at)...)
		}
		c = slices.Concat(gen("(", at), c, gen(")", at))
	}
	switch p.part.kind {
	case fieldPart:
		if p.key != nil && l.mode == Editor {
			return slices.Concat(c, gen(".", at), l.source(p.key.Pos(), p.key.End()).repeat())
		}
		return append(c, gen("."+p.part.field, at)...)
	case elemPart:
		return append(c, gen("["+strconv.Itoa(p.part.i)+"]", at)...)
	case lastPart:
		return slices.Concat(c, gen("[", at), length(p.part.n), gen("]", at))
	}
	i, n := p.part.i, p.part.n
	if i == 0 && n == 0 {
		return c
	}
	c = append(c, gen("[", at)...)
	if i > 0 {
		c = append(c, gen(strconv.Itoa(i), at)...)
	}
	c = append(c, gen(":", at)...)
	if n > 0 {
		c = append(c, length(n)...)
	}
	return append(c, gen("]", at)...)
}

// pointerOf returns the code for p if e, whose parts have patterns, is *p. If nothing can
// change it in the meantime, they are read there, as p.Field: a copy of all of it is only to
// read some of them, and go vet reports the one of a struct with a lock.
func (l *lowerer) pointerOf(e ast.Expr) code {
	star, ok := ast.Unparen(e).(*ast.StarExpr)
	if !ok || l.mode != Build && l.mode != Plain {
		return nil
	}
	p, ok := ast.Unparen(star.X).(*ast.Ident)
	if !ok || isTypeParam(l.types.Info.TypeOf(p)) {
		return nil
	}
	switch t := l.types.Info.TypeOf(star); t.Underlying().(type) {
	case *types.Pointer, *types.Interface:
		return nil // its pattern asks something of it before it reads the parts of another value
	}
	return l.expr(p).repeat()
}

// reads reports whether the code of the row reads its value, which panics if it is *p and p
// is nil.
func (r *row) reads() bool { return len(r.tests)+len(r.vars) > 0 }

// isParts reports whether p is a pattern for the parts of a value.
func isParts(p ast.Expr) bool {
	switch p := p.(type) {
	case *ast.ListPattern:
		return true
	case *ast.CompositeLit:
		return isTypeName(nameOfStruct(p))
	}
	return false
}

// nameOfStruct returns the type of p, the pattern of a struct, without the "*" of one for a pointer.
func nameOfStruct(p *ast.CompositeLit) ast.Expr {
	if star, ok := p.Type.(*ast.StarExpr); ok {
		return star.X
	}
	return p.Type
}

// partsOf returns the patterns that p has right in it, but for those of a literal that is not
// a pattern, an error, whose code is that of the source.
func partsOf(p ast.Expr) []ast.Expr {
	if _, ok := p.(*ast.CompositeLit); ok && !isParts(p) {
		return nil
	}
	return ast.PatternParts(p)
}

// isTypeName reports whether e, a type, is a name, perhaps with that of its package and
// type arguments.
func isTypeName(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return isTypeName(e.X)
	case *ast.IndexExpr:
		return isTypeName(e.X)
	case *ast.IndexListExpr:
		return isTypeName(e.X)
	}
	return false
}

// isType reports whether Go can parse e as a type. T[A][B] and T[1], which are errors, are not
// types.
func isType(e ast.Expr) bool {
	var args []ast.Expr
	switch x := e.(type) {
	case *ast.ArrayType, *ast.StructType, *ast.FuncType, *ast.InterfaceType, *ast.MapType, *ast.ChanType:
		return true
	case *ast.ParenExpr:
		return isType(x.X)
	case *ast.StarExpr:
		return isType(x.X)
	case *ast.IndexExpr:
		e, args = x.X, []ast.Expr{x.Index}
	case *ast.IndexListExpr:
		e, args = x.X, x.Indices
	}
	if sel, ok := e.(*ast.SelectorExpr); ok {
		e = sel.X
	}
	_, ok := e.(*ast.Ident)
	return ok && !slices.ContainsFunc(args, func(e ast.Expr) bool { return !isType(e) })
}

// hasParts reports whether some pattern of the arms is for the parts of the value, also for those
// of a text, or it is a variant that a value which is not of an enum can be.
func (m *matcher) hasParts() bool {
	return slices.ContainsFunc(m.arms, func(a *matchArm) bool {
		for i, p := range a.Patterns {
			if known := a.patterns[i]; isParts(p) || isText(p) || known != nil && known.Kind == types.VariantPattern && known.Asks != types.AnyPattern {
				return true
			}
		}
		return false
	})
}

// readsParts reports whether p is a pattern for the parts of the value that it is for, and not for
// those of that value once it has the type of the pattern.
func (l *lowerer) readsParts(p ast.Expr) bool {
	known := l.types.Info.Patterns[p]
	return isParts(p) && !isTypePattern(known) && !isErrorPattern(known)
}

// hasAll reports whether p has all the values that can be where it is.
func (l *lowerer) hasAll(p ast.Expr) bool {
	known := l.types.Info.Patterns[p]
	if known == nil || known.Asks != types.AnyPattern {
		return false
	}
	switch known.Kind {
	case types.AnyPattern, types.VarPattern:
		return true
	case types.ListPattern:
		if elts := p.(*ast.ListPattern).Elts; known.Len < 0 && (len(elts) != 1 || !isRest(elts[0])) {
			return false
		}
	case types.TextPattern:
		return l.anyText(p.(*ast.StringExpr))
	case types.StructPattern:
		if l.asksPresent(p) {
			return false
		}
	case types.TuplePattern:
	default:
		return false
	}
	return !slices.ContainsFunc(ast.PatternParts(p), func(p ast.Expr) bool { return !l.hasAll(p) })
}

func isRest(p ast.Expr) bool {
	_, ok := p.(*ast.RestPattern)
	return ok
}

// addParts adds to the row the patterns in p, one for the parts of the value at at.
func (r *row) addParts(l *lowerer, p ast.Expr, known *types.Pattern, at *place) {
	info := l.types.Info
	r.wrong = r.wrong || known == nil
	switch p := p.(type) {
	case *ast.CompositeLit:
		for _, elt := range p.Elts {
			kv, _ := elt.(*ast.KeyValueExpr)
			if kv == nil {
				continue // an error
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			var typ types.Type
			f, ok := info.Uses[key].(*types.Var)
			if ok {
				typ = f.Type()
			}
			field := at.child(part{kind: fieldPart, field: key.Name}, typ)
			if field.key == nil {
				field.key = key
			}
			if ok && f.IsOptional() {
				r.tests = append(r.tests, test{Expr: kv.Value, known: &types.Pattern{Kind: types.PresentPattern}, at: field, present: true})
				field = field.child(part{kind: fieldPart, field: "Value"}, f.ValueType())
			}
			r.add(l, kv.Value, info.Patterns[kv.Value], field)
		}
	case *ast.ListPattern:
		var elem types.Type
		if known != nil {
			elem = known.Elem
		}
		t := test{Expr: p, known: known, at: at, list: true, n: len(p.Elts)}
		rest := slices.IndexFunc(p.Elts, isRest)
		if rest >= 0 {
			t.n--
			t.more = true
		}
		if (known == nil || known.Len < 0) && (t.n > 0 || !t.more) {
			r.tests = append(r.tests, t)
		}
		for i, elt := range p.Elts {
			where, typ := part{kind: elemPart, i: i}, elem
			switch after := len(p.Elts) - i; {
			case i == rest:
				where, typ = part{kind: restPart, i: i, n: after - 1}, at.typ
			case rest >= 0 && i > rest && known != nil && known.Len >= 0:
				where.i = known.Len - after
			case rest >= 0 && i > rest:
				where = part{kind: lastPart, n: after}
			}
			r.add(l, elt, info.Patterns[elt], at.child(where, typ))
		}
	}
}

// ready reports whether the value at at can be read, if the tests of the row that are left
// are not done yet: the length of a slice is tested before its elements are read, that a
// pointer is not nil, before the fields of what it points to, and that a field is there, before
// its value.
func (r *row) ready(at *place) bool {
	for p := at; p.in != nil; p = p.in {
		if slices.ContainsFunc(r.tests, func(t test) bool {
			return t.at == p.in && (t.list && p.part.kind != fieldPart || t.notNil || t.present)
		}) {
			return false
		}
	}
	return true
}

// needsIf reports whether the test needs an if statement for its variable: that of a
// variant, of errors.As or of a type, or what the next step of the one of a text gives.
func (t test) needsIf() bool {
	return t.isVariant() || t.isNamedAs() || t.asksError() || t.isType() || t.as || t.isText() && t.text[0].needsIf()
}

// lengthTest returns the code for the condition that a slice, whose code is v, has the
// length that t, one of its patterns, needs. If not is set, it is for the opposite.
func (m *matcher) lengthTest(t test, v code, not bool) code {
	op := " == "
	switch {
	case t.more && not:
		op = " < "
	case t.more:
		op = " >= "
	case not:
		op = " != "
	}
	start, end := m.l.offset(t.Pos()), m.l.offset(t.End())
	if t.other {
		op := " <= "
		switch {
		case t.more && not:
			op = " > "
		case !t.more:
			op = " == "
			if not {
				op = " != "
			}
		}
		return slices.Concat(gen(strconv.Itoa(t.n)+op+m.l.builtin("len", t.Pos())+"(", start), v, gen(")", end))
	}
	return slices.Concat(gen(m.l.builtin("len", t.Pos())+"(", start), v, gen(")"+op+strconv.Itoa(t.n), end))
}

// partTypes calls f with the type of each pattern for a struct in p, and the type
// arguments that it needs and the pattern does not have. A pattern with an error has them in
// its code already.
func (l *lowerer) partTypes(p ast.Expr, f func(p *ast.CompositeLit, args string)) {
	if l.isExpr(p) {
		return
	}
	if lit, ok := p.(*ast.CompositeLit); ok && isParts(p) {
		var typ types.Type
		if known := l.types.Info.Patterns[p]; known != nil {
			typ = known.Struct
		}
		if args, ok := l.enumArgs(nameOfStruct(lit), typ); ok {
			f(lit, args)
		}
	}
	for _, d := range partsOf(p) {
		l.partTypes(d, f)
	}
}

// isExpr reports whether the code of p, a pattern with an error, is that of an expression, with
// everything in it but the types of its variables: a variant that the enum does not have, as in
// E.Nope(P{A: x}), or patterns for several values where there is one.
func (l *lowerer) isExpr(p ast.Expr) bool {
	switch p.(type) {
	case *ast.CallExpr, *ast.TupleExpr:
		return l.types.Info.Patterns[p] == nil
	}
	return false
}

// useParts writes a use of the types of the patterns for a struct in p, and in an Editor
// translation, of the names of their fields, for the editor to know what they are. See
// useTypes.
func (l *lowerer) useParts(p ast.Expr) {
	l.partTypes(p, func(p *ast.CompositeLit, args string) {
		if l.mode != Editor {
			if l.readsParts(p) && l.onlyThere(p.Type) {
				l.gen("var _ ", p.Type.Pos())
				l.copy(p.Type.Pos(), p.Type.End())
				l.gen(args+"; ", p.Type.End())
			}
			return
		}
		if l.readsParts(p) { // otherwise, the test of the type has it
			l.gen("var _ ", p.Type.Pos())
			l.copy(p.Type.Pos(), p.Type.End())
			l.gen(args+"; ", p.Type.End())
		}
		for _, elt := range p.Elts {
			kv, _ := elt.(*ast.KeyValueExpr)
			if kv == nil {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok || l.types.Info.Uses[key] == nil {
				continue
			}
			name := nameOfStruct(p)
			l.gen("_ = ", key.Pos())
			l.add(l.source(name.Pos(), name.End()).repeat())
			l.gen(args+"{}.", key.Pos())
			l.copy(key.Pos(), key.End())
			l.gen("; ", key.End())
		}
	})
}

// usesParts reports whether useParts has something to write for p.
func (l *lowerer) usesParts(p ast.Expr) (uses bool) {
	l.partTypes(p, func(p *ast.CompositeLit, _ string) {
		uses = uses || l.mode == Editor || l.readsParts(p) && l.onlyThere(p.Type)
	})
	return uses
}

// containsParts reports whether p is a pattern for the parts of a value, or has one.
func containsParts(p ast.Expr) bool {
	return isParts(p) || slices.ContainsFunc(ast.PatternParts(p), containsParts)
}

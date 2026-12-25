package types

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	. "github.com/MARCROCK22/goty/internal/syntax/types/errors"
)

// This file type-checks the patterns for the parts of a value: the elements of a slice or
// an array, and the fields of a struct.

// isStructPattern reports whether p is a pattern for a struct, and not a composite literal
// of a type without a name.
func isStructPattern(p ast.Expr) bool {
	lit, ok := p.(*ast.CompositeLit)
	if !ok || lit.Type == nil {
		return false
	}
	return isStar(lit.Type) || isName(lit.Type)
}

// withStar returns the text of p, the pattern of a struct, for a pointer to it.
func withStar(p ast.Expr) string {
	lit := p.(*ast.CompositeLit)
	var fields []string
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			fields = append(fields, ExprString(kv.Key)+": "+ExprString(kv.Value))
			continue
		}
		fields = append(fields, ExprString(elt)) // an error
	}
	return "*" + ExprString(lit.Type) + "{" + strings.Join(fields, ", ") + "}"
}

// partOf returns the subject for a part of x of type typ, which the errors call name, and
// whose pattern is p.
func (m *matcher) partOf(name string, typ Type, p ast.Expr) *subject {
	return m.check.subject(operand{mode_: variable, expr: &ast.Ident{NamePos: p.Pos(), Name: name}, typ_: typ})
}

// noPointer returns what an error says of x, a pointer to something that has a pattern of
// its own.
func (m *matcher) noPointer(x *subject) string {
	advice := ""
	if x == m.x || slices.Contains(m.tuple, x) {
		advice = ": use *" + ExprString(x.expr)
		if _, ok := x.expr.(*ast.BinaryExpr); ok {
			advice = ""
		} else if x.unnamed {
			advice = ": declare it before the match, and use * and its name"
		}
	}
	return m.check.sprintf("%s is a pointer, which can be nil, and this is a pattern for what it points to%s", x.expr, advice)
}

// listPattern checks the pattern p for x, a slice or an array.
func (m *matcher) listPattern(p *ast.ListPattern, x *subject) *values {
	check := m.check
	vals := &values{expr: p, kind: ListPattern, rest: -1, size: -1}
	valid := x.valid
	var elem Type
	if x.valid {
		u, _ := commonUnder(x.typ(), nil)
		switch u := u.(type) {
		case *Slice:
			elem = u.elem
		case *Array:
			elem, vals.size = u.elem, int(u.len)
			valid = u.len >= 0 // otherwise, its type has an error
		default:
			valid = false
			msg := check.sprintf("a pattern in brackets is for a slice or an array, but %s has type %s", x.expr, x.typ())
			if ptr, ok := u.(*Pointer); ok {
				switch ptr.base.Underlying().(type) {
				case *Slice, *Array:
					msg = m.noPointer(x)
				}
			}
			switch {
			case !x.asksTypes():
			case m.is && x == m.x:
				msg += ": to know whether it has another type, write that one, as in []T or (v []T)"
			default:
				msg += ": to know whether it has another type, use a variable of that one, as in (v []T)"
			}
			check.error(p, InvalidPattern, msg)
		}
	}

	var data []ast.Expr
	for _, elt := range p.Elts {
		r, ok := elt.(*ast.RestPattern)
		switch {
		case !ok:
			data = append(data, elt)
		case vals.rest >= 0:
			check.error(r, InvalidPattern, "a pattern for a slice can have ... only once")
			valid = false
		default:
			vals.rest = len(data)
		}
	}
	if valid && vals.size >= 0 {
		if n := len(data); vals.rest < 0 && n != vals.size || n > vals.size {
			check.errorf(p, WrongArgCount, "the pattern has %d elements, but %s has %d: its type is %s", n, x.expr, vals.size, x.typ())
			valid = false
		}
	}

	// The type after some variables is that of them all, but not past the "...".
	name := ""
	if x.valid {
		name = ExprString(x.expr)
	}
	ok := true
	add := func(elts []ast.Expr, index func(i int) string) {
		xs := make([]*subject, len(elts))
		for i, elt := range elts {
			xs[i] = new(subject)
			if elem != nil {
				xs[i] = m.partOf(name+"["+index(i)+"]", elem, elt)
			}
		}
		for _, d := range m.patternsFor(elts, xs) {
			ok = ok && d != nil
			vals.data = append(vals.data, d)
		}
	}
	for first, i := 0, 0; i <= len(p.Elts); i++ {
		if i < len(p.Elts) {
			if _, ok := p.Elts[i].(*ast.RestPattern); !ok {
				continue
			}
		}
		elts := p.Elts[first:i]
		if first == 0 {
			add(elts, strconv.Itoa)
		} else {
			add(elts, func(i int) string { return "len(" + name + ")-" + strconv.Itoa(len(elts)-i) })
		}
		if i < len(p.Elts) {
			ok = m.restPattern(p.Elts[i].(*ast.RestPattern), x, vals.size >= 0) && ok
		}
		first = i + 1
	}
	if !valid || !ok {
		return nil
	}
	check.recordPattern(p, &Pattern{Kind: ListPattern, Elem: elem, Len: vals.size})
	return vals
}

// restPattern checks p, the "..." of the pattern for x, a slice, or an array if array is
// set, and reports whether it has no errors.
func (m *matcher) restPattern(p *ast.RestPattern, x *subject, array bool) bool {
	check := m.check
	if p.Name == nil {
		check.recordPattern(p, &Pattern{Kind: AnyPattern})
		return true
	}
	typs := []Type{x.varType()} // slicing a slice does not change its type
	valid := x.valid
	if valid {
		switch u, _ := commonUnder(x.typ(), nil); u.(type) {
		case *Slice:
		case *Array:
			if p.Name.Name != "_" {
				advice := check.sprintf("use the array as one, as in %s[:]", x.expr)
				if x.unnamed {
					advice = "declare the array before the match, and use it as one, as in a[:]"
				}
				check.errorf(p, InvalidPattern, "the rest of an array has no name in a pattern: for a slice with it, %s", advice)
				valid = false
			}
		default:
			valid = false
		}
		if !valid {
			typs[0] = Typ[Invalid]
		}
	}
	if p.Type != nil {
		T := check.varType(p.Type)
		if array && valid { // ..._ T
			valid = false
			check.errorf(p.Type, InvalidPattern, "the rest of an array has no type in a pattern")
		}
		m.types(p.Type, T, []ast.Expr{p}, typs)
	} else if valid && check.isPredeclaredType(p.Name) {
		check.errorf(p, InvalidPattern, "%s is a type, and what ... takes needs none: write ... alone, or with a name", p.Name.Name)
		m.wrongVariable(p.Name)
		check.recordPattern(p, &Pattern{Kind: AnyPattern}) // for the rest of the list
		return false
	}
	m.variable(p, p.Name, typs[0], valid)
	return valid
}

// structPattern checks the pattern p for x, a struct.
func (m *matcher) structPattern(p *ast.CompositeLit, x *subject) *values {
	check := m.check
	T, obj, asks := m.structType(p, x)
	typ := p.Type // without its "*"
	star := T != nil && isStar(typ)
	if star {
		typ = typ.(*ast.StarExpr).X
	}
	if T != nil {
		if _, ok := T.Underlying().(*Struct); !ok { // its type arguments have an error
			T = nil
		}
	}
	valid := T != nil
	vals := &values{expr: p, kind: StructPattern, typ: T, obj: obj}
	name := ""
	var fields *Struct
	if valid {
		name = ExprString(typ)
		if x.valid && (asks == AnyPattern || asks == PointerPattern) { // or else it has no fields
			name = ExprString(x.expr)
		}
		fields = T.Underlying().(*Struct)
		vals.data = anyFields(fields)
	}
	known := &Pattern{Kind: StructPattern, Struct: T, Asks: asks, Pointer: star}
	if valid && x.valid && asks != AnyPattern {
		check.recordPattern(p, known) // also with errors in it, which has a type anyway
	}

	visited := make(trie[*Var])
	unnamed := false
	for _, elt := range p.Elts {
		kv, _ := elt.(*ast.KeyValueExpr)
		if kv == nil {
			if _, bad := elt.(*ast.BadExpr); !bad && !unnamed && fields != nil {
				check.errorf(elt, InvalidPattern, "the pattern for a struct needs the name of each field, as in %s{%s}", ExprString(p.Type), fieldsUsage(fields))
			}
			unnamed = true
			m.data([]ast.Expr{elt}, nil, nil) // for its variables
			continue
		}
		field := new(subject)
		fld, index := m.field(T, fields, kv, visited)
		if fld != nil {
			field = m.partOf(name+"."+fld.name, fld.ValueType(), kv.Value)
		}
		d := m.patternsFor([]ast.Expr{kv.Value}, []*subject{field})[0]
		if fld != nil && fld.IsOptional() && d != nil {
			d = &values{expr: kv.Value, kind: PresentPattern, data: []*values{d}}
		}
		if fld == nil || d == nil {
			valid = false
			continue
		}
		vals.setField(fields, index, d)
	}
	if !valid || unnamed || !x.valid {
		return nil
	}
	if len(p.Elts) == 0 && !star && (asks == TypePattern || asks == ErrorTypePattern) { // as the type alone
		known.Kind, known.Asks = asks, AnyPattern
	}
	check.recordPattern(p, known)
	if star {
		vals = asking(PointerPattern, p, T, vals)
		vals.obj = obj
		T = NewPointer(T)
	}
	vals = asking(asks, p, T, vals)
	vals.obj = obj
	return vals
}

// fieldsUsage returns an example of the fields of a pattern for s.
func fieldsUsage(s *Struct) string {
	if len(s.fields) == 0 || s.fields[0].name == "_" || s.fields[0].name == "" { // the last one, after an error
		return "Name: name"
	}
	name := s.fields[0].name
	first, n := utf8.DecodeRuneInString(name)
	return name + ": " + string(unicode.ToLower(first)) + name[n:]
}

// structType checks the type of p, a pattern for x, a struct. It returns that of the value
// and its name in p, or nil if there is an error; and what it asks of x, if it is of another type:
// see Pattern.Asks.
func (m *matcher) structType(p *ast.CompositeLit, x *subject) (typ Type, obj *TypeName, asks PatternKind) {
	check := m.check
	name := p.Type // without its "*"
	if star, ok := name.(*ast.StarExpr); ok {
		if name = star.X; !isName(name) || x.valid && !x.asksTypes() {
			m.pointerType(star, x)
			return nil, nil, 0
		}
	}
	var v *Variant
	switch typ := name.(type) {
	case *ast.Ident:
		if check.lookup(typ.Name) == nil {
			v = x.variant(typ.Name)
		}
	case *ast.SelectorExpr:
		v = check.variantOf(typ)
	}
	if v != nil {
		if len(v.params) == 0 {
			check.errorf(p, InvalidPattern, "%s is a variant of an enum, and has no data: write it without {}", v)
		} else {
			check.errorf(p, InvalidPattern, "%s is a variant of an enum, whose data are in parentheses: %s", v, check.variantUsage(v))
		}
		return nil, nil, 0
	}

	var t operand
	check.exprOrType(&t, name, true)
	if !t.isValid() {
		return nil, nil, 0
	}
	if t.mode() != typexpr {
		check.errorf(name, NotAType, "%s is not a type", name)
		return nil, nil, 0
	}
	T := t.typ()
	if !isValid(T) || !check.isComplete(T) {
		return nil, nil, 0
	}
	if _, ok := T.Underlying().(*Struct); !ok {
		switch u, _ := commonUnder(T, nil); u.(type) {
		case *Slice, *Array:
			check.errorf(p, InvalidPattern, "%s is not a struct: a pattern for a slice or an array has no type, as in [a, b]", T)
		default:
			check.errorf(p, InvalidPattern, "%s is not a struct, so it has no pattern with fields", T)
		}
		return nil, nil, 0
	}
	switch T := T.(type) {
	case *Alias:
		obj = T.obj
	case *Named:
		obj = T.obj
	}
	if !x.valid {
		if isGeneric(T) {
			return nil, nil, 0
		}
		return T, obj, 0 // for the types of its variables
	}
	typ = x.typ()
	if ptr, ok := typ.Underlying().(*Pointer); ok && !isTypeParam(typ) {
		typ, asks = ptr.base, PointerPattern
	}
	if isGeneric(T) {
		orig, _ := Unalias(T).(*Named)
		if of, _ := Unalias(typ).(*Named); of != nil && orig != nil && of.Origin() == orig.Origin() {
			if _, ok := T.(*Alias); ok {
				check.errorf(name, WrongTypeArgCount, "cannot use generic type %s without instantiation", T)
				return nil, nil, 0
			}
			return typ, obj, asks // its type arguments are those of the value
		}
	} else if Identical(T, typ) {
		return typ, obj, asks
	}
	if x.asksTypes() {
		if isGeneric(T) {
			check.errorf(name, CannotInferTypeArgs, "%s needs its type arguments, which %s does not say", name, x.expr)
			return nil, nil, 0
		}
		asked := T
		if isStar(p.Type) {
			asked = NewPointer(T)
			check.recordTypeAndValue(p.Type, typexpr, asked, nil)
		}
		asks, valid := m.asks(p, asked, x)
		if !valid {
			return nil, nil, 0
		}
		return T, obj, asks
	}
	check.errorf(p, MismatchedTypes, "this is a pattern for %s, but %s has type %s", T, x.expr, x.typ())
	return nil, nil, 0
}

// pointerType reports the error of a pattern for x with the fields of a struct and a "*" before its type,
// typ, where there can be none: x is a pointer or a struct, or the type is that of a pointer to another one.
func (m *matcher) pointerType(typ *ast.StarExpr, x *subject) {
	check := m.check
	name := ast.Unparen(typ.X)
	for {
		star, ok := name.(*ast.StarExpr)
		if !ok {
			break
		}
		name = ast.Unparen(star.X)
	}
	var t operand
	check.exprOrType(&t, name, true)
	if !t.isValid() {
		return
	}
	usage := "Name: name"
	if !isValid(t.typ()) || !check.isComplete(t.typ()) {
		return
	}
	if s, ok := t.typ().Underlying().(*Struct); ok {
		usage = fieldsUsage(s)
	}
	if x.valid && !x.asksTypes() {
		of := x.typ()
		if p, ok := of.Underlying().(*Pointer); ok {
			of = p.base
		}
		if _, ok := of.Underlying().(*Struct); !ok {
			check.errorf(typ, MismatchedTypes, "this is a pattern for %s, but %s has type %s", ast.Expr(typ), x.expr, x.typ())
			return
		}
	}
	if x.valid && x.asksTypes() {
		check.errorf(typ, InvalidPattern, "a pattern with fields has one * at most: *%s{%s}", name, usage)
		return
	}
	check.errorf(typ, InvalidPattern, "a pattern with fields has no *, also for a pointer: %s{%s}", name, usage)
}

// field checks the name of a field in a pattern for T, a struct with those fields, and
// returns it and where it is, or nil if there is an error. visited has the ones before.
func (m *matcher) field(T Type, fields *Struct, kv *ast.KeyValueExpr, visited trie[*Var]) (*Var, []int) {
	check := m.check
	if T == nil {
		return nil, nil
	}
	key, _ := kv.Key.(*ast.Ident)
	if key == nil {
		check.errorf(kv, InvalidLitField, "invalid field name %s in a pattern", kv.Key)
		return nil, nil
	}
	obj, index, indirect := lookupFieldOrMethod(T, false, check.pkg, key.Name, false)
	if obj == nil {
		alt, _, _ := lookupFieldOrMethod(T, false, check.pkg, key.Name, true)
		check.error(key, MissingLitField, check.lookupError(T, key.Name, alt, true))
		return nil, nil
	}
	fld, _ := obj.(*Var)
	if fld == nil {
		check.errorf(key, MissingLitField, "%s is a method of %s, and not a field", key, T)
		return nil, nil
	}
	check.recordUse(key, fld)
	if indirect {
		check.errorf(key, InvalidLitField, "%s is in %s, which is a pointer and can be nil", key, fieldPath(fields, index[:len(index)-1]))
		return nil, nil
	}
	if alt, n := visited.insert(index, fld); n != 0 {
		switch {
		case fld == alt:
			check.errorf(kv, DuplicateLitField, "duplicate field %s in a pattern", fld.name)
		case n < len(index):
			check.errorf(kv, DuplicateLitField, "the field %s is in %s, which has a pattern too", fld.name, alt.name)
		default:
			check.errorf(kv, DuplicateLitField, "the field %s is in %s, which has a pattern too", alt.name, fld.name)
		}
		return nil, nil
	}
	return fld, index
}

// The values of the patterns for the parts of a value.

// anyFields returns the data of a pattern for s that takes any value.
func anyFields(s *Struct) []*values {
	return slices.Repeat([]*values{anyValue}, len(s.fields))
}

// setField sets the values of the field at index in v, those of a struct with the given
// fields. A promoted one is in those of the field that has it.
func (v *values) setField(fields *Struct, index []int, d *values) {
	for ; len(index) > 1; index = index[1:] {
		in := v.data[index[0]]
		typ := fields.fields[index[0]].typ
		fields = typ.Underlying().(*Struct)
		if in == anyValue {
			in = &values{kind: StructPattern, typ: typ, data: anyFields(fields)}
			v.data[index[0]] = in
		}
		v = in
	}
	v.data[index[0]] = d
}

// fieldTexts returns the fields of v, the values of a struct, that do not have them all, as
// they are in a pattern. See values.pattern.
func (v *values) fieldTexts(full bool, name func(*TypeName) string) []string {
	var list []string
	for i, f := range v.typ.Underlying().(*Struct).fields {
		switch d := v.data[i]; {
		case d.any(), d.kind == AbsentPattern: // see values.absent
		case d.kind == StructPattern && d.obj == nil:
			list = append(list, d.fieldTexts(full, name)...) // they are promoted
		default:
			list = append(list, f.name+": "+d.pattern(full, name))
		}
	}
	return list
}

// anyList reports whether v, the values of a slice or an array, has all of them.
func (v *values) anyList() bool {
	if v.size < 0 && (v.rest < 0 || len(v.data) > 0) {
		return false
	}
	return !slices.ContainsFunc(v.data, func(d *values) bool { return !d.any() })
}

// elementAt returns what the element of v, the values of a slice or an array, can be. It
// is the one at i; or if after is set, the one at i of those after the "...", which are n.
// size is how many elements there are, or -1 if that is not known.
func (v *values) elementAt(i int, after bool, n, size int) *values {
	if after && size >= 0 {
		i, after = size-n+i, false
	}
	switch last := len(v.data) - v.rest; { // how many are after its "..."
	case v.rest < 0: // size is that of v
		return v.data[i]
	case after:
		if n-i <= last {
			return v.data[len(v.data)-(n-i)]
		}
	case i < v.rest:
		return v.data[i]
	case size >= 0 && size-i <= last:
		return v.data[len(v.data)-(size-i)]
	}
	return anyValue
}

// haveElements reports whether v has all the values of w, those of a slice or an array as
// v is. See have.
func (v *values) haveElements(w *values) bool {
	size := w.size
	if w.rest < 0 {
		size = len(w.data)
	}
	if v.rest < 0 && size != len(v.data) || v.rest >= 0 && len(v.data) > max(size, len(w.data)) {
		return false
	}
	for i, d := range v.data {
		at := v.at(i)
		if !d.have(w.elementAt(at.i, at.after, at.n, size)) {
			return false
		}
	}
	return true
}

// A listIndex is where an element of a pattern is: see elementAt.
type listIndex struct {
	i     int
	after bool
	n     int
}

// at returns where the element of v with the given index in its data is.
func (v *values) at(i int) listIndex {
	if v.rest < 0 || i < v.rest {
		return listIndex{i: i}
	}
	return listIndex{i - v.rest, true, len(v.data) - v.rest}
}

// elements returns what row can be for each one of the elements of v, one of the options
// for a slice or an array, and whether it can be v.
func (row *values) elements(v *values) ([]*values, bool) {
	size := v.size
	if v.rest < 0 {
		size = len(v.data)
	}
	if row.kind != ListPattern || row.rest < 0 && (v.rest >= 0 || size != len(row.data)) || v.rest < 0 && len(row.data) > size {
		return nil, false
	}
	data := make([]*values, len(v.data))
	for i := range data {
		at := v.at(i)
		data[i] = row.elementAt(at.i, at.after, at.n, size)
	}
	return data, true
}

// lists returns all the values of a slice or an array, one for each length that the rows,
// some of which have patterns for it, tell from the others.
func lists(rows [][]*values) []*values {
	size, first, last, fixed := -1, 0, 0, -1
	for _, row := range rows {
		v := row[0]
		if v.kind != ListPattern {
			continue
		}
		size = v.size
		if v.rest < 0 {
			fixed = max(fixed, len(v.data))
		} else {
			first, last = max(first, v.rest), max(last, len(v.data)-v.rest)
		}
	}
	of := func(rest, n int) *values {
		return &values{kind: ListPattern, size: size, rest: rest, data: make([]*values, n)}
	}
	if size >= 0 {
		if fixed >= 0 || first+last >= size {
			return []*values{of(-1, size)}
		}
		return []*values{of(first, first+last)}
	}
	// With more elements than those of any pattern without a "...", and than those of
	// each one with it, a slice is as any other that is longer.
	first = max(first, fixed+1-last)
	var list []*values
	for n := range first + last {
		list = append(list, of(-1, n))
	}
	return append(list, of(first, first+last))
}

// tidy moves the "..." of v, some missing values of a slice or an array, after the
// elements next to it that can be anything.
func (v *values) tidy() {
	if v.kind != ListPattern || v.rest < 0 {
		return
	}
	for v.rest < len(v.data) && v.data[v.rest].any() {
		v.rest++
	}
}

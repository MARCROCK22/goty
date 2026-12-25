package transpile

import (
	"bytes"
	"cmp"
	"go/constant"
	"go/token"
	"slices"
	"strconv"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Patterns in patterns. Each level is a switch statement in a case of another:
//
//	x := match o { Option.Some(Shape.Circle(r)) => r, Option.Some(_) => 1, Option.None => 0 }
//
//	var x float64
//	switch tmp1 := o.(type) {
//	case OptionSome[Shape]:
//		switch tmp2 := tmp1.Value.(type) {
//		case ShapeCircle:
//			r := tmp2.R
//			x = r
//		default:
//			x = 1
//		}
//	case OptionNone[Shape]:
//		x = 0
//	default:
//		panic(fmt.Sprintf("goty: match does not cover Option[Shape](%#v)", tmp1))
//	}
//
// That needs each arm to be in only one case. Where several cases would need it,
// as the last one in match p { Pair.Both(1, x) => x, Pair.Both(x, 1) => -x, Pair.Both => 0 }, the
// arms are if statements, one after the other:
//
//	case PairBoth:
//		if tmp1.A == 1 {
//			x := tmp1.B
//			y = x
//			break
//		}
//		if tmp1.B == 1 {
//			...
//		}
//		y = 0

// A datum is a pattern in another, and where the value for it is.
type datum struct {
	ast.Expr
	known *types.Pattern // nil after an error
	typ   types.Type     // of the value, or nil
	field string
}

// data returns the patterns in p, the pattern of a variant, with those for any
// value too.
func (l *lowerer) data(p ast.Expr, known *types.Pattern) []datum {
	call, ok := p.(*ast.CallExpr)
	if !ok || known == nil || known.Variant == nil {
		return nil
	}
	var fields *types.Struct
	if known.Struct != nil {
		fields, _ = known.Struct.Underlying().(*types.Struct)
	}
	var list []datum
	names := known.Variant.Fields()
	for i, arg := range l.pointerVars(call.Args) {
		if i == len(names) {
			break // an error
		}
		d := datum{Expr: arg, known: l.types.Info.Patterns[arg], field: names[i]}
		if fields != nil && i < fields.NumFields() {
			d.typ = fields.Field(i).Type()
		}
		list = append(list, d)
	}
	return list
}

func (d datum) is(kind types.PatternKind) bool { return d.known != nil && d.known.Kind == kind }

// tests reports whether the pattern does not have all the values.
func (d datum) tests() bool { return !d.is(types.AnyPattern) && !d.is(types.VarPattern) }

// isNested reports whether p, a pattern, has others that are not for any value.
func (l *lowerer) isNested(p ast.Expr, known *types.Pattern) bool {
	return slices.ContainsFunc(l.data(p, known), datum.tests)
}

// hasNested reports whether some arm has patterns in others.
func (m *matcher) hasNested() bool { return slices.ContainsFunc(m.arms, m.isNested) }

func (m *matcher) isNested(a *matchArm) bool {
	for i, p := range a.Patterns {
		if m.l.isNested(p, a.patterns[i]) {
			return true
		}
	}
	return false
}

// A place is where a value is: that of the match expression, or a field of a
// variant.
type place struct {
	typ   types.Type // or nil
	of    *option    // or nil
	field string
	elem  code // the code to read one of the values of a match on several; or nil
	asked bool // it is the value of an interface as one of the type that a pattern asks: see matcher.ofType

	// For a part of the value that is in another place: see addParts.
	in    *place
	part  part
	key   *ast.Ident // the name of the field in a pattern, or nil
	parts map[part]*place
}

// A test is a pattern that does not have all the values, and the place of the
// value.
type test struct {
	ast.Expr
	known *types.Pattern // nil after an error
	at    *place

	// If it is that of the length of a slice, how many elements it has, and whether it can
	// have more.
	list bool
	n    int
	more bool

	notNil  bool // it is that of a pointer that has the pattern of what it points to
	present bool // it is that of a field that can be absent, which has to be there

	other bool // the condition of one of those is there already, and has to be another one

	text []*textStep // if it is that of a pattern for a text, what is left of it

	as bool // it is a variant that errors.As looks for with a variable: see isVariantAs
}

// newTest returns the test of p, a pattern whose kind is known, for the value at at. If it asks
// something before, it is that: see row.addAsked.
func (l *lowerer) newTest(p ast.Expr, known *types.Pattern, at *place) test {
	t := test{Expr: p, known: known, at: at, as: l.isVariantAs(p, known)}
	if isText(p) && !asks(known) {
		t.text = l.textSteps(p.(*ast.StringExpr))
	}
	return t
}

func (t test) isVariant() bool { return t.known != nil && t.known.Kind == types.VariantPattern }

// A row is what a pattern of an arm needs to have the value.
type row struct {
	arm   *matchArm
	tests []test
	vars  []patternVar
	never bool // all the patterns of the arm have errors, in an Editor translation
	wrong bool // some pattern for the parts of a value has an error, in one too
}

// A patternVar is a variable of a pattern, and the place of its value.
type patternVar struct {
	id *ast.Ident
	at *place
	as varValue
}

// isValue reports whether the variable has what is at its place as it is.
func (v patternVar) isValue() bool {
	return v.as.conv == nil && !v.as.pointer && v.as.zero == nil &&
		(!v.as.text || v.at.typ != nil && types.Identical(v.at.typ, types.Typ[types.String]))
}

// add adds to the row the pattern p, for the value at at.
func (r *row) add(l *lowerer, p ast.Expr, known *types.Pattern, at *place) {
	p = l.pointerVar(p)
	switch {
	case asks(known):
		r.addAsked(l, p, known, at)
	case isParts(p) && !isTypePattern(known) && !isErrorPattern(known):
		r.addParts(l, p, known, at)
	case isText(p):
		r.addText(l, p.(*ast.StringExpr), known, at)
	case known == nil:
		r.tests = append(r.tests, test{Expr: p, at: at})
	case known.Kind == types.AnyPattern:
	case known.Kind == types.VarPattern:
		r.vars = append(r.vars, patternVar{id: ast.PatternName(p), at: at})
	default:
		r.tests = append(r.tests, l.newTest(p, known, at))
	}
}

// in returns the row that is left of r in an option where the value has passed its
// test number i.
func (r *row) in(l *lowerer, o *option, i int, data []datum) *row {
	next := &row{arm: r.arm, wrong: r.wrong, vars: slices.Clone(r.vars), tests: slices.Clone(r.tests[:i])}
	for j, d := range data {
		at := o.fields[j]
		at.typ, at.field = d.typ, d.field
		next.add(l, d.Expr, d.known, at)
	}
	next.tests = append(next.tests, r.tests[i+1:]...)
	return next
}

// hasAll reports whether the arm is that of any value that gets to it.
func (r *row) hasAll() bool { return len(r.tests) == 0 && r.arm.Guard == nil }

// rows returns the rows of the arms, for the value at at.
func (m *matcher) rows(arms []*matchArm, at *place) []*row {
	var rows []*row
	for _, a := range arms {
		for i, p := range a.Patterns {
			r := &row{arm: a}
			r.add(m.l, p, a.patterns[i], at)
			rows = append(rows, r)
		}
	}
	return rows
}

// A decision is the code for the values that get to a place: that of some arms,
// one after the other, or a switch statement.
type decision struct {
	arms []*row

	on      *place
	options []*option
	rest    *decision // for the values without an option, or nil
}

// An option is a case of a switch statement, or the body of an if statement that
// tests a variant.
type option struct {
	tests  []test // patterns that are the same for the value there
	fields []*place
	then   *decision
	name   code // the variable with the variant, once its statement is written
}

func newOption(t test) *option {
	o := &option{tests: []test{t}}
	if t.isVariant() || t.as {
		for range t.known.Variant.Params() {
			o.fields = append(o.fields, &place{of: o})
		}
	}
	return o
}

// decide returns the code for the rows. all tells whether they are all those that the
// values there can have.
func (m *matcher) decide(rows []*row, all bool) *decision {
	// With a pattern that has all the values, the others of its arm make no
	// difference.
	rows = slices.Clone(rows)
	total := make(map[*matchArm]*row)
	only := func() {
		for _, r := range rows {
			if total[r.arm] == nil && len(r.tests) == 0 && !m.shares(r.arm) {
				total[r.arm] = r
			}
		}
		rows = slices.DeleteFunc(rows, func(r *row) bool { return total[r.arm] != nil && total[r.arm] != r })
	}
	only()
	if len(rows[0].tests) > 0 {
		if d := m.decideSwitch(rows, all); d != nil {
			return d
		}
	}
	if last := rows[len(rows)-1]; all && len(last.tests) > 0 && last.arm.Guard == nil && slices.ContainsFunc(rows, (*row).testsList) && !slices.ContainsFunc(rows, (*row).canMiss) {
		// The other rows have the rest of the values, whatever the length is.
		rows[len(rows)-1] = &row{arm: last.arm, vars: last.vars}
		only()
	}
	return &decision{arms: rows}
}

// testsList reports whether the row has a test of isFirst.
func (r *row) testsList() bool { return slices.ContainsFunc(r.tests, test.isFirst) }

// isFirst reports whether the test is one that comes before those of what is in the value: that of the length
// of a slice, of whether a pointer is nil, or of whether a field is there.
func (t test) isFirst() bool { return t.list || t.notNil || t.present }

// canMiss reports whether there can be values that the type checker does not know of
// where the row has a test: an enum can have some that are no variant. What needs an if
// statement has something to do there too, for its variable.
func (r *row) canMiss() bool {
	return slices.ContainsFunc(r.tests, func(t test) bool { return t.known == nil || t.needsIf() || t.at.isEnum() })
}

// isEnum reports whether the value at p can be of an enum.
func (p *place) isEnum() bool { return p.typ == nil || types.EnumOf(p.typ) != nil }

// decideSwitch returns a switch statement for the rows, or nil if each arm cannot
// be in only one case of it.
func (m *matcher) decideSwitch(rows []*row, all bool) *decision {
	// What the first pattern tests, and better if the others do too.
	d := &decision{on: rows[0].tests[0].at}
	for _, t := range rows[0].tests {
		if rows[0].ready(t.at) && !slices.ContainsFunc(rows, func(r *row) bool { return r.test(t.at) < 0 }) {
			d.on = t.at
			break
		}
	}
	type key struct {
		variant *types.Variant
		typ     string
		value   string
	}
	options := make(map[key]int)
	var groups [][]*row
	var rest []*row
	for _, r := range rows {
		i := r.test(d.on)
		if i < 0 {
			rest = append(rest, r)
			continue
		}
		if rest != nil {
			return nil // the ones of rest have their chance before
		}
		t := r.tests[i]
		if isErrorPattern(t.known) || t.isType() || t.isFirst() || t.isText() {
			return nil // a case would compare the errors, the interfaces, the slices, the pointers, the fields or the texts
		}
		k := key{value: "nil"}
		if t.isVariant() {
			k = key{variant: t.known.Variant}
		} else if tv := m.l.types.Info.Types[t.Expr]; tv.Value != nil {
			k = key{typ: types.TypeString(tv.Type, nil), value: tv.Value.ExactString()}
		}
		group, ok := options[k]
		if !ok {
			group = len(groups)
			options[k] = group
			groups = append(groups, nil)
			d.options = append(d.options, newOption(t))
		}
		groups[group] = append(groups[group], r.in(m.l, d.options[group], i, m.l.data(t.Expr, t.known)))
	}

	seen := make(map[*matchArm]*option)
	var merged []*option
	for i, o := range d.options {
		o.then = m.decide(groups[i], all && rest == nil)
		if rest != nil && !o.then.isTotal() {
			return nil
		}
		// The patterns of an arm can be in one case.
		leaf := o.then.leaf()
		if p := seen[groups[i][0].arm]; p != nil && leaf != nil && leaf == p.then.leaf() && !m.shares(leaf) {
			p.tests = append(p.tests, o.tests...)
			continue
		}
		for _, r := range groups[i] {
			if p := seen[r.arm]; p != nil && p != o {
				return nil
			}
			seen[r.arm] = o
		}
		merged = append(merged, o)
	}
	d.options = merged
	if rest != nil {
		if slices.ContainsFunc(rest, func(r *row) bool { return seen[r.arm] != nil }) {
			return nil
		}
		d.rest = m.decide(rest, all)
	}
	return d
}

// test returns the index of the test of the row for the value at at, or -1.
func (r *row) test(at *place) int {
	return slices.IndexFunc(r.tests, func(t test) bool { return t.at == at })
}

// leaf returns the arm for the values that get to d, if there is only one, or nil.
func (d *decision) leaf() *matchArm {
	if len(d.arms) == 1 && d.arms[0].hasAll() {
		return d.arms[0].arm
	}
	return nil
}

// walk calls f for d and the decisions in it.
func (d *decision) walk(f func(*decision)) {
	f(d)
	for _, o := range d.options {
		o.then.walk(f)
	}
	if d.rest != nil {
		d.rest.walk(f)
	}
}

// panics reports whether some values that get to d have no arm there, without
// those that get to other decisions in it.
func (d *decision) panics() bool {
	if d.arms != nil {
		return !d.arms[len(d.arms)-1].hasAll()
	}
	return d.rest == nil && !d.isCovered()
}

// isTotal reports whether all the values that get to d have an arm in it.
func (d *decision) isTotal() bool {
	total := true
	d.walk(func(d *decision) { total = total && !d.panics() })
	return total
}

// isCovered reports whether the options of d are for all the values that can be
// there: true and false.
func (d *decision) isCovered() bool {
	n := 0
	for _, o := range d.options {
		n += len(o.tests)
	}
	return isBoolean(d.on.typ) && n == 2
}

func isBoolean(t types.Type) bool {
	if t == nil || types.EnumOf(t) != nil {
		return false
	}
	b, ok := t.Underlying().(*types.Basic)
	return ok && b.Info()&types.IsBoolean != 0
}

// uses reports whether d reads something of o, or the value of the match
// expression if o is nil.
func (d *decision) uses(o *option) bool {
	uses := false
	d.walk(func(d *decision) {
		uses = uses || d.arms == nil && d.on.of == o || slices.ContainsFunc(d.arms, func(r *row) bool { return r.uses(o) })
	})
	return uses
}

// uses reports whether the row reads something of o.
func (r *row) uses(o *option) bool {
	return slices.ContainsFunc(r.vars, func(v patternVar) bool { return v.at.of == o }) ||
		slices.ContainsFunc(r.tests, func(t test) bool { return t.at.of == o })
}

// Writing the code.

// nested writes the code for a match with patterns in others.
func (m *matcher) nested() {
	d := m.decide(m.rows(m.arms, &place{typ: m.typ}), true)
	if d.arms != nil {
		m.sequence()
		return
	}
	reads := !d.isTotal() || slices.ContainsFunc(d.options, func(o *option) bool { return o.then.uses(nil) }) || d.rest != nil && d.rest.uses(nil)
	needsVar := slices.ContainsFunc(d.options, func(o *option) bool { return o.then.uses(o) })
	m.typeHeader(needsVar || m.v == nil && reads)
	m.options(d, m.inCase)
	m.end(m.after(m.arms[len(m.arms)-1]), d.panics(), "default: ")
}

// start writes the comments that there are before the arm, but for those that the
// one before it has on its last line.
func (m *matcher) start(a *matchArm) {
	from := m.before(a)
	if i := slices.Index(m.arms, a); i > 0 {
		from = m.after(m.arms[i-1])
	}
	m.comments(from, a.Pos())
}

// comments writes the comments and the space from from to to, which are between
// arms.
func (m *matcher) comments(from, to token.Pos) {
	l := m.l
	c := l.capture(func() { l.between(from, to) })
	// There are no statements for the separators of the arms to end: the place can
	// be after the brace of a switch statement.
	l.add(slices.DeleteFunc(c, func(p piece) bool { return p.kind == generated }))
}

// after returns the position after the arm and its line, if there are comments
// in the rest of it.
func (m *matcher) after(a *matchArm) token.Pos {
	l := m.l
	end := l.offset(a.End())
	line := l.Src[end:]
	if i := bytes.IndexByte(line, '\n'); i >= 0 {
		line = line[:i+1]
	}
	if rest := bytes.TrimLeft(line, " \t,;"); !bytes.HasPrefix(rest, []byte("//")) {
		return a.End()
	}
	return a.End() + token.Pos(len(line))
}

// options writes the cases of the switch statement of d, whose variable is v.
func (m *matcher) options(d *decision, v code) {
	l := m.l
	for i, o := range d.options {
		first := o.tests[0]
		if a := o.then.leaf(); a != nil {
			m.start(a)
		}
		if d.rest == nil && d.isCovered() && i == len(d.options)-1 {
			l.gen("default: ", first.Pos())
		} else {
			l.gen("case ", first.Pos())
			for i, t := range o.tests {
				if i > 0 {
					l.gen(", ", t.Pos())
				}
				if t.isVariant() {
					m.typeCase(t.Expr, t.known)
				} else {
					l.add(m.value(t.Expr, t.known))
				}
			}
			l.gen(": ", first.End())
		}
		o.name = v
		m.then(o.then)
		l.gen("; ", first.End())
	}
	if d.rest != nil {
		pos := m.e.X.End()
		if a := d.rest.leaf(); a != nil {
			m.start(a)
			pos = a.Pos()
		}
		l.gen("default: ", pos)
		m.then(d.rest)
		l.gen("; ", pos)
	}
}

// then writes the code of d in a case.
func (m *matcher) then(d *decision) {
	l := m.l
	if d.arms != nil {
		for rows := d.arms; len(rows) > 0; {
			a := rows[0].arm
			n := 1
			for n < len(rows) && rows[n].arm == a {
				n++
			}
			if d.leaf() == nil { // otherwise, options has written them
				m.start(a)
			}
			m.useTypes(a)
			m.armIf(rows[:n], n == len(rows) && !d.panics())
			l.gen("; ", a.End())
			m.comments(a.End(), m.after(a))
			rows = rows[n:]
		}
		if d.panics() {
			m.panic(d.arms[len(d.arms)-1].arm.End())
		}
		return
	}
	pos := d.options[0].tests[0].Pos()
	var v code
	l.gen("switch ", pos)
	enum := types.EnumOf(d.on.typ)
	data := enum != nil && enum.HasData()
	if data && slices.ContainsFunc(d.options, func(o *option) bool { return o.then.uses(o) }) {
		name := l.newName()
		l.gen(name+" := ", pos)
		v = gen(name, l.offset(pos))
	}
	l.add(m.at(d.on, pos))
	if data {
		l.gen(".(type)", pos)
	}
	l.gen(" { ", pos)
	m.options(d, v)
	if d.panics() {
		l.gen("default: ", pos)
		m.panic(pos)
		l.gen("; ", pos)
	}
	l.gen("}", pos)
}

// at returns the code for the value at p, to write it at pos. The debugger does
// not go back to the value for each pattern.
func (m *matcher) at(p *place, pos token.Pos) code {
	l := m.l
	if p.in != nil {
		return m.partCode(p, pos, func() code { return m.at(p.in, pos) })
	}
	if p.elem != nil {
		return m.again(p.elem, pos)
	}
	if p.of == nil && m.v == nil {
		return m.x // only once: see hold
	}
	if p.of == nil {
		return m.again(m.v, pos)
	}
	return append(p.of.name.repeat(), gen("."+p.field, l.offset(pos))...)
}

// again returns the code to read v, a variable or a name, once more at pos.
func (m *matcher) again(v code, pos token.Pos) code {
	l := m.l
	v = v.repeat()
	if l.mode == Editor {
		return v
	}
	for i, c := range v {
		if c.kind == again {
			c.kind, c.text = generated, string(l.Src[c.start:c.end])
		}
		c.start, c.end = l.offset(pos), l.offset(pos)
		v[i] = c
	}
	return v
}

// armIf writes an arm in if statements that test its rows. At the end of it, a
// break statement leaves the switch statement around, if there is something else
// after the arm.
func (m *matcher) armIf(rows []*row, last bool) {
	l := m.l
	a := rows[0].arm
	if m.shares(a) {
		m.sameIf(a, rows, last)
		return
	}
	if len(rows) == 1 {
		r := rows[0]
		// Without tests, the variables would be next to those of the next arms, but for those in
		// the header of an if statement.
		block := len(r.tests) == 0 && !last && a.Guard != nil && (l.hoists[a.Guard] || l.testsIs(a.Guard, false))
		if block {
			l.gen("{ ", a.Pos())
		}
		if a.Guard != nil && !l.hoists[a.Guard] && !l.testsIs(a.Guard, false) && m.inHeaders(r) {
			m.and = func() {
				l.gen(" && ", a.If)
				m.guard(a, true)
			}
			m.inside(r, func(code) { m.guardHolds(a, last) })
			m.and = nil
			return
		}
		m.inside(r, func(vars code) { m.guarded(a, vars, last) })
		if block {
			l.gen(" }", a.End())
		}
		return
	}

	if !slices.ContainsFunc(rows, func(r *row) bool {
		return slices.ContainsFunc(r.tests, test.needsIf)
	}) {
		l.gen("if ", a.Pos())
		for i, r := range rows {
			if i > 0 {
				l.gen(" || ", r.tests[0].Pos())
			}
			for j, t := range r.tests {
				if j > 0 {
					l.gen(" && ", t.Pos())
				}
				m.condition(t)
			}
		}
		l.gen(" { ", a.arrow)
		m.guarded(a, nil, last)
		l.gen(" }", a.End())
		return
	}
	found := l.newName()
	l.gen(found+" := "+l.builtin("false", a.Pos())+"; ", a.Pos())
	for _, r := range rows {
		end := r.tests[0].End()
		m.inside(r, func(code) { l.gen(found+" = "+l.builtin("true", end), end) })
		l.gen("; ", end)
	}
	l.gen("if "+found+" { ", a.arrow)
	m.guarded(a, nil, last)
	l.gen(" }", a.End())
}

// condition writes the condition that a value is the constant of t, or nil, or has
// its error.
func (m *matcher) condition(t test) { m.l.add(m.testCode(t, false, false)) }

// testCode returns the code for the condition that t is true, or false if not is set. If
// untyped is set, that condition cannot have the type bool.
func (m *matcher) testCode(t test, not, untyped bool) code {
	l := m.l
	at := l.offset(t.Pos())
	var v code
	if !t.isText() { // that reads it where it needs it
		v = m.at(t.at, t.Pos())
	}
	bang := func(is bool, c code) code {
		if is {
			return slices.Concat(gen("!", at), c)
		}
		return c
	}
	switch {
	case t.list:
		return m.lengthTest(t, v, not)
	case t.notNil:
		return m.pointerTest(t, v, not)
	case t.present:
		return m.presentTest(t, v, not, untyped)
	case t.isText():
		return m.textCondition(t, not, untyped)
	case isErrorPattern(t.known):
		c := m.errorTest(t.Expr, t.known, v, nil)
		if untyped {
			return append(c, gen(" == "+l.builtin(strconv.FormatBool(!not), t.End()), l.offset(t.End()))...)
		}
		return bang(not, c)
	case t.isVariant(): // without data
		c := l.capture(func() { m.typeCase(t.Expr, t.known) })
		return slices.Concat(v, gen(equals(not)+"(", at), c, gen("{})", l.offset(t.End())))
	}
	if types.Identical(t.at.typ, types.Typ[types.Bool]) && l.mode != Editor && !untyped {
		if tv := l.types.Info.Types[t.Expr]; tv.Value != nil && tv.Value.Kind() == constant.Bool { // not an error
			return bang(constant.BoolVal(tv.Value) == not, v)
		}
	}
	if not {
		return slices.Concat(v, gen(equals(not), at), m.operand(t.Expr, t.known))
	}
	return m.compare(v, t.Expr, t.known)
}

func equals(not bool) string {
	if not {
		return " != "
	}
	return " == "
}

// inside writes if statements for the tests of the row, and in them what then
// writes for the declaration of its variables. A pattern of a variant, one that
// errors.As looks for with a variable, also for a variant, and one that takes the values of a type need one
// each, for their variables, and that of a text can need several; and what is in a slice or in a pointer comes
// after the test of its length, or of whether it is nil. After "is", a pattern with nothing to ask is an error,
// but it has its if statement, for the code after that to be reachable in the editor.
func (m *matcher) inside(r *row, then func(vars code)) {
	l := m.l
	depth := 0
	if len(r.tests) == 0 && m.and != nil {
		pos := r.arm.Pos()
		l.gen("if ", pos)
		l.add(m.header)
		m.header = nil
		l.gen(l.builtin("true", pos), pos)
		m.and()
		l.gen(" { ", pos)
		depth++
	}
	for ; len(r.tests) > 0; depth++ {
		pos := r.tests[0].Pos()
		and := "if "
		first := func(is func(test) bool) int {
			return slices.IndexFunc(r.tests, func(t test) bool { return is(t) && r.ready(t.at) })
		}
		if i := first(test.isVariant); i >= 0 {
			t := r.tests[i]
			o := newOption(t)
			value := m.at(t.at, t.Pos())
			data := l.data(t.Expr, t.known)
			name := "_"
			if r = r.in(l, o, i, data); r.uses(o) {
				name = l.newName()
			}
			o.name = gen(name, l.offset(t.Pos()))
			ok := l.okName()
			l.gen("if "+name+", "+ok+" := ", t.Pos())
			l.add(value)
			l.gen(".(", t.Pos())
			m.typeCase(t.Expr, t.known)
			l.gen("); "+ok, t.Pos())
			and = " && "
		} else if i := first(func(t test) bool { return t.isNamedAs() || t.asksError() }); i >= 0 {
			r = m.asIf(r, i)
			and = " && "
		} else if i := first(func(t test) bool { return t.as }); i >= 0 {
			r = m.variantIf(r, i)
			and = " && "
		} else if i := first(test.isType); i >= 0 {
			r = m.typeIf(r, i)
			and = " && "
		} else if i := first(func(t test) bool { return t.isText() && t.needsIf() }); i >= 0 {
			r = m.textIf(r, i, depth > 0)
			and = " && "
		}
		next := *r
		next.tests = nil
		for _, t := range r.tests {
			if t.needsIf() {
				next.tests = append(next.tests, t)
				continue
			}
			l.gen(and, t.Pos())
			if and != " && " {
				l.add(m.header)
				m.header = nil
			}
			and = " && "
			m.condition(t)
			for t.isText() && len(t.text) > 1 { // what is left of it
				if t.text = t.text[1:]; t.needsIf() {
					next.tests = append(next.tests, t)
					break
				}
				l.gen(and, t.Pos())
				m.condition(t)
			}
		}
		if next.tests == nil && m.and != nil {
			m.and()
		}
		l.gen(" { ", pos)
		r = &next
	}
	then(m.declare(r.vars, r.arm.arrow))
	for range depth {
		l.gen(" }", r.arm.End())
	}
}

// declare returns the declaration of the variables of a pattern, or nil if there
// are none.
func (m *matcher) declare(vars []patternVar, arrow token.Pos) code {
	if m.sharing != nil {
		return m.assign(vars, arrow)
	}
	if len(vars) == 0 {
		return nil
	}
	l := m.l
	slices.SortFunc(vars, func(v, w patternVar) int { return cmp.Compare(v.id.Pos(), w.id.Pos()) })
	var names, values code
	for i, v := range vars {
		end := v.id.End()
		if i > 0 {
			names = append(names, gen(", ", l.offset(end))...)
			values = append(values, gen(", ", l.offset(end))...)
		}
		names = append(names, l.source(v.id.Pos(), end)...)
		values = append(values, m.valueOf(v, end)...)
	}
	return slices.Concat(names, gen(" := ", l.offset(arrow)), values)
}

// okName returns the name for a variable that says whether a value is a variant, or
// whether there is one.
func (l *lowerer) okName() string {
	if l.mode == Editor || l.names["ok"] || l.isGlobal("ok") {
		return l.newName()
	}
	return "ok"
}

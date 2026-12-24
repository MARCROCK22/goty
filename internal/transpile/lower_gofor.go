package transpile

import (
	"bytes"
	"cmp"
	"go/constant"
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Loops that run their body for all the elements at the same time:
//
//	users := go(8) for _, id := range ids { api.User(ctx, id) }?
//
//	var (
//		users  = make([]*User, len(ids))
//		errs   = make([]error, len(ids))
//		limit  = make(chan struct{}, 8)
//		failed atomic.Bool
//		wg     sync.WaitGroup
//	)
//	for i, id := range ids {
//		limit <- struct{}{}
//		if failed.Load() {
//			break
//		}
//		wg.Go(func() {
//			defer func() { <-limit }()
//			users[i], errs[i] = api.User(ctx, id)
//			if errs[i] != nil {
//				failed.Store(true)
//			}
//		})
//	}
//	wg.Wait()
//	if err := cmp.Or(errs...); err != nil {
//		return nil, err
//	}
//
// The first error in the order of the list is always the same one: the elements start in that
// order, so all of those before one that fails have started.
//
// A body with return statements or a "?" that has a value or an error is the body of a function
// literal, whose results are those of the element. In the source, a return statement has only
// what it gives: see eachReturn.
//
// Without a limit, all the elements of a list start, so nothing looks at whether one has failed.
// What has no length, such as a channel, has its results in slices that grow, with a lock.
//
// The translation for the editor, and the one that says what a program has to do in the tests,
// run the elements one after the other.

// A goFor is what the code for such a loop needs to know of it.
type goFor struct {
	*types.GoFor
	loop *ast.GoForExpr
	sig  *types.Signature // of its body
	x    ast.Expr         // the body, if it is only an expression, or a return statement that has one
	name string           // of the variable for the values; empty if nothing uses them
	id   *ast.Ident       // the one in the source that declares that variable, or nil
	from token.Pos        // where the body begins, after its brace
	// The variable for the errors of the elements, or for the first one if they run one after
	// the other. It is empty if there are none.
	errs string
}

// newGoFor returns what there is to know of e.
func (l *lowerer) newGoFor(e *ast.GoForExpr) *goFor {
	info := l.needTypes()
	g := &goFor{GoFor: info.GoFors[e], loop: e, from: e.Lbrace}
	if !l.lacks(e.Lbrace, '{') {
		g.from++
	}
	g.sig, _ = info.TypeOf(e.Body).(*types.Signature)
	if g.GoFor == nil || g.sig == nil {
		l.fail(e)
		g.GoFor, g.sig = &types.GoFor{}, types.NewSignatureType(nil, nil, nil, nil, nil, false)
	}
	if g.x = e.Body.X; g.x == nil && len(e.Body.Body.List) == 1 && l.mode != Editor {
		if s, ok := e.Body.Body.List[0].(*ast.ReturnStmt); ok && len(s.Results) == 1 && !l.types.Info.Types[s.Results[0]].IsNil() {
			g.x = s.Results[0]
		}
	}
	return g
}

// goForExpr writes statements that run the elements of e, and returns the code for its results.
// try is the "?" after it, or nil.
func (l *lowerer) goForExpr(e *ast.GoForExpr, try *ast.TryExpr) code {
	g := l.newGoFor(e)
	whole := ast.Expr(e)
	if try != nil {
		whole = try
	}
	if g.Elem == nil && (try != nil || !g.Fails) {
		l.fail(e) // it has no value
		l.goForStmt(e, try)
		l.gen("; ", whole.End())
		return gen(l.builtin("nil", whole.End()), l.offset(whole.End()))
	}
	if g.Elem != nil {
		g.name = l.newName()
	}
	l.runAll(g)
	l.gen("; ", e.End())
	if try != nil {
		l.checkAll(g, try)
		l.gen("; ", try.End())
		return l.ref(g.name, try)
	}
	var values []string
	if g.Elem != nil {
		values = append(values, g.name)
	}
	if g.Fails && (l.several[e] || g.Elem == nil) {
		values = append(values, l.firstError(g))
	}
	return l.ref(strings.Join(values, ", "), e)
}

// goForStmt writes the code for e, whose results nothing uses. try is the "?" after it, or nil.
func (l *lowerer) goForStmt(e *ast.GoForExpr, try *ast.TryExpr) {
	g := l.newGoFor(e)
	l.runAll(g)
	if try != nil {
		l.gen("; ", e.End())
		l.checkAll(g, try)
	}
}

// assignGoFor writes the code for s, which declares variables for the results of e, if the
// values can be in the one of the source from the beginning. It reports whether they can. try
// is the "?" after e, or nil.
func (l *lowerer) assignGoFor(s *ast.AssignStmt, e *ast.GoForExpr, try *ast.TryExpr) bool {
	g := l.newGoFor(e)
	hasErr := try == nil && g.Fails
	if l.mode == Editor || g.Elem == nil || len(s.Lhs) != ifElse(hasErr, 2, 1) {
		return false
	}
	id, ok := s.Lhs[0].(*ast.Ident)
	if !ok {
		return false
	}
	var failure *ast.Ident // the variable for the error
	if hasErr {
		if failure, ok = s.Lhs[1].(*ast.Ident); !ok {
			return false
		}
	}
	if id.Name == "_" {
		if !hasErr {
			return false
		}
	} else {
		text, _ := l.typeText(g.Elem, id.Pos(), "", "")
		if s.Tok != token.DEFINE || l.types.Info.Defs[id] == nil ||
			mentions(e, id.Name) || l.defaultsNeed(e, id.Name) || hasWord(text, id.Name) || types.Universe.Lookup(id.Name) != nil ||
			try != nil && (try.Context != nil && mentions(try.Context, id.Name) || l.mentionsResults(id.Name)) {
			return false // it would have another meaning there
		}
		g.name, g.id = id.Name, id
		defer func(saved []string) { l.hiding = saved }(l.hiding)
		l.hiding = append(l.hiding[:len(l.hiding):len(l.hiding)], id.Name)
	}
	if l.mode == Plain {
		l.looseComments(s.Lhs[0].Pos(), e.Go)
	}
	l.runAll(g)
	switch {
	case try != nil:
		l.gen("; ", e.End())
		l.checkAll(g, try)
	case failure != nil && failure.Name != "_":
		l.gen("; ", e.End())
		c := l.firstError(g)
		l.copy(failure.Pos(), failure.End())
		l.gen(ifElse(l.types.Info.Defs[failure] != nil, " := ", " = ")+c, e.End())
	}
	return true
}

// checkAll writes an if statement that returns the first error of the elements of g, if there is
// one. try is the "?" after it.
func (l *lowerer) checkAll(g *goFor, try *ast.TryExpr) {
	at := try.Question
	switch {
	case g.errs == "":
		l.fail(try) // they have none
	case l.isSequential():
		l.checkError(try, g.errs)
	case l.isSince("go1.22"):
		err := l.errorNameInIf(nil)
		l.gen("if "+err+" := "+l.stdPackage("cmp", at)+".Or("+g.errs+"...); "+err+" != "+l.builtin("nil", at)+" { ", at)
		l.returnError(try, err)
		l.gen(" }", try.End())
	default:
		err := l.errorNameInIf(nil)
		l.gen("for _, "+err+" := range "+g.errs+" { ", at)
		l.checkError(try, err)
		l.gen(" }", try.End())
	}
}

// firstError returns the code for the first error of the elements of g. It can write statements
// that look for it.
func (l *lowerer) firstError(g *goFor) string {
	at := g.loop.End()
	switch {
	case l.isSequential():
		return g.errs
	case l.isSince("go1.22"):
		return l.stdPackage("cmp", at) + ".Or(" + g.errs + "...)"
	}
	err := l.newName()
	l.gen("var "+err+" "+l.builtin("error", at)+"; for _, "+err+" = range "+g.errs+" { if "+err+" != "+l.builtin("nil", at)+" { break } }; ", at)
	return err
}

// isSequential reports whether the elements run one after the other in the translation.
func (l *lowerer) isSequential() bool { return l.mode == Editor || l.mode == reference }

// runAll writes the statements that run the body of g for all the elements, and wait for them.
// It gives a name to the variable for their errors, and declares it and the one for the values.
func (l *lowerer) runAll(g *goFor) {
	if l.isSequential() {
		l.oneAfterOther(g)
	} else {
		l.allAtOnce(g)
	}
}

// A listKind is what the elements of a loop come from.
type listKind int

const (
	growing listKind = iota // it is not known how many there are
	indexed                 // each one has an index: a slice or an array
	number                  // they are the numbers up to one
	keyed                   // a map
)

// listKind returns the one of e, what a loop ranges over.
func (l *lowerer) listKind(e ast.Expr) listKind {
	t := l.types.Info.TypeOf(e)
	if t == nil {
		return growing
	}
	switch u := types.CommonUnder(t).(type) {
	case *types.Slice, *types.Array, *types.Pointer:
		return indexed
	case *types.Map:
		return keyed
	case *types.Basic:
		if u.Info()&types.IsInteger != 0 {
			return number
		}
	}
	return growing
}

// isText reports whether e is a string, whose elements are all there from the beginning.
func (l *lowerer) isText(e ast.Expr) bool {
	u, ok := types.CommonUnder(l.types.Info.TypeOf(e)).(*types.Basic)
	return ok && u.Info()&types.IsString != 0
}

// headerOf returns the code for the values that Go evaluates once, before the loop e: the limit,
// or nil if there is none, and what it ranges over. repeats tells whether that one has to be a
// name or something as short, for more than one place.
func (l *lowerer) headerOf(e *ast.GoForExpr, repeats bool) (limit, x code) {
	repeats = repeats && !isShort(ast.Unparen(e.X)) && !l.isLength(e.X)
	switch {
	case e.Limit == nil:
		x = l.expr(e.X)
	case (repeats || l.hoists[e.X]) && l.mode != reference && l.canChange(e.X) && !l.isSettled(e.Limit):
		// The code for the limit is after the statements for e.X, which can change what it reads.
		if limit = l.expr(e.Limit); isShort(ast.Unparen(e.Limit)) || !isName(limit) {
			limit = l.define(e.Limit, limit)
		}
		x = l.expr(e.X)
	default:
		values := l.valuesAfter([]ast.Expr{e.Limit, e.X}, ifElse(repeats, 1, 0))
		limit, x = values[0], values[1]
	}
	if repeats && !isName(x) {
		x = l.define(e.X, x)
	}
	return limit, x
}

// allAtOnce is runAll for goroutines.
func (l *lowerer) allAtOnce(g *goFor) {
	e, at := g.loop, g.loop.For
	info := l.types.Info
	if l.mode == Plain {
		from := e.Go + token.Pos(len("go"))
		if e.Limit != nil {
			l.looseComments(from, e.Limit.Pos())
			from = e.Limit.End()
		}
		l.looseComments(from, e.For)
	}
	if g.Fails {
		g.errs = l.numbered("errs")
	}
	kind := l.listKind(e.X)
	gathers := g.name != "" || g.errs != ""
	limit, x := l.headerOf(e, gathers && kind != growing)
	limitFirst := limit != nil && l.canChange(e.Limit) && !isName(limit)
	if limit != nil && info.Types[e.Limit].Value == nil { // it can be less than 1
		off, end := l.offset(e.Limit.Pos()), l.offset(e.Limit.End())
		if l.isSince("go1.21") && l.lookup("max", at) == types.Universe.Lookup("max") { // a likely name for the limit
			limit = slices.Concat(gen("max(", off), limit, gen(", 1)", end))
		} else {
			limit = l.define(e.Limit, limit)
			name := l.text(limit)
			l.gen("if "+name+" < 1 { "+name+" = 1 }; ", e.Limit.End())
		}
	}

	// The variables. A limit that can change the length of the list goes before those that have it.
	var specs []code
	declare := func(name code, rest ...code) {
		specs = append(specs, append(name, slices.Concat(rest...)...))
	}
	text := func(s string) code { return gen(s, l.offset(at)) }
	slice := func(typ string) []code {
		if kind == growing {
			return []code{text(" = []" + typ + "{}")}
		}
		return []code{text(" = " + l.builtin("make", at) + "([]" + typ + ", "), l.lengthOf(e.X, kind, x.repeat()), text(")")}
	}
	slots, failed, lock, next := "", "", "", ""
	limited := func() {
		slots = l.numbered("limit")
		declare(text(slots), text(" = "+l.builtin("make", at)+"(chan struct{}, "), limit, text(")"))
	}
	if limitFirst {
		limited()
	}
	if g.name != "" {
		name := text(g.name)
		if g.id != nil {
			name = l.source(g.id.Pos(), g.id.End())
		}
		declare(name, slice(l.elemType(g, e.Pos()))...)
	}
	if g.errs != "" {
		if typ := l.builtin("error", at); kind == growing {
			declare(text(g.errs), text(" []"+typ))
		} else {
			declare(text(g.errs), slice(typ)...)
		}
	}
	if limit != nil && !limitFirst {
		limited()
	}
	hasBool := l.isSince("go1.19")
	if g.errs != "" && (limit != nil || kind == growing && !l.isText(e.X)) {
		failed = l.numbered("failed")
		declare(text(failed), text(ifElse(hasBool, " "+l.stdPackage("sync/atomic", at)+".Bool", " int32")))
	}
	if gathers && kind == growing {
		lock = l.numbered("mu")
		declare(text(lock), text(" "+l.stdPackage("sync", at)+".Mutex"))
	}
	if gathers && kind == keyed {
		next = l.numbered("next")
		declare(text(next), text(" "+l.builtin("int", at)))
	}
	group := l.numbered("wg")
	declare(text(group), text(" "+l.stdPackage("sync", at)+".WaitGroup"))
	l.declareAll(specs, at)

	// The loop.
	key, value := blankName(e.Key), blankName(e.Value)
	index := ""
	if gathers {
		switch {
		case (kind == indexed || kind == number) && key != "_":
			if index = key; l.changing()[info.Defs[e.Key.(*ast.Ident)]] {
				index = l.newName() // the body can give it another value
			}
		default:
			index = l.indexName(g)
		}
	}
	if gathers && key == "_" && (kind == indexed || kind == number) {
		if l.mode == Plain {
			l.looseComments(e.For+token.Pos(len("for")), e.X.Pos())
		}
		l.copy(e.For, e.For+token.Pos(len("for")))
		l.gen(" "+index, e.For)
		if value != "_" {
			l.gen(", ", e.Value.Pos())
			l.copy(e.Value.Pos(), e.Value.End())
		}
		l.gen(" := range ", e.X.Pos())
	} else {
		l.copy(e.For, e.X.Pos())
	}
	l.add(x)
	l.copy(e.X.End(), g.from)
	at = g.from
	l.gen(" ", at)
	if l.mode == Plain { // a comment in the line of the brace is of the loop
		text := l.Src[l.offset(at):]
		line, _, isLine := bytes.Cut(text, []byte("\n"))
		if comment := bytes.TrimLeft(line, " \t"); isLine && bytes.HasPrefix(comment, []byte("//")) {
			g.from += token.Pos(len(line))
			l.copy(g.from-token.Pos(len(comment)), g.from)
			l.gen("\n", g.from)
		}
	}
	if slots != "" {
		l.gen(slots+" <- struct{}{}; ", at)
	}
	switch {
	case failed != "" && hasBool:
		l.gen("if "+failed+".Load() { break }; ", at)
	case failed != "":
		l.gen("if "+l.stdPackage("sync/atomic", at)+".LoadInt32(&"+failed+") != 0 { break }; ", at)
	}
	switch {
	case next != "":
		l.gen(index+" := "+next+"; "+next+"++; ", at)
	case lock != "":
		var names, values []string
		if g.name != "" {
			names = append(names, g.name)
			values = append(values, l.builtin("append", at)+"("+g.name+", "+l.zero(g.Elem, at)+")")
		}
		if g.errs != "" {
			names = append(names, g.errs)
			values = append(values, l.builtin("append", at)+"("+g.errs+", "+l.builtin("nil", at)+")")
		}
		l.gen(lock+".Lock(); "+index+" := "+l.builtin("len", at)+"("+names[0]+"); ", at)
		l.gen(strings.Join(names, ", ")+" = "+strings.Join(values, ", ")+"; "+lock+".Unlock(); ", at)
	case index != "" && index != key && key != "_":
		l.gen(index+" := "+key+"; ", at)
	}
	if !l.isSince("go1.22") { // all the iterations have the same variables
		var names []string
		for _, name := range []string{ifElse(key == "_" && next == "" && lock == "", cmp.Or(index, "_"), key), value} {
			if name != "_" {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			list := strings.Join(names, ", ")
			l.gen(list+" := "+list+"; ", at)
		}
	}
	open := " "
	if l.mode == Plain && (slots != "" || lock != "" || !l.hasGroups()) { // there are several statements
		open = "\n"
	}
	if l.hasGroups() {
		l.gen(group+".Go(func() {"+open, at)
	} else {
		l.gen(group+".Add(1); go func() {"+open+"defer "+group+".Done(); ", at)
	}
	if slots != "" {
		l.gen("defer func() { <-"+slots+" }(); ", at)
	}
	to := elementPlace{lock: lock}
	if g.name != "" {
		to.value = g.name + "[" + index + "]"
	}
	if g.errs != "" {
		to.err = g.errs + "[" + index + "]"
	}
	err := l.element(g, to)
	at = e.End()
	switch {
	case failed != "" && hasBool:
		l.gen("; if "+err+" != "+l.builtin("nil", at)+" { "+failed+".Store("+l.builtin("true", at)+") }", at)
	case failed != "":
		l.gen("; if "+err+" != "+l.builtin("nil", at)+" { "+l.stdPackage("sync/atomic", at)+".StoreInt32(&"+failed+", 1) }", at)
	}
	l.gen(ifElse(l.hasGroups(), " }) }; ", " }() }; ")+group+".Wait()", at)
}

// elemType returns the code for the type of the values of g at pos.
func (l *lowerer) elemType(g *goFor, pos token.Pos) string {
	if g.Elem == nil {
		l.failed()
		return "any"
	}
	text, err := l.typeText(g.Elem, pos, "cannot name the type of the values of this go for", "give them one that you can name")
	if err != nil {
		l.problem(err)
	}
	if text == "" {
		l.failed()
		return "any"
	}
	return text
}

// lengthOf returns the code for how many elements there are in e, whose code is c.
func (l *lowerer) lengthOf(e ast.Expr, kind listKind, c code) code {
	from, to := l.offset(e.Pos()), l.offset(e.End())
	if kind != number {
		return slices.Concat(gen(l.builtin("len", e.Pos())+"(", from), c, gen(")", to))
	}
	tv := l.types.Info.Types[e]
	if tv.Value != nil {
		if constant.Sign(tv.Value) < 0 {
			return gen("0", from)
		}
		return c
	}
	if u, ok := types.CommonUnder(tv.Type).(*types.Basic); ok && u.Info()&types.IsUnsigned != 0 || l.isLength(e) {
		return c
	}
	return slices.Concat(gen(l.builtin("max", e.Pos())+"(", from), c, gen(", 0)", to))
}

// isLength reports whether e is the length of something that has a name.
func (l *lowerer) isLength(e ast.Expr) bool {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 || !l.types.Info.Types[ast.Unparen(call.Fun)].IsBuiltin() {
		return false
	}
	id, ok := ast.Unparen(call.Fun).(*ast.Ident)
	return ok && (id.Name == "len" || id.Name == "cap") && isShort(ast.Unparen(call.Args[0]))
}

// blankName returns the name of e, a variable of a loop. If there is none, it is that of the
// blank one.
func blankName(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return "_"
}

// indexName returns the name for the index of the element, in the loop of g: i, if nothing there
// needs that name for something else.
func (l *lowerer) indexName(g *goFor) string {
	const name = "i"
	e := g.loop
	if mentions(e.Body, name) || l.defaultsNeed(e.Body, name) || l.isGlobal(name) ||
		slices.Contains([]string{g.name, blankName(e.Key), blankName(e.Value)}, name) || l.lookup(name, token.NoPos) != nil {
		return l.newName()
	}
	return name
}

// numbered returns a new name for a variable that the translation adds: the given one, or that
// one with a number.
func (l *lowerer) numbered(name string) string {
	if l.numbers == nil {
		l.numbers = make(map[string]int)
	}
	for {
		l.numbers[name]++
		next := name
		if n := l.numbers[name]; n > 1 {
			next += strconv.Itoa(n)
		}
		if !l.names[next] && !l.isGlobal(next) {
			return next
		}
	}
}

// declareAll writes the declaration of the variables of specs, each with its type or its value.
func (l *lowerer) declareAll(specs []code, at token.Pos) {
	l.gen("var ", at)
	if len(specs) > 1 {
		l.gen("(", at)
	}
	for i, c := range specs {
		if i > 0 {
			l.gen("; ", at)
		}
		l.add(c)
	}
	if len(specs) > 1 {
		l.gen(")", at)
	}
	l.gen("; ", at)
}

// An elementPlace is where the results of an element go.
type elementPlace struct {
	value, err string // empty if nothing uses them
	lock       string // the variable to lock before; or empty
}

// element writes the statements that run the body of g for an element, and returns the code for
// its error.
func (l *lowerer) element(g *goFor, to elementPlace) (err string) {
	e, x := g.loop, g.x
	if g.sig.Results().Len() == 0 {
		fn := &function{sig: g.sig, each: g.GoFor}
		l.inFunction(fn, e.Body.Body, func() { l.elementBody(g) })
		return ""
	}
	// What the body gives, and where each of its results goes.
	places := func(list []types.Type) []string {
		names := make([]string, len(list))
		for i := range names {
			names[i] = "_"
		}
		last := len(names) - 1
		if g.Fails {
			names[last] = cmp.Or(to.err, "_")
			last--
		}
		if last >= 0 && g.Elem != nil {
			names[last] = cmp.Or(to.value, "_")
		}
		return names
	}
	var c code
	var names []string
	if x == nil || e.Body.X != nil && l.isElementStmt(g, x) || l.hasTry(x) {
		c = l.elementFunc(g)
		names = places(l.typesIn(g.sig.Results()))
	} else {
		done := false
		l.inFunction(&function{sig: types.NewSignatureType(nil, nil, nil, nil, nil, false)}, nil, func() {
			if s := e.Body.Body; s != nil {
				l.markAt(g.from)
				l.comments(g.from, s.List[0].Pos())
				l.markAt(s.List[0].Pos())
				l.comments(s.List[0].Pos()+token.Pos(len("return")), x.Pos())
			} else {
				l.comments(g.from, x.Pos())
				l.markAt(x.Pos())
			}
			if names = places(l.valuesOfExpr(x)); len(names) == 1 && to.lock == "" {
				typ := g.Elem
				if typ == nil {
					typ = types.Universe.Lookup("error").Type()
				}
				l.store(x, sink{typ: typ, zeroed: true, use: func(v ast.Expr, c code) {
					l.gen(names[0]+" = ", v.Pos())
					l.add(c)
				}})
				done = true
			} else {
				c = l.expr(x)
			}
		})
		if done {
			l.between(x.End(), e.Rbrace)
			return to.err
		}
		defer func() { l.between(x.End(), e.Rbrace) }()
	}
	if to.lock == "" {
		if strings.Trim(strings.Join(names, ""), "_") != "" {
			l.gen(strings.Join(names, ", ")+" = ", e.Lbrace+1)
		}
		l.add(c)
		return to.err
	}

	// The lock is only for the assignment.
	var into, from []string
	for i, name := range names {
		if name == "_" {
			continue
		}
		into = append(into, name)
		if name == to.err {
			err = l.errorName()
			names[i] = err
		} else {
			names[i] = l.newName()
		}
		from = append(from, names[i])
	}
	switch {
	case len(from) == 0:
		l.add(c)
		return ""
	case len(names) == 1 && isName(c):
		from[0] = l.text(c)
		if err != "" {
			err = from[0]
		}
	default:
		l.gen(strings.Join(names, ", ")+" := ", e.Lbrace+1)
		l.add(c)
		l.gen("; ", e.End())
	}
	l.gen(to.lock+".Lock(); "+strings.Join(into, ", ")+" = "+strings.Join(from, ", ")+"; "+to.lock+".Unlock()", e.End())
	return err
}

// isElementStmt reports whether x, the body of g, is a statement there: it has no value, or one
// that nothing uses.
func (l *lowerer) isElementStmt(g *goFor, x ast.Expr) bool {
	if e, ok := x.(*ast.MatchExpr); ok && l.isMatchStmt(e) || g.sig.Results().Len() == 0 {
		return true
	}
	list := l.valuesOfExpr(x)
	return len(list) == 0 || len(list) > 1 && !endsInError(list)
}

// valuesOfExpr returns the types of the values of e, which can be a call with several.
func (l *lowerer) valuesOfExpr(e ast.Expr) []types.Type {
	tv := l.types.Info.Types[ast.Unparen(e)]
	if tv.Type == nil || tv.IsVoid() {
		return nil
	}
	if t, ok := tv.Type.(*types.Tuple); ok {
		return l.typesIn(t)
	}
	return []types.Type{tv.Type}
}

// typesIn returns the types of the variables of t.
func (l *lowerer) typesIn(t *types.Tuple) []types.Type {
	var list []types.Type
	for v := range t.Variables() {
		list = append(list, v.Type())
	}
	return list
}

// elementFunc returns the code for a call of a function literal with the body of g, whose
// results are those of the element.
func (l *lowerer) elementFunc(g *goFor) code {
	e, body := g.loop, g.loop.Body
	fn := &function{sig: g.sig, results: g.sig.Results().Len(), each: g.GoFor}
	l.nameError(fn, body.Body)
	var texts []string
	if g.Elem != nil {
		texts = append(texts, l.elemType(g, e.Lbrace+1))
	}
	if g.Fails {
		texts = append(texts, l.builtin("error", e.Lbrace+1))
	}
	results := ""
	switch texts = fn.withName(texts); {
	case len(texts) == 1 && fn.failure == "":
		results = texts[0] + " "
	case len(texts) > 0:
		results = "(" + strings.Join(texts, ", ") + ") "
	}
	return l.capture(func() {
		at := e.Lbrace + 1
		end := " }()"
		if l.mode == reference && len(texts) > 0 {
			l.gen("catch"+strconv.Itoa(len(texts))+"(", at) // see body
			end = " })"
		}
		l.gen("func() "+results+"{", at)
		l.inFunction(fn, body.Body, func() { l.elementBody(g) })
		l.gen(end, e.End())
	})
}

// elementBody writes the statements of the body of g, in the function for an element.
func (l *lowerer) elementBody(g *goFor) {
	e, body := g.loop, g.loop.Body
	end := e.Rbrace
	if !end.IsValid() {
		end = e.End()
	}
	from := g.from
	c := l.capture(func() {
		l.gen(" ", from)
		if b := body.Body; b != nil {
			l.markAt(from)
			l.testsAtStart(b)
			l.stmts(b.List, from, end)
			return
		}
		l.comments(from, body.X.Pos())
		l.elementValue(g, body.X)
		l.between(body.X.End(), end)
	})
	l.add(c)
	if g.Elem == nil && g.Fails && !endsBlock(l.text(c)) {
		l.gen("; return "+l.builtin("nil", end), end)
	}
}

// elementValue writes the statement for x, the whole body of g, in the function for an element.
func (l *lowerer) elementValue(g *goFor, x ast.Expr) {
	if l.isElementStmt(g, x) {
		s := &ast.ExprStmt{X: x}
		if l.changes[s], l.hoists[s] = l.changes[x], l.hoists[x]; !l.changes[s] { // otherwise, stmt writes the mark
			l.markAt(x.Pos())
		}
		l.stmt(s)
		return
	}
	l.markAt(x.Pos())
	list := l.valuesOfExpr(x)
	if len(list) == 1 {
		l.giveElement(x, g.Elem == nil)
		return
	}
	c := l.expr(x)
	if n := len(list); n != g.sig.Results().Len() { // nothing uses its values
		err := l.errorName()
		l.gen(strings.Repeat("_, ", n-1)+err+" := ", x.Pos())
		l.add(c)
		l.gen("; return "+err, x.End())
		return
	}
	l.gen("return ", x.Pos())
	l.add(c)
}

// giveElement writes the statements that return v, an expression with one value, for an element.
// isErr tells whether it is its error, and not its value.
func (l *lowerer) giveElement(v ast.Expr, isErr bool) {
	list := l.returnTypes()
	head, end := l.returnHead(), ""
	if l.mode == reference && l.fn.region != nil {
		head, end = l.referenceLeave(list, nil, v.Pos()), ")"
	}
	var typ types.Type
	if n := len(list); n > 0 {
		typ = list[0]
		if isErr {
			typ = list[n-1]
		}
		switch {
		case n == 1:
		case isErr:
			head += l.zero(list[0], v.Pos()) + ", "
		default:
			end = ", " + l.builtin("nil", v.End()) + end
		}
	}
	l.store(v, sink{returns: true, typ: typ, use: func(v ast.Expr, c code) {
		l.gen(head, v.Pos())
		if head == "return " {
			c = l.returned(v, c)
		}
		l.add(c)
		l.gen(end, v.End())
	}})
}

// eachReturn writes the code for s, a return statement in the body of a loop for all the elements
// at the same time, if it does not have a value for each result of the function that the body is.
// It reports whether that is so.
func (l *lowerer) eachReturn(s *ast.ReturnStmt) bool {
	n := len(l.returnTypes())
	if len(s.Results) == 0 {
		l.endElement(s)
		return true
	}
	if len(s.Results) != 1 || n < 2 {
		return false
	}
	v := s.Results[0]
	if len(l.valuesOfExpr(v)) > 1 {
		return false
	}
	l.comments(s.Return+token.Pos(len("return")), v.Pos())
	l.giveElement(v, l.fn.each.Errors[s])
	return true
}

// endElement writes a return statement without a value nor an error in the place of n, one of
// those of the source or a continue statement.
func (l *lowerer) endElement(n ast.Node) {
	list := l.returnTypes()
	values := make([]string, len(list))
	for i, t := range list {
		values[i] = cmp.Or(l.zero(t, n.Pos()), "nil")
	}
	text := l.returnText(values...)
	if l.mode == reference && l.fn.region != nil {
		text = l.referenceLeave(list, gen(strings.Join(values, ", "), l.offset(n.Pos())), n.Pos())
	}
	l.add(code{{kind: generated, start: l.offset(n.Pos()), end: l.offset(n.End()), text: text}})
}

// inElement reports whether the last node of stack is in the body of a loop for all the elements at
// the same time, and not in another function in it.
func inElement(stack []ast.Node) bool {
	for _, n := range slices.Backward(stack) {
		switch n := n.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return false
		case *ast.LambdaExpr:
			return n.IsBody()
		}
	}
	return false
}

// endsElement reports whether the last node of stack, a continue statement, is for a loop for all
// the elements at the same time.
func endsElement(stack []ast.Node) bool {
	if s := stack[len(stack)-1].(*ast.BranchStmt); s.Tok != token.CONTINUE || s.Label != nil {
		return false
	}
	for _, n := range slices.Backward(stack) {
		switch n := n.(type) {
		case *ast.ForStmt, *ast.RangeStmt, *ast.FuncDecl, *ast.FuncLit:
			return false
		case *ast.LambdaExpr:
			return n.IsBody()
		}
	}
	return false
}

// oneAfterOther is runAll for a translation without goroutines.
func (l *lowerer) oneAfterOther(g *goFor) {
	e, at := g.loop, g.loop.For
	limit, x := l.headerOf(e, false)
	kind := l.listKind(e.X)
	switch {
	case limit == nil:
	case l.mode == Editor: // so that gopls knows that it is an integer
		l.gen("_ = make([]bool, ", e.Limit.Pos())
		l.add(limit)
		l.gen("); ", e.Limit.End())
	default:
		l.gen("_ = ", e.Limit.Pos())
		l.add(limit)
		l.gen("; ", e.Limit.End())
	}
	if g.name != "" {
		l.gen(g.name+" := []"+l.elemType(g, e.Pos())+"{}; ", at)
	}
	if g.Fails {
		g.errs = l.newName()
		l.gen("var "+g.errs+" "+l.builtin("error", at)+"; ", at)
	}
	switch from := e.X.End(); {
	case !e.Range.IsValid(): // somebody is writing it
		l.copy(e.For, e.For+token.Pos(len("for")))
		l.gen(" ", from)
		if e.Tok == token.DEFINE {
			l.copy(e.Key.Pos(), e.TokPos)
			l.gen(":= ", from)
		}
		l.gen("range nil { ", from)
	case l.lacks(e.Lbrace, '{'):
		l.copy(e.For, e.X.Pos())
		l.add(x)
		l.gen(" { ", from)
	default:
		l.copy(e.For, e.X.Pos())
		l.add(x)
		l.copy(from, e.Lbrace)
		l.gen("{ ", e.Lbrace)
	}
	if l.mode == reference && g.Fails && (limit != nil || kind == growing && !l.isText(e.X)) { // no other one starts
		rest := "break"
		if kind != growing && g.name != "" {
			rest = g.name + " = append(" + g.name + ", " + l.zero(g.Elem, at) + "); continue"
		}
		l.gen("if "+g.errs+" != nil { "+rest+" }; ", at)
	}
	value, err := "_", ""
	var names []string
	if g.Elem != nil {
		if g.name != "" {
			value = l.newName()
		}
		names = append(names, value)
	}
	if g.Fails {
		err = l.newName()
		names = append(names, err)
	}
	c := l.elementFunc(g)
	if strings.Trim(strings.Join(names, ""), "_") != "" {
		l.gen(strings.Join(names, ", ")+" := ", e.Lbrace)
	}
	l.add(c)
	switch {
	case value == "_":
	case l.mode == Editor: // without another function that the file can hide
		l.gen("; "+g.name+"[0] = "+value, e.End())
	default:
		l.gen("; "+g.name+" = append("+g.name+", "+value+")", e.End())
	}
	if err != "" {
		l.gen("; if "+g.errs+" == nil { "+g.errs+" = "+err+" }", e.End())
	}
	l.gen(" }", e.End())
}

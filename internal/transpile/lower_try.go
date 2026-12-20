package transpile

import (
	"go/token"
	"slices"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Calls with a "?". The function returns the error of the call, if there is
// one:
//
//	x := f()? "reading"
//
//	x, err := f(); if err != nil { return 0, fmt.Errorf("reading: %w", err) }
//
// How many results f has, and the zero values of those of the function around,
// take types.

// tryResults returns the types of the results of the call of e without the last
// one, the error. If it has none, which the type checker has reported, ok is
// false.
func (l *lowerer) tryResults(e *ast.TryExpr) (results []types.Type, ok bool) {
	switch t := l.needTypes().TypeOf(e.X).(type) {
	case nil:
	case *types.Tuple:
		for v := range t.Variables() {
			results = append(results, v.Type())
		}
	default:
		results = append(results, t)
	}
	n := len(results) - 1
	if n < 0 || !isError(results[n]) {
		l.fail(e)
		return nil, false
	}
	return results[:n], true
}

func isError(t types.Type) bool {
	return types.Identical(t, types.Universe.Lookup("error").Type())
}

// tryExpr writes statements that do the call of e and return its error, if
// there is one, and returns the code for its other results: variables, with
// commas between them.
func (l *lowerer) tryExpr(e *ast.TryExpr) code {
	results, ok := l.tryResults(e)
	if ok && len(results) == 0 {
		l.fail(e) // it has no value
		ok = false
	}
	if !ok { // an Editor translation
		return l.notTry(e)
	}
	c := l.expr(e.X)
	names := make([]string, len(results))
	for i := range names {
		names[i] = l.newName()
	}
	if len(names) > 1 && !l.several[e] { // an Editor translation
		names = append(names[:1], slices.Repeat([]string{"_"}, len(names)-1)...)
	}
	vars := strings.Join(names, ", ")
	err := l.errorName()
	l.gen(vars+", "+err+" := ", e.Pos())
	l.add(c)
	l.gen("; ", e.X.End())
	l.checkError(e, err)
	l.gen("; ", e.End())
	if len(names) > 1 && !l.several[e] {
		vars = names[0]
	}
	return l.ref(vars, e)
}

// takesSeveral reports whether the last node of stack, an expression, is where
// Go takes a call with several results.
func takesSeveral(stack []ast.Node) bool {
	i := len(stack) - 2
	for ; i >= 0; i-- {
		if _, ok := stack[i].(*ast.ParenExpr); !ok {
			break
		}
	}
	switch n := stack[i].(type) {
	case *ast.AssignStmt:
		return len(n.Rhs) == 1 && n.Rhs[0] == stack[i+1]
	case *ast.CallExpr:
		return len(n.Args) == 1 && n.Args[0] == stack[i+1]
	case *ast.CoalesceExpr: // see fallible
		return n.X == stack[i+1]
	case *ast.ReturnStmt:
		return len(n.Results) == 1
	case *ast.LambdaExpr:
		return n.X == stack[i+1]
	case *ast.ValueSpec:
		return len(n.Values) == 1 && n.Values[0] == stack[i+1]
	case *ast.TryExpr:
		return n.X == stack[i+1]
	case *ast.ExprStmt:
		return true
	}
	return false
}

// tryStmt writes an if statement that does the call of e, whose results
// nothing uses, and returns the error, if there is one.
func (l *lowerer) tryStmt(e *ast.TryExpr) {
	results, ok := l.tryResults(e)
	if !ok {
		l.add(l.notTry(e))
		return
	}
	c := l.inHeader(e.X, l.expr(e.X))
	err := l.errorName()
	l.gen("if "+strings.Repeat("_, ", len(results))+err+" := ", e.Pos())
	l.add(c)
	l.gen("; "+err+" != "+l.builtin("nil", e.Question)+" { ", e.X.End())
	l.returnError(e, err)
	l.gen(" }", e.End())
}

// assignTry writes the code for s, which assigns the results of e, if the
// variables on its left side can have them without being written when there is
// an error. Those must be new.
func (l *lowerer) assignTry(s *ast.AssignStmt, e *ast.TryExpr) bool {
	results, ok := l.tryResults(e)
	if !ok || len(results) != len(s.Lhs) {
		return false
	}
	blank := true
	for _, v := range s.Lhs {
		id, ok := v.(*ast.Ident)
		switch {
		case !ok:
			return false
		case id.Name == "_":
		case s.Tok != token.DEFINE || l.types.Info.Defs[id] == nil:
			return false
		case e.Context != nil && mentions(e.Context, id.Name), l.mentionsResults(id.Name):
			return false // it would have another meaning there
		default:
			blank = false
		}
	}
	if blank {
		l.tryStmt(e)
		return true
	}
	end := s.Lhs[len(s.Lhs)-1].End()
	c := l.expr(e.X)
	err := l.errorName()
	l.copy(s.Pos(), end)
	l.gen(", "+err, end)
	l.copy(end, s.Rhs[0].Pos())
	l.add(c)
	l.gen("; ", e.X.End())
	defer func(saved []string) { l.hiding = saved }(l.hiding)
	for _, v := range s.Lhs {
		l.hiding = append(l.hiding[:len(l.hiding):len(l.hiding)], v.(*ast.Ident).Name)
	}
	l.checkError(e, err)
	return true
}

// notTry returns the code for e in an Editor translation, if it is not valid:
// the call alone.
func (l *lowerer) notTry(e *ast.TryExpr) code {
	if e.Context != nil {
		c := l.expr(e.Context)
		l.gen("_ = ", e.Context.Pos())
		l.add(c)
		l.gen("; ", e.Context.End())
	}
	return l.expr(e.X)
}

// errorName returns the name for a variable that holds an error. It is always
// the same one in a declaration, as in the code that people write, unless
// another one has to stay visible: see returnError.
func (l *lowerer) errorName() string {
	if l.mode == Editor {
		return l.newName()
	}
	if l.errName == "" && !l.errTaken {
		l.errName = "err"
	}
	for l.errName == "" {
		l.errs++
		if name := "err" + strconv.Itoa(l.errs); !l.names[name] && !l.isGlobal(name) {
			l.errName = name
		}
	}
	return l.errName
}

// checkError writes an if statement that returns the error in the variable
// err, that of the call of e, if there is one.
func (l *lowerer) checkError(e *ast.TryExpr, err string) {
	l.gen("if "+err+" != "+l.builtin("nil", e.Question)+" { ", e.Question)
	l.returnError(e, err)
	l.gen(" }", e.End())
}

// returnError writes the statement that returns the error in the variable err,
// that of the call of e.
func (l *lowerer) returnError(e *ast.TryExpr, err string) {
	l.markAt(e.Question + 1)
	head, end := "return ", ""
	if l.mode == reference {
		head, end = "panic(tryError{", "})"
	} else if zeros, ok := l.zeros(e); ok {
		head += zeros
	} else { // an Editor translation
		head, end = "panic(", ")"
	}
	if e.Context == nil {
		l.gen(head+err+end, e.Question)
		return
	}

	// The context can have calls with a "?" too.
	savedName, savedTaken := l.errName, l.errTaken
	l.errName, l.errTaken = "", true
	defer func() { l.errName, l.errTaken = savedName, savedTaken }()
	if l.mode == Editor {
		c := l.expr(e.Context)
		l.gen("var _ string = ", e.Context.Pos())
		l.add(c)
		l.gen("; "+head+err+end, e.Context.End())
		return
	}
	l.comments(e.Question+1, e.Context.Pos())
	pkg := l.importName("fmt", "fmt", e.Pos())
	l.store(e.Context, sink{returns: true, typ: types.Typ[types.String], use: func(v ast.Expr, c code) {
		if format, ok := errorFormat(v); ok {
			l.gen(head+pkg+".Errorf("+format+", "+err+")"+end, v.Pos())
			return
		}
		if _, ok := v.(*ast.StringExpr); ok { // one call for both
			format := &c[1]
			n := len(format.text) - 1
			format.text = format.text[:n] + ": %w" + format.text[n:]
			l.gen(head+pkg+".Errorf(", v.Pos())
			l.add(c[1 : len(c)-1])
			l.gen(", "+err+")"+end, v.End())
			return
		}
		l.gen(head+pkg+`.Errorf("%s: %w", `, v.Pos())
		l.add(c)
		l.gen(", "+err+")"+end, v.End())
	}})
}

// comments writes the comments between from and to, where there is nothing else.
func (l *lowerer) comments(from, to token.Pos) {
	if from >= to {
		return
	}
	text := string(l.Src[l.offset(from):l.offset(to)])
	if strings.TrimSpace(text) == "" {
		return
	}
	from += token.Pos(len(text) - len(strings.TrimLeft(text, " \t")))
	to -= token.Pos(len(text) - len(strings.TrimRight(text, " \t")))
	l.copy(from, to)
	l.gen(" ", to)
}

// looseComments writes the comments between from and to, and not what else there is, none
// of which is a string.
func (l *lowerer) looseComments(from, to token.Pos) {
	for _, c := range l.allComments(from, to) {
		l.copy(c.from, c.to)
		end := " "
		if c.line {
			end = "\n"
		}
		l.gen(end, c.to)
	}
}

// errorFormat returns the format, as source code, that puts the value of e
// before an error, if e is a literal.
func errorFormat(e ast.Expr) (format string, ok bool) {
	lit, ok := ast.Unparen(e).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	if strings.Contains(value, "%") {
		return strconv.Quote(strings.ReplaceAll(value, "%", "%%") + ": %w"), true
	}
	end := len(lit.Value) - 1
	return lit.Value[:end] + ": %w" + lit.Value[end:], true
}

// zeros returns the code for the zero values of the results of the function
// around e, without the last one, an error, and with a comma after each one. If
// the last one is not an error, which the type checker has reported, ok is
// false.
func (l *lowerer) zeros(e *ast.TryExpr) (text string, ok bool) {
	results := l.resultTypes()
	n := len(results) - 1
	if n < 0 || !isError(results[n]) {
		l.fail(e)
		return "", false
	}
	for _, t := range results[:n] {
		z := l.zero(t, e.Pos())
		if z == "" {
			l.fail(e)
			return "", false
		}
		text += z + ", "
	}
	return text, true
}

// resultTypes returns the types of the results of the function around the code.
func (l *lowerer) resultTypes() []types.Type {
	var list []types.Type
	if l.fn != nil && l.fn.sig != nil {
		for v := range l.fn.sig.Results().Variables() {
			list = append(list, v.Type())
		}
		return list
	}
	if l.fn == nil || l.fn.typ == nil || l.fn.typ.Results == nil {
		return nil
	}
	for _, f := range l.fn.typ.Results.List {
		t := l.needTypes().TypeOf(f.Type)
		if t == nil {
			return nil
		}
		list = append(list, slices.Repeat([]types.Type{t}, max(1, len(f.Names)))...)
	}
	return list
}

// tryType returns the code for the type of the results of e without the error, as
// that of the results of a function.
func (l *lowerer) tryType(e *ast.TryExpr) code {
	results, ok := l.tryResults(e)
	if !ok { // see notTry
		switch t := l.types.Info.TypeOf(e.X).(type) {
		case nil:
		case *types.Tuple:
			for v := range t.Variables() {
				results = append(results, v.Type())
			}
		default:
			results = append(results, types.Default(t))
		}
	}
	return l.typeList(results, e.Pos())
}

// typeList returns the code for list as the types of the results of a function,
// at pos.
func (l *lowerer) typeList(list []types.Type, pos token.Pos) code {
	if len(list) == 0 {
		return nil
	}
	return gen("("+strings.Join(l.typeTexts(list, pos), ", ")+")", l.offset(pos))
}

// typeTexts returns the code for the types in list.
func (l *lowerer) typeTexts(list []types.Type, pos token.Pos) []string {
	texts := make([]string, len(list))
	for i, t := range list {
		texts[i], _ = l.typeText(t, pos, "", "")
		if texts[i] == "" {
			texts[i] = "any"
		}
	}
	return texts
}

// mentionsResults reports whether name appears in the types of the results of
// the function around the code.
func (l *lowerer) mentionsResults(name string) bool {
	if l.fn.sig != nil {
		return hasWord(types.TypeString(l.fn.sig.Results(), nil), name)
	}
	return l.fn.typ != nil && l.fn.typ.Results != nil &&
		slices.ContainsFunc(l.fn.typ.Results.List, func(f *ast.Field) bool { return mentions(f.Type, name) })
}

// zero returns the code for the zero value of type t at pos. If the type has
// errors, it is empty.
func (l *lowerer) zero(t types.Type, pos token.Pos) string {
	open, end := "", "{}"
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		open, end = "*new(", ")"
	} else {
		switch u := t.Underlying().(type) {
		case *types.Basic:
			switch info := u.Info(); {
			case u.Kind() == types.Invalid:
				return ""
			case info&types.IsNumeric != 0:
				return "0"
			case info&types.IsString != 0:
				return `""`
			case info&types.IsBoolean != 0:
				return l.builtin("false", pos)
			}
			return l.builtin("nil", pos)
		case *types.Struct, *types.Array:
		default:
			return l.builtin("nil", pos)
		}
	}
	text, err := l.typeText(t, pos, "cannot use ? here: cannot name the type of a result of the function", "declare it with another name")
	if err != nil {
		if l.mode != Editor {
			panic(err)
		}
		l.problems = append(l.problems, err)
	}
	if text == "" {
		return ""
	}
	return open + text + end
}

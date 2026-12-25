package transpile

import (
	"bytes"
	"go/token"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Types that goty infers, written in the source by the formatter:
//
//	slices.SortFunc(users, (a, b) => cmp.Compare(a.Age, b.Age))
//	o := Option.Some(1)
//	n := match o { Option.Some(v) => v, Option.None => 0 }
//
//	slices.SortFunc(users, (a, b User) int => cmp.Compare(a.Age, b.Age))
//	o := Option[int].Some(1)
//	var n int = match o { Option.Some(v int) => v, Option.None => 0 }

// LacksTypes reports whether the types of the package may give f some that it
// does not say: whether there is a place for one where goty infers it, or what
// may be a variant of an enum without its type arguments. generic has the names
// of the generic enums.
func (f *Source) LacksTypes(generic map[string]bool) bool {
	if f.AST == nil {
		return false
	}
	lacks := false
	after := make(map[*ast.LambdaExpr]bool)
	ast.Inspect(f.AST, func(n ast.Node) bool {
		if e := afterTry(n); e != nil {
			after[e] = true
		}
		switch n := n.(type) {
		case *ast.LambdaExpr:
			lacks = lacks || !after[n] && !n.IsBody() && (!hasParamTypes(n) || n.Results == nil && mayReturn(n))
		case *ast.Arm:
			lacks = lacks || hasUntypedVars(n)
		case *ast.IsExpr:
			lacks = lacks || hasUntypedData(n.Pattern)
		case *ast.ValueSpec:
			lacks = lacks || untypedVar(n) != nil
		case *ast.SelectorExpr:
			if name := enumName(n.X); name != nil {
				lacks = lacks || generic[name.Name]
			}
		default:
			lacks = lacks || len(definitions(n)) > 0
		}
		return !lacks
	})
	return lacks
}

// afterTry returns the lambda that is all that follows the ? of n, if n is a TryExpr with
// one, or nil. Its types are always an error and what the function around returns, so they stay as
// they are: written, they would say nothing. One in a branch of an if or a match can have another
// type, that of the other branch, as any other lambda.
func afterTry(n ast.Node) *ast.LambdaExpr {
	if t, ok := n.(*ast.TryExpr); ok && t.Context != nil {
		e, _ := ast.Unparen(t.Context).(*ast.LambdaExpr)
		return e
	}
	return nil
}

// mayReturn reports whether e can give back some value, as far as its syntax
// says.
func mayReturn(e *ast.LambdaExpr) bool {
	if e.X != nil {
		return true
	}
	returns := false
	ast.Inspect(e.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit, *ast.LambdaExpr:
			return false
		case *ast.ReturnStmt:
			returns = returns || n.Results != nil
		}
		return !returns
	})
	return returns
}

// hasUntypedVars reports whether the patterns of a may have variables without
// types.
func hasUntypedVars(a *ast.Arm) bool {
	return slices.ContainsFunc(a.Patterns, func(p ast.Expr) bool { return mayBeVar(p) || hasUntypedData(p) })
}

func hasUntypedData(p ast.Expr) bool {
	var args []ast.Expr
	switch p := p.(type) {
	case *ast.CallExpr:
		args = p.Args
	case *ast.TupleExpr:
		args = p.Elts
	case *ast.ListPattern:
		args = p.Elts
	case *ast.CompositeLit: // each field says its type
		return slices.ContainsFunc(ast.PatternParts(p), func(p ast.Expr) bool { return mayBeVar(p) || hasUntypedData(p) })
	default:
		return false
	}
	typed := false // by the variable after them
	for _, arg := range slices.Backward(args) {
		switch arg := arg.(type) {
		case *ast.PatternVar:
			typed = true
		case *ast.RestPattern:
			if arg.Name != nil && arg.Type == nil {
				return true
			}
			typed = false
		case *ast.Ident:
			if !typed && mayBeVar(arg) {
				return true
			}
		default:
			if hasUntypedData(arg) {
				return true
			}
			typed = false
		}
	}
	return false
}

// mayBeVar reports whether p, a pattern, can be a variable without its type.
func mayBeVar(p ast.Expr) bool {
	id, ok := p.(*ast.Ident)
	if !ok || token.IsExported(id.Name) {
		return false
	}
	switch id.Name {
	case "_", "nil", "true", "false":
		return false
	}
	return true
}

// untypedVar returns the variable that s declares without a type, if it is one
// with the value of an if or match expression, or nil.
func untypedVar(s *ast.ValueSpec) *ast.Ident {
	if s.Type != nil || len(s.Names) != 1 || len(s.Values) != 1 || conditional(s.Values[0]) == nil || s.Names[0].Name == "_" {
		return nil
	}
	return s.Names[0]
}

// definitions returns the statements among those in n, if it has a list of them,
// that are like the declaration of an untypedVar.
func definitions(n ast.Node) []*ast.AssignStmt {
	var list []ast.Stmt
	switch n := n.(type) {
	case *ast.BlockStmt:
		list = n.List
	case *ast.CaseClause:
		list = n.Body
	case *ast.CommClause:
		list = n.Body
	}
	var found []*ast.AssignStmt
	for _, s := range list {
		if s, ok := s.(*ast.AssignStmt); ok && s.Tok == token.DEFINE && len(s.Lhs) == 1 && len(s.Rhs) == 1 && conditional(s.Rhs[0]) != nil {
			if _, ok := s.Lhs[0].(*ast.Ident); ok {
				found = append(found, s)
			}
		}
	}
	return found
}

// enumName returns the name of the enum in x.V, if x can denote one and has no
// type arguments, or nil.
func enumName(x ast.Expr) *ast.Ident {
	switch x := x.(type) {
	case *ast.Ident:
		return x
	case *ast.SelectorExpr:
		if _, ok := x.X.(*ast.Ident); ok {
			return x.Sel
		}
	}
	return nil
}

// An addition is what gives something its types.
type addition []insertion

// An insertion is text to write at an offset of the source.
type insertion struct {
	at   int
	text string
	in   int // how many bytes of the source it takes the place of
}

// AddTypes returns the contents of f with the types that goty infers and it does
// not say, if the code can say them there and if it means the same then.
//
// t is what the type checker knows of the package of f, and errs the number of
// errors that it has found. check type-checks the package with text in the place
// of the contents of f.
//
// A type has a say in more than the expression that has it. In
// `if c { (x int) => 0.5 } else { x => 1 }`, for example, the second lambda
// returns a float64 because the first one does, and would return an int if it
// had a type of its own. Instead of looking for such cases, AddTypes looks at
// whether the translation is still the same.
func (f *Source) AddTypes(t *Types, errs int, check func(text []byte) (src *Source, t *Types, errs int)) []byte {
	missing := f.missingTypes(t)
	if missing == nil {
		return f.Src
	}
	want, ok := f.meaning(t)
	if !ok {
		return f.Src
	}

	var added []addition
	same := func(list []addition) bool {
		src, t, n := check(f.with(list))
		if n != errs || (src.Err == nil) != (f.Err == nil) {
			return false
		}
		got, ok := src.meaning(t)
		return ok && bytes.Equal(got, want)
	}
	// add adds those of list that change nothing, and returns the others.
	var add func(list []addition) []addition
	add = func(list []addition) []addition {
		if all := slices.Concat(added, list); same(all) {
			added = all
			return nil
		}
		if len(list) == 1 {
			return list
		}
		half := len(list) / 2
		return slices.Concat(add(list[:half]), add(list[half:]))
	}
	for left := missing; len(left) > 0; {
		n := len(left)
		if left = add(left); len(left) == n {
			break
		}
		// With the types of the others, some of them may change nothing now.
	}
	return f.with(added)
}

// meaning returns what f does, in a form to compare: its translation without
// white space, and how many problems it has. It is the one for the editor, which
// is there for a file with errors too.
func (f *Source) meaning(t *Types) ([]byte, bool) {
	src := *f
	src.canonical = true
	res, err := src.Translate(Editor, t)
	if err != nil {
		return nil, false
	}
	text := bytes.Map(func(r rune) rune {
		if r < 0x80 && isSpace(byte(r)) {
			return -1
		}
		return r
	}, res.Go)
	return append(text, strings.Repeat("!", len(res.Errors))...), true
}

// with returns the contents of f with the text of list.
func (f *Source) with(list []addition) []byte {
	all := slices.Concat(list...)
	slices.SortStableFunc(all, func(a, b insertion) int { return a.at - b.at })
	var out []byte
	last := 0
	for _, i := range all {
		out = append(append(out, f.Src[last:i.at]...), i.text...)
		last = i.at + i.in
	}
	return append(out, f.Src[last:]...)
}

// missingTypes returns the types that f does not say, for all that it can say.
func (f *Source) missingTypes(t *Types) []addition {
	if f.AST == nil || t == nil || t.Info.Scopes[f.AST] == nil {
		return nil
	}
	l := &lowerer{Source: f, mode: Plain, types: t, names: make(map[string]bool)}
	var list []addition
	add := func(a addition) {
		if a != nil {
			list = append(list, a)
		}
	}
	after := make(map[*ast.LambdaExpr]bool)
	ast.Inspect(f.AST, func(n ast.Node) bool {
		if e := afterTry(n); e != nil {
			after[e] = true
		}
		switch n := n.(type) {
		case *ast.LambdaExpr:
			if !after[n] && !n.IsBody() {
				add(l.missingSignature(n))
			}
		case *ast.Arm:
			if hasUntypedVars(n) {
				for _, a := range l.missingVars(n) {
					add(a)
				}
			}
		case *ast.IsExpr:
			for _, a := range l.missingData(n.Pattern, t.Info.Patterns[n.Pattern], n.Pos()) {
				add(a)
			}
		case *ast.ValueSpec:
			if id := untypedVar(n); id != nil {
				if text := l.missingVar(id); text != "" {
					add(addition{{at: l.offset(id.End()), text: " " + text}})
				}
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
				add(l.missingArgs(sel, t.Info.Variants[n]))
			}
		case *ast.SelectorExpr:
			add(l.missingArgs(n, t.Info.Variants[n]))
		default:
			for _, s := range definitions(n) {
				id := s.Lhs[0].(*ast.Ident)
				if text := l.missingVar(id); text != "" {
					if id.End() == s.TokPos {
						text += " "
					}
					add(addition{
						{at: l.offset(id.Pos()), text: "var "},
						{at: l.offset(id.End()), text: " " + text},
						{at: l.offset(s.TokPos), text: "=", in: len(":=")},
					})
				}
			}
		}
		return true
	})
	return list
}

// missingVar returns the type of the variable id, declared without it, or "".
func (l *lowerer) missingVar(id *ast.Ident) string {
	return l.missingTypeOf(l.types.Info.Defs[id], id.Pos())
}

func (l *lowerer) missingTypeOf(obj types.Object, pos token.Pos) string {
	if obj == nil || obj.Type() == nil {
		return ""
	}
	return l.sourceType(obj.Type(), pos)
}

// missingSignature returns the types of the parameters and the results of e, if
// it does not say them, or nil if the code cannot say one of the parameters.
func (l *lowerer) missingSignature(e *ast.LambdaExpr) addition {
	var a addition
	if !hasParamTypes(e) {
		if a = l.missingParams(e); a == nil {
			return nil
		}
	}
	if e.Results != nil {
		return a
	}
	sig, _ := l.types.Info.TypeOf(e).(*types.Signature)
	if sig == nil || sig.Results().Len() == 0 {
		return a
	}
	var texts []string
	for v := range sig.Results().Variables() {
		text := l.sourceType(v.Type(), e.Pos())
		if text == "" {
			return a
		}
		texts = append(texts, text)
	}
	text := strings.Join(texts, ", ")
	if len(texts) > 1 {
		text = "(" + text + ")"
	}
	return append(a, insertion{at: l.offset(e.Params.End()), text: " " + text})
}

// missingParams returns the types of the parameters of e, which has none, or
// nil if the code cannot say one of them.
func (l *lowerer) missingParams(e *ast.LambdaExpr) addition {
	sig, _ := l.types.Info.TypeOf(e).(*types.Signature)
	if sig == nil { // there are errors in its body
		if sig = l.types.Info.Lambdas[e]; sig == nil {
			return nil
		}
	}
	var names []*ast.Ident
	for _, f := range e.Params.List {
		names = append(names, f.Names...)
	}
	texts := make([]string, len(names))
	for i, name := range names {
		obj := l.types.Info.Defs[name]
		if obj == nil || obj.Type() == nil {
			return nil
		}
		t, dots := obj.Type(), ""
		if s, ok := t.(*types.Slice); ok && sig.Variadic() && i == len(names)-1 {
			t, dots = s.Elem(), "..."
		}
		text := l.sourceType(t, name.Pos())
		if text == "" {
			return nil
		}
		texts[i] = dots + text
	}
	var a addition
	if !e.Params.Opening.IsValid() {
		a = append(a, insertion{at: l.offset(names[0].Pos()), text: "("})
		texts[0] += ")"
	}
	for i, name := range names {
		if i == len(names)-1 || texts[i] != texts[i+1] {
			a = append(a, insertion{at: l.offset(name.End()), text: " " + texts[i]})
		}
	}
	return a
}

// missingVars returns the types of the variables in the patterns of a that have
// none, those of each variant together.
func (l *lowerer) missingVars(a *ast.Arm) (all []addition) {
	for _, p := range l.pointerVars(a.Patterns) {
		known := l.types.Info.Patterns[p]
		if id, ok := p.(*ast.Ident); ok && known != nil && known.Kind == types.VarPattern {
			// In the patterns after the first one, it is a use of the variable.
			if text := l.missingTypeOf(l.types.Info.ObjectOf(id), id.Pos()); text != "" {
				all = append(all, addition{{at: l.offset(id.Pos()), text: "("}, {at: l.offset(id.End()), text: " " + text + ")"}})
				continue
			}
		}
		all = append(all, l.missingData(p, known, a.Pos())...)
	}
	return all
}

// missingData is missingVars for p, a pattern that can have others in it, in the arm at pos.
func (l *lowerer) missingData(p ast.Expr, known *types.Pattern, pos token.Pos) []addition {
	if isText(p) {
		return nil // a variable without a type is a string
	}
	var data []datum
	var all []addition
	if call, ok := p.(*ast.CallExpr); ok {
		if data = l.data(p, known); data == nil || len(data) != len(call.Args) {
			return nil
		}
	} else {
		if known == nil {
			return nil
		}
		for _, elt := range l.pointerVars(ast.PatternParts(p)) {
			d := datum{Expr: elt, known: l.types.Info.Patterns[elt]}
			if id := ast.PatternName(elt); id != nil && l.types.Info.ObjectOf(id) != nil {
				d.typ = l.types.Info.ObjectOf(id).Type()
			}
			data = append(data, d)
		}
	}
	if _, ok := p.(*ast.CompositeLit); ok { // each field says its type
		for _, d := range data {
			_, isName := d.Expr.(*ast.Ident)
			switch {
			case !d.is(types.VarPattern):
				all = append(all, l.missingData(d.Expr, d.known, pos)...)
			case isName && d.typ != nil:
				if text := l.sourceType(d.typ, pos); text != "" {
					all = append(all, addition{{at: l.offset(d.End()), text: " " + text}})
				}
			}
		}
		return all
	}
	texts := make([]string, len(data)) // those that are missing
	typed, complete := false, true
	for i, d := range slices.Backward(data) {
		_, hasType := d.Expr.(*ast.PatternVar)
		rest, isRest := d.Expr.(*ast.RestPattern)
		switch {
		case hasType:
			typed = true
		case isRest: // its type is not that of the ones before it
			typed = false
			if rest.Name != nil && rest.Type == nil && d.typ != nil {
				if text := l.sourceType(d.typ, pos); text != "" {
					all = append(all, addition{{at: l.offset(rest.End()), text: " " + text}})
				}
			}
		case d.is(types.AnyPattern):
		case d.is(types.VarPattern):
			if typed {
				continue // the one after it has its type
			}
			if d.typ != nil {
				texts[i] = l.sourceType(d.typ, pos)
			}
			complete = complete && texts[i] != ""
		default:
			typed = false
			all = append(all, l.missingData(d.Expr, d.known, pos)...)
		}
	}
	if !complete {
		return all // a type would be also that of a variable before it
	}
	var add addition
	for i, text := range texts {
		if text != "" && (i == len(texts)-1 || text != texts[i+1]) {
			add = append(add, insertion{at: l.offset(data[i].End()), text: " " + text})
		}
	}
	if add != nil {
		all = append(all, add)
	}
	return all
}

// missingArgs returns the type arguments of the enum in sel, a variant with the
// given use, if it has any and they are not there, or nil if the code cannot
// say them.
func (l *lowerer) missingArgs(sel *ast.SelectorExpr, use *types.VariantUse) addition {
	name := enumName(sel.X)
	if use == nil || name == nil {
		return nil
	}
	enum, _ := use.Enum.(*types.Named)
	tname, _ := l.types.Info.Uses[name].(*types.TypeName)
	if enum == nil || tname == nil {
		return nil
	}
	var params *types.TypeParamList
	switch t := tname.Type().(type) {
	case *types.Named:
		params = t.TypeParams()
	case *types.Alias: // if its type arguments are others, AddTypes sees it
		params = t.TypeParams()
	}
	if params.Len() == 0 || params.Len() != enum.TypeArgs().Len() {
		return nil
	}
	var texts []string
	for t := range enum.TypeArgs().Types() {
		text := l.sourceType(t, sel.X.Pos())
		if text == "" {
			return nil
		}
		texts = append(texts, text)
	}
	return addition{{at: l.offset(name.End()), text: "[" + strings.Join(texts, ", ") + "]"}}
}

// sourceType returns the code for the type t at pos, with nothing but the names
// that are there, or "". It also returns that for a type that would take several
// lines, such as a struct with some fields and no name: the code is easier to read
// without it.
func (l *lowerer) sourceType(t types.Type, pos token.Pos) string {
	n := &typeNamer{l: l, pos: pos, source: true}
	n.visit(t)
	if n.hidden || n.problem != "" || n.long || l.imports != nil {
		l.imports = nil
		return ""
	}
	return n.text(t)
}

package transpile

import (
	"bytes"
	"go/token"
	"slices"
	"strings"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/types"
)

// Types that goty infers, written in the source by the formatter:
//
//	slices.SortFunc(users, (a, b) => cmp.Compare(a.Age, b.Age))
//	o := Option.Some(1)
//
//	slices.SortFunc(users, (a, b User) => cmp.Compare(a.Age, b.Age))
//	o := Option[int].Some(1)

// LacksTypes reports whether the types of the package may give f some that it
// does not say: whether there are lambdas with parameters without types, or what
// may be a variant of an enum without its type arguments. generic has the names
// of the generic enums.
func (f *Source) LacksTypes(generic map[string]bool) bool {
	if f.AST == nil {
		return false
	}
	lacks := false
	ast.Inspect(f.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.LambdaExpr:
			lacks = lacks || hasUntypedParams(n)
		case *ast.SelectorExpr:
			if name := enumName(n.X); name != nil {
				lacks = lacks || generic[name.Name]
			}
		}
		return !lacks
	})
	return lacks
}

// GenericEnums returns the names of the generic enums that f declares.
func (f *Source) GenericEnums() []string {
	var names []string
	if f.AST != nil {
		for _, d := range f.AST.Decls {
			if d, ok := d.(*ast.EnumDecl); ok && d.TypeParams != nil {
				names = append(names, d.Name.Name)
			}
		}
	}
	return names
}

func hasUntypedParams(e *ast.LambdaExpr) bool {
	return len(e.Params.List) > 0 && e.Params.List[0].Type == nil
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

// An addition is what gives a lambda, or a variant of an enum, its types.
type addition []insertion

// An insertion is text to write at an offset of the source.
type insertion struct {
	at   int
	text string
}

// AddTypes returns the contents of f with the types that its lambdas and its
// variants of generic enums have and do not say, if the code can say them there
// and if it means the same then.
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
		last = i.at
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
	ast.Inspect(f.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.LambdaExpr:
			if hasUntypedParams(n) {
				add(l.missingParams(n))
			}
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
				add(l.missingArgs(sel, t.Info.Variants[n]))
			}
		case *ast.SelectorExpr:
			add(l.missingArgs(n, t.Info.Variants[n]))
		}
		return true
	})
	return list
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
		a = append(a, insertion{l.offset(names[0].Pos()), "("})
		texts[0] += ")"
	}
	for i, name := range names {
		if i == len(names)-1 || texts[i] != texts[i+1] {
			a = append(a, insertion{l.offset(name.End()), " " + texts[i]})
		}
	}
	return a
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
	return addition{{l.offset(name.End()), "[" + strings.Join(texts, ", ") + "]"}}
}

// sourceType returns the code for the type t at pos, with nothing but the names
// that are there, or "". It also returns that for a type that would take several
// lines, such as a struct with some fields and no name: the code is easier to read
// without it.
func (l *lowerer) sourceType(t types.Type, pos token.Pos) string {
	n := &typeNamer{l: l, pos: pos}
	n.visit(t)
	if n.hidden || n.problem != "" || n.long || l.imports != nil {
		l.imports = nil
		return ""
	}
	return n.text(t)
}

package transpile

import (
	"go/token"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Places for names, in an Editor translation.
//
// What gopls knows of a name of the source is what it knows of the place that the name has
// in the translation. The code for some expressions has no place for all of their names: a
// variable can hide the one that Go has for a variant, so the code calls it something else;
// the last pattern of a match can go without saying, as the false of { true => 1, false => 2 };
// and the default values that need no name of the file are only in the calls. Those names get a
// place at the end of the file, where no variable of a function hides them:
//
//	const _ = LevelWarn
//	const _ = false
//	type _[gotyTmp1 any] struct{ _ OptionNone[gotyTmp1] }

// addPlaces writes a declaration for each name of something that is not of a function, and that
// has no place in the code so far, the one for the whole file.
func (l *lowerer) addPlaces() {
	if l.mode != Editor || l.canonical || l.types == nil {
		return
	}
	has := l.placesIn(*l.out)
	ast.Inspect(l.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.SelectorExpr:
			if id, ok := n.X.(*ast.Ident); ok {
				if _, ok := l.types.Info.Uses[id].(*types.PkgName); ok {
					if !has(id) || !has(n.Sel) {
						l.addPlace(n.Sel, n)
					}
					return false
				}
			}
		case *ast.Ident:
			if !has(n) {
				l.addPlace(n, n)
			}
		}
		return true
	})
}

// useLocals writes a use of the constants and types of the function that the pattern p has, for
// which the code can have no place, as the last one of { on => 1, off => 2 }. The others get
// theirs in addPlaces.
func (l *lowerer) useLocals(p ast.Expr) {
	ast.Inspect(p, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		obj := l.types.Info.Uses[id]
		if obj == nil || l.lookup(id.Name, id.Pos()) != obj || l.lookup(id.Name, token.NoPos) == obj {
			return true // the first one is also for a variant
		}
		before := ""
		switch obj.(type) {
		case *types.Const:
			before = "const _ = "
		case *types.TypeName:
			before = "var _ "
		default:
			return true
		}
		l.gen(before, id.Pos())
		l.add(l.copied(id.Pos(), id.End()).repeat())
		l.gen("; ", id.End())
		return true
	})
}

// placesIn returns a function that reports whether pieces has a place for a name.
func (l *lowerer) placesIn(pieces code) func(*ast.Ident) bool {
	var spans []piece
	for _, p := range pieces {
		// The names of the fields for the data of variants begin with an upper case letter.
		if p.start < p.end && (p.kind == copied || p.kind == again || p.kind == generated && p.text == exported(string(l.Src[p.start:p.end]))) {
			spans = append(spans, piece{start: p.start, end: p.end})
		}
	}
	slices.SortFunc(spans, func(a, b piece) int { return a.start - b.start })
	merged := spans[:0]
	for _, s := range spans {
		if n := len(merged); n > 0 && s.start <= merged[n-1].end {
			merged[n-1].end = max(merged[n-1].end, s.end)
		} else {
			merged = append(merged, s)
		}
	}
	return func(id *ast.Ident) bool {
		start, end := l.offset(id.Pos()), l.offset(id.End())
		i := sort.Search(len(merged), func(i int) bool { return merged[i].end >= end })
		return i < len(merged) && merged[i].start <= start
	}
}

// addPlace writes a declaration that uses the name id. e is id, or that name after the one of
// its package.
func (l *lowerer) addPlace(id *ast.Ident, e ast.Expr) {
	obj := l.types.Info.Uses[id]
	if obj == nil {
		return
	}
	end := l.File.Pos(l.File.Size())
	var name code
	if v := types.VariantOf(obj); v != nil && v.Name() == id.Name { // and not its name in Go
		var ok bool
		if name, ok = l.goName(v, id, e, token.NoPos); !ok {
			return
		}
	} else {
		first := id
		if sel, ok := e.(*ast.SelectorExpr); ok {
			first = sel.X.(*ast.Ident)
		}
		if obj.Parent() == nil || l.lookup(first.Name, token.NoPos) != l.types.Info.Uses[first] {
			return // it is a field, a method, or something of a function
		}
		name = l.source(e.Pos(), e.End())
	}

	before, after := "", ""
	switch obj := obj.(type) {
	case *types.Nil:
		before = "var _ interface{} = "
	case *types.Const:
		if obj == types.Universe.Lookup("iota") {
			return
		}
		before = "const _ = "
	case *types.Var:
		before = "var _ = "
	case *types.Func:
		if obj.Signature().TypeParams() != nil {
			return
		}
		before = "var _ = "
	case *types.TypeName:
		tparams, args, ok := l.anyTypeArgs(obj.Type())
		if !ok {
			return
		}
		before, after = "type _"+tparams+" struct{ _ ", args+" }"
		if types.IsInterface(obj.Type()) { // which can be for type parameters only
			before = "type _" + tparams + " interface{ "
		}
	default:
		return
	}
	l.gen("\n"+before, end)
	l.add(name)
	l.gen(after+"\n", end)
}

// anyTypeArgs returns type parameters, with their constraints, that can be the type arguments
// of t, and those arguments. Both are empty if t needs none. ok is false if the constraints have no
// name here.
func (l *lowerer) anyTypeArgs(t types.Type) (tparams, args string, ok bool) {
	if !isGeneric(t) {
		return "", "", true
	}
	var params []*types.TypeParam
	switch t := t.(type) {
	case *types.Named:
		params = slices.Collect(t.TypeParams().TypeParams())
	case *types.Alias:
		params = slices.Collect(t.TypeParams().TypeParams())
	}
	names := make([]string, len(params))
	for i := range names {
		names[i] = l.prefix() + strconv.Itoa(i+1)
	}
	_, params = types.RenameTypeParams(t, params, names)
	list := make([]string, len(params))
	for i, p := range params {
		for _, constraint := range []types.Type{p.Constraint(), p.Constraint().Underlying()} {
			n := &typeNamer{l: l, pos: token.NoPos, tparams: names}
			if n.visit(constraint); !n.hidden && n.problem == "" {
				list[i] = names[i] + " " + n.text(constraint)
				break
			}
		}
		if list[i] == "" {
			return "", "", false
		}
	}
	return "[" + strings.Join(list, ", ") + "]", "[" + strings.Join(names, ", ") + "]", true
}

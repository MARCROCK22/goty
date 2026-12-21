package transpile

import (
	"go/parser"
	"go/token"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
)

// Imports that the translation does not use. In a pattern, a variant is always with its
// enum, so the file imports the package of the enum. The code for the pattern can do
// without it, and in Go it is an error to import a package that the file does not use:
//
//	match lib.Read() { shapes.Level.Info, _ => 1 }    // default:
//	s is alias.Shape.Circle(_)                        // shapes.ShapeCircle
//
// They are still there, because of what the package does when it starts:
//
//	import _ "example.com/shapes"
//
// So is package errors when its New is only in the calls that become calls of
// fmt.Errorf, and a dot import whose functions are only in calls that become
// others: see formatCall. An exported translation does without them: errors does
// nothing when it starts, and the other package is imported with a name too.

// withoutUnused returns pieces, all the code of the file, with a "_" for the name of the
// imports that the source uses only where the code does not, and that the code does not.
func (l *lowerer) withoutUnused(pieces code) code {
	if l.mode == Editor {
		return pieces // all the enums are there
	}
	specs := l.onlyDropped()
	if specs == nil {
		return pieces
	}
	file, err := parser.ParseFile(token.NewFileSet(), "a.go", l.render(pieces, Plain).Go, 0)
	if err != nil {
		return pieces // go says what is wrong
	}
	used := make(map[string]bool)
	for _, id := range file.Unresolved {
		used[id.Name] = true
	}
	var blank []*ast.ImportSpec
	for _, spec := range l.AST.Imports {
		if name := specs[spec]; name != nil && !isUsed(name, used) {
			pieces = l.unnamed(pieces, spec)
			blank = append(blank, spec)
		}
	}
	for _, spec := range blank {
		if path := specs[spec].Imported().Path(); l.unused != nil && (path == "errors" || l.importsAgain(path, blank)) {
			*l.unused = append(*l.unused, Import{"_", path})
		}
	}
	return pieces
}

// importsAgain reports whether the file imports the package at path with a name, as
// the translation has it: blank has the imports whose names are "_" now.
func (l *lowerer) importsAgain(path string, blank []*ast.ImportSpec) bool {
	for _, imp := range l.imports {
		if imp.path == path {
			return true
		}
	}
	for _, spec := range l.AST.Imports {
		imp, ok := ImportOf(spec)
		if ok && imp.Path == path && imp.Name != "_" && !slices.Contains(blank, spec) {
			return true
		}
	}
	return false
}

// onlyDropped returns the imports that the file uses in patterns, and in the
// functions of the calls that become others, and nowhere else.
func (l *lowerer) onlyDropped() map[*ast.ImportSpec]*types.PkgName {
	if l.types == nil {
		return nil
	}
	inPatterns, elsewhere := make(map[types.Object]bool), make(map[types.Object]bool)
	patterns := make(map[ast.Node]bool) // and those functions
	visit := func(uses map[types.Object]bool) func(n ast.Node) bool {
		return func(n ast.Node) bool {
			e, _ := n.(ast.Expr)
			imp, more := l.importOf(e)
			if imp != nil {
				uses[imp] = true
			}
			return more
		}
	}
	inside, outside := visit(inPatterns), visit(elsewhere)
	ast.Inspect(l.AST, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Arm:
			for _, p := range n.Patterns {
				patterns[p] = true
			}
		case *ast.IsExpr:
			patterns[n.Pattern] = true
		case *ast.CallExpr:
			if l.dropped[n.Fun] {
				patterns[n.Fun] = true
			}
		}
		if n != nil && patterns[n] {
			ast.Inspect(n, inside)
			return false
		}
		return outside(n)
	})
	var specs map[*ast.ImportSpec]*types.PkgName
	for _, spec := range l.AST.Imports {
		obj := l.types.Info.Implicits[spec]
		if spec.Name != nil {
			obj = l.types.Info.Defs[spec.Name]
		}
		if name, ok := obj.(*types.PkgName); ok && inPatterns[name] && !elsewhere[name] {
			if specs == nil {
				specs = make(map[*ast.ImportSpec]*types.PkgName)
			}
			specs[spec] = name
		}
	}
	return specs
}

// isUsed reports whether a file whose names are used, those that it does not declare, uses
// the package that it imports as name.
func isUsed(name *types.PkgName, used map[string]bool) bool {
	if name.Name() != "." {
		return used[name.Name()]
	}
	scope := name.Imported().Scope()
	for _, n := range scope.Names() {
		if used[n] {
			return true
		}
		obj, _ := scope.Lookup(n).(*types.TypeName)
		if obj == nil {
			continue
		}
		if enum := types.EnumOf(obj.Type()); enum != nil {
			for _, v := range enum.Variants() {
				if used[v.Obj().Name()] {
					return true
				}
			}
		}
	}
	return false
}

// unnamed returns pieces with "_" for the name of the import spec.
func (l *lowerer) unnamed(pieces code, spec *ast.ImportSpec) code {
	start, text := l.offset(spec.Path.Pos()), "_ "
	end := start
	if spec.Name != nil {
		start, end, text = l.offset(spec.Name.Pos()), l.offset(spec.Name.End()), "_"
	}
	for i, p := range pieces {
		if p.kind == copied && p.start <= start && end <= p.end {
			before, after := p, p
			before.end, after.start = start, end
			list := append(code{}, pieces[:i]...)
			list = append(list, before, piece{kind: generated, start: start, end: end, text: text}, after)
			return append(list, pieces[i+1:]...)
		}
	}
	return pieces
}

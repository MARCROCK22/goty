package lsp

import (
	goast "go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strings"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// Names of types that only the translation has.
//
// Where a variable hides the name of a type, the translation declares another name for it at
// the end of the file: see transpile.EditorPrefix. gopls gives a variable of that type the
// other name.

// addedType matches the name of one of those types, with its type arguments, which are names.
var addedType = regexp.MustCompile(`\b` + transpile.EditorPrefix + `Type\d+_[\pL\pN_]*(?:\[[\pL\pN_, ]+\])?`)

// A typeName is what the translation declares a type to be.
type typeName struct {
	params []string // its type parameters
	text   string
}

// typeNames returns the types that the translation declares, by their names.
func (t *translation) typeNames() map[string]typeName {
	t.typesOnce.Do(func() {
		t.types = make(map[string]typeName)
		for line := range strings.Lines(string(t.out.text)) {
			if !strings.HasPrefix(line, "type "+transpile.EditorPrefix+"Type") {
				continue
			}
			const head = "package p; "
			f, err := parser.ParseFile(token.NewFileSet(), "", head+line, parser.SkipObjectResolution)
			if err != nil {
				continue
			}
			spec := f.Decls[0].(*goast.GenDecl).Specs[0].(*goast.TypeSpec)
			var params []string
			if spec.TypeParams != nil {
				for _, f := range spec.TypeParams.List {
					for _, id := range f.Names {
						params = append(params, id.Name)
					}
				}
			}
			// The first position of the only file is 1.
			t.types[spec.Name.Name] = typeName{params, line[int(spec.Type.Pos())-1-len(head) : int(spec.Type.End())-1-len(head)]}
		}
	})
	return t.types
}

// sourceText returns text, which gopls wrote for the user about the translation, with the
// names that things have in the source.
func (t *translation) sourceText(text string) string {
	if t == nil || !strings.Contains(text, transpile.EditorPrefix) {
		return text
	}
	return t.sourceNames(addedType.ReplaceAllStringFunc(text, func(s string) string {
		name, args, _ := strings.Cut(strings.TrimSuffix(s, "]"), "[")
		typ, ok := t.typeNames()[name]
		if !ok {
			return s
		}
		if list := strings.Split(args, ", "); len(list) == len(typ.params) {
			return anyName.ReplaceAllStringFunc(typ.text, func(name string) string {
				for i, p := range typ.params {
					if name == p {
						return list[i]
					}
				}
				return name
			})
		} else if args != "" && typ.params == nil {
			return typ.text + "[" + args + "]"
		}
		return typ.text
	}))
}

var anyName = regexp.MustCompile(`[\pL\pN_]+`)

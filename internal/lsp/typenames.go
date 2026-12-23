package lsp

import (
	goast "go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// Names of types that only the translation has.
//
// Where a variable hides the name of a type, the translation declares another name for it at
// the end of the file: see transpile.EditorPrefix. gopls gives a variable of that type the
// other name.

// addedType matches the name of one of those types.
var addedType = regexp.MustCompile(`\b` + transpile.EditorPrefix + `Type\d+_[\pL\pN_]*`)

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
	return t.sourceNames(t.sourceTypes(text))
}

// sourceTypes returns text with what the types that only the translation declares are.
func (t *translation) sourceTypes(text string) string {
	var b strings.Builder
	for {
		at := addedType.FindStringIndex(text)
		if at == nil {
			b.WriteString(text)
			return b.String()
		}
		name, rest := text[at[0]:at[1]], text[at[1]:]
		b.WriteString(text[:at[0]])
		text = rest
		typ, ok := t.typeNames()[name]
		if !ok {
			b.WriteString(name)
			continue
		}
		var args []string
		if typ.params != nil {
			args, rest = typeArguments(rest)
		}
		if args == nil || len(args) != len(typ.params) {
			b.WriteString(typ.text)
			continue
		}
		text = rest
		b.WriteString(anyName.ReplaceAllStringFunc(typ.text, func(name string) string {
			if i := slices.Index(typ.params, name); i >= 0 {
				return t.sourceTypes(args[i])
			}
			return name
		}))
	}
}

// typeArguments returns the type arguments that text begins with, or nil, and what is after them.
func typeArguments(text string) (args []string, rest string) {
	inside, rest, ok := bracketed(text)
	if !ok || text[0] != '[' {
		return nil, text
	}
	for inside != "" {
		end := len(inside)
		for i := 0; i < len(inside); i++ {
			if inside[i] == ',' {
				end = i
				break
			} else if _, after, ok := bracketed(inside[i:]); ok {
				i = len(inside) - len(after) - 1
			}
		}
		args = append(args, strings.TrimSpace(inside[:end]))
		inside = inside[min(end+1, len(inside)):]
	}
	return args, rest
}

var anyName = regexp.MustCompile(`[\pL\pN_]+`)

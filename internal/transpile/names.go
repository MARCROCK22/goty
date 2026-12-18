package transpile

import (
	"bytes"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"goty/internal/syntax/ast"
)

// Names are the names in a file that tell whether its translation depends on
// the enums of other files. Level.Warn can be in a file without goty's own
// syntax, and only the declaration of Level says that it has to be translated.
//
// Only the names count, not what they mean, so a file that seems to use an enum
// may not do it. Type-checking it takes time, but changes nothing.
type Names struct {
	Enums   []string // that the file declares
	Aliases []Alias
	Uses    []string // those that may be of enums
}

// An Alias is a declaration as type Name = Type.
type Alias struct {
	Name string
	Type string // without its package and type arguments
}

// Names returns the names in f.
func (f *Source) Names() *Names {
	n := new(Names)
	if f.AST == nil {
		return n
	}
	imports := make(map[string]bool)
	for _, spec := range f.AST.Imports {
		if spec.Name != nil {
			imports[spec.Name.Name] = true
		} else if p, err := strconv.Unquote(spec.Path.Value); err == nil {
			imports[path.Base(p)] = true // if it has another name, it is one use more
		}
	}
	uses := make(map[string]bool)
	ast.Inspect(f.AST, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.EnumDecl:
			n.Enums = append(n.Enums, node.Name.Name)
		case *ast.TypeSpec:
			if name := typeName(node.Type); node.Assign.IsValid() && name != "" {
				n.Aliases = append(n.Aliases, Alias{node.Name.Name, name})
			}
		case *ast.FuncDecl:
			if node.Recv != nil && len(node.Recv.List) == 1 { // it can be a method of an enum
				uses[typeName(node.Recv.List[0].Type)] = true
			}
		case *ast.SelectorExpr:
			if name := typeName(node.X); token.IsExported(node.Sel.Name) && !imports[name] {
				uses[name] = true
			}
		}
		return true
	})
	delete(uses, "")
	for name := range uses {
		n.Uses = append(n.Uses, name)
	}
	slices.Sort(n.Uses)
	return n
}

// typeName returns the name of the type that e denotes, if it denotes one with
// a name, without its package and type arguments.
func typeName(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			if _, ok := x.X.(*ast.Ident); !ok {
				return ""
			}
			return x.Sel.Name
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		default:
			return ""
		}
	}
}

// Enums returns the names that denote enums in the files with the given names.
func Enums(files []*Names) map[string]bool {
	enums := make(map[string]bool)
	for _, n := range files {
		for _, name := range n.Enums {
			enums[name] = true
		}
	}
	for more := len(enums) > 0; more; {
		more = false
		for _, n := range files {
			for _, a := range n.Aliases {
				if enums[a.Type] && !enums[a.Name] {
					enums[a.Name] = true
					more = true
				}
			}
		}
	}
	return enums
}

// Use reports whether the file uses one of the names of enums.
func (n *Names) Use(enums map[string]bool) bool {
	return len(enums) > 0 && slices.ContainsFunc(n.Uses, func(name string) bool { return enums[name] })
}

// String returns n as ParseNames reads it.
func (n *Names) String() string {
	var b strings.Builder
	b.WriteString(strings.Join(n.Enums, " "))
	b.WriteByte('\n')
	for i, a := range n.Aliases {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(a.Name + " " + a.Type)
	}
	b.WriteByte('\n')
	b.WriteString(strings.Join(n.Uses, " "))
	return b.String()
}

// ParseNames returns the names that String has written.
func ParseNames(s string) *Names {
	enums, rest, _ := strings.Cut(s, "\n")
	aliases, uses, _ := strings.Cut(rest, "\n")
	n := &Names{Enums: strings.Fields(enums), Uses: strings.Fields(uses)}
	for pair := range slices.Chunk(strings.Fields(aliases), 2) {
		if len(pair) == 2 {
			n.Aliases = append(n.Aliases, Alias{pair[0], pair[1]})
		}
	}
	return n
}

// GoAliases returns the names in src, a Go file, with nothing but its aliases.
// It does not parse the file: there can be many. It may take something else for
// an alias.
func GoAliases(src []byte) *Names {
	n := new(Names)
	add := func(line []byte) {
		if a, ok := aliasIn(line); ok {
			n.Aliases = append(n.Aliases, a)
		}
	}
	keyword := []byte("type")
	for rest := src; ; {
		i := bytes.Index(rest, keyword)
		if i < 0 {
			return n
		}
		before := rest[:i]
		rest = rest[i+len(keyword):]
		if len(bytes.TrimLeft(before[bytes.LastIndexByte(before, '\n')+1:], " \t")) > 0 || len(rest) == 0 || rest[0] != ' ' && rest[0] != '\t' {
			continue
		}
		line, _, _ := bytes.Cut(rest, []byte("\n"))
		if line = bytes.TrimLeft(line, " \t"); len(line) == 0 || line[0] != '(' {
			add(line)
			continue
		}
		for line := range bytes.Lines(rest) {
			line = bytes.TrimLeft(line, " \t(")
			if len(line) > 0 && line[0] == ')' {
				break
			}
			add(line)
		}
	}
}

// aliasIn returns the alias that line declares, without the keyword.
func aliasIn(line []byte) (Alias, bool) {
	name, line := leadingIdent(line)
	line = bytes.TrimLeft(line, " \t")
	if len(line) > 0 && line[0] == '[' { // type parameters
		i := bytes.IndexByte(line, '=')
		if i < 0 {
			return Alias{}, false
		}
		line = line[i:]
	}
	line, ok := bytes.CutPrefix(line, []byte("="))
	if name == "" || !ok {
		return Alias{}, false
	}
	typ, line := leadingIdent(bytes.TrimLeft(line, " \t("))
	if line, ok := bytes.CutPrefix(line, []byte(".")); ok {
		typ, _ = leadingIdent(line)
	}
	return Alias{name, typ}, typ != ""
}

// leadingIdent returns the identifier that b begins with, and the rest.
func leadingIdent(b []byte) (string, []byte) {
	i := 0
	for i < len(b) {
		r, size := utf8.DecodeRune(b[i:])
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			break
		}
		i += size
	}
	return string(b[:i]), b[i:]
}

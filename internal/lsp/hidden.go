package lsp

import (
	"bytes"
	"go/scanner"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// What a .gty file cannot name.
//
// For gopls, the variant Level.Debug is LevelDebug, which is its name in a .go file. In goty,
// nothing is called so. goty-lsp takes these names out of the completions in a .gty file, and
// writes those of goty in the changes that gopls makes in one.

// goNames are the names in Go of the variants of enums, with how goty writes them.
type goNames struct {
	own    map[string]goName            // in a package
	others map[string]map[string]goName // in those with each name
	all    map[string]*translation      // where they come from
}

// A goName is how goty writes a name that the source does not have: Level.Debug.
type goName struct {
	name   string
	isType bool // it is the type of a variant with data, which has no name by itself
}

// goNamesIn returns the names for the file at path. all are the translations that gopls has.
func goNamesIn(all map[string]*translation, path string) goNames {
	names := goNames{make(map[string]goName), make(map[string]map[string]goName), all}
	for other, tr := range all {
		if len(tr.variants) == 0 {
			continue
		}
		into := names.own
		if filepath.Dir(other) != filepath.Dir(path) {
			pkg := tr.file.AST.Name.Name
			if names.others[pkg] == nil {
				names.others[pkg] = make(map[string]goName)
			}
			into = names.others[pkg]
		}
		hasData := make(map[string]bool)
		for _, d := range tr.file.AST.Decls {
			if d, ok := d.(*ast.EnumDecl); ok {
				hasData[d.Name.Name] = d.HasData()
			}
		}
		for name, v := range tr.variants {
			enum, _, _ := strings.Cut(v, ".")
			into[name] = goName{v, hasData[enum]}
		}
	}
	return names
}

// isField reports whether some struct has a field called name.
func (g goNames) isField(name string) bool {
	for _, tr := range g.all {
		found := false
		ast.Inspect(tr.file.AST, func(n ast.Node) bool {
			if s, ok := n.(*ast.StructType); ok && s.Fields != nil {
				for _, f := range s.Fields.List {
					found = found || slices.ContainsFunc(f.Names, func(id *ast.Ident) bool { return id.Name == name })
				}
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}

// usesName reports whether the function around the offset at of the source of tr uses name
// for something, which is not a variant: goty does not write it so.
func (tr *translation) usesName(at int, name string) bool {
	if tr.file == nil || tr.file.AST == nil {
		return false
	}
	pos, uses := tr.file.File.Pos(at), false
	skip := make(map[*ast.Ident]bool) // the names of fields
	for _, d := range tr.file.AST.Decls {
		if f, ok := d.(*ast.FuncDecl); !ok || pos < f.Pos() || f.End() < pos {
			continue
		}
		ast.Inspect(d, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.SelectorExpr:
				skip[n.Sel] = true
			case *ast.KeyValueExpr:
				if id, ok := n.Key.(*ast.Ident); ok {
					skip[id] = true
				}
			case *ast.Ident:
				uses = uses || n.Name == name && !skip[n]
			}
			return !uses
		})
	}
	return uses
}

// A word is a token of some code in Go.
type word struct {
	tok        token.Token
	start, end int
	text       string
}

// wordsOf returns the tokens of text, which can be a part of a file.
func wordsOf(text string) (list []word) {
	fset := token.NewFileSet()
	file := fset.AddFile("", -1, len(text))
	var s scanner.Scanner
	s.Init(file, []byte(text), nil, scanner.ScanComments)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return list
		}
		if tok == token.SEMICOLON && lit != ";" {
			continue // the end of a line
		}
		if lit == "" {
			lit = tok.String()
		}
		at := file.Offset(pos)
		list = append(list, word{tok, at, min(at+len(lit), len(text)), lit})
	}
}

// declaredIn returns the names that words, the code of text, give to variables.
func declaredIn(text string, words []word) map[string]bool {
	declared := make(map[string]bool)
	for i, w := range words {
		if w.tok != token.IDENT || i > 0 && words[i-1].tok == token.PERIOD {
			continue
		}
		// The names after it, such as b in a, b int and in a, b := 1, 2.
		j := i + 1
		for j+1 < len(words) && words[j].tok == token.COMMA && words[j+1].tok == token.IDENT {
			j += 2
		}
		if j == len(words) {
			break
		}
		switch next := words[j]; next.tok {
		case token.DEFINE, token.IDENT, token.FUNC, token.MAP, token.CHAN, token.INTERFACE, token.STRUCT, token.ELLIPSIS:
			declared[w.text] = true
		case token.MUL: // not in a * b
			if next.start > 0 && text[next.start-1] == ' ' && next.end < len(text) && text[next.end] != ' ' {
				declared[w.text] = true
			}
		case token.LBRACK: // not in a[b]
			if next.start > words[j-1].end {
				declared[w.text] = true
			}
		}
		if i > 0 && (words[i-1].tok == token.VAR || words[i-1].tok == token.CONST) {
			declared[w.text] = true
		}
	}
	return declared
}

// inSource returns text, code in Go that goes in a .gty file, with the names of goty. It
// reports whether it has them all: a variant with data, which is a type in Go, has none by
// itself. hides reports whether something in the source has a name where the code goes.
func (g goNames) inSource(text string, hides func(name string) bool) (_ string, ok bool) {
	if len(g.own) == 0 && len(g.others) == 0 {
		return text, true
	}
	words := wordsOf(text)
	var declared map[string]bool
	var b strings.Builder
	ok = true
	last, inCase := 0, false
	for i, w := range words {
		switch w.tok {
		case token.CASE:
			inCase = true
		case token.COLON:
			inCase = false
		}
		if w.tok != token.IDENT {
			continue
		}
		after := func(n int, tok token.Token) bool { return i >= n && words[i-n].tok == tok }
		var v goName
		if after(1, token.PERIOD) {
			if after(2, token.IDENT) && !after(3, token.PERIOD) {
				v = g.others[words[i-2].text][w.text]
			}
		} else if v = g.own[w.text]; v.name != "" {
			if declared == nil {
				declared = declaredIn(text, words)
			}
			isKey := !inCase && i+1 < len(words) && words[i+1].tok == token.COLON
			isLabel := isKey && !after(1, token.LBRACE) && !after(1, token.COMMA)
			if declared[w.text] || isLabel || isKey && g.isField(w.text) || !isKey && hides(w.text) {
				continue
			}
		}
		if v.name != "" {
			ok = ok && !v.isType
			b.WriteString(text[last:w.start] + v.name)
			last = w.end
		}
	}
	return b.String() + text[last:], ok
}

// nameInGoty gives symbol, one of gopls in the workspace, its name in goty if it is a variant
// of an enum, or its data: Shape.Circle and Shape.Circle.r. find returns the translation of a
// .gty file.
func nameInGoty(symbol map[string]any, find func(uri string) *translation, enc encoding) {
	name, _ := symbol["name"].(string)
	loc := object(symbol["location"])
	uri, _ := loc["uri"].(string)
	tr := find(uri)
	if tr == nil {
		return
	}
	parts := strings.Split(name, ".")
	last := len(parts) - 1
	if v := tr.variants[parts[last]]; v != "" {
		parts[last] = v
	} else if last == 0 || tr.variants[parts[last-1]] == "" {
		return
	} else {
		parts[last-1] = tr.variants[parts[last-1]]
		if r, ok := rangeIn(object(loc["range"])); ok {
			if n := tr.nameInOut(r, enc); n != nil {
				parts[last] = string(tr.src[n.src:n.srcEnd])
			}
		}
	}
	symbol["name"] = strings.Join(parts, ".")
}

// A completionPlace is where a completion in a .gty file goes.
type completionPlace struct {
	names goNames
	// qualifier is the name before the dot that is before the word, if there is one, and
	// hasDot reports whether there is a dot.
	qualifier string
	hasDot    bool
	info      *transpile.Types // nil if they are not known
	scope     *types.Scope
	at        token.Pos
	inMessage bool // of a variant of an enum of errors
}

// completionPlace returns where the completions of a request go, or nil if it is not a .gty
// file. all are the translations that gopls has.
func (p *proxy) completionPlace(m message, all map[string]*translation) *completionPlace {
	d, src, at := p.sourceAt(m.Params)
	if d == nil {
		return nil
	}
	place := &completionPlace{names: goNamesIn(all, d.goPath), at: at}
	before := bytes.TrimRightFunc(src.Src[:src.File.Offset(at)], isNameRune)
	if before, place.hasDot = bytes.CutSuffix(before, []byte(".")); place.hasDot {
		start := bytes.TrimRightFunc(before, isNameRune)
		if !bytes.HasSuffix(start, []byte(".")) {
			place.qualifier = string(before[len(start):])
		}
	}
	if _, info, _ := p.typesAt(m.Params); info != nil {
		place.info = info
		place.scope = info.Info.Scopes[src.AST]
		if inner := place.scope.Innermost(at); inner != nil {
			place.scope = inner
		}
		place.inMessage = messageAt(src.AST, info, at) != nil
	}
	return place
}

// hides reports whether label, that of a completion of gopls, is the name in Go of a variant,
// or the receiver of the method that a message is, which goty does not have. kind is what
// gopls says that it is.
func (place *completionPlace) hides(label, kind string) bool {
	if first, _, _ := strings.Cut(label, "."); place.inMessage && !place.hasDot && first == "e" {
		if _, obj := place.scope.LookupParent(first, place.at); obj == nil {
			return true
		}
	}
	if (kind == "2" || kind == "5") && !strings.Contains(label, ".") { // a method, or a field
		return false
	}
	if i := strings.IndexFunc(label, func(r rune) bool { return r != '.' && !isNameRune(r) }); i >= 0 {
		label = label[:i]
	}
	qualifier, name, isQualified := strings.Cut(label, ".")
	switch {
	case !isQualified:
		qualifier, name = place.qualifier, label
	case place.hasDot || strings.Contains(name, "."):
		return false // a field, or a method
	}
	if place.hasDot && qualifier == "" {
		return false
	}
	if place.info != nil {
		first := qualifier
		if first == "" {
			first = name
		}
		_, obj := place.scope.LookupParent(first, place.at)
		if pkg, ok := obj.(*types.PkgName); ok && qualifier != "" {
			obj = pkg.Imported().Scope().Lookup(name)
		}
		if obj != nil {
			return types.VariantOf(obj) != nil
		}
	}
	if qualifier == "" {
		return place.names.own[name].name != ""
	}
	return place.names.others[qualifier][name].name != ""
}

package lsp

import (
	"bytes"
	"go/token"
	"maps"
	"path/filepath"
	"strings"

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
	own    map[string]string            // in a package
	others map[string]map[string]string // in those with each name
}

// goNamesIn returns the names for the file at path. all are the translations that gopls has.
func goNamesIn(all map[string]*translation, path string) goNames {
	names := goNames{make(map[string]string), make(map[string]map[string]string)}
	for other, tr := range all {
		if len(tr.variants) == 0 {
			continue
		}
		if filepath.Dir(other) == filepath.Dir(path) {
			maps.Copy(names.own, tr.variants)
			continue
		}
		pkg := tr.file.AST.Name.Name
		if names.others[pkg] == nil {
			names.others[pkg] = make(map[string]string)
		}
		maps.Copy(names.others[pkg], tr.variants)
	}
	return names
}

// inSource returns text, code in Go that goes in a .gty file, with the names of goty. It
// reports whether it has them all: a variant with data, which is a type in Go, has none by
// itself.
func (g goNames) inSource(text string) (_ string, ok bool) {
	if len(g.own) == 0 && len(g.others) == 0 {
		return text, true
	}
	var b strings.Builder
	ok = true
	before := "" // the name before the last dot
	for i := 0; i < len(text); {
		end := i
		for end < len(text) && isNameByte(text[end]) {
			end++
		}
		if end == i {
			if text[i] != '.' || i == 0 || !isNameByte(text[i-1]) {
				before = ""
			}
			b.WriteByte(text[i])
			i++
			continue
		}
		word := text[i:end]
		name := g.own[word]
		if i > 0 && text[i-1] == '.' {
			name = g.others[before][word]
		}
		if name != "" {
			rest := strings.TrimLeft(text[end:], " \t")
			if strings.HasPrefix(rest, "{") || strings.HasPrefix(rest, "[") {
				ok = false
			}
			word = name
		}
		b.WriteString(word)
		before, i = text[i:end], end
	}
	return b.String(), ok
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
	}
	return place
}

func isNameRune(r rune) bool { return r >= 0x80 || isNameByte(byte(r)) }

// hides reports whether label, that of a completion of gopls, is the name in Go of a variant.
func (place *completionPlace) hides(label string) bool {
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
		return place.names.own[name] != ""
	}
	return place.names.others[qualifier][name] != ""
}

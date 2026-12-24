package lsp

import (
	"encoding/json"
	"go/token"
	"os"
	"regexp"
	"strings"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// What gopls says about an enum is about its translation. goty-lsp puts the
// declaration of the enum in the place of the one of gopls, and leaves the rest:
// the documentation, the methods and the link.

// An enumHover is what goty-lsp knows about the enum, or the variant of one, that
// a hover request is about.
type enumHover struct {
	decl    string // as in the source
	variant string // Level.Debug, if it is one
}

// enumHover returns what to say in the answer to a hover request, or nil if it
// is not about an enum, or goty-lsp does not know its types yet.
func (p *proxy) enumHover(m message) *enumHover {
	d, info, at := p.typesAt(m.Params)
	if info == nil {
		return nil
	}
	src := p.parse(d)
	id := identAt(src.AST, at)
	if id == nil {
		return nil
	}
	obj := info.Info.Uses[id]
	if obj == nil {
		obj = info.Info.Defs[id]
	}
	prefix := ""
	if obj != nil && obj.Pkg() != nil && obj.Pkg() != info.Pkg {
		prefix = obj.Pkg().Name() + "."
	}
	if v := types.VariantOf(obj); v != nil && v.Name() == id.Name {
		text := p.variantSource(v.Decl())
		if c, ok := obj.(*types.Const); ok && v.Decl().Value == nil {
			text = v.Name() + " = " + c.Val().ExactString()
			if attrs := v.Decl().Attrs; attrs != nil {
				text += " " + p.sourceOf(attrs)
			}
		}
		text = prefix + v.Enum().Obj().Name() + "." + text
		return &enumHover{decl: text, variant: v.String()}
	}
	if name, ok := obj.(*types.TypeName); ok && !name.IsAlias() {
		if e := types.EnumOf(name.Type()); e != nil && e.Obj() == name {
			return &enumHover{decl: p.sourceOf(e.Decl())}
		}
	}
	return nil
}

// coalesceHover returns the answer to a hover request about a "??" or a "??=", which says
// when the value is the one on its right, or nil if it is about something else. The code
// does not say by itself that it loses the error of a call.
func (p *proxy) coalesceHover(m message) any {
	d, info, at := p.typesAt(m.Params)
	if info == nil {
		return nil
	}
	src := p.parse(d)
	var found *ast.CoalesceExpr
	var assign *ast.AssignStmt
	ast.Inspect(src.AST, func(n ast.Node) bool {
		if n == nil || found != nil || n.Pos() > at || n.End() < at {
			return false
		}
		if e, ok := n.(*ast.CoalesceExpr); ok && e.OpPos <= at && at < e.OpPos+token.Pos(len("??")) {
			found = e
		}
		if s, ok := n.(*ast.AssignStmt); ok && s.Coalesce && s.TokPos <= at && at < s.TokPos+token.Pos(len("??=")) && len(s.Lhs) == 1 && len(s.Rhs) == 1 {
			assign = s
			found = &ast.CoalesceExpr{X: s.Lhs[0], OpPos: s.TokPos, Y: s.Rhs[0]}
		}
		return true
	})
	if found == nil {
		return nil
	}
	operator := "??"
	left, typ := info.Info.TypeOf(found.X), info.Info.TypeOf(found)
	if assign != nil {
		operator, typ = "??=", left
	}
	if left == nil || typ == nil || typ == types.Typ[types.Invalid] {
		return nil
	}

	var reasons []string
	x := ast.Unparen(found.X)
	try, _ := ast.Unparen(found.Y).(*ast.TryExpr)
	raises := try != nil && info.Info.Raises[try]
	leaves := "" // what the right does, if it has no value
	if raises {
		leaves = "the function returns the error on the right"
	} else if transpile.IsPanicCall(found.Y, info.Info) {
		leaves = "it panics"
	}
	if info.Info.Chains[x] != nil {
		reasons = append(reasons, "there is a nil before a `?.`")
	}
	if value, last := types.Fallible(left); value != nil {
		if types.HasNil(last) && raises {
			reasons = append(reasons, "the call returns an error, which is lost")
		} else if types.HasNil(last) {
			reasons = append(reasons, "the call returns an error, which is lost (a `?` returns it)")
		} else {
			reasons = append(reasons, "the last result of the call is false")
		}
		left = value
	} else if index, ok := x.(*ast.IndexExpr); ok && info.Info.TypeOf(index.X) != nil && types.IsMap(info.Info.TypeOf(index.X)) {
		reasons = append(reasons, "the map does not have the key")
	} else if isOptional(x, info) {
		reasons = append(reasons, "the field is absent")
	}
	if assign != nil && reasons == nil && !types.HasNil(left) {
		return nil // an error
	}
	if types.HasNil(left) {
		reasons = append(reasons, "the value is nil")
	}
	text := newIndexedText(src.Src)
	place := func(pos token.Pos) position { return text.position(src.File.Offset(pos), p.encoding()) }
	name := types.TypeString(typ, func(pkg *types.Package) string {
		if pkg == info.Pkg {
			return ""
		}
		return pkg.Name()
	})
	says := "The value on the left, or the one on the right if " + strings.Join(reasons, ", or if ") + "."
	switch {
	case leaves != "" && assign != nil:
		says = "The left keeps its value. If " + strings.Join(reasons, ", or if ") + ", " + leaves + "."
	case leaves != "":
		says = "The value on the left. If " + strings.Join(reasons, ", or if ") + ", " + leaves + "."
	case assign != nil:
		says = "It assigns the right to the left if " + strings.Join(reasons, ", or if ") + ". Otherwise, the right does not run."
	}
	return map[string]any{
		"contents": map[string]any{
			"kind":  "markdown",
			"value": "```goty\n" + operator + " " + name + "\n```\n\n" + says,
		},
		"range": textRange{place(found.OpPos), place(found.OpPos + token.Pos(len(operator)))},
	}
}

// typesAt returns the open document that a request with a position is about, the
// types of its package, and the position in the source. The types are nil if
// goty-lsp does not know them, because the translation of the document does not
// depend on them or because they are not there yet.
func (p *proxy) typesAt(params json.RawMessage) (*document, *transpile.Types, token.Pos) {
	d, src, at := p.sourceAt(params)
	if d == nil || !p.types.needs(d) {
		return nil, nil, token.NoPos
	}
	info, _ := p.types.info(d)
	if info == nil || info.Info.Scopes[src.AST] == nil {
		return nil, nil, token.NoPos
	}
	return d, &info.Types, at
}

// sourceAt returns the open document that a request with a position is about, if
// it is a .gty file that gopls sees, its source and the position there.
func (p *proxy) sourceAt(params json.RawMessage) (*document, *transpile.Source, token.Pos) {
	var v struct {
		TextDocument struct {
			URI string `json:"uri"`
		} `json:"textDocument"`
		Position position `json:"position"`
	}
	if json.Unmarshal(params, &v) != nil {
		return nil, nil, token.NoPos
	}
	p.mu.Lock()
	d := p.docs[pathFromURI(v.TextDocument.URI)]
	p.mu.Unlock()
	if d == nil || !p.isVirtual(d) {
		return nil, nil, token.NoPos
	}
	src := p.parse(d)
	if src.AST == nil || src.File == nil {
		return nil, nil, token.NoPos
	}
	return d, src, src.File.Pos(offset(src.Src, v.Position, p.encoding()))
}

// sourceOf returns the source of n, a node in some .gty file.
func (p *proxy) sourceOf(n ast.Node) string {
	f := p.types.fset.File(n.Pos())
	if f == nil {
		return ""
	}
	p.mu.Lock()
	d := p.docs[f.Name()]
	p.mu.Unlock()
	var text []byte
	if d == nil {
		text, _ = os.ReadFile(f.Name()) // of another module
	} else if d.parsed != nil && d.parsed.File == f {
		text = d.parsed.Src
	}
	if len(text) != f.Size() {
		return ""
	}
	return string(text[f.Offset(n.Pos()):f.Offset(n.End())])
}

// variantSource returns the source of v, without what gofmt puts before its "=" to align it
// with the others.
func (p *proxy) variantSource(v *ast.Variant) string {
	text := p.sourceOf(v)
	if v.Value == nil || text == "" {
		return text
	}
	end := v.Name.End()
	if v.Params != nil {
		end = v.Params.End()
	}
	return text[:end-v.Pos()] + " = " + text[v.Value.Pos()-v.Pos():]
}

// identAt returns the name that has a position, or ends there, or nil.
func identAt(file *ast.File, at token.Pos) *ast.Ident {
	var found *ast.Ident
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil || found != nil || n.Pos() > at || n.End() < at {
			return false
		}
		if id, ok := n.(*ast.Ident); ok {
			found = id
		}
		return true
	})
	return found
}

var pageOfVariant = regexp.MustCompile("\\[`([^`.]+)\\.[^`]+` on ")

var methodList = regexp.MustCompile("(?s)(?:^|\n\n\n)```go\nfunc \\(.*\n```$")

// describe returns text, what gopls says about the Go code for an enum, in
// Markdown.
func (h *enumHover) describe(text string) string {
	const separator = "\n\n---\n\n"
	parts := strings.Split(text, separator)
	if !strings.HasPrefix(parts[0], "```go\n") || h.decl == "" {
		return text
	}
	parts[0] = "```goty\n" + h.decl + "\n```"
	if h.variant != "" {
		// It has no methods of its own, and its page is the one of its name in Go.
		kept := parts[:1]
		for _, s := range parts[1:] {
			s = pageOfVariant.ReplaceAllString(s, "[`${1}."+h.variant+"` on ")
			if s = methodList.ReplaceAllString(s, ""); s != "" {
				kept = append(kept, s)
			}
		}
		parts = kept
	}
	return strings.Join(parts, separator)
}

// The interfaces that the translation of an enum with data has for its methods
// are in JSON from gopls with other names, or without them in the declaration of
// the enum.
var (
	methodInterface = regexp.MustCompile(transpile.EditorMethod + `([^` + transpile.EditorMethodSep + `]+)` + transpile.EditorMethodSep + `[\pL\p{Nd}_]+`)
	embeddedMethod  = regexp.MustCompile(`(?:\\t|    )+` + transpile.EditorMethod + `[\pL\p{Nd}_]+(?:\[[^\]"]*\])?\\n`)
)

// withoutInterfaces returns data, JSON from gopls, without the names of those
// interfaces.
func withoutInterfaces(data []byte) []byte {
	return methodInterface.ReplaceAll(embeddedMethod.ReplaceAll(data, nil), []byte("$1"))
}

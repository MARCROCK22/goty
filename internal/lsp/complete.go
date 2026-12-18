package lsp

import (
	"bytes"
	"fmt"
	"go/token"
	"strings"

	"goty/internal/syntax/ast"
	"goty/internal/syntax/types"
	"goty/internal/transpile"
)

// The variants of an enum, which gopls does not know, as completions: after the
// name of the enum and a ".", and in the patterns of a match expression, those
// without an arm.

// clientFeatures are what the editor can do with a completion, and what the
// user wants.
type clientFeatures struct {
	snippets     bool
	placeholders bool // gopls's usePlaceholders setting
}

// enumCompletions returns the variants that can be at the position of a
// completion request.
func (p *proxy) enumCompletions(m message) []any {
	d, info, at := p.typesAt(m.Params)
	if info == nil {
		return nil
	}
	src := p.parse(d)
	end := src.File.Offset(at)
	start := end
	for start > 0 && isNameByte(src.Src[start-1]) {
		start--
	}
	for _, g := range src.AST.Comments {
		if g.Pos() < at && at <= g.End() {
			return nil
		}
	}

	e, arm := matchAt(src.AST, at)
	pattern := e != nil && isPatternPlace(e, arm, src, start)
	var enum *types.Enum
	if start > 0 && src.Src[start-1] == '.' {
		enum = enumBefore(src.AST, info, src.File.Pos(start-1))
	} else if pattern {
		if t := info.Info.TypeOf(e.X); t != nil {
			enum = types.EnumOf(t)
		}
	}
	if enum == nil {
		return nil
	}
	covered := make(map[*types.Variant]bool)
	if pattern {
		covered = coveredVariants(e, info, src.File.Pos(start))
	}

	prefix := ""
	if enum.Obj().Pkg() != info.Pkg {
		prefix = enum.Obj().Pkg().Name() + "."
	}
	enc := p.encoding()
	cursor := textRange{positionOf(src.Src, start, enc), positionOf(src.Src, end, enc)}
	var items []any
	for i, v := range enum.Variants() {
		if covered[v] {
			continue
		}
		text, snippet := v.Name(), false
		rest := bytes.TrimLeftFunc(src.Src[end:], func(r rune) bool { return r < 0x80 && isNameByte(byte(r)) })
		if len(v.Params()) > 0 && !bytes.HasPrefix(rest, []byte("(")) {
			text, snippet = p.withData(v, pattern)
		}
		item := map[string]any{
			"label":            v.Name(),
			"kind":             20, // a member of an enum
			"detail":           prefix + enum.Obj().Name() + "." + p.sourceOf(v.Decl()),
			"sortText":         fmt.Sprintf("!%05d", i), // before those of gopls
			"insertTextFormat": 1,
			"textEdit":         textEdit{Range: cursor, NewText: text},
		}
		if snippet {
			item["insertTextFormat"] = 2
		}
		doc := v.Decl().Doc.Text()
		if doc == "" {
			doc = v.Decl().Comment.Text()
		}
		if doc = strings.TrimSpace(doc); doc != "" {
			item["documentation"] = doc
		}
		items = append(items, item)
	}
	return items
}

// withData returns the text to insert for a variant with data, in a pattern or
// in an expression, and whether it is a snippet.
func (p *proxy) withData(v *types.Variant, pattern bool) (text string, snippet bool) {
	switch {
	case !p.features.snippets && pattern:
		return v.Pattern(), false
	case !p.features.snippets:
		return v.Name(), false
	case !pattern && !p.features.placeholders:
		return v.Name() + "($1)", true
	}
	var data []string
	for i, name := range v.Params() {
		data = append(data, fmt.Sprintf("${%d:%s}", i+1, name))
	}
	return v.Name() + "(" + strings.Join(data, ", ") + ")", true
}

// enumBefore returns the enum whose name is before the "." at dot, or nil.
func enumBefore(file *ast.File, info *transpile.Types, dot token.Pos) *types.Enum {
	var enum *types.Enum
	ast.Inspect(file, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.X.End() == dot {
			if tv, ok := info.Info.Types[sel.X]; ok && tv.IsType() {
				enum = types.EnumOf(tv.Type)
			}
		}
		return enum == nil
	})
	return enum
}

// matchAt returns the innermost match expression that has at in its braces, and
// its arm that has it, if there is one.
func matchAt(file *ast.File, at token.Pos) (e *ast.MatchExpr, arm *ast.Arm) {
	ast.Inspect(file, func(n ast.Node) bool {
		if m, ok := n.(*ast.MatchExpr); ok && m.Lbrace.IsValid() && m.Lbrace < at && (at <= m.Rbrace || !m.Rbrace.IsValid()) {
			e, arm = m, nil
			for _, a := range m.Arms {
				if a.Pos() <= at && at <= a.End() {
					arm = a
				}
			}
		}
		return true
	})
	return e, arm
}

// isPatternPlace reports whether a pattern of e, which can be in arm, can begin
// at the offset start of the source.
func isPatternPlace(e *ast.MatchExpr, arm *ast.Arm, src *transpile.Source, start int) bool {
	at := src.File.Pos(start)
	if arm != nil {
		end := arm.Arrow
		if arm.If.IsValid() {
			end = arm.If
		}
		if end.IsValid() && at >= end {
			return false
		}
		for _, p := range arm.Patterns {
			if call, ok := p.(*ast.CallExpr); ok && at > call.Fun.End() && at <= call.End() {
				return false // the name of a variable
			}
		}
		if end.IsValid() {
			return true
		}
	}
	before := bytes.TrimRight(src.Src[:start], " \t\r")
	if len(before) > 0 && before[len(before)-1] == '.' { // after the name of the enum
		return arm != nil
	}
	return len(before) == 0 || strings.ContainsRune("{,;\n", rune(before[len(before)-1]))
}

// coveredVariants returns the variants that the patterns of e have, but for the
// one at at and those with a guard.
func coveredVariants(e *ast.MatchExpr, info *transpile.Types, at token.Pos) map[*types.Variant]bool {
	covered := make(map[*types.Variant]bool)
	for _, a := range e.Arms {
		for _, p := range a.Patterns {
			if known := info.Info.Patterns[p]; a.Guard == nil && known != nil && (at < p.Pos() || p.End() < at) {
				covered[known.Variant] = true
			}
		}
	}
	return covered
}

// addCompletions returns result, that of gopls for a completion request, with
// items before its own.
func addCompletions(result any, items []any) any {
	if len(items) == 0 {
		return result
	}
	obj := object(result)
	list, _ := result.([]any)
	if obj != nil {
		list, _ = obj["items"].([]any)
	}
	for _, item := range list {
		delete(object(item), "preselect") // the first one of ours is better
	}
	list = append(items, list...)
	switch {
	case obj != nil:
		obj["items"] = list
		return obj
	case result != nil:
		return list
	}
	return map[string]any{"isIncomplete": false, "items": list}
}

package lsp

import (
	"encoding/json"
	"slices"

	"github.com/MARCROCK22/goty/internal/syntax/ast"
)

// enumSymbols returns list, the symbols that gopls finds in the document, mapped
// to the source, with the enums that the source declares in the place of their
// translation, and with the methods of enums with data, which are not methods in
// the translation.
func (t *translation) enumSymbols(list []any, enc encoding) []any {
	if t.file == nil || len(list) > 0 && object(list[0])["selectionRange"] == nil {
		return list // the old form, without the symbols in others
	}
	text := func(n ast.Node) string {
		return string(t.src[t.file.File.Offset(n.Pos()):t.file.File.Offset(n.End())])
	}
	rangeOf := func(n ast.Node) textRange {
		start, _ := shift(t.file.File.Offset(n.Pos()), t.head, t.tail, len(t.src), len(t.text.text))
		end, _ := shift(t.file.File.Offset(n.End()), t.head, t.tail, len(t.src), len(t.text.text))
		return t.rangeOf(start, end, enc)
	}
	symbol := func(name, detail string, kind int, n ast.Node, id *ast.Ident) map[string]any {
		s := map[string]any{"name": name, "kind": kind, "range": rangeOf(n), "selectionRange": rangeOf(id)}
		if detail != "" {
			s["detail"] = detail
		}
		return s
	}
	const kindEnum, kindEnumMember, kindMethod = 10, 22, 6

	start := func(s any) position {
		switch r := object(s)["range"].(type) {
		case textRange:
			return r.Start
		case map[string]any:
			r2, _ := rangeIn(r)
			return r2.Start
		}
		return position{}
	}
	found := make(map[position]bool) // the names of the symbols
	for _, s := range list {
		r, _ := rangeIn(object(object(s)["selectionRange"]))
		found[r.Start] = true
	}
	var own []any
	for _, d := range t.file.AST.Decls {
		switch d := d.(type) {
		case *ast.EnumDecl:
			whole := rangeOf(d)
			list = slices.DeleteFunc(list, func(s any) bool {
				at := start(s)
				return !before(at, whole.Start) && before(at, whole.End)
			})
			variants := []any{}
			for _, v := range d.Variants {
				detail := ""
				if v.Params != nil {
					detail = text(v.Params)
				} else if v.Value != nil {
					detail = "= " + text(v.Value)
				}
				variants = append(variants, symbol(v.Name.Name, detail, kindEnumMember, v, v.Name))
			}
			s := symbol(d.Name.Name, "enum", kindEnum, d, d.Name)
			s["children"] = variants
			own = append(own, s)
		case *ast.FuncDecl:
			if d.Recv == nil || len(d.Recv.List) != 1 || d.Name.Name == "_" || found[rangeOf(d.Name).Start] {
				continue
			}
			detail := "func" + string(t.src[t.file.File.Offset(d.Type.Params.Pos()):t.file.File.Offset(d.Type.End())])
			own = append(own, symbol("("+text(d.Recv.List[0].Type)+")."+d.Name.Name, detail, kindMethod, d, d.Name))
		}
	}
	if own == nil {
		return list
	}
	list = append(list, own...)
	slices.SortStableFunc(list, func(a, b any) int {
		switch a, b := start(a), start(b); {
		case before(a, b):
			return -1
		case before(b, a):
			return 1
		}
		return 0
	})
	return list
}

// isNull reports whether v, JSON, is nothing.
func isNull(v json.RawMessage) bool { return len(v) == 0 || string(v) == "null" }

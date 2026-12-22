package lsp

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/syntax/scanner"
	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// Diagnostics of documents with syntax of goty.
//
// gopls has a valid translation of them even when the code is not, so goty-lsp
// reports the syntax errors. If the translation depends on types, it reports the
// type errors too: it has had to type-check the package as it is, while gopls
// would talk about the variables that the translation adds. The rest, such as
// what the analyzers find, comes from gopls. The messages look like gopls's, so
// that its quick fixes work with them.

// A diagnostic is an LSP diagnostic.
type diagnostic struct {
	Range           textRange            `json:"range"`
	Severity        int                  `json:"severity"`
	Code            string               `json:"code,omitempty"`
	CodeDescription *codeDescription     `json:"codeDescription,omitempty"`
	Source          string               `json:"source"`
	Message         string               `json:"message"`
	Tags            []int                `json:"tags,omitempty"`
	Related         []relatedInformation `json:"relatedInformation,omitempty"`
}

type codeDescription struct {
	Href string `json:"href"`
}

type relatedInformation struct {
	Location location `json:"location"`
	Message  string   `json:"message"`
}

type location struct {
	URI   string    `json:"uri"`
	Range textRange `json:"range"`
}

const (
	severityError   = 1
	severityWarning = 2
	severityHint    = 4

	tagUnnecessary = 1
)

// ownDiagnostics returns what goty-lsp finds in the document of src: info is
// what the type checker says of its package, if its translation depends on it,
// and problems are the ones of the translation.
func (p *proxy) ownDiagnostics(src *transpile.Source, info *load.Info, problems scanner.ErrorList, loadErr error, enc encoding) []diagnostic {
	text := newIndexedText(src.Src)
	at := func(off int) textRange {
		pos := text.position(off, enc)
		return textRange{pos, pos}
	}
	var list scanner.ErrorList
	if errors.As(src.Err, &list) && len(list) > 0 {
		// The first one is likely the cause of the others, and of the type
		// errors.
		return []diagnostic{{Range: at(list[0].Pos.Offset), Severity: severityError, Source: "syntax", Message: list[0].Msg}}
	}

	var diags []diagnostic
	if loadErr != nil {
		msg, _, _ := strings.Cut(loadErr.Error(), "\n")
		name := src.File.Offset(src.AST.Name.Pos())
		diags = append(diags, diagnostic{
			Range:    textRange{text.position(name, enc), text.position(name+len(src.AST.Name.Name), enc)},
			Severity: severityWarning,
			Source:   "goty",
			Message:  "goty cannot find the types in the package: " + msg,
		})
	}
	for _, e := range problems {
		end := operandEnd(src.Src, e.Pos.Offset)
		diags = append(diags, diagnostic{
			Range:    textRange{text.position(e.Pos.Offset, enc), text.position(end, enc)},
			Severity: severityError,
			Source:   "goty",
			Message:  e.Msg,
		})
	}
	if info != nil {
		diags = append(diags, p.typeErrors(src, info.TypeErrors, enc)...)
	}
	return diags
}

// typeErrors returns the type errors in the file src, among those of its
// package, as gopls shows them.
func (p *proxy) typeErrors(src *transpile.Source, errs []types.Error, enc encoding) []diagnostic {
	var diags []diagnostic
	for len(errs) > 0 {
		// An error can come with others that say more of it.
		n := 1
		for n < len(errs) && strings.HasPrefix(errs[n].Msg, "\t") {
			n++
		}
		related := errs[:n]
		errs = errs[n:]
		for i, e := range related {
			start, end := e.Start(), e.End()
			code := e.Code()
			if !start.IsValid() || !end.IsValid() {
				start, end, code = e.Pos, e.Pos, ""
			}
			if p.types.fset.File(start) != src.File {
				continue
			}
			if code == "BrokenImport" {
				continue // gopls's says why, and has a quick fix
			}
			d := diagnostic{
				Range:    p.rangeInFile(start, end, enc),
				Severity: severityError,
				Source:   "compiler",
				Message:  related[0].Msg,
				Code:     code,
			}
			if code != "" {
				d.CodeDescription = &codeDescription{"https://pkg.go.dev/golang.org/x/tools/internal/typesinternal#" + code}
			}
			if code == "UnusedVar" || code == "UnusedImport" {
				d.Tags = []int{tagUnnecessary}
			}
			others := related[:1]
			if i == 0 {
				others = related[1:]
			} else {
				d.Message += " (see details)"
			}
			for _, o := range others {
				if f := p.types.fset.File(o.Pos); f != nil {
					info := relatedInformation{
						Location: location{uriFromPath(f.Name()), p.rangeInFile(o.Pos, o.Pos, enc)},
					}
					if i == 0 {
						info.Message = strings.TrimPrefix(o.Msg, "\t")
					}
					d.Related = append(d.Related, info)
				}
			}
			diags = append(diags, d)
		}
	}
	return diags
}

// rangeInFile returns the range from start to end in their file. If they are
// the same, it is that of the operand that starts there.
func (p *proxy) rangeInFile(start, end token.Pos, enc encoding) textRange {
	f := p.types.fset.File(start)
	text, err := p.types.read(f.Name())
	if err != nil {
		return textRange{}
	}
	a, b := f.Offset(start), f.Offset(end)
	if a == b {
		b = operandEnd(text, a)
	}
	return textRange{positionOf(text, a, enc), positionOf(text, b, enc)}
}

// operandEnd returns the end of what starts at the offset off of text, an
// operand of an expression: the first token and what is next to it, as gopls
// has it.
func operandEnd(text []byte, off int) int {
	if off >= len(text) {
		return len(text)
	}
	rest := text[off:]
	fset := token.NewFileSet()
	f := fset.AddFile("", -1, len(rest))
	var s scanner.Scanner
	s.Init(f, rest, nil, scanner.ScanComments)
	end := 0
	pos, tok, lit := s.Scan()
	for s.OpensValue() || s.ValueLevel() > 0 && tok != token.EOF { // a string with values
		pos, tok, lit = s.Scan()
	}
	if tok != token.SEMICOLON && tok != token.EOF {
		end = min(f.Offset(pos)+len(lit), len(rest))
	}
	if n := bytes.IndexAny(rest[end:], " \n,():;[]+-*/"); n > 0 && (end == 0 || rest[end] != '}') { // in a string, the value ends there
		end += n
	}
	return off + end
}

// diagnostics returns the diagnostics of the document for the editor: those of
// gopls that are about the source, with w mapping their positions, and
// goty-lsp's own.
func (t *translation) diagnostics(w *mapper, list []any) []any {
	out := make([]any, 0, len(list)+len(t.own))
	for _, v := range list {
		d := object(v)
		source, _ := d["source"].(string)
		msg, _ := d["message"].(string)
		compiler := source == "compiler"
		badImport := strings.HasPrefix(msg, "could not import ")
		if source == "syntax" || compiler && (t.broken || t.typed && !badImport) {
			continue // the translation's
		}
		r, ok := rangeIn(object(d["range"]))
		if !ok {
			continue
		}
		if _, exact := t.toText(textRange{r.Start, r.Start}, w.enc); !exact && !compiler {
			continue // about what the translation adds
		}
		if t.isSprintfAdvice(msg, r, w.enc) || t.isVariantAdvice(source, r, w.enc) {
			continue
		}
		w.object(d, t)
		d["message"] = t.describe(msg)
		out = append(out, d)
	}
	for _, d := range t.own {
		out = append(out, d)
	}
	start := func(v any) position {
		if d, ok := v.(diagnostic); ok {
			return d.Range.Start
		}
		r, _ := rangeIn(object(object(v)["range"]))
		return r.Start
	}
	slices.SortStableFunc(out, func(a, b any) int {
		x, y := start(a), start(b)
		return cmp.Or(cmp.Compare(x.Line, y.Line), cmp.Compare(x.Character, y.Character))
	})
	seen := make(map[string]bool)
	return slices.DeleteFunc(out, func(d any) bool {
		data, _ := json.Marshal(d)
		again := seen[string(data)]
		seen[string(data)] = true
		return again
	})
}

// isVariantAdvice reports whether a diagnostic of gopls for the range r of its text, from
// source, asks to declare whether the errors of a type are its values or pointers to them,
// where the type is that of a variant of an enum: they are always its values.
func (t *translation) isVariantAdvice(source string, r textRange, enc encoding) bool {
	return source == "ptrtoerror" && t.variants[string(t.out.text[t.out.offset(r.Start, enc):t.out.offset(r.End, enc)])] != ""
}

// passDiagnostics sends the editor body, a publishDiagnostics notification of
// gopls with parameters params.
func (p *proxy) passDiagnostics(params json.RawMessage, body []byte) error {
	p.publishing.Lock()
	defer p.publishing.Unlock()
	if body = p.mapDiagnostics(params, p.filterClosed(body, params)); body == nil {
		return nil
	}
	return p.client.write(p.toClient.rewrite(body))
}

// publish sends the editor the diagnostics of d, after goty-lsp's own have
// changed and gopls's have not.
func (p *proxy) publish(d *document) error {
	p.mu.Lock()
	params := d.fromGopls
	p.mu.Unlock()
	if params == nil {
		params, _ = json.Marshal(map[string]any{"uri": uriFromPath(d.goPath), "version": d.version, "diagnostics": []any{}})
	}
	body, err := json.Marshal(notification("textDocument/publishDiagnostics", params))
	if err != nil {
		return err
	}
	return p.passDiagnostics(params, body)
}

// mapDiagnostics returns body, a publishDiagnostics notification of gopls, as
// the editor must get it, or nil if it must not.
func (p *proxy) mapDiagnostics(original json.RawMessage, body []byte) []byte {
	p.mu.Lock()
	all, enc := p.translations, p.enc
	p.mu.Unlock()
	if len(all) == 0 {
		return body
	}
	v, ok := decode(body)
	msg := object(v)
	params := object(msg["params"])
	uri, _ := params["uri"].(string)
	if !ok || uri == "" {
		return body
	}
	path := pathFromURI(uri)
	tr := all[path]
	if tr != nil {
		version, _ := params["version"].(json.Number)
		if n, _ := version.Int64(); int32(n) != tr.version {
			// gopls sends those of the version that the editor has next.
			return nil
		}
		p.mu.Lock()
		if d := p.virtual[path]; d != nil {
			d.fromGopls = original
		}
		p.mu.Unlock()
	}
	w := &mapper{enc: enc, find: func(uri string) *translation { return all[pathFromURI(uri)] }, toText: true}
	list, _ := params["diagnostics"].([]any)
	if tr != nil {
		params["diagnostics"] = tr.diagnostics(w, list)
	} else {
		params["diagnostics"] = w.list(list, nil) // they can point at other files
	}
	return encode(msg, body)
}

// conflict returns the diagnostic of a document that has a rival.
func conflict(d *document) diagnostic {
	return diagnostic{
		Severity: severityError,
		Source:   "goty",
		Message:  fmt.Sprintf("both %s and %s exist; remove one of them", filepath.Base(d.goty), filepath.Base(d.rival)),
	}
}

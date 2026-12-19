package lsp

import (
	"bytes"
	"encoding/json"
	"go/token"
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/syntax/types"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// A mapTest is a translation to map messages with. In the messages, its ranges
// are the places of texts that the source and the translation have once.
type mapTest struct {
	t  *testing.T
	tr *translation
}

const mapSource = `package m

import "fmt"

func f(ok bool, é int) {
	var x int = if ok { a() } else { é + 2 }
	fmt.Println(x, é)
}
`

func newMapTest(t *testing.T, src string) *mapTest {
	parsed := transpile.Parse(token.NewFileSet(), "/w/x.gty", []byte(src))
	res, err := parsed.Translate(transpile.Editor, &transpile.Types{Info: new(types.Info)}) // nothing known
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(res.Go, []byte(src)) {
		t.Fatal("the translation is a copy")
	}
	tr := newTranslation([]byte(src), []byte(src), res.Go, res.Map)
	tr.file, tr.marks = parsed, res.Marks
	return &mapTest{t, tr}
}

func (mt *mapTest) rangeOf(text []byte, s string) textRange {
	mt.t.Helper()
	if n := bytes.Count(text, []byte(s)); n != 1 {
		mt.t.Fatalf("%q is %d times in\n%s", s, n, text)
	}
	i := bytes.Index(text, []byte(s))
	return textRange{positionOf(text, i, utf16Enc), positionOf(text, i+len(s), utf16Enc)}
}

// src returns the range of s in the source, and out that in the translation.
func (mt *mapTest) src(s string) textRange { mt.t.Helper(); return mt.rangeOf(mt.tr.text.text, s) }
func (mt *mapTest) out(s string) textRange { mt.t.Helper(); return mt.rangeOf(mt.tr.out.text, s) }

// result maps the result of a request about the document, or any.
func (mt *mapTest) result(method string, exact bool, result any) (any, error) {
	mt.t.Helper()
	data, err := json.Marshal(result)
	if err != nil {
		mt.t.Fatal(err)
	}
	v, ok := decode(data)
	if !ok {
		mt.t.Fatalf("cannot decode %s", data)
	}
	q := &pending{method: method, tr: mt.tr, exact: exact, all: map[string]*translation{filepath.FromSlash("/w/x.go"): mt.tr}}
	v, err = q.mapResult(v, utf16Enc)
	return normalize(v), err
}

func (mt *mapTest) check(name string, got any, want any) {
	mt.t.Helper()
	if want := normalize(want); !reflect.DeepEqual(got, want) {
		mt.t.Errorf("%s:\n got %v\nwant %v", name, got, want)
	}
}

const (
	virtualURI = "file:///w/x.go"
	otherURI   = "file:///w/other.go"
)

func TestMapResult(t *testing.T) {
	mt := newMapTest(t, mapSource)
	t.Logf("%s", mt.tr.out.text)
	loc := func(uri string, r any) obj { return obj{"uri": uri, "range": r} }
	added := mt.out("var x int; ") // what the translation adds
	added.Start.Character += len("var x int")
	far := rng(90, 3, 90, 8) // no place of the document

	for _, tt := range []struct {
		name, method string
		result, want any
	}{
		{"locations", "textDocument/references",
			[]obj{loc(virtualURI, mt.out("a()")), loc(otherURI, far), loc(virtualURI, added), loc(virtualURI, mt.out("a()"))},
			[]obj{loc(virtualURI, mt.src("a()")), loc(otherURI, far)}},
		{"location links", "textDocument/definition",
			[]obj{{"originSelectionRange": mt.out("a()"), "targetUri": otherURI, "targetRange": far, "targetSelectionRange": far},
				{"targetUri": virtualURI, "targetRange": mt.out("é + 2"), "targetSelectionRange": mt.out("+ 2")}},
			[]obj{{"originSelectionRange": mt.src("a()"), "targetUri": otherURI, "targetRange": far, "targetSelectionRange": far},
				{"targetUri": virtualURI, "targetRange": mt.src("é + 2"), "targetSelectionRange": mt.src("+ 2")}}},
		{"hover", "textDocument/hover",
			obj{"contents": "text", "range": mt.out("fmt.Println")},
			obj{"contents": "text", "range": mt.src("fmt.Println")}},
		{"hover on added code", "textDocument/hover",
			obj{"contents": "text", "range": added}, obj{"contents": "text"}},
		{"prepareRename", "textDocument/prepareRename",
			obj{"range": mt.out("Println"), "placeholder": "Println"}, obj{"range": mt.src("Println"), "placeholder": "Println"}},
		{"symbols", "textDocument/documentSymbol",
			[]obj{{"name": "f", "range": mt.out(string(mt.tr.out.text[strings.Index(mapSource, "func"):])), "selectionRange": mt.out("f(ok"),
				"children": []obj{{"name": "none", "range": added, "selectionRange": added}}}},
			[]obj{{"name": "f", "range": mt.src(mapSource[strings.Index(mapSource, "func"):]), "selectionRange": mt.src("f(ok"), "children": []obj{}}}},
		{"calls", "callHierarchy/incomingCalls",
			[]obj{{"from": obj{"uri": otherURI, "range": far, "selectionRange": far}, "fromRanges": []textRange{mt.out("Println")}},
				{"from": obj{"uri": virtualURI, "range": mt.out("f(ok"), "selectionRange": mt.out("f(ok")}, "fromRanges": []textRange{mt.out("Println")}}},
			[]obj{{"from": obj{"uri": otherURI, "range": far, "selectionRange": far}, "fromRanges": []textRange{mt.out("Println")}},
				{"from": obj{"uri": virtualURI, "range": mt.src("f(ok"), "selectionRange": mt.src("f(ok")}, "fromRanges": []textRange{mt.src("Println")}}}},
		{"inlay hints", "textDocument/inlayHint",
			[]obj{{"position": mt.out("a()").Start, "label": []obj{{"value": "x"}, {"value": "y", "location": loc(virtualURI, added)}}}, {"position": mt.out("x int;").End, "label": "gone"}},
			[]obj{{"position": mt.src("a()").Start, "label": []obj{{"value": "x"}, {"value": "y"}}}}},
		{"folding ranges", "textDocument/foldingRange",
			[]obj{{"startLine": 4, "startCharacter": 24, "endLine": 7, "endCharacter": 0}, {"startLine": 5, "endLine": 5}},
			[]obj{{"startLine": 4, "startCharacter": 24, "endLine": 7, "endCharacter": 0}}},
		{"completion", "textDocument/completion",
			obj{"isIncomplete": true, "itemDefaults": obj{"editRange": mt.out("2 }")}, "items": []obj{
				{"label": "abs", "textEdit": obj{"range": mt.out("a()"), "newText": "abs"}, "data": mt.out("a()")},
				{"label": "abs", "textEdit": obj{"insert": mt.out("a()"), "replace": mt.out("a()"), "newText": "abs"}},
				{"label": "gotyTmp1"},
				{"label": "other", "textEdit": obj{"range": added, "newText": "abs"}}}},
			obj{"isIncomplete": true, "itemDefaults": obj{"editRange": mt.src("2 }")}, "items": []obj{
				{"label": "abs", "textEdit": obj{"range": mt.src("a()"), "newText": "abs"}, "data": mt.out("a()")},
				{"label": "abs", "textEdit": obj{"insert": mt.src("a()"), "replace": mt.src("a()"), "newText": "abs"}}}}},
		{"completion in a list", "textDocument/completion",
			[]obj{{"label": "abs", "textEdit": obj{"range": mt.out("a()"), "newText": "abs"}}},
			[]obj{{"label": "abs", "textEdit": obj{"range": mt.src("a()"), "newText": "abs"}}}},
		{"code actions", "textDocument/codeAction",
			[]obj{{"title": "good", "diagnostics": []obj{{"range": mt.out("a()"), "data": added}}, "edit": obj{"changes": obj{virtualURI: []obj{{"range": mt.out("a()"), "newText": "b()"}}}}},
				{"title": "bad", "edit": obj{"changes": obj{virtualURI: []obj{{"range": added, "newText": "b()"}}}}},
				{"title": "command", "command": obj{"arguments": []obj{loc(virtualURI, added)}}}},
			[]obj{{"title": "good", "diagnostics": []obj{{"range": mt.src("a()"), "data": added}}, "edit": obj{"changes": obj{virtualURI: []obj{{"range": mt.src("a()"), "newText": "b()"}}}}},
				{"title": "command", "command": obj{"arguments": []obj{loc(virtualURI, added)}}}}},
		{"rename", "textDocument/rename",
			obj{"documentChanges": []obj{{"textDocument": obj{"uri": virtualURI, "version": 3}, "edits": []obj{
				{"range": mt.out("Println"), "newText": "Print"}, {"range": added, "newText": "Print"}}}}},
			obj{"documentChanges": []obj{{"textDocument": obj{"uri": virtualURI, "version": 3}, "edits": []obj{
				{"range": mt.src("Println"), "newText": "Print"}}}}}},
		{"package symbols", "workspace/executeCommand",
			obj{"Files": []string{otherURI, virtualURI}, "Symbols": []obj{
				{"name": "o", "range": far, "selectionRange": far},
				{"name": "f", "file": 1, "range": mt.out("f(ok"), "selectionRange": mt.out("f(ok"), "children": []obj{{"range": mt.out("a()"), "file": 1}}}}},
			obj{"Files": []string{otherURI, virtualURI}, "Symbols": []obj{
				{"name": "o", "range": far, "selectionRange": far},
				{"name": "f", "file": 1, "range": mt.src("f(ok"), "selectionRange": mt.src("f(ok"), "children": []obj{{"range": mt.src("a()"), "file": 1}}}}}},
	} {
		got, err := mt.result(tt.method, true, tt.result)
		if err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		mt.check(tt.name, got, tt.want)
	}

	// Edits of the code that the translation adds.
	after := mt.out("if ok").Start
	for name, e := range map[string]obj{
		"added code":                       {"range": added, "newText": "y"},
		"before added code":                {"range": textRange{added.Start, added.Start}, "newText": "y := 1; "},
		"after added code":                 {"range": textRange{after, after}, "newText": "y := 1; "},
		"added and copied code":            {"range": mt.out("if ok { x = a()"), "newText": "y"},
		"text with added names":            {"range": mt.out("a()"), "newText": "gotyTmp1"},
		"code that the translation splits": {"range": mt.out("x int; if ok"), "newText": "y"},
	} {
		if _, err := mt.result("codeAction/resolve", true, obj{"edit": obj{"changes": obj{virtualURI: []obj{e}}}}); err == nil {
			t.Errorf("an edit of %s is not an error", name)
		}
	}

	// Actions about the code that the translation adds.
	got, _ := mt.result("textDocument/codeAction", false, []obj{{"title": "invert if", "kind": "refactor.rewrite"}, {"title": "doc", "kind": "source.doc"}})
	mt.check("actions on added code", got, []obj{{"title": "doc", "kind": "source.doc"}})
}

func TestMapSemanticTokens(t *testing.T) {
	mt := newMapTest(t, mapSource)
	encodeTokens := func(ranges ...textRange) []any {
		var data []any
		var at position
		for _, r := range ranges {
			line, char := r.Start.Line-at.Line, r.Start.Character
			if line == 0 {
				char -= at.Character
			}
			data = append(data, line, char, r.End.Character-r.Start.Character, 1, 0)
			at = r.Start
		}
		return data
	}
	added := mt.out("; if")
	got, _ := mt.result("textDocument/semanticTokens/full", true, obj{
		"data": encodeTokens(mt.out("package"), added, mt.out("a()"), mt.out("é + 2"), mt.out("Println"))})
	mt.check("tokens", got, obj{"data": encodeTokens(mt.src("package"), mt.src("a()"), mt.src("é + 2"), mt.src("Println"))})
}

// TestMapStale checks a translation of another text than the document's, the
// last one that goty could translate.
func TestMapStale(t *testing.T) {
	mt := newMapTest(t, mapSource)
	text := strings.Replace(mapSource, "a()", "other(1", 1)
	mt.tr = newTranslation([]byte(text), []byte(mapSource), mt.tr.out.text, mt.tr.m)
	for _, s := range []string{"f(ok", "é + 2", "Println"} {
		if got, exact := mt.tr.toText(mt.out(s), utf16Enc); got != mt.src(s) || !exact {
			t.Errorf("%s: %v %v, want %v", s, got, exact, mt.src(s))
		}
		if got, exact := mt.tr.toOut(mt.src(s), utf16Enc); got != mt.out(s) || !exact {
			t.Errorf("%s: %v %v, want %v", s, got, exact, mt.out(s))
		}
	}
	if r, exact := mt.tr.toText(mt.out("()"), utf16Enc); exact {
		t.Errorf("the text that changed has an exact place, %v", r)
	}
}

// TestMapPositions checks that a position that is in the translation goes there
// and back.
func TestMapPositions(t *testing.T) {
	mt := newMapTest(t, mapSource)
	exact := 0
	for off := range len(mapSource) + 1 {
		pos := mt.tr.text.position(off, utf16Enc)
		out, ok := mt.tr.toOut(textRange{pos, pos}, utf16Enc)
		if !ok {
			continue
		}
		exact++
		if back, ok := mt.tr.toText(out, utf16Enc); !ok || back.Start != pos {
			t.Errorf("position %v goes to %v and back to %v", pos, out.Start, back.Start)
		}
	}
	if exact < len(mapSource)*9/10 {
		t.Errorf("only %d of %d positions are in the translation", exact, len(mapSource))
	}
}

func TestDescribe(t *testing.T) {
	long := strings.Repeat("long", 20)
	mt := newMapTest(t, "package m\n\nfunc f(ok bool) {\n\tg(if ok { 1 } else { 2 }, if ok { "+long+" } else { 2 })\n}\n")
	for msg, want := range map[string]string{
		"cannot use gotyTmp1 (variable) as x": "cannot use if ok { 1 } else { 2 } (variable) as x",
		"gotyTmp2 and gotyTmp1 differ":        "expression and if ok { 1 } else { 2 } differ",
		"gotyTmp9 is not here":                "gotyTmp9 is not here",
		"nothing":                             "nothing",
	} {
		if got := mt.tr.describe(msg); got != want {
			t.Errorf("%q: %q, want %q", msg, got, want)
		}
	}
}

// TestIndexedText checks an indexedText against the functions that it stands
// for.
func TestIndexedText(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	runes := []string{"a", "b", "\n", "\n", "\t", "é", "𝒳", "\xff"}
	for range 300 {
		var b strings.Builder
		for range rnd.IntN(30) {
			b.WriteString(runes[rnd.IntN(len(runes))])
		}
		text := []byte(b.String())
		d := newIndexedText(text)
		for _, enc := range []encoding{utf8Enc, utf16Enc, utf32Enc} {
			for off := range len(text) + 1 {
				if got, want := d.position(off, enc), positionOf(text, off, enc); got != want {
					t.Fatalf("position of %d in %q: %v, want %v", off, text, got, want)
				}
			}
			for line := range 6 {
				for char := range 8 {
					pos := position{line, char}
					if got, want := d.offset(pos, enc), offset(text, pos, enc); got != want {
						t.Fatalf("offset of %v in %q: %d, want %d", pos, text, got, want)
					}
				}
			}
		}
	}
}

// FuzzMapResult maps any result of gopls: goty-lsp must not fail.
func FuzzMapResult(f *testing.F) {
	mt := newMapTest(&testing.T{}, mapSource)
	methods := []string{"textDocument/semanticTokens/full", "textDocument/selectionRange", "textDocument/hover", "textDocument/completion",
		"textDocument/codeAction", "workspace/executeCommand", "textDocument/diagnostic", "textDocument/rename", "textDocument/references"}
	for _, seed := range []string{
		`{"data":[0,0,7,1,0,5,1,3,2,0]}`,
		`[{"range":{"start":{"line":5,"character":1},"end":{"line":5,"character":9}},"parent":{"range":{"start":{"line":0,"character":0},"end":{"line":9,"character":9}}}}]`,
		`{"isIncomplete":true,"items":[{"label":"a","textEdit":{"range":{"start":{"line":5,"character":1},"end":{"line":5,"character":9}},"newText":"b"}}]}`,
		`[{"kind":"source","edit":{"changes":{"file:///w/x.go":[{"range":{"start":{"line":5,"character":1},"end":{"line":5,"character":1}},"newText":"b"}]}}}]`,
		`{"items":[{"label":"b","kind":9,"textEdit":{"range":{"start":{"line":5,"character":1},"end":{"line":5,"character":9}},"newText":"b"},"additionalTextEdits":[{"range":{"start":{"line":5,"character":0},"end":{"line":5,"character":1}},"newText":""},{"range":{"start":{"line":0,"character":9},"end":{"line":0,"character":9}},"newText":"\n\nimport \"b\""},{"range":{"start":{"line":4,"character":0},"end":{"line":4,"character":0}},"newText":"\n"},{"range":{"start":{"line":5,"character":1},"end":{"line":5,"character":1}},"newText":"&"}]}]}`,
		`[{"kind":"source","edit":{"documentChanges":[{"textDocument":{"uri":"file:///w/x.go"},"edits":[{"range":{"start":{"line":0,"character":9},"end":{"line":0,"character":9}},"newText":"; import \"b\""},{"range":{"start":{"line":5,"character":1},"end":{"line":6,"character":1}},"newText":"b"}]}]}}]`,
		`{"Files":["file:///w/x.go"],"Symbols":[{"file":0,"range":{"start":{"line":5,"character":1},"end":{"line":5,"character":1}},"children":[{"file":7}]}]}`,
		`{"items":[{"range":{"start":{"line":5,"character":1},"end":{"line":5,"character":1}},"source":"compiler","message":"gotyTmp1"}]}`,
		`[{"startLine":1,"endLine":5},{"uri":"file:///w/x.go","range":{"start":{"line":-5,"character":-1},"end":{"line":0,"character":1}}}]`,
		`{"range":null,"uri":3,"from":{"uri":[]},"fromRanges":[{}],"textDocument":[],"targetUri":0,"targetRange":[]}`,
	} {
		for m := range methods {
			f.Add(uint8(m), []byte(seed))
		}
	}
	f.Fuzz(func(t *testing.T, method uint8, data []byte) {
		result, ok := decode(data)
		if !ok {
			return
		}
		q := &pending{method: methods[int(method)%len(methods)], tr: mt.tr, all: map[string]*translation{filepath.FromSlash("/w/x.go"): mt.tr}, positions: make([]position, 1)}
		result, err := q.mapResult(result, utf16Enc)
		if _, jsonErr := json.Marshal(result); err == nil && jsonErr != nil {
			t.Error(jsonErr)
		}
	})
}

func TestPackageNames(t *testing.T) {
	for path, want := range map[string]string{
		"fmt": "fmt", "net/http": "http", "example.com/m/other": "other", "example.com/m/v2": "m", "math/rand/v2": "rand",
		"gopkg.in/yaml.v3": "yaml", "github.com/x/go-thing": "thing", "example.com/view": "view", "v2": "v2",
	} {
		if got := packageName(path); got != want {
			t.Errorf("packageName(%q) = %q, want %q", path, got, want)
		}
	}
	for code, want := range map[string]bool{
		"fmt.Print()": true, "x = fmt.Sprint(1)": true, "${1:fmt.Print}": true, "xfmt.Print()": false, "x.fmt.Print()": false,
		"fmt": false, "éfmt.X + fmt.Y": true, "_fmt.X": false, "": false,
	} {
		if got := namesPackage(code, "fmt"); got != want {
			t.Errorf("namesPackage(%q) = %v", code, got)
		}
	}
}

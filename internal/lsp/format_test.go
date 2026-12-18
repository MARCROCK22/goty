package lsp

import (
	"math/rand/v2"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// applyTextEdits applies the edits of a formatting answer, which all refer to
// the original text and must not overlap.
func applyTextEdits(t *testing.T, text string, edits []textEdit, enc encoding) string {
	t.Helper()
	var changes []contentChange
	last := position{}
	for _, e := range edits {
		if before(e.Range.Start, last) || before(e.Range.End, e.Range.Start) {
			t.Fatalf("edits overlap or are out of order: %+v", edits)
		}
		last = e.Range.End
		changes = append(changes, contentChange{Range: &e.Range, Text: e.NewText})
	}
	slices.Reverse(changes) // from the end, so that the ranges stay right
	got, err := applyChanges([]byte(text), changes, enc)
	if err != nil {
		t.Fatal(err)
	}
	return string(got)
}

func before(a, b position) bool {
	return a.Line < b.Line || a.Line == b.Line && a.Character < b.Character
}

func TestLineEdits(t *testing.T) {
	edit := func(l1, c1, l2, c2 int, text string) textEdit {
		return textEdit{textRange{position{l1, c1}, position{l2, c2}}, text}
	}
	for _, tt := range []struct {
		name, old, new string
		want           []textEdit
	}{
		{"nothing", "a\nb\n", "a\nb\n", []textEdit{}},
		{"each line on its own", "x  = 1\ny  = 2\n", "x = 1\ny = 2\n", []textEdit{edit(0, 2, 0, 3, ""), edit(1, 2, 1, 3, "")}},
		{"UTF-16 columns", "😀  = 1\n", "😀 = 1\n", []textEdit{edit(0, 3, 0, 4, "")}},
		{"delete lines", "a\n\n\n\nb\n", "a\n\nb\n", []textEdit{edit(2, 0, 4, 0, "")}},
		{"last newline", "a\nb", "a\nb\n", []textEdit{edit(1, 1, 1, 1, "\n")}},
		{"all of it", "a", "", []textEdit{edit(0, 0, 0, 1, "")}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := lineEdits(tt.old, tt.new, utf16Enc)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
			if s := applyTextEdits(t, tt.old, got, utf16Enc); s != tt.new {
				t.Errorf("applied edits give %q, want %q", s, tt.new)
			}
		})
	}
}

func TestLineEditsRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	alphabet := []string{"a", "b", "\n", "\n", "é", "😀", " "}
	text := func() string {
		var b strings.Builder
		for range r.IntN(25) {
			b.WriteString(alphabet[r.IntN(len(alphabet))])
		}
		return b.String()
	}
	for range 5000 {
		old, new := text(), text()
		for _, enc := range []encoding{utf16Enc, utf8Enc, utf32Enc} {
			edits := lineEdits(old, new, enc)
			if got := applyTextEdits(t, old, edits, enc); got != new {
				t.Fatalf("lineEdits(%q, %q, enc %d) = %+v: applied gives %q", old, new, enc, edits, got)
			}
		}
	}
}

// TestFormatting checks that goty-lsp formats .goty files itself, from the
// editor's text, and leaves .go files to gopls.
func TestFormatting(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.goty"), filepath.Join(dir, "b.go")
	writeFile(t, filepath.Join(dir, "go.mod"), "module w\n")
	writeFile(t, a, "package w\n\nvar  A = 1\n")
	editor, gopls, _ := startProxy(t)
	initialize(t, editor, gopls, dir, "utf-16")
	gopls.expect("textDocument/didOpen", nil) // a.go
	gopls.expect("textDocument/didOpen", nil) // the reload trigger

	id := 10
	format := func(path string) {
		id++
		editor.send(obj{"jsonrpc": "2.0", "id": id, "method": "textDocument/formatting", "params": obj{
			"textDocument": obj{"uri": uriFromPath(path)}, "options": obj{"tabSize": 4, "insertSpaces": false},
		}})
	}
	answer := func(want obj) {
		t.Helper()
		want["id"] = id
		if m := editor.recv(); !includes(m, normalize(want)) {
			t.Fatalf("got %v, want %v", m, normalize(want))
		}
	}

	// A file the editor does not have open is formatted as it is on disk.
	format(a)
	answer(obj{"result": []obj{{"range": rng(2, 4, 2, 5), "newText": ""}}})
	outside := filepath.Join(t.TempDir(), "x.goty")
	writeFile(t, outside, "package  x\n")
	format(outside)
	answer(obj{"result": []obj{{"range": rng(0, 8, 0, 9), "newText": ""}}})

	// An open one, as the editor has it.
	open := func(version int, text string) {
		editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
			"uri": uriFromPath(a), "languageId": "goty", "version": version, "text": text,
		}}})
		gopls.expect("textDocument/didOpen", nil)
	}
	open(1, "package w\n\nvar A = 1\n")
	format(a)
	answer(obj{"result": []obj{}})

	// The error is the one gopls gives for a .go file that does not parse.
	open(2, "package w\n\nvar = 1\n")
	format(a)
	answer(obj{"error": obj{"code": 0, "message": "3:5: expected 'IDENT', found '='"}})

	format(b)
	gopls.expect("textDocument/formatting", obj{"textDocument": obj{"uri": uriFromPath(b)}})
	gopls.expectNone()
}

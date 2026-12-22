package lsp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/MARCROCK22/goty/internal/testutil"
)

// A gotySession is a session with the real gopls about documents with syntax of
// goty. Positions are written as in the marker tests of gopls: "a|b" is the
// place between a and b, where "ab" is in the text once.
type gotySession struct {
	*lspClient
	dir     string
	texts   map[string]string
	version int

	// The diagnostics that wait got for other files since the version seenAt.
	seen   map[string]publishedDiagnostics
	seenAt int

	// Of the last completions that items got: the sortText of all, and the keywords.
	sorts, keywords []string
}

func (s *gotySession) uri(name string) string { return uriFromPath(filepath.Join(s.dir, name)) }

// at returns the position in a file that mark tells.
func (s *gotySession) at(name, mark string) position {
	s.t.Helper()
	before, after, ok := strings.Cut(mark, "|")
	i := strings.Index(s.texts[name], before+after)
	if !ok || i < 0 || strings.Count(s.texts[name], before+after) != 1 {
		s.t.Fatalf("%q is not once in %s", mark, name)
	}
	return positionOf([]byte(s.texts[name]), i+len(before), utf16Enc)
}

func (s *gotySession) params(name, mark string) map[string]any {
	return map[string]any{"textDocument": map[string]any{"uri": s.uri(name)}, "position": s.at(name, mark)}
}

// place describes a range by its text, with its line.
func (s *gotySession) place(uri string, r textRange) string {
	name, err := filepath.Rel(s.dir, pathFromURI(uri))
	if err != nil { // in Windows, it can be in another disk
		name = pathFromURI(uri)
	}
	text := []byte(s.texts[filepath.ToSlash(name)])
	return fmt.Sprintf("%s:%d:%s", filepath.ToSlash(name), r.Start.Line+1, text[offset(text, r.Start, utf16Enc):offset(text, r.End, utf16Enc)])
}

// places returns the places in the result of a request for locations.
func (s *gotySession) places(method string, params map[string]any) []string {
	s.t.Helper()
	var locs []location
	if err := json.Unmarshal(s.call(method, params), &locs); err != nil {
		s.t.Fatal(err)
	}
	var out []string
	for _, l := range locs {
		out = append(out, s.place(l.URI, l.Range))
	}
	slices.Sort(out)
	return out
}

// rename returns the edits of a rename, sorted, each one as "place=new text".
func (s *gotySession) rename(name, mark, to string) []string {
	s.t.Helper()
	params := s.params(name, mark)
	params["newName"] = to
	var edit struct {
		DocumentChanges []struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
			Edits []textEdit `json:"edits"`
		} `json:"documentChanges"`
	}
	json.Unmarshal(s.call("textDocument/rename", params), &edit)
	var out []string
	for _, dc := range edit.DocumentChanges {
		for _, e := range dc.Edits {
			out = append(out, s.place(dc.TextDocument.URI, e.Range)+"="+e.NewText)
		}
	}
	slices.Sort(out)
	return out
}

// tokens returns the semantic tokens of a document, by line, each one as
// "line:text:type".
func (s *gotySession) tokens(name string, doc any) map[string][]string {
	s.t.Helper()
	var res struct {
		Data []int `json:"data"`
	}
	json.Unmarshal(s.call("textDocument/semanticTokens/full", map[string]any{"textDocument": doc}), &res)
	out := make(map[string][]string)
	var at position
	for d := res.Data; len(d) >= 5; d = d[5:] {
		if d[0] > 0 {
			at.Character = 0
		}
		at.Line += d[0]
		at.Character += d[1]
		p := s.place(s.uri(name), textRange{at, position{at.Line, at.Character + d[2]}})
		_, p, _ = strings.Cut(p, ":")
		line, _, _ := strings.Cut(p, ":")
		out[line] = append(out[line], p+":"+s.tokenTypes[d[3]])
	}
	return out
}

// complete returns the labels of the completion at a place.
func (s *gotySession) complete(name, mark string) []string {
	s.t.Helper()
	var list struct {
		Items []struct {
			Label string `json:"label"`
		} `json:"items"`
	}
	json.Unmarshal(s.call("textDocument/completion", s.params(name, mark)), &list)
	var out []string
	for _, i := range list.Items {
		out = append(out, i.Label)
	}
	return out
}

// signature returns the signature at a place and its active parameter, as
// "signature: parameter", or "" if there is none.
func (s *gotySession) signature(name, mark string) string {
	s.t.Helper()
	var res struct {
		Signatures []struct {
			Label      string `json:"label"`
			Parameters []struct {
				Label string `json:"label"`
			} `json:"parameters"`
		} `json:"signatures"`
		Active int `json:"activeParameter"`
	}
	json.Unmarshal(s.call("textDocument/signatureHelp", s.params(name, mark)), &res)
	if len(res.Signatures) == 0 {
		return ""
	}
	sig := res.Signatures[0]
	return sig.Label + ": " + sig.Parameters[res.Active].Label
}

func (s *gotySession) hover(name, mark string) string {
	s.t.Helper()
	return hoverText(s.call("textDocument/hover", s.params(name, mark)))
}

func hoverText(result json.RawMessage) string {
	var h struct {
		Contents struct {
			Value string `json:"value"`
		} `json:"contents"`
	}
	json.Unmarshal(result, &h)
	return h.Contents.Value
}

// waitHover waits until the hover at a place has want.
func (s *gotySession) waitHover(name, mark, want string) {
	s.t.Helper()
	h := ""
	for range 100 {
		m := s.request("textDocument/hover", s.params(name, mark)) // can fail while gopls loads the packages
		if h = hoverText(m.Result); strings.Contains(h, want) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.t.Errorf("hover at %s: %q, want %q", mark, h, want)
}

// open opens a file in the editor.
func (s *gotySession) open(name string) {
	lang := strings.TrimPrefix(filepath.Ext(name), ".")
	if lang == "gty" {
		lang = "goty"
	}
	s.version++
	s.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": s.uri(name), "languageId": lang, "version": s.version, "text": s.texts[name],
	}})
}

// edit replaces old, which is once in the file, with new, as an editor does:
// with a change of just that.
func (s *gotySession) edit(name, old, new string) {
	s.t.Helper()
	start := s.at(name, "|"+old)
	end := s.at(name, old+"|")
	s.texts[name] = strings.Replace(s.texts[name], old, new, 1)
	s.version++
	s.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": s.uri(name), "version": s.version},
		"contentChanges": []contentChange{{Range: &textRange{start, end}, Text: new}},
	})
}

// format formats a file, as an editor does when it saves it, and returns its lines
// that change.
func (s *gotySession) format(name string) []string {
	s.t.Helper()
	var edits []textEdit
	json.Unmarshal(s.call("textDocument/formatting", map[string]any{
		"textDocument": map[string]any{"uri": s.uri(name)},
		"options":      map[string]any{"tabSize": 4, "insertSpaces": false},
	}), &edits)
	old := strings.Split(s.texts[name], "\n")
	s.texts[name] = applyTextEdits(s.t, s.texts[name], edits, utf16Enc)
	s.version++
	s.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": s.uri(name), "version": s.version},
		"contentChanges": []contentChange{{Text: s.texts[name]}},
	})
	lines := []string{}
	for i, line := range strings.Split(s.texts[name], "\n") {
		if i >= len(old) || line != old[i] {
			lines = append(lines, strings.TrimSpace(line))
		}
	}
	return lines
}

// wait waits until the diagnostics of a file are want, each one as
// "place: message".
func (s *gotySession) wait(name string, want ...string) {
	s.t.Helper()
	var last []string
	ok := func(d publishedDiagnostics) bool {
		got := []string{}
		for _, diag := range d.Diagnostics {
			got = append(got, s.place(d.URI, diag.Range)+": "+diag.Message)
		}
		if !slices.Equal(last, got) {
			s.t.Logf("%s, version %d: %q", name, d.Version, got)
		}
		last = got
		return slices.Equal(got, want)
	}
	if s.seen == nil || s.seenAt != s.version {
		s.seen, s.seenAt = map[string]publishedDiagnostics{}, s.version
	}
	uri := s.uri(name)
	if d, seen := s.seen[uri]; !seen || !ok(d) {
		s.waitDiagnostics(uri, s.seen, ok)
	}
	delete(s.seen, uri)
}

func startGotySession(t *testing.T, files map[string]string) (*gotySession, <-chan error) {
	t.Helper()
	gopls := goplsForTest(t)
	dir := t.TempDir()
	for name, text := range files {
		writeFile(t, filepath.Join(dir, name), text)
	}
	c, served := startGotyLSP(t, gopls, dir)
	return &gotySession{lspClient: c, dir: dir, texts: files}, served
}

// TestGoplsGoty checks what an editor gets for a file with syntax of goty.
func TestGoplsGoty(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"lib.gty": `package m

import "fmt"

// Pick returns a number.
func Pick(ok bool, a, b int) int {
	n := if ok { a } else { b + Twice(a) }
	fmt.Println(n, if ok { "yes" } else { "no" })
	return n
}

// Twice doubles x.
func Twice(x int) int { return x * 2 }
`,
		"main.go": "package m\n\nfunc see() int { return Pick(true, 1, 2) + Twice(3) }\n",
		"bad.gty": `package m

func bad(ok bool) {
	x := if ok { 1 } else { "one" }
	var y int = if ok { "a" } else { 2 }
	_, _ = x, y
}
`,
	})
	s.wait("bad.gty",
		`bad.gty:4:if ok { 1 } else { "one" }: the branches of the if expression have different types: untyped int and untyped string`,
		`bad.gty:5:"a": cannot use "a" (untyped string constant) as int value in variable declaration`)

	s.open("main.go")
	s.open("lib.gty")
	s.wait("lib.gty")

	if h := s.hover("lib.gty", "n| := if"); !strings.Contains(h, "var n int") {
		t.Errorf("hover of n: %q", h)
	}
	if h := s.hover("lib.gty", "b + Twi|ce(a)"); !strings.Contains(h, "Twice doubles x.") {
		t.Errorf("hover of Twice: %q", h)
	}
	if h := s.hover("lib.gty", "n := i|f ok"); h != "" {
		t.Errorf("hover of if: %q", h)
	}
	if got := s.places("textDocument/definition", s.params("lib.gty", "b + Twi|ce(a)")); !slices.Equal(got, []string{"lib.gty:13:Twice"}) {
		t.Errorf("definition: %q", got)
	}
	params := s.params("main.go", "+ Tw|ice(3)")
	params["context"] = map[string]any{"includeDeclaration": true}
	if got := s.places("textDocument/references", params); !slices.Equal(got, []string{"lib.gty:13:Twice", "lib.gty:7:Twice", "main.go:3:Twice"}) {
		t.Errorf("references: %q", got)
	}
	for _, mark := range []string{"b + Twi|ce(a)", "func Twi|ce(x"} {
		if got := s.rename("lib.gty", mark, "Double"); !slices.Equal(got, []string{"lib.gty:12:Twice=Double", "lib.gty:13:Twice=Double", "lib.gty:7:Twice=Double", "main.go:3:Twice=Double"}) {
			t.Errorf("rename at %s: %q", mark, got)
		}
	}
	if got := s.rename("lib.gty", "a|, b int", "c"); !slices.Equal(got, []string{"lib.gty:6:a=c", "lib.gty:7:a=c", "lib.gty:7:a=c"}) {
		t.Errorf("rename of a: %q", got)
	}
	doc := map[string]any{"textDocument": map[string]any{"uri": s.uri("lib.gty")}}
	var highlights []struct {
		Range textRange `json:"range"`
	}
	json.Unmarshal(s.call("textDocument/documentHighlight", s.params("lib.gty", "{ a| }")), &highlights)
	if len(highlights) != 3 {
		t.Errorf("highlights: %+v", highlights)
	}
	var symbols []struct {
		Name  string    `json:"name"`
		Range textRange `json:"range"`
	}
	json.Unmarshal(s.call("textDocument/documentSymbol", doc), &symbols)
	if len(symbols) != 2 || symbols[0].Range != (textRange{position{5, 0}, position{9, 1}}) || symbols[1].Range != (textRange{position{12, 0}, position{12, 38}}) {
		t.Errorf("symbols: %+v", symbols)
	}
	if got, want := s.tokens("lib.gty", doc["textDocument"]), []string{"7:n:variable", "7:if:keyword", "7:ok:parameter", "7:a:parameter", "7:else:keyword", "7:b:parameter", "7:+:operator", "7:Twice:function", "7:a:parameter"}; !slices.Equal(got["7"], want) {
		t.Errorf("semantic tokens of line 7: %q", got["7"])
	}
	var selections []struct {
		Range textRange `json:"range"`
	}
	json.Unmarshal(s.call("textDocument/selectionRange", map[string]any{
		"textDocument": doc["textDocument"], "positions": []any{s.at("lib.gty", "Twi|ce(a)"), s.at("lib.gty", "i|f ok { a")},
	}), &selections)
	if len(selections) != 2 || s.place(s.uri("lib.gty"), selections[0].Range) != "lib.gty:7:Twice" || s.place(s.uri("lib.gty"), selections[1].Range) != "lib.gty:7:if ok { a } else { b + Twice(a) }" {
		t.Errorf("selections: %+v", selections)
	}

	// The code changes: a branch while somebody writes it, with completion.
	s.edit("lib.gty", "b + Twice(a)", "fmt.")
	items := s.complete("lib.gty", "else { fmt.|")
	if !slices.Contains(items, "Sprintf") {
		t.Errorf("completion after fmt.: %q", items)
	}
	s.edit("lib.gty", "{ fmt. }", "{ T }")
	if items := s.complete("lib.gty", "else { T|"); !slices.Contains(items, "Twice") {
		t.Errorf("completion of T: %q", items)
	}
	s.wait("lib.gty", `lib.gty:7:T: undefined: T`)
	s.edit("lib.gty", "{ T }", "{")
	s.wait("lib.gty", `lib.gty:9:: expected '}' after the expression of the branch, found 'return'`)
	s.edit("lib.gty", "else {\n", "else { b * 2 }\n")
	s.wait("lib.gty")

	// The types come from another file, and from a package that nobody imported.
	s.edit("main.go", "func see()", "var big int64 = 3\n\nfunc see()")
	s.edit("lib.gty", "{ b * 2 }", "{ big }")
	s.wait("lib.gty", `lib.gty:7:if ok { a } else { big }: the branches of the if expression have different types: int and int64`)
	s.edit("main.go", "big int64", "big int")
	s.wait("lib.gty")
	if h := s.hover("lib.gty", "n| := if"); !strings.Contains(h, "var n int") {
		t.Errorf("hover of n: %q", h)
	}
	s.edit("lib.gty", `import "fmt"`, `import (
	"fmt"
	"time"
)`)
	s.edit("lib.gty", "n := if ok { a } else { big }", "n := if ok { time.Second } else { 2 * time.Minute }")
	s.edit("lib.gty", "return n\n", "return int(n.Seconds())\n")
	s.wait("lib.gty")
	s.waitHover("lib.gty", "n| := if", "var n time.Duration")

	// A package that did not exist, whose types come from a .gty file.
	writeFile(t, filepath.Join(s.dir, "sub", "sub.gty"), "package sub\n\ntype Size uint8\n\nfunc Of(big bool) Size { return if big { 2 } else { 1 } }\n")
	s.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": s.uri("sub/sub.gty"), "type": 1}}})
	s.edit("lib.gty", "\"time\"\n", "\"time\"\n\n\t\"example.com/m/sub\"\n")
	s.edit("lib.gty", "return int(n.Seconds())\n", "size := if ok { sub.Of(true) } else { 0 }\n\treturn int(n) + int(size)\n")
	s.waitHover("lib.gty", "size| := if", "var size sub.Size")
	s.wait("lib.gty")
	s.stop(served)
}

// actions returns the code actions for a range of a file, whose limits are
// marks, by their title.
func (s *gotySession) actions(name, from, to string, diags ...any) map[string]json.RawMessage {
	s.t.Helper()
	var list []json.RawMessage
	json.Unmarshal(s.call("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": s.uri(name)},
		"range":        textRange{s.at(name, from), s.at(name, to)},
		"context":      map[string]any{"diagnostics": append([]any{}, diags...)},
	}), &list)
	out := make(map[string]json.RawMessage)
	for _, a := range list {
		var action struct{ Title string }
		json.Unmarshal(a, &action)
		out[action.Title] = a
	}
	return out
}

// apply makes the edits of a code action in the files, which are open.
func (s *gotySession) apply(action json.RawMessage) {
	s.t.Helper()
	if !strings.Contains(string(action), `"edit"`) {
		action = s.call("codeAction/resolve", action)
	}
	var a struct {
		Edit struct {
			DocumentChanges []struct {
				TextDocument struct {
					URI string `json:"uri"`
				} `json:"textDocument"`
				Edits []textEdit `json:"edits"`
			} `json:"documentChanges"`
		} `json:"edit"`
	}
	if err := json.Unmarshal(action, &a); err != nil || len(a.Edit.DocumentChanges) == 0 {
		s.t.Fatalf("no edits in %s", action)
	}
	for _, dc := range a.Edit.DocumentChanges {
		name, _ := filepath.Rel(s.dir, pathFromURI(dc.TextDocument.URI))
		name = filepath.ToSlash(name)
		sort.SliceStable(dc.Edits, func(i, j int) bool { return before(dc.Edits[i].Range.Start, dc.Edits[j].Range.Start) })
		s.texts[name] = applyTextEdits(s.t, s.texts[name], dc.Edits, utf16Enc)
		s.version++
		s.notify("textDocument/didChange", map[string]any{
			"textDocument":   map[string]any{"uri": s.uri(name), "version": s.version},
			"contentChanges": []contentChange{{Text: s.texts[name]}},
		})
	}
}

// TestGoplsGotyActions checks the changes that gopls proposes for a file with
// syntax of goty.
func TestGoplsGotyActions(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"x.gty": `package m

func f(ok bool, s []int) int {
	n := if ok { strings.Count("a", "b") } else { len(s) }
	missing(n, "a")
	return n + if ok { 1 } else { 2 }
}
`,
		"x_test.gty": `package m

import "testing"

func TestF(t *testing.T) {
	want := if testing.Short() { 1 } else { 2 }
	if got := f(true, nil); got != want {
		t.Errorf("f = %d", got, want)
	}
}
`,
	})
	s.open("x.gty")
	s.open("x_test.gty")
	s.wait("x.gty", `x.gty:4:strings: undefined: strings`, `x.gty:5:missing: undefined: missing`)

	// The import goes in its place.
	imports := s.actions("x.gty", "|package m", "|package m")["Organize Imports"]
	if imports == nil {
		t.Fatal("no Organize Imports")
	}
	s.apply(imports)
	if want := "package m\n\nimport \"strings\"\n\nfunc f("; !strings.HasPrefix(s.texts["x.gty"], want) {
		t.Errorf("after Organize Imports: %s", s.texts["x.gty"])
	}
	s.wait("x.gty", `x.gty:7:missing: undefined: missing`)

	// A quick fix for an error that goty-lsp has reported.
	missing := textRange{s.at("x.gty", "|missing"), s.at("x.gty", "missing|")}
	fix := s.actions("x.gty", "|missing", "missing|", map[string]any{
		"source": "compiler", "severity": 1, "message": "undefined: missing", "range": missing,
	})["Create function missing"]
	if fix == nil {
		t.Fatal("no Create function missing")
	}
	s.apply(fix)
	if want := "\nfunc missing(n int, s string) {\n\tpanic(\"unimplemented\")\n}\n"; !strings.HasSuffix(s.texts["x.gty"], want) {
		t.Errorf("after Create function: %s", s.texts["x.gty"])
	}
	s.wait("x.gty")
	s.wait("x_test.gty", `x_test.gty:8:t.Errorf("f = %d", got, want): (*testing.common).Errorf call needs 1 arg but has 2 args`)

	// What gopls would do to the statements of the translation has no place in
	// an expression.
	refused := 0
	for title, action := range s.actions("x.gty", "{ |strings.Count", `"b")| }`) {
		if strings.Contains(title, "Extract") {
			if m := s.request("codeAction/resolve", action); !strings.Contains(string(m.Error), errAddedCode.Error()) {
				t.Errorf("%s in a branch: %s %s", title, m.Result, m.Error)
			}
			refused++
		}
	}
	if refused == 0 {
		t.Error("gopls does not offer to extract a branch: the test needs another action")
	}
	for title := range s.actions("x.gty", "n :|= if", "n :|= if") {
		if strings.Contains(title, "Extract") || strings.Contains(title, "Invert") {
			t.Errorf("action %s in added code", title)
		}
	}
	s.stop(served)
}

// TestGoplsGotyPlaces checks files with syntax of goty out of a module, and in
// a module that the go command cannot load.
func TestGoplsGotyPlaces(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"main.gty":   "package main\n\nfunc main() { n := if size > 1 { size } else { 1 }; println(n, if size > 2 { 1 } else { \"a\" }) }\n",
		"size.go":    "package main\n\nvar size uint = 3\n",
		"mod/go.mod": "module example.com/mod\n\ngo 1.27\n\nrequire (\n",
		"mod/x.gty":  "package mod\n\nvar n = if true { 1 } else { 2 }\n",
	})
	s.open("main.gty")
	s.wait("main.gty", `main.gty:3:if size > 2 { 1 } else { "a" }: the branches of the if expression have different types: untyped int and untyped string`)
	s.waitHover("main.gty", "n| := if", "var n uint")

	s.open("mod/x.gty")
	s.waitDiagnostics(s.uri("mod/x.gty"), nil, func(d publishedDiagnostics) bool {
		return len(d.Diagnostics) > 0 && strings.Contains(d.Diagnostics[0].Message, "goty cannot find the types in the package: ")
	})
	writeFile(t, filepath.Join(s.dir, "mod", "go.mod"), "module example.com/mod\n\ngo 1.27\n")
	s.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": s.uri("mod/go.mod"), "type": 2}}})
	s.waitHover("mod/x.gty", "var n| = if", "var n int")
	s.notify("shutdown", nil)
	_ = served
}

// TestGoplsGotyCgo checks documents whose types come from C code.
func TestGoplsGotyCgo(t *testing.T) {
	if !testutil.CgoWorks() {
		t.Skip("cgo is not available")
	}
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"c.gty": `package m

// static int one(void) { return 1; }
import "C"

func One(ok bool) C.int {
	n := if ok { C.one() } else { 2 }
	return n
}
`,
	})
	s.open("c.gty")
	s.waitHover("c.gty", "n| := if", "var n _Ctype_int")
	s.wait("c.gty")

	// Other C code, and another use of it.
	s.edit("c.gty", "return 1; }", "return 1; }\n// static double half(int x) { return x / 2.0; }")
	s.edit("c.gty", "\treturn n\n", "\th := if ok { C.half(n) } else { 0 }\n\tprintln(h)\n\treturn n\n")
	s.wait("c.gty")
	// gopls finds out when somebody asks it to.
	var lenses []struct {
		Command json.RawMessage `json:"command"`
	}
	json.Unmarshal(s.call("textDocument/codeLens", map[string]any{"textDocument": map[string]any{"uri": s.uri("c.gty")}}), &lenses)
	for _, l := range lenses {
		if strings.Contains(string(l.Command), "regenerate_cgo") {
			s.call("workspace/executeCommand", l.Command)
		}
	}
	s.waitHover("c.gty", "h| := if", "var h _Ctype_double")
	s.edit("c.gty", "{ 0 }", `{ "a" }`)
	s.wait("c.gty", `c.gty:9:if ok { C.half(n) } else { "a" }: the branches of the if expression have different types: C.double and untyped string`)
	s.stop(served)
}

// TestGoplsNoModule checks what an editor gets for a program outside any
// module, while somebody writes it, with the line ends of each system.
func TestGoplsNoModule(t *testing.T) {
	for name, eol := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
		t.Run(name, func(t *testing.T) {
			lines := func(s string) string { return strings.ReplaceAll(s, "\n", eol) }
			s, served := startGotySession(t, map[string]string{
				"main.gty": lines(`package main

import ("fmt")

func main() {
	value := if false { 1 } else { 2 }
	fmt.Println(value)
`),
			})
			s.open("main.gty")
			s.wait("main.gty", "main.gty:8:: expected '}', found 'EOF'")
			if items := s.complete("main.gty", "fmt.Print|ln"); !slices.Contains(items, "Printf") {
				t.Errorf("completion of fmt.Print: %q", items)
			}
			s.edit("main.gty", "fmt.Println(value)", lines("fmt.Println(value)\n\tstrings.\n}"))
			if items := s.complete("main.gty", "strings.|"); !slices.Contains(items, "ToUpper") {
				t.Errorf("completion of a package that is not imported: %q", items)
			}
			s.edit("main.gty", "strings.", "os.Exit(value)")
			s.wait("main.gty", "main.gty:8:os: undefined: os")
			s.waitHover("main.gty", "val|ue := if", "var value int")
			fix := s.actions("main.gty", "|package main", "|package main")["Organize Imports"]
			if fix == nil {
				t.Fatal("no Organize Imports")
			}
			s.apply(fix)
			s.wait("main.gty")
			if got := s.places("textDocument/definition", s.params("main.gty", "Exit(val|ue)")); !slices.Equal(got, []string{"main.gty:9:value"}) {
				t.Errorf("definition: %q\n%s", got, s.texts["main.gty"])
			}
			s.stop(served)
		})
	}
}

package lsp

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MARCROCK22/goty/internal/syntax/format"
)

// accept makes the edits of a completion, as an editor does when the user
// chooses it, and reports whether there is one with that label.
func (s *gotySession) accept(name, mark, label string) bool {
	s.t.Helper()
	var list struct {
		Items []struct {
			Label           string     `json:"label"`
			TextEdit        textEdit   `json:"textEdit"`
			AdditionalEdits []textEdit `json:"additionalTextEdits"`
		} `json:"items"`
	}
	json.Unmarshal(s.call("textDocument/completion", s.params(name, mark)), &list)
	for _, i := range list.Items {
		if i.Label == label {
			text := i.TextEdit
			text.NewText = strings.NewReplacer("$0", "", "${1:}", "").Replace(text.NewText)
			edits := append(i.AdditionalEdits, text)
			slices.SortStableFunc(edits, func(a, b textEdit) int {
				return cmp.Or(a.Range.Start.Line-b.Range.Start.Line, a.Range.Start.Character-b.Range.Start.Character)
			})
			s.change(name, edits)
			return true
		}
	}
	return false
}

// change makes some edits in a file. As VS Code, it gives what they insert the
// line endings of the file.
func (s *gotySession) change(name string, edits []textEdit) {
	s.t.Helper()
	crlf := strings.Contains(s.texts[name], "\r\n")
	s.texts[name] = applyTextEdits(s.t, s.texts[name], edits, utf16Enc)
	if crlf || strings.Contains(s.texts[name], "\r\n") {
		s.texts[name] = strings.ReplaceAll(strings.ReplaceAll(s.texts[name], "\r\n", "\n"), "\n", "\r\n")
	}
	s.version++
	s.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": s.uri(name), "version": s.version},
		"contentChanges": []contentChange{{Text: s.texts[name]}},
	})
}

// TestGoplsImports checks what adds and removes imports in files whose
// translation has others.
func TestGoplsImports(t *testing.T) {
	const (
		data  = "enum Shape {\n\tCircle(r float64)\n\tEmpty\n}\n"
		plain = "enum Level { Debug, Info }\n"
	)
	files := map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		"other/other.go": "package other\n\nfunc Other() int { return 1 }\n",
	}
	type step struct{ name, head, want string }
	var steps []step
	for _, enum := range []string{data, plain, data + "\n" + plain} {
		for _, imports := range [][2]string{
			{"", "import \"slices\"\n\n"},
			{"import \"os\"\n\n", "import (\n\t\"os\"\n\t\"slices\"\n)\n\n"},
			{"import (\n\t\"os\"\n\n\t\"example.com/m/other\"\n)\n\n", "import (\n\t\"os\"\n\t\"slices\"\n\n\t\"example.com/m/other\"\n)\n\n"},
		} {
			steps = append(steps, step{"", imports[0] + enum, imports[1] + enum})
		}
	}
	s, served := startGotySession(t, files)
	for i, test := range steps {
		for _, nl := range []string{"\n", "\r\n"} {
			name := fmt.Sprintf("p%d%d/x.gty", i, len(nl))
			crlf := func(s string) string { return strings.ReplaceAll(s, "\n", nl) }
			rest := "\nfunc f(list []int) {\n\tprintln(HERE)\n}\n"
			if strings.Contains(test.head, "\"os\"") {
				rest += "\nvar _ = os.Args\n"
			}
			if strings.Contains(test.head, "other") {
				rest += "\nvar _ = other.Other()\n"
			}
			s.texts[name] = crlf("package p\n\n" + test.head + strings.Replace(rest, "HERE", "slices", 1))
			s.open(name)
			deadline := time.Now().Add(20 * time.Second)
			for !s.accept(name, "println(slices|", "slices") {
				if time.Now().After(deadline) {
					t.Errorf("%q: no completion for slices", s.texts[name])
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
			want := crlf("package p\n\n" + test.want + strings.Replace(rest, "HERE", "slices", 1))
			if s.texts[name] != want {
				t.Errorf("with slices:\ngot  %q\nwant %q", s.texts[name], want)
			}

			// What is in the package brings the import too.
			s.texts[name] = crlf("package p\n\n" + test.head + strings.Replace(rest, "HERE", "slices.Ma", 1))
			s.change(name, nil)
			if !s.accept(name, "println(slices.Ma|", "Max") {
				t.Errorf("%q: no completion for slices.Max", s.texts[name])
			}
			got, _, _ := strings.Cut(s.texts[name], nl+"func f")
			want, _, _ = strings.Cut(want, nl+"func f")
			if got != want {
				t.Errorf("with slices.Max:\ngot  %q\nwant %q", got, want)
			}

			// And the quick fix and what organizes the imports.
			for _, title := range []string{`Add import:  "slices"`, "Organize Imports"} {
				s.texts[name] = crlf("package p\n\n" + test.head + strings.Replace(rest, "HERE", "slices.Max(list)", 1))
				s.change(name, nil)
				actions := s.sourceActions(name, "println(|slices.Max", title)
				if actions == nil {
					t.Errorf("%q: no action %s", s.texts[name], title)
					continue
				}
				s.apply(actions)
				s.change(name, nil)
				if got, _, _ := strings.Cut(s.texts[name], nl+"func f"); got != want {
					t.Errorf("%s:\ngot  %q\nwant %q", title, got, want)
				}
				if nl == "\n" {
					if text, err := format.Source([]byte(s.texts[name])); err != nil || string(text) != s.texts[name] {
						t.Errorf("%s: it is not formatted: %v\n%s", title, err, s.texts[name])
					}
				}
				s.wait(name)
			}
		}
	}
	s.stop(served)
}

// TestGoplsImportsOfTranslation checks the imports that a translation has and
// its source does not, or does not use.
func TestGoplsImportsOfTranslation(t *testing.T) {
	const head = "package p\n\nenum Level { Debug, Info }\n\nfunc f(n int, list []string) {\n"
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"x.gty":  head + "\tstrco\n}\n",
	})
	s.open("x.gty")
	set := func(text string) {
		s.texts["x.gty"] = text
		s.change("x.gty", nil)
	}
	for _, test := range []struct{ code, label, imports, want string }{
		{"strco|", "strconv", "import \"strconv\"\n\n", "strconv"},
		{"strconv.Ito|", "Itoa", "import \"strconv\"\n\n", "strconv.Itoa()"},
		{"list.sor|", "sort!", "import \"sort\"\n\n", "sort.Slice(list, func(i, j int) bool {\n\t\n})"},
		{"g(&n, list[0].|)", "split!", "import \"strings\"\n\n", `g(&n, strings.Split(list[0], ""))`},
	} {
		code := strings.Replace(test.code, "|", "", 1)
		set(head + "\t" + code + "\n}\n")
		if !s.accept("x.gty", "\t"+test.code, test.label) {
			t.Errorf("no completion %s in %s: %q", test.label, test.code, s.complete("x.gty", "\t"+test.code))
			continue
		}
		want := strings.Replace(head, "enum", test.imports+"enum", 1) + "\t" + test.want + "\n}\n"
		if got := s.texts["x.gty"]; got != want {
			t.Errorf("%s in %s:\ngot\n%s\nwant\n%s", test.label, test.code, got, want)
		}
	}

	// The translation has the import that it needs even if the source has it
	// without using it.
	set("package p\n\nimport (\n\t\"os\"\n\t\"strconv\"\n)\n\nenum Level { Debug, Info }\n")
	s.wait("x.gty", "x.gty:4:\"os\": \"os\" imported and not used", "x.gty:5:\"strconv\": \"strconv\" imported and not used")
	s.apply(s.actions("x.gty", "|enum", "|enum")["Organize Imports"])
	if want := "package p\n\nenum Level { Debug, Info }\n"; s.texts["x.gty"] != want {
		t.Errorf("without the imports that are not used:\ngot  %q\nwant %q", s.texts["x.gty"], want)
	}
	s.wait("x.gty")
	s.stop(served)
}

// TestGoplsImportsAndCode tests a change that adds code and the imports that it
// needs.
func TestGoplsImportsAndCode(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		"other/other.go": "package other\n\nimport \"io\"\n\ntype W interface{ To(w io.Writer) error }\n",
	})
	for i, enum := range []string{"enum Level { Debug, Info }\n", "enum Shape {\n\tCircle(r float64)\n\tEmpty\n}\n"} {
		for _, nl := range []string{"\n", "\r\n"} {
			name := fmt.Sprintf("p%d%d/x.gty", i, len(nl))
			const text = "package p\n\n%s" + "%s\ntype T struct{ n int }\n%s\nvar x = if len(\"a\") > 0 { 1 } else { 2 }\n\nvar _ other.W = T{}\n"
			crlf := func(s string) string { return strings.ReplaceAll(s, "\n", nl) }
			s.texts[name] = crlf(fmt.Sprintf(text, "import \"example.com/m/other\"\n\n", enum, ""))
			s.open(name)
			action := s.sourceActions(name, "var _ other.W = |T{}", "Declare missing methods of other.W")
			if action == nil {
				t.Errorf("no action in %q", s.texts[name])
				continue
			}
			s.apply(action)
			s.change(name, nil)
			want := crlf(fmt.Sprintf(text, "import (\n\t\"io\"\n\n\t\"example.com/m/other\"\n)\n\n", enum,
				"\n// To implements [other.W].\nfunc (t T) To(w io.Writer) error {\n\tpanic(\"unimplemented\")\n}\n"))
			if got := s.texts[name]; got != want {
				t.Errorf("got  %q\nwant %q", got, want)
			}
			s.wait(name)
		}
	}
	s.stop(served)
}

// TestGoplsNamesOfPackages checks that nobody sees the name that a package has
// only in the translation, as fmt has for the strings with values inside.
func TestGoplsNamesOfPackages(t *testing.T) {
	const other = `package other

import "fmt"

// A Shower shows something.
type Shower interface{ Show(s fmt.State, verb rune) }

// State returns s.
func State(s fmt.State, all ...fmt.Stringer) fmt.State { return s }

// Walk calls f.
func Walk(f func(s fmt.State) error) {}
`
	s, served := startGotySession(t, map[string]string{
		"go.mod":         "module example.com/m\n\ngo 1.27\n",
		"other/other.go": other,
	})
	for i, test := range []struct{ imports, with, use, name string }{
		{"import (\n\t\"fmt\"\n\n\t\"example.com/m/other\"\n)\n", "", "fmt.Sprint", "fmt."},
		{"import (\n\t\"fmt\"\n\n\t\"example.com/m/other\"\n)\n", "", "0", "fmt."}, // it does not use it
		{"import (\n\tf \"fmt\"\n\n\t\"example.com/m/other\"\n)\n", "", "f.Sprint", "f."},
		{"import (\n\t. \"fmt\"\n\n\t\"example.com/m/other\"\n)\n", "", "Sprint", ""},
		{"import \"example.com/m/other\"\n", "import (\n\t\"fmt\"\n\n\t\"example.com/m/other\"\n)\n", "0", "fmt."},
	} {
		name := fmt.Sprintf("p%d/x.gty", i)
		with := cmp.Or(test.with, test.imports)
		text := "package p\n\n" + test.imports + `
func name(n int) string { return $"n: {n}" }

type T struct{ n int }

var st = other.State(nil)

func see(n int) {
	CODE
}

var _ = ` + test.use + "\n"
		open := func(code string) string {
			s.texts[name] = strings.Replace(text, "CODE", code, 1)
			s.open(name)
			return s.texts[name]
		}
		change := func(code string) {
			s.texts[name] = strings.Replace(text, "CODE", code, 1)
			s.change(name, nil)
		}
		open("_ = st")
		if got, want := s.hover(name, "s|t = other"), "var st "+test.name+"State"; !strings.Contains(got, want) {
			t.Errorf("%s: hover: %q, want %s", test.imports, got, want)
		}
		if got, want := s.signature(name, "State(|nil"), fmt.Sprintf("State(s %[1]sState, all ...%[1]sStringer) %[1]sState: s %[1]sState", test.name); got != want {
			t.Errorf("%s: signature: %q, want %q", test.imports, got, want)
		}

		// Completions that write code of the package.
		for _, c := range []struct{ code, label, want string }{
			{"n.prin", "print!", `%sPrintf("n: %%v\n", n)`},
			{"other.Walk()", "func(...) {}", `other.Walk(func(s %sState) error {$0\})`}, // a snippet
		} {
			change(c.code)
			at := strings.TrimSuffix("\t"+c.code, ")") + "|"
			if strings.HasSuffix(c.code, ")") {
				at += ")"
			}
			if !s.accept(name, at, c.label) {
				t.Errorf("%s: no completion %s: %q", test.imports, c.label, s.complete(name, at))
				continue
			}
			want := strings.Replace(strings.Replace(text, test.imports, with, 1), "CODE", strings.ReplaceAll(fmt.Sprintf(c.want, test.name), "$0", ""), 1)
			if got := s.texts[name]; got != want {
				t.Errorf("%s: %s:\ngot\n%s\nwant\n%s", test.imports, c.label, got, want)
			}
		}

		// And an action.
		change("var _ other.Shower = T{}")
		action := s.sourceActions(name, "Shower = |T{}", "Declare missing methods of other.Shower")
		if action == nil {
			t.Errorf("%s: no action", test.imports)
			continue
		}
		s.apply(action)
		want := strings.Replace(strings.Replace(text, test.imports, with, 1), "CODE", "var _ other.Shower = T{}", 1)
		want = strings.Replace(want, "type T struct{ n int }\n", "type T struct{ n int }\n\n// Show implements [other.Shower].\nfunc (t T) Show(s "+test.name+"State, verb rune) {\n\tpanic(\"unimplemented\")\n}\n", 1)
		if got := s.texts[name]; got != want {
			t.Errorf("%s: the methods:\ngot\n%s\nwant\n%s", test.imports, got, want)
		}
	}
	s.stop(served)
}

// TestGoplsImportsNoModule tests what somebody sees who writes the name of a
// package in the first file of a directory, on Windows.
func TestGoplsImportsNoModule(t *testing.T) {
	const text = "package main\r\n\r\nenum Shape {\r\n\tCircle(r float64)\r\n\tEmpty\r\n}\r\n\r\nfunc main() {\r\n\t\r\n}\r\n"
	s, served := startGotySession(t, map[string]string{"main.gty": text})
	s.open("main.gty")
	s.wait("main.gty")
	const name = "slices"
	for i := range name {
		s.edit("main.gty", "{\r\n\t"+name[:i]+"\r", "{\r\n\t"+name[:i+1]+"\r")
		if i > 0 && !slices.Contains(s.complete("main.gty", "{\r\n\t"+name[:i+1]+"|\r"), name) {
			t.Errorf("no completion %s after %s", name, name[:i+1])
		}
	}
	s.accept("main.gty", "\t"+name+"|", name)
	if want := strings.Replace(strings.Replace(text, "enum", "import \"slices\"\r\n\r\nenum", 1), "{\r\n\t\r", "{\r\n\tslices\r", 1); s.texts["main.gty"] != want {
		t.Errorf("got  %q\nwant %q", s.texts["main.gty"], want)
	}
	s.stop(served)
}

// TestGoplsPostfix tests the completions that take what is before them, with the
// imports that they need, after code that goty translates.
func TestGoplsPostfix(t *testing.T) {
	const enum = "enum Shape {\n\tCircle(r float64)\n\tEmpty\n}\n\n"
	const start = "func main() {\n\ts := Shape.Circle(2)\n\txd := match s {\n\t\tShape.Circle(r) => r,\n\t\tShape.Empty => 0,\n\t}\n\n\t"
	for _, nl := range []string{"\n", "\r\n"} {
		crlf := func(s string) string { return strings.ReplaceAll(s, "\n", nl) }
		s, served := startGotySession(t, map[string]string{"main.gty": crlf("package main\n\n" + enum + start + "xd.prin\n}\n")})
		s.open("main.gty")
		s.wait("main.gty", "main.gty:15:prin: xd.prin undefined (type float64 has no field or method prin)")
		if !s.accept("main.gty", "\txd.prin|", "print!") {
			t.Errorf("no completion print!: %q", s.complete("main.gty", "\txd.prin|"))
		}
		want := crlf("package main\n\nimport \"fmt\"\n\n" + enum + start + "fmt.Printf(\"xd: %v\\n\", xd)\n}\n")
		if got := s.texts["main.gty"]; got != want {
			t.Errorf("got  %q\nwant %q", got, want)
		}
		s.wait("main.gty")
		s.stop(served)
	}
}

// sourceActions returns the code action with a title for what is at a place,
// with the diagnostics that are there.
func (s *gotySession) sourceActions(name, mark, title string) json.RawMessage {
	s.t.Helper()
	at := s.at(name, mark)
	d := s.waitDiagnostics(s.uri(name), nil, func(d publishedDiagnostics) bool {
		return d.Version == int32(s.version) && len(d.Diagnostics) > 0
	})
	diags := []any{map[string]any{"range": d.Diagnostics[0].Range, "message": d.Diagnostics[0].Message, "source": "compiler", "severity": 1}}
	var list []json.RawMessage
	json.Unmarshal(s.call("textDocument/codeAction", map[string]any{
		"textDocument": map[string]any{"uri": s.uri(name)},
		"range":        textRange{at, at},
		"context":      map[string]any{"diagnostics": diags, "only": []string{"quickfix", "source.organizeImports"}},
	}), &list)
	for _, a := range list {
		var action struct{ Title string }
		json.Unmarshal(a, &action)
		if action.Title == title {
			return a
		}
	}
	return nil
}

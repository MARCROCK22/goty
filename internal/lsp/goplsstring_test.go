package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const stringSource = `package main

import "strings"

enum Shape { Circle(r float64), Empty }

type user struct{ name string; age int }

func (u user) String() string { return $"{u.name} ({u.age:3d})" }

func show(u user, s Shape, sizes []int) string {
	path := strings.ToUpper(u.name)
	text := $"100% {path:q} of {strings.ToLower(u.name)}: {match s { Circle(r) => r, Empty => 0 }:.2f}"
	return text + $` + "`" + `{{ {u}
		{sizes[0] + u.age:d} }}` + "`" + `
}

func main() { println(show(user{"a", 1}, Shape.Empty, nil)) }
`

// TestGoplsStrings checks what an editor gets for strings with values inside.
func TestGoplsStrings(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{
		"go.mod":  enumFiles["go.mod"],
		name:      stringSource,
		"old.gty": "package main\n\nimport \"fmt\"\n\nfunc old(s string, n int) string {\n\treturn fmt.Sprintf(\"%s is %03d\\n\", s, n)\n}\n",
	})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"{pa|th:q}", "```go\nvar path string\n```", "x.gty:12:path", []string{"x.gty:12:path", "x.gty:13:path"}},
		{"{path|:q}", "```go\nvar path string\n```", "x.gty:12:path", nil},
		{"{|path:q}", "```go\nvar path string\n```", "x.gty:12:path", nil},
		{"{u.na|me}", "```go\nfield name string\n```", "x.gty:7:name", []string{"x.gty:12:name", "x.gty:13:name", "x.gty:7:name", "x.gty:9:name"}},
		{"{ Cir|cle(r) =>", "```goty\nShape.Circle(r float64)\n```", "x.gty:5:Circle", nil},
		{"=> |r,", "```go\nvar r float64\n```", "x.gty:13:r", []string{"x.gty:13:r", "x.gty:13:r"}},
		{"|u}\n", "```go\nvar u user\n```", "x.gty:11:u", nil},
		{"si|zes[0]", "```go\nvar sizes []int\n```", "x.gty:11:sizes", []string{"x.gty:11:sizes", "x.gty:15:sizes"}},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		params := s.params(name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); c.refs != nil && !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}

	// The text is nothing for an editor, not the call that goty adds.
	for _, mark := range []string{"return |$\"", "$|\"100%", "\"1|00%", "{path:|q}", " o|f ", ":.2f}|\"", "|{{"} {
		for _, method := range []string{"hover", "definition", "references", "documentHighlight", "completion", "signatureHelp"} {
			if got := s.call("textDocument/"+method, s.params(name, mark)); string(got) != "null" {
				t.Errorf("%s at %s: %s", method, mark, got)
			}
		}
	}
	for mark, want := range map[string]string{"{pa|th:q}": "", "ToLower(u.|name)": "ToLower(s string) string: s string"} {
		if got := s.signature(name, mark); got != want {
			t.Errorf("signature at %s: %q, want %q", mark, got, want)
		}
	}
	for mark, want := range map[string][]string{
		"{pa|th:q}": {"x.gty:12:path", "x.gty:13:path"},
		"si|zes[0]": {"x.gty:11:sizes", "x.gty:15:sizes"}, // and not all the value, as for an argument of fmt.Sprintf
	} {
		var list []struct{ Range textRange }
		json.Unmarshal(s.call("textDocument/documentHighlight", s.params(name, mark)), &list)
		var got []string
		for _, h := range list {
			got = append(got, s.place(s.uri(name), h.Range))
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("highlights at %s: %q", mark, got)
		}
	}

	if got := s.rename(name, "{pa|th:q}", "file"); !slices.Equal(got, []string{"x.gty:12:path=file", "x.gty:13:path=file"}) {
		t.Errorf("rename: %q", got)
	}
	if got := s.rename(name, "{u.na|me}", "id"); len(got) != 4 {
		t.Errorf("rename: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	for line, want := range map[string][]string{
		"9":  {"9:func:keyword", "9:u:parameter", "9:user:type", "9:String:method", "9:string:type", "9:return:keyword", "9:$\":string", "9:u:parameter", "9:name:property", "9: (:string", "9:u:parameter", "9:age:property", "9:)\":string"},
		"13": {"13:text:variable", "13::=:operator", "13:$\"100% :string", "13:path:variable", "13: of :string", "13:strings:namespace", "13:ToLower:function", "13:u:parameter", "13:name:property", "13:: :string", "13:s:parameter", "13:Circle:type", "13:r:variable", "13:r:variable", "13:Empty:type", "13:0:number", "13:\":string"},
		"14": {"14:return:keyword", "14:text:variable", "14:+:operator", "14:$`{{ :string", "14:u:parameter"},
		"15": {"15:\t\t:string", "15:sizes:parameter", "15:0:number", "15:+:operator", "15:u:parameter", "15:age:property", "15: }}`:string"},
	} {
		if !slices.Equal(tokens[line], want) {
			t.Errorf("semantic tokens: %q", tokens[line])
		}
	}

	// Writing a value.
	for _, c := range []struct {
		value, mark, want string
		diags             []string
	}{
		{"{}", "% {|}", "path", []string{"x.gty:13:: expected a value in the braces of a string: a brace is written {{"}},
		{"{ }", "% { |}", "path", []string{"x.gty:13:: expected a value in the braces of a string: a brace is written {{"}},
		{"{u.}", "{u.|}", "age", []string{"x.gty:13:: expected selector or type assertion, found '}'"}},
		{"{strings.ToU(path)}", "{strings.ToU|(", "ToUpper", []string{"x.gty:13:ToU: undefined: strings.ToU"}},
		{"{pat", "{pat|", "path", []string{"x.gty:13:: expected '}' after a value in a string, found of"}},
		{"{path", "{pa|th", "path", []string{"x.gty:13:: expected '}' after a value in a string, found of"}},
		{"{match s { }}{path}", "{match s { |}}", "Circle", []string{"x.gty:13:match s: match is not exhaustive: missing Circle, Empty"}},
		{"{path:d}", "{pa|th:d}", "path", []string{"x.gty:13:{path:d}: fmt.Sprintf format %d has arg path of wrong type string"}},
		{"{path:dd}", "{pa|th:dd}", "path", []string{"x.gty:13:: the format of a value in a string is as those of package fmt, without the %, such as .2f or 5d"}},
		{"{paht}", "{pa|ht}", "path", []string{"x.gty:12:path: declared and not used: path", "x.gty:13:paht: undefined: paht"}},
		{"{f(path)}", "{f(pa|th)}", "path", []string{"x.gty:13:f: undefined: f"}},
	} {
		s.edit(name, "{path:q}", c.value)
		if got := s.complete(name, c.mark); !slices.Contains(got, c.want) || slices.ContainsFunc(got, func(label string) bool { return strings.HasPrefix(label, "gotyTmp") }) {
			t.Errorf("completions at %s: %q", c.mark, got)
		}
		s.wait(name, c.diags...)
		s.edit(name, "% "+c.value, "% {path:q}")
	}
	s.wait(name)

	// The code action that writes one.
	s.open("old.gty")
	action := s.actions("old.gty", "Spri|ntf", "Spri|ntf")[`Convert fmt.Sprintf to $"..."`]
	if action == nil {
		t.Fatal("no action for fmt.Sprintf")
	}
	s.apply(action)
	if got, want := s.texts["old.gty"], "package main\n\nfunc old(s string, n int) string {\n\treturn $\"{s} is {n:03d}\\n\"\n}\n"; got != want {
		t.Errorf("after the action:\n%s", got)
	}

	// An import that only the translation uses is not used.
	s.edit(name, "import \"strings\"", "import (\n\t\"fmt\"\n\t\"strings\"\n)")
	s.wait(name, `x.gty:4:"fmt": "fmt" imported and not used`)
	s.stop(served)
}

// TestStringHints checks that an editor does not show the names of the parameters
// of fmt.Sprintf in a string.
func TestStringHints(t *testing.T) {
	mt := newMapTest(t, "package m\n\nfunc f(a, b int) int { return len($\"a {f(a, b)} {b:d}\") }\n")
	hint := func(r textRange, name string) obj { return obj{"position": r.Start, "label": name} }
	got, err := mt.result("textDocument/inlayHint", true, []obj{
		hint(mt.out(`"a %v %d"`), "format:"), hint(mt.out("f(a, b),"), "a...:"), hint(mt.out("a, b),"), "x:"), hint(mt.out("b),"), "y:"), hint(mt.out("b)) }"), "a...:"),
	})
	if err != nil {
		t.Fatal(err)
	}
	mt.check("inlay hints", got, []obj{hint(mt.src("a, b)}"), "x:"), hint(mt.src("b)}"), "y:")})
}

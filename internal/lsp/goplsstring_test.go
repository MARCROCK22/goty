package lsp

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

const stringSource = `package main

import "strings"

enum Shape { Circle(r float64), Empty }

type user struct{ name string; age int }

func (u user) String() string { return $"{u.name} ({u.age:3d})" }

func show(u user, s Shape, sizes []int) string {
	path := strings.ToUpper(u.name)
	text := $"100% {path:q} of {strings.ToLower(u.name)}: {match s { Shape.Circle(r) => r, Shape.Empty => 0 }:.2f}"
	return text + $` + "`" + `{{ {u}
		{sizes[0] + u.age:d} }}` + "`" + `
}

func main() { println(show(user{"a", 1}, Shape.Empty, nil)) }
`

// TestGoplsStrings checks what an editor gets for strings with values inside.
func TestGoplsStrings(t *testing.T) {
	const formats = `package main

import (
	"fmt"
	"log"
	"testing"
)

func more(t *testing.T, name string, n int) error {
	fmt.Printf("%s: %d\n", name, n)
	log.Printf("b %d", n)
	defer log.Printf("c %d", n)
	t.Errorf("got %d, want %v", n, 1)
	return fmt.Errorf("no %s", name)
}

var _ = more
`
	const converted = `package main

import (
	"errors"
	"fmt"
	"log"
	"testing"
)

func more(t *testing.T, name string, n int) error {
	fmt.Println($"{name}: {n}")
	log.Print($"b {n}")
	defer log.Printf("c %d", n)
	t.Error($"got {n}, want {1}")
	return errors.New($"no {name}")
}

var _ = more
`
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{
		"go.mod":   enumFiles["go.mod"],
		name:       stringSource,
		"old.gty":  "package main\n\nimport \"fmt\"\n\nfunc old(s string, n int) string {\n\treturn fmt.Sprintf(\"%s is %03d\\n\", s, n)\n}\n",
		"more.gty": formats,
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
		{"{ Shape.Cir|cle(r) =>", "```goty\nShape.Circle(r float64)\n```", "x.gty:5:Circle", nil},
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
		"13": {"13:text:variable", "13::=:operator", "13:$\"100% :string", "13:path:variable", "13: of :string", "13:strings:namespace", "13:ToLower:function", "13:u:parameter", "13:name:property", "13:: :string", "13:s:parameter", "13:Shape:type", "13:Circle:type", "13:r:variable", "13:r:variable", "13:Shape:type", "13:Empty:type", "13:0:number", "13:\":string"},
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
		{"{match s { }}{path}", "{match s { |}}", "Shape.Circle", []string{"x.gty:13:match s: match is not exhaustive: missing Shape.Circle, Shape.Empty"}},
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

	// Those that write the strings of other functions.
	s.open("more.gty")
	for _, c := range []struct{ mark, title string }{
		{"fmt.Print|f(", `Convert fmt.Printf to $"..."`},
		{"\"no %|s", `Convert fmt.Errorf to $"..."`},
		{"log.Print|f(\"b", `Convert log.Printf to $"..."`},
		{"\tt.Error|f(", `Convert t.Errorf to $"..."`},
	} {
		action := s.actions("more.gty", c.mark, c.mark)[c.title]
		if action == nil {
			t.Fatalf("no action %s", c.title)
		}
		s.apply(action)
		s.wait("more.gty")
	}
	if got := s.texts["more.gty"]; got != converted {
		t.Errorf("after the actions:\n%s\nwant\n%s", got, converted)
	}
	if list := s.actions("more.gty", "defer log.Print|f", "defer log.Print|f"); len(list) > 0 && list[`Convert log.Printf to $"..."`] != nil {
		t.Error("there is an action for a deferred call")
	}

	// An import that only the translation uses is not used.
	s.edit(name, "import \"strings\"", "import (\n\t\"fmt\"\n\t\"strings\"\n)")
	s.wait(name, `x.gty:4:"fmt": "fmt" imported and not used`)
	s.stop(served)
}

// TestGoplsStringAdvice checks that gopls does not say to somebody who uses strings
// with values that there are better things than fmt.Sprintf, unless it is theirs.
func TestGoplsStringAdvice(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: `package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"testing"
)

func check(t testing.TB, l *log.Logger, name string) {
	t.Error($"hello {name}")
	t.Fatal($"hello {name}")
	log.Print($"hello {name}")
	l.Print($"hello {name}")
	log.Fatal($"hello {name}")
	log.Panic($"hello {name}")
	fmt.Fprint(os.Stderr, $"hello {name}")
	fmt.Fprintln(os.Stderr, $"hello {name}")
	_ = fmt.Append(nil, $"hello {name}")
}

func main() {
	check(nil, nil, "")
	var b strings.Builder
	name := "a"
	fmt.Println($"hello {name}")
	fmt.Print($"hello {name}\n", $"{name}", $"a")
	b.WriteString($"hello {name}")
	os.Stdout.WriteString($"{name}{b.String()}")
	os.Stdout.Write([]byte($"hello {name}"))
	panic(errors.New($"hello {name}"))
}
`})
	s.open(name)
	s.wait(name)
	s.edit(name, "panic(", "fmt.Println(fmt.Sprintf(\"%s\", name), $\"{name:d}\")\n\tfmt.Println(fmt.Sprintf(\"%s\", name))\n\tpanic(")
	s.wait(name,
		`x.gty:33:{name:d}: fmt.Sprintf format %d has arg name of wrong type string`,
		`x.gty:34:fmt.Println(fmt.Sprintf("%s", name)): should use fmt.Printf instead of fmt.Println(fmt.Sprintf(...)) (but don't forget the newline)`)
	s.stop(served)
}

// TestGoplsStringFormat checks that a string with values can be the format of a function
// while another part of the file has a syntax error: go vet says that a format has to be
// a constant if there is nothing after it. The one of {name:d} is of the same analysis,
// so what that says is there.
func TestGoplsStringFormat(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: `package main

import (
	"fmt"
	"os"
)

func main() {
	name := "a"
	fmt.Printf($"hello {name}\n")
	defer fmt.Printf($"bye {name}\n")
	fmt.Fprintf(format: $"{name}\n", w: os.Stdout)
	fmt.Println($"{name:d}")
}
`})
	s.open(name)
	const wrong = `x.gty:13:{name:d}: fmt.Sprintf format %d has arg name of wrong type string`
	s.wait(name, wrong)
	s.edit(name, `{name:d}")`, `{name:d}", if name == "" { 1 })`)
	s.wait(name, wrong, `x.gty:13:: if expression must have an else`)
	s.edit(name, `hello {name}`, `hello {} {name}`)
	if got := s.complete(name, `hello {|}`); !slices.Contains(got, "name") {
		t.Errorf("completions: %q", got)
	}
	s.stop(served)
}

// TestGoplsStringActions checks which changes gopls proposes in a string with
// values inside: those of a value, and not those of the call that makes it.
func TestGoplsStringActions(t *testing.T) {
	const name = "x.gty"
	text := `package main

import "strings"

type point struct{ x, y int }

func add(a, b int) int { return a + b }

func main() {
	name, n := "a", 3
	println($"hello {name} and {n:d}", $"plain")
	println($"two {add(n, 4)}{point{1, n}}{strings.ToUpper(name)}")
	println($'raw {point{}} {add(1, 2)}')
}
`
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: strings.ReplaceAll(text, "'", "`")})
	s.open(name)
	s.wait(name)

	const (
		inline  = "Inline call to "
		split   = "Split arguments into separate lines"
		convert = "Convert to raw string literal"
		extract = "Extract variable"
	)
	const refused = "refused"
	for _, c := range []struct {
		from, to string
		want     map[string]string // the line after some actions, or refused
		not      []string
	}{
		{"|$\"hello", "", nil, []string{inline + "Sprintf", split}},
		{"$\"he|llo", "", nil, []string{inline + "Sprintf", split, convert}},
		{"{na|me} and", "", map[string]string{`Inline variable "name"`: `println($"hello {"a"} and {n:d}", $"plain")`}, []string{inline + "Sprintf", split}},
		{"{|name} and", "{name|} and", map[string]string{extract: `println($"hello {newVar} and {n:d}", $"plain")`}, []string{inline + "Sprintf", split}},
		{"|$\"hello", "n:d}\"|", nil, []string{inline + "Sprintf", split}},
		{"$\"pl|ain", "", map[string]string{convert: "println($\"hello {name} and {n:d}\", $`plain`)"}, []string{inline + "Sprintf", split}},
		{"{|add(n, 4", "", map[string]string{inline + "add": `println($"two {n + 4}{point{1, n}}{strings.ToUpper(name)}")`}, []string{inline + "Sprintf", split}},
		{"add(n|, 4", "", map[string]string{inline + "add": `println($"two {n + 4}{point{1, n}}{strings.ToUpper(name)}")`}, []string{split}},
		{"point{|1, n", "", nil, []string{inline + "Sprintf", "Split elements into separate lines"}},
		{"|strings.ToUpper", "", map[string]string{inline + "ToUpper": refused}, []string{inline + "Sprintf"}},
		{"point{|}}", "", map[string]string{"Fill point": "println($`raw {point{\n\t\tx: 0,\n\t\ty: 0,\n\t}} {add(1, 2)}`)"}, []string{inline + "Sprintf", split}},
		{"add(|1, 2", "", map[string]string{split: "println($`raw {point{}} {add(\n\t\t1,\n\t\t2,\n\t)}`)"}, []string{inline + "Sprintf"}},
		{"$`ra|w", "", nil, []string{inline + "Sprintf", split, convert}},
	} {
		if c.to == "" {
			c.to = c.from
		}
		actions := s.actions(name, c.from, c.to)
		for _, title := range c.not {
			if actions[title] != nil {
				t.Errorf("action at %s: %s", c.from, title)
			}
		}
		for title, want := range c.want {
			action := actions[title]
			if action == nil {
				t.Errorf("no action %s at %s", title, c.from)
				continue
			}
			if want == refused {
				if m := s.request("codeAction/resolve", action); !strings.Contains(string(m.Error), errBreaksString.Error()) {
					t.Errorf("%s at %s: %s %s", title, c.from, m.Result, m.Error)
				}
				continue
			}
			old := s.texts[name]
			s.apply(action)
			if !strings.Contains(s.texts[name], "\n\t"+want+"\n") {
				t.Errorf("%s at %s:\n%s", title, c.from, s.texts[name])
			}
			s.edit(name, s.texts[name], old)
			s.wait(name)
		}
	}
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

// TestGoplsSaveStrings checks the action that an editor asks for when it saves a
// file, which converts all the calls with a format.
func TestGoplsSaveStrings(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: `package main

import (
	"errors"
	"fmt"
	"os"
)

func find(name string) error { return fmt.Errorf("no %q", name) }

func wrap(err error) error { return fmt.Errorf("xd: %w", err) }

func wrapAgain(err error) error { return fmt.Errorf($"again: {err:w}") }

func show(err error) {
	fmt.Printf("fmt.Errorf(\"asd %%s\", \"asd\"): %v\n", errors.New($"asd {err:w}"))
	fmt.Printf($"hola {err}\n")
}

func main() {
	xd := os.Args
	fmt.Printf("as %v", xd)
	fmt.Printf("%d\n", len(xd))
	defer fmt.Printf("%v", find("a"))
}
`, "x_test.go": "package main\n"})
	s.open(name)
	s.wait(name)
	save := func(only ...string) (actions []json.RawMessage) {
		json.Unmarshal(s.call("textDocument/codeAction", map[string]any{
			"textDocument": map[string]any{"uri": s.uri(name)},
			"range":        textRange{},
			"context":      map[string]any{"diagnostics": []any{}, "only": only, "triggerKind": 2},
		}), &actions)
		return actions
	}
	if got := save("source.organizeImports"); len(got) > 0 {
		t.Errorf("actions to organize the imports: %s", got)
	}
	if list := s.actions(name, "func m|ain", "func m|ain"); list[`Convert all the calls with a format to $"..."`] != nil {
		t.Error("the action is there without asking for it")
	}
	for _, kind := range []string{"source", allStringsKind} {
		found := slices.ContainsFunc(save(kind), func(a json.RawMessage) bool { return strings.Contains(string(a), allStringsKind) })
		if !found {
			t.Errorf("no action for %s", kind)
		}
	}
	actions := save(allStringsKind)
	if len(actions) != 1 {
		t.Fatalf("actions: %s", actions)
	}
	s.apply(actions[0])
	s.wait(name)
	const want = `package main

import (
	"errors"
	"fmt"
	"os"
)

func find(name string) error { return errors.New($"no {name:q}") }

func wrap(err error) error { return errors.New($"xd: {err:w}") }

func wrapAgain(err error) error { return errors.New($"again: {err:w}") }

func show(err error) {
	fmt.Println($"fmt.Errorf(\"asd %s\", \"asd\"): {errors.New($"asd {err:w}")}")
	fmt.Println($"hola {err}")
}

func main() {
	xd := os.Args
	fmt.Print($"as {xd}")
	fmt.Println($"{len(xd)}")
	defer fmt.Printf("%v", find("a"))
}
`
	if got := s.texts[name]; got != want {
		t.Errorf("after the action:\n%s", got)
	}
	if got := save(allStringsKind); len(got) > 0 {
		t.Errorf("actions after it: %s", got)
	}
	// The editor has no fmt.Sprintf with %w, which go vet would see.
	if got := s.hover(name, "xd: {er|r:w}"); !strings.HasPrefix(got, "```go\nvar err error") {
		t.Errorf("hover in {err:w}: %q", got)
	}

	// Nothing changes in a file with errors of syntax, nor where a type is not known.
	s.edit(name, "fmt.Println($\"{len(xd)}\")", "fmt.Printf(\"%d\", lem(xd))")
	s.wait(name, "x.gty:23:lem: undefined: lem")
	if got := save(allStringsKind); len(got) > 0 {
		t.Errorf("actions with a name that is not defined: %s", got)
	}
	s.edit(name, "lem(xd))", "len(xd)")
	if got := save(allStringsKind); len(got) > 0 {
		t.Errorf("actions with a syntax error: %s", got)
	}
	s.stop(served)
}

// TestGoplsSaveEdited checks that a file whose translation does not depend on types
// has them when it is saved, although it changes while they load.
func TestGoplsSaveEdited(t *testing.T) {
	const name = "a/a.gty"
	s, served := startGotySession(t, map[string]string{
		"go.mod": enumFiles["go.mod"],
		"b.gty":  "package m\n\nfunc b(ok bool) int {\n\tn := if ok { 1 } else { 2 }\n\treturn n\n}\n", // depends on types
		name:     "package a\n\nimport \"fmt\"\n\nfunc A(n int) string { return fmt.Sprintf(\"a %v\", n) }\n",
	})
	s.open("b.gty")
	s.wait("b.gty")
	s.hover("b.gty", "func |b")
	s.open(name)
	s.wait(name)
	save := map[string]any{
		"textDocument": map[string]any{"uri": s.uri(name)},
		"range":        textRange{},
		"context":      map[string]any{"diagnostics": []any{}, "only": []string{allStringsKind}, "triggerKind": 2},
	}
	ch := s.send("textDocument/codeAction", save)
	time.Sleep(editDelay / 4) // the types are asked for, and do not load yet
	s.edit(name, "a %v", "b %v")
	s.answer("textDocument/codeAction", ch)
	time.Sleep(3 * editDelay) // it has begun to load
	var actions []json.RawMessage
	json.Unmarshal(s.call("textDocument/codeAction", save), &actions)
	if len(actions) != 1 {
		t.Fatalf("actions: %s", actions)
	}
	s.apply(actions[0])
	if got, want := s.texts[name], "package a\n\nfunc A(n int) string { return $\"b {n}\" }\n"; got != want {
		t.Errorf("after the action:\n%s", got)
	}
	s.stop(served)
}

// TestAddKinds checks the kinds of actions that goty-lsp says that it has.
func TestAddKinds(t *testing.T) {
	for _, test := range []struct{ body, want string }{
		{`{"id":1,"jsonrpc":"2.0","result":{"capabilities":{"codeActionProvider":{"codeActionKinds":["quickfix"],"resolveProvider":true}}}}`,
			`{"id":1,"jsonrpc":"2.0","result":{"capabilities":{"codeActionProvider":{"codeActionKinds":["quickfix","source.convertToString"],"resolveProvider":true}}}}`},
		{`{"id":1,"jsonrpc":"2.0","result":{"capabilities":{"codeActionProvider":true}}}`, ""},
		{`{"id":1,"jsonrpc":"2.0","result":{"capabilities":{}}}`, ""},
		{`{"id":1,"jsonrpc":"2.0","error":{"code":0,"message":"no"}}`, ""},
	} {
		if got := string(addKinds([]byte(test.body))); got != cmp.Or(test.want, test.body) {
			t.Errorf("got  %s\nwant %s", got, test.want)
		}
	}
}

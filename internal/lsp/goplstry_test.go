package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestGoplsTry checks what an editor gets for a file with calls that have a
// "?".
func TestGoplsTry(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"lib.goty": `package m

import "strings"

type Conf struct{ Name string }

// Load returns a configuration.
func Load(path string) (*Conf, error) {
	data := Read(path)? "reading " + strings.ToUpper(path)
	check(data)?
	name, n := split(data)?
	if n > 1 {
		return &Conf{Name: Read(name)?}, nil
	}
	return &Conf{name}, nil
}

// Read reads a file.
func Read(path string) (string, error) { return path, nil }

func check(s string) error                 { return nil }
func split(s string) (string, int, error) { return s, 1, nil }
`,
		"main.go": "package m\n\nfunc use() (*Conf, error) { return Load(\"x\") }\n",
		"bad/bad.goty": `package bad

func Read(string) (string, error)

func bad(path string) (int, string) {
	s := Read(path)?
	return len(s), s
}

func bad2(path string) error {
	n := Read(path)?
	var i int = Read(path)? 1
	len(path)?
	return missing()?
}
`,
	})
	s.wait("bad/bad.goty",
		`bad/bad.goty:6:?: cannot use ? in a function whose last result is not error`,
		`bad/bad.goty:11:n: declared and not used: n`,
		`bad/bad.goty:12:i: declared and not used: i`,
		`bad/bad.goty:12:Read(path)? 1: cannot use Read(path)? 1 (value of type string) as int value in variable declaration`,
		`bad/bad.goty:12:1: cannot use 1 (untyped int constant) as string value in the context of ?`,
		`bad/bad.goty:13:len(path): cannot use ? on a call whose last result is not error: len(path) (value of type int)`,
		`bad/bad.goty:14:missing: undefined: missing`)

	s.open("main.go")
	s.open("lib.goty")
	s.wait("lib.goty")

	for mark, want := range map[string]string{
		"da|ta := Read":   "var data string",
		"na|me, n := ":    "var name string",
		", n| := split":   "var n int",
		"check(da|ta)?":   "var data string",
		"Re|ad(path)? \"": "Read reads a file.",
		"ToU|pper(path)":  "func strings.ToUpper(s string) string",
		"{Name: Re|ad":    "Read reads a file.",
	} {
		if h := s.hover("lib.goty", mark); !strings.Contains(h, want) {
			t.Errorf("hover at %s: %q, want %q", mark, h, want)
		}
	}
	if h := s.hover("lib.goty", "check(data)|?"); strings.Contains(h, "gotyTmp") {
		t.Errorf("hover of ?: %q", h)
	}
	if got := s.places("textDocument/definition", s.params("lib.goty", "Name: Re|ad(name)?")); !slices.Equal(got, []string{"lib.goty:19:Read"}) {
		t.Errorf("definition: %q", got)
	}
	params := s.params("lib.goty", "func Re|ad")
	params["context"] = map[string]any{"includeDeclaration": false}
	if got := s.places("textDocument/references", params); !slices.Equal(got, []string{"lib.goty:13:Read", "lib.goty:9:Read"}) {
		t.Errorf("references: %q", got)
	}
	if got := s.rename("lib.goty", "check(da|ta)", "text"); !slices.Equal(got, []string{"lib.goty:10:data=text", "lib.goty:11:data=text", "lib.goty:9:data=text"}) {
		t.Errorf("rename of data: %q", got)
	}
	if got := s.rename("lib.goty", "Load(pa|th string)", "p"); !slices.Equal(got, []string{"lib.goty:8:path=p", "lib.goty:9:path=p", "lib.goty:9:path=p"}) {
		t.Errorf("rename of path: %q", got)
	}
	if got := s.rename("lib.goty", "Re|ad(name)", "Get"); len(got) != 4 { // and the comment
		t.Errorf("rename of Read: %q", got)
	}
	doc := map[string]any{"uri": s.uri("lib.goty")}
	if got, want := s.tokens("lib.goty", doc)["9"], []string{"9:data:variable", "9::=:operator", "9:Read:function", "9:path:parameter", `9:"reading ":string`, "9:+:operator", "9:strings:namespace", "9:ToUpper:function", "9:path:parameter"}; !slices.Equal(got, want) {
		t.Errorf("semantic tokens of line 9: %q", got)
	}
	var calls []struct {
		Name string `json:"name"`
	}
	json.Unmarshal(s.call("textDocument/prepareCallHierarchy", s.params("lib.goty", "func Re|ad")), &calls)
	if len(calls) != 1 || calls[0].Name != "Read" {
		t.Errorf("call hierarchy: %+v", calls)
	}

	// The code while somebody writes it.
	s.edit("lib.goty", "check(data)?\n", "Load(data)?.\n")
	if items := s.complete("lib.goty", "Load(data)?.|"); !slices.Contains(items, "Name") {
		t.Errorf("completion after ?.: %q", items)
	}
	s.edit("lib.goty", "Load(data)?.\n", "check(data)? strings.\n")
	if items := s.complete("lib.goty", "check(data)? strings.|"); !slices.Contains(items, "ToLower") {
		t.Errorf("completion in a context: %q", items)
	}
	s.edit("lib.goty", "check(data)? strings.\n", "check(da)?\n")
	if items := s.complete("lib.goty", "check(da|)?"); !slices.Contains(items, "data") {
		t.Errorf("completion of an argument: %q", items)
	}
	s.wait("lib.goty", "lib.goty:10:da: undefined: da")
	s.edit("lib.goty", "check(da)?\n", "x := Load(data)\n\tx?\n")
	s.wait("lib.goty", "lib.goty:11:: ? must come after a function call")
	s.edit("lib.goty", "x := Load(data)\n\tx?\n", "x := Load(data)?\n\tx.Name = \"\"\n")
	s.wait("lib.goty")
	s.waitHover("lib.goty", "x| := Load", "var x *Conf")

	// An analyzer finds a problem in the code, and none in what goty adds.
	s.edit("lib.goty", "x.Name = \"\"\n", "x.Name = strings.Repeat(\"\", \"a\")? \"b\"\n")
	s.wait("lib.goty",
		`lib.goty:11:strings.Repeat("", "a"): cannot use ? on a call whose last result is not error: strings.Repeat("", "a") (value of type string)`,
		`lib.goty:11:"a": cannot use "a" (untyped string constant) as int value in argument to strings.Repeat`)
	s.edit("lib.goty", "strings.Repeat(\"\", \"a\")? \"b\"", "Read(fmt.Sprintf(\"%d\", data))?")
	fix := s.actions("lib.goty", "|package m", "|package m")["Organize Imports"]
	if fix == nil {
		t.Fatal("no Organize Imports")
	}
	s.apply(fix)
	if want := "import (\n\t\"fmt\"\n\t\"strings\"\n)"; !strings.Contains(s.texts["lib.goty"], want) {
		t.Errorf("after Organize Imports: %s", s.texts["lib.goty"])
	}
	s.wait("lib.goty",
		`lib.goty:14:%d: fmt.Sprintf format %d has arg data of wrong type string`,
		`lib.goty:25:check: function "check" is unused`,
		`lib.goty:25:s string: unused parameter: s`)
	s.stop(served)
}

// TestGoplsConvert checks the action that converts an error check to a "?", in
// a file with no syntax of goty and in the one that it makes.
func TestGoplsConvert(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"conf.goty": `package m

import (
	"fmt"
	"os"
)

func size(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("é: %w", err)
	}
	if err := os.Remove(path); err != nil {
		return 0, err
	}
	return len(data), nil
}

func print(path string) {
	n, err := size(path)
	if err != nil {
		return
	}
	println(n)
}
`,
	})
	const title = "Convert error check to ?"
	s.open("conf.goty")
	s.wait("conf.goty", `conf.goty:19:print: function "print" is unused`)
	if a := s.actions("conf.goty", "n, er|r := size", "n, er|r := size"); a[title] != nil {
		t.Errorf("an error check that cannot be converted: %s", a[title])
	}

	a := s.actions("conf.goty", "if| err != nil {\n\t\treturn 0, fmt", "if| err != nil {\n\t\treturn 0, fmt")
	if a[title] == nil {
		t.Fatal("no action for the first check")
	}
	s.apply(a[title])
	a = s.actions("conf.goty", "os.Rem|ove", "os.Remo|ve")
	if a[title] == nil {
		t.Fatal("no action for the second check")
	}
	s.apply(a[title])
	want := `package m

import (
	"os"
)

func size(path string) (int, error) {
	data := os.ReadFile(path)? "é"
	os.Remove(path)?
	return len(data), nil
}
`
	if got := s.texts["conf.goty"]; !strings.HasPrefix(got, want) {
		t.Errorf("after the conversions:\n%s", got)
	}
	s.wait("conf.goty", `conf.goty:13:print: function "print" is unused`)

	// Who does not want it does not get it.
	s.edit("conf.goty", "os.Remove(path)?\n", "if err := os.Remove(path); err != nil {\n\t\treturn 0, err\n\t}\n")
	for _, context := range []map[string]any{
		{"diagnostics": []any{}, "triggerKind": 2},
		{"diagnostics": []any{}, "only": []string{"quickfix", "refactor.extract", "refactor.rewrite.c"}},
	} {
		params := s.params("conf.goty", "os.Rem|ove")
		params["range"] = textRange{s.at("conf.goty", "os.Rem|ove"), s.at("conf.goty", "os.Rem|ove")}
		params["context"] = context
		if got := string(s.call("textDocument/codeAction", params)); strings.Contains(got, title) {
			t.Errorf("actions for %v: %s", context, got)
		}
	}
	s.stop(served)
}

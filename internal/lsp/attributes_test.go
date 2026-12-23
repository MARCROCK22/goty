package lsp

import (
	"slices"
	"strings"
	"testing"
)

func TestAttributesAt(t *testing.T) {
	for _, c := range []struct {
		src   string // | is the cursor
		place attributePlace
		names string
	}{
		{"@[|]\nenum A { B }", onEnum, ""},
		{"@[|", onDecl, ""},
		{"@[fl|\nenum A { B }", onEnum, ""},
		{"@[fl|]\nenum A { B }", onEnum, ""},
		{"@[fl|ag]\nenum A { B }", onEnum, ""},
		{"@[flag, |]\nenum A { B }", onEnum, "flag"},
		{"@[|, flag]\nenum A { B }", onEnum, "flag"},
		{"@[| flag]\nenum A { B }", onEnum, "flag"},
		{"@[\n\tflag, // one\n\t|\n\tjson,\n]\nenum A { B }", onEnum, "flag json"},
		{"@[flag] @[|]\nenum A { B }", onNothing, ""},
		{"@[a: b|]\nenum A { B }", onNothing, ""},
		{"@[a: \"b, |\"]\nenum A { B }", onNothing, ""},
		{"@[a: \"b\", |]\nenum A { B }", onEnum, "a"},
		{"@[a: f(x, y), |, c: g(x, z)]\nenum A { B }", onEnum, "a c"},
		{"@[a: [x, |]]\nenum A { B }", onNothing, ""},
		{"@[a b|]\nenum A { B }", onNothing, ""},
		{"@[a]|\nenum A { B }", onNothing, ""},
		{"|\nenum A { B }", onNothing, ""},
		{"enum A { B @[|] }", onVariant, ""},
		{"enum A { B @[js|", onVariant, ""},
		{"enum A { B = 1 << 2 @[js|\n\tC\n}", onVariant, ""},
		{"@[json]\nenum A { B @[|] }", onVariant, ""},
		{"@[json] enum A { B @[|] }", onVariant, ""},
		{"@[json\nenum A { B @[|] }", onVariant, ""},
		{"enum A uint8 {\n\tB\n\tC @[json: \"c\"], D @[|]\n}", onVariant, ""},
		{"enum A { @[|] B }", onNothing, ""},
		{"enum A {\n\tB\n\t@[|]\n}", onNothing, ""},
		{"enum A { B, @[|] }", onNothing, ""},
		{"enum A[T interface{ M() }] { B @[|] }", onVariant, ""},
		{"enum A { B(x struct{ y int @[|] }) }", onField, ""},
		{"enum A { B }\n\ntype T struct {\n\tx int @[|]\n}", onField, ""},
		{"type T struct { x int = 1 `a` @[a, |] }", onField, "a"},
		{"type T struct { x struct { y int } @[|] }", onField, ""},
		{"type T struct {\n\t@[|]\n}", onNothing, ""},
		{"type T interface { x() @[|] }", onNothing, ""},
		{"func f() {\n\tenum := 1\n\tx := enum{a @[|]}\n}", onNothing, ""},
		{"func f() {\n\tvar x struct { y int @[|] }\n}", onField, ""},
		{"func f() {\n\tg(\n\n@[|]\nenum A { B }", onEnum, ""},
		{"func f() {\n\tg(\n\nenum A { B @[|] }", onVariant, ""},
		{"func f() {\n\t@[|]\n}", onNothing, ""},
		{"// @[|]\nenum A { B }", onNothing, ""},
		{"// @[|\nenum A { B }", onNothing, ""},
		{"/* @[|] */\nenum A { B }", onNothing, ""},
		{"@[ /* a */ |]\nenum A { B }", onEnum, ""},
		{"var s = \"@[|]\"", onNothing, ""},
		{"var s = `\n@[|]\n`", onNothing, ""},
		{"var s = $\"@[|] {x}\"", onNothing, ""},
		{"var s = $\"{x} @[|]\"", onNothing, ""},
		{"enum A { B = f($\"{x}\") @[|] }", onVariant, ""},

		{"@[|]\ntype T int", onType, ""},
		{"@[im|\ntype T int", onType, ""},
		{"@[a, |] // b\n\n// c\ntype T int", onType, "a"},
		{"@[|, implements: J]\ntype T int", onType, "implements"},
		{"@[implements|: J, K]\ntype T int", onType, "K"}, // K is a type
		{"@[implements: |]\ntype T int", inImplements, ""},
		{"@[implements: J|]\ntype T int", inImplements, ""},
		{"@[implements: J, K[|\ntype T int", onNothing, ""},
		{"@[implements: J |]\ntype T int", onNothing, ""},
		{"@[implements: J[K], |]\ntype T int", inImplements, ""},
		{"@[implements: J[|], K]\ntype T int", onNothing, ""},
		{"@[json, implements: J[K, V], |]\nenum E { A @[json] }", inImplements, ""},
		{"@[implements: J[K]]\nenum E { A @[|] }", onVariant, ""},
		{"@[implements: J\nenum E { A @[|] }", onVariant, ""},
		{"@[|]\nfunc f() {}", onDecl, ""},
		{"type (\n\t@[|]\n\tT int\n)", onType, ""},
		{"type (\n\tA int\n\n\t// b\n\t@[|]\n\tT int\n)", onType, ""},
		{"type (\n\tA int @[|]\n)", onNothing, ""},
		{"type (\n\tA struct{ a int @[|] }\n)", onField, ""},
		{"var (\n\t@[|]\n\tA int\n)", onNothing, ""},
	} {
		line, rest, _ := strings.Cut(c.src, "|")
		src := "package p\n\n" + line
		start, end := len(src), len(src)
		for isNameByte(src[start-1]) {
			start--
		}
		got := attributesAt([]byte(src+rest), start, end)
		if got.place != c.place || !slices.Equal(got.names, strings.Fields(c.names)) {
			t.Errorf("%s: %d, %q, want %d, %q", c.src, got.place, got.names, c.place, c.names)
		}
	}
}

const attributesSource = `package main

import (
	"encoding/json"
	"fmt"
)

// Role is what somebody does.
@[json]
enum Role int {
	Admin @[json: "admin"] // all
	Editor
}

@[flag, json]
enum Perm uint8 {
	Read @[json: "read"]
	Write
	All = Perm.Read | Perm.Write
}

enum Shape { Circle(r float64); Empty }

func main() {
	p := Perm.Read | Perm.Write
	text, err := json.Marshal(Role.Admin)
	fmt.Println(p.Has(Perm.Read), p, string(text), err)
}
`

// TestGoplsAttributes checks what an editor gets for an enum with attributes.
func TestGoplsAttributes(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: attributesSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct{ mark, hover, def string }{
		{"@[js|on]\nenum Role", "```goty\n@[json]\n```\n\nIn JSON, the values are the names of the variants", ""},
		{"@[fl|ag, json]", "```goty\n@[flag]\n```\n\nEach variant without a value is a bit", ""},
		{"Admin @[js|on", "```goty\n@[json]\n```\n\nThe name of the variant in JSON", ""},
		{"enum Ro|le", "```goty\n@[json]\nenum Role int {\n\tAdmin @[json: \"admin\"] // all\n\tEditor\n}\n```\n\n---\n\nRole is what somebody does.", "x.gty:10:Role"},
		{"json.Marshal(Role.Ad|min", "```goty\nRole.Admin = 0 @[json: \"admin\"]\n```", "x.gty:11:Admin"},
		{"Perm.Wr|ite\n}", "```goty\nPerm.Write = 2\n```", "x.gty:18:Write"},
		{"All = Perm.Re|ad", "```goty\nPerm.Read = 1 @[json: \"read\"]\n```", "x.gty:17:Read"},
		{"p.Ha|s(", "```go\nfunc (p Perm) Has(flags Perm) bool\n```", "x.gty:16:Perm"},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if c.def == "" {
			continue
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); !slices.Equal(got, []string{c.def}) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
	}
	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"Ad|min @[", "Root", []string{"x.gty:11:Admin=Root", "x.gty:26:Admin=Root"}},
		{"All = Perm.Re|ad", "R", []string{"x.gty:17:Read=R", "x.gty:19:Read=R", "x.gty:25:Read=R", "x.gty:27:Read=R"}},
		{"enum Pe|rm", "P", []string{"x.gty:16:Perm=P", "x.gty:19:Perm=P", "x.gty:19:Perm=P", "x.gty:25:Perm=P", "x.gty:25:Perm=P", "x.gty:27:Perm=P"}},
	} {
		if got := s.rename(name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	// Only the translation declares it.
	params := s.params(name, "p.Ha|s(")
	params["newName"] = "Contains"
	if m := s.request("textDocument/rename", params); !strings.Contains(string(m.Error), "goty-lsp cannot rename Has: it is a method that the enum has without declaring it") {
		t.Errorf("rename of Has: %s, %s", m.Result, m.Error)
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	for _, c := range []struct{ old, new, mark, want string }{
		{"@[json]\nenum Role", "@[]\nenum Role", "@[|]\nenum Role", "flag json sql implements"},
		{"@[json]\nenum Role", "@[fl\nenum Role", "@[fl|\nenum Role", "flag json sql implements"},
		{"@[json]\nenum Role", "@[json, ]\nenum Role", "@[json, |]\nenum Role", "flag sql implements"},
		{"@[json]\nenum Role", "@[flag, ]\nenum Role", "@[flag, |]\nenum Role", "json implements"},
		{"@[json]\nenum Role", "@[, sql]\nenum Role", "@[|, sql]\nenum Role", "json"},
		{"enum Shape", "@[]\nenum Shape", "@[|]\nenum Shape", "implements"},
		{"Editor", "Editor @[]", "Editor @[|]", "json"},
		{"Editor", "Editor @[j", "Editor @[j|", "json"},
		{"Empty }", "Empty @[] }", "Empty @[|] }", ""},
		{"func main", "@[\n\nfunc main", "@[|\n\nfunc main", "flag json sql implements"},
	} {
		s.edit(name, c.old, c.new)
		var got []string
		for _, label := range s.complete(name, c.mark) {
			if label == "flag" || label == "json" || label == "sql" || label == "required" || label == "implements" {
				got = append(got, label)
			}
		}
		if !slices.Equal(got, strings.Fields(c.want)) {
			t.Errorf("completions at %s: %q, want %s", c.mark, got, c.want)
		}
		s.edit(name, c.new, c.old)
	}
	s.wait(name)
	s.edit(name, "Editor", "Editor @[j]")
	if !s.accept(name, "Editor @[j|]", "json") || !strings.Contains(s.texts[name], `Editor @[json: "${1:editor}"]`) {
		t.Errorf("completion of json:\n%s", s.texts[name])
	}
	s.edit(name, "${1:editor}", "admin")
	s.wait(name, `x.gty:12:"admin": variants Admin and Editor have the same name in JSON, "admin"`)
	s.edit(name, ` @[json: "admin"]`+"\n}", "\n}")
	s.wait(name)

	// Changes of the attributes change the methods.
	s.edit(name, "@[flag, json]", "@[json]")
	s.wait(name, "x.gty:17:Read: variant Read must have a value, as others of Perm do", "x.gty:27:Has: p.Has undefined (type Perm has no field or method Has)")
	s.edit(name, "@[json]\nenum Perm", "@[flag, jsn]\nenum Perm")
	s.wait(name, "x.gty:15:jsn: unknown attribute jsn: an enum can have flag, json, sql, implements")
	s.stop(served)
}

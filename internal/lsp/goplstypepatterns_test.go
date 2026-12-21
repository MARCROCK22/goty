package lsp

import (
	"slices"
	"strings"
	"testing"
)

const typesSource = `package main

import (
	"fmt"
	"strings"
)

func describe(v any) string {
	return match v {
		nil => "nothing"
		(n int) => fmt.Sprint(n + 1)
		(b *strings.Builder) => b.String()
		_ => "other"
	}
}

func guarded(s fmt.Stringer) string {
	return match s {
		(b *strings.Builder) if b.Len() > 0 => b.String()
		(n fmt.Stringer) => n.String()
	}
}

func main() {
	var v any = 2
	if v is (n int) && n > 1 {
		fmt.Println(n)
	}
	fmt.Println(describe(v), guarded(&strings.Builder{}))
}
`

// TestGoplsTypePatterns checks what an editor gets for the patterns of a match on a value
// of an interface, which ask whether it has a type.
func TestGoplsTypePatterns(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: typesSource})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark  string
		hover string // the beginning
		def   string
		refs  []string
	}{
		{"(|n int) =>", "```go\nvar n int\n```", "x.gty:11:n", []string{"x.gty:11:n", "x.gty:11:n"}},
		{"fmt.Sprint(|n + 1)", "```go\nvar n int\n```", "x.gty:11:n", []string{"x.gty:11:n", "x.gty:11:n"}},
		{"(|b *strings.Builder) =>", "```go\nvar b *strings.Builder\n```", "x.gty:12:b", []string{"x.gty:12:b", "x.gty:12:b"}},
		{"Builder) => |b.String()", "```go\nvar b *strings.Builder\n```", "x.gty:12:b", []string{"x.gty:12:b", "x.gty:12:b"}},
		{"(|b *strings.Builder) if", "```go\nvar b *strings.Builder\n```", "x.gty:19:b", []string{"x.gty:19:b", "x.gty:19:b", "x.gty:19:b"}},
		{"0 => |b.String()", "```go\nvar b *strings.Builder\n```", "x.gty:19:b", []string{"x.gty:19:b", "x.gty:19:b", "x.gty:19:b"}},
		{"(|n fmt.Stringer) =>", "```go\nvar n fmt.Stringer\n```", "x.gty:20:n", []string{"x.gty:20:n", "x.gty:20:n"}},
		{"v is (|n int)", "```go\nvar n int\n```", "x.gty:26:n", []string{"x.gty:26:n", "x.gty:26:n", "x.gty:27:n"}},
		{"fmt.Println(|n)", "```go\nvar n int\n```", "x.gty:26:n", nil},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) || strings.Contains(got, "gotyTmp") {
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
	if got := s.hover(name, "(b *strings.Buil|der) =>"); !strings.HasPrefix(got, "```go\ntype Builder struct") {
		t.Errorf("hover on the type: %q", got)
	}
	if got := s.rename(name, "(|n int) =>", "i"); !slices.Equal(got, []string{"x.gty:11:n=i", "x.gty:11:n=i"}) {
		t.Errorf("rename: %q", got)
	}
	if got := s.rename(name, "v is (|n int)", "i"); !slices.Equal(got, []string{"x.gty:26:n=i", "x.gty:26:n=i", "x.gty:27:n=i"}) {
		t.Errorf("rename of the variable of is: %q", got)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	want := []string{"12:b:variable", "12:*:operator", "12:strings:namespace", "12:Builder:type", "12:b:variable", "12:String:method"}
	if !slices.Equal(tokens["12"], want) {
		t.Errorf("semantic tokens: %q", tokens["12"])
	}

	// The code while somebody writes it: the methods of the variable, and the types after it.
	s.edit(name, "Builder) => b.String()\n", "Builder) => b.\n")
	if items := s.complete(name, "Builder) => b.|"); !slices.Contains(items, "String") || !slices.Contains(items, "Len") {
		t.Errorf("completion of the variable: %q", items)
	}
	s.edit(name, "(b *strings.Builder) => b.\n", "(b *strings.Bu) => b.String()\n")
	if items := s.complete(name, "(b *strings.Bu|) =>"); !slices.Contains(items, "Builder") {
		t.Errorf("completion of the type: %q", items)
	}
	s.edit(name, "(b *strings.Bu) => b.String()\n", "(b *strings.Builder) => b.String()\n")
	s.wait(name)

	// The errors of the patterns, once each.
	s.edit(name, "(b *strings.Builder) if", "(b strings.Builder) if")
	s.wait(name, "x.gty:19:(b strings.Builder): s cannot have type strings.Builder, which does not implement fmt.Stringer (method String has pointer receiver)")
	s.edit(name, "(b strings.Builder) if", "(b *strings.Builder) if")
	s.wait(name)
	s.edit(name, "\t\t_ => \"other\"\n", "")
	s.wait(name, "x.gty:9:match v: match is not exhaustive: missing _")
	action := s.actions(name, "return |match v {", "return |match v {")["Add the missing cases"]
	if action == nil {
		t.Fatal("no action")
	}
	s.apply(action)
	s.wait(name)
	if want := "\t\t(b *strings.Builder) => b.String()\n\t\t_ => panic(\"unimplemented\"),\n\t}"; !strings.Contains(s.texts[name], want) {
		t.Errorf("no %q in\n%s", want, s.texts[name])
	}
	s.stop(served)
}

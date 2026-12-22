package lsp

import (
	"slices"
	"strings"
	"testing"
)

const implementsSource = `package main

import (
	"fmt"
	"io"
	"net/http"
)

type Store[K comparable, V any] interface{ Get(K) (V, bool) }

// recorder keeps the status.
@[implements: http.ResponseWriter, io.Writer] // both
type recorder struct {
	http.ResponseWriter
	status int
}

type (
	// Cache is in memory.
	@[implements: Store[K, V]]
	Cache[K comparable, V any] struct{ values map[K]V }

	plain int
)

func (c *Cache[K, V]) Get(k K) (V, bool) { v, ok := c.values[k]; return v, ok }

@[json, implements: fmt.Stringer]
enum Level { Low, High }

func main() {
	fmt.Println(recorder{}, &Cache[int, int]{}, plain(1), Level.Low)
}
`

func TestZZ(t *testing.T) {
	const name = "x.gty"
	s, served := startGotySession(t, map[string]string{"go.mod": enumFiles["go.mod"], name: implementsSource})
	s.open(name)
	s.wait(name)
	for _, m := range []string{"@[impl|ements: http", "http.Response|Writer, io", "io.Wr|iter]", "type reco|rder", "Cac|he[K comparable", "St|ore[K, V]]", "Store[|K, V]]", "fmt.String|er]", "enum Le|vel", "&Cac|he"} {
		t.Logf("%s: %q\n%q", m, s.hover(name, m), s.places("textDocument/definition", s.params(name, m)))
	}
	params := s.params(name, "type |Store")
	params["context"] = map[string]any{"includeDeclaration": true}
	t.Log(s.places("textDocument/references", params))
	t.Log(s.places("textDocument/implementation", s.params(name, "type |Store")))
	t.Log(s.rename(name, "type |Store", "X"))
	t.Log(s.rename(name, "St|ore[K, V]]", "X"))
	t.Log(s.rename(name, "Cache[|K comp", "X"))
	t.Log(s.rename(name, "Store[|K, V]]", "X"))
	t.Log(s.tokens(name, map[string]any{"uri": s.uri(name)}))
	for _, c := range []struct{ old, new, mark string }{
		{"io.Writer] //", "] //", "http.ResponseWriter, |] //"},
		{"io.Writer] //", "io.] //", "http.ResponseWriter, io.|] //"},
		{"http.ResponseWriter, io.Writer] //", "] //", "@[implements: |] //"},
		{"http.ResponseWriter, io.Writer] //", "St] //", "@[implements: St|] //"},
		{"Store[K, V]]", "Store[]]", "Store[|]]"},
		{"Store[K, V]]", "]", "@[implements: |]\n\tCac"},
		{"@[implements: http.ResponseWriter, io.Writer] //", "@[] //", "@[|] //"},
	} {
		s.edit(name, c.old, c.new)
		own, all := s.items(name, c.mark)
		t.Logf("%s: %q %d %q", c.mark, own, len(all), all[:min(len(all), 25)])
		s.edit(name, c.new, c.old)
	}
	s.stop(served)
	_ = slices.Sort[[]string]
	_ = strings.Cut
}

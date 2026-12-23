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
enum Level int { Low, High }

enum Tree[T any] { Leaf(v T); Node(l, r *Tree[T]) }

func main() {
	fmt.Println(recorder{}.status, &Cache[int, int]{}, plain(1), Level.Low, Tree[int].Leaf(1))
}

type Shower interface{ Show() string }

@[implements: Shower]
type shown struct{}

func (*shown) Show() string { return "" }

@[implements: interface{ Far() }]
type far struct{}
`

// TestGoplsImplements checks what an editor gets for the attribute implements of a type.
func TestGoplsImplements(t *testing.T) {
	const name, other = "x.gty", "y.gty"
	s, served := startGotySession(t, map[string]string{
		"go.mod": enumFiles["go.mod"], name: implementsSource, other: "package main\n\nfunc (far) Far() {}\n",
	})
	s.open(name)
	s.wait(name)

	for _, c := range []struct {
		mark, hover string
		def         string // the end of it
		refs        []string
	}{
		{"@[impl|ements: http", "```goty\n@[implements]\n```\n\nThe interfaces that the type implements, or a pointer to it", "", nil},
		{"http.Response|Writer, io", "```go\ntype ResponseWriter interface {", "net/http/server.go:97:", nil},
		{"io.Wr|iter]", "```go\ntype Writer interface {", "io/io.go:99:", nil},
		{"type reco|rder", "```goty\n@[implements: http.ResponseWriter, io.Writer]\ntype recorder struct { // size=24 (0x18)\n\thttp.ResponseWriter\n\tstatus int\n}\n```\n\n---\n\nrecorder keeps the status.", "x.gty:13:recorder", nil},
		{"&Cac|he[int", "```goty\n@[implements: Store[K, V]]\ntype Cache[K comparable, V any] struct{ values map[K]V }\n```\n\n---\n\nCache is in memory.", "x.gty:21:Cache", nil},
		{"St|ore[K, V]]", "```go", "x.gty:9:Store", []string{"x.gty:20:Store", "x.gty:9:Store"}},
		{"Store[|K, V]]", "```go\ntype parameter K comparable\n```", "x.gty:21:K", []string{"x.gty:20:K", "x.gty:21:K", "x.gty:21:K"}},
		{"map[|K]V }", "```go\ntype parameter K comparable\n```", "x.gty:21:K", []string{"x.gty:20:K", "x.gty:21:K", "x.gty:21:K"}},
		{"Tree[|T any", "```go\ntype parameter T any\n```", "x.gty:31:T", []string{"x.gty:31:T", "x.gty:31:T", "x.gty:31:T"}},
		{"fmt.String|er]", "```go\ntype Stringer interface {", "fmt/print.go:63:", nil},
		{"enum Le|vel", "```goty\n@[json, implements: fmt.Stringer]\nenum Level int { Low, High }\n```", "x.gty:29:Level", nil},
	} {
		if got := s.hover(name, c.mark); !strings.HasPrefix(got, c.hover) {
			t.Errorf("hover at %s: %q, want %q", c.mark, got, c.hover)
		}
		if got := s.places("textDocument/definition", s.params(name, c.mark)); c.def != "" && (len(got) != 1 || !strings.HasSuffix(got[0], c.def)) {
			t.Errorf("definition at %s: %q", c.mark, got)
		}
		params := s.params(name, c.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); c.refs != nil && !slices.Equal(got, c.refs) {
			t.Errorf("references at %s: %q", c.mark, got)
		}
	}
	for _, c := range []struct {
		mark, to string
		want     []string
	}{
		{"type |Store", "S", []string{"x.gty:20:Store=S", "x.gty:9:Store=S"}},
		{"Store[|K, V]]", "Key", []string{"x.gty:20:K=Key", "x.gty:21:K=Key", "x.gty:21:K=Key"}},
		{"Cache[K comparable, |V any", "W", []string{"x.gty:20:V=W", "x.gty:21:V=W", "x.gty:21:V=W"}},
		{"Leaf(v |T", "X", []string{"x.gty:31:T=X", "x.gty:31:T=X", "x.gty:31:T=X"}},
		{"Get(k |K)", "X", []string{"x.gty:26:K=X", "x.gty:26:K=X"}},
		{"type rec|order", "rec", []string{"x.gty:11:recorder=rec", "x.gty:13:recorder=rec", "x.gty:34:recorder=rec"}},
		{"{ |Show()", "Display", []string{"x.gty:37:Show=Display", "x.gty:42:Show=Display"}},
	} {
		if got := s.rename(name, c.mark, c.to); !slices.Equal(got, c.want) {
			t.Errorf("rename at %s: %q", c.mark, got)
		}
	}
	for _, c := range []struct{ to, want string }{
		{"V", "goty-lsp cannot use the name V: the declaration of the type has another V"},
		{"use", "goty-lsp cannot use the name use: it is a keyword of goty"},
		{"a b", `goty-lsp cannot use the name \"a b\" for a type parameter`},
	} {
		params := s.params(name, "Store[|K, V]]")
		params["newName"] = c.to
		if m := s.request("textDocument/rename", params); !strings.Contains(string(m.Error), c.want) {
			t.Errorf("rename to %s: %s, %s", c.to, m.Result, m.Error)
		}
	}
	params := s.params(name, "(*shown) |Show()")
	params["newName"] = "Display"
	if m := s.request("textDocument/rename", params); !strings.Contains(string(m.Error), "would make *example.com/m.shown no longer assignable to interface Shower") {
		t.Errorf("rename of a method: %s, %s", m.Result, m.Error)
	}
	tokens := s.tokens(name, map[string]any{"uri": s.uri(name)})
	if got, want := tokens["12"], []string{"12:http:namespace", "12:ResponseWriter:type", "12:io:namespace", "12:Writer:type"}; !slices.Equal(got, want) {
		t.Errorf("semantic tokens: %q", got)
	}
	if got := s.format(name); len(got) > 0 {
		t.Errorf("format: %q", got)
	}

	const unused = `x.gty:5:"io": "io" imported and not used`
	const list = "http.ResponseWriter, io.Writer] //"
	for _, c := range []struct {
		old, new, mark string
		want, others   string // some of the labels that there have to be, and some that cannot be there
	}{
		{"@[implements: " + list, "@[] //", "@[|] //", "implements", "json flag required Store"},
		{"@[implements: " + list, "@[im //", "@[im| //", "implements", "json"},
		{"@[json, implements: fmt.Stringer]", "@[json, ]", "@[json, |]", "flag implements", "json"},
		{"@[json, implements: fmt.Stringer]", "@[|, json]", "@[|, json]", "", "implements json"},
		{"enum Tree", "@[i]\nenum Tree", "@[i|]\nenum Tree", "implements", "json flag"},
		{list, "] //", "@[implements: |] //", "Store any error io http interface", "recorder plain int string comparable"},
		{list, "http.ResponseWriter, ] //", "http.ResponseWriter, |] //", "Store any error io http interface", "recorder plain int"},
		{list, "\n\thttp.ResponseWriter, // a\n\t\n] //", "// a\n\t|\n] //", "Store any error io http interface", "recorder plain int"},
		{list, "http.ResponseWriter, io.] //", "http.ResponseWriter, io.|] //", "Reader Writer", "PipeReader"},
		{list, "htt, int] //", "@[implements: htt|, int] //", "http", ""},
		{list, "St] //", "@[implements: St|] //", "Store", "string struct"},
		{"Store[K, V]]", "Store[]]", "Store[|]]\n", "K int string", ""},

		// In other places of the list, also if there is no space.
		{list, ", io.Writer] //", "@[implements: |, io.Writer] //", "Store any error io http interface", "recorder plain int"},
		{list, "http.ResponseWriter, , io.Writer] //", "http.ResponseWriter, |, io.Writer] //", "Store any io http", "recorder plain int"},
		{list, "http.ResponseWriter,, io.Writer] //", "http.ResponseWriter,|, io.Writer] //", "Store any io http", "recorder plain int"},
		{list, "http.ResponseWriter,] //", "http.ResponseWriter,|] //", "Store any io http", "recorder plain int"},
		{" " + list, "] //", "@[implements:|] //", "Store any io http", "recorder plain int"},
		{list, "http., io.Writer] //", "http.|, io.Writer] //", "Handler", "Header"},
		{list, "St, io.Writer] //", "@[implements: St|, io.Writer] //", "Store", "string struct"},
		// Without the bracket.
		{list, "// both\n//", "@[implements: |// both\n//", "Store any error io http", "recorder plain int"},
		{list, "http.ResponseWriter, //", "http.ResponseWriter, |//", "Store any error io http", "recorder plain int"},
		{list, "io. //", "@[implements: io.| //", "Reader Writer", "PipeReader"},
		{list, "St //", "@[implements: St| //", "Store", "string struct"},
		// Without the type.
		{"enum Tree", "@[implements: ]\n\nenum Tree", "@[implements: |]\n\nenum Tree", "Store any error io http", "recorder plain int"},
		{"func main", "@[implements: ]\n\nfunc main", "@[implements: |]\n\nfunc main", "Store any error io http", "recorder plain int"},
		{"func main", "@[implements: io.Reader, io.]\n\nfunc main", "io.Reader, io.|]\n\nfunc main", "Writer", "PipeReader"},
		{"func main", "@[implements: St\n\nfunc main", "@[implements: St|\n\nfunc main", "Store", "string struct"},
		{"func main", "@[implements: \n\nfunc main", "@[implements: |\n\nfunc main", "Store", "string struct"},
		{"\tplain int", "\t@[implements: ]\n", "\t@[implements: |]\n", "Store any", "recorder"},
		// Packages that the file does not import.
		{list, "sort.] //", "@[implements: sort.|] //", "Interface", "Slice"},
		{list, "sort.In] //", "@[implements: sort.In|] //", "Interface", "Slice"},
		{"@[implements: Store[K, V]]", "@[implements: ]", "@[implements: |]\n\tCac", "Store", "Cache"},
	} {
		s.edit(name, c.old, strings.Replace(c.new, "|", "", 1))
		_, got := s.items(name, c.mark)
		for _, label := range strings.Fields(c.want) {
			if !slices.Contains(got, label) {
				t.Errorf("completions at %s: there is no %s in %q", c.mark, label, got)
			}
		}
		for _, label := range strings.Fields(c.others) {
			if slices.Contains(got, label) {
				t.Errorf("completions at %s: there is %s", c.mark, label)
			}
		}
		s.edit(name, strings.Replace(c.new, "|", "", 1), c.old)
	}
	s.wait(name)
	s.edit(name, "@[implements: "+list, "@[impl] //")
	if !s.accept(name, "@[impl|] //", "implements") || !strings.Contains(s.texts[name], "@[implements: ] //") {
		t.Errorf("completion of implements:\n%s", s.texts[name])
	}
	s.edit(name, "@[implements: ] //", "@[implements: "+list)
	s.wait(name)

	for _, c := range []struct {
		old, new string
		want     []string
	}{
		{"io.Writer] //", "io.Writer, http.Flusher] //", []string{"x.gty:12:http.Flusher: *recorder does not implement http.Flusher (missing method Flush)"}},
		{"io.Writer] //", "http.Header] //", []string{unused, "x.gty:12:http.Header: recorder cannot implement http.Header: it is not an interface"}},
		{"io.Writer] //", "comparable] //", []string{unused, "x.gty:12:comparable: cannot use type comparable outside a type constraint: interface is (or embeds) comparable"}},
		{"io.Writer] //", "Stor] //", []string{unused, "x.gty:12:Stor: undefined: Stor"}},
		{"io.Writer] //", "Store] //", []string{unused, "x.gty:12:Store: cannot use generic type Store[K comparable, V any] without instantiation"}},
		{"Store[K, V]]", "Store[V, V]]", []string{"x.gty:20:Store[V, V]: *Cache[K, V] does not implement Store[V, V] (wrong type for method Get)\n\t\thave Get(K) (V, bool)\n\t\twant Get(V) (V, bool)", "x.gty:20:V: V does not satisfy comparable"}},
		{"Store[K, V]]", "Store[K, V], json]", []string{"x.gty:20:json: undefined: json: the attribute implements must be the last one, because all that is after it are interfaces"}},
		{"json, implements", "json, impl", []string{"x.gty:28:impl: fmt.Stringer: unknown attribute impl: an enum can have flag, json, sql, implements"}},
		{"@[implements: Store[K, V]]", "@[implements]", []string{"x.gty:20:implements: the attribute implements needs interfaces: @[implements: io.Reader]"}},
		{"type recorder", "type (\n\tother int\n)\n\ntype recorder", []string{"x.gty:12:: the attributes of a type in a group must come before it, inside the parentheses"}},
	} {
		s.edit(name, c.old, c.new)
		s.wait(name, c.want...)
		s.edit(name, c.new, c.old)
		s.wait(name)
	}

	// The method is in another file.
	s.open(other)
	s.wait(other)
	for range 2 {
		s.edit(other, "Far()", "Near()")
		s.wait(name, "x.gty:44:interface{ Far() }: *far does not implement interface{Far()} (missing method Far)")
		s.edit(other, "Near()", "Far()")
		s.wait(name)
	}
	s.stop(served)
}

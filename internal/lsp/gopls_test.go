package lsp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// goplsForTest returns the gopls to run goty-lsp with. Without one, the test
// is skipped, unless GOTY_REQUIRE_GOPLS=1, which installs it if needed.
func goplsForTest(t *testing.T) string {
	t.Helper()
	if os.Getenv("GOTY_REQUIRE_GOPLS") == "1" {
		path, err := FindGopls(os.Stderr)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	if path := os.Getenv("GOTY_GOPLS"); path != "" {
		return path
	}
	if cache, err := os.UserCacheDir(); err == nil {
		path := filepath.Join(cache, "goty", "gopls", GoplsVersion, "gopls")
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	t.Skipf("no gopls %s: set GOTY_GOPLS or GOTY_REQUIRE_GOPLS=1", GoplsVersion)
	return ""
}

// An lspClient is a minimal editor talking to goty-lsp.
type lspClient struct {
	t      *testing.T
	s      *stream
	mu     sync.Mutex
	nextID int
	calls  map[string]chan message
	notes  chan message
	errs   []string // the server's error logs

	tokenTypes []string // the server's, for semantic tokens
}

func newLSPClient(t *testing.T, r io.Reader, w io.Writer) *lspClient {
	c := &lspClient{t: t, s: newStream(r, w), calls: map[string]chan message{}, notes: make(chan message, 1000)}
	go func() {
		for {
			body, err := c.s.read()
			if err != nil {
				close(c.notes)
				return
			}
			var m message
			if err := json.Unmarshal(fromVSCode(body), &m); err != nil {
				t.Errorf("client: %v in %s", err, body)
				continue
			}
			switch {
			case m.isResponse():
				c.mu.Lock()
				ch := c.calls[string(m.ID)]
				c.mu.Unlock()
				if ch != nil {
					ch <- m
				}
			case m.isRequest():
				// Accept whatever the server asks, and keep reading: the server can be
				// waiting for that to read what the test writes.
				go c.s.writeJSON(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": nil})
			default:
				if m.Method == "window/logMessage" {
					var log struct {
						Type    int    `json:"type"`
						Message string `json:"message"`
					}
					if json.Unmarshal(m.Params, &log) == nil && log.Type == 1 {
						c.mu.Lock()
						c.errs = append(c.errs, log.Message)
						c.mu.Unlock()
					}
				}
				c.notes <- m
			}
		}
	}()
	return c
}

func (c *lspClient) notify(method string, params any) {
	c.t.Helper()
	if err := c.s.writeJSON(asVSCode(notification(method, params))); err != nil {
		c.t.Fatal(err)
	}
}

// call sends a request and returns its result; it fails the test on an
// error response.
func (c *lspClient) call(method string, params any) json.RawMessage {
	c.t.Helper()
	m := c.request(method, params)
	if len(m.Error) > 0 || len(m.Result) == 0 {
		c.t.Fatalf("%s: error %s", method, m.Error)
	}
	return m.Result
}

// request sends a request and returns the response.
func (c *lspClient) request(method string, params any) message {
	c.t.Helper()
	return c.answer(method, c.send(method, params))
}

// send sends a request. The response gets to the channel.
func (c *lspClient) send(method string, params any) <-chan message {
	c.t.Helper()
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	ch := make(chan message, 1)
	c.calls[fmt.Sprint(id)] = ch
	c.mu.Unlock()
	if err := c.s.writeJSON(asVSCode(request{JSONRPC: "2.0", ID: id, Method: method, Params: params})); err != nil {
		c.t.Fatal(err)
	}
	return ch
}

// answer returns the response that gets to ch.
func (c *lspClient) answer(method string, ch <-chan message) message {
	c.t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(60 * time.Second):
		c.t.Fatalf("%s: no answer", method)
	}
	return message{}
}

type publishedDiagnostics struct {
	URI         string `json:"uri"`
	Version     int32  `json:"version"`
	Diagnostics []struct {
		Range   textRange `json:"range"`
		Message string    `json:"message"`
	} `json:"diagnostics"`
}

// waitDiagnostics waits until the server publishes diagnostics for uri
// that satisfy ok, and returns them. Other diagnostics it sees are kept in
// seen by URI.
func (c *lspClient) waitDiagnostics(uri string, seen map[string]publishedDiagnostics, ok func(publishedDiagnostics) bool) publishedDiagnostics {
	c.t.Helper()
	deadline := time.After(60 * time.Second)
	for {
		select {
		case m, open := <-c.notes:
			if !open {
				c.t.Fatal("server closed the connection")
			}
			if m.Method != "textDocument/publishDiagnostics" {
				continue
			}
			var d publishedDiagnostics
			if err := json.Unmarshal(m.Params, &d); err != nil {
				c.t.Fatal(err)
			}
			if seen != nil {
				seen[d.URI] = d
			}
			if d.URI == uri && ok(d) {
				return d
			}
		case <-deadline:
			c.t.Fatalf("no diagnostics as expected for %s; seen: %+v", uri, seen)
		}
	}
}

// startGotyLSP runs goty-lsp with gopls and an editor that has the folders
// dirs open, up to the initialized notification. The channel gets what Serve
// returns.
func startGotyLSP(t *testing.T, gopls string, dirs ...string) (*lspClient, <-chan error) {
	t.Helper()
	t.Setenv("GOTOOLCHAIN", "local")
	if os.Getenv("GOFLAGS") == "" {
		t.Setenv("GOFLAGS", "-mod=mod")
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	served := make(chan error, 1)
	go func() {
		served <- Serve(ctx, inR, outW, Options{Gopls: gopls, Stderr: newTestWriter(t), Trace: traceFile()})
		outW.Close()
	}()
	c := newLSPClient(t, outR, inW)
	c.initialize(dirs...)
	return c, served
}

// initialize starts the session with the folders dirs open, up to the
// initialized notification.
func (c *lspClient) initialize(dirs ...string) {
	c.t.Helper()
	var folders []any
	for _, dir := range dirs {
		folders = append(folders, map[string]any{"uri": uriFromPath(dir), "name": filepath.Base(dir)})
	}
	var res struct {
		Capabilities struct {
			SemanticTokensProvider struct {
				Legend struct {
					TokenTypes []string `json:"tokenTypes"`
				} `json:"legend"`
			} `json:"semanticTokensProvider"`
		} `json:"capabilities"`
	}
	json.Unmarshal(c.call("initialize", map[string]any{
		"processId":        nil,
		"rootUri":          uriFromPath(dirs[0]),
		"workspaceFolders": folders,
		"capabilities": map[string]any{
			"workspace": map[string]any{
				"didChangeWatchedFiles": map[string]any{"dynamicRegistration": true},
				"workspaceEdit":         map[string]any{"documentChanges": true},
			},
			"textDocument": map[string]any{
				"hover":              map[string]any{"contentFormat": []string{"markdown"}},
				"publishDiagnostics": map[string]any{"versionSupport": true},
				"codeAction": map[string]any{
					"dataSupport": true, "resolveSupport": map[string]any{"properties": []string{"edit"}},
				},
				"completion":     map[string]any{"completionItem": map[string]any{"snippetSupport": true}},
				"documentSymbol": map[string]any{"hierarchicalDocumentSymbolSupport": true},
				"semanticTokens": map[string]any{
					"requests":       map[string]any{"range": true, "full": true},
					"tokenTypes":     []string{"namespace", "type", "parameter", "variable", "property", "function", "method", "keyword", "string", "number", "operator", "comment"},
					"tokenModifiers": []string{"definition"},
					"formats":        []string{"relative"},
				},
			},
		},
		// By default, gopls answers what it knows after 100ms, which is not all if the
		// machine is slow or the cache is empty.
		"initializationOptions": map[string]any{"semanticTokens": true, "completionBudget": "30s", "hints": map[string]any{"parameterNames": true}},
	}), &res)
	c.tokenTypes = res.Capabilities.SemanticTokensProvider.Legend.TokenTypes
	c.notify("initialized", map[string]any{})
}

// TestGopls runs goty-lsp with the real gopls on a module that mixes .go
// and .gty files.
func TestGopls(t *testing.T) {
	gopls := goplsForTest(t)
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":    "module example.com/m\n\ngo 1.27\n",
		"lib.gty":   "package m\n\n// Greet returns a greeting.\nfunc Greet(name string) string { return \"hola \" + name }\n",
		"main.go":   "package m\n\nfunc see() string { return Greet(\"x\") }\n",
		"bad.gty":   "package m\n\nvar _ int = \"s\"\n",
		"sub/x.gty": "package sub\n\nconst X = 1\n",
	}
	for name, text := range files {
		writeFile(t, filepath.Join(dir, name), text)
	}
	uri := func(name string) string { return uriFromPath(filepath.Join(dir, name)) }
	c, served := startGotyLSP(t, gopls, dir)
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": uri("main.go"), "languageId": "go", "version": 1, "text": files["main.go"],
	}})

	// gopls reports errors in a .gty file nobody opened, on the .gty
	// file, and main.go sees what lib.gty declares.
	seen := map[string]publishedDiagnostics{}
	bad := c.waitDiagnostics(uri("bad.gty"), seen, func(d publishedDiagnostics) bool { return len(d.Diagnostics) > 0 })
	if len(bad.Diagnostics) != 1 || !strings.Contains(bad.Diagnostics[0].Message, "cannot use \"s\"") || bad.Diagnostics[0].Range.Start.Line != 2 {
		t.Errorf("bad.gty diagnostics: %+v", bad.Diagnostics)
	}
	// gopls may first publish what it found before it had the virtual files
	// (undefined: Greet), from the load it does when initialized; main.go is
	// open, so gopls publishes it again once it has them.
	if d, ok := seen[uri("main.go")]; !ok || len(d.Diagnostics) > 0 {
		c.waitDiagnostics(uri("main.go"), seen, func(d publishedDiagnostics) bool { return len(d.Diagnostics) == 0 })
	}

	atGreet := map[string]any{
		"textDocument": map[string]any{"uri": uri("main.go")},
		"position":     map[string]any{"line": 2, "character": 28},
	}
	var hover struct {
		Contents struct {
			Value string `json:"value"`
		} `json:"contents"`
	}
	json.Unmarshal(c.call("textDocument/hover", atGreet), &hover)
	if !strings.Contains(hover.Contents.Value, "Greet returns a greeting") || !strings.Contains(hover.Contents.Value, "func Greet(name string) string") {
		t.Errorf("hover: %q", hover.Contents.Value)
	}

	type location struct {
		URI   string    `json:"uri"`
		Range textRange `json:"range"`
	}
	var defs []location
	json.Unmarshal(c.call("textDocument/definition", atGreet), &defs)
	if len(defs) != 1 || defs[0].URI != uri("lib.gty") || defs[0].Range.Start != (position{3, 5}) {
		t.Errorf("definition: %+v", defs)
	}

	var refs []location
	json.Unmarshal(c.call("textDocument/references", map[string]any{
		"textDocument": map[string]any{"uri": uri("lib.gty")},
		"position":     map[string]any{"line": 3, "character": 6},
		"context":      map[string]any{"includeDeclaration": true},
	}), &refs)
	got := map[string]bool{}
	for _, r := range refs {
		got[fmt.Sprintf("%s:%d", filepath.Base(pathFromURI(r.URI)), r.Range.Start.Line)] = true
	}
	if len(refs) != 2 || !got["lib.gty:3"] || !got["main.go:2"] {
		t.Errorf("references: %+v", refs)
	}

	var edit struct {
		DocumentChanges []struct {
			TextDocument struct {
				URI     string `json:"uri"`
				Version int32  `json:"version"`
			} `json:"textDocument"`
			Edits []struct {
				NewText string `json:"newText"`
			} `json:"edits"`
		} `json:"documentChanges"`
	}
	json.Unmarshal(c.call("textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uri("main.go")},
		"position":     map[string]any{"line": 2, "character": 28},
		"newName":      "Saluda",
	}), &edit)
	renamed := map[string]int32{}
	for _, dc := range edit.DocumentChanges {
		for _, e := range dc.Edits {
			if e.NewText != "Saluda" {
				t.Errorf("rename edit in %s: %q", dc.TextDocument.URI, e.NewText)
			}
		}
		renamed[dc.TextDocument.URI] = dc.TextDocument.Version
	}
	// lib.gty is not open in the editor: its edit has version 0, as for
	// files on disk.
	if v, ok := renamed[uri("lib.gty")]; len(renamed) != 2 || !ok || v != 0 || renamed[uri("main.go")] != 1 {
		t.Errorf("rename: %+v", edit.DocumentChanges)
	}

	// Editing lib.gty in the editor reaches gopls: main.go loses Greet.
	c.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": uri("lib.gty"), "languageId": "goty", "version": 1, "text": files["lib.gty"],
	}})
	c.notify("textDocument/didChange", map[string]any{
		"textDocument": map[string]any{"uri": uri("lib.gty"), "version": 2},
		"contentChanges": []any{map[string]any{
			"range": map[string]any{"start": map[string]any{"line": 3, "character": 5}, "end": map[string]any{"line": 3, "character": 10}},
			"text":  "Hola",
		}},
	})
	c.waitDiagnostics(uri("main.go"), nil, func(d publishedDiagnostics) bool {
		return len(d.Diagnostics) > 0 && strings.Contains(d.Diagnostics[0].Message, "undefined: Greet")
	})
	var hola []location
	json.Unmarshal(c.call("textDocument/definition", map[string]any{
		"textDocument": map[string]any{"uri": uri("lib.gty")},
		"position":     map[string]any{"line": 3, "character": 6},
	}), &hola)
	if len(hola) != 1 || hola[0].URI != uri("lib.gty") {
		t.Errorf("definition in the edited lib.gty: %+v", hola)
	}

	c.stop(served)
}

// stop shuts the server down, and fails the test if Serve fails or the
// server logged errors.
func (c *lspClient) stop(served <-chan error) {
	c.t.Helper()
	c.call("shutdown", nil)
	c.notify("exit", nil)
	select {
	case err := <-served:
		if err != nil {
			c.t.Errorf("Serve: %v", err)
		}
	case <-time.After(30 * time.Second):
		c.t.Fatal("Serve did not return after exit")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, msg := range c.errs {
		c.t.Errorf("error log: %s", msg)
	}
}

// TestGoplsReload checks that gopls loads the packages made only of .gty
// files, as it loads its workspace, even those only a full load of the
// workspace finds: tests in a package of their own, a module nested in a
// folder, a folder without a module and the module around a folder.
func TestGoplsReload(t *testing.T) {
	gopls := goplsForTest(t)
	base := t.TempDir()
	mod, adhoc, sub := filepath.Join(base, "mod"), filepath.Join(base, "adhoc"), filepath.Join(base, "outer", "sub")
	for name, text := range map[string]string{
		"mod/go.mod":        "module example.com/r\n\ngo 1.27\n",
		"mod/p/p.gty":       "package p\n\nconst P = 1\n",
		"mod/p/p_test.gty":  "package p_test\n\nimport \"example.com/r/p\"\n\nvar _ = p.Nonexistent\n",
		"mod/nested/go.mod": "module example.com/nested\n\ngo 1.27\n",
		"mod/nested/n.gty":  "package nested\n\nvar _ int = \"n\"\n",
		"adhoc/x.gty":       "package x\n\nvar _ = y\n",
		// A folder inside a module: gopls loads the whole module.
		"outer/go.mod":    "module example.com/outer\n\ngo 1.27\n",
		"outer/o.gty":     "package outer\n\nvar _ = z\n",
		"outer/sub/s.gty": "package sub\n",
	} {
		writeFile(t, filepath.Join(base, name), text)
	}
	c, served := startGotyLSP(t, gopls, mod, adhoc, sub)
	want := map[string]string{
		uriFromPath(filepath.Join(mod, "p", "p_test.gty")): "undefined: p.Nonexistent",
		uriFromPath(filepath.Join(mod, "nested", "n.gty")): "cannot use \"n\"",
		uriFromPath(filepath.Join(adhoc, "x.gty")):         "undefined: y",
		uriFromPath(filepath.Join(base, "outer", "o.gty")): "undefined: z",
	}
	seen := map[string]publishedDiagnostics{}
	for uri, msg := range want {
		ok := func(d publishedDiagnostics) bool {
			return len(d.Diagnostics) == 1 && strings.Contains(d.Diagnostics[0].Message, msg)
		}
		if d, done := seen[uri]; !done || !ok(d) {
			c.waitDiagnostics(uri, seen, ok)
		}
	}
	c.stop(served)
}

// A testWriter sends gopls's log to the test log until the test ends.
type testWriter struct {
	t    *testing.T
	mu   sync.Mutex
	done bool
}

func newTestWriter(t *testing.T) *testWriter {
	w := &testWriter{t: t}
	t.Cleanup(func() {
		w.mu.Lock()
		w.done = true
		w.mu.Unlock()
	})
	return w
}

func (w *testWriter) Write(b []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.done {
		w.t.Logf("gopls: %s", strings.TrimRight(string(b), "\n"))
	}
	return len(b), nil
}

// traceFile returns the file that GOTY_TRACE names, for the messages that pass
// through goty-lsp in a test; nil without it.
func traceFile() io.Writer {
	if path := os.Getenv("GOTY_TRACE"); path != "" {
		f, _ := os.Create(path)
		return f
	}
	return nil
}

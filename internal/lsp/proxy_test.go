package lsp

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// A peer is the test's end of one side of the proxy: the editor or gopls.
type peer struct {
	t    *testing.T
	name string
	s    *stream
	in   chan []byte
}

func newPeer(t *testing.T, name string, r io.Reader, w io.Writer) *peer {
	pe := &peer{t: t, name: name, s: newStream(r, w), in: make(chan []byte, 100)}
	go func() {
		for {
			body, err := pe.s.read()
			if err != nil {
				close(pe.in)
				return
			}
			pe.in <- fromVSCode(body)
		}
	}()
	return pe
}

var (
	goplsDrive  = regexp.MustCompile(`file:///([A-Z]):`)
	vscodeDrive = regexp.MustCompile(`file:///([a-z])%3A`)
)

// asVSCode returns a message in JSON with the URIs of Windows paths as VS Code
// writes them, which is not how gopls does: file:///c%3A/dir for
// file:///C:/dir.
func asVSCode(v any) any {
	body, err := json.Marshal(v)
	if err != nil {
		return v
	}
	return json.RawMessage(goplsDrive.ReplaceAllFunc(body, func(m []byte) []byte {
		return []byte("file:///" + strings.ToLower(string(m[8])) + "%3A")
	}))
}

// fromVSCode returns a message with the URIs that asVSCode changes as they
// were. The proxy may pass them on to gopls, or back, either way.
func fromVSCode(body []byte) []byte {
	return vscodeDrive.ReplaceAllFunc(body, func(m []byte) []byte {
		return []byte("file:///" + strings.ToUpper(string(m[8])) + ":")
	})
}

func (pe *peer) send(v any) {
	pe.t.Helper()
	if pe.name == "editor" {
		v = asVSCode(v)
	}
	if err := pe.s.writeJSON(v); err != nil {
		pe.t.Fatalf("%s: sending: %v", pe.name, err)
	}
}

// recv returns the next message the proxy sent this peer, decoded.
func (pe *peer) recv() map[string]any {
	pe.t.Helper()
	select {
	case body, ok := <-pe.in:
		if !ok {
			pe.t.Fatalf("%s: connection closed", pe.name)
		}
		var v map[string]any
		if err := json.Unmarshal(body, &v); err != nil {
			pe.t.Fatalf("%s: %v in %s", pe.name, err, body)
		}
		return v
	case <-time.After(10 * time.Second):
		pe.t.Fatalf("%s: no message", pe.name)
	}
	return nil
}

// expect receives the next message and checks that it is a message with
// this method whose fields include want (see includes).
func (pe *peer) expect(method string, want any) map[string]any {
	pe.t.Helper()
	m := pe.recv()
	if got, _ := m["method"].(string); got != method {
		pe.t.Fatalf("%s: got %v, want method %q", pe.name, m, method)
	}
	if want != nil && !includes(m["params"], normalize(want)) {
		pe.t.Fatalf("%s: %s params\n%v\ndo not include\n%v", pe.name, method, m["params"], normalize(want))
	}
	return m
}

// expectNone checks that the proxy sends this peer nothing for a moment.
func (pe *peer) expectNone() {
	pe.t.Helper()
	select {
	case body := <-pe.in:
		pe.t.Fatalf("%s: unexpected message %s", pe.name, body)
	case <-time.After(200 * time.Millisecond):
	}
}

// normalize turns v into what decoding it from JSON gives.
func normalize(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var out any
	json.Unmarshal(b, &out)
	return out
}

// includes reports whether got has every field of want, recursively in
// objects and arrays of the same length; other values must be equal.
func includes(got, want any) bool {
	if ws, ok := want.([]any); ok {
		gs, ok := got.([]any)
		if !ok || len(gs) != len(ws) {
			return false
		}
		for i := range ws {
			if !includes(gs[i], ws[i]) {
				return false
			}
		}
		return true
	}
	wm, ok := want.(map[string]any)
	if !ok {
		return reflect.DeepEqual(got, want)
	}
	gm, ok := got.(map[string]any)
	if !ok {
		return false
	}
	for k, w := range wm {
		if !includes(gm[k], w) {
			return false
		}
	}
	return true
}

// startProxy runs a proxy between a fake editor and a fake gopls.
func startProxy(t *testing.T) (editor, gopls *peer, done chan error) {
	edIn, pxOut := io.Pipe()
	pxIn, edOut := io.Pipe()
	gpIn, pxToGp := io.Pipe()
	pxFromGp, gpOut := io.Pipe()
	p := newProxy(newStream(pxIn, pxOut), newStream(pxFromGp, pxToGp), io.Discard)
	done = make(chan error, 1)
	go func() { done <- p.fromClient() }()
	go p.fromServer()
	t.Cleanup(func() {
		for _, c := range []io.Closer{edIn, pxOut, pxIn, edOut, gpIn, pxToGp, pxFromGp, gpOut} {
			c.Close()
		}
	})
	return newPeer(t, "editor", edIn, edOut), newPeer(t, "gopls", gpIn, gpOut), done
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// remove removes a file. On Windows, it waits until nobody is reading it.
func remove(t *testing.T, path string) {
	t.Helper()
	var err error
	for range 100 {
		if err = os.Remove(path); err == nil || runtime.GOOS != "windows" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
}

type obj = map[string]any

func rng(l1, c1, l2, c2 int) obj {
	return obj{"start": obj{"line": l1, "character": c1}, "end": obj{"line": l2, "character": c2}}
}

// initialize goes through initialize and initialized for a workspace at dir.
func initialize(t *testing.T, editor, gopls *peer, dir, encoding string) {
	t.Helper()
	editor.send(obj{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": obj{
		"rootUri":          uriFromPath(dir),
		"workspaceFolders": []obj{{"uri": uriFromPath(dir), "name": "w"}},
		"capabilities":     obj{"workspace": obj{"didChangeWatchedFiles": obj{"dynamicRegistration": true}}},
	}})
	gopls.expect("initialize", obj{"rootUri": uriFromPath(dir)})
	gopls.send(obj{"jsonrpc": "2.0", "id": 1, "result": obj{"capabilities": obj{"positionEncoding": encoding}}})
	if m := editor.recv(); m["id"] != 1.0 {
		t.Fatalf("editor: got %v, want the initialize response", m)
	}
	editor.send(obj{"jsonrpc": "2.0", "method": "initialized", "params": obj{}})
	gopls.expect("initialized", nil)
}

func TestProxy(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "w@1") // VS Code writes @ as %40
	a, aGo := filepath.Join(dir, "a.gty"), filepath.Join(dir, "a.go")
	e, eGo := filepath.Join(dir, "sub", "e.gty"), filepath.Join(dir, "sub", "e.go")
	writeFile(t, filepath.Join(dir, "go.mod"), "module w\n")
	writeFile(t, a, "package w\n\nvar A = 1\n")
	writeFile(t, filepath.Join(dir, "b.go"), "package w\n")
	writeFile(t, e, "package sub\n")
	for _, skipped := range []string{"testdata/c.gty", "_x/c.gty", ".x/c.gty", "vendor/c.gty", "_c.gty"} {
		writeFile(t, filepath.Join(dir, skipped), "package c\n")
	}
	clientA := strings.Replace(uriFromPath(a), "@", "%40", 1)

	editor, gopls, done := startProxy(t)
	initialize(t, editor, gopls, dir, "utf-16")

	// gopls gets the workspace's .gty files as virtual .go files with
	// version 0, as files on disk have.
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{
		"uri": uriFromPath(aGo), "languageId": "go", "version": 0, "text": "package w\n\nvar A = 1\n",
	}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(eGo), "text": "package sub\n"}})
	// Then gopls loads the workspace again, to find the virtual files: a
	// vendor/modules.txt file opens.
	trigger := uriFromPath(filepath.Join(dir, reloadTrigger))
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": trigger, "version": 1, "text": ""}})
	// The editor does not hear of the trigger.
	gopls.send(obj{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": obj{"uri": trigger, "diagnostics": []obj{}}})
	// The editor watches .gty files for goty-lsp along with the files gopls
	// asks it to watch.
	gopls.send(obj{"jsonrpc": "2.0", "id": 7, "method": "client/registerCapability", "params": obj{"registrations": []obj{
		{"id": "w", "method": "workspace/didChangeWatchedFiles", "registerOptions": obj{"watchers": []obj{{"globPattern": "**/*.go", "kind": 7}}}},
		{"id": "c", "method": "workspace/didChangeConfiguration"},
	}}})
	reg := editor.expect("client/registerCapability", obj{"registrations": []obj{
		{"id": "w", "registerOptions": obj{"watchers": []obj{{"globPattern": "**/*.go", "kind": 7}, {"globPattern": "**/*.{gty,goty}"}}}},
		{"id": "c"},
	}})
	if reg["id"] != float64(7) {
		t.Fatalf("registerCapability id: %v", reg["id"])
	}
	editor.send(obj{"jsonrpc": "2.0", "id": 7, "result": nil})
	gopls.expect("", nil)

	// Opening a .gty file in the editor opens the virtual file again, with
	// the editor's text and version.
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
		"uri": clientA, "languageId": "goty", "version": 3, "text": "package w\n\nvar A = 2\n",
	}}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{
		"uri": uriFromPath(aGo), "languageId": "go", "version": 3, "text": "package w\n\nvar A = 2\n",
	}})
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": obj{
		"textDocument":   obj{"uri": clientA, "version": 4},
		"contentChanges": []obj{{"range": rng(2, 9, 2, 9), "text": "0"}},
	}})
	gopls.expect("textDocument/didChange", obj{
		"textDocument":   obj{"uri": uriFromPath(aGo), "version": 4},
		"contentChanges": []obj{{"range": rng(2, 9, 2, 9), "text": "0"}},
	})

	// Saving a .gty file is an empty change for gopls: it must keep the
	// virtual file unsaved. Requests name the virtual file.
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didSave", "params": obj{"textDocument": obj{"uri": clientA}}})
	gopls.expect("textDocument/didChange", obj{
		"textDocument":   obj{"uri": uriFromPath(aGo), "version": 4},
		"contentChanges": []obj{{"text": ""}},
	})
	editor.send(obj{"jsonrpc": "2.0", "id": 2, "method": "textDocument/hover", "params": obj{
		"textDocument": obj{"uri": clientA}, "position": obj{"line": 2, "character": 4},
	}})
	gopls.expect("textDocument/hover", obj{"textDocument": obj{"uri": uriFromPath(aGo)}})

	// Answers name the .gty file, as the editor spells it while it has it
	// open.
	gopls.send(obj{"jsonrpc": "2.0", "id": 2, "result": obj{"contents": obj{
		"kind": "markdown", "value": "var A int\n\n[A](" + uriFromPath(aGo) + "#L3)",
	}}})
	if m := editor.recv(); !includes(m["result"], normalize(obj{"contents": obj{
		"value": "var A int\n\n[A](" + clientA + "#L3)",
	}})) {
		t.Fatalf("editor: hover answer %v", m)
	}
	gopls.send(obj{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": obj{
		"uri": uriFromPath(aGo), "diagnostics": []obj{},
	}})
	editor.expect("textDocument/publishDiagnostics", obj{"uri": clientA})

	// A .go file's text goes to gopls as it is, even if it names a .gty
	// file.
	bText := "package w\n\n// " + a + "\n"
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
		"uri": uriFromPath(filepath.Join(dir, "b.go")), "languageId": "go", "version": 1, "text": bText,
	}}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"text": bText}})

	// Closing it in the editor goes back to the file on disk.
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didClose", "params": obj{"textDocument": obj{"uri": clientA}}})
	gopls.expect("textDocument/didChange", obj{
		"textDocument":   obj{"uri": uriFromPath(aGo), "version": 0},
		"contentChanges": []obj{{"range": rng(2, 8, 2, 10), "text": "1"}},
	})

	// A real a.go takes the place of the virtual one, and the editor shows
	// an error on a.gty; messages about a.go are about the real file.
	writeFile(t, aGo, "package w\n")
	watched := obj{"jsonrpc": "2.0", "method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []obj{
		{"uri": uriFromPath(aGo), "type": 1},
	}}}
	editor.send(watched)
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uriFromPath(aGo)}})
	m := editor.expect("textDocument/publishDiagnostics", obj{"uri": uriFromPath(a)})
	if diags := m["params"].(obj)["diagnostics"].([]any); len(diags) != 1 || !strings.Contains(diags[0].(obj)["message"].(string), "both a.gty and a.go exist") {
		t.Fatalf("conflict diagnostics: %v", diags)
	}
	gopls.expect("workspace/didChangeWatchedFiles", watched["params"])
	gopls.send(obj{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": obj{
		"uri": uriFromPath(aGo), "diagnostics": []obj{},
	}})
	editor.expect("textDocument/publishDiagnostics", obj{"uri": uriFromPath(aGo)})
	editor.send(obj{"jsonrpc": "2.0", "id": 3, "method": "textDocument/hover", "params": obj{"textDocument": obj{"uri": clientA}}})
	gopls.expect("textDocument/hover", obj{"textDocument": obj{"uri": clientA}})

	// Without it, the virtual file comes back.
	remove(t, aGo)
	watched = obj{"jsonrpc": "2.0", "method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []obj{
		{"uri": uriFromPath(aGo), "type": 3},
	}}}
	editor.send(watched)
	editor.expect("textDocument/publishDiagnostics", obj{"uri": uriFromPath(a), "diagnostics": []obj{}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(aGo), "text": "package w\n\nvar A = 1\n"}})
	gopls.expect("workspace/didChangeWatchedFiles", watched["params"])

	// goty-lsp follows .gty files on disk itself; the events go on to
	// gopls about the virtual files.
	f, fGo := filepath.Join(dir, "f.gty"), filepath.Join(dir, "f.go")
	writeFile(t, f, "package w\n")
	editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []obj{
		{"uri": uriFromPath(f), "type": 1},
	}}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(fGo), "text": "package w\n"}})
	gopls.expect("workspace/didChangeWatchedFiles", obj{"changes": []obj{{"uri": uriFromPath(fGo), "type": 1}}})
	writeFile(t, f, "package w\n\nvar F int\n")
	editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []obj{
		{"uri": uriFromPath(f), "type": 2},
		{"uri": uriFromPath(filepath.Join(dir, "b.go")), "type": 2},
	}}})
	gopls.expect("textDocument/didChange", obj{"textDocument": obj{"uri": uriFromPath(fGo), "version": 0}})
	gopls.expect("workspace/didChangeWatchedFiles", obj{"changes": []obj{
		{"uri": uriFromPath(fGo), "type": 2},
		{"uri": uriFromPath(filepath.Join(dir, "b.go")), "type": 2},
	}})
	remove(t, f)
	editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []obj{
		{"uri": uriFromPath(f), "type": 3},
	}}})
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uriFromPath(fGo)}})
	gopls.expect("workspace/didChangeWatchedFiles", obj{"changes": []obj{{"uri": uriFromPath(fGo), "type": 3}}})

	// A deleted directory takes its .gty files with it.
	os.RemoveAll(filepath.Join(dir, "sub"))
	editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []obj{
		{"uri": uriFromPath(filepath.Join(dir, "sub")), "type": 3},
	}}})
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uriFromPath(eGo)}})
	gopls.expect("workspace/didChangeWatchedFiles", nil)

	// A .gty file outside the workspace is in gopls only while open.
	out := filepath.Join(dir, "testdata", "c.gty")
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
		"uri": uriFromPath(out), "languageId": "goty", "version": 1, "text": "package c\n",
	}}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(strings.TrimSuffix(out, ".gty") + ".go"), "version": 1}})
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didClose", "params": obj{"textDocument": obj{"uri": uriFromPath(out)}}})
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uriFromPath(strings.TrimSuffix(out, ".gty") + ".go")}})

	// gopls shows hints only in open files, and diagnoses files in no
	// package of the workspace only if they are open: in the virtual files
	// of .gty files the editor does not have open, goty-lsp drops them.
	for _, open := range []bool{false, true} {
		if open {
			editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
				"uri": uriFromPath(a), "languageId": "goty", "version": 5, "text": "package w\n\nvar A = 1\n",
			}}})
			gopls.expect("textDocument/didOpen", nil)
		}
		for _, tt := range []struct {
			diags        []obj
			closed, open int // how many the editor gets
		}{
			{[]obj{
				{"range": rng(1, 0, 1, 1), "severity": 4, "message": "a hint"},
				{"range": rng(1, 0, 1, 1), "severity": 2, "message": "a warning"},
			}, 1, 2},
			{[]obj{
				{"range": rng(0, 8, 0, 9), "severity": 2, "source": "go list", "message": "No packages found for open file " + aGo + "."},
				{"range": rng(2, 4, 2, 5), "severity": 1, "source": "compiler", "message": "an error"},
			}, 0, 2},
			{[]obj{{"range": rng(0, 8, 0, 9), "severity": 2, "source": "go list", "message": "initialization failed: oops"}}, 0, 1},
			{[]obj{{"range": rng(0, 8, 0, 9), "severity": 1, "source": "go list", "message": "initialization failed: oops"}}, 1, 1},
		} {
			gopls.send(obj{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": obj{"uri": uriFromPath(aGo), "diagnostics": tt.diags}})
			m := editor.expect("textDocument/publishDiagnostics", obj{"uri": uriFromPath(a)})
			if diags := m["params"].(obj)["diagnostics"].([]any); len(diags) != map[bool]int{false: tt.closed, true: tt.open}[open] {
				t.Errorf("diagnostics with a.gty open=%v: %v", open, diags)
			}
		}
	}

	// With the last virtual file gone, the trigger closes.
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didClose", "params": obj{"textDocument": obj{"uri": uriFromPath(a)}}})
	gopls.expect("textDocument/didChange", obj{"textDocument": obj{"uri": uriFromPath(aGo), "version": 0}})
	remove(t, a)
	editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWatchedFiles", "params": obj{"changes": []obj{
		{"uri": uriFromPath(a), "type": 3},
	}}})
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uriFromPath(aGo)}})
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": trigger}})
	gopls.expect("workspace/didChangeWatchedFiles", nil)

	editor.send(obj{"jsonrpc": "2.0", "id": 4, "method": "shutdown"})
	gopls.expect("shutdown", nil)
	editor.send(obj{"jsonrpc": "2.0", "method": "exit"})
	gopls.expect("exit", nil)
	if err := <-done; err != errExit {
		t.Fatalf("editor loop ended with %v, want errExit", err)
	}
	editor.expectNone()
	gopls.expectNone()
}

func TestProxyUTF8(t *testing.T) {
	dir := t.TempDir()
	a, aGo := filepath.Join(dir, "a.gty"), filepath.Join(dir, "a.go")
	writeFile(t, a, "package w\n\nvar s = \"ñ\"\n")
	editor, gopls, _ := startProxy(t)
	initialize(t, editor, gopls, dir, "utf-8")
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(aGo)}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(dir, reloadTrigger))}})

	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
		"uri": uriFromPath(a), "version": 1, "text": "package w\n\nvar s = \"ñ\"\n",
	}}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"version": 1}})
	// The character after ñ is at byte 11 of its line in UTF-8, where
	// UTF-16 would count 10.
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": obj{
		"textDocument":   obj{"uri": uriFromPath(a), "version": 2},
		"contentChanges": []obj{{"range": rng(2, 11, 2, 11), "text": "x"}},
	}})
	gopls.expect("textDocument/didChange", obj{
		"contentChanges": []obj{{"range": rng(2, 11, 2, 11), "text": "x"}},
	})
}

func TestStreamFraming(t *testing.T) {
	r, w := io.Pipe()
	s := newStream(r, w)
	go func() {
		s.write([]byte(`{"a":1}`))
		w.Write([]byte("content-length: 2\r\nContent-Type: application/vscode-jsonrpc; charset=utf-8\r\n\r\n{}"))
		w.Write([]byte("Content-Type: x\r\n\r\n{}"))
		w.Close()
	}()
	for _, want := range []string{`{"a":1}`, `{}`} {
		got, err := s.read()
		if err != nil || string(got) != want {
			t.Fatalf("read() = %q, %v; want %q", got, err, want)
		}
	}
	if _, err := s.read(); err == nil || !strings.Contains(err.Error(), "without Content-Length") {
		t.Fatalf("read() without Content-Length: %v", err)
	}
	if _, err := s.read(); err == nil {
		t.Fatal("read() after the end: no error")
	}
}

// TestProxyProgress checks the titles of the diagnoses gopls reports as
// work: the editor must see the diagnosis after each of its notifications
// as gopls would report it, and the diagnoses after goty-lsp's own
// notifications as goty-lsp's.
func TestProxyProgress(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.gty")
	writeFile(t, a, "package w\n")
	editor, gopls, _ := startProxy(t)
	editor.send(obj{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": obj{
		"rootUri":               uriFromPath(dir),
		"capabilities":          obj{"window": obj{"workDoneProgress": true}},
		"initializationOptions": obj{"verboseWorkDoneProgress": true},
	}})
	gopls.expect("initialize", nil)
	gopls.send(obj{"jsonrpc": "2.0", "id": 1, "result": obj{"capabilities": obj{}}})
	editor.recv()
	editor.send(obj{"jsonrpc": "2.0", "method": "initialized", "params": obj{}})
	gopls.expect("initialized", nil)
	gopls.expect("textDocument/didOpen", nil)
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(dir, reloadTrigger))}})

	n := 0
	begin := func(title string) {
		n++
		gopls.send(obj{"jsonrpc": "2.0", "method": "$/progress", "params": obj{
			"token": fmt.Sprint(n), "value": obj{"kind": "begin", "title": title, "message": "m"},
		}})
	}
	expectTitle := func(title string) {
		t.Helper()
		editor.expect("$/progress", obj{"token": fmt.Sprint(n), "value": obj{"kind": "begin", "title": title, "message": "m"}})
	}
	// gopls's initial load does not have the virtual files; the editor sees
	// the diagnosis after goty-lsp's reload as the initial one.
	begin("diagnosing initial workspace load")
	expectTitle("goty-lsp: diagnosing initial workspace load")
	begin("diagnosing opened files") // after goty-lsp's didOpen of a.go
	expectTitle("goty-lsp: diagnosing opened files")
	begin("diagnosing opened files") // after the reload trigger's
	expectTitle("diagnosing initial workspace load")

	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
		"uri": uriFromPath(a), "version": 1, "text": "package w\n",
	}}})
	gopls.expect("textDocument/didOpen", nil)
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didSave", "params": obj{"textDocument": obj{"uri": uriFromPath(a)}}})
	gopls.expect("textDocument/didChange", nil)
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didClose", "params": obj{"textDocument": obj{"uri": uriFromPath(a)}}})
	gopls.expect("textDocument/didChange", nil)
	begin("diagnosing opened files")
	expectTitle("diagnosing opened files")
	begin("diagnosing changed files")
	expectTitle("diagnosing saved files")
	begin("diagnosing changed files")
	expectTitle("diagnosing close files")
	// More than goty-lsp expects: as it is.
	begin("diagnosing changed files")
	expectTitle("diagnosing changed files")

	// A folder added without .gty files loads as gopls says; one with
	// .gty files, as at the start.
	plain, withGoty := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(withGoty, "b.gty"), "package b\n")
	for _, f := range []string{plain, withGoty} {
		editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWorkspaceFolders", "params": obj{"event": obj{
			"added": []obj{{"uri": uriFromPath(f), "name": "f"}}, "removed": []obj{},
		}}})
		gopls.expect("workspace/didChangeWorkspaceFolders", nil)
	}
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(withGoty, "b.go"))}})
	gopls.expect("textDocument/didChange", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(dir, reloadTrigger)), "version": 2}})
	begin("diagnosing initial workspace load") // plain
	expectTitle("diagnosing initial workspace load")
	begin("diagnosing initial workspace load") // withGoty, before the virtual files
	expectTitle("goty-lsp: diagnosing initial workspace load")
	begin("diagnosing opened files")
	expectTitle("goty-lsp: diagnosing opened files")
	begin("diagnosing changed files") // after the reload trigger's
	expectTitle("diagnosing initial workspace load")
}

func TestWatchGoty(t *testing.T) {
	reg := func(watchers ...string) string {
		return `{"jsonrpc":"2.0","id":1,"method":"client/registerCapability","params":{"registrations":[` +
			`{"id":"w","method":"workspace/didChangeWatchedFiles","registerOptions":{"watchers":[` + strings.Join(watchers, ",") + `]}}]}}`
	}
	for _, tt := range []struct {
		name     string
		watchers []string
		want     []string // the watchers added
	}{
		{"plain", []string{`{"globPattern":"**/*.{mod,work}","kind":7}`}, []string{`{"globPattern":"**/*.{gty,goty}"}`}},
		{"absolute", []string{
			`{"globPattern":"**/*.{mod,work}","kind":7}`,
			`{"globPattern":"/w/m/**/*.{go,mod,sum,work,vet}","kind":7}`,
			`{"globPattern":"/w/m/sub","kind":7}`,
		}, []string{`{"globPattern":"**/*.{gty,goty}"}`, `{"globPattern":"/w/m/**/*.{gty,goty}"}`}},
		{"relative", []string{
			`{"globPattern":{"baseUri":"file:///w/m","pattern":"**/*.{go,mod}"},"kind":7}`,
			`{"globPattern":{"baseUri":"file:///w/m","pattern":"**/*.{tmpl}"},"kind":7}`,
			`{"globPattern":{"baseUri":"file:///w","pattern":"go.work"},"kind":7}`,
		}, []string{`{"globPattern":{"baseUri":"file:///w/m","pattern":"**/*.{gty,goty}"}}`}},
		{"none", nil, []string{`{"globPattern":"**/*.{gty,goty}"}`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got, want any
			if err := json.Unmarshal(watchGoty([]byte(reg(tt.watchers...))), &got); err != nil {
				t.Fatal(err)
			}
			json.Unmarshal([]byte(reg(append(tt.watchers, tt.want...)...)), &want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got  %v\nwant %v", got, want)
			}
		})
	}
	other := `{"jsonrpc":"2.0","id":1,"method":"client/registerCapability","params":{"registrations":[{"id":"c","method":"workspace/didChangeConfiguration"}]}}`
	if got := string(watchGoty([]byte(other))); got != other {
		t.Errorf("other registration: %s", got)
	}
}

func TestWorkspaceRoots(t *testing.T) {
	base := t.TempDir()
	for name, text := range map[string]string{
		"mod/go.mod":          "module m\n\ngo 1.27\n",
		"mod/inner/go.mod":    "module m/inner\n\ngo 1.27\n",
		"work/go.work":        "go 1.27\n\nuse (\n\t./a\n\t../far\n)\n",
		"work/a/go.mod":       "module a\n\ngo 1.27\n",
		"far/go.mod":          "module far\n\ngo 1.27\n",
		"plain/x/.keep":       "",
		"mod/sub/.keep":       "",
		"work/a/deep/.keep":   "",
		"mod/inner/sub/.keep": "",
	} {
		writeFile(t, filepath.Join(base, name), text)
	}
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOWORK", "")
	t.Setenv("GOTOOLCHAIN", "local")
	// The folder keeps the name that the editor gives, which can have a symbolic link.
	bases := []string{base}
	if link := filepath.Join(t.TempDir(), "link"); os.Symlink(base, link) == nil && runtime.GOOS != "windows" {
		bases = append(bases, link)
	}
	for _, tt := range []struct {
		folder string
		expand bool
		want   []string
	}{
		{"mod", true, []string{"mod"}},
		{"mod/sub", true, []string{"mod"}},
		{"mod/sub", false, []string{"mod/sub"}},
		{"mod/inner/sub", true, []string{"mod/inner"}},
		{"plain/x", true, []string{"plain/x"}},
		{"work/a/deep", true, []string{"work/a", "far"}},
		{"work", true, []string{"work", "far"}},
	} {
		for _, base := range bases {
			p := &proxy{expand: tt.expand, types: &typeLoader{}, commands: newCommands()}
			var want []string
			for _, w := range tt.want {
				want = append(want, filepath.Join(base, filepath.FromSlash(w)))
			}
			folder := filepath.Join(base, filepath.FromSlash(tt.folder))
			if got := p.workspaceRoots(folder); !slices.Equal(got, want) {
				t.Errorf("workspaceRoots(%s), expand=%v = %v, want %v", folder, tt.expand, got, want)
			}
		}
	}
}

func TestProxyFolders(t *testing.T) {
	base := t.TempDir()
	mod, sub, other := filepath.Join(base, "m"), filepath.Join(base, "m", "sub"), filepath.Join(base, "other")
	writeFile(t, filepath.Join(mod, "go.mod"), "module m\n")
	writeFile(t, filepath.Join(mod, "o.gty"), "package m\n")
	writeFile(t, filepath.Join(sub, "s.gty"), "package sub\n")
	writeFile(t, filepath.Join(other, "x.gty"), "package x\n")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOWORK", "")
	editor, gopls, _ := startProxy(t)

	// A folder inside a module brings the .gty files of the whole module.
	initialize(t, editor, gopls, sub, "utf-16")
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(mod, "o.go"))}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(sub, "s.go"))}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(sub, reloadTrigger))}})

	// Without the folder, they all leave gopls, and so does the trigger.
	editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWorkspaceFolders", "params": obj{"event": obj{
		"added": []obj{}, "removed": []obj{{"uri": uriFromPath(sub), "name": "sub"}},
	}}})
	gopls.expect("workspace/didChangeWorkspaceFolders", nil)
	closed := map[any]bool{}
	for range 2 {
		m := gopls.expect("textDocument/didClose", nil)
		closed[m["params"].(obj)["textDocument"].(obj)["uri"]] = true
	}
	if want := map[any]bool{uriFromPath(filepath.Join(mod, "o.go")): true, uriFromPath(filepath.Join(sub, "s.go")): true}; !reflect.DeepEqual(closed, want) {
		t.Errorf("closed %v, want %v", closed, want)
	}
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(sub, reloadTrigger))}})

	// A new folder opens the trigger again, in that folder.
	editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWorkspaceFolders", "params": obj{"event": obj{
		"added": []obj{{"uri": uriFromPath(other), "name": "other"}}, "removed": []obj{},
	}}})
	gopls.expect("workspace/didChangeWorkspaceFolders", nil)
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(other, "x.go"))}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(other, reloadTrigger)), "version": 1}})

	// A folder the workspace has stays out of the event, with gopls's
	// warning.
	editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWorkspaceFolders", "params": obj{"event": obj{
		"added":   []obj{{"uri": uriFromPath(other) + "/", "name": "again"}, {"uri": "virtual:///v", "name": "v"}},
		"removed": nil,
	}}})
	m := editor.expect("window/logMessage", obj{"type": 2})
	if msg := m["params"].(obj)["message"].(string); !strings.Contains(msg, `skip adding the already added folder "again"`) {
		t.Errorf("warning: %q", msg)
	}
	gopls.expect("workspace/didChangeWorkspaceFolders", obj{"event": obj{"added": []obj{{"uri": "virtual:///v", "name": "v"}}, "removed": nil}})
	editor.expectNone()
	gopls.expectNone()
}

// TestMarkCanceled checks the error code of the requests that the editor
// cancels.
func TestMarkCanceled(t *testing.T) {
	const canceled = `{"jsonrpc":"2.0","id":3,"error":{"code":-32800,"message":"context canceled"}}`
	for _, tt := range []struct{ in, want string }{
		{`{"jsonrpc":"2.0","id":3,"error":{"code":0,"message":"context canceled"}}`, canceled},
		{canceled, canceled},
		{`{"jsonrpc":"2.0","id":3,"error":{"code":0,"message":"no package"}}`, `{"jsonrpc":"2.0","id":3,"error":{"code":0,"message":"no package"}}`},
		{`{"jsonrpc":"2.0","id":3,"result":"context canceled"}`, `{"jsonrpc":"2.0","id":3,"result":"context canceled"}`},
	} {
		m, err := parseMessage([]byte(tt.in))
		if err != nil {
			t.Fatal(err)
		}
		var got, want any
		json.Unmarshal(markCanceled(m, []byte(tt.in)), &got)
		json.Unmarshal([]byte(tt.want), &want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("markCanceled(%s) = %v", tt.in, got)
		}
	}
}

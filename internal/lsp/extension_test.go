package lsp

import (
	"os"
	"path/filepath"
	"testing"
)

// TestProxyExtensions has a file that ends in .goty, and then one with the same name
// that ends in .gty: only one of them can be the virtual file a.go.
func TestProxyExtensions(t *testing.T) {
	dir := t.TempDir()
	path := func(name string) string { return filepath.Join(dir, name) }
	uri := func(name string) string { return uriFromPath(path(name)) }
	writeFile(t, path("go.mod"), "module w\n")
	writeFile(t, path("a.goty"), "package w\n\nvar A = 1\n")
	writeFile(t, path("b.gty"), "package w\n\nvar B = 1\n")
	writeFile(t, path("b.goty"), "package w\n\nvar B = 2\n")

	editor, gopls, _ := startProxy(t)
	initialize(t, editor, gopls, dir, "utf-16")
	didOpen := func(text string) obj {
		return obj{"textDocument": obj{"languageId": "go", "version": 0, "text": text}}
	}
	conflict := func(name string) obj {
		return obj{"uri": uri(name + ".goty"), "diagnostics": []obj{{"message": "both " + name + ".goty and " + name + ".gty exist; remove one of them"}}}
	}
	none := func(name string) obj { return obj{"uri": uri(name), "diagnostics": []obj{}} }
	gopls.expect("textDocument/didOpen", didOpen("package w\n\nvar A = 1\n"))
	gopls.expect("textDocument/didOpen", didOpen("package w\n\nvar B = 1\n"))
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uri(reloadTrigger)}})
	editor.expect("textDocument/publishDiagnostics", conflict("b"))

	// changed tells that files have changed on disk, whose virtual files gopls has
	// heard of when expect returns.
	changed := func(expect func(), names ...string) {
		t.Helper()
		var changes, virtual []obj
		for _, name := range names {
			kind := 2
			if _, err := os.Stat(path(name)); err != nil {
				kind = 3
			}
			changes = append(changes, obj{"uri": uri(name), "type": kind})
			virtual = append(virtual, obj{"type": kind})
		}
		editor.send(obj{"jsonrpc": "2.0", "method": "workspace/didChangeWatchedFiles", "params": obj{"changes": changes}})
		expect()
		gopls.expect("workspace/didChangeWatchedFiles", nil)
	}
	// seen checks the file that gopls knows as NAME.go, in both directions.
	id := 1
	seen := func(name, want string) {
		t.Helper()
		id++
		editor.send(obj{"jsonrpc": "2.0", "id": id, "method": "textDocument/hover", "params": obj{"textDocument": obj{"uri": uri(want)}}})
		gopls.expect("textDocument/hover", obj{"textDocument": obj{"uri": uri(name + ".go")}})
		gopls.send(obj{"jsonrpc": "2.0", "id": id, "result": obj{"contents": uri(name + ".go")}})
		if m := editor.recv(); !includes(m["result"], normalize(obj{"contents": uri(want)})) {
			t.Fatalf("editor: the answer about %s is %v", want, m)
		}
	}
	seen("a", "a.goty")
	seen("b", "b.gty")

	// The one that ends in .gty appears, and goes away.
	writeFile(t, path("a.gty"), "package w\n\nvar A = 3\n")
	changed(func() {
		t.Helper()
		gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uri("a.go")}})
		gopls.expect("textDocument/didOpen", didOpen("package w\n\nvar A = 3\n"))
		editor.expect("textDocument/publishDiagnostics", conflict("a"))
	}, "a.gty")
	seen("a", "a.gty")
	remove(t, path("a.gty"))
	changed(func() {
		t.Helper()
		gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uri("a.go")}})
		gopls.expect("textDocument/didOpen", didOpen("package w\n\nvar A = 1\n"))
		editor.expect("textDocument/publishDiagnostics", none("a.goty"))
	}, "a.gty")
	seen("a", "a.goty")

	// The other one goes away.
	remove(t, path("b.goty"))
	changed(func() {
		t.Helper()
		editor.expect("textDocument/publishDiagnostics", none("b.goty"))
	}, "b.goty")
	seen("b", "b.gty")

	// A file changes its extension, whatever the order in which the editor says it.
	for _, names := range [][2]string{{"b.gty", "b.goty"}, {"b.goty", "b.gty"}} {
		for _, old := range []bool{true, false} {
			if err := os.Rename(path(names[0]), path(names[1])); err != nil {
				t.Fatal(err)
			}
			events := names[:]
			if !old {
				events = []string{names[1], names[0]}
			}
			changed(func() {
				t.Helper()
				gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uri("b.go")}})
				gopls.expect("textDocument/didOpen", didOpen("package w\n\nvar B = 1\n"))
			}, events...)
			seen("b", names[1])
			if old { // and back, for the other order
				if err := os.Rename(path(names[1]), path(names[0])); err != nil {
					t.Fatal(err)
				}
				changed(func() {
					t.Helper()
					gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uri("b.go")}})
					gopls.expect("textDocument/didOpen", didOpen("package w\n\nvar B = 1\n"))
				}, names[0], names[1])
			}
		}
	}

	// In the editor, before they are on disk: the one that ends in .gty has the
	// virtual file while it is open.
	open := func(name, text string) {
		editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
			"uri": uri(name), "languageId": "goty", "version": 1, "text": text,
		}}})
	}
	open("a.gty", "package w\n\nvar A = 4\n")
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uri("a.go")}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uri("a.go"), "version": 1, "text": "package w\n\nvar A = 4\n"}})
	editor.expect("textDocument/publishDiagnostics", conflict("a"))
	seen("a", "a.gty")
	open("a.goty", "package w\n\nvar A = 5\n")
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uri("a.goty"), "languageId": "goty"}}) // not Go for gopls
	seen("a", "a.gty")
	editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didClose", "params": obj{"textDocument": obj{"uri": uri("a.gty")}}})
	gopls.expect("textDocument/didClose", obj{"textDocument": obj{"uri": uri("a.go")}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uri("a.go"), "version": 1, "text": "package w\n\nvar A = 5\n"}})
	editor.expect("textDocument/publishDiagnostics", none("a.goty"))
	seen("a", "a.goty")
	editor.expectNone()
	gopls.expectNone()
}

// TestGoplsExtensions has files with both extensions in a package, with gopls.
func TestGoplsExtensions(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.27\n",
		"level.goty":  "package main\n\nenum Level int { Debug, Error }\n",
		"main.gty":    "package main\n\nfunc main() {\n\tl := Level.Debug\n\tprintln(text(l))\n}\n",
		"text.go":     "package main\n\nfunc text(l Level) string { return l.String() + more }\n",
		"more.goty":   "package main\n\nconst more = \"!\"\n",
		"x_test.goty": "package main\n\nimport \"testing\"\n\nfunc TestText(t *testing.T) { t.Log($\"{text(Level.Error)}\") }\n",
	})
	for _, name := range []string{"main.gty", "text.go", "level.goty", "x_test.goty"} {
		s.open(name)
		s.wait(name)
	}
	for _, test := range [][3]string{
		{"main.gty", "Level.De|bug", "level.goty:3:Debug"},
		{"text.go", "mo|re }", "more.goty:3:more"},
		{"x_test.goty", "te|xt(", "text.go:3:text"},
	} {
		if got := s.places("textDocument/definition", s.params(test[0], test[1])); len(got) != 1 || got[0] != test[2] {
			t.Errorf("definition at %s in %s: %q, want %s", test[1], test[0], got, test[2])
		}
	}
	if got := s.rename("level.goty", "Err|or", "Fatal"); len(got) != 2 {
		t.Errorf("rename of Error: %q, want 2 places", got)
	}
	if got := s.format("level.goty"); len(got) > 0 {
		t.Errorf("formatting level.goty changes %q", got)
	}

	// With a file that only differs in the extension, which one it is has to be clear.
	s.edit("level.goty", "Error }", "Error, Off }")
	s.edit("main.gty", "Level.Debug", "Level.Off")
	s.wait("main.gty")
	writeFile(t, filepath.Join(s.dir, "level.gty"), "package main\n\nenum Level { Debug }\n")
	s.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": s.uri("level.gty"), "type": 1}}})
	s.wait("level.goty", "level.goty:1:: both level.goty and level.gty exist; remove one of them")
	// Until it has an error, nothing says that it has none later.
	s.wait("main.gty", "main.gty:4:Off: enum Level has no variant Off")
	remove(t, filepath.Join(s.dir, "level.gty"))
	s.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []any{map[string]any{"uri": s.uri("level.gty"), "type": 3}}})
	s.wait("level.goty")
	s.wait("main.gty")
	s.stop(served)
}

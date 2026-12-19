package lsp

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestProxyGoty checks what goty-lsp does with a file that has syntax of goty
// and whose translation depends on types.
func TestProxyGoty(t *testing.T) {
	t.Setenv("GOTOOLCHAIN", "local")
	dir := t.TempDir()
	typed, typedGo, lib := filepath.Join(dir, "typed.gty"), filepath.Join(dir, "typed.go"), filepath.Join(dir, "lib.go")
	src := `package w

func f(ok bool) {
	x := if ok { one } else { 2 }
	var s string = if ok { text } else { "" }
	_, _ = x, s
}
`
	libSrc := "package w\n\nvar one, text = 1, \"\"\n"
	writeFile(t, filepath.Join(dir, "go.mod"), "module w\n\ngo 1.27\n")
	writeFile(t, typed, src)
	writeFile(t, lib, libSrc)
	typedURI, typedGoURI, libURI := uriFromPath(typed), uriFromPath(typedGo), uriFromPath(lib)

	editor, gopls, _ := startProxy(t)
	initialize(t, editor, gopls, dir, "utf-16")

	// gopls gets the final translation, not one without types.
	translation := func(typ string) string {
		r := strings.NewReplacer(
			"x := if ok { one } else { 2 }", "var x "+typ+"; if ok { x = one } else { x = 2 }",
			`var s string = if ok { text } else { "" }`, `var s string; if ok { s = text } else { s = "" }`)
		return r.Replace(src)
	}
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": typedGoURI, "version": 0, "text": translation("int")}})
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": uriFromPath(filepath.Join(dir, reloadTrigger))}})

	open := func(uri, text string) {
		editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didOpen", "params": obj{"textDocument": obj{
			"uri": uri, "languageId": "go", "version": 1, "text": text,
		}}})
	}
	change := func(uri string, version int, r obj, text string) {
		editor.send(obj{"jsonrpc": "2.0", "method": "textDocument/didChange", "params": obj{
			"textDocument": obj{"uri": uri, "version": version}, "contentChanges": []obj{{"range": r, "text": text}},
		}})
	}
	publish := func(version int, diags ...obj) {
		gopls.send(obj{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": obj{
			"uri": typedGoURI, "version": version, "diagnostics": append([]obj{}, diags...),
		}})
	}
	diag := func(source, msg string, r obj) obj {
		return obj{"source": source, "message": msg, "severity": 1, "range": r}
	}
	open(typedURI, src)
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": typedGoURI, "version": 1, "text": translation("int")}})
	open(libURI, libSrc)
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": libURI}})

	// What the translation adds is not for the editor, nor are the errors of a
	// type checker that sees it.
	publish(1,
		diag("compiler", "cannot use x", rng(3, 24, 3, 27)),
		diag("printf", "added", rng(3, 7, 3, 10)),
		diag("printf", "about one", rng(3, 24, 3, 27)))
	editor.expect("textDocument/publishDiagnostics", obj{
		"uri": typedURI, "version": 1, "diagnostics": []obj{diag("printf", "about one", rng(3, 14, 3, 17))},
	})

	// The type of lib.go changes the translation.
	change(libURI, 2, rng(2, 16, 2, 17), "1.5")
	gopls.expect("textDocument/didChange", obj{"textDocument": obj{"uri": libURI, "version": 2}})
	gopls.expect("textDocument/didChange", obj{
		"textDocument": obj{"uri": typedGoURI, "version": 1}, "contentChanges": []obj{{"range": rng(3, 7, 3, 10), "text": "float64"}},
	})
	publish(1)
	editor.expect("textDocument/publishDiagnostics", obj{"diagnostics": []obj{}})

	// It can also break the file without changing it for gopls.
	change(libURI, 3, rng(2, 21, 2, 23), "'r'")
	gopls.expect("textDocument/didChange", obj{"textDocument": obj{"uri": libURI, "version": 3}})
	editor.expect("textDocument/publishDiagnostics", obj{"uri": typedURI, "version": 1, "diagnostics": []obj{
		{"source": "compiler", "severity": 1, "code": "IncompatibleAssign", "message": "cannot use text (variable of type rune) as string value in variable declaration", "range": rng(4, 24, 4, 28)},
	}})

	// A syntax error hides the others. gopls has valid code.
	change(typedURI, 2, rng(3, 25, 3, 30), "{")
	gopls.expect("textDocument/didChange", obj{"textDocument": obj{"uri": typedGoURI, "version": 2}})
	publish(1, diag("printf", "about the last version", rng(0, 0, 0, 1)))
	publish(2, diag("syntax", "of the translation", rng(0, 0, 0, 1)), diag("compiler", "of the translation", rng(0, 0, 0, 1)))
	m := editor.expect("textDocument/publishDiagnostics", obj{"uri": typedURI, "version": 2, "diagnostics": []obj{{"source": "syntax"}}})
	t.Logf("%v", m["params"])
	change(typedURI, 3, rng(3, 25, 3, 26), "{ 2 }")
	gopls.expect("textDocument/didChange", obj{"textDocument": obj{"uri": typedGoURI, "version": 3}})

	// The code of a request has another place.
	request := func(id int, method string, line, char int) {
		editor.send(obj{"jsonrpc": "2.0", "id": id, "method": method, "params": obj{
			"textDocument": obj{"uri": typedURI}, "position": obj{"line": line, "character": char},
		}})
	}
	request(5, "textDocument/definition", 3, 15)
	gopls.expect("textDocument/definition", obj{"textDocument": obj{"uri": typedGoURI}, "position": obj{"line": 3, "character": 29}})
	gopls.send(obj{"jsonrpc": "2.0", "id": 5, "result": []obj{{"uri": libURI, "range": rng(2, 4, 2, 7)}, {"uri": typedGoURI, "range": rng(3, 28, 3, 31)}}})
	if m := editor.recv(); !includes(m["result"], normalize([]obj{{"uri": libURI, "range": rng(2, 4, 2, 7)}, {"uri": typedURI, "range": rng(3, 14, 3, 17)}})) {
		t.Errorf("definition: %v", m)
	}
	// There is none for the := that the translation does not have.
	request(6, "textDocument/hover", 3, 4)
	if m := editor.recv(); m["id"] != 6.0 || m["result"] != nil || m["error"] != nil {
		t.Errorf("hover on :=: %v", m)
	}

	// Changes that gopls wants to make.
	apply := func(id int, r obj) {
		gopls.send(obj{"jsonrpc": "2.0", "id": id, "method": "workspace/applyEdit", "params": obj{"edit": obj{"documentChanges": []obj{{
			"textDocument": obj{"uri": typedGoURI, "version": 3}, "edits": []obj{{"range": r, "newText": "two"}},
		}}}}})
	}
	apply(7, rng(3, 28, 3, 31))
	editor.expect("workspace/applyEdit", obj{"edit": obj{"documentChanges": []obj{{
		"textDocument": obj{"uri": typedURI, "version": 3}, "edits": []obj{{"range": rng(3, 14, 3, 17), "newText": "two"}},
	}}}})
	apply(8, rng(3, 7, 3, 14))
	if m := gopls.recv(); m["id"] != 8.0 || !includes(m["result"], normalize(obj{"applied": false})) {
		t.Errorf("answer to applyEdit: %v", m)
	}
	editor.expect("window/showMessage", nil)

	// Without goty's syntax, the file is a copy again.
	change(typedURI, 4, rng(2, 0, 7, 0), "var v = one\n")
	gopls.expect("textDocument/didChange", obj{"textDocument": obj{"uri": typedGoURI, "version": 4}})
	publish(4, diag("compiler", "any error", rng(2, 4, 2, 5)))
	editor.expect("textDocument/publishDiagnostics", obj{"uri": typedURI, "version": 4, "diagnostics": []obj{diag("compiler", "any error", rng(2, 4, 2, 5))}})
}

// TestProxyMissingImport checks that a file without syntax of goty that imports
// a package that does not exist, which could have enums, has the diagnostics of
// gopls: goty-lsp's are behind when the package begins to exist.
func TestProxyMissingImport(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.gty")
	const text = "package w\n\nimport . \"example.com/none\"\n\nvar A = D\n"
	writeFile(t, filepath.Join(dir, "go.mod"), "module w\n")
	writeFile(t, a, text)

	editor, gopls, _ := startProxy(t)
	initialize(t, editor, gopls, dir, "utf-16")
	virtual := uriFromPath(filepath.Join(dir, "a.go"))
	gopls.expect("textDocument/didOpen", obj{"textDocument": obj{"uri": virtual, "text": text}})
	gopls.expect("textDocument/didOpen", nil) // the reload trigger

	undefined := obj{"range": rng(4, 8, 4, 9), "severity": 1, "source": "compiler", "message": "undefined: D"}
	for _, diags := range [][]obj{{undefined}, {}} {
		gopls.send(obj{"jsonrpc": "2.0", "method": "textDocument/publishDiagnostics", "params": obj{"uri": virtual, "diagnostics": diags}})
		m := editor.expect("textDocument/publishDiagnostics", obj{"uri": uriFromPath(a)})
		if got := m["params"].(map[string]any)["diagnostics"].([]any); len(got) != len(diags) {
			t.Errorf("diagnostics: %v, want %v", got, diags)
		}
	}
}

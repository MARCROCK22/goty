package lsp

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestURIRoundTrip(t *testing.T) {
	for _, path := range []string{"/a/b.go", "/a b/c@v1/d#e.gty", "/ñ/x.go"} {
		uri := uriFromPath(path)
		if !strings.HasPrefix(uri, "file:///") {
			t.Errorf("uriFromPath(%q) = %q", path, uri)
		}
		if got := pathFromURI(uri); got != filepath.FromSlash(path) {
			t.Errorf("pathFromURI(uriFromPath(%q) = %q) = %q", path, uri, got)
		}
	}
	if got := pathFromURI("untitled:Untitled-1"); got != "" {
		t.Errorf("pathFromURI(untitled) = %q, want \"\"", got)
	}
	// Without decoding, the path is what url.Parse gives.
	for _, uri := range []string{
		"file:///a/b.go", "file:///a%20b/c.go", "file:///a b/c.go", "file:///a/b.go#L3",
		"file:///a/b.go?x=1", "file:///", "file:////a", "file://host/a", "FILE:///a",
		"file:///k=v/x.go", "file:///m@v1/x.go", "file:///ñ/x.go", "file:/a", "http:///a",
	} {
		want := ""
		if u, err := url.Parse(uri); err == nil && u.Scheme == "file" {
			want = filepath.FromSlash(u.Path)
		}
		if got := pathFromURI(uri); got != want {
			t.Errorf("pathFromURI(%q) = %q, want %q", uri, got, want)
		}
	}
}

// TestURIWindows checks the spellings of the URIs of Windows paths.
func TestURIWindows(t *testing.T) {
	if !onWindows {
		t.Skip("only on Windows")
	}
	for _, uri := range []string{"file:///c%3A/a%20b/x.gty", "file:///C:/a%20b/x.gty", "file:///c:/a b/x.gty"} {
		if got, want := pathFromURI(uri), `C:\a b\x.gty`; got != want {
			t.Errorf("pathFromURI(%q) = %q, want %q", uri, got, want)
		}
	}
	if got, want := uriFromPath(`C:\a b\x.gty`), "file:///C:/a%20b/x.gty"; got != want {
		t.Errorf("uriFromPath: %q, want %q", got, want)
	}

	r := renamer{from: []string{".go"}, rename: func(path string) (string, string, bool) {
		return `C:\w\a.gty`, "file:///c%3A/w/a.gty", path == `C:\w\a.go`
	}}
	for _, tt := range []struct{ in, want string }{
		{`{"uri":"file:///C:/w/a.go"}`, `{"uri":"file:///c%3A/w/a.gty"}`},
		{`{"uri":"file:///C:/w/b.go"}`, `{"uri":"file:///C:/w/b.go"}`},
		{`"C:\\w\\a.go:3:4: undefined: x"`, `"C:\\w\\a.gty:3:4: undefined: x"`},
		{`"error\nc:\\w\\a.go:3"`, `"error\nC:\\w\\a.gty:3"`},
		{`"error\tC:\\w\\a.go:3"`, `"error\tC:\\w\\a.gty:3"`},
		{`"file=\"C:\\\\w\\\\a.go\""`, `"file=\"C:\\\\w\\\\a.gty\""`},
		{`"C:\\w\\b.go"`, `"C:\\w\\b.go"`},
		{`"w\\a.go"`, `"w\\a.go"`},
	} {
		if got := string(r.rewrite([]byte(tt.in))); got != tt.want {
			t.Errorf("rewrite(%s)\n got %s\nwant %s", tt.in, got, tt.want)
		}
	}
}

func TestRenamer(t *testing.T) {
	if onWindows {
		t.Skip("the paths are not of Windows")
	}
	// Virtual Go files and the .gty files they come from.
	virtual := map[string]string{
		"/w/p/a.go":      "/w/p/a.gty",
		"/w/my dir/b.go": "/w/my dir/b.gty",
		"/w/m@v1/c.go":   "/w/m@v1/c.gty",
		"/w/k=v/d.go":    "/w/k=v/d.gty",
	}
	toGoty := renamer{from: []string{".go"}, rename: func(path string) (string, string, bool) {
		g, ok := virtual[path]
		return g, uriFromPath(g), ok
	}}
	tests := []struct{ in, want string }{
		{`{"uri":"file:///w/p/a.go"}`, `{"uri":"file:///w/p/a.gty"}`},
		{`{"uri":"file:///w/p/real.go"}`, `{"uri":"file:///w/p/real.go"}`},
		{`{"uri":"file:///w/my%20dir/b.go","x":1}`, `{"uri":"file:///w/my%20dir/b.gty","x":1}`},
		// gopls and VS Code spell some characters differently; matching
		// goes by path.
		{`{"uri":"file:///w/m%40v1/c.go"}`, `{"uri":"file:///w/m@v1/c.gty"}`},
		{`"see [a.go](file:///w/p/a.go#L3)"`, `"see [a.go](file:///w/p/a.gty#L3)"`},
		{`"/w/p/a.go:3:4: undefined: x"`, `"/w/p/a.gty:3:4: undefined: x"`},
		{`"error\n/w/p/a.go:3"`, `"error\n/w/p/a.gty:3"`},
		{`"\u003c/w/p/a.go\u003e"`, `"\u003c/w/p/a.gty\u003e"`},
		{`"file=\"/w/p/a.go\""`, `"file=\"/w/p/a.gty\""`},
		{`"file:///w/p/a.gold"`, `"file:///w/p/a.gold"`},
		{`"file:///w/p/a.go/x"`, `"file:///w/p/a.go/x"`},
		{`"p/a.go"`, `"p/a.go"`}, // relative: not a name goty-lsp knows
		{`[{"uri":"file:///w/p/a.go"},{"uri":"file:///w/p/a.go"}]`, `[{"uri":"file:///w/p/a.gty"},{"uri":"file:///w/p/a.gty"}]`},
		{`no names at all`, `no names at all`},
		// An "=" can be part of a name or come before one.
		{`{"uri":"file:///w/k=v/d.go"}`, `{"uri":"file:///w/k=v/d.gty"}`},
		{`"/w/k=v/d.go:1:2: x"`, `"/w/k=v/d.gty:1:2: x"`},
		{`"-overlay=/w/p/a.go"`, `"-overlay=/w/p/a.gty"`},
		{`"x=/w/k=v/d.go"`, `"x=/w/k=v/d.gty"`},
		{`"uri=file:///w/p/a.go"`, `"uri=file:///w/p/a.gty"`},
		{`"/w/k=v/real.go"`, `"/w/k=v/real.go"`},
	}
	for _, tt := range tests {
		if got := string(toGoty.rewrite([]byte(tt.in))); got != tt.want {
			t.Errorf("rewrite(%s)\n got %s\nwant %s", tt.in, got, tt.want)
		}
	}

	toGo := renamer{from: []string{".gty", ".goty"}, rename: func(path string) (string, string, bool) {
		for g, goty := range virtual {
			if goty == path {
				return g, uriFromPath(g), true
			}
		}
		return "", "", false
	}}
	in := `{"textDocument":{"uri":"file:///w/p/a.gty"},"position":{"line":1,"character":2}}`
	want := `{"textDocument":{"uri":"file:///w/p/a.go"},"position":{"line":1,"character":2}}`
	if got := string(toGo.rewrite([]byte(in))); got != want {
		t.Errorf("rewrite(%s)\n got %s\nwant %s", in, got, want)
	}
	// Without documents, there is nothing to rename.
	idle := toGo
	idle.active = func() bool { return false }
	if got := string(idle.rewrite([]byte(in))); got != in {
		t.Errorf("inactive rewrite(%s) = %s", in, got)
	}
	// Unchanged messages come back as the same slice.
	msg := []byte(`{"uri":"file:///w/p/other.gty"}`)
	if got := toGo.rewrite(msg); &got[0] != &msg[0] {
		t.Error("an unchanged message was copied")
	}
}

package e2e

import (
	"bytes"
	"strings"
	"testing"
)

// txtarFile is one file of a txtar archive.
type txtarFile struct {
	name string
	data []byte
}

// parseTxtar parses the txtar archive format used by the Go project's own
// tests: an optional comment followed by files, each introduced by a line
// "-- NAME --". File data runs until the next marker line.
func parseTxtar(data []byte) (comment []byte, files []txtarFile) {
	var name string
	inFile := false
	var body []byte
	flush := func() {
		if inFile {
			files = append(files, txtarFile{name: name, data: body})
		} else {
			comment = body
		}
		body = nil
	}
	for len(data) > 0 {
		var line []byte
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			line, data = data[:i+1], data[i+1:]
		} else {
			line, data = data, nil
		}
		if n, ok := markerName(line); ok {
			flush()
			name, inFile = n, true
			continue
		}
		body = append(body, line...)
	}
	flush()
	return comment, files
}

// markerName reports whether line is a file marker "-- NAME --".
func markerName(line []byte) (string, bool) {
	s := strings.TrimRight(string(line), "\r\n")
	if !strings.HasPrefix(s, "-- ") || !strings.HasSuffix(s, " --") || len(s) < len("-- x --") {
		return "", false
	}
	name := strings.TrimSpace(s[len("-- ") : len(s)-len(" --")])
	return name, name != ""
}

func TestParseTxtar(t *testing.T) {
	archive := "comment line\n\n-- a.txt --\nhello\n-- dir/b.go --\npackage b\n-- empty --\n-- last --\nno newline"
	comment, files := parseTxtar([]byte(archive))
	if got, want := string(comment), "comment line\n\n"; got != want {
		t.Errorf("comment = %q, want %q", got, want)
	}
	want := []txtarFile{
		{name: "a.txt", data: []byte("hello\n")},
		{name: "dir/b.go", data: []byte("package b\n")},
		{name: "empty", data: nil},
		{name: "last", data: []byte("no newline")},
	}
	if len(files) != len(want) {
		t.Fatalf("got %d files, want %d: %q", len(files), len(want), files)
	}
	for i := range want {
		if files[i].name != want[i].name || !bytes.Equal(files[i].data, want[i].data) {
			t.Errorf("file %d = {%q, %q}, want {%q, %q}", i, files[i].name, files[i].data, want[i].name, want[i].data)
		}
	}
}

func TestMarkerName(t *testing.T) {
	tests := map[string]string{
		"-- a.txt --\n":     "a.txt",
		"-- a b --\r\n":     "a b",
		"--  spaced  --\n":  "spaced",
		"-- --\n":           "",
		"--a.txt--\n":       "",
		"-- a.txt\n":        "",
		"text -- x --\n":    "",
		"-- want/stdout --": "want/stdout",
	}
	for in, want := range tests {
		got, ok := markerName([]byte(in))
		if got != want || ok != (want != "") {
			t.Errorf("markerName(%q) = %q, %v; want %q, %v", in, got, ok, want, want != "")
		}
	}
}

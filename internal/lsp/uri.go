package lsp

import (
	"bytes"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
)

// pathFromURI returns the file path of a file URI, or "" if uri is not one.
func pathFromURI(uri string) string {
	// Most URIs need no decoding: messages are full of them.
	if rest, ok := strings.CutPrefix(uri, "file:///"); ok && !onWindows && !strings.ContainsAny(rest, "%?#") {
		return "/" + rest
	}
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	if onWindows && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:] // "/C:/dir" -> "C:/dir"
	}
	return cleanDrive(filepath.FromSlash(p))
}

const onWindows = runtime.GOOS == "windows"

// cleanDrive returns an absolute path with its drive letter, if it has one, in
// upper case, as gopls writes them all. VS Code writes them in lower case, and
// paths have to be equal to be of the same file.
func cleanDrive(path string) string {
	if onWindows && len(path) >= 2 && path[1] == ':' && 'a' <= path[0] && path[0] <= 'z' {
		return strings.ToUpper(path[:1]) + path[1:]
	}
	return path
}

// uriFromPath returns the file URI of an absolute path.
func uriFromPath(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // a Windows drive letter
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// A renamer rewrites the file names in a JSON message: every file URI or
// absolute path that ends in one of the extensions in from and names a renamed
// file gets the name of its counterpart. The message is rewritten as bytes,
// without decoding it, and only where a candidate name appears.
type renamer struct {
	from []string
	// active reports whether anything can be renamed: if it is set and
	// reports false, rewrite leaves messages alone.
	active func() bool
	// rename returns the counterpart of a path ending in one of them: its new
	// path, and the URI to write for it; ok is false if path is not
	// renamed.
	rename func(path string) (newPath, newURI string, ok bool)
}

// rewrite returns msg with names rewritten; it returns msg itself when
// nothing changes.
func (r renamer) rewrite(msg []byte) []byte {
	if r.active != nil && !r.active() {
		return msg
	}
	for _, ext := range r.from {
		msg = r.rewriteExt(msg, []byte(ext))
	}
	return msg
}

// rewriteExt rewrites the names that end in ext.
func (r renamer) rewriteExt(msg, ext []byte) []byte {
	var out []byte // nil until the first change
	last := 0
	for i := 0; ; {
		j := bytes.Index(msg[i:], ext)
		if j < 0 {
			break
		}
		end := i + j + len(ext)
		i = end
		if end < len(msg) && !nameBoundary(msg[end]) {
			continue // "x.gold", "x.gty" when looking for ".go", ...
		}
		start := end - len(ext)
		for start > last && !tokenBoundary(msg[start-1]) {
			start--
		}
		if start = afterEscapes(msg, start, end); start >= end-len(ext) {
			continue
		}
		// An "=" can come right before a name, as in "-overlay=/w/x.go",
		// or be part of it, as in "/w/a=b/x.go": the longest name the
		// renamer knows wins.
		replacement, ok := "", false
		for {
			if replacement, ok = r.replace(string(msg[start:end]), string(ext)); ok {
				break
			}
			k := bytes.IndexByte(msg[start:end-len(ext)], '=')
			if k < 0 {
				break
			}
			start += k + 1
		}
		if !ok {
			continue
		}
		if out == nil {
			out = make([]byte, 0, len(msg)+16)
		}
		out = append(out, msg[last:start]...)
		out = append(out, replacement...)
		last = end
	}
	if out == nil {
		return msg
	}
	return append(out, msg[last:]...)
}

// afterEscapes returns where a file name or URI that ends msg[start:end]
// starts: a JSON escape such as \n can come right before it in text. On Windows,
// the escapes of backslashes are part of a name.
func afterEscapes(msg []byte, start, end int) int {
	if bytes.IndexByte(msg[start:end], '\\') < 0 {
		return start
	}
	for i := start; i < end; {
		if msg[i] != '\\' {
			i++
			continue
		}
		escaped := msg[i+1] // there is something: the text does not end with "\"
		if i += 2; escaped == 'u' {
			i += 4
		}
		if !onWindows || escaped != '\\' {
			start = i
		}
	}
	return start
}

// replace returns what replaces token, a file name or URI in JSON that ends in ext,
// if the renamer renames it.
func (r renamer) replace(token, ext string) (string, bool) {
	if strings.HasPrefix(token, "file://") {
		path := pathFromURI(token)
		if path == "" || !strings.HasSuffix(path, ext) {
			return "", false
		}
		_, newURI, ok := r.rename(path)
		return newURI, ok
	}
	escapes := 0 // two, if the text has the name quoted
	for onWindows && len(token) > 1 && strings.Contains(token[1:], `\\`) {
		token = strings.ReplaceAll(token, `\\`, `\`)
		escapes++
	}
	if !filepath.IsAbs(token) {
		return "", false
	}
	newPath, _, ok := r.rename(cleanDrive(token))
	for range escapes {
		newPath = strings.ReplaceAll(newPath, `\`, `\\`)
	}
	return newPath, ok
}

// nameBoundary reports whether c can follow a file name in a message: it
// does not continue the name.
func nameBoundary(c byte) bool {
	return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '_' || c == '.' || c == '-' || c == '/' || c == '%' || c == '~' || c == '+')
}

// tokenBoundary reports whether c ends whatever precedes a file name or URI
// in a message: the quote of a JSON string, white space, or the brackets and
// quotes around a link in Markdown.
func tokenBoundary(c byte) bool {
	switch c {
	case '"', ' ', '\t', '\n', '\r', '(', '[', '<', '\'', '`', ',', '{':
		return true
	}
	return false
}

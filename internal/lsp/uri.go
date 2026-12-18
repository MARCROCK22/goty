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
	if rest, ok := strings.CutPrefix(uri, "file:///"); ok && runtime.GOOS != "windows" && !strings.ContainsAny(rest, "%?#") {
		return "/" + rest
	}
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return ""
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:] // "/C:/dir" -> "C:/dir"
	}
	return filepath.FromSlash(p)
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
// absolute path that ends in extension from and names a renamed file gets
// the name of its counterpart. The message is rewritten as bytes, without
// decoding it, and only where a candidate name appears.
type renamer struct {
	from string
	// active reports whether anything can be renamed: if it is set and
	// reports false, rewrite leaves messages alone.
	active func() bool
	// rename returns the counterpart of a path ending in from: its new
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
	ext := []byte(r.from)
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
			continue // "x.gold", "x.goty" when looking for ".go", ...
		}
		start := end - len(ext)
		for start > last && !tokenBoundary(msg[start-1]) {
			start--
		}
		// A JSON escape such as \n can come right before a path in text;
		// the path starts after it. (Paths and URIs here hold no
		// backslashes of their own.)
		if k := bytes.LastIndexByte(msg[start:end], '\\'); k >= 0 {
			start += k + 2
			if start >= end-len(ext) {
				continue
			}
		}
		// An "=" can come right before a name, as in "-overlay=/w/x.go",
		// or be part of it, as in "/w/a=b/x.go": the longest name the
		// renamer knows wins.
		replacement, ok := "", false
		for {
			if replacement, ok = r.replace(string(msg[start:end])); ok {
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

// replace returns what replaces token, a file name or URI, if the renamer
// renames it.
func (r renamer) replace(token string) (string, bool) {
	if strings.HasPrefix(token, "file://") {
		path := pathFromURI(token)
		if path == "" || !strings.HasSuffix(path, r.from) {
			return "", false
		}
		_, newURI, ok := r.rename(path)
		return newURI, ok
	}
	if !filepath.IsAbs(token) {
		return "", false
	}
	newPath, _, ok := r.rename(token)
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

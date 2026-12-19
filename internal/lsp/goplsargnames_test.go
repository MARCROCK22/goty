package lsp

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// TestGoplsArgNames checks what an editor gets for the names of the arguments of a
// call.
func TestGoplsArgNames(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod": "module example.com/m\n\ngo 1.27\n",
		"net.gty": `package m

import "time"

// Connect connects to host.
func Connect(host string, port int = 80, timeout time.Duration = 5 * time.Second) error {
	_ = timeout + time.Duration(port)
	return nil
}

type Pool struct{}

// Open opens some.
func (p *Pool) Open(size int, wait bool) int { return size }

enum Shape {
	Rect(width, height float64)
	Empty
}
`,
		"lib.go": "package m\n\n// Move moves.\nfunc Move(x, y int, names ...string) int { return x - y }\n",
		"use.gty": `package m

func use(p *Pool) {
	_ = Connect("a", timeout: 3)
	_ = Connect(port: p.Open(wait: true, size: 4), host: "b")
	_ = Move(y: 1, x: 2)
	_ = Shape.Rect(height: 3, width: 4)
	_ = Other("c", timeout: 4)
}

// Other has a parameter with the same name.
func Other(host string, timeout int) error { return nil }
`,
		"plain.gty": "package m\n\nfunc plain(first, second int) {}\n",
	})
	for name := range s.texts {
		if name != "go.mod" {
			s.open(name)
		}
	}
	s.wait("use.gty")
	s.wait("net.gty")

	for mark, want := range map[string]string{
		"time|out: 3":  "var timeout time.Duration",
		"|port: p":     "var port int",
		"host|: \"b\"": "var host string",
		"wai|t: true":  "var wait bool",
		"|y: 1":        "var y int",
		"heigh|t: 3":   "field Height float64",
		"timeou|t: 4":  "var timeout int",
	} {
		if got := s.hover("use.gty", mark); !strings.Contains(got, want) {
			t.Errorf("hover at %s: %q, want %q", mark, got, want)
		}
	}
	for mark, want := range map[string]string{
		"time|out: 3": "net.gty:6:timeout",
		"size|: 4":    "net.gty:14:size",
		"x|: 2":       "lib.go:4:x",
		"wi|dth: 4":   "net.gty:17:width",
		"timeou|t: 4": "use.gty:12:timeout",
	} {
		if got := s.places("textDocument/definition", s.params("use.gty", mark)); !slices.Equal(got, []string{want}) {
			t.Errorf("definition at %s: %q, want %s", mark, got, want)
		}
	}

	// References and renames, from a name, the declaration and a use.
	timeout := []string{"net.gty:6:timeout", "net.gty:7:timeout", "use.gty:4:timeout"}
	for _, test := range []struct {
		file, mark string
		want       []string
	}{
		{"use.gty", "time|out: 3", timeout},
		{"net.gty", "int = 80, time|out", timeout},
		{"net.gty", "_ = time|out", timeout},
		{"use.gty", "siz|e: 4", []string{"net.gty:14:size", "net.gty:14:size", "use.gty:5:size"}},
		{"use.gty", "|x: 2", []string{"lib.go:4:x", "lib.go:4:x", "use.gty:6:x"}},
		{"lib.go", "Move(|x", []string{"lib.go:4:x", "lib.go:4:x", "use.gty:6:x"}},
		{"use.gty", "string, time|out", []string{"use.gty:12:timeout", "use.gty:8:timeout"}},
		{"net.gty", "Rect(wid|th", []string{"net.gty:17:width", "use.gty:7:width"}},
		{"use.gty", "wid|th: 4", []string{"net.gty:17:width", "use.gty:7:width"}},
	} {
		params := s.params(test.file, test.mark)
		params["context"] = map[string]any{"includeDeclaration": true}
		if got := s.places("textDocument/references", params); !slices.Equal(got, test.want) {
			t.Errorf("references at %s: %q, want %q", test.mark, got, test.want)
		}
		var want []string
		for _, place := range test.want {
			want = append(want, place+"=other")
		}
		if got := s.rename(test.file, test.mark, "other"); !slices.Equal(got, want) {
			t.Errorf("rename at %s: %q, want %q", test.mark, got, want)
		}
	}
	for mark, want := range map[string]string{"time|out: 3": "timeout", "wid|th: 4": "width"} {
		var r struct {
			Range       textRange
			Placeholder string
		}
		json.Unmarshal(s.call("textDocument/prepareRename", s.params("use.gty", mark)), &r)
		if got := s.place(s.uri("use.gty"), r.Range); r.Placeholder != want || !strings.HasSuffix(got, ":"+want) {
			t.Errorf("prepareRename at %s: %q in %s", mark, r.Placeholder, got)
		}
	}

	// The signature.
	const connect = "Connect(host string, port int = 80, timeout time.Duration = 5 * time.Second) error: "
	for mark, want := range map[string]string{
		"timeout: 3|":   connect + "timeout time.Duration = 5 * time.Second",
		"time|out: 3":   connect + "timeout time.Duration = 5 * time.Second",
		"\"a\"|, time":  connect + "host string",
		"por|t: p":      connect + "port int = 80",
		"wait: t|rue":   "Open(size int, wait bool) int: wait bool",
		"y: 1|":         "Move(x int, y int, names ...string) int: y int",
		"height: 3|":    "Rect(width float64, height float64): height float64",
		"he|ight: 3":    "Rect(width float64, height float64): height float64",
		"|timeout: 4":   "Other(host string, timeout int) error: timeout int",
		"Other(\"c\"|,": "Other(host string, timeout int) error: host string",
	} {
		if got := s.signature("use.gty", mark); got != want {
			t.Errorf("signature at %s:\ngot  %q\nwant %q", mark, got, want)
		}
	}

	// Completions. Those of gopls, for a value, go before if it can be one.
	for _, test := range []struct{ code, accept, want string }{
		{"Connect(|)", "host: port: timeout:", "Connect(host: )"},
		{"Connect(\"a\", |)", "port: timeout:", "Connect(\"a\", port: )"},
		{"Connect(\"a\", ti|)", "timeout:", "Connect(\"a\", timeout: )"},
		{"Connect(\"a\", TMO|)", "timeout:", "Connect(\"a\", timeout: )"},
		{"Connect(\"a\", xy|)", "", ""},
		{"Connect(timeout: 1, |)", "host: port:", "Connect(timeout: 1, host: )"},
		{"Connect(\"a\", por|: 3)", "port:", "Connect(\"a\", port: 3)"},
		{"Connect(\"a\", f(1, |))", "", ""},
		{"Connect(\"a\", []int{1, |})", "", ""},
		{"Connect(\"a\" |)", "", ""},
		{"Connect(\"a\", 1 + |)", "", ""},
		{"Connect(p.|)", "", ""},
		{"Connect(|, 80)", "", ""},
		{"Move(|)", "x: y:", "Move(x: )"},
		{"plain(1, |)", "second:", "plain(1, second: )"},
		{"p.Open(wait: true, |)", "size:", "p.Open(wait: true, size: )"},
		{"len(|)", "", ""},
		{"int(|)", "", ""},
		{"Shape.Rect(|)", "width: height:", "Shape.Rect(width: )"},
		{"Shape.Rect(height: 1, wi|)", "width:", "Shape.Rect(height: 1, width: )"},
	} {
		const line = "_ = Connect(\"a\", timeout: 3)"
		code := "_ = " + strings.Replace(test.code, "|", "", 1)
		s.edit("use.gty", line, code)
		var names []string
		labels := s.complete("use.gty", "_ = "+test.code)
		for _, label := range labels {
			if strings.HasSuffix(label, ":") {
				names = append(names, label)
			}
		}
		if i := len(labels) - len(names); len(names) > 0 && i > 0 {
			if first := strings.Contains(test.code, ": 1,") || strings.Contains(test.code, ": true,"); first && labels[0] != names[0] || !first && labels[i] != names[0] {
				t.Errorf("order at %s: %q", test.code, labels)
			}
		}
		if got := strings.Join(names, " "); got != test.accept {
			t.Errorf("names at %s: %q, want %q", test.code, got, test.accept)
		}
		if test.want != "" && len(names) > 0 && s.accept("use.gty", "_ = "+test.code, names[0]) {
			if !strings.Contains(s.texts["use.gty"], "\t_ = "+test.want+"\n") {
				t.Errorf("%s at %s: %s", names[0], test.code, s.texts["use.gty"])
			}
			code = "_ = " + test.want
		}
		s.edit("use.gty", "\t"+code+"\n", "\t"+line+"\n")
	}

	// What gopls writes goes to where the argument is, not to what comes next in
	// the translation, which has them in the order of the parameters.
	s.edit("use.gty", "p.Open(wait: true, size: 4)", "p.")
	if !s.accept("use.gty", "port: p.|, host", "Open") || !strings.Contains(s.texts["use.gty"], "(port: p.Open(), host: \"b\")\n") {
		t.Errorf("accepting Open: %s", s.texts["use.gty"])
	}
	s.edit("use.gty", "p.Open()", "p.Open(wait: true, size: 4)")

	// The hints for what an argument is.
	var hints []struct {
		Position position
		Label    []struct{ Value string }
	}
	json.Unmarshal(s.call("textDocument/inlayHint", map[string]any{
		"textDocument": map[string]any{"uri": s.uri("use.gty")},
		"range":        textRange{position{0, 0}, position{9, 0}},
	}), &hints)
	var got []string
	for _, h := range hints {
		got = append(got, h.Label[0].Value)
	}
	if want := []string{"host:", "host:"}; !slices.Equal(got, want) {
		t.Errorf("hints: %q, want %q", got, want)
	}
	s.wait("use.gty")
	s.stop(served)
}

package lsp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// maxSlowdown is how much slower than gopls goty-lsp may answer on pure Go,
// unless it adds no more than maxAdded. The plan asks for 10%; requests that
// gopls answers in well under a millisecond cannot meet it: the hop through
// goty-lsp's process, one write and one read each way, costs some 30 to 130
// µs on its own (see docs/PLAN.md, Log).
const (
	maxSlowdown = 1.10
	maxAdded    = 200 * time.Microsecond
)

// TestLatency measures how much goty-lsp slows gopls down on a module of
// pure Go: it sends the same requests to gopls and to goty-lsp with the same
// gopls behind it, taking turns, and compares the median times. It also
// measures a file whose translation depends on types, against gopls with the
// translation; that has no limit. It runs only with GOTY_LATENCY=1;
// GOTY_LATENCY_N sets the number of rounds.
func TestLatency(t *testing.T) {
	if os.Getenv("GOTY_LATENCY") != "1" {
		t.Skip("set GOTY_LATENCY=1 to measure latency")
	}
	gopls := goplsForTest(t)
	rounds := 40
	if n, err := strconv.Atoi(os.Getenv("GOTY_LATENCY_N")); err == nil && n > 0 {
		rounds = n
	}

	// goty-lsp runs as a process of its own, as with an editor.
	gotyLSP := filepath.Join(t.TempDir(), "goty-lsp")
	if out, err := exec.Command("go", "build", "-o", gotyLSP, "github.com/MARCROCK22/goty/cmd/goty-lsp").CombinedOutput(); err != nil {
		t.Fatalf("building goty-lsp: %v\n%s", err, out)
	}
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOFLAGS", "-mod=mod")

	report := func(title, text string) {
		t.Log("\n" + title + text)
		if summary := os.Getenv("GITHUB_STEP_SUMMARY"); summary != "" {
			if f, err := os.OpenFile(summary, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
				f.WriteString(title + text)
				f.Close()
			}
		}
	}
	goDir, gotyDir := t.TempDir(), t.TempDir()
	mainGo := writeLatencyModule(t, goDir, "main.go", latencyMain)
	direct := startLatency(t, mainGo, latencyMain, gopls)
	viaGotyLSP := startLatency(t, mainGo, latencyMain, gotyLSP, "GOTY_GOPLS="+gopls)
	table, slow := measureLatency(rounds, direct, viaGotyLSP)
	for range 2 {
		if len(slow) == 0 {
			break
		}
		// The times of gopls change from one run to the next more than that.
		table, slow = measureLatency(rounds, direct, viaGotyLSP)
	}
	report("## goty-lsp latency on pure Go\n\n", fmt.Sprintf("Median of %d rounds; at most %.0f%% or %v slower than gopls.\n\n%s", rounds, (maxSlowdown-1)*100, maxAdded, table))
	if len(slow) > 0 {
		t.Errorf("goty-lsp is more than %.0f%% and %v slower than gopls: %s", (maxSlowdown-1)*100, maxAdded, strings.Join(slow, ", "))
	}

	const call, goCall, gotyCall = "v := p19.F0(3)", "var tmp1 int; if fmt.Sprint() == \"\" { tmp1 = 3 } else { tmp1 = 4 }; v := p19.F0(tmp1)", "v := p19.F0(if fmt.Sprint() == \"\" { 3 } else { 4 })"
	goText, gotyText := strings.Replace(latencyMain, call, goCall, 1), strings.Replace(latencyMain, call, gotyCall, 1)
	writeFile(t, mainGo, goText)
	mainGoty := writeLatencyModule(t, gotyDir, "main.gty", gotyText)
	table, _ = measureLatency(rounds, startLatency(t, mainGo, goText, gopls), startLatency(t, mainGoty, gotyText, gotyLSP, "GOTY_GOPLS="+gopls))
	report("## goty-lsp latency with types\n\n", fmt.Sprintf("On a file with an if expression whose translation depends on types, against gopls with the translation. Median of %d rounds.\n\n%s", rounds, table))
}

// A latencySession is a session with a language server on the module of
// writeLatencyModule, with its main file open.
type latencySession struct {
	*lspClient
	path, text string
	version    int32
}

func startLatency(t *testing.T, path, text, server string, env ...string) *latencySession {
	c, stop := startServer(t, filepath.Dir(path), server, env...)
	t.Cleanup(stop)
	s := &latencySession{c, path, text, 1}
	s.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{
		"uri": uriFromPath(path), "languageId": "go", "version": 1, "text": text,
	}})
	s.waitDiagnostics(uriFromPath(path), nil, func(publishedDiagnostics) bool { return true })
	return s
}

// at returns the parameters of a request about the place where the main file has
// text, which is there once, plus some bytes.
func (s *latencySession) at(text string, plus int) map[string]any {
	i := strings.Index(s.text, text)
	if i < 0 {
		s.t.Fatalf("%q is not in %s", text, s.path)
	}
	return map[string]any{
		"textDocument": map[string]any{"uri": uriFromPath(s.path)},
		"position":     positionOf([]byte(s.text), i+plus, utf16Enc),
	}
}

// measureLatency compares the times of requests to gopls and to goty-lsp. It
// returns a table, and the requests in which goty-lsp is too slow.
func measureLatency(rounds int, direct, viaGotyLSP *latencySession) (table string, slow []string) {
	ops := []struct {
		name string
		run  func(s *latencySession)
	}{
		{"hover", func(s *latencySession) { s.call("textDocument/hover", s.at("F0(", 1)) }},
		{"definition", func(s *latencySession) { s.call("textDocument/definition", s.at("F0(", 1)) }},
		{"references", func(s *latencySession) {
			params := s.at("Method(", 1)
			params["context"] = map[string]any{"includeDeclaration": true}
			s.call("textDocument/references", params)
		}},
		{"completion", func(s *latencySession) { s.call("textDocument/completion", s.at("F0(", 1)) }},
		{"documentSymbol", func(s *latencySession) {
			s.call("textDocument/documentSymbol", map[string]any{
				"textDocument": map[string]any{"uri": uriFromPath(filepath.Join(filepath.Dir(s.path), "p19", "f0.go"))},
			})
		}},
		{"edit to diagnostics", func(s *latencySession) {
			// Change the argument of Method, and wait for the diagnostics of
			// the new version.
			start := s.at("Method(", len("Method("))["position"].(position)
			s.version++
			v := s.version
			s.notify("textDocument/didChange", map[string]any{
				"textDocument":   map[string]any{"uri": uriFromPath(s.path), "version": v},
				"contentChanges": []contentChange{{Range: &textRange{start, position{start.Line, start.Character + 1}}, Text: fmt.Sprint(v % 10)}},
			})
			s.waitDiagnostics(uriFromPath(s.path), nil, func(d publishedDiagnostics) bool { return d.Version == v })
		}},
	}
	var b strings.Builder
	b.WriteString("| Request | gopls | goty-lsp | goty-lsp / gopls | Added |\n|---|---:|---:|---:|---:|\n")
	sessions := []*latencySession{direct, viaGotyLSP}
	for _, o := range ops {
		times := [2][]time.Duration{}
		for r := -3; r < rounds; r++ { // 3 rounds to warm up
			for k := range 2 {
				i := (r + 4 + k) % 2 // who goes first takes turns
				sessions[i].drain()
				start := time.Now()
				o.run(sessions[i])
				if r >= 0 {
					times[i] = append(times[i], time.Since(start))
				}
			}
		}
		g, l := median(times[0]), median(times[1])
		ratio := float64(l) / float64(g)
		fmt.Fprintf(&b, "| %s | %v | %v | %.3f | %v |\n", o.name, g.Round(time.Microsecond), l.Round(time.Microsecond), ratio, (l - g).Round(time.Microsecond))
		if ratio > maxSlowdown && l-g > maxAdded {
			slow = append(slow, o.name)
		}
	}
	b.WriteString("\n")
	return b.String(), slow
}

func median(ds []time.Duration) time.Duration {
	ds = slices.Clone(ds)
	slices.Sort(ds)
	return ds[len(ds)/2]
}

// drain drops the notifications the client has not looked at.
func (c *lspClient) drain() {
	for {
		select {
		case <-c.notes:
		default:
			return
		}
	}
}

// startServer runs the language server at path, with env added to its
// environment, and a session with the folder dir open. The function shuts
// it down.
func startServer(t *testing.T, dir, path string, env ...string) (*lspClient, func()) {
	t.Helper()
	cmd := exec.Command(path)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stderr = newTestWriter(t)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill() })
	c := newLSPClient(t, out, in)
	c.initialize(dir)
	return c, func() {
		c.call("shutdown", nil)
		c.notify("exit", nil)
		if err := cmd.Wait(); err != nil {
			t.Errorf("%s: %v", filepath.Base(path), err)
		}
	}
}

// latencyMain is the main file of the module of writeLatencyModule, for
// measureLatency.
const latencyMain = `package main

import (
	"fmt"

	"example.com/lat/p19"
)

func main() {
	v := p19.F0(3)
	fmt.Println(v.Method(1))
}
`

// writeLatencyModule writes in dir a module of 20 packages of 10 files
// each, every package using the one before, and a main package using the
// last, with the file name, of which it returns the path.
func writeLatencyModule(t *testing.T, dir, name, text string) string {
	writeFile(t, filepath.Join(dir, "go.mod"), "module example.com/lat\n\ngo 1.27\n")
	for k := range 20 {
		for f := range 10 {
			var b strings.Builder
			fmt.Fprintf(&b, "package p%d\n\nimport (\n\t\"fmt\"\n\t\"strings\"\n", k)
			if k > 0 {
				fmt.Fprintf(&b, "\n\t\"example.com/lat/p%d\"\n", k-1)
			}
			b.WriteString(")\n\n")
			fmt.Fprintf(&b, "// T%d is a type.\ntype T%d struct {\n\tA int\n\tB string\n", f, f)
			if k > 0 {
				fmt.Fprintf(&b, "\tC *p%d.T%d\n", k-1, f)
			}
			b.WriteString("}\n\n")
			fmt.Fprintf(&b, "// Method is a method.\nfunc (t *T%d) Method(x int) int {\n\treturn x + t.A + len(strings.ToUpper(t.B))\n}\n\n", f)
			fmt.Fprintf(&b, "// F%d makes a T%d.\nfunc F%d(n int) *T%d {\n\tt := &T%d{A: n, B: fmt.Sprint(n)}\n", f, f, f, f, f)
			if k > 0 {
				fmt.Fprintf(&b, "\tt.C = p%d.F%d(n + 1)\n\tt.A += t.C.Method(n)\n", k-1, f)
			}
			b.WriteString("\treturn t\n}\n")
			writeFile(t, filepath.Join(dir, fmt.Sprintf("p%d", k), fmt.Sprintf("f%d.go", f)), b.String())
		}
	}
	main := filepath.Join(dir, name)
	writeFile(t, main, text)
	return main
}

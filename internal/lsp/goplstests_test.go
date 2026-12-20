package lsp

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// TestGoplsTests checks that gopls.packages finds the tests of .gty files too,
// with their places in them: the extension of VS Code gets them from it.
func TestGoplsTests(t *testing.T) {
	s, served := startGotySession(t, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.27\n",
		"lib.gty": "package m\n\nfunc Port(p *int) int { return p ?? 8080 }\n",
		"lib_test.go": `package m

import "testing"

func TestPort(t *testing.T) { t.Run("nil", func(t *testing.T) { Port(nil) }) }
`,
		"more_test.gty": `package m

import (
	"fmt"
	"testing"
)

// help is not a test.
func help(p *int) int { return p ?? 1 }

func TestMore(t *testing.T) {
	x := help(nil) ?? 2; t.Run("sub one", t => {
		y := if x > 0 { 1 } else { 2 }
		t.Log($"y is {y}")
	})
	t.Run("two", func(t *testing.T) {
		t.Run("ñ", t => t.Log(help(nil)))
	})
	t.Run($"{x}", t => { })
}

func BenchmarkPort(b *testing.B) { for b.Loop() { Port(nil) } }

func ExamplePort() {
	fmt.Println(Port(nil))
	// Output: 8080
}
`,
		"ext_test.goty": `package m_test

import (
	"testing"

	"example.com/m"
)

func TestExt(t *testing.T) { m.Port(nil) }
`,
		"sub/sub.gty": "package sub\n",
	})
	var result struct {
		Packages []struct {
			Path, ModulePath, ForTest string
			TestFiles                 []struct {
				URI   string
				Tests []struct {
					Name string
					Loc  location
				}
			}
		}
		Module map[string]struct{ GoMod string }
	}
	raw := s.call("workspace/executeCommand", map[string]any{
		"command":   "gopls.packages",
		"arguments": []any{map[string]any{"Files": []string{s.uri("")}, "Recursive": true, "Mode": 1}},
	})
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	// Each test with its place: its first line, and how many it has.
	var got []string
	for _, p := range result.Packages {
		for _, f := range p.TestFiles {
			for _, test := range f.Tests {
				if test.Loc.URI != f.URI {
					t.Errorf("%s is in %s, and its file is %s", test.Name, test.Loc.URI, f.URI)
				}
				first, rest, _ := strings.Cut(s.place(test.Loc.URI, test.Loc.Range), "\n")
				got = append(got, fmt.Sprintf("%s %s %s +%d", cmp.Or(p.ForTest, p.Path), test.Name, first, strings.Count(rest, "\n")))
			}
		}
	}
	slices.Sort(got)
	want := []string{
		`example.com/m BenchmarkPort more_test.gty:22:func BenchmarkPort(b *testing.B) { for b.Loop() { Port(nil) } } +0`,
		`example.com/m ExamplePort more_test.gty:24:func ExamplePort() { +2`,
		`example.com/m TestExt ext_test.goty:9:func TestExt(t *testing.T) { m.Port(nil) } +0`,
		`example.com/m TestMore more_test.gty:11:func TestMore(t *testing.T) { +8`,
		`example.com/m TestMore/sub_one more_test.gty:12:t.Run("sub one", t => { +2`,
		`example.com/m TestMore/two more_test.gty:16:t.Run("two", func(t *testing.T) { +1`,
		`example.com/m TestMore/two/ñ more_test.gty:17:t.Run("ñ", t => t.Log(help(nil))) +0`,
		`example.com/m TestPort lib_test.go:5:func TestPort(t *testing.T) { t.Run("nil", func(t *testing.T) { Port(nil) }) } +0`,
		`example.com/m TestPort/nil lib_test.go:5:t.Run("nil", func(t *testing.T) { Port(nil) }) +0`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if got, want := result.Module["example.com/m"].GoMod, s.uri("go.mod"); got != want {
		t.Errorf("go.mod is %s, want %s", got, want)
	}
	s.stop(served)
}

package e2e

import (
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"goty/internal/testutil"
)

// coverModule is a module to measure coverage in. The files ending in .goty
// are .go files for go.
var coverModule = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.22\n",
	"lib/lib.goty": `// Package lib has statements of all kinds.
package lib

import "fmt"

type T struct{ n int }

func (t *T) Add(n int) *T {
	if n == 0 {
		return t
	} else if n < 0 {
		panic("negative")
	}
	for i := range 3 {
		switch i {
		case 0:
			t.n += n
		case 1:
		default:
			func() { t.n++ }()
		}
	}
	return t
}

func Generic[K comparable, V any](m map[K]V) (keys []K) {
	for k := range m { keys = append(keys, k) }
	return
}

func Unused() { fmt.Println("never") }

func Select(c chan int) int {
	select {
	case n := <-c:
		return n
	default:
	}
loop:
	for {
		break loop
	}
	return -1
}
`,
	"cov/README":  "where programs leave their counters\n",
	"lib/empty.s": "",
	// tool cover wants Go in every file of the profile.
	"lib/template.y":      "package lib\n\n\n\n\n\n\n\n\nfunc FromTemplate(b bool) int {\n\tif b {\n\t\treturn 1\n\t}\n\treturn 0\n}\n",
	"lib/asm.goty":        "package lib\n\nfunc NotMeasured() // assembly would go here\n",
	"lib/generated.goty":  "package lib\n\n//line template.y:10\nfunc FromTemplate(b bool) int {\n\tif b {\n\t\treturn 1\n\t}\n\treturn 0\n}\n",
	"lib/plain.go":        "package lib\n\nfunc Plain() int { return 1 }\n",
	"lib/only_plan9.goty": "package lib\n\nfunc Plan9() int { return 1 }\n",
	"lib/lib_test.goty": `package lib

import "testing"

func TestAdd(t *testing.T) {
	if got := new(T).Add(0).Add(2).n; got != 3 {
		t.Errorf("got %d", got)
	}
	FromTemplate(true)
}
`,
	"lib/x_test.goty": `package lib_test

import (
	"testing"

	"example.com/m/lib"
)

func TestGeneric(t *testing.T) {
	if len(lib.Generic(map[string]int{"a": 1})) != 1 || lib.Select(nil) != -1 {
		t.Error("wrong")
	}
}
`,
	"golib/golib.go":      "package golib\n\nfunc F(n int) int {\n\tif n > 0 {\n\t\treturn n\n\t}\n\treturn -n\n}\n",
	"golib/golib_test.go": "package golib\n\nimport \"testing\"\n\nfunc TestF(t *testing.T) { F(1) }\n",
	"untested/u.goty":     "package untested\n\nfunc U() int { return 1 }\n",
	"main.goty": `package main

import (
	"fmt"
	"os"

	"example.com/m/golib"
	"example.com/m/lib"
	"example.com/m/untested"
)

func main() {
	if len(os.Args) > 1 {
		fmt.Println(untested.U())
		return
	}
	fmt.Println(golib.F(2), lib.Plain(), lib.FromTemplate(false))
}
`,
	"main_test.goty": "package main\n\nimport \"testing\"\n\nfunc TestMain_(t *testing.T) { main() }\n",
}

var cgoModule = map[string]string{
	"go.mod": "module example.com/m\n\ngo 1.22\n",
	"c.goty": `package c

// static int add(int a, int b) { return a + b; }
import "C"

func Add(a, b int) int {
	if a == 0 {
		return b
	}
	return int(C.add(C.int(a), C.int(b)))
}
`,
	"c_test.goty": "package c\n\nimport \"testing\"\n\nfunc TestAdd(t *testing.T) {\n\tif Add(2, 3) != 5 {\n\t\tt.Error(\"wrong\")\n\t}\n}\n",
}

var (
	testDuration = regexp.MustCompile(`\t(\(cached\)|[0-9.]+s)`)
	// tabwriter aligns the columns of tool cover -func, names included.
	blanks = regexp.MustCompile(`[ \t]+`)
)

// cleanCover leaves out of an output what changes from run to run, or with the
// length of the names.
func cleanCover(out string) string {
	out = testDuration.ReplaceAllString(out, "\tTIME")
	out = blanks.ReplaceAllString(out, " ")
	if strings.HasPrefix(out, "mode: ") {
		// go appends to a profile as the tests of the packages end.
		lines := strings.SplitAfter(out, "\n")
		slices.Sort(lines)
		out = strings.Join(lines, "")
	}
	return out
}

// TestCoverageMatchesGo wants go's coverage of a module from goty, with the
// same names, positions and counts.
func TestCoverageMatchesGo(t *testing.T) {
	t.Run("packages", func(t *testing.T) {
		compareWithGo(t, coverModule, cleanCover, []string{
			"test -cover ./...",
			"test -cover ./...", // from the cache
			"test -coverprofile=set.out ./...",
			"test -coverprofile count.out -covermode count ./lib",
			"test -covermode=atomic -coverpkg=./... -coverprofile=all.out ./...",
			"test -coverpkg=example.com/m/golib,example.com/m/untested -coverprofile=some.out . ./lib",
			"GOFLAGS=-cover test ./lib",
			"tool cover -func=set.out",
			"tool cover -func=all.out -o func.txt",
			"tool cover -html=set.out -o set.html",
			"list -cover -f {{.ImportPath}}:{{.Export}} ./golib",
			"! test -cover -run=None ./nowhere",
		}, "set.out", "count.out", "all.out", "some.out", "func.txt", "set.html")
	})
	t.Run("files", func(t *testing.T) {
		compareWithGo(t, coverModule, cleanCover, []string{
			"test -coverprofile=files.out lib/lib.goty lib/generated.goty lib/plain.go lib/lib_test.goty",
		}, "files.out")
	})
	t.Run("program", func(t *testing.T) {
		compareWithGo(t, coverModule, cleanCover, []string{
			"build -cover -coverpkg=./... -o ./app .",
			"GOCOVERDIR=$WORK/cov ./app",
			"GOCOVERDIR=$WORK/cov ./app x",
			"GOCOVERDIR=$WORK/cov run -cover . x",
			"tool covdata percent -i=cov",
			"tool covdata textfmt -i=cov -o=app.out",
			"tool cover -func=app.out",
		}, "app.out")
	})
	t.Run("toolexec", func(t *testing.T) {
		env, err := exec.LookPath("env")
		if err != nil {
			t.Skip(err)
		}
		compareWithGo(t, coverModule, cleanCover, []string{
			"test -toolexec=" + env + " -coverprofile=c.out ./lib",
		}, "c.out")
	})
	t.Run("cgo", func(t *testing.T) {
		if !testutil.CgoWorks() {
			t.Skip("cgo is not available")
		}
		compareWithGo(t, cgoModule, cleanCover, []string{
			"test -coverprofile=c.out .",
			"tool cover -func=c.out",
		}, "c.out")
	})
}

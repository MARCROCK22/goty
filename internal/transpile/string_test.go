package transpile_test

import (
	"go/token"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/transpile"
)

// TestBrokenValues checks that while somebody writes a value of a string, the
// translation for the editor has what is around it in its place.
func TestBrokenValues(t *testing.T) {
	for _, value := range []string{
		"", " ", "x.", "x.:d", "x:", "x:5", "x y", "x, ", "a +", "!", "(", "(x", "*", "&", "<-", "[", "[]", "x.(", "x[", "x[1", "x[1:",
		"f(", "f(x", "f(x, ", "f(x.", "f()?", "f()? ", "f()? \"a", "f()? $\"{", "f()? $\"{}", "f()? $\"{x.",
		"if", "if x", "if x { 1 }", "if x { 1 } else", "match", "match x", "match x { 1 => }", "match x { 1 =>", "match x { f(",
		"x =>", "(x int) =>", "f(x =>", "f(x => x.", "func", "func(", "func() int { return }()", "func() int { return x.", "L.", "return", "}",
		"x?", "x?.", "x?.y", "x?.y?.", "f(x)?.", "x ??", "x ?? ", "x ?? y?.", "x?.y ?? ", "?? x", "x?.(", "x?.y ?? z.",
	} {
		if strings.Count(value, "{") > strings.Count(value, "}") || strings.Count(value, "\"")%2 != 0 {
			continue // what comes after it is part of the value
		}
		for _, test := range []struct{ before, after, want, wantAfter string }{
			{"$", " + z", "", ") + z"},
			// A function that takes a format has "%s" for it, also then: go vet would
			// not like another one.
			{"fmt.Errorf($", ")", `fmt.Errorf("%s", `, "))"},
			{"fmt.Errorf(($", "))", `fmt.Errorf("%s", `, "))"},
		} {
			src := "package p\nimport \"fmt\"\nvar x = 1\nvar y = " + test.before + "\"a {first} {" + value + "} {last}\"" + test.after + "\nvar z = \"\"\n"
			if value == "}" {
				src = strings.Replace(src, "{}}", "}", 1)
			}
			fset := token.NewFileSet()
			f := transpile.Parse(fset, "/src/p.gty", []byte(src))
			types, _ := typecheck(f, fset)
			res, err := f.Translate(transpile.Editor, types)
			if err != nil {
				t.Errorf("%s: %v", value, err)
				continue
			}
			got := string(res.Go)
			if strings.Count(got, "first") != 1 || strings.Count(got, ", last"+test.wantAfter+"\nvar z = \"\"\n") != 1 || strings.Count(got, "last") != 1 || !strings.Contains(got, test.want) {
				t.Errorf("%s: the translation is\n%s", value, got)
			}
		}
	}
}

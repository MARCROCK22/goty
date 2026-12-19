package e2e

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// output is what a program of examples says at its end that it prints.
var output = regexp.MustCompile(`(?s)\n// Output:\n(.*)$`)

// TestExamples runs the programs of examples and compares what they print with what
// they say, also those of a copy for go. It also runs the other commands there: an example
// has to be as goty leaves it.
func TestExamples(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join("..", "examples"))
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile(filepath.Join(dir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	// trim removes the space at the end of each line, which the comments do not have.
	trim := func(text string) string {
		return regexp.MustCompile(`[ \t\r]+\n`).ReplaceAllString(strings.TrimRight(text, " \n")+"\n", "\n")
	}

	// goty export -o makes a copy for go.
	copied := filepath.Join(t.TempDir(), "copy")
	if out, code := run(t, dir, nil, gotyBin, "export", "-o", copied); code != 0 {
		t.Fatalf("goty export -o: exit code %d\n%s", code, out)
	}

	programs := 0
	err = filepath.WalkDir(dir, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "main.gty" && d.Name() != "main.go" {
			return err
		}
		programs++
		rel, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		m := output.FindSubmatch(src)
		if m == nil {
			t.Errorf("%s does not say its output", rel)
			return nil
		}
		want := regexp.MustCompile(`(?m)^// ?`).ReplaceAllString(string(m[1]), "")
		if !strings.Contains(string(readme), "("+rel+")") {
			t.Errorf("the README does not have %s", rel)
		}
		type tool struct{ name, program, dir string }
		tools := []tool{{"goty", gotyBin, dir}, {"copy", "go", copied}}
		if path.Dir(rel) == "mixed/library" {
			tools = append(tools, tool{"go", "go", dir}) // goty export wrote the .go files that it needs
		}
		for _, tool := range tools {
			t.Run(path.Dir(rel)+" "+tool.name, func(t *testing.T) {
				t.Parallel()
				if got, code := run(t, tool.dir, nil, tool.program, "run", "./"+path.Dir(rel)); code != 0 || trim(got) != trim(want) {
					t.Errorf("exit code %d, got\n%s\nwant\n%s", code, got, want)
				}
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if programs < 30 {
		t.Errorf("only %d programs", programs)
	}

	for _, args := range [][]string{
		{"vet", "./..."},
		{"test", "-cover", "./..."},
		{"fmt", "-l", "./..."},
		{"export", "-check", "./mixed/library/geometry"},
	} {
		t.Run(args[0], func(t *testing.T) {
			t.Parallel()
			out, code := run(t, dir, nil, gotyBin, args...)
			if code != 0 || args[0] != "test" && out != "" {
				t.Errorf("exit code %d\n%s", code, out)
			}
		})
	}
}

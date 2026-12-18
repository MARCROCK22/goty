package e2e

import (
	"maps"
	"regexp"
	"slices"
	"testing"
)

// fmtModule is a module with files to format in all the places go fmt looks
// at, or not.
var fmtModule = map[string]string{
	"go.mod":                        "module example.com/m\n\ngo 1.22\n\nrequire example.com/dep v1.0.0\n",
	"vendor/modules.txt":            "# example.com/dep v1.0.0\n## explicit\nexample.com/dep\n",
	"vendor/example.com/dep/dep.go": "package   dep\n",
	"main.goty":                     "package main\nimport _ \"example.com/dep\"\nfunc main( ) { }\n",
	"main_test.goty":                "package   main\n",
	"good.goty":                     "package main\n",
	"plain.go":                      "package   main\n",
	"a/a.goty":                      "package   a\n",
	"a/x_test.goty":                 "package   a_test\n",
	"a/a_plan9.goty":                "package   a\n",
	"a/cgo.goty":                    "package   a\nimport \"C\"\n",
	"a/testdata/t.goty":             "package   t\n",
	"bad/bad.goty":                  "package bad\n\nfunc f() { return + }\n",
	"bad/ok.goty":                   "package   bad\n",
	"badimport/b.goty":              "package   badimport\nimport \"example.com/m/none\"\n",
	"embed/e.goty":                  "package   embed\nimport _ \"embed\"\n//go:embed nofile\nvar x string\n",
	"mixed/m.goty":                  "package   mixed\n",
	"mixed/n.goty":                  "package   other\n",
	"only/only_plan9.goty":          "package   only\n",
	"nogo/README":                   "",
	"broken/clause.goty":            "packag   broken\n",
}

// TestFmtMatchesGo wants the files, the messages and the exit codes of go fmt
// from goty fmt.
func TestFmtMatchesGo(t *testing.T) {
	// go also says how gofmt ended, and prints its path.
	gofmtExit := regexp.MustCompile(`(?m)^exit status \d+\n`)
	gofmtCommand := regexp.MustCompile(`(?m)^(\S+[/\\]bin[/\\]gofmt(\.exe)?|goty fmt) `)
	clean := func(out string) string {
		return gofmtCommand.ReplaceAllString(gofmtExit.ReplaceAllString(out, ""), "gofmt ")
	}
	files := slices.Sorted(maps.Keys(fmtModule))
	for name, commands := range map[string][]string{
		"all":     {"! fmt -n ./...", "! fmt ./...", "! fmt ./..."},
		"verbose": {"! fmt -x ./...", "fmt -x ."},
		"one":     {"fmt", "fmt"},
		"names": {
			"fmt -n example.com/m/a ./a . example.com/m/embed",
			"fmt ./a", "fmt ./embed", "fmt ./only", "fmt ./badimport",
			"! fmt ./bad", "! fmt ./broken", "! fmt ./mixed", "fmt ./nogo", "! fmt ./nowhere",
			"! fmt example.com/m/nowhere", "fmt example.com/dep", "fmt fmt", "! fmt all",
		},
		"files":  {"fmt ./a/x_test.goty a/a.goty", "fmt $WORK/embed/e.goty", "! fmt bad/bad.goty"},
		"chdir":  {"fmt -C a -n", "fmt -C a", "fmt -C=embed ."},
		"module": {"fmt -mod=vendor ./a", "! fmt -mod=mod -n example.com/dep"},
	} {
		t.Run(name, func(t *testing.T) { compareWithGo(t, fmtModule, clean, commands, files...) })
	}
}

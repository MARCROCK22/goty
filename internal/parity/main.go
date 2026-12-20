// Parity runs gopls's own tests against goty-lsp and compares the results
// with gopls's.
//
// It copies gopls's sources at the version goty-lsp wraps, adds a switch to
// their test harness (see patch/), and runs the marker and integration tests
// twice: with gopls as the server, and with goty-lsp as the server and every
// .go file of the tests stored as .gty. Both servers run as separate
// processes, with the same gopls binary. A test that passes with gopls and
// fails with goty-lsp is a difference: it must be listed in known.txt with
// the reason, or parity fails.
//
// Usage:
//
//	go run ./internal/parity [-work dir] [-run regexp] [-pkgs list] [-report file]
package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/MARCROCK22/goty/internal/lsp"
)

//go:embed patch/*.txt
var patchFiles embed.FS

var (
	workFlag        = flag.String("work", "", "work directory (default: a new temporary directory)")
	runFlag         = flag.String("run", "", "run only the tests matching `regexp`")
	pkgsFlag        = flag.String("pkgs", "", "comma-separated gopls test `packages`, relative to the gopls module (default: the marker and integration tests)")
	knownFlag       = flag.String("known", "", "known differences `file` (default: known.txt next to this program)")
	reportFlag      = flag.String("report", "", "write the report to `file` too")
	timeoutFlag     = flag.String("timeout", "90m", "go test timeout")
	testTimeoutFlag = flag.String("testtimeout", "3m", "timeout of each integration test")
)

// defaultPackages are the gopls test packages the suite runs: the marker
// tests and the integration tests, without benchmarks and the tests of the
// harness itself.
var defaultPackages = []string{
	"./internal/test/marker",
	"./internal/test/integration",
	"./internal/test/integration/codelens",
	"./internal/test/integration/completion",
	"./internal/test/integration/debug",
	"./internal/test/integration/diagnostics",
	"./internal/test/integration/hover",
	"./internal/test/integration/inlayhints",
	"./internal/test/integration/misc",
	"./internal/test/integration/modfile",
	"./internal/test/integration/template",
	"./internal/test/integration/watch",
	"./internal/test/integration/web",
	"./internal/test/integration/workspace",
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("parity: ")
	flag.Parse()

	repo := strings.TrimSpace(string(output("", nil, "go", "list", "-m", "-f", "{{.Dir}}")))
	known := *knownFlag
	if known == "" {
		known = filepath.Join(repo, "internal", "parity", "known.txt")
	}
	work := *workFlag
	if work == "" {
		var err error
		if work, err = os.MkdirTemp("", "goty-parity-"); err != nil {
			log.Fatal(err)
		}
	}
	work, _ = filepath.Abs(work)
	bin := filepath.Join(work, "bin")
	src := filepath.Join(work, "gopls")

	log.Printf("preparing gopls %s in %s", lsp.GoplsVersion, src)
	var mod struct{ Dir string }
	if err := os.MkdirAll(work, 0o755); err != nil {
		log.Fatal(err)
	}
	if err := json.Unmarshal(output(work, []string{"GOFLAGS=-mod=mod"}, "go", "mod", "download", "-json", "golang.org/x/tools/gopls@"+lsp.GoplsVersion), &mod); err != nil {
		log.Fatal(err)
	}
	if err := os.RemoveAll(src); err != nil {
		log.Fatal(err)
	}
	if err := copyTree(mod.Dir, src); err != nil {
		log.Fatal(err)
	}
	if err := patch(src); err != nil {
		log.Fatal(err)
	}
	run(repo, nil, "go", "build", "-o", bin+string(filepath.Separator), "./cmd/goty", "./cmd/goty-lsp")
	run(src, []string{"GOWORK=off"}, "go", "build", "-o", filepath.Join(bin, "gopls"), ".")

	pkgs := defaultPackages
	if *pkgsFlag != "" {
		pkgs = strings.Split(*pkgsFlag, ",")
	}
	all := map[string]results{}
	for _, mode := range []string{"gopls", "goty"} {
		log.Printf("running gopls's tests with GOTY_PARITY=%s", mode)
		out := filepath.Join(work, mode+".json")
		if err := goTest(src, bin, mode, *runFlag, pkgs, out); err != nil {
			log.Fatal(err)
		}
		r, err := readResults(out)
		if err != nil {
			log.Fatal(err)
		}
		all[mode] = r
	}

	knownDiffs, err := readKnown(known)
	if err != nil {
		log.Fatal(err)
	}
	c := compare(all["gopls"], all["goty"], knownDiffs)

	// Run unexpected differences again, to tell them from flaky tests.
	if len(c.unexpected) > 0 {
		log.Printf("running %d differing tests again", len(c.unexpected))
		byPkg := map[string][]testID{}
		for _, id := range c.unexpected {
			byPkg[id.pkg] = append(byPkg[id.pkg], id)
		}
		again := results{}
		for pkg, ids := range byPkg {
			out := filepath.Join(work, "goty-again.json")
			rel := "./" + strings.TrimPrefix(pkg, goplsModule+"/")
			if err := goTest(src, bin, "goty", rerunPattern(ids), []string{rel}, out); err != nil {
				log.Fatal(err)
			}
			r, err := readResults(out)
			if err != nil {
				log.Fatal(err)
			}
			for id, res := range r {
				again[id] = res
			}
		}
		c.retry(again)
	}

	report := c.report()
	fmt.Print(report)
	if *reportFlag != "" {
		if err := os.WriteFile(*reportFlag, []byte(report), 0o644); err != nil {
			log.Fatal(err)
		}
	}
	if summary := os.Getenv("GITHUB_STEP_SUMMARY"); summary != "" {
		if f, err := os.OpenFile(summary, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644); err == nil {
			f.WriteString(report)
			f.Close()
		}
	}
	if len(c.unexpected) > 0 {
		os.Exit(1)
	}
}

const goplsModule = "golang.org/x/tools/gopls"

// goTest runs the tests of pkgs in the gopls sources at src with the
// server of mode, writing go test's JSON output to out.
func goTest(src, bin, mode, run string, pkgs []string, out string) error {
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	args := []string{"test", "-json", "-count=1", "-timeout", *timeoutFlag}
	if run != "" {
		args = append(args, "-run", run)
	}
	args = append(args, pkgs...)
	cmd := exec.Command("go", args...)
	cmd.Dir = src
	cmd.Env = append(os.Environ(),
		"GOWORK=off",
		"GOTY_PARITY="+mode,
		"GOTY_PARITY_GOPLS="+filepath.Join(bin, "gopls"),
		"GOTY_PARITY_LSP="+filepath.Join(bin, "goty-lsp"),
		"GOTY_PARITY_GOTY="+filepath.Join(bin, "goty"),
		// Some integration tests need gopls in the test process, as when
		// they make it report a bug: with gopls in a process of its own,
		// they wait forever. Fail them after a while instead.
		"GOPLS_INTEGRATION_TEST_TIMEOUT="+*testTimeoutFlag,
	)
	cmd.Stdout = f
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	if _, ok := err.(*exec.ExitError); ok {
		err = nil // failing tests: the results tell
	}
	return err
}

// A replacement is a change to a file of gopls's sources: old must occur
// exactly once.
type replacement struct {
	file, old, new string
}

var replacements = []replacement{
	{
		"internal/test/integration/fake/workdir.go",
		"func (r RelativeTo) AbsPath(path string) string {",
		"func (r RelativeTo) absPath(path string) string { // goty: see goty_parity.go",
	},
	{
		"internal/test/integration/fake/workdir.go",
		"\tfp := rel.AbsPath(path)\n\tif err := os.MkdirAll(filepath.Dir(fp), 0755); err != nil {\n",
		"\tfp := rel.gotyPath(path, content) // goty: see goty_parity.go\n\tif err := os.MkdirAll(filepath.Dir(fp), 0755); err != nil {\n",
	},
	{
		"internal/test/integration/fake/workdir.go",
		"\toldAbs := w.AbsPath(oldPath)\n\tnewAbs := w.AbsPath(newPath)\n",
		"\toldAbs := w.AbsPath(oldPath)\n\tnewAbs := gotyRenamed(oldAbs, w.AbsPath(newPath)) // goty: see goty_parity.go\n",
	},
	{
		"internal/test/integration/fake/workdir.go",
		"func (r RelativeTo) RelPath(fp string) string {",
		"func (r RelativeTo) relPath(fp string) string { // goty: see goty_parity.go",
	},
	{
		"internal/test/integration/fake/sandbox.go",
		"func (sb *Sandbox) RunGoCommand(ctx context.Context, dir, verb string, args, env []string, checkForFileChanges bool) ([]byte, error) {\n",
		"func (sb *Sandbox) RunGoCommand(ctx context.Context, dir, verb string, args, env []string, checkForFileChanges bool) ([]byte, error) {\n" +
			"\tif gotyMode { // goty\n\t\treturn sb.runGotyCommand(ctx, dir, verb, args, env, checkForFileChanges)\n\t}\n",
	},
	{
		"internal/test/integration/runner.go",
		"\t\tif modes&tc.mode == 0 {\n\t\t\tcontinue\n\t\t}\n",
		"\t\tif modes&tc.mode == 0 {\n\t\t\tcontinue\n\t\t}\n" +
			"\t\tif ParityConnector() != nil && tc.mode != Default {\n\t\t\tcontinue // goty: the parity suite tests one server\n\t\t}\n",
	},
	{
		"internal/test/integration/runner.go",
		"\t\t\tts := servertest.NewPipeServer(ss, framer)\n",
		"\t\t\tvar ts servertest.Connector = servertest.NewPipeServer(ss, framer)\n" +
			"\t\t\tif pc := ParityConnector(); pc != nil {\n\t\t\t\tts = pc // goty\n\t\t\t}\n",
	},
	{
		"internal/test/integration/fake/workdir.go",
		"func (w *Workdir) URIToPath(uri protocol.DocumentURI) string {",
		"func (w *Workdir) uriToPath(uri protocol.DocumentURI) string { // goty: see goty_parity.go",
	},
	{
		"internal/test/integration/env.go",
		"\ta.state.logs = append(a.state.logs, m)\n",
		"\ta.state.logs = append(a.state.logs, parityLog(m)) // goty\n",
	},
	{
		"internal/test/marker/marker_test.go",
		"\t\tgotMD = strings.ReplaceAll(gotMD, filepath.ToSlash(abs), \"$WORKDIR\")\n",
		"\t\tgotMD = strings.ReplaceAll(gotMD, filepath.ToSlash(abs), \"$WORKDIR\")\n" +
			"\t\tgotMD = integration.ParityNormalize(gotMD) // goty\n",
	},
	{
		"internal/test/marker/codeaction_test.go",
		"\t\tdata = bytes.ReplaceAll(data, []byte(mark.run.env.Sandbox.Workdir.RootURI()), []byte(\"$WORKDIR\"))\n",
		"\t\tdata = bytes.ReplaceAll(data, []byte(mark.run.env.Sandbox.Workdir.RootURI()), []byte(\"$WORKDIR\"))\n" +
			"\t\tdata = []byte(integration.ParityNormalize(string(data))) // goty\n",
	},
	{
		"internal/test/marker/marker_test.go",
		"\tserver := servertest.NewPipeServer(ss, jsonrpc2.NewRawStream)\n",
		"\tvar server servertest.Connector = servertest.NewPipeServer(ss, jsonrpc2.NewRawStream)\n" +
			"\tif pc := integration.ParityConnector(); pc != nil {\n\t\tserver = pc // goty\n\t}\n",
	},
}

// patch adds the parity switch to gopls's test harness in src.
func patch(src string) error {
	for _, r := range replacements {
		path := filepath.Join(src, filepath.FromSlash(r.file))
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if n := bytes.Count(data, []byte(r.old)); n != 1 {
			return fmt.Errorf("patching %s: found %d times, want once: %q", r.file, n, r.old)
		}
		data = bytes.Replace(data, []byte(r.old), []byte(r.new), 1)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return err
		}
	}
	for name, dest := range map[string]string{
		"patch/fake.go.txt":        "internal/test/integration/fake/goty_parity.go",
		"patch/integration.go.txt": "internal/test/integration/goty_parity.go",
	} {
		data, err := patchFiles.ReadFile(name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(src, filepath.FromSlash(dest)), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// copyTree copies the directory tree at from, read-only as in the module
// cache, to a writable tree at to.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, path)
		dest := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dest, data, 0o644)
	})
}

func run(dir string, env []string, name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("%s %s: %v", name, strings.Join(args, " "), err)
	}
}

func output(dir string, env []string, name string, args ...string) []byte {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		log.Fatalf("%s %s: %v", name, strings.Join(args, " "), err)
	}
	return out
}

package gofmt

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/MARCROCK22/goty/internal/testutil"
)

func goroot(t *testing.T) string {
	t.Helper()
	dir, err := testutil.GOROOT()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// outcome is what running a formatter gives.
type outcome struct {
	stdout, stderr string
	exit           int
}

// runGofmt runs go's gofmt.
func runGofmt(t *testing.T, stdin string, args ...string) outcome {
	t.Helper()
	cmd := exec.Command(filepath.Join(goroot(t), "bin", "gofmt"), args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); cmd.ProcessState == nil {
		t.Fatal(err)
	}
	o := outcome{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
	if o.exit == 1 && o.stderr != "" {
		// gofmt forgets an error if a later file differs.
		o.exit = 2
	}
	return o
}

// run runs the formatter of this package as gofmt would run.
func run(t *testing.T, stdin string, opts Options, files ...string) outcome {
	t.Helper()
	f, err := New(opts)
	if err != nil {
		return outcome{"", err.Error() + "\n", 2}
	}
	var stdout, stderr bytes.Buffer
	st := f.Run(files, strings.NewReader(stdin), &stdout, &stderr)
	exit := 0
	if st.Differs {
		exit = 1
	}
	if st.Failed {
		exit = 2
	}
	return outcome{stdout.String(), stderr.String(), exit}
}

func compare(t *testing.T, what string, got, want outcome) {
	t.Helper()
	if got.exit != want.exit {
		t.Errorf("%s: exit code %d, want %d", what, got.exit, want.exit)
	}
	if got.stdout != want.stdout {
		t.Errorf("%s: stdout differs from gofmt's\n%s", what, firstDifference(got.stdout, want.stdout))
	}
	if got.stderr != want.stderr {
		t.Errorf("%s: stderr differs from gofmt's\n%s", what, firstDifference(got.stderr, want.stderr))
	}
}

func firstDifference(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	from := strings.LastIndexByte(want[:i], '\n') + 1
	cut := func(s string) string { return s[from:min(len(s), from+300)] }
	return "got:\n" + cut(got) + "\nwant:\n" + cut(want)
}

// TestMatchesGofmt checks that the output is gofmt's, byte for byte, on every
// .go file in GOROOT, including the ones that do not parse, with -d, -l and
// -s; and with the other flags on a sample of them, as rewriting is slow.
// (TestFormatMatchesGofmt, in internal/syntax, compares the format of all of
// them without flags.)
func TestMatchesGofmt(t *testing.T) {
	files, err := testutil.GoFiles()
	if err != nil {
		t.Fatal(err)
	}
	sample := func(n int) []string {
		var s []string
		for i := 0; i < len(files); i += n {
			s = append(s, files[i])
		}
		return s
	}
	every := 1
	if testing.Short() {
		every = 20
	}
	for _, tt := range []struct {
		name  string
		every int
		args  []string
		opts  Options
	}{
		{"simplify and diff", every, []string{"-s", "-d", "-l"}, Options{Simplify: true, Diff: true, List: true}},
		{"print", 20, nil, Options{}},
		{"all errors", 10, []string{"-l", "-e"}, Options{List: true, AllErrors: true}},
		{"rewrite", 30, []string{"-l", "-d", "-r", "a[b:c] -> c[b:a]"}, Options{List: true, Diff: true, Rewrite: "a[b:c] -> c[b:a]"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for batch := range slices.Chunk(sample(tt.every), 200) {
				compare(t, "files from "+batch[0], run(t, "", tt.opts, batch...), runGofmt(t, "", append(tt.args, batch...)...))
				if t.Failed() {
					return
				}
			}
		})
	}
}

// TestGofmtTestdata runs gofmt's own tests: it formats each NAME.input with
// the flags in its //gofmt comment, and NAME.golden again, and wants
// NAME.golden.
func TestGofmtTestdata(t *testing.T) {
	dir := filepath.Join(goroot(t), "src", "cmd", "gofmt", "testdata")
	inputs, err := filepath.Glob(filepath.Join(dir, "*.input"))
	if err != nil || len(inputs) < 30 {
		t.Fatalf("found %d inputs in %s: %v", len(inputs), dir, err)
	}
	flagsComment := regexp.MustCompile(`(?m)^\s*//gofmt (.*)$`)
	for _, input := range inputs {
		t.Run(strings.TrimSuffix(filepath.Base(input), ".input"), func(t *testing.T) {
			golden := strings.TrimSuffix(input, ".input") + ".golden"
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{input, golden} {
				src, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				var opts Options
				stdin := false
				if m := flagsComment.FindSubmatch(src); m != nil {
					// As gofmt's test: a rule has no spaces.
					for _, flag := range strings.Fields(string(m[1])) {
						name, value, _ := strings.Cut(flag, "=")
						switch name {
						case "-s":
							opts.Simplify = true
						case "-r":
							opts.Rewrite = value
						case "-stdin":
							stdin = true
						default:
							t.Fatalf("unknown flag %q", flag)
						}
					}
				}
				got := outcome{}
				if stdin {
					got = run(t, string(src), opts, Stdin)
				} else {
					got = run(t, "", opts, file)
				}
				if got.exit != 0 || got.stdout != string(want) {
					t.Errorf("%s: exit code %d, %s\n%s", filepath.Base(file), got.exit, got.stderr, firstDifference(got.stdout, string(want)))
				}
			}
		})
	}
}

// TestStdin compares fragments of programs with gofmt: it accepts them on the
// standard input only.
func TestStdin(t *testing.T) {
	for _, tt := range []struct {
		name, src string
		args      []string
		opts      Options
	}{
		{"file", "package p\nvar  x = 1\n", nil, Options{}},
		{"declarations", "\n  var  x = 1\nfunc f( ) { }\n\n", nil, Options{}},
		{"statements", "\t\tx  := 1\n\t\tif x>1 { return }\n", nil, Options{}},
		{"expression", "a+b *c", nil, Options{}},
		{"spaces", "  \n\t\n", nil, Options{}},
		{"empty", "", nil, Options{}},
		{"error", "package p\nvar  = 1\n", nil, Options{}},
		{"list", "x  := 1\n", []string{"-l"}, Options{List: true}},
		{"diff", "x  := 1\n", []string{"-d"}, Options{Diff: true}},
		{"write", "x  := 1\n", []string{"-w"}, Options{Write: true}},
		{"rewrite a fragment", "x  := a\n", []string{"-r", "a -> b"}, Options{Rewrite: "a -> b"}},
		{"bad rule", "x\n", []string{"-r", "a"}, Options{Rewrite: "a"}},
		{"bad pattern", "x\n", []string{"-r", "a+ -> b"}, Options{Rewrite: "a+ -> b"}},
		{"CRLF", "package p\r\n\r\nvar  x = `a\r\nb`\r\n", nil, Options{}},
		{"byte order mark", "\uFEFFpackage p\nvar  x = 1\n", nil, Options{}},
		{"names of goty", "package p\nfunc assert(in  bool) { enum:=in; _ = enum }\n", nil, Options{}},
		{"names of goty in a fragment", "match  := is(in)\n", nil, Options{}},
		{"names of goty in a rule", "x  := in\n", []string{"-r", "in -> errdefer"}, Options{Rewrite: "in -> errdefer"}},
		{"names of goty and an error", "package p\nfunc assert(in bool) { match := in\n_ = match }\nvar = 1\n", nil, Options{}},
		{"names of goty and an error in a fragment", "in := 1\nvar = 1\n", nil, Options{}},
		{"names of goty and errors", "package p\nfunc assert(in bool) {}\nvar = 1\nvar = 2\n", []string{"-e"}, Options{AllErrors: true}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			compare(t, "stdin", run(t, tt.src, tt.opts, Stdin), runGofmt(t, tt.src, tt.args...))
		})
	}
}

// TestRewriteKeywords checks the rules on errdefer and assert, which are keywords in goty and
// names in Go: a rule is parsed once for each, and does nothing in the files where it does not
// parse.
func TestRewriteKeywords(t *testing.T) {
	const before, after = "package p\n\nfunc f() {\n\t", "\n}\n"
	file := filepath.Join(t.TempDir(), "x.gty")
	for _, test := range []struct{ rule, stmt, want string }{
		{"inc(a) -> inc(a + 1)", "errdefer (func() { inc(3) })()", "errdefer (func() { inc(3 + 1) })()"},
		{"inc(a) -> inc(a + 1)", "errdefer (get(inc(1))).close(inc(2)) // it", "errdefer (get(inc(1 + 1))).close(inc(2 + 1)) // it"},
		{"inc(a) -> inc(a + 1)", "errdefer(get(inc(1))).close(inc(2))", "errdefer (get(inc(1 + 1))).close(inc(2 + 1))"},
		{"inc(a) -> inc(a + 1)", "assert (g(inc(2)))", "assert (g(inc(2 + 1)))"},
		{"inc(a) -> inc(a + 1)", "assert(g(inc(2)))", "assert (g(inc(2 + 1)))"},
		{"inc(a) -> inc(a + 1)", "assert (g(inc(1))).h(inc(2)) == x, inc(4)", "assert (g(inc(1 + 1))).h(inc(2+1)) == x, inc(4 + 1)"},
		{"inc(a) -> inc(a + 1)", "switch {\n\tcase true:\n\t\tassert (inc(2))\n\t}", "switch {\n\tcase true:\n\t\tassert (inc(2 + 1))\n\t}"},
		{"inc(a) -> inc(a + 1)", "select {\n\tdefault:\n\t\tassert(inc(2))\n\t}", "select {\n\tdefault:\n\t\tassert (inc(2 + 1))\n\t}"},
		{"inc(a) -> inc(a + 1)", "if true {\n\tlabel:\n\t\tassert (inc(2))\n\t}", "if true {\n\tlabel:\n\t\tassert (inc(2 + 1))\n\t}"},
		{"a + b -> b + a", "assert ((x+y)*z == 9)", "assert ((y+x)*z == 9)"},
		{"a + b -> b + a", "assert(x + y)", "assert (y + x)"},
		{"assert(a) -> check(a)", "assert(x).y()", "assert (x).y()"},
		{"assert(a) -> check(a)", "assert (x)", "assert (x)"},
		{"(a) -> a", "assert (x == y)", "assert x == y"},
		{"(a) -> a", "errdefer (f)()", "errdefer f()"},
		{"(a) -> a", "errdefer(f)()", "errdefer f()"},
		{"in -> input", "x := 1 in []int{1}", "x := 1 in []int{1}"},
	} {
		if err := os.WriteFile(file, []byte(before+test.stmt+after), 0o644); err != nil {
			t.Fatal(err)
		}
		got := run(t, "", Options{Rewrite: test.rule}, file)
		if want := (outcome{stdout: before + test.want + after}); got != want {
			t.Errorf("%s in %s: %+v", test.rule, test.stmt, got)
		}
	}

	// The standard input is what gofmt makes of it if it is Go, where the keywords are names.
	for _, test := range []struct{ rule, stmt, want string }{
		{"assert(a) -> check(a)", "x := assert(1)", "x := check(1)"},
		{"assert(a) -> check(a)", "assert(x)\n\terrdefer(f)()", "check(x)\n\terrdefer(f)()"},
		{"inc(a) -> inc(a + 1)", "errdefer (f)(inc(1))", "errdefer(f)(inc(1 + 1))"},
		{"in -> input", "in := is(1)", "input := is(1)"},
		{"(a) -> a", "assert (x == y)", "assert(x == y)"},
	} {
		in := before + test.stmt + after
		got := run(t, in, Options{Rewrite: test.rule}, Stdin)
		if want := (outcome{stdout: before + test.want + after}); got != want {
			t.Errorf("%s in %s: %+v", test.rule, test.stmt, got)
		}
		if want := runGofmt(t, in, "-r", test.rule); got != want {
			t.Errorf("%s in %s: %+v, gofmt: %+v", test.rule, test.stmt, got, want)
		}
	}
	// A replacement that cannot be written where its pattern has something.
	in := before + "x := 1 in []int{1}" + after
	if got := run(t, in, Options{Rewrite: "x -> in"}, Stdin); got.exit != 2 || got.stderr != "<standard input>: parsing replacement  in at 1:2: in is a keyword of goty, so it cannot be a name\n" {
		t.Errorf("a replacement that is a keyword: %+v", got)
	}

	dir := t.TempDir()
	goFile, gotyFile := filepath.Join(dir, "a.go"), filepath.Join(dir, "b.gty")
	for name, text := range map[string]string{goFile: "package p\n\nvar in, x = 1, 2\n", gotyFile: "package p\n\nvar x = 1 in []int{1}\n"} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for rule, want := range map[string]string{"in -> input": goFile + "\n", "x -> y": goFile + "\n" + gotyFile + "\n", "a in b -> b": gotyFile + "\n"} {
		if got := run(t, "", Options{Rewrite: rule, List: true}, goFile, gotyFile); got != (outcome{stdout: want}) {
			t.Errorf("%s: %+v, want %q", rule, got, want)
		}
	}
	want := outcome{goFile + "\n", gotyFile + ": parsing replacement  in at 1:2: in is a keyword of goty, so it cannot be a name\n", 2}
	if got := run(t, "", Options{Rewrite: "x -> in", List: true}, goFile, gotyFile); got != want {
		t.Errorf("a replacement that is a keyword: %+v, want %+v", got, want)
	}
	counts := filepath.Join(dir, "c.gty")
	if err := os.WriteFile(counts, []byte("package p\n\nvar n = count\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want = outcome{"", counts + ": parsing replacement  in at 1:2: in is a keyword of goty, so it cannot be a name\n", 2}
	if got := run(t, "", Options{Rewrite: "count -> in", List: true}, gotyFile, counts); got != want {
		t.Errorf("a replacement that is a keyword, where the pattern is: %+v, want %+v", got, want)
	}
	if got := run(t, "", Options{Rewrite: "in -> "}, goFile); got.exit != 2 || got.stderr != "parsing replacement   at 1:2: expected operand, found 'EOF'\n" {
		t.Errorf("a rule that parses in no file: %+v", got)
	}
}

// TestWrite checks that -w changes only the files whose format changes,
// keeps their permissions and leaves nothing else behind.
func TestWrite(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string, perm os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), perm); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := write("good.gty", "package p\n", 0o644)
	bad := write("bad.gty", "package  p\n\n\n\nvar x int\n", 0o600)
	broken := write("broken.gty", "package p\nvar\n", 0o644)
	before, err := os.Stat(good)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.gty")
	target := write("target.txt", "package   p\n", 0o644)
	files := []string{good, bad, broken, filepath.Join(dir, "missing.gty")}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		files = append(files, link)
	}

	got := run(t, "", Options{List: true, Write: true}, files...)
	if got.exit != 2 {
		t.Errorf("exit code %d, want 2", got.exit)
	}
	wantOut := bad + "\n"
	if runtime.GOOS != "windows" {
		wantOut += link + "\n"
	}
	if got.stdout != wantOut {
		t.Errorf("stdout %q, want %q", got.stdout, wantOut)
	}
	for _, want := range []string{broken + ":2:5: expected ", "missing.gty: " + testutil.NotExist()} {
		if !strings.Contains(got.stderr, want) && runtime.GOOS != "windows" {
			t.Errorf("stderr %q does not have %q", got.stderr, want)
		}
	}
	for path, want := range map[string]string{
		good: "package p\n", bad: "package p\n\nvar x int\n", broken: "package p\nvar\n",
	} {
		if text, err := os.ReadFile(path); err != nil || string(text) != want {
			t.Errorf("%s has %q (%v), want %q", path, text, err, want)
		}
	}
	if after, err := os.Stat(good); err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("a formatted file was written again: %v", err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(bad); err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("permissions %v, want 0600 (%v)", info.Mode().Perm(), err)
		}
		if text, err := os.ReadFile(target); err != nil || string(text) != "package p\n" {
			t.Errorf("the target of a link has %q (%v)", text, err)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode().Type() != fs.ModeSymlink {
			t.Errorf("the link is not a link any more (%v)", err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".gty") && e.Name() != "target.txt" {
			t.Errorf("left behind %s", e.Name())
		}
	}
}

// TestRunOrder checks that the output of many files comes in their order.
func TestRunOrder(t *testing.T) {
	dir := t.TempDir()
	var files []string
	var want strings.Builder
	for i := range 200 {
		path := filepath.Join(dir, string(rune('a'+i%26))+strings.Repeat("x", i/26)+".gty")
		text := "package p\n\nvar x = " + strings.Repeat("1 + ", i*20%997) + "1\n"
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, path)
		want.WriteString(text)
	}
	f, err := New(Options{})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if st := f.Run(files, nil, &out, io.Discard); st.Failed {
		t.Error("failed")
	}
	if out.String() != want.String() {
		t.Error("output is out of order, or not what the files have")
	}
}

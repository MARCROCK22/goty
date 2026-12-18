package e2e

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// compareWithGo runs the same commands with go on a module, whose .goty files
// it names .go, and with goty on the module as it is. It wants the same output
// and exit code from each, and the same content in the files called outputs.
//
// A command is the arguments of go or goty, or a program that starts with
// "./"; KEY=VALUE arguments before it go to its environment, and $WORK is the
// module's directory and $EXE the extension of programs. Commands that start with "! " must fail. clean, if not
// nil, changes every output before they are compared; names ending in .goty
// are already changed then.
func compareWithGo(t *testing.T, module map[string]string, clean func(string) string, commands []string, outputs ...string) {
	t.Helper()
	t.Parallel()
	run := func(tool string, rename func(string) string) (results []string) {
		work := t.TempDir()
		for name, content := range module {
			path := filepath.Join(work, filepath.FromSlash(rename(name)))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, path, content)
		}
		output := func(data []byte) string {
			s := strings.ReplaceAll(normalize(string(data), work), ".goty", ".go")
			if clean != nil {
				s = clean(s)
			}
			return s
		}
		expand := strings.NewReplacer("$WORK", work, "$EXE", exe).Replace
		for _, command := range commands {
			command, fails := strings.CutPrefix(command, "! ")
			args := strings.Fields(command)
			env := baseEnv()
			for strings.Contains(args[0], "=") {
				env = append(env, expand(args[0]))
				args = args[1:]
			}
			for i, arg := range args {
				args[i] = expand(rename(arg))
			}
			name := tool
			if strings.HasPrefix(args[0], "./") {
				name, args = filepath.Join(work, args[0]), args[1:]
			}
			cmd := exec.Command(name, args...)
			cmd.Dir, cmd.Env = work, env
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			code := exitCode(t, cmd.Run())
			if tool == "go" && fails != (code != 0) {
				t.Fatalf("go %s: exit code %d\n%s%s", command, code, &stdout, &stderr)
			}
			results = append(results, "exit "+strconv.Itoa(code)+"\n"+output(stdout.Bytes())+"\n"+output(stderr.Bytes()))
		}
		for _, name := range outputs {
			data, err := os.ReadFile(filepath.Join(work, filepath.FromSlash(rename(name))))
			if err != nil {
				t.Fatal(err)
			}
			results = append(results, output(data))
		}
		return results
	}
	want := run("go", func(name string) string { return strings.ReplaceAll(name, ".goty", ".go") })
	got := run(gotyBin, func(name string) string { return name })
	for i, name := range slices.Concat(commands, outputs) {
		if got[i] != want[i] {
			t.Errorf("%s\n--- goty ---\n%s\n--- go ---\n%s", name, got[i], want[i])
		}
	}
}

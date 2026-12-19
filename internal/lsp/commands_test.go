package lsp

import (
	"path/filepath"
	"testing"
	"time"
)

func TestCommandsEnd(t *testing.T) {
	c := newCommands()
	quick, slow := c.start(), c.start()
	ended := make(chan bool, 2)
	go func() {
		time.Sleep(10 * time.Millisecond)
		ended <- c.ctx.Err() == nil
		quick()
	}()
	go func() {
		<-c.ctx.Done()
		ended <- true
		slow()
	}()
	c.end()
	if len(ended) != 2 {
		t.Errorf("end waited for %d commands, want 2", len(ended))
	} else if !<-ended {
		t.Error("end did not wait before it canceled the commands")
	}
	if c.start() != nil {
		t.Error("a command started after the end")
	}

	c = newCommands()
	c.start() // and it never ends
	c.end()
	if c.ctx.Err() == nil {
		t.Error("end did not cancel the commands")
	}
}

// TestGoplsExitWhileLoading checks that goty-lsp leaves nothing behind if the editor
// exits while the go command runs.
func TestGoplsExitWhileLoading(t *testing.T) {
	tmp := t.TempDir()
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, tmp)
	}
	overlays := func() []string {
		names, _ := filepath.Glob(filepath.Join(tmp, "goty-lsp-*"))
		return names
	}
	s, served := startGotySession(t, map[string]string{
		"go.mod":   "module example.com/m\n\ngo 1.27\n",
		"main.gty": "package main\n\nfunc main() {\n\tx := if true { 1 } else { 2 }\n\tprintln(x)\n}\n",
	})
	s.open("main.gty")
	s.wait("main.gty")
	s.edit("main.gty", "package main\n", "package main\n\nimport \"os\"\n\nvar _ = os.Args\n")
	for start := time.Now(); len(overlays()) == 0; time.Sleep(time.Millisecond) {
		if time.Since(start) > 30*time.Second {
			t.Fatal("goty-lsp did not load the package again")
		}
	}
	s.stop(served)
	if names := overlays(); len(names) > 0 {
		t.Errorf("goty-lsp left %q", names)
	}
}

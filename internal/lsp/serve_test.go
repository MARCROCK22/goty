package lsp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"
)

// TestMain lets the test binary stand in for gopls: see fakeGopls.
func TestMain(m *testing.M) {
	if mode := os.Getenv("GOTY_LSP_FAKE_GOPLS"); mode != "" {
		fakeGopls(mode)
		return
	}
	os.Exit(m.Run())
}

// fakeGopls is a gopls that, in mode "exit", reads messages until exit and
// then exits, as gopls does; in mode "die", it exits right away.
func fakeGopls(mode string) {
	if mode == "die" {
		os.Exit(0)
	}
	s := newStream(os.Stdin, os.Stdout)
	for {
		body, err := s.read()
		if err != nil {
			os.Exit(1)
		}
		if m, err := parseMessage(body); err == nil && m.Method == "exit" {
			os.Exit(0)
		}
	}
}

// serveFake runs Serve with fakeGopls in the given mode, sends the editor's
// messages, and returns what Serve returns.
func serveFake(t *testing.T, mode string, messages ...string) error {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOTY_LSP_FAKE_GOPLS", mode)
	inR, inW := io.Pipe()
	defer inW.Close()
	served := make(chan error, 1)
	go func() { served <- Serve(context.Background(), inR, io.Discard, Options{Gopls: exe}) }()
	go func() { // Serve may end before reading them all
		editor := newStream(nil, inW)
		for _, m := range messages {
			if editor.write([]byte(m)) != nil {
				return
			}
		}
	}()
	select {
	case err := <-served:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("Serve did not return")
		return nil
	}
}

// TestServeExit checks that Serve ends cleanly when the editor sends exit.
// The editor loop nearly always returns before gopls is seen to exit; the
// other order is TestGoplsEnded's.
func TestServeExit(t *testing.T) {
	if err := serveFake(t, "exit", `{"jsonrpc":"2.0","method":"exit"}`); err != nil {
		t.Fatalf("Serve: %v", err)
	}
}

// TestServeGoplsDies checks that Serve fails when gopls exits on its own.
func TestServeGoplsDies(t *testing.T) {
	if err := serveFake(t, "die"); err == nil || err.Error() != "gopls exited" {
		t.Fatalf("Serve: %v, want gopls exited", err)
	}
}

func TestGoplsEnded(t *testing.T) {
	broken := errors.New("invalid message from gopls")
	for _, tt := range []struct {
		err    error
		exited bool
		want   string
	}{
		{nil, true, ""},
		{io.EOF, true, ""},
		{nil, false, "gopls exited"},
		{io.EOF, false, "gopls exited"},
		{fmt.Errorf("reading: %w", io.EOF), false, "gopls exited"},
		{broken, true, broken.Error()},
		{broken, false, broken.Error()},
	} {
		got := ""
		if err := goplsEnded(tt.err, tt.exited); err != nil {
			got = err.Error()
		}
		if got != tt.want {
			t.Errorf("goplsEnded(%v, %v) = %q, want %q", tt.err, tt.exited, got, tt.want)
		}
	}
}

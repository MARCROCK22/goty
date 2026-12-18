package lsp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// GoplsVersion is the gopls goty-lsp wraps: the one the parity suite runs
// against.
const GoplsVersion = "v0.25.0"

// FindGopls returns the gopls goty-lsp runs: $GOTY_GOPLS if set, otherwise
// gopls GoplsVersion in goty's cache, which it installs with go install the
// first time, reporting progress to log.
func FindGopls(log io.Writer) (string, error) {
	if path := os.Getenv("GOTY_GOPLS"); path != "" {
		return path, nil
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("finding gopls: %w", err)
	}
	dir := filepath.Join(cache, "goty", "gopls", GoplsVersion)
	exe := filepath.Join(dir, "gopls")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if _, err := os.Stat(exe); err == nil {
		return exe, nil
	}

	goBin, err := exec.LookPath("go")
	if err != nil {
		return "", errors.New("gopls is not installed and go is not in PATH to install it")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	// Install into a fresh directory and move the result into place, so
	// that another goty-lsp never runs a half-written gopls.
	tmp, err := os.MkdirTemp(dir, "install-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	fmt.Fprintf(log, "goty-lsp: installing gopls %s in %s\n", GoplsVersion, dir)
	cmd := exec.Command(goBin, "install", "golang.org/x/tools/gopls@"+GoplsVersion)
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "GOBIN="+tmp, "GOFLAGS=", "GOWORK=off")
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("installing gopls %s: %w", GoplsVersion, err)
	}
	if err := os.Rename(filepath.Join(tmp, filepath.Base(exe)), exe); err != nil {
		return "", fmt.Errorf("installing gopls %s: %w", GoplsVersion, err)
	}
	return exe, nil
}

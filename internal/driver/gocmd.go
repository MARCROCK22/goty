package driver

import (
	"os"
	"os/exec"
	"path/filepath"
)

// goCommand returns the go command goty runs: the first go on PATH that is
// not goty itself. goty can be on PATH as go (a link to it or a copy of it
// named go, as the VS Code extension sets up so that Delve builds with goty);
// running that go would run goty again, forever.
func goCommand() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return exec.LookPath("go")
	}
	info, err := os.Stat(self)
	if err != nil {
		return exec.LookPath("go")
	}
	return findGo(os.Getenv("PATH"), info)
}

// findGo looks for go in the directories of pathList, skipping the file self.
// Like exec.LookPath, it ignores relative directories.
func findGo(pathList string, self os.FileInfo) (string, error) {
	for _, dir := range filepath.SplitList(pathList) {
		if !filepath.IsAbs(dir) {
			continue
		}
		path, err := exec.LookPath(filepath.Join(dir, "go"))
		if err != nil {
			continue
		}
		if info, err := os.Stat(path); err == nil && os.SameFile(info, self) {
			continue
		}
		return path, nil
	}
	return "", &exec.Error{Name: "go", Err: exec.ErrNotFound}
}

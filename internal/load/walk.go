package load

import (
	"io/fs"
	"os"
	"path/filepath"
)

// WalkDir is filepath.WalkDir, but if root is a link to a directory, it walks that one,
// as go does with the directory of a module. The names that f gets begin with root.
func WalkDir(root string, f fs.WalkDirFunc) error {
	dir := root
	if dir != "" && !os.IsPathSeparator(dir[len(dir)-1]) {
		dir += string(filepath.Separator)
	}
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if path == dir {
			path = root
		}
		return f(path, d, err)
	})
}

package driver

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// This file writes the copy of goty export -o.

const (
	// manifestName is the file that says which ones goty export wrote in a directory.
	manifestName = ".goty-export"

	// tmpName is a file that is not complete yet.
	tmpName = manifestName + ".tmp"

	manifestHeader = "# The files that goty export -o wrote here. It changes them, and removes the ones\n" +
		"# that are not necessary anymore. It does not touch any other.\n"
)

// read returns the contents of the file called name in the copy, and its permissions.
func (t *tree) read(name string) ([]byte, fs.FileMode, error) {
	f := t.files[name]
	if f.from == "" {
		return f.text, 0o644, nil
	}
	info, err := os.Stat(f.from)
	if err != nil {
		return nil, 0, err
	}
	text, err := os.ReadFile(f.from)
	return text, info.Mode().Perm() | 0o200, err // goty has to change it the next time
}

// A treeUpdate is what it takes to bring a copy up to date. The names have slashes.
type treeUpdate struct {
	remove []string          // files of goty that are not necessary anymore
	empty  []string          // directories without files, with the name of a file to write
	write  []string          // the files that are not up to date
	states map[string]string // what is wrong with those of remove and write
	ours   []string          // all the files that are of goty after it
}

// write brings the copy up to date, or with check only finds what is not. It returns
// a line for each change.
func (t *tree) write(check bool) (changes []string, err error) {
	root, err := os.OpenRoot(t.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if root != nil {
		defer root.Close()
	}
	u, err := t.compare(root)
	if err != nil {
		return nil, err
	}
	if check {
		for _, names := range [][]string{u.write, u.remove} {
			for _, name := range slices.Sorted(slices.Values(names)) {
				changes = append(changes, t.display(name)+" "+u.states[name])
			}
		}
		return changes, nil
	}

	if root == nil {
		if err := os.MkdirAll(t.dir, 0o755); err != nil {
			return nil, err
		}
		if root, err = os.OpenRoot(t.dir); err != nil {
			return nil, err
		}
		defer root.Close()
	}
	removed, written, err := t.apply(root, u)
	for _, name := range slices.Sorted(slices.Values(removed)) {
		changes = append(changes, t.display(name)+" (removed)")
	}
	for _, name := range slices.Sorted(slices.Values(written)) {
		changes = append(changes, t.display(name))
	}
	return changes, err
}

// apply makes the changes of u in root. It returns the names of the files that it removes
// and writes.
func (t *tree) apply(root *os.Root, u *treeUpdate) (removed, written []string, err error) {
	// If it stops in the middle, the next time it knows what it wrote.
	if err := writeManifest(root, append(slices.Clone(u.remove), u.ours...)); err != nil {
		return nil, nil, err
	}
	for _, name := range u.remove {
		file := filepath.FromSlash(name)
		if err := root.Remove(file); err != nil {
			return removed, nil, err
		}
		removed = append(removed, name)
		for dir := filepath.Dir(file); dir != "." && root.Remove(dir) == nil; dir = filepath.Dir(dir) {
			// Only the directories that are empty now.
		}
	}
	for _, name := range u.empty {
		root.Remove(filepath.FromSlash(name)) // if it fails, it will not write the file
	}
	for _, name := range u.write {
		text, mode, err := t.read(name)
		if err != nil {
			return removed, written, err
		}
		if err := root.MkdirAll(filepath.FromSlash(path.Dir(name)), 0o755); err != nil {
			return removed, written, err
		}
		if err := writeRoot(root, name, text, mode); err != nil {
			return removed, written, err
		}
		written = append(written, name)
	}
	return removed, written, writeManifest(root, u.ours)
}

// display returns the name of a file of the copy for the user.
func (t *tree) display(name string) string {
	return shortPath(t.e.workDir, filepath.Join(t.dir, filepath.FromSlash(name)))
}

// compare compares the copy with what is in root, which is nil if there is nothing. It is
// an error if there is something that goty export did not write in the place of a file.
func (t *tree) compare(root *os.Root) (*treeUpdate, error) {
	u := &treeUpdate{states: make(map[string]string)}
	names := slices.Sorted(maps.Keys(t.files))
	if root == nil {
		u.write, u.ours = slices.Clone(names), names
		for _, name := range names {
			u.states[name] = "is missing"
		}
		u.sort()
		return u, nil
	}
	ours, empty, err := readManifest(root)
	if err != nil {
		return nil, err
	} else if ours == nil && !empty {
		return nil, fmt.Errorf("%s has files, and goty export did not write them: use another directory, or remove them", shortPath(t.e.workDir, t.dir))
	}
	removed := make(map[string]fs.FileInfo) // by the name in lower case
	for _, name := range slices.Sorted(maps.Keys(ours)) {
		if _, ok := t.files[name]; ok {
			continue
		}
		if info, at, err := lookUp(root, name); err != nil {
			return nil, err
		} else if at == name && !info.IsDir() {
			u.remove = append(u.remove, name)
			u.states[name] = "is not necessary anymore"
			removed[strings.ToLower(name)] = info
		}
	}

	// Some file systems have the same permissions for all files.
	manifest, err := root.Lstat(manifestName)
	modes := err == nil && manifest.Mode()&0o100 == 0
	for _, name := range names {
		text, mode, err := t.read(name)
		if err != nil {
			return nil, err
		}
		info, at, err := lookUp(root, name)
		if err != nil {
			return nil, err
		}
		if old := removed[strings.ToLower(name)]; info != nil && at == name && old != nil && os.SameFile(info, old) {
			info = nil // the file system does not tell the old name from this one
		}
		state := "is not up to date"
		other := "" // what is not of goty
		switch {
		case info == nil:
			state = "is missing"
		case info.IsDir():
			var dirs []string
			if dirs, other, err = t.directories(root, name, ours); err != nil {
				return nil, err
			}
			u.empty = append(u.empty, dirs...)
			state = "is missing"
		case at != name: // a file or a link where a directory has to be
			state = "is missing"
			if !ours[at] {
				other = at
			}
		case info.Mode().IsRegular():
			old, err := root.ReadFile(filepath.FromSlash(name))
			if err != nil {
				return nil, err
			}
			if t.files[name].from == "" { // git can write it with others on Windows
				old, text = withoutCR(old), withoutCR(text)
			}
			if bytes.Equal(old, text) {
				if !ours[name] {
					continue // it is right, but not of goty
				}
				if !modes || info.Mode()&0o100 == mode&0o100 {
					state = ""
				}
			}
			fallthrough
		default:
			if !ours[name] {
				other = name
			}
		}
		if other != "" {
			return nil, fmt.Errorf("%s is there, and goty export did not write it", t.display(other))
		}
		u.ours = append(u.ours, name)
		if state != "" {
			u.write = append(u.write, name)
			u.states[name] = state
		}
	}
	u.sort()
	return u, nil
}

// sort puts each go.mod before the files of its module to write, and after those to remove:
// if it stops in the middle, the packages of the copy are still not of the module that has
// the directory.
func (u *treeUpdate) sort() {
	order := func(a, b string) int {
		isMod := func(name string) int {
			if path.Base(name) == "go.mod" {
				return 0
			}
			return 1
		}
		return cmp.Or(cmp.Compare(isMod(a), isMod(b)), strings.Compare(a, b))
	}
	slices.SortFunc(u.write, order)
	slices.SortFunc(u.remove, func(a, b string) int { return order(b, a) })
}

// withoutCR returns text with the line breaks of Unix.
func withoutCR(text []byte) []byte { return bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")) }

// lookUp returns what there is in root with a name, and the name. If one of the directories
// that it is in is not a directory, or is a link to one, it returns that. If there is
// nothing, info is nil.
func lookUp(root *os.Root, name string) (info fs.FileInfo, at string, err error) {
	for i := range len(name) + 1 {
		if i < len(name) && name[i] != '/' {
			continue
		}
		at = name[:i]
		info, err = root.Lstat(filepath.FromSlash(at))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, "", nil
		}
		if err != nil || !info.IsDir() {
			return info, at, err
		}
	}
	return info, at, nil
}

// directories returns the directory called name in root and those in it, from the inside
// out, if they only have files of goty, ours. Otherwise, other is one that is not.
func (t *tree) directories(root *os.Root, name string, ours map[string]bool) (dirs []string, other string, err error) {
	err = fs.WalkDir(root.FS(), name, func(file string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			dirs = append(dirs, file)
		case !ours[file]:
			other = cmp.Or(other, file)
		}
		return nil
	})
	slices.Reverse(dirs)
	return dirs, other, err
}

// writeRoot writes a file in root. It does not change what has other names: if there is a
// link in its place, it is the link that goes away.
func writeRoot(root *os.Root, name string, text []byte, mode fs.FileMode) error {
	root.Remove(tmpName) // one that did not end
	f, err := root.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(text)
	err = cmp.Or(err, f.Close())
	if err == nil {
		file := filepath.FromSlash(name)
		if err = root.Rename(tmpName, file); err != nil {
			root.Remove(file) // Windows does not replace the files that cannot be written
			err = root.Rename(tmpName, file)
		}
	}
	if err != nil {
		root.Remove(tmpName)
	}
	return err
}

// readManifest returns the names of the files that goty export wrote in root, or nil
// if it wrote none, and whether there is nothing in root but what begins with a ".".
func readManifest(root *os.Root) (names map[string]bool, empty bool, err error) {
	text, err := root.ReadFile(manifestName)
	if errors.Is(err, fs.ErrNotExist) {
		entries, err := fs.ReadDir(root.FS(), ".")
		return nil, !slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !strings.HasPrefix(e.Name(), ".") }), err
	} else if err != nil {
		return nil, false, err
	}
	names = make(map[string]bool)
	for line := range strings.Lines(string(text)) {
		line = strings.TrimRight(line, "\r\n")
		if strings.HasPrefix(line, "#") {
			continue
		}
		if name, err := strconv.Unquote(line); err == nil {
			line = name
		}
		if line != "." && path.Clean(line) == line && filepath.IsLocal(filepath.FromSlash(line)) {
			names[line] = true
		}
	}
	return names, false, nil
}

// writeManifest writes the names of the files that goty export wrote in root.
func writeManifest(root *os.Root, names []string) error {
	var b strings.Builder
	b.WriteString(manifestHeader)
	for _, name := range slices.Sorted(slices.Values(names)) {
		if strings.ContainsAny(name[:1], "#\"`'") || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) || r == unicode.ReplacementChar }) {
			name = strconv.Quote(name)
		}
		b.WriteString(name + "\n")
	}
	if old, err := root.ReadFile(manifestName); err == nil && string(old) == b.String() {
		return nil
	}
	return writeRoot(root, manifestName, []byte(b.String()), 0o644)
}

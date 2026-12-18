package driver

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A fileKind is what goty remembers of a .goty file from one command to the
// next, so that it does not parse again every file of a project each time.
type fileKind byte

const (
	unknownKind fileKind = iota
	plainKind            // it has no syntax of goty: its translation is a copy
	typedKind            // its translation needs types
)

// A remembered file is one whose kind is known.
type remembered struct {
	kind  fileKind
	names string // its transpile.Names
}

// kindCache has the kinds of the files in the last command on some modules. It
// is in one small file, because reading one for each source would take as long
// as parsing it.
type kindCache struct {
	path string // of the file; "" if there is none
	id   string // what it begins with

	old map[contentHash]remembered
	mu  sync.Mutex
	new map[contentHash]remembered
}

// contentHash is the beginning of the SHA-256 of a source.
type contentHash [16]byte

// cacheDir returns the directory for what goty keeps between commands, or "".
func cacheDir() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "goty", "translations")
}

// programID returns what changes when the programs in paths do, or "".
func programID(paths ...string) string {
	var id strings.Builder
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return ""
		}
		id.WriteString(strconv.Quote(path) + " " + strconv.FormatInt(info.Size(), 10) + " " + info.ModTime().String() + "\n")
	}
	return id.String()
}

// openKinds returns the kinds for the files of the modules in dirs.
func openKinds(dirs []string) *kindCache {
	c := &kindCache{new: make(map[contentHash]remembered)}
	dir := cacheDir()
	goty, err := os.Executable()
	if err != nil || dir == "" {
		return c
	}
	if c.id = programID(goty); c.id == "" {
		return c
	}
	h := sha256.New()
	for _, d := range dirs {
		io.WriteString(h, d+"\x00")
	}
	c.path = filepath.Join(dir, "kinds-"+hex.EncodeToString(h.Sum(nil)))
	data, err := os.ReadFile(c.path)
	if err != nil {
		return c
	}
	list, ok := bytes.CutPrefix(data, []byte(c.id))
	if !ok {
		return c
	}
	old := make(map[contentHash]remembered)
	for len(list) > 0 {
		const size = len(contentHash{}) + 1
		if len(list) < size {
			return c
		}
		length, n := binary.Uvarint(list[size:])
		if n <= 0 || uint64(len(list)-size-n) < length {
			return c
		}
		names := list[size+n:][:length]
		old[contentHash(list)] = remembered{fileKind(list[size-1]), string(names)}
		list = list[size+n+len(names):]
	}
	c.old = old
	return c
}

func hashContent(text []byte) contentHash {
	sum := sha256.Sum256(text)
	return contentHash(sum[:])
}

func (c *kindCache) get(h contentHash) remembered { return c.old[h] }

// put says what a file in this command is.
func (c *kindCache) put(h contentHash, r remembered) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.new[h] = r
}

// save writes the kinds of the files in this command for the next one. Errors
// do not matter: the cache only saves time.
func (c *kindCache) save() {
	if c.path == "" {
		return
	}
	if maps.Equal(c.old, c.new) {
		touch(c.path)
		return
	}
	data := []byte(c.id)
	for h, r := range c.new {
		data = append(append(data, h[:]...), byte(r.kind))
		data = append(binary.AppendUvarint(data, uint64(len(r.names))), r.names...)
	}
	writeCache(c.path, data)
}

// writeCache writes a file of the cache, so that nobody sees half of it.
func writeCache(path string, data []byte) {
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0o777) != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, "tmp-")
	if err != nil {
		return
	}
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	trimCache(dir)
}

// cacheAge is how long a file stays in the cache without being used, as in go's
// build cache.
const cacheAge = 5 * 24 * time.Hour

// touch says that a file of the cache is in use.
func touch(path string) {
	now := time.Now()
	if info, err := os.Stat(path); err == nil && now.Sub(info.ModTime()) > time.Hour {
		os.Chtimes(path, now, now)
	}
}

// trimCache removes from dir the files that nobody uses, once a day.
func trimCache(dir string) {
	stamp := filepath.Join(dir, "trim")
	now := time.Now()
	if info, err := os.Stat(stamp); err == nil && now.Sub(info.ModTime()) < 24*time.Hour {
		return
	}
	if os.WriteFile(stamp, nil, 0o666) != nil || os.Chtimes(stamp, now, now) != nil {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > cacheAge {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

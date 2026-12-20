package driver

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/MARCROCK22/goty/internal/load"
	"github.com/MARCROCK22/goty/internal/transpile"
)

// enumNames are the names that say whether the translation of a file depends on
// the enums of others, or on their default values and required fields, when nothing else
// in it does.
type enumNames struct {
	enums   map[string]bool // see transpile.Enums
	missing map[string]bool // packages that nobody knows if they have some
}

// usedIn reports whether the file with the names n may use an enum of others.
func (e *enumNames) usedIn(n *transpile.Names) bool { return load.UsesEnums(n, e.enums, e.missing) }

// findEnums returns the names of the enums that files can use. files has the
// names in the .gty files of the modules, and args are files named on the command
// line.
func (set *sources) findEnums(finder *load.EnumFinder, files map[string]*transpile.Names, args []string) *enumNames {
	names, missing := set.findNames(finder, files)
	if !slices.ContainsFunc(names, (*transpile.Names).Matter) {
		return &enumNames{missing: missing}
	}
	return &enumNames{transpile.Enums(append(names, set.goAliases(args)...)), missing}
}

// findNames returns the names in files and in the packages of other modules that
// they can use the enums of.
func (set *sources) findNames(finder *load.EnumFinder, files map[string]*transpile.Names) (names []*transpile.Names, missing map[string]bool) {
	if finder != nil {
		if names, missing = finder.Find(files); len(missing) > 0 {
			cache := set.openPackages(finder)
			tried := make(map[string]bool)
			for {
				names, missing = finder.Find(files)
				var paths []string
				for path := range missing {
					if !tried[path] {
						tried[path] = true
						paths = append(paths, path)
					}
				}
				if len(paths) == 0 {
					break
				}
				finder.Resolve(paths)
			}
			cache.save()
		}
	}
	for _, n := range files {
		names = append(names, n)
	}
	return names, missing
}

// finder returns what finds the enums of other modules for a go command that
// runs in workDir with flags. overlay is the user's -overlay file, or "".
func (set *sources) finder(goBin, workDir string, flags []string, overlay string, env []string) *load.EnumFinder {
	return &load.EnumFinder{
		Config:   load.Config{Go: goBin, Dir: workDir, Env: env, Flags: flags, Overlay: overlay, ReadFile: set.read},
		Modules:  set.modules,
		Packages: make(map[string]*load.EnumPackage),
		Files:    set.filesIn,
	}
}

// read returns the contents of a file, as the go command sees it.
func (set *sources) read(path string) ([]byte, error) { return os.ReadFile(set.user.source(path)) }

// filesIn returns the names of the files in dir, as the go command sees it.
func (set *sources) filesIn(dir string) []string {
	var names []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if _, ok := set.user[filepath.Join(dir, e.Name())]; !ok && !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	for path, backing := range set.user {
		if backing != "" && filepath.Dir(path) == dir {
			names = append(names, filepath.Base(path))
		}
	}
	return names
}

// A packageCache keeps on disk where the packages of other modules are.
type packageCache struct {
	path   string // "" if there is no cache
	finder *load.EnumFinder
	data   []byte // what is there
}

// openPackages gives finder the packages in the cache.
func (set *sources) openPackages(finder *load.EnumFinder) *packageCache {
	c := &packageCache{finder: finder}
	h := set.settings(finder.Go, finder.Dir, finder.Flags, finder.Env)
	if h == nil {
		return c
	}
	c.path = filepath.Join(cacheDir(), "packages-"+hex.EncodeToString(h.Sum(nil)))
	if data, err := os.ReadFile(c.path); err == nil {
		if json.Unmarshal(data, &finder.Packages) == nil {
			c.data = data
			touch(c.path)
		}
	}
	return c
}

// save writes the packages if they are others. Errors do not matter: the cache
// only saves time.
func (c *packageCache) save() {
	if c.path == "" || len(c.finder.Packages) == 0 {
		return
	}
	if data, err := json.Marshal(c.finder.Packages); err == nil && !bytes.Equal(data, c.data) {
		writeCache(c.path, data)
	}
}

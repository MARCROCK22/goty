package driver

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// ownCache gives the test an empty cache.
func ownCache(t *testing.T) {
	for _, env := range []string{"XDG_CACHE_HOME", "LocalAppData", "HOME"} { // see os.UserCacheDir
		t.Setenv(env, t.TempDir())
	}
}

func TestKindCache(t *testing.T) {
	ownCache(t)
	a, b, c := hashContent([]byte("a")), hashContent([]byte("b")), hashContent([]byte("c"))
	dirs := []string{"/x", "/y"}
	want := func(dirs []string, kinds ...fileKind) {
		t.Helper()
		cache := openKinds(dirs)
		if got := []fileKind{cache.get(a), cache.get(b), cache.get(c)}; !reflect.DeepEqual(got, kinds) {
			t.Errorf("the kinds are %v, want %v", got, kinds)
		}
	}
	want(dirs, unknownKind, unknownKind, unknownKind)

	cache := openKinds(dirs)
	cache.put(a, plainKind)
	cache.put(b, typedKind)
	cache.save()
	want(dirs, plainKind, typedKind, unknownKind)
	want([]string{"/x"}, unknownKind, unknownKind, unknownKind)

	// It keeps what the last command had.
	cache = openKinds(dirs)
	cache.put(b, typedKind)
	cache.put(c, plainKind)
	cache.save()
	want(dirs, unknownKind, typedKind, plainKind)

	data, err := os.ReadFile(cache.path)
	if err != nil {
		t.Fatal(err)
	}
	for name, broken := range map[string][]byte{
		"of another goty": append([]byte("x"), data...),
		"cut":             data[:len(data)-1],
		"empty":           nil,
	} {
		if err := os.WriteFile(cache.path, broken, 0o644); err != nil {
			t.Fatal(err)
		}
		if openKinds(dirs).get(b) != unknownKind {
			t.Errorf("a file that is %s has kinds", name)
		}
	}
}

// TestRemember checks that the translations are the same when goty remembers
// something of the files and when it does not.
func TestRemember(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	translate := func() map[string]string {
		t.Helper()
		ov, err := prepareOverlay(goBin, dir, parse("build", []string{"./..."}), os.Environ(), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		defer ov.remove()
		files := make(map[string]string)
		for _, f := range ov.files {
			data, err := os.ReadFile(f.path)
			if err != nil || !bytes.Equal(data, f.result.Go) {
				t.Errorf("%s: the file has %q, %v; want %q", f.goty, data, err, f.result.Go)
			}
			files[filepath.Base(f.goty)] = string(data)
		}
		return files
	}
	check := func(when string) {
		t.Helper()
		var want map[string]string
		t.Run("fresh", func(t *testing.T) {
			ownCache(t)
			want = translate()
		})
		for range 2 {
			if got := translate(); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: got\n%q\nwant\n%q", when, got, want)
			}
		}
	}

	ownCache(t)
	writeTree(t, dir, map[string]string{
		"go.mod":       "module m\n\ngo 1.27\n",
		"plain.goty":   "package m\n\n//line x.go:1\nvar ok bool\n\nfunc n() int { return 1 }\n",
		"alone.goty":   "package m\n\nfunc f() int { return if ok { 1 } else { 2 } }\n",
		"typed.goty":   "package m\n\nfunc g() int { x := if ok { n() } else { 2 }; return x }\n",
		"b/bad.goty":   "package b\n\nfunc g() int { return if ok { 1 } }\n",
		"b/plain.goty": "package b\n\nfunc g() int { return 1 +}\n", // go reports it
		"c/types.goty": "package c\n\nfunc g() int { x := if true { 1 } else { nope }; return x }\n",
	})
	check("at first")
	writeTree(t, dir, map[string]string{"plain.goty": "package m\n\nvar ok = if n() > 1 { true } else { false }\n\nfunc n() int64 { return 1 }\n"})
	check("after a change in plain.goty")
	writeTree(t, dir, map[string]string{"typed.goty": "package m\n\nfunc g() int { return 2 }\n"})
	check("after a change in typed.goty")
	// The packages have to be type-checked again, with files that goty
	// remembers.
	writeTree(t, dir, map[string]string{"go.mod": "module m\n\ngo 1.26\n"})
	check("after a change in go.mod")
}

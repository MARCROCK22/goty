package e2e

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDatabases runs the queries of testdata/databases in SQLite and in Postgres. It needs the
// URL of a database of the second one in GOTY_POSTGRES, and the modules of its go.mod:
//
//	docker run --rm -d -e POSTGRES_PASSWORD=goty -p 5432:5432 postgres
//	GOTY_POSTGRES=postgres://postgres:goty@localhost:5432/postgres go test ./e2e -run TestDatabases
func TestDatabases(t *testing.T) {
	if os.Getenv("GOTY_POSTGRES") == "" {
		t.Skip("there is no GOTY_POSTGRES")
	}
	dir, err := filepath.Abs(filepath.Join("testdata", "databases"))
	if err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "copy")
	for _, test := range []struct {
		dir     string
		command []string
	}{
		{dir, []string{gotyBin, "test", "-count=1", "./..."}},
		{dir, []string{gotyBin, "export", "-o", copied}},
		{copied, []string{"go", "test", "-count=1", "./..."}},
	} {
		if out, code := run(t, test.dir, nil, test.command[0], test.command[1:]...); code != 0 {
			t.Fatalf("%v: exit code %d\n%s", test.command, code, out)
		}
	}
}

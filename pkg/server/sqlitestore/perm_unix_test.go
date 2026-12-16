//go:build unix

package sqlitestore

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestOpenRestrictsPermissions(t *testing.T) {
	old := syscall.Umask(0o022)
	defer syscall.Umask(old)
	mode := func(p string) os.FileMode {
		t.Helper()
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Mode().Perm()
	}

	// A new database in an existing, world-readable directory.
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPerson(tctx, "alex", "Alex", "#4fb3ff", time.Now()); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "branchwall.db")
	if m := mode(dir); m != 0o700 {
		t.Errorf("data dir %v, want 0700", m)
	}
	for _, p := range []string{db, db + "-wal", db + "-shm"} {
		if m := mode(p); m != 0o600 {
			t.Errorf("%s: %v, want 0600", filepath.Base(p), m)
		}
	}
	st.Close()

	// Files left readable by an older version are tightened at the next Open.
	os.Chmod(dir, 0o755)
	os.Chmod(db, 0o644)
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if m := mode(dir); m != 0o700 {
		t.Errorf("reopened data dir %v, want 0700", m)
	}
	if m := mode(db); m != 0o600 {
		t.Errorf("reopened database %v, want 0600", m)
	}
}

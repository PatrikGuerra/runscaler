package management

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func checkClose(t testing.TB, resource io.Closer) {
	t.Helper()
	if err := resource.Close(); err != nil {
		t.Errorf("close %T: %v", resource, err)
	}
}

func TestStoreReopen(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "private ?#.db")
	s, err := OpenStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	id := s.managerID
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("database permissions: %v %v", info, err)
	}
	s, err = OpenStore(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, s)
	if id == "" || id != s.managerID {
		t.Fatal("manager identity changed")
	}
	if _, err := s.db.Exec("INSERT INTO tokens VALUES ('test','unknown',zeroblob(32),1,NULL)"); err == nil {
		t.Fatal("missing foreign key check")
	}
	if _, err := s.db.Exec("PRAGMA user_version=5"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if newer, err := OpenStore(t.Context(), path); err == nil {
		checkClose(t, newer)
		t.Fatal("accepted a newer schema")
	}
}

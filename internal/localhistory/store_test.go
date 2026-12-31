package localhistory

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func record(t *testing.T, s *Store, p, source, data string) {
	t.Helper()
	if err := s.Record(p, source, "UTF-8", "LF", []byte(data)); err != nil {
		t.Fatal(err)
	}
}
func list(t *testing.T, s *Store, p string, count int) []Revision {
	t.Helper()
	rows, _, err := s.List(p)
	if err != nil || len(rows) != count {
		t.Fatalf("list %s got %d, expected %d: %v", p, len(rows), count, err)
	}
	return rows
}
func TestRetention(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	s.limit = 6
	record(t, s, "one", "before", "abc")
	record(t, s, "two", "before", "abc")
	record(t, s, "one", "save", "def")
	record(t, s, "one", "save", "def")
	list(t, s, "one", 2)
	record(t, s, "one", "save", "ghi")
	s = New(dir)
	list(t, s, "two", 0)
	list(t, s, "one", 2)
	record(t, s, "two", "before", "ghi")
	if err := s.Purge("one"); err != nil {
		t.Fatal(err)
	}
	r := list(t, s, "two", 1)[0]
	if d, err := s.Read(r); err != nil || string(d) != "ghi" {
		t.Fatal(err)
	}
	if err := s.Purge(""); err != nil {
		t.Fatal(err)
	}
	if _, size, err := s.List(""); err != nil || size != 0 {
		t.Fatal(size, err)
	}
}
func TestLifecycle(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	s.now = func() time.Time { return now }
	record(t, s, "a", "before", "")
	record(t, s, "a", "autosave", "first")
	record(t, s, "a", "autosave", "second")
	record(t, s, "a", "autosave", "second")
	record(t, s, "a", "checkpoint", "second")
	list(t, s, "a", 3)
	if err := s.Rename("a", "b"); err != nil {
		t.Fatal(err)
	}
	record(t, s, "b", "deleted", "second")
	list(t, s, "", 1)
	list(t, s, "b", 4)
	now = now.Add(-time.Hour)
	record(t, s, "b", "save", "new")
	// The recreated name starts a new lifetime; the deleted one stays listed.
	gone := list(t, s, "", 1)[0]
	if rows, _, err := s.Lifetime("b", gone.ID); err != nil || len(rows) != 4 {
		t.Fatal(rows, err)
	}
	r := list(t, s, "b", 1)[0]
	if data, err := s.Read(r); err != nil || string(data) != "new" {
		t.Fatal(err)
	}
	now = now.Add(MaxAge + 2*time.Hour)
	list(t, s, "b", 0)
}
func TestRollbackAndCorruption(t *testing.T) {
	s := New(t.TempDir())
	record(t, s, "a", "save", "a")
	r := list(t, s, "a", 1)[0]
	stop := errors.New("interrupt")
	if err := s.transaction(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM revisions"); err != nil {
			return err
		}
		if err := prune(tx, s.limit); err != nil {
			return err
		}
		return stop
	}); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if _, err := s.Read(r); err != nil {
		t.Fatal(err)
	}
	if err := s.transaction(func(tx *sql.Tx) error { _, err := tx.Exec("UPDATE content SET data=x'00'"); return err }); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(r); err == nil {
		t.Fatal("accepted corrupt revision")
	}
}
func TestReaders(t *testing.T) {
	s := New(t.TempDir())
	for i := 0; i < MaxVersions+2; i++ {
		record(t, s, "a", "save", fmt.Sprint(i))
	}
	r := list(t, s, "a", MaxVersions)[0]
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := s.Read(r); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}
func TestRetentionOfRepeats(t *testing.T) {
	s := New(t.TempDir())
	now := time.Now()
	s.now = func() time.Time { return now }
	record(t, s, "a", "autosave", "one")
	record(t, s, "a", "save", "one")
	record(t, s, "a", "autosave", "two")
	list(t, s, "a", 2)
	now = now.Add(29 * 24 * time.Hour)
	record(t, s, "a", "before", "two")
	now = now.Add(2 * 24 * time.Hour)
	list(t, s, "a", 1)
}
func TestBatch(t *testing.T) {
	s := New(t.TempDir())
	if err := s.Batch(func(b *Store) error {
		record(t, b, "a", "save", "one")
		record(t, b, "b", "save", "two")
		return b.Rename("a", "c")
	}); err != nil {
		t.Fatal(err)
	}
	list(t, s, "c", 1)
	list(t, s, "b", 1)
}
func TestDamagedStore(t *testing.T) {
	s := New(t.TempDir())
	record(t, s, "a", "save", "content")
	r := list(t, s, "a", 1)[0]
	if err := s.transaction(func(tx *sql.Tx) error {
		_, err := tx.Exec("PRAGMA defer_foreign_keys=ON; DELETE FROM content; DELETE FROM revisions WHERE 0")
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO content(hash,data) VALUES(?,x'00')", r.Digest)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(r); err == nil {
		t.Fatal("accepted replaced content")
	}
	stop := errors.New("interrupt")
	if err := s.Batch(func(b *Store) error {
		record(t, b, "half", "save", "written then abandoned")
		return stop
	}); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	list(t, s, "half", 0)
	db, err := sql.Open("sqlite", filepath.Join(s.dir, "versions.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("DELETE FROM content")
	_ = db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(r); err == nil {
		t.Fatal("read missing content")
	}
	if err := os.WriteFile(filepath.Join(s.dir, "versions.sqlite"), []byte(strings.Repeat("garbage!", 200)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.List("a"); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatal(err)
	}
}

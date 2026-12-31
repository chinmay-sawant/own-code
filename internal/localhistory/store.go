// Package localhistory retains byte-exact saved revisions in a private
// workspace database. Sequence numbers, rather than wall time, order edits.
package localhistory

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	MaxVersions = 50
	MaxAge      = 30 * 24 * time.Hour
	MaxBytes    = 256 << 20
	MaxFile     = 4 << 20
)

type Store struct {
	dir   string
	limit int64
	now   func() time.Time
	tx    *sql.Tx // set on the copy a Batch hands out
}

// Batch runs many operations in one commit, so each file of a folder operation
// does not pay for its own disk sync. Use only the store passed to fn.
func (s *Store) Batch(fn func(*Store) error) error {
	return s.transaction(func(tx *sql.Tx) error {
		c := *s
		c.tx = tx
		if err := fn(&c); err != nil {
			return err
		}
		return prune(tx, s.limit)
	})
}

func New(dir string) *Store { return &Store{dir: dir, limit: MaxBytes, now: time.Now} }

// SetLimit lowers the content quota.
func (s *Store) SetLimit(bytes int64) { s.limit = bytes }

type Revision struct {
	ID                          int64
	Path, Source, Encoding, EOL string
	When                        time.Time
	Size                        int
	Digest                      []byte
}

const schema = `
CREATE TABLE IF NOT EXISTS content(hash BLOB PRIMARY KEY, data BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS revisions(
 id INTEGER PRIMARY KEY AUTOINCREMENT,path TEXT NOT NULL,source TEXT NOT NULL,
 stamp INTEGER NOT NULL,encoding TEXT NOT NULL,eol TEXT NOT NULL,hash BLOB NOT NULL REFERENCES content(hash));
CREATE INDEX IF NOT EXISTS by_file ON revisions(path,id);
CREATE INDEX IF NOT EXISTS by_hash ON revisions(hash);
CREATE INDEX IF NOT EXISTS by_age ON revisions(stamp);`

func (s *Store) transaction(fn func(*sql.Tx) error) error {
	if s.tx != nil {
		// A savepoint keeps one failed operation from leaving half its rows.
		if _, err := s.tx.Exec("SAVEPOINT op"); err != nil {
			return err
		}
		err := fn(s.tx)
		if err != nil {
			_, rollback := s.tx.Exec("ROLLBACK TO op")
			err = errors.Join(err, rollback)
		}
		_, release := s.tx.Exec("RELEASE op")
		return errors.Join(err, release)
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return err
	}
	name := filepath.Join(s.dir, "versions.sqlite")
	f, err := os.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", name)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("PRAGMA busy_timeout=750; PRAGMA foreign_keys=ON; PRAGMA secure_delete=ON;" + schema); err != nil {
		if msg := err.Error(); strings.Contains(msg, "not a database") || strings.Contains(msg, "malformed") {
			return fmt.Errorf("local history database is damaged; move %s aside to start a new one: %w", name, err)
		}
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Record(path, source, encoding, eol string, raw []byte) error {
	if len(raw) > MaxFile || path == "" {
		return errors.New("ineligible local history entry")
	}
	hash := sha256.Sum256(raw)
	now := s.now()
	return s.transaction(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM revisions WHERE stamp < ?", now.Add(-MaxAge).UnixNano()); err != nil {
			return err
		}
		var prev []byte
		var event string
		var stamp, id int64
		err := tx.QueryRow("SELECT id,hash,source,stamp FROM revisions WHERE path=? ORDER BY id DESC LIMIT 1", path).Scan(&id, &prev, &event, &stamp)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// An old match is recorded again so it gets a full retention period.
		recent := now.Sub(time.Unix(0, stamp)) < 24*time.Hour
		if recent && bytes.Equal(prev, hash[:]) && (source == "before" || source == "save" || source == "autosave" || source == "format") && event != "deleted" {
			// An explicit save must survive the next autosave.
			if source == "save" && event == "autosave" {
				if _, err = tx.Exec("UPDATE revisions SET source=? WHERE id=?", source, id); err != nil {
					return err
				}
			}
			return s.cleanup(tx)
		}
		if source == "autosave" && event == "autosave" && now.UnixNano() >= stamp && now.Sub(time.Unix(0, stamp)) < time.Minute {
			if _, err = tx.Exec("DELETE FROM revisions WHERE id=?", id); err != nil {
				return err
			}
		}
		if raw == nil {
			raw = []byte{}
		}
		if _, err = tx.Exec("INSERT OR IGNORE INTO content(hash,data) VALUES(?,?)", hash[:], raw); err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO revisions(path,source,stamp,encoding,eol,hash) VALUES(?,?,?,?,?,?)", path, source, now.UnixNano(), encoding, eol, hash[:]); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM revisions WHERE id IN (SELECT id FROM revisions WHERE path=? ORDER BY id DESC LIMIT -1 OFFSET ?)", path, MaxVersions); err != nil {
			return err
		}
		return s.cleanup(tx)
	})
}

// cleanup prunes now, or leaves it to the end of a Batch: the scan grows with
// the database, so running it per file is quadratic.
func (s *Store) cleanup(tx *sql.Tx) error {
	if s.tx != nil {
		return nil
	}
	return prune(tx, s.limit)
}

func prune(tx *sql.Tx, limit int64) error {
	if _, err := tx.Exec("DELETE FROM content WHERE NOT EXISTS (SELECT 1 FROM revisions WHERE revisions.hash=content.hash)"); err != nil {
		return err
	}
	total, err := usage(tx)
	if err != nil {
		return err
	}
	for total > limit {
		var id, size int64
		var hash []byte
		if err = tx.QueryRow("SELECT id,hash,length(data) FROM revisions JOIN content USING(hash) ORDER BY id LIMIT 1").Scan(&id, &hash, &size); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM revisions WHERE id=?", id); err != nil {
			return err
		}
		res, err := tx.Exec("DELETE FROM content WHERE hash=? AND NOT EXISTS (SELECT 1 FROM revisions WHERE hash=?)", hash, hash)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n > 0 {
			total -= size
		}
	}
	return nil
}

func usage(tx *sql.Tx) (int64, error) {
	var size int64
	err := tx.QueryRow("SELECT coalesce(sum(length(data)),0) FROM content").Scan(&size)
	return size, err
}

// List returns the current lifetime of path, newest first. A lifetime ends at a
// deletion, so a later file with the same name starts fresh. An empty path lists
// every deletion, each of which names an ended lifetime.
func (s *Store) List(path string) ([]Revision, int64, error) { return s.Lifetime(path, math.MaxInt64) }

// lifetime selects the rows of one path (?1) that belong to the lifetime
// holding its newest revision at or before ?2.
const lifetime = `path=?1 AND id<=?2 AND id > coalesce((SELECT max(id) FROM revisions WHERE path=?1 AND source='deleted'
 AND id < (SELECT max(id) FROM revisions WHERE path=?1 AND id<=?2)),0)`

// Lifetime is List for the lifetime of path that ended at revision end.
func (s *Store) Lifetime(path string, end int64) ([]Revision, int64, error) {
	var out []Revision
	var size int64
	err := s.transaction(func(tx *sql.Tx) error {
		res, err := tx.Exec("DELETE FROM revisions WHERE stamp < ?", s.now().Add(-MaxAge).UnixNano())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			if err = prune(tx, s.limit); err != nil {
				return err
			}
		}
		size, err = usage(tx)
		if err != nil {
			return err
		}
		query := "SELECT id,path,source,stamp,encoding,eol,hash,length(data) FROM revisions JOIN content USING(hash) WHERE "
		var args []any
		if path == "" {
			query += "source='deleted'"
		} else {
			query += lifetime
			args = []any{path, end}
		}
		rows, err := tx.Query(query+" ORDER BY id DESC", args...)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r Revision
			var stamp int64
			if err = rows.Scan(&r.ID, &r.Path, &r.Source, &stamp, &r.Encoding, &r.EOL, &r.Digest, &r.Size); err != nil {
				return err
			}
			r.When = time.Unix(0, stamp)
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, size, err
}

func (s *Store) Read(r Revision) ([]byte, error) {
	var data []byte
	err := s.transaction(func(tx *sql.Tx) error {
		return tx.QueryRow("SELECT data FROM revisions JOIN content USING(hash) WHERE id=? AND path=? AND hash=? AND length(data)<=? AND stamp>=?", r.ID, r.Path, r.Digest, MaxFile, s.now().Add(-MaxAge).UnixNano()).Scan(&data)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("revision %d has expired or been removed; reopen local history", r.ID)
	}
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	if !bytes.Equal(hash[:], r.Digest) {
		return nil, fmt.Errorf("damaged local revision %d", r.ID)
	}
	return data, nil
}

// End closes the lifetime of path if it is still open, for a file that
// vanished without own-code seeing it.
func (s *Store) End(path string) error {
	return s.transaction(func(tx *sql.Tx) error { return end(tx, path) })
}

func end(tx *sql.Tx, path string) error {
	_, err := tx.Exec(`INSERT INTO revisions(path,source,stamp,encoding,eol,hash)
 SELECT path,'deleted',stamp,encoding,eol,hash FROM revisions
 WHERE id=(SELECT max(id) FROM revisions WHERE path=?) AND source!='deleted'`, path)
	return err
}

// Rename moves the current lifetime of old to next. The rows get new sequence
// numbers so they sort after anything next held before.
func (s *Store) Rename(old, next string) error {
	return s.transaction(func(tx *sql.Tx) error {
		if err := end(tx, next); err != nil {
			return err
		}
		var last int64
		if err := tx.QueryRow("SELECT coalesce(max(id),0) FROM revisions").Scan(&last); err != nil {
			return err
		}
		if _, err := tx.Exec("INSERT INTO revisions(path,source,stamp,encoding,eol,hash) SELECT ?3,source,stamp,encoding,eol,hash FROM revisions WHERE "+lifetime+" ORDER BY id", old, last, next); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM revisions WHERE "+lifetime+" AND path!=?3", old, last, next)
		return err
	})
}

func (s *Store) Purge(path string) error {
	return s.transaction(func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM revisions WHERE path=? OR ?=''", path, path); err != nil {
			return err
		}
		return s.cleanup(tx)
	})
}

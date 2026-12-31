package undolog

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	suffix     = ".undo"
	tempPrefix = ".tmp-"
)

// Store keeps histories in one directory. Set the limits before first use.
type Store struct {
	MaxFileBytes  int64 // one path's entry, which also bounds what Load reads
	MaxTotalBytes int64 // all entries; the least recently saved go first

	dir string
	mu  sync.Mutex
}

// New returns a store in dir, which is created on the first Save.
func New(dir string) *Store {
	return &Store{dir: dir, MaxFileBytes: 8 << 20, MaxTotalBytes: 64 << 20}
}

func (s *Store) name(path string) string {
	sum := sha256.Sum256([]byte(path))
	return filepath.Join(s.dir, hex.EncodeToString(sum[:])+suffix)
}

// foreign reports an entry of another version, which automatic writes keep.
func foreign(name string) bool {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(name)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, headerSize)
	_, err = io.ReadFull(f, head)
	return err == nil && string(head[:len(magic)]) == magic && head[len(magic)] != version
}

func remove(name string) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Save replaces the entry for h.Path, trimming the oldest records to fit. The
// entry is deleted when no record remains.
func (s *Store) Save(h History) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(h)
}

func (s *Store) save(h History) error {
	data, err := encode(h, min(s.MaxFileBytes, s.MaxTotalBytes))
	if err != nil {
		return err
	}
	name := s.name(h.Path)
	if foreign(name) {
		return ErrVersion
	}
	if data == nil {
		return remove(name)
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(s.dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, tempPrefix+"*") // mode 0600
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // fails harmlessly after the rename
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), name); err != nil {
		return err
	}
	return s.evict(name)
}

// evict deletes the oldest entries, never keep, until the total fits. It also
// clears temporary files left by a crash.
func (s *Store) evict(keep string) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	var files []fs.FileInfo
	var total int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		switch {
		case strings.HasPrefix(e.Name(), tempPrefix):
			if time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(s.dir, e.Name()))
			}
		case strings.HasSuffix(e.Name(), suffix):
			files = append(files, info)
			total += info.Size()
		}
	}
	slices.SortFunc(files, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, info := range files {
		if total <= s.MaxTotalBytes {
			break
		}
		name := filepath.Join(s.dir, info.Name())
		if name == keep || foreign(name) {
			continue
		}
		if err := remove(name); err != nil {
			return err
		}
		total -= info.Size()
	}
	return nil
}

// Load returns the entry for path without writing anything. A missing entry is
// not an error. Call Verify before using the result.
func (s *Store) Load(path string) (History, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(path)
}

func (s *Store) load(path string) (History, bool, error) {
	name := s.name(path)
	info, err := os.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return History{}, false, nil
	}
	if err != nil {
		return History{}, false, err
	}
	if !info.Mode().IsRegular() {
		return History{}, false, errDamaged
	}
	f, err := os.Open(name)
	if err != nil {
		return History{}, false, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, s.MaxFileBytes+1))
	if err != nil {
		return History{}, false, err
	}
	if int64(len(data)) > s.MaxFileBytes {
		return History{}, false, errors.New("undo history exceeds the size limit")
	}
	h, err := decode(data)
	if err == nil && h.Path != path {
		err = errDamaged
	}
	if err != nil {
		return History{}, false, err
	}
	return h, true, nil
}

// Delete removes the entry for path, whatever its version.
func (s *Store) Delete(path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return remove(s.name(path))
}

// Rename moves the entry of the file old to next, replacing what next held.
// Folders are not expanded.
func (s *Store) Rename(old, next string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old == next {
		return nil
	}
	h, ok, err := s.load(old)
	if err != nil {
		return err
	}
	if !ok {
		return remove(s.name(next))
	}
	h.Path = next
	if err := s.save(h); err != nil {
		return err
	}
	return remove(s.name(old))
}

// Purge removes every entry and temporary file.
func (s *Store) Purge() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), suffix) || strings.HasPrefix(e.Name(), tempPrefix) {
			err = errors.Join(err, remove(filepath.Join(s.dir, e.Name())))
		}
	}
	return err
}

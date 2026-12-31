package app

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/filelock"
)

const (
	draftVersion   = 1
	maxDraftBytes  = 16 << 20
	maxDraftHeader = 256 << 10
)

// The digest covers metadata as well as text. Text is stored verbatim after
// the JSON header so invalid UTF-8 cannot be silently replaced by JSON.
type draftHeader struct {
	Version       int
	Root, Path    string
	Generation    uint64
	Captured      int64
	Known, Exists bool
	Original      [sha256.Size]byte
	Encoding, EOL string
	Selection     edit.CursorSet
}

type draftSnapshot struct {
	draftHeader
	text string
}

// Each window gets a different random filename for each dirty file. Hold the
// adjacent lock across atomic replacements, including while reviewing a draft.
type draftSlot struct {
	name    string
	lock    *filelock.Lock
	mu      sync.Mutex
	retired bool
}

func newDraftSlot(dir string) *draftSlot {
	return &draftSlot{name: filepath.Join(dir, rand.Text()+".draft")}
}

func (s *draftSlot) claim() error {
	l, err := filelock.Acquire(s.name + ".lock")
	if err == nil {
		s.lock = l
	}
	return err
}

func (s *draftSlot) release() {
	if s.lock != nil {
		_ = s.lock.Close()
		s.lock = nil
	}
}

func (s *draftSlot) retire() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retired = true
	if err := os.Remove(s.name); err != nil && !errors.Is(err, os.ErrNotExist) {
		s.release()
		return err
	}
	s.release()
	_ = os.Remove(s.name + ".lock")
	return nil
}

func readDraft(name, root string) (draftSnapshot, error) {
	var d draftSnapshot
	f, err := os.Open(name)
	if err != nil {
		return d, err
	}
	defer func() { _ = f.Close() }()
	const limit = sha256.Size + maxDraftHeader + 1 + maxDraftBytes
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return d, err
	}
	invalid := errors.New("invalid or unsupported recovery snapshot")
	if len(data) <= sha256.Size || len(data) > limit {
		return d, invalid
	}
	payload := data[sha256.Size:]
	digest := sha256.Sum256(payload)
	header, text, ok := bytes.Cut(payload, []byte{'\n'})
	if !ok || len(header) > maxDraftHeader || len(text) > maxDraftBytes || !bytes.Equal(digest[:], data[:sha256.Size]) {
		return d, invalid
	}
	if json.Unmarshal(header, &d.draftHeader) != nil || d.Version != draftVersion || d.Root != root || d.Generation == 0 || d.Path == "" {
		return d, invalid
	}
	d.text = string(text)
	return d, nil
}

// Replaced by tests to inject failures at the last two publication steps.
var (
	renameDraft  = os.Rename
	syncDraftDir = func(dir string) error {
		folder, err := os.Open(dir)
		if err != nil {
			return err
		}
		defer func() { _ = folder.Close() }()
		return folder.Sync()
	}
)

func (s *draftSlot) publish(d draftSnapshot) error {
	header, err := json.Marshal(d.draftHeader)
	if err != nil {
		return err
	}
	if len(header) > maxDraftHeader || len(d.text) > maxDraftBytes {
		return fmt.Errorf("recovery limit exceeded for %s", d.Path)
	}
	dir := filepath.Dir(s.name)
	if err = os.MkdirAll(dir, sessionDirMode); err != nil {
		return err
	}
	s.mu.Lock()
	if s.retired {
		s.mu.Unlock()
		return nil
	}
	if s.lock == nil {
		err = s.claim()
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(s.name)+".writing-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	payload := append(append(header, '\n'), d.text...)
	if err = syncDraft(f, payload); err != nil {
		return err
	}

	// A save or discard may have happened while the temporary file was syncing.
	s.mu.Lock()
	if !s.retired {
		err = renameDraft(f.Name(), s.name)
	}
	s.mu.Unlock()
	if err != nil || runtime.GOOS == "windows" {
		return err
	}
	return syncDraftDir(dir)
}

type draftWriter interface {
	io.WriteCloser
	Sync() error
}

func syncDraft(f draftWriter, payload []byte) error {
	var err error
	digest := sha256.Sum256(payload)
	if _, err = f.Write(digest[:]); err == nil {
		_, err = f.Write(payload)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}

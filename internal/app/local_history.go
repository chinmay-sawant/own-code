package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/localhistory"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/sensitive"
)

// A replace worker can outlive a project switch. Its store and error queue
// belong to that workspace and have no reference to the active editor.
type fileHistory struct {
	store    *localhistory.Store
	root     string
	failures chan error
}

func (a *App) enableFileHistory() {
	w := a.ws
	if w.Sample || a.sessionPath == "" || os.Getenv("OWN_CODE_DISABLE_LOCAL_HISTORY") == "1" || remote.IsSSHPath(w.Root) || remote.IsRemotePath(w.Root) {
		return
	}
	root, err := filepath.EvalSymlinks(w.Root)
	if err != nil {
		return
	}
	session, err := defaultSessionPath(root)
	if err != nil {
		return
	}
	w.history = &fileHistory{store: localhistory.New(session + ".history"), root: root, failures: make(chan error, 1)}
}

func (h *fileHistory) report(err error) {
	if err != nil {
		select {
		case h.failures <- err:
		default:
		}
	}
}

func (a *App) pollFileHistory() {
	if h := a.ws.history; h != nil {
		select {
		case err := <-h.failures:
			a.showToast("error", "Local history incomplete", err.Error())
			a.refresh()
		default:
		}
	}
}

func (w *workspace) historyEligible(path string) bool {
	return w != nil && w.history != nil && w.privacyEligible(path)
}

// privacyEligible reports whether path's content may be copied into private
// storage (local history, persistent undo).
func (w *workspace) privacyEligible(path string) bool {
	if !validCompareFileArg(path) || !filepath.IsLocal(path) || strings.Contains(path, "\\") || sensitive.Path(path) || skipExt(path) || isImagePath(path) || w.scanFilter.excludedByScan(path, false) {
		return false
	}
	if m := w.ByPath[path]; m != nil && m.Ignored {
		return false
	}
	for dir := dirName(path); dir != ""; dir = dirName(dir) {
		if skipDir(baseName(dir)) || w.scanFilter.excludedByScan(dir, true) {
			return false
		}
	}
	return !strings.HasSuffix(path, ".min.js") && !strings.HasSuffix(path, ".min.css")
}

// Reject links before reading. An absent target is eligible for a first save.
func (h *fileHistory) read(path string) ([]byte, error) {
	target := filepath.Join(h.root, filepath.FromSlash(path))
	real, err := filepath.EvalSymlinks(target)
	if err != nil {
		return nil, err
	}
	if target != real {
		return nil, errHistoryExcluded
	}
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > localhistory.MaxFile {
		return nil, errHistoryExcluded
	}
	return remote.ReadFileCapped(target, localhistory.MaxFile+1)
}

var errHistoryExcluded = errors.New("file excluded from local history")

func (h *fileHistory) record(path, source string, data []byte) error {
	if len(data) > localhistory.MaxFile || bytes.Contains(data[:min(len(data), 2048)], []byte("Code generated")) {
		return errHistoryExcluded
	}
	_, enc, eol, ok := decodeText(data)
	if !ok {
		return errHistoryExcluded
	}
	return h.store.Record(path, source, enc, eol, data)
}

type historyChange struct {
	h      *fileHistory
	path   string
	before []byte
}

func (w *workspace) beforeChange(path string) historyChange {
	if !w.historyEligible(path) {
		return historyChange{}
	}
	return w.capture(w.history, path)
}

func (w *workspace) capture(h *fileHistory, path string) historyChange {
	raw, err := h.read(path)
	if os.IsNotExist(err) {
		h.report(h.store.End(path))
		return historyChange{h: h, path: path}
	}
	if err == nil {
		err = h.record(path, "before", raw)
	}
	if err != nil {
		if !errors.Is(err, errHistoryExcluded) {
			h.report(err)
		}
		return historyChange{}
	}
	return historyChange{h, path, raw}
}

// maxTreeCapture bounds the UI stall of a folder operation.
const maxTreeCapture = 500

// batch runs fn against a copy of h that commits once.
func (h *fileHistory) batch(fn func(*fileHistory)) error {
	return h.store.Batch(func(s *localhistory.Store) error {
		c := *h
		c.store = s
		fn(&c)
		return nil
	})
}

// beforeTree captures rel, or every eligible file below it when it is a folder.
func (w *workspace) beforeTree(rel string) []historyChange {
	if w == nil || w.history == nil {
		return nil
	}
	h := w.history
	top := filepath.Join(h.root, filepath.FromSlash(rel))
	var paths []string
	err := filepath.WalkDir(top, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if full != top && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		path, err := filepath.Rel(h.root, full)
		if err != nil {
			return err
		}
		if path = filepath.ToSlash(path); w.historyEligible(path) {
			if len(paths) == maxTreeCapture {
				return fmt.Errorf("only %d files under %s were captured", maxTreeCapture, rel)
			}
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		h.report(err)
	}
	return w.beforeFiles(paths)
}

// beforeFiles captures files that are about to be rewritten, and commits before
// returning so the copies are on disk first. Missing files are kept so their new
// content is recorded.
func (w *workspace) beforeFiles(paths []string) []historyChange {
	if w == nil || w.history == nil || len(paths) == 0 {
		return nil
	}
	h := w.history
	if len(paths) > maxTreeCapture {
		h.report(fmt.Errorf("only %d files were captured", maxTreeCapture))
		paths = paths[:maxTreeCapture]
	}
	var out []historyChange
	err := h.batch(func(b *fileHistory) {
		for _, path := range paths {
			if !w.historyEligible(path) {
				continue
			}
			if c := w.capture(b, path); c.h != nil {
				c.h = h
				out = append(out, c)
			}
		}
	})
	if err != nil {
		h.report(err)
		return nil
	}
	return out
}

// finishEach runs fn over changes from one workspace in a single commit.
func finishEach(changes []historyChange, fn func(historyChange)) {
	if len(changes) == 0 {
		return
	}
	h := changes[0].h
	err := h.batch(func(b *fileHistory) {
		for _, c := range changes {
			c.h = b
			fn(c)
		}
	})
	h.report(err)
}

func finishAll(changes []historyChange, source string) {
	finishEach(changes, func(c historyChange) { c.finish(source, "") })
}

// finishChanged records only the files a partly failed command really touched.
func finishChanged(changes []historyChange, source string) {
	finishEach(changes, func(c historyChange) {
		now, err := c.h.read(c.path)
		if os.IsNotExist(err) && c.before == nil || err == nil && c.before != nil && bytes.Equal(now, c.before) {
			return
		}
		c.finish(source, "")
	})
}

// Only call after the filesystem operation succeeds.
func (c historyChange) finish(source, next string) {
	if c.h == nil {
		return
	}
	h, path := c.h, c.path
	raw := c.before
	var err error
	if next != "" {
		if err = h.store.Rename(path, next); err != nil {
			h.report(err)
			return
		}
		source = "renamed from " + path
		path = next
	}
	if source != "deleted" {
		raw, err = h.read(path)
		if os.IsNotExist(err) {
			// A restore from Git can remove the file.
			source, raw, err = "deleted", c.before, nil
			if raw == nil {
				return
			}
		}
	}
	if err == nil {
		err = h.record(path, source, raw)
	}
	if !errors.Is(err, errHistoryExcluded) {
		h.report(err)
	}
}

func (a *App) saveEditorRevision(path string, data []byte, source string) error {
	change := a.ws.beforeChange(path)
	if err := a.writeEditorFile(path, data); err != nil {
		return err
	}
	change.finish(source, "")
	return nil
}

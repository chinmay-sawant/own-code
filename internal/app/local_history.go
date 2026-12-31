package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/chinmay-sawant/own-code/internal/localhistory"
	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/sensitive"
)

// A replace worker can outlive a project switch. Its store and error queue
// belong to that workspace and have no reference to the active editor.
type fileHistory struct {
	store    *localhistory.Store
	root     string
	failures chan error

	// reg is set for a composite: each folder then uses its own store, and
	// every method takes workspace paths.
	reg  *multiroot.Registry
	mu   *sync.Mutex
	subs map[multiroot.RootID]*fileHistory
}

func (a *App) enableFileHistory() {
	w := a.ws
	if w.Sample || a.sessionPath == "" || os.Getenv("OWN_CODE_DISABLE_LOCAL_HISTORY") == "1" || remote.IsSSHPath(w.Root) || remote.IsRemotePath(w.Root) {
		return
	}
	failures := make(chan error, 1)
	if w.composite() {
		w.history = &fileHistory{failures: failures, reg: w.multi.reg, mu: &sync.Mutex{}, subs: map[multiroot.RootID]*fileHistory{}}
		return
	}
	real, session, ok := privateHome(w.Root)
	if !ok {
		return
	}
	w.history = &fileHistory{store: localhistory.New(session + ".history"), root: real, failures: failures}
}

// sub is one folder's history, or nil while the folder cannot be read.
func (h *fileHistory) sub(id multiroot.RootID) *fileHistory {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.subs[id]; s != nil {
		return s
	}
	root, found := h.reg.Root(id)
	if !found || root.Duplicate != "" {
		return nil
	}
	real, session, ok := privateHome(root.Dir)
	if !ok {
		return nil
	}
	s := &fileHistory{store: localhistory.New(session + ".history"), root: real, failures: h.failures}
	h.subs[id] = s
	return s
}

// at splits path into its folder's history and the path below that folder.
func (h *fileHistory) at(path string) (*fileHistory, string) {
	if h.reg == nil {
		return h, path
	}
	ref, ok := multiroot.ParseRef(path)
	if !ok {
		return nil, ""
	}
	return h.sub(ref.Root), ref.Path
}

// all lists the folder histories with their workspace path prefixes.
func (h *fileHistory) all() map[string]*fileHistory {
	if h.reg == nil {
		return map[string]*fileHistory{"": h}
	}
	out := map[string]*fileHistory{}
	for _, r := range h.reg.Roots() {
		if s := h.sub(r.ID); s != nil {
			out[string(r.ID)+"/"] = s
		}
	}
	return out
}

func (h *fileHistory) end(path string) error {
	s, rel := h.at(path)
	if s == nil {
		return nil
	}
	return s.store.End(rel)
}

// rename moves the current lifetime. Across two folders the old one is closed
// and the new content starts fresh in the other store.
func (h *fileHistory) rename(old, next string) error {
	from, a := h.at(old)
	to, b := h.at(next)
	if from == nil || to == nil {
		return nil
	}
	if from != to {
		return from.store.End(a)
	}
	return from.store.Rename(a, b)
}

// lifetime lists path's revisions; an empty path lists deletions everywhere.
func (h *fileHistory) lifetime(path string, end int64) ([]localhistory.Revision, int64, error) {
	stores, rel := h.all(), ""
	if path != "" {
		s, inner := h.at(path)
		if s == nil {
			return nil, 0, errors.New("this folder is not available")
		}
		stores, rel = map[string]*fileHistory{strings.TrimSuffix(path, inner): s}, inner
	}
	var out []localhistory.Revision
	var size int64
	for prefix, s := range stores {
		rows, used, err := s.store.Lifetime(rel, end)
		if err != nil {
			return nil, 0, err
		}
		for i := range rows {
			rows[i].Path = prefix + rows[i].Path
		}
		out, size = append(out, rows...), size+used
	}
	if len(stores) > 1 {
		slices.SortStableFunc(out, func(a, b localhistory.Revision) int { return b.When.Compare(a.When) })
	}
	return out, size, nil
}

func (h *fileHistory) readRevision(r localhistory.Revision) ([]byte, error) {
	s, rel := h.at(r.Path)
	if s == nil {
		return nil, errors.New("this folder is not available")
	}
	r.Path = rel
	return s.store.Read(r)
}

func (h *fileHistory) purge(path string) error {
	if path != "" {
		s, rel := h.at(path)
		if s == nil {
			return nil
		}
		return s.store.Purge(rel)
	}
	var err error
	for _, s := range h.all() {
		err = errors.Join(err, s.store.Purge(""))
	}
	return err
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
	rel := w.relInRoot(path)
	if rel == "" || !validCompareFileArg(path) || !filepath.IsLocal(path) || strings.Contains(path, "\\") || sensitive.Path(rel) || skipExt(rel) || isImagePath(rel) || w.scanFilter.excludedByScan(rel, false) {
		return false
	}
	if m := w.ByPath[path]; m != nil && m.Ignored {
		return false
	}
	for dir := dirName(rel); dir != ""; dir = dirName(dir) {
		if skipDir(baseName(dir)) || w.scanFilter.excludedByScan(dir, true) {
			return false
		}
	}
	return !strings.HasSuffix(path, ".min.js") && !strings.HasSuffix(path, ".min.css")
}

// Reject links before reading. An absent target is eligible for a first save.
func (h *fileHistory) read(path string) ([]byte, error) {
	s, rel := h.at(path)
	if s == nil {
		return nil, errHistoryExcluded
	}
	target := filepath.Join(s.root, filepath.FromSlash(rel))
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
	s, rel := h.at(path)
	if s == nil {
		return errHistoryExcluded
	}
	return s.store.Record(rel, source, enc, eol, data)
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
		h.report(h.end(path))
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

// batch runs fn against a copy of h that commits once. key is any path in the
// folder concerned: a composite batches one folder at a time.
func (h *fileHistory) batch(key string, fn func(*fileHistory)) error {
	s, _ := h.at(key)
	if s == nil {
		return nil
	}
	return s.store.Batch(func(store *localhistory.Store) error {
		c, inner := *h, *s
		inner.store = store
		if h.reg == nil {
			c = inner
		} else {
			id, _, _ := strings.Cut(key, "/")
			c.mu, c.subs = &sync.Mutex{}, map[multiroot.RootID]*fileHistory{multiroot.RootID(id): &inner}
		}
		fn(&c)
		return nil
	})
}

// byFolder splits items into runs that share a store.
func byFolder[T any](h *fileHistory, items []T, path func(T) string) [][]T {
	if h.reg == nil {
		return [][]T{items}
	}
	var keys []string
	groups := map[string][]T{}
	for _, item := range items {
		id, _, _ := strings.Cut(path(item), "/")
		if groups[id] == nil {
			keys = append(keys, id)
		}
		groups[id] = append(groups[id], item)
	}
	out := make([][]T, len(keys))
	for i, id := range keys {
		out[i] = groups[id]
	}
	return out
}

// beforeTree captures rel, or every eligible file below it when it is a folder.
func (w *workspace) beforeTree(rel string) []historyChange {
	if w == nil || w.history == nil {
		return nil
	}
	h := w.history
	s, inner := h.at(rel)
	if s == nil {
		return nil
	}
	prefix := strings.TrimSuffix(rel, inner)
	if h.reg != nil && inner == "" {
		prefix = rel + "/"
	}
	top := filepath.Join(s.root, filepath.FromSlash(inner))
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
		path, err := filepath.Rel(s.root, full)
		if err != nil {
			return err
		}
		if path = prefix + filepath.ToSlash(path); w.historyEligible(path) {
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
	for _, group := range byFolder(h, paths, func(p string) string { return p }) {
		var captured []historyChange
		err := h.batch(group[0], func(b *fileHistory) {
			for _, path := range group {
				if !w.historyEligible(path) {
					continue
				}
				if c := w.capture(b, path); c.h != nil {
					c.h = h
					captured = append(captured, c)
				}
			}
		})
		if err != nil {
			h.report(err)
			continue
		}
		out = append(out, captured...)
	}
	return out
}

// finishEach runs fn over changes from one workspace in a single commit.
func finishEach(changes []historyChange, fn func(historyChange)) {
	if len(changes) == 0 {
		return
	}
	h := changes[0].h
	for _, group := range byFolder(h, changes, func(c historyChange) string { return c.path }) {
		h.report(h.batch(group[0].path, func(b *fileHistory) {
			for _, c := range group {
				c.h = b
				fn(c)
			}
		}))
	}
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
		if err = h.rename(path, next); err != nil {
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
	a.testsFileChanged(a.ws.Abs(path))
	return nil
}

package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/localhistory"
	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/undolog"
)

// Undo and redo stacks also live on disk, one entry per file, so they survive a
// restart. A stack is bound to the exact normalized text it was made against:
// an encoding or line-ending-only change keeps it, any other replacement drops
// it on the next edit entry. Hydration only reads; it never writes a workspace
// file.

const paletteCmdClearUndo = "undo-history-clear"

// undoAsyncBytes is the buffer size above which a stack is loaded and verified
// off the UI thread.
const undoAsyncBytes = 1 << 20

type persistUndo struct {
	store    *undolog.Store
	root     string
	off      bool // disabled: entries can still be deleted and purged
	failures chan error
	wg       sync.WaitGroup

	seq     uint64 // UI thread only; orders captures
	mu      sync.Mutex
	written map[string]uint64 // newest capture applied per path
	cleared uint64            // captures up to here were purged
	tooBig  map[string]bool   // UI thread only; paths already warned about

	// reg is set for a composite: each folder then uses its own store.
	reg   *multiroot.Registry
	subMu sync.Mutex
	subs  map[multiroot.RootID]undoRoot
}

type undoRoot struct {
	store *undolog.Store
	root  string
}

// at splits path into its folder's store and the path below that folder.
func (p *persistUndo) at(path string) (undoRoot, string, bool) {
	if p.reg == nil {
		return undoRoot{p.store, p.root}, path, true
	}
	ref, ok := multiroot.ParseRef(path)
	if !ok {
		return undoRoot{}, "", false
	}
	p.subMu.Lock()
	defer p.subMu.Unlock()
	sub, ok := p.subs[ref.Root]
	if !ok {
		root, found := p.reg.Root(ref.Root)
		if !found || root.Duplicate != "" {
			return undoRoot{}, "", false
		}
		real, session, readable := privateHome(root.Dir)
		if !readable {
			return undoRoot{}, "", false
		}
		sub = undoRoot{undolog.New(session + ".undo"), real}
		p.subs[ref.Root] = sub
	}
	return sub, ref.Path, true
}

func (p *persistUndo) remove(path string) error {
	s, _, ok := p.at(path)
	if !ok {
		return nil
	}
	return s.store.Delete(p.key(path))
}

type undoLoad struct {
	buffer *edit.Buffer
	path   string
	text   string
	done   chan undoLoaded
}

type undoLoaded struct {
	history undolog.History
	found   bool
	err     error
}

func (a *App) enablePersistUndo() {
	w := a.ws
	if w.Sample || a.sessionPath == "" || remote.IsSSHPath(w.Root) || remote.IsRemotePath(w.Root) {
		return
	}
	p := &persistUndo{
		off:      os.Getenv("OWN_CODE_DISABLE_PERSISTENT_UNDO") == "1",
		failures: make(chan error, 1),
		written:  map[string]uint64{},
		tooBig:   map[string]bool{},
	}
	if w.composite() {
		p.reg, p.subs = w.multi.reg, map[multiroot.RootID]undoRoot{}
	} else {
		real, session, ok := privateHome(w.Root)
		if !ok {
			return
		}
		p.store, p.root = undolog.New(session+".undo"), real
	}
	w.undo = p
}

func (a *App) persistUndo() *persistUndo {
	if a.ws == nil {
		return nil
	}
	return a.ws.undo
}

func (p *persistUndo) report(err error) {
	if err != nil && !errors.Is(err, undolog.ErrVersion) {
		select {
		case p.failures <- err:
		default:
		}
	}
}

// key is the store path. It includes the root, so an entry copied into another
// workspace's store does not apply there.
func (p *persistUndo) key(path string) string {
	s, rel, _ := p.at(path)
	return filepath.ToSlash(s.root) + "/" + rel
}

// apply runs one store write unless a newer one for path already ran.
func (p *persistUndo) apply(path string, n uint64, write func() error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n < p.written[path] || n <= p.cleared {
		return
	}
	p.written[path] = n
	p.report(write())
}

// eligible applies the local history exclusions, plus the link check.
func (p *persistUndo) eligible(w *workspace, path string) bool {
	if !w.privacyEligible(path) {
		return false
	}
	s, rel, ok := p.at(path)
	if !ok {
		return false
	}
	target := filepath.Join(s.root, filepath.FromSlash(rel))
	real, err := filepath.EvalSymlinks(target)
	return errors.Is(err, fs.ErrNotExist) || err == nil && real == target
}

func privateText(text string) bool {
	return len(text) > localhistory.MaxFile || strings.Contains(text[:min(len(text), 2048)], "Code generated")
}

// selectionRecord is the live caret and selections as a step that changes
// nothing. It is stored as the last undo record, so a restart puts the caret
// back and the next undo records the right redo position.
func (a *App) selectionRecord() undolog.Record {
	return undolog.Record{Caret: a.editCaret, Anchor: a.editAnchor, Cursors: a.snapshotCursors()}
}

// undoJob captures path's stacks on the UI thread. The returned function does
// the slow work and may run on any goroutine. It is nil when there is nothing
// to do.
func (a *App) undoJob(path string) func() {
	p := a.persistUndo()
	if p == nil || p.off || path == "" || a.mergeOpen && a.mergePath == path {
		return nil
	}
	var text, saved string
	var undo, redo []editRecord
	var at undolog.Record
	if a.edit != nil && a.edit.Path == path {
		text, saved, undo, redo = a.edit.Text(), a.edit.Original, a.editUndo, a.editRedo
		at = a.selectionRecord()
		if len(undo)+len(redo) == 0 && a.undoLoad != nil && a.undoLoad.path == path {
			return nil // not loaded yet, so there is nothing newer to keep
		}
	} else if parked := a.undoPark.byPath[path]; parked != nil {
		text, saved, undo, redo, at = parked.text, parked.saved, parked.undo, parked.redo, parked.at
	} else {
		return nil
	}
	if !a.isDirty(path) {
		saved = text
	}
	p.seq++
	n := p.seq
	if len(text) > localhistory.MaxFile && len(undo)+len(redo) > 0 && !p.tooBig[path] {
		p.tooBig[path] = true
		a.showToast("info", "Undo history not kept", path+": text over 4 MB keeps undo only until own-code closes.")
		a.refresh()
	}
	if !p.eligible(a.ws, path) || privateText(text) {
		return func() { p.apply(path, n, func() error { return p.remove(path) }) }
	}
	var generation uint64
	if d := a.recovery.files[path]; d != nil {
		generation = d.generation
	}
	// Copies, so resolving the open typing run leaves live grouping alone.
	copies := func(records []editRecord) []editRecord {
		out := slices.Clone(records)
		for i := range out {
			out[i].Cursors.Selections = slices.Clone(out[i].Cursors.Selections)
			if f := out[i].Format; f != nil {
				c := *f
				out[i].Format = &c
			}
		}
		return out
	}
	undo, redo = copies(undo), copies(redo)
	at.Cursors.Selections = slices.Clone(at.Cursors.Selections)
	keep := len(undo)+len(redo) > 0 || at.Caret != 0 || at.Anchor != 0 || at.Cursors.IsMulti()
	return func() {
		convert := func(records []editRecord) []undolog.Record {
			out := make([]undolog.Record, len(records))
			for i := range records {
				r := &records[i]
				r.resolve(text)
				out[i] = undolog.Record{Apply: r.Apply, Caret: r.Caret, Anchor: r.Anchor, Cursors: r.Cursors}
				if r.Format != nil {
					out[i].Format = &undolog.Format{Encoding: r.Format.enc, EOL: r.Format.eol}
				}
			}
			return out
		}
		h := undolog.History{
			Path: p.key(path), TextDigest: undolog.Digest(text), SavedDigest: undolog.Digest(saved),
			DraftGeneration: generation, Undo: convert(undo), Redo: convert(redo),
		}
		if keep {
			h.Undo = append(h.Undo, at)
		}
		p.apply(path, n, func() error {
			if s, _, ok := p.at(path); ok {
				return s.store.Save(h)
			}
			return nil
		})
	}
}

// checkpointUndo writes path's stacks before returning.
func (a *App) checkpointUndo(path string) {
	if job := a.undoJob(path); job != nil {
		job()
	}
}

// checkpointUndoLater writes path's stacks in the background.
func (a *App) checkpointUndoLater(path string) {
	if job := a.undoJob(path); job != nil {
		p := a.persistUndo()
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			job()
		}()
	}
}

// flushUndo writes the live stacks and waits for background writes.
func (a *App) flushUndo() {
	a.checkpointUndo(a.editPath())
	if p := a.persistUndo(); p != nil {
		p.wg.Wait()
	}
}

// deletePersistUndo forgets one file's entry on disk.
func (a *App) deletePersistUndo(path string) {
	if a.undoLoad != nil && a.undoLoad.path == path {
		a.undoLoad = nil
	}
	if p := a.persistUndo(); p != nil {
		p.seq++
		p.apply(path, p.seq, func() error { return p.remove(path) })
	}
}

// hydrateUndo loads the stored stacks into a freshly opened buffer.
func (a *App) hydrateUndo() bool {
	a.undoLoad = nil
	p := a.persistUndo()
	if p == nil || p.off || a.edit == nil || !p.eligible(a.ws, a.edit.Path) {
		return false
	}
	path, text := a.edit.Path, a.edit.Text()
	sub, _, _ := p.at(path) // eligible checked it
	store, key := sub.store, p.key(path)
	load := func() (r undoLoaded) {
		r.history, r.found, r.err = store.Load(key)
		if r.found && r.err == nil {
			r.err = r.history.Verify(text)
		}
		return r
	}
	if len(text) <= undoAsyncBytes {
		return a.installUndo(path, load())
	}
	l := &undoLoad{buffer: a.edit, path: path, text: text, done: make(chan undoLoaded, 1)}
	a.undoLoad = l
	page := a.page
	go func() {
		l.done <- load()
		page.WantFrameIn(0)
	}()
	return false
}

func (a *App) installUndo(path string, r undoLoaded) bool {
	if r.err != nil {
		if !errors.Is(r.err, undolog.ErrVersion) {
			a.deletePersistUndo(path)
		}
		a.showToast("info", "Undo history not restored", path+": "+r.err.Error())
		return false
	}
	if !r.found || len(r.history.Undo) == 0 {
		return false
	}
	last := len(r.history.Undo) - 1
	at := r.history.Undo[last] // see selectionRecord
	r.history.Undo = r.history.Undo[:last]
	convert := func(records []undolog.Record) []editRecord {
		out := make([]editRecord, len(records))
		for i, s := range records {
			out[i] = editRecord{Apply: s.Apply, Caret: s.Caret, Anchor: s.Anchor, Cursors: s.Cursors}
			if s.Format != nil {
				out[i].Format = &fileFormat{s.Format.Encoding, s.Format.EOL}
			}
		}
		return out
	}
	a.editUndo, a.editRedo = convert(r.history.Undo), convert(r.history.Redo)
	if a.editCaret == 0 && a.editAnchor == 0 && !a.hasMultiCursor() {
		if at.Cursors.IsMulti() {
			a.setCursorSet(at.Cursors)
		} else {
			a.setSingleCursor(at.Anchor, at.Caret)
		}
	}
	a.resetEditRun()
	return len(a.editUndo)+len(a.editRedo) > 0
}

// pollPersistUndo reports write failures and installs a background load,
// unless the buffer moved on in the meantime.
func (a *App) pollPersistUndo() {
	if p := a.persistUndo(); p != nil {
		select {
		case err := <-p.failures:
			a.showToast("error", "Undo history not saved", err.Error())
			a.refresh()
		default:
		}
	}
	l := a.undoLoad
	if l == nil {
		return
	}
	select {
	case r := <-l.done:
		a.finishUndoLoad(l, r)
	default:
	}
}

// waitUndoLoad blocks for a pending load, so Ctrl+Z right after opening a big
// file is not lost.
func (a *App) waitUndoLoad() {
	if l := a.undoLoad; l != nil {
		a.finishUndoLoad(l, <-l.done)
	}
}

func (a *App) finishUndoLoad(l *undoLoad, r undoLoaded) {
	a.undoLoad = nil
	if a.edit != nil && l.buffer == a.edit && len(a.editUndo)+len(a.editRedo) == 0 && a.edit.Text() == l.text {
		a.installUndo(l.path, r)
		a.refresh()
	}
}

// clearPersistUndo removes every undo history, in memory and on disk. Drafts
// and files are not touched.
func (a *App) clearPersistUndo() {
	a.editUndo, a.editRedo = nil, nil
	a.resetEditRun()
	a.undoPark, a.undoLoad = undoPark{}, nil
	var err error
	if p := a.persistUndo(); p != nil {
		p.mu.Lock()
		p.cleared = p.seq
		if p.reg == nil {
			err = p.store.Purge()
		} else {
			for _, r := range p.reg.Roots() {
				if s, _, ok := p.at(string(r.ID)); ok {
					err = errors.Join(err, s.store.Purge())
				}
			}
		}
		p.mu.Unlock()
	}
	if err != nil {
		a.showToast("error", "Undo history not cleared", err.Error())
	} else {
		a.showToast("success", "Undo history cleared", "Files and unsaved drafts are unchanged.")
	}
	a.refresh()
}

// undoFiles lists rel, or every file below it, for a rename or delete.
func (a *App) undoFiles(rel string) []string {
	p := a.persistUndo()
	if p == nil {
		return nil
	}
	sub, inner, ok := p.at(rel)
	if !ok {
		return nil
	}
	prefix := strings.TrimSuffix(rel, inner) // "<rootID>/" in a composite
	if p.reg != nil && inner == "" {
		prefix = rel + "/"
	}
	var out []string
	_ = filepath.WalkDir(filepath.Join(sub.root, filepath.FromSlash(inner)), func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if path, err := filepath.Rel(sub.root, full); err == nil {
			out = append(out, prefix+filepath.ToSlash(path))
		}
		return nil
	})
	return out
}

// renamePersistUndo moves entries after from was renamed to to.
func (a *App) renamePersistUndo(from, to string) {
	p := a.persistUndo()
	if p == nil {
		return
	}
	for _, next := range a.undoFiles(to) {
		old := from + strings.TrimPrefix(next, to)
		a.unparkUndo(old)
		if !p.eligible(a.ws, next) {
			a.deletePersistUndo(old)
			continue
		}
		p.seq++
		p.apply(old, p.seq, func() error { return p.move(old, next) })
	}
}

// move renames one entry, which may cross into another folder's store.
func (p *persistUndo) move(old, next string) error {
	from, _, ok := p.at(old)
	to, _, found := p.at(next)
	if !ok || !found {
		return nil
	}
	if from.store == to.store {
		return from.store.Rename(p.key(old), p.key(next))
	}
	h, stored, err := from.store.Load(p.key(old))
	if err != nil || !stored {
		return err
	}
	h.Path = p.key(next)
	if err := to.store.Save(h); err != nil {
		return err
	}
	return from.store.Delete(p.key(old))
}

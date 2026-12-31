package app

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

const (
	draftDelay   = 500 * time.Millisecond
	draftMaxWait = 2 * time.Second
)

type recoveryState struct {
	dir, root string
	files     map[string]*pendingDraft
	done      chan draftResult
	warned    bool
	timer     *time.Timer
	wake      time.Time
}

type pendingDraft struct {
	slot       *draftSlot
	generation uint64
	first, due time.Time
	selection  edit.CursorSet
	recovered  bool
}

type draftResult struct {
	pending *pendingDraft
	err     error
}

func (a *App) recovered(path string) bool {
	d := a.recovery.files[path]
	return d != nil && d.recovered
}

func (a *App) markDraft(path string) {
	r := &a.recovery
	if r.files == nil || a.mergeOpen && path == a.mergePath {
		return
	}
	p := r.files[path]
	if p == nil {
		dir, _, _ := a.draftHome(path)
		p = &pendingDraft{slot: newDraftSlot(dir)}
		r.files[path] = p
	}
	p.generation++
	now := time.Now()
	if p.first.IsZero() {
		p.first = now
	}
	p.due = now.Add(draftDelay)
	if maxDue := p.first.Add(draftMaxWait); maxDue.Before(p.due) {
		p.due = maxDue
	}
	if r.timer == nil || p.due.Before(r.wake) {
		a.wakeDrafts(p.due)
	}
}

func (a *App) forgetDraft(path string) {
	p := a.recovery.files[path]
	if p == nil {
		return
	}
	delete(a.recovery.files, path)
	if err := p.slot.retire(); err != nil {
		a.recoveryError(err)
	}
}

func (a *App) recoveryError(err error) {
	if !a.recovery.warned {
		a.recovery.warned = true
		a.showToast("error", "Recovery storage unavailable", err.Error())
		a.refresh()
	}
}

func (a *App) snapshot(path string, p *pendingDraft) draftSnapshot {
	base, ok := a.diskBase[path]
	_, root, rel := a.draftHome(path)
	d := draftSnapshot{draftHeader: draftHeader{
		Version:    draftVersion,
		Root:       root,
		Path:       rel,
		Generation: p.generation,
		Captured:   time.Now().UnixNano(),
		Original:   base.sum,
		Known:      ok,
		Exists:     base.stamp.exists,
	}}
	if doc := a.docs[path]; doc != nil {
		d.Encoding, d.EOL = doc.Encoding, doc.EOL
	}
	if a.edit != nil && a.edit.Path == path {
		d.text = a.edit.Text()
		p.selection = a.cursorSet()
	} else {
		d.text = docRawEditText(a.docs[path])
	}
	d.Selection = p.selection
	d.Selection.Selections = slices.Clone(p.selection.Selections)
	return d
}

// Capture at most one buffer at a time. Only immutable data crosses to the
// worker. A second edit while it runs schedules another snapshot.
func (a *App) pollDrafts(now time.Time) {
	r := &a.recovery
	if r.timer != nil && now.Before(r.wake) && r.done == nil {
		return
	}
	if r.timer != nil {
		r.timer.Stop()
		r.timer = nil
	}
	if r.done != nil {
		select {
		case result := <-r.done:
			if !a.finishDraft(result) {
				return
			}
		default:
			return
		}
	}
	var next *pendingDraft
	var path string
	for key, p := range r.files {
		if !p.due.IsZero() && (next == nil || p.due.Before(next.due)) {
			path, next = key, p
		}
	}
	if next == nil {
		return
	}
	if next.due.After(now) {
		a.wakeDrafts(next.due)
		return
	}
	d := a.snapshot(path, next)
	// A file moved to another folder gets a slot there.
	var old *draftSlot
	if dir, _, _ := a.draftHome(path); filepath.Dir(next.slot.name) != dir {
		old, next.slot = next.slot, newDraftSlot(dir)
	}
	undo := a.undoJob(path)
	next.first, next.due = time.Time{}, time.Time{}
	done := make(chan draftResult, 1)
	r.done = done
	page := a.page
	go func() {
		err := next.slot.publish(d)
		if old != nil && err == nil {
			err = old.retire()
		}
		if undo != nil {
			undo()
		}
		done <- draftResult{next, err}
		page.WantFrameIn(0)
	}()
}

func (a *App) finishDraft(result draftResult) bool {
	a.recovery.done = nil
	if result.err == nil || result.pending.slot.retired {
		return true
	}
	p := result.pending
	p.first = time.Now()
	p.due = p.first.Add(draftMaxWait)
	a.wakeDrafts(p.due)
	a.recoveryError(result.err)
	return false
}

// Refuse to switch roots when a pending revision couldn't be committed.
func (a *App) flushDrafts() bool {
	a.flushUndo()
	r := &a.recovery
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		if r.done == nil {
			a.pollDrafts(time.Now().Add(draftMaxWait))
		}
		if r.done == nil {
			return true
		}
		select {
		case result := <-r.done:
			if !a.finishDraft(result) {
				return false
			}
		case <-deadline.C:
			a.recoveryError(errors.New("timed out saving unsaved edits"))
			return false
		}
	}
}

func (a *App) stopRecovery() bool {
	if a.recovery.files == nil {
		return true
	}
	if !a.flushDrafts() {
		return false
	}
	for _, p := range a.recovery.files {
		p.slot.release()
	}
	if a.recovery.timer != nil {
		a.recovery.timer.Stop()
	}
	a.recovery = recoveryState{}
	return true
}

func (a *App) enableRecovery() {
	if a.ws.Sample || a.sessionPath == "" || a.recovery.files != nil || os.Getenv("OWN_CODE_DISABLE_RECOVERY") == "1" {
		return
	}
	root, session := a.ws.Root, a.sessionPath
	if !remote.IsSSHPath(root) && !remote.IsRemotePath(root) {
		if real, err := filepath.EvalSymlinks(root); err == nil && real != root {
			if path, err := defaultSessionPath(real); err == nil {
				root, session = real, path
			}
		}
	}
	a.recovery = recoveryState{root: root, dir: session + ".drafts", files: make(map[string]*pendingDraft)}
	a.loadDrafts(nil)
}

// draftHome is where path's draft lives and how the draft names itself. A
// composite uses the owning folder's own draft store, so drafts move with the
// folder between single-folder and workspace windows.
func (a *App) draftHome(path string) (dir, root, rel string) {
	r := &a.recovery
	if a.ws.composite() {
		if rootDir, inner, _, ok := a.ws.Locate(path); ok && inner != "" {
			if real, session, _ := privateHome(rootDir); session != "" {
				return session + ".drafts", real, inner
			}
		}
	}
	return r.dir, r.root, path
}

func (a *App) wakeDrafts(due time.Time) {
	page := a.page
	if a.recovery.timer != nil {
		a.recovery.timer.Stop()
	}
	a.recovery.wake = due
	a.recovery.timer = time.AfterFunc(time.Until(due), func() { page.WantFrameIn(0) })
}

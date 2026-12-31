package coverage

import (
	"slices"
	"sync"
)

// Tracker keeps the selected report and decides what may still be shown. It is
// safe for concurrent use.
type Tracker struct {
	mu       sync.Mutex
	run      uint64 // newest run begun
	canceled bool
	latest   *Report
	complete *Report
	seen     map[fileKey]Digest // known current content; zero means changed
}

// Begin makes runID the only run that may publish. Older ids are ignored.
func (t *Tracker) Begin(runID uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if runID > t.run {
		t.run, t.canceled = runID, false
	}
}

// Cancel stops runID from publishing.
func (t *Tracker) Cancel(runID uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if runID == t.run {
		t.canceled = true
	}
}

// Publish selects r if it belongs to the newest run and that run was not
// canceled. A partial report never replaces the last complete one.
func (t *Tracker) Publish(r *Report) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r == nil || r.RunID != t.run || t.canceled {
		return false
	}
	t.latest = r
	if len(r.Partial) == 0 {
		t.complete = r
	}
	return true
}

// Latest is the selected report, or nil.
func (t *Tracker) Latest() *Report {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.latest
}

// LastComplete is the newest report without partial reasons, or nil.
func (t *Tracker) LastComplete() *Report {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.complete
}

// Clear drops both reports and cancels the current run.
func (t *Tracker) Clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.latest, t.complete, t.seen, t.canceled = nil, nil, nil, true
}

// File returns the selected report's entry for a file. Markers must be drawn
// only when stale is false.
func (t *Tracker) File(root, path string) (f *File, stale bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f = t.latest.File(root, path)
	return f, f != nil && t.stale(f)
}

func (t *Tracker) stale(f *File) bool {
	d, ok := t.seen[fileKey{f.Root, f.Path}]
	return ok && d != f.Digest
}

func (t *Tracker) set(k fileKey, d Digest) {
	if t.seen == nil {
		t.seen = map[fileKey]Digest{}
	}
	t.seen[k] = d
}

// Check records the current content of a file: call it on load, save, external
// write, history restore and move (nil content for a path that is gone).
// Coverage becomes usable again when the content matches. It reports whether
// the file's coverage is now stale.
func (t *Tracker) Check(root, path string, content []byte) (stale bool) {
	var d Digest
	if content != nil {
		d = DigestOf(content)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.set(fileKey{root, path}, d)
	f := t.latest.File(root, path)
	return f != nil && t.stale(f)
}

// Invalidate marks a file stale without hashing it, for typing.
func (t *Tracker) Invalidate(root, path string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.set(fileKey{root, path}, Digest{})
}

// InvalidateRoot marks every covered file of a root stale, such as after a
// branch change, until Check sees matching content.
func (t *Tracker) InvalidateRoot(root string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, r := range []*Report{t.latest, t.complete} {
		if r == nil {
			continue
		}
		for _, f := range r.Files {
			if f.Root == root {
				t.set(fileKey{root, f.Path}, Digest{})
			}
		}
	}
}

// Stale reports whether any file of the selected report is stale.
func (t *Tracker) Stale() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.latest != nil && slices.ContainsFunc(t.latest.Files, t.stale)
}

// Location is a missed block to jump to.
type Location struct {
	Root string
	Path string
	Pos  Pos
}

// NextMissed finds the missed block after line and rune column of a file,
// continuing into later files and wrapping. Stale files are skipped. An empty
// path starts at the beginning.
func (t *Tracker) NextMissed(root, path string, line, col int) (Location, bool) {
	return t.seek(fileKey{root, path}, line, col, 1)
}

// PrevMissed is NextMissed backwards.
func (t *Tracker) PrevMissed(root, path string, line, col int) (Location, bool) {
	return t.seek(fileKey{root, path}, line, col, -1)
}

func (t *Tracker) seek(at fileKey, line, col, dir int) (Location, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.latest == nil || len(t.latest.Files) == 0 {
		return Location{}, false
	}
	files := t.latest.Files
	n := len(files)
	// start is the current file, or else the first file after the position in
	// the direction of travel.
	start, here := slices.BinarySearchFunc(files, at, compareFile)
	if !here && dir < 0 {
		start--
	}
	for i := 0; i <= n; i++ {
		f := files[((start+dir*i)%n+n)%n]
		if t.stale(f) {
			continue
		}
		l, c := line, col
		if i > 0 || !here {
			if l, c = 0, 0; dir < 0 {
				l = int(^uint(0) >> 1)
			}
		}
		find := f.NextMissed
		if dir < 0 {
			find = f.PrevMissed
		}
		if p, ok := find(l, c); ok {
			return Location{f.Root, f.Path, p}, true
		}
	}
	return Location{}, false
}

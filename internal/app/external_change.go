package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

// External changes under a dirty buffer.
//
// While a file has unsaved edits the rescan keeps the in-memory text, so a
// change made by another program (a formatter, git, another editor, or a
// Windows tool writing into a WSL distro) used to be overwritten silently by
// the next save. The app now keeps a baseline of each dirty file's on-disk
// state, notices when disk and baseline part ways, and asks: Reload from disk,
// Keep Mine, or decide later.
//
// Every disk access goes through internal/remote, the layer the workspace
// already uses for reads and writes, so it works for Windows paths into a WSL
// distro (UNC roots) the same way it does for local paths. A stat difference
// alone never prompts: WSL and network mounts can move mtimes without
// touching content, so a differing stamp only counts after the bytes differ
// from the baseline hash.

const (
	// confirmKindExternal is the confirm dialog kind for a changed file.
	confirmKindExternal = "external-change"
	// extPollEvery is how often dirty files are re-checked in the background.
	extPollEvery = 2 * time.Second
)

// diskBaseline is the on-disk state a dirty buffer was started from: the
// stat stamp for a cheap check and a hash of the bytes for the real answer.
type diskBaseline struct {
	stamp mergeFileStamp
	sum   [sha256.Size]byte
}

// diskProbe is the result of comparing the file on disk with a baseline.
type diskProbe struct {
	// changed means the content differs from the baseline (or the file was
	// deleted): the user must decide.
	changed bool
	// failed means the disk could not be read (for example the WSL host is
	// unreachable). Never prompts: not knowing is not a conflict.
	failed bool
	// cur is the disk state seen now. When !changed and the stamp moved, the
	// caller adopts cur.stamp silently (a touch with the same content).
	cur diskBaseline
	// raw holds the changed disk bytes, nil when the file is gone.
	raw []byte
}

// probeDisk compares target with base. It does blocking I/O and touches no
// App state, so it may run off the UI thread.
func probeDisk(target string, base diskBaseline) diskProbe {
	info, err := remote.Stat(target)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return diskProbe{changed: base.stamp.exists}
		}

		return diskProbe{failed: true}
	}

	stamp := mergeFileStamp{exists: true, size: info.Size(), mod: info.ModTime().UnixNano()}
	if stamp == base.stamp {
		return diskProbe{cur: base}
	}

	raw, err := remote.ReadFileCapped(target, maxDraftBytes+1)
	if err != nil {
		return diskProbe{failed: true}
	}

	cur := diskBaseline{stamp: stamp, sum: sha256.Sum256(raw)}
	if cur.sum == base.sum {
		return diskProbe{cur: cur}
	}

	return diskProbe{changed: true, cur: cur, raw: raw}
}

// extJob is one file to probe in the background.
type extJob struct {
	path   string
	target string
	base   diskBaseline
}

// extResult is one finished probe.
type extResult struct {
	job   extJob
	probe diskProbe
}

// diskTargetFor resolves path to the routed disk path the workspace uses.
func (a *App) diskTargetFor(path string) (string, bool) {
	if a.ws == nil || a.ws.Sample || path == "" {
		return "", false
	}

	target, err := a.ws.diskPath(path)
	if err != nil {
		return "", false
	}

	return target, true
}

// noteDiskBaseline records the disk state a buffer for path starts from. raw
// is the bytes just read from disk, or nil to read them here. An existing
// baseline is kept: it describes the oldest state the unsaved text builds on.
func (a *App) noteDiskBaseline(path string, raw []byte) {
	if _, ok := a.diskBase[path]; ok {
		return
	}

	target, ok := a.diskTargetFor(path)
	if !ok {
		return
	}

	info, err := remote.Stat(target)
	if err != nil {
		return
	}

	if raw == nil {
		if raw, err = remote.ReadFileCapped(target, maxDraftBytes+1); err != nil {
			return
		}
	}

	if a.diskBase == nil {
		a.diskBase = map[string]diskBaseline{}
	}

	a.diskBase[path] = diskBaseline{
		stamp: mergeFileStamp{exists: true, size: info.Size(), mod: info.ModTime().UnixNano()},
		sum:   sha256.Sum256(raw),
	}

	a.kickExternalPoll()
}

// rebaseDisk makes the file we just wrote the new baseline, so our own save
// is never reported back as an outside change.
func (a *App) rebaseDisk(path string, written []byte) {
	if encoded, err := a.ws.encodeForDisk(path, written); err == nil {
		written = encoded
	}

	target, ok := a.diskTargetFor(path)
	if !ok {
		return
	}

	info, err := remote.Stat(target)
	if err != nil {
		delete(a.diskBase, path)

		return
	}

	if a.diskBase == nil {
		a.diskBase = map[string]diskBaseline{}
	}

	a.diskBase[path] = diskBaseline{
		stamp: mergeFileStamp{exists: true, size: info.Size(), mod: info.ModTime().UnixNano()},
		sum:   sha256.Sum256(written),
	}
	delete(a.extPrompted, path)
}

// externalBlocksSave reports whether a save of path must wait because the
// file changed on disk since the buffer started. It opens the prompt, whose
// Keep Mine answer performs the save. Called on the UI thread: one stat on
// the normal path, plus a read only when the stamp moved.
func (a *App) externalBlocksSave(path string) bool {
	if a.recovered(path) && !a.safeRecoveryTarget(path) {
		a.showToast("error", "Cannot verify recovered file", "The draft is preserved. Check the original path before saving.")
		a.refresh()
		return true
	}
	base, ok := a.diskBase[path]
	if !ok {
		return false
	}

	target, ok := a.diskTargetFor(path)
	if !ok {
		return false
	}

	probe := probeDisk(target, base)

	switch {
	case probe.failed:
		if a.recovered(path) {
			a.openExternalPrompt(path, probe, false)
			return true
		}
		return false
	case probe.changed:
		if a.confirmOpen {
			a.showToast("error", "File changed on disk", "Answer the open dialog, then save again.")
			a.refresh()

			return true
		}

		a.openExternalPrompt(path, probe, true)

		return true
	case probe.cur.stamp != base.stamp:
		base.stamp = probe.cur.stamp
		a.diskBase[path] = base
	}

	return false
}

// openExternalPrompt shows the Reload / Keep Mine dialog. saveAfter says the
// prompt came from a save, so Keep Mine also performs it.
func (a *App) openExternalPrompt(path string, probe diskProbe, saveAfter bool) {
	a.extPath, a.extCur, a.extSave = path, probe.cur, saveAfter
	a.extRaw = probe.raw
	a.extCompare = extCompareState{}

	a.confirmOpen = true
	a.confirmKind = confirmKindExternal
	a.confirmTitle = "File changed on disk"
	a.confirmPaths = []string{path}
	a.confirmMsg = a.externalMessage(path, probe)
	if a.recovered(path) {
		a.confirmTitle = "Recovered unsaved edits"
		a.confirmMsg = "The original changed or is unavailable. Compare the versions, save a private copy, or discard the recovered text."
		if saveAfter {
			a.confirmMsg += " Keep Mine writes your edits to disk."
		} else {
			a.confirmMsg += " Keep Mine keeps your edits unsaved."
		}
	}
	a.refresh()
}

// externalMessage explains the conflict in one paragraph with a line summary.
func (a *App) externalMessage(path string, probe diskProbe) string {
	var b strings.Builder

	if probe.raw == nil && !probe.cur.stamp.exists {
		b.WriteString(baseName(path) + " was deleted or moved outside own-code. ")
		b.WriteString("Keep Mine keeps your unsaved text; saving writes it back. ")
		b.WriteString("Reload discards your edits.")

		return b.String()
	}

	b.WriteString(baseName(path) + " was changed outside own-code, and you have unsaved edits. ")
	b.WriteString("Reload discards your edits and loads the disk version. ")
	b.WriteString("Keep Mine keeps them; your next save overwrites the disk version. ")

	mine, ok := a.unsavedText(path)
	if ok {
		b.WriteString(externalSummary(probe.raw, mine))
	}

	return b.String()
}

// unsavedText returns the in-memory text of a dirty path.
func (a *App) unsavedText(path string) (string, bool) {
	if a.edit != nil && a.edit.Path == path {
		return a.edit.Text(), true
	}

	if doc := a.docs[path]; doc != nil && doc.Err == "" {
		return docRawEditText(doc), true
	}

	return "", false
}

// externalSummary compares the disk bytes with the unsaved text: line counts
// and the first line where they differ.
func externalSummary(disk []byte, mine string) string {
	theirs := splitLinesLF(string(disk))
	ours := splitLinesLF(mine)

	first := 0
	for first < len(theirs) && first < len(ours) && theirs[first] == ours[first] {
		first++
	}

	return fmt.Sprintf("Disk: %d lines. Yours: %d lines. First difference at line %d.",
		len(theirs), len(ours), first+1)
}

// splitLinesLF splits text into lines, ignoring CRLF and one final newline.
func splitLinesLF(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")

	return strings.Split(text, "\n")
}

// externalKeep accepts the disk version as the new baseline and keeps the
// unsaved text. When the prompt came from a save, it performs that save.
func (a *App) externalKeep(ctx context.Context) error {
	if !a.confirmOpen || a.confirmKind != confirmKindExternal {
		return nil
	}

	path, cur, save := a.extPath, a.extCur, a.extSave

	if a.diskBase == nil {
		a.diskBase = map[string]diskBaseline{}
	}

	a.diskBase[path] = cur
	delete(a.extPrompted, path)
	a.closeConfirm()

	if save {
		if a.edit != nil && a.edit.Path == path {
			a.saveEdit()
		} else {
			a.savePath(path)
		}
	}

	a.refresh()

	return a.page.Redraw(ctx)
}

// externalReload discards the unsaved edits and loads the disk version.
func (a *App) externalReload(ctx context.Context) error {
	if !a.confirmOpen || a.confirmKind != confirmKindExternal {
		return nil
	}

	path := a.extPath

	a.closeConfirm()
	a.discardDirty(path)
	delete(a.diskBase, path)
	delete(a.extPrompted, path)
	a.invalidateBlame(path)
	a.invalidateSymbols(path)
	a.cacheDocSymbols(path)
	a.showToast("info", "Reloaded from disk", path)
	a.refresh()

	return a.page.Redraw(ctx)
}

// kickExternalPoll starts the background re-check cycle if it is not running.
func (a *App) kickExternalPoll() {
	if a.extResults == nil {
		a.extResults = make(chan []extResult, 1)
	}

	a.wakeExternalPoll()
}

// wakeExternalPoll schedules one frame after the poll interval. A wake asked
// for from inside the current frame is dropped, so a timer fires it off-loop,
// as showToast does.
func (a *App) wakeExternalPoll() {
	if a.page == nil {
		return
	}

	if a.extTimer != nil {
		a.extTimer.Stop()
	}

	page := a.page
	a.extTimer = time.AfterFunc(extPollEvery+50*time.Millisecond, func() { page.WantFrameIn(0) })
}

// externalJobs lists the dirty files to probe and forgets baselines of files
// that are clean again.
func (a *App) externalJobs() []extJob {
	jobs := make([]extJob, 0, len(a.diskBase))

	for path, base := range a.diskBase {
		if !a.isDirty(path) {
			// Nothing unsaved, so nothing to lose and no prompt. An open
			// buffer keeps its baseline: the next keystroke and save still
			// need it. A closed one is forgotten.
			if !a.editing || a.editPath() != path {
				delete(a.diskBase, path)
				delete(a.extPrompted, path)
			}

			continue
		}

		if a.mergeOpen && a.mergePath == path {
			continue
		}

		if target, ok := a.diskTargetFor(path); ok {
			jobs = append(jobs, extJob{path: path, target: target, base: base})
		}
	}

	return jobs
}

// pollExternalChanges runs once per frame: it applies finished probes and
// starts the next background round when one is due.
func (a *App) pollExternalChanges(ctx context.Context) {
	if a.extResults == nil {
		return
	}

	select {
	case results := <-a.extResults:
		a.extBusy = false
		a.applyExternalResults(ctx, results)
	default:
	}

	if a.extBusy || a.confirmOpen || time.Since(a.extLast) < extPollEvery {
		return
	}

	jobs := a.externalJobs()
	if len(jobs) == 0 {
		return
	}

	a.extBusy = true
	a.extLast = time.Now()

	out, page := a.extResults, a.page

	go func() {
		results := make([]extResult, 0, len(jobs))
		for _, job := range jobs {
			results = append(results, extResult{job: job, probe: probeDisk(job.target, job.base)})
		}

		out <- results

		if page != nil {
			page.WantFrameIn(0)
		}
	}()
}

// applyExternalResults adopts touched-but-equal stamps and opens the prompt
// for the first file whose content really changed.
func (a *App) applyExternalResults(ctx context.Context, results []extResult) {
	prompted := false

	for _, res := range results {
		base, ok := a.diskBase[res.job.path]
		if !ok || base != res.job.base || res.probe.failed {
			continue // stale: the file was saved, closed, or re-based meanwhile
		}

		if !res.probe.changed {
			if res.probe.cur.stamp.exists && res.probe.cur.stamp != base.stamp {
				base.stamp = res.probe.cur.stamp
				a.diskBase[res.job.path] = base
			}

			continue
		}

		if prompted || a.confirmOpen {
			continue
		}

		if prev, seen := a.extPrompted[res.job.path]; seen && prev == res.probe.cur {
			continue // already asked about this disk version
		}

		if a.extPrompted == nil {
			a.extPrompted = map[string]diskBaseline{}
		}

		a.extPrompted[res.job.path] = res.probe.cur
		a.openExternalPrompt(res.job.path, res.probe, false)

		prompted = true
	}

	if prompted && a.page != nil {
		_ = a.page.Redraw(ctx)
	}

	if len(a.diskBase) > 0 {
		a.wakeExternalPoll()
	}
}

package app

import (
	"context"
)

// toggleCommit expands one commit in the history rail.
func (a *App) toggleCommit(ctx context.Context, hash string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	a.firstChangePending = ""
	commit := a.findCommit(hash)
	if commit == nil {
		return
	}
	a.changeNav = changeNavigation{}

	if a.commitOpen == hash {
		if a.diffSource != "commit" && len(commit.Files) > 0 {
			a.selectCommitFile(ctx, hash, commit.Files[0].Path)

			return
		}

		a.commitOpen = ""
		a.commitFile = ""
		a.commitRows = nil
		a.commitPreview = nil
		a.hoverCommit = ""

		if a.diffSource == "commit" {
			a.diffSource = "working"
			a.revealChangePath(a.diffPath)
			a.rebuildDiffRows()
		}

		a.resetScroll()
		a.refresh()

		return
	}

	a.commitOpen = hash
	a.commitFile = ""
	a.focusCommitPage(hash)

	if len(commit.Files) > 0 {
		a.commitFile = commit.Files[0].Path
		a.ensureCommitFile(ctx, hash, a.commitFile)
	}

	a.diffSource = "commit"
	a.changesScroll.SetOffset(0, len(commit.Files), a.changeVisibleRows())
	a.revealChangePath(a.commitFile)
	a.rebuildCommitRows()
	a.resetScroll()
	a.refresh()
	if !a.jumpToFirstChange(a.commitFile) && a.commitDetails[commitDetailKey(hash, a.commitFile)] == nil && a.commitFile != "" {
		a.firstChangePending = commitDetailKey(hash, a.commitFile)
	}
}

// selectCommitFile selects one file inside an expanded commit.
func (a *App) selectCommitFile(ctx context.Context, hash, path string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	a.firstChangePending = ""
	if a.findCommit(hash) == nil {
		return
	}
	a.changeNav = changeNavigation{}

	a.commitOpen = hash
	a.commitFile = path
	a.diffSource = "commit"
	a.revealChangePath(path)
	a.focusCommitPage(hash)
	a.ensureCommitFile(ctx, hash, path)
	a.rebuildCommitRows()
	a.resetScroll()
	a.refresh()
	if !a.jumpToFirstChange(path) && a.commitDetails[commitDetailKey(hash, path)] == nil && path != "" {
		a.firstChangePending = commitDetailKey(hash, path)
	}
}

// openCommitDiff puts the selected commit file in the lower diff pane.
func (a *App) openCommitDiff(ctx context.Context, hash string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	commit := a.findCommit(hash)
	if commit == nil {
		return
	}

	path := a.commitFile
	if a.commitOpen != hash || path == "" {
		path = ""

		if len(commit.Files) > 0 {
			path = commit.Files[0].Path
		}
	}

	a.selectCommitFile(ctx, hash, path)
}

// ensureCommitFile requests one commit patch. The worker reads git off the
// page loop; pollPatches stores the result when it arrives.
func (a *App) ensureCommitFile(_ context.Context, hash, path string) {
	if path == "" || a.ws.Sample {
		return
	}

	key := commitDetailKey(hash, path)
	if a.commitDetails[key] != nil {
		return
	}

	// A previous failure for this file must not block a retry: reselecting
	// the file or pressing R clears the error below and asks again.
	delete(a.commitErrors, key)

	if a.patchLoader == nil {
		// This fallback exists for an App built by a test without New. The
		// worker lives for the app and Close cancels its in-flight read.
		a.patchLoader = NewCommitPatchLoader(a.gitDir(), maxCommitPatchCache) //nolint:contextcheck // app-lifetime patch worker
	}

	// The loader owns a process-lifetime context; this call is not tied to a
	// request, and Close cancels an in-flight read.
	a.patchLoader.Request(context.Background(), hash, path) //nolint:contextcheck // app-lifetime patch worker
}

// pollPatches drains finished commit patches on the page loop.
func (a *App) pollPatches(ctx context.Context) bool {
	if a.patchLoader == nil {
		return false
	}

	changed := false

	for {
		result, ok := a.patchLoader.Poll()
		if !ok {
			break
		}

		if result.Err != nil {
			if result.Key == a.firstChangePending {
				a.firstChangePending = ""
			}
			a.storeCommitError(result.Key, result.Err.Error())
			a.showToast("error", "Commit diff unavailable", result.Err.Error())
			changed = true

			continue
		}

		if result.File == nil {
			continue
		}

		delete(a.commitErrors, result.Key)
		a.commitDetails[result.Key] = result.File
		a.commitKeys = append(a.commitKeys, result.Key)

		for len(a.commitKeys) > 1 && (len(a.commitKeys) > maxCommitPatchCache ||
			patchCacheBytes(a.commitDetails, a.commitKeys) > maxCommitCacheBytes) {
			old := a.commitKeys[0]
			a.commitKeys = a.commitKeys[1:]
			delete(a.commitDetails, old)
		}

		changed = true
	}

	if changed {
		if a.diffSource == "commit" {
			a.rebuildCommitRows()
			if a.firstChangePending == commitDetailKey(a.commitOpen, a.commitFile) && a.commitDetails[a.firstChangePending] != nil {
				if a.scrollY == 0 {
					a.jumpToFirstChange(a.commitFile)
				}
				a.firstChangePending = ""
			}
			a.refresh()
		}

		_ = a.page.Redraw(ctx)
	}

	return changed
}

// storeCommitError remembers one failed patch so the commit pane shows the
// failure instead of spinning on "Loading" forever. The map stays bounded
// like the patch cache; eviction drops an arbitrary oldest entry.
func (a *App) storeCommitError(key, msg string) {
	if a.commitErrors == nil {
		a.commitErrors = map[string]string{}
	}

	if _, seen := a.commitErrors[key]; !seen && len(a.commitErrors) >= maxCommitPatchCache {
		for old := range a.commitErrors {
			delete(a.commitErrors, old)

			break
		}
	}

	a.commitErrors[key] = msg
}

// focusCommitPage scrolls the history rail to the commit with hash.
func (a *App) focusCommitPage(hash string) {
	for i, commit := range a.commits.Commits {
		if commit.Hash == hash {
			a.revealHistoryIndex(i)

			return
		}
	}
}

// revealHistoryIndex scrolls the commit rail so one row is visible.
func (a *App) revealHistoryIndex(index int) {
	total := len(a.commits.Commits)
	visible := a.historyVisibleRows()
	start, end := a.historyScroll.Rows(total, visible)

	switch {
	case index < start:
		a.historyScroll.SetOffset(index, total, visible)
	case index >= end:
		a.historyScroll.SetOffset(index-visible+1, total, visible)
	}
}

// scrollHistory moves the commit rail by rows and may load the next batch.
func (a *App) scrollHistory(ctx context.Context, rows int) {
	a.historyScroll.ScrollBy(rows, len(a.commits.Commits), a.historyVisibleRows())
	a.maybeLoadMoreHistory(ctx)
	a.refresh()
}

// maybeLoadMoreHistory asks for a larger commit log when the rail crosses
// half of the commits it already has. The git read runs off the page loop.
func (a *App) maybeLoadMoreHistory(ctx context.Context) {
	a.startHistoryLoad(ctx)
}

// rebuildCommitRows renders the selected commit file's patch.
func (a *App) rebuildCommitRows() {
	a.diffRowsGen++
	a.commitRows = nil
	a.commitPreview = nil

	file := a.commitDetails[commitDetailKey(a.commitOpen, a.commitFile)]
	if file == nil {
		return
	}

	if file.TotalLines == 0 && !file.Oversized {
		file.TotalLines = a.fileTotalLines(file.Path)
	}

	lang := languageOf(file.Path)
	// Build one mode only: a large patch has 200,000 rows.
	if a.diffSplit {
		a.commitRows = diffRowsSplit(*file, lang)
	} else {
		a.commitRows = diffRowsUnified(*file, lang)
	}
	a.commitPreview = a.commitRows
}

package app

import (
	"context"
)

// closeWorkingTree leaves Source Control and returns to the open file. When
// every tab is closed it opens the initial file first.
func (a *App) closeWorkingTree(ctx context.Context) {
	if len(a.tabs) == 0 {
		a.openInitial()
	}

	a.setMode(ctx, "explorer")
}

// setMode switches the activity bar destination.
func (a *App) setMode(_ context.Context, mode string) {
	if mode != "explorer" && mode != "changes" {
		return
	}

	if a.mode == "merge" {
		if a.mergeDirty {
			m := mode
			if a.requestMergeLeave(func(ctx context.Context) error {
				a.setMode(ctx, m)

				return nil
			}) {
				return
			}
		}

		a.leaveMergeMode()
	}

	if mode == "changes" && a.mode != "changes" {
		a.followFocusedRepo(context.Background())
	}

	a.mode = mode
	a.tests.open, a.review.full = false, false
	a.autosaveFocusSave()
	a.inlineCard = inlineCard{}
	if mode == "changes" && a.diffPath != "" && a.fileNav != nil {
		a.fileNav.Select(a.diffPath)
	}

	a.resetScroll()
	a.refresh()
}

// ReloadChanges reads live git when -root is set, or the bundled fixture.
func (a *App) ReloadChanges(ctx context.Context, announce bool) {
	if a.ws.Sample {
		a.startupGit = nil
		a.changes = sampleChangeSet()
		a.useSampleHistory()
		a.diffSource = "working"
		a.finishReload(ctx, announce)

		return
	}

	a.startupGit = nil
	a.ensureRepo()
	a.applyGitSnapshot(ctx, readGit(ctx, a.gitDir(), a.historyRef), announce)
}

// gitSnapshot is what one reload reads from git. Reading it touches no app
// state, so it may run off the UI goroutine.
type gitSnapshot struct {
	changes    changeSet
	err        error
	branches   []branchRow
	head       string
	branchErr  error
	history    commitLog
	historyErr error
}

func readGit(ctx context.Context, root, historyRef string) gitSnapshot {
	var s gitSnapshot

	s.changes, s.err = loadLiveChanges(ctx, root)
	if s.err != nil {
		return s
	}

	s.branches, s.head, s.branchErr = loadBranches(ctx, root)
	if _, ok := branchByRef(s.branches, historyRef); !ok && s.branchErr == nil {
		historyRef = "" // the branch is gone: read the history of HEAD
	}

	s.history, s.historyErr = loadCommitLog(ctx, root, historyRef)

	return s
}

// StartReloadChanges is ReloadChanges for startup: git runs while the window
// is being created, and the first tick applies the result before the first
// frame is drawn. Only a window that ticks may use it. applied runs on the UI
// goroutine once the changes are in; what must follow the read, like the file
// watcher, goes there.
func (a *App) StartReloadChanges(ctx context.Context, applied func()) {
	if a.ws.Sample {
		a.ReloadChanges(ctx, false)
		applied()

		return
	}

	a.startupApplied = applied

	result := make(chan gitSnapshot, 1)
	a.startupGit = result
	a.ensureRepo()
	root, ref := a.gitDir(), a.historyRef

	go func() { result <- readGit(ctx, root, ref) }()
}

// joinStartupReload applies the startup read. It waits for git when the window
// got there first, so no frame shows the workspace without its changes.
func (a *App) joinStartupReload(ctx context.Context) {
	if a.startupGit == nil {
		return
	}

	snapshot := <-a.startupGit
	a.startupGit = nil
	a.applyGitSnapshot(ctx, snapshot, false)
	a.startupApplied()
}

func (a *App) applyGitSnapshot(ctx context.Context, snapshot gitSnapshot, announce bool) {
	next, err := snapshot.changes, snapshot.err
	if err != nil {
		if announce {
			a.showToast("error", "Git unavailable", err.Error())
			a.refresh()

			return
		}

		a.changes = changeSet{
			Branch:     "no git",
			EmptyTitle: "Git unavailable",
			Note:       "Git is unavailable at " + shortPath(a.gitDir()) + ". The explorer still reads the folder.",
		}
		a.commits = commitLog{Unavailable: true, Note: "Git is unavailable at " + shortPath(a.gitDir()) + "."}
		a.diffSource = "working"
		a.commitOpen = ""
		a.commitFile = ""
		a.commitRows = nil
		a.commitPreview = nil
		a.statuses = statusMap(a.changes)
		a.syncFileNav()
		a.selectFirstDiff()
		a.rebuildDiffRows()
		a.refresh()

		return
	}

	a.changes = next

	branches, head := snapshot.branches, snapshot.head
	if snapshot.branchErr == nil {
		a.branches = branches
		a.headBranch = head

		if a.changes.Branch == "detached" && head != "" {
			a.changes.Branch = head
		}

		if a.historyRef != "" {
			if _, ok := branchByRef(a.branches, a.historyRef); !ok {
				a.historyRef = ""
				a.historyLabel = head
			}
		}
	}

	a.mapChanges(&a.changes)

	history, historyErr := snapshot.history, snapshot.historyErr
	if historyErr != nil {
		history = commitLog{
			Branch:      next.Branch,
			Ref:         a.historyRef,
			Note:        "History unavailable: " + historyErr.Error(),
			Unavailable: false,
		}
	} else if a.historyRef != "" {
		a.branchLogs.Put(a.historyRef, history)
	}

	if history.Head != a.commits.Head {
		a.commitDetails = map[string]*changedFile{}
		a.commitKeys = nil
		a.commitErrors = map[string]string{}
	}

	a.commits = history
	a.historyLabel = history.Branch
	a.historyScroll.Limit = len(history.Commits)
	a.historyDone = len(history.Commits) < a.historyLimit || a.historyLimit >= maxHistoryCommits

	if a.commitOpen != "" && a.findCommit(a.commitOpen) == nil {
		a.commitOpen = ""
		a.commitFile = ""
		a.commitRows = nil
		a.commitPreview = nil

		if a.diffSource == "commit" {
			a.diffSource = "working"
		}
	}

	a.finishReload(ctx, announce)
}

// finishReload rebuilds the views that hang off the change list.
func (a *App) finishReload(ctx context.Context, announce bool) {
	a.historyLimit = maxCommits
	a.historyDone = false
	a.historyScroll.SetOffset(0, len(a.commits.Commits), a.historyVisibleRows())
	a.statuses = statusMap(a.changes)
	a.syncFileNav()
	a.changesScroll.SetOffset(0, len(a.sidebarChangeFiles()), a.changeVisibleRows())
	if a.diffSource == "commit" {
		a.revealChangePath(a.commitFile)
		// Refresh (R) retries a failed patch instead of leaving the pane on
		// its error note: ensureCommitFile clears the stored error and asks
		// the worker again.
		if a.commitOpen != "" && a.commitFile != "" &&
			a.commitDetails[commitDetailKey(a.commitOpen, a.commitFile)] == nil {
			a.ensureCommitFile(ctx, a.commitOpen, a.commitFile)
		}
	}
	if a.diffSource == "branch" {
		a.refreshBranchChanges(ctx)
	}
	a.selectFirstDiff()
	a.rebuildDiffRows()
	a.resetScroll()
	a.reconcileMergeAfterReload()

	if announce {
		switch {
		case a.ws.Sample:
			a.showToast("info", "Sample changes", "The bundled fixture is fixed. Use -root for a live repository.")
		case len(a.changes.Files) == 0:
			a.showToast("info", "Working tree clean", "No tracked or untracked changes were found.")
		default:
			a.showToast("success", "Changes refreshed", "Read the working tree from git.")
		}
	}

	a.refresh()
}

// selectFirstDiff keeps the current file when it still exists.
func (a *App) selectFirstDiff() {
	a.pruneSelected()

	if len(a.changes.Files) == 0 {
		a.diffPath = ""
		a.diffRows = nil

		return
	}

	if findFile(a.changes.Files, a.diffPath) == nil {
		a.diffPath = a.changes.Files[0].Path
	}

	if len(a.selected) == 0 && a.diffPath != "" {
		a.setSingleSelect(a.diffPath)
	}

	if a.fileNav != nil {
		a.fileNav.Select(a.diffPath)
	}

	a.rebuildDiffRows()
}

// refreshDiffOrPatch publishes a diff view update via retained PatchElements
// when possible, falling back cleanly to a full refresh() when structural
// chrome changed or ownframe refuses the patch.
func (a *App) refreshDiffOrPatch(prev View) {
	next := a.buildView()
	a.view = next
	if !a.patchDiffView(context.Background(), prev, next) {
		a.publishPreviewImages()
		a.publishView()
	}
	a.persistSession()
}

// selectDiff shows one file's working-tree diff.
func (a *App) selectDiff(path string) {
	prev := a.view
	if a.mode == "merge" {
		a.leaveMergeMode()
	}

	if _, ok := a.scmChangeFile(path); !ok {
		if findFile(a.changes.Files, path) == nil {
			return
		}
	}

	a.diffPath = path
	a.setSingleSelect(path)
	a.firstChangePending = ""
	a.changeNav = changeNavigation{}
	a.diffSource = "working"
	a.mode = "changes"
	a.inlineCard = inlineCard{}
	a.revealChangePath(path)
	if a.fileNav != nil {
		a.fileNav.Select(path)
	}
	a.rebuildDiffRows()
	a.resetScroll()
	a.jumpToFirstChangeNoRefresh(path)
	a.refreshDiffOrPatch(prev)
}

// toggleDiff previews one file while flipping its multi-select state for
// Ctrl-click.
func (a *App) toggleDiff(path string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
	}

	if _, ok := a.scmChangeFile(path); !ok {
		if findFile(a.changes.Files, path) == nil {
			return
		}
	}

	a.toggleSelect(path)
	a.diffPath = path
	a.firstChangePending = ""
	a.changeNav = changeNavigation{}
	a.diffSource = "working"
	a.mode = "changes"
	a.inlineCard = inlineCard{}
	a.revealChangePath(path)
	if a.fileNav != nil {
		a.fileNav.Select(path)
	}
	a.rebuildDiffRows()
	a.resetScroll()
	if !a.jumpToFirstChange(path) {
		a.refresh()
	}
}

// showWorkingDiff returns the lower pane to the working tree.
func (a *App) showWorkingDiff() {
	a.palx.compareFiles = [2]string{}
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	a.firstChangePending = ""
	a.changeNav = changeNavigation{}
	a.diffSource = "working"
	a.revealChangePath(a.diffPath)
	a.rebuildDiffRows()
	a.resetScroll()
	a.refresh()
}

// statusMap turns the change list into the badges the explorer shows.
func statusMap(cs changeSet) map[string]string {
	out := make(map[string]string, len(cs.Files)+len(cs.Conflicts))

	for _, file := range cs.Files {
		out[file.Path] = file.Status
	}

	for _, file := range cs.Conflicts {
		out[file.Path] = file.Status
	}

	return out
}

package app

import (
	"context"
)

func (a *App) readBranchChanges(ctx context.Context) (changeSet, error) {
	var changes changeSet
	if cmp := a.palx.compare; cmp[0] != "" && !a.ws.Sample {
		return loadRefsChanges(ctx, a.gitDir(), cmp[0], cmp[1])
	}
	if files := a.palx.compareFiles; files[0] != "" {
		return loadFileCompareChanges(a.ws, files[0], files[1])
	}
	if a.ws.Sample {
		changes = sampleChangeSet()
		changes.Note = "Bundled sample: combined changes from the sample branch commits."
		return changes, nil
	}
	base, err := defaultBranchRef(ctx, a.gitDir())
	if err != nil {
		return changes, err
	}
	ref := a.historyRef
	if ref == "" {
		ref = "HEAD"
		for _, branch := range a.branches {
			if branch.CheckedOut {
				ref = branch.Ref
				break
			}
		}
	}
	return loadBranchChanges(ctx, a.gitDir(), base, ref)
}

func (a *App) showBranchChanges(ctx context.Context) {
	a.palx.compareFiles = [2]string{}
	a.presentBranchChanges(ctx, [2]string{})
}

// presentBranchChanges shows the branch view; a non-empty compare pair
// shows a two-ref comparison from the command palette instead.
func (a *App) presentBranchChanges(ctx context.Context, compare [2]string) {
	a.palx.compare = compare
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	changes, err := a.readBranchChanges(ctx)
	if err != nil {
		a.showToast("error", "Branch changes unavailable", err.Error())
		a.refresh()
		return
	}
	a.branchChanges = changes
	a.branchPath = ""
	if len(changes.Files) > 0 {
		a.branchPath = changes.Files[0].Path
	}
	a.diffSource = "branch"
	a.firstChangePending = ""
	a.changesScroll.SetOffset(0, len(changes.Files), a.changeVisibleRows())
	a.resetScroll()
	a.rebuildDiffRows()
	a.refresh()
	a.jumpToFirstChange(a.branchPath)
}

func (a *App) refreshBranchChanges(ctx context.Context) {
	changes, err := a.readBranchChanges(ctx)
	if err != nil {
		a.showToast("error", "Branch changes unavailable", err.Error())
		return
	}
	a.branchChanges = changes
	if findFile(changes.Files, a.branchPath) == nil {
		a.branchPath = ""
		if len(changes.Files) > 0 {
			a.branchPath = changes.Files[0].Path
		}
	}
	a.rebuildDiffRows()
}

func (a *App) selectBranchFile(path string) {
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	if findFile(a.branchChanges.Files, path) == nil {
		return
	}
	a.branchPath = path
	a.revealChangePath(path)
	a.resetScroll()
	a.rebuildDiffRows()
	a.refresh()
	a.jumpToFirstChange(path)
}

// pickBranch loads history for a ref without changing the checkout.
func (a *App) pickBranch(ctx context.Context, ref string) {
	a.palx.compareFiles = [2]string{}
	if a.mode == "merge" {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	if ref != "" {
		if _, ok := branchByRef(a.branches, ref); !ok {
			return
		}
	}

	history, cached := a.branchLogs.Get(ref)
	if !cached {
		next, err := loadCommitLog(ctx, a.gitDir(), ref)
		if err != nil {
			a.showToast("error", "Branch history unavailable", err.Error())
			a.refresh()

			return
		}

		history = next
		a.branchLogs.Put(ref, history)
	}

	a.historyRef = ref
	a.historyLabel = history.Branch
	a.commits = history
	a.commitOpen = ""
	a.commitFile = ""
	a.commitRows = nil
	a.commitPreview = nil
	a.commitErrors = map[string]string{}
	a.historyLimit = maxCommits
	a.historyDone = len(history.Commits) < maxCommits
	a.historyScroll.SetOffset(0, len(history.Commits), a.historyVisibleRows())
	a.historyScroll.Limit = len(history.Commits)
	a.diffSource = "working"
	a.branchOpen = false
	a.branchQuery = ""
	a.rebuildDiffRows()
	a.resetScroll()
	a.refresh()
}

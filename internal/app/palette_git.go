package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/codereview"
)

// runExtraPaletteCommand handles the commands defined in palette_commands.go.
// It reports false for ids it does not own.
func (a *App) runExtraPaletteCommand(ctx context.Context, id string) (bool, error) {
	id = strings.TrimSpace(id)

	owned := false

	switch {
	case id == paletteCmdRepoFollow || strings.HasPrefix(id, paletteCmdRepoPfx):
		a.paletteOpen, a.paletteQuery, a.paletteIndex = false, "", 0
		if id == paletteCmdRepoFollow {
			a.scm.pinned = false
			a.followFocusedRepo(ctx)
		} else {
			a.pickRepo(ctx, strings.TrimPrefix(id, paletteCmdRepoPfx))
		}
		a.refresh()

		if a.page == nil {
			return true, nil
		}

		return true, a.page.Redraw(ctx)
	case id == paletteCmdTaskPick:
		return true, a.setPaletteQuery(ctx, ">Task: ")
	case id == paletteCmdStashPick:
		return true, a.setPaletteQuery(ctx, ">Git: Apply Stash ")
	case id == paletteCmdComparePick:
		return true, a.setPaletteQuery(ctx, ">compare ")
	case id == paletteCmdBranchNew:
		return true, a.setPaletteQuery(ctx, ">Git: Create Branch ")
	case id == paletteCmdBranchDeletePck:
		return true, a.setPaletteQuery(ctx, ">Git: Delete Branch ")
	case id == paletteCmdMinimap, id == paletteCmdInlayToggle, strings.HasPrefix(id, paletteCmdEncodingPfx), strings.HasPrefix(id, paletteCmdEOLPfx),
		id == paletteCmdReview, id == paletteCmdAmend, strings.HasPrefix(id, paletteCmdBranchCreatePfx), strings.HasPrefix(id, paletteCmdBranchDeletePfx),
		id == paletteCmdStageHunk, id == paletteCmdUnstageHunk, id == paletteCmdStashPush, id == paletteCmdLSPToggle,
		id == paletteCmdOpenCodePanel, id == paletteCmdOpenCodeNew, strings.HasPrefix(id, paletteCmdOCActionPrefix),
		strings.HasPrefix(id, paletteCmdTaskPrefix), strings.HasPrefix(id, paletteCmdStashApplyPfx),
		strings.HasPrefix(id, paletteCmdComparePfx), id == paletteCmdCompareWorktree,
		strings.HasPrefix(id, paletteCmdCompareFilePfx), strings.HasPrefix(id, paletteCmdCompareWorktreePfx):
		owned = true
	}

	if !owned {
		return false, nil
	}

	a.paletteOpen = false
	a.paletteQuery = ""
	a.paletteIndex = 0
	a.palx.dynAt = a.palx.dynAt.Add(-2 * paletteDynTTL)

	switch {
	case id == paletteCmdStageHunk:
		a.setSCMMode()

		if err := a.stageHunkAtCursor(ctx); err != nil {
			return true, err
		}
	case id == paletteCmdUnstageHunk:
		if err := a.unstageHunkAtCursor(ctx); err != nil {
			return true, err
		}
	case id == paletteCmdMinimap:
		a.toggleMinimap()
	case id == paletteCmdInlayToggle:
		on := !inlayEnabled(a.settings.LSP)
		a.setInlayHints(on)

		if on {
			a.showToast("success", "Inlay hints on", "Hints appear at the end of lines when the server provides them.")
		} else {
			a.showToast("info", "Inlay hints off", "")
		}
	case strings.HasPrefix(id, paletteCmdEncodingPfx):
		a.setFileFormat(ctx, strings.TrimPrefix(id, paletteCmdEncodingPfx), "")
	case strings.HasPrefix(id, paletteCmdEOLPfx):
		a.setFileFormat(ctx, "", strings.TrimPrefix(id, paletteCmdEOLPfx))
	case id == paletteCmdReview:
		return true, a.askReview(ctx, codereview.Selection{})
	case id == paletteCmdAmend:
		a.setSCMMode()

		if err := a.openAmendDialog(ctx); err != nil {
			return true, err
		}
	case strings.HasPrefix(id, paletteCmdBranchCreatePfx):
		a.createBranch(ctx, strings.TrimPrefix(id, paletteCmdBranchCreatePfx))
	case strings.HasPrefix(id, paletteCmdBranchDeletePfx):
		a.requestDeleteBranch(strings.TrimPrefix(id, paletteCmdBranchDeletePfx))
	case id == paletteCmdStashPush:
		a.stashPush(ctx)
	case id == paletteCmdLSPToggle:
		on := !lspEnabled(a.settings.LSP)
		a.setLSPEnabled(on)

		if on {
			a.showToast("success", "Language servers on", "Servers start when you open a source file.")
		} else {
			a.showToast("info", "Language servers off", "Diagnostics, hover and go-to-definition fall back to the built-in index.")
		}
	case id == paletteCmdOpenCodePanel:
		if err := a.opencodePanelAction(ctx, paletteCmdOpenCodePanel); err != nil {
			return true, err
		}
	case id == paletteCmdOpenCodeNew:
		if err := a.opencodePanelAction(ctx, paletteCmdOpenCodePanel); err != nil {
			return true, err
		}
		if err := a.opencodePanelAction(ctx, paletteCmdOpenCodeNew); err != nil {
			return true, err
		}
	case strings.HasPrefix(id, paletteCmdOCActionPrefix):
		if err := a.runOpenCodeAction(ctx, id); err != nil {
			return true, err
		}
	case strings.HasPrefix(id, paletteCmdTaskPrefix):
		a.runTask(ctx, strings.TrimPrefix(id, paletteCmdTaskPrefix))
	case strings.HasPrefix(id, paletteCmdStashApplyPfx):
		n, err := strconv.Atoi(strings.TrimPrefix(id, paletteCmdStashApplyPfx))
		if err == nil && n >= 0 {
			a.stashApply(ctx, n)
		}
	case id == paletteCmdCompareWorktree:
		a.compareHeadWorktree(ctx, "")
	case strings.HasPrefix(id, paletteCmdCompareWorktreePfx):
		file, ok := parseCompareWorktreeCommandID(id)
		if !ok {
			a.showToast("error", "Cannot compare", "That workspace file path is invalid.")
		} else {
			a.compareHeadWorktree(ctx, file)
		}
	case strings.HasPrefix(id, paletteCmdCompareFilePfx):
		left, right, ok := parseCompareFileCommandID(id)
		if !ok {
			a.showToast("error", "Cannot compare", "Those workspace file paths are invalid.")
		} else {
			a.compareWorkspaceFiles(ctx, left, right)
		}
	case strings.HasPrefix(id, paletteCmdComparePfx):
		left, right, _ := strings.Cut(strings.TrimPrefix(id, paletteCmdComparePfx), ":")
		a.compareRefs(ctx, left, right)
	}

	a.refresh()

	if a.page == nil {
		return true, nil
	}

	return true, a.page.Redraw(ctx)
}

// setPaletteQuery rewrites the palette input and keeps it open and focused.
func (a *App) setPaletteQuery(ctx context.Context, query string) error {
	a.paletteQuery = query
	a.paletteIndex = 0
	a.refresh()

	if a.page == nil {
		return nil
	}

	if err := a.page.Redraw(ctx); err != nil {
		return err
	}

	return a.focusAfterLayout(ctx, "palette")
}

// setSCMMode switches to the Source Control view so hunk commands have a
// diff to act on.
func (a *App) setSCMMode() {
	if a.mode != "changes" {
		a.mode = "changes"
	}
}

// unstageHunk moves one staged hunk (or the selected block of it) back out
// of the index with `git apply --cached --reverse`. It mirrors stageHunk.
func (a *App) unstageHunk(ctx context.Context, hunkIdx int, selection ...hunk) error {
	if a.scmGuard() {
		return nil
	}

	if a.diffSource != "working" {
		a.showToast("info", "Working tree only", "Hunk unstage is available for working-tree changes.")
		a.refresh()

		return nil
	}

	file := findFile(a.changes.Files, a.diffPath)
	if file == nil || file.Binary || file.Oversized || file.Status == "U" {
		a.showToast("info", "File-level unstage only", "Use the file - button for this file.")
		a.refresh()

		return nil
	}

	if hunkIdx < 0 || hunkIdx >= len(file.Hunks) {
		return nil
	}

	uiHunk := file.Hunks[hunkIdx]
	if len(selection) > 0 {
		uiHunk = selection[0]
	}

	patch, ok := a.stagedHunkPatch(ctx, file.Path, uiHunk.OldStart, uiHunk.OldCount)
	if !ok {
		a.showToast("info", "Hunk not staged", "The index holds no staged change for this hunk.")
		a.refresh()

		return nil
	}

	if _, err := gitBytesStdin(ctx, a.gitDir(), patch, "apply", "--cached", "--reverse", "--whitespace=nowarn", "--unidiff-zero"); err != nil {
		a.showToast("error", "Unstage failed", err.Error())
		a.refreshAfterSCMMutation(ctx)
		a.refresh()

		return nil
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Hunk unstaged", a.inRepo(file.Path))
	a.refresh()

	return nil
}

// unstageHunkAtCursor unstages the hunk under the highlighted change block.
func (a *App) unstageHunkAtCursor(ctx context.Context) error {
	if a.scmGuard() {
		return nil
	}

	if a.mode != "changes" {
		a.showToast("info", "Open Source Control", "Select a changed file in Source Control first.")
		a.refresh()

		return nil
	}

	file := findFile(a.changes.Files, a.diffPath)
	index := a.hunkIndexAtCursor()

	if file == nil || index < 0 || index >= len(file.Hunks) {
		a.showToast("info", "No hunk here", "Move to a changed line before unstaging a hunk.")
		a.refresh()

		return nil
	}

	return a.unstageHunk(ctx, index)
}

// stashPush stashes tracked changes. Untracked files are left alone so the
// command can never sweep up files git does not track.
func (a *App) stashPush(ctx context.Context) {
	if a.scmGuard() {
		return
	}

	var changes []historyChange
	if a.ws.history != nil {
		raw, err := gitBytes(ctx, a.gitDir(), "diff", "--name-only", "-z", "--no-renames", "--relative", "HEAD")
		if err != nil {
			a.ws.history.report(err)
		}
		changes = a.ws.beforeFiles(a.repoPaths(strings.FieldsFunc(string(raw), func(r rune) bool { return r == 0 })))
	}
	_, err := gitBytes(ctx, a.gitDir(), "stash", "push", "--message", "own-code stash")
	finishChanged(changes, "stash push")
	if err != nil {
		a.showToast("error", "Stash failed", err.Error())

		return
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Changes stashed", a.inRepo("Apply them again from Git: Apply Stash."))
}

// stashApply applies one stash entry and keeps it (never drops).
func (a *App) stashApply(ctx context.Context, index int) {
	if a.scmGuard() {
		return
	}

	ref := fmt.Sprintf("stash@{%d}", index)

	var changes []historyChange
	if a.ws.history != nil {
		raw, err := gitBytes(ctx, a.gitDir(), "stash", "show", "--include-untracked", "--name-only", "-z", "--no-renames", "--relative", ref)
		if err != nil {
			a.ws.history.report(err)
		}
		changes = a.ws.beforeFiles(a.repoPaths(strings.FieldsFunc(string(raw), func(r rune) bool { return r == 0 })))
	}
	_, err := gitBytes(ctx, a.gitDir(), "stash", "apply", ref)
	// A conflicted apply fails after rewriting files, so check them either way.
	finishChanged(changes, "stash apply")
	if err != nil {
		a.showToast("error", "Apply stash failed", err.Error())
		a.refreshAfterSCMMutation(ctx)

		return
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Stash applied", a.inRepo(ref+" kept in the stash list"))
}

// loadRefsChanges diffs two refs (left to right) for the review view.
func loadRefsChanges(ctx context.Context, root, left, right string) (changeSet, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	var tips [2]string

	for i, ref := range []string{left, right} {
		kind := "^{commit}"
		if ref == codereview.EmptyTree { // the base of a first commit
			kind = "^{tree}"
		}
		tip, err := gitText(ctx, root, "rev-parse", "--verify", "--end-of-options", ref+kind)
		if err != nil {
			return changeSet{}, fmt.Errorf("resolve %s: %w", ref, err)
		}

		tips[i] = tip
	}

	raw, err := gitBytes(ctx, root, "diff", "--no-color", "--no-ext-diff", tips[0], tips[1], "--")
	if err != nil {
		return changeSet{}, err
	}

	changes := changeSet{Branch: branchLabel(right), Files: parseDiff(string(raw))}
	if len(changes.Files) == 0 {
		changes.EmptyTitle = "No differences"
	}

	changes.Note = fmt.Sprintf("Changes from %s to %s.", left, right)

	return changes, nil
}

// compareRefs opens the two-ref diff in the Source Control branch view.
func (a *App) compareRefs(ctx context.Context, left, right string) {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		a.showToast("info", "Sample workspace", "Open a git folder to compare refs.")

		return
	}

	if !validRefArg(left) || !validRefArg(right) {
		a.showToast("error", "Invalid ref", "Use branch, tag or commit names.")

		return
	}

	if _, err := loadRefsChanges(ctx, a.gitDir(), left, right); err != nil {
		a.showToast("error", "Cannot compare", err.Error())

		return
	}

	a.palx.compareFiles = [2]string{}
	a.mode = "changes"
	a.presentBranchChanges(ctx, [2]string{left, right})
}

func (a *App) compareWorkspaceFiles(ctx context.Context, left, right string) {
	if a.ws == nil {
		a.showToast("info", "No workspace", "Open a workspace before comparing files.")
		return
	}

	a.palx.compare = [2]string{}
	a.palx.compareFiles = [2]string{left, right}
	a.mode = "changes"
	a.presentBranchChanges(ctx, [2]string{})
}

// compareHeadWorktree opens the standard HEAD-versus-working-tree view. An
// optional path narrows it to one workspace file after the fresh Git read.
func (a *App) compareHeadWorktree(ctx context.Context, file string) {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		a.showToast("info", "Git workspace required", "Open a Git workspace to compare HEAD with the working tree.")
		return
	}

	if file != "" && !a.useOwnerRepo(ctx, file) {
		return
	}

	a.palx.compare = [2]string{}
	a.palx.compareFiles = [2]string{}
	a.mode = "changes"
	a.diffSource = "working"
	a.ReloadChanges(ctx, false)

	if file != "" {
		if findFile(a.changes.Files, file) == nil {
			a.showToast("info", "No working-tree diff", file+" has no difference from HEAD.")
			a.refresh()
			return
		}

		a.selectDiff(file)
	}
}

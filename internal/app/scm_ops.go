package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"

	"github.com/chinmay-sawant/ownframe"
)

// confirmPreviewLimit caps the file names listed in the discard dialog.
const confirmPreviewLimit = 6

// confirmReplacePreviewLimit caps the file names listed in the workspace
// replace dialog. Ten rows name the blast radius without scrolling.
const confirmReplacePreviewLimit = 10

// confirmKindReplaceAll is the confirm kind for a workspace replace-all.
const confirmKindReplaceAll = "replace-all"

// scmGuard blocks git writes in the bundled sample workspace.
func (a *App) scmGuard() bool {
	if a.ws.Sample {
		a.showToast("info", "Sample workspace", "The bundled fixture is read-only. Use -root for a live repository.")
		a.refresh()

		return true
	}

	if a.ws.Root == "" {
		a.showToast("error", "No workspace", "Open a folder before changing files.")
		a.refresh()

		return true
	}

	a.ensureRepo()
	if a.gitDir() == "" {
		a.showToast("info", "No Git repository", "No workspace folder is in a Git repository.")
		a.refresh()

		return true
	}

	return false
}

// workingStagedAll returns staged files, falling back to empty when the set
// was never split.
func (a *App) workingStagedAll() []changedFile {
	return a.changes.Staged
}

// workingUnstagedAll returns unstaged files. Synthetic change sets that only
// fill Files read as unstaged so old fixtures keep rendering.
func (a *App) workingUnstagedAll() []changedFile {
	if len(a.changes.Staged) == 0 && len(a.changes.Unstaged) == 0 {
		return a.changes.Files
	}

	return a.changes.Unstaged
}

// workingAllFiles returns staged rows then unstaged rows for display and
// scrolling. A path with both staged and unstaged edits appears twice.
func (a *App) workingAllFiles() []changedFile {
	staged := a.workingStagedAll()
	unstaged := a.workingUnstagedAll()

	out := make([]changedFile, 0, len(staged)+len(unstaged))
	out = append(out, staged...)
	out = append(out, unstaged...)

	return out
}

// workingAllPaths returns unique working-tree paths in display order.
func (a *App) workingAllPaths() []string {
	seen := map[string]bool{}
	var out []string

	for _, file := range a.workingAllFiles() {
		if seen[file.Path] {
			continue
		}

		seen[file.Path] = true
		out = append(out, file.Path)
	}

	return out
}

// isStaged reports whether a path has a staged entry.
func (a *App) isStaged(path string) bool {
	return findFile(a.changes.Staged, path) != nil
}

// scmChangeFile returns the working-tree entry for a validated path.
func (a *App) scmChangeFile(path string) (changedFile, bool) {
	clean := filepath.ToSlash(filepath.Clean(filepath.FromSlash(path)))
	if clean == "" || clean == "." || filepath.IsAbs(clean) ||
		clean == ".." || strings.HasPrefix(clean, "../") {
		return changedFile{}, false
	}

	if file := findFile(a.changes.Staged, clean); file != nil {
		return *file, true
	}

	if file := findFile(a.changes.Unstaged, clean); file != nil {
		return *file, true
	}

	if file := findFile(a.changes.Conflicts, clean); file != nil {
		return *file, true
	}

	file := findFile(a.changes.Files, clean)
	if file == nil {
		return changedFile{}, false
	}

	return *file, true
}

// ensureSelected makes the multi-select map usable.
func (a *App) ensureSelected() {
	if a.selected == nil {
		a.selected = map[string]bool{}
	}
}

// pruneSelected drops multi-select paths that left the working tree.
func (a *App) pruneSelected() {
	a.ensureSelected()

	valid := map[string]bool{}
	for _, path := range a.workingAllPaths() {
		valid[path] = true
	}

	for path := range a.selected {
		if !valid[path] {
			delete(a.selected, path)
		}
	}
}

// setSingleSelect replaces the multi-select set with one path.
func (a *App) setSingleSelect(path string) {
	a.ensureSelected()

	for key := range a.selected {
		delete(a.selected, key)
	}

	if path != "" {
		a.selected[path] = true
	}
}

// toggleSelect flips one path in the multi-select set for Ctrl-click.
func (a *App) toggleSelect(path string) {
	a.ensureSelected()

	if a.selected[path] {
		// Keep at least the preview file selected when the set would go
		// empty from a Ctrl-click.
		if len(a.selected) == 1 {
			return
		}

		delete(a.selected, path)

		return
	}

	a.selected[path] = true
}

// selectAllFiles selects every working-tree path for Ctrl+A.
func (a *App) selectAllFiles() {
	a.ensureSelected()

	for _, path := range a.workingAllPaths() {
		a.selected[path] = true
	}
}

// selectedList returns the multi-select set in display order.
func (a *App) selectedList() []string {
	a.ensureSelected()

	ordered := a.workingAllPaths()
	out := make([]string, 0, len(a.selected))

	for _, path := range ordered {
		if a.selected[path] {
			out = append(out, path)
		}
	}

	// Paths that are selected but no longer visible stay at the end so a
	// bulk action does not silently drop them.
	var extra []string

	for path := range a.selected {
		found := false

		for _, existing := range out {
			if existing == path {
				found = true

				break
			}
		}

		if !found {
			extra = append(extra, path)
		}
	}

	sort.Strings(extra)

	return append(out, extra...)
}

// selectedCount counts selected paths that still exist.
func (a *App) selectedCount() int {
	n := 0

	for _, path := range a.workingAllPaths() {
		if a.selected[path] {
			n++
		}
	}

	return n
}

// discardFile reverts one working-tree file. Tracked files go through
// git restore, untracked files are removed from disk.
func (a *App) discardFile(ctx context.Context, path string) error {
	if a.scmGuard() {
		return nil
	}

	file, ok := a.scmChangeFile(path)
	if !ok {
		return nil
	}

	if err := a.discardPaths(ctx, []string{file.Path}); err != nil {
		return err
	}

	a.showToast("success", "Changes discarded", file.Path)
	a.refresh()

	return nil
}

// discardPaths reverts every listed path without asking. The click and menu
// layers open the confirm dialog first.
func (a *App) discardPaths(ctx context.Context, paths []string) error {
	var failed []string
	seen := map[string]bool{}

	for _, path := range paths {
		if seen[path] {
			continue
		}

		seen[path] = true
		file, ok := a.scmChangeFile(path)

		if !ok {
			continue
		}

		if file.Status == "U" {
			full := a.wsFull(file.Path)
			changes := a.ws.beforeTree(file.Path)
			if err := remote.Remove(full); err != nil && !os.IsNotExist(err) {
				failed = append(failed, file.Path)
			} else {
				finishAll(changes, "deleted")
			}

			a.forgetSCMDoc(file.Path)

			continue
		}

		restore := []string{file.Path}
		if file.OldPath != "" && file.OldPath != file.Path {
			restore = append(restore, file.OldPath)
		}

		// git restore refuses an unmerged index entry, so conflicts reset
		// through checkout of HEAD instead.
		var args []string
		if file.Unmerged {
			args = append([]string{"checkout", "HEAD", "--"}, a.repoRels(restore)...)
		} else {
			args = append([]string{"restore", "--source=HEAD", "--staged", "--worktree", "--"}, a.repoRels(restore)...)
		}

		var changes []historyChange
		for _, p := range restore {
			changes = append(changes, a.ws.beforeTree(p)...)
		}
		if _, err := gitBytes(ctx, a.gitDir(), args...); err != nil {
			failed = append(failed, file.Path)
		} else {
			finishAll(changes, "discard")
		}

		a.forgetSCMDoc(file.Path)
		if file.OldPath != "" && file.OldPath != file.Path {
			a.forgetSCMDoc(file.OldPath)
		}
	}

	a.refreshAfterSCMMutation(ctx)

	if len(failed) > 0 {
		a.showToast("error", "Discard incomplete", strings.Join(failed, ", "))
	}

	return nil
}

// stageFile stages one working-tree file with git add.
func (a *App) stageFile(ctx context.Context, path string) error {
	if a.scmGuard() {
		return nil
	}

	file, ok := a.scmChangeFile(path)
	if !ok {
		return nil
	}

	if _, err := gitBytes(ctx, a.gitDir(), "add", "--", a.repoRel(file.Path)); err != nil {
		a.showToast("error", "Stage failed", err.Error())
		a.refresh()

		return nil
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Changes staged", a.inRepo(file.Path))
	a.refresh()

	return nil
}

// unstageFile removes one file from the index, keeping worktree edits.
func (a *App) unstageFile(ctx context.Context, path string) error {
	if a.scmGuard() {
		return nil
	}

	file, ok := a.scmChangeFile(path)
	if !ok {
		return nil
	}

	if _, err := gitBytes(ctx, a.gitDir(), "restore", "--staged", "--", a.repoRel(file.Path)); err != nil {
		a.showToast("error", "Unstage failed", err.Error())
		a.refresh()

		return nil
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Changes unstaged", a.inRepo(file.Path))
	a.refresh()

	return nil
}

// stageAll stages the whole working tree.
func (a *App) stageAll(ctx context.Context) error {
	if a.scmGuard() {
		return nil
	}

	paths := a.workingAllPaths()
	if len(paths) == 0 {
		return nil
	}

	// Stage explicit paths rather than `git add --all .` so an unresolved
	// conflict can never be staged by the bulk action.
	args := append([]string{"add", "--"}, a.repoRels(paths)...)
	if _, err := gitBytes(ctx, a.gitDir(), args...); err != nil {
		a.showToast("error", "Stage failed", err.Error())
		a.refresh()

		return nil
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "All changes staged", a.inRepo(fmt.Sprintf("%d files", len(a.changes.Files))))
	a.refresh()

	return nil
}

// unstageAll removes every staged file from the index.
func (a *App) unstageAll(ctx context.Context) error {
	if a.scmGuard() {
		return nil
	}

	if len(a.changes.Staged) == 0 {
		return nil
	}

	args := []string{"restore", "--staged", "--", "."}
	if a.ws.composite() && a.scm.hiddenStaged > 0 {
		// Leave files outside the workspace folders staged.
		args = args[:3]
		for _, file := range a.changes.Staged {
			args = append(args, a.repoRel(file.Path))
			if file.OldPath != "" && file.OldPath != file.Path {
				args = append(args, a.repoRel(file.OldPath))
			}
		}
	}

	if _, err := gitBytes(ctx, a.gitDir(), args...); err != nil {
		a.showToast("error", "Unstage failed", err.Error())
		a.refresh()

		return nil
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "All staged changes unstaged", a.inRepo(fmt.Sprintf("%d files", len(a.changes.Staged))))
	a.refresh()

	return nil
}

// stageSelected stages the multi-select set.
func (a *App) stageSelected(ctx context.Context) error {
	if a.scmGuard() {
		return nil
	}

	paths := a.selectedList()
	if len(paths) == 0 {
		return nil
	}

	args := append([]string{"add", "--"}, a.repoRels(paths)...)
	if _, err := gitBytes(ctx, a.gitDir(), args...); err != nil {
		a.showToast("error", "Stage failed", err.Error())
		a.refresh()

		return nil
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Selected changes staged", a.inRepo(fmt.Sprintf("%d files", len(paths))))
	a.refresh()

	return nil
}

// unstageSelected removes the multi-select set from the index.
func (a *App) unstageSelected(ctx context.Context) error {
	if a.scmGuard() {
		return nil
	}

	paths := a.selectedList()
	if len(paths) == 0 {
		return nil
	}

	args := append([]string{"restore", "--staged", "--"}, a.repoRels(paths)...)
	if _, err := gitBytes(ctx, a.gitDir(), args...); err != nil {
		a.showToast("error", "Unstage failed", err.Error())
		a.refresh()

		return nil
	}

	a.refreshAfterSCMMutation(ctx)
	a.showToast("success", "Selected changes unstaged", a.inRepo(fmt.Sprintf("%d files", len(paths))))
	a.refresh()

	return nil
}

// openDiscardConfirm shows the discard dialog for one file, the selection,
// or the whole tree.
func (a *App) openDiscardConfirm(kind string, paths []string) {
	if a.scmGuard() {
		return
	}

	unique := make([]string, 0, len(paths))
	seen := map[string]bool{}

	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}

		seen[path] = true

		if _, ok := a.scmChangeFile(path); ok {
			unique = append(unique, path)
		}
	}

	if len(unique) == 0 {
		return
	}

	sort.Strings(unique)

	a.confirmOpen = true
	a.confirmKind = kind
	a.confirmPaths = unique

	switch kind {
	case "discard-selected":
		a.confirmTitle = fmt.Sprintf("Discard %d files?", len(unique))
	case "discard-all":
		a.confirmTitle = fmt.Sprintf("Discard all %d files?", len(unique))
	default:
		a.confirmTitle = "Discard changes?"
	}

	a.confirmTitle = a.inRepo(a.confirmTitle)
	a.confirmMsg = "Do you really want to discard these changes? This cannot be undone."
	a.refresh()
}

// closeConfirm hides the discard dialog without acting.
func (a *App) closeConfirm() {
	a.confirmOpen = false
	a.confirmKind = ""
	a.confirmPaths = nil
	a.confirmTitle = ""
	a.confirmMsg = ""
	a.keymapPendingAction, a.keymapPendingChord, a.keymapPendingOthers = "", "", nil
	a.pendingExcludesScan, a.pendingExcludesSearch = nil, nil
	a.confirmPending = nil
	a.confirmAfter = ""
	a.confirmEvictGroup = 0
	a.confirmEvictPath = ""
	a.confirmEvictPinned = false
	a.confirmBulkGroup = 0
	a.confirmBulkPaths = nil
	a.confirmMerge = false
	a.confirmProceed = nil
	a.extRaw = nil
	a.extCompare = extCompareState{}
	a.refresh()
}

// confirmOK runs the pending confirm action: a workspace replace-all,
// an unsaved save, or the classic discard and settings arms.
func (a *App) confirmOK(ctx context.Context) error {
	if !a.confirmOpen {
		return nil
	}

	if a.confirmKind == confirmKindExternal && a.recovered(a.extPath) {
		return a.recoverCopy(ctx)
	}
	if a.confirmKind == confirmKindReplaceAll {
		a.closeConfirm()

		return a.startReplaceApply(ctx)
	}

	if unsavedKind(a.confirmKind) {
		return a.confirmUnsavedSave(ctx)
	}

	return a.confirmDiscard(ctx)
}

// confirmDiscard runs the pending discard after the dialog confirms.
func (a *App) confirmDiscard(ctx context.Context) error {
	if !a.confirmOpen {
		return nil
	}

	if unsavedKind(a.confirmKind) {
		return nil
	}
	if a.confirmKind == testRunKind || a.confirmKind == testDirtyKind {
		return a.confirmTestRun(ctx, a.confirmKind == testDirtyKind)
	}

	if a.confirmKind == historyCompare || a.confirmKind == historyPurge || a.confirmKind == historyUnsafe {
		return a.confirmHistory(ctx)
	}
	if a.confirmKind == confirmRevertHunk {
		return a.runRevertConfirmed(ctx)
	}

	if a.confirmKind == confirmBranchDelete {
		names := append([]string(nil), a.confirmPaths...)
		a.closeConfirm()

		return a.deleteBranchConfirmed(ctx, names)
	}

	// Enter and the primary button keep the user's text: the safe answer.
	if a.confirmKind == confirmKindExternal {
		return a.externalKeep(ctx)
	}

	if a.confirmKind == confirmKindLSPRename {
		return a.applyLSPRename(ctx)
	}

	// Settings confirms share the dialog: a risky terminal chord or
	// single-letter rebind, and an overbroad excludes edit. The pending
	// state applies before closeConfirm clears it.
	if a.confirmKind == "keymap-risky" {
		a.applyKeymapPending()
		a.closeConfirm()
		a.refresh()

		return nil
	}

	if a.confirmKind == "excludes-overbroad" {
		a.applyPendingExcludes()
		a.closeConfirm()

		return nil
	}

	paths := append([]string(nil), a.confirmPaths...)
	kind := a.confirmKind
	a.closeConfirm()

	switch kind {
	case confirmExplorerDelete:
		return a.deleteExplorerConfirmed(ctx, paths)
	case "discard-selected", "discard-all":
		if err := a.discardPaths(ctx, paths); err != nil {
			return err
		}

		a.showToast("success", "Changes discarded", fmt.Sprintf("%d files", len(paths)))
	default:
		if len(paths) == 0 {
			return nil
		}

		if err := a.discardPaths(ctx, paths); err != nil {
			return err
		}

		a.showToast("success", "Changes discarded", paths[0])
	}

	a.refresh()

	return nil
}

// confirmViewState publishes the discard dialog.
func (a *App) confirmViewState() confirmView {
	if !a.confirmOpen {
		return confirmView{}
	}
	if a.confirmKind == testRunKind || a.confirmKind == testDirtyKind {
		return a.testConfirmView()
	}

	limit := confirmPreviewLimit
	label, hint := "", ""
	if a.confirmKind == confirmKindReplaceAll {
		limit = confirmReplacePreviewLimit
		label, hint = "Replace", "Enter replace · Esc cancel"
	}

	if a.confirmKind == confirmKindLSPRename {
		label, hint = "Rename", "Enter rename · Esc cancel"
	}

	if a.confirmKind == confirmExplorerDelete {
		label, hint = "Delete", "Enter delete · Esc cancel"
	}

	if a.confirmKind == confirmBranchDelete {
		label, hint = "Delete", "Enter delete · Esc cancel"
	}

	if a.confirmKind == confirmRevertHunk {
		label, hint = "Revert", "Enter revert · Esc cancel"
	}

	var compare bool
	var compareRows []compareRow
	var compareNote string

	if a.confirmKind == confirmKindExternal {
		label, hint = "Keep Mine", "Enter keep mine · R reload · Esc decide later"

		if a.extCompare.open {
			compare = true
			compareRows, compareNote = a.extCompare.window()
			hint = "↑ ↓ PgUp PgDn scroll · Enter keep mine · R reload · Esc back"
		}
	}

	if a.confirmKind == historyPurge {
		label, hint = "Clear history", "Enter clear · Esc cancel"
	}
	if a.confirmKind == historyUnsafe {
		label, hint = "Restore anyway", "Enter restore · Esc cancel"
	}
	if a.confirmKind == historyCompare {
		compare = true
		compareRows, compareNote = a.extCompare.window()
		label, hint = "Close", "↑ ↓ scroll · Esc close"
		if a.revisions.restore {
			label, hint = "Restore in editor", "Enter restore · Ctrl+Z undoes · Esc cancel"
		}
	}
	recovery := a.confirmKind == confirmKindExternal && a.recovered(a.extPath)
	if recovery {
		hint = "C compare · P copy · R discard · Enter keep · Esc back"
	}
	files := append([]string(nil), a.confirmPaths...)
	if recovery && len(files) == 1 {
		files[0] = clipPathHead(files[0], 66)
	}
	if len(files) > limit {
		files = files[:limit]
	}

	return confirmView{
		Show:     true,
		Recovery: recovery,
		Kind:     a.confirmKind,
		Title:    a.confirmTitle,
		Message:  a.confirmMsg,
		Files:    files,
		Count:    len(a.confirmPaths),
		OkLabel:  label,
		OkHint:   hint,

		LeftLabel: a.revisions.left, RightLabel: a.revisions.right, Compare: compare,
		CompareRows: compareRows,
		CompareNote: compareNote,
	}
}

// copyCommitMessage copies the subject and body of one commit.
func (a *App) copyCommitMessage(hash string) {
	commit := a.findCommit(hash)
	if commit == nil {
		return
	}

	text := commit.Subject
	if commit.Body != "" {
		text += "\n\n" + commit.Body
	}

	if err := ownframe.Write(text); err != nil {
		a.showToast("error", "Cannot copy message", err.Error())
	} else {
		a.showToast("success", "Message copied", commit.Short)
	}
	a.refresh()
}

// copyCommitID copies the full commit hash.
func (a *App) copyCommitID(hash string) {
	commit := a.findCommit(hash)
	if commit == nil {
		return
	}

	if err := ownframe.Write(commit.Hash); err != nil {
		a.showToast("error", "Cannot copy commit ID", err.Error())
	} else {
		a.showToast("success", "Commit ID copied", commit.Short)
	}
	a.refresh()
}

// forgetSCMDoc drops the open document and dirty state for a path whose
// bytes changed under git, so the next open reads from disk.
func (a *App) forgetSCMDoc(path string) {
	if a.editing && a.editPath() == path {
		a.finishEdit()
	}

	if a.mergeOpen && a.mergePath == path {
		a.leaveMergeMode()
		a.mode = "changes"
	}

	delete(a.docs, path)
	a.setDirty(path, false)
	a.dropParkedUndo(path)
}

// refreshAfterSCMMutation rescans the workspace and reloads the change set
// without announcing the routine refresh toast.
func (a *App) refreshAfterSCMMutation(ctx context.Context) {
	a.invalidateTimeline("")

	if !a.ws.Sample && a.ws.Root != "" {
		if next, delta, err := rescanDiskWorkspace(a.ws.Root, a.ws, a.scanLimit); err == nil {
			a.installRescan(next, delta)
		}
	}

	a.ReloadChanges(ctx, false)
	a.pruneSelected()
}

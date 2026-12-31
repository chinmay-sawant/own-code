package app

import (
	"context"
	"path/filepath"
)

// confirmRevertHunk is the confirm kind of a pending hunk or line revert.
const confirmRevertHunk = "revert-hunk"

// requestRevertHunk asks before reverting a hunk or a block inside it. File
// level discards already confirm; this closes the same gap for the hunk
// button, the line control and the context menu.
func (a *App) requestRevertHunk(ctx context.Context, hunkIdx int, selection ...hunk) error {
	if a.scmGuard() {
		return nil
	}

	path := a.diffPath
	if path == "" {
		return nil
	}

	a.confirmOpen = true
	a.confirmKind = confirmRevertHunk
	a.confirmPaths = []string{filepath.ToSlash(path)}
	a.confirmTitle = a.inRepo("Revert this change?")
	a.confirmMsg = "The change goes back to HEAD in the working tree and the index. Ctrl+Z restores it."
	a.confirmProceed = func(ctx context.Context) error {
		return a.revertHunk(ctx, hunkIdx, selection...)
	}
	a.refresh()

	return nil
}

// runRevertConfirmed runs the pending revert after the dialog confirms.
func (a *App) runRevertConfirmed(ctx context.Context) error {
	proceed := a.confirmProceed
	a.closeConfirm()

	if proceed == nil {
		return nil
	}

	return proceed(ctx)
}

package app

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"

	"github.com/chinmay-sawant/own-code/internal/agentstore"
)

func (a *App) openCodeWorktreeManager() (*openCodeWorktreeManager, error) {
	dir := a.openCodeStateDir()
	if a.openCode.worktrees != nil && a.openCode.worktreesDir == dir {
		return a.openCode.worktrees, nil
	}
	manager, err := newOpenCodeWorktreeManager(dir)
	if err != nil {
		return nil, err
	}
	a.openCode.worktrees, a.openCode.worktreesDir = manager, dir
	return manager, nil
}

func verifyOpenCodeSessionWorktree(ctx context.Context, manager *openCodeWorktreeManager, workspaceRoot string, session agentstore.Session) (bool, string) {
	if session.WorktreeRoot == "" {
		return false, ""
	}
	if session.BaselineCommit == "" {
		return false, "Transcript loaded, but this saved session has no verified proposal baseline."
	}
	if manager == nil {
		return false, "Transcript loaded, but the isolated worktree could not be verified for proposal review."
	}
	if _, err := manager.OpenExisting(ctx, workspaceRoot, session.WorktreeRoot, session.BaselineCommit); err != nil {
		return false, "Transcript loaded, but the isolated worktree could not be verified for proposal review."
	}
	return true, ""
}

// openCodeStateDir is the per-project folder for agent working files
// (proposals, review state, and worktrees the user asks for). It lives inside
// the project, is created on first use, and ignores itself in Git.
func (a *App) openCodeStateDir() string {
	if a.ws == nil || a.ws.Sample || strings.TrimSpace(a.ws.Root) == "" {
		return ""
	}
	return filepath.Join(a.ws.Root, ".own-code")
}

// ensureOpenCodeStateDir creates dir with a .gitignore that hides everything
// in it from the project's Git status.
func ensureOpenCodeStateDir(dir string) error {
	if err := remote.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	ignore := filepath.Join(dir, ".gitignore")
	if _, err := remote.Stat(ignore); err != nil {
		return remote.WriteFile(ignore, []byte("*\n"), 0o644)
	}
	return nil
}

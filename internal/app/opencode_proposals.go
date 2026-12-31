package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"

	"github.com/chinmay-sawant/own-code/internal/agenttools"
)

const openCodeProposalDirectory = "proposals"

// openCodeAgentProposal is one write_file/edit_file/delete_file/move_file proposal awaiting a native
// Accept or Reject. The app keeps its live view in memory, saves metadata and
// hunk state in a private sidecar, and keeps proposed bytes in the private
// per-session proposal directory outside the worktree and checkout.
type openCodeAgentProposal struct {
	ID       string
	Proposal agenttools.Proposal
	Note     string
}

type openCodePanelAgentProposalRow struct {
	ID     string
	Path   string
	Change string
	Diff   string
	Note   string
}

func openCodeAgentProposalID(p agenttools.Proposal) string {
	sum := sha256.Sum256([]byte(p.Path + "\x00" + p.NewHash))
	return "ap-" + hex.EncodeToString(sum[:6])
}

// openCodeProposalDir returns (creating) the private proposal directory for a
// session, outside every worktree and checkout.
func openCodeProposalDir(configDir, sessionID string) (string, error) {
	if strings.TrimSpace(configDir) == "" || sessionID == "" || sessionID != filepath.Base(sessionID) || sessionID == "." || sessionID == ".." {
		return "", errors.New("OpenCode proposal directory is unavailable")
	}
	base, err := filepath.Abs(filepath.Join(configDir, filepath.FromSlash(openCodeProposalDirectory)))
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, sessionID)
	if err := ensurePrivateDirectory(dir); err != nil {
		return "", err
	}
	return remote.EvalSymlinks(dir)
}

// addAgentProposal records a proposal on the UI thread. A newer proposal for
// the same path replaces the older one (it was built on the staged copy).
func (a *App) addAgentProposal(sessionID string, p agenttools.Proposal) {
	if a.openCode.agentProposals == nil {
		a.openCode.agentProposals = map[string][]*openCodeAgentProposal{}
	}
	note := a.recordAgentReview(sessionID, p)
	if err := a.verifyStagedOpenCodeProposal(sessionID, p); err != nil {
		note = appendProposalPersistenceNote(note, "its staged copy could not be saved for restart")
	}
	list := a.openCode.agentProposals[sessionID]
	entry := &openCodeAgentProposal{ID: openCodeAgentProposalID(p), Proposal: p, Note: note}
	for i, e := range list {
		if e.Proposal.Path == p.Path {
			list[i] = entry
			if err := a.persistAgentProposalState(sessionID); err != nil {
				entry.Note = appendProposalPersistenceNote(entry.Note, "its review state could not be saved for restart")
			}
			return
		}
	}
	a.openCode.agentProposals[sessionID] = append(list, entry)
	if err := a.persistAgentProposalState(sessionID); err != nil {
		entry.Note = appendProposalPersistenceNote(entry.Note, "its review state could not be saved for restart")
	}
}

func appendProposalPersistenceNote(note, failure string) string {
	if note == "" {
		return "Proposal is available for this run, but " + failure + "."
	}
	return note + " " + strings.ToUpper(failure[:1]) + failure[1:] + "."
}

func (a *App) agentProposalRows(sessionID string) []openCodePanelAgentProposalRow {
	var rows []openCodePanelAgentProposalRow
	for _, e := range a.openCode.agentProposals[sessionID] {
		change := "Edit"
		switch {
		case e.Proposal.Deleted:
			change = "Delete"
		case e.Proposal.RenamedFrom != "":
			change = "Rename"
		case !e.Proposal.BaselineExists:
			change = "Create"
		}
		rows = append(rows, openCodePanelAgentProposalRow{ID: e.ID, Path: e.Proposal.Path, Change: change, Diff: e.Proposal.Diff, Note: e.Note})
	}
	return rows
}

func (a *App) findAgentProposal(id string) (string, int, *openCodeAgentProposal) {
	sid := a.openCode.selectedSessionID
	for i, e := range a.openCode.agentProposals[sid] {
		if e.ID == id {
			return sid, i, e
		}
	}
	return sid, -1, nil
}

func (a *App) dropAgentProposal(sid string, i int) error {
	list := a.openCode.agentProposals[sid]
	e := list[i]
	a.openCode.agentProposals[sid] = append(list[:i:i], list[i+1:]...)
	a.discardStagedProposal(sid, e.Proposal.Path)
	a.forgetAgentReview(sid, e.Proposal.Path)
	return a.persistAgentProposalState(sid)
}

// discardStagedProposal removes the staged copy so later edits start from the
// real baseline again.
func (a *App) discardStagedProposal(sid, rel string) {
	if a.settingsPath == "" {
		return
	}
	dir, err := openCodeProposalDir(a.openCodeStateDir(), sid)
	if err != nil {
		return
	}
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return
	}
	if st, err := remote.Lstat(filepath.Join(dir, clean)); err == nil && st.Mode().IsRegular() {
		_ = remote.Remove(filepath.Join(dir, clean))
	}
}

func (a *App) rejectOpenCodeProposal(id string) error {
	sid, i, e := a.findAgentProposal(id)
	if e == nil {
		a.openCode.panelStatus = "That proposal is no longer pending."
		a.refresh()
		return nil
	}
	stateErr := a.dropAgentProposal(sid, i)
	a.openCode.panelStatus = "Rejected " + e.Proposal.Path + ". Your checkout was not changed."
	if stateErr != nil {
		a.openCode.panelStatus += " The pending review record could not be cleared for restart."
	}
	a.refresh()
	return nil
}

// dirtyBufferFor reports an open editor buffer with unsaved edits for abs.
func (a *App) dirtyBufferFor(root, rel string) bool {
	want := filepath.Join(root, rel)
	for key, d := range a.dirty {
		if !d {
			continue
		}
		k := filepath.Clean(filepath.FromSlash(key))
		if a.ws != nil && a.ws.composite() {
			// Equal names in other folders are other files.
			if a.agentDirty(key, want) {
				return true
			}
			continue
		}
		if !filepath.IsAbs(k) {
			if a.ws != nil {
				if k == rel || filepath.Join(a.ws.Root, k) == want {
					return true
				}
			}
			k = filepath.Join(root, k)
		}
		if k == want {
			return true
		}
		if real, err := remote.EvalSymlinks(k); err == nil && real == want {
			return true
		}
	}
	return false
}

// userChangesAt reports staged, unstaged, or untracked user state for rel.
func userChangesAt(ctx context.Context, root, rel string) (bool, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := remote.CommandContext(cctx, "git", "-C", root, "status", "--porcelain", "--untracked-files=all", "--", rel)
	hideConsoleWindow(cmd.Cmd)
	out, err := cmd.Output()
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(string(out)) != "", nil
}

// acceptOpenCodeProposal applies one proposal to the user's checkout. It
// refuses (leaving the proposal pending) rather than overwrite anything.
func (a *App) acceptOpenCodeProposal(id string) error {
	sid, i, e := a.findAgentProposal(id)
	fail := func(msg string) error {
		if e != nil {
			e.Note = msg
		}
		a.openCode.panelStatus = msg
		a.refresh()
		return nil
	}
	if e == nil {
		return fail("That proposal is no longer pending.")
	}
	dir, ok := a.agentRoot()
	if !ok {
		return fail(a.agentUnavailable("Open a project folder before accepting a proposal."))
	}
	if a.openCodeRunFor(sid) != nil {
		return fail("Wait for the agent turn to finish before accepting.")
	}
	root, err := canonicalWorkspaceRoot(dir)
	if err != nil {
		return fail("Refused: could not resolve the workspace.")
	}
	// Every path the apply touches gets the same dirty-buffer and Git-state
	// refusals: the target, plus the source of a rename.
	paths := []string{e.Proposal.Path}
	if e.Proposal.RenamedFrom != "" {
		paths = append(paths, e.Proposal.RenamedFrom)
	}
	ctx, cancel := context.WithTimeout(a.openCode.lifeCtx, 15*time.Second)
	defer cancel()
	for _, sp := range paths {
		rel := filepath.FromSlash(sp)
		if a.dirtyBufferFor(root, rel) {
			return fail("Refused: " + sp + " has unsaved edits in an open editor. Save or discard them, then accept again.")
		}
		changed, gerr := userChangesAt(ctx, root, rel)
		if gerr != nil {
			return fail("Refused: could not check Git state for " + sp + ".")
		}
		if changed {
			return fail("Refused: " + sp + " has staged, unstaged, or untracked changes that would be overwritten. They were preserved.")
		}
	}
	var change historyChange
	var newPath string
	if e.Proposal.RenamedFrom != "" {
		if a.ws.historyEligible(a.agentKey(e.Proposal.Path)) {
			change = a.ws.beforeChange(a.agentKey(e.Proposal.RenamedFrom))
			newPath = a.agentKey(e.Proposal.Path)
		}
	} else {
		change = a.ws.beforeChange(a.agentKey(e.Proposal.Path))
	}
	if err := agenttools.ApplyProposal(e.Proposal, root); err != nil {
		switch {
		case errors.Is(err, agenttools.ErrBaselineChanged):
			return fail("Refused: " + e.Proposal.Path + " changed since the proposal was made. Your file was not modified.")
		case errors.Is(err, agenttools.ErrDestExists):
			return fail("Refused: " + e.Proposal.Path + " already exists. Nothing was moved.")
		case errors.Is(err, agenttools.ErrOutside):
			return fail("Refused: " + e.Proposal.Path + " is a symlink or leaves the workspace.")
		}
		return fail("Refused: the proposal could not be applied safely.")
	}
	if e.Proposal.Deleted {
		change.finish("deleted", "")
	} else {
		change.finish("agent proposal", newPath)
	}
	a.dropParkedUndo(a.agentKey(e.Proposal.Path))
	if e.Proposal.RenamedFrom != "" {
		a.dropParkedUndo(a.agentKey(e.Proposal.RenamedFrom))
	}
	stateErr := a.dropAgentProposal(sid, i)
	switch {
	case e.Proposal.Deleted:
		a.forgetExplorerDocs([]string{a.agentKey(e.Proposal.Path)}, nil) // closes any open tab/buffer (never dirty here)
		a.openCode.panelStatus = "Deleted " + e.Proposal.Path + " from your checkout."
		if stateErr != nil {
			a.openCode.panelStatus += " Its review record could not be cleared for restart."
		}
		a.refresh()
		return nil
	case e.Proposal.RenamedFrom != "":
		a.forgetExplorerDocs(nil, map[string]string{a.agentKey(e.Proposal.RenamedFrom): a.agentKey(e.Proposal.Path)})
		a.openCode.panelStatus = "Moved " + e.Proposal.RenamedFrom + " to " + e.Proposal.Path + "."
		if stateErr != nil {
			a.openCode.panelStatus += " Its review record could not be cleared for restart."
		}
		a.refresh()
		return nil
	}
	key := a.agentKey(e.Proposal.Path)
	if doc := a.docs[key]; doc != nil {
		a.docs[key] = a.ws.openDoc(key)
	}
	a.openCode.panelStatus = "Applied " + e.Proposal.Path + " to your checkout."
	if stateErr != nil {
		a.openCode.panelStatus += " Its review record could not be cleared for restart."
	}
	a.refresh()
	return nil
}

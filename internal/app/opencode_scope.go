package app

// Which folder the agent may touch.
//
// A single-folder workspace gives the agent that folder, as before. A
// multi-root workspace gives it nothing until the user picks one folder from
// the command palette, and never more than that one: tools, sessions,
// proposals, worktrees and attached context are all rooted there. Opening a
// workspace, adding a folder or moving the focus grants nothing.
//
// The agent speaks paths relative to its folder; the editor keys buffers by
// workspace path ("<rootID>/<rel>"). agentRel and agentKey translate.

import (
	"path/filepath"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/remote"
)

const paletteCmdOCFolderPrefix = paletteCmdOCActionPrefix + "folder:"

const openCodeChooseFolderStatus = "This workspace has several folders. Run “OpenCode: Use Folder” from the command palette to choose the one the agent may access."

// openCodeFolderGrant is the user's explicit choice in a multi-root
// workspace. It lives only in memory.
type openCodeFolderGrant struct {
	manifest, dir string
	id            multiroot.RootID
}

// agentRoot is the only folder the agent may work in. A grant whose folder
// was removed, moved or became unreadable is dropped and its runs stopped.
func (a *App) agentRoot() (string, bool) {
	if a == nil || a.ws == nil || a.ws.Sample || strings.TrimSpace(a.ws.Root) == "" {
		return "", false
	}
	if !a.ws.composite() {
		return a.ws.Root, true
	}
	g := a.openCode.folder
	if g.id == "" {
		return "", false
	}
	r, ok := a.ws.multi.reg.Root(g.id)
	if g.manifest != a.ws.Root || !ok || r.Dir != g.dir || r.Duplicate != "" || a.ws.multi.unavailable[g.id] != "" {
		a.openCode.folder = openCodeFolderGrant{}
		a.cancelAllOpenCodeRuns()
		return "", false
	}
	return r.Dir, true
}

// agentUnavailable says why agentRoot refused.
func (a *App) agentUnavailable(single string) string {
	if a.ws != nil && a.ws.composite() {
		return openCodeChooseFolderStatus
	}
	return single
}

// agentRel is the agent's name for a workspace path. ok is false for a file
// outside the agent's folder, so it is never read or attached.
func (a *App) agentRel(path string) (string, bool) {
	root, ok := a.agentRoot()
	if !ok || path == "" {
		return "", false
	}
	if !a.ws.composite() {
		return path, true
	}
	abs := a.ws.Abs(path)
	if abs == "" {
		return "", false
	}
	rel, err := relWorkspacePath(root, abs)
	rel = filepath.ToSlash(rel)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return "", false
	}
	return rel, true
}

// agentKey is the workspace path of an agent path, the key of open buffers,
// tabs and undo. Equal file names in other folders get other keys.
func (a *App) agentKey(rel string) string {
	root, ok := a.agentRoot()
	if !ok || !a.ws.composite() || rel == "" {
		return rel
	}
	if path, ok := a.ws.PathFor(joinWorkspacePath(root, rel)); ok {
		return path
	}
	return multiroot.FileRef{Root: a.openCode.folder.id, Path: filepath.ToSlash(rel)}.String()
}

// agentIgnored is the ignored-path set keyed the way the agent's folder sees
// it, so each folder keeps its own ignore rules.
func (a *App) agentIgnored() map[string]bool {
	out := make(map[string]bool, len(a.ws.ignored))
	prefix := ""
	if _, ok := a.agentRoot(); ok && a.ws.composite() {
		prefix = string(a.openCode.folder.id) + "/"
	}
	for path, v := range a.ws.ignored {
		if rel, ok := strings.CutPrefix(path, prefix); ok {
			out[rel] = v
		}
	}
	return out
}

// agentProblems lists the Problems inside the agent's folder, with its paths.
func (a *App) agentProblems() []lspProblem {
	if a.lspm == nil {
		return nil
	}
	a.lspm.rebuildProblems()
	var out []lspProblem
	for _, p := range a.lspm.problems {
		if rel, ok := a.agentRel(p.Path); ok {
			p.Path = rel
			out = append(out, p)
		}
	}
	return out
}

// agentDirty reports whether the buffer keyed key holds the file at want.
func (a *App) agentDirty(key, want string) bool {
	disk := a.ws.Abs(key)
	if disk == "" {
		return false
	}
	if disk == want {
		return true
	}
	if path, ok := a.ws.PathFor(want); ok && path == key {
		return true
	}
	real, err := remote.EvalSymlinks(disk)
	if err != nil {
		return false
	}
	target, err := remote.EvalSymlinks(want)
	return err == nil && real == target
}

// agentFolderRows offers each readable folder of a multi-root workspace.
func (a *App) agentFolderRows() []paletteRow {
	if a.ws == nil || !a.ws.composite() {
		return nil
	}
	var rows []paletteRow
	for _, r := range a.ws.Roots() {
		if r.Err != "" {
			continue
		}
		rows = append(rows, paletteRow{
			Cmd:  paletteCmdOCFolderPrefix + string(r.ID),
			Name: "OpenCode: Use Folder — " + r.Name,
			Dir:  "Let the agent read " + r.Dir + " and propose changes there",
		})
	}
	return rows
}

// grantAgentFolder moves the agent to one folder. Everything shown for the
// previous folder is cleared; a running turn must be stopped first.
func (a *App) grantAgentFolder(id multiroot.RootID) bool {
	if a.ws == nil || !a.ws.composite() {
		return false
	}
	r, ok := a.ws.multi.reg.Root(id)
	if !ok || r.Duplicate != "" || a.ws.multi.unavailable[id] != "" {
		a.openCode.panelStatus = "That folder is not available."
		return false
	}
	if len(a.openCode.runs) > 0 {
		a.openCode.panelStatus = "Stop the running turn before changing the agent's folder."
		return false
	}
	a.cancelOpenCodeOperation()
	a.openCode.token++
	a.openCode.operation = openCodeOperationNone
	a.openCode.folder = openCodeFolderGrant{manifest: a.ws.Root, dir: r.Dir, id: id}
	a.openCode.sessions = nil
	a.openCode.selectedSessionID, a.openCode.pendingSelect = "", ""
	a.openCode.messages, a.openCode.proposals = nil, nil
	a.openCode.pendingSwitch = nil
	a.openCode.reviewable = false
	a.openCode.retryText, a.openCode.pendingPrompt = "", ""
	a.openCode.composer.chips = nil
	a.openCode.panelStatus = "The agent can now access " + r.Name + " (" + r.Dir + ") only."
	return true
}

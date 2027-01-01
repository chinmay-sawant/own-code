package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// File drawer geometry, kept next to window-control.css so the recent flyout lands
// beside the toggle row the way a submenu does.
const (
	fileDrawerLeft = 14
	fileDrawerW    = 280
	fileFlyoutGap  = 8
	fileFlyW       = 260
	fileDrawerPad  = 6
	fileItemH      = 30
)

// recentFlyoutX puts the recent flyout just right of the file drawer. The
// flyout is absolutely positioned inside the drawer, so this is relative
// to the drawer box.
func (a *App) recentFlyoutX() int {
	return a.zx(fileDrawerW) + a.zx(fileFlyoutGap)
}

// recentFlyoutY aligns the flyout with the third File menu row.
func (a *App) recentFlyoutY() int {
	return a.zx(fileDrawerPad) + 2*a.zx(fileItemH)
}

// recentRootRows lists recently opened project roots with the active one marked.
func (a *App) recentRootRows() []recentRootRow {
	rows := make([]recentRootRow, 0, len(a.recentRoots))
	labelWidth := fileFlyW - 2*fileDrawerPad - 2*10 - 2
	fontSize := 11 * a.baseFontSize() / defaultFontSize
	budget := max(3, int(float64(labelWidth)/fontSize))

	for _, root := range a.recentRoots {
		name := []rune(recentName(root))
		label := string(name)
		if len(name) > budget {
			tail := (budget - 1) / 2
			label = string(name[:budget-1-tail]) + "…" + string(name[len(name)-tail:])
		}
		rows = append(rows, recentRootRow{
			Path:   root,
			Name:   label,
			Active: root == a.ws.Root || (root == "sample" && a.ws.Sample),
		})
	}

	return rows
}

// newWindowArgs builds the child process arguments for the current project.
// Sample workspaces reopen as the sample; disk roots reopen by absolute path.
func (a *App) newWindowArgs(exe string) []string {
	if a.ws.Sample {
		return []string{exe, "-root", ""}
	}

	root := a.ws.Root
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}

	return []string{exe, "-root", root}
}

// openNewWindow launches a second Code Review process on the same project.
// A new process keeps each window isolated: one crash or busy scan cannot
// freeze the other, and each keeps its own session and watcher. It costs
// more memory and a fresh scan on startup.
func (a *App) openNewWindow() error {
	exe, err := os.Executable()
	if err != nil {
		a.showToast("error", "New window failed", err.Error())
		a.refresh()

		return nil
	}

	args := a.newWindowArgs(exe)
	proc, err := os.StartProcess(exe, args, &os.ProcAttr{
		Files: []*os.File{os.Stdin, os.Stdout, os.Stderr},
	})
	if err != nil {
		a.showToast("error", "New window failed", err.Error())
		a.refresh()

		return nil
	}

	_ = proc.Release()
	a.showToast("success", "New window", "Opened "+a.ws.Root+" in a new process.")
	a.refresh()

	return nil
}

// resetLayout closes secondary UI and restores the default explorer layout.
func (a *App) resetLayout() {
	a.tabs = nil
	a.tabs2 = nil
	a.active = 0
	a.active2 = 0
	a.split = false
	a.splitAxis = splitAxisHorizontal
	a.paneCount = 0
	a.splitRowRatio = defaultSplitRatio
	a.groups = nil
	a.ensureGroupSlots(2)
	a.focusGroup = 0
	a.tabScroll = [2]map[string]int{{}, {}}
	a.scrollXGrp = [2]int{}
	a.splitDrag = splitDividerDrag{}
	a.details = false
	a.filter = ""
	a.findOpen = false
	a.paletteOpen = false
	a.branchOpen = false
	a.searchOpen = false
	a.settingsOpen = false
	a.projectOpen = false
	a.recentOpen = false
	a.fileMenu = false
	a.browseOpen = false
	a.browseRoot = ""
	a.browseFilter = ""
	a.browseDrag = false
	a.browseDragScale = 0
	a.fileAlert = ""
	a.scrollY = 0
	a.scrollGroup = [2]int{}
	a.openInitial()
	a.resetScroll()
	a.showToast("success", "Layout reset", "Tabs and panes are back to defaults.")
	a.refresh()
}

// switchProject rescans a new root and reopens the default file.
func (a *App) switchProject(ctx context.Context, root string) error {
	if blockedProjectRoot(root) {
		a.fileAlert = "Drive roots can't be opened as projects. Pick a folder inside it."
		a.refresh()

		return nil
	}
	if a.ensureSSHHost(root) {
		return nil
	}

	var (
		ws  *workspace
		err error
	)

	if trimmed := strings.TrimSpace(root); trimmed == "" || trimmed == "sample" {
		ws, err = loadSampleWorkspace()
	} else if a.scanLimit > 0 && a.scanLimit != MaxWorkspaceFiles {
		ws, err = loadDiskWorkspaceWithLimit(root, a.scanLimit)
	} else {
		ws, err = loadDiskWorkspaceLazy(root)
	}
	if err != nil {
		a.showToast("error", "Project not opened", err.Error())
		a.refresh()

		return nil
	}

	sessionsEnabled := a.sessionPath != ""
	a.persistSession()
	a.flushUndo()
	if !a.stopRecovery() {
		return nil
	}
	a.cancelAutoSave()
	a.edit, a.editing = nil, false
	a.editUndo, a.editRedo = nil, nil
	a.undoPark, a.undoLoad = undoPark{}, nil
	a.diskBase, a.extPrompted = nil, nil
	if a.extTimer != nil {
		a.extTimer.Stop()
	}
	a.extResults, a.extBusy = nil, false
	a.closeConfirm()
	// OpenCode work is scoped to a workspace. Retire pending network replies
	// and clear the previous workspace's session state before publishing ws.
	a.cancelOpenCodeOperation()
	a.cancelAllOpenCodeRuns()
	a.openCode.retryText = ""
	a.openCode.token++
	a.openCode.operation = openCodeOperationNone
	a.openCode.sessions = nil
	a.openCode.selectedSessionID = ""
	a.openCode.messages = nil
	a.openCode.panelStatus = ""

	a.StopWatcher()
	a.stopDirLoader()
	a.lspReset()
	a.resetTests()
	if !a.multiLife.converting {
		a.closeTerminalSessions()
	}
	a.multiLife.away = [2][]string{}
	a.revisions = revisionBrowser{}
	a.resetPalette()
	a.ws = ws
	a.docs = map[string]*fileDoc{}
	a.dirty = map[string]bool{}
	a.folders = map[string]bool{}
	for _, id := range ws.openRootIDs() {
		a.folders[id] = true
	}
	a.tabs = nil
	a.tabs2 = nil
	a.active = 0
	a.active2 = 0
	a.split = false
	a.splitAxis = splitAxisHorizontal
	a.paneCount = 0
	a.splitRowRatio = defaultSplitRatio
	a.groups = nil
	a.ensureGroupSlots(2)
	a.focusGroup = 0
	a.tabScroll = [2]map[string]int{{}, {}}
	a.scrollXGrp = [2]int{}
	a.splitDrag = splitDividerDrag{}
	a.details = false
	a.filter = ""
	a.fileMenu = false
	a.projectOpen = false
	a.recentOpen = false
	a.projectQuery = ""
	a.fileAlert = ""
	a.revertUndo = nil
	a.revertRedo = nil
	a.recentRoots = rememberRecentProject(a.recentRoots, ws.Root)
	saveRecentProjects(a.recentRoots)

	// The patch worker closes over its root, so a switch must retire it:
	// otherwise commit patches keep running git in the previous project and
	// the pane spins on "Loading" (or reports the wrong repo's error).
	// Commit, history, and branch state belong to the old root too.
	if a.patchLoader != nil {
		a.patchLoader.Close()
		a.patchLoader = nil
	}
	// The blame worker closes over its root too; blame lines belong to the
	// old project, so the toggle resets with the switch.
	if a.blameLoader != nil {
		a.blameLoader.Close()
		a.blameLoader = nil
	}
	a.blameOn = false
	a.blameCache = map[string]blameEntry{}
	a.blamePending = map[string]bool{}
	if !ws.Sample {
		a.patchLoader = NewCommitPatchLoader(ws.Root, maxCommitPatchCache)
		a.blameLoader = NewBlameLoader(ws.Root)
	}
	a.commitDetails = map[string]*changedFile{}
	a.commitKeys = nil
	a.commitErrors = map[string]string{}
	a.commitOpen = ""
	a.commitFile = ""
	a.commitRows = nil
	a.commitPreview = nil
	a.firstChangePending = ""
	a.diffSource = "working"
	a.diffPath = ""
	a.diffRows = nil
	a.branchChanges = changeSet{}
	a.branchPath = ""
	a.commits = commitLog{}
	a.branches = nil
	a.headBranch = ""
	a.historyRef = ""
	a.historyLabel = ""
	a.branchLogs = newBranchLogCache(branchLogLimit)
	a.historyLimit = maxCommits
	a.historyDone = false
	a.historyToken++
	a.historyScroll = historyScroll{Limit: maxCommits}
	a.hoverCommit = ""
	a.branchOpen = false
	a.branchQuery = ""

	if ws.Sample {
		a.changes = sampleChangeSet()
		a.useSampleHistory()
	} else {
		a.changes = changeSet{Note: "Open Source Control to read the working tree."}
	}

	a.statuses = statusMap(a.changes)
	a.syncFileNav()
	a.selectFirstDiff()
	a.openInitial()
	a.resetScroll()
	a.mcpApply() // restarts MCP servers in the new folder
	a.sessionPath, _ = defaultSessionPath(ws.Root)
	a.sessionReady = false
	a.sessionLast = ""
	// Global settings roam across projects: theme, font, zoom, keymap, and
	// excludes stay live while the per-workspace session resets. The fresh
	// workspace refilters with the live excludes.
	a.applyScanExcludesToWorkspace()
	_ = a.page.SetTheme(a.activeThemeCSS())
	a.dirLoads = map[string]int{}
	a.dirLoadNote = ""
	a.paletteBusy = false
	a.paletteNote = ""
	a.startDirLoader()
	if sessionsEnabled {
		a.enableFileHistory()
		a.enablePersistUndo()
		// A workspace reopens with its saved layout.
		if ws.composite() {
			a.restoreSession(a.sessionPath)
		}
		a.enableRecovery()
	}
	a.refresh()

	if err := a.StartWatcher(ctx); err != nil {
		a.setWatchError(err)
		a.refresh()
	}

	// Load the new root's working tree and history right away so the Source
	// Control rail never shows the previous project's commits (or an empty
	// rail) until the watcher happens to fire.
	a.ReloadChanges(ctx, false)
	if a.openCode.panelOpen && a.anyOpenCodeConnected() && !ws.Sample {
		_ = a.loadOpenCodeSessions()
	}

	return nil
}

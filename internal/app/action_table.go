package app

import (
	"context"
	"maps"
	"sort"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/codereview"
	"github.com/chinmay-sawant/ownframe"

	"github.com/chinmay-sawant/own-code/internal/testexplorer"
)

// actionSpec declares one catalog or editor command handler in the central
// action registry.
type actionSpec struct {
	ID         string
	AllowFocus func(a *App, focusID string) bool
	Guard      func(a *App) bool
	Handler    func(a *App, ctx context.Context) error
	Redraw     bool
}

// keyStage identifies when in onKeyDown a keybinding table is evaluated.
type keyStage uint8

const (
	keyStagePreTerminal keyStage = iota
	keyStagePostTerminal
	keyStagePreEdit
	keyStageNormalPreLSP
	keyStageNormalCtrl
	keyStagePlain
)

// keyMod constrains ctrl/shift modifier state for a keyBindingSpec.
type keyMod uint8

const (
	keyModAny keyMod = iota
	keyModCtrl
	keyModCtrlNoShift
	keyModCtrlShift
	keyModShiftNoCtrl
)

// keyBindingSpec declares one chord or single-key binding in a dispatch stage.
type keyBindingSpec struct {
	Keys             []string
	Mod              keyMod
	CatalogAction    string
	ActionID         string
	Guard            func(a *App, key string) bool
	ConsumeIfBlocked bool
	Run              func(a *App, ctx context.Context, key string) error
}

// clickActionSpec declares one exact box.Action handler for onClick. If
// KeepFocus is false, onClick clears focus to "" after running Handler.
type clickActionSpec struct {
	KeepFocus bool
	Handler   func(a *App, ctx context.Context, box ownframe.Box) error
}

// clickPrefixSpec declares one prefix-matched box.Action handler for onClick.
type clickPrefixSpec struct {
	Prefix    string
	KeepFocus bool
	Handler   func(a *App, ctx context.Context, box ownframe.Box, suffix string) error
}

var (
	actionRegistry      = buildActionRegistry()
	keyStageTables      = buildKeyStageTables()
	exactClickActionMap = buildExactClickActions()
	prefixClickActions  = buildPrefixClickActions()
)

func allowNonTextInputFocus(_ *App, focusID string) bool {
	switch focusID {
	case "filter", "palette", "find", "find-replace", "branch-filter",
		"workspace-search", "workspace-replace", "project-path",
		"drawer-path", "browse-filter", "editor", "edit-surface", "test-filter":
		return false
	default:
		return true
	}
}

func guardNotOpenCodeTextFocus(a *App, _ string) bool {
	return a.page == nil || !isOpenCodeTextFocus(a.page.Form().FocusID())
}

// guardDefaultChord yields to a dialog, and to another action the user bound
// to the same chord before this default existed.
func guardDefaultChord(action string) func(a *App, key string) bool {
	return func(a *App, key string) bool {
		if a.confirmOpen || a.commitDialogOpen {
			return false
		}
		chord := chordFromEvent(a.ctrl, a.shift, key)
		for other := range a.keymapDiffs() {
			if other != action && a.keymapChord(other) == chord {
				return false
			}
		}

		return guardNotOpenCodeTextFocus(a, key)
	}
}

func buildActionRegistry() map[string]actionSpec {
	specs := []actionSpec{
		{ID: "new-window", Handler: func(a *App, _ context.Context) error { return a.openNewWindow() }},
		{ID: "select-project", Handler: func(a *App, ctx context.Context) error { return a.openFolderBrowser(ctx) }},
		{ID: "zoom-in", Handler: func(a *App, ctx context.Context) error { return a.zoomIn(ctx) }},
		{ID: "zoom-out", Handler: func(a *App, ctx context.Context) error { return a.zoomOut(ctx) }},
		{ID: "zoom-reset", Handler: func(a *App, ctx context.Context) error { return a.resetZoom(ctx) }},
		{ID: "toggle-terminal", Handler: func(a *App, ctx context.Context) error { a.toggleTerminal(ctx); return nil }, Redraw: true},
		{ID: "quick-open", Handler: func(a *App, ctx context.Context) error { return a.openPalette(ctx) }},
		{ID: "find-in-file", Handler: func(a *App, ctx context.Context) error { return a.openFind(ctx) }},
		{ID: "replace-in-file", Handler: func(a *App, ctx context.Context) error { return a.openReplace(ctx) }},
		{ID: "find-in-selection", Handler: func(a *App, _ context.Context) error { a.toggleFindInSelection(); return nil }, Redraw: true},
		{ID: "workspace-search", Handler: func(a *App, ctx context.Context) error { return a.openWorkspaceSearch(ctx) }},
		{ID: "workspace-replace", Handler: func(a *App, ctx context.Context) error { return a.openWorkspaceReplace(ctx) }},
		{ID: "save-file", Handler: func(a *App, _ context.Context) error { a.saveDirtyActive(); return nil }, Redraw: true},
		{ID: "toggle-edit", Handler: func(a *App, _ context.Context) error { a.toggleEdit(); return nil }, Redraw: true},
		{ID: "toggle-split", Handler: func(a *App, _ context.Context) error { a.toggleSplit(); return nil }, Redraw: true},
		{ID: "split-axis-toggle", Handler: func(a *App, _ context.Context) error { a.toggleSplitAxis(); return nil }, Redraw: true},
		{ID: "split-axis-cycle", Handler: func(a *App, _ context.Context) error { a.cycleSplitAxis(); return nil }, Redraw: true},
		{ID: "split-horizontal", Handler: func(a *App, _ context.Context) error { a.setSplitAxis(splitAxisHorizontal); return nil }, Redraw: true},
		{ID: "split-vertical", Handler: func(a *App, _ context.Context) error { a.setSplitAxis(splitAxisVertical); return nil }, Redraw: true},
		{ID: "split-grid", Handler: func(a *App, _ context.Context) error { a.setSplitAxis(splitAxisGrid); return nil }, Redraw: true},
		{ID: actionSwapEditors, Handler: func(a *App, _ context.Context) error { a.swapSplitGroups(); return nil }, Redraw: true},
		{ID: actionToggleLineNumbers, Handler: func(a *App, _ context.Context) error { a.toggleLineNumbers(); return nil }, Redraw: true},
		{ID: actionToggleWhitespace, Handler: func(a *App, _ context.Context) error { a.toggleWhitespace(); return nil }, Redraw: true},
		{ID: "focus-left", Handler: func(a *App, _ context.Context) error { a.setFocusGroup(0); return nil }, Redraw: true},
		{ID: "focus-right", Handler: func(a *App, _ context.Context) error { a.setFocusGroup(1); return nil }, Redraw: true},
		{ID: "cycle-pane", Handler: func(a *App, _ context.Context) error { a.cycleFocusGroup(); return nil }, Redraw: true},
		{ID: "previous-file", Handler: func(a *App, ctx context.Context) error { return a.switchToPreviousFile(ctx) }},
		{ID: "goto-definition", Handler: func(a *App, ctx context.Context) error { return a.gotoDefinitionAtCaret(ctx) }},
		{ID: "goto-line", Handler: func(a *App, ctx context.Context) error { return a.openGotoPalette(ctx) }},
		{ID: "open-symbols", Handler: func(a *App, ctx context.Context) error { return a.openSymbolPalette(ctx) }},
		{ID: "bracket-match", Handler: func(a *App, ctx context.Context) error { return a.runBracketMatchAction(ctx) }},
		{ID: "line-comment", Handler: func(a *App, ctx context.Context) error { return a.toggleLineComment(ctx) }},
		{ID: "add-cursor-above", Handler: func(a *App, ctx context.Context) error { return a.addCursorAbove(ctx) }},
		{ID: "add-cursor-below", Handler: func(a *App, ctx context.Context) error { return a.addCursorBelow(ctx) }},
		{ID: "add-next-occurrence", Handler: func(a *App, ctx context.Context) error { return a.addNextOccurrence(ctx) }},
		{ID: "select-all-occurrences", Handler: func(a *App, ctx context.Context) error { return a.selectAllOccurrences(ctx) }},
		{ID: "reopen-closed-tab", Handler: func(a *App, _ context.Context) error { return a.runReopenClosedTabAction() }, Redraw: true},
		{ID: "pin-tab", Handler: func(a *App, _ context.Context) error { return a.runPinFocusedTabAction() }, Redraw: true},
		{ID: "toggle-preview", Handler: func(a *App, _ context.Context) error { a.togglePreview(); return nil }, Redraw: true},
		{ID: "toggle-preview-key", Handler: func(a *App, _ context.Context) error { a.togglePreview(); return nil }, Redraw: true},
		{
			ID: "paste-explorer",
			Handler: func(a *App, ctx context.Context) error {
				if a.pasteTargetReady() {
					return a.pasteFromClipboard(ctx)
				}
				return a.page.Redraw(ctx)
			},
		},
		{
			ID: "copy-path",
			Handler: func(a *App, ctx context.Context) error {
				if a.explorerCopyReady() {
					if done, err := a.copyExplorerSelection(ctx, false); done {
						return err
					}
				}
				return a.page.Redraw(ctx)
			},
		},
		{
			ID: "cut-path",
			Handler: func(a *App, ctx context.Context) error {
				if a.explorerCopyReady() {
					if done, err := a.copyExplorerSelection(ctx, true); done {
						return err
					}
				}
				return a.page.Redraw(ctx)
			},
		},
		{
			ID:         "select-all-files",
			AllowFocus: allowNonTextInputFocus,
			Handler: func(a *App, _ context.Context) error {
				if a.mode == "changes" && !a.confirmOpen {
					a.selectAllFiles()
					a.refresh()
				}
				return nil
			},
			Redraw: true,
		},
		{ID: "line-card", Handler: func(a *App, _ context.Context) error { a.showInlineCardAtCurrent(); return nil }, Redraw: true},
		{ID: actionMoveLineUp, Handler: func(a *App, ctx context.Context) error { return a.runLineOp(ctx, actionMoveLineUp) }},
		{ID: actionMoveLineDown, Handler: func(a *App, ctx context.Context) error { return a.runLineOp(ctx, actionMoveLineDown) }},
		{ID: actionDuplicateLn, Handler: func(a *App, ctx context.Context) error { return a.runLineOp(ctx, actionDuplicateLn) }},
		{ID: actionDeleteLine, Handler: func(a *App, ctx context.Context) error { return a.runLineOp(ctx, actionDeleteLine) }},
		{ID: actionJoinLines, Handler: func(a *App, ctx context.Context) error { return a.runLineOp(ctx, actionJoinLines) }},
		{ID: "mode-explorer", Handler: func(a *App, ctx context.Context) error { a.setMode(ctx, "explorer"); return nil }, Redraw: true},
		{ID: "mode-changes", Handler: func(a *App, ctx context.Context) error { a.setMode(ctx, "changes"); return nil }, Redraw: true},
		{ID: "toggle-details", Handler: func(a *App, _ context.Context) error { a.toggleDetails(); return nil }, Redraw: true},
		{ID: "focus-filter", Handler: func(a *App, ctx context.Context) error { return a.focusFilter(ctx) }},
		{
			ID: "close-tab",
			Handler: func(a *App, ctx context.Context) error {
				switch a.mode {
				case "changes":
					a.closeWorkingTree(ctx)
				case "merge":
					a.requestCloseMergeEditor()
				default:
					group := a.activeGroup()
					a.requestCloseTabIn(group, a.groupActive(group))
				}
				return nil
			},
			Redraw: true,
		},
		{ID: "toggle-wrap", Handler: func(a *App, _ context.Context) error { a.toggleWrap(); return nil }, Redraw: true},
		{ID: "toggle-blame", Handler: func(a *App, _ context.Context) error { a.toggleBlame(); return nil }, Redraw: true},
		{ID: "toggle-sticky", Handler: func(a *App, _ context.Context) error { a.toggleStickyScroll(); return nil }, Redraw: true},
		{
			ID: "reload-file",
			Handler: func(a *App, ctx context.Context) error {
				if a.mode == "changes" {
					a.requestAsyncReloadChanges(ctx, true)
				} else {
					a.reloadActive(ctx)
				}
				return nil
			},
			Redraw: true,
		},
		{
			ID: "hunk-next",
			Handler: func(a *App, _ context.Context) error {
				if a.mode == "changes" {
					a.jumpHunk(1)
				}
				return nil
			},
			Redraw: true,
		},
		{
			ID: "hunk-prev",
			Handler: func(a *App, _ context.Context) error {
				if a.mode == "changes" {
					a.jumpHunk(-1)
				}
				return nil
			},
			Redraw: true,
		},
		{
			ID: "stage-hunk",
			Handler: func(a *App, ctx context.Context) error {
				if a.mode == "changes" {
					return a.stageHunkAtCursor(ctx)
				}
				return nil
			},
			Redraw: true,
		},
		{ID: actionAgentChat, Handler: func(a *App, ctx context.Context) error { return a.toggleAgentChat(ctx) }},
		{ID: "history-back", Handler: func(a *App, _ context.Context) error { a.goNavBack(); return nil }, Redraw: true},
		{ID: "history-forward", Handler: func(a *App, _ context.Context) error { a.goNavForward(); return nil }, Redraw: true},
		{ID: "devtools", Handler: func(a *App, _ context.Context) error { a.toggleDevToolsWithToast(); return nil }, Redraw: true},
		{ID: "devtools-alt", Handler: func(a *App, _ context.Context) error { a.toggleDevToolsWithToast(); return nil }, Redraw: true},
	}

	reg := make(map[string]actionSpec, len(specs))
	for _, s := range specs {
		reg[s.ID] = s
	}
	return reg
}

// lookupActionSpec returns the registered actionSpec for id, if any.
func lookupActionSpec(id string) (actionSpec, bool) {
	spec, ok := actionRegistry[id]
	return spec, ok
}

// registeredActionIDs returns all action IDs registered in actionRegistry, sorted.
func registeredActionIDs() []string {
	ids := make([]string, 0, len(actionRegistry))
	for id := range actionRegistry {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// executeCatalogAction runs a registered action by ID through actionRegistry.
// Returns (true, err) if the action ID is known, or (false, nil) otherwise.
func (a *App) executeCatalogAction(ctx context.Context, id string) (bool, error) {
	spec, ok := lookupActionSpec(id)
	if !ok {
		return false, nil
	}
	if spec.AllowFocus != nil && a.page != nil && !spec.AllowFocus(a, a.page.Form().FocusID()) {
		return true, nil
	}
	if spec.Guard != nil && !spec.Guard(a) {
		return true, nil
	}
	if err := spec.Handler(a, ctx); err != nil {
		return true, err
	}
	if spec.Redraw && a.page != nil {
		return true, a.page.Redraw(ctx)
	}
	return true, nil
}

func (a *App) toggleDevToolsWithToast() {
	a.showToast("info", "Developer tools", devMessage(!a.devOn))
	a.SetDevTools(!a.devOn)
}

func (a *App) runBracketMatchAction(ctx context.Context) error {
	if !a.editing || a.edit == nil {
		a.showToast("info", "Bracket match", "Press Ctrl+E to edit, then Ctrl+M jumps to the matching bracket.")
		a.refresh()
		return a.page.Redraw(ctx)
	}
	return a.jumpToBracket(ctx, a.shift)
}

func (a *App) runReopenClosedTabAction() error {
	if !a.pinKeyReady() {
		return nil
	}
	a.reopenClosedTab()
	return nil
}

func (a *App) runPinFocusedTabAction() error {
	if !a.pinKeyReady() {
		return nil
	}
	a.togglePinFocused()
	return nil
}

func buildKeyStageTables() map[keyStage][]keyBindingSpec {
	return map[keyStage][]keyBindingSpec{
		keyStagePreTerminal: {
			{Keys: []string{"equal", "kpadd"}, Mod: keyModCtrl, CatalogAction: "zoom-in", ActionID: "zoom-in", ConsumeIfBlocked: true},
			{Keys: []string{"minus", "kpsubtract"}, Mod: keyModCtrl, CatalogAction: "zoom-out", ActionID: "zoom-out", ConsumeIfBlocked: true},
			{Keys: []string{"0", "kp0"}, Mod: keyModCtrl, CatalogAction: "zoom-reset", ActionID: "zoom-reset", ConsumeIfBlocked: true},
			{Keys: []string{"backquote", "grave", "`"}, Mod: keyModCtrlNoShift, CatalogAction: "toggle-terminal", ActionID: "toggle-terminal"},
			{Keys: []string{"1", "kp1"}, Mod: keyModCtrlNoShift, CatalogAction: "focus-left", ActionID: "focus-left"},
			{Keys: []string{"2", "kp2"}, Mod: keyModCtrlNoShift, CatalogAction: "focus-right", ActionID: "focus-right"},
		},
		keyStagePostTerminal: {
			{Keys: []string{"alt+arrowleft"}, Mod: keyModAny, CatalogAction: "history-back", ActionID: "history-back"},
			{Keys: []string{"alt+arrowright"}, Mod: keyModAny, CatalogAction: "history-forward", ActionID: "history-forward"},
			{
				Keys:          []string{"f6"},
				Mod:           keyModAny,
				CatalogAction: "cycle-pane",
				ActionID:      "cycle-pane",
				Guard:         func(a *App, _ string) bool { return a.split && a.mode == "explorer" },
			},
		},
		keyStagePreEdit: {
			{Keys: []string{"i"}, Mod: keyModCtrlNoShift, CatalogAction: "line-card", ActionID: "line-card"},
			{
				Keys:          []string{"tab"},
				Mod:           keyModCtrl,
				CatalogAction: "previous-file",
				Run: func(a *App, ctx context.Context, _ string) error {
					if a.paletteOpen && a.paletteMode == paletteModeRecent {
						delta := 1
						if a.shift {
							delta = -1
						}
						a.cycleRecentPalette(delta)
						return a.page.Redraw(ctx)
					}
					return a.openRecentPalette(ctx)
				},
			},
			{Keys: []string{"l"}, Mod: keyModCtrlShift, CatalogAction: actionAgentChat, ActionID: actionAgentChat},
			{Keys: []string{"backslash"}, Mod: keyModCtrlShift, CatalogAction: actionSwapEditors, Guard: guardNotOpenCodeTextFocus, ActionID: actionSwapEditors},
			{Keys: []string{"n"}, Mod: keyModCtrlShift, CatalogAction: actionToggleLineNumbers, Guard: guardNotOpenCodeTextFocus, ActionID: actionToggleLineNumbers},
			{Keys: []string{"b"}, Mod: keyModCtrlShift, CatalogAction: actionToggleWhitespace, Guard: guardNotOpenCodeTextFocus, ActionID: actionToggleWhitespace},
			{Keys: []string{"n"}, Mod: keyModCtrlNoShift, CatalogAction: "new-window", Guard: guardDefaultChord("new-window"), ActionID: "new-window"},
			{Keys: []string{"o"}, Mod: keyModCtrlNoShift, CatalogAction: "select-project", Guard: guardDefaultChord("select-project"), ActionID: "select-project"},
		},
		keyStageNormalPreLSP: {
			{
				Keys:          []string{"a"},
				Mod:           keyModCtrlNoShift,
				CatalogAction: "select-all-files",
				Run: func(a *App, ctx context.Context, _ string) error {
					if a.mode == "changes" && !a.confirmOpen && allowNonTextInputFocus(a, a.page.Form().FocusID()) {
						a.selectAllFiles()
						a.refresh()
						return a.page.Redraw(ctx)
					}
					return nil
				},
			},
			{Keys: []string{"p"}, Mod: keyModCtrl, CatalogAction: "quick-open", ActionID: "quick-open"},
			{Keys: []string{"g"}, Mod: keyModCtrlNoShift, ActionID: "goto-line"},
			{Keys: []string{"o"}, Mod: keyModCtrlShift, ActionID: "open-symbols"},
		},
		keyStageNormalCtrl: {
			{Keys: []string{"d"}, Mod: keyModCtrlNoShift, CatalogAction: "goto-definition", ActionID: "goto-definition"},
			{Keys: []string{"m"}, Mod: keyModCtrl, ActionID: "bracket-match"},
			{Keys: []string{"slash", "/"}, Mod: keyModCtrlNoShift, ActionID: "line-comment"},
			{
				Keys: []string{"t"},
				Mod:  keyModCtrlShift,
				Run: func(a *App, ctx context.Context, _ string) error {
					if !a.pinKeyReady() {
						return nil
					}
					a.reopenClosedTab()
					return a.page.Redraw(ctx)
				},
			},
			{
				Keys: []string{"k"},
				Mod:  keyModCtrlNoShift,
				Run: func(a *App, ctx context.Context, _ string) error {
					if !a.pinKeyReady() {
						return nil
					}
					a.togglePinFocused()
					return a.page.Redraw(ctx)
				},
			},
			{Keys: []string{"f"}, Mod: keyModCtrlShift, CatalogAction: "workspace-search", ActionID: "workspace-search"},
			{Keys: []string{"h"}, Mod: keyModCtrlShift, CatalogAction: "workspace-replace", ActionID: "workspace-replace"},
			{Keys: []string{"f"}, Mod: keyModCtrl, CatalogAction: "find-in-file", ActionID: "find-in-file"},
			{Keys: []string{"h"}, Mod: keyModCtrl, CatalogAction: "replace-in-file", ActionID: "replace-in-file"},
			{Keys: []string{"s"}, Mod: keyModCtrl, CatalogAction: "save-file", ActionID: "save-file"},
			{Keys: []string{"e"}, Mod: keyModCtrl, CatalogAction: "toggle-edit", ActionID: "toggle-edit"},
			{Keys: []string{"backslash"}, Mod: keyModCtrl, CatalogAction: "toggle-split", ActionID: "toggle-split"},
			{Keys: []string{"v"}, Mod: keyModCtrlShift, CatalogAction: "toggle-preview", ActionID: "toggle-preview"},
			{
				Keys:          []string{"v"},
				Mod:           keyModCtrlNoShift,
				CatalogAction: "paste-explorer",
				Guard:         func(a *App, _ string) bool { return a.pasteTargetReady() },
				Run:           func(a *App, ctx context.Context, _ string) error { return a.pasteFromClipboard(ctx) },
			},
		},
		keyStagePlain: {
			{
				Keys:             []string{"1"},
				Mod:              keyModAny,
				CatalogAction:    "mode-explorer",
				ConsumeIfBlocked: true,
				Run: func(a *App, ctx context.Context, _ string) error {
					if a.mode == "explorer" && !a.tests.open {
						return nil
					}
					a.setMode(ctx, "explorer")
					return a.page.Redraw(ctx)
				},
			},
			{
				Keys:             []string{"2"},
				Mod:              keyModAny,
				CatalogAction:    "mode-changes",
				ConsumeIfBlocked: true,
				Run: func(a *App, ctx context.Context, _ string) error {
					if a.mode == "changes" {
						return nil
					}
					a.setMode(ctx, "changes")
					return a.page.Redraw(ctx)
				},
			},
			{Keys: []string{"3"}, Mod: keyModAny, CatalogAction: "toggle-details", ConsumeIfBlocked: true, ActionID: "toggle-details"},
			{Keys: []string{"arrowdown"}, Mod: keyModAny, Run: func(a *App, ctx context.Context, _ string) error {
				return a.scrollFocusedGroupPatched(ctx, a.zx(scrollStep))
			}},
			{Keys: []string{"arrowup"}, Mod: keyModAny, Run: func(a *App, ctx context.Context, _ string) error {
				return a.scrollFocusedGroupPatched(ctx, -a.zx(scrollStep))
			}},
			{Keys: []string{"arrowleft"}, Mod: keyModAny, Run: func(a *App, ctx context.Context, _ string) error {
				if !a.wrapNow() {
					a.scrollHorizontal(-a.zx(hscrollStep))
				}
				return a.page.Redraw(ctx)
			}},
			{Keys: []string{"arrowright"}, Mod: keyModAny, Run: func(a *App, ctx context.Context, _ string) error {
				if !a.wrapNow() {
					a.scrollHorizontal(a.zx(hscrollStep))
				}
				return a.page.Redraw(ctx)
			}},
			{Keys: []string{"pagedown"}, Mod: keyModAny, Run: func(a *App, ctx context.Context, _ string) error {
				return a.scrollFocusedGroupPatched(ctx, a.zx(pageScroll))
			}},
			{Keys: []string{"pageup"}, Mod: keyModAny, Run: func(a *App, ctx context.Context, _ string) error {
				return a.scrollFocusedGroupPatched(ctx, -a.zx(pageScroll))
			}},
			{Keys: []string{"home"}, Mod: keyModAny, Run: func(a *App, ctx context.Context, _ string) error {
				return a.scrollFocusedGroupToPatched(ctx, 0)
			}},
			{Keys: []string{"end"}, Mod: keyModAny, Run: func(a *App, ctx context.Context, _ string) error {
				return a.scrollFocusedGroupToEndPatched(ctx)
			}},
			{Keys: []string{"f"}, Mod: keyModAny, CatalogAction: "focus-filter", ConsumeIfBlocked: true, ActionID: "focus-filter"},
			{Keys: []string{"w"}, Mod: keyModAny, CatalogAction: "close-tab", ConsumeIfBlocked: true, ActionID: "close-tab"},
			{Keys: []string{"z"}, Mod: keyModAny, CatalogAction: "toggle-wrap", ConsumeIfBlocked: true, ActionID: "toggle-wrap"},
			{Keys: []string{"b"}, Mod: keyModAny, CatalogAction: "toggle-blame", ConsumeIfBlocked: true, ActionID: "toggle-blame"},
			{Keys: []string{"t"}, Mod: keyModAny, CatalogAction: "toggle-sticky", ConsumeIfBlocked: true, ActionID: "toggle-sticky"},
			{Keys: []string{"m"}, Mod: keyModAny, CatalogAction: "toggle-preview-key", ConsumeIfBlocked: true, ActionID: "toggle-preview-key"},
			{Keys: []string{"r"}, Mod: keyModAny, CatalogAction: "reload-file", ConsumeIfBlocked: true, ActionID: "reload-file"},
			{
				Keys:          []string{"s"},
				Mod:           keyModShiftNoCtrl,
				CatalogAction: "stage-hunk",
				ActionID:      "stage-hunk",
			},
			{
				Keys: []string{"s"},
				Mod:  keyModAny,
				Run: func(a *App, ctx context.Context, _ string) error {
					if a.mode == "explorer" {
						if doc := a.activeDoc(); doc != nil {
							a.selectDiff(doc.Path)
						}
					}

					if a.mode == "changes" {
						a.setSplit(true)
					}
					return a.page.Redraw(ctx)
				},
			},
			{
				Keys: []string{"u"},
				Mod:  keyModAny,
				Run: func(a *App, ctx context.Context, _ string) error {
					if a.mode == "explorer" {
						if doc := a.activeDoc(); doc != nil {
							a.selectDiff(doc.Path)
						}
					}

					if a.mode == "changes" {
						a.setSplit(false)
					}
					return a.page.Redraw(ctx)
				},
			},
			{Keys: []string{"n"}, Mod: keyModAny, CatalogAction: "hunk-next", ConsumeIfBlocked: true, ActionID: "hunk-next"},
			{Keys: []string{"p"}, Mod: keyModAny, CatalogAction: "hunk-prev", ConsumeIfBlocked: true, ActionID: "hunk-prev"},
			{
				Keys: []string{"escape"},
				Mod:  keyModAny,
				Run: func(a *App, ctx context.Context, _ string) error {
					switch {
					case a.findOpen:
						return a.closeFind(ctx)
					case a.inlineCard.Show:
						a.closeInlineCard()
					case a.problemsOpen:
						a.problemsOpen = false
						a.refresh()
					case a.detailsPx() > 0:
						a.details = false
						a.refresh()
					case a.toast.Show:
						a.clearToast()
					}
					return a.page.Redraw(ctx)
				},
			},
		},
	}
}

func (m keyMod) matches(ctrl, shift bool) bool {
	switch m {
	case keyModCtrl:
		return ctrl
	case keyModCtrlNoShift:
		return ctrl && !shift
	case keyModCtrlShift:
		return ctrl && shift
	case keyModShiftNoCtrl:
		return !ctrl && shift
	default:
		return true
	}
}

func keyInList(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

// dispatchKeyStage runs the first matching keyBindingSpec for stage.
func (a *App) dispatchKeyStage(ctx context.Context, stage keyStage, key string) (bool, error) {
	for _, spec := range keyStageTables[stage] {
		if !spec.Mod.matches(a.ctrl, a.shift) || !keyInList(spec.Keys, key) {
			continue
		}
		if spec.Guard != nil && !spec.Guard(a, key) {
			continue
		}
		if spec.CatalogAction != "" && !a.keymapAllows(spec.CatalogAction, key) {
			if spec.ConsumeIfBlocked {
				return true, nil
			}
			continue
		}
		if spec.Run != nil {
			return true, spec.Run(a, ctx, key)
		}
		if spec.ActionID != "" {
			if handled, err := a.executeCatalogAction(ctx, spec.ActionID); handled {
				return true, err
			}
		}
	}
	return false, nil
}

// dispatchOverlayAndFocusKeys handles modal overlays and focused input widgets
// that intercept keys before plain navigation and custom keymaps.
func (a *App) dispatchOverlayAndFocusKeys(ctx context.Context, key string) (bool, error) {
	if a.searchOpen && key == "escape" {
		return true, a.closeWorkspaceSearch(ctx)
	}

	focus := a.page.Form().FocusID()
	if focus == "workspace-search" || focus == "workspace-replace" {
		switch key {
		case "arrowdown":
			a.searchStep(1)
			return true, a.page.Redraw(ctx)
		case "arrowup":
			a.searchStep(-1)
			return true, a.page.Redraw(ctx)
		case "enter":
			if a.ctrl {
				return true, a.openReplaceConfirm(ctx)
			}
			a.openSearchHit(a.searchIndex)
			return true, a.page.Redraw(ctx)
		case "escape":
			return true, a.closeWorkspaceSearch(ctx)
		default:
			if focus == "workspace-search" {
				return true, nil
			}
			// workspace-replace falls through treeKeyDown first in original order;
			// handled below after treeKeyDown.
		}
	}

	if a.branchOpen && key == "escape" {
		a.branchOpen = false
		a.branchQuery = ""
		a.refresh()
		return true, a.page.Redraw(ctx)
	}

	if a.paletteOpen {
		switch key {
		case "arrowdown":
			if a.movePalettePatched(ctx, 1) {
				return true, nil
			}
			return true, a.page.Redraw(ctx)
		case "arrowup":
			if a.movePalettePatched(ctx, -1) {
				return true, nil
			}
			return true, a.page.Redraw(ctx)
		case "escape":
			return true, a.closePalette(ctx)
		case "tab":
			if a.paletteMode == paletteModeRecent && a.ctrl {
				delta := 1
				if a.shift {
					delta = -1
				}
				a.cycleRecentPalette(delta)
				return true, a.page.Redraw(ctx)
			}
			return true, nil
		case "enter":
			// The submit that follows picks the row. Picking it here too
			// would also pick from whatever palette the command opened.
			return true, nil
		default:
			return true, nil
		}
	}

	if focus == "find" || focus == "find-replace" {
		switch key {
		case "escape":
			return true, a.closeFind(ctx)
		case "enter":
			// The window submits after every Enter; onSubmit steps or
			// replaces, so doing it here too would run it twice.
			return true, nil
		default:
			return true, nil
		}
	}

	if handled, err := a.treeKeyDown(ctx, key); handled || err != nil {
		return handled, err
	}

	if focus == "workspace-replace" {
		return true, nil
	}

	if focus == "branch-filter" {
		switch key {
		case "escape":
			a.branchOpen = false
			a.branchQuery = ""
			a.refresh()
			return true, a.page.Redraw(ctx)
		case "enter":
			if len(a.view.History.Branches) > 0 {
				a.pickBranch(ctx, a.view.History.Branches[0].Ref)
			}
			return true, a.page.Redraw(ctx)
		default:
			return true, nil
		}
	}

	if focus == "browse-filter" {
		return true, a.handleBrowseFilterKey(ctx, key)
	}

	if focus == "filter" {
		switch key {
		case "arrowup", "arrowdown", "pageup", "pagedown":
		default:
			return true, nil
		}
	}

	if focus == "history-divider" && a.historyVisible() {
		return a.handleHistoryDividerKey(ctx, key)
	}

	if focus == reviewDividerID && a.review.open {
		return a.handleReviewDividerKey(ctx, key)
	}

	if focus == "split-divider" && a.split && a.mode == "explorer" {
		return a.handleSplitDividerKey(ctx, key)
	}

	return false, nil
}

func (a *App) handleBrowseFilterKey(ctx context.Context, key string) error {
	total := len(a.browseFilteredEntries())
	switch key {
	case "arrowdown":
		a.browseList.move(1, total)
	case "arrowup":
		a.browseList.move(-1, total)
	case "pagedown":
		a.browseList.move(browseListVisible-1, total)
	case "pageup":
		a.browseList.move(-(browseListVisible - 1), total)
	case "home":
		a.browseList.move(-total, total)
	case "end":
		a.browseList.move(total, total)
	// Enter is not handled here: the window also sends it as a Submit.
	case "escape":
		if a.browseFilter != "" {
			a.browseFilter = ""
			a.page.Form().SetFormValue("browse-filter", "")
			a.browseList.reset()
			a.refresh()
			return a.page.Redraw(ctx)
		}
		return nil
	default:
		return nil
	}
	a.refresh()
	return a.page.Redraw(ctx)
}

func (a *App) handleHistoryDividerKey(ctx context.Context, key string) (bool, error) {
	if !a.historyManual {
		a.historyRatio = float64(a.historyHeight()) / float64(a.drawerStackHeight())
	}

	ratio := a.historyRatio
	switch key {
	case "arrowup":
		ratio += historyStep
	case "arrowdown":
		ratio -= historyStep
	case "home":
		ratio = historyDefaultRatio
	default:
		return true, nil
	}

	if ratio < historyMinRatio {
		ratio = historyMinRatio
	}
	if ratio > historyMaxRatio {
		ratio = historyMaxRatio
	}

	a.historyRatio = ratio
	a.historyManual = true
	a.refresh()
	return true, a.page.Redraw(ctx)
}

func (a *App) handleSplitDividerKey(ctx context.Context, key string) (bool, error) {
	switch key {
	case "arrowleft":
		a.setSplitRatio(a.splitRatio - splitRatioStep)
	case "arrowright":
		a.setSplitRatio(a.splitRatio + splitRatioStep)
	case "arrowup":
		if a.splitAxis == splitAxisVertical {
			a.setSplitRatio(a.splitRatio - splitRatioStep)
		} else {
			return true, nil
		}
	case "arrowdown":
		if a.splitAxis == splitAxisVertical {
			a.setSplitRatio(a.splitRatio + splitRatioStep)
		} else {
			return true, nil
		}
	case "home":
		a.setSplitRatio(defaultSplitRatio)
	case "end":
		a.cycleSplitRatio()
	default:
		return true, nil
	}

	a.refresh()
	return true, a.page.Redraw(ctx)
}

func buildExactClickActions() map[string]clickActionSpec {
	actions := map[string]clickActionSpec{
		"terminal-toggle": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.toggleTerminal(ctx); return nil }},
		"terminal-show": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			if !a.termOpen {
				a.toggleTerminal(ctx)
			}
			return nil
		}},
		"term-scroll-end":  {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.termScroll = 0; a.refresh(); return nil }},
		"term-focus":       {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.focusTerminal(ctx); return nil }},
		"term-new":         {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.startTerminalSession(ctx); return nil }},
		"term-profiles":    {Handler: func(a *App, _ context.Context, box ownframe.Box) error { a.openTerminalProfiles(box); return nil }},
		"term-copy":        {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.copyTerminal(ctx) }},
		"term-clear":       {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.clearTerminal(ctx); return nil }},
		"term-scroll-up":   {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.scrollTerminal(ctx, 3) }},
		"term-scroll-down": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.scrollTerminal(ctx, -3) }},
		"inline-card-attach": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			if !a.openCode.panelOpen || a.agentDockWidth() == 0 {
				if err := a.openOpenCodePanel(ctx); err != nil {
					return err
				}
			}
			a.attachLineCard(false)
			return nil
		}},
		"inline-card-send": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.askFromLineCard()
			return a.page.Redraw(ctx)
		}},
		"inline-card-explain": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.explainFromLineCard()
			return a.page.Redraw(ctx)
		}},
		"inline-card-close":    {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.closeInlineCard(); return nil }},
		"inline-card-prev":     {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.inlineCardStep(-1); return nil }},
		"inline-card-next":     {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.inlineCardStep(1); return nil }},
		"toast-close":          {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.clearToast(); return nil }},
		"notifications-toggle": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleNotificationCenter(); return nil }},
		"notifications-close":  {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.closeNotificationCenter(); return nil }},
		"notifications-clear":  {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.clearNotificationHistory(); return nil }},
		"search-cancel": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			if a.searchTaskID != 0 {
				a.cancelActivityTask(a.searchTaskID)
			} else {
				a.cancelSearch()
			}
			return nil
		}},
		"replace-cancel": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			if a.replaceTaskID != 0 {
				a.cancelActivityTask(a.replaceTaskID)
			} else {
				a.retireReplaceScan()
			}
			return nil
		}},
		"split-toggle":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleSplit(); return nil }},
		"split-axis-toggle": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleSplitAxis(); return nil }},
		"split-axis-cycle":  {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.cycleSplitAxis(); return nil }},
		"split-vertical":    {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.setSplitAxis(splitAxisVertical); return nil }},
		"split-horizontal":  {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.setSplitAxis(splitAxisHorizontal); return nil }},
		"split-grid":        {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.setSplitAxis(splitAxisGrid); return nil }},
		"edit-begin": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.inlineCard = inlineCard{}
			if !a.editing {
				a.toggleEdit()
			}
			return a.page.Redraw(ctx)
		}},
		"edit-toggle":          {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleEdit(); return nil }},
		"edit-save":            {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.saveEdit(); return nil }},
		"diff-edit":            {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.editDiffFile(-1); return a.page.Redraw(ctx) }},
		"search-open":          {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.openWorkspaceSearch(ctx) }},
		"file-nav-prev":        {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.fileNavStep(-1); return nil }},
		"file-nav-next":        {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.fileNavStep(1); return nil }},
		"file-nav-change-prev": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.fileNavChangeStep(-1); return nil }},
		"file-nav-change-next": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.fileNavChangeStep(1); return nil }},
		"file-nav-open":        {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.fileNavOpen(); return nil }},
		"nav-back":             {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.goNavBack(); return nil }},
		"nav-forward":          {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.goNavForward(); return nil }},
		"search-close":         {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.closeWorkspaceSearch(ctx) }},
		"search-case": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleSearchCase(ctx)
			return a.page.Form().Focus(ctx, "workspace-search")
		}},
		"search-regex": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleSearchRegex(ctx)
			return a.page.Form().Focus(ctx, "workspace-search")
		}},
		"search-word": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleSearchWholeWord(ctx)
			return a.page.Form().Focus(ctx, "workspace-search")
		}},
		"search-root": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.cycleSearchRoot(ctx)
			return a.page.Form().Focus(ctx, "workspace-search")
		}},
		"symbols-root": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.cycleSymbolRoot()
			return a.page.Form().Focus(ctx, "palette")
		}},
		"problems-root":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.cycleProblemRoot(); return nil }},
		"search-replace-all": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.openReplaceConfirm(ctx) }},
		"replace-undo":       {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.undoWorkspaceReplace(ctx) }},
		"search-prev":        {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.searchStep(-1); return nil }},
		"search-next":        {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.searchStep(1); return nil }},
		"mode-explorer":      {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.setMode(ctx, "explorer"); return nil }},
		"mode-tests":         {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.openTests(ctx); return nil }},
		"test-run-all": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.runTestScope(testexplorer.ScopeWorkspace, testexplorer.Selection{})
			return nil
		}},
		"test-rerun-failed": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.rerunFailedTests(); return nil }},
		"test-stop":         {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.stopTestRun(); return nil }},
		"test-refresh":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.rediscoverTests(); a.refresh(); return nil }},
		"test-collapse":     {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.collapseTests(); return nil }},
		"test-filter-clear": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.tests.filter, a.tests.offset, a.tests.topKey = "", 0, ""
			a.refresh()
			return nil
		}},
		"test-run-one":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.runSelectedTest(); return nil }},
		"test-source":       {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.jumpToTest(ctx) }},
		"test-up":           {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.scrollTests(-a.tests.visible); return nil }},
		"test-down":         {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.scrollTests(a.tests.visible); return nil }},
		"test-run-saved":    {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.confirmTestRun(ctx, false) }},
		"mode-changes":      {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.setMode(ctx, "changes"); return nil }},
		"tab-close-working": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.closeWorkingTree(ctx); return nil }},
		"settings-toggle-linenumbers": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleLineNumbers()
			return a.redrawSettings(ctx)
		}},
		"settings-toggle-whitespace": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleWhitespace()
			return a.redrawSettings(ctx)
		}},
		"settings-toggle-wrapfile": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleWrapThisFile()
			return a.redrawSettings(ctx)
		}},
		"settings-toggle-lspformat": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleLSPFormatOnSave()
			return a.redrawSettings(ctx)
		}},
		"font-inc":   {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.setFontSize(ctx, a.baseFontSize()+1) }},
		"font-dec":   {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.setFontSize(ctx, a.baseFontSize()-1) }},
		"font-reset": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.resetFontSize(ctx) }},
		"zoom-inc":   {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.zoomIn(ctx) }},
		"zoom-dec":   {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.zoomOut(ctx) }},
		"zoom-reset": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.resetZoom(ctx) }},
		"editor-zoom-inc": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			return a.setZoomPerView(ctx, "editor", a.effectiveZoom("editor")*zoomStep)
		}},
		"editor-zoom-dec": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			return a.setZoomPerView(ctx, "editor", a.effectiveZoom("editor")/zoomStep)
		}},
		"editor-zoom-clear": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.setZoomPerView(ctx, "editor", 1) }},
		"terminal-zoom-inc": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			return a.setZoomPerView(ctx, "terminal", a.effectiveZoom("terminal")*zoomStep)
		}},
		"terminal-zoom-dec": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			return a.setZoomPerView(ctx, "terminal", a.effectiveZoom("terminal")/zoomStep)
		}},
		"terminal-zoom-clear": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.setZoomPerView(ctx, "terminal", 1) }},
		"keymap-cancel": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.cancelKeymapPending()
			return a.redrawSettings(ctx)
		}},
		"keymap-swap": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.swapKeymapPending()
			return a.redrawSettings(ctx)
		}},
		"keymap-replace": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.replaceKeymapPending()
			return a.redrawSettings(ctx)
		}},
		"keymap-reset-all": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.resetKeymapAll()
			a.showToast("success", "Shortcuts reset", "All shortcuts are back to their defaults.")
			return a.redrawSettings(ctx)
		}},
		"palette-open":    {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.openPalette(ctx) }},
		"palette-close":   {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.closePalette(ctx) }},
		"goto-definition": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.gotoDefinitionAtCaret(ctx) }},
		"win-min":         {KeepFocus: true, Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.page.Window().Minimize(); return nil }},
		"win-max": {KeepFocus: true, Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.page.Window().ToggleMaximize()
			a.refresh()
			return nil
		}},
		"win-close": {KeepFocus: true, Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.page.Window().Close(); return nil }},
		"diff-refresh": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.requestAsyncReloadChanges(ctx, true)
			return nil
		}},
		"merge-close":   {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.requestCloseMergeEditor(); return nil }},
		"merge-prev":    {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.mergeStep(-1); return nil }},
		"merge-next":    {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.mergeStep(1); return nil }},
		"merge-compare": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleMergeCompare(); return nil }},
		"merge-save":    {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.saveMergeEditor(ctx); return nil }},
		"merge-stage":   {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.stageMergeConflict(ctx); return nil }},
		"merge-edit":    {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.editMergeResult(); return nil }},
		"stage-all":     {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.stageAll(ctx) }},
		"unstage-all":   {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.unstageAll(ctx) }},
		"discard-all": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.openDiscardConfirm("discard-all", a.workingAllPaths())
			return nil
		}},
		"commit-dialog": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.openCommitDialog(ctx) }},
		"review-start": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			return a.askReview(ctx, codereview.Selection{})
		}},
		"review-confirm":    {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.confirmReview(ctx) }},
		"review-ask-cancel": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.cancelReviewAsk(); return nil }},
		"reviews-toggle":    {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.toggleReviews(ctx) }},
		"review-history": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			if !a.reviewerFormBlocks() {
				a.showReviewList(ctx)
			}
			return nil
		}},
		"review-close": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.review.open, a.review.full, a.review.ask = false, false, nil
			a.refresh()
			return nil
		}},
		"reviewer-add":    {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.editReviewer(ctx, -1) }},
		"reviewer-save":   {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.saveReviewer(); return nil }},
		"reviewer-cancel": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.closeReviewerForm(); return nil }},
		"reviewer-reset":  {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.resetReviewer(); return nil }},
		"reviewer-remove": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.removeReviewer(); return nil }},
		"review-cancel": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.cancelActivityTask(a.review.taskID)
			return nil
		}},
		"review-inspect": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.inspectReview(ctx, a.review.index) }},
		"review-summary": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.review.inspecting, a.review.scroll = false, 0
			a.refresh()
			return nil
		}},
		"review-prev": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.inspectReview(ctx, a.review.index-1) }},
		"review-next": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.inspectReview(ctx, a.review.index+1) }},
		"review-open": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.review.full = false
			return a.showReviewCode(ctx)
		}},
		"review-tests": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { return a.followUpReview(true) }},
		"review-fix":   {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { return a.followUpReview(false) }},
		"review-reminder-run": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.closeNotificationCenter()
			if m := a.review.reminder; m != nil {
				return a.askReview(ctx, reviewSince(m.base))
			}
			return nil
		}},
		"review-reminder-dismiss": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.dismissReviewReminder(); return nil }},
		"commit-cancel":           {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.closeCommitDialog(); return nil }},
		"commit-confirm":          {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.submitCommitDialog(ctx) }},
		"stage-selected":          {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.stageSelected(ctx) }},
		"unstage-selected":        {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.unstageSelected(ctx) }},
		"discard-selected": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.openDiscardConfirm("discard-selected", a.selectedList())
			return nil
		}},
		"select-all-files": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.selectAllFiles(); a.refresh(); return nil }},
		"select-clear": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			if a.diffPath != "" {
				a.setSingleSelect(a.diffPath)
			} else {
				a.ensureSelected()
				for key := range a.selected {
					delete(a.selected, key)
				}
			}
			a.refresh()
			return nil
		}},
		"confirm-ok": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			return a.confirmOK(ctx)
		}},
		"confirm-save":          {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.confirmUnsavedSave(ctx) }},
		"confirm-dont-save":     {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.confirmUnsavedDontSave(ctx) }},
		"external-keep":         {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.externalKeep(ctx) }},
		"external-reload":       {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.externalReload(ctx) }},
		"external-compare":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.openExternalCompare(); return nil }},
		"external-compare-back": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.closeExternalCompare(); return nil }},
		"confirm-cancel":        {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.cancelConfirm(ctx) }},
		"diff-note": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.showToast("info", "Sample changes", a.changes.Note)
			a.refresh()
			return nil
		}},
		"diff-page-prev": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.scrollChanges(-1); return nil }},
		"diff-page-next": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.scrollChanges(1); return nil }},
		"diff-split":     {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.setSplit(true); return nil }},
		"diff-unified":   {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.setSplit(false); return nil }},
		"hunk-prev":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.jumpHunk(-1); return nil }},
		"hunk-next":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.jumpHunk(1); return nil }},
		"details-toggle": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleDetails(); return nil }},
		"scroll-left": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.scrollHorizontal(-a.zx(hscrollStep))
			return nil
		}},
		"scroll-right": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.scrollHorizontal(a.zx(hscrollStep))
			return nil
		}},
		"tabs-prev":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.scrollTabs(0, -1); return nil }},
		"tabs-next":      {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.scrollTabs(0, 1); return nil }},
		"tabs2-prev":     {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.scrollTabs(1, -1); return nil }},
		"tabs2-next":     {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.scrollTabs(1, 1); return nil }},
		"preview-toggle": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.togglePreview(); return nil }},
		"wrap-toggle":    {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleWrap(); return nil }},
		"blame-toggle":   {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleBlame(); return nil }},
		"find-close":     {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.closeFind(ctx) }},
		"find-prev": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.patchFindStep(ctx, -1)
			return a.page.Form().Focus(ctx, "find")
		}},
		"find-next": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.patchFindStep(ctx, 1)
			return a.page.Form().Focus(ctx, "find")
		}},
		"find-case": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleFindCase()
			return a.page.Form().Focus(ctx, "find")
		}},
		"find-regex": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleFindRegex()
			return a.page.Form().Focus(ctx, "find")
		}},
		"find-word": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleFindWholeWord()
			return a.page.Form().Focus(ctx, "find")
		}},
		"find-selection": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error {
			a.toggleFindInSelection()
			return a.page.Form().Focus(ctx, "find")
		}},
		"replace-one":   {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.replaceOne(ctx) }},
		"replace-all":   {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.replaceAllInFile(ctx) }},
		"details-close": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.details = false; a.refresh(); return nil }},
		"collapse-all":  {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.collapseAll(); return nil }},
		"filter-clear": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.filter = ""
			a.treeOffset = 0
			a.page.Form().SetFormValue("filter", "")
			a.refresh()
			return nil
		}},
		"focus-filter": {KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { return a.focusFilter(ctx) }},
		"copy-path":    {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.copyActive(false); return nil }},
		"copy-file":    {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.copyActive(true); return nil }},
		"devtools":     {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.toggleDevToolsWithToast(); return nil }},
		"branch-close": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.branchOpen = false
			a.branchQuery = ""
			a.refresh()
			return nil
		}},
		"branch-head": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.pickBranch(ctx, ""); return nil }},
		"tree-up": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.scrollTree(-(a.treeVisibleRows() - 1))
			return nil
		}},
		"tree-down": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.scrollTree(a.treeVisibleRows() - 1)
			return nil
		}},
		"history-working":        {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.showWorkingDiff(); return nil }},
		"history-branch-changes": {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.showBranchChanges(ctx); return nil }},
		"history-prev":           {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.scrollHistory(ctx, -1); return nil }},
		"history-next":           {Handler: func(a *App, ctx context.Context, _ ownframe.Box) error { a.scrollHistory(ctx, 1); return nil }},
		"problems-open":          {Handler: func(a *App, _ context.Context, _ ownframe.Box) error { a.showProblems(); return nil }},
		"problems-toggle": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			if a.problemsOpen {
				a.problemsOpen = false
				a.refresh()
			} else {
				a.showProblems()
			}
			return nil
		}},
		"problems-prev": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.scrollProblems(-a.problemPageSize())
			return nil
		}},
		"problems-next": {Handler: func(a *App, _ context.Context, _ ownframe.Box) error {
			a.scrollProblems(a.problemPageSize())
			return nil
		}},
	}
	maps.Copy(actions, coverageActions())
	return actions
}

func buildPrefixClickActions() []clickPrefixSpec {
	return []clickPrefixSpec{
		{Prefix: "tx:", KeepFocus: true, Handler: (*App).testClickPrefix},
		{Prefix: "tx-loc:", Handler: (*App).testLocationClick},
		{Prefix: "term-pick:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if id, ok := actionIndex(s, ""); ok {
				a.pickTerminal(ctx, id)
			}
			return nil
		}},
		{Prefix: "term-close:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if id, ok := actionIndex(s, ""); ok {
				a.closeTerminal(ctx, id)
			}
			return nil
		}},
		{Prefix: "term-link:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if r, col, ok := parseTermLinkAction("term-link:" + s); ok {
				return a.openTerminalLink(ctx, r, col)
			}
			return nil
		}},
		{Prefix: "inline-card-model-toggle:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if s != "parent" && s != "subagent" {
				return nil
			}
			if a.openCode.inlineModelMenu == s {
				a.openCode.inlineModelMenu = ""
			} else {
				a.openCode.inlineModelMenu = s
			}
			a.refresh()
			return nil
		}},
		{Prefix: "inline-card-model-pick:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			target, val, ok := strings.Cut(s, ":")
			if !ok {
				return nil
			}
			a.openCode.inlineModelMenu = ""
			if target == "subagent" {
				return a.pickOpenCodeSubagentModel(val)
			}
			return a.pickOpenCodeModel(val)
		}},
		{Prefix: "gfix:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				return a.quickFixLine(ctx, line+1)
			}
			return nil
		}},
		{Prefix: "grun:", Handler: func(a *App, _ context.Context, box ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				a.gutterTestMenu(box, line+1)
			}
			return nil
		}},
		{Prefix: "inline-card:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				a.showInlineCard(line)
			}
			return nil
		}},
		{Prefix: "inline-card-line:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				a.showInlineCard(line + 1)
			}
			return nil
		}},
		{Prefix: "fold-toggle2:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				a.toggleFoldLine(1, line)
			}
			return nil
		}},
		{Prefix: "fold-toggle:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				a.toggleFoldLine(0, line)
			}
			return nil
		}},
		{Prefix: "blame-commit:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.openBlameCommit(ctx, s)
			return nil
		}},
		{Prefix: "review-diff:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			return a.reviewChoice(ctx, s)
		}},
		{Prefix: "reviewer-toggle:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if i, ok := actionIndex(s, ""); ok {
				a.toggleReviewer(i)
			}
			return nil
		}},
		{Prefix: "reviewer-edit:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if i, ok := actionIndex(s, ""); ok {
				return a.editReviewer(ctx, i)
			}
			return nil
		}},
		{Prefix: "review-past:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			index, err := strconv.Atoi(s)
			if err == nil {
				a.openPastReview(index)
			}
			return nil
		}},
		{Prefix: "review-agent:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.toggleReviewAgent(idx)
			}
			return nil
		}},
		{Prefix: "review-peek:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			return a.peekReview(ctx, s)
		}},
		{Prefix: "review-count:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				return a.inspectReview(ctx, idx)
			}
			return nil
		}},
		{Prefix: "task-cancel:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if id, ok := actionIndex(s, ""); ok {
				a.cancelActivityTask(id)
			}
			return nil
		}},
		{Prefix: "focus-group:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.setFocusGroup(idx)
			}
			return nil
		}},
		{Prefix: "search-hit:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.openSearchHit(idx)
			}
			return nil
		}},
		{Prefix: "theme:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error { return a.chooseTheme(s) }},
		{Prefix: "theme-mode:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if s == "os" || s == "fixed" {
				a.setThemeMode(s)
				return a.redrawSettings(ctx)
			}
			return nil
		}},
		{Prefix: "settings-tab:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.settingsTab = s
			a.resetSettingsScroll()
			return a.redrawSettings(ctx)
		}},
		{Prefix: "keymap-rebind:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.keymapCapture = s
			a.keymapPendingAction, a.keymapPendingChord, a.keymapPendingOthers = "", "", nil
			a.settingsNote = "Press the new shortcut, or Esc to cancel."
			return a.redrawSettings(ctx)
		}},
		{Prefix: "keymap-reset:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.resetKeymapAction(s)
			return a.redrawSettings(ctx)
		}},
		{Prefix: "autosave:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.setAutoSave(s)
			return a.redrawSettings(ctx)
		}},
		{Prefix: "merge-open:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.openMergeConflict(ctx, s)
			return nil
		}},
		{Prefix: "merge-stage-file:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.stageConflictPath(ctx, s)
			return nil
		}},
		{Prefix: "merge-accept:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			name, indexText, ok := strings.Cut(s, ":")
			if ok {
				index, indexOK := actionIndex(indexText, "")
				choice, choiceOK := parseMergeChoice(name)
				if indexOK && choiceOK {
					a.mergeAccept(choice, index)
				}
			}
			return nil
		}},
		{Prefix: "stage-file:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error { return a.stageFile(ctx, s) }},
		{Prefix: "unstage-file:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error { return a.unstageFile(ctx, s) }},
		{Prefix: "discard-file:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			a.openDiscardConfirm("discard-file", []string{s})
			return nil
		}},
		{Prefix: "agent-hunk:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error { return a.agentHunkAction(s) }},
		{Prefix: "revert-hunk:", Handler: func(a *App, ctx context.Context, box ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				return a.revertClickedBlock(ctx, idx, box.ID)
			}
			return nil
		}},
		{Prefix: "copy-commit-message:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error { a.copyCommitMessage(s); return nil }},
		{Prefix: "copy-commit-id:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error { a.copyCommitID(s); return nil }},
		{Prefix: "crumb-open:", KeepFocus: true, Handler: func(a *App, ctx context.Context, box ownframe.Box, s string) error {
			return a.openBreadcrumbMenu(ctx, "crumb-open:"+s, box)
		}},
		{Prefix: "menu-item:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error { return a.runMenuItem(ctx, s) }},
		{Prefix: "branch-pick:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok && idx < len(a.view.History.Branches) {
				a.pickBranch(ctx, a.view.History.Branches[idx].Ref)
			}
			return nil
		}},
		{Prefix: "commit-file:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			if parts := strings.SplitN(s, ":", actionPair); len(parts) == actionPair {
				a.selectCommitFile(ctx, parts[0], parts[1])
			}
			return nil
		}},
		{Prefix: "commit-open:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.openCommitDiff(ctx, s)
			return nil
		}},
		{Prefix: "commit:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error { a.toggleCommit(ctx, s); return nil }},
		{Prefix: "recent-open:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error { return a.openRecentFile(ctx, s) }},
		{Prefix: "palette-cmd:", KeepFocus: true, Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error { return a.runPaletteCommand(ctx, s) }},
		{Prefix: "tab-close:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.requestCloseTabIn(0, idx)
			}
			return nil
		}},
		{Prefix: "tab2-close:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.requestCloseTabIn(1, idx)
			}
			return nil
		}},
		{Prefix: "diff-file:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			switch a.diffSource {
			case "commit":
				a.selectCommitFile(ctx, a.commitOpen, s)
			case "branch":
				a.selectBranchFile(s)
			default:
				if a.ctrl {
					a.toggleDiff(s)
				} else {
					a.selectDiff(s)
				}
			}
			return nil
		}},
		{Prefix: "diff-expand-up:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.diffExpandUp(idx)
			}
			return nil
		}},
		{Prefix: "diff-expand-down:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.diffExpandDown(idx)
			}
			return nil
		}},
		{Prefix: "diff-expand-all:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.diffExpandAll(idx)
			}
			return nil
		}},
		{Prefix: "problem:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if idx, ok := actionIndex(s, ""); ok {
				a.openProblem(idx)
			}
			return nil
		}},
		{Prefix: "minimap:", Handler: func(a *App, _ context.Context, box ownframe.Box, _ string) error {
			a.minimapJump(box.Action)
			return nil
		}},
		{Prefix: "side-section:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error { a.toggleSideSection(s); return nil }},
		{Prefix: "timeline:", Handler: func(a *App, ctx context.Context, _ ownframe.Box, s string) error {
			a.openTimelineCommit(ctx, s)
			return nil
		}},
		{Prefix: "outline:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				a.outlineLine(line)
			}
			return nil
		}},
		{Prefix: "sticky2:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				a.scrollToSticky(1, line)
			}
			return nil
		}},
		{Prefix: "sticky:", Handler: func(a *App, _ context.Context, _ ownframe.Box, s string) error {
			if line, ok := actionIndex(s, ""); ok {
				a.scrollToSticky(0, line)
			}
			return nil
		}},
	}
}

// dispatchClickTable resolves simple exact and prefix click actions via
// exactClickActionMap and prefixClickActions. Returns (matched, keepFocus, err).
func (a *App) dispatchClickTable(ctx context.Context, box ownframe.Box) (bool, bool, error) {
	if spec, ok := exactClickActionMap[box.Action]; ok {
		return true, spec.KeepFocus, spec.Handler(a, ctx, box)
	}
	for _, spec := range prefixClickActions {
		if strings.HasPrefix(box.Action, spec.Prefix) {
			suffix := strings.TrimPrefix(box.Action, spec.Prefix)
			return true, spec.KeepFocus, spec.Handler(a, ctx, box, suffix)
		}
	}
	return false, false, nil
}

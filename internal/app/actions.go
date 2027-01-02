package app

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/chinmay-sawant/ownframe"

	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// doubleClickWindow is the max gap between two clicks on the same file or
// tab that counts as a double-click (pin) instead of two single clicks
// (preview). The engine has no press-count event, so the app tracks the
// last click itself.
const doubleClickWindow = 500 * time.Millisecond

// isDoubleClickTarget reports whether action can complete a double-click:
// a tree/welcome file open, a tab-strip focus, or a split-divider reset.
func isDoubleClickTarget(action string) bool {
	return action == "split-divider" ||
		strings.HasPrefix(action, "open:") ||
		strings.HasPrefix(action, "tab2:") ||
		strings.HasPrefix(action, "tab:")
}

// clickIsDouble reports whether action repeats the previous click inside
// the double-click window, then records this click for the next one. A
// consumed double-click clears the record so a third fast click starts a
// fresh single click.
func (a *App) clickIsDouble(action string) bool {
	now := time.Now()
	double := a.lastClickAction == action && !a.lastClickAt.IsZero() &&
		now.Sub(a.lastClickAt) < doubleClickWindow
	if double {
		a.lastClickAction = ""
		a.lastClickAt = time.Time{}
	} else {
		a.lastClickAction = action
		a.lastClickAt = now
	}

	return double
}

// clearDoubleClick drops a pending first click, e.g. when a click takes a
// different path (multi-select) instead of opening or focusing.
func (a *App) clearDoubleClick() {
	a.lastClickAction = ""
	a.lastClickAt = time.Time{}
}

// onClick routes every control. State changes end in one refresh; the page

// onClick routes every control. State changes end in one refresh; the page
// redraws after the handler returns.
func (a *App) onClick(ctx context.Context, box ownframe.Box) error {
	a.dismissOpenCodeMentions(box.ID)
	a.dismissOpenCodeDropdowns(box)

	if a.dismissOpenMenu(box.ID, box.Action) {
		return nil
	}

	if a.popupClick(box) {
		return nil
	}

	if handled, err := a.graphClick(ctx, box); handled || err != nil {
		return err
	}

	if handled, err := a.navClick(ctx, box); handled || err != nil {
		return err
	}

	if a.confirmOpen {
		switch box.Action {
		case "confirm-ok", "confirm-cancel", "confirm-save", "confirm-dont-save", "test-run-saved", "external-keep", "external-reload", "external-compare", "external-compare-back":
		default:
			if box.ID != "confirm-backdrop" {
				return nil
			}
		}
	}

	if a.commitDialogOpen && !a.confirmOpen {
		switch box.Action {
		case "commit-dialog", "commit-confirm", "commit-cancel",
			"review-start", "review-reminder-run", "review-reminder-dismiss":
		default:
			if box.ID != "commit-backdrop" && box.ID != "commit-message" {
				return nil
			}
		}
	}

	action := box.Action

	// A click anywhere else ends a pending double-click: only two
	// consecutive clicks on the same file or tab pin.
	if !isDoubleClickTarget(action) {
		a.clearDoubleClick()
	}

	// Clicking outside the panel returns the keyboard to the editor. The
	// terminal body, tabs, tools, and resize strip keep focus.
	if a.termFocus && !strings.HasPrefix(box.ID, "term") && action != "terminal-toggle" {
		a.termFocus = false
		a.refresh()
	}

	if handled, keepFocus, err := a.dispatchClickTable(ctx, box); handled {
		if err != nil {
			return err
		}
		if keepFocus {
			return nil
		}
		// The diff bar stays beside its layout toggles; Enter keeps stepping.
		if a.findOpen && a.findDiff && (box.ID == "seg-unified" || box.ID == "seg-split" || box.ID == "diff-wrap-toggle" ||
			strings.HasPrefix(box.ID, "diff-expand-")) {
			return a.page.Form().Focus(ctx, "find")
		}
		return a.page.Form().Focus(ctx, "")
	}

	switch {
	case action == "":
		if box.ID == "filter" || box.ID == "palette" || box.ID == "find" || box.ID == "find-replace" || box.ID == "branch-filter" ||
			box.ID == "workspace-search" || box.ID == "workspace-replace" || box.ID == "editor" || box.ID == "edit-surface" || box.ID == "project-path" ||
			box.ID == "drawer-path" || box.ID == "browse-filter" || box.ID == "commit-message" || box.ID == "explorer-input" || box.ID == "test-filter" ||
			box.ID == "opencode-prompt" || box.ID == "opencode-inline-instruction" || box.ID == "opencode-rename" || box.ID == openCodeModelFilterID ||
			dialogFields[box.ID] {
			return nil
		}

		// Clicking the prompt frame (title, padding, error) lands the
		// caret back in the name field instead of blurring it.
		if box.ID == "explorer-input-wrap" || box.ID == "explorer-input-title" || box.ID == "explorer-input-error" {
			return a.page.Form().Focus(ctx, "explorer-input")
		}

		// A press on the card body is the start of a header drag, not a
		// dismiss: the X button and Escape still close it.
		if strings.HasPrefix(box.ID, "inline-card") {
			return nil
		}

		if a.inlineCard.Show {
			a.closeInlineCard()
		}

		if a.fileMenu && !strings.HasPrefix(box.ID, "file-") &&
			!strings.HasPrefix(box.ID, "project-") && !strings.HasPrefix(box.ID, "recent-") &&
			!strings.HasPrefix(box.ID, "browse-") && !strings.HasPrefix(box.ID, "quick-") {
			a.fileMenu = false
			a.projectOpen = false
			a.recentOpen = false
			a.refresh()
		}

		// Click-to-focus: a press on either pane's body focuses that side
		// without disturbing caret clicks, which carry their own actions
		// and never reach this branch.
		if a.split && a.mode == "explorer" {
			if group, ok := focusGroupForClick(box.ID); ok && group != a.focusGroup {
				a.setFocusGroup(group)
			}
		}

		return a.page.Form().Focus(ctx, "")
	case action == "split-divider":
		// Single click just focuses the divider for keyboard resizing;
		// double-click cycles the presets (even, narrow left, narrow
		// right). Drags never reach here: they claim via onDragStart.
		if a.split && a.mode == "explorer" {
			if a.clickIsDouble(action) {
				a.cycleSplitRatio()
			} else {
				a.refresh()

				return a.page.Form().Focus(ctx, "split-divider")
			}
		}
	case strings.HasPrefix(action, "edit-begin-line:"):
		if line, ok := actionIndex(action, "edit-begin-line:"); ok {
			// Ctrl+Click jumps to the definition under the caret. Press
			// already placed the caret from the click point (entering edit
			// mode first when the file was in token view), so the word
			// resolves exactly where the user pointed.
			if a.ctrl {
				return a.gotoDefinitionAtCaret(ctx)
			}
			// Press already placed the caret with its column; a Click that
			// follows must not reset it to the line start.
			if a.editing && a.edit != nil {
				if doc := a.groupDoc(0); doc != nil && a.edit.Path == doc.Path {
					if curLine, _ := offsetLineCol(a.edit.Text(), a.editCaret); curLine == line {
						return a.page.Redraw(ctx)
					}
				}
			}
			a.beginEditAtLine(line)
		}

		return a.page.Redraw(ctx)
	case strings.HasPrefix(action, "diff-edit-line:"):
		if line, ok := actionIndex(action, "diff-edit-line:"); ok && line > 0 {
			// Press already opened the file with its column; a Click that
			// follows must not reset it to the line start.
			if a.editing && a.edit != nil && a.edit.Path == a.diffPath {
				if curLine, _ := offsetLineCol(a.edit.Text(), a.editCaret); curLine == line-1 {
					return a.page.Redraw(ctx)
				}
			}
			a.editDiffFile(line - 1)
		}

		return a.page.Redraw(ctx)
	case strings.HasPrefix(action, "search-toggle-file:"):
		if index, ok := actionIndex(action, "search-toggle-file:"); ok {
			a.toggleReplaceFile(index)

			return a.page.Redraw(ctx)
		}
	case action == "settings-open":
		a.settingsOpen = true
		a.paletteOpen = false
		a.searchOpen = false
		a.branchOpen = false
		a.scanDraft, a.scanTouched = "", false
		a.searchDraft, a.searchTouched = "", false
		a.cancelKeymapPending()
		a.resetSettingsScroll()
		if err := a.redrawSettings(ctx); err != nil {
			return err
		}
		return a.page.Form().Focus(ctx, "")
	case action == "settings-close":
		a.settingsOpen = false
		a.scanDraft, a.scanTouched = "", false
		a.searchDraft, a.searchTouched = "", false
		a.cancelKeymapPending()
		a.refresh()
		return a.page.Form().Focus(ctx, "act-settings")
	case action == "settings-zoom":
		a.settingsOpen = true
		a.settingsTab = "appearance"
		a.paletteOpen = false
		a.searchOpen = false
		a.branchOpen = false
		a.resetSettingsScroll()
		if err := a.redrawSettings(ctx); err != nil {
			return err
		}
		return a.page.Form().Focus(ctx, "")
	case action == "file-menu-open":
		a.fileMenu = !a.fileMenu
		if !a.fileMenu {
			a.projectOpen = false
			a.recentOpen = false
			a.browseOpen = false
		}
		a.paletteOpen = false
		a.searchOpen = false
		a.branchOpen = false
		a.settingsOpen = false
		a.refresh()

		if a.fileMenu {
			return a.focusAfterLayout(ctx, "project-toggle")
		}

		return a.page.Form().Focus(ctx, "")
	case action == "file-menu-close":
		a.fileMenu = false
		a.projectOpen = false
		a.recentOpen = false
		a.browseOpen = false
		a.fileAlert = ""
		a.refresh()
		return a.page.Form().Focus(ctx, "")
	case action == "file-reset":
		a.resetLayout()
		return a.page.Form().Focus(ctx, "")
	case action == "file-new-window":
		a.fileMenu = false
		a.projectOpen = false
		a.browseOpen = false
		a.refresh()
		return a.openNewWindow()
	case action == "project-open":
		a.projectOpen = !a.projectOpen
		a.refresh()
		return a.focusAfterLayout(ctx, "drawer-path")
	case action == "project-close":
		a.projectOpen = false
		a.refresh()
		return a.page.Form().Focus(ctx, "")
	case action == "recent-toggle":
		a.recentOpen = !a.recentOpen
		a.refresh()
		return nil
	case action == "project-submit":
		root := strings.TrimSpace(a.projectQuery)
		if root == "" {
			root = strings.TrimSpace(a.view.ProjectQuery)
		}
		if root == "" {
			return nil
		}
		if blockedProjectRoot(root) {
			a.fileAlert = "Drive roots can't be opened as projects. Pick a folder inside it."
			a.refresh()
			return nil
		}
		if a.ensureWSLHost(root) {
			return nil
		}
		a.browseOpen = false
		return a.switchProject(ctx, root)
	case strings.HasPrefix(action, "project-open-path:"):
		root := strings.TrimSpace(strings.TrimPrefix(action, "project-open-path:"))
		if root == "" {
			return nil
		}
		if blockedProjectRoot(root) {
			a.fileAlert = "Drive roots can't be opened as projects. Pick a folder inside it."
			a.refresh()
			return nil
		}
		if a.ensureWSLHost(root) {
			return nil
		}
		a.browseOpen = false
		return a.switchProject(ctx, root)
	case action == "browse-open":
		a.fileMenu = false
		a.projectOpen = false
		a.recentOpen = false
		a.startBrowse()
		a.refresh()
		return a.focusAfterLayout(ctx, "browse-filter")
	case action == "browse-close", action == "browse-backdrop":
		a.browseOpen = false
		a.refresh()
		return nil
	case action == "browse-filter-clear":
		a.browseFilter = ""
		a.page.Form().SetFormValue("browse-filter", "")
		a.browseList.reset()
		a.refresh()
		return a.page.Form().Focus(ctx, "browse-filter")
	case action == "browse-up":
		next, ok := browseUpTarget(a.browseRoot)
		if !ok {
			return nil
		}
		a.setBrowseRoot(next)
		a.refresh()
		return nil
	case action == "browse-wsl":
		if !isWSL() && runtime.GOOS == "windows" && wsl.Available() {
			a.setBrowseRoot(wsl.WSLDistrosRoot)
			a.refresh()
			return nil
		}
		root := a.browseStartRoot()
		if root == "" {
			return nil
		}
		a.setBrowseRoot(root)
		a.refresh()
		return nil
	case action == "browse-windows":
		if isWSL() {
			for c := 'c'; c <= 'z'; c++ {
				candidate := "/mnt/" + string(c)
				if isDir(candidate) {
					a.setBrowseRoot(candidate)
					a.refresh()
					return nil
				}
			}
			if isDir("/mnt") {
				a.setBrowseRoot("/mnt")
				a.refresh()
				return nil
			}
			a.fileAlert = "No Windows drives found under /mnt."
			a.refresh()
			return nil
		}
		a.setBrowseRoot("")
		a.refresh()
		return nil
	case strings.HasPrefix(action, "browse-enter:"):
		path := strings.TrimSpace(strings.TrimPrefix(action, "browse-enter:"))
		if path == "" {
			return nil
		}
		if wsl.IsWSLDistrosRoot(path) || wsl.IsWSLDistroRoot(path) {
			a.setBrowseRoot(path)
			a.refresh()
			return nil
		}
		if !isDir(path) {
			a.fileAlert = "Folder not found: " + path
			a.refresh()
			return nil
		}
		a.setBrowseRoot(path)
		a.refresh()
		return nil
	case action == "browse-select":
		if a.browseRoot == "" {
			return nil
		}
		if blockedProjectRoot(a.browseRoot) {
			a.fileAlert = "Drive roots can't be opened as projects. Pick a folder inside it."
			a.refresh()
			return nil
		}
		if a.ensureWSLHost(a.browseRoot) {
			return nil
		}
		a.browseOpen = false
		return a.switchProject(ctx, a.browseRoot)
	case action == "file-alert-close":
		a.fileAlert = ""
		a.refresh()
		return nil
	case action == "lsp-master-toggle" || strings.HasPrefix(action, "lsp-server-toggle:"):
		_, err := a.lspSettingsAction(ctx, action)
		return err
	case strings.HasPrefix(action, "mcp-"):
		return a.mcpSettingsAction(ctx, action)
	case strings.HasPrefix(action, "opencode-panel-") ||
		strings.HasPrefix(action, "opencode-session-") ||
		strings.HasPrefix(action, "opencode-switch-") ||
		strings.HasPrefix(action, "opencode-proposal-"):
		return a.opencodePanelAction(ctx, action)
	case strings.HasPrefix(action, "opencode-"):
		return a.opencodeAction(ctx, action)
	case strings.HasPrefix(action, "debug-"):
		return a.handleDebugAction(ctx, action)
	case action == "settings-rescan":
		if err := a.applyExcludesRescan(ctx); err != nil {
			return err
		}
		return a.redrawSettings(ctx)
	case action == "settings-toggle-gitignore":
		e := a.settings.Excludes
		e.UseGitignore = !e.UseGitignore
		a.setScanExcludes(e)
		if err := a.applyExcludesRescan(ctx); err != nil {
			return err
		}
		return a.redrawSettings(ctx)
	case action == "settings-toggle-searchignored":
		e := a.settings.Excludes
		e.SearchIgnored = !e.SearchIgnored
		a.setScanExcludes(e)
		a.settingsNote = ""
		return a.redrawSettings(ctx)
	case action == "autosave-delay-dec":
		a.setAutoSaveDelay(a.autoSaveDelayMs - 250)
		return a.redrawSettings(ctx)
	case action == "autosave-delay-inc":
		a.setAutoSaveDelay(a.autoSaveDelayMs + 250)
		return a.redrawSettings(ctx)
	case strings.HasPrefix(action, "fps:"):
		raw := strings.TrimPrefix(action, "fps:")
		if raw == "-1" || raw == "uncapped" {
			a.SetMaxFPS(FPSUncapped)
			return a.redrawSettings(ctx)
		}
		v := 0
		for _, c := range raw {
			if c < '0' || c > '9' {
				v = -99
				break
			}
			v = v*10 + int(c-'0')
		}
		a.SetMaxFPS(v)
		return a.redrawSettings(ctx)
	case action == "branch-picker":
		a.branchOpen = !a.branchOpen
		a.branchQuery = ""
		if !a.branchOpen {
			a.refresh()
			break
		}
		a.refresh()
		if err := a.page.Redraw(ctx); err != nil {
			return err
		}
		return a.focusAfterLayout(ctx, "branch-filter")
	case strings.HasPrefix(action, "open:"):
		path := strings.TrimPrefix(action, "open:")
		if (a.ctrl || a.shift) && !a.editing {
			a.clearDoubleClick()
			return a.clickTreeSelect(ctx, path)
		}
		a.clearExplorerSel()
		if a.clickIsDouble(action) {
			a.pinPath(a.activeGroup(), path)
		} else {
			a.openFilePreview(path)
		}
	case strings.HasPrefix(action, "dir:"):
		path := strings.TrimPrefix(action, "dir:")
		if (a.ctrl || a.shift) && !a.editing {
			return a.clickTreeSelect(ctx, path)
		}
		a.clearExplorerSel()
		a.onToggleDir(path)
	case strings.HasPrefix(action, "tab2:"):
		if index, ok := actionIndex(action, "tab2:"); ok {
			a.selectTabIn(1, index)
			if a.clickIsDouble(action) {
				a.pinTabByIndex(1, index)
			}
		}
	case strings.HasPrefix(action, "tab:"):
		if index, ok := actionIndex(action, "tab:"); ok {
			a.selectTab(index)
			if a.clickIsDouble(action) {
				a.pinTabByIndex(0, index)
			}
		}
	}

	return a.page.Form().Focus(ctx, "")
}

// onChange keeps the filter and the palette query in app state after the
// binder writes the fields. Single-line inputs clamp to maxFieldLen runes;
// the templates carry the same maxlength so the engine clamps typing and
// paste, while this covers restored sessions and programmatic sets.
func (a *App) onChange(ctx context.Context, box ownframe.Box) error {
	switch box.ID {
	case "test-filter":
		if next := clampFieldLen(a.view.TestFilter); next != a.tests.filter {
			a.tests.filter, a.tests.offset, a.tests.topKey = next, 0, ""
			a.refresh()
		}
	case "filter":
		next := clampFieldLen(a.view.Filter)
		if next == a.filter {
			return nil
		}

		a.filter = next
		a.treeOffset = 0
		a.refresh()
	case "find":
		next := clampFieldLen(a.view.FindQuery)
		if next == a.findQuery {
			return nil
		}

		a.patchFindQuery(ctx, next)
	case "find-replace":
		next := clampFieldLen(a.view.ReplaceQuery)
		if next == a.replaceQuery {
			return nil
		}

		a.replaceQuery = next
		a.refresh()
	case "branch-filter":
		next := clampFieldLen(a.view.BranchQuery)
		if next == a.branchQuery {
			return nil
		}

		a.branchQuery = next
		a.refresh()
	case cardAskInput:
		a.cardDraft = a.view.CardDraft
	case "opencode-prompt":
		a.onOpenCodePromptChange(a.view.OpenCodePrompt)
	case "reviewer-name":
		a.review.formName = clampFieldLen(a.view.ReviewerName)
	case "reviewer-focus":
		a.review.formFocus = a.view.ReviewerFocus
	case openCodeModelFilterID:
		a.onOpenCodeModelFilterChange(a.view.ModelFilter)
	case "palette":
		next := clampFieldLen(a.view.PaletteQuery)
		if next == a.paletteQuery {
			return nil
		}

		a.paletteQuery = next
		a.paletteIndex = 0

		// The symbol overlay filters on the mirrored query.
		if a.paletteMode == paletteModeSymbols {
			a.symbolQuery = next
		}

		prev := a.view
		a.view = a.buildView()
		if a.patchPaletteList(ctx, &prev, &a.view) {
			return nil
		}
		a.publishPreviewImages()
		a.publishView()
		a.persistSession()
	case "keymap-import-file":
		path := a.view.KeymapImportPath
		a.view.KeymapImportPath = ""
		a.page.Form().SetFormValue(box.ID, "")
		if path == "" {
			return nil
		}
		report, err := a.importVSCodeKeymapFile(path)
		if err != nil {
			a.showToast("error", "Keymap import failed", err.Error())
		} else if report.Imported == 0 {
			a.showToast("info", "No supported shortcuts", fmt.Sprintf("%d entries skipped; existing bindings were kept.", report.Skipped))
		} else {
			a.showToast("success", "Keymap imported", fmt.Sprintf("%d shortcuts applied; %d entries skipped.", report.Imported, report.Skipped))
		}
		a.refresh()
		return a.page.Redraw(ctx)
	case "editor":
		a.applyEditText(a.view.EditText)
	case "workspace-search":
		next := clampFieldLen(a.view.SearchQuery)
		if next == a.searchQuery {
			return nil
		}

		a.searchQuery = next
		a.searchIndex = 0
		a.runWorkspaceSearch(ctx)
	case "workspace-replace":
		next := clampFieldLen(a.view.SearchReplace)
		if next == a.searchReplace {
			return nil
		}

		a.searchReplace = next
		a.refresh()
	case "excludes-scan":
		next := a.view.ScanText
		if next == a.scanDraftText() && a.scanTouched {
			return nil
		}

		a.scanDraft, a.scanTouched = next, true
		a.noteInvalidGlobs()
		a.refresh()
	case "excludes-search":
		next := a.view.SearchText
		if next == a.searchDraftText() && a.searchTouched {
			return nil
		}

		a.searchDraft, a.searchTouched = next, true
		a.noteInvalidGlobs()
		a.refresh()
	case "project-path", "drawer-path":
		next := clampFieldLen(a.view.ProjectQuery)
		if next == a.projectQuery {
			return nil
		}

		a.projectQuery = next
		a.refresh()
	case "browse-filter":
		next := clampFieldLen(a.view.BrowseQuery)
		if next == a.browseFilter {
			return nil
		}

		a.browseFilter = next
		a.browseList.reset()
		a.refresh()
	case "commit-message":
		next := a.view.CommitMessage
		if next == a.commitDialogMsg {
			return nil
		}

		a.commitDialogMsg = next
		a.refresh()
	case "explorer-input":
		next := clampFieldLen(a.view.ExplorerInputValue)
		if next == a.explorerInput.Value {
			return nil
		}

		a.explorerInput.Value = next
		a.refresh()
	}

	return nil
}

func findBoxID(boxes []ownframe.Box, id string) (ownframe.Box, bool) {
	for _, box := range boxes {
		if box.ID == id {
			return box, true
		}
	}

	return ownframe.Box{}, false
}

// onWheel scrolls the explorer tree, the changed-file list, the history list,
// or the unwrapped editor under the pointer. A vertical wheel over the editor
// returns false so the window can pan a long file. Ctrl+wheel does not zoom
// this page.
func (a *App) onWheel(ctx context.Context, x, y, dx, dy float64) (bool, error) {
	if a.confirmOpen {
		// The changed-on-disk comparison scrolls; every other dialog just
		// keeps the page from panning behind it.
		if (a.confirmKind == confirmKindExternal || a.confirmKind == historyCompare) && a.extCompare.open && dy != 0 {
			a.extCompare.scrollBy(a.extCompare.wheelRows(-dy * treeWheelRows))
			a.refresh()

			return true, a.page.Redraw(ctx)
		}

		return true, nil
	}

	// Ctrl+wheel zooms the layout like the keyboard chords. The window
	// leaves the wheel to the page because wheel zoom is off.
	if a.ctrl && dy != 0 {
		if dy > 0 {
			return true, a.zoomIn(ctx)
		}

		return true, a.zoomOut(ctx)
	}

	if a.graphWheel(dy) {
		return true, a.page.Redraw(ctx)
	}

	if a.searchOpen {
		sx, sy := a.page.Scroll().ScrollOffset()
		x -= float64(sx)
		y -= float64(sy)
		box, ok := findBoxID(a.page.Boxes(), "search-results")
		if ok && dy != 0 && x >= box.X && x <= box.X+box.W && y >= box.Y && y <= box.Y+box.H {
			rows := a.searchScroll.WheelRows(-dy * treeWheelRows)
			if rows != 0 {
				a.scrollSearchTo(a.searchScroll.Offset + rows)
			}
			return true, a.page.Redraw(ctx)
		}
		return true, nil
	}
	if a.settingsOpen {
		return true, a.settingsWheelAt(ctx, x, y, dy)
	}
	if a.paletteOpen && a.view.Palette.Scroll && dy != 0 {
		sx, sy := a.page.Scroll().ScrollOffset()
		px, py := x-float64(sx), y-float64(sy)
		box, ok := findBoxID(a.page.Boxes(), "palette-panel")
		if ok && px >= box.X && px <= box.X+box.W && py >= box.Y && py <= box.Y+box.H {
			if rows := a.palScroll.WheelRows(-dy * treeWheelRows); rows != 0 {
				a.scrollPaletteTo(a.palScroll.Offset + rows)
			}

			return true, a.page.Redraw(ctx)
		}
	}
	if a.paletteOpen || a.branchOpen {
		return false, nil
	}

	if a.navWheel(x, y, dy) {
		return true, a.page.Redraw(ctx)
	}

	scrollX, scrollY := a.page.Scroll().ScrollOffset()
	x -= float64(scrollX)
	y -= float64(scrollY)

	if a.problemsOpen {
		box, ok := findBoxID(a.page.Boxes(), "workspace-problems")
		if ok && x >= box.X && x < box.X+box.W && y >= box.Y && y < box.Y+box.H {
			if rows := a.problemScroll.WheelRows(-dy * treeWheelRows); rows != 0 {
				a.scrollProblems(rows)
				return true, a.page.Redraw(ctx)
			}
			return true, nil
		}
	}

	if handled, err := a.testWheelAt(ctx, x, y, dy); handled || err != nil {
		return handled, err
	}

	if a.reviewWheelAt(x, y, dy) || a.openCodeWheelAt(x, y, dy) {
		return true, a.page.Redraw(ctx)
	}

	if a.termOpen && dy != 0 {
		box, ok := findBoxID(a.page.Boxes(), "term-body")
		if ok && x >= box.X && x <= box.X+box.W && y >= box.Y && y <= box.Y+box.H {
			delta := int(-dy * treeWheelRows)
			a.termScroll = terminalScrollBy(a.termScroll, a.terminalMaxScroll(), delta)
			a.refresh()

			return true, a.page.Redraw(ctx)
		}
	}

	if handled, err := a.browseWheelAt(ctx, x, y, dy); handled || err != nil {
		return handled, err
	}

	if !a.wrapNow() && ((dx != 0) || (a.shift && dy != 0)) && a.isOverEditor(x, y) {
		delta := -dx
		if dx == 0 && a.shift && dy != 0 {
			delta = -dy
		}

		step := int(delta * float64(hscrollWheelStep))
		if step == 0 && delta != 0 {
			if delta > 0 {
				step = 1
			} else {
				step = -1
			}
		}

		// In split mode the hovered pane owns the gesture: the right pane
		// is tested first so the shared gutter never steals it.
		group := 0
		if a.split && a.mode == "explorer" {
			group = a.focusedScrollGroup()
			for g := a.groupCount() - 1; g >= 0; g-- {
				if a.isOverPane(g, x, y) {
					group = g
					break
				}
			}
		}

		a.scrollHorizontalFor(group, step)

		return true, a.page.Redraw(ctx)
	}

	if dy == 0 {
		return false, nil
	}

	if a.mode == "changes" && a.view.Diff.Scroll {
		box, ok := findBoxID(a.page.Boxes(), "changes-list")
		if ok && x >= box.X && x <= box.X+box.W && y >= box.Y && y <= box.Y+box.H {
			rows := a.changesScroll.WheelRows(-dy * treeWheelRows)
			if rows != 0 {
				a.scrollChanges(rows)
			}

			return true, a.page.Redraw(ctx)
		}
	}

	if a.mode == "changes" && a.view.History.Visible {
		box, ok := findBoxID(a.page.Boxes(), "history-pane")
		if ok && x >= box.X && x <= box.X+box.W && y >= box.Y && y <= box.Y+box.H {
			rows := a.historyScroll.WheelRows(-dy * treeWheelRows)
			if rows != 0 {
				a.scrollHistory(ctx, rows)
			}

			return true, a.page.Redraw(ctx)
		}
	}

	if a.mode == "explorer" {
		if a.split {
			for g := a.groupCount() - 1; g >= 0; g-- {
				if a.isOverPane(g, x, y) {
					a.scrollEditorGroupByWheel(g, dy)

					return true, a.page.Redraw(ctx)
				}
			}
		}

		if !a.view.TreeScroll {
			return false, nil
		}

		tree, ok := findBoxID(a.page.Boxes(), "tree-pane")
		if !ok {
			return false, nil
		}

		if x < tree.X || x > tree.X+tree.W || y < tree.Y || y > tree.Y+tree.H {
			a.treeWheelAccum = 0

			return false, nil
		}

		a.treeWheelAccum += -dy * treeWheelRows
		rows := int(a.treeWheelAccum)
		a.treeWheelAccum -= float64(rows)

		if rows == 0 {
			return true, nil
		}

		a.treeOffset += rows
		a.clampTreeOffset(a.view.TreeTotal)
		err := a.showTreeScroll(ctx)
		a.keepTreeFocus(ctx)

		return true, err
	}

	return false, nil
}

// keepTreeFocus moves focus to the first visible row when a wheel scroll
// carried the focused row out of the window.
func (a *App) keepTreeFocus(ctx context.Context) {
	focus := a.page.Form().FocusID()
	if !strings.HasPrefix(focus, "tree-") {
		return
	}

	path := strings.TrimPrefix(focus, "tree-")

	for _, row := range a.view.Tree {
		if row.Path == path {
			return
		}
	}

	if len(a.view.Tree) > 0 {
		_ = a.page.Form().Focus(ctx, "tree-"+a.view.Tree[0].Path)
	}
}

// scrollTree moves the explorer window by rows.
func (a *App) scrollTree(rows int) {
	a.treeOffset += rows
	a.clampTreeOffset(a.view.TreeTotal)
	a.refresh()
}

// onHover shows the commit message card while a history row is hovered.
func (a *App) onHover(ctx context.Context, _, next ownframe.Box) (bool, error) {
	if a.historyDrag {
		return false, nil
	}
	if a.hoverCoverage(next) {
		return false, nil
	}

	short := ""
	path := ""

	switch {
	case strings.HasPrefix(next.ID, "tree-"):
		path = strings.TrimPrefix(next.ID, "tree-")
	case strings.HasPrefix(next.ID, "tab-") && !strings.HasPrefix(next.ID, "tab-close-") && next.ID != "tab-details":
		if index, ok := actionIndex(next.ID, "tab-"); ok && index < len(a.tabs) {
			path = a.tabs[index]
		}
	case strings.HasPrefix(next.ID, "tab2-") && !strings.HasPrefix(next.ID, "tab2-close-"):
		if index, ok := actionIndex(next.ID, "tab2-"); ok && index < len(a.tabs2) {
			path = a.tabs2[index]
		}
	}

	if strings.HasPrefix(path, "close") || strings.HasPrefix(path, "working") || strings.HasPrefix(path, "details") {
		path = ""
	}

	if path != "" {
		if doc := a.docs[path]; doc != nil {
			if path != a.hoverPath {
				a.patchHoverPath(ctx, path)
			}

			return false, nil
		}

		for _, file := range a.ws.Files {
			if file.Path == path {
				if path != a.hoverPath {
					a.patchHoverPath(ctx, path)
				}

				return false, nil
			}
		}
	}

	if strings.HasPrefix(next.ID, "commit-") &&
		!strings.HasPrefix(next.ID, "commit-file-") &&
		!strings.HasPrefix(next.ID, "commit-open-") {
		short = strings.TrimPrefix(next.ID, "commit-")
	}

	if short == a.hoverCommit && path == "" && a.hoverPath == "" {
		return false, nil
	}

	if short == a.hoverCommit && a.hoverPath != "" {
		a.patchHoverPath(ctx, "")
		return false, nil
	}

	a.hoverCommit = short
	a.hoverPath = ""
	a.refresh()

	return false, nil
}

// treeKeyDown moves focus through the visible explorer rows.
func (a *App) treeKeyDown(ctx context.Context, key string) (bool, error) {
	focus := a.page.Form().FocusID()
	if focus == "tree-up" || focus == "tree-down" {
		switch key {
		case "arrowdown", "pagedown":
			a.scrollTree(a.treeVisibleRows() - 1)
		case "arrowup", "pageup":
			a.scrollTree(-(a.treeVisibleRows() - 1))
		default:
			return false, nil
		}

		a.refresh()

		return true, a.page.Redraw(ctx)
	}

	if !strings.HasPrefix(focus, "tree-") || focus == "tree-scroll" {
		return false, nil
	}

	path := strings.TrimPrefix(focus, "tree-")
	index := -1

	for i, row := range a.view.Tree {
		if row.Path == path {
			index = i

			break
		}
	}

	stickyIndex := -1

	for i, row := range a.view.StickyTree {
		if row.Path == path {
			stickyIndex = i

			break
		}
	}

	if index < 0 && stickyIndex < 0 {
		return false, nil
	}

	// Explorer file ops: Delete opens the delete confirm, F2 opens the
	// inline rename prompt. Both gate on explorerOpReady so overlays,
	// text fields, and missing selection keep their keys.
	if a.explorerOpReady() {
		switch key {
		case "delete", "del":
			targets := a.explorerDeleteTargets(path)
			if len(targets) == 0 {
				return true, nil
			}

			a.openExplorerDeleteConfirm(targets)
			a.refresh()

			return true, a.page.Redraw(ctx)
		case "f2":
			if _, ok := a.lookupTreePath(path); !ok {
				return true, nil
			}

			if err := a.beginExplorerInput(ctx, explorerInputRename, "", path); err != nil {
				return true, err
			}

			return true, nil
		}
	}

	if key == "space" {
		var isDir bool

		if index >= 0 {
			isDir = a.view.Tree[index].Dir
		} else {
			isDir = a.view.StickyTree[stickyIndex].Dir
		}

		if isDir {
			a.onToggleDir(path)
			if err := a.page.Redraw(ctx); err != nil {
				return true, err
			}

			return true, a.page.Form().Focus(ctx, focus)
		}

		a.openFilePreview(path)
		if err := a.page.Redraw(ctx); err != nil {
			return true, err
		}

		return true, a.page.Form().Focus(ctx, focus)
	}

	// Enter on a tree file row pins it (open-then-pin when not open). There
	// is no press-count for a real double-click, so Enter/Ctrl+K/menu carry
	// the pin action.
	if key == "enter" {
		var isDir bool

		if index >= 0 {
			isDir = a.view.Tree[index].Dir
		} else {
			isDir = a.view.StickyTree[stickyIndex].Dir
		}

		if !isDir {
			a.pinPath(a.activeGroup(), path)
			if err := a.page.Redraw(ctx); err != nil {
				return true, err
			}

			return true, a.page.Form().Focus(ctx, focus)
		}
	}

	switch key {
	case "arrowdown":
		if index+1 >= len(a.view.Tree) {
			a.scrollTree(1)
			if err := a.page.Redraw(ctx); err != nil {
				return true, err
			}

			index = 0
		} else {
			index++
		}
	case "arrowup":
		if index == 0 {
			a.scrollTree(-1)
			if err := a.page.Redraw(ctx); err != nil {
				return true, err
			}

			index = 0
		} else {
			index--
		}
	case "pagedown":
		a.scrollTree(a.treeVisibleRows() - 1)
		if err := a.page.Redraw(ctx); err != nil {
			return true, err
		}

		index = 0
	case "pageup":
		a.scrollTree(-(a.treeVisibleRows() - 1))
		if err := a.page.Redraw(ctx); err != nil {
			return true, err
		}

		index = len(a.view.Tree) - 1
	case "home":
		a.treeOffset = 0
		a.refresh()

		if err := a.page.Redraw(ctx); err != nil {
			return true, err
		}

		index = 0
	case "end":
		a.treeOffset = a.maxTreeOffset(a.view.TreeTotal)
		a.refresh()

		if err := a.page.Redraw(ctx); err != nil {
			return true, err
		}

		index = len(a.view.Tree) - 1
	case "arrowright":
		if a.folders[path] {
			return true, nil
		}

		if a.view.Tree[index].Dir {
			a.onToggleDir(path)
			if err := a.page.Redraw(ctx); err != nil {
				return true, err
			}
		}

		return true, a.page.Form().Focus(ctx, focus)
	case "arrowleft":
		if a.folders[path] {
			a.onToggleDir(path)
			if err := a.page.Redraw(ctx); err != nil {
				return true, err
			}

			return true, a.page.Form().Focus(ctx, focus)
		}

		parent := dirName(path)
		if parent == "." || parent == "" {
			return true, nil
		}

		visible := false

		for _, row := range a.view.Tree {
			if row.Path == parent {
				visible = true

				break
			}
		}

		if !visible {
			index := 0
			if treeRowIndex(a.ws.Tree, a.folders, parent, &index) {
				a.treeOffset = max(0, index-treeParentPad)
				a.refresh()

				if err := a.page.Redraw(ctx); err != nil {
					return true, err
				}
			}
		}

		return true, a.page.Form().Focus(ctx, "tree-"+parent)
	default:
		return false, nil
	}

	if index >= 0 && index < len(a.view.Tree) {
		return true, a.page.Form().Focus(ctx, "tree-"+a.view.Tree[index].Path)
	}

	return true, nil
}

// dialogOpen reports whether a dialog, menu or palette with a backdrop covers
// the workspace.
func (a *App) dialogOpen() bool {
	return a.paletteOpen || a.branchOpen || a.searchOpen || a.settingsOpen || a.confirmOpen ||
		a.commitDialogOpen || a.fileMenu || a.browseOpen || a.graphShowing()
}

// dialogThumbs are the scrollbars inside dialogs, the only drags that work
// while one is open.
var dialogThumbs = map[string]bool{
	"search-thumb": true, "pal-thumb": true, "browse-thumb": true,
	"browse-scroll": true, "settings-thumb": true, "settings-rail": true,
}

// dialogFields are the text fields inside dialogs. The box under a press on
// one can be a plain span, so the tag alone does not identify them.
var dialogFields = map[string]bool{
	"keymap-import-file": true, "excludes-scan": true, "excludes-search": true,
	"opencode-api-key": true, "opencode-model": true, "mcp-name": true, "mcp-command": true,
	"opencode-subagent-model": true, "opencode-explore-model": true,
	"workspace-search": true, "workspace-replace": true, "palette": true,
	"commit-message": true, "browse-filter": true, "project-path": true,
	"reviewer-name": true, "reviewer-focus": true,
}

// dialogPress is a press on a dialog button or backdrop that the app took.
// The window clicks it itself while the pointer stays within windowSlop of the
// start. Past that it does not, so the app clicks a press that only wobbled,
// as a touchpad tap does.
type dialogPress struct {
	box       ownframe.Box
	x, y, far float64
}

const (
	windowSlop = 8  // ownframe's touchSlop
	wobbleSlop = 32 // a press that went further was a drag
)

// onDragStart claims the history divider or the explorer thumb.
func (a *App) onDragStart(ctx context.Context, box ownframe.Box) (bool, error) {
	a.editorPressClaimed = false
	a.dialogPress = dialogPress{}
	a.editorPressHandled = false
	a.thumbDy = 0
	if a.termSel.text != "" && !a.menuOpen && !keepsTerminalSelection(box.ID) {
		// A press anywhere else drops the terminal highlight.
		a.clearTerminalSelection()
		a.refresh()
		if err := a.page.Redraw(ctx); err != nil {
			return false, err
		}
	}
	if a.dialogOpen() && !dialogThumbs[box.ID] {
		// Returning here stops every app drag. Taking the press also stops
		// the page text selection, which can reach text behind the dialog.
		// A label inside a button has no action of its own, so buttons are
		// taken too. Fields are left for their own caret drag.
		field := dialogFields[box.ID] || box.Tag == "input" || box.Tag == "textarea"
		if !field {
			a.dialogPress = dialogPress{box: box}
		}
		return !field, nil
	}
	// The inline card roams by its header in every direction. Buttons inside
	// carry their own ids, so they never reach this branch.
	if box.ID == "inline-card" && a.inlineCard.Show {
		a.cardDrag = true
		a.cardDx = 0
		a.cardDy = 0
		a.cardStartLeft = a.inlineCard.Left
		a.cardStartTop = a.inlineCard.Top
		return true, nil
	}
	if box.ID == openCodeDockGripID && a.openCode.panelOpen {
		a.startOpenCodeDockDrag()
		return true, nil
	}
	if box.ID == "term-body" && a.termOpen {
		a.termSel = termSelection{dragging: true}
		return true, nil
	}
	if box.ID == "term-resize" && (a.termOpen || a.problemsOpen) {
		a.termDrag = true
		a.termDragStartH = int(float64(a.termPanelHeight()) / a.uiZoom())
		a.termDragDy = 0
		a.termFocus = a.termOpen

		return true, nil
	}
	if box.ID == "editor-scroll-thumb" || box.ID == "editor-scroll-thumb-2" {
		group := 0
		if box.ID == "editor-scroll-thumb-2" {
			group = 1
		}
		return a.startEditorScrollDrag(group), nil
	}
	if box.ID == "minimap" || box.ID == "minimap-view" || box.ID == "minimap-2" || box.ID == "minimap-view-2" || strings.HasPrefix(box.Action, "minimap:") {
		group := 0
		if box.ID == "minimap-2" || box.ID == "minimap-view-2" {
			group = 1
		} else if a.split && box.ID == "" {
			if mm2, ok := a.page.BoxByID("minimap-2"); ok && box.X >= mm2.X {
				group = 1
			}
		}
		return a.startMinimapDrag(group), nil
	}
	if box.ID == "split-divider" && a.split && a.mode == "explorer" {
		a.splitDrag = splitDividerDrag{active: true, start: a.splitRatio}
		if err := a.page.Form().Focus(ctx, "split-divider"); err != nil {
			return false, err
		}

		return true, nil
	}
	if box.ID == "search-thumb" && a.searchOpen && a.view.Search.Scroll {
		track := a.view.Search.TrackHeight
		thumb := a.view.Search.ScrollHeight
		if track <= thumb {
			return false, nil
		}
		a.searchDrag = true
		a.searchDragAt = a.searchScroll.Offset
		a.searchDragScale = float64(a.searchMaxOffset(a.searchReplacer())) / float64(track-thumb)
		return true, nil
	}
	if box.ID == "pal-thumb" && a.paletteOpen && a.view.Palette.Scroll {
		track, thumb := a.view.Palette.TrackHeight, a.view.Palette.ScrollHeight
		if track <= thumb {
			return false, nil
		}
		items := a.paletteItems(a.paletteRows())
		a.palDrag = true
		a.palDragAt = a.palScroll.Offset
		a.palDragScale = float64(a.paletteMaxOffset(items, a.paletteListRoom())) / float64(track-thumb)
		return true, nil
	}
	if a.startTabDrag(box) {
		return true, nil
	}
	if a.startTreeDrag(box) {
		return true, nil
	}
	if a.onDragClaim(box) {
		a.editorPressClaimed = true
		return true, nil
	}

	if box.ID == "history-thumb" && a.mode == "changes" && a.view.History.Scroll {
		visible := a.historyVisibleRows()
		track := a.historyTrackHeight()
		thumb := a.view.History.ScrollHeight
		total := len(a.commits.Commits)
		if total <= visible || track <= thumb {
			return false, nil
		}

		a.historyListDrag = true
		a.historyListAt = a.historyScroll.Offset
		a.historyListScale = float64(total-visible) / float64(track-thumb)

		return true, nil
	}

	if box.ID == "changes-thumb" && a.mode == "changes" && a.view.Diff.Scroll {
		visible := a.changeVisibleRows()
		track := a.changesTrackHeight()
		thumb := a.view.Diff.ScrollHeight
		total, _ := a.changeListShape()
		if total <= visible || track <= thumb {
			return false, nil
		}

		a.changesDrag = true
		a.changesDragAt = a.changesScroll.Offset
		a.changesScale = float64(total-visible) / float64(track-thumb)

		return true, nil
	}

	if box.ID == "tree-thumb" && a.mode == "explorer" && a.view.TreeScroll {
		visible := a.treeVisibleRows()
		track := visible * a.zx(treeRowH)
		thumb := a.view.TreeThumbH
		total := a.view.TreeTotal

		if total <= visible || track <= thumb {
			return false, nil
		}

		a.treeDrag = true
		a.treeDragAt = a.treeOffset
		a.treeScale = float64(total-visible) / float64(track-thumb)

		return true, nil
	}

	if box.ID == "browse-thumb" && a.browseOpen && a.view.BrowseScroll {
		track := a.browseTrackHeight()
		thumb := a.view.BrowseThumbH
		total := len(a.browseFilteredEntries())
		if total <= browseListVisible || track <= thumb {
			return false, nil
		}

		a.browseDrag = true
		a.browseDragAt = a.browseList.Offset
		a.browseDragScale = float64(total-browseListVisible) / float64(track-thumb)

		return true, nil
	}

	if box.ID == "browse-scroll" && a.browseOpen && a.view.BrowseScroll {
		track := a.browseTrackHeight()
		thumb := a.view.BrowseThumbH
		total := len(a.browseFilteredEntries())
		if total <= browseListVisible || track <= thumb {
			return false, nil
		}

		a.browseDrag = true
		a.browseDragAt = a.browseList.Offset
		a.browseDragScale = float64(total-browseListVisible) / float64(track-thumb)

		return true, nil
	}

	if (box.ID == "settings-thumb" || box.ID == "settings-rail") && a.settingsOpen {
		return a.startSettingsThumbDrag(), nil
	}

	if (box.ID == openCodeModelThumbID || box.ID == openCodeModelRailID) && a.openCode.modelMenuOpen {
		return a.startOpenCodeModelThumbDrag(), nil
	}

	if strings.HasPrefix(box.ID, "opencode-transcript-") || strings.HasPrefix(box.ID, "opencode-history-") {
		if a.startOpenCodeRailDrag(box.ID) {
			return true, nil
		}
	}

	if box.ID == reviewDividerID {
		a.startReviewDrag()
		if err := a.page.Form().Focus(ctx, reviewDividerID); err != nil {
			return false, err
		}

		return true, nil
	}

	if box.ID == "drawer-resize" {
		a.drawerDrag = true
		a.drawerDragExtra = a.drawerExtra
		a.drawerDx = 0
		if err := a.page.Form().Focus(ctx, "drawer-resize"); err != nil {
			return false, err
		}

		return true, nil
	}

	if box.ID != "history-divider" || !a.historyVisible() {
		return false, nil
	}

	a.historyDrag = true
	a.historyStart = float64(a.historyHeight()) / float64(a.drawerStackHeight())
	a.historyManual = true
	a.historyDy = 0
	a.hoverCommit = ""

	if err := a.page.Form().Focus(ctx, "history-divider"); err != nil {
		return false, err
	}

	return true, nil
}

// onDragMove resizes the panes or moves the explorer thumb.
func (a *App) onDragMove(ctx context.Context, dx, dy float64) error {
	// The framework reports each move as a delta from the previous point. The
	// scrollbar-thumb drags place the offset from where the drag began, so they
	// need the total travelled: accumulate it here, reset on drag start and end.
	a.thumbDy += dy
	travel := a.thumbDy
	if d := &a.dialogPress; d.box.ID != "" {
		d.x, d.y = d.x+dx, d.y+dy
		d.far = max(d.far, math.Abs(d.x), math.Abs(d.y))
	}
	if a.explDrag != nil {
		if a.moveTreeDrag(dx, dy) {
			a.refresh()
			return a.page.Redraw(ctx)
		}
		return nil
	}
	if a.tabDrag != nil {
		a.moveTabDrag(dx, dy)
		if a.tabDrag.Moved {
			a.refresh()
			return a.page.Redraw(ctx)
		}
		return nil
	}

	if a.splitDrag.active {
		a.splitDrag.dx += dx
		a.splitDrag.dy += dy

		total := a.splitAxisTotal()
		ratio := a.splitDrag.start

		if total > 0 {
			delta := a.splitDrag.dx
			if a.splitAxis == splitAxisVertical {
				delta = a.splitDrag.dy
			}
			// The pointer delta arrives in screen px; the editor geometry
			// is in page px, so it scales down by the layout zoom first
			// (the same conversion the terminal drag uses).
			ratio += (delta / a.uiZoom()) / float64(total)
		}

		// A clamped tick moves nothing: skip the refresh so a drag pinned
		// at the rail does not rebuild the view per event.
		if !a.setSplitRatio(ratio) {
			return nil
		}

		return a.page.Redraw(ctx)
	}
	if a.openCode.dockDrag {
		if !a.moveOpenCodeDockDrag(dx) {
			return nil
		}
		a.refresh()

		return a.page.Redraw(ctx)
	}
	if a.openCode.modelMenuDrag {
		if !a.moveOpenCodeModelThumbDrag(travel) {
			return nil
		}
		a.refresh()

		return a.page.Redraw(ctx)
	}
	if a.openCode.railDrag != nil {
		if !a.moveOpenCodeRailDrag(travel) {
			return nil
		}
		a.refresh()

		return a.page.Redraw(ctx)
	}
	if a.termSel.dragging {
		return a.dragTerminalSelection(ctx, dx, dy)
	}
	if a.termDrag {
		a.termDragDy += dy
		maxBase := max(termMinHeight, int(float64(a.termMaxHeight())/a.uiZoom()))
		h := a.termDragStartH - int(a.termDragDy/a.uiZoom())
		h = max(termMinHeight, min(h, maxBase))
		if h != a.termHeight {
			a.termHeight = h
			a.syncTerminalSize(ctx)
			a.refresh()
		}

		return a.page.Redraw(ctx)
	}
	if a.cardDrag {
		a.cardDx += dx
		a.cardDy += dy
		a.inlineCard.Left = a.clampCardLeft(a.cardStartLeft + int(a.cardDx+roundHalf))
		a.inlineCard.Top = a.clampCardTop(a.cardStartTop + int(a.cardDy+roundHalf))
		a.refresh()

		return a.page.Redraw(ctx)
	}
	if a.editorDrag.active {
		return a.moveEditorScrollDrag(ctx, dy)
	}
	if a.minimapDrag.active {
		return a.moveMinimapDrag(ctx, dy)
	}
	if a.searchDrag {
		a.scrollSearchTo(a.searchDragAt + int(travel*a.searchDragScale+roundHalf))
		return a.page.Redraw(ctx)
	}
	if a.palDrag {
		a.scrollPaletteTo(a.palDragAt + int(travel*a.palDragScale+roundHalf))
		return a.page.Redraw(ctx)
	}
	if a.dragSelect {
		a.selX += dx
		a.selY += dy
		if a.edit != nil && (a.edit.BoxOrigin != nil || (a.alt && a.shift)) {
			if line, col, ok := a.editPointAt(a.selX, a.selY); ok {
				a.columnSelectTo(line, col)
			}
		} else {
			a.extendEditSelection(a.selX, a.selY)
		}
		a.refreshInlineCardSelection()
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.historyListDrag {
		offset := a.historyListAt + int(travel*a.historyListScale+roundHalf)
		total := len(a.commits.Commits)
		visible := a.historyVisibleRows()
		a.historyScroll.SetOffset(offset, total, visible)
		a.maybeLoadMoreHistory(ctx)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.changesDrag {
		offset := a.changesDragAt + int(travel*a.changesScale+roundHalf)
		total, _ := a.changeListShape()
		visible := a.changeVisibleRows()
		a.changesScroll.SetOffset(offset, total, visible)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.treeDrag {
		offset := a.treeDragAt + int(travel*a.treeScale+roundHalf)
		maxOffset := a.maxTreeOffset(a.view.TreeTotal)

		if offset < 0 {
			offset = 0
		}

		if offset > maxOffset {
			offset = maxOffset
		}

		if offset == a.treeOffset {
			return nil
		}

		a.treeOffset = offset

		return a.showTreeScroll(ctx)
	}

	if a.browseDrag {
		total := len(a.browseFilteredEntries())
		maxOffset := total - browseListVisible
		if maxOffset < 0 {
			maxOffset = 0
		}
		offset := a.browseDragAt + int(travel*a.browseDragScale+roundHalf)
		if offset < 0 {
			offset = 0
		}
		if offset > maxOffset {
			offset = maxOffset
		}
		if offset == a.browseList.Offset {
			return nil
		}
		a.browseList.Offset = offset
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.settingsDrag {
		before := a.settingsScrollOffset
		a.moveSettingsThumbDrag(travel)
		if a.settingsScrollOffset == before {
			return nil
		}
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.drawerDrag {
		a.drawerDx += dx
		extra := a.drawerDragExtra + int(a.drawerDx+roundHalf)
		if extra < 0 {
			extra = 0
		}
		if extra > drawerMaxExtra {
			extra = drawerMaxExtra
		}
		if extra == a.drawerExtra {
			return nil
		}
		a.setDrawerExtra(extra)
		a.persistSession()

		return a.page.Redraw(ctx)
	}

	if a.review.dragging {
		if !a.dragReview(dy) {
			return nil
		}
		return a.page.Redraw(ctx)
	}

	if !a.historyDrag {
		return nil
	}

	a.historyDy += dy

	body := float64(a.drawerStackHeight())
	if body <= 0 {
		return nil
	}

	ratio := a.historyStart - a.historyDy/body
	if ratio < historyMinRatio {
		ratio = historyMinRatio
	}

	if ratio > historyMaxRatio {
		ratio = historyMaxRatio
	}

	if ratio == a.historyRatio {
		return nil
	}

	a.historyRatio = ratio
	a.refresh()

	return a.page.Redraw(ctx)
}

// onDragEnd releases the history divider.
func (a *App) onDragEnd(ctx context.Context) error {
	a.thumbDy = 0
	press := a.dialogPress
	a.dialogPress = dialogPress{}
	if press.far > windowSlop && press.far <= wobbleSlop {
		return a.onClick(ctx, press.box)
	}
	if a.termSel.dragging {
		a.termSel.dragging = false
		a.focusTerminal(ctx)
		return a.page.Redraw(ctx)
	}
	if a.explDrag != nil {
		return a.finishTreeDrag(ctx)
	}
	if a.tabDrag != nil {
		group, index, moved := a.finishTabDrag()
		if moved {
			a.selectTabIn(group, index)
			a.persistSession()
		} else {
			a.refresh()
		}
		return a.page.Redraw(ctx)
	}
	if a.splitDrag.active {
		a.splitDrag = splitDividerDrag{}
		a.persistSession()
		a.refresh()

		return a.page.Form().Focus(ctx, "")
	}

	if a.openCode.dockDrag {
		a.openCode.dockDrag = false
		a.persistOpenCodeDockWidth()
		a.syncTerminalSize(ctx)
		a.refresh()

		return a.page.Redraw(ctx)
	}
	if a.openCode.modelMenuDrag {
		a.openCode.modelMenuDrag = false
		a.openCode.modelMenuDragScale = 0
		return nil
	}
	if a.openCode.railDrag != nil {
		a.openCode.railDrag = nil
		return nil
	}

	if a.termDrag {
		a.termDrag = false
		a.termDragDy = 0
		a.syncTerminalSize(ctx)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	a.editorDrag.active = false
	a.minimapDrag.active = false
	wasSelect := a.dragSelect
	wasSearch := a.searchDrag
	wasBrowse := a.browseDrag
	a.dragSelect = false
	if wasSelect && a.edit != nil {
		a.edit.BoxOrigin = nil
	}
	a.searchDrag = false
	a.searchDragScale = 0
	a.palDrag = false
	a.historyDrag = false
	a.historyDy = 0
	if a.review.dragging {
		a.review.dragging = false
		a.refresh() // drops the highlight and saves the new height
	}
	a.treeDrag = false
	a.treeScale = 0
	a.changesDrag = false
	a.changesScale = 0
	a.historyListDrag = false
	a.historyListScale = 0
	a.browseDrag = false
	a.browseDragScale = 0
	a.settingsDrag = false
	a.settingsDragScale = 0
	a.drawerDrag = false
	a.drawerDx = 0
	if a.cardDrag {
		a.stampCardOffset()
	}
	a.cardDrag = false
	a.cardDx = 0
	a.cardDy = 0
	if wasBrowse && a.browseOpen {
		return a.page.Form().Focus(ctx, "browse-filter")
	}
	if wasSearch && a.searchOpen {
		return a.page.Form().Focus(ctx, "workspace-search")
	}

	if wasSelect {
		a.refresh()

		return a.page.Redraw(ctx)
	}

	return nil
}

// plainCaretKey turns the window's combined name for a caret key, such as
// "ctrl+shift+arrowup", into "arrowup" with the modifiers tracked in App, which
// is what every handler compares with. "alt+arrowleft" keeps its prefix: the
// handlers know that name. Combined names of other keys pass unchanged.
func (a *App) plainCaretKey(key string) string {
	i := strings.LastIndex(key, "+")
	if i < 0 {
		return key
	}

	switch key[i+1:] {
	case "arrowleft", "arrowright", "arrowup", "arrowdown", "home", "end":
	default:
		return key
	}

	name := key[i+1:]

	for mod := range strings.SplitSeq(key[:i], "+") {
		switch mod {
		case "ctrl":
			a.ctrl = true
		case "shift":
			a.shift = true
		case "alt":
			name = "alt+" + name
		}
	}

	return name
}

// onKeyDown maps the single-key shortcuts and tracks the modifiers that the
// window sends as separate key events.
func (a *App) onKeyDown(ctx context.Context, key string) error {
	key = a.plainCaretKey(key)

	switch key {
	case "control", "controlleft", "controlright", "meta", "metaleft", "metaright":
		a.ctrl = true

		return nil
	case "shift", "shiftleft", "shiftright":
		a.shift = true

		return nil
	case "alt", "altleft", "altright":
		a.alt = true

		return nil
	}
	// The window follows an Enter press with a separate Submit.
	switch key {
	case "enter", "numpadenter", "ctrl+enter", "ctrl+numpadenter":
		a.enterTaken = a.fieldOwnsKeys() || a.popup.open && a.popup.isList() && len(a.popup.matches) > 0
	}

	if a.notificationOpen && key == "escape" {
		a.closeNotificationCenter()
		return a.page.Redraw(ctx)
	}

	if a.graphKeyDown(key) {
		return a.page.Redraw(ctx)
	}

	if a.popupKeyDown(key) {
		return a.page.Redraw(ctx)
	}

	if a.navKeyDown(key) {
		return a.page.Redraw(ctx)
	}

	if a.page != nil && a.page.Form().FocusID() == "opencode-prompt" && a.openCodeMentionKey(key) {
		return a.page.Redraw(ctx)
	}

	// Ctrl+Enter sends the chat prompt, or queues it while a turn runs.
	if a.page != nil && a.page.Form().FocusID() == "opencode-prompt" && (strings.HasPrefix(key, "ctrl+") || a.ctrl) &&
		strings.HasSuffix(key, "enter") {
		return a.opencodePanelAction(ctx, "opencode-session-prompt")
	}

	if handled, err := a.dispatchKeyStage(ctx, keyStagePreTerminal, key); handled || err != nil {
		return err
	}

	// The shell owns the keyboard while the terminal is focused. This sits
	// before every global shortcut so typing w, r, n, or a navigation chord
	// reaches the shell instead of closing tabs or moving the editor.
	if !a.confirmOpen {
		if handled, err := a.handleTerminalKey(ctx, key); handled || err != nil {
			return err
		}
	}

	if handled, err := a.dispatchKeyStage(ctx, keyStagePostTerminal, key); handled || err != nil {
		return err
	}

	if handled, err := a.externalCompareKey(ctx, key); handled || err != nil {
		return err
	}

	if a.confirmOpen && (key == "escape" || key == "enter" && a.page.Form().FocusID() == "confirm-cancel") {
		if a.confirmKind == historyPurge || a.confirmKind == historyCompare || a.confirmKind == historyUnsafe {
			return a.cancelConfirm(ctx)
		}
		a.closeConfirm()

		return a.page.Redraw(ctx)
	}

	if a.confirmOpen && key == "enter" {
		if a.confirmKind == confirmKindReplaceAll {
			a.closeConfirm()

			if err := a.startReplaceApply(ctx); err != nil {
				return err
			}

			return a.page.Redraw(ctx)
		}
		if unsavedKind(a.confirmKind) {
			if err := a.confirmUnsavedSave(ctx); err != nil {
				return err
			}
		} else if err := a.confirmDiscard(ctx); err != nil {
			return err
		}

		return a.page.Redraw(ctx)
	}

	if a.confirmOpen && a.confirmKind == confirmKindExternal && a.recovered(a.extPath) && !a.ctrl && !a.shift {
		switch key {
		case "c":
			a.openExternalCompare()
			return a.page.Redraw(ctx)
		case "p":
			return a.recoverCopy(ctx)
		}
	}
	if a.confirmOpen && a.confirmKind == confirmKindExternal && !a.ctrl && !a.shift && key == "r" {
		if err := a.externalReload(ctx); err != nil {
			return err
		}

		return a.page.Redraw(ctx)
	}

	if a.confirmOpen && unsavedKind(a.confirmKind) && !a.ctrl && !a.shift && key == "d" {
		if err := a.confirmUnsavedDontSave(ctx); err != nil {
			return err
		}

		return a.page.Redraw(ctx)
	}

	if a.commitDialogOpen && !a.confirmOpen {
		switch {
		case key == "escape":
			a.closeCommitDialog()

			return a.page.Redraw(ctx)
		case key == "enter" && a.ctrl:
			return a.submitCommitDialog(ctx)
		}

		return nil
	}

	if a.confirmOpen {
		return nil
	}

	// The inline explorer prompt owns Enter/Escape while open.
	if a.explorerInput.Open {
		if key == "escape" {
			return a.cancelExplorerInput(ctx)
		}

		if key == "enter" && a.page.Form().FocusID() == "explorer-input" {
			return a.commitExplorerInput(ctx)
		}

		if a.page.Form().FocusID() == "explorer-input" {
			return nil
		}
	}

	// A Rebind capture eats the next key: Esc cancels, anything else becomes
	// the candidate chord.
	if a.keymapCapture != "" && key == "escape" {
		a.cancelKeymapPending()
		if a.settingsOpen {
			return a.redrawSettings(ctx)
		}
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.keymapCapture != "" {
		a.processKeymapCapture(chordFromEvent(a.ctrl, a.shift, key))

		if a.settingsOpen {
			return a.redrawSettings(ctx)
		}
		return a.page.Redraw(ctx)
	}

	if a.settingsOpen && key == "escape" {
		a.settingsOpen = false
		a.refresh()
		if err := a.page.Redraw(ctx); err != nil {
			return err
		}
		return a.page.Form().Focus(ctx, "act-settings")
	}

	if a.menuOpen && key == "escape" {
		a.closeMenu()
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.browseOpen && key == "escape" {
		if a.fileAlert != "" {
			a.fileAlert = ""
			a.refresh()

			return a.page.Redraw(ctx)
		}
		if a.browseFilter != "" {
			a.browseFilter = ""
			a.page.Form().SetFormValue("browse-filter", "")
			a.browseList.reset()
			a.refresh()

			return a.page.Redraw(ctx)
		}
		a.browseOpen = false
		a.refresh()
		if err := a.page.Redraw(ctx); err != nil {
			return err
		}
		return a.page.Form().Focus(ctx, "file-menu")
	}

	if a.fileMenu && key == "escape" {
		if a.fileAlert != "" {
			a.fileAlert = ""
			a.refresh()

			return a.page.Redraw(ctx)
		}
		if a.recentOpen || a.projectOpen {
			a.recentOpen = false
			a.projectOpen = false
			a.refresh()

			return a.page.Redraw(ctx)
		}

		a.fileMenu = false
		a.projectOpen = false
		a.recentOpen = false
		a.refresh()

		return a.page.Redraw(ctx)
	}

	switch key {
	case "alt+c", "alt+r", "alt+w":
		return a.toggleMatchKeys(ctx, key)
	case "alt+l":
		if !a.ctrl && a.findOpen && !a.searchOpen {
			return a.toggleMatchKeys(ctx, key)
		}
	}

	if a.searchOpen && !a.paletteOpen && key == "space" && (a.page.Form().FocusID() == "" ||
		strings.HasPrefix(a.page.Form().FocusID(), "search-hit-")) {
		a.toggleReplaceFile(a.searchIndex)

		return a.page.Redraw(ctx)
	}

	if !a.paletteOpen && (key == "enter" || key == "space") && a.page.Edit().FocusedField() == "" {
		if id := a.page.Form().FocusID(); id != "" {
			if key == "space" && isTreeRowID(id) || strings.HasPrefix(id, testRowPrefix) {
				// Space on explorer rows belongs to treeKeyDown; test rows
				// are handled by testKeyDown and the submit that follows.
			} else if box, ok := findBoxID(a.page.Boxes(), id); ok {
				if err := a.onClick(ctx, box); err != nil {
					return err
				}

				if a.page.Form().FocusID() == "" {
					_ = a.page.Form().Focus(ctx, id)
				}

				return a.page.Redraw(ctx)
			}
		}
	}

	if a.settingsOpen {
		return nil
	}

	if handled, err := a.coverageKeyDown(ctx, key); handled || err != nil {
		return err
	}

	// A focused test row takes r and o before the single-key shortcuts.
	if handled, err := a.testKeyDown(ctx, key); handled || err != nil {
		return err
	}

	if handled, err := a.dispatchKeyStage(ctx, keyStagePreEdit, key); handled || err != nil {
		return err
	}

	if handled, err := a.handleDebugKey(ctx, key); handled || err != nil {
		return err
	}

	if isOpenCodeTextFocus(a.page.Form().FocusID()) {
		if key == "escape" && (a.openCode.modelMenuOpen || a.openCode.historyOpen) {
			a.openCode.modelMenuOpen, a.openCode.historyOpen = false, false
			a.refresh()
			// The filter box leaves with the menu, so it must not keep the keyboard.
			if a.page.Form().FocusID() == openCodeModelFilterID {
				if err := a.page.Form().Focus(ctx, ""); err != nil {
					return err
				}
			}
			return a.page.Redraw(ctx)
		}
		return nil
	}

	if a.paletteOpen && (a.paletteMode == paletteModeGoto || a.paletteMode == paletteModeSymbols || a.paletteMode == paletteModeRecent) {
		switch key {
		case "arrowdown":
			a.movePalette(1)

			return a.page.Redraw(ctx)
		case "arrowup":
			a.movePalette(-1)

			return a.page.Redraw(ctx)
		case "escape":
			return a.closePalette(ctx)
		case "enter":
			// The window submits after every Enter; see action_table.go.
			return nil
		case "tab":
			if a.paletteMode == paletteModeRecent && a.ctrl {
				delta := 1
				if a.shift {
					delta = -1
				}
				a.cycleRecentPalette(delta)

				return a.page.Redraw(ctx)
			}
		default:
			if !a.editing || !a.ctrl {
				return nil
			}
		}
	}

	if a.editing {
		return a.editKey(ctx, key)
	}

	if a.mode == "merge" && !mergeTextFocus(a.page.Form().FocusID()) {
		switch {
		case a.ctrl && key == "s":
			a.saveMergeEditor(ctx)

			return a.page.Redraw(ctx)
		case !a.ctrl && !a.shift && key == "n":
			a.mergeStep(1)

			return a.page.Redraw(ctx)
		case !a.ctrl && !a.shift && key == "p":
			a.mergeStep(-1)

			return a.page.Redraw(ctx)
		}
	}

	if handled, err := a.dispatchKeyStage(ctx, keyStageNormalPreLSP, key); handled || err != nil {
		return err
	}

	// LSP chords: Ctrl+Space completion, F2 rename, Shift+F12 references,
	// Ctrl+T workspace symbols.
	if handled, err := a.lspKeyDown(ctx, key); handled || err != nil {
		return err
	}

	if handled, err := a.dispatchKeyStage(ctx, keyStageNormalCtrl, key); handled || err != nil {
		return err
	}

	if a.ctrl && !a.shift && !a.editing && a.explorerCopyReady() && (a.keymapMatches("cut-path", key) || a.keymapMatches("copy-path", key)) {
		if done, err := a.copyExplorerSelection(ctx, a.keymapMatches("cut-path", key)); done {
			return err
		}
	}

	if handled, err := a.dispatchOverlayAndFocusKeys(ctx, key); handled || err != nil {
		return err
	}

	// Ctrl+Z / Ctrl+Y belong to the Undo/Redo chord (desktop) and must not
	// fall through to the plain-key wrap toggle below.
	if a.ctrl && (key == "z" || key == "y") {
		return nil
	}

	// Rebound chords no home branch names fire here, after every overlay and
	// editing guard, so precedence for defaults is unchanged.
	if handled, err := a.dispatchCustomKeymap(ctx, key); handled || err != nil {
		return err
	}

	if handled, err := a.dispatchKeyStage(ctx, keyStagePlain, key); handled || err != nil {
		return err
	}

	return nil
}

// onKeyUp clears modifiers and commits a recent-file selection when Ctrl is
// released, matching the standard quick-switch interaction.
func (a *App) onKeyUp(ctx context.Context, key string) error {
	switch key {
	case "control", "controlleft", "controlright", "meta", "metaleft", "metaright":
		a.ctrl = false
		if a.paletteOpen && a.paletteMode == paletteModeRecent {
			return a.submitRecentPalette(ctx)
		}
	case "shift", "shiftleft", "shiftright":
		a.shift = false
	case "alt", "altleft", "altright":
		a.alt = false
	case "escape":
		if a.paletteOpen {
			return a.closePalette(ctx)
		}
	}

	return nil
}

// onSubmit opens the selected palette row or advances find. Enter and
// NumpadEnter arrive here.
func (a *App) onSubmit(ctx context.Context) error {
	if a.graphShowing() {
		return nil
	}

	if a.commitDialogOpen && !a.confirmOpen {
		if a.ctrl {
			return a.submitCommitDialog(ctx)
		}

		return nil
	}

	// The inline explorer prompt commits on Enter. It routes before the
	// editing and palette branches so a focused prompt never inserts a
	// newline or opens a file. Invalid names stay inline via
	// commitExplorerInput; only success closes the prompt.
	if a.explorerInput.Open && a.page.Form().FocusID() == "explorer-input" {
		return a.commitExplorerInput(ctx)
	}

	// Goto and symbol overlays submit from the palette input in or out of
	// edit mode; they route before the editing branch so Enter jumps
	// instead of inserting a newline.
	if a.paletteOpen && a.page.Form().FocusID() == "palette" {
		switch a.paletteMode {
		case paletteModeRecent:
			return a.submitRecentPalette(ctx)
		case paletteModeGoto:
			return a.submitGoto(ctx)
		case paletteModeSymbols:
			return a.submitSymbol(ctx)
		}
	}

	if a.inlineCard.Show && a.page.Form().FocusID() == cardAskInput {
		a.askFromLineCard()
		return a.page.Redraw(ctx)
	}

	// The window sends Enter as a submit, so a multi-line field gets its new
	// line here.
	switch a.page.Form().FocusID() {
	case "excludes-scan", "excludes-search", "commit-message":
		return a.page.Edit().Paste(ctx, "\n")
	}

	if a.editing && (!a.paletteOpen || a.page.Form().FocusID() != "palette") {
		return a.insertNewlineWithIndent(ctx)
	}

	if a.browseOpen && a.page.Form().FocusID() == "browse-filter" {
		rows := a.browseFilteredEntries()
		if len(rows) > 0 {
			idx := a.browseList.Offset
			if idx < 0 || idx >= len(rows) {
				idx = 0
			}
			path := rows[idx].Path
			if wsl.IsWSLDistrosRoot(path) || wsl.IsWSLDistroRoot(path) || isDir(path) {
				a.setBrowseRoot(path)
				a.refresh()

				return a.page.Redraw(ctx)
			}
		}

		return nil
	}

	if (a.fileMenu || a.browseOpen) && (a.page.Form().FocusID() == "project-path" ||
		a.page.Form().FocusID() == "drawer-path") {
		root := strings.TrimSpace(a.view.ProjectQuery)
		if root == "" {
			root = strings.TrimSpace(a.projectQuery)
		}
		if root == "" {
			return nil
		}
		if blockedProjectRoot(root) {
			a.fileAlert = "Drive roots can't be opened as projects. Pick a folder inside it."
			a.refresh()
			return nil
		}
		if a.ensureWSLHost(root) {
			return nil
		}
		return a.switchProject(ctx, root)
	}

	if a.findOpen && a.page.Form().FocusID() == "find" {
		delta := 1
		if a.shift {
			delta = -1
		}

		a.findStep(delta)

		return a.page.Redraw(ctx)
	}

	if a.findOpen && a.page.Form().FocusID() == "find-replace" {
		if a.ctrl {
			return a.replaceAllInFile(ctx)
		}

		return a.replaceOne(ctx)
	}

	if a.searchOpen && a.page.Form().FocusID() == "workspace-replace" {
		if a.ctrl {
			return a.openReplaceConfirm(ctx)
		}

		a.openSearchHit(a.searchIndex)

		return a.page.Redraw(ctx)
	}

	if !a.paletteOpen || a.page.Form().FocusID() != "palette" {
		return nil
	}

	rows := a.paletteRows()
	if len(rows) == 0 {
		return nil
	}

	index := a.paletteIndex
	if index < 0 {
		index = 0
	}

	if index >= len(rows) {
		index = len(rows) - 1
	}

	row := rows[index]

	// A `>` command row dispatches instead of opening a file.
	if row.Cmd != "" {
		return a.runPaletteCommand(ctx, row.Cmd)
	}

	// A ":line" query in the files overlay is a go-to alias.
	if a.paletteMode == paletteModeFiles && isGotoQuery(a.paletteQuery) {
		return a.submitGoto(ctx)
	}

	// A symbol row jumps to its line with the caret, like submitSymbol.
	if row.Symbol {
		line := row.No
		path := row.Path

		if err := a.closePalette(ctx); err != nil {
			return err
		}

		if path != "" && (a.activeDoc() == nil || a.activeDoc().Path != path) {
			a.openFileAtPreview(a.activeGroup(), path, true)
		}

		return a.gotoLine(ctx, line, 1)
	}

	// Palette Enter previews: reuses the preview slot instead of pinning.
	a.openFileAtPreview(a.activeGroup(), row.Path, true)

	if err := a.page.Form().Focus(ctx, ""); err != nil {
		return err
	}

	return a.page.Redraw(ctx)
}

// focusFilter switches to the explorer and focuses the filter input.
func (a *App) focusFilter(ctx context.Context) error {
	if a.mode != "explorer" {
		a.setMode(ctx, "explorer")

		if err := a.page.Redraw(ctx); err != nil {
			return err
		}
	}

	return a.page.Form().Focus(ctx, "filter")
}

// copyActive puts the active path, or the whole file, on the clipboard.
func (a *App) copyActive(wholeFile bool) {
	path := a.activeDocPath()
	if path == "" {
		return
	}

	if !wholeFile {
		if err := ownframe.Write(path); err != nil {
			a.showToast("error", "Cannot copy", err.Error())
		} else {
			a.showToast("success", "Path copied", path)
		}
		a.refresh()

		return
	}

	raw, err := a.ws.readFile(path)
	if err != nil {
		a.showToast("error", "Cannot copy", err.Error())
		a.refresh()

		return
	}

	if err := ownframe.Write(string(raw)); err != nil {
		a.showToast("error", "Cannot copy", err.Error())
	} else {
		a.showToast("success", "File copied", path)
	}
	a.refresh()
}

// reloadActive re-reads the active file from the workspace.
func (a *App) reloadActive(_ context.Context) {
	doc := a.activeDoc()
	if doc == nil {
		a.showToast("info", "No file open", "Open a file before reloading it.")
		a.refresh()

		return
	}

	next := a.ws.openDoc(doc.Path)
	a.docs[doc.Path] = next
	if docRawEditText(next) != docRawEditText(doc) {
		a.dropParkedUndo(doc.Path)
	}

	if next.Err != "" {
		a.showToast("error", "Reload failed", next.Err)
	} else {
		a.showToast("success", "File reloaded", doc.Path)
	}

	a.refresh()
}

// isTreeRowID reports whether a focus id is an explorer file or folder row.
// Control ids like tree-up, tree-down, tree-scroll, and tree-pane stay with
// the generic activator; only tree-<path> rows belong to treeKeyDown.
func isTreeRowID(id string) bool {
	if !strings.HasPrefix(id, "tree-") {
		return false
	}

	switch id {
	case "tree-up", "tree-down", "tree-scroll", "tree-pane", "tree-thumb", "tree-sticky":
		return false
	}

	return true
}

// mergeTextFocus reports whether a text field or search overlay owns the
// keyboard, so merge n/p shortcuts do not steal typed characters.
func mergeTextFocus(focus string) bool {
	switch focus {
	case "filter", "palette", "find", "find-replace", "branch-filter", "workspace-search",
		"workspace-replace",
		"project-path", "drawer-path", "browse-filter", "editor", "edit-surface", "explorer-input", "test-filter":
		return true
	default:
		return false
	}
}

// actionIndex parses the number after an action prefix.
func actionIndex(action, prefix string) (int, bool) {
	n, err := strconv.Atoi(strings.TrimPrefix(action, prefix))
	if err != nil || n < 0 {
		return 0, false
	}

	return n, true
}

// parseTermLinkAction parses term-link:row:seg click actions.
func parseTermLinkAction(action string) (int, int, bool) {
	rest, ok := strings.CutPrefix(action, "term-link:")
	if !ok {
		return 0, 0, false
	}
	rowText, segText, ok := strings.Cut(rest, ":")
	if !ok {
		return 0, 0, false
	}
	row, err := strconv.Atoi(rowText)
	if err != nil || row < 0 {
		return 0, 0, false
	}
	seg, err := strconv.Atoi(segText)
	if err != nil || seg < 0 {
		return 0, 0, false
	}
	return row, seg, true
}

// devMessage is the toast copy for the dock toggle.
func devMessage(on bool) string {
	if on {
		return "The dock is open. F12 or Ctrl+Shift+I closes it."
	}

	return "The dock is closed. F12 or Ctrl+Shift+I opens it."
}

// onToggleDir handles expanding or collapsing a directory in the tree.
// It is enqueue-only: expanding an unloaded directory marks it Loading and
// queues a background read. The row paints a spinner in one frame with no
// input freeze; collapsing drops the token so a late reply is discarded.
func (a *App) onToggleDir(path string) {
	for _, suf := range []string{"/\u2026retry", "/\u2026more", "/\u2026"} {
		if strings.HasSuffix(path, suf) {
			base := strings.TrimSuffix(path, suf)
			if strings.HasSuffix(path, "/\u2026retry") && base != "" {
				a.requestDirLoad(base)
				a.refresh()
			}
			return
		}
	}
	a.folders[path] = !a.folders[path]

	if a.folders[path] {
		a.requestDirLoad(path)
		a.revealTreeFolder(path)
	} else {
		// Collapse cancels: drop the token and the Loading mark.
		a.cancelDirLoad(path)
	}

	a.refresh()
}

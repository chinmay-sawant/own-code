package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
	"github.com/chinmay-sawant/own-code/internal/terminal"
	"github.com/chinmay-sawant/own-code/internal/termui"
	"github.com/chinmay-sawant/ownframe"
)

const (
	termRowH          = 16
	termDefaultHeight = 270
	termMinHeight     = 120

	termResizeH  = 5
	termHeadH    = 36
	termFootH    = 22
	termNoteH    = 18
	termBodyPad  = 16
	termWidthPad = 28
	termTopGap   = 80
)

// Close stops every terminal shell, the commit patch worker, and the
// directory loader. It is safe to call more than once and when New never ran.
func (a *App) Close() {
	if a == nil {
		return
	}

	a.flushUndo()
	a.stopRecovery()
	a.closeOpenCodeRuntime()
	a.mcpClose()
	a.cancelAllActivityTasks()
	a.closeTests()
	a.stopDirLoader()
	a.lspShutdown()

	if a.patchLoader != nil {
		a.patchLoader.Close()
	}

	if a.blameLoader != nil {
		a.blameLoader.Close()
	}

	if a.term == nil {
		return
	}

	_ = a.term.CloseAll()
}

// closeTerminalSessions stops every shell and clears the panel's transient
// state. The panel stays open, empty, so the next explicit toggle or New
// session can start a shell in the new workspace.
func (a *App) closeTerminalSessions() {
	if a.term != nil {
		_ = a.term.CloseAll()
	}

	a.termScroll = 0
	a.termTotalLines = 0
	a.termVersion = 0
	a.termRunning = false
	a.termNote = ""
	a.termFocus = false
	a.termAppCursor = false
	a.termBracketedPaste = false
	a.termCols = 0
	a.termRows = 0
	a.termDrag = false
	a.termDragDy = 0
}

// terminalShell is the configured shell, falling back to the platform shell.
func (a *App) terminalShell() string {
	if shell := strings.TrimSpace(os.Getenv("OWN_CODE_SHELL")); shell != "" {
		return shell
	}

	return terminal.DefaultShell()
}

// commandRoot is the workspace folder a new shell, task or debug session
// binds to: the folder of the focused file, else the first readable folder.
// ok is false for a single-folder workspace, or when that folder cannot be
// used; callers must then refuse rather than pick another folder.
func (a *App) commandRoot() (multiroot.Root, bool) {
	if a.ws == nil || !a.ws.composite() {
		return multiroot.Root{}, false
	}
	if path := a.activeDocPath(); path != "" {
		if _, _, id, ok := a.ws.Locate(path); ok {
			r, _ := a.ws.multi.reg.Root(id)
			return r, a.ws.multi.unavailable[id] == ""
		}
	}
	for _, r := range a.ws.Roots() {
		if r.Err == "" {
			return r.Root, true
		}
	}
	return multiroot.Root{}, false
}

// folderName is the display name of the workspace folder at dir.
func (a *App) folderName(dir string) string {
	if a.ws != nil && a.ws.composite() {
		for _, r := range a.ws.multi.reg.Roots() {
			if r.Dir == dir {
				return r.Name
			}
		}
	}
	return baseName(dir)
}

// terminalDir is the workspace root, or in a multi-root workspace the folder
// commandRoot picks ("" when it cannot be used). The embedded sample has no directory on
// disk, so shell sessions start in the process working directory instead.
func (a *App) terminalDir() string {
	if a.ws != nil && a.ws.composite() {
		if r, ok := a.commandRoot(); ok {
			return r.Dir
		}
		return ""
	}

	if a.ws != nil && !a.ws.Sample && strings.TrimSpace(a.ws.Root) != "" {
		return a.ws.Root
	}

	dir, err := os.Getwd()
	if err != nil {
		return ""
	}

	return dir
}

// termMaxHeight is the tallest panel the editor body can hold.
func (a *App) termMaxHeight() int {
	h := a.viewportH - a.zx(editorBodyTop) - a.zx(termTopGap)
	if h < a.zx(termMinHeight) {
		h = a.zx(termMinHeight)
	}

	return h
}

// termPanelHeight is the clamped panel height in page pixels.
func (a *App) termPanelHeight() int {
	base := a.termHeight
	if base <= 0 {
		base = termDefaultHeight
	}

	return max(a.zx(termMinHeight), min(a.zx(base), a.termMaxHeight()))
}

// termContentHeight is the output area after the resize strip, header,
// footer, optional note, and body padding.
func (a *App) termContentHeight() int {
	h := a.termPanelHeight() - a.zx(termResizeH) - a.zx(termHeadH) -
		a.zx(termFootH) - a.zx(termBodyPad)
	if a.termNote != "" {
		h -= a.zx(termNoteH)
	}

	return max(a.zx(termRowH), h)
}

// termVisibleRows is how many 16 px output rows fit in the panel.
func (a *App) termVisibleRows() int {
	return max(1, a.termContentHeight()/a.zx(termRowH))
}

// termColsForWidth is the fixed-width cell count for the editor column.
func (a *App) termColsForWidth() int {
	return max(20, int(float64(a.editorWidth()-2*a.zx(termWidthPad/2))/a.cellW("terminal")))
}

// terminalMaxScroll is the largest bottom-relative scrollback offset.
func (a *App) terminalMaxScroll() int {
	return max(0, a.termTotalLines-a.termVisibleRows())
}

// requestTerminalFrame asks the window for a frame on shell output. It runs
// on the PTY reader goroutine, like the watcher loop's frame requests.
func (a *App) requestTerminalFrame() {
	if a.page != nil {
		a.page.WantFrameIn(0)
	}
}

// newTerminalManager creates the session manager and hooks shell output to
// frame requests, so typed echo and command output paint on the next frame
// instead of waiting for an unrelated repaint.
func (a *App) newTerminalManager() *terminal.Manager {
	m := terminal.NewManager()
	m.SetNotify(a.requestTerminalFrame)

	return m
}

// startTerminalSession opens one shell in the workspace root. Failures keep
// the panel open with a note instead of crashing or retrying on their own.
func (a *App) startTerminalSession(ctx context.Context) {
	a.startTerminalShell(ctx, a.terminalShell())
}

func (a *App) startTerminalShell(ctx context.Context, shell string) {
	a.startTerminalIn(ctx, shell, a.terminalDir())
}

// startTerminalIn opens one shell bound to dir for its whole life. It reports
// whether the shell started.
func (a *App) startTerminalIn(ctx context.Context, shell, dir string) bool {
	return a.startTerminalCommand(ctx, shell, nil, dir)
}

// startTerminalCommand is startTerminalIn for a program with arguments, run
// without a shell. Nil args start an interactive shell.
func (a *App) startTerminalCommand(ctx context.Context, shell string, args []string, dir string) bool {
	a.termOpen, a.problemsOpen = true, false

	if a.term == nil {
		a.term = a.newTerminalManager()
	}

	composite := a.ws != nil && a.ws.composite()
	var err error
	if composite && dir == "" {
		// An empty directory would start the shell wherever the editor runs.
		err = errors.New("the workspace folder is not available")
	} else {
		_, err = a.term.Open(terminal.Config{
			Shell: shell,
			Args:  args,
			Dir:   dir,
			Cols:  a.termColsForWidth(),
			Rows:  a.termVisibleRows(),
		})
	}
	if err != nil {
		a.termFocus = true
		a.termRunning = false
		a.termNote = fmt.Sprintf("Cannot start %s: %v", shell, err)
		a.showToast("error", "Terminal unavailable", a.termNote)
		a.refresh()
		if a.page != nil {
			_ = a.page.Form().Focus(ctx, "")
		}

		return false
	}

	if composite {
		a.showToast("info", "Terminal in "+a.folderName(dir), dir)
	}

	a.termScroll = 0
	a.termTotalLines = 0
	a.termVersion = 0
	a.termRunning = true
	a.termNote = ""
	a.termFocus = true
	a.termAppCursor = false
	a.termBracketedPaste = false
	a.termCols = 0
	a.termRows = 0
	a.syncTerminalSize(ctx)
	a.refresh()
	if a.page != nil {
		_ = a.page.Form().Focus(ctx, "")
	}

	return true
}

const terminalProfileMenuPrefix = "terminal-profile:"

func (a *App) openTerminalProfiles(box ownframe.Box) {
	a.termProfiles = terminal.InstalledShells(a.terminalShell())
	items := make([]ownframe.MenuItem, 0, len(a.termProfiles))
	for i, profile := range a.termProfiles {
		hint := ""
		if profile.Default {
			hint = "Default"
		}
		items = append(items, ownframe.MenuItem{
			ID: fmt.Sprintf("%s%d", terminalProfileMenuPrefix, i), Label: profile.Label, Hint: hint, Enabled: true,
		})
	}
	if len(items) == 0 {
		a.showToast("info", "No shells found", "Install a shell or set OWN_CODE_SHELL to its executable.")
		a.refresh()
		return
	}
	y := int(box.Y) - a.zx(menuWindowControlPad) - len(items)*a.zx(menuWindowControlRow)
	a.presentMenu(int(box.X+box.W)-a.zx(menuWindowControlWidth), y, items)
}

// toggleTerminal hides or shows the panel. Hiding leaves shells running.
func (a *App) toggleTerminal(ctx context.Context) {
	if a.termOpen {
		a.termOpen = false
		a.termFocus = false
		a.refresh()

		return
	}

	a.termOpen, a.problemsOpen = true, false

	if a.term == nil {
		a.term = a.newTerminalManager()
	}

	if _, session := a.term.Active(); session == nil {
		a.startTerminalSession(ctx)

		return
	}

	a.termFocus = true
	a.termCols = 0
	a.termRows = 0
	a.syncTerminalSize(ctx)
	a.refresh()
	if a.page != nil {
		_ = a.page.Form().Focus(ctx, "")
	}
}

// focusTerminal gives the keyboard back to the active shell.
func (a *App) focusTerminal(ctx context.Context) {
	if a.termOpen && !a.problemsOpen && a.termFocus && !a.viewUnrendered {
		if a.page != nil && a.page.Form().FocusID() != "" {
			_ = a.page.Form().Focus(ctx, "")
		}

		return
	}

	a.termOpen, a.problemsOpen = true, false
	a.termFocus = true
	a.refresh()

	if a.page != nil {
		_ = a.page.Form().Focus(ctx, "")
	}
}

// pickTerminal switches the active session tab and resets scrollback to the
// live tail.
func (a *App) pickTerminal(ctx context.Context, id int) {
	if a.term == nil {
		return
	}

	a.term.SetActive(id)
	a.termFocus = true
	a.termScroll = 0
	a.termVersion = 0
	a.termTotalLines = 0
	a.termRunning = false
	a.termNote = ""
	a.termCols = 0
	a.termRows = 0
	a.syncTerminalSize(ctx)
	a.refresh()
	if a.page != nil {
		_ = a.page.Form().Focus(ctx, "")
	}
}

// closeTerminal stops one session. The manager picks the next active id; the
// panel stays open with its empty state when no sessions remain.
func (a *App) closeTerminal(ctx context.Context, id int) {
	if a.term == nil {
		return
	}

	_ = a.term.Close(id)
	a.termScroll = 0
	a.termVersion = 0
	a.termTotalLines = 0
	a.termRunning = false
	a.termNote = ""
	a.termCols = 0
	a.termRows = 0
	a.syncTerminalSize(ctx)
	a.refresh()
}

// copyTerminal puts the visible output on the clipboard.
func (a *App) copyTerminal(ctx context.Context) error {
	text := a.terminalClipboardText()
	if strings.TrimSpace(text) == "" {
		return nil
	}

	if err := ownframe.Write(text); err != nil {
		a.showToast("error", "Cannot copy terminal output", err.Error())
	} else {
		what := "The visible terminal text"
		if a.termSel.text != "" {
			what = "The selected text"
		}
		a.showToast("success", "Terminal output copied", what+" is on the clipboard.")
	}
	a.refresh()

	return a.page.Redraw(ctx)
}

// clearTerminal erases the active screen and scrollback.
func (a *App) clearTerminal(ctx context.Context) {
	if a.term == nil {
		return
	}

	id, session := a.term.Active()
	if session != nil {
		_ = a.term.Clear(id)
	}

	a.termScroll = 0
	a.termTotalLines = 0
	a.refresh()
}

// scrollTerminal moves the output viewport and repaints.
func (a *App) scrollTerminal(ctx context.Context, delta int) error {
	next := terminalScrollBy(a.termScroll, a.terminalMaxScroll(), delta)
	if next == a.termScroll {
		return nil
	}

	a.termScroll = next
	a.refresh()

	return a.page.Redraw(ctx)
}

// terminalClipboardText is the selection, or else the visible output.
func (a *App) terminalClipboardText() string {
	if a.termSel.text != "" {
		return a.termSel.text
	}
	return terminalCopyText(a.view.Terminal)
}

// writeTerminal sends bytes only to a live active shell.
func (a *App) writeTerminal(data []byte) {
	if len(data) == 0 || a.term == nil {
		return
	}

	id, session := a.term.Active()
	if session == nil || !session.Info().Running {
		return
	}

	_ = a.term.Write(id, data)
}

// pasteTerminal sends clipboard text, using bracketed paste when the shell
// asked for it.
func (a *App) pasteTerminal(text string) {
	if text == "" {
		return
	}

	if a.termBracketedPaste {
		text = "\x1b[200~" + text + "\x1b[201~"
	}

	a.writeTerminal([]byte(text))
}

// terminalOwnsKeys reports whether typed keys and clipboard chords belong to
// the terminal rather than the editor or a focused form field.
func (a *App) terminalOwnsKeys() bool {
	return a.termOpen && a.termFocus && !a.settingsOpen && !a.confirmOpen &&
		a.page != nil && a.page.Form().FocusID() == ""
}

// handleTerminalKey translates terminal-focused keys. It returns false only
// when another part of the app should own the key.
func (a *App) handleTerminalKey(ctx context.Context, key string) (bool, error) {
	if !a.terminalOwnsKeys() {
		return false, nil
	}

	if a.menuOpen {
		if key == "escape" {
			a.closeMenu()
			a.refresh()
			return true, a.page.Redraw(ctx)
		}
		return true, nil
	}

	// The window maps Ctrl+C/Ctrl+V/Ctrl+Shift+C/Ctrl+Shift+V to its copy
	// and paste chords after key handling. Let those chords reach onCopy and
	// onPaste instead of also writing a control byte to the shell.
	if a.ctrl && (key == "c" || key == "v") && (a.shift || key == "v") {
		return true, nil
	}

	// Ctrl+A selects the terminal text; the shell does not get it.
	if a.ctrl && !a.shift && key == "a" {
		a.selectAllTerminal()
		a.refresh()
		return true, a.page.Redraw(ctx)
	}

	// With text selected, Ctrl+C copies it instead of interrupting the shell.
	if a.ctrl && key == "c" && a.termSel.text != "" {
		return true, nil
	}

	// Backspace has its own window event; sending it here would delete twice.
	if key == "backspace" {
		return true, nil
	}

	if a.ctrl && !a.shift && (key == "backquote" || key == "grave" || key == "`") {
		a.toggleTerminal(ctx)
		if a.page == nil || a.treeShowsView() {
			return true, nil
		}

		return true, a.page.Redraw(ctx)
	}

	if a.shift && (key == "pageup" || key == "pagedown") {
		delta := a.termVisibleRows()
		if key == "pageup" {
			delta = -delta
		}

		return true, a.scrollTerminalPatched(ctx, delta)
	}

	if seq, ok := termui.KeyBytesFor(key, a.ctrl, a.shift, false, a.termAppCursor); ok {
		a.clearTerminalSelection()
		a.writeTerminal(seq)

		return true, nil
	}

	// Printable text arrives through onType. Everything else is swallowed so
	// app shortcuts such as w, r, and n never fire while the shell types.
	return true, nil
}

// syncTerminalSize keeps the active PTY on the panel's current cell grid.
func (a *App) syncTerminalSize(_ context.Context) {
	if !a.termOpen || a.term == nil {
		return
	}

	id, session := a.term.Active()
	if session == nil {
		return
	}

	cols, rows := a.termColsForWidth(), a.termVisibleRows()
	if cols == a.termCols && rows == a.termRows {
		return
	}

	if err := a.term.Resize(id, cols, rows); err != nil {
		return
	}

	a.termCols, a.termRows = cols, rows
}

// pollTerminal copies the active screen when it changed. One refresh follows
// a change, so an idle shell costs only an Info read.
func (a *App) pollTerminal(ctx context.Context) error {
	if !a.termOpen || a.term == nil {
		return nil
	}

	_, session := a.term.Active()
	if session == nil {
		sessions := a.term.Sessions()
		if len(sessions) == 0 {
			return nil
		}

		a.term.SetActive(sessions[0].ID)
		_, session = a.term.Active()
		if session == nil {
			return nil
		}
	}

	a.syncTerminalSize(ctx)

	info := session.Info()
	if info.Version == a.termVersion && info.Running == a.termRunning && info.Note == a.termNote {
		return nil
	}

	snapshot := session.SnapshotViewport(1, 0)

	total := snapshot.TotalLines
	if a.termScroll > 0 && total > a.termTotalLines {
		// New output lands at the bottom. Keep the reader on the same lines
		// instead of letting the viewport follow the tail.
		a.termScroll += total - a.termTotalLines
	}

	a.termVersion = info.Version
	a.termRunning = info.Running
	a.termNote = info.Note
	a.termTotalLines = total
	a.termAppCursor = snapshot.AppCursor
	a.termBracketedPaste = snapshot.BracketedPaste
	a.termScroll = terminalScrollBy(a.termScroll, max(0, total-a.termVisibleRows()), 0)
	prev := a.view.Terminal
	next := a.terminalView()
	a.view.Terminal = next
	if a.patchTerminalBody(ctx, prev, next) {
		return nil
	}
	a.publishView()
	return a.page.RedrawIfChanged(ctx)
}

// terminalView builds the panel state for one frame.
func (a *App) terminalView() terminalView {
	sessions := []terminal.SessionInfo(nil)
	activeID := 0

	if a.term != nil {
		sessions = a.term.Sessions()
		activeID, _ = a.term.Active()
	}

	hasSnapshot := false

	var snapshot terminal.Snapshot

	if a.termOpen && a.term != nil && activeID != 0 {
		_, session := a.term.Active()
		if session != nil {
			snapshot = session.SnapshotViewport(a.termVisibleRows(), a.termScroll)
			hasSnapshot = true
		}
	}

	view := terminalViewState(
		a.termOpen,
		a.termFocus,
		a.termPanelHeight(),
		activeID,
		sessions,
		snapshot,
		hasSnapshot,
		a.termVisibleRows(),
		a.termScroll,
	)

	if a.ws != nil && a.ws.composite() {
		// Name each tab's folder: the shells stay where they were started.
		for i := range view.Sessions {
			for _, info := range sessions {
				if info.ID == view.Sessions[i].ID && info.Dir != "" {
					view.Sessions[i].Title += " · " + a.folderName(info.Dir)
				}
			}
		}
	}

	view.Shell = filepath.Base(a.terminalShell())
	for _, session := range view.Sessions {
		if session.Active {
			view.Shell = session.Title
			break
		}
	}
	if a.termNote != "" && view.Note == "" {
		view.Note = shortPath(a.termNote)
	}

	if a.termSel.text != "" {
		if a.termSel.textOf(view.Rows) != a.termSel.text {
			a.clearTerminalSelection() // the output under it moved
		} else {
			view.Rows = a.termSel.mark(view.Rows)
		}
	}
	return view
}

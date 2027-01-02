package app

import (
	"context"
	"path/filepath"
	"strings"
	"time"
)

const (
	paletteDefaultRows = 5
	paletteMaxRows     = 8
	// paletteDiskSearchTimeout bounds the on-disk fallback search. The
	// in-memory matches already paint, so disk only fills the remainder.
	paletteDiskSearchTimeout = 750 * time.Millisecond
)

// paletteView is the quick-open overlay data.
type paletteView struct {
	Open bool
	Rows []paletteRow
	// Command marks a > query so the footer counts commands,
	// not files.
	Command bool
	// Mode is the overlay mode (files, symbols, recent, goto). Note scopes
	// the results for modes that filter beyond filenames. Busy marks an
	// in-flight disk fallback.
	Mode string
	Busy bool
	Note string
	// Count is the number of results. Rows holds only the visible window of
	// them when Scroll is set, plus the command section headings.
	Count        int
	Scroll       bool
	ScrollTop    int
	ScrollHeight int
	TrackHeight  int
	ListHeight   int
}

// paletteRow is one file suggestion. Cmd names a `>` command-mode row
// (one of the paletteCmd* ids); file rows leave it empty. Symbol rows set
// Symbol and carry the definition Kind, the 0-based Line, and the 1-based
// No the symbol-open:path:line action round-trips through.
type paletteRow struct {
	// Head marks a section heading, which is not selectable.
	Head    string
	Path    string
	Name    string
	Dir     string
	Lang    string
	Badge   string
	Active  bool
	Current bool
	Cmd     string
	Symbol  bool
	Kind    string
	Line    int
	No      int
	// Keys is the right-aligned keybinding hint of a command row. NameParts
	// splits Name into fuzzy-match runs for highlighting, and Recent marks a
	// command row pinned from the recently-used list.
	Keys      string
	NameParts []nameRun
	Recent    bool
}

// nameRun is one run of a command name, highlighted when Hit.
type nameRun struct {
	Text string
	Hit  bool
}

// paletteRows returns the open tabs followed by workspace files for an empty
// query, or path matches for a query. An absolute path resolves to that file,
// even when it lives outside the open folder. A query starting with `>`
// returns command rows instead of files.
func (a *App) paletteRows() []paletteRow {
	// Symbol and goto modes own the overlay: symbol rows filter the active
	// file's outline, goto has no rows (Enter parses the query).
	switch a.paletteMode {
	case historyMode:
		return a.revisions.rows(a.paletteQuery)
	case workspaceMode:
		return a.workspaceRows()
	case paletteModeSymbols:
		return a.symbolPaletteRows()
	case paletteModeRecent:
		return a.recentPaletteRows()
	case paletteModeGoto:
		return nil
	}

	if a.isPaletteCommandMode() {
		return a.paletteCommandRows()
	}

	if row, ok := a.absolutePaletteRow(a.paletteQuery); ok {
		return []paletteRow{row}
	}

	query := strings.ToLower(strings.TrimSpace(a.paletteQuery))

	if query == "" {
		a.paletteBusy = false
		a.paletteNote = ""
		rows := make([]paletteRow, 0, paletteDefaultRows)
		seen := map[string]bool{}

		for _, path := range a.tabs {
			if seen[path] || len(rows) >= paletteDefaultRows {
				continue
			}

			if file := a.ws.ByPath[path]; file != nil {
				rows = append(rows, paletteRowOf(file))
				seen[path] = true
			}
		}

		if a.split {
			for _, path := range a.tabs2 {
				if seen[path] || len(rows) >= paletteDefaultRows {
					continue
				}

				if file := a.ws.ByPath[path]; file != nil {
					rows = append(rows, paletteRowOf(file))
					seen[path] = true
				}
			}
		}

		for _, fresh := range a.recentRows() {
			if len(rows) >= paletteDefaultRows {
				break
			}

			if seen[fresh.Path] {
				continue
			}

			if file := a.ws.ByPath[fresh.Path]; file != nil {
				rows = append(rows, paletteRowOf(file))
				seen[fresh.Path] = true
			}
		}

		if a.ws != nil {
			for _, file := range a.ws.Files {
				if len(rows) >= paletteDefaultRows {
					break
				}

				if seen[file.Path] || file.Ignored && unlisted(file.Name) {
					continue
				}

				rows = append(rows, paletteRowOf(file))
			}
		}

		return rows
	}

	seen := map[string]bool{}
	var inMemCandidates []*fileMeta

	for _, path := range a.tabs {
		if seen[path] {
			continue
		}
		if file := a.ws.ByPath[path]; file != nil {
			seen[path] = true
			inMemCandidates = append(inMemCandidates, file)
		}
	}

	if a.split {
		for _, path := range a.tabs2 {
			if seen[path] {
				continue
			}
			if file := a.ws.ByPath[path]; file != nil {
				seen[path] = true
				inMemCandidates = append(inMemCandidates, file)
			}
		}
	}

	for _, fresh := range a.recentRows() {
		if seen[fresh.Path] {
			continue
		}
		if file := a.ws.ByPath[fresh.Path]; file != nil {
			seen[fresh.Path] = true
			inMemCandidates = append(inMemCandidates, file)
		}
	}

	if a.ws != nil {
		for _, file := range a.ws.Files {
			if seen[file.Path] || file.Ignored && unlisted(file.Name) {
				continue
			}
			seen[file.Path] = true
			inMemCandidates = append(inMemCandidates, file)
		}
	}

	var inMemPrefix []paletteRow
	var inMemContains []paletteRow

	for _, file := range inMemCandidates {
		p := strings.ToLower(a.displayPath(file.Path))
		name := strings.ToLower(file.Name)

		switch {
		case strings.HasPrefix(p, query) || strings.HasPrefix(name, query):
			inMemPrefix = append(inMemPrefix, paletteRowOf(file))
		case strings.Contains(p, query):
			inMemContains = append(inMemContains, paletteRowOf(file))
		}
	}

	rows := make([]paletteRow, 0, paletteMaxRows)
	for _, row := range inMemPrefix {
		if len(rows) >= paletteMaxRows {
			break
		}
		rows = append(rows, row)
	}
	for _, row := range inMemContains {
		if len(rows) >= paletteMaxRows {
			break
		}
		rows = append(rows, row)
	}

	if len(rows) < paletteMaxRows && a.ws != nil && (diskFileSearcher != nil || (!a.ws.Sample && a.ws.Root != "")) {
		a.paletteBusy = true
		a.paletteNote = "Searching disk…"
		ctx, cancel := context.WithTimeout(context.Background(), paletteDiskSearchTimeout)
		defer cancel()

		diskPaths, skipped, err := a.searchDisk(ctx)
		a.paletteBusy = false
		if err == nil && len(diskPaths) > 0 {
			var diskPrefix []paletteRow
			var diskContains []paletteRow

			for _, p := range diskPaths {
				p = filepath.ToSlash(p)
				if seen[p] || skipExt(p) {
					continue
				}
				seen[p] = true

				lowerPath := strings.ToLower(a.displayPath(p))
				lowerName := lowerPath
				if idx := strings.LastIndexByte(lowerPath, '/'); idx >= 0 {
					lowerName = lowerPath[idx+1:]
				}

				switch {
				case strings.HasPrefix(lowerPath, query) || strings.HasPrefix(lowerName, query):
					diskPrefix = append(diskPrefix, makePaletteRow(p))
				case strings.Contains(lowerPath, query):
					diskContains = append(diskContains, makePaletteRow(p))
				}
			}

			for _, row := range diskPrefix {
				if len(rows) >= paletteMaxRows {
					break
				}
				rows = append(rows, row)
			}
			for _, row := range diskContains {
				if len(rows) >= paletteMaxRows {
					break
				}
				rows = append(rows, row)
			}
			if a.ws != nil && a.ws.Lazy {
				a.paletteNote = "Disk results include unexpanded folders."
			} else {
				a.paletteNote = ""
			}
		} else {
			a.paletteNote = ""
		}
		if len(skipped) > 0 {
			a.paletteNote = "Not searched: " + strings.Join(skipped, ", ")
		}
	} else if a.ws != nil && a.ws.Lazy && query != "" {
		a.paletteNote = "Covered seen files only; expand folders for full-repo."
	} else {
		a.paletteNote = ""
	}

	return rows
}

// paletteRowOf builds one suggestion.
func paletteRowOf(file *fileMeta) paletteRow {
	return paletteRow{
		Path:  file.Path,
		Name:  file.Name,
		Dir:   file.Dir,
		Lang:  iconFor(file.Path, file.Lang).Key,
		Badge: iconFor(file.Path, file.Lang).Badge,
	}
}

// paletteView marks the selected row.
func (a *App) paletteView() paletteView {
	out := paletteView{Open: a.paletteOpen, Mode: a.paletteMode, Busy: a.paletteBusy, Note: a.paletteNote}
	if !a.paletteOpen {
		a.palScroll, a.palScrollKey, a.palDrag = historyScroll{}, "", false

		return out
	}

	rows := a.paletteRows()
	out.Busy = a.paletteBusy
	out.Note = a.paletteNote

	switch {
	case len(rows) == 0:
		a.paletteIndex = 0
	case a.paletteIndex >= len(rows):
		a.paletteIndex = len(rows) - 1
	case a.paletteIndex < 0:
		a.paletteIndex = 0
	}

	for i := range rows {
		rows[i].Active = i == a.paletteIndex
		rows[i].Name, rows[i].Dir = shortPath(rows[i].Name), shortPath(rows[i].Dir)
		// File rows show the folder's name, not its root ID.
		if a.ws != nil && a.ws.composite() && rows[i].Cmd == "" && (out.Mode == paletteModeFiles || out.Mode == paletteModeRecent) {
			rows[i].Dir = shortPath(a.displayPath(rows[i].Dir))
		}
	}

	out.Command = a.paletteMode == paletteModeFiles && a.isPaletteCommandMode()

	out.Count = len(rows)
	a.windowPalette(&out, a.paletteItems(rows))

	return out
}

// showPalette and showSearch are the only ways either overlay opens, so the
// two are never on screen together. Callers refresh and set focus.
func (a *App) showPalette(mode string) {
	if a.searchOpen {
		a.resetWorkspaceSearch()
	}

	a.paletteOpen = true
	a.paletteMode = mode
}

func (a *App) showSearch() {
	if a.searchOpen {
		return
	}

	// Focus inside a palette that is about to go is nothing to return to.
	a.searchReturn = a.page.Form().FocusID()
	if a.paletteOpen {
		a.resetPalette()
		a.searchReturn = ""
	}

	a.searchOpen = true
}

// openPalette shows the overlay and focuses its input.
func (a *App) openPalette(ctx context.Context) error {
	a.showPalette(paletteModeFiles)
	a.paletteQuery = ""
	a.paletteIndex = 0
	a.refresh()

	if err := a.page.Redraw(ctx); err != nil {
		return err
	}

	return a.focusAfterLayout(ctx, "palette")
}

// openRecentPalette shows the MRU list. The previous file is selected first so
// Ctrl+Tab followed by releasing Ctrl keeps the existing quick-switch behavior.
func (a *App) openRecentPalette(ctx context.Context) error {
	if a.settingsOpen || a.confirmOpen || a.terminalOwnsKeys() {
		return nil
	}

	a.showPalette(paletteModeRecent)
	a.paletteQuery = ""
	a.paletteIndex = 0

	if previous, ok := a.previousFile(); ok {
		for i, row := range a.recentPaletteRows() {
			if row.Path == previous {
				a.paletteIndex = i
				break
			}
		}
	}

	a.refresh()

	if err := a.page.Redraw(ctx); err != nil {
		return err
	}

	return a.focusAfterLayout(ctx, "palette")
}

// closePalette hides the overlay.
func (a *App) closePalette(ctx context.Context) error {
	a.resetPalette()
	a.refresh()

	// The window clears field focus before the app sees Escape, so the Focus
	// below then changes nothing and repaints nothing.
	if err := a.page.Redraw(ctx); err != nil {
		return err
	}

	return a.page.Form().Focus(ctx, "")
}

func (a *App) resetPalette() {
	a.paletteOpen = false
	a.paletteMode = paletteModeFiles
	a.paletteQuery = ""
	a.symbolQuery = ""
	a.symbolScope = ""
	a.paletteIndex = 0
}

// movePalette moves the selected suggestion.
func (a *App) movePalette(delta int) {
	rows := a.paletteRows()
	if len(rows) == 0 {
		return
	}

	next := a.paletteIndex + delta
	if next < 0 {
		next = 0
	}

	if next >= len(rows) {
		next = len(rows) - 1
	}

	if next == a.paletteIndex {
		return
	}

	a.paletteIndex = next
	a.refresh()
}

// movePalettePatched moves the selected suggestion and patches #palette-list
// in place when possible, returning true when no full page redraw is needed.
func (a *App) movePalettePatched(ctx context.Context, delta int) bool {
	rows := a.paletteRows()
	if len(rows) == 0 {
		return true
	}

	next := a.paletteIndex + delta
	if next < 0 {
		next = 0
	}

	if next >= len(rows) {
		next = len(rows) - 1
	}

	if next == a.paletteIndex {
		return true
	}

	a.paletteIndex = next
	prev := a.view
	a.view = a.buildView()
	if a.patchPaletteList(ctx, &prev, &a.view) {
		return true
	}

	a.publishPreviewImages()
	a.publishView()
	a.persistSession()

	return false
}

// recentPaletteRows returns existing workspace files in most-recently-used
// order, filtered by the palette query.
func (a *App) recentPaletteRows() []paletteRow {
	if a.ws == nil {
		return []paletteRow{}
	}

	query := strings.ToLower(strings.TrimSpace(a.paletteQuery))
	current := ""
	tabs, active := a.groupTabs(a.activeGroup()), a.groupActive(a.activeGroup())
	if active >= 0 && active < len(tabs) {
		current = tabs[active]
	}

	rows := make([]paletteRow, 0, len(a.recent))
	seen := make(map[string]bool, len(a.recent))
	for _, path := range a.recent {
		if seen[path] {
			continue
		}
		seen[path] = true

		file := a.ws.ByPath[path]
		if file == nil {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(file.Path), query) && !strings.Contains(strings.ToLower(file.Name), query) {
			continue
		}

		rows = append(rows, paletteRowOf(file))
		rows[len(rows)-1].Current = path == current
	}

	return rows
}

// cycleRecentPalette wraps through the filtered MRU rows while Ctrl is held.
func (a *App) cycleRecentPalette(delta int) {
	rows := a.paletteRows()
	if len(rows) == 0 {
		return
	}

	a.paletteIndex = (a.paletteIndex + delta) % len(rows)
	if a.paletteIndex < 0 {
		a.paletteIndex += len(rows)
	}
	a.refresh()
}

// submitRecentPalette focuses the selected tab and closes the switcher.
func (a *App) submitRecentPalette(ctx context.Context) error {
	rows := a.recentPaletteRows()
	if len(rows) == 0 {
		return a.closePalette(ctx)
	}

	index := a.paletteIndex
	if index < 0 || index >= len(rows) {
		index = 0
	}

	return a.openRecentFile(ctx, rows[index].Path)
}

// openRecentFile focuses a recent tab without using the quick-open preview slot.
func (a *App) openRecentFile(ctx context.Context, path string) error {
	if err := a.closePalette(ctx); err != nil {
		return err
	}
	a.openFile(path)
	a.refresh()

	return a.page.Redraw(ctx)
}

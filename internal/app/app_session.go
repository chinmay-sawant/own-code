package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// EnableSession restores the state saved for this workspace, if any, and
// starts persisting later changes. The tests call New directly, so they never
// read or write the user config directory.
//
// Precedence is session > settings > builtin: the global settings file
// loads first as the roaming defaults, then a restored session overrides
// theme, zoom, and font size only for fields it actually stored. Old
// sessions without fontSize load as today (missing → global → builtin).
func (a *App) EnableSession() {
	if a.settingsPath == "" {
		if path, err := defaultSettingsPath(); err == nil {
			a.settingsPath = path
		}
	}
	if a.settingsPath != "" {
		if loaded, err := loadSettings(a.settingsPath); err != nil {
			a.showToast("info", "Settings not restored", err.Error())
			a.applySettings(zeroSettings())
		} else {
			a.applySettings(loaded)
		}
		if !a.ws.Sample {
			a.applyScanExcludesToWorkspace()
		}
		_ = a.page.SetTheme(a.activeThemeCSS())
		a.mcpApply()
	}

	path, err := defaultSessionPath(a.ws.Root)
	if err != nil {
		return
	}

	a.sessionPath = path
	a.enableFileHistory()
	a.enablePersistUndo()
	defer a.enableRecovery()

	a.restoreSession(path)
}

// restoreSession applies the state saved at path and turns persisting on.
func (a *App) restoreSession(path string) {
	state, err := loadSession(path)
	if err != nil {
		a.recoverSession(path, err)

		return
	}

	if state.Version > sessionVersion {
		// Written by a newer own-code: keep the file and never save over it.
		a.showToast("info", "Session not restored",
			"It was saved by a newer own-code and is left untouched.")

		return
	}

	raw := state
	state = state.sanitize(a.ws.Root)

	// A saved session always names its root. An empty one means there was no
	// session (a first run in this workspace): sanitize fills the current
	// root in, which would make the zero state look real and restore it over
	// the defaults (soft wrap off, details closed, and so on).
	if raw.Root == "" || state.Root == "" || !sameWorkspace(state.Root, a.ws.Root) {
		a.sessionReady = true
		a.persistSession()
		a.persistSettings()

		return
	}

	a.restoreStateWithFallback(state, raw)
	if a.ws.composite() && state.Expanded != nil {
		a.folders = map[string]bool{}
		for _, path := range *state.Expanded { // sorted, so parents load first
			if a.ws.LoadDir(path) == nil {
				a.folders[path] = true
			}
		}
	}
	a.multiLife.away = [2][]string{a.ws.awayTabs(state.Tabs), a.ws.awayTabs(state.Tabs2)}
	for _, g := range state.ExtraGroups {
		a.multiLife.away[0] = append(a.multiLife.away[0], a.ws.awayTabs(g.Tabs)...)
	}
	a.sessionReady = true
	a.sessionRestored = true
	a.persistSession()
}

// recoverSession handles a session file that failed to load. A damaged file
// is set aside as <name>.corrupt (so nothing is lost), the user is told, and
// saving resumes from a fresh state. Without that, sessionReady stayed false
// and neither the session nor settings.json was ever written again. Other
// errors (for example an unreadable file) keep saving off, since overwriting
// could destroy a file that is merely inaccessible.
func (a *App) recoverSession(path string, err error) {
	if !errors.Is(err, errSessionCorrupt) {
		a.showToast("info", "Session not restored", err.Error())

		return
	}

	detail := "Starting fresh."
	if renameErr := os.Rename(path, path+".corrupt"); renameErr == nil {
		detail = "Starting fresh. The old file was kept as " + filepath.Base(path) + ".corrupt."
	}

	a.showToast("error", "Session file was damaged", detail)
	a.sessionReady = true
	a.persistSession()
	a.persistSettings()
}

// restoreStateWithFallback applies one saved snapshot. Fields the session
// stored win; missing fields keep the settings defaults applied above.
func (a *App) restoreStateWithFallback(state, raw sessionState) {
	if strings.TrimSpace(raw.Theme) != "" {
		a.theme = validTheme(state.Theme)
	}
	if raw.Zoom != 0 {
		a.zoom = state.Zoom
	}
	if raw.FontSize != 0 {
		a.fontSize = state.FontSize
		if a.fontSize == 0 {
			a.fontSize = a.settings.FontSize
		}
	}
	_ = a.page.SetTheme(a.activeThemeCSS())
	a.restoreState(state)
}

// restoreState applies one saved snapshot.
func (a *App) restoreState(state sessionState) {
	a.autoSave = validAutoSave(state.AutoSave)
	a.autoSaveDelayMs = firstNonZero(state.AutoSaveDelay, autoSaveDefaultDelay)
	a.autoSaveDelayMs = clampAutoSaveDelay(a.autoSaveDelayMs)
	a.mode = "explorer"
	if state.Mode == "changes" {
		a.mode = "changes"
	}

	a.recent = cleanSessionPaths(state.Recents)
	a.tabs = nil
	a.active = 0
	a.tabs2 = nil
	a.active2 = 0
	a.groups = nil
	a.previewTab = [2]string{}
	a.ensurePinnedMaps()
	a.pinned[0] = map[string]bool{}
	a.pinned[1] = map[string]bool{}
	a.closedTabs = nil

	a.splitAxis = parseSplitAxis(state.SplitAxis)
	a.paneCount = state.PaneCount
	if state.SplitRatio > 0 {
		a.splitRatio = clampSessionRatio(state.SplitRatio, sessionSplitMin, sessionSplitMax)
	}
	if state.SplitRowRatio > 0 {
		a.splitRowRatio = clampSessionRatio(state.SplitRowRatio, sessionSplitMin, sessionSplitMax)
	} else {
		a.splitRowRatio = defaultSplitRatio
	}

	if len(state.BranchLogs) > 0 {
		a.branchLogs.Restore(state.BranchLogs)
	}

	for _, path := range cleanSessionPaths(state.Tabs) {
		if a.ws.ByPath[path] == nil {
			a.ws.ensureFileLoaded(path)
		}
		if a.ws.ByPath[path] == nil {
			continue
		}

		if _, ok := a.docs[path]; !ok {
			a.docs[path] = a.ws.openDoc(path)
		}

		a.tabs = append(a.tabs, path)
	}

	if len(a.tabs) > 0 {
		a.active = clampSessionIndex(state.Active, len(a.tabs))
	}

	for _, path := range cleanSessionPaths(state.Tabs2) {
		if a.ws.ByPath[path] == nil {
			a.ws.ensureFileLoaded(path)
		}
		if a.ws.ByPath[path] == nil {
			continue
		}

		if _, ok := a.docs[path]; !ok {
			a.docs[path] = a.ws.openDoc(path)
		}

		a.tabs2 = append(a.tabs2, path)
	}

	if len(a.tabs2) > 0 {
		a.active2 = clampSessionIndex(state.Active2, len(a.tabs2))
	}

	// Old sessions default every restored tab to pinned so the first
	// single-click appends instead of replacing restored work.
	// New sessions restore the persisted pin sets and preview slots.
	if len(state.Pinned)+len(state.Pinned2) == 0 && state.PreviewTab == "" && state.PreviewTab2 == "" {
		for _, path := range a.tabs {
			a.pinned[0][path] = true
		}

		for _, path := range a.tabs2 {
			a.pinned[1][path] = true
		}
	} else {
		for _, path := range keepSessionPins(state.Pinned, a.tabs) {
			a.pinned[0][path] = true
		}

		for _, path := range keepSessionPins(state.Pinned2, a.tabs2) {
			a.pinned[1][path] = true
		}

		a.previewTab[0] = keepSessionSlot(state.PreviewTab, a.tabs, state.Pinned)
		a.previewTab[1] = keepSessionSlot(state.PreviewTab2, a.tabs2, state.Pinned2)
	}

	hasExtraTabs := false
	for i, eg := range state.ExtraGroups {
		g := i + 2
		a.ensureGroupSlots(g + 1)
		var restoredTabs []string
		for _, path := range cleanTabPaths(eg.Tabs) {
			if a.ws.ByPath[path] == nil {
				a.ws.ensureFileLoaded(path)
			}
			if a.ws.ByPath[path] == nil {
				continue
			}
			if _, ok := a.docs[path]; !ok {
				a.docs[path] = a.ws.openDoc(path)
			}
			restoredTabs = append(restoredTabs, path)
		}
		a.groups[g].Reset(restoredTabs, eg.Active)
		for _, path := range restoredTabs {
			a.groups[g].Pinned[path] = true
		}
		if len(restoredTabs) > 0 {
			hasExtraTabs = true
		}
	}

	a.split = state.Split && (len(a.tabs2) > 0 || hasExtraTabs)
	if !a.split {
		a.paneCount = 0
	} else {
		if a.splitAxis == splitAxisGrid && a.paneCount < 3 {
			if n := len(a.groups); n > 2 {
				a.paneCount = n
			} else {
				a.paneCount = 4
			}
		}
		a.ensureGroupSlots(a.groupCount())
	}
	a.syncLegacyGroup(0)
	a.syncLegacyGroup(1)
	a.focusGroup = 0
	if a.split && state.FocusGroup >= 0 && state.FocusGroup < a.groupCount() {
		a.focusGroup = state.FocusGroup
	}

	a.details = state.Details
	a.findCase = state.FindCase
	a.replaceRegex = state.FindRegex
	a.replaceWholeWord = state.FindWholeWord
	a.searchCase = state.SearchCase
	a.searchRegex = state.SearchRegex
	a.searchWholeWord = state.SearchWholeWord
	a.wrap = state.Wrap
	a.stickyOff = state.NoSticky
	a.lineNumbersOff = state.NoLineNumbers
	a.minimapOn = state.Minimap
	a.wrapByFile = nil
	for path, wrap := range state.WrapByFile {
		if a.ws != nil && a.ws.ByPath[path] != nil {
			if a.wrapByFile == nil {
				a.wrapByFile = map[string]bool{}
			}

			a.wrapByFile[path] = wrap
		}
	}
	a.whitespaceOn = state.Whitespace
	a.preview = state.Preview
	a.diffSplit = state.DiffSplit
	a.historyManual = state.HistoryManual
	a.review.ratio = state.ReviewRatio
	if state.HistoryRatio > 0 {
		a.historyRatio = state.HistoryRatio
	}
	a.drawerExtra = clampDrawerExtra(state.DrawerExtra)

	a.restoreTestState(state.Tests)

	a.devOn = state.DevTools
	a.page.Window().SetDevTools(state.DevTools)

	if len(a.tabs) == 0 {
		a.openInitial()
	} else {
		a.nav = cleanNavPaths(state.Nav)
		a.navAt = clampHistoryIndex(state.NavAt, len(a.nav))
		if len(a.nav) == 0 {
			a.resetNavHistory(a.activeDocPath())
		} else {
			a.pruneNavHistory()
			if len(a.nav) == 0 {
				a.resetNavHistory(a.activeDocPath())
			}
		}
	}

	if path := a.activeDocPath(); path != "" {
		a.addRecent(path)
	}

	a.syncLegacyGroup(0)
	a.syncLegacyGroup(1)
	a.ensureTabVisible(0)
	a.ensureTabVisible(1)
	a.resetScroll()
	a.refresh()
}

// activeDocPath is the focused group's active path.
func (a *App) activeDocPath() string {
	if doc := a.activeDoc(); doc != nil {
		return doc.Path
	}

	return ""
}

// pinnedSessionList serializes one group's pin set in strip order so the
// session restores the same pins without snapshot text.
func pinnedSessionList(pins map[string]bool, tabs []string) []string {
	if len(pins) == 0 || len(tabs) == 0 {
		return nil
	}

	var out []string

	for _, path := range tabs {
		if pins[path] {
			out = append(out, path)
		}
	}

	return out
}

// sameWorkspace compares two workspace roots after cleaning.
func sameWorkspace(a, b string) bool {
	return strings.TrimSpace(a) == strings.TrimSpace(b)
}

// persistSession writes the state when it differs from the last snapshot.
func (a *App) persistSession() {
	if !a.sessionReady || a.sessionPath == "" {
		return
	}

	state := a.sessionState()
	data, err := json.Marshal(state)
	if err != nil {
		return
	}

	if string(data) == a.sessionLast {
		return
	}

	if err := saveSession(a.sessionPath, state); err != nil {
		return
	}

	a.sessionLast = string(data)
}

// sessionState snapshots the fields that survive a restart.
func (a *App) sessionState() sessionState {
	state := sessionState{
		Version:         sessionVersion,
		Root:            a.ws.Root,
		Mode:            a.mode,
		Theme:           a.theme,
		Recents:         append([]string(nil), a.recent...),
		Tabs:            append([]string(nil), a.tabs...),
		Active:          a.active,
		Tabs2:           append([]string(nil), a.tabs2...),
		Active2:         a.active2,
		FocusGroup:      a.focusGroup,
		Split:           a.split,
		SplitRatio:      a.splitRatio,
		SplitAxis:       a.splitAxis.String(),
		PaneCount:       a.paneCount,
		SplitRowRatio:   a.splitRowRatio,
		Details:         a.details,
		DevTools:        a.devOn,
		Wrap:            a.wrap,
		NoSticky:        a.stickyOff,
		NoLineNumbers:   a.lineNumbersOff,
		Minimap:         a.minimapOn,
		WrapByFile:      a.sortedWrapOverrides(),
		Whitespace:      a.whitespaceOn,
		FindCase:        a.findCase,
		FindRegex:       a.replaceRegex,
		FindWholeWord:   a.replaceWholeWord,
		SearchCase:      a.searchCase,
		SearchRegex:     a.searchRegex,
		SearchWholeWord: a.searchWholeWord,
		Preview:         a.preview,
		DiffSplit:       a.diffSplit,
		HistoryRatio:    a.historyRatio,
		HistoryManual:   a.historyManual,
		ReviewRatio:     a.review.ratio,
		DrawerExtra:     a.drawerExtra,
		Zoom:            a.uiZoom(),
		FontSize:        a.baseFontSize(),
		Nav:             append([]string(nil), a.nav...),
		NavAt:           a.navAt,
		AutoSave:        validAutoSave(firstNonEmpty(a.autoSave, autoSaveOff)),
		AutoSaveDelay:   clampAutoSaveDelay(firstNonZero(a.autoSaveDelayMs, autoSaveDefaultDelay)),
		Pinned:          pinnedSessionList(a.pinned[0], a.tabs),
		Pinned2:         pinnedSessionList(a.pinned[1], a.tabs2),
		PreviewTab:      a.previewTab[0],
		PreviewTab2:     a.previewTab[1],
	}

	// Tabs of an unavailable root stay saved until it returns or is removed.
	for g, tabs := range []*[]string{&state.Tabs, &state.Tabs2} {
		for _, path := range a.multiLife.away[g] {
			if !slices.Contains(*tabs, path) {
				*tabs = append(*tabs, path)
				if g == 0 {
					state.Pinned = append(state.Pinned, path)
				} else {
					state.Pinned2 = append(state.Pinned2, path)
				}
			}
		}
	}

	if a.split && a.groupCount() > 2 {
		n := a.groupCount()
		extra := make([]sessionGroupState, 0, n-2)
		for g := 2; g < n; g++ {
			gs := a.group(g)
			if gs == nil {
				extra = append(extra, sessionGroupState{})
				continue
			}
			extra = append(extra, sessionGroupState{
				Tabs:   append([]string(nil), gs.Tabs...),
				Active: gs.Active,
			})
		}
		state.ExtraGroups = extra
	}

	state.Tests = a.testSessionState()

	branches := a.branchLogs.Snapshot()
	if len(branches) > 0 {
		state.BranchLogs = branches
	}

	if a.ws.composite() {
		open := []string{}
		for path, expanded := range a.folders {
			if expanded {
				open = append(open, path)
			}
		}
		sort.Strings(open)
		state.Expanded = &open
	}

	return state
}

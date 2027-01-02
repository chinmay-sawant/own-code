package app

import (
	"runtime"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/subagent"
	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// publishPreviewImages registers the image files and diagram strips the
// current documents hold.
func (a *App) publishPreviewImages() {
	if a.page == nil {
		return
	}

	if a.publishedImages == nil {
		a.publishedImages = map[string]*imageDoc{}
	}

	current := make(map[string]*imageDoc, len(a.docs))

	for _, doc := range a.docs {
		if doc == nil {
			continue
		}

		if doc.Image != nil {
			current[doc.Image.Src] = doc.Image
		}

		for _, row := range doc.Preview {
			if row.Image == "" || len(row.png) == 0 {
				continue
			}

			a.page.SetImage(row.Image, row.png)
		}
	}

	for src, img := range current {
		if a.publishedImages[src] == img {
			continue
		}

		a.page.SetImage(src, img.Bytes)
		a.publishedImages[src] = img
	}

	// Drop bytes for images whose document was closed or reloaded.
	for src := range a.publishedImages {
		if _, ok := current[src]; ok {
			continue
		}

		a.page.SetImage(src, nil)
		delete(a.publishedImages, src)
	}
}

// buildView assembles one frame from the current state.
func (a *App) buildView() View {
	a.syncFind()
	winW, _ := a.page.Size()
	workspace := a.ws.label()
	opencodeSettings := a.openCodeSettingsView()
	subagentMaxConc := opencodeSettings.SubagentMaxConcurrent
	if subagentMaxConc <= 0 {
		subagentMaxConc = subagent.DefaultMaxConcurrent
	}
	v := View{
		Mode:                          a.mode,
		Filter:                        clipFilterDisplay(clampFieldLen(a.filter)),
		Details:                       a.detailsPx() > 0,
		DevOn:                         a.devOn,
		MenuOpen:                      a.menuOpen,
		MenuX:                         a.menuX,
		MenuY:                         a.menuY,
		MenuRows:                      append([]menuViewRow(nil), a.menuItems...),
		Modal:                         a.paletteOpen || a.branchOpen || a.searchOpen || a.settingsOpen || a.confirmOpen || a.commitDialogOpen || a.fileMenu || a.browseOpen || a.termFocus || a.popupTrapsFocus(),
		SettingsOpen:                  a.settingsOpen,
		FileMenu:                      a.fileMenu,
		ProjectOpen:                   a.projectOpen,
		ProjectQuery:                  clampFieldLen(a.projectQuery),
		RecentOpen:                    a.recentOpen,
		BrowseOpen:                    a.browseOpen,
		IsWSL:                         isWSL(),
		IsWindows:                     runtime.GOOS == "windows",
		HasWSL:                        wsl.Available(),
		Alert:                         a.fileAlert,
		ThumbColor:                    thumbColorFor(a.theme),
		PanelColor:                    panelColorFor(a.theme),
		AutoSave:                      validAutoSave(a.autoSave),
		AutoSaveDelay:                 clampAutoSaveDelay(firstNonZero(a.autoSaveDelayMs, autoSaveDefaultDelay)),
		MaxFPS:                        a.EffectiveMaxFPS(),
		FPSLabel:                      FPSLabel(a.EffectiveMaxFPS()),
		SettingsTab:                   a.settingsTabName(),
		FontLabel:                     a.fontLabel(),
		AppName:                       appName,
		AppVersion:                    appVersion,
		AppScope:                      appScope,
		SettingsFile:                  a.settingsPath,
		UseGitignore:                  a.scanFilterAllowsGitignore(),
		SearchIgnored:                 a.scanFilterAllowsSearchIgnored(),
		SettingsNote:                  a.settingsNote,
		OpenCodePanel:                 a.openCodePanelView(),
		Review:                        a.reviewViewState(),
		OpenCodePrompt:                a.openCode.composer.text,
		ModelFilter:                   a.openCodeModelFilter(),
		ReviewerName:                  a.review.formName,
		ReviewerFocus:                 a.review.formFocus,
		OpenCodeConnected:             a.anyOpenCodeConnected(),
		OpenCodeStatus:                a.openCode.status,
		OpenCodeAutopilot:             !opencodeSettings.ManualApprovals,
		OpenCodePanelOnStart:          !opencodeSettings.PanelStartHidden,
		OpenCodeSubagentsOn:           !opencodeSettings.SubagentsDisabled,
		OpenCodeSubagentMaxConcurrent: subagentMaxConc,
		OpenCodeMaxStepsLabel:         formatStepLimitLabel(opencodeSettings.MaxSteps, agent.DefaultMaxSteps),
		OpenCodeSubagentStepsLabel:    formatStepLimitLabel(opencodeSettings.SubagentMaxSteps, subagent.DefaultMaxSteps),
		Workspace:                     shortPath(workspace),
		WorkspaceLabel:                clipRunes(shortPath(workspace), 20),
		GitRoot:                       shortPath(a.ws.Root),
		Branch:                        a.changes.Branch,
		NoGit:                         a.changes.Branch == "no git",
		Changed:                       len(a.changes.Files) + len(a.changes.Conflicts),
		DevNote:                       a.changes.Note,
		ScanBudget:                    a.ws.ScanBudget(),
		WatchNote:                     a.watchNote,
		FilterNote:                    a.filterNote(),
		DirLoadNote:                   a.dirLoadNote,
		HoverPath:                     shortPath(a.displayPath(a.hoverPath)),
		Dirty:                         a.dirtyCount(),
		Toast:                         a.toast,
		Notifications:                 a.notificationCenterView(),
		LSP:                           a.lspViewData(),
		Wrap:                          a.wrapFirstPane(),
		WrapActive:                    a.wrapNow(),
		WrapFile:                      a.hasWrapOverride(a.activeWrapPath()),
		ScrollX:                       0,
		FindQuery:                     clampFieldLen(a.findQuery),
		FindOpen:                      a.findOpen,
		FindFirst:                     a.findOpen && a.findGroup() == 0,
		FindCase:                      a.findCase,
		FindCurrent:                   a.findCurrent(),
		FindTotal:                     len(a.findHits),
		ReplaceOpen:                   a.replaceOpen,
		ReplaceQuery:                  clampFieldLen(a.replaceQuery),
		ReplaceRegex:                  a.replaceRegex,
		ReplaceWholeWord:              a.replaceWholeWord,
		FindError:                     a.findError,
		BranchQuery:                   clampFieldLen(a.branchQuery),
		Split:                         a.split && a.mode == "explorer",
		FocusGroup:                    a.focusGroup,
		FocusedPane:                   0,
	}
	if a.fileMenu || a.projectOpen || a.recentOpen {
		v.RecentFlyX = a.recentFlyoutX()
		v.RecentFlyY = a.recentFlyoutY()
		v.RecentRoots = titleRows(a.recentRootRows())
		v.QuickRoots = titleRows(a.quickRootRows())
	}
	if a.browseOpen {
		v.BrowseRoot = shortPath(a.browseRoot)
		v.BrowseName = clipBrowsePath(winW, shortPath(a.browseDisplayName()))
		v.BrowseQuery = clampFieldLen(a.browseFilter)
		v.BrowseEntries = titleRows(a.browseWindowedEntries())
		v.BrowseTotal = len(a.browseFilteredEntries())
	}
	if a.settingsOpen {
		v.Themes = a.themeRows()
		v.ThemeOS = a.themeOS
		v.FPSOptions = fpsRows(a.EffectiveMaxFPS())
		v.KeymapRows = groupKeymapRows(a.keymapRows())
		v.HelpRows = groupKeymapRows(a.helpRows())
		v.ScanText = a.scanDraftText()
		v.SearchText = a.searchDraftText()
		v.ScanBad = invalidGlobLines(v.ScanText)
		v.SearchBad = invalidGlobLines(v.SearchText)
		v.ScanMatch = a.scanExcludeMatchCount()
		v.SearchSkip = a.searchExcludeSkipCount()
		v.OpenCodeModelSelection = openCodeModelSelection(opencodeSettings.ProviderID, opencodeSettings.ModelID)
		v.OpenCodeSubagentSelection = openCodeModelSelection(opencodeSettings.SubagentProviderID, opencodeSettings.SubagentModelID)
		v.OpenCodeExploreSelection = openCodeModelSelection(opencodeSettings.ExploreProviderID, opencodeSettings.ExploreModelID)
		v.OpenCodeModels = openCodeModelRows(a.allOpenCodeModels())
		v.OpenCodeProviders = a.openCodeProviderRows()
	}
	if v.OpenCodeStatus == "" {
		v.OpenCodeStatus = openCodeSetupStatus()
	}

	if v.Split {
		v.FocusedPane = a.activeGroupIndex()
		v.SplitAxis = a.splitAxis.String()
		v.SplitVertical = a.splitAxis == splitAxisVertical && a.groupCount() == 2
		v.SplitGrid = a.splitAxis == splitAxisGrid || a.groupCount() > 2
	}

	if !a.wrapForGroup(0) {
		v.ScrollX = a.scrollXFor(0)
	}

	if a.mode == "explorer" {
		v.Tree, v.TreeTotal, v.TreeCount, v.Filtered = a.treeRows()
		v.TreeStart = a.treeOffset
		v.StickyTree = a.stickyTreeRows()
		v.TreeVisible = a.treeVisibleRows()
		a.fillTreeScroll(&v)
		a.fillSideSections(&v)
	}
	v.Tests = a.testViewState()
	v.TestFilter = clampFieldLen(a.tests.filter)
	v.ExplorerInputOpen = a.explorerInput.Open
	v.ExplorerInputPrompt = a.explorerInput.Open && a.filter != ""
	v.ExplorerInputTitle = a.explorerInputTitle()
	v.ExplorerInputValue = clampFieldLen(a.explorerInput.Value)
	v.ExplorerInputError = a.explorerInput.Error
	if a.browseOpen {
		a.fillBrowseScroll(&v)
	}
	if a.settingsOpen {
		a.fillSettingsScroll(&v)
	}
	v.Tabs, v.TabsPrev, v.TabsNext = a.windowTabRows(0)
	v.TabsDropAppend = a.tabDropAppend(0)
	v.Recent = a.recentRows()
	v.ActiveTab = a.active
	v.PaletteQuery = clampFieldLen(a.paletteQuery)
	v.SearchQuery = clampFieldLen(a.searchQuery)
	v.SearchReplace = clampFieldLen(a.searchReplace)
	v.Palette = a.paletteView()
	v.Search = a.searchViewState()
	v.FileNav = a.fileNavViewState()
	v.ChangeLabel = a.fileNavSummary()
	v.Confirm = a.confirmViewState()
	v.Popup = a.popupView()
	v.CommitMessage = a.commitDialogMsg
	v.CommitDialog = a.commitDialogViewState()

	v.PaneLeft, v.PaneWidth = a.paneGeometry()
	var splitRects []paneRect
	var splitOriginX, splitOriginY int
	if v.Split {
		if a.splitAxis == splitAxisHorizontal && a.groupCount() == 2 {
			v.SplitDivLeft, v.SplitDivW = a.splitDividerGeometry()
			v.SplitDivTop = a.splitDividerTopPx()
			v.SplitDivH = a.splitDividerHPx()
		} else {
			splitOriginX = a.windowControlLeftPx()
			splitOriginY = a.zx(windowControlTop)
			var divs []paneDivider
			splitRects, divs = a.computePaneLayout(a.editorWidth(), a.splitDividerHPx())
			if len(splitRects) > 0 {
				v.PaneLeft = splitOriginX + splitRects[0].X
				v.PaneTop = splitOriginY + splitRects[0].Y
				v.PaneWidth = splitRects[0].W
				v.PaneHeight = splitRects[0].H
			}
			if len(divs) > 0 {
				d0 := divs[0]
				v.SplitDivLeft = splitOriginX + d0.X
				v.SplitDivTop = splitOriginY + d0.Y
				v.SplitDivW = d0.W
				v.SplitDivH = d0.H
				v.SplitDivVertical = d0.Axis == splitAxisVertical
			}
			for i := 1; i < len(divs); i++ {
				d := divs[i]
				id := "split-divider-" + strconv.Itoa(i+1)
				v.ExtraDividers = append(v.ExtraDividers, splitDividerView{
					ID:       id,
					Left:     splitOriginX + d.X,
					Top:      splitOriginY + d.Y,
					Width:    d.W,
					Height:   d.H,
					Vertical: d.Axis == splitAxisVertical,
					Action:   id,
				})
			}
		}
	}

	if doc := a.groupDoc(0); doc != nil {
		v.Active = doc.Path
		v.ActiveDir = shortPath(dirName(doc.Path))
		v.ActiveName = baseName(doc.Path)
		v.Lang = doc.Lang
		v.LangLabel = languageInfo(doc.Lang).Label
		v.Badge = languageInfo(doc.Lang).Badge
		v.LineCount = len(doc.Lines)
		v.ByteSize = humanSize(doc.ByteSize)
		v.Encoding = doc.Encoding
		v.EOL = doc.EOL
		v.Indent = doc.Indent
		v.Truncated = doc.Truncated
		v.Status = a.statuses[doc.Path]
		v.StatusClass = "st-" + strings.ToLower(v.Status)
		v.Outline = doc.Outline
		v.CanEdit = doc.CanEdit()
		v.Editing = a.editing && a.editPath() == doc.Path
		v.EditDirty = a.dirty[doc.Path]

		if v.Editing && a.edit != nil {
			v.EditText = a.edit.Text()
		}
	}

	if a.mode == "changes" || a.mode == "merge" {
		a.fillDiff(&v)
		a.fillHistory(&v)

		if a.mode == "merge" {
			a.fillMerge(&v)
		}
	} else {
		a.fillCode(&v)

		if doc := a.groupDoc(0); doc != nil {
			a.fitFileBar(&v, doc)
		}
	}

	if v.Split {
		if len(splitRects) > 1 {
			v.Second = a.buildGroupView(1, splitRects[1], true, splitOriginX, splitOriginY)
			for _, r := range splitRects[2:] {
				v.ExtraPanes = append(v.ExtraPanes, a.buildGroupView(r.Group, r, true, splitOriginX, splitOriginY))
			}
		} else {
			v.Second = a.secondView()
		}
	}

	v.TitleBar = a.windowControl
	if v.TitleBar {
		v.TitleBarMax = a.page.Window().Maximized()
	}

	v.ZoomLabel = a.statusZoomLabel()
	v.EditorZoom = a.zoomPerViewValue("editor")
	v.TerminalZoom = a.zoomPerViewValue("terminal")
	v.EditorZoomLabel = a.zoomPerViewLabel("editor")
	v.TerminalZoomLabel = a.zoomPerViewLabel("terminal")
	if a.settingsOpen && a.settingsTabName() == "lsp" {
		v.LSPOn = lspEnabled(a.settings.LSP)
		v.LSPFormatOnSave = a.settings.Format != nil && a.settings.Format.LSP
		v.LSPRows = a.lspSettingsRows()
	}
	if a.settingsOpen && a.settingsTabName() == "mcp" {
		v.MCPRows = a.mcpSettingsRows()
	}
	if a.settingsOpen {
		v.LineNumbersOn = !a.lineNumbersOff
		v.WhitespaceOn = a.whitespaceOn
		if path := a.activeWrapPath(); path != "" {
			v.WrapFileAvail = true
			v.WrapFileOn = a.wrapForPath(path)
		}
	}
	v.KeymapCapture = a.keymapCapture
	v.KeymapPending = a.keymapPendingMessage()

	v.CmdTitle = "Search files"
	switch {
	case a.mode == "merge" && a.mergePath != "":
		v.CmdTitle = a.mergePath
	case a.mode == "changes":
		if v.Diff.Selected != "" {
			v.CmdTitle = v.Diff.Selected
		} else {
			v.CmdTitle = "Working tree"
		}
	case v.Active != "":
		v.CmdTitle = a.displayPath(v.Active)
	}
	v.ActiveTitle = a.displayPath(v.Active)

	winW, _ = a.page.Size()
	v.CmdText = clipCmdbarText(winW, v.CmdTitle)
	v.NavBack = a.canNavBack()
	v.NavForward = a.canNavForward()
	v.NavBackTitle = a.navBackTitle()
	v.NavForwardTitle = a.navForwardTitle()

	v.EditorScroll = a.editorScrollForGroup(0)
	v.Minimap = a.minimapForGroup(0)
	if a.split && a.mode == "explorer" {
		v.Second.EditorScroll = a.editorScrollForGroup(1)
		v.Second.Minimap = a.minimapForGroup(1)
		for i := range v.ExtraPanes {
			g := v.ExtraPanes[i].Group
			v.ExtraPanes[i].EditorScroll = a.editorScrollForGroup(g)
			v.ExtraPanes[i].Minimap = a.minimapForGroup(g)
		}
	}
	v.CommitTip = a.commitTip
	if a.coverage.tip.Show {
		v.CommitTip = a.coverage.tip
	}
	v.InlineCard = a.inlineCard
	v.CardDraft, v.CardNote = a.cardDraft, a.cardNote
	if v.InlineCard.Show {
		a.fillInlineCardModels(&v.InlineCard)
		// Keep the card (with model bar + ask input + optional picker) on the page.
		tall := 230
		if v.InlineCard.ModelMenu != "" {
			tall = 380
		}
		v.InlineCard.Top = max(inlineCardGap, min(v.InlineCard.Top, a.viewportH-a.zx(tall)))
	}
	v.BottomPanelLeft, v.BottomPanelWidth = a.windowControlLeftPx(), a.editorWidth()
	v.Nav = a.navViewData(v.BottomPanelLeft, v.BottomPanelWidth)
	v.Graph = a.graphViewData()
	v.Terminal = a.terminalView()
	v.SpaceHeight = a.contentHeight()
	a.fillDrawer(&v)
	a.fillDebug(&v)
	shortViewPaths(&v)
	a.fitStatusBar(&v)
	a.fitTitleBar(&v)

	return v
}

// fillCode fills the first editor group, its visible rows, and the empty state.
func (a *App) fillCode(v *View) {
	doc := a.groupDoc(0)
	v.BlameOn = a.blameOn
	v.LineNumbers = !a.lineNumbersOff
	v.BlameNote, v.BlameShow = a.blameStatus(doc)
	if doc == nil {
		v.Welcome = true
		v.Active = ""

		return
	}

	if doc.Err != "" {
		v.Empty = true
		v.EmptyKind = "error"
		v.EmptyTitle = "Cannot open " + baseName(doc.Path)
		v.EmptyBody = doc.Err

		return
	}

	if doc.Binary {
		v.Empty = true
		v.EmptyKind = "binary"
		v.EmptyTitle = "Binary file"
		v.EmptyBody = "The viewer reads text files only. Pick a source file in the explorer."

		return
	}

	if doc.Image != nil {
		v.BlameNote, v.BlameShow = "", false
		v.Image = a.imageViewFor(doc, 0)

		return
	}

	v.Previewable = doc.Lang == langMarkdown
	v.Preview = a.preview && v.Previewable && a.activeGroup() == 0
	cols := a.codeColsForGroup(0)

	slicePane0 := func(total, reserve int) (int, int, int) {
		if a.split && a.splitAxis != splitAxisHorizontal {
			return a.windowSliceForGroupReserve(0, total, reserve)
		}
		return a.windowSliceReserve(0, total, reserve)
	}

	if v.Preview {
		// The blame column paints code rows only; the rendered preview
		// keeps its own gutter.
		v.BlameNote, v.BlameShow = "", false
		doc.ensurePreview(cols)
		// Pinned headings take headroom above the rows, as in the source view.
		sticky := a.stickyForGroup(0)
		v.Sticky = sticky
		start, end, _ := slicePane0(len(doc.Preview), len(sticky))
		v.TrackTop = len(sticky) * a.zx(rowH)

		if len(doc.Preview) > 0 {
			v.PreviewRows = doc.Preview[start:end]
		}

		return
	}

	// The sticky block takes headroom above the windowed rows: the track
	// shifts down by its height and the slice shrinks by the same rows so
	// the pane stays exactly full.
	sticky := a.stickyForGroup(0)
	v.Sticky = sticky
	reserve := len(sticky)
	v.TrackTop = reserve * a.zx(rowH)

	start, end, _ := slicePane0(len(doc.Lines), reserve)
	if plan := a.rowPlan(doc, 0); plan != nil {
		start, end, _ = slicePane0(len(plan.Rows), reserve)
		// Never start mid-line: a scroll offset landing inside a wrapped
		// source line would fill the viewport with No==0 continuations and
		// blank the gutter. Snap back to the line start and keep the same
		// visible count.
		if len(plan.Rows) > 0 && start > 0 && start < len(plan.Rows) {
			if lineStart := plan.firstRow(plan.lineAt(start)); lineStart < start {
				shift := start - lineStart
				start = lineStart
				end += shift
				if end > len(plan.Rows) {
					end = len(plan.Rows)
				}
			}
		}
		v.Rows = a.copyFindRows(cloneCodeRows(plan.Rows[start:end]))
		v.Rows = a.markBracketRows(v.Rows)
		a.decorateCodeRows(doc, v.Rows, 0)
		a.decorateDiagnostics(doc, v.Rows)
		a.decorateGutterActions(doc, v.Rows)
		a.decorateBreakpoints(doc, v.Rows)
		a.decorateCoverage(doc, v.Rows)
		a.decorateEditRows(v.Rows)
		a.decorateGuides(doc, v.Rows, 0)
		a.decorateBlame(doc, v.Rows, 0)
		a.decorateFolds(doc, v.Rows)
		a.decorateWhitespace(doc, v.Rows)
		a.sliceUnwrappedCodeRowsFor(v.Rows, cols, 0)
		v.BlameInlineRows = a.inlineBlameRows(v.Rows, v.TrackTop, doc, 0)

		return
	}

	v.Rows = make([]codeRow, 0, end-start)

	for i := start; i < end; i++ {
		row := codeRow{No: i + 1, Line: i, Segments: docRowSegments(doc, i)}
		if !a.wrapForGroup(0) {
			row.ScrollX = a.scrollXFor(0)
		}
		v.Rows = append(v.Rows, row)
	}

	v.Rows = a.copyFindRows(v.Rows)
	v.Rows = a.markBracketRows(v.Rows)
	a.decorateCodeRows(doc, v.Rows, 0)
	a.decorateDiagnostics(doc, v.Rows)
	a.decorateGutterActions(doc, v.Rows)
	a.decorateBreakpoints(doc, v.Rows)
	a.decorateCoverage(doc, v.Rows)
	a.decorateEditRows(v.Rows)
	a.decorateGuides(doc, v.Rows, 0)
	a.decorateBlame(doc, v.Rows, 0)
	a.decorateFolds(doc, v.Rows)
	a.decorateWhitespace(doc, v.Rows)

	a.sliceUnwrappedCodeRowsFor(v.Rows, cols, 0)
	v.BlameInlineRows = a.inlineBlameRows(v.Rows, v.TrackTop, doc, 0)
}

// sliceUnwrappedCodeRowsFor is sliceUnwrappedCodeRows for one editor group,
// so split panes slice against their own horizontal offset.
func (a *App) sliceUnwrappedCodeRowsFor(rows []codeRow, cols, group int) {
	if a.wrapForGroup(group) {
		return
	}

	col, rem := a.hscrollWindowFor(group, a.cellW("editor"), cols)

	for i := range rows {
		rows[i].Segments = sliceSegments(rows[i].Segments, col, cols)
		rows[i].ScrollX = rem
		if rows[i].BlameInline != "" && col+codeRowRuneCount(rows[i]) < rows[i].BlameInlineEnd {
			rows[i].BlameInline = ""
		}
	}
}

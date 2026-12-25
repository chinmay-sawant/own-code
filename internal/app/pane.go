package app

import (
	"math"
	"strings"
)

const paneMinWidth = 220

// codeClipSlack keeps the last glyph inside the row. The painted advance
// matches a.zf(codeCellW); without this slack a full row still enters the right padding.
const codeClipSlack = 8

// Preview rows keep the source line-number gutter. .prow pads both sides,
// .pln takes a 44 px line-number box mirroring the editor .ln, .pmark takes
// an 18 px marker whose 7 px right padding is ink headroom, and a quote row
// adds a 2 px left border. The budget subtracts the line-number box and the
// marker box, repeats the marker padding on the right, and rounds the
// measured 7.321 px advance of the 12.2 px body face up to 7.5 px, so a full
// row keeps at least one glyph clear of the right padding.
const (
	previewPadX        = 22
	previewLineW       = 44
	previewMarkW       = 18
	previewMarkPad     = 7
	previewQuoteBorder = 2
	previewCellW       = 7.5
	previewSlack       = 8

	// previewHeadingCellW covers the 14 px heading face. A heading row drops
	// the marker column but keeps the line-number gutter, so its budget
	// starts after the row padding, the line numbers, and the slack.
	previewHeadingCellW = 8.5
)

// imageViewPad is the .image-view padding on each side, at 1x zoom.
const imageViewPad = 24

// imageViewFor fits one pane's image document into the editor body. The
// padded viewer box is measured in page pixels, so the padding is scaled
// through zx and the fit never escapes the pane. A zero view means the pane
// has no image to draw.
func (a *App) imageViewFor(doc *fileDoc, group int) imageView {
	if doc == nil || doc.Image == nil {
		return imageView{}
	}

	img := doc.Image
	if img.Width <= 0 || img.Height <= 0 {
		return imageView{}
	}

	pad := a.zx(imageViewPad)
	availW := a.groupEditorWidth(group) - 2*pad
	availH := a.editorClearHeight() - 2*pad
	w, h := fitImageSize(img.Width, img.Height, availW, availH)

	scale := 0
	if w > 0 {
		scale = int(math.Round(float64(w) / float64(img.Width) * zoomPercent))
	}

	return imageView{
		On:       true,
		Src:      img.Src,
		W:        w,
		H:        h,
		NaturalW: img.Width,
		NaturalH: img.Height,
		Format:   img.Format,
		Scale:    scale,
	}
}

// activeGroup returns the legacy 0/1 group index for callers backed by [2]
// arrays; N-pane callers use activeGroupIndex.
func (a *App) activeGroup() int {
	if !a.split || a.focusGroup != 1 {
		return 0
	}

	return 1
}

// groupTabs returns one group's tab paths.
func (a *App) groupTabs(group int) []string {
	if group == 0 {
		return a.tabs
	}
	if group == 1 {
		return a.tabs2
	}
	if g := a.group(group); g != nil {
		return g.Tabs
	}

	return nil
}

// groupActive returns one group's active tab index.
func (a *App) groupActive(group int) int {
	if group == 0 {
		return a.active
	}
	if group == 1 {
		return a.active2
	}
	if g := a.group(group); g != nil {
		return g.Active
	}

	return 0
}

// groupDoc returns the document behind one group's active tab.
func (a *App) groupDoc(group int) *fileDoc {
	tabs := a.groupTabs(group)
	active := a.groupActive(group)
	if active < 0 || active >= len(tabs) {
		return nil
	}

	return a.docs[tabs[active]]
}

// groupPaths returns every path open in any group.
func (a *App) groupPaths() []string {
	n := a.groupCount()
	out := make([]string, 0, len(a.tabs)+len(a.tabs2))
	out = append(out, a.tabs...)
	if n > 1 || len(a.tabs2) > 0 {
		out = append(out, a.tabs2...)
	}
	for g := 2; g < n; g++ {
		if gs := a.group(g); gs != nil {
			out = append(out, gs.Tabs...)
		}
	}

	return out
}

// paneGeometry returns the left edge and width of the first pane.
func (a *App) paneGeometry() (int, int) {
	total := a.editorWidth()
	if !a.split || a.mode != "explorer" {
		return a.windowControlLeftPx(), total
	}

	if a.splitAxis != splitAxisHorizontal || a.groupCount() > 2 {
		for _, r := range a.computePaneRects(total, a.splitDividerHPx()) {
			if r.Group == 0 {
				return a.windowControlLeftPx() + r.X, r.W
			}
		}
		return a.windowControlLeftPx(), total
	}

	left := int(float64(total) * a.splitRatio)
	minW := a.zx(paneMinWidth)
	if left < minW {
		left = minW
	}

	if left > total-minW {
		left = total - minW
	}

	if left < 1 {
		left = total
	}

	return a.windowControlLeftPx(), left
}

// secondGeometry returns the left edge and width of the second pane.
func (a *App) secondGeometry() (int, int) {
	total := a.editorWidth()
	if a.split && a.mode == "explorer" && (a.splitAxis != splitAxisHorizontal || a.groupCount() > 2) {
		for _, r := range a.computePaneRects(total, a.splitDividerHPx()) {
			if r.Group == 1 {
				return a.windowControlLeftPx() + r.X, r.W
			}
		}
		return a.windowControlLeftPx(), total
	}

	left, width := a.paneGeometry()

	secondLeft := left + width + 1
	secondWidth := total - width - 1
	if secondWidth < 1 {
		secondWidth = 1
	}

	return secondLeft, secondWidth
}

// codeColsFor is the monospace cell count inside a pane width.
func (a *App) codeColsFor(width int) int {
	avail := width - a.zx(codeGutter-lnFullW+a.lnColumnW()) - a.zx(codePadRight) - a.zx(editorBorderPad) - a.zx(codeClipSlack)
	cols := int(float64(avail) / a.zf(codeCellW))
	if cols < wrapMinCols {
		cols = wrapMinCols
	}

	return cols
}

// groupEditorWidth is the pane width for one editor group.
func (a *App) groupEditorWidth(group int) int {
	width := a.editorWidth()
	if a.split && a.mode == "explorer" && (a.splitAxis != splitAxisHorizontal || a.groupCount() > 2) {
		for _, r := range a.computePaneRects(width, a.splitDividerHPx()) {
			if r.Group == group {
				return r.W
			}
		}
		return width
	}
	if group == 1 {
		_, width = a.secondGeometry()
	} else if a.split {
		_, width = a.paneGeometry()
	}

	return width
}

// codeColsForGroup returns the cell count for one editor group. A group that
// is showing Markdown preview uses the preview row's own padding and marker.
func (a *App) codeColsForGroup(group int) int {
	width := a.groupEditorWidth(group) - a.minimapReserveWidth(group)
	if doc := a.groupDoc(group); doc != nil && doc.Lang == langMarkdown && a.preview && a.activeGroup() == group {
		return a.previewColsForDoc(width, doc)
	}

	cols := a.codeColsFor(width)
	// The blame column takes horizontal room like the number gutter, so the
	// wrap budget shrinks while it shows and wrapped rows never slide under
	// the annotations.
	if doc := a.groupDoc(group); a.blameShows(doc) {
		cols -= int(float64(a.zx(blameGutterW)) / a.zf(codeCellW))
		if cols < wrapMinCols {
			cols = wrapMinCols
		}
	}

	return cols
}

// previewCols is the column budget for rendered Markdown.
func (a *App) previewCols() int {
	return a.previewColsForDoc(a.groupEditorWidth(a.activeGroup()), a.activeDoc())
}

// previewColsFor is the cell count inside a preview pane. The budget is
// conservative: every subtracted length comes from the preview stylesheet and
// a.zf(previewCellW) is wider than the painted advance, so a full row cannot reach
// the right padding even when the face resolves a little wide.
func (a *App) previewColsFor(width int) int {
	avail := width - a.zx(previewPadX) - a.zx(previewPadX) - a.zx(previewLineW) - a.zx(previewMarkW) - a.zx(previewMarkPad) - a.zx(previewQuoteBorder) - a.zx(previewSlack)
	cols := int(float64(avail) / a.zf(previewCellW))
	if cols < wrapMinCols {
		cols = wrapMinCols
	}

	return cols
}

// previewColsForDoc narrows the whole preview to the heading budget when a
// heading uses the larger face and would not fit the body budget.
func (a *App) previewColsForDoc(width int, doc *fileDoc) int {
	cols := a.previewColsFor(width)
	if doc == nil {
		return cols
	}

	headingCols := a.previewHeadingColsFor(width)
	if headingCols >= cols || !hasWideHeading(doc.Lines, headingCols) {
		return cols
	}

	return headingCols
}

// previewHeadingColsFor is the heading cell count inside a preview pane. A
// heading row has no marker column but keeps the line-number gutter, so only
// the row padding, the line numbers, and the slack apply.
func (a *App) previewHeadingColsFor(width int) int {
	avail := width - a.zx(previewPadX) - a.zx(previewPadX) - a.zx(previewLineW) - a.zx(previewSlack)
	cols := int(float64(avail) / a.zf(previewHeadingCellW))
	if cols < wrapMinCols {
		cols = wrapMinCols
	}

	return cols
}

// hasWideHeading reports whether a heading's visible text is longer than cols.
// Fenced code is skipped so a comment starting with # cannot narrow the page.
func hasWideHeading(lines []string, cols int) bool {
	inFence := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if isFenceLine(trimmed) {
			inFence = !inFence

			continue
		}

		if inFence || !strings.HasPrefix(trimmed, "#") {
			continue
		}

		r := []rune(trimmed)
		level, offset := headingLevel(r)
		if level == 0 {
			continue
		}

		if len([]rune(plainInline(strings.TrimSpace(string(r[offset:]))))) > cols {
			return true
		}
	}

	return false
}

// secondView builds the right-hand (or bottom) editor pane.
func (a *App) secondView() secondaryView {
	return a.buildGroupView(1, paneRect{}, false, 0, 0)
}

// buildGroupView builds one secondary/extra editor pane (group >= 1) using
// either legacy horizontal secondGeometry (when hasRect is false) or exact
// paneRect coordinates from computePaneLayout (when hasRect is true).
func (a *App) buildGroupView(group int, rect paneRect, hasRect bool, originX, originY int) secondaryView {
	s := secondaryView{
		Open:      true,
		Group:     group,
		Num:       group + 1,
		ActiveTab: a.groupActive(group),
		Focused:   a.activeGroupIndex() == group,
	}
	if hasRect {
		s.Left = originX + rect.X
		s.Top = originY + rect.Y
		s.Width = rect.W
		s.Height = rect.H
		s.Vertical = a.splitAxis == splitAxisVertical && a.groupCount() == 2
		s.Grid = a.splitAxis == splitAxisGrid || a.groupCount() > 2
		s.BorderLeft = rect.X > 0
		s.BorderTop = rect.Y > 0
	} else {
		s.Left, s.Width = a.secondGeometry()
		s.BorderLeft = true
	}

	s.Tabs, s.TabsPrev, s.TabsNext = a.windowTabRowsForGroup(group)
	s.TabsDropAppend = a.tabDropAppend(group)
	doc := a.groupDoc(group)
	if doc == nil {
		s.Welcome = true

		return s
	}

	s.Active = doc.Path
	s.Crumbs = a.crumbsWithSymbols(doc, group)
	s.ActiveDir = dirName(doc.Path)
	s.ActiveName = baseName(doc.Path)
	winW, _ := a.page.Size()
	s.ActiveNameShort, s.ActiveDirShort = clipSecondCrumbPath(s.Width, winW, s.ActiveName, s.ActiveDir)
	fitCrumbNames(s.Crumbs, len([]rune(s.ActiveNameShort))+len([]rune(s.ActiveDirShort))+symbolCrumbRunes(s.Crumbs), s.ActiveNameShort)
	s.BlameNote, s.BlameShow = a.blameStatus(doc)
	s.Wrap = a.wrapForGroup(group)
	s.Lang = doc.Lang
	s.LangLabel = languageInfo(doc.Lang).Label
	s.Badge = languageInfo(doc.Lang).Badge
	s.LineCount = len(doc.Lines)
	s.ByteSize = humanSize(doc.ByteSize)
	s.Status = a.statuses[doc.Path]
	s.StatusClass = "st-" + strings.ToLower(s.Status)
	s.Truncated = doc.Truncated
	s.CanEdit = doc.CanEdit()
	s.Editing = a.editing && a.editPath() == doc.Path
	s.EditDirty = a.isDirty(doc.Path)

	if doc.Err != "" {
		s.Empty = true
		s.EmptyKind = "error"
		s.EmptyTitle = "Cannot open " + baseName(doc.Path)
		s.EmptyBody = doc.Err

		return s
	}

	if doc.Binary {
		s.Empty = true
		s.EmptyKind = "binary"
		s.EmptyTitle = "Binary file"
		s.EmptyBody = "The viewer reads text files only. Pick a source file in the explorer."

		return s
	}

	if doc.Image != nil {
		s.BlameNote, s.BlameShow = "", false
		s.Image = a.imageViewFor(doc, group)

		return s
	}

	s.Previewable = doc.Lang == langMarkdown
	s.Preview = a.preview && s.Previewable && a.activeGroupIndex() == group

	cols := a.codeColsForGroup(group)
	useGroupHeight := a.split && (a.splitAxis != splitAxisHorizontal || group >= 2)
	sliceRows := func(total, reserve int) (int, int, int) {
		if useGroupHeight {
			return a.windowSliceForGroupReserve(group, total, reserve)
		}
		return a.windowSliceReserve(group, total, reserve)
	}

	if s.Preview {
		s.BlameNote, s.BlameShow = "", false
		doc.ensurePreview(cols)
		// Pinned headings take headroom above the rows, as in the source view.
		sticky := a.stickyForPane(group)
		s.Sticky = sticky
		start, end, _ := sliceRows(len(doc.Preview), len(sticky))
		s.TrackTop = len(sticky) * a.zx(rowH)

		if len(doc.Preview) > 0 {
			s.PreviewRows = doc.Preview[start:end]
		}

		return s
	}

	// Like the first pane, the sticky block takes headroom above the
	// windowed rows so the pane stays exactly full.
	sticky := a.stickyForPane(group)
	s.Sticky = sticky
	reserve := len(sticky)
	s.TrackTop = reserve * a.zx(rowH)

	if plan := a.rowPlan(doc, group); plan != nil {
		start, end, _ := sliceRows(len(plan.Rows), reserve)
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
		s.Rows = cloneCodeRows(plan.Rows[start:end])
		a.decoratePaneCodeRows(doc, s.Rows, group)
		a.decorateDiagnostics(doc, s.Rows)
		a.decorateBreakpoints(doc, s.Rows)
		a.decorateGuides(doc, s.Rows, group)
		a.decorateBlame(doc, s.Rows, group)
		a.decorateFolds(doc, s.Rows)
		a.decorateWhitespace(doc, s.Rows)
		a.sliceUnwrappedCodeRowsFor(s.Rows, cols, group)
		joinBlankRows(s.Rows)
		s.BlameInlineRows = a.inlineBlameRows(s.Rows, s.TrackTop, doc)

		return s
	}

	start, end, _ := sliceRows(len(doc.Lines), reserve)
	if !a.wrapForGroup(group) {
		s.ScrollX = a.scrollXFor(group)
	}

	for i := start; i < end; i++ {
		row := codeRow{No: i + 1, Line: i, Segments: docRowSegments(doc, i)}
		if !a.wrapForGroup(group) {
			row.ScrollX = a.scrollXFor(group)
		}
		s.Rows = append(s.Rows, row)
	}

	a.decoratePaneCodeRows(doc, s.Rows, group)
	a.decorateDiagnostics(doc, s.Rows)
	a.decorateBreakpoints(doc, s.Rows)
	a.decorateGuides(doc, s.Rows, group)
	a.decorateBlame(doc, s.Rows, group)
	a.decorateFolds(doc, s.Rows)
	a.decorateWhitespace(doc, s.Rows)
	a.sliceUnwrappedCodeRowsFor(s.Rows, cols, group)
	joinBlankRows(s.Rows)
	s.BlameInlineRows = a.inlineBlameRows(s.Rows, s.TrackTop, doc)

	return s
}

// windowTabRowsForGroup returns visible tab rows and overflow arrows for any
// group 0..N-1 without indexing fixed [2]int arrays for groups >= 2.
func (a *App) windowTabRowsForGroup(group int) ([]tabRow, bool, bool) {
	if group < 2 {
		return a.windowTabRows(group)
	}

	gs := a.group(group)
	if gs == nil {
		return nil, false, false
	}

	rows := a.tabRowsFor(group)
	if len(rows) == 0 {
		gs.TabStart = 0
		return nil, false, false
	}

	gs.ensureMaps()
	for i := range rows {
		rows[i].Pinned = gs.Pinned[rows[i].Path]
		rows[i].Preview = !rows[i].Pinned && gs.PreviewTab == rows[i].Path
	}

	start := gs.TabStart
	if start < 0 {
		start = 0
	}
	if start >= len(rows) {
		start = len(rows) - 1
	}
	gs.TabStart = start

	budget := a.groupEditorWidth(group) - 2*a.zx(tabNavPx) - 2*a.zx(tabNavMarginPx) - a.zx(tabFillMinPx)
	if start > 0 {
		budget -= a.zx(tabNavPx) + a.zx(tabNavMarginPx)
	}

	end := a.tabWindowEnd(rows, start, budget, false)
	if end < len(rows) {
		end = a.tabWindowEnd(rows, start, budget, true)
	}

	return rows[start:end], start > 0, end < len(rows)
}

// stickyForPane returns sticky headers for any group 0..N-1 without indexing
// a.scrollGroup[group] when group >= 2.
func (a *App) stickyForPane(group int) []stickyRow {
	if group < 2 {
		return a.stickyForGroup(group)
	}
	if !a.stickyEnabledForGroup(group) {
		return nil
	}
	doc := a.groupDoc(group)
	if doc == nil || len(doc.Lines) == 0 {
		return nil
	}

	visual := a.groupScrollY(group) / a.zx(rowH)
	if visual < 0 {
		visual = 0
	}
	topLine := visual
	if a.previewActive(group, doc) {
		if visual < len(doc.Preview) {
			topLine = doc.Preview[visual].Line
		} else if len(doc.Preview) > 0 {
			topLine = doc.Preview[len(doc.Preview)-1].Line
		}
	} else if plan := a.rowPlan(doc, group); plan != nil {
		if len(plan.Rows) == 0 {
			topLine = 0
		} else {
			if visual >= len(plan.Rows) {
				visual = len(plan.Rows) - 1
			}
			topLine = plan.Rows[visual].Line
		}
	} else if topLine >= len(doc.Lines) {
		topLine = len(doc.Lines) - 1
	}

	return stickyChain(doc.Outline, topLine)
}

// decoratePaneCodeRows applies inline change markers to visible rows for any
// group 0..N-1 without indexing a.scrollGroup[group] for groups >= 2.
func (a *App) decoratePaneCodeRows(doc *fileDoc, rows []codeRow, group int) {
	if group < 2 {
		a.decorateCodeRows(doc, rows, group)
		return
	}
	if doc == nil || len(rows) == 0 {
		return
	}

	changes := a.changedLinesFor(doc.Path)
	if len(changes) == 0 {
		return
	}

	marks := gutterMarks(changes)
	lines := inlineChangeLines(changes)
	current := a.groupScrollY(group) / a.zx(rowH)
	selected := lines[0]
	for i, line := range lines {
		if i > 0 && line == lines[i-1]+1 {
			continue
		}
		visual := a.rowOfLine(doc, group, line-1)
		if visual > current {
			break
		}
		selected = line
	}
	selectedEnd := selected
	for _, line := range lines {
		if line > selectedEnd+1 {
			break
		}
		if line == selectedEnd+1 {
			selectedEnd = line
		}
	}

	for i := range rows {
		row := &rows[i]
		line := row.Line + 1
		change, ok := inlineChangeAt(changes, line)
		if !ok {
			continue
		}
		row.ChangeLine = line
		row.ChangeClass = inlineRowClass(change.Kind)
		row.ChangeCurrent = line >= selected && line <= selectedEnd
		if row.No == 0 {
			continue
		}
		if mark, markOK := marks[line]; markOK {
			row.Mark = mark.Glyph
			row.MarkClass = mark.Class
			row.Hint = mark.Hint
		}
	}
}

// editorScrollForGroup computes the vertical scrollbar thumb for any group
// 0..N-1 using the pane's actual body height and scroll offset.
func (a *App) editorScrollForGroup(group int) editorScrollView {
	if group < 2 && (!a.split || (a.splitAxis == splitAxisHorizontal && a.groupCount() == 2)) {
		return a.editorScroll(group)
	}

	track := a.groupBodyHeight(group)
	limit, offset := a.maxGroupScroll(group), a.groupScrollY(group)
	if limit <= 0 || track <= 0 {
		return editorScrollView{}
	}
	height := max(a.zx(editorScrollMinThumb), track*track/(track+limit))
	height = min(height, track)
	top := (track - height) * min(max(offset, 0), limit) / limit

	return editorScrollView{Show: true, Top: top, Height: height}
}

// minimapForGroup returns the minimap view for any group 0..N-1, suppressing
// it when a split pane is shorter than the minimum minimap height.
func (a *App) minimapForGroup(group int) minimapView {
	if a.groupBodyHeight(group) < a.zx(minimapRowPx)*8 {
		return minimapView{}
	}
	mm := a.minimapFor(group)
	if mm.Show {
		if h := a.groupBodyHeight(group); h > 0 && mm.Height > h {
			mm.Height = h
		}
	}
	return mm
}

// cloneCodeRows copies a visible slice so gutter marks never leak back into a
// cached wrap plan.
func cloneCodeRows(rows []codeRow) []codeRow {
	if len(rows) == 0 {
		return nil
	}

	out := make([]codeRow, len(rows))
	copy(out, rows)

	return out
}

// paneRowCount is the visual row count for one document in one pane.
func (a *App) paneRowCount(group int, doc *fileDoc) int {
	if doc == nil || doc.Err != "" || doc.Binary || doc.Image != nil {
		return 0
	}

	cols := a.codeColsForGroup(group)

	if a.activeGroup() == group && a.preview && doc.Lang == langMarkdown {
		doc.ensurePreview(cols)
		n := len(doc.Preview)
		if n == 0 {
			return 0
		}

		return n + a.editorTailRows()
	}

	n := len(doc.Lines)
	if plan := a.rowPlan(doc, group); plan != nil {
		n = len(plan.Rows)
	}

	if n == 0 {
		return 0
	}

	// Blank rows under the file let the last real row scroll above the
	// status bar and the file navigator. The slice never draws them.
	return n + a.editorTailRows()
}

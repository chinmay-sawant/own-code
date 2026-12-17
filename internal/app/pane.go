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

// activeGroup returns the group that receives file opens and shortcuts.
func (a *App) activeGroup() int {
	if !a.split || a.focusGroup != 1 {
		return 0
	}

	return 1
}

// groupTabs returns one group's tab paths.
func (a *App) groupTabs(group int) []string {
	if group == 1 {
		return a.tabs2
	}

	return a.tabs
}

// groupActive returns one group's active tab index.
func (a *App) groupActive(group int) int {
	if group == 1 {
		return a.active2
	}

	return a.active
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

// groupPaths returns every path open in either group.
func (a *App) groupPaths() []string {
	out := make([]string, 0, len(a.tabs)+len(a.tabs2))
	out = append(out, a.tabs...)
	out = append(out, a.tabs2...)

	return out
}

// paneGeometry returns the left edge and width of the first pane.
func (a *App) paneGeometry() (int, int) {
	total := a.editorWidth()
	if !a.split || a.mode != "explorer" {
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
	left, width := a.paneGeometry()
	total := a.editorWidth()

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

// secondView builds the right-hand editor pane.
func (a *App) secondView() secondaryView {
	s := secondaryView{Open: true, ActiveTab: a.active2, Focused: a.focusGroup == 1}
	s.Left, s.Width = a.secondGeometry()
	s.Tabs, s.TabsPrev, s.TabsNext = a.windowTabRows(1)
	s.TabsDropAppend = a.tabDropAppend(1)
	doc := a.groupDoc(1)
	if doc == nil {
		s.Welcome = true

		return s
	}

	s.Active = doc.Path
	s.Crumbs = a.crumbsWithSymbols(doc, 1)
	s.ActiveDir = dirName(doc.Path)
	s.ActiveName = baseName(doc.Path)
	winW, _ := a.page.Size()
	s.ActiveNameShort, s.ActiveDirShort = clipSecondCrumbPath(s.Width, winW, s.ActiveName, s.ActiveDir)
	fitCrumbNames(s.Crumbs, len([]rune(s.ActiveNameShort))+len([]rune(s.ActiveDirShort))+symbolCrumbRunes(s.Crumbs), s.ActiveNameShort)
	s.BlameNote, s.BlameShow = a.blameStatus(doc)
	s.Wrap = a.wrapForGroup(1)
	s.Lang = doc.Lang
	s.LangLabel = languageInfo(doc.Lang).Label
	s.Badge = languageInfo(doc.Lang).Badge
	s.LineCount = len(doc.Lines)
	s.ByteSize = humanSize(doc.ByteSize)
	s.Status = a.statuses[doc.Path]
	s.StatusClass = "st-" + strings.ToLower(s.Status)
	s.Truncated = doc.Truncated
	s.CanEdit = doc.Err == "" && !doc.Binary && doc.Image == nil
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
		s.Image = a.imageViewFor(doc, 1)

		return s
	}

	s.Previewable = doc.Lang == langMarkdown
	s.Preview = a.preview && s.Previewable && a.activeGroup() == 1

	cols := a.codeColsForGroup(1)

	if s.Preview {
		s.BlameNote, s.BlameShow = "", false
		doc.ensurePreview(cols)
		// Pinned headings take headroom above the rows, as in the source view.
		sticky := a.stickyForGroup(1)
		s.Sticky = sticky
		start, end, _ := a.windowSliceReserve(1, len(doc.Preview), len(sticky))
		s.TrackTop = len(sticky) * a.zx(rowH)

		if len(doc.Preview) > 0 {
			s.PreviewRows = doc.Preview[start:end]
		}

		return s
	}

	// Like the first pane, the sticky block takes headroom above the
	// windowed rows so the pane stays exactly full.
	sticky := a.stickyForGroup(1)
	s.Sticky = sticky
	reserve := len(sticky)
	s.TrackTop = reserve * a.zx(rowH)

	if plan := a.rowPlan(doc, 1); plan != nil {
		start, end, _ := a.windowSliceReserve(1, len(plan.Rows), reserve)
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
		a.decorateCodeRows(doc, s.Rows, 1)
		a.decorateDiagnostics(doc, s.Rows)
		a.decorateGuides(doc, s.Rows, 1)
		a.decorateBlame(doc, s.Rows, 1)
		a.decorateFolds(doc, s.Rows)
		a.decorateWhitespace(doc, s.Rows)
		a.sliceUnwrappedCodeRowsFor(s.Rows, cols, 1)
		s.BlameInlineRows = a.inlineBlameRows(s.Rows, s.TrackTop, doc)

		return s
	}

	start, end, _ := a.windowSliceReserve(1, len(doc.Lines), reserve)
	if !a.wrapForGroup(1) {
		s.ScrollX = a.scrollXFor(1)
	}

	for i := start; i < end; i++ {
		row := codeRow{No: i + 1, Line: i, Segments: doc.Tokens[i]}
		if !a.wrapForGroup(1) {
			row.ScrollX = a.scrollXFor(1)
		}
		s.Rows = append(s.Rows, row)
	}

	a.decorateCodeRows(doc, s.Rows, 1)
	a.decorateDiagnostics(doc, s.Rows)
	a.decorateGuides(doc, s.Rows, 1)
	a.decorateBlame(doc, s.Rows, 1)
	a.decorateFolds(doc, s.Rows)
	a.decorateWhitespace(doc, s.Rows)
	a.sliceUnwrappedCodeRowsFor(s.Rows, cols, 1)
	s.BlameInlineRows = a.inlineBlameRows(s.Rows, s.TrackTop, doc)

	return s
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

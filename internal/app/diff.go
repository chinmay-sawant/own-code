package app

import (
	"strconv"

	"github.com/chinmay-sawant/own-code/internal/scm"
)

// changeSet is the pending diff the Source Control view shows. Files is the
// combined HEAD diff plus untracked files. Staged holds `git diff --cached`
// rows and Unstaged holds `git diff` rows plus untracked files, so the panel
// can show the two VS Code sections. A file with both staged and unstaged
// edits appears in both lists with different hunks and once in Files merged.
type changeSet struct {
	Files    []changedFile
	Staged   []changedFile
	Unstaged []changedFile
	// Conflicts holds the unmerged paths git reports. They are removed from
	// Files, Staged, and Unstaged so the Source Control panel shows them in
	// their own section and never pretends they are ordinary edits.
	Conflicts  []changedFile
	Branch     string
	Sample     bool
	Note       string
	EmptyTitle string
}

// changedFile is one file in a diff, with its hunks already parsed.
type changedFile struct {
	Path       string
	OldPath    string
	Status     string
	Add        int
	Del        int
	Hunks      []hunk
	Binary     bool
	TotalLines int
	// Unmerged marks a path git reports in an unmerged state. ConflictCode is
	// the two-letter porcelain code (UU, AA, DD, AU, UA, DU, UD) and
	// Conflicts counts the merge marker blocks found in the working file.
	Unmerged     bool
	ConflictCode string
	Conflicts    int
	// DiffBytes and DiffLines measure the text the diff pane would render.
	// Oversized marks a file over the same budget the editor admits, so a
	// deleted or rewritten bundle cannot turn into thousands of wrapped rows.
	// DiffTruncated marks a commit patch that git stopped at the read cap.
	DiffBytes     int
	DiffLines     int
	DiffMaxLine   int
	Oversized     bool
	DiffTruncated bool
}

// hunk is one `@@` block from a unified diff.
type hunk struct {
	OldStart int
	OldCount int
	NewStart int
	NewCount int
	Header   string
	Lines    []diffLine
	oldNext  int
	newNext  int
}

// diffLine is one context, added, or deleted line.
type diffLine = scm.DiffLine

func toSCMHunk(h hunk) scm.Hunk {
	return scm.Hunk{
		OldStart: h.OldStart,
		OldCount: h.OldCount,
		NewStart: h.NewStart,
		NewCount: h.NewCount,
		Header:   h.Header,
		Lines:    h.Lines,
		OldNext:  h.oldNext,
		NewNext:  h.newNext,
	}
}

func fromSCMHunk(h scm.Hunk) hunk {
	return hunk{
		OldStart: h.OldStart,
		OldCount: h.OldCount,
		NewStart: h.NewStart,
		NewCount: h.NewCount,
		Header:   h.Header,
		Lines:    h.Lines,
		oldNext:  h.OldNext,
		newNext:  h.NewNext,
	}
}

func toSCMFile(f changedFile) scm.ChangedFile {
	hunks := make([]scm.Hunk, len(f.Hunks))
	for i, h := range f.Hunks {
		hunks[i] = toSCMHunk(h)
	}

	return scm.ChangedFile{
		Path:          f.Path,
		OldPath:       f.OldPath,
		Status:        f.Status,
		Add:           f.Add,
		Del:           f.Del,
		Hunks:         hunks,
		Binary:        f.Binary,
		TotalLines:    f.TotalLines,
		Unmerged:      f.Unmerged,
		ConflictCode:  f.ConflictCode,
		Conflicts:     f.Conflicts,
		DiffBytes:     f.DiffBytes,
		DiffLines:     f.DiffLines,
		DiffMaxLine:   f.DiffMaxLine,
		Oversized:     f.Oversized,
		DiffTruncated: f.DiffTruncated,
	}
}

func fromSCMFile(f scm.ChangedFile) changedFile {
	hunks := make([]hunk, len(f.Hunks))
	for i, h := range f.Hunks {
		hunks[i] = fromSCMHunk(h)
	}

	return changedFile{
		Path:          f.Path,
		OldPath:       f.OldPath,
		Status:        f.Status,
		Add:           f.Add,
		Del:           f.Del,
		Hunks:         hunks,
		Binary:        f.Binary,
		TotalLines:    f.TotalLines,
		Unmerged:      f.Unmerged,
		ConflictCode:  f.ConflictCode,
		Conflicts:     f.Conflicts,
		DiffBytes:     f.DiffBytes,
		DiffLines:     f.DiffLines,
		DiffMaxLine:   f.DiffMaxLine,
		Oversized:     f.Oversized,
		DiffTruncated: f.DiffTruncated,
	}
}

// diffRow is one rendered row of the diff, either unified or split.
type diffRow struct {
	Kind      string
	Current   bool
	Hunk      string
	OldNo     string
	NewNo     string
	LeftNo    string
	RightNo   string
	Left      []segment
	Right     []segment
	LeftKind  string
	RightKind string
	LeftPad   bool
	RightPad  bool
	// LeftNone and RightNone mean the change has no line on that side at all.
	// Unlike the Pad flags they stay false on a side that merely wrapped to
	// fewer visual rows, which keeps its red or green fill.
	LeftNone  bool
	RightNone bool
	Cont      bool
	LeftCont  bool
	RightCont bool
	// HasRevert marks changed rows that offer the VS Code-style discard
	// arrow on the row itself: changed unified rows (add/del) and changed
	// split rows. Hunk headers carry none; the button identifies a block by
	// its source line numbers. RevertHunk indexes the file's Hunks slice.
	// Wrapped continuations clear it so button ids stay unique.
	HasRevert  bool
	RevertHunk int
	// EditLine is the 1-based new-file line a click redirects to. Deleted
	// rows carry the nearest new line so red rows stay clickable; zero
	// means the row has no edit target (hunks, meta, expanders).
	EditLine int
	// EditID is the unique button id for the row. Deleted rows use a
	// del- prefix with their old number, and wrapped continuation chunks
	// append a chunk suffix, so ids never collide.
	EditID string
	// EditStart is the display-column offset where this visual chunk's
	// new-side text begins. Wrapped tails record their start so a click
	// lands on the right glyph instead of the line start.
	EditStart int
	// EditStartL is the same offset for the left cell of a split row.
	EditStartL int
	Expand     *diffExpandRow
	ScrollX    int
	// Agent* mark a hunk header of an agent proposal in the "agent" diff
	// source. AgentHunk is the hunk ID; the booleans gate the controls.
	AgentHunk   string
	AgentFile   string
	AgentState  string
	AgentNote   string
	AgentAccept bool
	AgentReject bool
	AgentRevert bool
}

// clipDiffRows trims long diff text so a cell cannot paint into its neighbour.
func clipDiffRows(rows []diffRow, unified, split int) {
	for i := range rows {
		row := &rows[i]
		if row.Kind == rowExpand {
			continue
		}

		cols := unified

		if row.Kind == "split" {
			cols = split
			row.Left = clipSegments(row.Left, cols)
			row.Right = clipSegments(row.Right, cols)

			continue
		}

		row.Left = clipSegments(row.Left, cols)
		row.Right = clipSegments(row.Right, cols)

		if row.Hunk != "" {
			runes := []rune(row.Hunk)
			if len(runes) > cols {
				row.Hunk = string(runes[:cols]) + "…"
			}
		}
	}
}

const (
	crumbsPadPx         = 23
	crumbsRightWidePx   = 360
	crumbsRightNarrowPx = 310
	crumbsNarrowPx      = 1120
	crumbsMonoPx        = 6.0
	crumbSepAndEllipsis = 2
)

// clipDiffPath keeps the diff header on one line within paneWidth. It returns
// the display name and directory; the directory is empty when it is hidden
// or does not fit.
func clipDiffPath(paneWidth, windowWidth int, name, dir string) (string, string) {
	return clipCrumbPath(paneWidth, windowWidth, name, dir, crumbsRightWidePx, crumbsRightNarrowPx, true)
}

// crumbBudget is how many characters fit left of the header's buttons.
func crumbBudget(paneWidth, windowWidth, rightWide, rightNarrow int) int {
	right := rightWide
	if windowWidth <= crumbsNarrowPx {
		right = rightNarrow
	}

	return int(float64(paneWidth-crumbsPadPx-right) / crumbsMonoPx)
}

// clipCrumbPath keeps a directory/name pair on one line within paneWidth and
// marks the cut with an ellipsis.
func clipCrumbPath(paneWidth, windowWidth int, name, dir string, rightWide, rightNarrow int, hideNarrowDir bool) (string, string) {
	if hideNarrowDir && windowWidth <= crumbsNarrowPx {
		dir = ""
	}

	budget := crumbBudget(paneWidth, windowWidth, rightWide, rightNarrow)

	nr := []rune(name)
	dr := []rune(dir)

	if len(nr)+1+len(dr) <= budget {
		return name, dir
	}

	if len(nr) == 0 {
		return "", ""
	}

	if len(nr)+1 < budget {
		take := budget - len(nr) - crumbSepAndEllipsis
		if take < 1 {
			take = 1
		}

		return name, string(dr[:take]) + "…"
	}

	take := budget - 1
	if take < 1 {
		take = 1
	}

	if take > len(nr) {
		take = len(nr)
	}

	return string(nr[:take]) + "…", ""
}

const (
	cmdbarWidePx       = 430
	cmdbarNarrowPx     = 300
	cmdbarNarrowWindow = 1300
	cmdbarOverheadPx   = 92
	cmdbarCellW        = 6.0
)

// clipCmdbarText keeps the titlebar quick-open label inside the cmdbar.
func clipCmdbarText(windowWidth int, text string) string {
	width := cmdbarWidePx
	if windowWidth <= cmdbarNarrowWindow {
		width = cmdbarNarrowPx
	}

	budget := int(float64(width-cmdbarOverheadPx) / cmdbarCellW)
	if budget < 1 {
		budget = 1
	}

	runes := []rune(text)
	if len(runes) <= budget {
		return text
	}

	if budget == 1 {
		return "…"
	}

	return string(runes[:budget-1]) + "…"
}

const (
	treeRowPadRight = 10
	treeRowBorder   = 2
	treeRowIconW    = 18
	treeRowGap      = 7
	treeRowStatusW  = 16
	treeNoteW       = 44
	treeCellW       = 6.0
)

// clipTreeName keeps one sidebar row on a single line within the drawer width.
func clipTreeName(width, indent int, isDir, hasNote bool, name string) string {
	overhead := treeRowPadRight + treeRowBorder + treeRowIconW + treeRowGap
	if !isDir {
		overhead += treeRowGap + treeRowStatusW
	}

	if hasNote {
		overhead += treeRowGap + treeNoteW
	}

	budget := int(float64(width-indent-overhead) / treeCellW)
	if budget < 1 {
		budget = 1
	}

	runes := []rune(name)
	if len(runes) <= budget {
		return name
	}

	if budget == 1 {
		return "…"
	}

	return string(runes[:budget-1]) + "…"
}

func clipSegments(segs []segment, max int) []segment {
	return scm.ClipSegments(segs, max)
}

const (
	diffRowsPerHunkEstimate = 8

	rowHunk   = scm.RowHunk
	rowCtx    = scm.RowCtx
	rowAdd    = scm.RowAdd
	rowDel    = scm.RowDel
	rowMeta   = scm.RowMeta
	rowExpand = scm.RowExpand
)

// parseDiff turns unified diff text into files and hunks. It accepts the
// output of `git diff`, including new, deleted, renamed, and binary files.
func parseDiff(text string) []changedFile {
	parsed := scm.ParseDiffWithBudget(text, scm.DiffBudget{
		MaxBytes: maxPatchDiffBytes,
		MaxLines: maxPatchDiffLines,
		MaxLine:  maxLineBytes,
	})
	files := make([]changedFile, len(parsed))
	for i, f := range parsed {
		files[i] = fromSCMFile(f)
	}

	return files
}

func parseHunkHeader(line string) *hunk {
	sh := scm.ParseHunkHeader(line)
	if sh == nil {
		return nil
	}

	h := fromSCMHunk(*sh)
	return &h
}

func countHunkLines(file *changedFile) {
	sf := toSCMFile(*file)
	scm.CountHunkLines(&sf)
	file.Add = sf.Add
	file.Del = sf.Del
}

func applyEmphasis(file *changedFile) {
	sf := toSCMFile(*file)
	scm.ApplyEmphasis(&sf)
}

func emphasizePair(del, add *diffLine) {
	scm.EmphasizePair(del, add)
}

func expandTabs(text string) string {
	return scm.ExpandTabs(text)
}

// diffRowsUnified builds the one-column row list.
func diffRowsUnified(file changedFile, lang string) []diffRow {
	rows := make([]diffRow, 0, len(file.Hunks)*diffRowsPerHunkEstimate)

	if file.Binary {
		return []diffRow{{Kind: rowMeta, Hunk: "Binary file. The viewer shows two lines of metadata instead of a diff."}}
	}

	if file.Oversized {
		return []diffRow{{Kind: rowMeta, Hunk: diffLimitNote(file)}}
	}

	if len(file.Hunks) == 0 {
		return []diffRow{{Kind: rowMeta, Hunk: "No textual changes in this file."}}
	}

	reduced := reducedDiff(file)
	if reduced {
		rows = append(rows, diffRow{Kind: rowMeta, Hunk: reducedDiffNote(file)})
	}
	segmentsOf := diffRowSegments(lang, reduced)

	gaps := identifyGaps(file)
	var gapBefore *diffGap
	var gapAfter *diffGap
	gapBetween := make(map[int]diffGap)

	for _, g := range gaps {
		switch {
		case g.Before:
			copy := g
			gapBefore = &copy
		case g.After:
			copy := g
			gapAfter = &copy
		default:
			gapBetween[g.HunkIdx] = g
		}
	}

	if gapBefore != nil {
		rows = append(rows, newDiffExpandRow(*gapBefore))
	}

	for i, h := range file.Hunks {
		rows = append(rows, diffRow{Kind: rowHunk, Hunk: hunkLabel(h)})

		for _, line := range h.Lines {
			row := diffRow{Kind: rowCtx, OldNo: lineNo(line.OldNo), NewNo: lineNo(line.NewNo)}
			row.Left = segmentsOf(line)

			switch line.Kind {
			case '+':
				row.Kind = rowAdd
				row.OldNo = ""
				row.EditLine = line.NewNo
				row.HasRevert = true
				row.RevertHunk = i
			case '-':
				row.Kind = rowDel
				row.NewNo = ""
				row.HasRevert = true
				row.RevertHunk = i
			default:
				row.EditLine = line.NewNo
			}

			rows = append(rows, row)
		}

		if g, ok := gapBetween[i]; ok {
			rows = append(rows, newDiffExpandRow(g))
		}
	}

	if gapAfter != nil {
		rows = append(rows, newDiffExpandRow(*gapAfter))
	}

	fillDelEditLines(rows)
	assignDiffEditIDs(rows)
	markFirstBlockReverts(rows)

	return rows
}

// diffRowsSplit builds the two-column row list.
func diffRowsSplit(file changedFile, lang string) []diffRow {
	rows := make([]diffRow, 0, len(file.Hunks)*diffRowsPerHunkEstimate)

	if file.Binary {
		return []diffRow{{Kind: rowMeta, Hunk: "Binary file. The viewer shows two lines of metadata instead of a diff."}}
	}

	if file.Oversized {
		return []diffRow{{Kind: rowMeta, Hunk: diffLimitNote(file)}}
	}

	if len(file.Hunks) == 0 {
		return []diffRow{{Kind: rowMeta, Hunk: "No textual changes in this file."}}
	}

	reduced := reducedDiff(file)
	if reduced {
		rows = append(rows, diffRow{Kind: rowMeta, Hunk: reducedDiffNote(file)})
	}
	segmentsOf := diffRowSegments(lang, reduced)

	gaps := identifyGaps(file)
	var gapBefore *diffGap
	var gapAfter *diffGap
	gapBetween := make(map[int]diffGap)

	for _, g := range gaps {
		switch {
		case g.Before:
			copy := g
			gapBefore = &copy
		case g.After:
			copy := g
			gapAfter = &copy
		default:
			gapBetween[g.HunkIdx] = g
		}
	}

	if gapBefore != nil {
		rows = append(rows, newDiffExpandRow(*gapBefore))
	}

	for hunkIdx, h := range file.Hunks {
		rows = append(rows, diffRow{Kind: rowHunk, Hunk: hunkLabel(h)})

		i := 0
		for i < len(h.Lines) {
			if h.Lines[i].Kind == ' ' {
				line := h.Lines[i]
				rows = append(rows, diffRow{
					Kind: "split", LeftNo: lineNo(line.OldNo), RightNo: lineNo(line.NewNo),
					Left: segmentsOf(line), Right: segmentsOf(line),
					LeftKind: rowCtx, RightKind: rowCtx,
					EditLine: line.NewNo,
				})
				i++

				continue
			}

			delStart := i
			for i < len(h.Lines) && h.Lines[i].Kind == '-' {
				i++
			}

			addStart := i
			for i < len(h.Lines) && h.Lines[i].Kind == '+' {
				i++
			}

			dels, adds := delStart, addStart
			pairs := max(i-addStart, addStart-delStart)

			for k := range pairs {
				row := diffRow{Kind: "split", LeftKind: rowDel, RightKind: rowAdd, HasRevert: true, RevertHunk: hunkIdx}

				if dels+k < addStart {
					line := h.Lines[dels+k]
					row.LeftNo = lineNo(line.OldNo)
					row.Left = segmentsOf(line)
				} else {
					row.LeftPad, row.LeftNone = true, true
				}

				if adds+k < i {
					line := h.Lines[adds+k]
					row.RightNo = lineNo(line.NewNo)
					row.Right = segmentsOf(line)
					row.EditLine = line.NewNo
				} else {
					row.RightPad, row.RightNone = true, true
				}

				rows = append(rows, row)
			}
		}

		if g, ok := gapBetween[hunkIdx]; ok {
			rows = append(rows, newDiffExpandRow(g))
		}
	}

	if gapAfter != nil {
		rows = append(rows, newDiffExpandRow(*gapAfter))
	}

	fillDelEditLines(rows)
	assignDiffEditIDs(rows)
	markFirstBlockReverts(rows)

	return rows
}

// markFirstBlockReverts keeps HasRevert on exactly one row per contiguous
// changed block.
func markFirstBlockReverts(rows []diffRow) {
	for i := 0; i < len(rows); {
		if !diffChangedRow(rows[i]) {
			rows[i].HasRevert = false
			i++

			continue
		}
		j := i
		for j < len(rows) && diffChangedRow(rows[j]) {
			j++
		}
		chosen := -1
		for k := i; k < j; k++ {
			if isRevertGreen(rows[k]) {
				chosen = k

				break
			}
		}
		if chosen < 0 {
			chosen = i
		}
		for k := i; k < j; k++ {
			rows[k].HasRevert = k == chosen
		}
		i = j
	}
}

func isRevertGreen(row diffRow) bool {
	if row.Kind == rowAdd {
		return true
	}

	return row.Kind == "split" && row.RightKind == rowAdd && !row.RightPad
}

// fillDelEditLines gives deleted rows the nearest new line: the next one, or
// the previous one at the end of the file. Both passes are linear, so a rewrite
// of 100,000 lines does not scan the file once per deleted row.
func fillDelEditLines(rows []diffRow) {
	target := func(row diffRow) bool {
		return row.Kind == rowDel || row.Kind == "split" && row.EditLine == 0
	}

	next := 0
	for i := len(rows) - 1; i >= 0; i-- {
		own := rows[i].EditLine
		if target(rows[i]) && next > 0 {
			rows[i].EditLine = next
		}
		if own > 0 {
			next = own
		}
	}

	previous := 0
	for i := range rows {
		if target(rows[i]) && rows[i].EditLine == 0 {
			rows[i].EditLine = previous
		}
		if rows[i].EditLine > 0 {
			previous = rows[i].EditLine
		}
	}
}

func assignDiffEditIDs(rows []diffRow) {
	for i := range rows {
		if rows[i].EditLine <= 0 {
			continue
		}

		switch {
		case rows[i].Kind == rowDel && rows[i].OldNo != "":
			rows[i].EditID = "diff-edit-line-del-" + rows[i].OldNo
		case rows[i].Kind == "split" && rows[i].RightNo == "" && rows[i].LeftNo != "":
			rows[i].EditID = "diff-edit-line-del-" + rows[i].LeftNo
		default:
			rows[i].EditID = "diff-edit-line-" + strconv.Itoa(rows[i].EditLine)
		}
	}
}

func diffSegments(line diffLine, lang string) []segment {
	return scm.DiffSegments(line, lang)
}

// diffRowSegments styles one line while rows are built. A reduced diff keeps
// plain text here and highlightVisibleDiffRows colors what is on screen.
func diffRowSegments(lang string, reduced bool) func(diffLine) []segment {
	if reduced {
		return func(line diffLine) []segment { return []segment{{Text: line.Text}} }
	}

	return func(line diffLine) []segment { return diffSegments(line, lang) }
}

// highlightVisibleDiffRows applies syntax colors to the windowed copy of a
// reduced diff. Cached rows keep their plain segments.
func highlightVisibleDiffRows(visible []diffRow, lang string) {
	color := func(segs []segment) []segment {
		if len(segs) != 1 || segs[0].Class != "" {
			return segs
		}

		return diffSegments(diffLine{Text: segs[0].Text}, lang)
	}

	for i := range visible {
		visible[i].Left = color(visible[i].Left)
		visible[i].Right = color(visible[i].Right)
	}
}

func markRange(segs []segment, start, end int, extra string) []segment {
	return scm.MarkRange(segs, start, end, extra)
}

func hunkLabel(h hunk) string {
	return scm.HunkLabel(toSCMHunk(h))
}

func lineNo(n int) string {
	return scm.LineNo(n)
}

func (c changeSet) totals() (int, int) {
	add, del := 0, 0

	for _, file := range c.Files {
		add += file.Add
		del += file.Del
	}

	return add, del
}

func findFile(files []changedFile, path string) *changedFile {
	for i := range files {
		if files[i].Path == path {
			return &files[i]
		}
	}

	return nil
}

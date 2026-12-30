package app

import (
	"context"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

type findSelectionRange struct {
	StartLine int
	StartCol  int
	EndLine   int
	EndCol    int
}

type findSelectionState struct {
	active       bool
	capturedPath string
	captured     []findSelectionRange
}

var (
	findSelMu    sync.Mutex
	findSelByApp = map[*App]*findSelectionState{}
)

func (a *App) findInSelection() bool {
	findSelMu.Lock()
	defer findSelMu.Unlock()

	st := findSelByApp[a]
	return st != nil && st.active
}

func (a *App) setFindInSelection(on bool) {
	findSelMu.Lock()
	defer findSelMu.Unlock()

	st := findSelByApp[a]
	if st == nil {
		if !on {
			return
		}
		st = &findSelectionState{}
		findSelByApp[a] = st
	}
	st.active = on
	if !st.active && len(st.captured) == 0 {
		delete(findSelByApp, a)
	}
}

func (a *App) toggleFindInSelection() {
	a.setFindInSelection(!a.findInSelection())
	a.research()
	a.refresh()
}

func (a *App) captureFindSelection() {
	if !a.editing || a.edit == nil {
		return
	}

	ranges := a.editFindSelectionRanges()
	findSelMu.Lock()
	defer findSelMu.Unlock()

	st := findSelByApp[a]
	if len(ranges) == 0 {
		if st != nil {
			st.capturedPath = ""
			st.captured = nil
			if !st.active {
				delete(findSelByApp, a)
			}
		}
		return
	}

	if st == nil {
		st = &findSelectionState{}
		findSelByApp[a] = st
	}
	st.capturedPath = a.edit.Path
	st.captured = ranges
}

func (a *App) clearFindSelection() {
	findSelMu.Lock()
	defer findSelMu.Unlock()

	delete(findSelByApp, a)
}

func (a *App) hasFindSelectionState() bool {
	findSelMu.Lock()
	defer findSelMu.Unlock()

	st := findSelByApp[a]
	return st != nil && (st.active || len(st.captured) > 0)
}

func (a *App) editFindSelectionRanges() []findSelectionRange {
	if a.edit == nil {
		return nil
	}

	text := a.edit.Text()
	n := utf8.RuneCountInString(text)
	cs := a.cursorSet()
	var ranges []findSelectionRange

	for _, sel := range cs.Selections {
		start, end := sel.Range(n)
		if start >= end {
			continue
		}

		sLine, sRawCol := offsetLineCol(text, start)
		eLine, eRawCol := offsetLineCol(text, end)
		ranges = append(ranges, findSelectionRange{
			StartLine: sLine,
			StartCol:  displayColumn(text, sLine, sRawCol),
			EndLine:   eLine,
			EndCol:    displayColumn(text, eLine, eRawCol),
		})
	}

	return ranges
}

func (a *App) activeFindSelectionRanges() []findSelectionRange {
	if a.editing && a.edit != nil {
		return a.editFindSelectionRanges()
	}

	doc := a.activeDoc()
	if doc == nil {
		return nil
	}

	findSelMu.Lock()
	defer findSelMu.Unlock()

	st := findSelByApp[a]
	if st == nil || st.capturedPath != doc.Path || len(st.captured) == 0 {
		return nil
	}

	return slices.Clone(st.captured)
}

func (a *App) adjustCapturedFindRanges(docPath string, lineDeltas map[int]int) {
	if len(lineDeltas) == 0 {
		return
	}

	findSelMu.Lock()
	defer findSelMu.Unlock()

	st := findSelByApp[a]
	if st == nil || st.capturedPath != docPath {
		return
	}

	for i := range st.captured {
		r := &st.captured[i]
		if delta := lineDeltas[r.EndLine]; delta != 0 {
			r.EndCol = max(0, r.EndCol+delta)
		}
	}
}

func hitInSelectionRanges(hit findHit, ranges []findSelectionRange) bool {
	for _, r := range ranges {
		if hit.Line < r.StartLine || hit.Line > r.EndLine {
			continue
		}

		selFrom := 0
		if hit.Line == r.StartLine {
			selFrom = r.StartCol
		}

		if hit.Line == r.EndLine {
			if hit.Start >= selFrom && hit.End <= r.EndCol {
				return true
			}
		} else if hit.Start >= selFrom {
			return true
		}
	}

	return false
}

// findHit is one match in source-line rune coordinates. In a diff Line and
// Side are read as find_diff.go describes.
type findHit struct {
	Line  int
	Side  int
	Start int
	End   int
}

// findCurrent is the 1-based visible match number.
func (a *App) findCurrent() int {
	if !a.findOpen || len(a.findHits) == 0 {
		return 0
	}

	return a.findIndex + 1
}

// findGroup is the editor pane the bar belongs to and searches. Unlike
// activeGroup it also names the third and fourth grid panes.
func (a *App) findGroup() int {
	if a.mode != "explorer" {
		return 0
	}

	return a.activeGroupIndex()
}

// findDoc is the document the bar searches.
func (a *App) findDoc() *fileDoc { return a.groupDoc(a.findGroup()) }

// reindexFind rebuilds the match list for the active document with the shared
// matcher, so the find bar honors the case, regex, and whole-word toggles.
// An invalid regex leaves no hits and records the inline error; the caller
// surfaces a.findError and disables Replace until the pattern compiles.
func (a *App) reindexFind() {
	a.findHits = nil
	a.findIndex = 0
	a.findError = ""
	a.findPane = a.findGroup()

	doc := a.findDoc()
	if a.findDiff {
		a.findKey = a.diffFindKeyNow()
	} else if doc == nil || doc.Err != "" || doc.Binary {
		return
	}

	m := compileMatcher(a.findQuery, a.fileSearchOpts())
	if !m.valid || m.Err != "" {
		a.findError = m.Err
		return
	}

	if m.empty {
		return
	}

	if a.findDiff {
		a.indexDiffHits(m)

		return
	}

	a.findPath = doc.Path

	var selRanges []findSelectionRange
	if a.findInSelection() {
		selRanges = a.activeFindSelectionRanges()
	}

	for lineNo, line := range doc.Lines {
		for _, span := range m.spansInLine([]rune(line)) {
			hit := findHit{Line: lineNo, Start: span.Start, End: span.End}
			if len(selRanges) > 0 && !hitInSelectionRanges(hit, selRanges) {
				continue
			}

			a.findHits = append(a.findHits, hit)
		}
	}
}

// research reindexes after the query or a toggle changed and shows a match.
func (a *App) research() {
	a.reindexFind()
	a.seekFind()
}

// openFind shows the find bar and focuses its field. The replace state is
// left alone, so Ctrl+F never collapses an open replace bar.
func (a *App) openFind(ctx context.Context) error {
	diff := a.mode == "changes"
	switch {
	case diff:
		if !a.view.Diff.HasFiles {
			a.showToast("info", "Find", "There is no diff to search. Select a changed file first.")
			a.refresh()

			return nil
		}
	case a.mode != "explorer":
		a.showToast("info", "Find", "Find does not search the merge editor.")
		a.refresh()

		return nil
	default:
		if doc := a.findDoc(); doc == nil || doc.Image != nil {
			if doc != nil {
				a.showToast("info", "Find", "Find searches text files. Open a source file first.")
				a.refresh()
			}

			return nil
		}
	}

	// A bar left over from the other surface starts again on this one.
	if a.findOpen && a.findDiff != diff {
		a.resetFind()
	}
	a.findDiff = diff

	wasOpen := a.findOpen
	if !wasOpen {
		a.findReturn = a.page.Form().FocusID()
		a.findOpen = true
		a.findSeenY = -1
	}

	if wasOpen {
		if !a.applyFindBarUpdate(ctx, func() { a.research() }) {
			if err := a.page.Redraw(ctx); err != nil {
				return err
			}
		}
	} else {
		a.research()
		a.refresh()

		if err := a.page.Redraw(ctx); err != nil {
			return err
		}
	}

	if a.page.Form().FocusID() != "find" {
		if err := a.page.Form().Focus(ctx, "find"); err != nil {
			return err
		}
	}

	if a.page.Form().FocusID() == "find" && (a.findQuery != "" || a.page.Form().FormValue("find") != "") {
		return a.page.Edit().SelectAll(ctx)
	}

	return nil
}

// openReplace shows the find bar with the replace row and focuses the find
// field. A single-line edit selection seeds the query when the bar opens
// with an empty query.
func (a *App) openReplace(ctx context.Context) error {
	if a.mode != "explorer" {
		a.showToast("info", "Replace", "Replace does not apply to a diff. Open the file in Explorer.")
		a.refresh()

		return nil
	}

	if doc := a.findDoc(); doc == nil || doc.Image != nil {
		if doc != nil {
			a.showToast("info", "Replace", "Replace edits text files. Open a source file first.")
			a.refresh()
		}

		return nil
	}

	a.findDiff = false
	wasReplace := a.findOpen && a.replaceOpen
	seeded := false
	if !a.findOpen {
		a.findReturn = a.page.Form().FocusID()
		a.findOpen = true
		a.findSeenY = -1
	}

	if strings.TrimSpace(a.findQuery) == "" {
		if seed, ok := a.replaceSeedQuery(); ok {
			seed = clampFieldLen(seed)
			a.findQuery = seed
			a.page.Form().SetFormValue("find", seed)
			seeded = true
		}
	}

	a.replaceOpen = true
	if wasReplace && !seeded {
		if !a.applyFindBarUpdate(ctx, func() { a.research() }) {
			if err := a.page.Redraw(ctx); err != nil {
				return err
			}
		}
	} else {
		a.research()
		a.refresh()

		if err := a.page.Redraw(ctx); err != nil {
			return err
		}
	}

	if a.page.Form().FocusID() != "find" {
		if err := a.page.Form().Focus(ctx, "find"); err != nil {
			return err
		}
	}

	if a.page.Form().FocusID() == "find" && (a.findQuery != "" || a.page.Form().FormValue("find") != "") {
		return a.page.Edit().SelectAll(ctx)
	}

	return nil
}

// replaceSeedQuery returns the single-line edit selection for seeding the
// find query, or false when there is no usable selection. When multiple
// selections are active, they must all share the same non-empty single-line text.
func (a *App) replaceSeedQuery() (string, bool) {
	if !a.editing || a.edit == nil {
		return "", false
	}

	if a.hasMultiCursor() {
		text := a.edit.Text()
		runes := []rune(text)
		n := len(runes)
		cs := a.cursorSet()
		common := ""

		for _, sel := range cs.Selections {
			start, end := sel.Range(n)
			if start == end {
				continue
			}

			part := string(runes[start:end])
			if strings.Contains(part, "\n") || strings.TrimSpace(part) == "" {
				return "", false
			}

			if common == "" {
				common = part
			} else if part != common {
				return "", false
			}
		}

		if common == "" {
			return "", false
		}

		return common, true
	}

	text, start, end := a.editSelection()
	if start == end {
		return "", false
	}

	sel := string([]rune(text)[start:end])
	if strings.Contains(sel, "\n") {
		return "", false
	}

	if strings.TrimSpace(sel) == "" {
		return "", false
	}

	return sel, true
}

// closeFind hides the bar and the replace row and restores the previous focus
// when possible. The match toggles stay sticky across open and close and are
// persisted in the session; only the queries and hits are cleared.
func (a *App) closeFind(ctx context.Context) error {
	if !a.findOpen && !a.replaceOpen && a.findQuery == "" && a.replaceQuery == "" &&
		a.findError == "" && len(a.findHits) == 0 && !a.hasFindSelectionState() {
		return nil
	}

	previous := a.findReturn
	a.findOpen = false
	a.findDiff = false
	a.replaceOpen = false
	a.findQuery = ""
	a.replaceQuery = ""
	a.findError = ""
	a.findHits = nil
	a.findIndex = 0
	a.findReturn = ""
	a.clearFindSelection()
	a.refresh()

	if err := a.page.Redraw(ctx); err != nil {
		return err
	}

	if previous != "" && a.page.Form().FocusID() == "" {
		return a.page.Form().Focus(ctx, previous)
	}

	return nil
}

// findStep moves to the next or previous match and reveals it.
func (a *App) findStep(delta int) {
	if len(a.findHits) == 0 {
		if a.view.FindCurrent != 0 || a.view.FindTotal != 0 {
			a.refresh()
		}

		return
	}

	a.stepFind(delta)
	a.refresh()
}

// replaceEnabled reports whether a replace gesture may run: the bar is open,
// the query compiled, and at least one hit exists.
func (a *App) replaceEnabled() bool {
	return a.findOpen && a.replaceOpen && a.findError == "" && len(a.findHits) > 0
}

// toggleFindCase flips case sensitivity and rebuilds the matches.
func (a *App) toggleFindCase() {
	a.findCase = !a.findCase
	a.research()
	a.refresh()
}

// toggleFindRegex flips regex matching and rebuilds the matches.
func (a *App) toggleFindRegex() {
	a.replaceRegex = !a.replaceRegex
	a.research()
	a.refresh()
}

// toggleFindWholeWord flips whole-word matching and rebuilds the matches.
func (a *App) toggleFindWholeWord() {
	a.replaceWholeWord = !a.replaceWholeWord
	a.research()
	a.refresh()
}

// toggleMatchKeys flips one shared match toggle for the bar that owns the
// keyboard: Alt+C for case, Alt+R for regex, Alt+W for whole word. The
// palette and branch picker keep their keys; the confirm dialog and settings
// return before this runs. Focus stays where it was.
func (a *App) toggleMatchKeys(ctx context.Context, key string) error {
	if a.paletteOpen || a.branchOpen {
		return nil
	}

	focus := a.page.Form().FocusID()

	switch focus {
	case "find", "find-replace":
		if a.applyFindBarUpdate(ctx, func() { a.toggleFileMatchKey(key) }) {
			return nil
		}

		if err := a.page.Redraw(ctx); err != nil {
			return err
		}

		if a.page.Form().FocusID() != focus {
			_ = a.page.Form().Focus(ctx, focus)
		}

		return nil
	case "workspace-search", "workspace-replace":
		a.toggleWorkspaceMatchKey(ctx, key)
		a.refresh()

		if err := a.page.Redraw(ctx); err != nil {
			return err
		}

		if a.page.Form().FocusID() != focus {
			_ = a.page.Form().Focus(ctx, focus)
		}

		return nil
	}

	if a.searchOpen {
		a.toggleWorkspaceMatchKey(ctx, key)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.findOpen {
		if a.applyFindBarUpdate(ctx, func() { a.toggleFileMatchKey(key) }) {
			return nil
		}

		return a.page.Redraw(ctx)
	}

	return nil
}

// toggleFileMatchKey flips one in-file matcher toggle and reindexes.
func (a *App) toggleFileMatchKey(key string) {
	switch key {
	case "alt+c":
		a.findCase = !a.findCase
	case "alt+r":
		a.replaceRegex = !a.replaceRegex
	case "alt+w":
		a.replaceWholeWord = !a.replaceWholeWord
	case "alt+l":
		if a.findDiff {
			return
		}

		a.setFindInSelection(!a.findInSelection())
	default:
		return
	}

	a.research()
}

// toggleWorkspaceMatchKey flips one workspace matcher toggle and reruns.
func (a *App) toggleWorkspaceMatchKey(ctx context.Context, key string) {
	switch key {
	case "alt+c":
		a.searchCase = !a.searchCase
	case "alt+r":
		a.searchRegex = !a.searchRegex
	case "alt+w":
		a.searchWholeWord = !a.searchWholeWord
	default:
		return
	}

	a.searchIndex = 0
	a.runWorkspaceSearch(ctx)
}

// bufferRep is one rune-offset replacement in buffer text.
type bufferRep struct {
	Start  int
	End    int
	Insert string
}

// replaceOne replaces the current hit with the replace query and advances.
// The replacement expands $1/$name references in regex mode. Exactly one
// undo point is recorded on the live-buffer path; the document path folds
// the change into the dirty document.
func (a *App) replaceOne(ctx context.Context) error {
	if !a.findOpen || !a.replaceOpen {
		return nil
	}

	// Hits of another pane's file must never be applied to this one.
	a.syncFind()

	if a.findError != "" {
		a.showToast("error", "Invalid pattern", a.findError)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if len(a.findHits) == 0 {
		return nil
	}

	doc := a.findDoc()
	if doc == nil || doc.Err != "" || doc.Binary {
		a.showToast("info", "Replace", "Open a text file before replacing.")
		a.refresh()

		return a.page.Redraw(ctx)
	}

	m := compileMatcher(a.findQuery, a.fileSearchOpts())
	if !m.valid || m.Err != "" {
		a.findError = m.Err
		a.showToast("error", "Invalid pattern", m.Err)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.editing && a.edit != nil && a.edit.Path == doc.Path {
		hit := a.findHits[min(a.findIndex, len(a.findHits)-1)]
		start, end := a.hitBufferRange(a.edit.Text(), hit)
		matched := string([]rune(doc.Lines[hit.Line])[hit.Start:hit.End])
		insert := m.expandReplacement(matched, a.replaceQuery)

		a.applyEditRanges([]bufferRep{{Start: start, End: end, Insert: insert}})
		a.reindexFind()
		a.findAfter(hit, insert)
		a.clampFindIndex()
		a.refresh()

		return a.page.Redraw(ctx)
	}

	hit := a.findHits[min(a.findIndex, len(a.findHits)-1)]
	matched := string([]rune(doc.Lines[hit.Line])[hit.Start:hit.End])
	insert := expandTabs(m.expandReplacement(matched, a.replaceQuery))
	a.replaceInDoc(doc, []findHit{hit}, m)

	a.reindexFind()
	a.findAfter(hit, insert)
	a.clampFindIndex()
	a.showToast("success", "Replaced", "1 occurrence in "+doc.Path)
	a.refresh()

	return a.page.Redraw(ctx)
}

// replaceAllInFile replaces every hit in the active file. The live-buffer
// path records exactly one undo point for the whole gesture; the document
// path applies one grouped change to the dirty document.
func (a *App) replaceAllInFile(ctx context.Context) error {
	if !a.findOpen || !a.replaceOpen {
		return nil
	}

	a.syncFind()

	if a.findError != "" {
		a.showToast("error", "Invalid pattern", a.findError)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if len(a.findHits) == 0 {
		return nil
	}

	doc := a.findDoc()
	if doc == nil || doc.Err != "" || doc.Binary {
		a.showToast("info", "Replace", "Open a text file before replacing.")
		a.refresh()

		return a.page.Redraw(ctx)
	}

	m := compileMatcher(a.findQuery, a.fileSearchOpts())
	if !m.valid || m.Err != "" {
		a.findError = m.Err
		a.showToast("error", "Invalid pattern", m.Err)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if a.editing && a.edit != nil && a.edit.Path == doc.Path {
		text := a.edit.Text()
		reps := make([]bufferRep, 0, len(a.findHits))

		for _, hit := range a.findHits {
			start, end := a.hitBufferRange(text, hit)
			matched := string([]rune(doc.Lines[hit.Line])[hit.Start:hit.End])
			reps = append(reps, bufferRep{Start: start, End: end, Insert: m.expandReplacement(matched, a.replaceQuery)})
		}

		count := len(reps)
		a.applyEditRanges(reps)
		a.reindexFind()
		a.showToast("success", "Replaced", pluralOccurrences(count)+" in "+doc.Path)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	count := a.replaceInDoc(doc, a.findHits, m)

	a.reindexFind()
	a.showToast("success", "Replaced", pluralOccurrences(count)+" in "+doc.Path)
	a.refresh()

	return a.page.Redraw(ctx)
}

// replaceInDoc applies hits to a document that has no live buffer and reports
// how many it changed. It edits the raw lines, so tabs survive the save.
func (a *App) replaceInDoc(doc *fileDoc, hits []findHit, m *matcher) int {
	lines := append([]string(nil), doc.Lines...)
	tabs := maps.Clone(doc.Tabs)
	deltas := map[int]int{}
	count := 0

	// Right to left, so earlier columns on the same line stay valid.
	for i := len(hits) - 1; i >= 0; i-- {
		hit := hits[i]
		raw := collapseTabs(lines[hit.Line], tabs[hit.Line])
		start, end := rawColumnAt(raw, hit.Start), rawColumnAt(raw, hit.End)
		// A match inside the cells of one tab names no character in the file.
		if start == end && hit.Start != hit.End {
			continue
		}

		matched := string([]rune(doc.Lines[hit.Line])[hit.Start:hit.End])
		insert := m.expandReplacement(matched, a.replaceQuery)
		runes := []rune(raw)
		next := string(runes[:start]) + insert + string(runes[end:])
		lines[hit.Line] = expandTabs(next)

		if starts := tabStartsOf(next); starts == nil {
			delete(tabs, hit.Line)
		} else {
			if tabs == nil {
				tabs = map[int][]int{}
			}
			tabs[hit.Line] = starts
		}

		deltas[hit.Line] += utf8.RuneCountInString(expandTabs(insert)) - (hit.End - hit.Start)
		count++
	}

	refreshDocLines(doc, lines, tabs)
	a.setDirty(doc.Path, true)
	a.adjustCapturedFindRanges(doc.Path, deltas)

	return count
}

// clampFindIndex keeps the current hit on screen after a replace removed it.
// The index now points at the next match, so Replace keeps advancing.
func (a *App) clampFindIndex() {
	if len(a.findHits) == 0 {
		return
	}

	if a.findIndex >= len(a.findHits) {
		a.findIndex = len(a.findHits) - 1
	}

	a.revealHit()
}

// findAfter makes the first match past a replacement current, so Replace
// keeps advancing instead of returning to the top.
func (a *App) findAfter(done findHit, insert string) {
	a.findIndex = a.findFrom(findPlace{done.Line, done.Start + utf8.RuneCountInString(insert)})
}

// hitBufferRange maps one display-coordinate hit (doc.Lines carry
// tab-expanded text) back to rune offsets in the live buffer text.
func (a *App) hitBufferRange(text string, hit findHit) (int, int) {
	rawLine := lineTextAt(text, hit.Line)
	rawStart := rawColumnAt(rawLine, hit.Start)
	rawEnd := rawColumnAt(rawLine, hit.End)
	lines := edit.SelectionLines(text)

	return edit.OffsetAtPoint(lines, hit.Line, rawStart), edit.OffsetAtPoint(lines, hit.Line, rawEnd)
}

// replaceEditRanges applies several rune-offset replacements to the live
// buffer with exactly one undo point for the whole gesture and redraws once.
func (a *App) replaceEditRanges(ctx context.Context, reps []bufferRep) error {
	if !a.applyEditRanges(reps) {
		return nil
	}

	a.refresh()

	return a.page.Redraw(ctx)
}

// applyEditRanges applies several rune-offset replacements to the live buffer
// with exactly one undo point for the whole gesture without refreshing or
// redrawing. Offsets refer to the text before any replacement; they are applied
// end-to-start so earlier offsets stay valid.
func (a *App) applyEditRanges(reps []bufferRep) bool {
	if a.edit == nil || len(reps) == 0 {
		return false
	}

	text := a.edit.Text()
	n := utf8.RuneCountInString(text)

	ordered := append([]bufferRep(nil), reps...)
	sortBufferReps(ordered, n)
	if len(ordered) == 0 {
		return false
	}

	prevCS := a.cursorSet()
	keepSel := a.findInSelection() && hasNonEmptySelection(prevCS, n)

	a.pushUndo()
	a.editRedo = nil

	out := []rune(text)
	for _, r := range ordered {
		insert := []rune(r.Insert)
		next := make([]rune, 0, len(out)-(r.End-r.Start)+len(insert))
		next = append(next, out[:r.Start]...)
		next = append(next, insert...)
		next = append(next, out[r.End:]...)
		out = next
	}

	a.edit.SetText(string(out))
	a.setDirty(a.edit.Path, a.edit.Dirty)

	if keepSel {
		mapped := make([]edit.TextSelection, len(prevCS.Selections))
		for i, sel := range prevCS.Selections {
			mapped[i] = mapSelectionAcrossReps(sel, n, ordered)
		}
		a.setCursorSet(edit.CursorSet{Selections: mapped, Primary: prevCS.Primary})
	} else {
		last := ordered[len(ordered)-1]
		caret := last.Start + utf8.RuneCountInString(last.Insert)
		a.setSingleCursor(caret, caret)
	}
	line, _ := a.editDisplayLineCol()
	if doc := a.docs[a.edit.Path]; doc != nil && doc.Syntax != nil {
		doc.Syntax.markDirty(line)
	}
	a.commitEditBuffer()
	a.ensureEditCaretVisible()

	return true
}

func hasNonEmptySelection(cs edit.CursorSet, n int) bool {
	for _, sel := range cs.Selections {
		s, e := sel.Range(n)
		if s < e {
			return true
		}
	}

	return false
}

func mapSelectionAcrossReps(sel edit.TextSelection, n int, repsDesc []bufferRep) edit.TextSelection {
	s, e := sel.Range(n)
	backward := sel.Anchor > sel.Caret

	for _, r := range repsDesc {
		delta := utf8.RuneCountInString(r.Insert) - (r.End - r.Start)
		switch {
		case r.End <= s:
			s += delta
			e += delta
		case r.Start >= e:
		case r.Start >= s && r.End <= e:
			e += delta
		default:
			ed := edit.Edit{Start: r.Start, End: r.End, Text: r.Insert}
			s = ed.MapOffset(s)
			e = ed.MapOffset(e)
			if s > e {
				s, e = e, s
			}
		}
	}

	if backward {
		return edit.TextSelection{Anchor: e, Caret: s}
	}

	return edit.TextSelection{Anchor: s, Caret: e}
}

// sortBufferReps clamps replacements to the buffer and orders them
// end-to-start. Empty or inverted ranges are dropped.
func sortBufferReps(reps []bufferRep, n int) []bufferRep {
	kept := reps[:0]

	for _, r := range reps {
		start := edit.ClampPos(r.Start, n)
		end := edit.ClampPos(r.End, n)
		if start >= end {
			continue
		}

		kept = append(kept, bufferRep{Start: start, End: end, Insert: r.Insert})
	}

	sort.Slice(kept, func(i, j int) bool { return kept[i].Start > kept[j].Start })

	return kept
}

// refreshDocLines installs new display lines into a document without touching
// disk, so the source view shows the replaced text and the file reads dirty.
// The lines are tab-expanded and tabs says where the tabs were.
func refreshDocLines(doc *fileDoc, lines []string, tabs map[int][]int) {
	doc.Lines = lines
	doc.Tabs = tabs
	doc.Tokens = doc.tokenizeLines(lines)
	doc.Outline = outline(doc.Lang, lines)

	var size int64
	for _, line := range lines {
		size += int64(len(line)) + 1
	}

	doc.ByteSize = size
	doc.Truncated = len(lines) > maxFileLines
	doc.Preview = nil
	doc.PreviewLine = nil
	doc.Wrap = nil
}

// pluralOccurrences renders "1 occurrence" or "N occurrences".
func pluralOccurrences(n int) string {
	if n == 1 {
		return "1 occurrence"
	}

	return strconv.Itoa(n) + " occurrences"
}

// markFindRows adds the match classes to a copy of the visible rows.
func (a *App) markFindRows(rows []codeRow) {
	if !a.findOpen || len(a.findHits) == 0 {
		return
	}

	for i := range rows {
		row := &rows[i]
		if row.Segments == nil {
			continue
		}

		start := row.Start
		length := 0
		for _, seg := range row.Segments {
			length += utf8.RuneCountInString(seg.Text)
		}

		end := start + length

		for hitIndex, hit := range a.findHits {
			if hit.Line != row.Line {
				continue
			}

			from := max(hit.Start, start)
			to := min(hit.End, end)
			if from >= to {
				continue
			}

			extra := "find-hit"
			if hitIndex == a.findIndex {
				extra += " find-cur"
			}

			row.Segments = markRange(row.Segments, from-start, to-start, extra)
		}
	}
}

// copyFindRows copies the first pane's visible rows before a find mark
// mutates them.
func (a *App) copyFindRows(rows []codeRow) []codeRow {
	if !a.findOpen || len(a.findHits) == 0 || len(rows) == 0 || a.findGroup() != 0 {
		return rows
	}

	out := append([]codeRow(nil), rows...)
	a.markFindRows(out)

	return out
}

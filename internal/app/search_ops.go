package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/search"
)

const searchWindowRows = 8

const searchRowHeight = 44

// searchReply carries one async workspace search back to the page loop.
type searchReply struct {
	Token  int
	TaskID int
	Result workspaceSearchResult
}

// searchViewState builds the palette-like content search panel.
func (a *App) searchViewState() searchView {
	s := searchView{
		Open:                 a.searchOpen,
		Query:                a.searchQuery,
		Case:                 a.searchCase,
		Index:                a.searchIndex,
		Files:                countSearchFiles(a.searchHits),
		Total:                len(a.searchHits),
		Note:                 a.searchNote,
		Truncated:            a.searchTruncated,
		Busy:                 a.searchBusy,
		ProgressDone:         a.searchProgressDone,
		ProgressTotal:        a.searchProgressTotal,
		Replace:              a.searchReplace,
		Regex:                a.searchRegex,
		WholeWord:            a.searchWholeWord,
		Error:                a.searchError,
		TotalAll:             a.searchTotal,
		Capped:               a.searchCapped,
		Skipped:              a.replaceSkipped.String(),
		CanUndoReplace:       a.replaceJournalOK && len(a.replaceJournal) > 0,
		ReplaceBusy:          a.replaceBusy,
		ReplaceApplying:      a.replaceApplying,
		ReplaceProgressDone:  a.replaceProgressDone,
		ReplaceProgressTotal: a.replaceProgressTotal,
		UndoNote:             a.replaceJournalMsg,
	}
	if !s.Open {
		return s
	}
	s.Root = a.rootBarFor(a.multiSearch.search)

	if len(a.searchHits) > 0 {
		replacement := a.searchReplacer()
		counts := map[string]int{}
		for _, hit := range a.searchHits {
			counts[hit.Path]++
		}

		seen := map[string]bool{}
		total, last := len(a.searchHits), a.searchMaxOffset(replacement)
		start := max(0, min(a.searchScroll.Offset, last))
		a.searchScroll.Offset = start
		end := a.searchEnd(start, replacement)
		if last > 0 {
			// The thumb model wants a fixed window: total-last rows of it
			// end exactly at the last offset.
			s.TrackHeight = a.searchListRoom()
			s.ScrollTop, s.ScrollHeight, s.Scroll = a.searchScroll.Thumb(
				s.TrackHeight, total, total-last, a.zx(paneThumbMin),
			)
		}

		for i := start; i < end; i++ {
			hit := a.searchHits[i]
			row := searchRow{
				Index:    i,
				Path:     hit.Path,
				Name:     baseName(hit.Path),
				Line:     hit.Line,
				Col:      hit.Col,
				Before:   hit.Before,
				Match:    hit.Match,
				After:    hit.After,
				Selected: i == a.searchIndex,
				Checked:  a.fileChecked(hit.Path),
			}
			if !seen[hit.Path] {
				seen[hit.Path] = true
				row.GroupFirst = true
				row.GroupCount = counts[hit.Path]
			}
			row.Replacement = replacement(hit)
			s.Rows = append(s.Rows, row)
		}

		files := map[string]bool{}
		for _, hit := range a.searchHits {
			if a.fileChecked(hit.Path) {
				files[hit.Path] = true
				s.ReplaceTotal++
			}
		}
		s.ReplaceFiles = len(files)
	}

	s.CanReplace = s.Query != "" && s.Error == "" && !s.Busy && !s.ReplaceBusy && (s.TotalAll > 0 || len(a.searchHits) > 0)

	return s
}

func countSearchFiles(hits []workspaceHit) int {
	seen := map[string]struct{}{}

	for _, hit := range hits {
		seen[hit.Path] = struct{}{}
	}

	return len(seen)
}

// openWorkspaceSearch shows the workspace content search panel.
func (a *App) openWorkspaceSearch(ctx context.Context) error {
	a.showSearch()

	a.refresh()

	if err := a.page.Redraw(ctx); err != nil {
		return err
	}

	if err := a.focusAfterLayout(ctx, "workspace-search"); err != nil {
		return err
	}

	if a.searchQuery != "" {
		return a.page.Edit().SelectAll(ctx)
	}
	return nil
}

// openWorkspaceReplace shows the workspace panel with the replace field
// focused, for the Ctrl+Shift+H flow.
func (a *App) openWorkspaceReplace(ctx context.Context) error {
	a.showSearch()

	a.refresh()

	if err := a.page.Redraw(ctx); err != nil {
		return err
	}

	return a.page.Form().Focus(ctx, "workspace-replace")
}

// closeWorkspaceSearch hides the panel and clears the query. The match
// toggles stay sticky across open and close and persist in the session;
// queries, hits, checks, and errors are cleared.
func (a *App) closeWorkspaceSearch(ctx context.Context) error {
	previous := a.searchReturn
	a.resetWorkspaceSearch()
	a.refresh()

	if err := a.page.Redraw(ctx); err != nil {
		return err
	}

	if previous != "" && a.page.Form().FocusID() == "" {
		return a.page.Form().Focus(ctx, previous)
	}

	return nil
}

// runWorkspaceSearch starts one search. Results come back on the page loop
// through receiveSearch so the workspace pointer is never read concurrently
// by the renderer and the scanner. Literal queries trim surrounding
// whitespace; regex queries scan exactly what was typed. An invalid regex
// surfaces inline and never starts a scan.
func (a *App) runWorkspaceSearch(ctx context.Context) {
	if a.replaceBusy && !a.replaceApplying {
		a.retireReplaceScan()
	}
	a.cancelSearch()
	a.drainSearchResults()

	query := a.searchQueryForScan()
	if query == "" {
		a.searchHits = nil
		a.searchIndex = 0
		a.searchScroll = historyScroll{}
		a.searchNote = ""
		a.searchTruncated = false
		a.searchBusy = false
		a.searchTotal = 0
		a.searchCapped = false
		a.searchError = ""
		a.refresh()

		return
	}

	if m := compileMatcher(query, a.workspaceSearchOpts()); !m.valid || m.Err != "" {
		a.searchHits = nil
		a.searchIndex = 0
		a.searchScroll = historyScroll{}
		a.searchNote = ""
		a.searchTruncated = false
		a.searchBusy = false
		a.searchTotal = 0
		a.searchCapped = false
		a.searchError = m.Err
		a.refresh()

		return
	}

	a.searchError = ""
	a.searchToken++
	token := a.searchToken
	a.searchBusy = true
	a.searchNote = "Searching…"
	opts := a.workspaceSearchOpts()

	ctx, cancel := context.WithCancel(ctx)
	a.searchCancel = cancel
	taskID := a.startActivityTask("Workspace search", "Searching the workspace…", cancel)
	a.searchTaskID = taskID
	a.searchProgressDone = 0
	a.searchProgressTotal = len(a.ws.Files)
	if a.ws != nil && a.ws.Lazy && !opts.Regex && !opts.WholeWord {
		a.searchProgressTotal = 0
	}
	ws := a.ws
	result := a.searchResult
	filter := a.scanFilter
	page := a.page

	composite := ws.composite()
	var roots []searchRoot
	var missing []string
	if composite {
		roots, missing = ws.searchRoots(a.liveRootFilter(a.multiSearch.search))
		a.searchProgressTotal = 0
	}

	go func() {
		lastProgress := time.Now()
		progressFiles := func(done, total int) {
			if done != total && done%16 != 0 && time.Since(lastProgress) < 100*time.Millisecond {
				return
			}
			lastProgress = time.Now()
			a.publishActivityProgress(taskID, done, total, "Searching the workspace…")
		}
		progressMatches := func(found int) {
			if found%16 != 0 && time.Since(lastProgress) < 100*time.Millisecond {
				return
			}
			lastProgress = time.Now()
			a.publishActivityProgress(taskID, found, 0, fmt.Sprintf("Found %d matches; searching disk…", found))
		}
		var found workspaceSearchResult
		// Lazy workspaces stream from disk (ripgrep) so unexpanded folders
		// are covered; ws.Files is seen-so-far, not the search corpus.
		if composite {
			found = searchComposite(ctx, ws, roots, missing, query, opts, filter, true, progressFiles, progressMatches)
		} else if ws != nil && ws.Lazy && !ws.Sample && ws.Root != "" && !opts.Regex && !opts.WholeWord {
			if rgResult, ok := searchRipgrepProgress(ctx, ws.Root, query, opts.Case, workspaceSearchLimit, progressMatches,
				func(rel string) bool { return filter.excludedBySearch(rel, false) }); ok {
				found = rgResult
			} else {
				// No rg: loaded-files filtered pass with an honest scope note.
				found = searchWorkspaceOptsFilteredProgress(ctx, ws, query, opts, workspaceSearchLimit, workspaceSearchFileHits, filter, progressFiles)
				if found.Note != "" {
					found.Note += " "
				}
				found.Note += "Covered loaded files only; expand folders or install ripgrep for full-repo."
			}
		} else {
			found = searchWorkspaceOptsFilteredProgress(ctx, ws, query, opts, workspaceSearchLimit, workspaceSearchFileHits, filter, progressFiles)
		}

		postSearchReply(result, searchReply{Token: token, TaskID: taskID, Result: found})

		if page != nil {
			page.WantFrameIn(0)
		}
	}()

	a.refresh()
}

// postSearchReply never lets a superseded search, finishing late, take the one
// slot from a newer one: the newer reply stays.
func postSearchReply(result chan searchReply, reply searchReply) {
	for {
		select {
		case result <- reply:
			return
		default:
		}

		select {
		case queued := <-result:
			if queued.Token > reply.Token {
				reply = queued
			}
		default:
		}
	}
}

// workspaceReplaceNote labels the preview caps as preview-only: the stored
// rows stop at the preview limits while Replace All runs its own uncapped
// rescan.
func workspaceReplaceNote(result workspaceSearchResult) string {
	note := result.Note
	if result.Capped {
		note = fmt.Sprintf("Showing the first %d of %d+ matches — Replace All scans everything.", len(result.Hits), workspaceReplaceCeil)
	} else if result.Total > len(result.Hits) {
		note = fmt.Sprintf("Showing the first %d of %d matches — Replace All scans everything.", len(result.Hits), result.Total)
	}

	// Skipped files are reported apart from the caps: they were never searched.
	if result.Skipped.Large > 0 {
		note = strings.TrimSpace(fmt.Sprintf("%s Skipped %d files %s", note, result.Skipped.Large, search.SkippedLargeNote))
	}

	// A missing folder must stay visible whatever else the footer says.
	return strings.TrimSpace(result.Partial + " " + note)
}

// receiveSearch drains one finished search on the page loop.
func (a *App) receiveSearch(ctx context.Context) bool {
	for {
		select {
		case reply := <-a.searchResult:
			if reply.Token != a.searchToken {
				continue
			}

			a.searchHits = reply.Result.Hits
			a.searchNote = workspaceReplaceNote(reply.Result)
			a.searchTruncated = reply.Result.Truncated
			a.searchBusy = false
			a.searchProgressDone = 0
			a.searchProgressTotal = 0
			a.searchTotal = reply.Result.Total
			a.searchCapped = reply.Result.Capped
			a.searchIndex = 0
			a.searchScroll = historyScroll{}
			if a.searchCancel != nil {
				a.searchCancel()
				a.searchCancel = nil
			}
			if a.searchTaskID == reply.TaskID {
				a.searchTaskID = 0
				result := fmt.Sprintf("%d matches in %d files", reply.Result.Total, reply.Result.Files)
				if reply.Result.Note == workspaceSearchCancelNote {
					result = "Search canceled."
				}
				a.finishActivityTask(reply.TaskID, result)
			}
			a.refresh()

			if err := a.page.Redraw(ctx); err != nil {
				return false
			}

			return true
		default:
			return false
		}
	}
}

// drainSearchResults drops a result the next query replaced.
func (a *App) drainSearchResults() {
	for {
		select {
		case <-a.searchResult:
		default:
			return
		}
	}
}

// cancelSearch stops the running scan.
func (a *App) cancelSearch() {
	if a.searchCancel != nil {
		a.searchCancel()
		a.searchCancel = nil
	}
	if a.searchTaskID != 0 {
		a.removeActivityTask(a.searchTaskID)
		a.searchTaskID = 0
	}
	a.searchProgressDone = 0
	a.searchProgressTotal = 0
}

// toggleSearchCase flips the case switch and reruns the query.
func (a *App) toggleSearchCase(ctx context.Context) {
	a.searchCase = !a.searchCase
	a.searchIndex = 0
	a.runWorkspaceSearch(ctx)
}

// toggleSearchRegex flips the regex switch and reruns the query.
func (a *App) toggleSearchRegex(ctx context.Context) {
	a.searchRegex = !a.searchRegex
	a.searchIndex = 0
	a.runWorkspaceSearch(ctx)
}

// toggleSearchWholeWord flips the whole-word switch and reruns the query.
func (a *App) toggleSearchWholeWord(ctx context.Context) {
	a.searchWholeWord = !a.searchWholeWord
	a.searchIndex = 0
	a.runWorkspaceSearch(ctx)
}

// searchStep moves the selected result.
func (a *App) searchStep(delta int) {
	if len(a.searchHits) == 0 {
		return
	}

	a.searchIndex = (a.searchIndex + delta + len(a.searchHits)) % len(a.searchHits)
	replacement := a.searchReplacer()
	from := min(a.searchScroll.Offset, a.searchIndex)
	for a.searchEnd(from, replacement) <= a.searchIndex {
		from++
	}
	a.searchScroll.Offset = from
	a.refresh()
}

func (a *App) scrollSearchTo(offset int) {
	replacement := a.searchReplacer()
	start := max(0, min(offset, a.searchMaxOffset(replacement)))
	a.searchScroll.Offset = start
	if end := a.searchEnd(start, replacement); end > start {
		a.searchIndex = max(start, min(a.searchIndex, end-1))
	}
	a.refresh()
}

// resetWorkspaceSearch drops the panel's state without redrawing.
func (a *App) resetWorkspaceSearch() {
	a.retireReplaceScan()
	a.cancelSearch()
	a.searchOpen = false
	a.searchQuery = ""
	a.searchReplace = ""
	a.searchHits = nil
	a.searchIndex = 0
	a.searchScroll = historyScroll{}
	a.searchDrag = false
	a.searchNote = ""
	a.searchTruncated = false
	a.searchBusy = false
	a.searchTotal = 0
	a.searchCapped = false
	a.searchError = ""
	a.replaceCheck = nil
	a.searchReturn = ""
}

// openSearchHit opens one result at its source line as a preview tab.
func (a *App) openSearchHit(index int) {
	if index < 0 || index >= len(a.searchHits) {
		return
	}

	hit := a.searchHits[index]
	a.searchIndex = index
	a.cancelSearch()
	a.searchOpen = false
	a.searchQuery = ""
	a.searchReplace = ""
	a.searchHits = nil
	a.searchError = ""
	a.searchTotal = 0
	a.searchCapped = false
	a.replaceCheck = nil
	a.openFilePreview(hit.Path)
	a.scrollToSourceLine(hit.Line - 1)
}

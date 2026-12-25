package app

// The result list is windowed like the command palette: the panel has to end
// inside the window, and rows are not all one height. These pixel values
// mirror palette.css at 1x and the zoom rules.
const (
	searchTopPx        = 56
	searchQueryPx      = 44 // the query and the replace row each
	searchMetaPx       = 24
	searchNoticePx     = 22 // the error or skipped line
	searchFootPx       = 28
	searchReplaceFtPx  = 36
	searchFileHeadPx   = 18
	searchReplaceRowPx = 58
	searchListMaxPx    = 362
)

// searchListRoom is the row height that fits the window, capped by the
// list's max-height.
func (a *App) searchListRoom() int {
	room := a.viewportH - a.zx(searchTopPx) - 2*a.zx(searchQueryPx) - a.zx(searchMetaPx) -
		a.zx(searchFootPx) - a.zx(searchReplaceFtPx) - a.zx(paletteGapPx) - 2*paletteListPad - paletteBorders
	if a.searchError != "" {
		room -= a.zx(searchNoticePx)
	}
	if a.replaceSkipped.String() != "" {
		room -= a.zx(searchNoticePx)
	}

	room = min(room, a.zx(searchListMaxPx)-2*paletteListPad)

	return max(room, a.zx(searchFileHeadPx)+a.zx(searchReplaceRowPx))
}

// searchReplacer returns the preview text a hit's row shows, "" for none.
func (a *App) searchReplacer() func(workspaceHit) string {
	m := compileMatcher(a.searchQueryForScan(), a.workspaceSearchOpts())

	return func(hit workspaceHit) string {
		if !m.valid || m.Err != "" || m.empty || !a.fileChecked(hit.Path) {
			return ""
		}

		return m.expandReplacement(hit.Match, a.searchReplace)
	}
}

// searchEnd is the end of the window that starts at from: at most
// searchWindowRows rows, each file's first one below its heading.
func (a *App) searchEnd(from int, replacement func(workspaceHit) string) int {
	room := a.searchListRoom()
	end := from
	for end < len(a.searchHits) && end-from < searchWindowRows {
		hit := a.searchHits[end]
		h := a.zx(searchRowHeight)
		if replacement(hit) != "" {
			h = a.zx(searchReplaceRowPx)
		}
		if end == from || a.searchHits[end-1].Path != hit.Path {
			h += a.zx(searchFileHeadPx)
		}
		if h > room {
			break
		}
		room -= h
		end++
	}

	return end
}

// searchMaxOffset is the first window start that reaches the last hit.
func (a *App) searchMaxOffset(replacement func(workspaceHit) string) int {
	from := max(0, len(a.searchHits)-1)
	for from > 0 && a.searchEnd(from-1, replacement) == len(a.searchHits) {
		from--
	}

	return from
}

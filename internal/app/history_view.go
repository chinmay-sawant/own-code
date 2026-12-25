package app

import (
	"strings"
)

// findCommit returns one commit by full hash.
func (a *App) findCommit(hash string) *gitCommit {
	for i := range a.commits.Commits {
		if a.commits.Commits[i].Hash == hash {
			return &a.commits.Commits[i]
		}
	}

	return nil
}

// buildCommitTip places the floating commit card beside the history rail.
func (a *App) buildCommitTip(commit *gitCommit, rowTop int) commitFloatView {
	body := strings.Join(strings.Fields(commit.Body), " ")
	meta := commit.Short + " · " + commit.Author + " · " + commit.Date
	pageTop := a.historyPaneTop() + rowTop

	lines := commitTipText(commit.Subject, body, meta, commitTipCols(a.zx(commitTipWidth), a.zf(commitTipCell), a.zx(commitTipPadX)))
	layout := layoutCommitTip(a.pageWidth(), a.viewportH, a.zx(activityW), a.drawerVisiblePx(), pageTop, a.zx(histRowH), len(lines), a.uiZoom())
	if !layout.Show {
		return commitFloatView{}
	}

	lines = commitTipText(commit.Subject, body, meta, commitTipCols(layout.Width, a.zf(commitTipCell), a.zx(commitTipPadX)))
	layout = layoutCommitTip(a.pageWidth(), a.viewportH, a.zx(activityW), a.drawerVisiblePx(), pageTop, a.zx(histRowH), len(lines), a.uiZoom())

	return commitFloatView{
		Show:  layout.Show,
		Left:  layout.Left,
		Top:   layout.Top,
		Width: layout.Width,
		Lines: lines,
	}
}

// fillHistory builds the commit rail and its expanded preview.
func (a *App) fillHistory(v *View) {
	a.commitTip = commitFloatView{}
	h := historyView{
		Visible:     a.historyVisible(),
		Sample:      a.commits.Sample,
		Branch:      a.historyLabel,
		HeadBranch:  a.headBranch,
		Browsing:    a.historyRef != "",
		Detached:    strings.HasPrefix(a.headBranch, "HEAD detached"),
		BranchOpen:  a.branchOpen,
		BranchQuery: clampFieldLen(a.branchQuery),
	}
	if !h.Visible {
		v.History = h

		return
	}

	if h.Branch == "" {
		h.Branch = a.commits.Branch
	}

	h.Note = a.commits.Note
	h.Unborn = a.commits.Unborn
	h.Height = a.historyHeight()
	h.Loading = v.Diff.Loading
	h.RailLeft = a.paneRailLeftPx()
	h.RailTop = a.historyPaneTop() + a.zx(histHeadH)

	if a.branchOpen {
		a.fillBranchList(&h)
		v.History = h

		return
	}

	visible := a.historyVisibleRows()
	total := len(a.commits.Commits)
	from, to := a.historyScroll.Rows(total, visible)

	h.Scroll = total > visible
	h.AtTop = from == 0
	h.AtEnd = to >= total
	h.LoadingMore = a.historyScroll.Loading

	if h.Scroll {
		track := a.historyTrackHeight()
		h.ScrollTop, h.ScrollHeight, _ = a.historyScroll.Thumb(track, total, visible, a.zx(paneThumbMin))
		h.ScrollTrack = track
		h.RailThumbTop = h.RailTop + h.ScrollTop
		h.ThumbCells = max(1, h.ScrollHeight/a.zx(thumbCellH))
	}

	graph := buildCommitGraph(a.commits.Commits)
	tipTop := a.zx(histHeadH) + a.zx(historyPad)
	tipRowTop := 0

	for i := from; i < to; i++ {
		commit := a.commits.Commits[i]
		rowTop := tipTop
		row := commitRow{
			Hash:       commit.Hash,
			Short:      commit.Short,
			Subject:    commit.Subject,
			Lines:      historySubjectLines(commit.Subject, max(historySubjectMinCols, historySubjectCols+(a.drawerWidth()-sideWidth)/historySubjectRunePx)),
			Author:     commit.Author,
			Date:       commit.Date,
			Body:       commit.Body,
			Add:        commit.Add,
			Del:        commit.Del,
			More:       commit.More,
			Head:       commit.Hash == a.commits.Head,
			Expanded:   commit.Hash == a.commitOpen,
			Selected:   commit.Hash == a.commitOpen && a.diffSource == "commit",
			Graph:      graph.Rows[commit.Hash],
			GraphEdges: graph.Edges[commit.Hash],
			Lanes:      graph.Lanes,
		}
		for _, cell := range row.Graph {
			if cell.Kind == graphNode {
				row.GraphX = graphX(cell.Lane)
				row.GraphColor = graphColor(cell.Lane)
				break
			}
		}

		h.Commits = append(h.Commits, row)
		tipTop += a.zx(histRowH)

		if a.hoverCommit == commit.Short {
			tipRowTop = rowTop
			tip := rowTop + a.zx(histRowH) + a.zx(historyTipGap)
			if tip+a.zx(historyTipFlipH) > h.Height {
				tip = rowTop - a.zx(historyTipFlipH)
			}

			if tip < a.zx(histHeadH) {
				tip = a.zx(histHeadH)
			}

			h.Tip.Top = tip
		}
	}

	if a.hoverCommit != "" {
		for _, commit := range a.commits.Commits {
			if commit.Short != a.hoverCommit {
				continue
			}

			body := strings.Join(strings.Fields(commit.Body), " ")
			if runes := []rune(body); len(runes) > historyTipBody {
				body = string(runes[:historyTipBody]) + "…"
			}

			h.Tip = commitTipView{
				Show:    true,
				Subject: commit.Subject,
				Body:    body,
				Meta:    commit.Short + " · " + commit.Author + " · " + commit.Date,
			}
			a.commitTip = a.buildCommitTip(&commit, tipRowTop)
		}
	}

	v.History = h
}

// fillBranchList builds the filtered branch picker rows.
func (a *App) fillBranchList(h *historyView) {
	limit := (h.Height - a.zx(branchPickerPad)) / a.zx(branchPickerRowH)
	if limit < branchPickerMinRows {
		limit = branchPickerMinRows
	}

	rows, more := filterBranches(a.branches, a.branchQuery, limit)
	h.Branches = rows
	h.BranchMore = more
}

// useSampleHistory installs the fixed sample rail without running git.
func (a *App) useSampleHistory() {
	history, details := sampleCommitLog()
	a.commits = history
	a.historyLabel = history.Branch
	a.headBranch = history.Branch
	a.commitDetails = details
	a.commitKeys = nil
	a.commitErrors = map[string]string{}
	a.commitOpen = ""
	a.commitFile = ""
	a.commitRows = nil
	a.commitPreview = nil
	a.historyScroll.SetOffset(0, len(history.Commits), a.historyVisibleRows())
	a.historyScroll.Limit = len(history.Commits)
	a.historyDone = true
	a.hoverCommit = ""
	a.branchOpen = false
	a.branchQuery = ""
}

package app

import (
	"fmt"
	"unicode/utf8"
)

// The status bar is fitted in Go like the toolbars, because the engine paints
// items that do not fit over each other. Widths are pixels at 100 percent zoom.
const (
	sbPad   = 20 + 2 // .sb-item side padding and the bar's zoomed gap
	sbUIPx  = 5.8    // 10px UI text
	sbIcon  = 12     // a dot or icon with the item's gap
	sbSlack = 10     // .statusbar side padding, plus rounding

	sbPathMinRunes = 12 // a shorter hover path says nothing
)

// statusHidden lists what the status bar leaves out. Branch is the branch name
// as painted, and PathRunes the room left for the hover path.
type statusHidden struct {
	Indent, EOL, Encoding, Dev, Watch, Scan, Progress, Workspace bool
	Changes, Lang, Lines, Zoom, Dirty                            bool
	Branch                                                       string
	PathRunes                                                    int
}

// statusInput is the text of each item; an empty string is an item not shown.
type statusInput struct {
	Branch, Workspace, Changes, Lines, Lang, Zoom     string
	Encoding, EOL, Indent, Dev, Watch, Scan, Progress string
	Dirty, Problems, Notifications, Approval          string
}

// statusBar fits the status bar into width. Items go in this order: indent,
// line ending, encoding, DevTools, watch note, scan budget, server progress,
// workspace, change summary, language, line counts, zoom, unsaved count. The
// branch (shortened if long), problems and notifications always stay.
func statusBar(width int, font float64, in statusInput) statusHidden {
	var h statusHidden
	ui, mono := sbUIPx*font, barPathPx*font
	item := func(s string, extra int, hide *bool) barItem {
		if s == "" {
			return barItem{}
		}

		return barItem{w: textW(s, ui) + sbPad + extra, hide: hide}
	}
	items := []barItem{
		item(in.Indent, 0, &h.Indent),
		item(in.EOL, 0, &h.EOL),
		item(in.Encoding, 0, &h.Encoding),
		item(in.Dev, sbIcon, &h.Dev),
		item(in.Watch, 0, &h.Watch),
		item(in.Scan, 0, &h.Scan),
		item(in.Progress, 0, &h.Progress),
		item(in.Workspace, sbIcon, &h.Workspace),
		item(in.Changes, 0, &h.Changes),
		item(in.Lang, 0, &h.Lang),
		item(in.Lines, 0, &h.Lines),
		item(in.Zoom, 0, &h.Zoom),
		item(in.Dirty, 0, &h.Dirty),
		item(in.Problems, sbIcon, nil),
		item(in.Notifications, sbIcon, nil),
		item(in.Approval, 0, nil),
		// The branch's padding and icon, beyond what fitRow allows a row.
		{w: sbPad + 17 + sbSlack - barPad},
	}

	h.Branch = in.Branch
	fitRow(width, &h.Branch, mono, items)

	used := barPad + textW(h.Branch, mono)
	for _, it := range items {
		used += it.w
	}
	if runes := int(float64(width-used-sbPad) / mono); runes >= sbPathMinRunes {
		h.PathRunes = runes
	}

	return h
}

// clipPathHead keeps the end of a path, which names the file.
func clipPathHead(path string, runes int) string {
	n := utf8.RuneCountInString(path)
	if n <= runes {
		return path
	}
	if runes < 1 {
		return ""
	}

	return "…" + string([]rune(path)[n-runes+1:])
}

// fitStatusBar fits the status bar to the window and clips the hover path.
func (a *App) fitStatusBar(v *View) {
	in := statusInput{
		Branch: v.Branch, Workspace: v.WorkspaceLabel, Changes: v.ChangeLabel,
		Zoom: v.ZoomLabel, Dev: "DevTools off", Watch: v.WatchNote,
		Scan: v.ScanBudget, Progress: v.LSP.Progress,
	}
	if v.NoGit {
		in.Branch = "No Git"
	}
	if in.Changes == "" && v.Changed > 0 {
		in.Changes = fmt.Sprintf("%d changed", v.Changed)
	}
	if v.Dirty > 0 {
		in.Dirty = fmt.Sprintf("%d unsaved", v.Dirty)
	}
	if v.LSP.Show {
		in.Problems = fmt.Sprintf("x %d ! %d", v.LSP.Errors, v.LSP.Warnings)
	}
	in.Notifications = " "
	if v.Notifications.Count > 0 {
		in.Notifications = fmt.Sprintf("%d", v.Notifications.Count)
	}

	if w := v.OpenCodePanel.Waiting; w != nil && w.Offscreen {
		in.Approval = "Approval waiting"
	}

	switch {
	case v.Mode == "changes":
		// Two items; the spaces stand for the second one's padding.
		in.Lines = fmt.Sprintf("%d additions    %d deletions", v.Diff.Add, v.Diff.Del)
	case v.Mode == "merge":
		in.Lines = "Resolved"
		if v.Merge.Total > 0 {
			in.Lines = fmt.Sprintf("Conflict %d of %d", v.Merge.Index, v.Merge.Total)
		}
		if v.Merge.Dirty {
			in.Dirty += "    unsaved merge result"
		}
	case v.Active != "":
		in.Lines = fmt.Sprintf("%d lines", v.LineCount)
		if v.Image.On {
			in.Lines = fmt.Sprintf("%d × %d", v.Image.NaturalW, v.Image.NaturalH)
		}
		in.Lang = v.LangLabel
	}
	if v.Active != "" && !v.Image.On {
		in.Encoding, in.EOL, in.Indent = v.Encoding, v.EOL, v.Indent
	}

	w, _ := a.page.Size()
	v.StatusBar = statusBar(int(float64(w)/a.uiZoom()), a.barFont(), in)
	v.HoverPath = clipPathHead(shortPath(a.displayPath(a.hoverPath)), v.StatusBar.PathRunes)
}

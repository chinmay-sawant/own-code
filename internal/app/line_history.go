package app

import (
	"context"
	"strconv"
	"strings"
	"time"
)

// Line history lists the commits that changed one line (git log -L) in a
// popup; picking one opens that commit's diff.

const (
	lineHistoryLimit   = 30
	lineHistoryTimeout = 15 * time.Second
	// lineHistoryCaretTag marks the popup as the line history list.
	lineHistoryCaretTag = -0x4c4854
)

type lineHistoryResult struct {
	seq     int
	path    string
	line    int
	entries []timelineEntry
	err     error
}

type lineHistoryState struct {
	seq     int
	results chan lineHistoryResult
}

// headLine maps a 1-based working-tree line to its number at HEAD, which is
// what git log -L reads. It is false for a line that is not committed yet.
func headLine(file *changedFile, line int) (int, bool) {
	if file == nil {
		return line, true
	}
	if file.Status == "U" || file.Status == "A" {
		return 0, false
	}
	delta := 0 // working-tree lines minus HEAD lines above line
	for _, h := range file.Hunks {
		next := h.NewStart
		if h.NewCount == 0 {
			next++
		}
		var dels []int
		adds := 0
		for _, l := range h.Lines {
			switch l.Kind {
			case '-':
				if adds > 0 {
					dels, adds = nil, 0
				}
				dels = append(dels, l.OldNo)
				if next <= line {
					delta--
				}
			case '+':
				if next == line {
					if adds < len(dels) {
						return dels[adds], true
					}
					return 0, false
				}
				if next < line {
					delta++
				}
				adds++
				next++
			default:
				dels, adds = nil, 0
				if next == line {
					return l.OldNo, true
				}
				next++
			}
		}
	}
	return line - delta, true
}

// showLineHistory loads the history of one line off the UI loop.
func (a *App) showLineHistory(path string, line int) {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" {
		a.showToast("info", "Line history", "Line history needs a git workspace.")
		return
	}
	if a.isDirty(path) {
		a.showToast("info", "Line history", "Save the file first; line numbers come from disk.")
		return
	}
	old, ok := headLine(findFile(a.changes.Files, path), line)
	if !ok {
		a.showToast("info", "Line history", "This line is not committed yet.")
		return
	}
	root, rel := a.ws.Root, path
	if a.ws.composite() {
		repo, found := findRepo(a.ws, path)
		if !found {
			a.showToast("info", "Line history", "This file is not in a git repository.")
			return
		}
		root, rel = repo.dir, relToRepo(a.ws, repo.dir, path)
	}
	st := &a.lineHist
	if st.results == nil {
		st.results = make(chan lineHistoryResult, 4)
	}
	st.seq++
	res := lineHistoryResult{seq: st.seq, path: path, line: line}
	out, page := st.results, a.page
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), lineHistoryTimeout)
		defer cancel()
		res.entries, res.err = loadLineHistory(ctx, root, rel, old)
		select {
		case out <- res:
		default:
		}
		if page != nil {
			page.WantFrameIn(0)
		}
	}()
}

// loadLineHistory reads the commits that changed one line of rel at HEAD.
func loadLineHistory(ctx context.Context, root, rel string, line int) ([]timelineEntry, error) {
	n := strconv.Itoa(line)
	// -L prints a patch per commit; the leading marker picks out the headers.
	raw, err := gitBytes(ctx, root, "log", "--no-color", "--no-ext-diff", "-n", strconv.Itoa(lineHistoryLimit),
		"--date=relative", "--format=%x01%H%x00%h%x00%s%x00%an%x00%ar", "-L"+n+","+n+":"+rel)
	if err != nil {
		return nil, err
	}
	var headers []string
	for _, l := range strings.Split(string(raw), "\n") {
		if h, ok := strings.CutPrefix(l, "\x01"); ok {
			headers = append(headers, h)
		}
	}
	return parseTimeline(strings.Join(headers, "\n")), nil
}

// pollLineHistory opens the list when its load finishes.
func (a *App) pollLineHistory(ctx context.Context) {
	if a.lineHist.results == nil {
		return
	}
	select {
	case res := <-a.lineHist.results:
		if res.seq != a.lineHist.seq || res.path != a.activeDocPath() {
			return
		}
		a.openLineHistory(res)
		a.refresh()
		if a.page != nil {
			_ = a.page.Redraw(ctx)
		}
	default:
	}
}

func (a *App) openLineHistory(res lineHistoryResult) {
	switch {
	case res.err != nil:
		a.showToast("info", "Line history", "Git has no history for this line.")
		return
	case len(res.entries) == 0:
		a.showToast("info", "Line history", "No commits changed this line.")
		return
	}
	items := make([]popupItem, len(res.entries))
	for i, e := range res.entries {
		items[i] = popupItem{Label: e.Subject, Detail: e.Short + " · " + e.Author + " · " + e.When, Data: e.Hash}
	}
	w, h := a.page.Size()
	const width = 520
	a.showPopup(popupSpec{
		Label:   "History of line " + strconv.Itoa(res.line),
		AnchorX: max(0, (w-a.zx(width))/2), AnchorTop: h / 4, AnchorBottom: h / 4,
		Width: width,
		Caret: lineHistoryCaretTag,
		Items: items,
		OnSelect: func(item popupItem, _ int) {
			if hash, ok := item.Data.(string); ok {
				a.openTimelineCommit(context.Background(), hash)
			}
		},
	})
}

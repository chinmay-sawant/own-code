package app

import (
	"context"
	"strings"
	"time"
)

// Sidebar sections under the Explorer tree: Outline lists the active file's
// symbols (rows jump to the line), Timeline lists the commits that touched the
// active file (rows open that commit's diff in Source Control). Both start
// collapsed. They sit below the tree and take their height from it.

const (
	sectionHeadH    = 24
	sectionRowH     = 22
	sectionMaxRows  = 7
	timelineLimit   = 30
	timelineTTL     = 30 * time.Second
	timelineTimeout = 4 * time.Second
)

// timelineEntry is one commit of the active file.
type timelineEntry struct {
	Hash    string
	Short   string
	Subject string
	Author  string
	When    string
}

type timelineFile struct {
	entries []timelineEntry
	err     string
	at      time.Time
	loading bool
}

type timelineResult struct {
	path    string
	entries []timelineEntry
	err     string
}

// sideSectionState holds the section toggles and the Timeline cache.
type sideSectionState struct {
	outlineOpen  bool
	timelineOpen bool
	timeline     map[string]*timelineFile
	results      chan timelineResult
}

type sideOutlineRow struct {
	Name   string
	Kind   string
	Line   int
	Indent int
}

type sideTimelineRow struct {
	Hash    string
	Short   string
	Subject string
	Meta    string
}

// sideSectionsView is what the sidebar template reads.
type sideSectionsView struct {
	Show          bool
	OutlineOpen   bool
	TimelineOpen  bool
	OutlineCount  int
	Outline       []sideOutlineRow
	OutlineMore   int
	OutlineNote   string
	TimelineCount int
	Timeline      []sideTimelineRow
	TimelineMore  int
	TimelineNote  string
}

// sideSectionsOn reports whether the sections draw: a real file is open in
// the explorer view.
func (a *App) sideSectionsOn() bool {
	return a.mode == "explorer" && a.ws != nil && a.activeDocPath() != ""
}

// toggleSideSection flips one section. Opening Timeline starts its load.
func (a *App) toggleSideSection(name string) {
	switch name {
	case "outline":
		a.sideSec.outlineOpen = !a.sideSec.outlineOpen
	case "timeline":
		a.sideSec.timelineOpen = !a.sideSec.timelineOpen
	default:
		return
	}

	a.clampTreeOffset(countTreeOpen(a.ws.Tree, a.folders)+a.explorerEditRows(), a.treeVisibleRows())
	a.refresh()
}

// sectionBodyRows is how many rows an open section reserves (at least one,
// for its empty note).
func sectionBodyRows(n int) int {
	return min(max(n, 1), sectionMaxRows+1)
}

// sideSectionsH is the height the sections take below the tree.
func (a *App) sideSectionsH() int {
	if !a.sideSectionsOn() {
		return 0
	}

	h := 2 * a.zx(sectionHeadH)

	if a.sideSec.outlineOpen {
		h += sectionBodyRows(a.outlineRowCount()) * a.zx(sectionRowH)
	}

	if a.sideSec.timelineOpen {
		h += sectionBodyRows(a.timelineRowCount()) * a.zx(sectionRowH)
	}

	return h
}

func (a *App) outlineRowCount() int {
	if doc := a.activeDoc(); doc != nil {
		return len(doc.Outline)
	}

	return 0
}

func (a *App) timelineRowCount() int {
	if t := a.sideSec.timeline[a.activeDocPath()]; t != nil {
		return len(t.entries)
	}

	return 0
}

// fillSideSections publishes the sections and, when Timeline is open, makes
// sure its commits are loading or fresh.
func (a *App) fillSideSections(v *View) {
	if !a.sideSectionsOn() {
		return
	}

	v.SideSecs = sideSectionsView{Show: true, OutlineOpen: a.sideSec.outlineOpen, TimelineOpen: a.sideSec.timelineOpen}
	sv := &v.SideSecs

	if doc := a.activeDoc(); doc != nil {
		sv.OutlineCount = len(doc.Outline)

		if a.sideSec.outlineOpen {
			for i, row := range doc.Outline {
				if i >= sectionMaxRows {
					sv.OutlineMore = len(doc.Outline) - sectionMaxRows

					break
				}

				sv.Outline = append(sv.Outline, sideOutlineRow{Name: row.Name, Kind: row.Kind, Line: row.Line, Indent: 6 + row.Depth*8})
			}

			if len(doc.Outline) == 0 {
				sv.OutlineNote = "No symbols in this file"
			}
		}
	}

	path := a.activeDocPath()

	if a.sideSec.timelineOpen {
		t := a.ensureTimeline(path)

		switch {
		case t == nil:
			sv.TimelineNote = "Timeline needs a git workspace"
		case t.err != "":
			sv.TimelineNote = t.err
		case t.loading && len(t.entries) == 0:
			sv.TimelineNote = "Loading…"
		case len(t.entries) == 0:
			sv.TimelineNote = "No commits touch this file"
		}

		if t != nil {
			sv.TimelineCount = len(t.entries)

			for i, e := range t.entries {
				if i >= sectionMaxRows {
					sv.TimelineMore = len(t.entries) - sectionMaxRows

					break
				}

				sv.Timeline = append(sv.Timeline, sideTimelineRow{Hash: e.Hash, Short: e.Short, Subject: e.Subject, Meta: e.Author + " · " + e.When})
			}
		}
	} else if t := a.sideSec.timeline[path]; t != nil {
		sv.TimelineCount = len(t.entries)
	}
}

// ensureTimeline returns the cached Timeline of path and starts a reload when
// it is missing or older than the TTL. It never blocks.
func (a *App) ensureTimeline(path string) *timelineFile {
	if a.ws == nil || a.ws.Sample || a.ws.Root == "" || path == "" {
		return nil
	}

	if a.sideSec.timeline == nil {
		a.sideSec.timeline = map[string]*timelineFile{}
	}

	if a.sideSec.results == nil {
		a.sideSec.results = make(chan timelineResult, 8)
	}

	t := a.sideSec.timeline[path]
	if t == nil {
		t = &timelineFile{}
		a.sideSec.timeline[path] = t
	}

	if !t.loading && (t.at.IsZero() || time.Since(t.at) > timelineTTL) {
		t.loading = true
		root, rel := a.ws.Root, path
		if a.ws.composite() {
			repo, _ := findRepo(a.ws, path)
			root, rel = repo.dir, relToRepo(a.ws, repo.dir, path)
		}

		go loadTimeline(root, rel, path, a.sideSec.results)
	}

	return t
}

// loadTimeline reads the file's commit list off the UI loop.
func loadTimeline(root, rel, path string, out chan<- timelineResult) {
	ctx, cancel := context.WithTimeout(context.Background(), timelineTimeout)
	defer cancel()

	raw, err := gitBytes(ctx, root, "log", "--follow", "-n", "30", "--date=relative",
		"--format=%H%x00%h%x00%s%x00%an%x00%ar", "--", rel)

	res := timelineResult{path: path}

	if err != nil {
		res.err = "Not a git file or no history"
	} else {
		res.entries = parseTimeline(string(raw))
	}

	select {
	case out <- res:
	default:
	}
}

// parseTimeline reads the NUL-separated log output.
func parseTimeline(raw string) []timelineEntry {
	var out []timelineEntry

	for _, line := range strings.Split(raw, "\n") {
		f := strings.Split(line, "\x00")
		if len(f) < 5 || f[0] == "" {
			continue
		}

		out = append(out, timelineEntry{Hash: f[0], Short: f[1], Subject: f[2], Author: f[3], When: f[4]})
	}

	return out
}

// pollTimeline drains finished loads on the page loop.
func (a *App) pollTimeline(ctx context.Context) bool {
	if a.sideSec.results == nil {
		return false
	}

	changed := false

	for {
		select {
		case res := <-a.sideSec.results:
			t := a.sideSec.timeline[res.path]
			if t == nil {
				continue
			}

			t.loading, t.at = false, time.Now()
			t.entries, t.err = res.entries, res.err
			changed = true
		default:
			if changed && a.sideSec.timelineOpen {
				a.refresh()

				if a.page != nil {
					_ = a.page.Redraw(ctx)
				}
			}

			return changed
		}
	}
}

// invalidateTimeline drops the cached commits of one path (or all) so the next
// frame reloads them after a save, commit or amend.
func (a *App) invalidateTimeline(path string) {
	if path == "" {
		a.sideSec.timeline = nil

		return
	}

	delete(a.sideSec.timeline, path)
}

// openTimelineCommit shows one commit's diff in Source Control.
func (a *App) openTimelineCommit(ctx context.Context, hash string) {
	if !validRefArg(hash) {
		return
	}

	if doc := a.activeDoc(); doc != nil && !a.useOwnerRepo(ctx, doc.Path) {
		return
	}

	a.compareRefs(ctx, hash+"^", hash)
	a.refresh()
}

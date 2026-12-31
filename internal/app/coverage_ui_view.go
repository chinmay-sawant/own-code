package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/coverage"
	"github.com/chinmay-sawant/ownframe"
)

// Coverage markers in the gutter and the summary panel of the Tests view.

const (
	coverageChromeH = 18 + 16 + 16 + 26 + 7 // title, meta, file, actions, padding
	coverageRowH    = 16
	coverageMaxRows = 5
)

type coverageView struct {
	Show, Busy, Hidden bool
	Report             bool // there is a report to act on
	Height             int
	Title, Meta, File  string
	Rows               []coverageRowView
}

type coverageRowView struct{ Label, Title, Value, Class string }

// coverageFile is the coverage that may be drawn over an open document: the
// report's, only while the shown source is the source that was covered.
func (a *App) coverageFile(doc *fileDoc) *coverage.File {
	c := &a.coverage
	report := c.tracker.Latest()
	if report == nil || c.hidden || doc == nil || doc.Lang != langGo || len(doc.Lines) == 0 ||
		doc.Truncated || a.isDirty(doc.Path) {
		return nil
	}
	f, stale := a.coverageEntry(doc.Path)
	if f == nil || stale {
		return nil
	}
	d, ok := c.docs[doc.Path]
	if !ok || d.first != &doc.Lines[0] || d.lines != len(doc.Lines) {
		d = coveredDoc{&doc.Lines[0], len(doc.Lines), coverage.DigestOf([]byte(docRawEditText(doc)))}
		if c.docs == nil {
			c.docs = map[string]coveredDoc{}
		}
		c.docs[doc.Path] = d
	}
	if d.digest != f.Digest {
		c.tracker.Invalidate(f.Root, f.Path)
		return nil
	}
	return f
}

// coverageEntry finds a workspace file in the selected report.
func (a *App) coverageEntry(path string) (*coverage.File, bool) {
	abs := testAbs(a.ws.Abs(path))
	for _, root := range a.testRoots() {
		if f, stale := a.coverage.tracker.File(root, abs); f != nil {
			return f, stale
		}
	}
	return nil, false
}

// decorateCoverage marks the visible rows that hold instrumented code.
func (a *App) decorateCoverage(doc *fileDoc, rows []codeRow) {
	f := a.coverageFile(doc)
	if f == nil {
		return
	}
	mode := a.coverage.tracker.Latest().Mode
	for i := range rows {
		line := f.Line(rows[i].Line + 1)
		if line.State == coverage.NotInstrumented {
			continue
		}
		var label string
		rows[i].Cov, label = coverageStateName(line.State)
		if rows[i].No == 0 {
			continue // a wrapped continuation row repeats no label
		}
		// Set mode records only whether a block ran.
		if mode != coverage.ModeSet {
			label += fmt.Sprintf(" · %d hits", line.Hits)
		}
		rows[i].CovHint = label
	}
}

// hoverCoverage shows a marker's label as a card while the pointer is on it:
// the window draws no title tooltips. It reports whether it handled the hover.
func (a *App) hoverCoverage(next ownframe.Box) bool {
	_, label, over := strings.Cut(next.ID, "|")
	over = over && strings.HasPrefix(next.ID, "covm-")
	var tip commitFloatView
	if over {
		tip = commitFloatView{
			Show: true, Left: int(next.X) + a.zx(12), Top: int(next.Y) + int(next.H),
			Width: a.zx(200), Lines: []string{label},
		}
	}
	if tip.Show == a.coverage.tip.Show && tip.Top == a.coverage.tip.Top && tip.Left == a.coverage.tip.Left {
		return over
	}
	a.coverage.tip = tip
	a.refresh()
	return over
}

func coverageStateName(s coverage.State) (class, label string) {
	switch s {
	case coverage.Covered:
		return "covered", "Covered"
	case coverage.Missed:
		return "missed", "Not covered"
	}
	return "mixed", "Partly covered"
}

func coverageValue(r coverage.Ratio) string {
	p, ok := r.Percent()
	if !ok {
		return "no statements"
	}
	return fmt.Sprintf("%.1f%% · %d/%d", p, r.Covered, r.Total)
}

// coverageViewState is the summary panel, at most maxHeight tall.
func (a *App) coverageViewState(maxHeight int) coverageView {
	c := &a.coverage
	report := c.tracker.Latest()
	busy := c.pending.Load() > 0
	problem := c.problem.Load()
	if report == nil && !busy && problem == nil {
		return coverageView{}
	}
	v := coverageView{Show: true, Busy: busy, Hidden: c.hidden, Report: report != nil, Title: "Coverage"}
	var rows []coverageRowView
	note := func(label, class string) {
		rows = append(rows, coverageRowView{Label: label, Title: label, Class: class})
	}
	if busy {
		v.Meta = "Collecting coverage…"
	}
	if problem != nil {
		note(*problem, "bad")
	}
	if report != nil {
		v.Title = "Coverage " + coverageValue(report.Total) + " statements"
		if !busy {
			parts := []string{string(report.Scope), report.Started.Format("15:04:05")}
			if len(report.Partial) > 0 {
				parts = append(parts, "partial")
			}
			if c.tracker.Stale() {
				parts = append(parts, "stale")
			}
			if c.hidden {
				parts = append(parts, "markers hidden")
			}
			v.Meta = strings.Join(parts, " · ")
		}
		v.File = a.coverageFileLine()
		for _, reason := range report.Partial {
			note("Partial: "+reason, "warn")
		}
		roots := a.testRoots()
		for _, p := range report.Packages {
			label := p.ImportPath
			if len(roots) > 1 {
				label = a.folderName(p.Root) + " · " + label
			}
			// The end of an import path tells packages apart.
			short := label
			if parts := strings.Split(label, "/"); len(parts) > 2 {
				short = "…/" + strings.Join(parts[len(parts)-2:], "/")
			}
			rows = append(rows, coverageRowView{Label: short, Title: label, Value: coverageValue(p.Total)})
		}
		for _, u := range report.Unresolved {
			note("Not counted: "+u.Name+": "+u.Reason, "warn")
		}
		if full := c.tracker.LastComplete(); full != nil && full != report {
			note("Last complete run "+full.Started.Format("15:04:05")+": "+coverageValue(full.Total), "")
		}
	}
	n := min(len(rows), coverageMaxRows, max(0, (maxHeight-a.zx(coverageChromeH))/a.zx(coverageRowH)))
	c.offset = max(0, min(c.offset, len(rows)-n))
	v.Rows = slices.Clone(rows[c.offset : c.offset+n])
	v.Height = a.zx(coverageChromeH) + n*a.zx(coverageRowH)
	return v
}

// coverageFileLine says what the report knows about the active file.
func (a *App) coverageFileLine() string {
	doc := a.activeDoc()
	if doc == nil || doc.Lang != langGo {
		return "Open a Go file to see its markers"
	}
	f, stale := a.coverageEntry(doc.Path)
	name := baseName(doc.Path)
	switch {
	case f == nil:
		return name + ": not instrumented"
	case stale || a.isDirty(doc.Path):
		return name + ": changed since the run"
	}
	return name + ": " + coverageValue(f.Total)
}

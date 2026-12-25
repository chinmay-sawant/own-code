package app

import (
	"fmt"
	"math"
	"strconv"
	"unicode/utf8"
)

// The crumbs rows are fitted in Go because the engine paints items that do not
// fit over each other. Widths are pixels at 100 percent zoom; rowWidth brings
// the pane to the same scale.
const (
	barPad  = 27 // .crumbs side padding, plus rounding slack
	barGap  = 8
	barFill = 22 // the spring with its gap, plus the .seg margin

	barPathPx  = 5.75 // 9.5px mono
	barLabelPx = 5.2  // 9px UI text
	barMetaPx  = 4.5  // digits and spaces, which run narrower

	barNameKeep    = 12 // name runes that optional items give way to
	barNameMin     = 4
	barSubjectKeep = 68 // about the 280px the subject had
)

// barHidden lists what a crumbs row leaves out. Tight drops the spring and
// the .seg margin.
type barHidden struct {
	Status, Lang, Meta, Note, Flag, Preview, Wrap, Blame, CopyPath, CopyFile bool
	Stats, Seg, Arrows, Edit, Refresh, Hash, Subject, CopyMessage, CopyID    bool
	Dirs, Tight, Path, Toggles                                               bool
}

// barItem is one entry of a row, listed in the order they give way.
type barItem struct {
	w     int     // width with its gap
	hide  *bool   // set when it is dropped; nil for an item that stays
	text  *string // a label that shortens before it drops
	per   float64 // text pixels per rune
	floor int     // non-zero: lowers what the file name keeps
	crumb bool    // part of the breadcrumbs, which share the name's room
}

func textW(s string, per float64) int {
	return int(math.Ceil(float64(utf8.RuneCountInString(s)) * per))
}

func shortenRunes(s string, keep int) string {
	if utf8.RuneCountInString(s) <= keep {
		return s
	}

	return string([]rune(s)[:max(1, keep-1)]) + "…"
}

// fitRow drops items until the row fits in room, zeroing their width, then
// shortens name into what is left.
func fitRow(room int, name *string, per float64, items []barItem) {
	want := min(utf8.RuneCountInString(*name), barNameKeep)
	used := barPad
	for _, it := range items {
		used += it.w
	}

	full := textW(*name, per)

	for i := range items {
		it := &items[i]
		// A folder or label gives way to the whole name, a button only to its
		// start.
		over := used + int(math.Ceil(float64(want)*per)) - room
		if it.text != nil || it.crumb {
			over = used + full - room
		}

		if over <= 0 {
			continue
		}

		switch {
		case it.floor > 0:
			want = min(want, it.floor)
		case it.text != nil && *it.text != "":
			old := textW(*it.text, it.per)
			keep := utf8.RuneCountInString(*it.text) - int(math.Ceil(float64(over)/it.per))
			if keep > barNameMin {
				*it.text = shortenRunes(*it.text, keep)
				shrunk := old - textW(*it.text, it.per)
				used -= shrunk
				it.w -= shrunk

				continue
			}

			*it.text = ""
			used -= it.w
			it.w = 0
			if it.hide != nil {
				*it.hide = true
			}
		case it.hide != nil:
			*it.hide = true
			used -= it.w
			it.w = 0
		}
	}

	*name = shortenRunes(*name, max(barNameMin, int(float64(room-used)/per)))
}

// textItem is a label that shortens, then drops. pad is its width besides the
// text.
func textItem(text *string, per float64, pad int, hide *bool) barItem {
	return barItem{w: textW(*text, per) + pad, hide: hide, text: text, per: per}
}

type diffBarInput struct {
	Name, Dir, Commit, Subject string
	Add, Del, Hunks            int
	CanEdit                    bool
}

type diffBarFit struct {
	Name, Dir, Subject string
	Hide               barHidden
}

// diffBar fits the diff header into width pixels at 100 percent. The order is
// hunk count, folder, Refresh, the commit's subject and buttons, Edit, +/-
// counts, status, Wrap; then the name shortens to its minimum, and
// Unified/Split and the arrows go only when nothing else is left.
func diffBar(width int, font float64, in diffBarInput) diffBarFit {
	f := diffBarFit{Name: in.Name, Dir: in.Dir, Subject: shortenRunes(in.Subject, barSubjectKeep)}
	h := &f.Hide
	path, label := barPathPx*font, barLabelPx*font
	button := func(s string) int { return textW(s, label) + 14 + barGap }

	hunks := strconv.Itoa(in.Hunks) + " hunks"
	stats := "+" + strconv.Itoa(in.Add) + "−" + strconv.Itoa(in.Del)
	items := []barItem{{w: textW(hunks, label) + barGap, hide: &h.Meta}}
	if in.Dir != "" {
		// The folder's slash and margin count with it.
		items = append(items, textItem(&f.Dir, path, textW("/", path)+5, nil))
	}

	items = append(items, barItem{w: button("Refresh"), hide: &h.Refresh})
	if in.Commit != "" {
		items = append(items,
			textItem(&f.Subject, label, barGap, &h.Subject),
			barItem{w: button("Copy message"), hide: &h.CopyMessage},
			barItem{w: button("Copy ID"), hide: &h.CopyID},
			barItem{w: textW(in.Commit, label) + 10 + barGap, hide: &h.Hash},
		)
	}

	if in.CanEdit {
		items = append(items, barItem{w: button("Edit"), hide: &h.Edit})
	}

	items = append(items,
		barItem{w: textW(stats, label) + 6 + barGap, hide: &h.Stats},
		barItem{w: 16 + barGap, hide: &h.Status},
		barItem{w: button("Wrap"), hide: &h.Wrap},
		barItem{w: barFill, hide: &h.Tight},
		barItem{floor: barNameMin},
		barItem{w: 80 + barGap, hide: &h.Seg},
		barItem{w: 2 * (28 + barGap), hide: &h.Arrows},
	)
	fitRow(width, &f.Name, path, items)

	return f
}

type fileBarInput struct {
	Name                           string
	Dirs, Symbols                  []string
	Lang, Note, Meta               string
	Preview, Wrap, Blame, Copy     bool
	Editing, Dirty, Find, ReadOnly bool
	Replace                        bool
}

type fileBarFit struct {
	Name string
	// Budget is the runes the breadcrumbs may use, separators included.
	Budget int
	Hide   barHidden
}

// Under these pane widths the find bar, alone or with the replace row, takes
// the whole header.
const (
	findPathW    = 420
	findReplaceW = 700
)

// fileBar fits a file view's header. The order is the line count, blame note,
// Copy file, Copy path, language, then the folders shorten; status, folders,
// Preview, Blame, Wrap.
func fileBar(width int, font float64, in fileBarInput) fileBarFit {
	f := fileBarFit{Name: in.Name}
	h := &f.Hide
	if in.Find && (width < findPathW || in.Replace && width < findReplaceW) {
		*h = barHidden{Status: true, Lang: true, Meta: true, Note: true, Path: true}
		// Both fields need room: the toggles and arrows have keys.
		h.Toggles = in.Replace && width < findPathW

		return f
	}
	path, label := barPathPx*font, barLabelPx*font
	button := func(s string) int { return textW(s, label) + 14 + barGap }
	// crumbRunes counts segments as fitCrumbNames does, each with its separator.
	crumbRunes := func(names []string, most int) (n int) {
		for _, s := range names {
			n += min(utf8.RuneCountInString(s), most) + 3
		}

		return n
	}
	pxOf := func(runes int) int { return int(math.Ceil(float64(runes) * path)) }

	all, least := crumbRunes(in.Dirs, math.MaxInt32), crumbRunes(in.Dirs, barNameMin)
	symbols := crumbRunes(in.Symbols, math.MaxInt32)

	var items []barItem
	add := func(on bool, w int, hide *bool) {
		if on {
			items = append(items, barItem{w: w, hide: hide})
		}
	}
	// crumbs adds a slice of the breadcrumbs' width.
	crumbs := func(runes int, hide *bool) {
		if runes > 0 {
			items = append(items, barItem{w: pxOf(runes), hide: hide, crumb: true})
		}
	}

	add(in.Meta != "", textW(in.Meta, barMetaPx*font)+barGap, &h.Meta)
	add(in.Note != "", textW(in.Note, label)+barGap, &h.Note)
	add(in.Copy, button("Copy file"), &h.CopyFile)
	add(in.Copy, button("Copy path"), &h.CopyPath)
	add(in.Lang != "", textW(in.Lang, label)+12+barGap, &h.Lang)
	crumbs(symbols, new(bool))
	crumbs(all-least, new(bool))
	add(true, 16+barGap, &h.Status)
	crumbs(least, &h.Dirs)
	add(in.Preview, button("Preview"), &h.Preview)
	add(in.Blame, button("Blame"), &h.Blame)
	add(in.Wrap, button("Wrap"), &h.Wrap)
	add(in.Dirty, textW("Changes made", label)+12+barGap, &h.Flag)
	// Fixed: the spring, Save and Done or the find bar, and the separator
	// after the file name.
	add(true, 4+barGap, nil)
	add(in.Editing, 48+barGap+button("Done"), nil)
	add(in.Find, 260, nil)
	crumbs(3, nil)
	items = append(items, barItem{floor: barNameMin})

	fitRow(width, &f.Name, path, items)

	room := width - barPad
	for _, it := range items {
		if !it.crumb {
			room -= it.w
		}
	}

	f.Budget = int(float64(room) / path)

	return f
}

// rowWidth is the part of a pane on screen, at 100 percent zoom.
func (a *App) rowWidth(left, width int) int {
	if a.page != nil {
		right, _ := a.page.Size()
		right -= a.agentDockWidth()
		if a.details {
			right -= a.zx(detailsWidth)
		}

		width = min(width, right-left)
	}

	return int(float64(width) / a.uiZoom())
}

// barFont scales the row's text for the chosen base font size.
func (a *App) barFont() float64 { return a.baseFontSize() / defaultFontSize }

func crumbNames(crumbs []breadcrumbSegment) (dirs, symbols []string) {
	for _, c := range crumbs {
		if c.Symbol {
			symbols = append(symbols, c.Name)
		} else {
			dirs = append(dirs, c.Name)
		}
	}

	// The last path segment is the file name.
	if len(dirs) > 0 {
		dirs = dirs[:len(dirs)-1]
	}

	return dirs, symbols
}

// firstFolder is the leading folder the breadcrumbs still show.
func firstFolder(crumbs []breadcrumbSegment) string {
	if dirs, _ := crumbNames(crumbs); len(dirs) > 0 {
		return dirs[0]
	}

	return ""
}

func metaText(img imageView, lines int, size string) string {
	if img.On {
		return fmt.Sprintf("%v · %v × %v · %v%% · %s", img.Format, img.NaturalW, img.NaturalH, img.Scale, size)
	}

	return fmt.Sprintf("%d lines · %s", lines, size)
}

// fitFileBar fits the first pane's file header.
func (a *App) fitFileBar(v *View, doc *fileDoc) {
	crumbs := a.crumbsWithSymbols(doc, 0)
	in := fileBarInput{
		Name: v.ActiveName, Lang: v.LangLabel, Meta: metaText(v.Image, v.LineCount, v.ByteSize),
		Preview: v.Previewable, Wrap: !v.Image.On, Blame: !v.Image.On, Copy: !v.Split,
	}
	in.Dirs, in.Symbols = crumbNames(crumbs)
	if !v.Image.On {
		in.Note = v.BlameNote
	}

	switch {
	case v.Editing:
		in.Meta = fmt.Sprintf("%d lines · Ctrl+S saves", v.LineCount)
		in.Editing, in.Dirty = true, v.EditDirty
		in.Wrap, in.Blame, in.Copy, in.Note = false, false, false, ""
	case v.FindFirst:
		in.Find, in.Replace, in.Meta, in.Note = true, v.ReplaceOpen, "", ""
		in.Preview, in.Wrap, in.Blame, in.Copy = false, false, false, false
	}

	bar := fileBar(a.rowWidth(v.PaneLeft, v.PaneWidth), a.barFont(), in)
	v.CrumbHide, v.ActiveNameShort = bar.Hide, bar.Name
	v.Crumbs = fitCrumbNames(crumbs, bar.Budget, bar.Name)
	v.ActiveDirShort = firstFolder(v.Crumbs)
}

// fitGroupBar fits another pane's header, which has no buttons.
func (a *App) fitGroupBar(s *secondaryView, doc *fileDoc) {
	in := fileBarInput{Name: s.ActiveName, Lang: s.LangLabel, Meta: metaText(s.Image, s.LineCount, s.ByteSize)}
	in.Dirs, in.Symbols = crumbNames(s.Crumbs)
	if !s.Image.On {
		in.Note = s.BlameNote
	}

	if s.Find {
		in.Find, in.Replace, in.Meta, in.Note = true, a.replaceOpen, "", ""
	}

	bar := fileBar(a.rowWidth(s.Left, s.Width), a.barFont(), in)
	s.Hide, s.ActiveNameShort = bar.Hide, bar.Name
	s.Crumbs = fitCrumbNames(s.Crumbs, bar.Budget, bar.Name)
	s.ActiveDirShort = firstFolder(s.Crumbs)
}

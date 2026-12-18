package app

import "context"

const editorScrollMinThumb = 24

type editorScrollView struct {
	Show        bool
	Top, Height int
}

type editorScrollDrag struct {
	active                      bool
	group, start, limit, travel int
	delta                       float64
	// last is the scroll offset applied by the previous move. Pointer
	// deltas arrive in page space, which already includes the scroll
	// change, so moveScrollDrag subtracts it back out.
	last int
}

func (a *App) editorScroll(group int) editorScrollView {
	track := a.bodyHeight()
	limit, offset := a.pageScrollLimit(), a.scrollY
	if a.split && a.mode == "explorer" {
		limit, offset = a.maxGroupScroll(group), a.scrollGroup[group]
	}
	if limit <= 0 || track <= 0 {
		return editorScrollView{}
	}
	height := max(a.zx(editorScrollMinThumb), track*track/(track+limit))
	height = min(height, track)
	top := (track - height) * min(max(offset, 0), limit) / limit
	return editorScrollView{Show: true, Top: top, Height: height}
}

func (a *App) scrollBounds(group int) (limit, offset int) {
	limit, offset = a.pageScrollLimit(), a.scrollY
	if a.split && a.mode == "explorer" {
		limit, offset = a.maxGroupScroll(group), a.scrollGroup[group]
	}

	return limit, offset
}

func (a *App) moveScrollDrag(ctx context.Context, d *editorScrollDrag, dy float64) error {
	if a.split && a.mode == "explorer" {
		d.delta += dy
		target := d.start + int(d.delta*float64(d.limit)/float64(d.travel))
		a.scrollGroupTo(d.group, target)

		return a.page.Redraw(ctx)
	}

	// dy is measured in page space: it grows by whatever scroll the
	// previous move applied, which would feed back and run away to the
	// scroll limit within a few frames. Recover the physical pointer
	// delta by removing the offset change since the last move. Split
	// panes never move the shell page scroll, so they need no cancelling.
	_, cur := a.scrollBounds(d.group)
	d.delta += dy - float64(cur-d.last)
	d.last = cur
	target := d.start + int(d.delta*float64(d.limit)/float64(d.travel))

	// Single-pane drags patch in place like the wheel path: a full rebuild
	// per pointer move drops frames and bursts even small drags.
	return a.scrollToPatched(ctx, target)
}

func (a *App) startEditorScrollDrag(group int) bool {
	bar := a.editorScroll(group)
	limit, offset := a.scrollBounds(group)
	travel := a.bodyHeight() - bar.Height
	if !bar.Show || travel <= 0 {
		return false
	}
	a.editorDrag = editorScrollDrag{active: true, group: group, start: offset, limit: limit, travel: travel, last: offset}
	return true
}

func (a *App) moveEditorScrollDrag(ctx context.Context, dy float64) error {
	return a.moveScrollDrag(ctx, &a.editorDrag, dy)
}

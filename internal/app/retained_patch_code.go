package app

import (
	"bytes"
	"context"
	"os"
	"reflect"
	"strconv"

	"github.com/chinmay-sawant/ownframe"
)

// scrollPatchOn gates the in-place scroll patch. OWNCODE_SCROLL_PATCH=0 turns
// it off so a build can be compared against the full redraw path.
var scrollPatchOn = os.Getenv("OWNCODE_SCROLL_PATCH") != "0"

// publishView hands the current view to the page. The page renders it on the
// next Redraw, so until its render generation moves the retained tree still
// shows an older view and a patch built against a.view would land on stale
// markup (and a callback that answered "no change" would stop the redraw).
func (a *App) publishView() {
	a.page.SetData(&a.view)
	a.viewGen = a.page.Probe().Generation()
	a.viewUnrendered = true
}

// treeShowsView reports that the page has rendered since the last publishView,
// so the retained tree matches a.view and can be patched.
func (a *App) treeShowsView() bool {
	if !a.viewUnrendered {
		return true
	}

	if a.page.Probe().Generation() == a.viewGen {
		return false
	}

	a.viewUnrendered = false

	return true
}

// renderCodeRowsHTML is the markup inside #code-rows. It runs the same
// generated template function the page uses ({{define "code-rows"}} in
// editor.html), so a patched frame and a full frame cannot disagree.
func renderCodeRowsHTML(v *View) string {
	var b bytes.Buffer
	b.Grow(len(v.Rows) * 1200)
	renderRenderAppBodySub_CodeRows(&b, v)

	return b.String()
}

// plainCodeRows reports that the editor body is the plain file-row track
// (#code-rows) rather than the diff, merge, welcome, empty, image, edit, or
// preview body.
func plainCodeRows(v *View) bool {
	return v.Mode != "merge" && v.Mode != "changes" &&
		!v.Welcome && !v.Empty && !v.Image.On && !v.Editing && !v.Preview
}

// canPatchCodeScroll reports that next differs from prev only in what a scroll
// step changes inside the plain file view: the visible rows, the track offset,
// and the editor scrollbar thumb position. Any other difference (a pinned
// header, a blame or inlay overlay, the minimap, a find bar, the theme, a
// different file) returns false so the caller does a full refresh.
func canPatchCodeScroll(prev, next *View) bool {
	if !plainCodeRows(prev) || !plainCodeRows(next) || prev.Modal || next.Modal {
		return false
	}

	if len(prev.BlameInlineRows) != 0 || len(next.BlameInlineRows) != 0 ||
		prev.Minimap.Show || next.Minimap.Show {
		return false
	}

	if !reflect.DeepEqual(prev.Sticky, next.Sticky) {
		return false
	}

	if prev.EditorScroll.Show != next.EditorScroll.Show || prev.EditorScroll.Height != next.EditorScroll.Height {
		return false
	}

	// The changed-files navigator follows the scroll position. It patches
	// in place while it stays open; opening or closing it is structural.
	if prev.FileNav.Open != next.FileNav.Open {
		return false
	}

	a, b := *prev, *next
	for _, v := range []*View{&a, &b} {
		v.Rows = nil
		v.TrackTop = 0
		v.EditorScroll = editorScrollView{}
		v.FileNav = fileNavView{}
	}

	return reflect.DeepEqual(a, b)
}

// patchCodeScroll publishes a scroll step by replacing only the visible rows,
// the track offset, and the scrollbar thumb in the retained tree, instead of
// re-executing the page. It returns false, leaving the page untouched, when
// the change is not a pure scroll step or ownframe refuses the patch.
func (a *App) patchCodeScroll(prev, next *View) bool {
	if !scrollPatchOn || a.page == nil || !a.treeShowsView() || !canPatchCodeScroll(prev, next) {
		return false
	}

	rows := renderCodeRowsHTML(next)
	edits := []ownframe.ElementEdit{
		{InnerHTML: &rows},
		{Attribute: "style", Value: "top:" + strconv.Itoa(next.TrackTop) + "px"},
	}
	patches := []ownframe.ElementPatch{{ID: "code-rows", Edits: edits}}

	if prev.EditorScroll != next.EditorScroll && next.EditorScroll.Show {
		style := "top:" + strconv.Itoa(next.EditorScroll.Top) + "px;height:" + strconv.Itoa(next.EditorScroll.Height) + "px"
		patches = append(patches, ownframe.ElementPatch{
			ID:    "editor-scroll-thumb",
			Edits: []ownframe.ElementEdit{{Attribute: "style", Value: style}},
		})
	}

	if next.FileNav.Open && prev.FileNav != next.FileNav {
		nav := renderFileNavInnerHTML(next.FileNav)
		patches = append(patches, ownframe.ElementPatch{
			ID:    "file-nav",
			Edits: []ownframe.ElementEdit{{InnerHTML: &nav}},
		})
	}

	return a.page.PatchElements(context.Background(), patches) == nil
}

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
// viewRenderStamp combines Generation and Redraws so treeShowsView detects
// both full layouts (which bump Generation and Redraws) and Redraw calls that
// ownframe skipped as unchanged (which bump Redraws without bumping Generation).
func viewRenderStamp(p *ownframe.Page) uint64 {
	if p == nil {
		return 0
	}
	probe := p.Probe()
	return probe.Generation() ^ (probe.Stats().Redraws << 32)
}

func (a *App) publishView() {
	a.page.SetData(&a.view)
	a.viewGen = viewRenderStamp(a.page)
	a.viewUnrendered = true
}

// treeShowsView reports that the page has rendered since the last publishView,
// so the retained tree matches a.view and can be patched.
func (a *App) treeShowsView() bool {
	if !a.viewUnrendered {
		return true
	}

	if viewRenderStamp(a.page) == a.viewGen {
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

// renderCodeCrumbsHTML is the markup inside #crumb-path.
func renderCodeCrumbsHTML(v *View) string {
	var b bytes.Buffer
	if len(v.Crumbs) > 0 {
		b.Grow(len(v.Crumbs) * 180)
	}
	renderRenderAppBodySub_CodeCrumbs(&b, v)

	return b.String()
}

// renderCodeStickyHTML is the markup inside #code-sticky-host.
func renderCodeStickyHTML(v *View) string {
	var b bytes.Buffer
	if len(v.Sticky) > 0 {
		b.Grow(len(v.Sticky) * 320)
	}
	renderRenderAppBodySub_CodeSticky(&b, v)

	return b.String()
}

// renderCodeInlaysHTML is the markup inside #code-inlays.
func renderCodeInlaysHTML(v *View) string {
	var b bytes.Buffer
	if len(v.BlameInlineRows) > 0 {
		b.Grow(len(v.BlameInlineRows) * 180)
	}
	renderRenderAppBodySub_CodeInlays(&b, v)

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
// the pinned sticky headers, inline blame/inlay overlays, the minimap viewport
// thumb, the editor scrollbar thumb position, and the open changed-files
// navigator. Any other difference (find bar, modal, theme, different file,
// minimap toggle/resize) returns false so the caller does a full refresh.
func canPatchCodeScroll(prev, next *View) bool {
	if !plainCodeRows(prev) || !plainCodeRows(next) || prev.Modal || next.Modal {
		return false
	}

	if prev.Minimap.Show != next.Minimap.Show {
		return false
	}
	if prev.FindOpen != next.FindOpen {
		return false
	}
	if next.FindOpen && !reflect.DeepEqual(prev.Crumbs, next.Crumbs) {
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
		v.Sticky = nil
		v.Crumbs = nil
		v.BlameInlineRows = nil
		v.Minimap.ThumbTop = 0
		v.Minimap.ThumbH = 0
		v.EditorScroll = editorScrollView{}
		v.FileNav = fileNavView{}
	}

	return reflect.DeepEqual(a, b)
}

// patchCodeScroll publishes a scroll step by replacing only the visible rows,
// the track offset, sticky headers, inline inlays, minimap thumb, and scrollbar
// thumb in the retained tree, instead of re-executing the page. It returns
// false, leaving the page untouched, when the change is not a pure scroll step
// or ownframe refuses the patch.
func (a *App) patchCodeScroll(prev, next *View) bool {
	return a.patchCodeScrollErr(prev, next) == nil
}

func (a *App) patchCodeScrollErr(prev, next *View) error {
	if !scrollPatchOn || a.page == nil || !a.treeShowsView() || !canPatchCodeScroll(prev, next) {
		return ownframe.ErrPatchRefused
	}

	rows := renderCodeRowsHTML(next)
	edits := []ownframe.ElementEdit{
		{InnerHTML: &rows},
		{Attribute: "style", Value: "top:" + strconv.Itoa(next.TrackTop) + "px"},
	}
	patches := []ownframe.ElementPatch{{ID: "code-rows", Edits: edits}}

	if !reflect.DeepEqual(prev.Sticky, next.Sticky) {
		sticky := renderCodeStickyHTML(next)
		style := ""
		if len(next.Sticky) == 0 {
			style = "border-bottom:0;box-shadow:none"
		}
		patches = append(patches, ownframe.ElementPatch{
			ID: "code-sticky",
			Edits: []ownframe.ElementEdit{
				{InnerHTML: &sticky},
				{Attribute: "style", Value: style},
			},
		})
	}

	if !reflect.DeepEqual(prev.Crumbs, next.Crumbs) {
		crumbs := renderCodeCrumbsHTML(next)
		patches = append(patches, ownframe.ElementPatch{
			ID:    "crumbs",
			Edits: []ownframe.ElementEdit{{InnerHTML: &crumbs}},
		})
	}

	if !reflect.DeepEqual(prev.BlameInlineRows, next.BlameInlineRows) {
		inlays := renderCodeInlaysHTML(next)
		patches = append(patches, ownframe.ElementPatch{
			ID:    "code-inlays",
			Edits: []ownframe.ElementEdit{{InnerHTML: &inlays}},
		})
	}

	if next.Minimap.Show && (prev.Minimap.ThumbTop != next.Minimap.ThumbTop || prev.Minimap.ThumbH != next.Minimap.ThumbH) {
		style := "top:" + strconv.Itoa(next.Minimap.ThumbTop) + "px;height:" + strconv.Itoa(next.Minimap.ThumbH) + "px"
		patches = append(patches, ownframe.ElementPatch{
			ID:    "minimap-view",
			Edits: []ownframe.ElementEdit{{Attribute: "style", Value: style}},
		})
	}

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

	return a.page.PatchElements(context.Background(), patches)
}

// canPatchDiffScroll reports that next differs from prev only in what a pure
// scroll step changes in diff mode (mode == "changes" with files): the visible
// diff rows, the track top offset, the editor scrollbar thumb position, and
// the open changed-files navigator.
func canPatchDiffScroll(prev, next *View) bool {
	if prev.Mode != "changes" || next.Mode != "changes" || prev.Modal || next.Modal {
		return false
	}
	if !prev.Diff.HasFiles || !next.Diff.HasFiles || prev.Diff.Split != next.Diff.Split {
		return false
	}
	if prev.EditorScroll.Show != next.EditorScroll.Show || prev.EditorScroll.Height != next.EditorScroll.Height {
		return false
	}
	if prev.FileNav.Open != next.FileNav.Open {
		return false
	}

	a, b := *prev, *next
	for _, v := range []*View{&a, &b} {
		v.Diff.Rows = nil
		v.Diff.TrackTop = 0
		v.EditorScroll = editorScrollView{}
		v.FileNav = fileNavView{}
	}

	return reflect.DeepEqual(a, b)
}

// patchDiffScroll publishes a diff-mode scroll step by patching #diff-rows,
// #diff-track top offset, the scrollbar thumb, and #file-nav in place.
func (a *App) patchDiffScroll(prev, next *View) bool {
	if !scrollPatchOn || a.page == nil || !a.treeShowsView() || !canPatchDiffScroll(prev, next) {
		return false
	}

	rows := renderDiffRowsHTML(*next)
	patches := []ownframe.ElementPatch{{
		ID:    "diff-rows",
		Edits: []ownframe.ElementEdit{{InnerHTML: &rows}},
	}}

	if prev.Diff.TrackTop != next.Diff.TrackTop {
		patches = append(patches, ownframe.ElementPatch{
			ID:    "diff-track",
			Edits: []ownframe.ElementEdit{{Attribute: "style", Value: "top:" + strconv.Itoa(next.Diff.TrackTop) + "px"}},
		})
	}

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

// scrollToPatched moves the single-pane scroll offset to y and patches the
// visible rows, sticky headers, crumbs, inlays, minimap thumb, and scrollbar
// thumb in place when eligible, falling back to a full refresh and Redraw
// otherwise.
func (a *App) scrollToPatched(ctx context.Context, y int) error {
	target := a.clampScroll(y)
	if !a.treeShowsView() {
		a.scrollTo(target)
		return a.page.Redraw(ctx)
	}
	if target == a.scrollY {
		return nil
	}

	cols := 0
	if a.wrapNow() {
		cols = a.codeCols()
	}

	if a.sameRowScroll(target, a.viewportH, cols) {
		a.setScrollY(target)
		a.persistSession()
		return nil
	}

	prev := a.view
	a.setScrollY(target)
	a.viewportCols = cols
	next := a.buildView()

	if a.patchCodeScroll(&prev, &next) || a.patchDiffScroll(&prev, &next) {
		a.view = next
		a.persistSession()
		return nil
	}

	a.view = next
	a.publishPreviewImages()
	a.publishView()
	a.persistSession()
	return a.page.Redraw(ctx)
}

// renderTreeRowsHTML is the markup inside #tree-rows.
func renderTreeRowsHTML(v *View) string {
	var b bytes.Buffer
	renderRenderAppBodySub_TreeRows(&b, v)

	return b.String()
}

// renderTreeStickyHTML is the markup inside #tree-sticky-host.
func renderTreeStickyHTML(v *View) string {
	var b bytes.Buffer
	renderRenderAppBodySub_TreeSticky(&b, v)

	return b.String()
}

// renderTreeThumbHTML is the markup inside #tree-thumb.
func renderTreeThumbHTML(v *View) string {
	var b bytes.Buffer
	renderRenderAppBodySub_TreeThumb(&b, v)

	return b.String()
}

// canPatchTreeScroll reports that next differs from prev only in what an
// explorer scroll step changes.
func canPatchTreeScroll(prev, next *View) bool {
	p, n := *prev, *next
	for _, v := range []*View{&p, &n} {
		v.Tree, v.StickyTree = nil, nil
		v.TreeStart, v.TreeVisible = 0, 0
		v.TreeTrackH, v.TreeThumbTop, v.TreeThumbH = 0, 0, 0
	}

	return prev.Mode == "explorer" && reflect.DeepEqual(p, n)
}

// showTreeScroll draws a new explorer offset. It replaces only the file list,
// so the editor and the side panels are not laid out again; anything else
// that changed redraws the page.
func (a *App) showTreeScroll(ctx context.Context) error {
	next := a.buildView()
	if scrollPatchOn && a.treeShowsView() && canPatchTreeScroll(&a.view, &next) {
		rows := renderTreeRowsHTML(&next)
		patches := []ownframe.ElementPatch{{ID: "tree-rows", Edits: []ownframe.ElementEdit{{InnerHTML: &rows}}}}
		if !reflect.DeepEqual(a.view.StickyTree, next.StickyTree) {
			sticky := renderTreeStickyHTML(&next)
			patches = append(patches, ownframe.ElementPatch{
				ID:    "tree-sticky-host",
				Edits: []ownframe.ElementEdit{{InnerHTML: &sticky}},
			})
		}
		if next.TreeScroll {
			style := "top:" + strconv.Itoa(next.TreeThumbTop) + "px;height:" + strconv.Itoa(next.TreeThumbH) + "px"
			edits := []ownframe.ElementEdit{{Attribute: "style", Value: style}}
			// The pinned rows take height from the list, which resizes the bar.
			if a.view.TreeThumbH != next.TreeThumbH {
				svg := renderTreeThumbHTML(&next)
				edits = append(edits, ownframe.ElementEdit{InnerHTML: &svg})
			}
			patches = append(patches, ownframe.ElementPatch{ID: "tree-thumb", Edits: edits})
			if a.view.TreeTrackH != next.TreeTrackH {
				patches = append(patches, ownframe.ElementPatch{
					ID:    "tree-scroll",
					Edits: []ownframe.ElementEdit{{Attribute: "style", Value: "height:" + strconv.Itoa(next.TreeTrackH) + "px"}},
				})
			}
		}
		if a.page.PatchElements(ctx, patches) == nil {
			a.view = next
			a.persistSession()

			return nil
		}
	}

	a.view = next
	a.publishPreviewImages()
	a.publishView()
	a.persistSession()

	return a.page.Redraw(ctx)
}

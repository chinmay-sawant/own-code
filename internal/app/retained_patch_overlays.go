package app

import (
	"context"
	"reflect"
	"strconv"

	"github.com/chinmay-sawant/ownframe"
)

func findBoolAttr(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func findToggleButtonEdits(id string, on bool) []ownframe.ElementEdit {
	cls := ownframe.ElementEdit{ID: id, RemoveClass: "on"}
	if on {
		cls = ownframe.ElementEdit{ID: id, AddClass: "on"}
	}
	return []ownframe.ElementEdit{
		cls,
		{ID: id, Attribute: "aria-pressed", Value: findBoolAttr(on)},
	}
}

// canPatchFindBar reports that next differs from prev only in find-bar query,
// match counts/toggles/error (without #find-error appearing or disappearing),
// highlighted code rows, and optional plain-file scroll state while keeping
// the find bar open in the same mode and #crumbs unchanged.
func canPatchFindBar(prev, next *View) bool {
	if !prev.FindOpen || !next.FindOpen {
		return false
	}
	if prev.Editing || next.Editing || prev.Modal || next.Modal {
		return false
	}
	if prev.ReplaceOpen != next.ReplaceOpen {
		return false
	}
	// #find-error is conditional in editor.html and toggles disabled on
	// #replace-one / #replace-all; fall back to a full refresh when it
	// appears or disappears.
	if next.ReplaceOpen && (prev.FindError == "") != (next.FindError == "") {
		return false
	}
	if prev.Split || next.Split {
		return false
	}
	// #crumbs contains #findbar; patching #crumbs would replace #find.
	if !reflect.DeepEqual(prev.Crumbs, next.Crumbs) {
		return false
	}

	plain := plainCodeRows(prev) && plainCodeRows(next)
	if !plain {
		if prev.TrackTop != next.TrackTop ||
			!reflect.DeepEqual(prev.Rows, next.Rows) ||
			!reflect.DeepEqual(prev.Sticky, next.Sticky) ||
			!reflect.DeepEqual(prev.BlameInlineRows, next.BlameInlineRows) ||
			prev.Minimap.ThumbTop != next.Minimap.ThumbTop ||
			prev.Minimap.ThumbH != next.Minimap.ThumbH ||
			prev.EditorScroll != next.EditorScroll ||
			prev.FileNav != next.FileNav {
			return false
		}
	}

	if prev.Minimap.Show != next.Minimap.Show {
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
		v.FindQuery = ""
		v.FindCurrent = 0
		v.FindTotal = 0
		v.FindCase = false
		v.ReplaceRegex = false
		v.ReplaceWholeWord = false
		v.FindError = ""
		v.Rows = nil
		v.TrackTop = 0
		v.Sticky = nil
		v.BlameInlineRows = nil
		v.Minimap.ThumbTop = 0
		v.Minimap.ThumbH = 0
		v.EditorScroll = editorScrollView{}
		v.FileNav = fileNavView{}
	}

	return reflect.DeepEqual(a, b)
}

// buildFindBarPatches constructs the retained element patches for an in-place
// find-bar update, including #code-rows and scroll chrome when needed.
func buildFindBarPatches(prev, next *View) []ownframe.ElementPatch {
	var patches []ownframe.ElementPatch

	flexChanged := prev.FindCurrent != next.FindCurrent ||
		prev.FindTotal != next.FindTotal ||
		(next.ReplaceOpen && prev.FindError != next.FindError)

	if flexChanged {
		var edits []ownframe.ElementEdit
		if prev.FindCurrent != next.FindCurrent || prev.FindTotal != next.FindTotal {
			countText := strconv.Itoa(next.FindCurrent) + "/" + strconv.Itoa(next.FindTotal)
			edits = append(edits, ownframe.ElementEdit{ID: "find-count", Text: &countText})
		}
		if prev.FindCase != next.FindCase {
			edits = append(edits, findToggleButtonEdits("find-case", next.FindCase)...)
		}
		if prev.ReplaceRegex != next.ReplaceRegex {
			edits = append(edits, findToggleButtonEdits("find-regex", next.ReplaceRegex)...)
		}
		if prev.ReplaceWholeWord != next.ReplaceWholeWord {
			edits = append(edits, findToggleButtonEdits("find-word", next.ReplaceWholeWord)...)
		}
		if next.ReplaceOpen && prev.FindError != next.FindError {
			errText := next.FindError
			edits = append(edits, ownframe.ElementEdit{ID: "find-error", Text: &errText})
		}
		if len(edits) > 0 {
			patches = append(patches, ownframe.ElementPatch{ID: "findbar", Edits: edits})
		}
	} else {
		if prev.FindCase != next.FindCase {
			patches = append(patches, ownframe.ElementPatch{
				ID:    "find-case",
				Edits: findToggleButtonEdits("find-case", next.FindCase),
			})
		}
		if prev.ReplaceRegex != next.ReplaceRegex {
			patches = append(patches, ownframe.ElementPatch{
				ID:    "find-regex",
				Edits: findToggleButtonEdits("find-regex", next.ReplaceRegex),
			})
		}
		if prev.ReplaceWholeWord != next.ReplaceWholeWord {
			patches = append(patches, ownframe.ElementPatch{
				ID:    "find-word",
				Edits: findToggleButtonEdits("find-word", next.ReplaceWholeWord),
			})
		}
	}

	if !plainCodeRows(prev) || !plainCodeRows(next) {
		return patches
	}

	rowsChanged := !reflect.DeepEqual(prev.Rows, next.Rows)
	topChanged := prev.TrackTop != next.TrackTop
	if rowsChanged || topChanged {
		edits := make([]ownframe.ElementEdit, 0, 2)
		if rowsChanged {
			rows := renderCodeRowsHTML(next)
			edits = append(edits, ownframe.ElementEdit{InnerHTML: &rows})
		}
		if topChanged {
			edits = append(edits, ownframe.ElementEdit{
				Attribute: "style",
				Value:     "top:" + strconv.Itoa(next.TrackTop) + "px",
			})
		}
		patches = append(patches, ownframe.ElementPatch{ID: "code-rows", Edits: edits})
	}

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

	return patches
}

// patchFindBar updates the open find bar and matching code highlights in place
// via PatchElements. Returns false so the caller falls back cleanly to a full
// refresh and Redraw when the tree is unrendered or structure changed.
func (a *App) patchFindBar(ctx context.Context, prev, next *View) bool {
	if !scrollPatchOn || a.page == nil || !a.treeShowsView() || !canPatchFindBar(prev, next) {
		return false
	}

	patches := buildFindBarPatches(prev, next)
	if len(patches) == 0 {
		return true
	}

	return a.page.PatchElements(ctx, patches) == nil
}

// applyFindBarUpdate runs mutate, rebuilds View, and patches the open find bar
// in place when possible. When patching is refused, it publishes the rebuilt
// view and returns false so the caller runs a full Redraw.
func (a *App) applyFindBarUpdate(ctx context.Context, mutate func()) bool {
	prev := a.view
	mutate()
	next := a.buildView()
	if a.patchFindBar(ctx, &prev, &next) {
		a.view = next
		a.persistSession()
		return true
	}

	a.view = next
	a.publishPreviewImages()
	a.publishView()
	a.persistSession()
	return false
}

// patchFindQuery updates the in-file find query and patches the open find bar
// in place when possible, falling back to refresh + Redraw on structural changes.
func (a *App) patchFindQuery(ctx context.Context, query string) bool {
	query = clampFieldLen(query)
	if query == a.findQuery {
		return true
	}

	return a.applyFindBarUpdate(ctx, func() {
		a.findQuery = query
		a.reindexFind()
	})
}

// patchFindStep advances the current match by delta and patches the find bar
// and visible highlights in place when possible.
func (a *App) patchFindStep(ctx context.Context, delta int) bool {
	if len(a.findHits) == 0 {
		if a.view.FindCurrent == 0 && a.view.FindTotal == 0 {
			return true
		}
		return a.applyFindBarUpdate(ctx, func() {})
	}

	return a.applyFindBarUpdate(ctx, func() {
		a.findIndex = (a.findIndex + delta + len(a.findHits)) % len(a.findHits)
		hit := a.findHits[a.findIndex]
		a.setScrollToSourceLine(hit.Line)
	})
}

// canPatchTerminalScroll reports that scrolling the terminal output leaves
// the scroll buttons, #term-tail button presence, and surrounding chrome
// identical so only #term-body needs updating.
func canPatchTerminalScroll(prev, next terminalView) bool {
	if !prev.Open || !next.Open {
		return false
	}
	if prev.Focus != next.Focus || prev.Running != next.Running ||
		prev.Note != next.Note || prev.Shell != next.Shell ||
		(prev.MaxScroll > 0) != (next.MaxScroll > 0) ||
		(prev.Scroll == 0) != (next.Scroll == 0) ||
		(prev.Scroll >= prev.MaxScroll) != (next.Scroll >= next.MaxScroll) {
		return false
	}
	if len(prev.Sessions) == 0 || !sameTerminalSessions(prev.Sessions, next.Sessions) {
		return false
	}
	return true
}

// scrollTerminalPatched moves the terminal scroll offset and patches #term-body
// in place when the scroll controls and footer do not change.
func (a *App) scrollTerminalPatched(ctx context.Context, delta int) error {
	nextScroll := terminalScrollBy(a.termScroll, a.terminalMaxScroll(), delta)
	if nextScroll == a.termScroll {
		return nil
	}

	if scrollPatchOn && a.page != nil && a.treeShowsView() {
		prevTerm := a.view.Terminal
		a.termScroll = nextScroll
		nextTerm := a.terminalView()
		if canPatchTerminalScroll(prevTerm, nextTerm) {
			bodyHTML := renderTerminalBodyHTML(nextTerm)
			if err := a.page.PatchElement(ctx, "term-body", ownframe.ElementEdit{
				InnerHTML: &bodyHTML,
			}); err == nil {
				a.view.Terminal = nextTerm
				a.persistSession()
				return nil
			}
		}
		a.refresh()
		return a.page.Redraw(ctx)
	}

	return a.scrollTerminal(ctx, delta)
}

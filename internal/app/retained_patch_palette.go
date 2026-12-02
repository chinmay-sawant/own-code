package app

import (
	"bytes"
	"context"
	"reflect"

	"github.com/chinmay-sawant/ownframe"
)

// renderPaletteListHTML is the markup inside #palette-list, generated from
// {{define "palette-list"}} in palette.html.
func renderPaletteListHTML(v *View) string {
	var b bytes.Buffer
	if len(v.Palette.Rows) > 0 {
		b.Grow(len(v.Palette.Rows) * 360)
	}
	renderRenderAppBodySub_PaletteList(&b, v)

	return b.String()
}

// renderPaletteFootHTML is the markup inside #palette-foot, generated from
// {{define "palette-foot"}} in palette.html.
func renderPaletteFootHTML(v *View) string {
	var b bytes.Buffer
	b.Grow(256)
	renderRenderAppBodySub_PaletteFoot(&b, v)

	return b.String()
}

// canPatchPaletteList reports that next differs from prev only in palette
// results/selection/query while keeping the same row count (so #palette-list
// height and #palette-foot position do not shift).
func canPatchPaletteList(prev, next *View) bool {
	if !prev.Palette.Open || !next.Palette.Open {
		return false
	}
	if prev.Palette.Mode != next.Palette.Mode {
		return false
	}
	if len(prev.Palette.Rows) != len(next.Palette.Rows) {
		return false
	}

	a, b := *prev, *next
	a.Palette.Rows = nil
	b.Palette.Rows = nil
	a.PaletteQuery = ""
	b.PaletteQuery = ""

	return reflect.DeepEqual(a, b)
}

// patchPaletteList updates #palette-list (and #palette-foot when empty-state
// or footer text changed) in place without re-laying out the page behind the
// palette. Returns false so the caller falls back cleanly to a full refresh.
func (a *App) patchPaletteList(ctx context.Context, prev, next *View) bool {
	if !scrollPatchOn || a.page == nil || !a.treeShowsView() || !canPatchPaletteList(prev, next) {
		return false
	}

	listHTML := renderPaletteListHTML(next)
	patches := []ownframe.ElementPatch{{
		ID:    "palette-list",
		Edits: []ownframe.ElementEdit{{InnerHTML: &listHTML}},
	}}

	prevFoot := renderPaletteFootHTML(prev)
	nextFoot := renderPaletteFootHTML(next)
	if prevFoot != nextFoot {
		patches = append(patches, ownframe.ElementPatch{
			ID:    "palette-foot",
			Edits: []ownframe.ElementEdit{{InnerHTML: &nextFoot}},
		})
	}

	return a.page.PatchElements(ctx, patches) == nil
}

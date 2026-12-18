package app

import (
	"fmt"
	"testing"
)

func TestEditorGroupOpenDedupes(t *testing.T) {
	t.Parallel()

	var group editorGroup

	index, evicted := group.Open("README.md", 8)
	if index != 0 || evicted != "" || group.Len() != 1 || group.Path != "README.md" {
		t.Fatalf("first open: index=%d evicted=%q len=%d path=%q", index, evicted, group.Len(), group.Path)
	}

	if index, evicted = group.Open("backend/probe.go", 8); index != 1 || evicted != "" {
		t.Fatalf("second open: index=%d evicted=%q", index, evicted)
	}

	if index, evicted = group.Open("README.md", 8); index != 0 || evicted != "" {
		t.Fatalf("reopen: index=%d evicted=%q", index, evicted)
	}

	if group.Len() != 2 {
		t.Fatalf("reopen len = %d, want 2", group.Len())
	}

	if group.ActivePath() != "README.md" || group.Active != 0 {
		t.Fatalf("reopen active = %d %q, want 0 README.md", group.Active, group.ActivePath())
	}

	if index, evicted = group.Open("", 8); index != -1 || evicted != "" || group.Len() != 2 {
		t.Fatalf("blank open: index=%d evicted=%q len=%d", index, evicted, group.Len())
	}
}

func TestEditorGroupEvictsOldest(t *testing.T) {
	t.Parallel()

	// Tabs are unlimited: opens never evict, regardless of the max hint.
	var group editorGroup

	const n = 12
	for i := 0; i < n; i++ {
		index, evicted := group.Open(fmt.Sprintf("file%d.go", i), 8)
		if index != i || evicted != "" {
			t.Fatalf("open %d: index=%d evicted=%q", i, index, evicted)
		}
	}

	index, evicted := group.Open("newest.go", 8)
	if index != n || evicted != "" {
		t.Fatalf("overflow: index=%d evicted=%q, want %d no eviction", index, evicted, n)
	}

	if group.Len() != n+1 || group.Path != "newest.go" {
		t.Fatalf("overflow: len=%d path=%q", group.Len(), group.Path)
	}

	paths := group.Paths()
	if paths[0] != "file0.go" || paths[n] != "newest.go" {
		t.Fatalf("overflow paths = %v", paths)
	}

	// Reopening a tab that is already open only focuses.
	if index, evicted = group.Open("file1.go", 8); index != 1 || evicted != "" || group.Len() != n+1 {
		t.Fatalf("full reopen: index=%d evicted=%q len=%d", index, evicted, group.Len())
	}

	// A max below 1 is accepted for compatibility and never evicts.
	var fallback editorGroup

	for i := 0; i <= n; i++ {
		fallback.Open(fmt.Sprintf("f%d.go", i), 0)
	}

	if fallback.Len() != n+1 {
		t.Fatalf("fallback len = %d, want %d", fallback.Len(), n+1)
	}

	if fallback.Paths()[0] != "f0.go" {
		t.Fatalf("fallback first = %q, want f0.go", fallback.Paths()[0])
	}
}

func TestEditorGroupCloseKeepsActiveValid(t *testing.T) {
	t.Parallel()

	var group editorGroup

	for _, path := range []string{"a.go", "b.go", "c.go", "d.go"} {
		group.Open(path, 8)
	}

	if !group.Select(2) {
		t.Fatal("select c.go failed")
	}

	closed, ok := group.Close(0)
	if !ok || closed != "a.go" {
		t.Fatalf("close a.go = %q %v", closed, ok)
	}

	if group.Active != 1 || group.Path != "c.go" {
		t.Fatalf("after close before active: active=%d path=%q", group.Active, group.Path)
	}

	closed, ok = group.Close(2)
	if !ok || closed != "d.go" || group.Active != 1 || group.Path != "c.go" {
		t.Fatalf("close after active: closed=%q ok=%v active=%d path=%q", closed, ok, group.Active, group.Path)
	}

	closed, ok = group.Close(1)
	if !ok || closed != "c.go" || group.Active != 0 || group.Path != "b.go" {
		t.Fatalf("close active: closed=%q ok=%v active=%d path=%q", closed, ok, group.Active, group.Path)
	}

	closed, ok = group.Close(0)
	if !ok || closed != "b.go" || group.Len() != 0 || group.Active != 0 || group.Path != "" {
		t.Fatalf("close last: closed=%q ok=%v len=%d active=%d path=%q", closed, ok, group.Len(), group.Active, group.Path)
	}

	if closed, ok = group.Close(0); ok || closed != "" {
		t.Fatalf("close empty = %q %v", closed, ok)
	}
}

func TestEditorGroupSelectAndReset(t *testing.T) {
	t.Parallel()

	var group editorGroup

	if group.Select(0) || group.Select(-1) || group.SelectPath("README.md") {
		t.Fatal("select on empty group reported true")
	}

	group.Open("a.go", 8)
	group.Open("b.go", 8)

	if group.Select(2) || !group.Select(0) || group.Path != "a.go" {
		t.Fatalf("select: active=%d path=%q", group.Active, group.Path)
	}

	if !group.SelectPath("b.go") || group.ActivePath() != "b.go" {
		t.Fatalf("select path: active=%d path=%q", group.Active, group.Path)
	}

	if group.SelectPath("missing.go") || group.ActivePath() != "b.go" {
		t.Fatalf("select missing: active=%d path=%q", group.Active, group.Path)
	}

	paths := []string{"README.md", " ", "README.md", "app.go", "", "view.go"}
	group.Reset(paths, 1)

	if group.Len() != 3 {
		t.Fatalf("reset len = %d, want 3", group.Len())
	}

	if group.Path != "app.go" || group.Active != 1 {
		t.Fatalf("reset active = %d %q, want 1 app.go", group.Active, group.Path)
	}

	if got := group.Paths(); got[0] != "README.md" || got[1] != "app.go" || got[2] != "view.go" {
		t.Fatalf("reset paths = %v", got)
	}

	paths[0] = "changed.go"

	if group.Paths()[0] != "README.md" {
		t.Fatalf("reset aliased input: %v", group.Paths())
	}

	group.Reset([]string{"a.go", " b.go "}, 9)

	if group.Active != 1 || group.Path != "b.go" || group.Paths()[0] != "a.go" {
		t.Fatalf("reset clamp: active=%d path=%q paths=%v", group.Active, group.Path, group.Paths())
	}

	many := make([]string, 0, 10)

	for i := 0; i < 10; i++ {
		many = append(many, fmt.Sprintf("m%d.go", i))
	}

	group.Reset(many, 0)

	if group.Len() != 10 {
		t.Fatalf("reset len = %d, want %d", group.Len(), 10)
	}

	group.Reset(nil, 0)

	if group.Len() != 0 || group.Active != 0 || group.Path != "" || group.ActivePath() != "" {
		t.Fatalf("reset empty: len=%d active=%d path=%q", group.Len(), group.Active, group.Path)
	}
}

func TestEditorGroupClosePath(t *testing.T) {
	t.Parallel()

	var group editorGroup

	for _, path := range []string{"a.go", "b.go", "c.go"} {
		group.Open(path, 8)
	}

	if !group.SelectPath("c.go") {
		t.Fatal("select c.go failed")
	}

	if !group.ClosePath("a.go") {
		t.Fatal("close path a.go reported false")
	}

	if group.Len() != 2 || group.ActivePath() != "c.go" || group.Path != "c.go" {
		t.Fatalf("after close a.go: len=%d active=%d path=%q", group.Len(), group.Active, group.Path)
	}

	if group.ClosePath("missing.go") || group.Len() != 2 {
		t.Fatalf("close missing: len=%d", group.Len())
	}

	if !group.ClosePath("c.go") {
		t.Fatal("close path c.go reported false")
	}

	if group.ActivePath() != "b.go" || group.Path != "b.go" {
		t.Fatalf("after close active: active=%d path=%q", group.Active, group.Path)
	}

	if !group.ClosePath("b.go") || group.Len() != 0 || group.Path != "" {
		t.Fatalf("after close last: len=%d path=%q", group.Len(), group.Path)
	}
}

func TestEditorGroupEmpty(t *testing.T) {
	t.Parallel()

	var group editorGroup

	if group.Len() != 0 || group.ActivePath() != "" || group.Paths() != nil {
		t.Fatalf("zero value: len=%d path=%q paths=%v", group.Len(), group.ActivePath(), group.Paths())
	}

	if group.ClosePath("a.go") {
		t.Fatal("close path on empty group reported true")
	}

	if closed, ok := group.Close(0); ok || closed != "" {
		t.Fatalf("close on empty group = %q %v", closed, ok)
	}

	group.Open("a.go", 8)

	paths := group.Paths()
	paths[0] = "changed.go"

	if group.ActivePath() != "a.go" {
		t.Fatalf("paths aliased the group: %q", group.ActivePath())
	}
}

func TestEditorGroupSplitAxisAndComputePaneRects(t *testing.T) {
	t.Parallel()

	if splitAxisHorizontal.String() != "horizontal" || splitAxisVertical.String() != "vertical" || splitAxisGrid.String() != "grid" {
		t.Fatalf("axis strings = %q %q %q", splitAxisHorizontal.String(), splitAxisVertical.String(), splitAxisGrid.String())
	}
	if parseSplitAxis("vertical") != splitAxisVertical || parseSplitAxis("grid") != splitAxisGrid || parseSplitAxis("unknown") != splitAxisHorizontal {
		t.Fatal("parseSplitAxis returned unexpected axis")
	}

	// Horizontal 2-pane layout.
	hLayout := groupLayout{Axis: splitAxisHorizontal, Count: 2, SplitRatio: 0.5, MinPaneW: 100, MinPaneH: 100, DividerPx: 6}
	hRects, hDivs := hLayout.computeRects(0, 0, 1001, 600)
	if len(hRects) != 2 || len(hDivs) != 1 {
		t.Fatalf("horizontal rects=%d divs=%d", len(hRects), len(hDivs))
	}
	if hRects[0] != (paneRect{Group: 0, X: 0, Y: 0, W: 500, H: 600}) ||
		hRects[1] != (paneRect{Group: 1, X: 501, Y: 0, W: 500, H: 600}) {
		t.Fatalf("horizontal rects = %+v", hRects)
	}
	if !hDivs[0].Vertical || hDivs[0].W != 6 || hDivs[0].H != 600 {
		t.Fatalf("horizontal divider = %+v", hDivs[0])
	}

	// Vertical 2-pane layout (top/bottom).
	vLayout := groupLayout{Axis: splitAxisVertical, Count: 2, SplitRatio: 0.5, MinPaneW: 100, MinPaneH: 100, DividerPx: 6}
	vRects, vDivs := vLayout.computeRects(0, 0, 1000, 601)
	if len(vRects) != 2 || len(vDivs) != 1 {
		t.Fatalf("vertical rects=%d divs=%d", len(vRects), len(vDivs))
	}
	if vRects[0] != (paneRect{Group: 0, X: 0, Y: 0, W: 1000, H: 300}) ||
		vRects[1] != (paneRect{Group: 1, X: 0, Y: 301, W: 1000, H: 300}) {
		t.Fatalf("vertical rects = %+v", vRects)
	}
	if vDivs[0].Vertical || vDivs[0].W != 1000 || vDivs[0].H != 6 {
		t.Fatalf("vertical divider = %+v", vDivs[0])
	}

	// 2x2 grid layout (4 panes).
	gLayout := groupLayout{Axis: splitAxisGrid, Count: 4, SplitRatio: 0.5, RowRatio: 0.5, MinPaneW: 100, MinPaneH: 100, DividerPx: 6}
	gRects, gDivs := gLayout.computeRects(0, 0, 1001, 601)
	if len(gRects) != 4 || len(gDivs) != 3 {
		t.Fatalf("grid rects=%d divs=%d", len(gRects), len(gDivs))
	}
	wantGrid := []paneRect{
		{Group: 0, X: 0, Y: 0, W: 500, H: 300},
		{Group: 1, X: 501, Y: 0, W: 500, H: 300},
		{Group: 2, X: 0, Y: 301, W: 500, H: 300},
		{Group: 3, X: 501, Y: 301, W: 500, H: 300},
	}
	for i := range wantGrid {
		if gRects[i] != wantGrid[i] {
			t.Fatalf("grid rect[%d] = %+v, want %+v", i, gRects[i], wantGrid[i])
		}
	}

	// 3-pane grid layout and recursive paneLayoutNode tree.
	g3Rects, g3Divs := (groupLayout{Axis: splitAxisGrid, Count: 3, SplitRatio: 0.5, RowRatio: 0.5, MinPaneW: 100, MinPaneH: 100, DividerPx: 6}).computeRects(0, 0, 1001, 601)
	if len(g3Rects) != 3 || len(g3Divs) != 2 {
		t.Fatalf("3-pane grid rects=%d divs=%d", len(g3Rects), len(g3Divs))
	}
	if g3Rects[2].W != 1001 || g3Rects[2].Y != 301 {
		t.Fatalf("3-pane bottom rect = %+v, want full-width second row", g3Rects[2])
	}

	tree := &paneLayoutNode{
		Axis:  splitAxisHorizontal,
		Ratio: 0.5,
		Children: []*paneLayoutNode{
			{Group: 0},
			{
				Axis:  splitAxisVertical,
				Ratio: 0.5,
				Children: []*paneLayoutNode{
					{Group: 1},
					{Group: 2},
				},
			},
		},
	}
	tRects, tDivs := (groupLayout{Root: tree, MinPaneW: 100, MinPaneH: 100, DividerPx: 6}).computeRects(0, 0, 1001, 601)
	if len(tRects) != 3 || len(tDivs) != 2 {
		t.Fatalf("tree rects=%d divs=%d", len(tRects), len(tDivs))
	}
	if tRects[0].H != 601 || tRects[1].H != 300 || tRects[2].H != 300 {
		t.Fatalf("tree rects = %+v", tRects)
	}
}

func TestEditorGroupAppSliceAccessorsAndVerticalGridSplit(t *testing.T) {
	t.Parallel()

	app := newTestApp(t)
	if app.groupCount() != 1 || app.group(1) != nil {
		t.Fatalf("unsplit groupCount=%d group(1)=%v", app.groupCount(), app.group(1))
	}
	if g0 := app.activeGroupState(); g0 == nil || g0.ActivePath() != "README.md" {
		t.Fatalf("activeGroupState = %+v", g0)
	}

	app.toggleSplit()
	app.SetSplitAxis(splitAxisVertical)
	if app.groupCount() != 2 || app.SplitAxis() != splitAxisVertical {
		t.Fatalf("vertical count=%d axis=%v", app.groupCount(), app.SplitAxis())
	}

	vRects := app.computePaneRects(1000, 601)
	if len(vRects) != 2 || vRects[0].Y != 0 || vRects[1].Y <= vRects[0].H {
		t.Fatalf("vertical computePaneRects = %+v", vRects)
	}

	// Switch to 2x2 grid (4 panes) and open files in pane 2 and pane 3.
	app.SetSplitAxis(splitAxisGrid)
	if app.groupCount() != 4 {
		t.Fatalf("grid groupCount = %d, want 4", app.groupCount())
	}
	app.openFileIn(2, "backend/server.go")
	app.openFileIn(3, "backend/store.go")

	if got := app.group(2); got == nil || got.ActivePath() != "backend/server.go" {
		t.Fatalf("group(2) = %+v, want backend/server.go", got)
	}
	if got := app.activeGroupState(); got == nil || got.ActivePath() != "backend/store.go" {
		t.Fatalf("activeGroupState = %+v, want backend/store.go", got)
	}

	gRects := app.computePaneRects(1001, 601)
	if len(gRects) != 4 {
		t.Fatalf("grid computePaneRects len = %d, want 4", len(gRects))
	}
}

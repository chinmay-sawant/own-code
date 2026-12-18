package app

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func TestTabDragReordersAndMovesBetweenGroups(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()
	for _, path := range []string{"README.md", "Makefile", "backend/probe.go"} {
		a.openFileAt(0, path, true)
	}
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	first, ok := boxByID(a.Page().Boxes(), "tab-0")
	if !ok {
		t.Fatal("missing first tab")
	}
	last, ok := boxByID(a.Page().Boxes(), "tab-2")
	if !ok {
		t.Fatal("missing last tab")
	}
	if claimed, err := a.Page().Testing().BeginDrag(ctx, first.X+first.W/2, first.Y+first.H/2); err != nil || !claimed {
		t.Fatalf("begin reorder drag: claimed=%v err=%v", claimed, err)
	}
	if err := a.Page().Testing().MoveDrag(ctx, last.X+last.W-2, last.Y+last.H/2); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"Makefile", "backend/probe.go", "README.md"}
	if strings.Join(a.tabs, "|") != strings.Join(want, "|") {
		t.Fatalf("reordered tabs = %v, want %v", a.tabs, want)
	}
	if a.groupTabsActivePath(0) != "README.md" {
		t.Fatalf("active tab after reorder = %q, want README.md", a.groupTabsActivePath(0))
	}

	a.toggleSplit()
	a.openFileAt(1, "backend/server.go", true)
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	from, ok := boxByID(a.Page().Boxes(), "tab-0")
	if !ok {
		t.Fatal("missing source tab after split")
	}
	strip, ok := boxByID(a.Page().Boxes(), "tabstrip-2")
	if !ok {
		t.Fatal("missing second tab strip")
	}
	if claimed, err := a.Page().Testing().BeginDrag(ctx, from.X+from.W/2, from.Y+from.H/2); err != nil || !claimed {
		t.Fatalf("begin move drag: claimed=%v err=%v", claimed, err)
	}
	if err := a.Page().Testing().MoveDrag(ctx, strip.X+strip.W-34, strip.Y+strip.H/2); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}
	if a.tabIndexIn(0, "Makefile") >= 0 {
		t.Fatalf("source group retained moved tab: %v", a.tabs)
	}
	if got := a.tabs2[len(a.tabs2)-1]; got != "Makefile" {
		t.Fatalf("target tabs = %v, want Makefile appended", a.tabs2)
	}
	if a.groupTabsActivePath(1) != "Makefile" {
		t.Fatalf("active tab after move = %q, want Makefile", a.groupTabsActivePath(1))
	}
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		writeShot(t, a, "phase1-tab-drag-split")
	}
}

func TestBreadcrumbSegmentsOpenSiblingMenu(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()
	a.openFileAt(0, "backend/probe.go", true)
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(a.View().Crumbs); got != 2 {
		t.Fatalf("breadcrumb segments = %d, want backend and probe.go", got)
	}
	folder, ok := boxByID(a.Page().Boxes(), "crumb-segment-0")
	if !ok {
		t.Fatal("missing folder breadcrumb")
	}
	if err := a.onClick(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if !a.menuOpen || !hasMenuItem(a.menuItems, "breadcrumb-dir:backend") {
		t.Fatalf("folder breadcrumb menu = %+v", a.menuItems)
	}

	if err := a.onClick(ctx, menuBoxForAction(t, a.Page().Boxes(), "menu-item:breadcrumb-dir:backend")); err != nil {
		t.Fatal(err)
	}
	if !hasMenuItem(a.menuItems, "breadcrumb-file:backend/server.go") {
		t.Fatalf("backend sibling menu missing server.go: %+v", a.menuItems)
	}
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		writeShot(t, a, "phase1-breadcrumb-siblings")
	}

	if err := a.onClick(ctx, menuBoxForAction(t, a.Page().Boxes(), "menu-item:breadcrumb-file:backend/server.go")); err != nil {
		t.Fatal(err)
	}
	if got := a.groupTabsActivePath(0); got != "backend/server.go" {
		t.Fatalf("selected sibling = %q, want backend/server.go", got)
	}
}

func TestInlineBlameUsesExistingToggleAndCache(t *testing.T) {
	a, ctx := newBlameApp(t)
	doc, lines := installInlineBlameFixture(t, a)
	a.blameCache = map[string]blameEntry{doc.Path: {Key: lines.key, Lines: lines.entries}}
	a.toggleBlame()
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if !a.View().BlameShow {
		t.Fatalf("blame column not shown: note=%q", a.View().BlameNote)
	}
	view := a.View()
	if len(view.Rows) == 0 {
		t.Fatal("no source rows rendered")
	}
	if got := view.Rows[0].BlameInline; got != "Alice · 2023-11-14 · Add main package" {
		t.Fatalf("inline blame = %q", got)
	}
	var rendered bytes.Buffer
	RenderAppBodyBuf(&rendered, &view)
	if !strings.Contains(rendered.String(), "package") || !strings.Contains(rendered.String(), "Alice · 2023-11-14 · Add main package") {
		t.Fatal("inline blame was not rendered into the page")
	}
	var blamePainted, sourcePainted bool
	var displayedTexts []string
	for _, op := range a.Page().Probe().Display().Ops {
		if op.Kind == ownframe.DisplayOpText {
			displayedTexts = append(displayedTexts, op.Text)
			if strings.Contains(op.Text, "Alice · 2023-11-14 · Add main package") {
				blamePainted = true
			}
			sourcePainted = sourcePainted || op.Text == "package"
		}
	}
	if !sourcePainted || !blamePainted {
		t.Fatalf("display list lost source or inline blame: source=%v blame=%v texts=%q rows=%+v", sourcePainted, blamePainted, displayedTexts, view.Rows)
	}
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		writeShot(t, a, "phase1-inline-blame")
	}
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	a.toggleBlame()
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, row := range a.View().Rows {
		if row.BlameInline != "" {
			t.Fatalf("inline blame remained after toggle off: %+v", row)
		}
	}
	var plainCodePainted, blameHidden bool
	for _, op := range a.Page().Probe().Display().Ops {
		if op.Kind == ownframe.DisplayOpText {
			plainCodePainted = plainCodePainted || op.Text == "package"
			blameHidden = blameHidden || strings.Contains(op.Text, "Alice · 2023-11-14 · Add main package")
		}
	}
	if !plainCodePainted || blameHidden {
		t.Fatalf("blame toggle did not restore plain source rendering: package=%v blame=%v", plainCodePainted, blameHidden)
	}
}

func TestInlineBlameFollowsWrappedLineEndAndHorizontalScroll(t *testing.T) {
	a, _ := newBlameApp(t)
	doc, fixture := installInlineBlameFixture(t, a)
	if a.wrapByFile == nil {
		a.wrapByFile = map[string]bool{}
	}
	a.wrapByFile[doc.Path] = false
	a.blameOn = true
	a.blameCache = map[string]blameEntry{doc.Path: {Key: fixture.key, Lines: fixture.entries}}
	rows := []codeRow{
		{No: 1, Line: 0, Start: 0, Segments: []segment{{Text: "package ", Class: "plain"}}},
		{Line: 0, Start: 8, Segments: []segment{{Text: "main", Class: "plain"}}},
	}
	a.decorateBlame(doc, rows, 0)
	if rows[0].Blame == "" || rows[0].BlameInline != "" {
		t.Fatalf("wrapped first row should keep gutter only: %+v", rows[0])
	}
	if rows[1].Blame != "" || rows[1].BlameInline != "Alice · 2023-11-14 · Add main package" {
		t.Fatalf("wrapped final row should carry inline blame only: %+v", rows[1])
	}

	plain := []codeRow{{Segments: []segment{{Text: "package main", Class: "plain"}}, BlameInline: "Alice · 2023-11-14", BlameInlineEnd: 12}}
	a.sliceUnwrappedCodeRowsFor(plain, 5, 0)
	if plain[0].BlameInline != "" {
		t.Fatalf("inline blame appeared before the source line end: %+v", plain[0])
	}

	a.scrollX = 56
	plain = []codeRow{{Segments: []segment{{Text: "package main", Class: "plain"}}, BlameInline: "Alice · 2023-11-14", BlameInlineEnd: 12}}
	a.sliceUnwrappedCodeRowsFor(plain, 5, 0)
	if plain[0].BlameInline == "" {
		t.Fatalf("inline blame missing at the scrolled source line end: %+v", plain[0])
	}
}

type inlineBlameFixture struct {
	key     string
	entries []blameLine
}

func installInlineBlameFixture(t *testing.T, a *App) (*fileDoc, inlineBlameFixture) {
	t.Helper()
	doc := a.activeDoc()
	if doc == nil {
		t.Fatal("missing active document")
	}
	key, ok := a.blameStatKey(doc.Path)
	if !ok {
		t.Fatalf("no blame key for %q", doc.Path)
	}
	entries := make([]blameLine, len(doc.Lines))
	if len(entries) == 0 {
		t.Fatal("active document has no source lines")
	}
	entries[0] = blameLine{
		Hash:    strings.Repeat("a", commitHashLen),
		Short:   "aaaaaaa",
		Author:  "Alice",
		Date:    "2023-11-14",
		Summary: "Add main package",
	}
	return doc, inlineBlameFixture{key: key, entries: entries}
}

func hasMenuItem(rows []menuViewRow, id string) bool {
	for _, row := range rows {
		if row.ID == id {
			return true
		}
	}
	return false
}

func menuBoxForAction(t *testing.T, boxes []ownframe.Box, action string) ownframe.Box {
	t.Helper()
	for _, box := range boxes {
		if box.Action == action {
			return box
		}
	}
	t.Fatalf("no menu box for %q", action)
	return ownframe.Box{}
}

func TestSymbolChainAtEnclosingAndMaxDepth(t *testing.T) {
	if got := symbolChainAt(nil, 10); len(got) != 0 {
		t.Fatalf("empty outline returned %+v", got)
	}

	outline := []symbolRow{
		{Name: "Pkg", Kind: "ns", Line: 2, Depth: 0},
		{Name: "Server", Kind: "type", Line: 4, Depth: 1},
		{Name: "Start", Kind: "fn", Line: 7, Depth: 2},
		{Name: "Loop", Kind: "fn", Line: 10, Depth: 3},
		{Name: "Stop", Kind: "fn", Line: 15, Depth: 2},
	}

	join := func(rows []symbolRow) string {
		names := make([]string, len(rows))
		for i, r := range rows {
			names[i] = r.Name
		}
		return strings.Join(names, ">")
	}

	cases := []struct {
		line int
		want string
	}{
		{0, ""},
		{2, "Pkg"},
		{4, "Pkg>Server"},
		{8, "Pkg>Server>Start"},
		// Four levels deep caps at maxSymbolCrumbs (3), keeping the innermost 3.
		{11, "Server>Start>Loop"},
		{15, "Pkg>Server>Stop"},
	}
	for _, tc := range cases {
		if got := join(symbolChainAt(outline, tc.line)); got != tc.want {
			t.Errorf("symbolChainAt(line=%d) = %q, want %q", tc.line, got, tc.want)
		}
	}
}

func TestSymbolCrumbsFollowScrollAndEditCaret(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("package demo\n\ntype Server struct{}\n\nfunc (s *Server) Start() {\n")
	for range 12 {
		b.WriteString("    println(\"start\")\n")
	}
	b.WriteString("}\n\nfunc (s *Server) Stop() {\n")
	for range 45 {
		b.WriteString("    println(\"stop\")\n")
	}
	b.WriteString("}\n")
	writeFile(t, dir, "internal/pkg/service.go", b.String())

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.openFile("internal/pkg/service.go")
	doc := app.docs["internal/pkg/service.go"]
	doc.Outline = []symbolRow{
		{Name: "Server", Kind: "type", Line: 2, Depth: 0},
		{Name: "Start", Kind: "fn", Line: 4, Depth: 1},
		{Name: "Stop", Kind: "fn", Line: 19, Depth: 1},
	}

	// At top of file, no symbol crumbs append and filename stays Last.
	top := app.crumbsWithSymbols(doc, 0)
	if len(top) != 3 || top[len(top)-1].Symbol || !top[len(top)-1].Last {
		t.Fatalf("top crumbs = %+v", top)
	}

	// Scrolling into Stop appends Server > Stop and clears Last on filename.
	app.scrollTo(app.zx(rowH) * 21)
	scrolled := app.crumbsWithSymbols(doc, 0)
	if len(scrolled) != 5 {
		t.Fatalf("scrolled crumbs count = %d, want 5 (%+v)", len(scrolled), scrolled)
	}
	if scrolled[2].Last || !scrolled[3].Symbol || scrolled[3].Name != "Server" || scrolled[3].Last {
		t.Fatalf("scrolled outer symbol crumb = %+v", scrolled[2:4])
	}
	if !scrolled[4].Symbol || scrolled[4].Name != "Stop" || scrolled[4].Line != 19 || !scrolled[4].Last {
		t.Fatalf("scrolled inner symbol crumb = %+v", scrolled[4])
	}

	// In editing mode, crumbsWithSymbols tracks the caret line rather than scroll.
	app.toggleEdit()
	startPos := strings.Index(app.edit.Text(), `println("start")`)
	if startPos < 0 {
		t.Fatal("missing start body in edit buffer")
	}
	app.editCaret, app.editAnchor = startPos, startPos
	edited := app.crumbsWithSymbols(doc, 0)
	if got := edited[len(edited)-1]; !got.Symbol || got.Name != "Start" {
		t.Fatalf("edit caret symbol crumb = %+v, want Start", got)
	}
	app.toggleEdit()

	// Split group 1 computes symbol crumbs from group 1's own scroll offset.
	app.toggleSplit()
	app.openFileIn(1, "internal/pkg/service.go")
	app.scrollGroupTo(1, app.zx(rowH)*6)
	splitCrumbs := app.crumbsWithSymbols(doc, 1)
	if got := splitCrumbs[len(splitCrumbs)-1]; !got.Symbol || got.Name != "Start" {
		t.Fatalf("split group 1 symbol crumb = %+v, want Start", got)
	}
}

func TestSymbolBreadcrumbClickJumpsToLine(t *testing.T) {
	dir := t.TempDir()
	var b strings.Builder
	b.WriteString("package demo\n\ntype Server struct{}\n\nfunc (s *Server) Start() {\n")
	for range 20 {
		b.WriteString("    println(\"start\")\n")
	}
	b.WriteString("}\n\nfunc (s *Server) Stop() {\n")
	for range 40 {
		b.WriteString("    println(\"stop\")\n")
	}
	b.WriteString("}\n")
	writeFile(t, dir, "internal/pkg/service.go", b.String())

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	app.openFile("internal/pkg/service.go")
	doc := app.docs["internal/pkg/service.go"]
	doc.Outline = []symbolRow{
		{Name: "Server", Kind: "type", Line: 2, Depth: 0},
		{Name: "Start", Kind: "fn", Line: 4, Depth: 1},
		{Name: "Stop", Kind: "fn", Line: 27, Depth: 1},
	}

	app.scrollTo(app.zx(rowH) * 30)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	var serverCrumb ownframe.Box
	found := false
	for _, box := range app.Page().Boxes() {
		if strings.HasPrefix(box.ID, "crumb-symbol-") && box.Action == "outline:2" {
			serverCrumb = box
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing Server symbol breadcrumb box")
	}

	if err := app.Page().Click(ctx, serverCrumb.X+serverCrumb.W/2, serverCrumb.Y+serverCrumb.H/2); err != nil {
		t.Fatal(err)
	}

	wantY := app.rowOfLine(doc, 0, 2) * app.zx(rowH)
	if app.scrollY != wantY {
		t.Fatalf("after clicking Server symbol crumb scrollY = %d, want %d", app.scrollY, wantY)
	}
}

func TestSymbolFitCrumbNamesPreservesSymbolAndFilename(t *testing.T) {
	crumbs := []breadcrumbSegment{
		{Index: 0, Name: "very-long-directory-one"},
		{Index: 1, Name: "another-long-directory-two"},
		{Index: 2, Name: "service_handler.go", Active: true},
		{Index: 3, Name: "Server", Symbol: true, Line: 2},
		{Index: 4, Name: "HandleRequest", Symbol: true, Line: 10, Last: true},
	}

	if got, want := symbolCrumbRunes(crumbs), (6+3)+(13+3); got != want {
		t.Fatalf("symbolCrumbRunes = %d, want %d", got, want)
	}

	fitCrumbNames(crumbs, 52, "service_handler.go")

	if !strings.HasSuffix(crumbs[0].Name, "…") {
		t.Fatalf("expected first directory to shorten, got %q", crumbs[0].Name)
	}
	if crumbs[2].Name != "service_handler.go" {
		t.Fatalf("filename altered: got %q, want service_handler.go", crumbs[2].Name)
	}
	if crumbs[3].Name != "Server" || crumbs[4].Name != "HandleRequest" {
		t.Fatalf("symbol crumbs altered: %+v", crumbs[3:])
	}

	// Only when nameShort itself ends with ellipsis should the filename take nameShort,
	// and symbol segments must still remain intact.
	fitCrumbNames(crumbs, 40, "service_ha…")
	if crumbs[2].Name != "service_ha…" {
		t.Fatalf("clipped filename = %q, want service_ha…", crumbs[2].Name)
	}
	if crumbs[3].Name != "Server" || crumbs[4].Name != "HandleRequest" {
		t.Fatalf("symbol crumbs altered after filename clip: %+v", crumbs[3:])
	}
}

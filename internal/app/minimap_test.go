package app

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/chinmay-sawant/ownframe"
)

func minimapApp(t *testing.T) *App {
	t.Helper()

	dir := t.TempDir()

	var b strings.Builder
	for i := range 300 {
		b.WriteString(strings.Repeat("    ", i%4))
		b.WriteString("line of code number ")
		b.WriteString(strings.Repeat("x", i%30))
		b.WriteString("\n")

		if i%10 == 9 {
			b.WriteString("\n")
		}
	}

	writeFile(t, dir, "big.txt", b.String())

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	app.openFile("big.txt")

	return app
}

func TestMinimapOffByDefaultAndToggles(t *testing.T) {
	app := minimapApp(t)

	if app.View().Minimap.Show {
		t.Fatal("minimap must be off by default")
	}

	app.toggleMinimap()

	mm := app.View().Minimap
	if !mm.Show || len(mm.Rows) == 0 || len(mm.Bands) == 0 || mm.Height <= 0 {
		t.Fatalf("minimap = %+v", mm)
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	if _, ok := boxByID(app.Page().Boxes(), "minimap"); !ok {
		t.Fatal("minimap strip missing from the layout")
	}

	app.toggleMinimap()

	if app.View().Minimap.Show {
		t.Fatal("second toggle must hide it")
	}
}

// The preview flag persists across files by design. It must only hide the
// minimap while a Markdown file is actually previewed, not on other files
// opened afterwards.
func TestMinimapShowsOnTextFileAfterMarkdownPreviewElsewhere(t *testing.T) {
	app := minimapApp(t)

	writeFile(t, app.ws.Root, "README.md", "# Title\n\nsome text\n")

	app.openFile("README.md")
	app.togglePreview()

	if !app.preview {
		t.Fatal("setup: preview flag should be on")
	}

	app.openFile("big.txt")
	app.toggleMinimap()

	if !app.View().Minimap.Show {
		t.Fatal("minimap hidden by stale preview flag on a text file")
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	if _, ok := boxByID(app.Page().Boxes(), "minimap"); !ok {
		t.Fatal("minimap strip missing for big.txt after preview elsewhere")
	}

	app.openFile("README.md")

	if app.View().Minimap.Show {
		t.Fatal("minimap must hide while Markdown preview is showing")
	}
}

func TestMinimapDensityIsCachedAndBucketed(t *testing.T) {
	app := minimapApp(t)
	doc := app.docs["big.txt"]

	first := doc.minimapDensity()
	second := doc.minimapDensity()

	if len(first) != len(doc.Lines) || &first[0] != &second[0] {
		t.Fatal("density must be computed once per document state")
	}

	if first[0].indent != 0 || first[1].indent != 4 || first[1].length == 0 {
		t.Fatalf("density = %+v", first[:3])
	}

	app.toggleMinimap()

	mm := app.View().Minimap
	if len(mm.Rows) > mm.Height {
		t.Fatalf("%d bars for %dpx: rows must be bucketed", len(mm.Rows), mm.Height)
	}

	doc.Lines = append(doc.Lines, "tail")

	if len(doc.minimapDensity()) != len(doc.Lines) {
		t.Fatal("cache must rebuild when the lines change")
	}
}

func TestMinimapBandJumpsAndMarksView(t *testing.T) {
	app := minimapApp(t)
	app.toggleMinimap()

	mm := app.View().Minimap
	last := mm.Bands[len(mm.Bands)-1]

	if mm.ThumbTop != 0 {
		t.Fatalf("thumb at top = %d, want 0 at scroll 0", mm.ThumbTop)
	}

	app.minimapJump("minimap:" + strconv.Itoa(last.Line))

	if app.scrollY == 0 {
		t.Fatal("clicking the last band must scroll")
	}

	if after := app.View().Minimap; after.ThumbTop <= mm.ThumbTop {
		t.Fatalf("view marker did not follow the scroll: %d -> %d", mm.ThumbTop, after.ThumbTop)
	}
}

func TestSymbolChainAtAndCrumbs(t *testing.T) {
	outline := []symbolRow{
		{Name: "Server", Kind: "type", Line: 2, Depth: 0},
		{Name: "Start", Kind: "fn", Line: 5, Depth: 1},
		{Name: "Stop", Kind: "fn", Line: 9, Depth: 1},
		{Name: "Other", Kind: "type", Line: 14, Depth: 0},
	}

	names := func(rows []symbolRow) string {
		var out []string
		for _, r := range rows {
			out = append(out, r.Name)
		}

		return strings.Join(out, ">")
	}

	for line, want := range map[int]string{0: "", 2: "Server", 6: "Server>Start", 10: "Server>Stop", 20: "Other"} {
		if got := names(symbolChainAt(outline, line)); got != want {
			t.Errorf("line %d chain = %q, want %q", line, got, want)
		}
	}

	dir := t.TempDir()
	writeFile(t, dir, "s.go", "package a\n\ntype Server struct{}\n\n\nfunc (s Server) Start() {}\n\n\n\n\n\n\n\n\n\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	app.openFile("s.go")

	doc := app.docs["s.go"]
	doc.Outline = outline

	crumbs := app.crumbsWithSymbols(doc, 0)
	if len(crumbs) < 1 || crumbs[len(crumbs)-1].Symbol {
		t.Fatalf("at the top of the file no symbol crumb should show: %+v", crumbs)
	}

	app.scrollY = app.zx(rowH) * 6
	crumbs = app.crumbsWithSymbols(doc, 0)

	last := crumbs[len(crumbs)-1]
	if !last.Symbol || last.Name != "Start" || !last.Last || crumbs[len(crumbs)-3].Last {
		t.Fatalf("crumbs = %+v", crumbs)
	}
}

func TestMinimapNarrowsEditorTextAreaAndSplitSecondPane(t *testing.T) {
	dir := t.TempDir()
	longLine := "    var payload = \"" + strings.Repeat("abcdefghij", 14) + "\""

	var src strings.Builder
	src.WriteString("package demo\n\ntype Server struct{}\n\nfunc (s *Server) Handle() {\n")
	for i := range 80 {
		if i == 12 {
			src.WriteString(longLine)
			src.WriteByte('\n')
			continue
		}
		src.WriteString("    println(\"line ")
		src.WriteString(strconv.Itoa(i))
		src.WriteString("\")\n")
	}
	src.WriteString("}\n")
	writeFile(t, dir, "server.go", src.String())

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	app.openFile("server.go")

	colsOff := app.codeColsForGroup(0)
	app.toggleMinimap()
	colsOn := app.codeColsForGroup(0)
	if colsOn >= colsOff {
		t.Fatalf("minimap did not narrow wrap columns: before=%d after=%d", colsOff, colsOn)
	}

	wantCols := app.codeColsFor(app.groupEditorWidth(0) - app.minimapReserveWidth(0))
	if colsOn != wantCols {
		t.Fatalf("codeColsForGroup(0) = %d, want %d", colsOn, wantCols)
	}

	app.scrollTo(app.zx(rowH) * 8)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	boxes := app.Page().Boxes()
	body, ok := boxByID(boxes, "code-body")
	mm, okMM := boxByID(boxes, "minimap")
	track, okTrack := boxByID(boxes, "code-rows")
	sticky, okSticky := boxByID(boxes, "code-sticky")
	surface, okSurf := boxByID(boxes, "edit-surface")
	if !ok || !okMM || !okTrack || !okSticky || !okSurf {
		t.Fatalf("missing boxes: body=%v mm=%v track=%v sticky=%v surface=%v", ok, okMM, okTrack, okSticky, okSurf)
	}
	t.Logf("primary boxes: body=(%.1f,%.1f) mm=(%.1f,%.1f) track=(%.1f,%.1f) sticky=(%.1f,%.1f) surface=(%.1f,%.1f)",
		body.X, body.W, mm.X, mm.W, track.X, track.W, sticky.X, sticky.W, surface.X, surface.W)

	if track.X+track.W > mm.X+0.5 {
		t.Fatalf("code-rows overlaps minimap: track right=%.1f mm left=%.1f", track.X+track.W, mm.X)
	}
	if sticky.X+sticky.W > mm.X+0.5 {
		t.Fatalf("code-sticky overlaps minimap: sticky right=%.1f mm left=%.1f", sticky.X+sticky.W, mm.X)
	}
	if surface.X+surface.W > mm.X+0.5 {
		t.Fatalf("edit-surface overlaps minimap: surface right=%.1f mm left=%.1f", surface.X+surface.W, mm.X)
	}

	for _, op := range app.Page().Probe().Display().Ops {
		if op.Kind != ownframe.DisplayOpText {
			continue
		}
		if op.Y+op.H <= body.Y || op.Y >= body.Y+body.H {
			continue
		}
		if op.X >= body.X && op.X < mm.X && op.X+op.W > mm.X {
			t.Fatalf("code text op %q paints under minimap: op=[%.1f..%.1f] mm.X=%.1f", op.Text, op.X, op.X+op.W, mm.X)
		}
	}

	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		writeShot(t, app, "minimap-narrowed-primary")
	}

	// Unwrapped horizontal scroll must also slice before the minimap.
	app.toggleWrap()
	for _, sx := range []int{0, 80} {
		app.SetScrollX(sx)
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		for _, row := range app.View().Rows {
			var runes int
			for _, seg := range row.Segments {
				runes += utf8.RuneCountInString(seg.Text)
			}
			if runes > colsOn {
				t.Fatalf("scrollX=%d: unwrapped row laid %d runes > narrowed budget %d", sx, runes, colsOn)
			}
		}
		mm, _ = boxByID(app.Page().Boxes(), "minimap")
		for _, op := range app.Page().Probe().Display().Ops {
			if op.Kind != ownframe.DisplayOpText {
				continue
			}
			if op.Y+op.H <= body.Y || op.Y >= body.Y+body.H {
				continue
			}
			if op.X >= body.X && op.X < mm.X && op.X+op.W > mm.X {
				t.Fatalf("scrollX=%d: unwrapped text op %q paints under minimap: op=[%.1f..%.1f] mm.X=%.1f", sx, op.Text, op.X, op.X+op.W, mm.X)
			}
		}
	}

	// Split second pane must narrow its own text area and sticky headers too.
	app.toggleWrap()
	app.toggleSplit()
	app.openFileIn(1, "server.go")
	app.scrollGroupTo(1, app.zx(rowH)*8)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	cols1 := app.codeColsForGroup(1)
	fullCols1 := app.codeColsFor(app.groupEditorWidth(1))
	if cols1 >= fullCols1 {
		t.Fatalf("split group 1 wrap cols not narrowed: got=%d full=%d", cols1, fullCols1)
	}

	boxes = app.Page().Boxes()
	body2, okB2 := boxByID(boxes, "code-body-2")
	mm2, okMM2 := boxByID(boxes, "minimap-2")
	sticky2, okS2 := boxByID(boxes, "code-sticky-2")
	if !okB2 || !okMM2 || !okS2 {
		t.Fatalf("missing split boxes: body2=%v mm2=%v sticky2=%v", okB2, okMM2, okS2)
	}
	t.Logf("split group 1 boxes: body2=(%.1f,%.1f) mm2=(%.1f,%.1f) sticky2=(%.1f,%.1f)",
		body2.X, body2.W, mm2.X, mm2.W, sticky2.X, sticky2.W)
	if sticky2.X+sticky2.W > mm2.X+0.5 {
		t.Fatalf("code-sticky-2 overlaps minimap-2: sticky2 right=%.1f mm2 left=%.1f", sticky2.X+sticky2.W, mm2.X)
	}
	for _, op := range app.Page().Probe().Display().Ops {
		if op.Kind != ownframe.DisplayOpText {
			continue
		}
		if op.Y+op.H <= body2.Y || op.Y >= body2.Y+body2.H {
			continue
		}
		if op.X >= body2.X && op.X < mm2.X && op.X+op.W > mm2.X {
			t.Fatalf("split group 1 text op %q paints under minimap-2: op=[%.1f..%.1f] mm2.X=%.1f", op.Text, op.X, op.X+op.W, mm2.X)
		}
	}

	// Zoomed layout must keep the scaled minimap reserve aligned.
	app.toggleSplit()
	if err := app.setZoom(ctx, 1.5); err != nil {
		t.Fatal(err)
	}
	boxes = app.Page().Boxes()
	mmZoom, okMMZ := boxByID(boxes, "minimap")
	trackZoom, okTZ := boxByID(boxes, "code-rows")
	if !okMMZ || !okTZ {
		t.Fatalf("missing zoomed boxes: mm=%v track=%v", okMMZ, okTZ)
	}
	if trackZoom.X+trackZoom.W > mmZoom.X+0.5 {
		t.Fatalf("zoomed code-rows overlaps minimap: track right=%.1f mm left=%.1f", trackZoom.X+trackZoom.W, mmZoom.X)
	}
}

func TestMinimapDragScrubsPrimaryAndSplitSecondPane(t *testing.T) {
	app := minimapApp(t)
	app.toggleMinimap()
	ctx := context.Background()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	thumb, ok := boxByID(app.Page().Boxes(), "minimap-view")
	if !ok {
		t.Fatal("missing minimap-view")
	}

	claimed, err := app.Page().Testing().BeginDrag(ctx, thumb.X+thumb.W/2, thumb.Y+thumb.H/2)
	if err != nil || !claimed {
		t.Fatalf("begin drag on minimap-view: claimed=%v err=%v", claimed, err)
	}
	if err := app.Page().Testing().MoveDrag(ctx, thumb.X+thumb.W/2, thumb.Y+thumb.H/2+60); err != nil {
		t.Fatal(err)
	}
	firstY := app.scrollY
	if firstY <= 0 {
		t.Fatalf("first minimap drag step did not scroll: scrollY=%d", firstY)
	}
	// Page-space points include the current scroll, as the shell sends.
	if err := app.Page().Testing().MoveDrag(ctx, thumb.X+thumb.W/2, thumb.Y+thumb.H/2+120+float64(firstY)); err != nil {
		t.Fatal(err)
	}
	secondY := app.scrollY
	if secondY <= firstY {
		t.Fatalf("second minimap drag step did not advance: %d -> %d", firstY, secondY)
	}
	if err := app.Page().Testing().MoveDrag(ctx, thumb.X+thumb.W/2, thumb.Y+thumb.H/2+40+float64(secondY)); err != nil {
		t.Fatal(err)
	}
	if app.scrollY >= secondY {
		t.Fatalf("upward minimap drag did not scroll back: %d -> %d", secondY, app.scrollY)
	}
	if err := app.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}

	// Dragging anywhere along #minimap (outside #minimap-view) also scrubs and clamps.
	app.scrollTo(0)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	mm, ok := boxByID(app.Page().Boxes(), "minimap")
	if !ok {
		t.Fatal("missing minimap")
	}
	bandY := mm.Y + mm.H*0.6
	claimed, err = app.Page().Testing().BeginDrag(ctx, mm.X+mm.W/2, bandY)
	if err != nil || !claimed {
		t.Fatalf("begin drag on minimap strip: claimed=%v err=%v", claimed, err)
	}
	if err := app.Page().Testing().MoveDrag(ctx, mm.X+mm.W/2, bandY+80); err != nil {
		t.Fatal(err)
	}
	if app.scrollY <= 0 {
		t.Fatalf("strip drag did not scroll: %d", app.scrollY)
	}
	if err := app.Page().Testing().MoveDrag(ctx, mm.X+mm.W/2, bandY+10000+float64(app.scrollY)); err != nil {
		t.Fatal(err)
	}
	if limit := app.pageScrollLimit(); app.scrollY != limit {
		t.Fatalf("bottom clamp = %d, want %d", app.scrollY, limit)
	}
	if err := app.Page().Testing().MoveDrag(ctx, mm.X+mm.W/2, bandY-20000+float64(app.scrollY)); err != nil {
		t.Fatal(err)
	}
	if app.scrollY != 0 {
		t.Fatalf("top clamp = %d, want 0", app.scrollY)
	}
	if err := app.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}

	// Split group 1 minimap (#minimap-view-2 and #minimap-2) scrubs group 1 only.
	app.toggleSplit()
	app.openFileIn(1, "big.txt")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	g0Before := app.scrollGroup[0]
	thumb2, ok := boxByID(app.Page().Boxes(), "minimap-view-2")
	if !ok {
		t.Fatal("missing minimap-view-2")
	}
	claimed, err = app.Page().Testing().BeginDrag(ctx, thumb2.X+thumb2.W/2, thumb2.Y+thumb2.H/2)
	if err != nil || !claimed {
		t.Fatalf("begin drag on minimap-view-2: claimed=%v err=%v", claimed, err)
	}
	if err := app.Page().Testing().MoveDrag(ctx, thumb2.X+thumb2.W/2, thumb2.Y+thumb2.H/2+90); err != nil {
		t.Fatal(err)
	}
	if app.scrollGroup[1] <= 0 || app.scrollGroup[0] != g0Before {
		t.Fatalf("split minimap drag scrollGroups = %v (group 0 was %d)", app.scrollGroup, g0Before)
	}
	if err := app.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}

	mm2, ok := boxByID(app.Page().Boxes(), "minimap-2")
	if !ok {
		t.Fatal("missing minimap-2")
	}
	beforeG1 := app.scrollGroup[1]
	band2Y := mm2.Y + mm2.H*0.75
	claimed, err = app.Page().Testing().BeginDrag(ctx, mm2.X+mm2.W/2, band2Y)
	if err != nil || !claimed {
		t.Fatalf("begin drag on minimap-2: claimed=%v err=%v", claimed, err)
	}
	if err := app.Page().Testing().MoveDrag(ctx, mm2.X+mm2.W/2, band2Y+50); err != nil {
		t.Fatal(err)
	}
	if app.scrollGroup[1] <= beforeG1 || app.scrollGroup[0] != g0Before {
		t.Fatalf("split strip drag scrollGroups = %v (beforeG1=%d, g0=%d)", app.scrollGroup, beforeG1, g0Before)
	}
	if err := app.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}
}

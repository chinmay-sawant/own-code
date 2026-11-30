package app

import (
	"context"
	"strconv"
	"strings"
	"testing"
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

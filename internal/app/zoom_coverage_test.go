package app

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Layout zoom only reaches a size it is told about: var(--fs-*) text through
// the scaled tokens, literal px text through zoomFontTable.
func TestZoomCoversCSSFontSizes(t *testing.T) {
	table := map[string]float64{}
	for _, f := range zoomFontTable() {
		for _, sel := range strings.Split(f.sel, ",") {
			table[strings.TrimSpace(sel)] = f.base
		}
	}
	scale := map[string]float64{}
	for _, f := range zoomTypeScale {
		scale[f.sel] = f.base
	}

	files, err := filepath.Glob("../../components/css/*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("no component CSS: %v", err)
	}

	comment := regexp.MustCompile(`(?s)/\*.*?\*/`)
	rule := regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`)
	token := regexp.MustCompile(`--(fs-\w+):\s*([\d.]+)px`)
	size := regexp.MustCompile(`(?:^|[;\s])font-size:\s*(?:var\(--(fs-\w+)\)|([\d.]+)px)`)

	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		css := comment.ReplaceAllString(string(raw), "")

		for _, m := range token.FindAllStringSubmatch(css, -1) {
			if got := strconv.FormatFloat(scale[m[1]], 'f', -1, 64); got != m[2] {
				t.Errorf("zoomTypeScale %s = %s, CSS says %s", m[1], got, m[2])
			}
		}

		for _, r := range rule.FindAllStringSubmatch(css, -1) {
			m := size.FindStringSubmatch(r[2])
			if m == nil {
				continue
			}
			if m[1] != "" {
				if _, ok := scale[m[1]]; !ok {
					t.Errorf("%s: --%s is not in zoomTypeScale", filepath.Base(file), m[1])
				}
				continue
			}
			base, _ := strconv.ParseFloat(m[2], 64)
			for _, sel := range strings.Split(r[1], ",") {
				sel = strings.TrimSpace(sel)
				if got, ok := table[sel]; !ok || got != base {
					t.Errorf("%s: %s has font-size %spx, zoomFontTable has %v (listed: %v)", filepath.Base(file), sel, m[2], got, ok)
				}
			}
		}
	}
}

func TestZoomScalesTypeTokensAndBoxes(t *testing.T) {
	css := zoomOverrideCSS(1.5)
	for _, want := range []string{
		"--fs-lg:17px !important",
		".term-tool { width:38px !important; height:38px !important",
		".line-revert { width:24px !important",
		".changes-section-head { height:36px !important",
		".tab-status { flex-basis:24px !important",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("override missing %q", want)
		}
	}
}

// The list is windowed in Go by changeRowH, so a painted row has to be that
// tall at every zoom or the last rows are cut.
func TestZoomChangeRowsMatchGoHeight(t *testing.T) {
	ctx := context.Background()

	for _, zoom := range []float64{1, 1.61} {
		app := newTestApp(t)
		app.setMode(ctx, "changes")
		if err := app.setZoom(ctx, zoom); err != nil {
			t.Fatal(err)
		}
		app.refresh()
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		rows := 0
		for _, box := range app.Page().Boxes() {
			if !strings.HasPrefix(box.ID, "wrap-") {
				continue
			}
			rows++
			if math.Abs(box.H-float64(app.zx(changeRowH))) > 1 {
				t.Errorf("zoom %v: row %s height %v, want %d", zoom, box.ID, box.H, app.zx(changeRowH))
			}
		}
		if rows == 0 {
			t.Fatalf("zoom %v: no change rows", zoom)
		}
	}
}

func TestNarrowWindowKeepsSourceControlLabels(t *testing.T) {
	ctx := context.Background()

	for _, width := range []int{900, 1040} {
		app := newTestApp(t)
		app.Page().SetSize(width, 700)
		app.setMode(ctx, "changes")
		app.refresh()
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		box, ok := boxByID(app.Page().Boxes(), "history-working")
		if !ok || box.W < 40 {
			t.Errorf("width %d: working tree label box = %+v (found %v)", width, box, ok)
		}
	}

	raw, err := os.ReadFile("../../components/css/history.css")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`\.hist-kicker\s*\{\s*display:\s*none`).Match(raw) {
		t.Error("the HISTORY label is hidden again")
	}
}

// The history scroll thumb lies over the rail, so a commit row's right padding
// has to be wider than the thumb.
func TestHistoryRowClearsScrollThumb(t *testing.T) {
	raw, err := os.ReadFile("../../components/css/sidebar.css")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`\.side-history \.hist-row \{[^}]*padding: 0 (\d+)px`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("no side-history row padding")
	}
	if pad, _ := strconv.Atoi(string(m[1])); pad < paneScrollW+2 {
		t.Errorf("row padding %dpx does not clear the %dpx thumb", pad, paneScrollW)
	}
	if !strings.Contains(zoomOverrideCSS(2), ".side-history .hist-row { gap:16px !important; padding:0 20px 0 14px !important; }") {
		t.Error("zoomed row padding does not match the CSS")
	}
}

// The popup card is sized in Go, so it has to grow with its zoomed rows.
func TestZoomGrowsPopupCard(t *testing.T) {
	p := popupState{spec: popupSpec{Content: "hover text", Width: 300}}
	double := func(v int) int { return 2 * v }
	plain := p.box(2000, 2000, func(v int) int { return v })
	if zoomed := p.box(2000, 2000, double); zoomed.Width != 2*plain.Width {
		t.Fatalf("zoomed popup width = %d, want %d", zoomed.Width, 2*plain.Width)
	}
}

package app

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

// 7.13, 7.18: hovering a marker shows its label, also after scrolling.
func TestCoverageHoverAfterScroll(t *testing.T) {
	a, root := coverageProject(t)
	ctx := context.Background()
	writeTestFiles(t, root, map[string]string{"calc/calc.go": coverageCalc + strings.Repeat("\n// filler", 80) + "\n"})
	a.openFile("calc/calc.go")
	runCoverage(t, a)
	marker := func(label string) ownframe.Box {
		t.Helper()
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		for _, box := range a.page.Boxes() {
			if strings.HasPrefix(box.ID, "covm-") && strings.HasSuffix(box.ID, "|"+label) && box.W > 0 {
				return box
			}
		}
		t.Fatalf("no marker %q", label)
		return ownframe.Box{}
	}
	hover := func(label string) {
		t.Helper()
		if _, err := a.onHover(ctx, ownframe.Box{}, marker(label)); err != nil {
			t.Fatal(err)
		}
		if tip := a.view.CommitTip; !tip.Show || len(tip.Lines) != 1 || tip.Lines[0] != label {
			t.Fatalf("tip = %+v", tip)
		}
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		for _, box := range a.page.Boxes() {
			if box.ID == "commit-tip-float" && box.W > 0 && box.H > 0 {
				return
			}
		}
		t.Fatal("card not laid out")
	}
	hover("Not covered")
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		writeShot(t, a, "coverage-hover")
	}
	if _, err := a.onHover(ctx, ownframe.Box{}, ownframe.Box{}); err != nil || a.view.CommitTip.Show {
		t.Fatal("card stayed", err)
	}
	if err := a.scrollToPatched(ctx, a.zx(rowH)*3); err != nil {
		t.Fatal(err)
	}
	hover("Partly covered")
}

// A command given before the first discovery finishes runs when it does.
func TestCoverageCommandDuringFirstDiscovery(t *testing.T) {
	_, root := coverageProject(t)
	a, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	ctx := context.Background()
	a.Page().SetSize(1280, 800)
	if err := a.coverageCommand(ctx, "run-all"); err != nil {
		t.Fatal(err)
	}
	if a.tests.queued != "all" || !a.tests.queuedCover || a.confirmOpen {
		t.Fatalf("queued %q confirm %v", a.tests.queued, a.confirmOpen)
	}
	waitTests(t, a, "the queued command", func() bool { return a.confirmOpen })
	if a.confirmTitle != "Run tests with coverage?" || a.tests.cover {
		t.Fatalf("confirm %q cover %v", a.confirmTitle, a.tests.cover)
	}
}

package app

import (
	"context"
	"fmt"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func lbRepo(tb testing.TB, files map[string]string) string {
	tb.Helper()
	dir := tb.TempDir()
	benchRunGit(tb, dir, "init", "-q")
	benchRunGit(tb, dir, "config", "user.email", "t@example.com")
	benchRunGit(tb, dir, "config", "user.name", "T")
	for name, text := range files {
		lbWrite(tb, dir, name, text)
	}
	benchRunGit(tb, dir, "add", "-A")
	benchRunGit(tb, dir, "commit", "-q", "-m", "initial")

	return dir
}

func lbRewrite(s string) string { return strings.ReplaceAll(s, "//", "##") }

// Each patch shape on an editable 4 MiB file must be listed, and either shown
// or explained; a one-line change at the end must be shown.
func TestLargeBoundaryPatches(t *testing.T) {
	big := lbContent(4*lbMiB, 64)
	for _, e := range []struct {
		name, next string
		files      int
	}{
		{"identical", big, 0},
		{"last-line", strings.Replace(big, lbToken, "changed", 1), 1},
		{"rewrite", lbRewrite(big), 1},
		{"deletion", "", 1},
	} {
		t.Run(e.name, func(t *testing.T) {
			defer debug.FreeOSMemory()
			dir := lbRepo(t, map[string]string{"f.go": big})
			lbWrite(t, dir, "f.go", e.next)
			app := lbApp(t, dir)
			ctx := context.Background()
			start := time.Now()
			app.ReloadChanges(ctx, false)
			app.setMode(ctx, "changes")
			if len(app.changes.Files) > 0 {
				app.selectDiff("f.go")
			}
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}
			took := time.Since(start)

			if len(app.changes.Files) != e.files {
				t.Fatalf("changed files = %d, want %d", len(app.changes.Files), e.files)
			}
			if e.files == 0 {
				t.Logf("PATCH %-10s files=0 took=%s", e.name, took)

				return
			}
			f := app.changes.Files[0]
			rows := app.view.Diff.Rows
			note := ""
			for _, r := range rows {
				if r.Kind == rowMeta {
					note = r.Hunk
				}
			}
			t.Logf("PATCH %-10s add=%d del=%d oversized=%v diffBytes=%d rows=%d note=%q took=%s",
				e.name, f.Add, f.Del, f.Oversized, f.DiffBytes, len(rows), note, took)
			if len(rows) == 0 {
				t.Error("no rows and no note")
			}
			// A diff past 512 KiB drops word highlights and must say so
			// where the reader is, which is where the pane opens.
			if e.name == "rewrite" || e.name == "deletion" {
				openedAt := app.scrollY
				app.scrollY = 0
				app.view = app.buildView()
				top := ""
				if len(app.view.Diff.Rows) > 0 && app.view.Diff.Rows[0].Kind == rowMeta {
					top = app.view.Diff.Rows[0].Hunk
				}
				t.Logf("PATCH %-10s openedAtScrollY=%d rowHeight=%d noteAtTop=%q", e.name, openedAt, app.zx(rowH), top)
				if note == "" {
					t.Errorf("reduced-detail note is not visible when the diff opens (scrollY %d; note at top: %q)", openedAt, top)
				}
			}
			if e.name == "last-line" && (f.Oversized || f.Add != 1 || f.Del != 1) {
				t.Errorf("one-line change: oversized=%v add=%d del=%d", f.Oversized, f.Add, f.Del)
			}
		})
	}
}

func TestLargeBoundaryManyFiles(t *testing.T) {
	const n = 200
	files := map[string]string{}
	for i := range n {
		files[fmt.Sprintf("f%03d.go", i)] = lbContent(8*lbKiB, 64)
	}
	dir := lbRepo(t, files)
	for name, text := range files {
		lbWrite(t, dir, name, lbRewrite(text))
	}
	app := lbApp(t, dir)
	ctx := context.Background()
	start := time.Now()
	app.ReloadChanges(ctx, false)
	app.setMode(ctx, "changes")
	app.selectDiff("f199.go")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("PATCH many-files listed=%d rows=%d took=%s note=%q", len(app.changes.Files), len(app.view.Diff.Rows), time.Since(start), app.changes.Note)
	if len(app.changes.Files) != n {
		t.Errorf("changed files = %d, want %d", len(app.changes.Files), n)
	}
	if len(app.view.Diff.Rows) == 0 {
		t.Error("last file has no rows")
	}
}

package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const largeDiffLines = 100000

// largeDiffText is 100,000 lines of 37 bytes, just under 4 MiB.
func largeDiffText(tag string) string {
	var b strings.Builder
	b.Grow(largeDiffLines * 37)
	for i := 1; i <= largeDiffLines; i++ {
		fmt.Fprintf(&b, "%s := value(%06d) // %s\n", tag, i, strings.Repeat("x", 14))
	}

	return b.String()
}

func largeDiffRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "Code View Test")
	runGit(t, dir, "config", "user.email", "code-view@example.com")
	writeFile(t, dir, "big.go", largeDiffText("old"))
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "old")

	return dir
}

func heapMB() float64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	return float64(m.HeapAlloc) / (1 << 20)
}

func assertFullRewrite(t *testing.T, file changedFile) {
	t.Helper()
	if file.Oversized || file.DiffTruncated || file.Add != largeDiffLines || file.Del != largeDiffLines {
		t.Fatalf("add %d del %d bytes %d oversized %v truncated %v", file.Add, file.Del, file.DiffBytes, file.Oversized, file.DiffTruncated)
	}

	for _, split := range []bool{false, true} {
		start := time.Now()
		var rows []diffRow
		if split {
			rows = diffRowsSplit(file, langGo)
		} else {
			rows = diffRowsUnified(file, langGo)
		}
		built := time.Since(start)
		start = time.Now()
		wrapped := wrapDiffRows(rows, 120, 60, true)
		t.Logf("split=%v rows=%d build=%v wrap=%v", split, len(rows), built, time.Since(start))

		if len(wrapped) != len(rows) {
			t.Fatalf("wrapped = %d, rows = %d", len(wrapped), len(rows))
		}
		if rows[0].Kind != rowMeta || !strings.Contains(rows[0].Hunk, "Reduced detail") {
			t.Fatalf("first row = %+v, want the reduced-detail note", rows[0])
		}

		last := rows[len(rows)-1]
		if split {
			if last.LeftNo != "100000" || last.RightNo != "100000" || last.EditLine != largeDiffLines {
				t.Fatalf("last split row = %+v", last)
			}
			continue
		}
		if last.NewNo != "100000" || last.EditID != "diff-edit-line-100000" {
			t.Fatalf("last row = %+v", last)
		}
		del := rows[len(rows)-largeDiffLines-1]
		if del.OldNo != "100000" || del.EditLine != 1 || del.EditID != "diff-edit-line-del-100000" {
			t.Fatalf("last deleted row = %+v", del)
		}
	}
}

func TestLargeDiffCompareTwoEditableFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.go", largeDiffText("old"))
	writeFile(t, dir, "b.go", largeDiffText("new"))
	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)

	before := heapMB()
	start := time.Now()
	changes, err := loadFileCompareChanges(a.ws, "a.go", "b.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("compare load=%v retained=%.0f MB", time.Since(start), heapMB()-before)
	assertFullRewrite(t, changes.Files[0])
	if !strings.Contains(changes.Note, "Too many differences") {
		t.Fatalf("note = %q", changes.Note)
	}

	writeFile(t, dir, "c.go", strings.Repeat("y\n", maxDiffLines+1))
	if _, err := loadFileCompareChanges(a.ws, "a.go", "c.go"); err == nil || !strings.Contains(err.Error(), "100000 lines") {
		t.Fatalf("err = %v, want the line limit", err)
	}
}

func TestLargeDiffCommitPatchIsNotTruncated(t *testing.T) {
	dir := largeDiffRepo(t)
	writeFile(t, dir, "big.go", largeDiffText("new"))
	runGit(t, dir, "commit", "-q", "-am", "rewrite")
	hash := runGit(t, dir, "rev-parse", "HEAD")

	before := heapMB()
	start := time.Now()
	file, err := loadCommitFile(t.Context(), dir, hash, "big.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("commit load=%v retained=%.0f MB bytes=%d", time.Since(start), heapMB()-before, file.DiffBytes)
	assertFullRewrite(t, *file)
}

// The last line of a 100,000-line file renders with its true numbers, gets
// syntax colors on screen only, and stages alone.
func TestLargeDiffViewScrollAndStageLastLine(t *testing.T) {
	dir := largeDiffRepo(t)
	next := strings.Replace(largeDiffText("old"), "value(100000)", "other(100000)", 1)
	next = strings.Replace(next, "value(000001)", "other(000001)", 1)
	writeFile(t, dir, "big.go", next)

	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	ctx := context.Background()
	a.Page().SetSize(1400, 900)
	a.ReloadChanges(ctx, false)
	a.setMode(ctx, "changes")
	a.selectDiff("big.go")
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if err := a.stageLines(ctx, lineTarget{OldNo: largeDiffLines, NewNo: largeDiffLines}, false); err != nil {
		t.Fatal(err)
	}
	cached := runGit(t, dir, "diff", "--cached", "-U0")
	if !strings.Contains(cached, "@@ -100000 +100000 @@") || strings.Contains(cached, "other(000001)") {
		t.Fatalf("cached diff = %q", cached)
	}
}

func TestLargeDiffViewRendersWindowOfFullRewrite(t *testing.T) {
	dir := largeDiffRepo(t)
	writeFile(t, dir, "big.go", largeDiffText("new"))

	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	ctx := context.Background()
	a.Page().SetSize(1400, 900)

	before := heapMB()
	start := time.Now()
	a.ReloadChanges(ctx, false)
	loaded := time.Since(start)
	start = time.Now()
	a.setMode(ctx, "changes")
	a.selectDiff("big.go")
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	t.Logf("reload=%v first paint=%v retained=%.0f MB", loaded, time.Since(start), heapMB()-before)

	view := a.View().Diff
	if len(view.Rows) == 0 || len(view.Rows) > 200 {
		t.Fatalf("visible rows = %d", len(view.Rows))
	}
	colored := false
	for _, row := range view.Rows {
		for _, seg := range row.Left {
			colored = colored || seg.Class != ""
		}
	}
	if !colored {
		t.Fatal("visible rows have no syntax colors")
	}
	for _, row := range a.diffRows {
		if len(row.Left) > 1 {
			t.Fatalf("cached row is highlighted: %+v", row)
		}
	}

	start = time.Now()
	for i := range 20 {
		a.scrollTo((i + 1) * 5000 * a.zx(rowH))
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("scroll+paint avg=%v", time.Since(start)/20)

	rows := a.View().Diff.Rows
	if len(rows) == 0 || rows[len(rows)-1].NewNo == "" {
		t.Fatalf("no tail rows after scrolling: %d", len(rows))
	}

	if shot := os.Getenv("LARGE_DIFF_SHOT"); shot != "" {
		a.scrollTo(0)
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		writeShot(t, a, filepath.Base(shot))
	}
}

func TestLargeDiffWordPairingBounds(t *testing.T) {
	raw := "diff --git a/a.txt b/a.txt\n@@ -1 +1 @@\n-one two\n+one six\n"
	if file := parseDiff(raw)[0]; !file.Hunks[0].Lines[1].Emph {
		t.Fatal("small diff lost word emphasis")
	}

	pad := strings.Repeat(" "+strings.Repeat("c", 100)+"\n", 6000)
	big := parseDiff("diff --git a/a.txt b/a.txt\n@@ -1,6001 +1,6001 @@\n-one two\n+one six\n" + pad)[0]
	if big.Oversized || !reducedDiff(big) || big.Hunks[0].Lines[1].Emph {
		t.Fatalf("oversized %v reduced %v emph %v", big.Oversized, reducedDiff(big), big.Hunks[0].Lines[1].Emph)
	}
}

// Tabs are expanded for display but the budget counts source bytes.
func TestLargeDiffBudgetIgnoresTabExpansion(t *testing.T) {
	file := parseDiff("diff --git a/a b/a\n@@ -0,0 +1 @@\n+\t\tx\n")[0]
	if file.DiffBytes != len("\n")+len("\t\tx\n") || file.DiffMaxLine != 3 {
		t.Fatalf("bytes %d longest %d", file.DiffBytes, file.DiffMaxLine)
	}
}

func TestLargeDiffPatchCacheStaysUnderByteBudget(t *testing.T) {
	l := &commitPatchLoader{capacity: maxCommitPatchCache, cache: map[string]*changedFile{}}
	for i := range 10 {
		l.store(fmt.Sprint(i), &changedFile{DiffBytes: 8 << 20})
	}
	if got := patchCacheBytes(l.cache, l.order); got > maxCommitCacheBytes || len(l.cache) != 4 {
		t.Fatalf("cache = %d bytes, %d patches", got, len(l.cache))
	}
}

package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
	"github.com/chinmay-sawant/own-code/internal/search"
)

// largeSearchText is exactly size bytes of short lines whose last line holds
// the only needle. It returns that line's 1-based number.
func largeSearchText(size int) (string, int) {
	const filler = "filler line with nothing of interest in it, 63 bytes long ....\n"
	const last = "    xx zebra_token42 yy\n"

	var b strings.Builder
	lines := 0
	for b.Len()+len(filler)+len(last) <= size {
		b.WriteString(filler)
		lines++
	}
	if pad := size - b.Len() - len(last); pad > 0 {
		b.WriteString(strings.Repeat("p", pad-1) + "\n")
		lines++
	}
	b.WriteString(last)

	return b.String(), lines + 1
}

func largeSearchRun(t *testing.T, a *App) {
	t.Helper()

	a.runWorkspaceSearch(context.Background())
	for deadline := time.Now().Add(30 * time.Second); !a.receiveSearch(context.Background()); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("search did not finish")
		}
	}
}

// TestLargeSearchLastLineOfMaxFile puts the only match at the end of a 4 MiB
// file: every mode, lazy and loaded, with and without rg, then navigates.
func TestLargeSearchLastLineOfMaxFile(t *testing.T) {
	text, wantLine := largeSearchText(filelimit.EditBytes)
	if len(text) != filelimit.EditBytes || wantLine > filelimit.EditLines {
		t.Fatalf("fixture = %d bytes, %d lines", len(text), wantLine)
	}
	_, rgErr := exec.LookPath("rg")

	for _, withRg := range []bool{true, false} {
		if withRg && rgErr != nil {
			t.Log("rg not installed; skipping the rg half")

			continue
		}
		for _, mode := range []struct {
			name, query string
			regex, word bool
		}{
			{"literal", "zebra_token42", false, false},
			{"word", "zebra_token42", false, true},
			{"regex", `zebra_\w+\d{2}`, true, false},
		} {
			for _, lazy := range []bool{true, false} {
				name := mode.name + "/rg=" + strconv.FormatBool(withRg) + "/lazy=" + strconv.FormatBool(lazy)
				t.Run(name, func(t *testing.T) {
					a := replaceTestApp(t, map[string]string{"big.txt": text})
					if !withRg {
						t.Setenv("PATH", t.TempDir())
					}
					a.ws.Lazy = lazy
					a.searchQuery, a.searchRegex, a.searchWholeWord = mode.query, mode.regex, mode.word

					started := time.Now()
					largeSearchRun(t, a)
					t.Logf("search took %v: %q", time.Since(started), a.searchNote)

					if len(a.searchHits) != 1 {
						t.Fatalf("hits = %d note = %q", len(a.searchHits), a.searchNote)
					}
					hit := a.searchHits[0]
					if hit.Path != "big.txt" || hit.Line != wantLine || hit.Col != 8 || hit.Match != "zebra_token42" {
						t.Fatalf("hit = %+v, want line %d col 8", hit, wantLine)
					}
					usedRg := strings.Contains(a.searchNote, "Searched disk")
					if want := withRg && lazy && !mode.regex && !mode.word; usedRg != want {
						t.Fatalf("used rg = %v, want %v (%q)", usedRg, want, a.searchNote)
					}

					a.openSearchHit(0)
					doc := a.activeDoc()
					if doc == nil || doc.Path != "big.txt" || !doc.CanEdit() || !strings.Contains(doc.Lines[hit.Line-1], hit.Match) {
						t.Fatalf("navigation failed: %+v", doc != nil)
					}
					if want := a.rowOfLine(doc, a.activeGroup(), hit.Line-1) * a.zx(rowH); a.scrollY == 0 || a.scrollY > want {
						t.Fatalf("scrollY = %d, want at most %d and past the top", a.scrollY, want)
					}
				})
			}
		}
	}
}

// TestLargeSearchEligibilityMatchesOpen checks search accepts exactly the
// files the editor opens for editing, at every edge and for every encoding.
func TestLargeSearchEligibilityMatchesOpen(t *testing.T) {
	sized := func(n int) string { s, _ := largeSearchText(n); return s }
	lines := func(n int) string { return strings.Repeat("x\n", n-1) + "zebra_token42\n" }
	long := func(n int) string { return strings.Repeat("x", n-len("zebra_token42")) + "zebra_token42\n" }
	encode := func(enc, eol string) string {
		raw, err := encodeText("one\nzebra_token42\n", enc, eol)
		if err != nil {
			t.Fatal(err)
		}

		return string(raw)
	}
	files := map[string]string{
		"b-1": sized(filelimit.EditBytes - 1), "b": sized(filelimit.EditBytes), "b+1": sized(filelimit.EditBytes + 1),
		"l-1": lines(filelimit.EditLines - 1), "l": lines(filelimit.EditLines), "l+1": lines(filelimit.EditLines + 1),
		"w-1": long(filelimit.LineBytes - 1), "w": long(filelimit.LineBytes), "w+1": long(filelimit.LineBytes + 1),
		"u16le": encode(encUTF16LEBOM, eolLF), "u16be": encode(encUTF16BEBOM, eolCRLF), "u16": encode(encUTF16LE, eolLF),
		"bom": encode(encUTF8BOM, eolCRLF), "crlf": encode(encUTF8, eolCRLF), "cr": "one\rzebra_token42\r",
		"latin1": "caf\xe9\nzebra_token42\n", "binary": "zebra_token42\x00\x01",
	}
	a := replaceTestApp(t, files)

	res := searchWorkspaceOpts(context.Background(), a.ws, "zebra_token42$", searchOpts{Regex: true}, 0, 0)
	found := map[string]bool{}
	for _, hit := range res.Hits {
		found[hit.Path] = true
	}
	for name := range files {
		doc := a.ws.openDoc(name)
		want := doc.CanEdit() && name != "binary"
		// The fixed text ends "yy", not the needle.
		if strings.HasPrefix(name, "b") && len(name) <= 3 {
			continue
		}
		if found[name] != want {
			t.Errorf("%s: found = %v, editable = %v (%s)", name, found[name], want, doc.Err)
		}
	}
	if res.Skipped.Large != 3 || res.Skipped.Binary != 1 || !strings.Contains(workspaceReplaceNote(res), "Skipped 3 files "+search.SkippedLargeNote) {
		t.Errorf("skipped = %+v note = %q", res.Skipped, res.Note)
	}

	res = searchWorkspaceOpts(context.Background(), a.ws, "zebra_token42 yy", searchOpts{}, 0, 0)
	if len(res.Hits) != 2 || res.Hits[0].Path != "b" || res.Hits[1].Path != "b-1" {
		t.Errorf("byte edge hits = %+v", res.Hits)
	}
}

// TestLargeSearchRipgrep covers the disk search: arguments, caps versus
// skipped files, ignored files, literal queries, columns and cancellation.
func TestLargeSearchRipgrep(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	writeFile(t, dir, ".gitignore", "secret.txt\n")
	writeFile(t, dir, "secret.txt", "a.b(\n")
	writeFile(t, dir, "deep/er/meta.txt", "\taxb( then a.b( here\n") // literal, not a regex
	writeFile(t, dir, "many.txt", strings.Repeat("a.b(\n", search.DefaultPerFile+1))
	over, _ := largeSearchText(filelimit.EditBytes + 1)
	writeFile(t, dir, "over.txt", over+"a.b(\n")
	writeFile(t, dir, "wide.txt", "a.b("+strings.Repeat("y", filelimit.LineBytes)+"\n")
	writeFile(t, dir, "huge-line.txt", strings.Repeat("a.b( ", 600000)+"\n")
	writeFile(t, dir, "tall.txt", strings.Repeat("a.b(\n", filelimit.EditLines+1))

	res, ok := searchRipgrepProgress(context.Background(), dir, "a.b(", true, 0, nil)
	if !ok {
		t.Fatal("rg search failed")
	}
	perFile := map[string]int{}
	for _, hit := range res.Hits {
		perFile[hit.Path]++
		if hit.Path == "deep/er/meta.txt" && (hit.Col != 15 || hit.Before != "    axb( then ") {
			t.Errorf("column hit = %+v", hit)
		}
	}
	if len(perFile) != 2 || perFile["many.txt"] != search.DefaultPerFile || perFile["deep/er/meta.txt"] != 1 {
		t.Fatalf("hits per file = %v", perFile)
	}
	// wide, huge-line and tall are matched and refused; over is never read.
	if !res.Truncated || res.Skipped.Large != 3 || res.Total != len(res.Hits) || !strings.Contains(res.Note, "more than 8 matches") ||
		!strings.Contains(res.Note, "Files over 4 MB") || !strings.Contains(workspaceReplaceNote(res), "Skipped 3 files") {
		t.Fatalf("result = truncated %v skipped %+v total %d note %q", res.Truncated, res.Skipped, res.Total, res.Note)
	}

	// The total cap stops early without hanging on the unread output.
	res, _ = searchRipgrepProgress(context.Background(), dir, "a.b(", true, 3, nil)
	if len(res.Hits) != 3 || !res.Truncated || !strings.Contains(res.Note, "first 3 matches") {
		t.Fatalf("capped = %d %v %q", len(res.Hits), res.Truncated, res.Note)
	}

	none, ok := searchRipgrepProgress(context.Background(), dir, "absent_everywhere", true, 0, nil)
	if !ok || len(none.Hits) != 0 {
		t.Fatalf("no match must not fall back to loaded files: ok=%v %+v", ok, none)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	stopped, ok := searchRipgrepProgress(ctx, dir, "a.b(", true, 0, nil)
	if ok && stopped.Note != workspaceSearchCancelNote {
		t.Fatalf("cancelled = %+v", stopped)
	}
}

func TestLargeSearchQuickOpenListsViewableFiles(t *testing.T) {
	dir := t.TempDir()
	over, _ := largeSearchText(filelimit.EditBytes + 1)
	writeFile(t, dir, "readonly.txt", over)
	writeFile(t, dir, "over-view.txt", "")
	if err := os.Truncate(filepath.Join(dir, "over-view.txt"), filelimit.ViewBytes+1); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{os.Getenv("PATH"), t.TempDir()} { // rg, then the walk
		t.Setenv("PATH", path)
		paths, err := diskSearchFiles(context.Background(), dir)
		if err != nil || len(paths) != 1 || paths[0] != "readonly.txt" {
			t.Fatalf("paths = %v err = %v", paths, err)
		}
	}
}

// TestLargeSearchMeasureNoMatch records the cost of a miss over 4 MiB files.
func TestLargeSearchMeasureNoMatch(t *testing.T) {
	text, _ := largeSearchText(filelimit.EditBytes)
	files := map[string]string{}
	for i := range 4 {
		files["f"+strconv.Itoa(i)+".txt"] = text
	}
	a := replaceTestApp(t, files)

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	started := time.Now()
	res := searchWorkspaceOpts(context.Background(), a.ws, "absent", searchOpts{}, 0, 0)
	took := time.Since(started)
	runtime.ReadMemStats(&after)
	runtime.GC()
	var idle runtime.MemStats
	runtime.ReadMemStats(&idle)
	t.Logf("no match over 16 MiB: %v, allocated %d MiB, heap %d -> %d MiB after GC",
		took, (after.TotalAlloc-before.TotalAlloc)>>20, before.HeapAlloc>>20, idle.HeapAlloc>>20)
	if len(res.Hits) != 0 || res.Skipped.Total() != 0 {
		t.Fatalf("result = %+v", res)
	}

	ctx := &countdownContext{Context: context.Background(), remaining: 100}
	started = time.Now()
	res = searchWorkspaceOpts(ctx, a.ws, "absent", searchOpts{}, 0, 0)
	t.Logf("cancel after 100 lines returned in %v", time.Since(started))
	if res.Note != workspaceSearchCancelNote {
		t.Fatalf("note = %q", res.Note)
	}
}

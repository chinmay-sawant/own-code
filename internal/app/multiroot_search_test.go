package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
)

func multiRootSearchApp(t *testing.T, extra map[string]string) (*App, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	manifest, base := multiRootFixture(t)

	for rel, text := range extra {
		path := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })

	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	return a, base
}

func waitMultiRoot(t *testing.T, what string, step func() bool) {
	t.Helper()

	for deadline := time.Now().Add(10 * time.Second); !step(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func searchFor(t *testing.T, a *App, query string) []string {
	t.Helper()
	a.searchOpen, a.searchQuery = true, query
	a.runWorkspaceSearch(context.Background())
	waitMultiRoot(t, "search", func() bool {
		a.receiveSearch(context.Background())

		return !a.searchBusy
	})

	var paths []string
	for _, h := range a.searchHits {
		paths = append(paths, h.Path)
	}

	return paths
}

func TestMultiRootSearchNarrowReplaceUndo(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep not installed")
	}
	a, base := multiRootSearchApp(t, map[string]string{
		"own-code/pkg/a.txt":  "needle one\n",
		"ownframe/pkg/a.txt":  "needle two\n",
		"blinkless/pkg/a.txt": "needle three\n",
		"own-code/nested/n":   "needle nested\n",
	})
	ctx := context.Background()

	// Nothing was expanded: the disk search covers every folder, in manifest
	// order, and attributes the nested folder's file to the nested root only.
	want := []string{"own-code/pkg/a.txt", "ownframe/pkg/a.txt", "blinkless/pkg/a.txt", "nested/n"}
	for range 3 {
		if got := searchFor(t, a, "needle"); !slices.Equal(got, want) {
			t.Fatalf("hits = %v", got)
		}
	}
	if !strings.HasPrefix(a.searchNote, "Partial results: gone unavailable.") {
		t.Fatalf("note = %q", a.searchNote)
	}

	for a.multiSearch.search != "ownframe" {
		a.cycleSearchRoot(ctx)
	}
	if got := searchFor(t, a, "needle"); !slices.Equal(got, []string{"ownframe/pkg/a.txt"}) {
		t.Fatalf("narrowed hits = %v", got)
	}
	if view := a.searchViewState(); view.Root.Label != "ownframe" || !view.Root.Show {
		t.Fatalf("root bar = %+v", view.Root)
	}

	a.searchReplace = "pin"
	if err := a.startReplaceScan(ctx); err != nil {
		t.Fatal(err)
	}
	waitMultiRoot(t, "replace scan", func() bool {
		a.receiveReplaceScan(ctx)

		return !a.replaceBusy
	})
	if !a.confirmOpen || !slices.Equal(a.confirmPaths, []string{"ownframe/pkg/a.txt"}) {
		t.Fatalf("preview = %v open=%v", a.confirmPaths, a.confirmOpen)
	}
	a.closeConfirm()
	if err := a.startReplaceApply(ctx); err != nil {
		t.Fatal(err)
	}
	waitMultiRoot(t, "replace apply", func() bool {
		a.receiveReplaceApply(ctx)

		return !a.replaceBusy
	})

	check := func(repo, want string) {
		t.Helper()
		if got := readText(t, filepath.Join(base, repo, "pkg", "a.txt")); got != want+"\n" {
			t.Errorf("%s = %q, want %q", repo, got, want)
		}
	}
	check("ownframe", "pin two")
	check("own-code", "needle one")
	check("blinkless", "needle three")
	if len(a.replaceJournal) != 1 || a.replaceJournal[0].Path != "ownframe/pkg/a.txt" ||
		a.replaceJournal[0].Target != filepath.Join(base, "ownframe", "pkg", "a.txt") {
		t.Fatalf("journal = %+v", a.replaceJournal)
	}

	// An undo while the folder is gone keeps the entry for later.
	away := filepath.Join(base, "away")
	if err := os.Rename(filepath.Join(base, "ownframe"), away); err != nil {
		t.Fatal(err)
	}
	if err := a.undoWorkspaceReplace(ctx); err != nil {
		t.Fatal(err)
	}
	if len(a.replaceJournal) != 1 || !a.replaceJournalOK {
		t.Fatalf("journal lost: %+v", a.replaceJournal)
	}
	if err := os.Rename(away, filepath.Join(base, "ownframe")); err != nil {
		t.Fatal(err)
	}
	if err := a.undoWorkspaceReplace(ctx); err != nil {
		t.Fatal(err)
	}
	check("ownframe", "needle two")
	if len(a.replaceJournal) != 0 {
		t.Fatalf("journal = %+v", a.replaceJournal)
	}
}

func TestMultiRootReplaceAllRootsAndAliasGuard(t *testing.T) {
	a, base := multiRootSearchApp(t, map[string]string{
		"own-code/nested/n": "needle nested\n",
		"ownframe/pkg/a":    "needle two\n",
	})
	ctx := context.Background()
	a.searchQuery, a.searchReplace = "needle", "pin"

	plan, err := a.replaceRescan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(plan.Files, []string{"ownframe/pkg/a", "nested/n"}) || !strings.Contains(plan.Partial, "gone") {
		t.Fatalf("plan = %v %q", plan.Files, plan.Partial)
	}

	// Unsaved text held under the parent's path blocks the nested path.
	a.dirty["own-code/nested/n"] = true
	if got := a.replaceBlockedFiles(plan.Files); !slices.Equal(got, []string{"nested/n"}) {
		t.Fatalf("blocked = %v", got)
	}
	delete(a.dirty, "own-code/nested/n")

	if err := a.applyWorkspaceReplace(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, filepath.Join(base, "own-code", "nested", "n")); got != "pin nested\n" {
		t.Fatalf("nested = %q", got)
	}
	if err := a.undoWorkspaceReplace(ctx); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, filepath.Join(base, "ownframe", "pkg", "a")); got != "needle two\n" {
		t.Fatalf("ownframe = %q", got)
	}
}

func TestMultiRootSearchFairShare(t *testing.T) {
	big := map[string]string{}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l", "m", "n", "o", "p", "q", "r", "s", "t", "u", "v", "w", "x", "y", "z", "za", "zb", "zc", "zd"} {
		big["own-code/"+name+".txt"] = strings.Repeat("needle\n", 8)
	}
	big["blinkless/z.txt"] = "needle\n"
	a, _ := multiRootSearchApp(t, big)

	got := searchFor(t, a, "needle")
	if len(got) != workspaceSearchLimit || got[len(got)-1] != "blinkless/z.txt" || got[0] != "own-code/a.txt" {
		t.Fatalf("%d hits, first %q last %q", len(got), got[0], got[len(got)-1])
	}
	if !a.searchTruncated {
		t.Fatal("cut list is not marked truncated")
	}
	if shares := fairShares([]int{500, 3, 500}, 11); !slices.Equal(shares, []int{4, 3, 4}) {
		t.Fatalf("shares = %v", shares)
	}
}

func TestMultiRootQuickOpenAndSymbols(t *testing.T) {
	a, _ := multiRootSearchApp(t, map[string]string{
		"own-code/a.go":  "package a\n\nfunc Target1() {}\n",
		"blinkless/b.go": "package b\n\nfunc Target2() {}\n",
	})

	files, err := diskSearchFiles(context.Background(), a.ws.Root)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"own-code/go.mod", "ownframe/go.mod", "blinkless/go.mod", "nested/go.mod"} {
		if !slices.Contains(files, want) {
			t.Errorf("quick open misses %s: %v", want, files)
		}
	}
	if slices.Contains(files, "own-code/nested/go.mod") {
		t.Error("nested file listed under its parent too")
	}

	symbols := func() string {
		a.symbolQuery, a.symbolScope = "Target", ""
		var out []string
		for _, s := range a.matchSymbols() {
			out = append(out, s.Path)
		}

		return strings.Join(out, ",")
	}
	if got := symbols(); got != "own-code/a.go,blinkless/b.go" {
		t.Fatalf("symbols = %s", got)
	}
	a.multiSearch.symbols = multiroot.RootID("blinkless")
	if got := symbols(); got != "blinkless/b.go" {
		t.Fatalf("filtered symbols = %s", got)
	}
}

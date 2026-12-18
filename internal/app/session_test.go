package app

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestSessionRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")

	want := sessionState{
		Root:          "/work/repo",
		Mode:          "changes",
		Recents:       []string{"README.md", "backend/probe.go"},
		Tabs:          []string{"README.md", "backend/probe.go"},
		Active:        1,
		Tabs2:         []string{"web/theme.css"},
		Active2:       0,
		FocusGroup:    1,
		Split:         true,
		SplitRatio:    0.62,
		Details:       true,
		DevTools:      false,
		Wrap:          false,
		Preview:       true,
		DiffSplit:     true,
		HistoryRatio:  0.47,
		HistoryManual: true,
	}

	if err := saveSession(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := loadSession(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, want)
	}

	if _, err := loadSession(""); err == nil {
		t.Fatal("load accepted an empty path")
	}

	if err := saveSession("", want); err == nil {
		t.Fatal("save accepted an empty path")
	}

	many := make([]string, sessionMaxPaths+5)
	for i := range many {
		many[i] = fmt.Sprintf("src/file-%02d.go", i)
	}

	if err := saveSession(path, sessionState{Recents: many, Tabs: many}); err != nil {
		t.Fatalf("save capped state: %v", err)
	}

	capped, err := loadSession(path)
	if err != nil {
		t.Fatalf("load capped state: %v", err)
	}

	// Tabs are unlimited and survive the round trip; recents stay budgeted.
	if len(capped.Tabs) != len(many) {
		t.Fatalf("tabs = %d, want all %d", len(capped.Tabs), len(many))
	}

	if len(capped.Recents) != sessionMaxPaths {
		t.Fatalf("recents = %d, want cap %d", len(capped.Recents), sessionMaxPaths)
	}

	leftovers, err := filepath.Glob(filepath.Join(dir, ".session-*"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}

	if len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

func TestSessionMissingIsZero(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "missing", "session.json")

	got, err := loadSession(path)
	if err != nil {
		t.Fatalf("missing file returned an error: %v", err)
	}

	if !reflect.DeepEqual(got, sessionState{}) {
		t.Fatalf("missing file state = %+v, want zero", got)
	}
}

func TestSessionCorrupt(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"broken": "{not json",
		"empty":  "",
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "session.json")
			if err := os.WriteFile(path, []byte(body), sessionFileMode); err != nil {
				t.Fatalf("write corrupt file: %v", err)
			}

			got, err := loadSession(path)
			if err == nil {
				t.Fatal("corrupt file loaded without an error")
			}

			if !strings.Contains(err.Error(), "session") || !strings.Contains(err.Error(), "decode") {
				t.Fatalf("error is not descriptive: %v", err)
			}

			if !reflect.DeepEqual(got, sessionState{}) {
				t.Fatalf("corrupt file state = %+v, want zero", got)
			}
		})
	}
}

func TestSessionSanitizes(t *testing.T) {
	t.Parallel()

	raw := sessionState{
		Mode: "changes",
		Recents: []string{
			" README.md ",
			"",
			"README.md",
			"/etc/passwd",
			"../secret",
			"backend/probe.go",
			"backend/../web/theme.css",
			`C:\Users\me\secret`,
		},
		Tabs: []string{
			"README.md",
			"README.md",
			"",
			"/abs.go",
			"a/../b.go",
			"web/theme.css",
			"config/services.yaml",
			"backend/probe.go",
		},
		Active:        99,
		Tabs2:         []string{"backend/server.go", "backend/server.go", `C:\Users\me\secret`},
		Active2:       -7,
		FocusGroup:    9,
		Split:         true,
		SplitRatio:    2,
		Details:       true,
		DevTools:      true,
		Wrap:          true,
		Preview:       true,
		DiffSplit:     true,
		HistoryRatio:  -3,
		HistoryManual: true,
	}

	want := sessionState{
		Root:          "/work/repo",
		Mode:          "changes",
		Recents:       []string{"README.md", "backend/probe.go"},
		Tabs:          []string{"README.md", "web/theme.css", "config/services.yaml", "backend/probe.go"},
		Active:        3,
		Tabs2:         []string{"backend/server.go"},
		Active2:       0,
		FocusGroup:    1,
		Split:         true,
		SplitRatio:    sessionSplitMax,
		Details:       true,
		DevTools:      true,
		Wrap:          true,
		Preview:       true,
		DiffSplit:     true,
		HistoryRatio:  sessionHistoryMin,
		HistoryManual: true,
		Zoom:          1,
	}

	if got := raw.sanitize("/work/repo"); !reflect.DeepEqual(got, want) {
		t.Fatalf("sanitize:\n got %+v\nwant %+v", got, want)
	}

	low := sessionState{
		Root:         "  kept  ",
		Active:       -2,
		Active2:      99,
		FocusGroup:   -3,
		SplitRatio:   -1,
		HistoryRatio: 9,
	}.sanitize("ignored")

	if low.Root != "kept" || low.Active != 0 || low.Active2 != 0 || low.FocusGroup != 0 {
		t.Fatalf("indexes or root not clamped: %+v", low)
	}

	if low.SplitRatio != sessionSplitMin || low.HistoryRatio != sessionHistoryMax {
		t.Fatalf("ratios = %v and %v", low.SplitRatio, low.HistoryRatio)
	}

	if low.Zoom != 1 {
		t.Fatalf("zoom = %v, want 1", low.Zoom)
	}

	many := make([]string, sessionMaxPaths+3)
	for i := range many {
		many[i] = fmt.Sprintf("pkg/file-%02d.go", i)
	}

	capped := sessionState{Tabs: many, Recents: many}.sanitize("root")
	if len(capped.Tabs) != len(many) {
		t.Fatalf("sanitize tabs = %d, want all %d", len(capped.Tabs), len(many))
	}

	if len(capped.Recents) != sessionMaxPaths {
		t.Fatalf("sanitize recents = %d, want cap %d", len(capped.Recents), sessionMaxPaths)
	}
}

func TestSessionDefaultPathIsPerRoot(t *testing.T) {
	t.Parallel()

	firstRoot := t.TempDir()
	secondRoot := t.TempDir()

	first, err := defaultSessionPath(firstRoot)
	if err != nil {
		t.Fatalf("first path: %v", err)
	}

	again, err := defaultSessionPath(firstRoot)
	if err != nil {
		t.Fatalf("repeat path: %v", err)
	}

	second, err := defaultSessionPath(secondRoot)
	if err != nil {
		t.Fatalf("second path: %v", err)
	}

	if first != again {
		t.Fatalf("same root changed path: %q then %q", first, again)
	}

	if first == second {
		t.Fatalf("two roots share one session file: %q", first)
	}

	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("config dir: %v", err)
	}

	if want := filepath.Join(base, "ownframe", "code-view"); filepath.Dir(first) != want {
		t.Fatalf("session dir = %q, want %q", filepath.Dir(first), want)
	}

	abs, err := filepath.Abs(firstRoot)
	if err != nil {
		t.Fatalf("absolute root: %v", err)
	}

	sum := sha256.Sum256([]byte(filepath.Clean(abs)))
	wantName := "session-" + hex.EncodeToString(sum[:sessionHashBytes]) + ".json"

	if filepath.Base(first) != wantName {
		t.Fatalf("session name = %q, want %q", filepath.Base(first), wantName)
	}
}

func TestSessionFileMode(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Windows does not report Unix permission bits")
	}

	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "session.json")

	if err := saveSession(path, sessionState{Root: "/work/repo"}); err != nil {
		t.Fatalf("save: %v", err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat file: %v", err)
	}

	if got := info.Mode().Perm(); got != sessionFileMode {
		t.Fatalf("file mode = %#o, want %#o", got, sessionFileMode)
	}

	info, err = os.Stat(dir)
	if err != nil {
		t.Fatalf("stat dir: %v", err)
	}

	if got := info.Mode().Perm(); got != sessionDirMode {
		t.Fatalf("dir mode = %#o, want %#o", got, sessionDirMode)
	}

	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	if err := saveSession(path, sessionState{Root: "/work/repo", Wrap: true}); err != nil {
		t.Fatalf("overwrite: %v", err)
	}

	info, err = os.Stat(path)
	if err != nil {
		t.Fatalf("stat replaced file: %v", err)
	}

	if got := info.Mode().Perm(); got != sessionFileMode {
		t.Fatalf("replaced file mode = %#o, want %#o", got, sessionFileMode)
	}
}

func TestSessionMultiPaneAndAxisSanitizeAndRoundTrip(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")

	want := sessionState{
		Root:          "/work/repo",
		Mode:          "explorer",
		Tabs:          []string{"README.md"},
		Tabs2:         []string{"backend/server.go"},
		FocusGroup:    3,
		Split:         true,
		SplitRatio:    0.55,
		SplitAxis:     "grid",
		PaneCount:     4,
		SplitRowRatio: 0.42,
		ExtraGroups: []sessionGroupState{
			{Tabs: []string{"backend/store.go", "backend/probe.go"}, Active: 1},
			{Tabs: []string{"web/theme.css"}, Active: 0},
		},
		HistoryRatio: historyDefaultRatio,
	}

	if err := saveSession(path, want); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := loadSession(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("grid round trip:\n got %+v\nwant %+v", got, want)
	}

	sanitized := sessionState{
		SplitAxis:     "VERTICAL",
		PaneCount:     99,
		SplitRowRatio: 9.0,
		FocusGroup:    25,
		ExtraGroups: []sessionGroupState{
			{Tabs: []string{"/abs.go", "a.go", "a.go"}, Active: 10},
		},
	}.sanitize("/work/repo")

	if sanitized.SplitAxis != "vertical" {
		t.Fatalf("SplitAxis = %q, want vertical", sanitized.SplitAxis)
	}
	if sanitized.PaneCount != sessionMaxPanes {
		t.Fatalf("PaneCount = %d, want %d", sanitized.PaneCount, sessionMaxPanes)
	}
	if sanitized.SplitRowRatio != sessionSplitMax {
		t.Fatalf("SplitRowRatio = %v, want %v", sanitized.SplitRowRatio, sessionSplitMax)
	}
	if sanitized.FocusGroup != sessionMaxPanes-1 {
		t.Fatalf("FocusGroup = %d, want %d", sanitized.FocusGroup, sessionMaxPanes-1)
	}
	if len(sanitized.ExtraGroups) != 1 || len(sanitized.ExtraGroups[0].Tabs) != 1 || sanitized.ExtraGroups[0].Tabs[0] != "a.go" || sanitized.ExtraGroups[0].Active != 0 {
		t.Fatalf("ExtraGroups = %+v", sanitized.ExtraGroups)
	}

	low := sessionState{
		PaneCount:     1,
		SplitRowRatio: 0.01,
	}.sanitize("/work/repo")
	if low.PaneCount != 0 || low.SplitRowRatio != sessionSplitMin {
		t.Fatalf("low sanitize = %+v", low)
	}
}

func TestSessionRestoreVerticalAndGridSplit(t *testing.T) {
	// Vertical split persistence round-trip.
	first := newTestApp(t)
	first.toggleSplitAxis()
	first.openFileIn(0, "backend/server.go")
	first.openFileIn(1, "backend/store.go")
	first.setSplitRatio(0.62)
	first.setFocusGroup(1)

	vSnap := first.sessionState().sanitize(first.ws.Root)
	if vSnap.SplitAxis != "vertical" || !vSnap.Split {
		t.Fatalf("vertical snapshot = %+v", vSnap)
	}

	restoredV := newTestApp(t)
	restoredV.restoreStateWithFallback(vSnap, vSnap)
	if !restoredV.split || restoredV.SplitAxis() != splitAxisVertical || restoredV.splitRatio != 0.62 || restoredV.activeGroupIndex() != 1 {
		t.Fatalf("restored vertical = split:%v axis:%v ratio:%v focus:%d",
			restoredV.split, restoredV.SplitAxis(), restoredV.splitRatio, restoredV.activeGroupIndex())
	}

	// 4-pane grid persistence round-trip.
	grid := newTestApp(t)
	grid.setPaneCount(4)
	grid.openFileIn(0, "backend/server.go")
	grid.openFileIn(1, "backend/store.go")
	grid.openFileIn(2, "backend/probe.go")
	grid.openFileIn(2, "README.md")
	grid.openFileIn(3, "web/theme.css")
	grid.splitRatio = 0.45
	grid.splitRowRatio = 0.55
	grid.setFocusGroup(3)

	gSnap := grid.sessionState().sanitize(grid.ws.Root)
	if gSnap.SplitAxis != "grid" || gSnap.PaneCount != 4 || gSnap.SplitRowRatio != 0.55 || len(gSnap.ExtraGroups) != 2 {
		t.Fatalf("grid snapshot = %+v", gSnap)
	}

	restoredG := newTestApp(t)
	restoredG.restoreStateWithFallback(gSnap, gSnap)
	if !restoredG.split || restoredG.SplitAxis() != splitAxisGrid || restoredG.groupCount() != 4 {
		t.Fatalf("restored grid layout = split:%v axis:%v count:%d",
			restoredG.split, restoredG.SplitAxis(), restoredG.groupCount())
	}
	if restoredG.splitRatio != 0.45 || restoredG.splitRowRatio != 0.55 || restoredG.activeGroupIndex() != 3 {
		t.Fatalf("restored grid ratios/focus = ratio:%v rowRatio:%v focus:%d",
			restoredG.splitRatio, restoredG.splitRowRatio, restoredG.activeGroupIndex())
	}
	if g2 := restoredG.group(2); g2 == nil || len(g2.Tabs) != 2 || g2.ActivePath() != "README.md" {
		t.Fatalf("restored pane 3 = %+v", g2)
	}
	if g3 := restoredG.group(3); g3 == nil || len(g3.Tabs) != 2 || g3.ActivePath() != "web/theme.css" {
		t.Fatalf("restored pane 4 = %+v", g3)
	}
}

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestNotificationCenterHistoryAndTaskProgress(t *testing.T) {
	a := newRunTestApp(t)
	a.notificationOpen = true
	a.showToast("success", "Saved", "main.go")
	stopped := false
	taskID := a.startActivityTask("Workspace search", "Searching the workspace…", func() { stopped = true })
	a.publishActivityProgress(taskID, 8, 10, "Searching the workspace…")
	a.receiveActivityEvents(context.Background())

	v := a.View().Notifications
	if !v.Open || v.Count != 2 || len(v.Recent) != 1 {
		t.Fatalf("notification view = %+v", v)
	}
	if len(v.Tasks) != 1 || v.Tasks[0].Percent != 80 || !v.Tasks[0].Cancellable {
		t.Fatalf("active task = %+v", v.Tasks)
	}
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeShot(t, a, "notification-center")

	a.notificationOpen = false
	a.searchOpen = true
	a.searchQuery = "needle"
	a.searchBusy = true
	a.searchTaskID = taskID
	a.searchProgressDone = 8
	a.searchProgressTotal = 10
	a.refresh()
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeShot(t, a, "workspace-search-progress")

	a.cancelActivityTask(taskID)
	if !stopped {
		t.Fatal("cancel action did not invoke the task's cancel function")
	}
}

func TestWorkspaceIndexScanProgressCanCancel(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 64; i++ {
		name := filepath.Join(root, fmt.Sprintf("file-%03d.txt", i))
		if err := os.WriteFile(name, []byte("needle\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	progressFiles := 0
	_, err := loadDiskWorkspaceWithLimitProgress(ctx, root, MaxWorkspaceFiles, nil, func(files int) {
		progressFiles = files
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("scan error = %v, want cancellation", err)
	}
	if progressFiles < 32 {
		t.Fatalf("reported %d indexed files before cancellation", progressFiles)
	}
}

func TestWorkspaceSearchProgressCanCancel(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 3; i++ {
		name := filepath.Join(root, fmt.Sprintf("file-%d.txt", i))
		if err := os.WriteFile(name, []byte("needle\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := loadDiskWorkspaceWithLimit(root, MaxWorkspaceFiles)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	progressFiles := 0
	result := searchWorkspaceOptsFilteredProgress(ctx, ws, "needle", searchOpts{}, workspaceSearchLimit, workspaceSearchFileHits, nil, func(done, total int) {
		if done > 0 {
			progressFiles = done
			cancel()
		}
	})
	if progressFiles == 0 || result.Note != workspaceSearchCancelNote {
		t.Fatalf("progress=%d result=%+v", progressFiles, result)
	}
}

func TestWorkspaceReplaceApplyCancellationStopsBetweenAtomicFiles(t *testing.T) {
	root := t.TempDir()
	for name, contents := range map[string]string{"a.txt": "needle one\n", "b.txt": "needle two\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Capture the actual panel state for a confirmed apply: progress is visible
	// in the Search panel and cancellation is available beside it.
	a.searchOpen = true
	a.searchQuery = "needle"
	a.searchReplace = "thread"
	a.searchHits = []workspaceHit{{Path: "a.txt", Line: 1, Col: 1, Match: "needle"}}
	a.searchTotal = 2
	a.replaceBusy = true
	a.replaceApplying = true
	a.replaceProgressDone = 1
	a.replaceProgressTotal = 2
	taskID := a.startActivityTask("Workspace replace", "Replacing file 1 of 2…", func() {})
	a.replaceTaskID = taskID
	a.notificationOpen = true
	a.refresh()
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeShot(t, a, "workspace-replace-progress")
	if got := a.View().Search; !got.ReplaceApplying || got.ReplaceProgressDone != 1 || got.ReplaceProgressTotal != 2 {
		t.Fatalf("replace progress view = %+v", got)
	}
	a.removeActivityTask(taskID)
	a.replaceTaskID = 0
	a.replaceBusy = false
	a.replaceApplying = false
	a.notificationOpen = false

	ctx, cancel := context.WithCancel(context.Background())
	result := replaceApplyWork(ctx, a.ws, []string{"a.txt", "b.txt"}, "needle", searchOpts{}, "thread", replaceSkipped{}, nil, func(done, total int) {
		if done == 1 {
			cancel()
		}
	})
	if !result.Cancelled || result.Applied != 1 || result.Replaced != 1 {
		t.Fatalf("apply result = %+v; want one completed file and cancellation", result)
	}
	if len(result.Journal) != 1 || !result.JournalOK || result.Journal[0].Path != "a.txt" {
		t.Fatalf("partial undo journal = %+v", result.Journal)
	}
	if got := readDisk(t, a, "a.txt"); got != "thread one\n" {
		t.Fatalf("first atomic file = %q", got)
	}
	if got := readDisk(t, a, "b.txt"); got != "needle two\n" {
		t.Fatalf("file after cancellation = %q", got)
	}

	a.replaceJournal = result.Journal
	a.replaceJournalRoot = result.Root
	a.replaceJournalOK = true
	if err := a.undoWorkspaceReplace(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := readDisk(t, a, "a.txt"); got != "needle one\n" {
		t.Fatalf("first file after undo = %q", got)
	}
}

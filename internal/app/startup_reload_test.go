package app

import (
	"context"
	"reflect"
	"testing"
)

// Startup reads git beside window creation. The first tick must leave the app
// as the blocking ReloadChanges would, before anything is drawn.
func TestStartReloadChangesMatchesReload(t *testing.T) {
	ctx := context.Background()
	dir := twoHunkRepo(t)

	open := func() *App {
		t.Helper()

		a, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}

		t.Cleanup(a.Close)

		return a
	}

	want := open()
	want.ReloadChanges(ctx, false)

	got := open()
	got.historyRef = "refs/heads/gone"
	applied := 0
	got.StartReloadChanges(ctx, func() { applied = len(got.changes.Files) })

	if len(got.changes.Files) != 0 {
		t.Fatal("StartReloadChanges must not apply before the first tick")
	}

	if err := got.tickWatch(ctx); err != nil {
		t.Fatal(err)
	}

	if applied == 0 {
		t.Fatal("applied must run after the changes are in")
	}

	if got.startupGit != nil {
		t.Fatal("the first tick must apply the startup read")
	}

	if len(want.changes.Files) == 0 || !reflect.DeepEqual(got.changes, want.changes) {
		t.Fatalf("changes = %+v, want %+v", got.changes, want.changes)
	}

	if got.diffPath != want.diffPath || len(got.diffRows) != len(want.diffRows) {
		t.Fatalf("diff = %q with %d rows, want %q with %d", got.diffPath, len(got.diffRows), want.diffPath, len(want.diffRows))
	}

	if got.historyRef != "" || len(got.commits.Commits) == 0 || len(got.commits.Commits) != len(want.commits.Commits) {
		t.Fatalf("history ref %q with %d commits, want HEAD with %d", got.historyRef, len(got.commits.Commits), len(want.commits.Commits))
	}
}

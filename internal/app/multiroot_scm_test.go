package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/multiroot"
)

// scmFixture makes disposable repositories own-code, ownframe and blinkless,
// each with the same file names, and opens them as one workspace. extra folders
// are added by the caller's setup before the manifest is written.
func scmFixture(t *testing.T, setup func(base string) []string) (*App, string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, who := range []string{"AUTHOR", "COMMITTER"} {
		t.Setenv("GIT_"+who+"_NAME", "Code View Test")
		t.Setenv("GIT_"+who+"_EMAIL", "code-view@example.com")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folders := []string{"own-code", "ownframe", "blinkless"}
	for _, repo := range folders {
		initRepo(t, filepath.Join(base, repo), "module "+repo+"\n")
	}
	if setup != nil {
		folders = append(folders, setup(base)...)
	}
	var m multiroot.Manifest
	for _, dir := range folders {
		id := filepath.Base(dir)
		m.Folders = append(m.Folders, multiroot.Folder{ID: multiroot.RootID(id), Name: id, Path: filepath.Join(base, dir)})
	}
	manifest := filepath.Join(base, "all"+multiroot.Suffix)
	if err := multiroot.Save(manifest, m); err != nil {
		t.Fatal(err)
	}
	a, err := New(manifest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	a.ReloadChanges(context.Background(), false)
	return a, base
}

func initRepo(t *testing.T, dir, mod string) {
	t.Helper()
	writeFile(t, dir, "go.mod", mod)
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "init "+filepath.Base(dir))
}

// staged lists a repository's index changes.
func staged(t *testing.T, dir string) string {
	t.Helper()
	return runGit(t, dir, "diff", "--cached", "--name-only")
}

func wantStaged(t *testing.T, base string, want map[string]string) {
	t.Helper()
	for repo, names := range want {
		if got := staged(t, filepath.Join(base, repo)); got != names {
			t.Errorf("index of %s = %q, want %q", repo, got, names)
		}
	}
}

// focus opens a file and enters Source Control from the explorer.
func focus(a *App, path string) {
	ctx := context.Background()
	a.setMode(ctx, "explorer")
	a.openFileAt(0, path, true)
	a.setMode(ctx, "changes")
}

func lastToast(a *App) string { return a.toast.Title + " | " + a.toast.Message }

func gitFails(t *testing.T, dir string, args ...string) {
	t.Helper()
	if err := exec.Command("git", append([]string{"-C", dir}, args...)...).Run(); err == nil { //nolint:gosec // temp repo
		t.Fatalf("git %v succeeded", args)
	}
}

func TestMultiRootScmStageOneInspectAllIndexes(t *testing.T) {
	ctx := context.Background()
	a, base := scmFixture(t, nil)
	for _, repo := range []string{"own-code", "ownframe", "blinkless"} {
		writeFile(t, filepath.Join(base, repo), "go.mod", "module "+repo+"\n\ngo 1.24\n")
	}

	focus(a, "ownframe/go.mod")
	if a.changes.Branch != "ownframe: main" {
		t.Fatalf("branch label = %q", a.changes.Branch)
	}
	if len(a.changes.Files) != 1 || a.changes.Files[0].Path != "ownframe/go.mod" || a.statuses["ownframe/go.mod"] != "M" {
		t.Fatalf("changes = %+v", a.changes.Files)
	}
	if err := a.stageFile(ctx, "ownframe/go.mod"); err != nil {
		t.Fatal(err)
	}
	wantStaged(t, base, map[string]string{"own-code": "", "ownframe": "go.mod", "blinkless": ""})
	if len(a.changes.Staged) != 1 {
		t.Fatalf("staged = %+v (%s)", a.changes.Staged, lastToast(a))
	}
	if err := a.unstageAll(ctx); err != nil {
		t.Fatal(err)
	}
	wantStaged(t, base, map[string]string{"own-code": "", "ownframe": "", "blinkless": ""})

	// A hunk patch carries repository-relative paths.
	a.selectDiff("ownframe/go.mod")
	if err := a.stageHunk(ctx, 0); err != nil {
		t.Fatal(err)
	}
	wantStaged(t, base, map[string]string{"own-code": "", "ownframe": "go.mod", "blinkless": ""})
}

func TestMultiRootScmCommitStaysOnNamedRepository(t *testing.T) {
	ctx := context.Background()
	a, base := scmFixture(t, nil)
	for _, repo := range []string{"own-code", "ownframe"} {
		writeFile(t, filepath.Join(base, repo), "go.mod", "module changed\n")
		runGit(t, filepath.Join(base, repo), "add", "-A")
	}
	focus(a, "ownframe/go.mod")
	if err := a.openCommitDialog(ctx); err != nil {
		t.Log(err) // focusing the field needs a laid out page
	}
	if got := a.commitDialogViewState().Shortstat; !strings.HasPrefix(got, "Repository ownframe · ") {
		t.Fatalf("dialog = %q", got)
	}
	a.commitDialogMsg = "only ownframe"

	// Neither a focus change nor a pick redirects the open dialog.
	focus(a, "own-code/go.mod")
	a.pickRepo(ctx, "own-code")
	if a.gitDestination() != "ownframe" || !strings.Contains(lastToast(a), "ownframe") {
		t.Fatalf("destination = %q, toast %q", a.gitDestination(), lastToast(a))
	}
	if err := a.submitCommitDialog(ctx); err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, filepath.Join(base, "ownframe"), "log", "-1", "--format=%s"); got != "only ownframe" {
		t.Fatalf("ownframe head = %q (%s)", got, a.commitDialogErr)
	}
	wantStaged(t, base, map[string]string{"own-code": "go.mod", "ownframe": ""})
	if got := runGit(t, filepath.Join(base, "own-code"), "log", "--format=%s"); got != "init own-code" {
		t.Fatalf("own-code log = %q", got)
	}

	// Drafts and history belong to their repository.
	a.commitDialogMsg = "draft for ownframe"
	a.pickRepo(ctx, "own-code")
	if a.commitDialogMsg != "" || a.gitDestination() != "own-code" || a.commits.Commits[0].Subject != "init own-code" {
		t.Fatalf("after pick: %q %q %+v", a.commitDialogMsg, a.gitDestination(), a.commits.Commits)
	}
	// An explicit pick survives entering Source Control from another file.
	focus(a, "blinkless/go.mod")
	if a.gitDestination() != "own-code" {
		t.Fatalf("pinned repository moved to %q", a.gitDestination())
	}
	a.pickRepo(ctx, "ownframe")
	if a.commitDialogMsg != "draft for ownframe" {
		t.Fatalf("draft = %q", a.commitDialogMsg)
	}
}

func TestMultiRootScmDiscardBranchAndStash(t *testing.T) {
	ctx := context.Background()
	a, base := scmFixture(t, nil)
	for _, repo := range []string{"own-code", "ownframe", "blinkless"} {
		writeFile(t, filepath.Join(base, repo), "go.mod", "module dirty\n")
	}
	focus(a, "blinkless/go.mod")

	a.openDiscardConfirm("discard-selected", []string{"blinkless/go.mod"})
	if !strings.Contains(a.confirmTitle, "[blinkless]") {
		t.Fatalf("title = %q", a.confirmTitle)
	}
	a.closeConfirm()

	a.stashPush(ctx)
	if got := readText(t, filepath.Join(base, "blinkless", "go.mod")); got != "module blinkless\n" {
		t.Fatalf("blinkless go.mod = %q (%s)", got, lastToast(a))
	}
	if readText(t, filepath.Join(base, "ownframe", "go.mod")) != "module dirty\n" {
		t.Fatal("stash touched ownframe")
	}
	a.stashApply(ctx, 0)
	if got := readText(t, filepath.Join(base, "blinkless", "go.mod")); got != "module dirty\n" {
		t.Fatalf("apply: %q (%s)", got, lastToast(a))
	}

	a.createBranch(ctx, "topic")
	for repo, want := range map[string]string{"own-code": "main", "blinkless": "topic"} {
		if got := runGit(t, filepath.Join(base, repo), "symbolic-ref", "--short", "HEAD"); got != want {
			t.Errorf("%s on %q, want %q", repo, got, want)
		}
	}
	if !strings.Contains(lastToast(a), "[blinkless]") {
		t.Errorf("toast = %q", lastToast(a))
	}
	if err := a.discardFile(ctx, "blinkless/go.mod"); err != nil {
		t.Fatal(err)
	}
	if readText(t, filepath.Join(base, "blinkless", "go.mod")) != "module blinkless\n" ||
		readText(t, filepath.Join(base, "own-code", "go.mod")) != "module dirty\n" {
		t.Fatal("discard did not stay in blinkless")
	}
}

func TestMultiRootScmRevertUndoKeepsRepository(t *testing.T) {
	ctx := context.Background()
	a, base := scmFixture(t, nil)
	writeFile(t, filepath.Join(base, "ownframe"), "go.mod", "module dirty\n")
	focus(a, "ownframe/go.mod")
	a.selectDiff("ownframe/go.mod")
	if err := a.revertHunk(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if got := readText(t, filepath.Join(base, "ownframe", "go.mod")); got != "module ownframe\n" {
		t.Fatalf("revert: %q (%s)", got, lastToast(a))
	}
	a.pickRepo(ctx, "own-code")
	if err := a.undoRevertHunk(ctx); err != nil {
		t.Fatal(err)
	}
	if readText(t, filepath.Join(base, "ownframe", "go.mod")) != "module dirty\n" ||
		readText(t, filepath.Join(base, "own-code", "go.mod")) != "module own-code\n" {
		t.Fatalf("undo went to the wrong repository (%s)", lastToast(a))
	}
}

func TestMultiRootScmNestedRepoAndWorktree(t *testing.T) {
	ctx := context.Background()
	a, base := scmFixture(t, func(base string) []string {
		initRepo(t, filepath.Join(base, "own-code", "vendor", "lib"), "module lib\n")
		runGit(t, filepath.Join(base, "ownframe"), "worktree", "add", "-q", "-b", "side", filepath.Join(base, "wt"))
		return []string{"wt"}
	})

	// A nested repository inside a folder owns its own files.
	writeFile(t, filepath.Join(base, "own-code", "vendor", "lib"), "go.mod", "module lib2\n")
	focus(a, "own-code/vendor/lib/go.mod")
	if a.gitDestination() != "own-code/vendor/lib" {
		t.Fatalf("destination = %q", a.gitDestination())
	}
	if err := a.stageFile(ctx, "own-code/vendor/lib/go.mod"); err != nil {
		t.Fatal(err)
	}
	if got := staged(t, filepath.Join(base, "own-code", "vendor", "lib")); got != "go.mod" {
		t.Fatalf("nested index = %q (%s)", got, lastToast(a))
	}
	wantStaged(t, base, map[string]string{"own-code": ""})

	// Worktrees share a Git directory but not an index or HEAD.
	writeFile(t, filepath.Join(base, "wt"), "go.mod", "module wt\n")
	focus(a, "wt/go.mod")
	if a.changes.Branch != "wt: side" {
		t.Fatalf("branch = %q", a.changes.Branch)
	}
	if err := a.stageFile(ctx, "wt/go.mod"); err != nil {
		t.Fatal(err)
	}
	wantStaged(t, base, map[string]string{"wt": "go.mod", "ownframe": "", "own-code": ""})

	focus(a, "own-code/vendor/lib/go.mod")
	var rows []string
	for _, row := range a.repoPaletteRows() {
		rows = append(rows, row.Name)
	}
	want := "Git: Use Repository blinkless,Git: Use Repository own-code,Git: Use Repository own-code/vendor/lib,Git: Use Repository ownframe,Git: Use Repository wt"
	if got := strings.Join(rows, ","); got != want {
		t.Fatalf("rows = %s", got)
	}
}

func TestMultiRootScmFolderBelowRepository(t *testing.T) {
	ctx := context.Background()
	a, base := scmFixture(t, func(base string) []string {
		mono := filepath.Join(base, "mono")
		writeFile(t, mono, "sub/a.txt", "a\n")
		initRepo(t, mono, "module mono\n")
		return []string{"mono/sub"}
	})
	mono := filepath.Join(base, "mono")
	writeFile(t, mono, "sub/a.txt", "b\n")
	writeFile(t, mono, "go.mod", "module outside\n")
	runGit(t, mono, "add", "go.mod")

	focus(a, "sub/a.txt")
	if len(a.changes.Files) != 1 || a.changes.Files[0].Path != "sub/a.txt" || a.changes.Note == "" {
		t.Fatalf("changes = %+v %q", a.changes.Files, a.changes.Note)
	}
	if err := a.stageFile(ctx, "sub/a.txt"); err != nil {
		t.Fatal(err)
	}
	a.commitDialogMsg = "must not include the outside file"
	if err := a.doCommit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, mono, "log", "--format=%s"); got != "init mono" || a.commitDialogErr == "" {
		t.Fatalf("log = %q, err %q", got, a.commitDialogErr)
	}
	if err := a.unstageAll(ctx); err != nil {
		t.Fatal(err)
	}
	if got := staged(t, mono); got != "go.mod" {
		t.Fatalf("index = %q", got)
	}
}

func TestMultiRootScmBlameAndHistoryUseOwner(t *testing.T) {
	ctx := context.Background()
	a, _ := scmFixture(t, nil)
	focus(a, "own-code/go.mod")
	a.setMode(ctx, "explorer")
	a.openFileAt(0, "blinkless/go.mod", true)
	a.blameOn = true
	doc := a.activeDoc()

	deadline := time.Now().Add(10 * time.Second)
	for a.blameLinesFor(doc.Path) == nil && time.Now().Before(deadline) {
		a.blameStatus(doc)
		a.pollBlame(ctx)
		time.Sleep(5 * time.Millisecond)
	}
	if lines := a.blameLinesFor(doc.Path); len(lines) != 1 || lines[0].Summary != "init blinkless" {
		t.Fatalf("blame = %+v %+v", lines, a.blameCache[doc.Path])
	}

	for time.Now().Before(deadline) {
		if file := a.ensureTimeline(doc.Path); !file.loading && !file.at.IsZero() {
			break
		}
		a.pollTimeline(ctx)
		time.Sleep(5 * time.Millisecond)
	}
	if file := a.sideSec.timeline[doc.Path]; len(file.entries) != 1 || file.entries[0].Subject != "init blinkless" {
		t.Fatalf("timeline = %+v", file)
	}
}

func TestMultiRootScmMergeConflict(t *testing.T) {
	ctx := context.Background()
	a, base := scmFixture(t, nil)
	dir := filepath.Join(base, "ownframe")
	runGit(t, dir, "switch", "-q", "-c", "other")
	writeFile(t, dir, "go.mod", "module theirs\n")
	runGit(t, dir, "commit", "-q", "-am", "theirs")
	runGit(t, dir, "switch", "-q", "main")
	writeFile(t, dir, "go.mod", "module ours\n")
	runGit(t, dir, "commit", "-q", "-am", "ours")
	gitFails(t, dir, "merge", "other")

	focus(a, "ownframe/go.mod")
	if len(a.changes.Conflicts) != 1 || a.changes.Conflicts[0].Path != "ownframe/go.mod" {
		t.Fatalf("conflicts = %+v", a.changes.Conflicts)
	}
	a.openMergeConflict(ctx, "ownframe/go.mod")
	if !a.mergeOpen || a.mergeBase != "module ownframe\n" || len(a.mergeConflicts) != 1 {
		t.Fatalf("merge: open %v base %q conflicts %d", a.mergeOpen, a.mergeBase, len(a.mergeConflicts))
	}
	a.mergeResult, a.mergeDirty = "module merged\n", true
	a.stageMergeConflict(ctx)
	wantStaged(t, base, map[string]string{"ownframe": "go.mod", "own-code": "", "blinkless": ""})
	if got := readText(t, filepath.Join(dir, "go.mod")); got != "module merged\n" {
		t.Fatalf("result = %q (%s)", got, lastToast(a))
	}
}

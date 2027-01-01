package codereview

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func repo(t *testing.T) (string, Git) {
	t.Helper()
	dir := t.TempDir()
	git := func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "user.email=t@example.com", "-c", "user.name=t"}, args...)...)
		return cmd.Output()
	}
	if _, err := git(context.Background(), "init", "-q"); err != nil {
		t.Skip("git unavailable")
	}
	return dir, git
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCollectScopesHashesAndSkips(t *testing.T) {
	ctx := context.Background()
	dir, git := repo(t)
	must := func(args ...string) {
		t.Helper()
		if _, err := git(ctx, args...); err != nil {
			t.Fatal(args, err)
		}
	}

	// A repository without a commit still has reviewable changes.
	write(t, dir, "my file.go", "a\nb\n")
	write(t, dir, ".env", "TOKEN=x\n")
	write(t, dir, "blob.bin", "\x00\x01")
	work, err := Collect(ctx, dir, ScopeWorking, "", git)
	if err != nil || len(work.Files) != 1 || work.Files[0].Path != "my file.go" {
		t.Fatalf("working = %+v, %v", work, err)
	}
	if skipped := strings.Join(work.Skipped, ";"); !strings.Contains(skipped, ".env (sensitive") || !strings.Contains(skipped, "blob.bin") {
		t.Fatalf("skipped = %q", skipped)
	}

	must("add", "my file.go")
	staged, err := Collect(ctx, dir, ScopeStaged, "", git)
	if err != nil || len(staged.Files) != 1 {
		t.Fatalf("staged = %+v, %v", staged, err)
	}
	// The same lines hash the same untracked, staged and committed.
	if staged.Files[0].Hash != work.Files[0].Hash {
		t.Fatal("staging changed the hash")
	}
	must("commit", "-qm", "one")
	committed, err := Collect(ctx, dir, ScopeCommitted, EmptyTree, git)
	if err != nil || len(committed.Files) != 1 || committed.Files[0].Hash != work.Files[0].Hash {
		t.Fatalf("committed = %+v, %v", committed, err)
	}

	write(t, dir, "my file.go", "a\nchanged\n")
	edited, err := Collect(ctx, dir, ScopeWorking, "", git)
	if err != nil || len(edited.Files) != 1 || !strings.Contains(edited.Files[0].Patch, "    2 +changed") {
		t.Fatalf("edited = %+v, %v", edited, err)
	}
	if edited.Files[0].Hash == work.Files[0].Hash {
		t.Fatal("an edit kept the hash")
	}

	write(t, dir, "big.go", strings.Repeat("line of code\n", 10000))
	big, err := Collect(ctx, dir, ScopeWorking, "", git)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range big.Files {
		found = found || (f.Path == "big.go" && f.Truncated && len(f.Patch) <= maxFileBytes+32)
	}
	if !found {
		t.Fatalf("big file was not truncated: %+v", big.Skipped)
	}
}

func TestParseFindings(t *testing.T) {
	lens := Lens{Name: "Tests", Category: CategoryTests}
	got, err := ParseFindings("Here is a map{string}:\n```json\n{\"findings\":[{\"path\":\"./a.go\",\"line\":-3,\"severity\":\"HIGH\",\"category\":\"nonsense\",\"title\":\"x\"},{\"title\":\" \"}]}\n```", lens)
	if err != nil || len(got) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if f := got[0]; f.Path != "a.go" || f.Line != 0 || f.Severity != "high" || f.Category != CategoryTests || f.Reviewer != "Tests" {
		t.Fatalf("%+v", f)
	}
	for _, bad := range []string{"", "Looks good to me.", `{"ok":true}`, `{"findings":[`} {
		if _, err := ParseFindings(bad, lens); err == nil {
			t.Errorf("%q read as a clean result", bad)
		}
	}
}

func TestReviewSkills(t *testing.T) {
	project, home := t.TempDir(), t.TempDir()
	write(t, project, "skills/api-review/SKILL.md", "project")
	write(t, home, ".claude/skills/api-review/SKILL.md", "home")
	write(t, home, ".claude/skills/ponytail-review/SKILL.md", "pony")
	write(t, home, ".claude/skills/writing/SKILL.md", "no")
	got := ReviewSkills(SkillDirs(project, home))
	if len(got) != 2 || got[0].Name != "ponytail-review" || got[1].Body != "project" {
		t.Fatalf("%+v", got)
	}
}

func TestCollectKeepsSensitiveLinesOutAfterTypeChange(t *testing.T) {
	ctx := context.Background()
	dir, git := repo(t)
	must := func(args ...string) {
		t.Helper()
		if _, err := git(ctx, args...); err != nil {
			t.Fatal(args, err)
		}
	}
	write(t, dir, "a", "one\n")
	write(t, dir, "b.key", "old\n")
	write(t, dir, "c", "old\n")
	must("add", "-A")
	must("commit", "-q", "-m", "start")
	if err := os.Remove(filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("c", filepath.Join(dir, "a")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	write(t, dir, "b.key", "SECRETVALUE\n")
	write(t, dir, "c", "new\n")
	must("add", "-A")
	changes, err := Collect(ctx, dir, ScopeStaged, "", git)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range changes.Files {
		if strings.Contains(file.Patch, "SECRETVALUE") {
			t.Fatalf("sensitive lines sent under %q:\n%s", file.Path, file.Patch)
		}
	}
}

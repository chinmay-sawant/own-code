package agenttools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The snapshot proves git is not started again: a rule added afterwards has no
// effect, while the default registry picks it up.
func TestIgnoredSnapshotListsOnce(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("build.log", "x")
	once, err := newRegistry(dir, WithIgnoredSnapshot())
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := newRegistry(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	list := func(r *registry) bool {
		set, err := r.ignoredSet(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(strings.Join(set, "\n"), "build.log")
	}
	if list(once) || list(fresh) {
		t.Fatal("nothing is ignored yet")
	}
	write(".gitignore", "build.log\n")
	if list(once) || !list(fresh) {
		t.Fatalf("once=%v fresh=%v", list(once), list(fresh))
	}
}

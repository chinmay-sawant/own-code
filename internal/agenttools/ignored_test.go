package agenttools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestIgnoredListingRunsInsideTheDistro(t *testing.T) {
	name, args := ignoredCommand("windows", `\\wsl$\Ubuntu\home\u\repo`)
	want := []string{"-d", "Ubuntu", "--exec", "git", "-C", "/home/u/repo", "ls-files"}
	if name != "wsl.exe" || !slices.Equal(args[:len(want)], want) {
		t.Fatalf("%s %q", name, args)
	}
	if name, _ := ignoredCommand("linux", `\\wsl$\Ubuntu\home\u\repo`); name != "git" {
		t.Fatalf("name = %s", name)
	}
}

func TestUnlistableIgnoredFilesAreNotReadable(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if set, err := ignoredSet(ctx, root); err != nil || len(set) != 0 {
		t.Fatalf("outside a repository: %q %v", set, err)
	}
	// A .git that git rejects stands in for a share it refuses to read.
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(root))
	if _, err := ignoredSet(ctx, root); !errors.Is(err, ErrIgnoredUnknown) {
		t.Fatalf("err = %v", err)
	}
}

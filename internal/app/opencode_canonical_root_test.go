package app

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"
)

func TestCanonicalWorkspaceRootIsReusedUntilItExpires(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs privileges on Windows")
	}
	dir := t.TempDir()
	realA, realB := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, d := range []string{realA, realB} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(realA, link); err != nil {
		t.Fatal(err)
	}
	wantA, _ := filepath.EvalSymlinks(realA)
	wantB, _ := filepath.EvalSymlinks(realB)

	got, err := canonicalWorkspaceRoot(link)
	if err != nil || got != wantA {
		t.Fatalf("first call = %q, %v; want %q", got, err, wantA)
	}
	// Re-point the link: inside the TTL the cached answer is served.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realB, link); err != nil {
		t.Fatal(err)
	}
	if got, _ := canonicalWorkspaceRoot(link); got != wantA {
		t.Fatalf("within the TTL = %q; want the cached %q", got, wantA)
	}
	// Expire the entry: the new target is seen.
	canonicalRoots.Lock()
	e := canonicalRoots.byInput[link]
	e.expires = time.Now().Add(-time.Second)
	canonicalRoots.byInput[link] = e
	canonicalRoots.Unlock()
	if got, _ := canonicalWorkspaceRoot(link); got != wantB {
		t.Fatalf("after expiry = %q; want %q", got, wantB)
	}
}

func TestCanonicalWorkspaceRootRejectsEmptyAndBoundsTheCache(t *testing.T) {
	if _, err := canonicalWorkspaceRoot("  "); err == nil {
		t.Fatal("an empty root must stay an error")
	}
	dir := t.TempDir()
	for i := 0; i <= canonicalRootMax+5; i++ {
		if _, err := canonicalWorkspaceRoot(filepath.Join(dir, "d"+strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
	canonicalRoots.Lock()
	n := len(canonicalRoots.byInput)
	canonicalRoots.Unlock()
	if n > canonicalRootMax {
		t.Fatalf("cache holds %d entries, cap is %d", n, canonicalRootMax)
	}
}

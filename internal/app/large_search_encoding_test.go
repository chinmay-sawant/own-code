package app

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func TestLargeSearchRipgrepLatin1AndExcludes(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}
	dir := t.TempDir()
	writeFile(t, dir, "latin.txt", "caf\xe9 here\n")
	writeFile(t, dir, "utf.txt", "café here\n")
	writeFile(t, dir, "hidden.gen", "café here\n")
	res, ok := searchRipgrepProgress(context.Background(), dir, "café", true, 0, nil,
		func(rel string) bool { return strings.HasSuffix(rel, ".gen") })
	if !ok || len(res.Hits) != 2 {
		t.Fatal(ok, res.Hits)
	}
}

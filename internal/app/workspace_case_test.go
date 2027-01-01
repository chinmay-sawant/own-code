package app

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDiskCaseFixesWindowsSpelling(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows paths ignore case")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := diskCase(strings.ToUpper(dir)); got != dir {
		t.Fatalf("diskCase = %q, want %q", got, dir)
	}
}

package mcp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPackageRunnersStartOutsideTheProject(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	cache, err := os.UserCacheDir()
	if err != nil {
		t.Skip("no cache directory")
	}
	home := filepath.Join(cache, "own-code", "mcp")
	for command, want := range map[string]string{
		"/usr/bin/npx": home, "uvx": home, "npx.cmd": home,
		"/usr/bin/own-code": "/repo", "github-mcp-server": "/repo",
	} {
		if got := workingDir(command, "/repo"); got != want {
			t.Errorf("workingDir(%q) = %q, want %q", command, got, want)
		}
	}
}

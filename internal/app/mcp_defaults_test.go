package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/mcp"
)

// The sample workspace is used throughout: no server ever starts for it.
func TestMCPDefaultServers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	start := func() *App {
		t.Helper()
		a, err := New("")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.Close)
		s, err := loadSettings(path)
		if err == nil {
			a.applySettings(s)
		}
		a.settingsPath, a.sessionReady = path, true
		a.EnableDefaultMCPServers()
		if a.mcp.mgr != nil {
			t.Fatal("a server was started")
		}
		return a
	}
	state := func(a *App) map[string]bool {
		out := map[string]bool{}
		for _, c := range a.mcpConfigs() {
			out[c.Name] = c.Enabled
		}
		return out
	}

	// A server the user already had keeps its switch.
	own := mcp.ServerConfig{Name: "GitHub", Command: "mine"}
	if err := saveSettings(path, globalSettings{OpenCode: &opencodeSettings{MCPServers: []mcp.ServerConfig{own}}}); err != nil {
		t.Fatal(err)
	}
	a := start()
	got := state(a)
	if len(got) != 4 || got["GitHub"] || !got["playwright"] || !got["context7"] || !got["own-code"] {
		t.Fatalf("first start = %v", got)
	}

	a.editMCPServer("playwright", func(c *mcp.ServerConfig) { c.Enabled = false })
	a.mcpSaveConfigs(slices.DeleteFunc(a.mcpConfigs(), func(c mcp.ServerConfig) bool { return c.Name == "context7" }))
	a.editMCPServer("own-code", func(c *mcp.ServerConfig) { c.Command = filepath.Join(t.TempDir(), "gone") })

	b := start()
	got = state(b)
	if _, back := got["context7"]; back || got["playwright"] || len(got) != 3 {
		t.Fatalf("second start = %v", got)
	}
	preset, _ := mcpPreset("own-code")
	if !slices.ContainsFunc(b.mcpConfigs(), func(c mcp.ServerConfig) bool { return c.Command == preset.Command }) {
		t.Fatalf("own-code path not refreshed: %+v", b.mcpConfigs())
	}

	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	start()
	if data, err := os.ReadFile(path); err != nil || string(data) != "{broken" {
		t.Fatalf("unreadable settings were overwritten: %q %v", data, err)
	}
}

func TestMCPMissingRequirement(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for command, want := range map[string]string{
		"npx":               "npx is not on PATH (install Node.js).",
		"github-mcp-server": "github-mcp-server is not on PATH.",
	} {
		if got := mcpMissing(mcp.ServerConfig{Command: command}); got != want {
			t.Errorf("%s: %q", command, got)
		}
	}
}

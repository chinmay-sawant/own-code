package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/mcp"
)

// TestMCPSettingsFakeServer is not a test: the tab test starts the test binary
// again with "mcp-fake" and it answers as a two-tool MCP server.
func TestMCPSettingsFakeServer(_ *testing.T) {
	if !slices.Contains(os.Args, "mcp-fake") {
		return
	}

	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ProtocolVersion string `json:"protocolVersion"`
			} `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &req) != nil || req.ID == nil {
			continue
		}

		result := `{"tools":[{"name":"echo","inputSchema":{"type":"object"}},{"name":"a_<b>_tool:with_a_long_name_that_goes_on","inputSchema":{"type":"object"}}]}`
		if req.Method == "initialize" {
			result = fmt.Sprintf(`{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"fake","version":"1"}}`, req.Params.ProtocolVersion)
		}

		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", req.ID, result)
	}

	os.Exit(0)
}

func TestSettingsMCPTab(t *testing.T) {
	ctx := context.Background()

	a, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	a.sessionReady = true
	a.page.SetSize(1500, 900)

	redraw := func() {
		t.Helper()
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	redraw()
	clickID(t, a, "act-settings")
	redraw()

	press := func(id string) {
		t.Helper()
		panel, ok := boxByID(a.page.Boxes(), "settings-panel")
		if !ok {
			t.Fatal("settings panel missing")
		}
		scrollSettingsInto(t, a, id, panel)
		clickID(t, a, id)
		redraw()
	}
	type_ := func(id, text string) {
		t.Helper()
		press(id)
		if err := a.page.Edit().Type(ctx, text); err != nil {
			t.Fatal(err)
		}
		redraw()
	}
	names := func() []string {
		var out []string
		for _, c := range a.mcpConfigs() {
			out = append(out, c.Name)
		}
		return out
	}

	press("settings-tab-mcp")
	if _, ok := boxByID(a.page.Boxes(), "mcp-empty"); !ok {
		t.Fatal("empty state missing")
	}
	writeShot(t, a, "settings-mcp-empty")

	for _, id := range []string{"playwright", "context7", "github", "own-code"} {
		press("mcp-preset-" + id)
	}
	press("mcp-preset-github")
	if !strings.Contains(a.settingsNote, "already exists") {
		t.Fatalf("duplicate preset note = %q", a.settingsNote)
	}
	if got := names(); !slices.Equal(got, []string{"playwright", "context7", "github", "own-code"}) {
		t.Fatalf("servers = %v", got)
	}
	for _, c := range a.mcpConfigs() {
		if c.Enabled {
			t.Fatalf("preset %s was added switched on", c.Name)
		}
	}
	for range 4 {
		press("mcp-remove-0")
	}
	if got := names(); len(got) != 0 {
		t.Fatalf("after remove: %v", got)
	}

	// A bad entry is refused and keeps what was typed.
	type_("mcp-name", "bad name")
	type_("mcp-command", "x")
	press("mcp-add")
	if len(names()) != 0 || !strings.HasPrefix(a.settingsNote, "Not added") || a.page.Form().FormValue("mcp-name") != "bad name" {
		t.Fatalf("bad name: servers %v note %q", names(), a.settingsNote)
	}
	a.page.Form().SetFormValue("mcp-name", "")
	a.page.Form().SetFormValue("mcp-command", "")

	type_("mcp-name", "fake")
	type_("mcp-command", fmt.Sprintf("%q -test.run=^TestMCPSettingsFakeServer$ -- mcp-fake", os.Args[0]))
	press("mcp-add")
	cfgs := a.mcpConfigs()
	if len(cfgs) != 1 || !cfgs[0].Enabled || cfgs[0].Command != os.Args[0] || len(cfgs[0].Args) != 3 {
		t.Fatalf("added = %+v (note %q)", cfgs, a.settingsNote)
	}
	if a.page.Form().FormValue("mcp-command") != "" {
		t.Fatal("the command input was not cleared")
	}

	waitState := func(want mcp.State) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			a.pollMCPSettings()
			redraw()
			st := a.mcpStatus()
			if len(st) == 1 && st[0].State == want && len(a.view.MCPRows) == 1 && a.view.MCPRows[0].State == string(want) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("state = %+v, want %s", st, want)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	waitState(mcp.StateReady)

	press("mcp-tool-0-0")
	press("mcp-allow-0-1")
	cfg := a.mcpConfigs()[0]
	const long = "a_<b>_tool:with_a_long_name_that_goes_on"
	if !slices.Equal(cfg.DisabledTools, []string{"echo"}) || !slices.Equal(cfg.AllowTools, []string{long}) {
		t.Fatalf("disabled %q allowed %q", cfg.DisabledTools, cfg.AllowTools)
	}
	waitState(mcp.StateReady)
	writeShot(t, a, "settings-mcp-ready")
	press("mcp-tool-0-0")
	press("mcp-allow-0-1")
	cfg = a.mcpConfigs()[0]
	if len(cfg.DisabledTools) != 0 || len(cfg.AllowTools) != 0 {
		t.Fatalf("toggled back: disabled %q allowed %q", cfg.DisabledTools, cfg.AllowTools)
	}

	press("mcp-reconnect")
	waitState(mcp.StateReady)
	press("mcp-toggle-0")
	if a.mcpConfigs()[0].Enabled {
		t.Fatal("server still on")
	}
	waitState(mcp.StateDisabled)

	press("mcp-preset-github")
	a.editMCPServer("github", func(c *mcp.ServerConfig) { c.Command, c.Enabled = "own-code-no-such-server", true })
	deadline := time.Now().Add(20 * time.Second)
	for a.mcpStatus()[1].State != mcp.StateFailed && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	a.pollMCPSettings()
	redraw()
	if !strings.HasPrefix(a.view.MCPRows[1].Status, "Failed: ") {
		t.Fatalf("status = %q", a.view.MCPRows[1].Status)
	}
	writeShot(t, a, "settings-mcp-failed")
}

func TestSplitCommandLine(t *testing.T) {
	for line, want := range map[string][]string{
		"":                                nil,
		"  npx -y  pkg ":                  {"npx", "-y", "pkg"},
		`"C:\Program Files\x.exe" a\b`:    {`C:\Program Files\x.exe`, `a\b`},
		`run --name='two words' "" $HOME`: {"run", "--name=two words", "", "$HOME"},
	} {
		got, err := splitCommandLine(line)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("splitCommandLine(%q) = %q, %v; want %q", line, got, err, want)
		}
	}
	if _, err := splitCommandLine(`a "b`); err == nil {
		t.Error("unclosed quote was accepted")
	}
	args := []string{"-v", "two words", "", `say "hi"`}
	back, err := splitCommandLine(joinCommandLine("cmd", args))
	if err != nil || !slices.Equal(back, append([]string{"cmd"}, args...)) {
		t.Errorf("round trip = %q, %v", back, err)
	}
}

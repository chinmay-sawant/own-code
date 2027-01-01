package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/agentstore"
	"github.com/chinmay-sawant/own-code/internal/mcp"
	"github.com/chinmay-sawant/own-code/internal/opencode"
	"github.com/chinmay-sawant/own-code/internal/subagent"
)

type fakeMCP struct{ calls []string }

func (f *fakeMCP) Wait(context.Context) {}

func (f *fakeMCP) Status() []mcp.ServerStatus {
	schema := json.RawMessage(`{"type":"object"}`)
	return []mcp.ServerStatus{{Name: "srv", State: mcp.StateReady, Tools: []mcp.Tool{
		{Name: "echo", InputSchema: schema}, {Name: "ping", InputSchema: schema},
	}}}
}

func (f *fakeMCP) Call(_ context.Context, server, tool string, _ json.RawMessage) (mcp.Result, error) {
	f.calls = append(f.calls, server+"/"+tool)
	return mcp.Result{Text: "ok"}, nil
}

func TestMCPToolApprovalUnderAutopilot(t *testing.T) { testMCPTurn(t, false) }

func TestMCPTurnBypassAsksNothing(t *testing.T) { testMCPTurn(t, true) }

func testMCPTurn(t *testing.T, bypass bool) {
	ctx := context.Background()
	dir, err := canonicalWorkspaceRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "a.txt", "one\n")
	configDir := t.TempDir()
	store, err := agentstore.Open(ctx, filepath.Join(configDir, "sessions.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err := store.CreateSession(ctx, agentstore.Session{
		ID: "s", WorkspaceRoot: dir, ProviderID: "p", ModelID: "m", Model: "p/m",
		Title: "mcp", Agent: agent.DefaultProviderID, Status: agentstore.SessionQueued,
	}); err != nil {
		t.Fatal(err)
	}

	var subTools []string
	sub := &captureProvider{reply: "sub done", onReq: func(req agent.Request) {
		for _, tool := range req.Tools {
			subTools = append(subTools, tool.Name)
		}
	}}
	parent := &e2eProvider{steps: []agent.Result{
		{Status: agent.StatusCompleted, ToolCalls: []agent.ToolCall{
			e2eCall("c1", "read_file", `{"path":"a.txt"}`),
			e2eCall("c2", "mcp__srv__echo", `{"text":"one"}`),
			e2eCall("c3", "mcp__srv__ping", `{}`),
			e2eCall("c4", "mcp__srv__echo", `{"text":"two"}`),
			e2eCall("c5", subagent.ToolSpawnSubagent, `{"name":"scan","role":"explore","prompt":"look"}`),
		}},
		{Status: agent.StatusCompleted, Text: "complete"},
	}}
	fake := &fakeMCP{}
	results := make(chan openCodeReply, 32)
	params := openCodeTurnParams{
		store: store, results: results, lifeCtx: ctx, sessionID: "s", turnID: "t1",
		directory: dir, autopilot: true, bypass: bypass, prompt: "go", client: parent, subagentClient: sub,
		configDir:   configDir,
		models:      []opencode.ConsoleModel{menuModel("p", "Prov", "m", true)},
		subagentCfg: openCodeSubagentTurnConfig{Enabled: true, MaxConcurrent: 2, MaxSteps: 2},
		mcp:         fake,
		mcpConfigs:  []mcp.ServerConfig{{Name: "srv", Command: "x", Enabled: true, AllowTools: []string{"ping"}}},
	}
	var asked []string
	done, _ := e2eDrive(t, results, params, ctx, nil, nil, func(n int, req agent.ApprovalRequest) bool {
		asked = append(asked, req.Name)
		return n == 0 // allow the first echo, deny the second
	})
	if !strings.Contains(done.status, "completed") {
		t.Fatalf("status = %q", done.status)
	}
	wantAsked, wantCalls := []string{"mcp__srv__echo", "mcp__srv__echo"}, []string{"srv/echo", "srv/ping"}
	if bypass {
		wantAsked, wantCalls = nil, []string{"srv/echo", "srv/ping", "srv/echo"}
	}
	if want := wantAsked; !slices.Equal(asked, want) {
		t.Fatalf("asked = %v", asked)
	}
	if want := wantCalls; !slices.Equal(fake.calls, want) {
		t.Fatalf("calls = %v", fake.calls)
	}
	if len(subTools) == 0 || slices.ContainsFunc(subTools, func(n string) bool { return strings.HasPrefix(n, "mcp__") }) {
		t.Fatalf("subagent tools = %v", subTools)
	}
	var rows []string
	for _, m := range done.messages {
		if m.Kind == "tool" {
			rows = append(rows, m.Text)
		}
	}
	if joined := strings.Join(rows, "\n"); !strings.Contains(joined, "read_file [succeeded]") ||
		strings.Contains(joined, "mcp__srv__echo [denied]") == bypass {
		t.Fatalf("rows = %s", joined)
	}
}

func TestMCPSettingsAndLifecycle(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	a, err := New(first)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	a.sessionReady = true

	args := []string{"-v"}
	a.mcpSaveConfigs([]mcp.ServerConfig{
		{Name: " gone ", Command: "own-code-no-such-mcp-server", Args: args, Enabled: true},
		{Name: "off", Command: "also-missing"},
		{Name: "gone", Command: "repeat"},
		{Name: "", Command: "nameless"},
	})
	args[0] = "changed"
	cfgs := a.mcpConfigs()
	if len(cfgs) != 2 || cfgs[0].Name != "gone" || cfgs[0].Args[0] != "-v" {
		t.Fatalf("configs = %+v", cfgs)
	}
	saved, err := loadSettings(a.settingsPath)
	if err != nil || saved.OpenCode == nil || len(saved.OpenCode.MCPServers) != 2 {
		t.Fatalf("saved = %+v, %v", saved.OpenCode, err)
	}
	a.mcp.mgr.Wait(context.Background())
	status := a.mcpStatus()
	if len(status) != 2 || status[0].State != mcp.StateFailed || status[1].State != mcp.StateDisabled {
		t.Fatalf("status = %+v", status)
	}

	// Reconnect picks up an edit made in settings.json.
	data, err := os.ReadFile(a.settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), "also-missing", "edited-by-hand", 1))
	if err := os.WriteFile(a.settingsPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	a.mcpReconnect()
	if got := a.mcpConfigs()[1].Command; got != "edited-by-hand" {
		t.Fatalf("command = %q", got)
	}

	before := a.mcp.dir
	if err := a.switchProject(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	if a.mcp.mgr == nil || a.mcp.dir == before || a.mcp.dir == "" {
		t.Fatalf("dir after switch = %q (was %q)", a.mcp.dir, before)
	}
	if err := a.switchProject(context.Background(), "sample"); err != nil {
		t.Fatal(err)
	}
	if a.mcp.mgr != nil {
		t.Fatal("servers kept for the sample workspace")
	}
	if s := a.mcpStatus(); len(s) != 2 || s[0].Err != mcpNoFolderStatus {
		t.Fatalf("sample status = %+v", s)
	}
	a.Close()
	a.mcpSaveConfigs(a.mcpConfigs())
	if a.mcp.mgr != nil {
		t.Fatal("servers restarted after Close")
	}
}

func TestMCPApprovalCard(t *testing.T) {
	a := newRunTestApp(t)
	ctx := context.Background()
	a.Page().SetSize(1440, 900)
	a.openCode.panelOpen = true
	a.openCode.connected = true
	a.openCode.selectedSessionID = "s1"
	addRun(a, "s1", "t1", "open the page")
	name := "mcp__playwright-browser__browser_take_full_page_screenshot_x"
	a.handleOpenCodeRunEvent(&openCodeRunEvent{sessionID: "s1", turnID: "t1", kind: openCodeRunApproval, approval: &openCodeApproval{
		req: agent.ApprovalRequest{
			CallID: "c1", Name: name, WorktreeRoot: "/home/u/project",
			Summary: "MCP server \"playwright-browser\", tool \"browser_take_full_page_screenshot\"\n{\n  \"url\": \"https://example.com/" +
				strings.Repeat("abcdefghij", 60) + "\",\n  \"a\": 1,\n  \"b\": 2,\n  \"c\": 3,\n  \"d\": 4,\n  \"e\": 5,\n  \"f\": 6\n}",
		},
		decide: make(chan bool, 1),
	}})
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"opencode-approval", "opencode-approval-command", "opencode-approval-approve", "opencode-approval-deny"} {
		box, ok := findBoxID(a.Page().Boxes(), id)
		if !ok || box.X < 0 || box.X+box.W > 1440 || box.Y+box.H > 900 {
			t.Fatalf("%s off screen: %+v %v", id, box, ok)
		}
	}
	writeShot(t, a, "mcp-approval")
}

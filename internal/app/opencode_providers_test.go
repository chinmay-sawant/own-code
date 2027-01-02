package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/agentstore"
	"github.com/chinmay-sawant/own-code/internal/opencode"
	"github.com/chinmay-sawant/own-code/internal/subagent"
	"github.com/chinmay-sawant/ownframe"
)

func cliTestModel(backend, providerID, providerName, modelID, name, protocol string) opencode.ConsoleModel {
	return opencode.ConsoleModel{
		ID:             modelID,
		Name:           name,
		ProviderID:     providerID,
		ProviderName:   providerName,
		Type:           "chat",
		ToolsKnown:     true,
		ToolsSupported: true,
		APIs: map[string]opencode.ConsoleModelAPI{
			protocol: {BaseURL: "cli://" + backend},
		},
	}
}

func TestDefaultModelIsPaidEmber(t *testing.T) {
	free := menuModel("opencode", "OpenCode", "muse-ember-1.1-free", true)
	paid := menuModel("opencode-go", "OpenCode Go", "muse-ember-1.1", true)
	ds := menuModel("deepseek", "DeepSeek", "deepseek-v4-flash", true)
	if m, ok := agent.PreferredDefaultModel([]opencode.ConsoleModel{ds, free, paid}); !ok || m.ProviderID != "opencode-go" {
		t.Fatalf("default = %s/%s", m.ProviderID, m.ID)
	}
	if m, ok := agent.PreferredDefaultModel([]opencode.ConsoleModel{free, ds}); !ok || m.ID != "deepseek-v4-flash" {
		t.Fatalf("fallback = %s/%s", m.ProviderID, m.ID)
	}
}

func TestOpenCodeProvidersAggregateAndAutoSelectDeepSeek(t *testing.T) {
	a := newRunTestApp(t)
	a.ensureOpenCodeBackends()

	if a.anyOpenCodeConnected() {
		t.Fatal("expected disconnected before any provider connects")
	}

	dsModel := menuModel("deepseek", "DeepSeek", "deepseek-v4-flash", true)
	dsModel.Name = "DeepSeek V4 Flash"
	claudeModel := cliTestModel(agent.BackendClaude, "claude-cli", "Claude Code", "sonnet", "Claude Sonnet", agent.ProtocolCLIClaude)
	codexModel := cliTestModel(agent.BackendCodex, "codex-cli", "OpenAI Codex", "gpt-5-codex", "GPT-5 Codex", agent.ProtocolCLICodex)

	// Connecting Claude CLI marks the app connected even without an OpenCode Console API key.
	a.applyProviderUpdate(&openCodeProviderReply{
		backendID: agent.BackendClaude,
		auth:      agent.AuthStatus{Installed: true, SignedIn: true},
		models:    []opencode.ConsoleModel{claudeModel},
	})
	if !a.anyOpenCodeConnected() {
		t.Fatal("expected connected when Claude CLI has eligible models")
	}
	// Non-DeepSeek catalog has no default parent model.
	if p, m := a.openCodeSelectedModel(); m != "" {
		t.Fatalf("unexpected default for non-DeepSeek catalog: %s/%s", p, m)
	}

	// Connecting Codex with DeepSeek defaults to DeepSeek without saving it.
	a.applyProviderUpdate(&openCodeProviderReply{
		backendID: agent.BackendCodex,
		auth:      agent.AuthStatus{Installed: true, SignedIn: true},
		models:    []opencode.ConsoleModel{codexModel, dsModel},
	})
	if p, m := a.openCodeSelectedModel(); p != "deepseek" || m != "deepseek-v4-flash" {
		t.Fatalf("expected DeepSeek default, got %s/%s", p, m)
	}
	if st := a.openCodeSettingsView(); st.ProviderID != "" || st.ModelID != "" {
		t.Fatalf("automatic pick was saved: %+v", st)
	}

	// Console models come first, then claude, codex, antigravity, deduplicated.
	a.openCode.consoleModels = []opencode.ConsoleModel{dsModel}
	all := a.allOpenCodeModels()
	if len(all) != 3 {
		t.Fatalf("expected 3 deduplicated models, got %d: %+v", len(all), all)
	}
	if all[0].ID != "deepseek-v4-flash" || all[1].ID != "sonnet" || all[2].ID != "gpt-5-codex" {
		t.Fatalf("unexpected model order: %+v", all)
	}

	// Effective subagent/explore defaults resolve to DeepSeek when auto.
	sp, sm, sauto, enabled := a.effectiveSubagentModel()
	if !enabled || !sauto || sp != "deepseek" || sm != "deepseek-v4-flash" {
		t.Fatalf("effectiveSubagentModel = (%q, %q, %v, %v)", sp, sm, sauto, enabled)
	}
	ep, em, eauto := a.effectiveExploreModel()
	if !eauto || ep != "deepseek" || em != "deepseek-v4-flash" {
		t.Fatalf("effectiveExploreModel = (%q, %q, %v)", ep, em, eauto)
	}
	if got := a.openCodeModelDisplayName("claude-cli", "sonnet"); got != "Claude Sonnet" {
		t.Fatalf("display name = %q", got)
	}

	rows := a.openCodeProviderRows()
	if len(rows) != 3 || rows[0].ID != agent.BackendClaude || rows[1].ID != agent.BackendCodex || rows[2].ID != agent.BackendAntigravity {
		t.Fatalf("provider rows = %+v", rows)
	}
	if !rows[0].Connected || rows[0].Status != "Signed in · 1 model" {
		t.Fatalf("claude row = %+v", rows[0])
	}
}

func TestOpenCodeSubagentSettingsActionsAndSanitize(t *testing.T) {
	s := (&opencodeSettings{
		SubagentProviderID:    "  deepseek  ",
		SubagentModelID:       "  deepseek-v4-flash  ",
		ExploreProviderID:     "  claude-cli ",
		ExploreModelID:        " sonnet ",
		SubagentMaxConcurrent: 99,
		SubagentMaxSteps:      99,
	}).sanitize()
	if s.SubagentProviderID != "deepseek" || s.SubagentModelID != "deepseek-v4-flash" ||
		s.ExploreProviderID != "claude-cli" || s.ExploreModelID != "sonnet" ||
		s.SubagentMaxConcurrent != subagent.MaxMaxConcurrent || s.SubagentMaxSteps != 99 {
		t.Fatalf("sanitized = %+v", s)
	}

	a := newRunTestApp(t)
	ctx := context.Background()
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	a.openCode.connected = true
	a.openCode.consoleModels = []opencode.ConsoleModel{menuModel("p", "Prov", "m1", true)}

	// Toggle subagents off and back on.
	if err := a.opencodeAction(ctx, "opencode-subagents-toggle"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, enabled := a.effectiveSubagentModel(); enabled {
		t.Fatal("expected subagents disabled after toggle")
	}
	if err := a.opencodeAction(ctx, "opencode-subagents-toggle"); err != nil {
		t.Fatal(err)
	}

	// Save explicit subagent and explore models, then reset to Auto.
	a.view.OpenCodeSubagentSelection = "p/m1"
	if err := a.opencodeAction(ctx, "opencode-subagent-save"); err != nil {
		t.Fatal(err)
	}
	if sp, sm, isAuto, enabled := a.effectiveSubagentModel(); !enabled || isAuto || sp != "p" || sm != "m1" {
		t.Fatalf("explicit subagent = (%q, %q, %v, %v)", sp, sm, isAuto, enabled)
	}

	a.view.OpenCodeExploreSelection = "p/m1"
	if err := a.opencodeAction(ctx, "opencode-explore-save"); err != nil {
		t.Fatal(err)
	}
	if ep, em, isAuto := a.effectiveExploreModel(); isAuto || ep != "p" || em != "m1" {
		t.Fatalf("explicit explore = (%q, %q, %v)", ep, em, isAuto)
	}

	a.view.OpenCodeSubagentSelection = ""
	if err := a.opencodeAction(ctx, "opencode-subagent-save"); err != nil {
		t.Fatal(err)
	}
	if st := a.openCodeSettingsView(); st.SubagentProviderID != "" || st.SubagentModelID != "" {
		t.Fatalf("reset subagent failed: %+v", st)
	}

	// Concurrency inc/dec.
	if err := a.opencodeAction(ctx, "opencode-subagent-conc-inc"); err != nil {
		t.Fatal(err)
	}
	if got := a.openCodeSettingsView().SubagentMaxConcurrent; got != subagent.DefaultMaxConcurrent+1 {
		t.Fatalf("conc after inc = %d, want %d", got, subagent.DefaultMaxConcurrent+1)
	}
	if err := a.opencodeAction(ctx, "opencode-subagent-conc-dec"); err != nil {
		t.Fatal(err)
	}
	if got := a.openCodeSettingsView().SubagentMaxConcurrent; got != subagent.DefaultMaxConcurrent {
		t.Fatalf("conc after dec = %d, want %d", got, subagent.DefaultMaxConcurrent)
	}

	// Parent & subagent step limit steppers (default 1000, step up to Unlimited, step down, reset).
	if err := a.opencodeAction(ctx, "opencode-max-steps-inc"); err != nil {
		t.Fatal(err)
	}
	if got := a.openCodeSettingsView().MaxSteps; got != 2000 {
		t.Fatalf("parent maxSteps after inc = %d, want 2000", got)
	}
	if err := a.opencodeAction(ctx, "opencode-max-steps-inc"); err != nil {
		t.Fatal(err)
	}
	if err := a.opencodeAction(ctx, "opencode-max-steps-inc"); err != nil {
		t.Fatal(err)
	}
	if got := a.openCodeSettingsView().MaxSteps; got != agent.UnlimitedSteps {
		t.Fatalf("parent maxSteps at top = %d, want Unlimited (%d)", got, agent.UnlimitedSteps)
	}
	if err := a.opencodeAction(ctx, "opencode-max-steps-reset"); err != nil {
		t.Fatal(err)
	}
	if got := a.openCodeSettingsView().MaxSteps; got != 0 {
		t.Fatalf("parent maxSteps after reset = %d, want 0 (default 1000)", got)
	}

	if err := a.opencodeAction(ctx, "opencode-subagent-steps-dec"); err != nil {
		t.Fatal(err)
	}
	if got := a.openCodeSettingsView().SubagentMaxSteps; got != 500 {
		t.Fatalf("subagent maxSteps after dec = %d, want 500", got)
	}
	if err := a.opencodeAction(ctx, "opencode-subagent-steps-reset"); err != nil {
		t.Fatal(err)
	}
	if got := a.openCodeSettingsView().SubagentMaxSteps; got != 0 {
		t.Fatalf("subagent maxSteps after reset = %d, want 0", got)
	}
}

func TestOpenCodeExecuteTurnWithSubagentTool(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "hello.txt"), []byte("hello world\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	canon, err := canonicalWorkspaceRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	configDir := t.TempDir()
	ctx := context.Background()
	store, err := agentstore.Open(ctx, filepath.Join(configDir, "sessions.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	const sid = "s-sub"
	if _, err := store.CreateSession(ctx, agentstore.Session{
		ID: sid, WorkspaceRoot: canon, ProviderID: "p", ModelID: "parent-m",
		Model: "p/parent-m", Title: "sub", Agent: agent.DefaultProviderID, Status: agentstore.SessionQueued,
	}); err != nil {
		t.Fatal(err)
	}

	parentModel := menuModel("p", "Prov", "parent-m", true)
	dsModel := menuModel("deepseek", "DeepSeek", "deepseek-v4-flash", true)
	models := []opencode.ConsoleModel{parentModel, dsModel}

	var gotSubModel string
	subProv := &captureProvider{
		reply: "subagent summary: hello.txt exists",
		onReq: func(req agent.Request) {
			gotSubModel = req.Model.ProviderID + "/" + req.Model.ModelID
		},
	}
	parentProv := &e2eProvider{steps: []agent.Result{
		{
			Status: agent.StatusCompleted,
			ToolCalls: []agent.ToolCall{
				e2eCall("sc1", subagent.ToolSpawnSubagent, `{"name":"scan","role":"explore","prompt":"check hello.txt"}`),
			},
		},
		{Status: agent.StatusCompleted, Text: "parent complete"},
	}}

	results := make(chan openCodeReply, 16)
	params := openCodeTurnParams{
		store:          store,
		models:         models,
		results:        results,
		lifeCtx:        ctx,
		sessionID:      sid,
		turnID:         "turn-sub-1",
		directory:      canon,
		autopilot:      true,
		prompt:         "delegate check",
		client:         parentProv,
		subagentClient: subProv,
		subagentCfg:    openCodeSubagentTurnConfig{Enabled: true, MaxConcurrent: 2, MaxSteps: 4},
		configDir:      configDir,
	}
	done, _ := e2eDrive(t, results, params, ctx, nil, nil, nil)
	if !strings.Contains(done.status, "completed") {
		t.Fatalf("status = %q", done.status)
	}
	if gotSubModel != "deepseek/deepseek-v4-flash" {
		t.Fatalf("subagent model = %q, want deepseek/deepseek-v4-flash", gotSubModel)
	}
	var sawSpawn bool
	for _, m := range done.messages {
		if m.Kind == "tool" && strings.Contains(m.Text, "spawn_subagent [succeeded]") {
			sawSpawn = true
		}
	}
	if !sawSpawn {
		t.Fatalf("expected spawn_subagent tool row in transcript: %+v", done.messages)
	}
}

type captureProvider struct {
	reply string
	onReq func(agent.Request)
}

func (p *captureProvider) Complete(ctx context.Context, req agent.Request) (agent.Result, error) {
	return p.Stream(ctx, req, func(agent.Event) {})
}

func (p *captureProvider) Stream(_ context.Context, req agent.Request, emit func(agent.Event)) (agent.Result, error) {
	if p.onReq != nil {
		p.onReq(req)
	}
	if p.reply != "" {
		emit(agent.Event{Kind: agent.EventTextDelta, Text: p.reply})
	}
	return agent.Result{Status: agent.StatusCompleted, Text: p.reply}, nil
}

func TestCardExplainUsesDefaultPromptAndCLIProvider(t *testing.T) {
	a := inlineEditorApp(t, "func f() int {\n\treturn 1\n}\n", 0, 0, &inlineFake{reply: "explained"})
	t.Cleanup(func() { a.cancelAllOpenCodeRuns(); a.Close() })
	a.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	// Disconnect Console, connect a CLI provider with a DeepSeek model and no saved model.
	a.openCode.connected = false
	a.openCode.consoleClient = nil
	a.openCode.consoleModels = nil
	a.settings.OpenCode = nil
	a.applyProviderUpdate(&openCodeProviderReply{
		backendID: agent.BackendClaude,
		auth:      agent.AuthStatus{Installed: true, SignedIn: true},
		models: []opencode.ConsoleModel{
			cliTestModel(agent.BackendClaude, "claude-cli", "Claude Code", "deepseek-v4-flash", "DeepSeek V4 Flash", agent.ProtocolCLIClaude),
		},
	})
	// Clear saved model to verify explainFromLineCard defaults to DeepSeek.
	a.settings.OpenCode = nil

	ctx := context.Background()
	a.showInlineCard(2)
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	a.page.Form().SetFormValue(cardAskInput, "")
	a.explainFromLineCard()
	if a.inlineCard.Show || !a.openCode.panelOpen {
		t.Fatalf("explain failed: show=%v panel=%v note=%q", a.inlineCard.Show, a.openCode.panelOpen, a.cardNote)
	}
	for end := time.Now().Add(5 * time.Second); a.openCode.pendingPrompt != "" || len(a.openCode.runs) > 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("turn never finished: %q", a.openCode.panelStatus)
		}
		a.receiveOpenCode(ctx)
	}
	var all strings.Builder
	for _, m := range a.openCode.messages {
		all.WriteString(m.Text + "\n")
	}
	if !strings.Contains(all.String(), "Explain these lines") {
		t.Fatalf("expected default explain prompt in transcript: %q", all.String())
	}
}

func seedMultiProviderApp(a *App) {
	ds := menuModel("opencode", "OpenCode Console", "deepseek-v4-flash", true)
	ds.Name = "DeepSeek V4 Flash"
	a.openCode.connected = true
	a.openCode.status = "Connected to OpenCode Console. Loaded 2 models."
	a.openCode.consoleModels = []opencode.ConsoleModel{
		ds,
		menuModel("opencode", "OpenCode Console", "gpt-5", true),
	}
	a.openCode.consoleModels[1].Name = "GPT-5"
	a.applyProviderUpdate(&openCodeProviderReply{
		backendID: agent.BackendClaude,
		auth:      agent.AuthStatus{Installed: true, SignedIn: true, Detail: "claude.ai (pro)"},
		models: []opencode.ConsoleModel{
			cliTestModel(agent.BackendClaude, "claude", "Claude Code", "sonnet", "Claude Sonnet", agent.ProtocolCLIClaude),
			cliTestModel(agent.BackendClaude, "claude", "Claude Code", "opus", "Claude Opus", agent.ProtocolCLIClaude),
		},
	})
	a.applyProviderUpdate(&openCodeProviderReply{
		backendID: agent.BackendCodex,
		auth:      agent.AuthStatus{Installed: true, SignedIn: true, Detail: "ChatGPT"},
		models: []opencode.ConsoleModel{
			cliTestModel(agent.BackendCodex, "codex", "OpenAI Codex", "gpt-5.3-codex", "GPT-5.3 Codex", agent.ProtocolCLICodex),
		},
	})
	a.applyProviderUpdate(&openCodeProviderReply{
		backendID: agent.BackendAntigravity,
		auth:      agent.AuthStatus{Installed: true, SignedIn: true, Detail: "Signed in"},
		models: []opencode.ConsoleModel{
			cliTestModel(agent.BackendAntigravity, "antigravity", "Antigravity", "gemini-2.5-pro", "Gemini 2.5 Pro", agent.ProtocolCLIAntigravity),
		},
	})
}

func TestSidebarParentAndSubagentPickerUI(t *testing.T) {
	a := newRunTestApp(t)
	ctx := context.Background()
	a.openCode.panelOpen = true
	seedMultiProviderApp(a)
	a.settings.OpenCode = &opencodeSettings{ProviderID: "claude", ModelID: "sonnet"}
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"opencode-model-btn", "opencode-subagent-btn"} {
		if _, ok := findBoxID(a.page.Boxes(), id); !ok {
			t.Fatalf("missing sidebar model pill %q", id)
		}
	}
	if a.view.OpenCodePanel.ModelLabel != "Claude Sonnet" {
		t.Fatalf("parent label = %q, want Claude Sonnet", a.view.OpenCodePanel.ModelLabel)
	}
	if !strings.Contains(a.view.OpenCodePanel.SubagentLabel, "DeepSeek V4 Flash") {
		t.Fatalf("default subagent label = %q, want DeepSeek", a.view.OpenCodePanel.SubagentLabel)
	}

	// Open subagent picker and pick OpenCode DeepSeek explicitly while parent stays Claude Code.
	if err := a.onClick(ctx, ownframe.Box{Action: "opencode-panel-subagent-toggle"}); err != nil {
		t.Fatal(err)
	}
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"opencode-model-menu", "opencode-subagent-auto", "opencode-subagent-off"} {
		if _, ok := findBoxID(a.page.Boxes(), id); !ok {
			t.Fatalf("missing subagent picker item %q", id)
		}
	}
	if err := a.onClick(ctx, ownframe.Box{Action: "opencode-panel-subagent-pick:opencode/deepseek-v4-flash"}); err != nil {
		t.Fatal(err)
	}
	if st := a.openCodeSettingsView(); st.ProviderID != "claude" || st.ModelID != "sonnet" || st.SubagentProviderID != "opencode" || st.SubagentModelID != "deepseek-v4-flash" {
		t.Fatalf("parent/subagent settings = %+v", st)
	}

	// Toggle subagents off then back to auto.
	if err := a.onClick(ctx, ownframe.Box{Action: "opencode-panel-subagent-pick:off"}); err != nil {
		t.Fatal(err)
	}
	if a.openCodePanelView().SubagentLabel != "Off" {
		t.Fatalf("subagent off label = %q", a.openCodePanelView().SubagentLabel)
	}
	if err := a.onClick(ctx, ownframe.Box{Action: "opencode-panel-subagent-pick:auto"}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(a.openCodePanelView().SubagentLabel, "Auto") {
		t.Fatalf("subagent auto label = %q", a.openCodePanelView().SubagentLabel)
	}
}

func TestInlineCardParentSubagentPickerAndExplainUI(t *testing.T) {
	a := inlineEditorApp(t, "func f() int {\n\treturn 1\n}\n", 0, 0, &inlineFake{reply: "ok"})
	t.Cleanup(func() { a.cancelAllOpenCodeRuns(); a.Close() })
	ctx := context.Background()
	seedMultiProviderApp(a)
	a.showInlineCard(2)
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"inline-card-parent-btn", "inline-card-subagent-btn", "inline-card-explain", "inline-card-send"} {
		if _, ok := findBoxID(a.Page().Boxes(), id); !ok {
			t.Fatalf("missing inline card control %q", id)
		}
	}

	// Pick parent = Claude Code via inline card picker.
	if err := a.onClick(ctx, ownframe.Box{Action: "inline-card-model-toggle:parent"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := findBoxID(a.Page().Boxes(), "inline-card-picker"); !ok {
		t.Fatal("inline-card-picker did not render")
	}
	if err := a.onClick(ctx, ownframe.Box{Action: "inline-card-model-pick:parent:claude/sonnet"}); err != nil {
		t.Fatal(err)
	}
	if st := a.openCodeSettingsView(); st.ProviderID != "claude" || st.ModelID != "sonnet" {
		t.Fatalf("parent after inline pick = %+v", st)
	}

	// Pick subagent = Codex via inline card picker.
	if err := a.onClick(ctx, ownframe.Box{Action: "inline-card-model-toggle:subagent"}); err != nil {
		t.Fatal(err)
	}
	if err := a.onClick(ctx, ownframe.Box{Action: "inline-card-model-pick:subagent:codex/gpt-5.3-codex"}); err != nil {
		t.Fatal(err)
	}
	if st := a.openCodeSettingsView(); st.SubagentProviderID != "codex" || st.SubagentModelID != "gpt-5.3-codex" {
		t.Fatalf("subagent after inline pick = %+v", st)
	}
}

func TestSettingsAIProvidersAndSubagentControlsRender(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()
	seedMultiProviderApp(a)
	if err := a.onClick(ctx, ownframe.Box{Action: "settings-open"}); err != nil {
		t.Fatal(err)
	}
	if err := a.onClick(ctx, ownframe.Box{Action: "settings-tab:opencode"}); err != nil {
		t.Fatal(err)
	}
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{
		"opencode-api-key",
		"opencode-provider-claude",
		"opencode-provider-codex",
		"opencode-provider-antigravity",
		"opencode-providers-detect",
		"opencode-model",
		"opencode-subagents-toggle",
		"opencode-subagent-model",
		"opencode-subagent-save",
		"opencode-explore-model",
		"opencode-explore-save",
		"opencode-subagent-conc-dec",
		"opencode-subagent-conc-inc",
		"opencode-max-steps-dec",
		"opencode-max-steps-val",
		"opencode-max-steps-inc",
		"opencode-max-steps-reset",
		"opencode-subagent-steps-dec",
		"opencode-subagent-steps-val",
		"opencode-subagent-steps-inc",
		"opencode-subagent-steps-reset",
	} {
		if _, ok := boxByID(a.page.Boxes(), id); !ok {
			t.Errorf("Settings AI tab control %q is missing", id)
		}
	}
}

func TestScreenshotMultiProviderAndSubagentUI(t *testing.T) {
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") != "1" {
		t.Skip("set OWNFRAME_CODE_VIEW_SCREENSHOT=1 to capture screenshots")
	}
	ctx := context.Background()

	// 1. Sidebar with parent = Claude Code, subagent = DeepSeek, and subagent menu open.
	a := newRunTestApp(t)
	a.Page().SetSize(1440, 900)
	a.openCode.panelOpen = true
	seedMultiProviderApp(a)
	a.settings.OpenCode = &opencodeSettings{ProviderID: "claude", ModelID: "sonnet"}
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	writeShot(t, a, "multi-provider-sidebar")

	if err := a.onClick(ctx, ownframe.Box{Action: "opencode-panel-subagent-toggle"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	a.openCodeMenuMetrics()
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	writeShot(t, a, "multi-provider-sidebar-subagent-menu")

	// 2. Inline card with Parent + Subagent pills and picker open (requires an open editor file).
	ia := inlineEditorApp(t, "package main\n\nfunc orchestrate(prompt string) error {\n\treturn runSubagents(prompt)\n}\n", 0, 0, &inlineFake{reply: "ok"})
	t.Cleanup(func() { ia.cancelAllOpenCodeRuns(); ia.Close() })
	ia.Page().SetSize(1440, 900)
	ia.openCode.panelOpen = true
	seedMultiProviderApp(ia)
	ia.settings.OpenCode = &opencodeSettings{ProviderID: "claude", ModelID: "sonnet"}
	ia.showInlineCard(3)
	ia.refresh()
	if err := ia.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	writeShot(t, ia, "multi-provider-inline-card")

	if err := ia.onClick(ctx, ownframe.Box{Action: "inline-card-model-toggle:subagent"}); err != nil {
		t.Fatal(err)
	}
	if err := ia.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	writeShot(t, ia, "multi-provider-inline-card-picker")

	// 3. Settings -> AI & Agents tab (top and scrolled).
	a.openCode.modelMenuOpen = false
	if err := a.onClick(ctx, ownframe.Box{Action: "settings-open"}); err != nil {
		t.Fatal(err)
	}
	if err := a.onClick(ctx, ownframe.Box{Action: "settings-tab:opencode"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	writeShot(t, a, "multi-provider-settings-top")

	a.updateSettingsScrollMetrics()
	a.settingsScrollOffset = 680
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	writeShot(t, a, "multi-provider-settings-scrolled")
}

func TestAutomaticParentModelYieldsToEmberAndUserChoice(t *testing.T) {
	a := newRunTestApp(t)
	ds := menuModel("deepseek", "DeepSeek", "deepseek-v4-flash", true)
	ember := menuModel(agent.DefaultModelProvider, "OpenCode Go", agent.DefaultModelID, true)
	want := func(provider, model string) {
		t.Helper()
		if p, m := a.openCodeSelectedModel(); p != provider || m != model {
			t.Fatalf("selected = %s/%s, want %s/%s", p, m, provider, model)
		}
	}

	a.openCode.consoleModels = []opencode.ConsoleModel{ds}
	want("deepseek", "deepseek-v4-flash")
	// Ember arriving later replaces the fallback, which was never saved.
	a.openCode.consoleModels = []opencode.ConsoleModel{ds, ember}
	want(agent.DefaultModelProvider, agent.DefaultModelID)

	if err := a.pickOpenCodeModel("deepseek/deepseek-v4-flash"); err != nil {
		t.Fatal(err)
	}
	want("deepseek", "deepseek-v4-flash")
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/opencode"
)

func cliModel(providerID, id, protocol, baseURL string) opencode.ConsoleModel {
	return opencode.ConsoleModel{
		ProviderID:     providerID,
		ProviderName:   providerID,
		ID:             id,
		Name:           id,
		Type:           "chat",
		ToolsKnown:     true,
		ToolsSupported: true,
		APIs: map[string]opencode.ConsoleModelAPI{
			protocol: {BaseURL: baseURL},
		},
	}
}

func TestCLIProtocolsResolveAndValidate(t *testing.T) {
	cases := []struct {
		protocol string
		backend  string
		baseURL  string
	}{
		{ProtocolCLICodex, BackendCodex, "cli://codex"},
		{ProtocolCLIClaude, BackendClaude, "cli://claude"},
		{ProtocolCLIAntigravity, BackendAntigravity, "cli://antigravity"},
	}

	for _, tc := range cases {
		if !IsCLIProtocol(tc.protocol) {
			t.Errorf("IsCLIProtocol(%q) = false, want true", tc.protocol)
		}
		if got := BackendIDForProtocol(tc.protocol); got != tc.backend {
			t.Errorf("BackendIDForProtocol(%q) = %q, want %q", tc.protocol, got, tc.backend)
		}
		m := cliModel(tc.backend, "test-model", tc.protocol, tc.baseURL)
		if got := BackendIDForModel(m); got != tc.backend {
			t.Errorf("BackendIDForModel(%q) = %q, want %q", tc.protocol, got, tc.backend)
		}
		tg, err := ResolveModel(m)
		if err != nil {
			t.Fatalf("ResolveModel(%q) error = %v", tc.protocol, err)
		}
		if tg.Protocol != tc.protocol || tg.BaseURL != tc.baseURL || !tg.ToolsSupported {
			t.Fatalf("ResolveModel(%q) = %+v", tc.protocol, tg)
		}
		if err := tg.Validate(); err != nil {
			t.Fatalf("Validate(%q) error = %v", tc.protocol, err)
		}
	}

	if IsCLIProtocol(ProtocolChatCompletions) || IsCLIProtocol("unknown") {
		t.Error("non-CLI protocol reported as CLI")
	}
	if got := BackendIDForProtocol(ProtocolResponses); got != BackendOpenCode {
		t.Errorf("BackendIDForProtocol(responses) = %q, want %q", got, BackendOpenCode)
	}
	httpModel := opencode.ConsoleModel{
		ProviderID: "deepseek", ID: "deepseek-chat", Type: "chat",
		ToolsKnown: true, ToolsSupported: true,
		APIs: map[string]opencode.ConsoleModelAPI{
			ProtocolChatCompletions: {BaseURL: "https://api.example/v1"},
		},
	}
	if got := BackendIDForModel(httpModel); got != BackendOpenCode {
		t.Errorf("BackendIDForModel(http) = %q, want %q", got, BackendOpenCode)
	}

	// Reject invalid schemes, wrong backend hosts, userinfo, non-chat, no-tools.
	badModels := map[string]opencode.ConsoleModel{
		"https scheme for cli": cliModel(BackendCodex, "m", ProtocolCLICodex, "https://codex"),
		"http scheme for cli":  cliModel(BackendClaude, "m", ProtocolCLIClaude, "http://127.0.0.1"),
		"mismatched host":      cliModel(BackendCodex, "m", ProtocolCLICodex, "cli://claude"),
		"empty host":           cliModel(BackendCodex, "m", ProtocolCLICodex, "cli:///codex"),
		"userinfo rejected":    cliModel(BackendCodex, "m", ProtocolCLICodex, "cli://user@codex"),
		"cli scheme for http":  cliModel("p", "m", ProtocolChatCompletions, "cli://codex"),
		"non-chat": func() opencode.ConsoleModel {
			m := cliModel(BackendCodex, "m", ProtocolCLICodex, "cli://codex")
			m.Type = "embedding"
			return m
		}(),
		"no tools": func() opencode.ConsoleModel {
			m := cliModel(BackendClaude, "m", ProtocolCLIClaude, "cli://claude")
			m.ToolsSupported = false
			return m
		}(),
		"tools unknown": func() opencode.ConsoleModel {
			m := cliModel(BackendAntigravity, "m", ProtocolCLIAntigravity, "cli://antigravity")
			m.ToolsKnown = false
			return m
		}(),
	}
	for name, m := range badModels {
		if _, err := ResolveModel(m); err == nil {
			t.Errorf("%s: expected ResolveModel to fail", name)
		}
	}

	// Also ensure Validate directly rejects invalid CLI ModelTargets.
	badTargets := []ModelTarget{
		{ProviderID: BackendCodex, ModelID: "m", Protocol: ProtocolCLICodex, BaseURL: "https://codex", ToolsSupported: true},
		{ProviderID: BackendCodex, ModelID: "m", Protocol: ProtocolCLICodex, BaseURL: "cli://other", ToolsSupported: true},
		{ProviderID: BackendCodex, ModelID: "m", Protocol: ProtocolCLICodex, BaseURL: "cli://u:p@codex", ToolsSupported: true},
		{ProviderID: BackendCodex, ModelID: "m", Protocol: ProtocolCLICodex, BaseURL: "", ToolsSupported: true},
		{ProviderID: BackendCodex, ModelID: "m", Protocol: ProtocolCLICodex, BaseURL: "cli://codex", ToolsSupported: false},
	}
	for _, tg := range badTargets {
		if err := tg.Validate(); err == nil {
			t.Errorf("Validate(%+v) succeeded, want error", tg)
		}
	}
}

func TestPreferredDeepSeekModelPriority(t *testing.T) {
	makeModel := func(id, name string, eligible bool) opencode.ConsoleModel {
		return opencode.ConsoleModel{
			ProviderID:     "deepseek",
			ID:             id,
			Name:           name,
			Type:           "chat",
			ToolsKnown:     true,
			ToolsSupported: eligible,
			APIs: map[string]opencode.ConsoleModelAPI{
				ProtocolChatCompletions: {BaseURL: "https://x.example/v1"},
			},
		}
	}

	// Exact priority order: deepseek-v4-flash > deepseek-v4 > deepseek-chat > deepseek-reasoner > substring.
	all := []opencode.ConsoleModel{
		makeModel("custom-deepseek-r1", "Custom DeepSeek", true),
		makeModel("deepseek-reasoner", "DeepSeek Reasoner", true),
		makeModel("deepseek-chat", "DeepSeek Chat", true),
		makeModel("deepseek-v4", "DeepSeek V4", true),
		makeModel("DeepSeek-V4-Flash", "DeepSeek V4 Flash", true),
	}
	got, ok := PreferredDeepSeekModel(all)
	if !ok || got.ID != "DeepSeek-V4-Flash" {
		t.Fatalf("priority 1 = %+v %v, want DeepSeek-V4-Flash", got, ok)
	}

	// Ineligible deepseek-v4-flash is skipped in favor of eligible deepseek-v4.
	all[4].ToolsSupported = false
	got, ok = PreferredDeepSeekModel(all)
	if !ok || got.ID != "deepseek-v4" {
		t.Fatalf("priority 2 = %+v %v, want deepseek-v4", got, ok)
	}

	// Without v4-flash and v4, picks deepseek-chat over deepseek-reasoner.
	got, ok = PreferredDeepSeekModel(all[:3])
	if !ok || got.ID != "deepseek-chat" {
		t.Fatalf("priority 3 = %+v %v, want deepseek-chat", got, ok)
	}

	// Without chat, picks deepseek-reasoner over substring match.
	got, ok = PreferredDeepSeekModel(all[:2])
	if !ok || got.ID != "deepseek-reasoner" {
		t.Fatalf("priority 4 = %+v %v, want deepseek-reasoner", got, ok)
	}

	// Fallback to substring match in Name.
	byName := []opencode.ConsoleModel{
		makeModel("gpt-5", "GPT-5", true),
		makeModel("ds-preview", "DeepSeek Preview", true),
	}
	got, ok = PreferredDeepSeekModel(byName)
	if !ok || got.ID != "ds-preview" {
		t.Fatalf("name fallback = %+v %v, want ds-preview", got, ok)
	}

	// None matching returns false.
	if _, ok := PreferredDeepSeekModel([]opencode.ConsoleModel{makeModel("gpt-5", "GPT-5", true)}); ok {
		t.Fatal("expected no DeepSeek match")
	}
}

func TestCLIProviderCompleteAndStream(t *testing.T) {
	codexTarget := ModelTarget{
		ProviderID:     BackendCodex,
		ModelID:        "gpt-5-codex",
		Protocol:       ProtocolCLICodex,
		BaseURL:        "cli://codex",
		ToolsSupported: true,
	}
	baseReq := Request{
		SessionID: "sess-1",
		TurnID:    "turn-1",
		Model:     codexTarget,
		Messages:  []Message{{Role: RoleUser, Content: "hello"}},
	}

	t.Run("plain text without tools", func(t *testing.T) {
		var seenReq CLIRunRequest
		p, err := NewCLIProvider(BackendCodex, WithCLIWorkdir("/repo"), WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
			seenReq = r
			return `{"content":"Hello from CLI"}`, nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		var evs []Event
		res, err := p.Stream(context.Background(), baseReq, func(e Event) { evs = append(evs, e) })
		if err != nil {
			t.Fatalf("Stream error = %v", err)
		}
		if res.Status != StatusCompleted || res.Text != "Hello from CLI" || res.FinishReason != "stop" || len(res.ToolCalls) != 0 {
			t.Fatalf("unexpected result: %+v", res)
		}
		if seenReq.Backend != BackendCodex || seenReq.Model != "gpt-5-codex" || seenReq.Workdir != "/repo" {
			t.Fatalf("unexpected CLIRunRequest: %+v", seenReq)
		}
		if !strings.Contains(seenReq.Prompt, "LLM backend for own-code") {
			t.Fatalf("prompt missing backend instructions: %s", seenReq.Prompt)
		}
		if len(evs) != 1 || evs[0].Kind != EventTextDelta || evs[0].Text != "Hello from CLI" || evs[0].SessionID != "sess-1" || evs[0].TurnID != "turn-1" {
			t.Fatalf("unexpected events: %+v", evs)
		}
	})

	t.Run("tool calls with string and object arguments", func(t *testing.T) {
		req := baseReq
		req.Tools = []ToolSpec{
			{Name: "read_file", Description: "Read a file"},
			{Name: "list_dir", Description: "List a directory"},
		}
		p, err := NewCLIProvider(BackendCodex, WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
			// Verify schema declares tool_calls enum and string arguments.
			var schema map[string]any
			if err := json.Unmarshal(r.Schema, &schema); err != nil {
				t.Fatalf("invalid schema JSON: %v", err)
			}
			props := schema["properties"].(map[string]any)
			if _, ok := props["tool_calls"]; !ok {
				t.Fatal("schema missing tool_calls")
			}
			return `{"content":"Inspecting","tool_calls":[{"name":"read_file","arguments":"{\"path\":\"main.go\"}"},{"name":"list_dir","arguments":{"path":"."}}]}`, nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		var evs []Event
		res, err := p.Stream(context.Background(), req, func(e Event) { evs = append(evs, e) })
		if err != nil {
			t.Fatalf("Stream error = %v", err)
		}
		if res.Status != StatusCompleted || res.Text != "Inspecting" || res.FinishReason != "tool_calls" || len(res.ToolCalls) != 2 {
			t.Fatalf("unexpected result: %+v", res)
		}
		if res.ToolCalls[0].Name != "read_file" || string(res.ToolCalls[0].Arguments) != `{"path":"main.go"}` || res.ToolCalls[0].ID == "" {
			t.Fatalf("call 0 = %+v", res.ToolCalls[0])
		}
		if res.ToolCalls[1].Name != "list_dir" || string(res.ToolCalls[1].Arguments) != `{"path":"."}` || res.ToolCalls[1].ID == "" {
			t.Fatalf("call 1 = %+v", res.ToolCalls[1])
		}
		if len(evs) != 3 || evs[0].Kind != EventTextDelta || evs[1].Kind != EventToolCall || evs[2].Kind != EventToolCall {
			t.Fatalf("unexpected events: %+v", evs)
		}
	})

	t.Run("undeclared tool rejected", func(t *testing.T) {
		req := baseReq
		req.Tools = []ToolSpec{{Name: "read_file"}}
		p, _ := NewCLIProvider(BackendCodex, WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
			return `{"content":"","tool_calls":[{"name":"shell_exec","arguments":"{}"}]}`, nil
		}))
		res, err := p.Complete(context.Background(), req)
		if err == nil || res.Status != StatusFailed {
			t.Fatalf("expected failure for undeclared tool, got res=%+v err=%v", res, err)
		}
	})

	t.Run("invalid JSON arguments rejected", func(t *testing.T) {
		req := baseReq
		req.Tools = []ToolSpec{{Name: "read_file"}}
		badPayloads := []string{
			`{"content":"","tool_calls":[{"name":"read_file","arguments":"{not-json"}]}`,
			`{"content":"","tool_calls":[{"name":"read_file","arguments":"[1,2,3]"}]}`,
			`{"content":"","tool_calls":[{"name":"read_file","arguments":"null"}]}`,
			`{"content":"","tool_calls":[{"name":"read_file","arguments":123}]}`,
			`{"content":"ok","unknown_field":true}`,
		}
		for _, payload := range badPayloads {
			p, _ := NewCLIProvider(BackendCodex, WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
				return payload, nil
			}))
			res, err := p.Complete(context.Background(), req)
			if err == nil || res.Status != StatusFailed {
				t.Errorf("payload %s: expected failure, got res=%+v err=%v", payload, res, err)
			}
		}
	})

	t.Run("Claude JSON envelope with structured_output and usage", func(t *testing.T) {
		claudeTarget := ModelTarget{
			ProviderID: BackendClaude, ModelID: "sonnet", Protocol: ProtocolCLIClaude,
			BaseURL: "cli://claude", ToolsSupported: true,
		}
		req := Request{
			SessionID: "sess-2", TurnID: "turn-2", Model: claudeTarget,
			Messages: []Message{{Role: RoleUser, Content: "read main.go"}},
			Tools:    []ToolSpec{{Name: "read_file"}},
		}
		p, _ := NewCLIProvider(BackendClaude, WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
			return `{"type":"result","is_error":false,"result":"ignored","structured_output":{"content":"Reading now","tool_calls":[{"name":"read_file","arguments":"{\"path\":\"main.go\"}"}]},"usage":{"input_tokens":12,"output_tokens":8}}`, nil
		}))
		var evs []Event
		res, err := p.Stream(context.Background(), req, func(e Event) { evs = append(evs, e) })
		if err != nil {
			t.Fatalf("Stream error = %v", err)
		}
		if res.Text != "Reading now" || len(res.ToolCalls) != 1 || res.Usage == nil || res.Usage.TotalTokens != 20 {
			t.Fatalf("unexpected result: %+v", res)
		}
		if len(evs) != 3 || evs[2].Kind != EventUsage || evs[2].Usage.TotalTokens != 20 {
			t.Fatalf("unexpected events: %+v", evs)
		}
	})

	t.Run("Claude JSON envelope plain text result when no tools", func(t *testing.T) {
		claudeTarget := ModelTarget{
			ProviderID: BackendClaude, ModelID: "sonnet", Protocol: ProtocolCLIClaude,
			BaseURL: "cli://claude", ToolsSupported: true,
		}
		req := Request{
			SessionID: "sess-2", TurnID: "turn-2", Model: claudeTarget,
			Messages: []Message{{Role: RoleUser, Content: "hi"}},
		}
		p, _ := NewCLIProvider(BackendClaude, WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
			return `{"type":"result","is_error":false,"result":"Plain text answer","usage":{"input_tokens":3,"output_tokens":4}}`, nil
		}))
		res, err := p.Complete(context.Background(), req)
		if err != nil || res.Text != "Plain text answer" || res.Usage.TotalTokens != 7 {
			t.Fatalf("got res=%+v err=%v", res, err)
		}
	})

	t.Run("Claude JSON envelope with is_error true", func(t *testing.T) {
		claudeTarget := ModelTarget{
			ProviderID: BackendClaude, ModelID: "sonnet", Protocol: ProtocolCLIClaude,
			BaseURL: "cli://claude", ToolsSupported: true,
		}
		req := Request{
			SessionID: "sess-2", TurnID: "turn-2", Model: claudeTarget,
			Messages: []Message{{Role: RoleUser, Content: "hi"}},
		}
		p, _ := NewCLIProvider(BackendClaude, WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
			return `{"type":"result","is_error":true,"result":"subscription quota exceeded"}`, nil
		}))
		res, err := p.Complete(context.Background(), req)
		if err == nil || res.Status != StatusFailed || !strings.Contains(err.Error(), "subscription quota exceeded") {
			t.Fatalf("expected error from is_error envelope, got res=%+v err=%v", res, err)
		}
	})

	t.Run("context cancellation", func(t *testing.T) {
		// Pre-canceled context does not invoke runner.
		called := false
		p, _ := NewCLIProvider(BackendCodex, WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
			called = true
			return `{"content":"late"}`, nil
		}))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res, err := p.Complete(ctx, baseReq)
		if !errors.Is(err, ErrInterrupted) || res.Status != StatusInterrupted || called {
			t.Fatalf("pre-canceled: res=%+v err=%v called=%v", res, err, called)
		}

		// Canceled during runner execution.
		ctx2, cancel2 := context.WithCancel(context.Background())
		p2, _ := NewCLIProvider(BackendCodex, WithCLIRunner(func(ctx context.Context, r CLIRunRequest) (string, error) {
			cancel2()
			return "", ctx.Err()
		}))
		res, err = p2.Stream(ctx2, baseReq, func(Event) { t.Error("unexpected event after cancel") })
		if !errors.Is(err, ErrInterrupted) || res.Status != StatusInterrupted {
			t.Fatalf("during-run cancel: res=%+v err=%v", res, err)
		}
	})
}

func TestParseCodexModelList(t *testing.T) {
	raw := json.RawMessage(`{
		"data": [
			{"id":"gpt-5-codex","model":"gpt-5-codex","displayName":"GPT-5 Codex","description":"Coding model","hidden":false},
			{"id":"internal-hidden","model":"internal-hidden","displayName":"Hidden","hidden":true},
			{"id":"o3","displayName":"o3"},
			{"id":"gpt-5-codex","displayName":"Duplicate"}
		]
	}`)
	models, err := ParseCodexModelList(raw)
	if err != nil {
		t.Fatalf("ParseCodexModelList error = %v", err)
	}
	if len(models) != 2 {
		t.Fatalf("len(models) = %d, want 2: %+v", len(models), models)
	}
	if models[0].ID != "gpt-5-codex" || models[0].Name != "GPT-5 Codex" ||
		models[0].ProviderID != BackendCodex || models[0].ProviderName != "OpenAI Codex" ||
		models[0].APIs[ProtocolCLICodex].BaseURL != "cli://codex" || !Eligible(models[0]) {
		t.Fatalf("model[0] = %+v", models[0])
	}
	if models[1].ID != "o3" || models[1].Name != "o3" {
		t.Fatalf("model[1] = %+v", models[1])
	}

	// Direct JSON array also works.
	arrModels, err := ParseCodexModelList(json.RawMessage(`[{"id":"codex-mini","name":"Codex Mini"}]`))
	if err != nil || len(arrModels) != 1 || arrModels[0].ID != "codex-mini" {
		t.Fatalf("array parse = %+v %v", arrModels, err)
	}

	if _, err := ParseCodexModelList(json.RawMessage(`{bad`)); err == nil {
		t.Fatal("expected error for malformed JSON")
	}
}

func TestParseClaudeAuthStatus(t *testing.T) {
	st := ParseClaudeAuthStatus(`{"loggedIn":true,"authMethod":"claudeai","subscriptionType":"max"}`)
	if !st.Installed || !st.SignedIn || !strings.Contains(st.Detail, "max") || !strings.Contains(st.Detail, "claudeai") {
		t.Fatalf("logged in status = %+v", st)
	}

	st = ParseClaudeAuthStatus(`{"loggedIn":false,"authMethod":"none","subscriptionType":""}`)
	if !st.Installed || st.SignedIn {
		t.Fatalf("logged out status = %+v", st)
	}

	st = ParseClaudeAuthStatus(`not valid json`)
	if !st.Installed || st.SignedIn {
		t.Fatalf("invalid json status = %+v", st)
	}
}

func TestParseAntigravityModels(t *testing.T) {
	// JSON object with models array (mixed strings and objects).
	jsonOut := `{"models":[{"id":"gemini-2.5-pro","displayName":"Gemini 2.5 Pro"},"gemini-2.5-flash"]}`
	models := ParseAntigravityModels(jsonOut)
	if len(models) != 2 || models[0].ID != "gemini-2.5-pro" || models[0].Name != "Gemini 2.5 Pro" || models[1].ID != "gemini-2.5-flash" {
		t.Fatalf("json parse = %+v", models)
	}
	for _, m := range models {
		if m.ProviderID != BackendAntigravity || m.ProviderName != "Antigravity" ||
			m.APIs[ProtocolCLIAntigravity].BaseURL != "cli://antigravity" || !Eligible(m) {
			t.Fatalf("bad antigravity model metadata: %+v", m)
		}
	}

	// Bullet list format.
	bullets := `
Available models:
- gemini-2.5-pro (Gemini 2.5 Pro)
- gemini-2.5-flash - Gemini 2.5 Flash
* claude-sonnet-4-5
`
	models = ParseAntigravityModels(bullets)
	if len(models) != 3 || models[0].ID != "gemini-2.5-pro" || models[0].Name != "Gemini 2.5 Pro" ||
		models[1].ID != "gemini-2.5-flash" || models[1].Name != "Gemini 2.5 Flash" ||
		models[2].ID != "claude-sonnet-4-5" {
		t.Fatalf("bullet parse = %+v", models)
	}

	// Tabular format with header and separator.
	table := `
ID                  NAME
------------------  -----------------
gemini-2.5-pro      Gemini 2.5 Pro
claude-sonnet-4-5   Claude Sonnet 4.5
`
	models = ParseAntigravityModels(table)
	if len(models) != 2 || models[0].ID != "gemini-2.5-pro" || models[0].Name != "Gemini 2.5 Pro" ||
		models[1].ID != "claude-sonnet-4-5" || models[1].Name != "Claude Sonnet 4.5" {
		t.Fatalf("table parse = %+v", models)
	}
}

func TestWithoutEnv(t *testing.T) {
	orig := []string{
		"PATH=/usr/bin",
		"OPENAI_API_KEY=sk-openai-secret",
		"ANTHROPIC_API_KEY=sk-ant-secret",
		"HOME=/home/user",
	}
	got := withoutEnv(orig, "OPENAI_API_KEY", "ANTHROPIC_API_KEY")
	if len(orig) != 4 {
		t.Fatal("original env slice mutated")
	}
	if len(got) != 2 {
		t.Fatalf("withoutEnv = %v, want 2 entries", got)
	}
	for _, entry := range got {
		if strings.HasPrefix(entry, "OPENAI_API_KEY=") || strings.HasPrefix(entry, "ANTHROPIC_API_KEY=") {
			t.Fatalf("secret key was not stripped: %v", got)
		}
	}
}

func TestProviderRegistryMultiBackendRouting(t *testing.T) {
	r := NewProviderRegistry()

	// Default stays OpenCode Console with API key auth.
	def, ok := r.Default()
	if !ok || def.ID != BackendOpenCode || def.AuthKind != AuthKindAPIKey {
		t.Fatalf("Default() = %+v %v", def, ok)
	}

	// All 4 backends are registered.
	for _, id := range []string{BackendOpenCode, BackendCodex, BackendClaude, BackendAntigravity} {
		d, ok := r.Get(id)
		if !ok {
			t.Fatalf("missing backend %q", id)
		}
		if id != BackendOpenCode {
			if d.AuthKind != AuthKindCLI || d.CheckAuth == nil {
				t.Fatalf("CLI descriptor %q missing AuthKindCLI or CheckAuth: %+v", id, d)
			}
			prov, err := d.NewRequestProvider("")
			if err != nil || prov == nil {
				t.Fatalf("NewRequestProvider(%q) = %v, %v", id, prov, err)
			}
		}
	}

	// DescriptorForTarget routes each protocol to its backend.
	routeCases := []struct {
		protocol string
		wantID   string
	}{
		{ProtocolChatCompletions, BackendOpenCode},
		{ProtocolResponses, BackendOpenCode},
		{ProtocolMessages, BackendOpenCode},
		{ProtocolGenerateContent, BackendOpenCode},
		{ProtocolCLICodex, BackendCodex},
		{ProtocolCLIClaude, BackendClaude},
		{ProtocolCLIAntigravity, BackendAntigravity},
	}
	for _, rc := range routeCases {
		d, ok := r.DescriptorForTarget(ModelTarget{Protocol: rc.protocol})
		if !ok || d.ID != rc.wantID {
			t.Errorf("DescriptorForTarget(%q) = (%q, %v), want %q", rc.protocol, d.ID, ok, rc.wantID)
		}
	}

	// DescriptorForModel inspects m.APIs.
	mCodex := cliModel(BackendCodex, "gpt-5-codex", ProtocolCLICodex, "cli://codex")
	if d, ok := r.DescriptorForModel(mCodex); !ok || d.ID != BackendCodex {
		t.Fatalf("DescriptorForModel(codex) = (%+v, %v)", d, ok)
	}
	mHTTP := opencode.ConsoleModel{
		ProviderID: "deepseek", ID: DefaultDeepSeekModel, Type: "chat",
		ToolsKnown: true, ToolsSupported: true,
		APIs: map[string]opencode.ConsoleModelAPI{
			ProtocolChatCompletions: {BaseURL: "https://api.example/v1"},
		},
	}
	if d, ok := r.DescriptorForModel(mHTTP); !ok || d.ID != BackendOpenCode {
		t.Fatalf("DescriptorForModel(http) = (%+v, %v)", d, ok)
	}
}

package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/opencode"
)

const (
	cliAuthTimeout    = 10 * time.Second
	cliCatalogTimeout = 15 * time.Second
	cliMaxScanBytes   = 4 << 20
	cliMaxErrorRunes  = 300
)

// CLIRunRequest describes a single CLI-backed inference invocation.
type CLIRunRequest struct {
	Backend string
	Model   string
	Prompt  string
	Schema  []byte
	Workdir string
}

// CLIRunner executes one CLI inference request and returns its raw stdout/output.
type CLIRunner func(ctx context.Context, req CLIRunRequest) (string, error)

// CLIOption configures a CLIProvider.
type CLIOption func(*CLIProvider)

// WithCLIRunner overrides the subprocess runner (primarily for testing).
func WithCLIRunner(r CLIRunner) CLIOption {
	return func(p *CLIProvider) {
		p.runner = r
	}
}

// WithCLIWorkdir sets the working directory passed to CLI subprocesses.
func WithCLIWorkdir(dir string) CLIOption {
	return func(p *CLIProvider) {
		p.workdir = strings.TrimSpace(dir)
	}
}

// CLIProvider implements Provider by invoking a local subscription CLI
// (OpenAI Codex, Claude Code, or Antigravity) with constrained structured output.
type CLIProvider struct {
	backend string
	workdir string
	runner  CLIRunner
}

var _ Provider = (*CLIProvider)(nil)

// NewCLIProvider constructs a CLI-backed Provider for one of BackendCodex,
// BackendClaude, or BackendAntigravity.
func NewCLIProvider(backend string, opts ...CLIOption) (*CLIProvider, error) {
	backend = strings.TrimSpace(backend)
	switch backend {
	case BackendCodex, BackendClaude, BackendAntigravity:
	default:
		return nil, fmt.Errorf("unsupported CLI backend %q", backend)
	}
	p := &CLIProvider{backend: backend}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	if p.runner == nil {
		switch backend {
		case BackendCodex:
			p.runner = runCodexCLI
		case BackendClaude:
			p.runner = runClaudeCLI
		case BackendAntigravity:
			p.runner = runAntigravityCLI
		}
	}
	return p, nil
}

// Complete performs a single non-streaming CLI inference turn.
func (p *CLIProvider) Complete(ctx context.Context, req Request) (Result, error) {
	return p.execute(ctx, req, nil)
}

// Stream performs a CLI inference turn and emits parsed text, tool calls, and
// usage synchronously to emit.
func (p *CLIProvider) Stream(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	return p.execute(ctx, req, emit)
}

func (p *CLIProvider) execute(ctx context.Context, req Request, emit func(Event)) (Result, error) {
	fail := func(e *Error) (Result, error) { return Result{Status: StatusFailed}, e }
	if p == nil || p.runner == nil {
		return fail(&Error{Kind: ErrKindInvalid, Message: "CLI provider is not configured"})
	}
	if ctx == nil {
		return fail(&Error{Kind: ErrKindInvalid, Message: "request context is nil"})
	}
	if strings.TrimSpace(req.SessionID) == "" {
		return fail(&Error{Kind: ErrKindInvalid, Message: "local session ID is required"})
	}
	if len(req.Messages) == 0 {
		return fail(&Error{Kind: ErrKindInvalid, Message: "request has no messages"})
	}
	if err := req.Model.Validate(); err != nil {
		return fail(&Error{Kind: ErrKindInvalid, Message: "model is not eligible: " + err.Error()})
	}
	if !IsCLIProtocol(req.Model.Protocol) {
		return fail(&Error{Kind: ErrKindInvalid, Message: fmt.Sprintf("CLI provider cannot serve non-CLI protocol %q", req.Model.Protocol)})
	}
	if got := BackendIDForProtocol(req.Model.Protocol); got != p.backend {
		return fail(&Error{Kind: ErrKindInvalid, Message: fmt.Sprintf("CLI provider %q cannot serve backend %q", p.backend, got)})
	}
	if ctx.Err() != nil {
		return Result{Status: StatusInterrupted}, ErrInterrupted
	}

	schema, err := cliResponseSchema(req.Tools)
	if err != nil {
		return fail(&Error{Kind: ErrKindInvalid, Message: "could not build CLI response schema: " + err.Error()})
	}
	prompt := cliPromptFor(req)
	raw, err := p.runner(ctx, CLIRunRequest{
		Backend: p.backend,
		Model:   req.Model.ModelID,
		Prompt:  prompt,
		Schema:  schema,
		Workdir: p.workdir,
	})
	if err != nil {
		if ctx.Err() != nil {
			return Result{Status: StatusInterrupted}, ErrInterrupted
		}
		var ae *Error
		if errors.As(err, &ae) {
			return Result{Status: StatusFailed}, ae
		}
		return fail(&Error{Kind: ErrKindTransport, Message: err.Error()})
	}
	if ctx.Err() != nil {
		return Result{Status: StatusInterrupted}, ErrInterrupted
	}

	res, err := parseCLIResponse(raw, req.Tools)
	if err != nil {
		var ae *Error
		if errors.As(err, &ae) {
			return Result{Status: StatusFailed}, ae
		}
		return fail(&Error{Kind: ErrKindMalformed, Message: err.Error()})
	}

	if emit != nil {
		if res.Text != "" {
			if ctx.Err() != nil {
				return Result{Status: StatusInterrupted}, ErrInterrupted
			}
			emit(Event{
				Kind:      EventTextDelta,
				SessionID: req.SessionID,
				TurnID:    req.TurnID,
				Text:      res.Text,
			})
		}
		for _, tc := range res.ToolCalls {
			if ctx.Err() != nil {
				return Result{Status: StatusInterrupted, Text: res.Text}, ErrInterrupted
			}
			tcCopy := tc
			emit(Event{
				Kind:      EventToolCall,
				SessionID: req.SessionID,
				TurnID:    req.TurnID,
				ToolCall:  &tcCopy,
			})
		}
		if res.Usage != nil && ctx.Err() == nil {
			u := *res.Usage
			emit(Event{
				Kind:      EventUsage,
				SessionID: req.SessionID,
				TurnID:    req.TurnID,
				Usage:     &u,
			})
		}
	}
	return res, nil
}

// cliResponseSchema builds a strict JSON Schema constraining CLI output to
// {content} or {content, tool_calls} where tool_calls[].arguments is a
// string-encoded JSON object for compatibility with strict validators (Codex).
func cliResponseSchema(tools []ToolSpec) ([]byte, error) {
	props := map[string]any{
		"content": map[string]any{
			"type": "string",
		},
	}
	required := []string{"content"}

	if len(tools) > 0 {
		names := make([]string, 0, len(tools))
		seen := make(map[string]struct{}, len(tools))
		for _, t := range tools {
			name := strings.TrimSpace(t.Name)
			if name == "" {
				continue
			}
			if _, dup := seen[name]; dup {
				continue
			}
			seen[name] = struct{}{}
			names = append(names, name)
		}
		if len(names) > 0 {
			props["tool_calls"] = map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"name": map[string]any{
							"type": "string",
							"enum": names,
						},
						"arguments": map[string]any{
							"type": "string",
						},
					},
					"required": []string{"name", "arguments"},
				},
			}
			required = append(required, "tool_calls")
		}
	}

	schema := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           props,
		"required":             required,
	}
	return json.Marshal(schema)
}

type cliPromptMessage struct {
	Role       Role            `json:"role"`
	Content    string          `json:"content,omitempty"`
	ToolCalls  []cliPromptCall `json:"tool_calls,omitempty"`
	ToolCallID string          `json:"tool_call_id,omitempty"`
}

type cliPromptCall struct {
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type cliPromptTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type cliPromptTranscript struct {
	Messages []cliPromptMessage `json:"messages"`
	Tools    []cliPromptTool    `json:"tools,omitempty"`
}

// cliPromptFor encodes the conversation transcript and declared tools into a
// structured prompt instructing the CLI to act purely as the LLM backend.
func cliPromptFor(req Request) string {
	transcript := cliPromptTranscript{
		Messages: make([]cliPromptMessage, 0, len(req.Messages)),
	}
	for _, m := range req.Messages {
		pm := cliPromptMessage{
			Role:       m.Role,
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
		}
		for _, tc := range m.ToolCalls {
			args := tc.Arguments
			if len(bytes.TrimSpace(args)) == 0 {
				args = json.RawMessage("{}")
			}
			pm.ToolCalls = append(pm.ToolCalls, cliPromptCall{
				ID:        tc.ID,
				Name:      tc.Name,
				Arguments: args,
			})
		}
		transcript.Messages = append(transcript.Messages, pm)
	}
	for _, t := range req.Tools {
		pt := cliPromptTool{
			Name:        t.Name,
			Description: t.Description,
		}
		if len(bytes.TrimSpace(t.Parameters)) > 0 {
			pt.Parameters = t.Parameters
		}
		transcript.Tools = append(transcript.Tools, pt)
	}
	encoded, _ := json.MarshalIndent(transcript, "", "  ")

	var b strings.Builder
	b.WriteString("You are acting strictly as the LLM backend for own-code.\n")
	b.WriteString("Do NOT execute any built-in CLI tools, shell commands, filesystem operations, web requests, or subagents.\n")
	b.WriteString("Return ONLY a single JSON object matching the required output schema, with no extra keys or prose.\n")
	if len(req.Tools) > 0 {
		b.WriteString("Put user-facing text in \"content\" and any requested tool invocations in \"tool_calls\".\n")
		b.WriteString("Use \"tool_calls\" ONLY for tools declared in the transcript's \"tools\" array.\n")
		b.WriteString("Each tool call's \"arguments\" MUST be a JSON-encoded string representing a JSON object (for example \"{\\\"path\\\":\\\"main.go\\\"}\").\n")
		b.WriteString("If no tool call is needed, return an empty \"tool_calls\": [] array.\n")
	} else {
		b.WriteString("Put your response text in \"content\". No tools are declared for this turn.\n")
	}
	b.WriteString("\nTranscript JSON:\n")
	b.Write(encoded)
	b.WriteByte('\n')
	return b.String()
}

type cliEnvelope struct {
	IsError          bool            `json:"is_error"`
	Result           json.RawMessage `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
	Usage            *cliUsage       `json:"usage"`
}

type cliUsage struct {
	InputTokens      int `json:"input_tokens"`
	OutputTokens     int `json:"output_tokens"`
	TotalTokens      int `json:"total_tokens"`
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

func (u *cliUsage) toUsage() *Usage {
	if u == nil {
		return nil
	}
	in := u.InputTokens
	if in == 0 {
		in = u.PromptTokens
	}
	out := u.OutputTokens
	if out == 0 {
		out = u.CompletionTokens
	}
	total := u.TotalTokens
	if total == 0 {
		total = in + out
	}
	if in == 0 && out == 0 && total == 0 {
		return nil
	}
	return &Usage{InputTokens: in, OutputTokens: out, TotalTokens: total}
}

type cliPayload struct {
	Content   string            `json:"content"`
	ToolCalls []cliToolCallItem `json:"tool_calls"`
}

type cliToolCallItem struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

func parseCLIResponse(raw string, tools []ToolSpec) (Result, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Result{}, errors.New("CLI backend returned an empty response")
	}

	var probe map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &probe); err == nil && isCLIEnvelope(probe) {
		var env cliEnvelope
		if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
			return Result{}, fmt.Errorf("could not decode CLI envelope: %w", err)
		}
		if env.IsError {
			detail := extractEnvelopeError(env.Result)
			if detail == "" {
				detail = "CLI backend reported an error"
			}
			return Result{}, &Error{Kind: ErrKindServer, Message: detail}
		}
		usage := env.Usage.toUsage()

		if so := bytes.TrimSpace(env.StructuredOutput); len(so) > 0 && !bytes.Equal(so, []byte("null")) && so[0] == '{' {
			return decodeCLIPayload(so, tools, usage)
		}

		resRaw := bytes.TrimSpace(env.Result)
		if len(resRaw) == 0 || bytes.Equal(resRaw, []byte("null")) {
			return Result{}, errors.New("CLI envelope contained no result or structured_output")
		}
		if resRaw[0] == '{' {
			return decodeCLIPayload(resRaw, tools, usage)
		}
		var resultStr string
		if err := json.Unmarshal(resRaw, &resultStr); err != nil {
			return Result{}, fmt.Errorf("unexpected CLI envelope result format: %w", err)
		}
		if res, err := decodeCLIPayload([]byte(resultStr), tools, usage); err == nil {
			return res, nil
		} else if len(tools) == 0 {
			return Result{
				Status:       StatusCompleted,
				Text:         resultStr,
				Usage:        usage,
				FinishReason: "stop",
			}, nil
		} else {
			return Result{}, err
		}
	}

	return decodeCLIPayload([]byte(trimmed), tools, nil)
}

func isCLIEnvelope(probe map[string]json.RawMessage) bool {
	if probe == nil {
		return false
	}
	for _, key := range []string{"structured_output", "result", "is_error"} {
		if _, ok := probe[key]; ok {
			return true
		}
	}
	return false
}

func extractEnvelopeError(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return truncateRunes(strings.TrimSpace(s), cliMaxErrorRunes)
	}
	return truncateRunes(string(trimmed), cliMaxErrorRunes)
}

func decodeCLIPayload(data []byte, tools []ToolSpec, usage *Usage) (Result, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Result{}, errors.New("CLI response must be a JSON object")
	}
	var payload cliPayload
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&payload); err != nil {
		return Result{}, fmt.Errorf("invalid CLI structured response: %w", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return Result{}, errors.New("CLI structured response has trailing data")
	}

	allowed := make(map[string]struct{}, len(tools))
	for _, t := range tools {
		if name := strings.TrimSpace(t.Name); name != "" {
			allowed[name] = struct{}{}
		}
	}

	var calls []ToolCall
	for i, tc := range payload.ToolCalls {
		name := strings.TrimSpace(tc.Name)
		if name == "" {
			return Result{}, errors.New("tool call is missing a name")
		}
		if _, ok := allowed[name]; !ok {
			return Result{}, fmt.Errorf("tool call %q is not in the declared tool allowlist", name)
		}
		args, err := normalizeCLIToolArgs(tc.Arguments)
		if err != nil {
			return Result{}, fmt.Errorf("tool call %q has invalid arguments: %w", name, err)
		}
		calls = append(calls, ToolCall{
			ID:        fmt.Sprintf("cli_call_%d", i+1),
			Name:      name,
			Arguments: args,
		})
	}

	finishReason := "stop"
	if len(calls) > 0 {
		finishReason = "tool_calls"
	}
	return Result{
		Status:       StatusCompleted,
		Text:         payload.Content,
		ToolCalls:    calls,
		Usage:        usage,
		FinishReason: finishReason,
	}, nil
}

func normalizeCLIToolArgs(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("arguments must be a JSON object")
	}
	var objBytes []byte
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil, errors.New("could not decode JSON string arguments")
		}
		objBytes = bytes.TrimSpace([]byte(s))
	case '{':
		objBytes = trimmed
	default:
		return nil, errors.New("arguments must be a JSON object or JSON-encoded object string")
	}
	if len(objBytes) == 0 || objBytes[0] != '{' {
		return nil, errors.New("arguments must decode to a JSON object")
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(objBytes))
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, errors.New("arguments must be a valid JSON object")
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, errors.New("arguments contain trailing data")
	}
	var compacted bytes.Buffer
	if err := json.Compact(&compacted, objBytes); err != nil {
		return nil, errors.New("arguments must be valid JSON")
	}
	return json.RawMessage(compacted.Bytes()), nil
}

// withoutEnv returns a copy of env with any entries matching keys (case-insensitive)
// removed.
func withoutEnv(env []string, keys ...string) []string {
	drop := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		drop[strings.ToUpper(strings.TrimSpace(k))] = struct{}{}
	}
	out := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if _, removed := drop[strings.ToUpper(name)]; removed {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func contextWithDefaultTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, d)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// OpenAI Codex CLI backend
// ---------------------------------------------------------------------------

// CheckCodexAuth checks whether the codex CLI is installed and signed in.
func CheckCodexAuth(ctx context.Context) AuthStatus {
	bin, err := exec.LookPath("codex")
	if err != nil {
		return AuthStatus{Installed: false, SignedIn: false, Detail: "codex CLI not found in PATH"}
	}
	runCtx, cancel := contextWithDefaultTimeout(ctx, cliAuthTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, "login", "status")
	cmd.Env = withoutEnv(os.Environ(), "OPENAI_API_KEY")
	out, err := cmd.CombinedOutput()
	detail := truncateRunes(strings.TrimSpace(string(out)), cliMaxErrorRunes)
	if err != nil {
		if detail == "" {
			detail = err.Error()
		}
		return AuthStatus{Installed: true, SignedIn: false, Detail: detail}
	}
	if strings.Contains(strings.ToLower(detail), "not logged in") {
		return AuthStatus{Installed: true, SignedIn: false, Detail: detail}
	}
	if detail == "" {
		detail = "signed in"
	}
	return AuthStatus{Installed: true, SignedIn: true, Detail: detail}
}

// LoadCodexCatalog queries `codex app-server --stdio` over JSON-RPC for visible models.
func LoadCodexCatalog(ctx context.Context) ([]opencode.ConsoleModel, error) {
	bin, err := exec.LookPath("codex")
	if err != nil {
		return nil, errors.New("codex CLI not found in PATH")
	}
	runCtx, cancel := contextWithDefaultTimeout(ctx, cliCatalogTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, "app-server", "--stdio")
	cmd.Env = withoutEnv(os.Environ(), "OPENAI_API_KEY")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("codex app-server stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("codex app-server stdout: %w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start codex app-server: %w", err)
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	writeMsg := func(msg any) error {
		b, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		b = append(b, '\n')
		_, err = stdin.Write(b)
		return err
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64<<10), cliMaxScanBytes)

	readResponse := func(wantID string) (json.RawMessage, error) {
		for scanner.Scan() {
			line := bytes.TrimSpace(scanner.Bytes())
			if len(line) == 0 {
				continue
			}
			var resp struct {
				ID     json.RawMessage `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal(line, &resp); err != nil {
				continue
			}
			if strings.TrimSpace(string(resp.ID)) != wantID {
				continue
			}
			if resp.Error != nil {
				return nil, fmt.Errorf("codex app-server error (%d): %s", resp.Error.Code, resp.Error.Message)
			}
			return resp.Result, nil
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("reading codex app-server response: %w", err)
		}
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("codex app-server exited before response: %s", truncateRunes(msg, cliMaxErrorRunes))
		}
		return nil, errors.New("codex app-server closed before responding")
	}

	initReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"clientInfo": map[string]any{
				"name":    "own-code",
				"version": "dev",
			},
		},
	}
	if err := writeMsg(initReq); err != nil {
		return nil, fmt.Errorf("codex initialize write: %w", err)
	}
	if _, err := readResponse("1"); err != nil {
		return nil, err
	}

	initNotif := map[string]any{
		"jsonrpc": "2.0",
		"method":  "initialized",
		"params":  map[string]any{},
	}
	if err := writeMsg(initNotif); err != nil {
		return nil, fmt.Errorf("codex initialized write: %w", err)
	}

	listReq := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "model/list",
		"params": map[string]any{
			"limit":         100,
			"includeHidden": false,
		},
	}
	if err := writeMsg(listReq); err != nil {
		return nil, fmt.Errorf("codex model/list write: %w", err)
	}
	result, err := readResponse("2")
	if err != nil {
		return nil, err
	}
	return ParseCodexModelList(result)
}

type codexModelEntry struct {
	ID          string `json:"id"`
	Model       string `json:"model"`
	DisplayName string `json:"displayName"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Hidden      bool   `json:"hidden"`
}

// ParseCodexModelList parses the JSON-RPC `model/list` result payload from
// `codex app-server` into ConsoleModel entries.
func ParseCodexModelList(raw json.RawMessage) ([]opencode.ConsoleModel, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("empty codex model list")
	}

	var entries []codexModelEntry
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, fmt.Errorf("invalid codex model list array: %w", err)
		}
	} else {
		var wrapper struct {
			Data   []codexModelEntry `json:"data"`
			Models []codexModelEntry `json:"models"`
		}
		if err := json.Unmarshal(trimmed, &wrapper); err != nil {
			return nil, fmt.Errorf("invalid codex model list object: %w", err)
		}
		if len(wrapper.Data) > 0 {
			entries = wrapper.Data
		} else {
			entries = wrapper.Models
		}
	}

	models := make([]opencode.ConsoleModel, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, item := range entries {
		if item.Hidden {
			continue
		}
		id := firstNonEmpty(item.Model, item.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		name := firstNonEmpty(item.DisplayName, item.Name, id)
		models = append(models, opencode.ConsoleModel{
			ProviderID:     BackendCodex,
			ProviderName:   "OpenAI Codex",
			ID:             id,
			Name:           name,
			Type:           "chat",
			Description:    strings.TrimSpace(item.Description),
			ToolsKnown:     true,
			ToolsSupported: true,
			APIs: map[string]opencode.ConsoleModelAPI{
				ProtocolCLICodex: {BaseURL: "cli://" + BackendCodex},
			},
		})
	}
	return models, nil
}

func runCodexCLI(ctx context.Context, req CLIRunRequest) (string, error) {
	bin, err := exec.LookPath("codex")
	if err != nil {
		return "", errors.New("codex CLI not found in PATH")
	}
	tmpDir, err := os.MkdirTemp("", "own-code-codex-*")
	if err != nil {
		return "", fmt.Errorf("could not create temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	schemaPath := filepath.Join(tmpDir, "schema.json")
	outPath := filepath.Join(tmpDir, "last-message.json")
	if err := os.WriteFile(schemaPath, req.Schema, 0o600); err != nil {
		return "", fmt.Errorf("could not write codex output schema: %w", err)
	}

	args := []string{"exec"}
	if model := strings.TrimSpace(req.Model); model != "" {
		args = append(args, "--model", model)
	}
	args = append(args,
		"--ephemeral",
		"--ignore-user-config",
		"--ignore-rules",
		"--sandbox", "read-only",
		"--output-schema", schemaPath,
		"--output-last-message", outPath,
		"-",
	)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = withoutEnv(os.Environ(), "OPENAI_API_KEY")
	cmd.Stdin = strings.NewReader(req.Prompt)
	if req.Workdir != "" {
		cmd.Dir = req.Workdir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		detail := firstNonEmpty(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String()), err.Error())
		return "", fmt.Errorf("codex exec failed: %s", truncateRunes(detail, cliMaxErrorRunes))
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		if out := strings.TrimSpace(stdout.String()); out != "" {
			return out, nil
		}
		return "", fmt.Errorf("could not read codex output: %w", err)
	}
	if out := strings.TrimSpace(string(data)); out != "" {
		return out, nil
	}
	if out := strings.TrimSpace(stdout.String()); out != "" {
		return out, nil
	}
	return "", errors.New("codex exec produced empty output")
}

// ---------------------------------------------------------------------------
// Claude Code CLI backend
// ---------------------------------------------------------------------------

// ParseClaudeAuthStatus parses JSON output from `claude auth status`.
func ParseClaudeAuthStatus(output string) AuthStatus {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return AuthStatus{Installed: true, SignedIn: false, Detail: "empty auth status output"}
	}
	var parsed struct {
		LoggedIn         bool   `json:"loggedIn"`
		AuthMethod       string `json:"authMethod"`
		SubscriptionType string `json:"subscriptionType"`
	}
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return AuthStatus{
			Installed: true,
			SignedIn:  false,
			Detail:    truncateRunes(trimmed, cliMaxErrorRunes),
		}
	}
	var parts []string
	if sub := strings.TrimSpace(parsed.SubscriptionType); sub != "" {
		parts = append(parts, sub)
	}
	if method := strings.TrimSpace(parsed.AuthMethod); method != "" {
		parts = append(parts, method)
	}
	detail := "not signed in"
	if parsed.LoggedIn {
		detail = "signed in"
	}
	if len(parts) > 0 {
		detail += " (" + strings.Join(parts, ", ") + ")"
	}
	return AuthStatus{
		Installed: true,
		SignedIn:  parsed.LoggedIn,
		Detail:    detail,
	}
}

// CheckClaudeAuth checks whether the claude CLI is installed and signed in.
func CheckClaudeAuth(ctx context.Context) AuthStatus {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return AuthStatus{Installed: false, SignedIn: false, Detail: "claude CLI not found in PATH"}
	}
	runCtx, cancel := contextWithDefaultTimeout(ctx, cliAuthTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, "auth", "status")
	cmd.Env = withoutEnv(os.Environ(), "ANTHROPIC_API_KEY")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()

	if out := strings.TrimSpace(stdout.String()); out != "" {
		st := ParseClaudeAuthStatus(out)
		if err != nil && !st.SignedIn && st.Detail == "" {
			st.Detail = truncateRunes(firstNonEmpty(stderr.String(), err.Error()), cliMaxErrorRunes)
		}
		return st
	}
	if err != nil {
		return AuthStatus{
			Installed: true,
			SignedIn:  false,
			Detail:    truncateRunes(firstNonEmpty(stderr.String(), err.Error()), cliMaxErrorRunes),
		}
	}
	return AuthStatus{Installed: true, SignedIn: false, Detail: "not signed in"}
}

// LoadClaudeCatalog verifies Claude Code CLI sign-in and returns its selectable models.
func LoadClaudeCatalog(ctx context.Context) ([]opencode.ConsoleModel, error) {
	st := CheckClaudeAuth(ctx)
	if !st.Installed {
		return nil, errors.New("claude CLI is not installed")
	}
	if !st.SignedIn {
		return nil, fmt.Errorf("claude CLI is not signed in: %s", st.Detail)
	}
	entries := [][2]string{
		{"sonnet", "Claude Sonnet"},
		{"opus", "Claude Opus"},
		{"haiku", "Claude Haiku"},
		{"claude-sonnet-4-5", "Claude Sonnet 4.5"},
		{"claude-opus-4-5", "Claude Opus 4.5"},
	}
	models := make([]opencode.ConsoleModel, 0, len(entries))
	for _, pair := range entries {
		models = append(models, opencode.ConsoleModel{
			ProviderID:     BackendClaude,
			ProviderName:   "Claude Code",
			ID:             pair[0],
			Name:           pair[1],
			Type:           "chat",
			ToolsKnown:     true,
			ToolsSupported: true,
			APIs: map[string]opencode.ConsoleModelAPI{
				ProtocolCLIClaude: {BaseURL: "cli://" + BackendClaude},
			},
		})
	}
	return models, nil
}

func runClaudeCLI(ctx context.Context, req CLIRunRequest) (string, error) {
	bin, err := exec.LookPath("claude")
	if err != nil {
		return "", errors.New("claude CLI not found in PATH")
	}
	args := []string{
		"-p",
		"--output-format", "json",
		"--json-schema", string(req.Schema),
		"--tools", "",
		"--disable-slash-commands",
		"--no-session-persistence",
		"--permission-mode", "dontAsk",
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		args = append(args, "--model", model)
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = withoutEnv(os.Environ(), "ANTHROPIC_API_KEY")
	cmd.Stdin = strings.NewReader(req.Prompt)
	if req.Workdir != "" {
		cmd.Dir = req.Workdir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if out := strings.TrimSpace(stdout.String()); out != "" {
			var probe map[string]json.RawMessage
			if json.Unmarshal([]byte(out), &probe) == nil && isCLIEnvelope(probe) {
				return out, nil
			}
		}
		detail := firstNonEmpty(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String()), err.Error())
		return "", fmt.Errorf("claude CLI failed: %s", truncateRunes(detail, cliMaxErrorRunes))
	}
	return stdout.String(), nil
}

// ---------------------------------------------------------------------------
// Antigravity CLI backend
// ---------------------------------------------------------------------------

func lookPathAntigravity() (string, error) {
	if bin, err := exec.LookPath("agy"); err == nil {
		return bin, nil
	}
	return exec.LookPath("antigravity")
}

// CheckAntigravityAuth checks whether agy/antigravity is installed and signed in.
func CheckAntigravityAuth(ctx context.Context) AuthStatus {
	bin, err := lookPathAntigravity()
	if err != nil {
		return AuthStatus{Installed: false, SignedIn: false, Detail: "agy/antigravity CLI not found in PATH"}
	}
	runCtx, cancel := contextWithDefaultTimeout(ctx, cliAuthTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, "login", "--status")
	out, err := cmd.CombinedOutput()
	detail := truncateRunes(strings.TrimSpace(string(out)), cliMaxErrorRunes)
	if err != nil {
		if detail == "" {
			detail = err.Error()
		}
		return AuthStatus{Installed: true, SignedIn: false, Detail: detail}
	}
	if detail == "" {
		detail = "signed in"
	}
	return AuthStatus{Installed: true, SignedIn: true, Detail: detail}
}

func antigravityModel(id, name, desc string) opencode.ConsoleModel {
	id = strings.TrimSpace(id)
	name = strings.TrimSpace(name)
	if name == "" {
		name = id
	}
	return opencode.ConsoleModel{
		ProviderID:     BackendAntigravity,
		ProviderName:   "Antigravity",
		ID:             id,
		Name:           name,
		Type:           "chat",
		Description:    strings.TrimSpace(desc),
		ToolsKnown:     true,
		ToolsSupported: true,
		APIs: map[string]opencode.ConsoleModelAPI{
			ProtocolCLIAntigravity: {BaseURL: "cli://" + BackendAntigravity},
		},
	}
}

func curatedAntigravityModels() []opencode.ConsoleModel {
	return []opencode.ConsoleModel{
		antigravityModel("gemini-2.5-pro", "Gemini 2.5 Pro", ""),
		antigravityModel("gemini-2.5-flash", "Gemini 2.5 Flash", ""),
		antigravityModel("claude-sonnet-4-5", "Claude Sonnet 4.5", ""),
	}
}

// ParseAntigravityModels parses output from `agy models` / `antigravity models`.
// It handles JSON arrays/objects, bullet lines, and tabular text lines.
func ParseAntigravityModels(output string) []opencode.ConsoleModel {
	trimmed := strings.TrimSpace(output)
	if trimmed == "" {
		return nil
	}
	if trimmed[0] == '[' || trimmed[0] == '{' {
		if models := parseAntigravityJSON(trimmed); len(models) > 0 {
			return models
		}
	}

	var out []opencode.ConsoleModel
	seen := map[string]struct{}{}
	add := func(id, name string) {
		id = strings.TrimSpace(id)
		if !isLikelyModelID(id) {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		out = append(out, antigravityModel(id, name, ""))
	}

	for _, rawLine := range strings.Split(trimmed, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || isSeparatorLine(line) {
			continue
		}
		// Bullet lines: "- id", "* id (Name)", "- id - Name"
		if bullet, ok := stripBulletPrefix(line); ok {
			id, name := splitBulletModel(bullet)
			add(id, name)
			continue
		}
		// Tabular lines separated by tabs or 2+ spaces, or single-token lines.
		cols := splitTabularColumns(line)
		if len(cols) == 0 {
			continue
		}
		firstLower := strings.ToLower(cols[0])
		if isModelTableHeader(firstLower) {
			continue
		}
		if len(cols) == 1 {
			if !strings.ContainsAny(cols[0], " \t") {
				add(cols[0], "")
			}
			continue
		}
		if !strings.ContainsAny(cols[0], " \t") {
			add(cols[0], cols[1])
		}
	}
	return out
}

func parseAntigravityJSON(raw string) []opencode.ConsoleModel {
	var arr []json.RawMessage
	if raw[0] == '[' {
		if err := json.Unmarshal([]byte(raw), &arr); err != nil {
			return nil
		}
	} else {
		var obj struct {
			Models []json.RawMessage `json:"models"`
			Data   []json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal([]byte(raw), &obj); err != nil {
			return nil
		}
		if len(obj.Models) > 0 {
			arr = obj.Models
		} else {
			arr = obj.Data
		}
	}
	out := make([]opencode.ConsoleModel, 0, len(arr))
	seen := make(map[string]struct{}, len(arr))
	for _, elem := range arr {
		e := bytes.TrimSpace(elem)
		if len(e) == 0 {
			continue
		}
		var id, name, desc string
		if e[0] == '"' {
			_ = json.Unmarshal(e, &id)
		} else if e[0] == '{' {
			var item struct {
				ID          string `json:"id"`
				Model       string `json:"model"`
				Name        string `json:"name"`
				DisplayName string `json:"displayName"`
				Description string `json:"description"`
			}
			if err := json.Unmarshal(e, &item); err != nil {
				continue
			}
			id = firstNonEmpty(item.ID, item.Model)
			name = firstNonEmpty(item.DisplayName, item.Name)
			desc = item.Description
		}
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, antigravityModel(id, name, desc))
	}
	return out
}

func stripBulletPrefix(line string) (string, bool) {
	for _, prefix := range []string{"- ", "* ", "• "} {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix)), true
		}
	}
	return "", false
}

func splitBulletModel(s string) (string, string) {
	if cols := splitTabularColumns(s); len(cols) >= 2 && !strings.ContainsAny(cols[0], " \t") {
		return cols[0], cols[1]
	}
	if left, right, ok := strings.Cut(s, " - "); ok && !strings.ContainsAny(strings.TrimSpace(left), " \t") {
		return strings.TrimSpace(left), strings.TrimSpace(right)
	}
	if left, right, ok := strings.Cut(s, " ("); ok && strings.HasSuffix(right, ")") && !strings.ContainsAny(strings.TrimSpace(left), " \t") {
		return strings.TrimSpace(left), strings.TrimSpace(strings.TrimSuffix(right, ")"))
	}
	fields := strings.Fields(s)
	if len(fields) == 1 {
		return fields[0], ""
	}
	if len(fields) > 1 {
		return fields[0], strings.Join(fields[1:], " ")
	}
	return "", ""
}

func splitTabularColumns(line string) []string {
	if strings.Contains(line, "\t") {
		raw := strings.Split(line, "\t")
		out := make([]string, 0, len(raw))
		for _, c := range raw {
			if t := strings.TrimSpace(c); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	var out []string
	var cur strings.Builder
	spaces := 0
	for _, r := range line {
		if r == ' ' {
			spaces++
			continue
		}
		if spaces >= 2 && cur.Len() > 0 {
			out = append(out, strings.TrimSpace(cur.String()))
			cur.Reset()
		} else if spaces == 1 && cur.Len() > 0 {
			cur.WriteByte(' ')
		}
		spaces = 0
		cur.WriteRune(r)
	}
	if cur.Len() > 0 {
		out = append(out, strings.TrimSpace(cur.String()))
	}
	return out
}

func isSeparatorLine(line string) bool {
	for _, r := range line {
		switch r {
		case '-', '=', '_', '*', '+', '|', ' ', '\t':
		default:
			return false
		}
	}
	return true
}

func isModelTableHeader(lower string) bool {
	switch lower {
	case "id", "model", "model id", "model_id", "name", "models", "available", "available models", "provider":
		return true
	default:
		return false
	}
}

func isLikelyModelID(id string) bool {
	if id == "" || strings.HasSuffix(id, ":") || strings.ContainsAny(id, " \t") {
		return false
	}
	if isModelTableHeader(strings.ToLower(id)) {
		return false
	}
	hasAlphaNum := false
	for _, r := range id {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9'):
			hasAlphaNum = true
		case r == '-' || r == '_' || r == '.' || r == ':' || r == '/':
		default:
			return false
		}
	}
	return hasAlphaNum
}

// LoadAntigravityCatalog verifies Antigravity CLI sign-in, queries `<bin> models`,
// and falls back to curated models if the CLI returns none while signed in.
func LoadAntigravityCatalog(ctx context.Context) ([]opencode.ConsoleModel, error) {
	st := CheckAntigravityAuth(ctx)
	if !st.Installed {
		return nil, errors.New("agy/antigravity CLI is not installed")
	}
	if !st.SignedIn {
		return nil, fmt.Errorf("agy/antigravity CLI is not signed in: %s", st.Detail)
	}
	bin, err := lookPathAntigravity()
	if err != nil {
		return nil, errors.New("agy/antigravity CLI not found in PATH")
	}
	runCtx, cancel := contextWithDefaultTimeout(ctx, cliCatalogTimeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, "models")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err == nil {
		if parsed := ParseAntigravityModels(stdout.String()); len(parsed) > 0 {
			return parsed, nil
		}
	}
	return curatedAntigravityModels(), nil
}

func runAntigravityCLI(ctx context.Context, req CLIRunRequest) (string, error) {
	bin, err := lookPathAntigravity()
	if err != nil {
		return "", errors.New("agy/antigravity CLI not found in PATH")
	}
	args := []string{
		"-p",
		"--output-format", "json",
		"--json-schema", string(req.Schema),
		"--disable-slash-commands",
	}
	if model := strings.TrimSpace(req.Model); model != "" {
		args = append(args, "--model", model)
	}

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = strings.NewReader(req.Prompt)
	if req.Workdir != "" {
		cmd.Dir = req.Workdir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if out := strings.TrimSpace(stdout.String()); out != "" {
			var probe map[string]json.RawMessage
			if json.Unmarshal([]byte(out), &probe) == nil && isCLIEnvelope(probe) {
				return out, nil
			}
		}
		detail := firstNonEmpty(strings.TrimSpace(stderr.String()), strings.TrimSpace(stdout.String()), err.Error())
		return "", fmt.Errorf("antigravity CLI failed: %s", truncateRunes(detail, cliMaxErrorRunes))
	}
	return stdout.String(), nil
}

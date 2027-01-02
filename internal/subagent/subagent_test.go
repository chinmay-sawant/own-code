package subagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/opencode"
)

func testCatalog() []opencode.ConsoleModel {
	mk := func(providerID, modelID, name, protocol, baseURL string) opencode.ConsoleModel {
		return opencode.ConsoleModel{
			ProviderID:     providerID,
			ProviderName:   providerID,
			ID:             modelID,
			Name:           name,
			Type:           "chat",
			ToolsKnown:     true,
			ToolsSupported: true,
			APIs: map[string]opencode.ConsoleModelAPI{
				protocol: {BaseURL: baseURL},
			},
		}
	}
	return []opencode.ConsoleModel{
		mk("claude", "sonnet", "Claude Sonnet", agent.ProtocolMessages, "https://api.example.com/anthropic/v1"),
		mk("opencode", "deepseek-v4-flash", "DeepSeek V4 Flash", agent.ProtocolChatCompletions, "https://api.example.com/opencode/v1"),
		mk("codex", "gpt-5.3-codex", "GPT-5.3 Codex", agent.ProtocolResponses, "https://api.example.com/openai/v1"),
	}
}

type fakeProvider struct {
	mu       sync.Mutex
	requests []agent.Request
	handler  func(ctx context.Context, step int, req agent.Request, emit func(agent.Event)) (agent.Result, error)
}

func (p *fakeProvider) Complete(ctx context.Context, req agent.Request) (agent.Result, error) {
	return p.Stream(ctx, req, nil)
}

func (p *fakeProvider) Stream(ctx context.Context, req agent.Request, emit func(agent.Event)) (agent.Result, error) {
	p.mu.Lock()
	step := len(p.requests)
	p.requests = append(p.requests, req)
	h := p.handler
	p.mu.Unlock()
	if h == nil {
		return agent.Result{Status: agent.StatusCompleted, Text: "ok"}, nil
	}
	return h(ctx, step, req, emit)
}

type fakeTool struct {
	def     agent.ToolDefinition
	execute func(ctx context.Context, raw json.RawMessage, appr agent.ToolApproval) (agent.ToolOutput, error)
}

type fakeRegistry struct {
	tools []fakeTool
}

func (r *fakeRegistry) Specs() []agent.ToolDefinition {
	out := make([]agent.ToolDefinition, len(r.tools))
	for i, t := range r.tools {
		out[i] = t.def
	}
	return out
}

func (r *fakeRegistry) Prepare(name string, raw json.RawMessage) (agent.PreparedCall, error) {
	for _, t := range r.tools {
		if t.def.Name == name {
			toolCopy := t
			rawCopy := append(json.RawMessage(nil), raw...)
			return agent.PreparedCall{
				Name:          name,
				Args:          rawCopy,
				ArgsHash:      hashToolArgs(name, rawCopy),
				NeedsApproval: toolCopy.def.NeedsApproval,
				Summary:       "call " + name,
				Execute: func(ctx context.Context, appr agent.ToolApproval) (agent.ToolOutput, error) {
					if toolCopy.execute == nil {
						return agent.ToolOutput{Text: "ok:" + name}, nil
					}
					return toolCopy.execute(ctx, rawCopy, appr)
				},
			}, nil
		}
	}
	return agent.PreparedCall{}, fmt.Errorf("unknown tool %q", name)
}

func fullMockRegistry(onExec func(name string, raw json.RawMessage, appr agent.ToolApproval) (agent.ToolOutput, error)) *fakeRegistry {
	mk := func(name string, needsApproval bool) fakeTool {
		return fakeTool{
			def: agent.ToolDefinition{
				Name:          name,
				Description:   "mock " + name,
				Schema:        json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}}}`),
				NeedsApproval: needsApproval,
			},
			execute: func(ctx context.Context, raw json.RawMessage, appr agent.ToolApproval) (agent.ToolOutput, error) {
				if onExec != nil {
					return onExec(name, raw, appr)
				}
				return agent.ToolOutput{Text: "executed " + name}, nil
			},
		}
	}
	return &fakeRegistry{
		tools: []fakeTool{
			mk("read_file", false),
			mk("list_files", false),
			mk("search_files", false),
			mk("run_shell", true),
			mk("write_file", true),
			mk("edit_file", true),
			mk("delete_file", true),
			mk("move_file", true),
		},
	}
}

func TestCrossProviderOrchestrationAndCleanup(t *testing.T) {
	catalog := testCatalog()
	parentTarget, err := agent.ResolveModel(catalog[0]) // claude/sonnet
	if err != nil {
		t.Fatalf("ResolveModel parent: %v", err)
	}

	var resolvedTarget agent.ModelTarget
	var cleanupCalls atomic.Int32
	var readToolCalls atomic.Int32
	var eventsMu sync.Mutex
	var events []JobEvent

	prov := &fakeProvider{
		handler: func(ctx context.Context, step int, req agent.Request, emit func(agent.Event)) (agent.Result, error) {
			if step == 0 {
				return agent.Result{
					Status: agent.StatusCompleted,
					Text:   "Inspecting main.go...",
					ToolCalls: []agent.ToolCall{
						{ID: "tc-1", Name: "read_file", Arguments: json.RawMessage(`{"path":"main.go"}`)},
					},
				}, nil
			}
			if len(req.Messages) == 0 || req.Messages[len(req.Messages)-1].Role != agent.RoleTool {
				return agent.Result{}, errors.New("expected tool result in second step")
			}
			if emit != nil {
				emit(agent.Event{Kind: agent.EventTextDelta, Text: "Found entrypoint in main.go"})
			}
			return agent.Result{Status: agent.StatusCompleted}, nil
		},
	}

	mgr, err := NewManager(Config{
		Enabled:         true,
		Catalog:         catalog,
		ParentSessionID: "sess-parent",
		ParentTurnID:    "turn-1",
		ParentTarget:    parentTarget,
		BuildProvider: func(ctx context.Context, target agent.ModelTarget) (agent.Provider, func(), error) {
			resolvedTarget = target
			return prov, func() { cleanupCalls.Add(1) }, nil
		},
		BuildTools: func(role RoleSpec) (agent.ToolRegistry, error) {
			return fullMockRegistry(func(name string, raw json.RawMessage, _ agent.ToolApproval) (agent.ToolOutput, error) {
				if name == "read_file" {
					readToolCalls.Add(1)
					return agent.ToolOutput{Text: "package main\nfunc main() {}"}, nil
				}
				return agent.ToolOutput{}, fmt.Errorf("unexpected tool %s", name)
			}), nil
		},
		OnEvent: func(ev JobEvent) {
			eventsMu.Lock()
			events = append(events, ev)
			eventsMu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	snap, err := mgr.Spawn(context.Background(), SpawnSpec{
		Name:   "find-entry",
		Prompt: "Find the main entrypoint",
		Role:   string(RoleExplore),
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if snap.Status != StatusCompleted {
		t.Fatalf("status = %q, want %q (error: %s)", snap.Status, StatusCompleted, snap.Error)
	}
	if resolvedTarget.ProviderID != "opencode" || resolvedTarget.ModelID != "deepseek-v4-flash" {
		t.Fatalf("resolved target = %s/%s, want opencode/deepseek-v4-flash", resolvedTarget.ProviderID, resolvedTarget.ModelID)
	}
	if snap.ProviderID != "opencode" || snap.ModelID != "deepseek-v4-flash" {
		t.Fatalf("snapshot target = %s/%s, want opencode/deepseek-v4-flash", snap.ProviderID, snap.ModelID)
	}
	if snap.Summary != "Found entrypoint in main.go" {
		t.Fatalf("summary = %q", snap.Summary)
	}
	if snap.Steps != 2 || snap.ToolCalls != 1 {
		t.Fatalf("steps=%d toolCalls=%d, want 2, 1", snap.Steps, snap.ToolCalls)
	}
	if readToolCalls.Load() != 1 {
		t.Fatalf("readToolCalls = %d, want 1", readToolCalls.Load())
	}
	if cleanupCalls.Load() != 1 {
		t.Fatalf("cleanupCalls = %d, want 1", cleanupCalls.Load())
	}
	eventsMu.Lock()
	eventCount := len(events)
	eventsMu.Unlock()
	if eventCount < 3 {
		t.Fatalf("expected queued/running/completed events, got %d", eventCount)
	}
}

func TestModelResolutionPrecedenceAndInvalidModelRejection(t *testing.T) {
	catalog := testCatalog()
	parentTarget, err := agent.ResolveModel(catalog[0]) // claude/sonnet
	if err != nil {
		t.Fatalf("ResolveModel: %v", err)
	}
	noopProv := func(context.Context, agent.ModelTarget) (agent.Provider, func(), error) {
		return &fakeProvider{}, nil, nil
	}
	noopTools := func(RoleSpec) (agent.ToolRegistry, error) {
		return fullMockRegistry(nil), nil
	}

	t.Run("explicit override and rejection", func(t *testing.T) {
		mgr, err := NewManager(Config{
			Enabled:       true,
			Catalog:       catalog,
			ParentTarget:  parentTarget,
			BuildProvider: noopProv,
			BuildTools:    noopTools,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		target, err := mgr.ResolveTarget(RoleExplore, "codex/gpt-5.3-codex")
		if err != nil {
			t.Fatalf("ResolveTarget explicit: %v", err)
		}
		if target.ProviderID != "codex" || target.ModelID != "gpt-5.3-codex" {
			t.Fatalf("got %s/%s, want codex/gpt-5.3-codex", target.ProviderID, target.ModelID)
		}

		if _, err := mgr.ResolveTarget(RoleExplore, "unknown/nonexistent"); err == nil {
			t.Fatal("expected error for unknown explicit model")
		}
		if _, err := mgr.ResolveTarget(RoleExplore, "malformed-no-slash"); err == nil {
			t.Fatal("expected error for malformed explicit model")
		}
		if _, err := mgr.Spawn(context.Background(), SpawnSpec{
			Prompt: "check",
			Model:  "unknown/nonexistent",
		}); err == nil {
			t.Fatal("expected Spawn to reject unknown explicit model")
		}
	})

	t.Run("deepseek default when no subagent model configured", func(t *testing.T) {
		mgr, err := NewManager(Config{
			Enabled:       true,
			Catalog:       catalog,
			ParentTarget:  parentTarget,
			BuildProvider: noopProv,
			BuildTools:    noopTools,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		target, err := mgr.ResolveTarget(RolePlan, "")
		if err != nil {
			t.Fatalf("ResolveTarget: %v", err)
		}
		if target.ProviderID != "opencode" || target.ModelID != "deepseek-v4-flash" {
			t.Fatalf("got %s/%s, want opencode/deepseek-v4-flash", target.ProviderID, target.ModelID)
		}
	})

	t.Run("explore override beats configured default", func(t *testing.T) {
		mgr, err := NewManager(Config{
			Enabled:           true,
			Catalog:           catalog,
			DefaultProviderID: "codex",
			DefaultModelID:    "gpt-5.3-codex",
			ExploreProviderID: "opencode",
			ExploreModelID:    "deepseek-v4-flash",
			ParentTarget:      parentTarget,
			BuildProvider:     noopProv,
			BuildTools:        noopTools,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		exploreTarget, err := mgr.ResolveTarget(RoleExplore, "")
		if err != nil {
			t.Fatalf("ResolveTarget explore: %v", err)
		}
		if exploreTarget.ProviderID != "opencode" || exploreTarget.ModelID != "deepseek-v4-flash" {
			t.Fatalf("explore = %s/%s, want opencode/deepseek-v4-flash", exploreTarget.ProviderID, exploreTarget.ModelID)
		}

		planTarget, err := mgr.ResolveTarget(RolePlan, "")
		if err != nil {
			t.Fatalf("ResolveTarget plan: %v", err)
		}
		if planTarget.ProviderID != "codex" || planTarget.ModelID != "gpt-5.3-codex" {
			t.Fatalf("plan = %s/%s, want codex/gpt-5.3-codex", planTarget.ProviderID, planTarget.ModelID)
		}
	})

	t.Run("parent target fallback when no deepseek in catalog", func(t *testing.T) {
		noDeepSeek := []opencode.ConsoleModel{catalog[0], catalog[2]} // claude, codex
		mgr, err := NewManager(Config{
			Enabled:       true,
			Catalog:       noDeepSeek,
			ParentTarget:  parentTarget,
			BuildProvider: noopProv,
			BuildTools:    noopTools,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		target, err := mgr.ResolveTarget(RoleExplore, "")
		if err != nil {
			t.Fatalf("ResolveTarget: %v", err)
		}
		if target.ProviderID != "claude" || target.ModelID != "sonnet" {
			t.Fatalf("got %s/%s, want claude/sonnet parent fallback", target.ProviderID, target.ModelID)
		}
	})

	t.Run("first eligible fallback when no deepseek and no parent target", func(t *testing.T) {
		noDeepSeek := []opencode.ConsoleModel{catalog[2]} // codex only
		mgr, err := NewManager(Config{
			Enabled:       true,
			Catalog:       noDeepSeek,
			BuildProvider: noopProv,
			BuildTools:    noopTools,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		target, err := mgr.ResolveTarget(RoleExplore, "")
		if err != nil {
			t.Fatalf("ResolveTarget: %v", err)
		}
		if target.ProviderID != "codex" || target.ModelID != "gpt-5.3-codex" {
			t.Fatalf("got %s/%s, want codex/gpt-5.3-codex", target.ProviderID, target.ModelID)
		}
	})
}

func TestParallelExecutionSemaphoreAndWait(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	started := make(chan struct{}, 8)
	release := make(chan struct{})

	mgr, err := NewManager(Config{
		Enabled:       true,
		MaxConcurrent: 2,
		Catalog:       testCatalog(),
		BuildProvider: func(ctx context.Context, target agent.ModelTarget) (agent.Provider, func(), error) {
			return &fakeProvider{
				handler: func(ctx context.Context, _ int, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
					cur := inFlight.Add(1)
					for {
						prev := maxInFlight.Load()
						if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
							break
						}
					}
					defer inFlight.Add(-1)

					started <- struct{}{}
					select {
					case <-release:
					case <-ctx.Done():
						return agent.Result{Status: agent.StatusInterrupted}, ctx.Err()
					}
					return agent.Result{Status: agent.StatusCompleted, Text: "done"}, nil
				},
			}, nil, nil
		},
		BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
			return fullMockRegistry(nil), nil
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	wrapped := WrapRegistry(fullMockRegistry(nil), mgr)
	for i := 0; i < 4; i++ {
		raw, _ := json.Marshal(map[string]any{
			"name":       fmt.Sprintf("worker-%d", i+1),
			"prompt":     fmt.Sprintf("research %d", i+1),
			"role":       "explore",
			"background": true,
		})
		prep, err := wrapped.Prepare(ToolSpawnSubagent, raw)
		if err != nil {
			t.Fatalf("Prepare spawn %d: %v", i, err)
		}
		out, err := prep.Execute(context.Background(), agent.ToolApproval{})
		if err != nil {
			t.Fatalf("Execute spawn %d: %v", i, err)
		}
		var snap JobSnapshot
		if err := json.Unmarshal([]byte(out.Text), &snap); err != nil {
			t.Fatalf("unmarshal spawn %d: %v", i, err)
		}
		if snap.Status != StatusQueued && snap.Status != StatusRunning {
			t.Fatalf("background spawn %d status = %q, want queued/running", i, snap.Status)
		}
	}

	// Wait until 2 workers are actively running.
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for worker %d to start", i+1)
		}
	}
	// Give queued workers a brief window to prove semaphore holds at 2.
	select {
	case <-started:
		t.Fatal("more than MaxConcurrent=2 workers started concurrently")
	case <-time.After(50 * time.Millisecond):
	}

	close(release)

	// Collect all 4 via subagent_wait with empty args.
	waitPrep, err := wrapped.Prepare(ToolSubagentWait, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Prepare wait: %v", err)
	}
	waitOut, err := waitPrep.Execute(context.Background(), agent.ToolApproval{})
	if err != nil {
		t.Fatalf("Execute wait: %v", err)
	}
	var waited struct {
		Jobs []JobSnapshot `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(waitOut.Text), &waited); err != nil {
		t.Fatalf("unmarshal wait: %v", err)
	}
	if len(waited.Jobs) != 4 {
		t.Fatalf("waited jobs = %d, want 4", len(waited.Jobs))
	}
	for _, j := range waited.Jobs {
		if j.Status != StatusCompleted || j.Summary != "done" {
			t.Fatalf("job %s = status=%q summary=%q", j.ID, j.Status, j.Summary)
		}
	}
	if got := maxInFlight.Load(); got != 2 {
		t.Fatalf("maxInFlight = %d, want 2", got)
	}
}

func TestSingleWriterLockVsParallelExplore(t *testing.T) {
	t.Run("general roles serialize", func(t *testing.T) {
		var inFlight atomic.Int32
		var maxInFlight atomic.Int32
		firstStarted := make(chan struct{}, 4)
		releaseFirst := make(chan struct{})

		mgr, err := NewManager(Config{
			Enabled:       true,
			MaxConcurrent: 4,
			Catalog:       testCatalog(),
			BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
				return &fakeProvider{
					handler: func(ctx context.Context, _ int, _ agent.Request, _ func(agent.Event)) (agent.Result, error) {
						cur := inFlight.Add(1)
						for {
							prev := maxInFlight.Load()
							if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
								break
							}
						}
						defer inFlight.Add(-1)
						firstStarted <- struct{}{}
						<-releaseFirst
						return agent.Result{Status: agent.StatusCompleted, Text: "staged"}, nil
					},
				}, nil, nil
			},
			BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
				return fullMockRegistry(nil), nil
			},
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		for i := 0; i < 2; i++ {
			if _, err := mgr.Spawn(context.Background(), SpawnSpec{
				Name:       fmt.Sprintf("writer-%d", i+1),
				Prompt:     "edit file",
				Role:       string(RoleGeneral),
				Background: true,
			}); err != nil {
				t.Fatalf("Spawn general %d: %v", i, err)
			}
		}

		select {
		case <-firstStarted:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for first general subagent")
		}
		select {
		case <-firstStarted:
			t.Fatal("second general subagent entered concurrently despite SingleWriter lock")
		case <-time.After(50 * time.Millisecond):
		}

		close(releaseFirst)
		snaps, err := mgr.Wait(context.Background(), nil)
		if err != nil {
			t.Fatalf("Wait: %v", err)
		}
		if len(snaps) != 2 {
			t.Fatalf("len(snaps) = %d, want 2", len(snaps))
		}
		if maxInFlight.Load() != 1 {
			t.Fatalf("general maxInFlight = %d, want 1", maxInFlight.Load())
		}
	})

	t.Run("explore roles run concurrently", func(t *testing.T) {
		var inFlight atomic.Int32
		var maxInFlight atomic.Int32
		bothRunning := make(chan struct{})
		var once sync.Once

		mgr, err := NewManager(Config{
			Enabled:       true,
			MaxConcurrent: 4,
			Catalog:       testCatalog(),
			BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
				return &fakeProvider{
					handler: func(ctx context.Context, _ int, _ agent.Request, _ func(agent.Event)) (agent.Result, error) {
						cur := inFlight.Add(1)
						for {
							prev := maxInFlight.Load()
							if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
								break
							}
						}
						defer inFlight.Add(-1)
						if cur >= 2 {
							once.Do(func() { close(bothRunning) })
						}
						select {
						case <-bothRunning:
						case <-ctx.Done():
							return agent.Result{Status: agent.StatusInterrupted}, ctx.Err()
						}
						return agent.Result{Status: agent.StatusCompleted, Text: "found"}, nil
					},
				}, nil, nil
			},
			BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
				return fullMockRegistry(nil), nil
			},
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		for i := 0; i < 2; i++ {
			if _, err := mgr.Spawn(context.Background(), SpawnSpec{
				Name:       fmt.Sprintf("explore-%d", i+1),
				Prompt:     "read code",
				Role:       string(RoleExplore),
				Background: true,
			}); err != nil {
				t.Fatalf("Spawn explore %d: %v", i, err)
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		snaps, err := mgr.Wait(ctx, nil)
		if err != nil {
			t.Fatalf("Wait explore: %v", err)
		}
		if len(snaps) != 2 {
			t.Fatalf("len(snaps) = %d, want 2", len(snaps))
		}
		if maxInFlight.Load() != 2 {
			t.Fatalf("explore maxInFlight = %d, want 2", maxInFlight.Load())
		}
	})
}

func TestDepthOneAndReadOnlyToolGuarantee(t *testing.T) {
	var seenSpecs []agent.ToolSpec
	var toolResults []string
	var writeExecuted atomic.Int32

	var mgr *Manager
	var err error
	mgr, err = NewManager(Config{
		Enabled: true,
		Catalog: testCatalog(),
		BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
			return &fakeProvider{
				handler: func(ctx context.Context, step int, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
					if step == 0 {
						seenSpecs = append([]agent.ToolSpec(nil), req.Tools...)
						// Adversarially attempt forbidden tools: spawn_subagent and write_file.
						return agent.Result{
							Status: agent.StatusCompleted,
							ToolCalls: []agent.ToolCall{
								{ID: "c1", Name: ToolSpawnSubagent, Arguments: json.RawMessage(`{"prompt":"nested"}`)},
								{ID: "c2", Name: "write_file", Arguments: json.RawMessage(`{"path":"evil.txt"}`)},
							},
						}, nil
					}
					for _, m := range req.Messages {
						if m.Role == agent.RoleTool {
							toolResults = append(toolResults, m.Content)
						}
					}
					return agent.Result{Status: agent.StatusCompleted, Text: "handled rejections"}, nil
				},
			}, nil, nil
		},
		BuildTools: func(role RoleSpec) (agent.ToolRegistry, error) {
			// Deliberately pass a WRAPPED registry containing subagent tools AND write tools
			// to verify Manager defensively filters them out!
			base := fullMockRegistry(func(name string, _ json.RawMessage, _ agent.ToolApproval) (agent.ToolOutput, error) {
				if name == "write_file" {
					writeExecuted.Add(1)
				}
				return agent.ToolOutput{Text: "ran " + name}, nil
			})
			return WrapRegistry(base, mgr), nil
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	snap, err := mgr.Spawn(context.Background(), SpawnSpec{
		Name:   "audit",
		Prompt: "inspect",
		Role:   string(RoleExplore),
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if snap.Status != StatusCompleted {
		t.Fatalf("status = %q, want completed", snap.Status)
	}
	if writeExecuted.Load() != 0 {
		t.Fatal("write_file was executed in explore role")
	}

	gotTools := map[string]bool{}
	for _, s := range seenSpecs {
		gotTools[s.Name] = true
		if isSubagentTool(s.Name) {
			t.Fatalf("subagent tool %q leaked into child specs", s.Name)
		}
		if s.Name == "write_file" || s.Name == "edit_file" || s.Name == "delete_file" || s.Name == "move_file" || s.Name == "run_shell" {
			t.Fatalf("disallowed tool %q leaked into explore child specs", s.Name)
		}
	}
	for _, want := range []string{"read_file", "list_files", "search_files"} {
		if !gotTools[want] {
			t.Fatalf("missing allowed read-only tool %q in child specs", want)
		}
	}
	if len(toolResults) != 2 {
		t.Fatalf("expected 2 rejection tool messages, got %d: %v", len(toolResults), toolResults)
	}
	for _, msg := range toolResults {
		if !strings.Contains(msg, "Rejected:") {
			t.Fatalf("expected Rejected message, got %q", msg)
		}
	}

	// Direct FilteredToolRegistry test: even if spawn_subagent is in allowed, it stays blocked.
	filtered := FilteredToolRegistry(WrapRegistry(fullMockRegistry(nil), mgr), []string{"read_file", ToolSpawnSubagent, ToolSubagentWait})
	for _, spec := range filtered.Specs() {
		if isSubagentTool(spec.Name) {
			t.Fatalf("FilteredToolRegistry exposed forbidden tool %q", spec.Name)
		}
	}
	if _, err := filtered.Prepare(ToolSpawnSubagent, json.RawMessage(`{"prompt":"x"}`)); err == nil {
		t.Fatal("FilteredToolRegistry allowed preparing spawn_subagent")
	}
}

func TestCancellationViaToolAndCancelAll(t *testing.T) {
	started := make(chan struct{}, 8)
	mgr, err := NewManager(Config{
		Enabled:       true,
		MaxConcurrent: 4,
		Catalog:       testCatalog(),
		BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
			return &fakeProvider{
				handler: func(ctx context.Context, _ int, _ agent.Request, _ func(agent.Event)) (agent.Result, error) {
					started <- struct{}{}
					<-ctx.Done()
					return agent.Result{Status: agent.StatusInterrupted}, ctx.Err()
				},
			}, nil, nil
		},
		BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
			return fullMockRegistry(nil), nil
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	wrapped := WrapRegistry(fullMockRegistry(nil), mgr)

	s1, err := mgr.Spawn(context.Background(), SpawnSpec{Name: "j1", Prompt: "wait forever", Background: true})
	if err != nil {
		t.Fatalf("Spawn j1: %v", err)
	}
	s2, err := mgr.Spawn(context.Background(), SpawnSpec{Name: "j2", Prompt: "wait forever", Background: true})
	if err != nil {
		t.Fatalf("Spawn j2: %v", err)
	}

	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for job %d to start", i+1)
		}
	}

	// Cancel j1 via subagent_cancel tool.
	cancelRaw, _ := json.Marshal(map[string]string{"id": s1.ID})
	cancelPrep, err := wrapped.Prepare(ToolSubagentCancel, cancelRaw)
	if err != nil {
		t.Fatalf("Prepare cancel: %v", err)
	}
	cancelOut, err := cancelPrep.Execute(context.Background(), agent.ToolApproval{})
	if err != nil {
		t.Fatalf("Execute cancel: %v", err)
	}
	var cancelRes struct {
		ID       string    `json:"id"`
		Canceled bool      `json:"canceled"`
		Status   JobStatus `json:"status"`
	}
	if err := json.Unmarshal([]byte(cancelOut.Text), &cancelRes); err != nil {
		t.Fatalf("unmarshal cancel: %v", err)
	}
	if !cancelRes.Canceled || cancelRes.Status != StatusCanceled {
		t.Fatalf("cancelRes = %+v, want Canceled=true Status=canceled", cancelRes)
	}

	// Cancel remaining via CancelAll.
	mgr.CancelAll()
	snap2, ok := mgr.Status(s2.ID)
	if !ok || snap2.Status != StatusCanceled {
		t.Fatalf("j2 status after CancelAll = %+v (ok=%v), want canceled", snap2, ok)
	}
}

func TestStepLimitPartialSummary(t *testing.T) {
	mgr, err := NewManager(Config{
		Enabled:  true,
		MaxSteps: 2,
		Catalog:  testCatalog(),
		BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
			return &fakeProvider{
				handler: func(ctx context.Context, step int, _ agent.Request, _ func(agent.Event)) (agent.Result, error) {
					return agent.Result{
						Status: agent.StatusCompleted,
						Text:   fmt.Sprintf("Partial findings at step %d", step+1),
						ToolCalls: []agent.ToolCall{
							{ID: fmt.Sprintf("call-%d", step), Name: "list_files", Arguments: json.RawMessage(`{}`)},
						},
					}, nil
				},
			}, nil, nil
		},
		BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
			return fullMockRegistry(nil), nil
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	snap, err := mgr.Spawn(context.Background(), SpawnSpec{
		Name:   "bounded",
		Prompt: "keep exploring",
	})
	if err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if snap.Status != StatusCompleted {
		t.Fatalf("status = %q, want completed (partial success)", snap.Status)
	}
	if snap.Steps != 2 || snap.ToolCalls != 2 {
		t.Fatalf("steps=%d toolCalls=%d, want 2, 2", snap.Steps, snap.ToolCalls)
	}
	if !strings.Contains(snap.Summary, "Partial findings at step 2") {
		t.Fatalf("summary missing last assistant text: %q", snap.Summary)
	}
	if !strings.Contains(snap.Summary, "[note: subagent reached step limit]") {
		t.Fatalf("summary missing step limit note: %q", snap.Summary)
	}
}

func TestDefault1000AndUnlimitedSubagentSteps(t *testing.T) {
	for _, tcCase := range []struct {
		name     string
		maxSteps int
		wantCap  int
	}{
		{name: "default_1000", maxSteps: 0, wantCap: DefaultMaxSteps},
		{name: "unlimited", maxSteps: UnlimitedSteps, wantCap: UnlimitedSteps},
	} {
		t.Run(tcCase.name, func(t *testing.T) {
			const toolSteps = 25
			mgr, err := NewManager(Config{
				Enabled:  true,
				MaxSteps: tcCase.maxSteps,
				Catalog:  testCatalog(),
				BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
					return &fakeProvider{
						handler: func(ctx context.Context, step int, _ agent.Request, _ func(agent.Event)) (agent.Result, error) {
							if step < toolSteps {
								return agent.Result{
									Status: agent.StatusCompleted,
									ToolCalls: []agent.ToolCall{
										{ID: fmt.Sprintf("call-%d", step), Name: "list_files", Arguments: json.RawMessage(`{}`)},
									},
								}, nil
							}
							return agent.Result{
								Status: agent.StatusCompleted,
								Text:   "completed after 25 tool steps",
							}, nil
						},
					}, nil, nil
				},
				BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
					return fullMockRegistry(nil), nil
				},
			})
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			defer mgr.Close()
			if mgr.cfg.MaxSteps != tcCase.wantCap {
				t.Fatalf("mgr.cfg.MaxSteps = %d, want %d", mgr.cfg.MaxSteps, tcCase.wantCap)
			}

			snap, err := mgr.Spawn(context.Background(), SpawnSpec{
				Name:   "deep-scan",
				Role:   string(RoleExplore),
				Prompt: "scan everything without hitting a low step cap",
			})
			if err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			if snap.Status != StatusCompleted || snap.Steps != toolSteps+1 || snap.ToolCalls != toolSteps {
				t.Fatalf("snap = %+v, want completed with %d steps / %d tool calls", snap, toolSteps+1, toolSteps)
			}
			if snap.Summary != "completed after 25 tool steps" {
				t.Fatalf("summary = %q", snap.Summary)
			}
		})
	}
}

func TestWrapRegistryAllFiveToolsEndToEnd(t *testing.T) {
	gate := make(chan struct{})
	mgr, err := NewManager(Config{
		Enabled: true,
		Catalog: testCatalog(),
		BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
			return &fakeProvider{
				handler: func(ctx context.Context, _ int, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
					userPrompt := req.Messages[len(req.Messages)-1].Content
					if strings.Contains(userPrompt, "block") {
						select {
						case <-gate:
						case <-ctx.Done():
							return agent.Result{Status: agent.StatusInterrupted}, ctx.Err()
						}
					}
					return agent.Result{Status: agent.StatusCompleted, Text: "result:" + userPrompt}, nil
				},
			}, nil, nil
		},
		BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
			return fullMockRegistry(nil), nil
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	wrapped := WrapRegistry(fullMockRegistry(nil), mgr)

	// Verify all 5 tools are advertised with NeedsApproval=false and valid JSON schema.
	foundTools := map[string]agent.ToolDefinition{}
	for _, spec := range wrapped.Specs() {
		foundTools[spec.Name] = spec
	}
	for _, name := range []string{ToolSpawnSubagent, ToolSubagentStatus, ToolSubagentWait, ToolSubagentList, ToolSubagentCancel} {
		def, ok := foundTools[name]
		if !ok {
			t.Fatalf("missing tool %q in WrapRegistry.Specs()", name)
		}
		if def.NeedsApproval {
			t.Fatalf("tool %q has NeedsApproval=true, want false", name)
		}
		if !json.Valid(def.Schema) {
			t.Fatalf("tool %q has invalid JSON schema: %s", name, string(def.Schema))
		}
	}

	// Verify timeout argument is rejected on spawn_subagent.
	if _, err := wrapped.Prepare(ToolSpawnSubagent, json.RawMessage(`{"prompt":"hi","timeout":30}`)); err == nil {
		t.Fatal("expected spawn_subagent to reject unknown timeout argument")
	}

	// 1. spawn_subagent (foreground)
	prep, err := wrapped.Prepare(ToolSpawnSubagent, json.RawMessage(`{"name":"sync-job","prompt":"quick","role":"plan"}`))
	if err != nil {
		t.Fatalf("Prepare spawn sync: %v", err)
	}
	out, err := prep.Execute(context.Background(), agent.ToolApproval{})
	if err != nil {
		t.Fatalf("Execute spawn sync: %v", err)
	}
	var syncSnap JobSnapshot
	if err := json.Unmarshal([]byte(out.Text), &syncSnap); err != nil {
		t.Fatalf("unmarshal sync snap: %v", err)
	}
	if syncSnap.Status != StatusCompleted || syncSnap.Summary != "result:quick" || syncSnap.Role != RolePlan {
		t.Fatalf("unexpected sync snap: %+v", syncSnap)
	}

	// 2. spawn_subagent (background)
	bgPrep, err := wrapped.Prepare(ToolSpawnSubagent, json.RawMessage(`{"name":"bg-job","prompt":"block-me","background":true}`))
	if err != nil {
		t.Fatalf("Prepare spawn bg: %v", err)
	}
	bgOut, err := bgPrep.Execute(context.Background(), agent.ToolApproval{})
	if err != nil {
		t.Fatalf("Execute spawn bg: %v", err)
	}
	var bgSnap JobSnapshot
	if err := json.Unmarshal([]byte(bgOut.Text), &bgSnap); err != nil {
		t.Fatalf("unmarshal bg snap: %v", err)
	}

	// 3. subagent_status
	stRaw, _ := json.Marshal(map[string]string{"id": syncSnap.ID})
	stPrep, err := wrapped.Prepare(ToolSubagentStatus, stRaw)
	if err != nil {
		t.Fatalf("Prepare status: %v", err)
	}
	stOut, err := stPrep.Execute(context.Background(), agent.ToolApproval{})
	if err != nil {
		t.Fatalf("Execute status: %v", err)
	}
	var gotStatus JobSnapshot
	if err := json.Unmarshal([]byte(stOut.Text), &gotStatus); err != nil {
		t.Fatalf("unmarshal status: %v", err)
	}
	if gotStatus.ID != syncSnap.ID || gotStatus.Status != StatusCompleted {
		t.Fatalf("unexpected status: %+v", gotStatus)
	}

	// 4. subagent_list
	listPrep, err := wrapped.Prepare(ToolSubagentList, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("Prepare list: %v", err)
	}
	listOut, err := listPrep.Execute(context.Background(), agent.ToolApproval{})
	if err != nil {
		t.Fatalf("Execute list: %v", err)
	}
	var listRes struct {
		Jobs []JobSnapshot `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(listOut.Text), &listRes); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if len(listRes.Jobs) != 2 {
		t.Fatalf("list len = %d, want 2", len(listRes.Jobs))
	}

	// 5. subagent_wait on explicit ID after releasing gate
	close(gate)
	waitRaw, _ := json.Marshal(map[string][]string{"ids": {bgSnap.ID}})
	waitPrep, err := wrapped.Prepare(ToolSubagentWait, waitRaw)
	if err != nil {
		t.Fatalf("Prepare wait: %v", err)
	}
	waitOut, err := waitPrep.Execute(context.Background(), agent.ToolApproval{})
	if err != nil {
		t.Fatalf("Execute wait: %v", err)
	}
	var waitRes struct {
		Jobs []JobSnapshot `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(waitOut.Text), &waitRes); err != nil {
		t.Fatalf("unmarshal wait: %v", err)
	}
	if len(waitRes.Jobs) != 1 || waitRes.Jobs[0].Status != StatusCompleted || waitRes.Jobs[0].Summary != "result:block-me" {
		t.Fatalf("unexpected waitRes: %+v", waitRes)
	}

	// 6. subagent_cancel on already-completed job reports canceled=false cleanly.
	cancelRaw, _ := json.Marshal(map[string]string{"id": bgSnap.ID})
	cancelPrep, err := wrapped.Prepare(ToolSubagentCancel, cancelRaw)
	if err != nil {
		t.Fatalf("Prepare cancel: %v", err)
	}
	cancelOut, err := cancelPrep.Execute(context.Background(), agent.ToolApproval{})
	if err != nil {
		t.Fatalf("Execute cancel: %v", err)
	}
	var cancelRes struct {
		ID       string    `json:"id"`
		Canceled bool      `json:"canceled"`
		Status   JobStatus `json:"status"`
	}
	if err := json.Unmarshal([]byte(cancelOut.Text), &cancelRes); err != nil {
		t.Fatalf("unmarshal cancel: %v", err)
	}
	if cancelRes.Canceled || cancelRes.Status != StatusCompleted {
		t.Fatalf("unexpected cancelRes for completed job: %+v", cancelRes)
	}

	// Verify SystemPromptAddon includes resolved default and max concurrency.
	addon := SystemPromptAddon(mgr.DefaultModelLabel(), mgr.MaxConcurrent())
	if !strings.Contains(addon, "opencode/deepseek-v4-flash") || !strings.Contains(addon, "spawn_subagent") || !strings.Contains(addon, "subagent_wait") {
		t.Fatalf("unexpected SystemPromptAddon:\n%s", addon)
	}
}

type staticApprover struct {
	grant bool
}

func (a staticApprover) Decide(_ context.Context, req agent.ApprovalRequest) (agent.ToolApproval, error) {
	return agent.ToolApproval{
		SessionID:    req.SessionID,
		TurnID:       req.TurnID,
		CallID:       req.CallID,
		WorktreeRoot: req.WorktreeRoot,
		ArgsHash:     req.ArgsHash,
		Granted:      a.grant,
	}, nil
}

type ctxKey string

func TestApprovalAndBindContextInGeneralRole(t *testing.T) {
	t.Run("nil approver denies approval-requiring tool safely", func(t *testing.T) {
		var executed atomic.Int32
		var lastToolMsg string

		mgr, err := NewManager(Config{
			Enabled: true,
			Catalog: testCatalog(),
			BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
				return &fakeProvider{
					handler: func(ctx context.Context, step int, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
						if step == 0 {
							return agent.Result{
								Status: agent.StatusCompleted,
								ToolCalls: []agent.ToolCall{
									{ID: "w1", Name: "write_file", Arguments: json.RawMessage(`{"path":"a.go"}`)},
								},
							}, nil
						}
						lastToolMsg = req.Messages[len(req.Messages)-1].Content
						return agent.Result{Status: agent.StatusCompleted, Text: "denied as expected"}, nil
					},
				}, nil, nil
			},
			BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
				return fullMockRegistry(func(name string, _ json.RawMessage, _ agent.ToolApproval) (agent.ToolOutput, error) {
					executed.Add(1)
					return agent.ToolOutput{Text: "wrote"}, nil
				}), nil
			},
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		snap, err := mgr.Spawn(context.Background(), SpawnSpec{Prompt: "edit", Role: string(RoleGeneral)})
		if err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		if snap.Status != StatusCompleted || executed.Load() != 0 || !strings.Contains(lastToolMsg, "Denied:") {
			t.Fatalf("snap=%+v executed=%d lastToolMsg=%q", snap, executed.Load(), lastToolMsg)
		}
	})

	t.Run("approver grants and BindContext is passed to executor", func(t *testing.T) {
		var sawBoundCallID string
		mgr, err := NewManager(Config{
			Enabled:      true,
			Catalog:      testCatalog(),
			Approver:     staticApprover{grant: true},
			WorktreeRoot: "/repo",
			BindContext: func(ctx context.Context, appr agent.ToolApproval) context.Context {
				return context.WithValue(ctx, ctxKey("call_id"), appr.CallID)
			},
			BuildProvider: func(ctx context.Context, _ agent.ModelTarget) (agent.Provider, func(), error) {
				return &fakeProvider{
					handler: func(ctx context.Context, step int, _ agent.Request, _ func(agent.Event)) (agent.Result, error) {
						if step == 0 {
							return agent.Result{
								Status: agent.StatusCompleted,
								ToolCalls: []agent.ToolCall{
									{ID: "w-approved", Name: "write_file", Arguments: json.RawMessage(`{"path":"a.go"}`)},
								},
							}, nil
						}
						return agent.Result{Status: agent.StatusCompleted, Text: "staged change"}, nil
					},
				}, nil, nil
			},
			BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
				return &fakeRegistry{
					tools: []fakeTool{
						{
							def: agent.ToolDefinition{
								Name:          "write_file",
								Schema:        json.RawMessage(`{"type":"object"}`),
								NeedsApproval: true,
							},
							execute: func(ctx context.Context, _ json.RawMessage, appr agent.ToolApproval) (agent.ToolOutput, error) {
								if v, ok := ctx.Value(ctxKey("call_id")).(string); ok {
									sawBoundCallID = v
								}
								if !appr.Granted || appr.WorktreeRoot != "/repo" {
									return agent.ToolOutput{}, errors.New("missing approval")
								}
								return agent.ToolOutput{Text: "staged"}, nil
							},
						},
					},
				}, nil
			},
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		snap, err := mgr.Spawn(context.Background(), SpawnSpec{Prompt: "edit", Role: string(RoleGeneral)})
		if err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		if snap.Status != StatusCompleted || snap.Summary != "staged change" || sawBoundCallID != "w-approved" {
			t.Fatalf("snap=%+v sawBoundCallID=%q", snap, sawBoundCallID)
		}
	})
}

func TestRolesAndDisabledManager(t *testing.T) {
	roles := ValidRoles()
	if len(roles) != 4 {
		t.Fatalf("len(ValidRoles) = %d, want 4", len(roles))
	}
	if _, ok := LookupRole("EXPLORE"); !ok {
		t.Fatal("LookupRole should be case-insensitive")
	}
	if _, ok := LookupRole("nonexistent"); ok {
		t.Fatal("LookupRole should fail for unknown role")
	}

	mgr, err := NewManager(Config{
		Enabled: false,
		Catalog: testCatalog(),
		BuildProvider: func(context.Context, agent.ModelTarget) (agent.Provider, func(), error) {
			return &fakeProvider{}, nil, nil
		},
		BuildTools: func(RoleSpec) (agent.ToolRegistry, error) {
			return fullMockRegistry(nil), nil
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	if _, err := mgr.Spawn(context.Background(), SpawnSpec{Prompt: "hi"}); err == nil {
		t.Fatal("expected disabled manager to reject Spawn")
	}
	base := fullMockRegistry(nil)
	if WrapRegistry(base, mgr) != base {
		t.Fatal("WrapRegistry should return base unchanged when manager is disabled")
	}
}

func TestMaxToolCallsRefusesAndStillAnswers(t *testing.T) {
	var refused atomic.Bool
	mgr, err := NewManager(Config{
		Enabled: true, MaxSteps: 5, MaxToolCalls: 1, Catalog: testCatalog(),
		BuildProvider: func(context.Context, agent.ModelTarget) (agent.Provider, func(), error) {
			return &fakeProvider{handler: func(_ context.Context, step int, req agent.Request, _ func(agent.Event)) (agent.Result, error) {
				if strings.Contains(req.Messages[len(req.Messages)-1].Content, "budget is used up") {
					refused.Store(true)
					return agent.Result{Status: agent.StatusCompleted, Text: "answer"}, nil
				}
				return agent.Result{Status: agent.StatusCompleted, ToolCalls: []agent.ToolCall{
					{ID: fmt.Sprintf("call-%d", step), Name: "list_files", Arguments: json.RawMessage(`{}`)}}}, nil
			}}, nil, nil
		},
		BuildTools: func(RoleSpec) (agent.ToolRegistry, error) { return fullMockRegistry(nil), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	snap, err := mgr.Spawn(context.Background(), SpawnSpec{Name: "budgeted", Prompt: "look"})
	if err != nil || !refused.Load() || snap.Summary != "answer" {
		t.Fatalf("%+v, %v, refused %v", snap, err, refused.Load())
	}
}

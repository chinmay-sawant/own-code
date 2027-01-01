package subagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
)

// Parent orchestration tool names exposed by WrapRegistry.
const (
	ToolSpawnSubagent  = "spawn_subagent"
	ToolSubagentStatus = "subagent_status"
	ToolSubagentWait   = "subagent_wait"
	ToolSubagentList   = "subagent_list"
	ToolSubagentCancel = "subagent_cancel"
)

func isSubagentTool(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == ToolSpawnSubagent || strings.HasPrefix(n, "subagent_")
}

// FilteredToolRegistry wraps base to only expose and prepare tools listed in
// allowed. Subagent orchestration tools (spawn_subagent and subagent_*) are
// always blocked regardless of allowed to enforce depth-1 execution.
func FilteredToolRegistry(base agent.ToolRegistry, allowed []string) agent.ToolRegistry {
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, name := range allowed {
		name = strings.TrimSpace(name)
		if name == "" || isSubagentTool(name) {
			continue
		}
		allowedSet[name] = struct{}{}
	}
	return &filteredRegistry{
		base:    base,
		allowed: allowedSet,
	}
}

type filteredRegistry struct {
	base    agent.ToolRegistry
	allowed map[string]struct{}
}

func (f *filteredRegistry) Specs() []agent.ToolDefinition {
	if f.base == nil {
		return nil
	}
	baseSpecs := f.base.Specs()
	out := make([]agent.ToolDefinition, 0, len(baseSpecs))
	for _, spec := range baseSpecs {
		if isSubagentTool(spec.Name) {
			continue
		}
		if _, ok := f.allowed[spec.Name]; !ok {
			continue
		}
		out = append(out, spec)
	}
	return out
}

func (f *filteredRegistry) Prepare(name string, raw json.RawMessage) (agent.PreparedCall, error) {
	if isSubagentTool(name) {
		return agent.PreparedCall{}, fmt.Errorf("subagent: tool %q is forbidden inside subagents", name)
	}
	if _, ok := f.allowed[name]; !ok {
		return agent.PreparedCall{}, fmt.Errorf("subagent: tool %q is not allowed", name)
	}
	if f.base == nil {
		return agent.PreparedCall{}, fmt.Errorf("subagent: unknown tool %q", name)
	}
	return f.base.Prepare(name, raw)
}

// WrapRegistry wraps the parent's ToolRegistry to add the 5 subagent
// orchestration tools (spawn_subagent, subagent_status, subagent_wait,
// subagent_list, subagent_cancel), all with NeedsApproval: false.
func WrapRegistry(base agent.ToolRegistry, mgr *Manager) agent.ToolRegistry {
	if mgr == nil || !mgr.Enabled() {
		return base
	}
	return &wrappedRegistry{
		base: base,
		mgr:  mgr,
	}
}

type wrappedRegistry struct {
	base agent.ToolRegistry
	mgr  *Manager
}

var subagentToolDefs = []agent.ToolDefinition{
	{
		Name:          ToolSpawnSubagent,
		Description:   "Spawn a focused subagent to handle a research, planning, or staged implementation subtask. Use background: true to launch parallel subagents and collect results with subagent_wait.",
		Schema:        json.RawMessage(`{"type":"object","properties":{"prompt":{"type":"string","description":"Focused task instructions for the subagent."},"name":{"type":"string","description":"Short label for this subagent task."},"role":{"type":"string","enum":["explore","plan","general","review"],"description":"Role determining tool access: explore (read-only), plan (read-only), or general (read + staged file proposals), or review (read-only critical code review). Defaults to explore."},"model":{"type":"string","description":"Optional provider/model override from the available catalog."},"background":{"type":"boolean","description":"Run asynchronously and return immediately so multiple subagents can execute in parallel."}},"required":["prompt"],"additionalProperties":false}`),
		NeedsApproval: false,
	},
	{
		Name:          ToolSubagentStatus,
		Description:   "Inspect the current status and summary of a single subagent job by ID.",
		Schema:        json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","description":"Subagent job ID."}},"required":["id"],"additionalProperties":false}`),
		NeedsApproval: false,
	},
	{
		Name:          ToolSubagentWait,
		Description:   "Wait for one or more subagent jobs to finish and return their snapshots. Omit ids or pass an empty array to wait for all active subagents.",
		Schema:        json.RawMessage(`{"type":"object","properties":{"ids":{"type":"array","items":{"type":"string"},"description":"Optional list of subagent job IDs to wait for; omit or leave empty to wait for all active subagents."}},"additionalProperties":false}`),
		NeedsApproval: false,
	},
	{
		Name:          ToolSubagentList,
		Description:   "List all subagent jobs spawned in the current turn with their statuses.",
		Schema:        json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		NeedsApproval: false,
	},
	{
		Name:          ToolSubagentCancel,
		Description:   "Cancel a queued or running subagent job by ID.",
		Schema:        json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","description":"Subagent job ID to cancel."}},"required":["id"],"additionalProperties":false}`),
		NeedsApproval: false,
	},
}

func (w *wrappedRegistry) Specs() []agent.ToolDefinition {
	var out []agent.ToolDefinition
	if w.base != nil {
		for _, spec := range w.base.Specs() {
			if isSubagentTool(spec.Name) {
				continue
			}
			out = append(out, spec)
		}
	}
	out = append(out, subagentToolDefs...)
	return out
}

func (w *wrappedRegistry) Prepare(name string, raw json.RawMessage) (agent.PreparedCall, error) {
	switch name {
	case ToolSpawnSubagent:
		return w.prepareSpawn(raw)
	case ToolSubagentStatus:
		return w.prepareStatus(raw)
	case ToolSubagentWait:
		return w.prepareWait(raw)
	case ToolSubagentList:
		return w.prepareList(raw)
	case ToolSubagentCancel:
		return w.prepareCancel(raw)
	default:
		if w.base == nil {
			return agent.PreparedCall{}, fmt.Errorf("subagent: unknown tool %q", name)
		}
		return w.base.Prepare(name, raw)
	}
}

type spawnToolArgs struct {
	Prompt     string `json:"prompt"`
	Name       string `json:"name,omitempty"`
	Role       string `json:"role,omitempty"`
	Model      string `json:"model,omitempty"`
	Background bool   `json:"background,omitempty"`
}

func (w *wrappedRegistry) prepareSpawn(raw json.RawMessage) (agent.PreparedCall, error) {
	var args spawnToolArgs
	if err := decodeStrictJSON(raw, &args); err != nil {
		return agent.PreparedCall{}, err
	}
	args.Prompt = strings.TrimSpace(args.Prompt)
	args.Name = strings.TrimSpace(args.Name)
	args.Role = strings.TrimSpace(args.Role)
	args.Model = strings.TrimSpace(args.Model)
	if args.Prompt == "" {
		return agent.PreparedCall{}, errors.New("spawn_subagent: prompt is required")
	}
	if args.Role != "" {
		if _, ok := LookupRole(args.Role); !ok {
			return agent.PreparedCall{}, fmt.Errorf("spawn_subagent: invalid role %q (expected explore, plan, general, or review)", args.Role)
		}
	}
	canon, err := json.Marshal(args)
	if err != nil {
		return agent.PreparedCall{}, err
	}
	summary := "spawn subagent"
	if args.Name != "" {
		summary += " " + args.Name
	}
	return agent.PreparedCall{
		Name:          ToolSpawnSubagent,
		Args:          canon,
		ArgsHash:      hashToolArgs(ToolSpawnSubagent, canon),
		NeedsApproval: false,
		Summary:       summary,
		Execute: func(ctx context.Context, _ agent.ToolApproval) (agent.ToolOutput, error) {
			start := time.Now()
			snap, err := w.mgr.Spawn(ctx, SpawnSpec{
				Name:       args.Name,
				Prompt:     args.Prompt,
				Role:       args.Role,
				Model:      args.Model,
				Background: args.Background,
			})
			if err != nil {
				return agent.ToolOutput{Duration: time.Since(start)}, err
			}
			return marshalToolOutput(snap, time.Since(start))
		},
	}, nil
}

type idToolArgs struct {
	ID string `json:"id"`
}

func (w *wrappedRegistry) prepareStatus(raw json.RawMessage) (agent.PreparedCall, error) {
	var args idToolArgs
	if err := decodeStrictJSON(raw, &args); err != nil {
		return agent.PreparedCall{}, err
	}
	args.ID = strings.TrimSpace(args.ID)
	if args.ID == "" {
		return agent.PreparedCall{}, errors.New("subagent_status: id is required")
	}
	canon, err := json.Marshal(args)
	if err != nil {
		return agent.PreparedCall{}, err
	}
	return agent.PreparedCall{
		Name:          ToolSubagentStatus,
		Args:          canon,
		ArgsHash:      hashToolArgs(ToolSubagentStatus, canon),
		NeedsApproval: false,
		Summary:       "subagent status " + args.ID,
		Execute: func(_ context.Context, _ agent.ToolApproval) (agent.ToolOutput, error) {
			start := time.Now()
			snap, ok := w.mgr.Status(args.ID)
			if !ok {
				return agent.ToolOutput{Duration: time.Since(start)}, fmt.Errorf("subagent_status: unknown job id %q", args.ID)
			}
			return marshalToolOutput(snap, time.Since(start))
		},
	}, nil
}

type waitToolArgs struct {
	IDs []string `json:"ids,omitempty"`
}

func (w *wrappedRegistry) prepareWait(raw json.RawMessage) (agent.PreparedCall, error) {
	var args waitToolArgs
	if err := decodeStrictJSON(raw, &args); err != nil {
		return agent.PreparedCall{}, err
	}
	cleaned := make([]string, 0, len(args.IDs))
	for _, id := range args.IDs {
		id = strings.TrimSpace(id)
		if id == "" {
			return agent.PreparedCall{}, errors.New("subagent_wait: ids must not contain empty values")
		}
		cleaned = append(cleaned, id)
	}
	args.IDs = cleaned
	canon, err := json.Marshal(args)
	if err != nil {
		return agent.PreparedCall{}, err
	}
	return agent.PreparedCall{
		Name:          ToolSubagentWait,
		Args:          canon,
		ArgsHash:      hashToolArgs(ToolSubagentWait, canon),
		NeedsApproval: false,
		Summary:       "wait for subagents",
		Execute: func(ctx context.Context, _ agent.ToolApproval) (agent.ToolOutput, error) {
			start := time.Now()
			snaps, err := w.mgr.Wait(ctx, args.IDs)
			if err != nil {
				return agent.ToolOutput{Duration: time.Since(start)}, err
			}
			if snaps == nil {
				snaps = []JobSnapshot{}
			}
			return marshalToolOutput(struct {
				Jobs []JobSnapshot `json:"jobs"`
			}{Jobs: snaps}, time.Since(start))
		},
	}, nil
}

func (w *wrappedRegistry) prepareList(raw json.RawMessage) (agent.PreparedCall, error) {
	var args struct{}
	if err := decodeStrictJSON(raw, &args); err != nil {
		return agent.PreparedCall{}, err
	}
	canon := json.RawMessage(`{}`)
	return agent.PreparedCall{
		Name:          ToolSubagentList,
		Args:          canon,
		ArgsHash:      hashToolArgs(ToolSubagentList, canon),
		NeedsApproval: false,
		Summary:       "list subagents",
		Execute: func(_ context.Context, _ agent.ToolApproval) (agent.ToolOutput, error) {
			start := time.Now()
			snaps := w.mgr.List()
			if snaps == nil {
				snaps = []JobSnapshot{}
			}
			return marshalToolOutput(struct {
				Jobs []JobSnapshot `json:"jobs"`
			}{Jobs: snaps}, time.Since(start))
		},
	}, nil
}

func (w *wrappedRegistry) prepareCancel(raw json.RawMessage) (agent.PreparedCall, error) {
	var args idToolArgs
	if err := decodeStrictJSON(raw, &args); err != nil {
		return agent.PreparedCall{}, err
	}
	args.ID = strings.TrimSpace(args.ID)
	if args.ID == "" {
		return agent.PreparedCall{}, errors.New("subagent_cancel: id is required")
	}
	canon, err := json.Marshal(args)
	if err != nil {
		return agent.PreparedCall{}, err
	}
	return agent.PreparedCall{
		Name:          ToolSubagentCancel,
		Args:          canon,
		ArgsHash:      hashToolArgs(ToolSubagentCancel, canon),
		NeedsApproval: false,
		Summary:       "cancel subagent " + args.ID,
		Execute: func(_ context.Context, _ agent.ToolApproval) (agent.ToolOutput, error) {
			start := time.Now()
			if _, ok := w.mgr.Status(args.ID); !ok {
				return agent.ToolOutput{Duration: time.Since(start)}, fmt.Errorf("subagent_cancel: unknown job id %q", args.ID)
			}
			canceled := w.mgr.Cancel(args.ID)
			snap, _ := w.mgr.Status(args.ID)
			return marshalToolOutput(struct {
				ID       string    `json:"id"`
				Canceled bool      `json:"canceled"`
				Status   JobStatus `json:"status"`
			}{
				ID:       args.ID,
				Canceled: canceled,
				Status:   snap.Status,
			}, time.Since(start))
		},
	}, nil
}

// SystemPromptAddon returns a concise prompt block informing the parent model
// about subagent delegation capabilities, default model, and concurrency limit.
func SystemPromptAddon(resolvedDefault string, maxConcurrent int) string {
	if maxConcurrent <= 0 {
		maxConcurrent = DefaultMaxConcurrent
	}
	resolvedDefault = strings.TrimSpace(resolvedDefault)
	var modelLine string
	if resolvedDefault != "" {
		modelLine = fmt.Sprintf("Default subagent model: %s (you may pass an explicit provider/model override from the catalog when appropriate).", resolvedDefault)
	} else {
		modelLine = "Subagents inherit the configured default subagent model (you may pass an explicit provider/model override from the catalog when appropriate)."
	}
	return strings.Join([]string{
		"Subagent delegation:",
		fmt.Sprintf("- You can delegate focused research (`explore`), planning (`plan`), or staged implementation (`general`) subtasks using `spawn_subagent` (up to %d concurrent subagents).", maxConcurrent),
		"- For independent subtasks, launch multiple `spawn_subagent` calls with `background: true` and collect their results together via `subagent_wait` (or inspect/stop them with `subagent_status`, `subagent_list`, and `subagent_cancel`).",
		"- When the user asks for a code review, spawn several `review` subagents in the background, one per concern (concurrency, error handling, edge cases, tests, performance), give each the changed files and what the change is for, then merge their findings with file paths and line numbers.",
		"- `explore` and `plan` are read-only and run in parallel; `general` stages file change proposals one writer at a time. Subagents cannot spawn nested subagents.",
		"- " + modelLine,
	}, "\n")
}

func decodeStrictJSON(raw json.RawMessage, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("invalid arguments: trailing data")
	}
	return nil
}

func hashToolArgs(name string, canonical []byte) string {
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write(canonical)
	return hex.EncodeToString(h.Sum(nil))
}

func marshalToolOutput(v any, dur time.Duration) (agent.ToolOutput, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return agent.ToolOutput{Duration: dur}, err
	}
	return agent.ToolOutput{
		Text:     string(data),
		Duration: dur,
	}, nil
}

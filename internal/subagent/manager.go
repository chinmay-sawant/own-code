package subagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/opencode"
)

const stepBudgetNudge = "Finish with a concise written report as plain assistant text before your step budget ends. Do not keep calling tools once you have enough evidence."

// Manager coordinates bounded depth-1 subagent execution for a parent turn.
type Manager struct {
	cfg       Config
	sem       chan struct{}
	writerSem chan struct{}

	baseCtx    context.Context
	baseCancel context.CancelFunc

	mu     sync.Mutex
	nextID int
	order  []string
	jobs   map[string]*jobState
}

type jobState struct {
	id     string
	name   string
	prompt string
	role   RoleSpec
	target agent.ModelTarget

	cancel context.CancelFunc
	done   chan struct{}

	mu   sync.Mutex
	snap JobSnapshot
}

func (j *jobState) snapshot() JobSnapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.snap
}

// NewManager validates cfg, clamps limits, and returns an initialized Manager.
func NewManager(cfg Config) (*Manager, error) {
	if cfg.BuildProvider == nil {
		return nil, errors.New("subagent: BuildProvider is required")
	}
	if cfg.BuildTools == nil {
		return nil, errors.New("subagent: BuildTools is required")
	}
	cfg = normalizeConfig(cfg)
	baseCtx, baseCancel := context.WithCancel(context.Background())
	return &Manager{
		cfg:        cfg,
		sem:        make(chan struct{}, cfg.MaxConcurrent),
		writerSem:  make(chan struct{}, 1),
		baseCtx:    baseCtx,
		baseCancel: baseCancel,
		jobs:       make(map[string]*jobState),
	}, nil
}

func normalizeConfig(cfg Config) Config {
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = DefaultMaxConcurrent
	}
	if cfg.MaxConcurrent < MinMaxConcurrent {
		cfg.MaxConcurrent = MinMaxConcurrent
	}
	if cfg.MaxConcurrent > MaxMaxConcurrent {
		cfg.MaxConcurrent = MaxMaxConcurrent
	}
	if cfg.MaxQueued <= 0 {
		cfg.MaxQueued = DefaultMaxQueued
	}
	if cfg.MaxQueued < MinMaxQueued {
		cfg.MaxQueued = MinMaxQueued
	}
	if cfg.MaxQueued > MaxMaxQueued {
		cfg.MaxQueued = MaxMaxQueued
	}
	if cfg.MaxSteps == 0 {
		cfg.MaxSteps = DefaultMaxSteps
	} else if cfg.MaxSteps < 0 {
		cfg.MaxSteps = UnlimitedSteps
	}
	if cfg.Timeout < 0 {
		cfg.Timeout = 0
	}
	if cfg.ResolveModel == nil {
		cfg.ResolveModel = agent.ResolveModel
	}
	cfg.DefaultProviderID = strings.TrimSpace(cfg.DefaultProviderID)
	cfg.DefaultModelID = strings.TrimSpace(cfg.DefaultModelID)
	cfg.ExploreProviderID = strings.TrimSpace(cfg.ExploreProviderID)
	cfg.ExploreModelID = strings.TrimSpace(cfg.ExploreModelID)
	cfg.Catalog = append([]opencode.ConsoleModel(nil), cfg.Catalog...)
	return cfg
}

// Enabled reports whether subagent spawning is enabled on this manager.
func (m *Manager) Enabled() bool {
	return m != nil && m.cfg.Enabled
}

// MaxConcurrent returns the effective concurrency limit.
func (m *Manager) MaxConcurrent() int {
	if m == nil {
		return DefaultMaxConcurrent
	}
	return m.cfg.MaxConcurrent
}

// DefaultModelLabel returns the "provider/model" label for the manager's
// resolved default subagent target, or an empty string if none resolves.
func (m *Manager) DefaultModelLabel() string {
	if m == nil {
		return ""
	}
	target, err := m.ResolveTarget(RoleExplore, "")
	if err != nil {
		return ""
	}
	return target.ProviderID + "/" + target.ModelID
}

// ResolveTarget selects the model target for a subagent according to:
//  1. Explicit "provider/model" override (rejected if not found/eligible in Catalog)
//  2. Role override (RoleExplore -> ExploreProviderID/ExploreModelID)
//  3. Configured default (DefaultProviderID/DefaultModelID)
//  4. DeepSeek default (DefaultModel callback or built-in DeepSeek matcher on Catalog)
//  5. ParentTarget fallback (if valid)
//  6. First eligible model in Catalog
func (m *Manager) ResolveTarget(role Role, explicitModel string) (agent.ModelTarget, error) {
	explicitModel = strings.TrimSpace(explicitModel)
	if explicitModel != "" {
		providerID, modelID, ok := strings.Cut(explicitModel, "/")
		providerID = strings.TrimSpace(providerID)
		modelID = strings.TrimSpace(modelID)
		if !ok || providerID == "" || modelID == "" {
			return agent.ModelTarget{}, fmt.Errorf("subagent: invalid model %q (expected provider/model)", explicitModel)
		}
		found, exists := findCatalogModel(m.cfg.Catalog, providerID, modelID)
		if !exists {
			return agent.ModelTarget{}, fmt.Errorf("subagent: model %q is not in the available model catalog", explicitModel)
		}
		target, err := m.cfg.ResolveModel(found)
		if err != nil {
			return agent.ModelTarget{}, fmt.Errorf("subagent: model %q is not eligible: %w", explicitModel, err)
		}
		return target, nil
	}

	if role == RoleExplore && m.cfg.ExploreProviderID != "" && m.cfg.ExploreModelID != "" {
		if target, ok := m.resolveFromCatalog(m.cfg.ExploreProviderID, m.cfg.ExploreModelID); ok {
			return target, nil
		}
	}

	if m.cfg.DefaultProviderID != "" && m.cfg.DefaultModelID != "" {
		if target, ok := m.resolveFromCatalog(m.cfg.DefaultProviderID, m.cfg.DefaultModelID); ok {
			return target, nil
		}
	}

	eligible := m.eligibleCatalog()
	if len(eligible) > 0 {
		if m.cfg.DefaultModel != nil {
			if chosen, ok := m.cfg.DefaultModel(eligible); ok {
				if target, err := m.cfg.ResolveModel(chosen); err == nil {
					return target, nil
				}
			}
		} else if chosen, ok := matchDeepSeekModel(eligible); ok {
			if target, err := m.cfg.ResolveModel(chosen); err == nil {
				return target, nil
			}
		}
	}

	if m.cfg.ParentTarget.Validate() == nil {
		return m.cfg.ParentTarget, nil
	}

	if len(eligible) > 0 {
		if target, err := m.cfg.ResolveModel(eligible[0]); err == nil {
			return target, nil
		}
	}

	return agent.ModelTarget{}, errors.New("subagent: no eligible model available")
}

func (m *Manager) resolveFromCatalog(providerID, modelID string) (agent.ModelTarget, bool) {
	found, ok := findCatalogModel(m.cfg.Catalog, providerID, modelID)
	if !ok {
		return agent.ModelTarget{}, false
	}
	target, err := m.cfg.ResolveModel(found)
	if err != nil {
		return agent.ModelTarget{}, false
	}
	return target, true
}

func (m *Manager) eligibleCatalog() []opencode.ConsoleModel {
	out := make([]opencode.ConsoleModel, 0, len(m.cfg.Catalog))
	for _, model := range m.cfg.Catalog {
		if _, err := m.cfg.ResolveModel(model); err == nil {
			out = append(out, model)
		}
	}
	return out
}

func findCatalogModel(catalog []opencode.ConsoleModel, providerID, modelID string) (opencode.ConsoleModel, bool) {
	for _, model := range catalog {
		if model.ProviderID == providerID && model.ID == modelID {
			return model, true
		}
	}
	for _, model := range catalog {
		if strings.EqualFold(model.ProviderID, providerID) && strings.EqualFold(model.ID, modelID) {
			return model, true
		}
	}
	return opencode.ConsoleModel{}, false
}

func matchDeepSeekModel(models []opencode.ConsoleModel) (opencode.ConsoleModel, bool) {
	for _, model := range models {
		if strings.Contains(strings.ToLower(model.ID), "deepseek") ||
			strings.Contains(strings.ToLower(model.Name), "deepseek") {
			return model, true
		}
	}
	return opencode.ConsoleModel{}, false
}

// Spawn creates and starts a subagent job. Foreground spawns block until the
// job finishes or ctx cancels; background spawns return immediately once queued.
func (m *Manager) Spawn(ctx context.Context, spec SpawnSpec) (JobSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !m.cfg.Enabled {
		return JobSnapshot{}, errors.New("subagent: disabled")
	}
	prompt := strings.TrimSpace(spec.Prompt)
	if prompt == "" {
		return JobSnapshot{}, errors.New("subagent: prompt is required")
	}

	roleKey := strings.TrimSpace(spec.Role)
	if roleKey == "" {
		roleKey = string(RoleExplore)
	}
	roleSpec, ok := LookupRole(roleKey)
	if !ok {
		return JobSnapshot{}, fmt.Errorf("subagent: unknown role %q", spec.Role)
	}

	target, err := m.ResolveTarget(roleSpec.ID, spec.Model)
	if err != nil {
		return JobSnapshot{}, err
	}

	m.mu.Lock()
	if m.baseCtx.Err() != nil {
		m.mu.Unlock()
		return JobSnapshot{}, errors.New("subagent: manager closed")
	}
	if m.nonTerminalLocked() >= m.cfg.MaxQueued {
		m.mu.Unlock()
		return JobSnapshot{}, fmt.Errorf("subagent: queue limit reached (%d)", m.cfg.MaxQueued)
	}
	m.nextID++
	id := fmt.Sprintf("sub-%d", m.nextID)
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = id
	}

	parentCtx := ctx
	if spec.Background {
		parentCtx = m.baseCtx
	}
	var childCtx context.Context
	var cancel context.CancelFunc
	if m.cfg.Timeout > 0 {
		childCtx, cancel = context.WithTimeout(parentCtx, m.cfg.Timeout)
	} else {
		childCtx, cancel = context.WithCancel(parentCtx)
	}

	now := time.Now().UTC()
	job := &jobState{
		id:     id,
		name:   name,
		prompt: prompt,
		role:   roleSpec,
		target: target,
		cancel: cancel,
		done:   make(chan struct{}),
		snap: JobSnapshot{
			ID:         id,
			Name:       name,
			Role:       roleSpec.ID,
			Status:     StatusQueued,
			ProviderID: target.ProviderID,
			ModelID:    target.ModelID,
			StartedAt:  now,
		},
	}
	m.jobs[id] = job
	m.order = append(m.order, id)
	initial := job.snap
	m.mu.Unlock()

	m.emitEvent(JobEvent{
		JobID:      initial.ID,
		Name:       initial.Name,
		Role:       initial.Role,
		Status:     initial.Status,
		ProviderID: initial.ProviderID,
		ModelID:    initial.ModelID,
		Detail:     "queued",
	})

	go m.execute(childCtx, job)

	if spec.Background {
		return initial, nil
	}

	select {
	case <-job.done:
		return job.snapshot(), nil
	case <-ctx.Done():
		job.cancel()
		<-job.done
		return job.snapshot(), ctx.Err()
	}
}

func (m *Manager) nonTerminalLocked() int {
	count := 0
	for _, job := range m.jobs {
		if !job.snapshot().Status.IsTerminal() {
			count++
		}
	}
	return count
}

// Status returns the latest snapshot for a job ID.
func (m *Manager) Status(id string) (JobSnapshot, bool) {
	m.mu.Lock()
	job, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return JobSnapshot{}, false
	}
	return job.snapshot(), true
}

// List returns snapshots of all known jobs in spawn order.
func (m *Manager) List() []JobSnapshot {
	m.mu.Lock()
	jobs := make([]*jobState, 0, len(m.order))
	for _, id := range m.order {
		if job, ok := m.jobs[id]; ok {
			jobs = append(jobs, job)
		}
	}
	m.mu.Unlock()

	out := make([]JobSnapshot, len(jobs))
	for i, job := range jobs {
		out[i] = job.snapshot()
	}
	return out
}

// Cancel cancels one active job and waits until it reaches a terminal state.
// It returns false if the job does not exist or is already terminal.
func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	job, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return false
	}
	if job.snapshot().Status.IsTerminal() {
		return false
	}
	job.cancel()
	<-job.done
	return true
}

// CancelAll cancels all active jobs and waits for them to terminate.
func (m *Manager) CancelAll() {
	m.mu.Lock()
	jobs := make([]*jobState, 0, len(m.order))
	for _, id := range m.order {
		if job, ok := m.jobs[id]; ok {
			jobs = append(jobs, job)
		}
	}
	m.mu.Unlock()

	for _, job := range jobs {
		job.cancel()
	}
	for _, job := range jobs {
		<-job.done
	}
}

// Close cancels the manager's lifetime context and stops all active jobs.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.baseCancel()
	m.CancelAll()
}

// Wait blocks until all specified jobs finish (or ctx cancels). If ids is
// empty, Wait waits for all jobs tracked by the manager (waiting for every
// non-terminal job to complete) and returns their terminal snapshots.
func (m *Manager) Wait(ctx context.Context, ids []string) ([]JobSnapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	var targets []*jobState
	m.mu.Lock()
	if len(ids) == 0 {
		targets = make([]*jobState, 0, len(m.order))
		for _, id := range m.order {
			if job, ok := m.jobs[id]; ok {
				targets = append(targets, job)
			}
		}
	} else {
		seen := make(map[string]struct{}, len(ids))
		targets = make([]*jobState, 0, len(ids))
		for _, rawID := range ids {
			id := strings.TrimSpace(rawID)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			job, ok := m.jobs[id]
			if !ok {
				m.mu.Unlock()
				return nil, fmt.Errorf("subagent: unknown job id %q", id)
			}
			seen[id] = struct{}{}
			targets = append(targets, job)
		}
	}
	m.mu.Unlock()

	out := make([]JobSnapshot, 0, len(targets))
	for _, job := range targets {
		select {
		case <-job.done:
			out = append(out, job.snapshot())
		case <-ctx.Done():
			return out, ctx.Err()
		}
	}
	return out, nil
}

func (m *Manager) execute(ctx context.Context, job *jobState) {
	defer close(job.done)
	defer job.cancel()

	// Acquire global concurrency slot (cancelable).
	select {
	case m.sem <- struct{}{}:
	case <-ctx.Done():
		m.finishFromCtx(ctx, job, "", 0, 0)
		return
	}
	defer func() { <-m.sem }()

	// Serialize SingleWriter roles (cancelable).
	if job.role.SingleWriter {
		select {
		case m.writerSem <- struct{}{}:
		case <-ctx.Done():
			m.finishFromCtx(ctx, job, "", 0, 0)
			return
		}
		defer func() { <-m.writerSem }()
	}

	job.mu.Lock()
	job.snap.Status = StatusRunning
	job.snap.StartedAt = time.Now().UTC()
	runningSnap := job.snap
	job.mu.Unlock()

	m.emitEvent(JobEvent{
		JobID:      runningSnap.ID,
		Name:       runningSnap.Name,
		Role:       runningSnap.Role,
		Status:     runningSnap.Status,
		ProviderID: runningSnap.ProviderID,
		ModelID:    runningSnap.ModelID,
		Detail:     "running",
	})

	summary, steps, toolCalls, err := m.runChild(ctx, job)
	if ctx.Err() != nil {
		m.finishFromCtx(ctx, job, summary, steps, toolCalls)
		return
	}
	if err != nil {
		m.finishJob(job, StatusFailed, summary, err.Error(), steps, toolCalls)
		return
	}
	m.finishJob(job, StatusCompleted, summary, "", steps, toolCalls)
}

func (m *Manager) finishFromCtx(ctx context.Context, job *jobState, summary string, steps, toolCalls int) {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		m.finishJob(job, StatusFailed, summary, "subagent: timed out", steps, toolCalls)
		return
	}
	m.finishJob(job, StatusCanceled, summary, "subagent: canceled", steps, toolCalls)
}

func (m *Manager) finishJob(job *jobState, status JobStatus, summary, errMsg string, steps, toolCalls int) {
	now := time.Now().UTC()
	job.mu.Lock()
	if job.snap.Status.IsTerminal() {
		job.mu.Unlock()
		return
	}
	job.snap.Status = status
	job.snap.Summary = summary
	job.snap.Error = errMsg
	job.snap.Steps = steps
	job.snap.ToolCalls = toolCalls
	job.snap.FinishedAt = now
	finalSnap := job.snap
	job.mu.Unlock()

	detail := errMsg
	if detail == "" {
		detail = string(status)
	}
	m.emitEvent(JobEvent{
		JobID:      finalSnap.ID,
		Name:       finalSnap.Name,
		Role:       finalSnap.Role,
		Status:     finalSnap.Status,
		ProviderID: finalSnap.ProviderID,
		ModelID:    finalSnap.ModelID,
		Detail:     detail,
		Steps:      finalSnap.Steps,
		ToolCalls:  finalSnap.ToolCalls,
		Summary:    finalSnap.Summary,
	})
}

func (m *Manager) emitEvent(ev JobEvent) {
	if m.cfg.OnEvent != nil {
		m.cfg.OnEvent(ev)
	}
}

func (m *Manager) runChild(ctx context.Context, job *jobState) (summary string, steps int, toolCalls int, err error) {
	provider, cleanup, err := m.cfg.BuildProvider(ctx, job.target)
	if err != nil {
		return "", 0, 0, fmt.Errorf("subagent: build provider: %w", err)
	}
	if cleanup != nil {
		defer cleanup()
	}
	if provider == nil {
		return "", 0, 0, errors.New("subagent: BuildProvider returned nil provider")
	}

	rawTools, err := m.cfg.BuildTools(cloneRoleSpec(job.role))
	if err != nil {
		return "", 0, 0, fmt.Errorf("subagent: build tools: %w", err)
	}
	// Defensively filter to the role's allowlist and always strip subagent tools (depth=1 guarantee).
	tools := FilteredToolRegistry(rawTools, job.role.AllowedTools)

	specs := tools.Specs()
	known := make(map[string]agent.ToolDefinition, len(specs))
	providerTools := make([]agent.ToolSpec, 0, len(specs))
	for _, s := range specs {
		if isSubagentTool(s.Name) {
			continue
		}
		known[s.Name] = s
		providerTools = append(providerTools, agent.ToolSpec{
			Name:        s.Name,
			Description: s.Description,
			Parameters:  s.Schema,
		})
	}
	if !job.target.ToolsSupported {
		providerTools = nil
	}

	systemPrompt := strings.TrimSpace(job.role.SystemPrompt)
	if systemPrompt != "" {
		systemPrompt += "\n\n" + stepBudgetNudge
	} else {
		systemPrompt = stepBudgetNudge
	}

	messages := []agent.Message{
		{Role: agent.RoleSystem, Content: systemPrompt},
		{Role: agent.RoleUser, Content: job.prompt},
	}

	sessionID := m.cfg.ParentSessionID
	if sessionID == "" {
		sessionID = job.id
	}
	turnID := job.id
	if m.cfg.ParentTurnID != "" {
		turnID = m.cfg.ParentTurnID + ":" + job.id
	}

	var lastText string
	for step := 0; m.cfg.MaxSteps == UnlimitedSteps || step < m.cfg.MaxSteps; step++ {
		if ctx.Err() != nil {
			return lastText, steps, toolCalls, ctx.Err()
		}
		steps = step + 1

		reqMessages := append([]agent.Message(nil), messages...)
		var streamed strings.Builder
		res, perr := provider.Stream(ctx, agent.Request{
			SessionID: sessionID,
			TurnID:    turnID,
			Model:     job.target,
			Messages:  reqMessages,
			Tools:     providerTools,
		}, func(ev agent.Event) {
			if ev.Kind == agent.EventTextDelta {
				streamed.WriteString(ev.Text)
			}
		})

		text := res.Text
		if text == "" {
			text = streamed.String()
		}
		if strings.TrimSpace(text) != "" {
			lastText = text
		}

		if ctx.Err() != nil || res.Status == agent.StatusInterrupted {
			if ctx.Err() != nil {
				return lastText, steps, toolCalls, ctx.Err()
			}
			return lastText, steps, toolCalls, context.Canceled
		}
		if perr != nil || res.Status == agent.StatusFailed {
			if perr == nil {
				perr = errors.New("subagent: provider failed")
			}
			return lastText, steps, toolCalls, perr
		}

		messages = append(messages, agent.Message{
			Role:         agent.RoleAssistant,
			Content:      text,
			ToolCalls:    res.ToolCalls,
			ContentParts: res.ContentParts,
		})

		if len(res.ToolCalls) == 0 {
			m.updateProgress(job, steps, toolCalls, "")
			return text, steps, toolCalls, nil
		}

		for i, tc := range res.ToolCalls {
			if ctx.Err() != nil {
				return lastText, steps, toolCalls, ctx.Err()
			}
			toolCalls++
			callID := tc.ID
			if callID == "" {
				callID = fmt.Sprintf("%s-s%d-c%d", job.id, step, i)
			}

			rawArgs := tc.Arguments
			if len(bytes.TrimSpace(rawArgs)) == 0 {
				rawArgs = json.RawMessage("{}")
			}

			var rejectReason string
			var prepared agent.PreparedCall
			var def agent.ToolDefinition
			switch {
			case m.cfg.MaxToolCalls > 0 && toolCalls > m.cfg.MaxToolCalls:
				rejectReason = "Rejected: the tool budget is used up; the tool was not run. Answer now from what you have."
			case isSubagentTool(tc.Name):
				rejectReason = fmt.Sprintf("Rejected: tool %q is not available to subagents.", tc.Name)
			case len(rawArgs) > agent.DefaultMaxArgsBytes:
				rejectReason = fmt.Sprintf("Rejected: arguments exceed the %d byte limit; the tool was not run.", agent.DefaultMaxArgsBytes)
			case !json.Valid(rawArgs):
				rejectReason = "Rejected: arguments are not complete valid JSON; the tool was not run."
			default:
				var ok bool
				def, ok = known[tc.Name]
				if !ok {
					rejectReason = fmt.Sprintf("Rejected: unknown or disallowed tool %q; the tool was not run.", tc.Name)
				} else if p, prepErr := tools.Prepare(tc.Name, rawArgs); prepErr != nil {
					rejectReason = fmt.Sprintf("Rejected: invalid arguments for %s: %v; the tool was not run.", tc.Name, prepErr)
				} else if p.Execute == nil {
					rejectReason = fmt.Sprintf("Rejected: tool %s is not executable; it was not run.", tc.Name)
				} else {
					prepared = p
				}
			}

			if rejectReason != "" {
				messages = append(messages, agent.Message{
					Role:       agent.RoleTool,
					ToolCallID: callID,
					Content:    rejectReason,
				})
				m.updateProgress(job, steps, toolCalls, "rejected "+tc.Name)
				continue
			}

			appr := agent.ToolApproval{
				SessionID:    sessionID,
				TurnID:       turnID,
				CallID:       callID,
				WorktreeRoot: m.cfg.WorktreeRoot,
				ArgsHash:     prepared.ArgsHash,
				Granted:      true,
			}
			if prepared.NeedsApproval || def.NeedsApproval {
				approved, nextAppr := m.requestApproval(ctx, prepared, appr)
				if ctx.Err() != nil {
					return lastText, steps, toolCalls, ctx.Err()
				}
				if !approved {
					messages = append(messages, agent.Message{
						Role:       agent.RoleTool,
						ToolCallID: callID,
						Content:    fmt.Sprintf("Denied: tool %s requires approval that was not granted.", tc.Name),
					})
					m.updateProgress(job, steps, toolCalls, "denied "+tc.Name)
					continue
				}
				appr = nextAppr
			}

			execCtx := ctx
			if m.cfg.BindContext != nil {
				execCtx = m.cfg.BindContext(ctx, appr)
			}
			out, execErr := executeTool(execCtx, prepared, appr)
			if ctx.Err() != nil {
				return lastText, steps, toolCalls, ctx.Err()
			}
			resultText := formatToolOutput(out)
			if execErr != nil {
				resultText = strings.TrimSpace("error: " + execErr.Error() + "\n" + resultText)
			}
			messages = append(messages, agent.Message{
				Role:       agent.RoleTool,
				ToolCallID: callID,
				Content:    resultText,
			})
			m.updateProgress(job, steps, toolCalls, "tool "+tc.Name, prepared.Summary)
		}
	}

	return withStepLimitNote(lastText), steps, toolCalls, nil
}

func (m *Manager) requestApproval(ctx context.Context, prepared agent.PreparedCall, want agent.ToolApproval) (bool, agent.ToolApproval) {
	if m.cfg.Approver == nil {
		return false, agent.ToolApproval{}
	}
	got, err := m.cfg.Approver.Decide(ctx, agent.ApprovalRequest{
		SessionID:    want.SessionID,
		TurnID:       want.TurnID,
		CallID:       want.CallID,
		WorktreeRoot: want.WorktreeRoot,
		Name:         prepared.Name,
		Summary:      prepared.Summary,
		ArgsHash:     prepared.ArgsHash,
	})
	if err != nil || ctx.Err() != nil || !got.Granted {
		return false, agent.ToolApproval{}
	}
	if got.SessionID != want.SessionID ||
		got.TurnID != want.TurnID ||
		got.CallID != want.CallID ||
		got.ArgsHash != want.ArgsHash ||
		got.WorktreeRoot != want.WorktreeRoot {
		return false, agent.ToolApproval{}
	}
	return true, got
}

func (m *Manager) updateProgress(job *jobState, steps, toolCalls int, detail string, activity ...string) {
	job.mu.Lock()
	job.snap.Steps = steps
	job.snap.ToolCalls = toolCalls
	snap := job.snap
	job.mu.Unlock()

	if detail != "" {
		m.emitEvent(JobEvent{
			JobID:      snap.ID,
			Name:       snap.Name,
			Role:       snap.Role,
			Status:     snap.Status,
			ProviderID: snap.ProviderID,
			ModelID:    snap.ModelID,
			Detail:     detail,
			Steps:      snap.Steps,
			ToolCalls:  snap.ToolCalls,
			Activity:   strings.Join(activity, " "),
		})
	}
}

func executeTool(ctx context.Context, p agent.PreparedCall, appr agent.ToolApproval) (out agent.ToolOutput, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("tool panicked: %v", r)
		}
	}()
	return p.Execute(ctx, appr)
}

func formatToolOutput(o agent.ToolOutput) string {
	var b strings.Builder
	b.WriteString(o.Text)
	if o.Truncated {
		b.WriteString("\n[output truncated]")
	}
	if o.ExitCode != nil {
		fmt.Fprintf(&b, "\n[exit code %d]", *o.ExitCode)
	}
	return strings.TrimSpace(b.String())
}

func withStepLimitNote(summary string) string {
	const note = "[note: subagent reached step limit]"
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return note
	}
	return summary + "\n\n" + note
}

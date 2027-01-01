package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/agentbridge"
	"github.com/chinmay-sawant/own-code/internal/agentreview"
	"github.com/chinmay-sawant/own-code/internal/agentstore"
	"github.com/chinmay-sawant/own-code/internal/agenttools"
	"github.com/chinmay-sawant/own-code/internal/mcp"
	"github.com/chinmay-sawant/own-code/internal/mcptools"
	"github.com/chinmay-sawant/own-code/internal/opencode"
	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/subagent"
)

const (
	openCodeApprovalTimeout = 5 * time.Minute
	openCodeTurnCompleted   = "Turn completed."
	openCodeApprovalNotice  = "This command runs with your user's filesystem and network access. The worktree directory is not a sandbox."
	openCodeSystemPrompt    = "You are a coding assistant working in the user's project. Use the provided tools to read and search files. write_file, edit_file, delete_file, and move_file only propose changes (including deletes and renames) for the user to review; nothing changes in the project until the user accepts. Shell commands require the user's approval and may be denied."
)

type openCodeRunEventKind uint8

const (
	openCodeRunDelta openCodeRunEventKind = iota + 1
	openCodeRunApproval
	openCodeRunDone
	openCodeRunProposal
	openCodeRunToolStart
	openCodeRunToolDone
	openCodeRunBaseline
)

// openCodeRunEvent is routed by session and turn ID. The UI thread drops any
// event whose run is no longer the live run for that session.
type openCodeRunEvent struct {
	sessionID, turnID string
	kind              openCodeRunEventKind
	text              string
	approval          *openCodeApproval
	messages          []openCodeTranscriptMessage
	retryText         string
	status            string
	proposal          *agenttools.Proposal
	baseline          *agentreview.Baseline
	toolID, toolName  string // tool events; text carries the status on done
	toolArgs          string // tool-start arguments (JSON), shown only when expanded
}

// openCodeRun is the per-session, per-turn run context owned by the UI thread.
type openCodeRun struct {
	sessionID, turnID string
	prompt            string
	cancel            context.CancelFunc
	text              string
	approval          *openCodeApproval
	stopping          bool
	startedAt         time.Time
	provider, model   string
	// segs is the ordered live transcript of this turn: streamed text and
	// tool rows appear in the order they happen.
	segs []openCodeLiveSeg
	// queued is the waiting message this turn was started from, if any.
	queued *openCodeQueued
	// pending holds a trailing incomplete UTF-8 sequence between deltas.
	pending []byte
}

// openCodeLiveSeg is one streamed text run or one tool call row.
type openCodeLiveSeg struct {
	toolID, toolName, status string // tool rows only (toolID != "")
	toolArgs                 string
	text                     string
}

// appendDelta applies one streamed delta: empty deltas are ignored and a
// trailing partial UTF-8 sequence waits for the next delta.
func (r *openCodeRun) appendDelta(delta string) bool {
	if delta == "" && len(r.pending) == 0 {
		return false
	}
	chunk, rest := splitIncompleteUTF8(append(r.pending, delta...))
	r.pending = rest
	if chunk == "" {
		return false
	}
	r.text += chunk
	if n := len(r.segs); n > 0 && r.segs[n-1].toolID == "" {
		r.segs[n-1].text += chunk
	} else {
		r.segs = append(r.segs, openCodeLiveSeg{text: chunk})
	}
	return true
}

func (r *openCodeRun) toolStart(id, name, args string) {
	for _, s := range r.segs {
		if s.toolID == id {
			return
		}
	}
	r.segs = append(r.segs, openCodeLiveSeg{toolID: id, toolName: name, status: "running", toolArgs: args})
}

func (r *openCodeRun) toolDone(id, name, status string) {
	for i := range r.segs {
		if r.segs[i].toolID == id {
			r.segs[i].status = status
			return
		}
	}
	r.segs = append(r.segs, openCodeLiveSeg{toolID: id, toolName: name, status: status})
}

// openCodeApproval is one pending decision. The runner goroutine blocks on
// decide; the UI thread resolves it exactly once.
type openCodeApproval struct {
	req    agent.ApprovalRequest
	decide chan bool
}

func (ap *openCodeApproval) resolve(allow bool) {
	select {
	case ap.decide <- allow:
	default:
	}
}

func newOpenCodeTurnID() (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", errors.New("could not create a turn ID")
	}
	return "turn-" + base64.RawURLEncoding.EncodeToString(raw), nil
}

func (a *App) openCodeRunFor(sessionID string) *openCodeRun {
	if sessionID == "" {
		return nil
	}
	return a.openCode.runs[sessionID]
}

// cancelAllOpenCodeRuns stops every run; pending approvals are denied through
// the canceled context.
func (a *App) cancelAllOpenCodeRuns() {
	for _, run := range a.openCode.runs {
		run.stopping = true
		run.cancel()
	}
}

func (a *App) denyOpenCodeApprovals() {
	for _, run := range a.openCode.runs {
		if run.approval != nil {
			run.approval.resolve(false)
			run.approval = nil
		}
	}
}

func (a *App) resolveOpenCodeApproval(callID string, allow bool) error {
	run := a.openCodeRunFor(a.openCode.selectedSessionID)
	if run == nil || run.approval == nil || run.approval.req.CallID != callID {
		a.openCode.panelStatus = "That approval request is no longer pending."
		a.refresh()
		return nil
	}
	run.approval.resolve(allow)
	run.approval = nil
	if allow {
		a.openCode.panelStatus = "Approved. Running the command…"
	} else {
		a.openCode.panelStatus = "Denied. The command was not run."
	}
	a.refresh()
	return nil
}

func (a *App) interruptOpenCodeSession() error {
	run := a.openCodeRunFor(a.openCode.selectedSessionID)
	if run == nil {
		a.openCode.panelStatus = "There is no active agent turn to stop."
		a.refresh()
		return nil
	}
	run.stopping = true
	if run.approval != nil {
		run.approval.resolve(false)
		run.approval = nil
	}
	run.cancel()
	a.openCode.panelStatus = "Stopping…"
	a.refresh()
	return nil
}

func (a *App) retryOpenCodeTurn() error {
	if a.openCodeRunFor(a.openCode.selectedSessionID) != nil || strings.TrimSpace(a.openCode.retryText) == "" {
		a.openCode.panelStatus = "There is nothing to retry."
		a.refresh()
		return nil
	}
	// A retry is a brand-new turn: a fresh model request, with fresh approval
	// for any tool it asks for. Earlier calls are never re-dispatched.
	return a.submitOpenCodePrompt(a.openCode.retryText)
}

type openCodeSubagentTurnConfig struct {
	Enabled           bool
	ProviderID        string
	ModelID           string
	ExploreProviderID string
	ExploreModelID    string
	MaxConcurrent     int
	MaxSteps          int
}

type openCodeTurnParams struct {
	store     *agentstore.Store
	manager   *openCodeWorktreeManager
	models    []opencode.ConsoleModel
	results   chan<- openCodeReply
	lifeCtx   context.Context
	sessionID string
	turnID    string
	directory string
	// autopilot runs tools without prompts: shell commands are screened and
	// sandboxed instead.
	autopilot bool
	// bypass, with autopilot, also runs MCP tools without prompts.
	bypass bool
	prompt string
	// client, when set, replaces the provider built for the target model.
	client agent.Provider
	// subagentClient, when set, overrides provider creation for subagents in tests.
	subagentClient agent.Provider
	// subagentCfg configures parent-to-subagent orchestration for this turn.
	subagentCfg openCodeSubagentTurnConfig
	// mcp, when set, offers its servers' tools to the parent agent only.
	mcp        mcpServers
	mcpConfigs []mcp.ServerConfig
	// maxSteps overrides the parent runner's step cap (0 = default 1000, -1 = unlimited).
	maxSteps int
	// backend builds the default request provider and resolves routing.
	backend agent.ProviderDescriptor
	// registry resolves backends across OpenCode Console and local CLI providers.
	registry *agent.ProviderRegistry
	// configDir holds the private per-session proposal directories.
	configDir string
	// dirty lists unsaved editor buffers (workspace-relative) at turn start.
	dirty []string
	// recheck is the Git diff staleness check deferred from send so git never
	// runs on the UI thread; it returns a reason, or "" when still current.
	recheck func() string
	// typedPrompt is restored for retry when recheck fails before persisting.
	typedPrompt string
}

func (a *App) submitOpenCodePrompt(prompt string) error {
	prompt = strings.TrimSpace(prompt)
	if request, ok := reviewRequest(openCodeTypedPart(prompt)); ok {
		a.clearOpenCodeComposer()
		return a.startCodeReview(a.openCode.lifeCtx, request, "")
	}
	fail := func(msg string) error {
		a.openCode.panelStatus = msg
		a.refresh()
		return nil
	}
	root, ready := a.agentRoot()
	switch {
	case !ready:
		return fail("Open a project folder to use OpenCode sessions.")
	case !a.anyOpenCodeConnected():
		return fail("Connect a provider in Settings to send a message.")
	case prompt == "":
		return fail("Type a message first.")
	case len(openCodeTypedPart(prompt)) > 12000:
		return fail("The message is too long.")
	case a.openCode.selectedSessionID == "":
		a.openCode.pendingPrompt = prompt
		return a.createOpenCodeSession()
	case a.openCodeRunFor(a.openCode.selectedSessionID) != nil:
		return a.queueOpenCodePrompt(a.openCode.selectedSessionID, prompt)
	}
	typed := openCodeTypedPart(prompt)
	prompt, recheck, err := a.composeOpenCodeUserTextAsync(prompt)
	if err != nil {
		return fail(err.Error())
	}
	if err := a.ensureOpenCodeStore(); err != nil {
		return fail("Local session history is unavailable.")
	}
	directory, err := canonicalWorkspaceRoot(root)
	if err != nil {
		return fail("Could not resolve the selected workspace.")
	}
	// The worktree manager is only needed for sessions the user isolated;
	// without it the agent works on the project and only proposes changes.
	manager, _ := a.openCodeWorktreeManager()
	turnID, err := newOpenCodeTurnID()
	if err != nil {
		return fail(err.Error())
	}
	sessionID := a.openCode.selectedSessionID
	runCtx, cancel := context.WithCancel(a.openCode.lifeCtx)
	run := &openCodeRun{sessionID: sessionID, turnID: turnID, prompt: prompt, cancel: cancel, startedAt: time.Now()}
	run.provider, run.model = a.openCodeSessionModel(sessionID)
	a.openCode.scroll.follow() // sending a message returns to the end
	if a.openCode.runs == nil {
		a.openCode.runs = map[string]*openCodeRun{}
	}
	a.openCode.runs[sessionID] = run
	// Name a fresh chat after its first message so chats can be told apart.
	if title := openCodeTitleFromPrompt(typed); title != "" {
		for i := range a.openCode.sessions {
			if a.openCode.sessions[i].ID == sessionID && a.openCode.sessions[i].Title == openCodeDefaultTitle {
				a.openCode.sessions[i].Title = title
			}
		}
	}
	a.openCode.retryText = ""
	a.clearOpenCodeComposer()
	if held := a.openCode.heldDraft; held != "" {
		a.openCode.heldDraft, a.openCode.composer.text = "", held
		if a.page != nil {
			a.page.Form().SetFormValue("opencode-prompt", held)
		}
	}
	allModels := a.allOpenCodeModels()
	backendName := a.openCodeBackend().DisplayName
	for _, m := range allModels {
		if m.ProviderID == run.provider && m.ID == run.model {
			if desc, ok := a.openCodeBackendRegistry().DescriptorForModel(m); ok && desc.DisplayName != "" {
				backendName = desc.DisplayName
			}
			break
		}
	}
	a.openCode.panelStatus = "Sending to " + backendName + "…"
	a.refresh()
	st := openCodeSettingsValue(a.settings.OpenCode)
	params := openCodeTurnParams{
		backend:  a.openCodeBackend(),
		registry: a.openCodeBackendRegistry(),
		store:    a.openCode.store, manager: manager,
		models:  append([]opencode.ConsoleModel(nil), allModels...),
		results: a.openCode.results, lifeCtx: a.openCode.lifeCtx,
		sessionID: sessionID, turnID: turnID, directory: directory, prompt: prompt,
		autopilot:      !st.ManualApprovals,
		bypass:         st.BypassApprovals,
		maxSteps:       st.MaxSteps,
		client:         a.openCode.testProvider,
		subagentClient: a.openCode.testSubagentProvider,
		subagentCfg: openCodeSubagentTurnConfig{
			Enabled:           !st.SubagentsDisabled,
			ProviderID:        st.SubagentProviderID,
			ModelID:           st.SubagentModelID,
			ExploreProviderID: st.ExploreProviderID,
			ExploreModelID:    st.ExploreModelID,
			MaxConcurrent:     st.SubagentMaxConcurrent,
			MaxSteps:          st.SubagentMaxSteps,
		},
		configDir: a.openCodeStateDir(),
		dirty:     a.dirtyRelPaths(directory),
		recheck:   recheck, typedPrompt: typed,
	}
	// A multi-root folder grant can arrive after the project opened.
	a.mcpApply()
	if a.mcp.mgr != nil {
		params.mcp, params.mcpConfigs = a.mcp.mgr, a.mcpConfigs()
	}
	go executeOpenCodeTurn(runCtx, params)
	return nil
}

// executeOpenCodeTurn runs entirely off the render loop. It reports only
// through events keyed by session and turn ID.
func executeOpenCodeTurn(ctx context.Context, p openCodeTurnParams) {
	send := func(sendCtx context.Context, ev openCodeRunEvent) bool {
		ev.sessionID, ev.turnID = p.sessionID, p.turnID
		select {
		case p.results <- openCodeReply{run: &ev}:
			return true
		case <-sendCtx.Done():
			return false
		}
	}
	finish := func(status string) {
		wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		rows, retry, _ := loadOpenCodeTranscript(wctx, p.store, p.sessionID)
		send(p.lifeCtx, openCodeRunEvent{kind: openCodeRunDone, messages: rows, retryText: retry, status: status})
	}

	if p.recheck != nil {
		if why := p.recheck(); why != "" {
			send(p.lifeCtx, openCodeRunEvent{kind: openCodeRunDone, retryText: p.typedPrompt, status: why})
			return
		}
	}

	// Record what the user had before the agent runs so review can tell user
	// changes from agent changes. Read-only; failure only loses attribution.
	if base, berr := agentreview.CaptureBaseline(ctx, p.directory, p.dirty); berr == nil {
		send(ctx, openCodeRunEvent{kind: openCodeRunBaseline, baseline: base})
	}

	// Request-time checks. Nothing is persisted if any of them fails.
	lctx, lcancel := context.WithTimeout(ctx, 5*time.Second)
	local, err := findOpenCodeLocalSession(lctx, p.store, p.directory, p.sessionID)
	lcancel()
	if err != nil {
		finish("Could not load the local session.")
		return
	}
	if local.Title == openCodeDefaultTitle {
		if title := openCodeTitleFromPrompt(p.typedPrompt); title != "" {
			tctx, tcancel := context.WithTimeout(ctx, 3*time.Second)
			_ = p.store.RenameSession(tctx, p.sessionID, title, time.Now().UTC())
			tcancel()
		}
	}
	target, err := resolveOpenCodeSessionModel(p.models, local)
	if err != nil {
		finish("Model rejected: " + err.Error())
		return
	}
	workRoot := p.directory
	if local.WorktreeRoot != "" {
		if p.manager == nil {
			finish("The isolated worktree could not be verified.")
			return
		}
		wctx, wcancel := context.WithTimeout(ctx, 30*time.Second)
		worktree, err := p.manager.OpenExisting(wctx, p.directory, local.WorktreeRoot, local.BaselineCommit)
		wcancel()
		if err != nil {
			finish("The isolated worktree could not be verified.")
			return
		}
		workRoot = worktree.WorkspaceRoot()
	}
	root, err := remote.EvalSymlinks(workRoot)
	if err != nil {
		finish("The agent workspace could not be resolved.")
		return
	}
	proposalDir, err := openCodeProposalDir(p.configDir, p.sessionID)
	if err != nil {
		finish("The private proposal directory could not be prepared.")
		return
	}
	baseTools, err := agentbridge.NewRegistryWith(root,
		agenttools.WithProposalRoot(proposalDir),
		agenttools.SandboxedShellIf(p.autopilot),
		agenttools.WithProposalSink(func(sctx context.Context, prop agenttools.Proposal) error {
			if !send(sctx, openCodeRunEvent{kind: openCodeRunProposal, proposal: &prop}) {
				return errors.New("proposal could not be delivered")
			}
			return nil
		}))
	if err != nil {
		finish("Agent tools could not be prepared for the worktree.")
		return
	}
	backendReg := p.registry
	if backendReg == nil {
		backendReg = agent.NewProviderRegistry()
	}
	provider := p.client
	if provider == nil {
		client, cleanup, cerr := buildProviderForTarget(backendReg, p.directory, target)
		if cerr != nil {
			finish("Could not connect to the selected provider: " + cerr.Error())
			return
		}
		provider = client
		if cleanup != nil {
			defer cleanup()
		}
	}
	ask := func(actx context.Context, req agent.ApprovalRequest) (bool, error) {
		if p.autopilot && (p.bypass || !mcptools.IsMCPTool(req.Name)) {
			// Autopilot: no prompts. File tools only stage proposals for the
			// user's Accept, and run_shell is screened and sandboxed inside
			// the registry (it refuses anything unsafe on its own).
			// MCP tools have no such guard, so they are asked unless the user
			// chose Bypass.
			return true, nil
		}
		ap := &openCodeApproval{req: req, decide: make(chan bool, 1)}
		tctx, tcancel := context.WithTimeout(context.WithoutCancel(actx), 3*time.Second)
		rows, _, _ := loadOpenCodeTranscript(tctx, p.store, p.sessionID)
		tcancel()
		if !send(actx, openCodeRunEvent{kind: openCodeRunApproval, approval: ap, messages: rows}) {
			return false, actx.Err()
		}
		timer := time.NewTimer(openCodeApprovalTimeout)
		defer timer.Stop()
		select {
		case allow := <-ap.decide:
			return allow, nil
		case <-actx.Done():
			return false, actx.Err()
		case <-timer.C:
			return false, errors.New("approval timed out")
		}
	}
	approver := agentbridge.NewPolicyApprover(agenttools.DefaultPolicy(), ask)
	var toolReg = baseTools
	systemPrompt := openCodeSystemPrompt
	if p.subagentCfg.Enabled {
		subMgr, serr := subagent.NewManager(subagent.Config{
			Enabled:           true,
			MaxConcurrent:     p.subagentCfg.MaxConcurrent,
			MaxSteps:          p.subagentCfg.MaxSteps,
			DefaultProviderID: p.subagentCfg.ProviderID,
			DefaultModelID:    p.subagentCfg.ModelID,
			ExploreProviderID: p.subagentCfg.ExploreProviderID,
			ExploreModelID:    p.subagentCfg.ExploreModelID,
			Catalog:           p.models,
			DefaultModel:      agent.PreferredDefaultModel,
			ParentTarget:      target,
			WorktreeRoot:      root,
			ParentSessionID:   p.sessionID,
			ParentTurnID:      p.turnID,
			Approver:          approver,
			BindContext:       agentbridge.BindContext,
			BuildProvider: func(_ context.Context, subTarget agent.ModelTarget) (agent.Provider, func(), error) {
				if p.subagentClient != nil {
					return p.subagentClient, nil, nil
				}
				if p.client != nil {
					return p.client, nil, nil
				}
				return buildProviderForTarget(backendReg, p.directory, subTarget)
			},
			BuildTools: func(role subagent.RoleSpec) (agent.ToolRegistry, error) {
				return subagent.FilteredToolRegistry(baseTools, role.AllowedTools), nil
			},
		})
		if serr == nil {
			defer subMgr.Close()
			toolReg = subagent.WrapRegistry(baseTools, subMgr)
			systemPrompt += "\n\n" + subagent.SystemPromptAddon(subMgr.DefaultModelLabel(), subMgr.MaxConcurrent())
		}
	}
	// Wrapped after the subagent tools, so subagents never see MCP tools.
	if p.mcp != nil {
		wctx, wcancel := context.WithTimeout(ctx, mcpTurnWait)
		p.mcp.Wait(wctx)
		wcancel()
		toolReg = mcptools.Wrap(toolReg, p.mcp, p.mcpConfigs)
		systemPrompt += "\n\n" + mcpSystemPrompt
	}
	runner, err := agent.NewRunner(agent.Config{
		Store: p.store, Provider: provider, Tools: toolReg,
		Approver:    approver,
		BindContext: agentbridge.BindContext,
		System:      systemPrompt,
		MaxSteps:    p.maxSteps,
	})
	if err != nil {
		finish("The agent runner could not be created.")
		return
	}
	setSessionStatus := func(status agentstore.SessionStatus) {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		update := local
		update.Status = status
		_, _ = p.store.UpdateSessionMetadata(sctx, update)
	}
	setSessionStatus(agentstore.SessionRunning)
	outcome, runErr := runner.Run(ctx, agent.RunInput{
		SessionID: p.sessionID, TurnID: p.turnID, UserText: p.prompt,
		Model: target, WorktreeRoot: root,
		Events: func(e agent.Event) {
			switch e.Kind {
			case agent.EventTextDelta:
				if e.Text != "" {
					send(ctx, openCodeRunEvent{kind: openCodeRunDelta, text: e.Text})
				}
			case agent.EventToolStart, agent.EventToolDone:
				if e.ToolCall == nil {
					return
				}
				kind := openCodeRunToolStart
				if e.Kind == agent.EventToolDone {
					kind = openCodeRunToolDone
				}
				send(ctx, openCodeRunEvent{kind: kind, toolID: e.ToolCall.ID, toolName: e.ToolCall.Name, toolArgs: string(e.ToolCall.Arguments), text: e.Text})
			}
		},
	})
	status, session := openCodeTurnCompleted, agentstore.SessionCompleted
	switch {
	case runErr != nil && outcome.Status == "":
		status, session = "The turn could not be started.", agentstore.SessionFailed
	case outcome.Status == agentstore.TurnInterrupted:
		status, session = "Stopped. The turn was marked interrupted.", agentstore.SessionInterrupted
	case outcome.Status == agentstore.TurnFailed:
		status, session = "The turn failed: "+openCodeOutcomeReason(outcome.Reason), agentstore.SessionFailed
	}
	setSessionStatus(session)
	finish(status)
}

func openCodeOutcomeReason(reason string) string {
	switch reason {
	case "provider_error":
		return "the provider returned an error. Retry sends a new request."
	case "max_steps":
		return "the step limit was reached."
	case "persist_error":
		return "the local history could not be written."
	}
	return "see the transcript."
}

func findOpenCodeLocalSession(ctx context.Context, store *agentstore.Store, directory, sessionID string) (agentstore.Session, error) {
	stored, err := store.ListSessions(ctx, directory)
	if err != nil {
		return agentstore.Session{}, err
	}
	for _, s := range stored {
		if s.ID == sessionID && sameWorkspacePath(s.WorkspaceRoot, directory) {
			return s, nil
		}
	}
	return agentstore.Session{}, agentstore.ErrNotFound
}

// resolveOpenCodeSessionModel re-checks eligibility against the live catalog
// at request time. Routing uses catalog metadata, never the model name.
func resolveOpenCodeSessionModel(models []opencode.ConsoleModel, local agentstore.Session) (agent.ModelTarget, error) {
	providerID, modelID := local.ProviderID, local.ModelID
	if providerID == "" || modelID == "" {
		providerID, modelID, _ = strings.Cut(local.Model, "/")
	}
	if providerID == "" || modelID == "" {
		return agent.ModelTarget{}, errors.New("the session has no selected model")
	}
	for _, m := range agent.FilterEligible(models) {
		if m.ProviderID == providerID && m.ID == modelID {
			return agent.ResolveModel(m)
		}
	}
	return agent.ModelTarget{}, errors.New("the selected model is not eligible for agent runs in the current catalog")
}

// handleOpenCodeRunEvent applies one routed event on the UI thread and reports
// whether the panel changed. Events for a replaced or finished turn are stale.
func (a *App) handleOpenCodeRunEvent(ev *openCodeRunEvent) bool {
	run := a.openCode.runs[ev.sessionID]
	if run == nil || run.turnID != ev.turnID {
		return false
	}
	selected := ev.sessionID == a.openCode.selectedSessionID
	switch ev.kind {
	case openCodeRunDelta:
		if run.appendDelta(ev.text) && selected {
			a.openCode.panelStatus = "Streaming response…"
		}
	case openCodeRunToolStart:
		run.toolStart(ev.toolID, ev.toolName, ev.toolArgs)
		if selected {
			a.openCode.panelStatus = "Running tool: " + ev.toolName
		}
	case openCodeRunToolDone:
		run.toolDone(ev.toolID, ev.toolName, ev.text)
		// A timed-out approval ends the call without a click.
		if run.approval != nil && run.approval.req.CallID == ev.toolID {
			run.approval = nil
		}
	case openCodeRunBaseline:
		if ev.baseline != nil {
			if a.openCode.agentBaseline == nil {
				a.openCode.agentBaseline = map[string]*agentreview.Baseline{}
			}
			a.openCode.agentBaseline[ev.sessionID] = ev.baseline
		}
	case openCodeRunProposal:
		if ev.proposal == nil {
			return false
		}
		a.addAgentProposal(ev.sessionID, *ev.proposal)
		if selected {
			a.openCode.panelStatus = "Proposal ready for review: " + ev.proposal.Path
		}
	case openCodeRunApproval:
		run.approval = ev.approval
		if selected {
			if ev.messages != nil {
				a.openCode.messages = ev.messages
			}
			a.openCode.panelStatus = "Approval required before a command runs."
			if ev.approval != nil && mcptools.IsMCPTool(ev.approval.req.Name) {
				a.openCode.panelStatus = mcpApprovalPending
			}
		}
	case openCodeRunDone:
		run.cancel()
		delete(a.openCode.runs, ev.sessionID)
		if selected {
			if ev.messages != nil {
				a.openCode.messages = ev.messages
			}
			a.openCode.retryText = ev.retryText
			a.openCode.panelStatus = ev.status
		}
		a.openCodeQueueTurnEnded(run, ev.status, ev.messages)
	default:
		return false
	}
	return true
}

// loadOpenCodeTranscript projects the persisted history into panel rows,
// including tool activity, interrupted turns, and calls needing inspection.
// transcriptSource is what a transcript needs from a store: the local SQLite
// store, or a snapshot fetched from a WSL distro's own profile.
type transcriptSource interface {
	LoadHistory(ctx context.Context, sessionID string) ([]agentstore.HistoryMessage, error)
	ListTurns(ctx context.Context, sessionID string) ([]agentstore.Turn, error)
	ListCallsNeedingInspection(ctx context.Context, sessionID string) ([]agentstore.ToolCall, error)
}

// hostTranscript serves a transcript fetched from a WSL host.
type hostTranscript remote.HistoryData

func (h hostTranscript) LoadHistory(context.Context, string) ([]agentstore.HistoryMessage, error) {
	return h.History, nil
}

func (h hostTranscript) ListTurns(context.Context, string) ([]agentstore.Turn, error) {
	return h.Turns, nil
}

func (h hostTranscript) ListCallsNeedingInspection(context.Context, string) ([]agentstore.ToolCall, error) {
	return h.Inspect, nil
}

func loadOpenCodeTranscript(ctx context.Context, store transcriptSource, sessionID string) ([]openCodeTranscriptMessage, string, error) {
	if store == nil {
		return nil, "", errors.New("OpenCode local session store is unavailable")
	}
	history, err := store.LoadHistory(ctx, sessionID)
	if err != nil {
		return nil, "", err
	}
	turns, err := store.ListTurns(ctx, sessionID)
	if err != nil {
		return nil, "", err
	}
	inspect := map[string]bool{}
	if calls, err := store.ListCallsNeedingInspection(ctx, sessionID); err == nil {
		for _, c := range calls {
			inspect[c.ID] = true
		}
	}
	rows := make([]openCodeTranscriptMessage, 0, len(history))
	for _, m := range history {
		var text strings.Builder
		interrupted := false
		var toolRows []openCodeTranscriptMessage
		for _, part := range m.Parts {
			switch part.Kind {
			case agentstore.PartText:
				text.WriteString(part.Text)
				interrupted = interrupted || part.Status == agentstore.PartInterrupted
			case agentstore.PartToolCall:
				if part.ToolCall != nil {
					toolRows = append(toolRows, openCodeToolRow(*part.ToolCall, inspect[part.ToolCall.ID], m.CreatedAt))
				}
			}
		}
		if strings.TrimSpace(text.String()) != "" {
			row := openCodeTranscriptMessage{ID: m.ID, Role: m.Role, Text: text.String(), CreatedAt: m.CreatedAt, TurnID: m.TurnID, Kind: "text"}
			if interrupted {
				row.Note = "Interrupted. This output is partial."
			}
			rows = append(rows, row)
		}
		rows = append(rows, toolRows...)
	}
	retry := ""
	for i, turn := range turns {
		var notice string
		switch turn.Status {
		case agentstore.TurnInterrupted:
			notice = "Turn interrupted. Nothing was replayed automatically."
		case agentstore.TurnFailed:
			notice = "Turn failed."
			if e := strings.TrimSpace(turn.Error); e != "" {
				notice += " " + truncateOpenCodeText(e, 300)
			}
		}
		if i == len(turns)-1 && notice != "" {
			for _, m := range history {
				if m.TurnID == turn.ID && m.Role == "user" {
					retry = openCodeHistoryText(m)
				}
			}
		}
		rows = insertAfterTurn(rows, turn.ID, openCodeTranscriptMessage{ID: "turnmeta-" + turn.ID, Role: "turn", Text: openCodeTurnSummary(turn), TurnID: turn.ID, Kind: "turn"})
		if notice == "" {
			continue
		}
		rows = insertAfterTurn(rows, turn.ID, openCodeTranscriptMessage{ID: "notice-" + turn.ID, Role: "system", Text: notice, TurnID: turn.ID, Kind: "notice"})
	}
	return rows, retry, nil
}

// insertAfterTurn places row after the last row of the turn (or at the end).
func insertAfterTurn(rows []openCodeTranscriptMessage, turnID string, row openCodeTranscriptMessage) []openCodeTranscriptMessage {
	insert := len(rows)
	for j := len(rows) - 1; j >= 0; j-- {
		if rows[j].TurnID == turnID {
			insert = j + 1
			break
		}
	}
	rows = append(rows, openCodeTranscriptMessage{})
	copy(rows[insert+1:], rows[insert:])
	rows[insert] = row
	return rows
}

// openCodeTurnSummary is the per-turn provider/model, state, and elapsed line.
func openCodeTurnSummary(t agentstore.Turn) string {
	state := "Running"
	switch t.Status {
	case agentstore.TurnCompleted:
		state = "Completed"
	case agentstore.TurnFailed:
		state = "Failed"
	case agentstore.TurnInterrupted:
		state = "Interrupted"
	}
	return openCodeTurnLine(t.ProviderID, t.ModelID, state, t.StartedAt, t.EndedAt)
}

func openCodeTurnLine(provider, model, state string, started, ended time.Time) string {
	name := strings.Trim(provider+"/"+model, "/")
	if name == "" {
		name = "unknown model"
	}
	line := name + " · " + state
	if !started.IsZero() && !ended.IsZero() && !ended.Before(started) {
		line += " · " + openCodeElapsed(ended.Sub(started))
	}
	return line
}

func openCodeElapsed(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// openCodeSessionModel returns the provider and model a session will use.
func (a *App) openCodeSessionModel(sessionID string) (string, string) {
	for _, s := range a.openCode.allSessions {
		if s.ID == sessionID {
			if s.ProviderID != "" && s.ModelID != "" {
				return s.ProviderID, s.ModelID
			}
			p, m, _ := strings.Cut(s.Model, "/")
			return p, m
		}
	}
	st := openCodeSettingsValue(a.settings.OpenCode)
	return st.ProviderID, st.ModelID
}

func openCodeHistoryText(m agentstore.HistoryMessage) string {
	var b strings.Builder
	for _, p := range m.Parts {
		if p.Kind == agentstore.PartText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func openCodeToolRow(call agentstore.ToolCall, needsInspection bool, at time.Time) openCodeTranscriptMessage {
	// One short line only; the full input and result are shown on click.
	var b strings.Builder
	fmt.Fprintf(&b, "%s [%s]", call.ToolName, call.Status)
	if hint := openCodeToolArgHint(call.Input); hint != "" {
		b.WriteString(" " + hint)
	}
	if call.Result != "" {
		fmt.Fprintf(&b, " · %d\u00a0lines · %s", strings.Count(call.Result, "\n")+1, openCodeByteSize(len(call.Result)))
	}
	// "approved" is the normal case and not worth a word; show only the
	// unusual decisions.
	if call.Approval != "" && call.Approval != agentstore.ApprovalApproved {
		fmt.Fprintf(&b, " · %s", call.Approval)
	}
	row := openCodeTranscriptMessage{ID: call.ID, Role: "tool", Text: b.String(), Detail: openCodeToolDetail(call.Input, call.Result), CreatedAt: at, TurnID: call.TurnID, Kind: "tool"}
	if needsInspection {
		row.Note = "Needs inspection: the outcome is not certain. Check the worktree before trusting it. It will not be retried; a retry needs a new request and fresh approval."
	}
	return row
}

// openCodeToolSectionSep separates the Input and Result sections of a detail.
const openCodeToolSectionSep = "\x00"

const (
	openCodeToolInputLines   = 20
	openCodeToolInputBytes   = 1500
	openCodeToolResultLines  = 30
	openCodeToolResultBytes  = 3000
	openCodeToolLineMaxBytes = 240
)

// openCodeToolDetail is the expanded view of a tool call: the exact input
// (pretty-printed JSON, so the command or path is visible) and a bounded
// preview of the result. A file read or a long listing is never dumped into
// the panel; the preview says how much was left out.
func openCodeToolDetail(input, result string) string {
	var b strings.Builder
	if strings.TrimSpace(input) != "" {
		if len(input) <= 64*1024 {
			var buf bytes.Buffer
			if json.Indent(&buf, []byte(input), "", "  ") == nil {
				input = buf.String()
			}
		}
		b.WriteString("Input:\n" + openCodeClip(input, openCodeToolInputLines, openCodeToolInputBytes))
	}
	if result != "" {
		if b.Len() > 0 {
			b.WriteString(openCodeToolSectionSep)
		}
		b.WriteString("Result:\n" + openCodeClip(result, openCodeToolResultLines, openCodeToolResultBytes))
	}
	return b.String()
}

// openCodeClip keeps at most maxLines lines and maxBytes bytes (each line also
// capped), and appends a note counting what was omitted. It scans only as far
// as it needs to, apart from a final newline count for the note.
func openCodeClip(s string, maxLines, maxBytes int) string {
	var b strings.Builder
	rest, lines := s, 0
	for rest != "" && lines < maxLines && b.Len() < maxBytes {
		line := rest
		if n := strings.IndexByte(rest, '\n'); n >= 0 {
			line, rest = rest[:n], rest[n+1:]
		} else {
			rest = ""
		}
		if len(line) > openCodeToolLineMaxBytes {
			line = truncateOpenCodeText(line, openCodeToolLineMaxBytes)
		}
		if room := maxBytes - b.Len(); len(line) > room {
			line = truncateOpenCodeText(line, room)
		}
		b.WriteString(line + "\n")
		lines++
	}
	if rest == "" {
		return strings.TrimRight(b.String(), "\n")
	}
	more := strings.Count(rest, "\n") + 1
	return fmt.Sprintf("%s\n… %d more lines (%s) not shown", strings.TrimRight(b.String(), "\n"), more, openCodeByteSize(len(rest)))
}

func openCodeByteSize(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d\u00a0B", n)
	}
	return fmt.Sprintf("%.1f\u00a0KB", float64(n)/1024)
}

// openCodeToolArgHint extracts the one argument worth showing (path, pattern,
// command, query) from a tool's JSON input, or "" when none is present.
func openCodeToolArgHint(input string) string {
	var args map[string]any
	if json.Unmarshal([]byte(input), &args) != nil {
		return ""
	}
	for _, key := range []string{"path", "pattern", "query", "command", "url"} {
		if v, ok := args[key].(string); ok && strings.TrimSpace(v) != "" {
			v = strings.Join(strings.Fields(v), " ")
			return truncateOpenCodeText(v, 80)
		}
	}
	return ""
}

func truncateOpenCodeText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

// openCodePanelApprovalFor builds the native approval view for a session.
func openCodePanelApprovalFor(run *openCodeRun) *openCodePanelApproval {
	if run == nil || run.approval == nil {
		return nil
	}
	req := run.approval.req
	view := &openCodePanelApproval{
		CallID: req.CallID, Tool: req.Name, Command: req.Summary,
		Directory: req.WorktreeRoot, Notice: openCodeApprovalNotice,
	}
	if mcptools.IsMCPTool(req.Name) {
		view.Tool, view.Notice = mcpApprovalTitle(req.Name), mcpApprovalNotice
	}
	return view
}

const openCodeDefaultTitle = "New OpenCode session"

// openCodeTitleFromPrompt makes a short chat title from the first line of the
// user's message. It returns "" when there is nothing to name it by.
func openCodeTitleFromPrompt(prompt string) string {
	line := strings.TrimSpace(strings.SplitN(strings.TrimSpace(prompt), "\n", 2)[0])
	if line == "" {
		return ""
	}
	r := []rune(line)
	if len(r) > 60 {
		line = strings.TrimSpace(string(r[:60])) + "…"
	}
	return line
}

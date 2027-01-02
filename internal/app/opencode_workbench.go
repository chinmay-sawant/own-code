package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/agentreview"
	"github.com/chinmay-sawant/own-code/internal/agentstore"
	"github.com/chinmay-sawant/own-code/internal/opencode"
)

const openCodeRequestTimeout = 12 * time.Second

type openCodeOperation uint8

const (
	openCodeOperationNone openCodeOperation = iota
	openCodeOperationCheck
	openCodeOperationSessions
	openCodeOperationCreateSession
	openCodeOperationLoadMessages
	openCodeOperationPrompt
	openCodeOperationInterrupt
	openCodeOperationReview
)

type openCodeRuntime struct {
	consoleClient *opencode.ConsoleClient
	consoleModels []opencode.ConsoleModel
	store         *agentstore.Store
	worktrees     *openCodeWorktreeManager
	worktreesDir  string
	modeMenuOpen  bool
	railDrag      *openCodeRailDrag
	status        string
	connected     bool
	token         uint64
	operation     openCodeOperation
	cancel        context.CancelFunc
	lifeCtx       context.Context
	lifeCancel    context.CancelFunc
	results       chan openCodeReply
	panelOpen     bool
	expandedTools map[string]bool // tool rows the user expanded, by row ID
	// Docked chat chrome (see opencode_model_menu.go).
	registry                   *agent.ProviderRegistry
	backends                   map[string]*openCodeBackendState
	modelMenuTarget            string // "" / "parent" / "subagent"
	inlineModelMenu            string // "" / "parent" / "subagent"
	modelMenuOpen, historyOpen bool
	modelScroll, historyScroll openCodeTranscriptScroll
	modelMenuX, modelMenuY     int
	modelMenuW, modelMenuH     int
	modelMenuDrag              bool
	modelMenuDragAt            int
	modelMenuDragScale         float64
	modelFilter                string // text in the model menu's filter box
	modelSubscription          string // backend the model menu is narrowed to; "" is all
	modelProviderOpen          bool   // the subscription dropdown is showing
	modelProviderBox           [3]int // its left, top and width, under the button
	dockWidth                  int    // base px; 0 = default
	dockDrag                   bool
	dockDragStart              int
	dockDragDx                 float64
	pendingPrompt              string
	heldDraft                  string // composer text to restore after a card question
	panelStatus                string
	sessions                   []opencode.Session
	selectedSessionID          string
	messages                   []openCodeTranscriptMessage
	composer                   openCodeComposer
	reviewable                 bool
	proposals                  []openCodeProposalFile
	// agentProposals holds pending file proposals per session. Proposal metadata
	// and hunk state are restored from the private config sidecar on session load.
	agentProposals map[string][]*openCodeAgentProposal
	// agentReview holds per-hunk accept/reject state per session and file.
	agentReview *agentreview.Registry
	// agentBaseline is what the user had before each session's latest turn
	// (git status, hashes, dirty buffers); agentHunkNotes holds the last
	// refusal per hunk so the diff view can show conflict/ambiguous errors.
	agentBaseline  map[string]*agentreview.Baseline
	agentHunkNotes map[string]string
	// runs holds one run context per local session, keyed by session ID.
	// Cancellation and event routing never cross sessions.
	runs                 map[string]*openCodeRun
	queued               map[string][]openCodeQueued // follow-ups, by session ID
	queueSeq             int
	lastStreamPaint      time.Time
	streamDirty          bool
	retryText            string
	recoveryNote         string
	testProvider         agent.Provider
	testSubagentProvider agent.Provider
	inline               *openCodeInline
	// scroll is the transcript scroll model (follow only while at the end).
	scroll openCodeTranscriptScroll
	// allSessions are the stored rows from every workspace, used for session
	// state labels and the other-workspace list.
	allSessions []agentstore.Session
	// pendingSwitch is a selected session from another workspace awaiting
	// the user's confirmation. renamingID is the session being renamed.
	pendingSwitch *openCodePendingSwitch
	renamingID    string
	pendingSelect string
	// folder is the folder of a multi-root workspace the user gave the agent.
	folder openCodeFolderGrant
}

type openCodePendingSwitch struct {
	SessionID, Title, Root string
}

type openCodeReply struct {
	providerUpdate    *openCodeProviderReply
	run               *openCodeRunEvent
	inline            *openCodeInlineEvent
	token             uint64
	operation         openCodeOperation
	consoleClient     *opencode.ConsoleClient
	consoleModels     []opencode.ConsoleModel
	safeStatus        string
	err               error
	apiKeySaveErr     error
	sessions          []opencode.Session
	selectedSessionID string
	messages          []openCodeTranscriptMessage
	proposalRestore   *openCodeProposalRestore
	panelStatus       string
	inProgress        bool
	reviewable        bool
	proposals         []openCodeProposalFile
	retryText         string
	allSessions       []agentstore.Session
	setAllSessions    bool
	mcpChanged        bool // MCP servers finished starting
}

type openCodeModelRow struct {
	Value   string
	Label   string
	Details string
}

func openCodeModelRows(models []opencode.ConsoleModel) []openCodeModelRow {
	rows := make([]openCodeModelRow, 0, len(models))
	for _, model := range agent.FilterEligible(models) {
		providerID := strings.TrimSpace(model.ProviderID)
		modelID := strings.TrimSpace(model.ID)
		if providerID == "" || modelID == "" {
			continue
		}
		providerName := strings.TrimSpace(model.ProviderName)
		if providerName == "" {
			providerName = providerID
		}
		modelName := strings.TrimSpace(model.Name)
		if modelName == "" {
			modelName = modelID
		}
		details := model.Type
		if model.ContextLimit > 0 {
			details += " · " + strconv.Itoa(model.ContextLimit) + " context"
		}
		if model.OutputLimit > 0 {
			details += " · " + strconv.Itoa(model.OutputLimit) + " output"
		}
		details += " · tools"
		rows = append(rows, openCodeModelRow{
			Value:   providerID + "/" + modelID,
			Label:   providerName + " · " + modelName,
			Details: strings.TrimPrefix(details, " · "),
		})
	}
	return rows
}

func newOpenCodeRuntime() openCodeRuntime {
	lifeCtx, lifeCancel := context.WithCancel(context.Background())
	return openCodeRuntime{
		lifeCtx:    lifeCtx,
		lifeCancel: lifeCancel,
		results:    make(chan openCodeReply, 16),
	}
}

func (a *App) beginOpenCodeOperation(operation openCodeOperation) (uint64, context.Context) {
	a.cancelOpenCodeOperation()
	a.openCode.token++
	a.openCode.operation = operation
	ctx, cancel := context.WithCancel(a.openCode.lifeCtx)
	a.openCode.cancel = cancel
	return a.openCode.token, ctx
}

func (a *App) cancelOpenCodeOperation() {
	if a.openCode.cancel != nil {
		a.openCode.cancel()
		a.openCode.cancel = nil
	}
}

func (a *App) retireOpenCodeConnection() {
	a.cancelOpenCodeOperation()
	a.openCode.token++
	a.openCode.operation = openCodeOperationNone
	a.openCode.consoleClient = nil
	a.openCode.consoleModels = nil
	a.openCode.connected = false
}

const openCodeStreamPaintInterval = 50 * time.Millisecond

func (a *App) receiveOpenCode(ctx context.Context) bool {
	changed := false
	deltaOnly := true
	panelOnly := true
	prevPanel := a.view.OpenCodePanel
	for {
		select {
		case reply := <-a.openCode.results:
			if reply.providerUpdate != nil {
				a.applyProviderUpdate(reply.providerUpdate)
				changed = true
				deltaOnly = false
				panelOnly = false
				a.refresh()
				continue
			}
			if reply.mcpChanged {
				changed, deltaOnly, panelOnly = true, false, false
				a.refresh()
				continue
			}
			if reply.inline != nil {
				if a.handleOpenCodeInlineEvent(reply.inline) {
					changed = true
					deltaOnly = false
				}
				continue
			}
			if reply.run != nil {
				if a.handleOpenCodeRunEvent(reply.run) {
					changed = true
					if reply.run.kind != openCodeRunDelta {
						deltaOnly = false
					}
				}
				continue
			}
			if reply.token != a.openCode.token {
				continue
			}
			deltaOnly = false
			if reply.operation >= openCodeOperationSessions {
				a.receiveOpenCodePanelReply(reply)
				changed = true
				continue
			}
			panelOnly = false
			if reply.err != nil && a.keptOpenCodeCatalog(reply.err) {
				// A failed reload: the catalog already loaded stays in use.
			} else if reply.err != nil {
				a.openCode.connected = false
				a.openCode.consoleClient = nil
				a.openCode.consoleModels = nil
				a.openCode.status = reply.safeStatus
				if a.openCode.status == "" {
					a.openCode.status = openCodeFailureStatus(reply.err)
				}
			} else {
				a.openCode.consoleClient = reply.consoleClient
				a.openCode.consoleModels = append([]opencode.ConsoleModel(nil), reply.consoleModels...)
				a.openCode.connected = reply.consoleClient != nil
				a.openCode.status = reply.safeStatus
				if a.openCode.status == "" {
					if a.openCode.connected {
						a.openCode.status = "Connected to OpenCode Console."
					} else {
						a.openCode.status = "OpenCode Console client is unavailable."
					}
				}
				if reply.apiKeySaveErr != nil {
					a.openCode.status += " The key was not saved; enter it again next time."
				}
			}
			a.openCode.operation = openCodeOperationNone
			a.cancelOpenCodeOperation()
			a.refresh()
			if a.openCode.panelOpen {
				// Saved history loads whether or not the connection worked.
				_ = a.loadOpenCodeSessions()
			}
			changed = true
		default:
			if changed && deltaOnly && panelOnly && len(a.openCode.runs) > 0 {
				if since := time.Since(a.openCode.lastStreamPaint); since < openCodeStreamPaintInterval {
					a.openCode.streamDirty = true
					if a.page != nil {
						a.page.WantFrameIn(openCodeStreamPaintInterval - since)
					}
					return false
				}
			}
			if !changed && a.openCode.streamDirty && time.Since(a.openCode.lastStreamPaint) >= openCodeStreamPaintInterval {
				changed = true
			}
			if changed {
				a.openCode.streamDirty = false
				a.openCode.lastStreamPaint = time.Now()
				if panelOnly {
					nextPanel := a.openCodePanelView()
					a.view.OpenCodePanel = nextPanel
					if a.patchOpenCodePanel(ctx, prevPanel, nextPanel) {
						return true
					}
					a.refresh()
				}
				if err := a.page.Redraw(ctx); err != nil {
					return false
				}
			}
			return changed
		}
	}
}

func (a *App) closeOpenCodeRuntime() {
	if a == nil {
		return
	}
	a.cancelOpenCodeOperation()
	a.cancelAllOpenCodeRuns()
	if a.openCode.lifeCancel != nil {
		a.openCode.lifeCancel()
		a.openCode.lifeCancel = nil
	}
	if a.openCode.store != nil {
		_ = a.openCode.store.Close()
		a.openCode.store = nil
	}
}

func openCodeFailureStatus(err error) string {
	var consoleErr *opencode.ConsoleHTTPError
	if errors.As(err, &consoleErr) {
		switch consoleErr.StatusCode {
		case http.StatusUnauthorized:
			return "OpenCode rejected the Console API key. Check that it is active."
		case http.StatusForbidden:
			return "This API key cannot read the workspace model catalog. Check its Models permission."
		default:
			return fmt.Sprintf("OpenCode Console returned HTTP %d.", consoleErr.StatusCode)
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "OpenCode Console did not respond before the connection timed out."
	}
	return "Could not reach OpenCode Console. Check the network connection and try again."
}

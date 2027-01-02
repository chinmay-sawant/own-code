package app

import (
	"bytes"
	"context"
	"slices"

	"github.com/chinmay-sawant/ownframe"
)

// patchHoverPath updates the statusbar hover path in place via a retained
// element patch on #statusbar, avoiding a full template execution and IDE
// relayout on every pointer transition over explorer rows and tabs. Any patch
// error (including ownframe.ErrPatchRefused) falls back cleanly to a full
// refresh.
func (a *App) patchHoverPath(ctx context.Context, nextPath string) bool {
	prevEmpty := a.view.HoverPath == ""
	var nextEmpty bool
	a.hoverPath = nextPath
	// The path gets only the room the status bar has left for it.
	text := clipPathHead(shortPath(nextPath), a.view.StatusBar.PathRunes)
	nextEmpty = text == ""
	a.view.HoverPath = text

	if a.page == nil {
		return false
	}

	edits := make([]ownframe.ElementEdit, 0, 2)
	edits = append(edits, ownframe.ElementEdit{
		ID:   "sb-hover-path",
		Text: &text,
	})
	if prevEmpty != nextEmpty {
		if nextEmpty {
			edits = append(edits, ownframe.ElementEdit{
				ID:       "sb-hover-path",
				AddClass: "empty",
			})
		} else {
			edits = append(edits, ownframe.ElementEdit{
				ID:          "sb-hover-path",
				RemoveClass: "empty",
			})
		}
	}

	if err := a.page.PatchElement(ctx, "statusbar", edits...); err != nil {
		a.refresh()
		return false
	}

	return true
}

// patchTerminalBody updates #term-body in place when PTY output arrives and
// the surrounding terminal chrome (sessions, scroll controls, note, running
// state) did not change. Returns false when the caller should fall back to
// SetData + RedrawIfChanged.
func (a *App) patchTerminalBody(ctx context.Context, prev, next terminalView) bool {
	if !canPatchTerminalBody(prev, next) || a.page == nil {
		return false
	}

	bodyHTML := renderTerminalBodyHTML(next)
	err := a.page.PatchElement(ctx, "term-body", ownframe.ElementEdit{
		InnerHTML: &bodyHTML,
	})
	return err == nil
}

func canPatchTerminalBody(prev, next terminalView) bool {
	if !prev.Open || !next.Open {
		return false
	}
	if prev.Focus != next.Focus || prev.Running != next.Running ||
		prev.Note != next.Note || prev.Shell != next.Shell ||
		prev.Scroll != next.Scroll || (prev.MaxScroll > 0) != (next.MaxScroll > 0) {
		return false
	}
	if len(prev.Sessions) == 0 || !sameTerminalSessions(prev.Sessions, next.Sessions) {
		return false
	}
	return true
}

func sameTerminalSessions(a, b []terminalTabRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// renderTerminalBodyHTML is the markup inside #term-body, generated from
// {{define "term-body"}} in terminal.html.
func renderTerminalBodyHTML(v terminalView) string {
	var b bytes.Buffer
	b.Grow(len(v.Rows)*96 + 64)
	renderRenderAppBodySub_TermBody(&b, &View{Terminal: v})

	return b.String()
}

// patchOpenCodePanel applies a batched PatchElements update for streaming
// transcript and/or status updates while the OpenCode panel is already open.
// Returns false when structural controls changed or the patch is refused, so
// the caller falls back to a full refresh + Redraw.
func (a *App) patchOpenCodePanel(ctx context.Context, prev, next openCodePanelView) bool {
	if !canPatchOpenCodePanel(prev, next) || a.page == nil {
		return false
	}

	patches := make([]ownframe.ElementPatch, 0, 2)
	if prev.Status != next.Status {
		status := next.Status
		patches = append(patches, ownframe.ElementPatch{
			ID: "opencode-panel-heading",
			Edits: []ownframe.ElementEdit{{
				ID:   "opencode-panel-status",
				Text: &status,
			}},
		})
	}
	if !sameOpenCodeMessages(prev.Messages, next.Messages) {
		transcriptHTML := renderOpenCodeTranscriptHTML(next)
		patches = append(patches, ownframe.ElementPatch{
			ID: openCodeTranscriptInnerID,
			Edits: []ownframe.ElementEdit{{
				InnerHTML: &transcriptHTML,
			}},
		})
	}
	if len(patches) == 0 {
		return true
	}

	return a.page.PatchElements(ctx, patches) == nil
}

func canPatchOpenCodePanel(prev, next openCodePanelView) bool {
	if !prev.Open || !next.Open {
		return false
	}
	if prev.Busy != next.Busy ||
		prev.CanInterrupt != next.CanInterrupt ||
		prev.CanPrompt != next.CanPrompt ||
		prev.WorkspaceAvailable != next.WorkspaceAvailable ||
		prev.Connected != next.Connected ||
		prev.SelectedID != next.SelectedID ||
		!sameOpenCodeComposer(prev, next) ||
		prev.CanReview != next.CanReview ||
		prev.CanReviewChanges != next.CanReviewChanges ||
		prev.CanIsolate != next.CanIsolate ||
		prev.HasActions != next.HasActions ||
		prev.Autopilot != next.Autopilot ||
		prev.ModeMenuOpen != next.ModeMenuOpen ||
		!sameOpenCodeInline(prev.Inline, next.Inline) ||
		!slices.Equal(prev.InlineChips, next.InlineChips) ||
		prev.Running != next.Running ||
		!slices.Equal(prev.Queued, next.Queued) ||
		prev.CanRetry != next.CanRetry ||
		prev.Notice != next.Notice ||
		prev.TranscriptTop != next.TranscriptTop ||
		prev.ProviderName != next.ProviderName ||
		prev.SessionTitle != next.SessionTitle ||
		prev.DockWidth != next.DockWidth ||
		prev.HistoryOpen != next.HistoryOpen ||
		prev.HistoryTop != next.HistoryTop ||
		prev.ModelMenuOpen != next.ModelMenuOpen ||
		prev.ModelMenuTop != next.ModelMenuTop ||
		prev.ModelScroll != next.ModelScroll ||
		prev.TranscriptRail != next.TranscriptRail ||
		prev.HistoryRail != next.HistoryRail ||
		prev.ModelRailLeft != next.ModelRailLeft ||
		prev.ModelRailTop != next.ModelRailTop ||
		prev.ModelTrackH != next.ModelTrackH ||
		prev.ModelThumbTop != next.ModelThumbTop ||
		prev.ModelThumbH != next.ModelThumbH ||
		prev.ModelLabel != next.ModelLabel ||
		prev.ModelState != next.ModelState ||
		prev.ModelNote != next.ModelNote ||
		prev.ModelNoMatch != next.ModelNoMatch ||
		prev.ModelProviderLabel != next.ModelProviderLabel ||
		!slices.Equal(prev.ModelProviderOptions, next.ModelProviderOptions) ||
		prev.ModelReloading != next.ModelReloading ||
		prev.ModelMenuTarget != next.ModelMenuTarget ||
		prev.SubagentEnabled != next.SubagentEnabled ||
		prev.SubagentAuto != next.SubagentAuto ||
		prev.SubagentLabel != next.SubagentLabel ||
		prev.SubagentState != next.SubagentState ||
		!sameOpenCodeModelGroups(prev.ModelGroups, next.ModelGroups) ||
		(prev.PendingSwitch == nil) != (next.PendingSwitch == nil) ||
		len(prev.OtherSessions) != len(next.OtherSessions) ||
		len(prev.Archived) != len(next.Archived) ||
		!sameOpenCodeWaiting(prev.Waiting, next.Waiting) ||
		!sameOpenCodeApproval(prev.Approval, next.Approval) {
		return false
	}
	return sameOpenCodeSessions(prev.Sessions, next.Sessions) &&
		sameOpenCodeProposals(prev.Proposals, next.Proposals) &&
		sameOpenCodeAgentProposals(prev.AgentProposals, next.AgentProposals)
}

func sameOpenCodeApproval(a, b *openCodePanelApproval) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameOpenCodeSessions(a, b []openCodePanelSessionRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameOpenCodeMessages(a, b []openCodePanelMessageRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameOpenCodeAgentProposals(a, b []openCodePanelAgentProposalRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameOpenCodeProposals(a, b []openCodePanelProposalRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// renderOpenCodeTranscriptHTML is the markup inside #opencode-transcript-inner,
// generated from {{define "opencode-transcript"}} in opencode_panel.html.
func renderOpenCodeTranscriptHTML(v openCodePanelView) string {
	var b bytes.Buffer
	renderRenderAppBodySub_OpencodeTranscript(&b, &View{OpenCodePanel: v})

	return b.String()
}

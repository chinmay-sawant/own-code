package app

import (
	"context"
	"math"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/agentstore"
	"github.com/chinmay-sawant/ownframe"
)

// Right-docked chat chrome: the per-session model dropdown, the session
// history dropdown, and the dock width. Both dropdowns own their scroll
// offset because the engine has no input path for inner overflow boxes.
const (
	openCodeDockDefault   = 400 // base px, scaled by UI zoom
	openCodeDockMin       = 280
	openCodeDockSavedMax  = 4000 // sanity bound for a persisted width
	openCodeDockFloor     = 240  // never narrower, even in a tiny window
	openCodeMenuWheelStep = 40

	openCodeModelMenuID        = "opencode-model-menu"
	openCodeModelMenuInnerID   = "opencode-model-menu-inner"
	openCodeModelRailID        = "opencode-model-rail"
	openCodeModelThumbID       = "opencode-model-thumb"
	openCodeModelThumbMin      = 18
	openCodeModelRailPad       = 3
	openCodeModelRailW         = 8
	openCodeHistoryMenuID      = "opencode-history-menu"
	openCodeHistoryMenuInnerID = "opencode-history-menu-inner"
	openCodeDockGripID         = "opencode-dock-resize"
	openCodeDockGripW          = 6 // base px; mirrors the .drawer-resize width
)

// Model states shown instead of a model name.
const (
	openCodeModelOK          = ""
	openCodeModelMissingKey  = "missing-key"
	openCodeModelNoModels    = "no-models"
	openCodeModelNone        = "none"
	openCodeModelUnavailable = "unavailable"
)

type openCodeModelItem struct {
	Key    string
	Name   string
	Active bool
}

type openCodeModelGroupRow struct {
	Name   string
	Models []openCodeModelItem
}

// openCodeBackend is the registered provider serving agent runs. The registry
// is the only place a backend is named; the UI reads DisplayName from it.
func (a *App) openCodeBackend() agent.ProviderDescriptor {
	if a.openCode.registry == nil {
		a.openCode.registry = agent.NewProviderRegistry()
	}
	d, _ := a.openCode.registry.Default()
	return d
}

// openCodeSelectedModel is the model the composer will use: the selected
// session's own model, else the remembered default.
func (a *App) openCodeSelectedModel() (providerID, modelID string) {
	if id := a.openCode.selectedSessionID; id != "" {
		for _, s := range a.openCode.allSessions {
			if s.ID != id {
				continue
			}
			p, m := s.ProviderID, s.ModelID
			if p == "" || m == "" {
				p, m, _ = strings.Cut(s.Model, "/")
			}
			if p != "" && m != "" {
				return p, m
			}
			break
		}
	}
	return a.effectiveParentModel()
}

// fillOpenCodeChrome fills the dock, model, and history view fields.
func (a *App) fillOpenCodeChrome(v *openCodePanelView) {
	backend := a.openCodeBackend()
	v.ProviderName = backend.DisplayName
	v.DockWidth = a.agentDockWidth()
	v.Open = v.Open && v.DockWidth > 0
	v.HistoryOpen = a.openCode.historyOpen
	v.HistoryTop = -a.openCode.historyScroll.offset()
	v.ModelMenuOpen = a.openCode.modelMenuOpen
	v.ModelMenuTarget = a.openCode.modelMenuTarget
	if v.ModelMenuTarget == "" {
		v.ModelMenuTarget = "parent"
	}
	v.ModelMenuTop = -a.openCode.modelScroll.offset()
	a.fillOpenCodeModelRail(v)
	v.TranscriptRail = a.openCodeRail(&a.openCode.scroll, openCodeTranscriptViewportID, a.openCode.panelOpen)
	v.HistoryRail = a.openCodeRail(&a.openCode.historyScroll, openCodeHistoryMenuID, a.openCode.historyOpen)
	v.SessionTitle = "New chat"
	for _, s := range v.Sessions {
		if s.Active {
			v.SessionTitle = s.Title
		}
	}

	curP, curM := a.openCodeSelectedModel()
	subP, subM, subAuto, subOn := a.effectiveSubagentModel()
	v.SubagentEnabled = subOn
	v.SubagentAuto = subAuto
	pickingSub := v.ModelMenuOpen && v.ModelMenuTarget == "subagent"
	if a.anyOpenCodeConnected() {
		for _, g := range agent.GroupEligible(backend.ID, a.allOpenCodeModels()) {
			row := openCodeModelGroupRow{Name: g.ProviderName}
			for _, m := range g.Models {
				parentActive := m.ProviderID == curP && m.ModelID == curM
				subActive := subOn && !subAuto && m.ProviderID == subP && m.ModelID == subM
				active := parentActive
				if pickingSub {
					active = subActive
				}
				row.Models = append(row.Models, openCodeModelItem{Key: m.Key(), Name: m.Name, Active: active})
				if parentActive {
					v.ModelLabel = m.Name
				}
				if subOn && m.ProviderID == subP && m.ModelID == subM {
					v.SubagentLabel = m.Name
				}
			}
			v.ModelGroups = append(v.ModelGroups, row)
		}
	}
	switch {
	case !a.anyOpenCodeConnected():
		v.ModelState, v.ModelLabel = openCodeModelMissingKey, "No API key"
		v.ModelNote = "Add " + withArticle(backend.DisplayName) + " key in Settings to choose a model."
	case len(v.ModelGroups) == 0:
		v.ModelState, v.ModelLabel = openCodeModelNoModels, "No available model"
		v.ModelNote = "The catalog has no chat model with tool support for this key."
	case curP == "" || curM == "":
		v.ModelState, v.ModelLabel = openCodeModelNone, "Select a model"
	case v.ModelLabel == "":
		v.ModelState, v.ModelLabel = openCodeModelUnavailable, curM+" (unavailable)"
		v.ModelNote = "This model is no longer in the catalog. Pick another."
	}
	switch {
	case !subOn:
		v.SubagentLabel = "Off"
	case subAuto && v.SubagentLabel != "":
		v.SubagentLabel = "Auto · " + v.SubagentLabel
	case subAuto:
		v.SubagentLabel = "Auto (Ember 1.1)"
	case v.SubagentLabel == "" && subM != "":
		v.SubagentState = openCodeModelUnavailable
		v.SubagentLabel = subM + " (unavailable)"
	}
	// Filtering comes last: the labels and states above describe the whole list.
	if v.ModelMenuOpen {
		all := len(v.ModelGroups)
		v.ModelGroups, v.ModelProviderLabel = a.filterOpenCodeModelSubscription(v.ModelGroups)
		v.ModelGroups = filterOpenCodeModelGroups(v.ModelGroups, a.openCode.modelFilter)
		v.ModelNoMatch = all > 0 && len(v.ModelGroups) == 0
		v.ModelReloading = a.openCodeModelsReloading()
		v.ModelProviderOptions = a.openCodeProviderOptions()
		box := a.openCode.modelProviderBox
		v.ModelProviderLeft, v.ModelProviderTop, v.ModelProviderWidth = box[0], box[1], box[2]
	}
}

func sameOpenCodeModelGroups(a, b []openCodeModelGroupRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || len(a[i].Models) != len(b[i].Models) {
			return false
		}
		for j := range a[i].Models {
			if a[i].Models[j] != b[i].Models[j] {
				return false
			}
		}
	}
	return true
}

// dismissOpenCodeDropdowns closes the history and model dropdowns when a click
// lands outside them. Their own toggles, rows, and anything geometrically
// inside an open menu are left to the normal action handlers.
func (a *App) dismissOpenCodeDropdowns(box ownframe.Box) {
	if a == nil || a.page == nil {
		return
	}
	// The approval-mode choices close on any click that is not on them.
	if a.openCode.modeMenuOpen && !strings.HasPrefix(box.Action, "opencode-panel-mode-") {
		a.openCode.modeMenuOpen = false
		a.refresh()
	}
	if a.openCode.modelProviderOpen && box.ID != "opencode-provider-menu" && !strings.HasPrefix(box.Action, openCodeModelProviderAction) {
		a.openCode.modelProviderOpen = false
		a.refresh()
	}
	if !a.openCode.historyOpen && !a.openCode.modelMenuOpen {
		return
	}
	if box.ID == openCodeModelRailID || box.ID == openCodeModelThumbID ||
		box.ID == openCodeModelFilterID || box.ID == "opencode-model-tools" ||
		strings.HasPrefix(box.Action, "opencode-panel-model-") || strings.HasPrefix(box.Action, "opencode-panel-subagent-") ||
		strings.HasPrefix(box.Action, "opencode-panel-history-") || strings.HasPrefix(box.Action, "opencode-session-pick:") {
		return
	}
	cx, cy := box.X+box.W/2, box.Y+box.H/2
	for _, m := range []struct {
		open bool
		id   string
	}{{a.openCode.modelMenuOpen, openCodeModelMenuID}, {a.openCode.historyOpen, openCodeHistoryMenuID}} {
		if !m.open {
			continue
		}
		if vp, ok := findBoxID(a.page.Boxes(), m.id); ok && cx >= vp.X && cx <= vp.X+vp.W && cy >= vp.Y && cy <= vp.Y+vp.H {
			return
		}
	}
	a.openCode.historyOpen, a.openCode.modelMenuOpen = false, false
	a.refresh()
}

// openCodeChromeAction handles the model and history dropdown actions.
func (a *App) openCodeChromeAction(action string) error {
	switch {
	case action == "opencode-panel-model-toggle":
		if a.openCode.modelMenuOpen && a.openCode.modelMenuTarget != "subagent" {
			a.openCode.modelMenuOpen = false
		} else {
			a.openCode.modelMenuOpen = true
			a.openCode.modelMenuTarget = "parent"
		}
		a.openCode.historyOpen = false
		a.openCode.modelScroll = openCodeTranscriptScroll{detached: true}
		a.openCode.modelMenuDrag = false
		a.openCode.modelMenuX, a.openCode.modelMenuY, a.openCode.modelMenuW, a.openCode.modelMenuH = 0, 0, 0, 0
		a.focusOpenCodeModelFilter()
		a.refresh()
		return nil
	case action == "opencode-panel-subagent-toggle":
		if a.openCode.modelMenuOpen && a.openCode.modelMenuTarget == "subagent" {
			a.openCode.modelMenuOpen = false
		} else {
			a.openCode.modelMenuOpen = true
			a.openCode.modelMenuTarget = "subagent"
		}
		a.openCode.historyOpen = false
		a.openCode.modelScroll = openCodeTranscriptScroll{detached: true}
		a.openCode.modelMenuDrag = false
		a.openCode.modelMenuX, a.openCode.modelMenuY, a.openCode.modelMenuW, a.openCode.modelMenuH = 0, 0, 0, 0
		a.focusOpenCodeModelFilter()
		a.refresh()
		return nil
	case action == openCodeModelProviderAction:
		a.toggleOpenCodeModelProvider()
		return nil
	case strings.HasPrefix(action, openCodeModelProviderAction+":"):
		a.pickOpenCodeModelSubscription(strings.TrimPrefix(action, openCodeModelProviderAction+":"))
		return nil
	case action == "opencode-panel-model-refresh":
		a.reloadOpenCodeModels()
		return nil
	case action == "opencode-panel-history-toggle":
		a.openCode.historyOpen = !a.openCode.historyOpen
		a.openCode.modelMenuOpen = false
		a.openCode.historyScroll = openCodeTranscriptScroll{detached: true}
		a.refresh()
		return nil
	case strings.HasPrefix(action, "opencode-panel-model-pick:"):
		return a.pickOpenCodeModel(strings.TrimPrefix(action, "opencode-panel-model-pick:"))
	case strings.HasPrefix(action, "opencode-panel-subagent-pick:"):
		return a.pickOpenCodeSubagentModel(strings.TrimPrefix(action, "opencode-panel-subagent-pick:"))
	}
	return nil
}

// pickOpenCodeSubagentModel updates the subagent model setting ("auto" = Ember 1.1
// default, "off" = disable subagents, or "provider/model" from the connected catalog).
func (a *App) pickOpenCodeSubagentModel(choice string) error {
	st := openCodeSettingsValue(a.settings.OpenCode)
	switch strings.TrimSpace(choice) {
	case "", "auto":
		st.SubagentsDisabled = false
		st.SubagentProviderID = ""
		st.SubagentModelID = ""
		a.openCode.panelStatus = "Subagent: Auto (Ember 1.1)"
	case "off":
		st.SubagentsDisabled = true
		a.openCode.panelStatus = "Subagents disabled."
	default:
		providerID, modelID, ok := a.findOpenCodeModel(choice)
		if !ok {
			a.openCode.panelStatus = "That subagent model is not available in the current catalog."
			a.refresh()
			return nil
		}
		st.SubagentsDisabled = false
		st.SubagentProviderID = providerID
		st.SubagentModelID = modelID
		a.openCode.panelStatus = "Subagent: " + a.openCodeModelDisplayName(providerID, modelID)
	}
	a.settings.OpenCode = &st
	a.persistSettings()
	a.openCode.modelMenuOpen = false
	a.openCode.modelMenuDrag = false
	a.refresh()
	return nil
}

// fillInlineCardModels populates the floating inline card's parent and subagent
// model pills and optional compact picker list.
func (a *App) fillInlineCardModels(card *inlineCard) {
	if card == nil || !card.Show {
		return
	}
	curP, curM := a.openCodeSelectedModel()
	subP, subM, subAuto, subOn := a.effectiveSubagentModel()
	card.SubagentEnabled = subOn
	card.SubagentAuto = subAuto
	card.ModelMenu = a.openCode.inlineModelMenu
	if !a.anyOpenCodeConnected() {
		card.ParentLabel = "Connect in Settings"
		if subOn {
			card.SubagentLabel = "Auto (Ember 1.1)"
		} else {
			card.SubagentLabel = "Off"
		}
		return
	}
	if curP != "" && curM != "" {
		card.ParentLabel = a.openCodeModelDisplayName(curP, curM)
	} else if m, ok := agent.PreferredDefaultModel(a.allOpenCodeModels()); ok {
		card.ParentLabel = a.openCodeModelDisplayName(m.ProviderID, m.ID)
	} else {
		card.ParentLabel = "Select model"
	}
	switch {
	case !subOn:
		card.SubagentLabel = "Off"
	case subAuto && subM != "":
		card.SubagentLabel = "Auto · " + a.openCodeModelDisplayName(subP, subM)
	case subAuto:
		card.SubagentLabel = "Auto (Ember 1.1)"
	default:
		card.SubagentLabel = a.openCodeModelDisplayName(subP, subM)
	}
	if card.ModelMenu == "" {
		return
	}
	pickingSub := card.ModelMenu == "subagent"
	backend := a.openCodeBackend()
	for _, g := range agent.GroupEligible(backend.ID, a.allOpenCodeModels()) {
		row := openCodeModelGroupRow{Name: g.ProviderName}
		for _, m := range g.Models {
			active := m.ProviderID == curP && m.ModelID == curM
			if pickingSub {
				active = subOn && !subAuto && m.ProviderID == subP && m.ModelID == subM
			}
			row.Models = append(row.Models, openCodeModelItem{Key: m.Key(), Name: m.Name, Active: active})
		}
		card.ModelGroups = append(card.ModelGroups, row)
	}
}

// pickOpenCodeModel validates the choice against the live catalog at selection
// time, stores it on the selected session, and remembers it as the default for
// new sessions. Request time still re-validates (resolveOpenCodeSessionModel).
func (a *App) pickOpenCodeModel(key string) error {
	sid := a.openCode.selectedSessionID
	if sid != "" && a.openCodeRunFor(sid) != nil {
		a.openCode.panelStatus = "Stop the running turn before changing the model."
		a.refresh()
		return nil
	}
	providerID, modelID, ok := a.findOpenCodeModel(key)
	modelName := modelID
	if ok {
		for _, m := range a.allOpenCodeModels() {
			if m.ProviderID == providerID && m.ID == modelID {
				var err error
				if desc, found := a.openCodeBackendRegistry().DescriptorForModel(m); found {
					_, err = desc.Resolve(m)
				} else {
					_, err = agent.ResolveModel(m)
				}
				ok = err == nil
				if n := strings.TrimSpace(m.Name); n != "" {
					modelName = n
				}
				break
			}
		}
	}
	if !ok {
		a.openCode.panelStatus = "That model is not available in the current catalog. Pick another."
		a.refresh()
		return nil
	}
	st := openCodeSettingsValue(a.settings.OpenCode)
	st.ProviderID, st.ModelID = providerID, modelID
	a.settings.OpenCode = &st
	a.persistSettings()
	a.openCode.modelMenuOpen = false
	a.openCode.modelMenuDrag = false
	a.openCode.panelStatus = "Model: " + modelName
	if sid != "" {
		a.storeOpenCodeSessionModel(sid, providerID, modelID)
	}
	a.refresh()
	return nil
}

// storeOpenCodeSessionModel persists provider_id/model_id for one session. It
// is a single local SQLite row update.
func (a *App) storeOpenCodeSessionModel(sessionID, providerID, modelID string) {
	if a.ensureOpenCodeStore() != nil || a.openCode.store == nil {
		a.openCode.panelStatus = "Model chosen, but local history is unavailable so it was not saved to the session."
		return
	}
	for i, s := range a.openCode.allSessions {
		if s.ID != sessionID {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		updated, err := a.openCode.store.UpdateSessionMetadata(ctx, agentstore.Session{
			ID: s.ID, WorkspaceRoot: s.WorkspaceRoot,
			ProviderID: providerID, ModelID: modelID, Model: providerID + "/" + modelID,
		})
		if err != nil {
			a.openCode.panelStatus = "Model chosen, but it could not be saved to the session."
			return
		}
		a.openCode.allSessions[i] = updated
		return
	}
}

// --- dock geometry -----------------------------------------------------------

// agentDockWidth is the docked chat width in page pixels (0 when closed, or
// when the window has no room for it).
func (a *App) agentDockWidth() int {
	if a == nil || !a.openCode.panelOpen {
		return 0
	}
	return a.columns().Chat
}

// agentDockBase is the chosen dock width at 100 percent.
func (a *App) agentDockBase() int {
	base := a.openCode.dockWidth
	if base <= 0 && a.settings.OpenCode != nil {
		base = a.settings.OpenCode.DockWidth
	}
	if base <= 0 {
		base = openCodeDockDefault
	}
	return base
}

// agentDockMax leaves the editor its minimum width beside the dock.
func (a *App) agentDockMax() int {
	pageW := a.pageWidth() - a.detailsPx()
	return max(pageW-a.windowControlLeftPx()-a.zx(paneMinWidth), a.zx(openCodeDockFloor))
}

func (a *App) startOpenCodeDockDrag() {
	a.openCode.dockDrag = true
	a.openCode.dockDragStart = int(math.Round(float64(a.agentDockWidth()) / a.uiZoom()))
	a.openCode.dockDragDx = 0
}

// moveOpenCodeDockDrag widens the dock as the grip moves left. It reports
// whether the painted width changed, so a clamped drag does not rebuild the view.
func (a *App) moveOpenCodeDockDrag(dx float64) bool {
	before := a.agentDockWidth()
	chosen := a.openCode.dockWidth
	a.openCode.dockDragDx += dx
	maxBase := max(openCodeDockFloor, int(float64(a.agentDockMax())/a.uiZoom()))
	w := a.openCode.dockDragStart - int(math.Round(a.openCode.dockDragDx/a.uiZoom()))
	a.openCode.dockWidth = max(openCodeDockMin, min(w, maxBase))
	if a.agentDockWidth() == before {
		// Nothing moved on screen: keep the chosen width, which a small
		// window may be showing clamped.
		a.openCode.dockWidth = chosen
		return false
	}
	return true
}

// --- dropdown scrolling ------------------------------------------------------

func (a *App) fillOpenCodeModelRail(v *openCodePanelView) {
	if !v.ModelMenuOpen {
		return
	}
	viewH, contentH := a.openCode.modelScroll.viewH, a.openCode.modelScroll.contentH
	maxOffset := a.openCode.modelScroll.maxTop()
	if contentH <= viewH || viewH <= 0 || maxOffset <= 0 || a.openCode.modelMenuW <= 0 {
		return
	}
	pad := a.zx(openCodeModelRailPad)
	track := viewH - 2*pad
	if track <= 0 {
		return
	}
	thumb := track * viewH / contentH
	if minT := a.zx(openCodeModelThumbMin); thumb < minT {
		thumb = minT
	}
	if thumb > track {
		thumb = track
	}
	top := 0
	if room := track - thumb; room > 0 {
		top = a.openCode.modelScroll.offset() * room / maxOffset
	}
	sx, sy := 0, 0
	if a.page != nil {
		sx, sy = a.page.Scroll().ScrollOffset()
	}
	railW := a.zx(openCodeModelRailW)
	v.ModelScroll = true
	v.ModelRailLeft = a.openCode.modelMenuX - sx + a.openCode.modelMenuW - railW - pad
	v.ModelRailTop = a.openCode.modelMenuY - sy + pad
	v.ModelTrackH = track
	v.ModelThumbTop = top
	v.ModelThumbH = thumb
}

func (a *App) startOpenCodeModelThumbDrag() bool {
	if !a.openCode.panelOpen || !a.openCode.modelMenuOpen || !a.view.OpenCodePanel.ModelScroll {
		return false
	}
	a.openCodeMenuMetrics()
	maxOffset := a.openCode.modelScroll.maxTop()
	travel := a.view.OpenCodePanel.ModelTrackH - a.view.OpenCodePanel.ModelThumbH
	if maxOffset <= 0 || travel <= 0 {
		return false
	}
	a.openCode.modelMenuDrag = true
	a.openCode.modelMenuDragAt = a.openCode.modelScroll.offset()
	a.openCode.modelMenuDragScale = float64(maxOffset) / float64(travel)
	return true
}

func (a *App) moveOpenCodeModelThumbDrag(dy float64) bool {
	maxOffset := a.openCode.modelScroll.maxTop()
	next := min(max(a.openCode.modelMenuDragAt+int(dy*a.openCode.modelMenuDragScale+roundHalf), 0), maxOffset)
	if next == a.openCode.modelScroll.offset() {
		return false
	}
	a.openCode.modelScroll.top = next
	a.openCode.modelScroll.detached = true
	return true
}

func (a *App) openCodeMenuMetrics() bool {
	if !a.openCode.modelMenuOpen && !a.openCode.historyOpen {
		return false
	}
	changed := false
	if a.openCode.modelMenuOpen {
		if vp, ok := a.page.BoxByID(openCodeModelMenuID); ok {
			if inner, ok := a.page.BoxByID(openCodeModelMenuInnerID); ok {
				changed = a.openCode.modelScroll.measure(int(vp.H), int(inner.H)) || changed
			}
			x, y, w, h := int(vp.X), int(vp.Y), int(vp.W), int(vp.H)
			if x != a.openCode.modelMenuX || y != a.openCode.modelMenuY || w != a.openCode.modelMenuW || h != a.openCode.modelMenuH {
				a.openCode.modelMenuX, a.openCode.modelMenuY, a.openCode.modelMenuW, a.openCode.modelMenuH = x, y, w, h
				changed = true
			}
		}
	}
	if a.openCode.historyOpen {
		if vp, ok := a.page.BoxByID(openCodeHistoryMenuID); ok {
			if inner, ok := a.page.BoxByID(openCodeHistoryMenuInnerID); ok {
				changed = a.openCode.historyScroll.measure(int(vp.H), int(inner.H)) || changed
			}
			if a.openCode.historyScroll.place(int(vp.X), int(vp.Y), int(vp.W)) {
				changed = true
			}
		}
	}
	return changed
}

// openCodeMenuWheel scrolls an open dropdown when the wheel lands on it.
func (a *App) openCodeMenuWheel(x, y, dy float64) bool {
	type menu struct {
		open bool
		id   string
		s    *openCodeTranscriptScroll
	}
	for _, m := range []menu{
		{a.openCode.modelMenuOpen, openCodeModelMenuID, &a.openCode.modelScroll},
		{a.openCode.historyOpen, openCodeHistoryMenuID, &a.openCode.historyScroll},
	} {
		if !m.open {
			continue
		}
		vp, ok := findBoxID(a.page.Boxes(), m.id)
		if !ok || x < vp.X || x > vp.X+vp.W || y < vp.Y || y > vp.Y+vp.H {
			continue
		}
		a.openCodeMenuMetrics()
		m.s.by(int(-dy * float64(a.zx(openCodeMenuWheelStep))))
		a.refresh()
		return true
	}
	return false
}

// persistOpenCodeDockWidth stores the dragged width in the existing settings.
func (a *App) persistOpenCodeDockWidth() {
	if a.openCode.dockWidth <= 0 {
		return
	}
	st := openCodeSettingsValue(a.settings.OpenCode)
	st.DockWidth = a.openCode.dockWidth
	a.settings.OpenCode = st.sanitize()
	a.persistSettings()
}

// --- transcript and history scrollbars --------------------------------------

const (
	openCodeTranscriptRailID  = "opencode-transcript-rail"
	openCodeTranscriptThumbID = "opencode-transcript-thumb"
	openCodeHistoryRailID     = "opencode-history-rail"
	openCodeHistoryThumbID    = "opencode-history-thumb"
)

// openCodeRailView places one scrollbar: a fixed 8px rail over the right edge
// of a viewport with a thumb sized to the visible fraction.
type openCodeRailView struct {
	Show              bool
	Left, Top, TrackH int
	ThumbTop, ThumbH  int
}

// openCodeRail computes the rail for a scrolled viewport. It shows only when
// the content is taller than the viewport.
func (a *App) openCodeRail(sc *openCodeTranscriptScroll, viewportID string, open bool) openCodeRailView {
	if !open || a.page == nil {
		return openCodeRailView{}
	}
	viewH, contentH, maxOffset := sc.viewH, sc.contentH, sc.maxTop()
	if contentH <= viewH || viewH <= 0 || maxOffset <= 0 {
		return openCodeRailView{}
	}
	vp, ok := a.page.BoxByID(viewportID)
	if !ok {
		return openCodeRailView{}
	}
	pad := a.zx(openCodeModelRailPad)
	track := viewH - 2*pad
	if track <= 0 {
		return openCodeRailView{}
	}
	thumb := min(max(track*viewH/contentH, a.zx(openCodeModelThumbMin)), track)
	top := 0
	if room := track - thumb; room > 0 {
		top = sc.offset() * room / maxOffset
	}
	sx, sy := a.page.Scroll().ScrollOffset()
	railW := a.zx(openCodeModelRailW)
	return openCodeRailView{
		Show: true, Left: int(vp.X) - sx + int(vp.W) - railW - pad, Top: int(vp.Y) - sy + pad,
		TrackH: track, ThumbTop: top, ThumbH: thumb,
	}
}

type openCodeRailDrag struct {
	sc    *openCodeTranscriptScroll
	at    int
	scale float64
}

func (a *App) railFor(boxID string) (*openCodeTranscriptScroll, openCodeRailView, bool) {
	switch boxID {
	case openCodeTranscriptRailID, openCodeTranscriptThumbID:
		return &a.openCode.scroll, a.view.OpenCodePanel.TranscriptRail, a.openCode.panelOpen
	case openCodeHistoryRailID, openCodeHistoryThumbID:
		return &a.openCode.historyScroll, a.view.OpenCodePanel.HistoryRail, a.openCode.historyOpen
	}
	return nil, openCodeRailView{}, false
}

// startOpenCodeRailDrag begins dragging a transcript or history thumb. It
// reports false for any other box.
func (a *App) startOpenCodeRailDrag(boxID string) bool {
	sc, rail, open := a.railFor(boxID)
	if sc == nil || !open || !rail.Show {
		return false
	}
	a.updateOpenCodeTranscriptMetrics()
	maxOffset, travel := sc.maxTop(), rail.TrackH-rail.ThumbH
	if maxOffset <= 0 || travel <= 0 {
		return false
	}
	a.openCode.railDrag = &openCodeRailDrag{sc: sc, at: sc.offset(), scale: float64(maxOffset) / float64(travel)}
	return true
}

func (a *App) moveOpenCodeRailDrag(dy float64) bool {
	d := a.openCode.railDrag
	if d == nil {
		return false
	}
	maxOffset := d.sc.maxTop()
	next := min(max(d.at+int(dy*d.scale+roundHalf), 0), maxOffset)
	if next == d.sc.offset() {
		return false
	}
	d.sc.top = next
	d.sc.detached = next < maxOffset
	return true
}

// withArticle prefixes "a" or "an" to a provider's display name.
func withArticle(name string) string {
	if name != "" && strings.ContainsRune("AEIOUaeiou", rune(name[0])) {
		return "an " + name
	}

	return "a " + name
}

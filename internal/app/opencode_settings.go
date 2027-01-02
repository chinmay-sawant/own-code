package app

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/mcp"
	"github.com/chinmay-sawant/own-code/internal/opencode"
	"github.com/chinmay-sawant/own-code/internal/secretstore"
	"github.com/chinmay-sawant/own-code/internal/subagent"
)

// opencodeSettings contains selected non-secret provider/model identifiers.
// The Console API key is stored separately from application settings.
type opencodeSettings struct {
	ProviderID string `json:"providerId,omitempty"`
	ModelID    string `json:"modelId,omitempty"`
	// DockWidth is the agent dock's base width in px (0 = default).
	DockWidth int `json:"dockWidth,omitempty"`
	// ManualApprovals turns autopilot off. Autopilot is the default: tool calls
	// run without prompts, shell commands are screened and sandboxed.
	ManualApprovals bool `json:"manualApprovals,omitempty"`
	// BypassApprovals also runs MCP tools without asking. The shell stays
	// screened and sandboxed. It has no effect with ManualApprovals.
	BypassApprovals bool `json:"bypassApprovals,omitempty"`
	// PanelStartHidden keeps the chat sidebar closed at launch. The default is
	// to open it, so a zero value means "open at startup".
	PanelStartHidden bool `json:"panelStartHidden,omitempty"`
	// MaxSteps caps steps per parent turn (0 = default 1000, -1 = unlimited).
	MaxSteps int `json:"maxSteps,omitempty"`
	// Subagent orchestration settings.
	SubagentsDisabled     bool   `json:"subagentsDisabled,omitempty"`
	SubagentProviderID    string `json:"subagentProviderId,omitempty"`
	SubagentModelID       string `json:"subagentModelId,omitempty"`
	ExploreProviderID     string `json:"exploreProviderId,omitempty"`
	ExploreModelID        string `json:"exploreModelId,omitempty"`
	SubagentMaxConcurrent int    `json:"subagentMaxConcurrent,omitempty"`
	// SubagentMaxSteps caps steps per subagent (0 = default 1000, -1 = unlimited).
	SubagentMaxSteps int `json:"subagentMaxSteps,omitempty"`
	// MCPServers are the Model Context Protocol servers the user added.
	// MCPDefaults names the default servers already added once, so that one the
	// user removed does not come back.
	MCPDefaults []string           `json:"mcpDefaults,omitempty"`
	MCPServers  []mcp.ServerConfig `json:"mcpServers,omitempty"`
}

// stepLimitPresets are the stepper values offered in Settings (ending with
// Unlimited = -1). Users may still put any positive integer in settings.json.
var stepLimitPresets = []int{50, 100, 200, 300, 500, 1000, 2000, 5000, agent.UnlimitedSteps}

func sanitizeStepLimit(v int) int {
	if v < agent.UnlimitedSteps {
		return agent.UnlimitedSteps
	}
	return v
}

func formatStepLimitLabel(v, def int) string {
	if v < 0 {
		return "Unlimited"
	}
	if v == 0 {
		v = def
	}
	return strconv.Itoa(v)
}

func stepLimitAdjust(cur, def, dir int) int {
	if cur == 0 {
		cur = def
	}
	if cur < 0 {
		if dir < 0 {
			return stepLimitPresets[len(stepLimitPresets)-2]
		}
		return agent.UnlimitedSteps
	}
	if dir > 0 {
		for _, p := range stepLimitPresets {
			if p < 0 || p > cur {
				return p
			}
		}
		return agent.UnlimitedSteps
	}
	for i := len(stepLimitPresets) - 1; i >= 0; i-- {
		p := stepLimitPresets[i]
		if p > 0 && p < cur {
			return p
		}
	}
	return stepLimitPresets[0]
}

func defaultOpenCodeSettings() opencodeSettings { return opencodeSettings{} }

func (s *opencodeSettings) sanitize() *opencodeSettings {
	if s == nil {
		return nil
	}
	out := *s
	trimField := func(v string) string {
		v = strings.TrimSpace(v)
		if len(v) > maxFieldLen {
			return ""
		}
		return v
	}
	out.ProviderID = trimField(out.ProviderID)
	out.ModelID = trimField(out.ModelID)
	out.SubagentProviderID = trimField(out.SubagentProviderID)
	out.SubagentModelID = trimField(out.SubagentModelID)
	out.ExploreProviderID = trimField(out.ExploreProviderID)
	out.ExploreModelID = trimField(out.ExploreModelID)
	if out.DockWidth < openCodeDockMin || out.DockWidth > openCodeDockSavedMax {
		out.DockWidth = 0
	}
	if out.SubagentMaxConcurrent < 0 {
		out.SubagentMaxConcurrent = 0
	} else if out.SubagentMaxConcurrent > 0 {
		if out.SubagentMaxConcurrent < subagent.MinMaxConcurrent {
			out.SubagentMaxConcurrent = subagent.MinMaxConcurrent
		} else if out.SubagentMaxConcurrent > subagent.MaxMaxConcurrent {
			out.SubagentMaxConcurrent = subagent.MaxMaxConcurrent
		}
	}
	out.MaxSteps = sanitizeStepLimit(out.MaxSteps)
	out.SubagentMaxSteps = sanitizeStepLimit(out.SubagentMaxSteps)
	out.MCPServers = mcpSanitize(out.MCPServers)
	return &out
}

func openCodeSettingsValue(s *opencodeSettings) opencodeSettings {
	if s == nil {
		return defaultOpenCodeSettings()
	}
	clean := s.sanitize()
	if clean == nil {
		return defaultOpenCodeSettings()
	}
	return *clean
}

func (a *App) openCodeSettingsView() opencodeSettings {
	if a == nil {
		return defaultOpenCodeSettings()
	}
	return openCodeSettingsValue(a.settings.OpenCode)
}

func (a *App) findOpenCodeModel(selection string) (providerID, modelID string, ok bool) {
	providerID, modelID, found := strings.Cut(strings.TrimSpace(selection), "/")
	if !found || providerID == "" || modelID == "" {
		return "", "", false
	}
	for _, model := range agent.FilterEligible(a.allOpenCodeModels()) {
		if model.ProviderID == providerID && model.ID == modelID {
			return providerID, modelID, true
		}
	}
	return "", "", false
}

func openCodeModelSelection(providerID, modelID string) string {
	if strings.TrimSpace(providerID) == "" || strings.TrimSpace(modelID) == "" {
		return ""
	}
	return providerID + "/" + modelID
}

func openCodeSetupStatus() string {
	return "Not connected. Enter a Console API key or use OPENCODE_API_KEY."
}

// opencodeCredentialInput reads a secret directly from the native form
// state. Neither credential is copied to a View field or settings snapshot.
func (a *App) opencodeCredentialInput(id string) string {
	if a == nil || a.page == nil {
		return ""
	}
	return a.page.Form().FormValue(id)
}

func (a *App) clearOpenCodeCredentialInputs() {
	if a == nil || a.page == nil {
		return
	}
	a.page.Form().SetFormValue("opencode-api-key", "")
}

// opencodeAction connects to the OpenCode Console directly. API keys stay in
// native form state until the catalog request succeeds and are never copied to
// View or settings.json.
func (a *App) opencodeAction(ctx context.Context, action string) error {
	switch {
	case action == "opencode-providers-detect":
		a.detectCLIProviders()
		a.settingsNote = "Checking installed CLI providers…"
		return a.redrawSettings(ctx)
	case strings.HasPrefix(action, "opencode-provider-connect:"):
		id := strings.TrimPrefix(action, "opencode-provider-connect:")
		a.connectCLIProvider(id)
		return a.redrawSettings(ctx)
	case action == "opencode-subagents-toggle":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		settings.SubagentsDisabled = !settings.SubagentsDisabled
		a.settings.OpenCode = &settings
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-subagent-save":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		sel := strings.TrimSpace(a.view.OpenCodeSubagentSelection)
		if sel == "" {
			settings.SubagentProviderID = ""
			settings.SubagentModelID = ""
			a.settings.OpenCode = &settings
			a.settingsNote = "Subagent model reset to Auto (Ember 1.1 default)."
			a.persistSettings()
			return a.redrawSettings(ctx)
		}
		providerID, modelID, ok := a.findOpenCodeModel(sel)
		if !ok {
			a.settingsNote = "Choose a model from a connected provider first."
			return a.redrawSettings(ctx)
		}
		settings.SubagentProviderID = providerID
		settings.SubagentModelID = modelID
		a.settings.OpenCode = &settings
		a.settingsNote = "Subagent model saved."
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-explore-save":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		sel := strings.TrimSpace(a.view.OpenCodeExploreSelection)
		if sel == "" {
			settings.ExploreProviderID = ""
			settings.ExploreModelID = ""
			a.settings.OpenCode = &settings
			a.settingsNote = "Explore subagent model reset to default."
			a.persistSettings()
			return a.redrawSettings(ctx)
		}
		providerID, modelID, ok := a.findOpenCodeModel(sel)
		if !ok {
			a.settingsNote = "Choose a model from a connected provider first."
			return a.redrawSettings(ctx)
		}
		settings.ExploreProviderID = providerID
		settings.ExploreModelID = modelID
		a.settings.OpenCode = &settings
		a.settingsNote = "Explore subagent model saved."
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-subagent-conc-dec", action == "opencode-subagent-conc-inc":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		cur := settings.SubagentMaxConcurrent
		if cur <= 0 {
			cur = subagent.DefaultMaxConcurrent
		}
		if action == "opencode-subagent-conc-dec" {
			cur = max(subagent.MinMaxConcurrent, cur-1)
		} else {
			cur = min(subagent.MaxMaxConcurrent, cur+1)
		}
		settings.SubagentMaxConcurrent = cur
		a.settings.OpenCode = &settings
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-max-steps-dec", action == "opencode-max-steps-inc", action == "opencode-max-steps-reset":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		switch action {
		case "opencode-max-steps-reset":
			settings.MaxSteps = 0
		case "opencode-max-steps-dec":
			settings.MaxSteps = stepLimitAdjust(settings.MaxSteps, agent.DefaultMaxSteps, -1)
		case "opencode-max-steps-inc":
			settings.MaxSteps = stepLimitAdjust(settings.MaxSteps, agent.DefaultMaxSteps, 1)
		}
		a.settings.OpenCode = &settings
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-subagent-steps-dec", action == "opencode-subagent-steps-inc", action == "opencode-subagent-steps-reset":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		switch action {
		case "opencode-subagent-steps-reset":
			settings.SubagentMaxSteps = 0
		case "opencode-subagent-steps-dec":
			settings.SubagentMaxSteps = stepLimitAdjust(settings.SubagentMaxSteps, subagent.DefaultMaxSteps, -1)
		case "opencode-subagent-steps-inc":
			settings.SubagentMaxSteps = stepLimitAdjust(settings.SubagentMaxSteps, subagent.DefaultMaxSteps, 1)
		}
		a.settings.OpenCode = &settings
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-panel-start-toggle":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		settings.PanelStartHidden = !settings.PanelStartHidden
		a.settings.OpenCode = &settings
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-autopilot-toggle":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		settings.ManualApprovals = !settings.ManualApprovals
		a.settings.OpenCode = &settings
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-model-save":
		settings := openCodeSettingsValue(a.settings.OpenCode)
		providerID, modelID, ok := a.findOpenCodeModel(a.view.OpenCodeModelSelection)
		if !ok {
			a.settingsNote = "Choose a chat model from a connected provider catalog first."
			return a.redrawSettings(ctx)
		}
		settings.ProviderID = providerID
		settings.ModelID = modelID
		a.settings.OpenCode = &settings
		a.settingsNote = "OpenCode model saved."
		a.persistSettings()
		return a.redrawSettings(ctx)
	case action == "opencode-connect":
		key := strings.TrimSpace(a.opencodeCredentialInput("opencode-api-key"))
		a.clearOpenCodeCredentialInputs()
		provided := key != ""
		if !provided {
			var err error
			key, err = a.loadOpenCodeKey()
			if err != nil {
				if errors.Is(err, secretstore.ErrNotFound) {
					a.openCode.status = "Enter a workspace API key, save one first, or set OPENCODE_API_KEY in .env."
				} else {
					a.openCode.status = "Could not read the saved OpenCode Console API key."
				}
				return a.redrawSettings(ctx)
			}
		}
		if err := a.startOpenCodeConnect(key, provided); err != nil {
			a.openCode.status = "The OpenCode Console API key is invalid."
			return a.redrawSettings(ctx)
		}
		return a.redrawSettings(ctx)
	case action == "opencode-key-clear":
		if err := a.deleteOpenCodeKey(); err != nil {
			a.openCode.status = "Could not clear the saved OpenCode Console API key."
			return a.redrawSettings(ctx)
		}
		a.retireOpenCodeConnection()
		a.openCode.status = "Saved OpenCode Console API key cleared."
		return a.redrawSettings(ctx)
	default:
		return nil
	}
}

// AutoConnectOpenCode checks for a persisted Console API key (.env, user
// secret store, or process environment) and probes installed CLI backends in
// the background so the user does not have to re-connect on every launch.
func (a *App) AutoConnectOpenCode() {
	if a == nil {
		return
	}
	a.detectCLIProviders()
	if a.openCode.connected || a.openCode.operation != openCodeOperationNone {
		return
	}
	key, err := a.loadOpenCodeKey()
	if err != nil || strings.TrimSpace(key) == "" {
		return
	}
	_ = a.startOpenCodeConnect(key, false)
}

func (a *App) startOpenCodeConnect(key string, save bool) error {
	client, err := opencode.NewConsoleClient(key)
	if err != nil {
		return err
	}
	a.retireOpenCodeConnection()
	token, baseCtx := a.beginOpenCodeOperation(openCodeOperationCheck)
	a.openCode.connected = false
	a.openCode.status = "Loading the OpenCode Console model catalog…"
	a.refresh()
	result := a.openCode.results
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, openCodeRequestTimeout)
		defer cancel()
		reply := openCodeReply{token: token, operation: openCodeOperationCheck, consoleClient: client}
		reply.consoleModels, reply.err = client.Models(ctx)
		client.Forget() // the app keeps the client only as a connected marker
		if reply.err == nil && save {
			reply.apiKeySaveErr = a.saveOpenCodeKey(key)
		}
		if reply.err == nil {
			reply.safeStatus = "Connected to OpenCode Console. Loaded " + strconv.Itoa(len(reply.consoleModels)) + " models."
		}
		a.sendOpenCodeReply(baseCtx, result, reply)
	}()
	return nil
}

// OpenChatPanelOnStart opens the chat sidebar at launch unless the user turned
// that off in Settings. It does nothing for the embedded sample workspace.
func (a *App) OpenChatPanelOnStart(ctx context.Context) {
	if a == nil || a.page == nil || a.ws == nil || a.ws.Sample || a.openCode.panelOpen {
		return
	}
	if openCodeSettingsValue(a.settings.OpenCode).PanelStartHidden {
		return
	}
	_ = a.openOpenCodePanel(ctx)
}

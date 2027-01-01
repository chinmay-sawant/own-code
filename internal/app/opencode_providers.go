package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/opencode"
)

const openCodeCLIProbeTimeout = 20 * time.Second

// openCodeBackendState tracks discovery, auth, and catalog state for one CLI backend.
type openCodeBackendState struct {
	ID          string
	DisplayName string
	AuthKind    string
	Installed   bool
	SignedIn    bool
	Connected   bool
	Checking    bool
	Status      string
	Models      []opencode.ConsoleModel
}

// openCodeProviderReply delivers an asynchronous CLI provider probe result to the UI loop.
type openCodeProviderReply struct {
	backendID string
	auth      agent.AuthStatus
	models    []opencode.ConsoleModel
	err       error
	status    string
}

// openCodeProviderRow is one CLI provider status row for the Settings view.
type openCodeProviderRow struct {
	ID         string
	Name       string
	Status     string
	Connected  bool
	Installed  bool
	SignedIn   bool
	Checking   bool
	ModelCount int
}

// openCodeBackendRegistry lazily initializes the app's multi-backend ProviderRegistry.
func (a *App) openCodeBackendRegistry() *agent.ProviderRegistry {
	if a == nil {
		return agent.NewProviderRegistry()
	}
	if a.openCode.registry == nil {
		a.openCode.registry = agent.NewProviderRegistry()
	}
	return a.openCode.registry
}

// cliBackendIDs returns the local CLI backends in stable display order.
func cliBackendIDs() []string {
	return []string{agent.BackendClaude, agent.BackendCodex, agent.BackendAntigravity}
}

// ensureOpenCodeBackends lazily populates runtime state entries for the CLI backends.
func (a *App) ensureOpenCodeBackends() {
	if a == nil {
		return
	}
	reg := a.openCodeBackendRegistry()
	if a.openCode.backends == nil {
		a.openCode.backends = make(map[string]*openCodeBackendState, 3)
	}
	for _, id := range cliBackendIDs() {
		if _, ok := a.openCode.backends[id]; ok {
			continue
		}
		desc, ok := reg.Get(id)
		if !ok {
			continue
		}
		a.openCode.backends[id] = &openCodeBackendState{
			ID:          desc.ID,
			DisplayName: desc.DisplayName,
			AuthKind:    desc.AuthKind,
			Status:      "Not checked yet",
		}
	}
}

// allOpenCodeModels returns OpenCode Console models followed by connected CLI
// backend models (claude, codex, antigravity), deduplicated by provider/id.
func (a *App) allOpenCodeModels() []opencode.ConsoleModel {
	if a == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(a.openCode.consoleModels)+16)
	out := make([]opencode.ConsoleModel, 0, len(a.openCode.consoleModels)+16)
	add := func(models []opencode.ConsoleModel) {
		for _, m := range models {
			key := m.ProviderID + "/" + m.ID
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, m)
		}
	}
	add(a.openCode.consoleModels)
	for _, id := range cliBackendIDs() {
		st := a.openCode.backends[id]
		if st == nil || !st.Connected || len(st.Models) == 0 {
			continue
		}
		add(st.Models)
	}
	return out
}

// anyOpenCodeConnected reports whether OpenCode Console or any CLI backend
// with eligible models is currently connected.
func (a *App) anyOpenCodeConnected() bool {
	if a == nil {
		return false
	}
	if a.openCode.connected {
		return true
	}
	for _, id := range cliBackendIDs() {
		st := a.openCode.backends[id]
		if st != nil && st.Connected && len(st.Models) > 0 {
			return true
		}
	}
	return false
}

// openCodeProviderRows builds the Settings UI rows for local CLI backends.
func (a *App) openCodeProviderRows() []openCodeProviderRow {
	if a == nil {
		return nil
	}
	a.ensureOpenCodeBackends()
	rows := make([]openCodeProviderRow, 0, 3)
	for _, id := range cliBackendIDs() {
		st := a.openCode.backends[id]
		if st == nil {
			continue
		}
		eligibleCount := len(agent.FilterEligible(st.Models))
		status := st.Status
		switch {
		case st.Checking:
			status = "Checking…"
		case st.Connected && eligibleCount > 0:
			status = fmt.Sprintf("Signed in · %d models", eligibleCount)
			if eligibleCount == 1 {
				status = "Signed in · 1 model"
			}
		case status == "":
			switch {
			case st.SignedIn:
				status = "Signed in · no eligible models"
			case st.Installed:
				status = "CLI installed · sign in via CLI"
			default:
				status = "CLI not found on PATH"
			}
		}
		rows = append(rows, openCodeProviderRow{
			ID:         st.ID,
			Name:       st.DisplayName,
			Status:     status,
			Connected:  st.Connected,
			Installed:  st.Installed,
			SignedIn:   st.SignedIn,
			Checking:   st.Checking,
			ModelCount: eligibleCount,
		})
	}
	return rows
}

// connectCLIProvider probes a single CLI backend off the UI loop.
func (a *App) connectCLIProvider(backendID string) {
	if a == nil || a.openCode.lifeCtx == nil || a.openCode.results == nil {
		return
	}
	a.ensureOpenCodeBackends()
	reg := a.openCodeBackendRegistry()
	desc, ok := reg.Get(backendID)
	if !ok || desc.AuthKind != agent.AuthKindCLI {
		return
	}
	st := a.openCode.backends[backendID]
	if st == nil {
		st = &openCodeBackendState{
			ID:          desc.ID,
			DisplayName: desc.DisplayName,
			AuthKind:    desc.AuthKind,
		}
		a.openCode.backends[backendID] = st
	}
	if st.Checking {
		return
	}
	st.Checking = true
	st.Status = "Checking…"
	baseCtx := a.openCode.lifeCtx
	result := a.openCode.results
	go func() {
		ctx, cancel := context.WithTimeout(baseCtx, openCodeCLIProbeTimeout)
		defer cancel()
		var auth agent.AuthStatus
		if desc.CheckAuth != nil {
			auth = desc.CheckAuth(ctx)
		}
		var models []opencode.ConsoleModel
		var err error
		if auth.SignedIn && desc.LoadCatalog != nil {
			models, err = desc.LoadCatalog(ctx, "")
		}
		if err == nil {
			err = ctx.Err() // a probe cut short says nothing about the sign-in
		}
		status := cliProviderStatusText(auth, models, err)
		a.sendOpenCodeReply(baseCtx, result, openCodeReply{
			providerUpdate: &openCodeProviderReply{
				backendID: backendID,
				auth:      auth,
				models:    models,
				err:       err,
				status:    status,
			},
		})
	}()
}

func cliProviderStatusText(auth agent.AuthStatus, models []opencode.ConsoleModel, err error) string {
	switch {
	case !auth.Installed:
		return "CLI not found on PATH"
	case !auth.SignedIn:
		return "CLI installed · sign in via CLI"
	case err != nil:
		return "Signed in · could not load models"
	default:
		n := len(agent.FilterEligible(models))
		if n == 0 {
			return "Signed in · no eligible models"
		}
		if n == 1 {
			return "Signed in · 1 model"
		}
		return fmt.Sprintf("Signed in · %d models", n)
	}
}

// detectCLIProviders launches async detection probes for all idle CLI backends.
func (a *App) detectCLIProviders() {
	if a == nil {
		return
	}
	a.ensureOpenCodeBackends()
	for _, id := range cliBackendIDs() {
		if st := a.openCode.backends[id]; st != nil && st.Checking {
			continue
		}
		a.connectCLIProvider(id)
	}
}

// applyProviderUpdate commits one asynchronous CLI provider probe result on the UI thread.
func (a *App) applyProviderUpdate(u *openCodeProviderReply) {
	if a == nil || u == nil {
		return
	}
	a.ensureOpenCodeBackends()
	st := a.openCode.backends[u.backendID]
	if st == nil {
		desc, ok := a.openCodeBackendRegistry().Get(u.backendID)
		if !ok {
			return
		}
		st = &openCodeBackendState{
			ID:          desc.ID,
			DisplayName: desc.DisplayName,
			AuthKind:    desc.AuthKind,
		}
		a.openCode.backends[u.backendID] = st
	}
	st.Checking = false
	if a.keptCLICatalog(st, u.err) {
		return
	}
	st.Installed = u.auth.Installed
	st.SignedIn = u.auth.SignedIn
	st.Models = append([]opencode.ConsoleModel(nil), u.models...)
	st.Connected = u.auth.SignedIn && u.err == nil && len(agent.FilterEligible(st.Models)) > 0
	st.Status = u.status
	if st.Status == "" {
		st.Status = cliProviderStatusText(u.auth, st.Models, u.err)
	}
	if st.Connected {
		a.maybeAutoSelectDefaultModel()
	}
}

// maybeAutoSelectDefaultModel selects the default model when no
// parent model is saved yet and an eligible default model is available.
func (a *App) maybeAutoSelectDefaultModel() bool {
	if a == nil {
		return false
	}
	st := openCodeSettingsValue(a.settings.OpenCode)
	if _, _, ok := a.findOpenCodeModel(openCodeModelSelection(st.ProviderID, st.ModelID)); ok {
		return false
	}
	if st.ProviderID != "" && st.ModelID != "" {
		return false
	}
	chosen, ok := agent.PreferredDefaultModel(a.allOpenCodeModels())
	if !ok {
		return false
	}
	st.ProviderID = chosen.ProviderID
	st.ModelID = chosen.ID
	a.settings.OpenCode = &st
	return true
}

// effectiveSubagentModel returns the resolved default model for subagents,
// whether it was chosen automatically, and whether subagents are enabled.
func (a *App) effectiveSubagentModel() (providerID, modelID string, isAuto bool, enabled bool) {
	st := a.openCodeSettingsView()
	if st.SubagentsDisabled {
		return "", "", false, false
	}
	if st.SubagentProviderID != "" && st.SubagentModelID != "" {
		return st.SubagentProviderID, st.SubagentModelID, false, true
	}
	if m, ok := agent.PreferredDefaultModel(a.allOpenCodeModels()); ok {
		return m.ProviderID, m.ID, true, true
	}
	return "", "", true, true
}

// effectiveExploreModel returns the resolved model for explore subagents and
// whether it was chosen automatically.
func (a *App) effectiveExploreModel() (providerID, modelID string, isAuto bool) {
	st := a.openCodeSettingsView()
	if st.ExploreProviderID != "" && st.ExploreModelID != "" {
		return st.ExploreProviderID, st.ExploreModelID, false
	}
	if st.SubagentProviderID != "" && st.SubagentModelID != "" {
		return st.SubagentProviderID, st.SubagentModelID, true
	}
	if m, ok := agent.PreferredDefaultModel(a.allOpenCodeModels()); ok {
		return m.ProviderID, m.ID, true
	}
	return "", "", true
}

// openCodeModelDisplayName resolves the friendly display name for providerID/modelID.
func (a *App) openCodeModelDisplayName(providerID, modelID string) string {
	for _, m := range a.allOpenCodeModels() {
		if m.ProviderID == providerID && m.ID == modelID {
			if name := strings.TrimSpace(m.Name); name != "" {
				return name
			}
			break
		}
	}
	return modelID
}

// buildProviderForTarget constructs a per-request Provider for target using
// registry. API-key backends load the saved key on demand and return a cleanup
// function that scrubs it after the request.
func buildProviderForTarget(registry *agent.ProviderRegistry, directory string, target agent.ModelTarget) (agent.Provider, func(), error) {
	if registry == nil {
		registry = agent.NewProviderRegistry()
	}
	desc, ok := registry.DescriptorForTarget(target)
	if !ok {
		desc, ok = registry.Default()
	}
	if !ok {
		return nil, nil, errors.New("no provider backend is registered")
	}
	if desc.AuthKind == agent.AuthKindCLI {
		p, err := desc.NewRequestProvider("")
		if err != nil {
			return nil, nil, err
		}
		return p, nil, nil
	}
	key, err := loadOpenCodeKeyForDir(directory)
	if err != nil {
		return nil, nil, fmt.Errorf("could not read the OpenCode Console API key: %w", err)
	}
	p, err := desc.NewRequestProvider(key)
	if err != nil {
		return nil, nil, fmt.Errorf("the OpenCode Console API key is invalid: %w", err)
	}
	var cleanup func()
	if f, ok := p.(interface{ Forget() }); ok {
		cleanup = f.Forget
	}
	return p, cleanup, nil
}

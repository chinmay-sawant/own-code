package app

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/opencode"
)

// The filter box and reload button at the top of the chat sidebar's parent and
// subagent model menus.

const openCodeModelFilterID = "opencode-model-filter"

// openCodeModelFilter is the text the filter box shows. It is dropped once the
// menu is closed, however it was closed.
func (a *App) openCodeModelFilter() string {
	if !a.openCode.modelMenuOpen {
		a.openCode.modelFilter = ""
	}
	return a.openCode.modelFilter
}

func (a *App) onOpenCodeModelFilterChange(text string) {
	next := clampFieldLen(text)
	if !a.openCode.modelMenuOpen || next == a.openCode.modelFilter {
		return
	}
	a.openCode.modelFilter = next
	a.openCode.modelScroll.top = 0
	a.refresh()
}

// focusOpenCodeModelFilter puts the caret in the filter box once the menu has
// been laid out, so typing narrows the list straight away.
func (a *App) focusOpenCodeModelFilter() {
	a.openCode.modelFilter, a.openCode.modelSubscription = "", ""
	a.openCode.modelProviderOpen = false
	if !a.openCode.modelMenuOpen || a.page == nil {
		return
	}
	a.pendingFocus = openCodeModelFilterID
	a.page.WantFrameIn(0)
}

// filterOpenCodeModelGroups keeps the models whose name, provider/model key or
// group heading contains the query, ignoring case. Empty groups are dropped.
func filterOpenCodeModelGroups(groups []openCodeModelGroupRow, query string) []openCodeModelGroupRow {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return groups
	}
	var out []openCodeModelGroupRow
	for _, g := range groups {
		whole := strings.Contains(strings.ToLower(g.Name), needle)
		row := openCodeModelGroupRow{Name: g.Name}
		for _, m := range g.Models {
			if whole || strings.Contains(strings.ToLower(m.Name), needle) || strings.Contains(strings.ToLower(m.Key), needle) {
				row.Models = append(row.Models, m)
			}
		}
		if len(row.Models) > 0 {
			out = append(out, row)
		}
	}
	return out
}

const openCodeModelProviderAction = "opencode-panel-model-provider"

// openCodeSubscriptions lists the backends that offer a model right now, and
// the backend of each model key.
func (a *App) openCodeSubscriptions() ([]string, map[string]string) {
	byKey := map[string]string{}
	found := map[string]bool{}
	for _, m := range agent.FilterEligible(a.allOpenCodeModels()) {
		id := agent.BackendIDForModel(m)
		byKey[m.ProviderID+"/"+m.ID] = id
		found[id] = true
	}
	var ids []string
	for _, id := range []string{agent.BackendOpenCode, agent.BackendCodex, agent.BackendClaude, agent.BackendAntigravity} {
		if found[id] {
			ids = append(ids, id)
		}
	}
	return ids, byKey
}

type openCodeProviderOption struct {
	ID, Label string
	Selected  bool
}

var openCodeProviderLabels = map[string]string{
	openCodeAllProviders: "All", agent.BackendOpenCode: "OpenCode", agent.BackendCodex: "Codex",
	agent.BackendClaude: "Claude", agent.BackendAntigravity: "Antigravity",
}

const openCodeAllProviders = "all"

// openCodeProviderOptions lists the dropdown: All, then each connected
// subscription.
func (a *App) openCodeProviderOptions() []openCodeProviderOption {
	if !a.openCode.modelProviderOpen {
		return nil
	}
	ids, _ := a.openCodeSubscriptions()
	if len(ids) == 0 {
		return nil
	}
	selected := openCodeAllProviders
	if slices.Contains(ids, a.openCode.modelSubscription) {
		selected = a.openCode.modelSubscription
	}
	var out []openCodeProviderOption
	for _, id := range append([]string{openCodeAllProviders}, ids...) {
		out = append(out, openCodeProviderOption{ID: id, Label: openCodeProviderLabels[id], Selected: id == selected})
	}
	return out
}

// toggleOpenCodeModelProvider shows or hides the popover under the button.
func (a *App) toggleOpenCodeModelProvider() {
	a.openCode.modelProviderOpen = !a.openCode.modelProviderOpen
	if a.openCode.modelProviderOpen && a.page != nil {
		if b, ok := a.page.BoxByID("opencode-model-provider"); ok {
			sx, sy := a.page.Scroll().ScrollOffset()
			a.openCode.modelProviderBox = [3]int{int(b.X) - sx, int(b.Y+b.H) + 2 - sy, int(b.W)}
		}
	}
	a.refresh()
}

// pickOpenCodeModelSubscription narrows the list and closes the dropdown. The
// chosen model is left alone.
func (a *App) pickOpenCodeModelSubscription(id string) {
	if id == openCodeAllProviders {
		id = ""
	}
	a.openCode.modelSubscription, a.openCode.modelProviderOpen = id, false
	a.openCode.modelScroll = openCodeTranscriptScroll{detached: true}
	a.refresh()
}

// filterOpenCodeModelSubscription keeps the models of the picked subscription
// and returns the filter button's label, empty when there is nothing to pick.
// A subscription that has disconnected counts as All.
func (a *App) filterOpenCodeModelSubscription(groups []openCodeModelGroupRow) ([]openCodeModelGroupRow, string) {
	ids, byKey := a.openCodeSubscriptions()
	want := a.openCode.modelSubscription
	if len(ids) == 0 {
		return groups, ""
	}
	if !slices.Contains(ids, want) {
		return groups, "All"
	}
	var out []openCodeModelGroupRow
	for _, g := range groups {
		row := openCodeModelGroupRow{Name: g.Name}
		for _, m := range g.Models {
			if byKey[m.Key] == want {
				row.Models = append(row.Models, m)
			}
		}
		if len(row.Models) > 0 {
			out = append(out, row)
		}
	}
	return out, openCodeProviderLabels[want]
}

// openCodeModelsReloading reports whether any model catalog is being loaded.
func (a *App) openCodeModelsReloading() bool {
	if a.openCode.operation == openCodeOperationCheck {
		return true
	}
	for _, st := range a.openCode.backends {
		if st != nil && st.Checking {
			return true
		}
	}
	return false
}

// reloadOpenCodeModels probes the CLI backends again and reloads the Console
// catalog when a key is saved. The old list stays up until the replies arrive.
func (a *App) reloadOpenCodeModels() {
	a.detectCLIProviders()
	// Another Console operation (a connect, a history load) is not cancelled.
	if a.openCode.operation == openCodeOperationNone {
		if key, err := a.loadOpenCodeKey(); err == nil && strings.TrimSpace(key) != "" {
			models, connected := a.openCode.consoleModels, a.openCode.connected
			if a.startOpenCodeConnect(key, false) == nil {
				a.openCode.consoleModels, a.openCode.connected = models, connected
			}
		}
	}
	a.refresh()
}

// keptOpenCodeCatalog reports a failed reload that leaves the loaded Console
// catalog in place. A first connect has no catalog yet, and a rejected key
// still disconnects.
func (a *App) keptOpenCodeCatalog(err error) bool {
	if !a.openCode.connected || len(a.openCode.consoleModels) == 0 {
		return false
	}
	var httpErr *opencode.ConsoleHTTPError
	if errors.As(err, &httpErr) && (httpErr.StatusCode == http.StatusUnauthorized || httpErr.StatusCode == http.StatusForbidden) {
		return false
	}
	a.openCode.status = openCodeFailureStatus(err)
	a.showToast("error", "Model reload failed", a.openCode.status+" Keeping the previous list.")
	return true
}

// keptCLICatalog does the same for a CLI provider whose re-check failed. A
// sign-out arrives without an error and still disconnects.
func (a *App) keptCLICatalog(st *openCodeBackendState, err error) bool {
	if err == nil || !st.Connected {
		return false
	}
	st.Status = "Reload failed · keeping the previous list"
	a.showToast("error", "Model reload failed", st.DisplayName+" could not be reloaded. Keeping the previous list.")
	return true
}

package app

import (
	"errors"
	"net/http"
	"strings"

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
	a.openCode.modelFilter = ""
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

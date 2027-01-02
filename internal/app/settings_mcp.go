package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/chinmay-sawant/own-code/internal/mcp"
)

// mcpErrorMax bounds the server error text shown in a row. Errors and tool
// names come from the server, so they are untrusted.
const mcpErrorMax = 300

var mcpNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// mcpServerRow is one server on Settings, MCP. Key is the server name escaped
// for use inside a data-action.
type mcpServerRow struct {
	Index    int
	Name     string
	Key      string
	Command  string
	Enabled  bool
	State    string
	Status   string
	Tools    []mcpToolRow
	HasTools bool
}

type mcpToolRow struct {
	Index   int
	Name    string
	On      bool
	Allowed bool
}

// mcpSettingsRows joins the configured servers with their live status.
func (a *App) mcpSettingsRows() []mcpServerRow {
	live := map[string]mcp.ServerStatus{}
	for _, st := range a.mcpStatus() {
		live[st.Name] = st
	}

	var rows []mcpServerRow

	for i, cfg := range a.mcpConfigs() {
		row := mcpServerRow{
			Index:   i,
			Name:    cfg.Name,
			Key:     url.QueryEscape(cfg.Name),
			Command: joinCommandLine(cfg.Command, cfg.Args),
			Enabled: cfg.Enabled,
			State:   string(mcp.StateDisabled),
			Status:  "Off",
		}

		st, ok := live[cfg.Name]

		switch {
		case !cfg.Enabled:
		case !ok || st.State == mcp.StateDisabled:
			row.Status = "Not running"
			if st.Err != "" {
				row.Status += ": " + clipMCPText(st.Err)
			}
		case st.State == mcp.StateStarting:
			row.State, row.Status = string(st.State), "Starting…"
		case st.State == mcp.StateFailed:
			row.State, row.Status = string(st.State), "Failed: "+clipMCPText(st.Err)
			if need := mcpMissing(cfg); need != "" {
				row.Status = "Failed: " + need
			}
		case st.State == mcp.StateReady:
			row.State, row.Status = string(st.State), "Ready · "+strconv.Itoa(len(st.Tools))+" tools"

			for j, tool := range st.Tools {
				row.Tools = append(row.Tools, mcpToolRow{
					Index:   j,
					Name:    tool.Name,
					On:      !slices.Contains(cfg.DisabledTools, tool.Name),
					Allowed: slices.Contains(cfg.AllowTools, tool.Name),
				})
			}
		}

		row.HasTools = len(row.Tools) > 0
		rows = append(rows, row)
	}

	return rows
}

// mcpMissing names the requirement a server that failed to start lacks, or
// returns "".
func mcpMissing(cfg mcp.ServerConfig) string {
	if _, err := exec.LookPath(cfg.Command); errors.Is(err, exec.ErrNotFound) {
		if cfg.Command == "npx" {
			return "npx is not on PATH (install Node.js)."
		}

		return clipMCPText(cfg.Command) + " is not on PATH."
	}

	const token = "GITHUB_PERSONAL_ACCESS_TOKEN"
	if filepath.Base(cfg.Command) == "github-mcp-server" && cfg.Env[token] == "" && os.Getenv(token) == "" {
		return "no GitHub token; set " + token + " in its env."
	}

	return ""
}

func clipMCPText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > mcpErrorMax {
		return string(r[:mcpErrorMax]) + "…"
	}

	return s
}

// splitCommandLine splits a typed command without a shell: white space
// separates arguments and single or double quotes group them. Nothing is
// expanded and a backslash is an ordinary character, so Windows paths work.
func splitCommandLine(line string) ([]string, error) {
	var (
		args  []string
		word  strings.Builder
		quote rune
		open  bool
	)

	for _, r := range line {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, open = r, true
		case unicode.IsSpace(r):
			if open {
				args = append(args, word.String())
				word.Reset()

				open = false
			}
		default:
			word.WriteRune(r)
			open = true
		}
	}

	if quote != 0 {
		return nil, errors.New("a quote in the command is not closed")
	}

	if open {
		args = append(args, word.String())
	}

	return args, nil
}

// joinCommandLine renders a stored command for display.
func joinCommandLine(command string, args []string) string {
	parts := append([]string{command}, args...)
	for i, p := range parts {
		switch {
		case p != "" && !strings.ContainsFunc(p, func(r rune) bool { return unicode.IsSpace(r) || r == '\'' || r == '"' }):
		case !strings.Contains(p, `"`):
			parts[i] = `"` + p + `"`
		default:
			parts[i] = "'" + p + "'"
		}
	}

	return strings.Join(parts, " ")
}

func mcpPreset(id string) (mcp.ServerConfig, bool) {
	cfg := mcp.ServerConfig{Name: id}

	switch id {
	case "playwright":
		cfg.Command, cfg.Args = "npx", []string{"-y", "@playwright/mcp@0.0.88"}
	case "context7":
		cfg.Command, cfg.Args = "npx", []string{"-y", "@upstash/context7-mcp@4.9.22"}
	case "github":
		cfg.Command, cfg.Args = "github-mcp-server", []string{"stdio"}
	case "own-code":
		exe, err := os.Executable()
		if err != nil {
			return cfg, false
		}
		// Servers start in the project folder, so "." follows a project switch.
		cfg.Command, cfg.Args = exe, []string{"mcp", "-root", "."}
	default:
		return cfg, false
	}

	return cfg, true
}

// addMCPServer saves a new server unless its name is taken.
func (a *App) addMCPServer(cfg mcp.ServerConfig) error {
	if !mcpNamePattern.MatchString(cfg.Name) {
		return errors.New("the name needs 1 to 32 letters, digits, - or _")
	}

	cfgs := a.mcpConfigs()
	for _, c := range cfgs {
		if strings.EqualFold(c.Name, cfg.Name) {
			return fmt.Errorf("a server named %s already exists", c.Name)
		}
	}

	a.mcpSaveConfigs(append(cfgs, cfg))

	return nil
}

// addMCPServerFromForm reads the two add inputs and clears them on success.
func (a *App) addMCPServerFromForm() error {
	form := a.page.Form()

	words, err := splitCommandLine(form.FormValue("mcp-command"))
	if err != nil {
		return err
	}

	if len(words) == 0 || words[0] == "" {
		return errors.New("enter the command that starts the server")
	}

	cfg := mcp.ServerConfig{Name: strings.TrimSpace(form.FormValue("mcp-name")), Command: words[0], Args: words[1:], Enabled: true}
	if err := a.addMCPServer(cfg); err != nil {
		return err
	}

	form.SetFormValue("mcp-name", "")
	form.SetFormValue("mcp-command", "")

	return nil
}

// editMCPServer applies one change to the named server and saves.
func (a *App) editMCPServer(name string, edit func(*mcp.ServerConfig)) {
	cfgs := a.mcpConfigs()
	for i := range cfgs {
		if cfgs[i].Name == name {
			edit(&cfgs[i])
			a.mcpSaveConfigs(cfgs)

			return
		}
	}
}

// toggledName returns list without name, or with it added.
func toggledName(list []string, name string) []string {
	if i := slices.Index(list, name); i >= 0 {
		return slices.Delete(slices.Clone(list), i, i+1)
	}

	return append(slices.Clone(list), name)
}

// mcpSettingsAction handles the Settings, MCP controls. Actions carry the
// escaped server name, and for a tool its name last.
func (a *App) mcpSettingsAction(ctx context.Context, action string) error {
	verb, arg, _ := strings.Cut(action, ":")
	key, tool, _ := strings.Cut(arg, ":")

	name, err := url.QueryUnescape(key)
	if err != nil {
		return nil
	}

	a.settingsNote = ""

	switch verb {
	case "mcp-toggle":
		a.editMCPServer(name, func(c *mcp.ServerConfig) { c.Enabled = !c.Enabled })
	case "mcp-remove":
		a.mcpSaveConfigs(slices.DeleteFunc(a.mcpConfigs(), func(c mcp.ServerConfig) bool { return c.Name == name }))
	case "mcp-tool":
		a.editMCPServer(name, func(c *mcp.ServerConfig) { c.DisabledTools = toggledName(c.DisabledTools, tool) })
	case "mcp-allow":
		a.editMCPServer(name, func(c *mcp.ServerConfig) { c.AllowTools = toggledName(c.AllowTools, tool) })
	case "mcp-reconnect":
		a.mcpReconnect()
	case "mcp-add":
		if err := a.addMCPServerFromForm(); err != nil {
			a.settingsNote = "Not added: " + err.Error() + "."
		}
	case "mcp-preset":
		cfg, ok := mcpPreset(name)
		if !ok {
			break
		}

		if err := a.addMCPServer(cfg); err != nil {
			a.settingsNote = "Not added: " + err.Error() + "."
		} else {
			a.settingsNote = "Added " + cfg.Name + ", switched off. Switch it on to start it."
		}
	}

	return a.redrawSettings(ctx)
}

// pollMCPSettings refreshes the open tab when a server changes state.
func (a *App) pollMCPSettings() {
	if a.settingsOpen && a.settingsTabName() == "mcp" && !reflect.DeepEqual(a.mcpSettingsRows(), a.view.MCPRows) {
		a.refresh()
	}
}

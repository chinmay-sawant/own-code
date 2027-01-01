// Package mcp is a Model Context Protocol client: it runs the MCP servers the
// user configured and calls their tools over stdio.
package mcp

import "encoding/json"

// ServerConfig is one server the user added. It comes only from the user's own
// settings, never from a file inside the opened repository.
type ServerConfig struct {
	Name    string            `json:"name"`
	Command string            `json:"command"`
	Args    []string          `json:"args,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
	Enabled bool              `json:"enabled"`
	// AllowTools run without asking. Every other tool needs approval, also on
	// Autopilot.
	AllowTools []string `json:"allowTools,omitempty"`
	// DisabledTools are not offered to the model.
	DisabledTools []string `json:"disabledTools,omitempty"`
}

// Tool is one tool a server advertises.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema,omitempty"`
}

// Result is the text a tool call returned.
type Result struct {
	Text      string
	IsError   bool
	Truncated bool
}

// State is the connection state of a configured server.
type State string

// Connection states.
const (
	StateDisabled State = "disabled"
	StateStarting State = "starting"
	StateReady    State = "ready"
	StateFailed   State = "failed"
)

// ServerStatus describes one configured server.
type ServerStatus struct {
	Name  string
	State State
	Err   string
	Tools []Tool
}

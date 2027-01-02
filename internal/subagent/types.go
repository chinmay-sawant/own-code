// Package subagent implements bounded, concurrency-safe parent-to-subagent
// orchestration for own-code. Subagents run in memory without SQLite state so
// multiple workers can execute concurrently with zero lock contention.
package subagent

import (
	"context"
	"strings"
	"time"

	"github.com/chinmay-sawant/own-code/internal/agent"
	"github.com/chinmay-sawant/own-code/internal/opencode"
)

// Role identifies the capability profile and concurrency policy of a subagent.
type Role string

const (
	// RoleExplore performs read-only codebase inspection and search.
	RoleExplore Role = "explore"
	// RolePlan performs read-only analysis and produces implementation plans.
	RolePlan Role = "plan"
	// RoleGeneral performs research and stages file change proposals.
	RoleGeneral Role = "general"
	// RoleReview performs a critical, read-only code review.
	RoleReview Role = "review"
)

// RoleSpec describes a built-in subagent role.
type RoleSpec struct {
	ID           Role
	Label        string
	Description  string
	AllowedTools []string
	SingleWriter bool
	SystemPrompt string
}

var builtinRoles = []RoleSpec{
	{
		ID:           RoleExplore,
		Label:        "Explore",
		Description:  "Read-only codebase exploration, search, and fact-finding.",
		AllowedTools: []string{"read_file", "list_files", "search_files"},
		SingleWriter: false,
		SystemPrompt: "You are a focused read-only codebase exploration subagent. Inspect files, symbols, and call paths using only your read-only tools. Cite exact file paths and relevant details in a concise written report. Do not attempt to edit files or spawn further subagents.",
	},
	{
		ID:           RolePlan,
		Label:        "Plan",
		Description:  "Read-only architecture review and step-by-step implementation planning.",
		AllowedTools: []string{"read_file", "list_files", "search_files"},
		SingleWriter: false,
		SystemPrompt: "You are a focused read-only planning subagent. Inspect the relevant codebase areas and produce a clear, actionable step-by-step plan listing affected files, interfaces, edge cases, and verification steps. Do not attempt to edit files or spawn further subagents.",
	},
	{
		ID:           RoleGeneral,
		Label:        "General",
		Description:  "Codebase inspection and staged file proposals for user review.",
		AllowedTools: []string{"read_file", "list_files", "search_files", "write_file", "edit_file", "delete_file", "move_file"},
		SingleWriter: true,
		SystemPrompt: "You are a focused implementation subagent. Read the relevant files first and make minimal, well-scoped changes using your file tools (which stage proposals for user review without touching the user's checkout directly). Report the exact files changed and any caveats. Do not spawn further subagents.",
	},
	{
		ID:           RoleReview,
		Label:        "Review",
		Description:  "Critical read-only review of a change before it is committed.",
		AllowedTools: []string{"read_file", "list_files", "search_files"},
		SingleWriter: false,
		SystemPrompt: ReviewSystemPrompt,
	},
}

// ReviewSystemPrompt makes a reviewer a critic rather than a helper.
const ReviewSystemPrompt = "You are the most senior engineer on this team and the last reviewer before this change is committed. Your job is to criticise it, not to praise it. First understand what the change is meant to do, then try to break it: look for the inputs, states, interleavings and failures the author did not think about. Read the surrounding code with your read-only tools before you claim something, including callers and tests. Report only problems you can explain with a concrete failure scenario; never invent one to have something to say, and do not report style preferences. Do not edit files or spawn further subagents."

// LookupRole returns the built-in RoleSpec matching id (case-insensitive).
func LookupRole(id string) (RoleSpec, bool) {
	key := Role(strings.ToLower(strings.TrimSpace(id)))
	for _, spec := range builtinRoles {
		if spec.ID == key {
			return cloneRoleSpec(spec), true
		}
	}
	return RoleSpec{}, false
}

// ValidRoles returns all built-in subagent roles in canonical order.
func ValidRoles() []RoleSpec {
	out := make([]RoleSpec, len(builtinRoles))
	for i, spec := range builtinRoles {
		out[i] = cloneRoleSpec(spec)
	}
	return out
}

func cloneRoleSpec(spec RoleSpec) RoleSpec {
	spec.AllowedTools = append([]string(nil), spec.AllowedTools...)
	return spec
}

// JobStatus is the lifecycle state of a subagent job.
type JobStatus string

const (
	StatusQueued    JobStatus = "queued"
	StatusRunning   JobStatus = "running"
	StatusCompleted JobStatus = "completed"
	StatusFailed    JobStatus = "failed"
	StatusCanceled  JobStatus = "canceled"
)

// IsTerminal reports whether the status represents a finished job.
func (s JobStatus) IsTerminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusCanceled
}

// Config defaults and bounds. DefaultMaxSteps is 1000; set MaxSteps to
// UnlimitedSteps (-1) for no step cap. DefaultTimeout = 0 means no wall-clock
// timeout cap unless explicitly configured > 0.
const (
	DefaultMaxConcurrent = 4
	MinMaxConcurrent     = 1
	MaxMaxConcurrent     = 8

	DefaultMaxQueued = 24
	MinMaxQueued     = 1
	MaxMaxQueued     = 64

	DefaultMaxSteps = 1000
	UnlimitedSteps  = -1
	MinMaxSteps     = 1

	DefaultTimeout = 0
)

// Config configures a subagent Manager for a parent turn or session.
type Config struct {
	Enabled       bool
	MaxConcurrent int
	MaxQueued     int
	MaxSteps      int
	// MaxToolCalls, when above zero, refuses further tool calls of a job and
	// tells it to answer.
	MaxToolCalls      int
	Timeout           time.Duration
	DefaultProviderID string
	DefaultModelID    string
	ExploreProviderID string
	ExploreModelID    string
	Catalog           []opencode.ConsoleModel
	ResolveModel      func(opencode.ConsoleModel) (agent.ModelTarget, error)
	DefaultModel      func([]opencode.ConsoleModel) (opencode.ConsoleModel, bool)
	BuildProvider     func(ctx context.Context, target agent.ModelTarget) (agent.Provider, func(), error)
	BuildTools        func(role RoleSpec) (agent.ToolRegistry, error)
	Approver          agent.Approver
	BindContext       func(ctx context.Context, appr agent.ToolApproval) context.Context
	WorktreeRoot      string
	ParentSessionID   string
	ParentTurnID      string
	ParentTarget      agent.ModelTarget
	OnEvent           func(JobEvent)
}

// JobEvent reports a live lifecycle or progress update for a subagent job.
type JobEvent struct {
	JobID      string    `json:"job_id"`
	Name       string    `json:"name"`
	Role       Role      `json:"role"`
	Status     JobStatus `json:"status"`
	ProviderID string    `json:"provider_id,omitempty"`
	ModelID    string    `json:"model_id,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	Steps      int       `json:"steps,omitempty"`
	ToolCalls  int       `json:"tool_calls,omitempty"`
	// Activity says what a tool call did, such as "read dir/file.go".
	Activity string `json:"activity,omitempty"`
	// Summary is the job's answer, set on the event that ends it.
	Summary string `json:"summary,omitempty"`
}

// SpawnSpec describes a parent request to spawn a subagent job.
type SpawnSpec struct {
	Name       string `json:"name,omitempty"`
	Prompt     string `json:"prompt"`
	Role       string `json:"role,omitempty"`
	Model      string `json:"model,omitempty"`
	Background bool   `json:"background,omitempty"`
}

// JobSnapshot is a point-in-time summary of a subagent job.
type JobSnapshot struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Role       Role      `json:"role"`
	Status     JobStatus `json:"status"`
	ProviderID string    `json:"provider_id,omitempty"`
	ModelID    string    `json:"model_id,omitempty"`
	Summary    string    `json:"summary,omitempty"`
	Error      string    `json:"error,omitempty"`
	Steps      int       `json:"steps,omitempty"`
	ToolCalls  int       `json:"tool_calls,omitempty"`
	StartedAt  time.Time `json:"started_at,omitempty"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}

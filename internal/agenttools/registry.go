package agenttools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"time"

	"github.com/chinmay-sawant/own-code/internal/remote"
)

const (
	ToolReadFile    = "read_file"
	ToolListFiles   = "list_files"
	ToolSearchFiles = "search_files"
	ToolRunShell    = "run_shell"
	ToolWriteFile   = "write_file"
	ToolEditFile    = "edit_file"
	ToolDeleteFile  = "delete_file"
	ToolMoveFile    = "move_file"

	// MaxArgsBytes bounds raw tool arguments before any parsing.
	MaxArgsBytes = 16 * 1024
)

// Spec advertises a tool to the model.
type Spec struct {
	Name          string
	Description   string
	Schema        json.RawMessage
	NeedsApproval bool
}

// Registry validates calls and prepares them for execution.
type Registry interface {
	Specs() []Spec
	Prepare(name string, rawArgs json.RawMessage) (Prepared, error)
}

// Output is a tool result.
type Output struct {
	Text      string
	Truncated bool
	ExitCode  *int
	Duration  time.Duration
	// Proposal is set by write_file and edit_file: the change that was staged
	// in the proposal worktree. The user's checkout is never modified.
	Proposal *Proposal
}

// Prepared is a fully validated call. Execute is the only way to run it.
type Prepared struct {
	Name          string
	Args          json.RawMessage // canonical
	ArgsHash      string
	NeedsApproval bool
	Summary       string
	Execute       func(ctx context.Context, approval *Approval) (Output, error)
}

// Validation errors.
var (
	ErrUnknownTool = errors.New("agenttools: unknown tool")
	ErrInvalidArgs = errors.New("agenttools: invalid arguments")
	ErrOutside     = errors.New("agenttools: path outside workspace")
)

// HashArgs is the canonical args hash for a tool call.
func HashArgs(name string, canonical []byte) string {
	h := sha256.New()
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write(canonical)
	return hex.EncodeToString(h.Sum(nil))
}

type tool struct {
	spec Spec
	// prepare decodes and validates args, returning the canonical value, a
	// summary and the executor body.
	prepare func(r *registry, raw json.RawMessage) (canonical any, summary string, run func(ctx context.Context) (Output, error), err error)
}

type registry struct {
	root         string // symlink-resolved absolute worktree root, captured once
	proposalRoot string // symlink-resolved proposal worktree; empty disables write tools
	sink         func(ctx context.Context, p Proposal) error
	tools        map[string]tool
	// hideState is the project .own-code folder the tools must never touch.
	hideState string
	// sandboxShell runs run_shell inside bubblewrap after the autopilot
	// command policy approves it; without bubblewrap the tool refuses to run.
	sandboxShell bool
	// ignored, when set, keeps the git-ignored list for the registry's life.
	ignored *ignoredSnapshot
}

// Option configures a registry.
type Option func(*registry) error

// WithProposalRoot enables write_file and edit_file. They change only files
// under dir (a session proposal worktree distinct from the registry root, i.e.
// not the user's checkout) and always return a Proposal. dir must exist, and
// must neither equal, contain, nor sit inside the registry root.
func WithProposalRoot(dir string) Option {
	return func(r *registry) error {
		if dir == "" {
			return errors.New("agenttools: empty proposal root")
		}
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		real, err := remote.EvalSymlinks(abs)
		if err != nil {
			return fmt.Errorf("agenttools: proposal root: %w", err)
		}
		if st, err := remote.Stat(real); err != nil || !st.IsDir() {
			return errors.New("agenttools: proposal root is not a directory")
		}
		state := filepath.Join(r.root, ".own-code")
		switch {
		case within(r.root, real) && within(state, real):
			// The project's own .own-code folder holds proposals by default;
			// the registry refuses every access to it (see resolve).
			r.hideState = state
		case within(r.root, real) || within(real, r.root):
			return errors.New("agenttools: proposal root must be separate from the worktree root")
		}
		r.proposalRoot = real
		return nil
	}
}

// WithSandboxedShell is autopilot: run_shell commands are screened by
// ClassifyShell (no deletes, scripts, privilege changes) and then run inside a
// bubblewrap sandbox that can write only the project. It fails closed when
// bubblewrap is missing.
func WithSandboxedShell() Option {
	return func(r *registry) error { r.sandboxShell = true; return nil }
}

// SandboxedShellIf is WithSandboxedShell when on, and a no-op otherwise.
func SandboxedShellIf(on bool) Option {
	if on {
		return WithSandboxedShell()
	}
	return func(*registry) error { return nil }
}

// WithProposalSink registers a callback that persists each Proposal before the
// tool reports success. If it returns an error the tool call fails (the staged
// file in the proposal worktree is left in place for inspection).
func WithProposalSink(f func(ctx context.Context, p Proposal) error) Option {
	return func(r *registry) error { r.sink = f; return nil }
}

// WithIgnoredSnapshot lists the git-ignored files once and reuses the list, so
// a short-lived read-only run does not start git for every tool call. Secrets
// stay blocked by name whenever they appear.
func WithIgnoredSnapshot() Option {
	return func(r *registry) error { r.ignored = &ignoredSnapshot{}; return nil }
}

// NewRegistry captures the worktree root (absolute, symlinks resolved) and
// returns the default tool set: read_file, list_files, search_files, run_shell.
// Options may add write_file and edit_file (see WithProposalRoot).
func NewRegistry(worktreeRoot string, opts ...Option) (Registry, error) {
	return newRegistry(worktreeRoot, opts...)
}

func newRegistry(worktreeRoot string, opts ...Option) (*registry, error) {
	if worktreeRoot == "" {
		return nil, errors.New("agenttools: empty worktree root")
	}
	abs, err := filepath.Abs(worktreeRoot)
	if err != nil {
		return nil, err
	}
	real, err := remote.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("agenttools: worktree root: %w", err)
	}
	if st, err := remote.Stat(real); err != nil || !st.IsDir() {
		return nil, errors.New("agenttools: worktree root is not a directory")
	}
	r := &registry{root: real, tools: map[string]tool{}}
	for _, t := range []tool{readFileTool(), listFilesTool(), searchFilesTool(), runShellTool()} {
		r.tools[t.spec.Name] = t
	}
	for _, o := range opts {
		if err := o(r); err != nil {
			return nil, err
		}
	}
	if r.proposalRoot != "" {
		for _, t := range []tool{writeFileTool(), editFileTool(), deleteFileTool(), moveFileTool()} {
			r.tools[t.spec.Name] = t
		}
	}
	return r, nil
}

func (r *registry) Specs() []Spec {
	out := make([]Spec, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t.spec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *registry) Prepare(name string, rawArgs json.RawMessage) (Prepared, error) {
	t, ok := r.tools[name]
	if !ok {
		return Prepared{}, fmt.Errorf("%w: %q", ErrUnknownTool, name)
	}
	if len(rawArgs) > MaxArgsBytes {
		return Prepared{}, fmt.Errorf("%w: arguments exceed %d bytes", ErrInvalidArgs, MaxArgsBytes)
	}
	if len(bytes.TrimSpace(rawArgs)) == 0 {
		rawArgs = json.RawMessage("{}")
	}
	if !json.Valid(rawArgs) {
		return Prepared{}, fmt.Errorf("%w: not valid JSON", ErrInvalidArgs)
	}
	canon, summary, run, err := t.prepare(r, rawArgs)
	if err != nil {
		return Prepared{}, err
	}
	cb, err := json.Marshal(canon)
	if err != nil {
		return Prepared{}, fmt.Errorf("%w: %v", ErrInvalidArgs, err)
	}
	p := Prepared{
		Name:          name,
		Args:          cb,
		ArgsHash:      HashArgs(name, cb),
		NeedsApproval: t.spec.NeedsApproval,
		Summary:       summary,
	}
	guard := &onceGuard{}
	p.Execute = func(ctx context.Context, approval *Approval) (Output, error) {
		if err := ctx.Err(); err != nil {
			return Output{}, err
		}
		if p.NeedsApproval {
			if err := approval.verify(ctx, p.ArgsHash, r.root); err != nil {
				return Output{}, err
			}
			if !guard.take() {
				return Output{}, ErrApprovalUsed
			}
		}
		return run(ctx)
	}
	return p, nil
}

// decodeStrict decodes raw into v, rejecting unknown fields and trailing data.
func decodeStrict(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidArgs, err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("%w: trailing data", ErrInvalidArgs)
	}
	return nil
}

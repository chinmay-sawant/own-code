package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
)

// Manager keeps one client per enabled server. It is safe for concurrent use.
type Manager struct {
	dir string

	mu      sync.Mutex
	servers []*server // in configuration order
	closing map[string]chan struct{}
	changed chan struct{} // closed and replaced on every state change
	wg      sync.WaitGroup
}

// server is one entry. Its fields are guarded by Manager.mu.
type server struct {
	cfg    ServerConfig
	state  State
	err    string
	tools  []Tool
	client *Client
	cancel context.CancelFunc // of the startup
	done   chan struct{}      // closed when the startup goroutine ends
}

// NewManager returns a Manager whose servers run in dir.
func NewManager(dir string) *Manager {
	return &Manager{dir: dir, closing: map[string]chan struct{}{}, changed: make(chan struct{})}
}

// Apply starts, stops and restarts servers to match cfgs and returns without
// waiting. A server whose command, arguments and environment are unchanged keeps
// running; a failed one is started again. ctx only passes values: cancelling it
// does not stop a startup, Close does.
func (m *Manager) Apply(ctx context.Context, cfgs []ServerConfig) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := map[string]*server{}
	for _, s := range m.servers {
		if s.client != nil && s.client.failure() != nil {
			s.state = StateFailed
		}
		if _, dup := old[s.cfg.Name]; !dup {
			old[s.cfg.Name] = s
		}
	}
	keep := map[*server]bool{}
	next := make([]*server, 0, len(cfgs))
	names := map[string]bool{}
	var start []*server
	for _, cfg := range cfgs {
		cfg.Args = slices.Clone(cfg.Args)
		cfg.Env = maps.Clone(cfg.Env)
		cfg.AllowTools = slices.Clone(cfg.AllowTools)
		cfg.DisabledTools = slices.Clone(cfg.DisabledTools)
		s := &server{cfg: cfg, state: StateDisabled}
		switch {
		case names[cfg.Name]:
			s.state, s.err = StateFailed, "duplicate server name"
		case cfg.Enabled:
			if prev := old[cfg.Name]; prev != nil && sameProcess(prev.cfg, cfg) &&
				(prev.state == StateStarting || prev.state == StateReady) {
				prev.cfg, s = cfg, prev
				keep[prev] = true
			} else {
				s.state = StateStarting
				start = append(start, s)
			}
		}
		names[cfg.Name] = true
		next = append(next, s)
	}
	for _, s := range m.servers {
		if !keep[s] {
			m.stop(s)
		}
	}
	m.servers = next
	for _, s := range start {
		m.start(context.WithoutCancel(ctx), s)
	}
	m.notify()
}

func sameProcess(a, b ServerConfig) bool {
	return a.Command == b.Command && slices.Equal(a.Args, b.Args) && maps.Equal(a.Env, b.Env)
}

// start launches s in the background, after any earlier process of the same
// name is gone. m.mu is held.
func (m *Manager) start(ctx context.Context, s *server) {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	s.cancel, s.done = cancel, make(chan struct{})
	cfg, previous := s.cfg, m.closing[s.cfg.Name]
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(s.done)
		defer cancel()
		if previous != nil {
			<-previous
		}
		var client *Client
		var tools []Tool
		err := ctx.Err()
		if err == nil {
			client, err = Start(ctx, cfg, m.dir)
		}
		if err == nil {
			if tools, err = client.ListTools(ctx); err != nil {
				_ = client.Close()
				client = nil
			}
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if err != nil {
			s.state, s.err = StateFailed, err.Error()
		} else {
			// If s was stopped meanwhile, stop closes the client after done.
			s.state, s.client, s.tools = StateReady, client, tools
		}
		m.notify()
	}()
}

// stop ends s in the background. m.mu is held.
func (m *Manager) stop(s *server) {
	if s.done == nil {
		return
	}
	s.cancel()
	name, gone := s.cfg.Name, make(chan struct{})
	previous := m.closing[name]
	m.closing[name] = gone
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(gone)
		<-s.done
		m.mu.Lock()
		client := s.client
		m.mu.Unlock()
		if client != nil {
			_ = client.Close()
		}
		if previous != nil {
			<-previous
		}
	}()
}

// notify wakes Wait. m.mu is held.
func (m *Manager) notify() {
	close(m.changed)
	m.changed = make(chan struct{})
}

// Wait returns once no server is starting, or when ctx ends.
func (m *Manager) Wait(ctx context.Context) {
	for {
		m.mu.Lock()
		changed := m.changed
		starting := slices.ContainsFunc(m.servers, func(s *server) bool { return s.state == StateStarting })
		m.mu.Unlock()
		if !starting {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return
		}
	}
}

// Status describes the configured servers, in configuration order. A server
// that has died since it became ready is reported as failed.
func (m *Manager) Status() []ServerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ServerStatus, 0, len(m.servers))
	for _, s := range m.servers {
		if s.state == StateReady && s.client.failure() != nil {
			s.state, s.err, s.tools = StateFailed, s.client.explain(s.client.failure()).Error(), nil
		}
		st := ServerStatus{Name: s.cfg.Name, State: s.state, Err: s.err}
		if s.state == StateReady {
			st.Tools = slices.Clone(s.tools)
		}
		out = append(out, st)
	}
	return out
}

// Call runs tool on the named server.
func (m *Manager) Call(ctx context.Context, name, tool string, args json.RawMessage) (Result, error) {
	var client *Client
	var err error
	m.mu.Lock()
	i := slices.IndexFunc(m.servers, func(s *server) bool { return s.cfg.Name == name })
	switch {
	case i < 0:
		err = fmt.Errorf("mcp: no server %q", name)
	case slices.Contains(m.servers[i].cfg.DisabledTools, tool):
		err = fmt.Errorf("mcp: tool %q is turned off", tool)
	case m.servers[i].client == nil:
		err = fmt.Errorf("mcp: server %q is %s", name, m.servers[i].state)
		if m.servers[i].err != "" {
			err = errors.New(err.Error() + ": " + m.servers[i].err)
		}
	default:
		client = m.servers[i].client
	}
	m.mu.Unlock()
	if err != nil {
		return Result{}, err
	}
	return client.CallTool(ctx, tool, args)
}

// Close stops every server and waits until they are gone. A later Apply starts
// them again.
func (m *Manager) Close() {
	m.mu.Lock()
	for _, s := range m.servers {
		m.stop(s)
	}
	m.servers = nil
	m.notify()
	m.mu.Unlock()
	m.wg.Wait()
}

//go:build !windows

package mcp

import (
	"strings"
	"testing"
	"time"
)

func states(m *Manager) string {
	var parts []string
	for _, s := range m.Status() {
		parts = append(parts, s.Name+"="+string(s.State))
	}
	return strings.Join(parts, " ")
}

func pidOf(t *testing.T, m *Manager, name string) int {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		if s.cfg.Name == name && s.client != nil {
			return s.client.proc.Pid
		}
	}
	t.Fatalf("%s is not running", name)
	return 0
}

func TestManagerApply(t *testing.T) {
	shrink(t, &exitGrace, 200*time.Millisecond)
	ctx := testCtx(t)
	m := NewManager(t.TempDir())
	defer m.Close()

	a, b := fakeConfig("legacy"), fakeConfig("modern")
	off := ServerConfig{Name: "off", Command: "sleep"}
	broken := ServerConfig{Name: "broken", Command: "no-such-program-here", Enabled: true}
	m.Apply(ctx, []ServerConfig{a, b, off, broken, a})
	m.Wait(ctx)
	if got := states(m); got != "legacy=ready modern=ready off=disabled broken=failed legacy=failed" {
		t.Fatal(got)
	}
	if st := m.Status(); len(st[0].Tools) != 3 || st[3].Err == "" {
		t.Fatalf("%+v", st)
	}
	if res, err := m.Call(ctx, "modern", "echo", nil); err != nil || res.Text != "{}" {
		t.Fatal(res, err)
	}
	for _, name := range []string{"off", "broken", "none"} {
		if _, err := m.Call(ctx, name, "echo", nil); err == nil {
			t.Fatalf("called %s", name)
		}
	}

	// Approval lists do not restart; a changed environment does.
	pidA, pidB := pidOf(t, m, "legacy"), pidOf(t, m, "modern")
	a.DisabledTools = []string{"echo"}
	b.Env["EXTRA"] = "1"
	m.Apply(ctx, []ServerConfig{b, a})
	m.Wait(ctx)
	if got := states(m); got != "modern=ready legacy=ready" {
		t.Fatal(got)
	}
	if pidOf(t, m, "legacy") != pidA || pidOf(t, m, "modern") == pidB {
		t.Fatal("restarted the wrong server")
	}
	waitGone(t, pidB)
	if _, err := m.Call(ctx, "legacy", "echo", nil); err == nil {
		t.Fatal("called a tool that is off")
	}

	// A dead server is reported, and the next Apply starts it again.
	if _, err := m.Call(ctx, "legacy", "crash", nil); err == nil {
		t.Fatal("no crash")
	}
	if got := states(m); got != "modern=ready legacy=failed" {
		t.Fatal(got)
	}
	m.Apply(ctx, []ServerConfig{b, a})
	m.Wait(ctx)
	if got := states(m); got != "modern=ready legacy=ready" {
		t.Fatal(got)
	}

	// Disabling stops it; Close stops the rest and Apply works afterwards.
	pidA, pidB = pidOf(t, m, "legacy"), pidOf(t, m, "modern")
	a.Enabled = false
	m.Apply(ctx, []ServerConfig{b, a})
	waitGone(t, pidA)
	if got := states(m); got != "modern=ready legacy=disabled" {
		t.Fatal(got)
	}
	m.Close()
	waitGone(t, pidB)
	if got := states(m); got != "" {
		t.Fatal(got)
	}
	m.Apply(ctx, []ServerConfig{b})
	m.Wait(ctx)
	if got := states(m); got != "modern=ready" {
		t.Fatal(got)
	}
}

func TestManagerStopWhileStarting(t *testing.T) {
	shrink(t, &exitGrace, 100*time.Millisecond)
	ctx := testCtx(t)
	m := NewManager(t.TempDir())
	slow := ServerConfig{Name: "slow", Command: "sleep", Args: []string{"60"}, Enabled: true}
	m.Apply(ctx, []ServerConfig{slow})
	if got := states(m); got != "slow=starting" {
		t.Fatal(got)
	}
	if _, err := m.Call(ctx, "slow", "echo", nil); err == nil {
		t.Fatal("called a starting server")
	}
	for range 5 { // churn restarts
		slow.Args = append(slow.Args, "1")
		m.Apply(ctx, []ServerConfig{slow})
	}
	start := time.Now()
	m.Close()
	if took := time.Since(start); took > 10*time.Second {
		t.Fatal("Close took", took)
	}
}

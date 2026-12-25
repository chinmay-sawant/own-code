//go:build !windows

package terminal

import (
	"os/signal"
	"strings"
	"syscall"
	"testing"
)

func TestShellIsInterruptibleWhenAppIgnoresInterrupts(t *testing.T) {
	signal.Ignore(syscall.SIGINT)
	t.Cleanup(func() { signal.Reset(syscall.SIGINT) })

	manager := NewManager()
	t.Cleanup(func() { _ = manager.CloseAll() })

	id, err := manager.Open(Config{Shell: "/bin/sh", Args: []string{"-c", "kill -INT $$; echo survived"}})
	if err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the shell to exit", func() bool {
		for _, info := range manager.Sessions() {
			if info.ID == id {
				return !info.Running
			}
		}

		return true
	})

	if snapshot, ok := manager.Snapshot(id); ok && strings.Contains(snapshotText(snapshot), "survived") {
		t.Fatal("the shell ignored the interrupt")
	}
}

//go:build !windows

package terminal

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
)

const platformNote = ""

type unixPTY struct {
	*os.File
}

func (p *unixPTY) Resize(cols, rows int) error {
	return pty.Setsize(p.File, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	})
}

func startCommand(cmd *exec.Cmd, cols, rows int) (sessionIO, error) {
	file, err := pty.StartWithSize(cmd, &pty.Winsize{
		Cols: uint16(cols),
		Rows: uint16(rows),
	})
	if err != nil {
		return nil, err
	}
	return &unixPTY{File: file}, nil
}

func defaultShell() string {
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return "/bin/sh"
}

func interactiveShellArgs(_ string) []string { return nil }

// killProcessGroup terminates the PTY session's process group so child
// processes spawned by the shell cannot keep the slave PTY open after Close.
func killProcessGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	if p.Pid <= 0 {
		return p.Kill()
	}
	if err := p.Signal(syscall.Signal(0)); errors.Is(err, os.ErrProcessDone) {
		return os.ErrProcessDone
	}
	if err := syscall.Kill(-p.Pid, syscall.SIGKILL); err != nil {
		return p.Kill()
	}
	return nil
}

//go:build windows

package mcp

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

// Windows has no polite signal for a process without a console.
func terminateGroup(p *os.Process) { killGroup(p) }

// killGroup stops the process tree. It cannot find children of a server that
// has already exited; a job object would.
func killGroup(p *os.Process) {
	cmd := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = cmd.Run()
	_ = p.Kill()
}

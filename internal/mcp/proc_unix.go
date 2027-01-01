//go:build !windows

package mcp

import (
	"os"
	"os/exec"
	"syscall"
)

// setProcessGroup puts the server in its own group, so that what it starts
// (npx starts node, which starts a browser) can be stopped with it.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateGroup(p *os.Process) { _ = syscall.Kill(-p.Pid, syscall.SIGTERM) }

func killGroup(p *os.Process) { _ = syscall.Kill(-p.Pid, syscall.SIGKILL) }

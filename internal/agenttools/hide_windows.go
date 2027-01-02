//go:build windows

package agenttools

import (
	"os/exec"
	"syscall"
)

// hideConsoleWindow keeps git from flashing a console window: the Windows UI
// has no console for a child process to share.
func hideConsoleWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

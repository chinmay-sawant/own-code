//go:build windows

package app

import (
	"os/exec"
	"syscall"
)

// applyRevealCmdLine passes explorer.exe its raw Windows command line without
// HideWindow so Explorer opens visibly and parses /select,"<path>" cleanly
// even when the target path contains spaces or a UNC prefix.
func applyRevealCmdLine(cmd *exec.Cmd, exe string, candidate revealCommand) {
	if !candidate.windowsExplorer {
		return
	}

	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: windowsExplorerCmdLine(exe, candidate.targetPath, candidate.isDir),
	}
}

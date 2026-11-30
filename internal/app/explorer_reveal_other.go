//go:build !windows

package app

import "os/exec"

func applyRevealCmdLine(_ *exec.Cmd, _ string, _ revealCommand) {}

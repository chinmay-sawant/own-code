//go:build !windows

package agenttools

import "os/exec"

func hideConsoleWindow(_ *exec.Cmd) {}

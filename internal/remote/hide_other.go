//go:build !windows

package remote

import "os/exec"

func hideWindow(_ *exec.Cmd) {}

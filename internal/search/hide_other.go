//go:build !windows

package search

import "os/exec"

func hideConsoleWindow(_ *exec.Cmd) {}

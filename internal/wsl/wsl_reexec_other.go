//go:build !windows

package wsl

import "flag"

// AddWSLFlags registers nothing outside Windows; the WSL host client only
// runs on Windows, so other platforms take no -wsl or -wsl-bin flags.
func AddWSLFlags(_ *flag.FlagSet) {}

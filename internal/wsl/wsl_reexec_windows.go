//go:build windows

package wsl

import "flag"

// wslEnabled backs the -wsl flag: allow WSL folders to open through a
// headless host running inside the distro.
var wslEnabled bool //nolint:gochecknoglobals // -wsl flag backing store, read once at startup

// wslBin backs the -wsl-bin flag: the Linux companion binary path inside
// WSL. Empty means the companion sits next to this executable.
var wslBin string //nolint:gochecknoglobals // -wsl-bin flag backing store, read once at startup

// wslExeSuffix is the Windows executable extension stripped from this
// binary's path to locate the Linux companion sitting next to it.
const wslExeSuffix = ".exe"

// AddWSLFlags registers the WSL flags: -wsl (default true) lets WSL folders
// run their workspace tools in a headless Linux host while the window stays
// on Windows, and -wsl-bin names that Linux companion binary inside WSL.
func AddWSLFlags(fs *flag.FlagSet) {
	fs.BoolVar(&wslEnabled, "wsl", true, "run WSL folders through a headless host inside the distro (the window and rendering stay on Windows)")
	fs.StringVar(&wslBin, "wsl-bin", "", "Linux companion binary path inside WSL; empty means the companion sits next to this executable")
}

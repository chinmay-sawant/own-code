package app

import (
	"errors"
	"runtime"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// WSL host test seams. runtime.GOOS and the wsl package are stubbed in tests
// so the Windows-only decision stays testable on Linux.
var (
	wslHandoffGOOS      = runtime.GOOS                //nolint:gochecknoglobals // stubbed in tests
	wslHandoffAvailable = wsl.Available               //nolint:gochecknoglobals // stubbed in tests
	wslHandoffEnabled   = wsl.Enabled                 //nolint:gochecknoglobals // stubbed in tests
	wslHostConnect      = func(distro string) error { //nolint:gochecknoglobals // stubbed in tests
		remote.Retry(distro)
		_, err := remote.Connect(distro)
		return err
	}
	sshHostConnect = func(target string) error { //nolint:gochecknoglobals // stubbed in tests
		remote.RetrySSH(target)
		_, err := remote.ConnectSSH(target)
		return err
	}
)

// wslHandoffTarget maps a Windows-side pick to its WSL destination. It
// reports ok only when the host is Windows, WSL is installed and enabled
// (-wsl), and root is a non-blocked WSL network path. Blocked roots (the
// distro list, a bare distro root) are not targets: the caller shows the
// "pick a folder inside" alert instead.
func wslHandoffTarget(root string) (distro, linuxPath string, ok bool) {
	if wslHandoffGOOS != "windows" {
		return "", "", false
	}
	if !wslHandoffAvailable() || !wslHandoffEnabled() {
		return "", "", false
	}
	trimmed := strings.TrimSpace(root)
	if trimmed == "" || blockedProjectRoot(trimmed) {
		return "", "", false
	}
	distro, linuxPath, isWSL := wsl.ParseWSLRoot(trimmed)
	if !isWSL {
		return "", "", false
	}
	return distro, linuxPath, true
}

// ensureWSLHost starts the headless host inside the distro for a WSL pick,
// the way VS Code Remote WSL starts its server. The Windows window stays
// open and keeps rendering; every workspace operation under \\wsl$\<distro>
// is then served by the host over wsl.exe's stdio. It reports handled true
// only when starting failed hard and an alert was shown, so the caller must
// not open the project. When no Linux companion binary exists it reports
// false and the project opens through the plain \\wsl$ share, as before.
func (a *App) ensureWSLHost(root string) bool {
	distro, _, ok := wslHandoffTarget(root)
	if !ok {
		return false
	}
	if err := wslHostConnect(distro); err != nil {
		if errors.Is(err, remote.ErrNoHost) {
			a.wslNote = "WSL host unavailable (" + err.Error() + "); using the Windows share instead"
			return false
		}
		a.fileAlert = "Could not start the WSL host: " + err.Error()
		if a.page != nil {
			a.refresh()
		}
		return true
	}
	a.wslNote = ""
	return false
}

// ensureSSHHost connects the headless host over SSH for an ssh:// project
// pick. It reports handled true when connecting failed and an alert was shown,
// so the caller must not open the project.
func (a *App) ensureSSHHost(root string) bool {
	trimmed := strings.TrimSpace(root)
	if trimmed == "" || blockedProjectRoot(trimmed) || !remote.SSHEnabled() {
		return false
	}
	target, _, ok := remote.ParseSSHPath(trimmed)
	if !ok {
		return false
	}
	if err := sshHostConnect(target); err != nil {
		a.fileAlert = "Could not connect to SSH host " + target + ": " + err.Error()
		if a.page != nil {
			a.refresh()
		}
		return true
	}
	return false
}

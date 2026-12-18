package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/remote"
	"github.com/chinmay-sawant/own-code/internal/wsl"
)

func pipeAppSSHHost(t *testing.T) {
	t.Helper()
	wasEnabled := remote.SSHEnabled()
	oldDial := remote.DialSSH
	remote.EnableSSH(true)
	remote.DialSSH = func(string) (*remote.Client, error) {
		cr, sw := io.Pipe()
		sr, cw := io.Pipe()
		go func() { _ = remote.Serve(sr, sw); _ = sw.Close() }()
		return remote.NewClient(cr, cw, func() error {
			_ = cw.Close()
			_ = cr.Close()
			return nil
		})
	}
	t.Cleanup(func() {
		remote.CloseAll()
		remote.DialSSH = oldDial
		remote.EnableSSH(wasEnabled)
	})
}

func stubWSLHandoff(goos string, avail, enabled bool, spawnErr error) func() {
	oldGOOS, oldAvail, oldEnabled, oldSpawn := wslHandoffGOOS, wslHandoffAvailable, wslHandoffEnabled, wslHostConnect
	oldList := listWSLDistros
	wslHandoffGOOS = goos
	wslHandoffAvailable = func() bool { return avail }
	wslHandoffEnabled = func() bool { return enabled }
	wslHostConnect = func(string) error { return spawnErr }
	return func() {
		wslHandoffGOOS, wslHandoffAvailable, wslHandoffEnabled, wslHostConnect = oldGOOS, oldAvail, oldEnabled, oldSpawn
		listWSLDistros = oldList
	}
}

func TestBrowseUpWSLLevels(t *testing.T) {
	next, ok := browseUpTarget(`\\wsl$`)
	if !ok || next != "" {
		t.Fatalf("Up from WSL list = %q,%v; want empty,true", next, ok)
	}
	next, ok = browseUpTarget(`\\wsl$\Ubuntu`)
	if !ok || next != wsl.WSLDistrosRoot {
		t.Fatalf("Up from distro root = %q,%v; want sentinel", next, ok)
	}
	next, ok = browseUpTarget(`\\wsl$\Ubuntu\home\user`)
	if !ok || next != `\\wsl$\Ubuntu\home` {
		t.Fatalf("Up from nested = %q,%v; want parent", next, ok)
	}
	next, ok = browseUpTarget(`\\wsl$\Ubuntu\home`)
	if !ok || next != `\\wsl$\Ubuntu` {
		t.Fatalf("Up to distro = %q,%v", next, ok)
	}
}

func TestBrowseParentWSL(t *testing.T) {
	if got := browseParentDir(`\\wsl$\Ubuntu`); got != wsl.WSLDistrosRoot {
		t.Fatalf("parent distro root = %q", got)
	}
	if got := browseParentDir(`\\wsl$\Ubuntu\home\user\`); got != `\\wsl$\Ubuntu\home` {
		t.Fatalf("parent nested = %q", got)
	}
}

func TestBlockedWSLRoots(t *testing.T) {
	for _, p := range []string{`\\wsl$`, `\\wsl$\Ubuntu`, `\\wsl$\Ubuntu\`} {
		if !blockedProjectRoot(p) {
			t.Errorf("blockedProjectRoot(%q) = false, want true", p)
		}
	}
	if blockedProjectRoot(`\\wsl$\Ubuntu\home\user`) {
		t.Error("blocked nested WSL path, want false")
	}
}

func TestBrowseDisplayWSL(t *testing.T) {
	a := &App{browseRoot: `\\wsl$`}
	if got := a.browseDisplayName(); got != "WSL" {
		t.Fatalf("display sentinel = %q, want WSL", got)
	}
	a.browseRoot = `\\wsl$\Ubuntu`
	if got := a.browseDisplayName(); got != "Ubuntu" {
		t.Fatalf("display distro = %q", got)
	}
	a.browseRoot = `\\wsl$\Ubuntu\home\user`
	if got := a.browseDisplayName(); got != "user" {
		t.Fatalf("display nested = %q", got)
	}
}

func TestBrowseWSLDistroRowsStub(t *testing.T) {
	restore := stubWSLHandoff("windows", true, true, nil)
	defer restore()
	listWSLDistros = func() []string { return []string{"Ubuntu", "Debian"} }
	a := &App{browseRoot: wsl.WSLDistrosRoot}
	rows := a.browseAllEntries()
	if len(rows) != 2 || rows[0].Name != "Debian" || rows[1].Name != "Ubuntu" {
		t.Fatalf("distro rows = %+v, want sorted Debian,Ubuntu", rows)
	}
	if rows[0].Path != `\\wsl$\Debian` {
		t.Fatalf("distro path = %q", rows[0].Path)
	}
}

func TestWSLHandoffTarget(t *testing.T) {
	restore := stubWSLHandoff("windows", true, true, nil)
	defer restore()
	distro, linuxPath, ok := wslHandoffTarget(`\\wsl$\Ubuntu\home\user`)
	if !ok || distro != "Ubuntu" || linuxPath != "/home/user" {
		t.Fatalf("handoff target = %q,%q,%v", distro, linuxPath, ok)
	}
	if _, _, ok := wslHandoffTarget(`C:\Users\name`); ok {
		t.Fatal("drive path should not handoff")
	}
	if _, _, ok := wslHandoffTarget(`\\wsl$\Ubuntu`); ok {
		t.Fatal("bare distro root is blocked, should not handoff")
	}
}

func TestWSLHandoffGating(t *testing.T) {
	for _, tc := range []struct {
		name           string
		goos           string
		avail, enabled bool
		want           bool
	}{
		{"linux host", "linux", true, true, false},
		{"no wsl", "windows", false, true, false},
		{"flag off", "windows", true, false, false},
		{"windows ready", "windows", true, true, true},
	} {
		restore := stubWSLHandoff(tc.goos, tc.avail, tc.enabled, nil)
		_, _, ok := wslHandoffTarget(`\\wsl$\Ubuntu\home\user`)
		restore()
		if ok != tc.want {
			t.Errorf("%s: ok=%v want %v", tc.name, ok, tc.want)
		}
	}
}

func TestEnsureWSLHost(t *testing.T) {
	restore := stubWSLHandoff("windows", true, true, nil)
	defer restore()
	called := ""
	wslHostConnect = func(distro string) error {
		called = distro
		return nil
	}
	a := &App{}
	if a.ensureWSLHost(`\\wsl$\Ubuntu\home\user`) {
		t.Fatal("a started host must let the project open in this window (handled=false)")
	}
	if called != "Ubuntu" {
		t.Fatalf("connect called with %q", called)
	}
	wslHostConnect = func(string) error { return remote.ErrNoHost }
	a = &App{}
	if a.ensureWSLHost(`\\wsl$\Ubuntu\home\user`) {
		t.Fatal("missing companion binary should fall back to native open (handled=false)")
	}
	if a.fileAlert != "" || a.wslNote == "" {
		t.Fatalf("missing host: alert=%q note=%q", a.fileAlert, a.wslNote)
	}
	wslHostConnect = func(string) error { return errors.New("boom") }
	a = &App{}
	if !a.ensureWSLHost(`\\wsl$\Ubuntu\home\user`) {
		t.Fatal("a hard start error should report handled")
	}
	if a.fileAlert == "" {
		t.Fatal("start error should set fileAlert")
	}
	a = &App{}
	if a.ensureWSLHost(`C:\Users\name`) {
		t.Fatal("native path should not start a host")
	}
}

func TestBlockedSSHRoots(t *testing.T) {
	for _, p := range []string{"ssh://host", "ssh://host/", "ssh://user@host:2222", "ssh://"} {
		if !blockedProjectRoot(p) {
			t.Errorf("blockedProjectRoot(%q) = false, want true", p)
		}
	}
	if blockedProjectRoot("ssh://user@host/workspace") {
		t.Error("blockedProjectRoot(ssh://user@host/workspace) = true, want false")
	}
}

func TestBrowseParentAndUpSSH(t *testing.T) {
	if got := browseParentDir("ssh://user@host/workspace/sub"); got != "ssh://user@host/workspace" {
		t.Fatalf("browseParentDir nested = %q", got)
	}
	if got := browseParentDir("ssh://user@host/workspace"); got != "ssh://user@host/" {
		t.Fatalf("browseParentDir top folder = %q", got)
	}
	if got := browseParentDir("ssh://user@host/"); got != "ssh://user@host/" {
		t.Fatalf("browseParentDir host root = %q", got)
	}

	next, ok := browseUpTarget("ssh://user@host/workspace/sub")
	if !ok || next != "ssh://user@host/workspace" {
		t.Fatalf("browseUpTarget nested = %q,%v", next, ok)
	}
	next, ok = browseUpTarget("ssh://user@host/workspace")
	if !ok || next != "ssh://user@host/" {
		t.Fatalf("browseUpTarget top folder = %q,%v", next, ok)
	}
	next, ok = browseUpTarget("ssh://user@host/")
	if ok || next != "ssh://user@host/" {
		t.Fatalf("browseUpTarget host root = %q,%v", next, ok)
	}
}

func TestEnsureSSHHostAndSwitchProject(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	pipeAppSSHHost(t)

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Failure path sets fileAlert and reports handled=true.
	oldConnect := sshHostConnect
	sshHostConnect = func(string) error { return errors.New("ssh unreachable") }
	a := &App{}
	if !a.ensureSSHHost("ssh://user@host-fail/workspace") {
		sshHostConnect = oldConnect
		t.Fatal("failed SSH connect should report handled=true")
	}
	if a.fileAlert == "" {
		sshHostConnect = oldConnect
		t.Fatal("failed SSH connect should set fileAlert")
	}
	sshHostConnect = oldConnect

	// Success path through switchProject over in-process pipe SSH host.
	app, err := New("")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx := context.Background()
	sshRoot := "ssh://user@host-switch" + filepath.ToSlash(dir)
	remote.RetrySSH("user@host-switch")

	if err := app.switchProject(ctx, "ssh://user@host-switch"); err != nil {
		t.Fatal(err)
	}
	if app.fileAlert == "" || app.ws.Root != "sample" {
		t.Fatalf("bare ssh://host should be blocked; alert=%q root=%q", app.fileAlert, app.ws.Root)
	}

	if err := app.switchProject(ctx, sshRoot); err != nil {
		t.Fatal(err)
	}
	if app.ws.Sample || app.ws.Root != sshRoot {
		t.Fatalf("ws = (Sample=%v, Root=%q), want (false, %q)", app.ws.Sample, app.ws.Root, sshRoot)
	}
	if app.ws.ByPath["main.go"] == nil {
		t.Fatalf("expected main.go in remote SSH workspace, got %+v", app.ws.ByPath)
	}

	app.browseRoot = sshRoot
	rows := app.browseAllEntries()
	if len(rows) != 1 || rows[0].Name != "sub" || rows[0].Path != sshRoot+"/sub" {
		t.Fatalf("browseAllEntries on SSH root = %+v", rows)
	}
}

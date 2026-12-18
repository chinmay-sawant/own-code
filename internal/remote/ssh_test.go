package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func pipeSSHHost(t *testing.T) {
	t.Helper()
	wasEnabled := SSHEnabled()
	EnableSSH(true)
	DialSSH = func(string) (*Client, error) {
		cr, sw := io.Pipe()
		sr, cw := io.Pipe()
		go func() { _ = Serve(sr, sw); _ = sw.Close() }()
		return NewClient(cr, cw, func() error {
			_ = cw.Close()
			_ = cr.Close()
			return nil
		})
	}
	t.Cleanup(func() {
		CloseAll()
		regMu.Lock()
		sessions = map[string]*session{}
		regMu.Unlock()
		DialSSH = launchSSH
		EnableSSH(wasEnabled)
	})
}

func TestParseSSHPath(t *testing.T) {
	tests := []struct {
		name       string
		in         string
		wantTarget string
		wantPath   string
		wantOK     bool
	}{
		{name: "host root slash", in: "ssh://devbox/", wantTarget: "devbox", wantPath: "/", wantOK: true},
		{name: "host bare", in: "ssh://devbox", wantTarget: "devbox", wantPath: "/", wantOK: true},
		{name: "user host subpath", in: "ssh://alice@devbox/home/alice/repo", wantTarget: "alice@devbox", wantPath: "/home/alice/repo", wantOK: true},
		{name: "user host port subpath", in: "ssh://alice@devbox:2222/var/log/app.log", wantTarget: "alice@devbox:2222", wantPath: "/var/log/app.log", wantOK: true},
		{name: "normalize slashes", in: "ssh://devbox:22//a///b/", wantTarget: "devbox:22", wantPath: "/a/b", wantOK: true},
		{name: "backslashes normalized", in: `ssh://devbox/a\b\c`, wantTarget: "devbox", wantPath: "/a/b/c", wantOK: true},
		{name: "spaces in remote path", in: "ssh://devbox/dir with spaces/file.txt", wantTarget: "devbox", wantPath: "/dir with spaces/file.txt", wantOK: true},
		{name: "ipv6 bracketed port", in: "ssh://[::1]:2222/tmp", wantTarget: "[::1]:2222", wantPath: "/tmp", wantOK: true},
		{name: "ipv6 user", in: "ssh://alice@[2001:db8::1]/srv", wantTarget: "alice@[2001:db8::1]", wantPath: "/srv", wantOK: true},
		{name: "uppercase scheme", in: "SSH://devbox/tmp", wantTarget: "devbox", wantPath: "/tmp", wantOK: true},

		// Security / flag & injection rejections.
		{name: "flag injection host", in: "ssh://-oProxyCommand=id/tmp", wantOK: false},
		{name: "flag injection user", in: "ssh://-Jjump@host/tmp", wantOK: false},
		{name: "flag injection host after user", in: "ssh://alice@-oProxyCommand=id/tmp", wantOK: false},
		{name: "whitespace in host", in: "ssh://host name/tmp", wantOK: false},
		{name: "newline in target", in: "ssh://host\n/tmp", wantOK: false},
		{name: "newline in path", in: "ssh://host/tmp\nrm", wantOK: false},
		{name: "nul in path", in: "ssh://host/tmp\x00", wantOK: false},
		{name: "shell metachar host", in: "ssh://host;id/tmp", wantOK: false},
		{name: "subshell host", in: "ssh://host$(id)/tmp", wantOK: false},

		// Malformed targets & non-SSH paths.
		{name: "empty authority", in: "ssh://", wantOK: false},
		{name: "missing host", in: "ssh:///abs/path", wantOK: false},
		{name: "empty user", in: "ssh://@host/tmp", wantOK: false},
		{name: "empty host after user", in: "ssh://alice@/tmp", wantOK: false},
		{name: "empty port", in: "ssh://host:/tmp", wantOK: false},
		{name: "non-numeric port", in: "ssh://host:abc/tmp", wantOK: false},
		{name: "port zero", in: "ssh://host:0/tmp", wantOK: false},
		{name: "port overflow", in: "ssh://host:65536/tmp", wantOK: false},
		{name: "unbracketed colons", in: "ssh://a:b:c/tmp", wantOK: false},
		{name: "unclosed bracket", in: "ssh://[::1/tmp", wantOK: false},
		{name: "invalid bracketed ip", in: "ssh://[notanip]/tmp", wantOK: false},
		{name: "empty", in: "", wantOK: false},
		{name: "local posix", in: "/local/path", wantOK: false},
		{name: "windows path", in: `C:\Users\alice`, wantOK: false},
		{name: "wsl path", in: `\\wsl$\Ubuntu\home`, wantOK: false},
		{name: "http url", in: "http://example.com/a", wantOK: false},
		{name: "single slash scheme", in: "ssh:/host/a", wantOK: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target, remotePath, ok := ParseSSHPath(tc.in)
			if ok != tc.wantOK || target != tc.wantTarget || remotePath != tc.wantPath {
				t.Fatalf("ParseSSHPath(%q) = (%q, %q, %v), want (%q, %q, %v)",
					tc.in, target, remotePath, ok, tc.wantTarget, tc.wantPath, tc.wantOK)
			}
			if IsSSHPath(tc.in) != tc.wantOK {
				t.Fatalf("IsSSHPath(%q) = %v, want %v", tc.in, IsSSHPath(tc.in), tc.wantOK)
			}
		})
	}
}

func TestSSHRoundTripVFSAndRouting(t *testing.T) {
	pipeSSHHost(t)
	dir := t.TempDir()
	prefix := "ssh://alice@devbox:2222"
	uiDir := prefix + filepath.ToSlash(dir)

	if !IsRemotePath(uiDir) {
		t.Fatalf("IsRemotePath(%q) = false, want true", uiDir)
	}

	if err := MkdirAll(uiDir+"/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	uiFile := uiDir + "/sub/hello.txt"
	if err := WriteFile(uiFile, []byte("ssh-data"), 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(uiFile)
	if err != nil || string(got) != "ssh-data" {
		t.Fatalf("ReadFile = %q, %v", got, err)
	}
	fi, err := Stat(uiFile)
	if err != nil || fi.Size() != 8 || fi.IsDir() || fi.Name() != "hello.txt" {
		t.Fatalf("Stat = %v, %v", fi, err)
	}
	ents, err := ReadDir(uiDir)
	if err != nil || len(ents) != 1 || !ents[0].IsDir() || ents[0].Name() != "sub" {
		t.Fatalf("ReadDir = %v, %v", ents, err)
	}

	realUI, err := EvalSymlinks(uiFile)
	if err != nil || !IsSSHPath(realUI) {
		t.Fatalf("EvalSymlinks = %q, %v", realUI, err)
	}
	if sole, ok := SoleHostUIPath("/etc/hosts"); !ok || sole != prefix+"/etc/hosts" {
		t.Fatalf("SoleHostUIPath = (%q, %v)", sole, ok)
	}
	if mapped := UIPathFor(uiDir, "/var/tmp"); mapped != prefix+"/var/tmp" {
		t.Fatalf("UIPathFor = %q", mapped)
	}
	if home, err := HomeDir(uiDir); err != nil || !strings.HasPrefix(home, prefix+"/") {
		t.Fatalf("HomeDir = %q, %v", home, err)
	}
	if _, err := LookPath(uiDir, "sh"); err != nil {
		t.Fatalf("LookPath = %v", err)
	}

	var pe *fs.PathError
	if _, err := ReadFile(uiDir + "/missing"); !errors.As(err, &pe) || pe.Path != uiDir+"/missing" {
		t.Fatalf("missing ReadFile error = %v", err)
	}

	// EnableSSH(false) disables routing until re-enabled.
	EnableSSH(false)
	if SSHEnabled() {
		t.Fatal("SSHEnabled() should be false")
	}
	if IsRemotePath(uiDir) {
		t.Fatal("IsRemotePath should be false when SSH is disabled")
	}
	EnableSSH(true)
}

func TestSSHCommandContextAndPTY(t *testing.T) {
	pipeSSHHost(t)
	dir := t.TempDir()
	uiDir := "ssh://bob@buildbox" + filepath.ToSlash(dir)

	cmd := CommandContext(context.Background(), "sh", "-c", "pwd; echo err >&2; read line; echo got:$line; exit 3")
	cmd.Dir = uiDir
	cmd.Stdin = strings.NewReader("ping\n")
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &outBuf, &errBuf
	err := cmd.Run()
	if code, ok := ExitCode(err); !ok || code != 3 {
		t.Fatalf("ExitCode = (%d, %v), err=%v", code, ok, err)
	}
	if !cmd.IsRemote() {
		t.Fatal("expected command to run remotely")
	}
	if !strings.Contains(outBuf.String(), dir) || !strings.Contains(outBuf.String(), "got:ping") {
		t.Fatalf("stdout = %q", outBuf.String())
	}
	if strings.TrimSpace(errBuf.String()) != "err" {
		t.Fatalf("stderr = %q", errBuf.String())
	}

	// UI path arguments are rewritten for the remote host.
	c2 := CommandContext(context.Background(), "ls", uiDir)
	c2.Dir = uiDir
	if _, err := c2.CombinedOutput(); err != nil {
		t.Fatalf("ls with ssh UI path arg: %v", err)
	}

	// Context cancellation stops remote command.
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	c3 := CommandContext(ctx, "sleep", "30")
	c3.Dir = uiDir
	if err := c3.Run(); err == nil {
		t.Fatal("expected canceled sleep to fail")
	}

	// PTY over SSH.
	pty, err := StartPTY(uiDir, []string{"/bin/sh"}, nil, 90, 25)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pty.Write([]byte("pwd; stty size; exit 5\n")); err != nil {
		t.Fatal(err)
	}
	var ptyOut bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = io.Copy(&ptyOut, pty); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pty never closed")
	}
	if !strings.Contains(ptyOut.String(), dir) || !strings.Contains(ptyOut.String(), "25 90") {
		t.Fatalf("pty output = %q", ptyOut.String())
	}
	if code, ok := ExitCode(pty.Wait()); !ok || code != 5 {
		t.Fatalf("pty wait = %v", pty.Wait())
	}
	_ = pty.Close()
}

func TestSSHBackoffRetryConnectTargetAndCloseAll(t *testing.T) {
	wasEnabled := SSHEnabled()
	EnableSSH(true)
	t.Cleanup(func() {
		CloseAll()
		regMu.Lock()
		sessions = map[string]*session{}
		regMu.Unlock()
		DialSSH = launchSSH
		EnableSSH(wasEnabled)
	})

	dialErr := errors.New("dial boom")
	calls := 0
	shouldFail := true
	DialSSH = func(string) (*Client, error) {
		calls++
		if shouldFail {
			return nil, dialErr
		}
		cr, sw := io.Pipe()
		sr, cw := io.Pipe()
		go func() { _ = Serve(sr, sw); _ = sw.Close() }()
		return NewClient(cr, cw, func() error {
			_ = cw.Close()
			_ = cr.Close()
			return nil
		})
	}

	if _, err := ConnectTarget("ssh://alice@host1:2222/tmp"); !errors.Is(err, dialErr) {
		t.Fatalf("first ConnectTarget err = %v, want %v", err, dialErr)
	}
	if _, err := ConnectSSH("alice@host1:2222"); !errors.Is(err, dialErr) {
		t.Fatalf("backed-off ConnectSSH err = %v, want %v", err, dialErr)
	}
	if calls != 1 {
		t.Fatalf("dial calls during backoff = %d, want 1", calls)
	}

	shouldFail = false
	RetrySSH("alice@host1:2222")
	cl, err := ConnectTarget("alice@host1:2222")
	if err != nil {
		t.Fatalf("ConnectTarget after RetrySSH = %v", err)
	}
	if calls != 2 || !cl.Alive() || cl.SSHTarget != "alice@host1:2222" {
		t.Fatalf("unexpected client state: calls=%d alive=%v target=%q", calls, cl.Alive(), cl.SSHTarget)
	}

	if _, err := ConnectTarget("ssh://-oProxyCommand=id/tmp"); err == nil {
		t.Fatal("expected invalid ssh target error")
	}

	CloseAll()
	if cl.Alive() {
		t.Fatal("client still alive after CloseAll")
	}
}

func TestSSHArgsConstruction(t *testing.T) {
	t.Setenv(sshRemoteBinEnv, "")
	got, err := sshArgs("alice@devbox:2222")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-T", "-o", "BatchMode=yes", "-p", "2222", "--", "alice@devbox", "own-code -remote-server"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sshArgs = %#v, want %#v", got, want)
	}

	got, err = sshArgs("devbox")
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"-T", "-o", "BatchMode=yes", "--", "devbox", "own-code -remote-server"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sshArgs = %#v, want %#v", got, want)
	}

	got, err = sshArgs("[::1]:2222")
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"-T", "-o", "BatchMode=yes", "-p", "2222", "--", "::1", "own-code -remote-server"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sshArgs ipv6 = %#v, want %#v", got, want)
	}

	t.Setenv(sshRemoteBinEnv, "/opt/bin/own-code")
	got, err = sshArgs("devbox")
	if err != nil {
		t.Fatal(err)
	}
	if got[len(got)-1] != "/opt/bin/own-code -remote-server" {
		t.Fatalf("custom remote bin cmd = %q", got[len(got)-1])
	}

	t.Setenv(sshRemoteBinEnv, "/opt/my app/own-code")
	got, err = sshArgs("devbox")
	if err != nil {
		t.Fatal(err)
	}
	if got[len(got)-1] != "'/opt/my app/own-code' -remote-server" {
		t.Fatalf("quoted remote bin cmd = %q", got[len(got)-1])
	}

	t.Setenv(sshRemoteBinEnv, "-badbin")
	if _, err := sshArgs("devbox"); err == nil {
		t.Fatal("expected error for leading dash remote bin")
	}

	t.Setenv(sshRemoteBinEnv, "")
	if _, err := sshArgs("-oProxyCommand=calc"); err == nil {
		t.Fatal("expected error for flag injection target")
	}
}

func TestSSHHelperProcess(t *testing.T) {
	if os.Getenv("OWNCODE_SSH_TEST_HELPER") != "1" {
		return
	}
	_ = Serve(os.Stdin, os.Stdout)
	os.Exit(0)
}

func TestLaunchSSHProcessHandshake(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake ssh script test")
	}
	wasEnabled := SSHEnabled()
	EnableSSH(true)
	DialSSH = launchSSH
	t.Cleanup(func() {
		CloseAll()
		regMu.Lock()
		sessions = map[string]*session{}
		regMu.Unlock()
		DialSSH = launchSSH
		sshBinary = "ssh"
		EnableSSH(wasEnabled)
	})

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binDir := t.TempDir()
	argsFile := filepath.Join(binDir, "args.txt")
	fakeSSH := filepath.Join(binDir, "ssh")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$@\" > \"$OWNCODE_SSH_ARGS_FILE\"\n" +
		"export OWNCODE_SSH_TEST_HELPER=1\n" +
		"exec \"$OWNCODE_SSH_HELPER_EXE\" -test.run=^TestSSHHelperProcess$\n"
	if err := os.WriteFile(fakeSSH, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("OWNCODE_SSH_ARGS_FILE", argsFile)
	t.Setenv("OWNCODE_SSH_HELPER_EXE", exe)
	t.Setenv(sshRemoteBinEnv, "/usr/local/bin/own-code")

	workDir := t.TempDir()
	uiFile := "ssh://alice@fakebox:2222" + workDir + "/hello.txt"
	if err := WriteFile(uiFile, []byte("from-real-proc"), 0o644); err != nil {
		t.Fatalf("WriteFile via fake ssh process: %v", err)
	}
	got, err := ReadFile(uiFile)
	if err != nil || string(got) != "from-real-proc" {
		t.Fatalf("ReadFile via fake ssh process = %q, %v", got, err)
	}

	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	gotArgs := strings.Split(strings.TrimSuffix(string(rawArgs), "\n"), "\n")
	wantArgs := []string{"-T", "-o", "BatchMode=yes", "-p", "2222", "--", "alice@fakebox", "/usr/local/bin/own-code -remote-server"}
	if !reflect.DeepEqual(gotArgs, wantArgs) {
		t.Fatalf("spawned ssh args = %#v, want %#v", gotArgs, wantArgs)
	}

	CloseAll()
}

func TestLaunchSSHFailureIncludesStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fake ssh script test")
	}
	prevBin := sshBinary
	t.Cleanup(func() { sshBinary = prevBin })

	failSSH := filepath.Join(t.TempDir(), "fail-ssh")
	if err := os.WriteFile(failSSH, []byte("#!/bin/sh\necho 'Permission denied (publickey).' >&2\nexit 255\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	sshBinary = failSSH

	_, err := launchSSH("alice@deniedbox")
	if !errors.Is(err, ErrNoHost) || !strings.Contains(err.Error(), "Permission denied (publickey).") {
		t.Fatalf("launchSSH failure = %v, want ErrNoHost with stderr detail", err)
	}
}

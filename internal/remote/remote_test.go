package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/chinmay-sawant/own-code/internal/agentstore"
)

// pipeHost wires a client to an in-process Serve, so tests exercise the real
// protocol without wsl.exe. UI paths \\wsl$\Test\<abs> map to host <abs>.
func pipeHost(t *testing.T) {
	t.Helper()
	forceEnabled = true
	Dial = func(string) (*Client, error) {
		cr, sw := io.Pipe()
		sr, cw := io.Pipe()
		go func() { _ = Serve(sr, sw); _ = sw.Close() }()
		return NewClient(cr, cw, func() error { _ = cw.Close(); return nil })
	}
	t.Cleanup(func() {
		CloseAll()
		regMu.Lock()
		sessions = map[string]*session{}
		regMu.Unlock()
		forceEnabled = false
		Dial = launch
	})
}

func uiPath(p string) string {
	return `\\wsl$\Test` + strings.ReplaceAll(p, "/", `\`)
}

func TestFilesRoundTrip(t *testing.T) {
	pipeHost(t)
	dir := t.TempDir()
	ui := uiPath(dir)

	if err := MkdirAll(ui+`\a\b`, 0o755); err != nil {
		t.Fatal(err)
	}
	f := ui + `\a\b\x.txt`
	if err := WriteFile(f, []byte("hello"), 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := ReadFile(f)
	if err != nil || string(got) != "hello" {
		t.Fatalf("ReadFile = %q, %v", got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a/b/x.txt")); string(b) != "hello" {
		t.Fatalf("file not written on the host side: %q", b)
	}
	capped, _ := ReadFileCapped(f, 2)
	if string(capped) != "he" {
		t.Fatalf("capped = %q", capped)
	}
	fi, err := Stat(f)
	if err != nil || fi.Size() != 5 || fi.IsDir() || fi.Name() != "x.txt" {
		t.Fatalf("Stat = %v, %v", fi, err)
	}
	ents, err := ReadDir(ui + `\a`)
	if err != nil || len(ents) != 1 || !ents[0].IsDir() || ents[0].Name() != "b" {
		t.Fatalf("ReadDir = %v, %v", ents, err)
	}
	if err := Rename(f, ui+`\a\y.txt`); err != nil {
		t.Fatal(err)
	}
	if _, err := Stat(f); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("want ErrNotExist after rename, got %v", err)
	}
	if _, err := ReadFile(ui + `\missing`); !os.IsNotExist(err) {
		t.Fatalf("os.IsNotExist must hold for host errors: %v", err)
	}
	var pe *fs.PathError
	if _, err := ReadFile(ui + `\missing`); !errors.As(err, &pe) || pe.Path != ui+`\missing` {
		t.Fatalf("error should carry the UI path, got %v", err)
	}
	if err := RemoveAll(ui + `\a`); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a")); !os.IsNotExist(err) {
		t.Fatal("RemoveAll did not remove on host")
	}
	if err := Rename(ui+`\q`, filepath.Join(dir, "z")); err == nil {
		t.Fatal("cross-boundary rename must fail")
	}
}

func TestLocalPathsStayLocal(t *testing.T) {
	pipeHost(t)
	dir := t.TempDir()
	p := filepath.Join(dir, "l.txt")
	if err := WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(p); err != nil || string(b) != "x" {
		t.Fatal(err)
	}
	if IsRemotePath(p) {
		t.Fatal("local path routed to host")
	}
}

func TestCommandRunsOnHost(t *testing.T) {
	pipeHost(t)
	dir := t.TempDir()
	cmd := Command("sh", "-c", `pwd; echo err >&2; read x; echo got:$x; exit 3`)
	cmd.Dir = uiPath(dir)
	cmd.Stdin = strings.NewReader("hi\n")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if code, ok := ExitCode(err); !ok || code != 3 {
		t.Fatalf("exit = %v", err)
	}
	if !cmd.IsRemote() {
		t.Fatal("command did not run on host")
	}
	if !strings.Contains(out.String(), dir) || !strings.Contains(out.String(), "got:hi") {
		t.Fatalf("stdout = %q", out.String())
	}
	if strings.TrimSpace(errb.String()) != "err" {
		t.Fatalf("stderr = %q", errb.String())
	}

	// UNC arguments are rewritten for the host.
	o, err := CommandContext(context.Background(), "ls", uiPath(dir)).CombinedOutput()
	_ = o
	_ = err
	c2 := CommandContext(context.Background(), "ls", uiPath(dir))
	c2.Dir = uiPath(dir)
	if _, err := c2.CombinedOutput(); err != nil {
		t.Fatalf("ls with UI path arg: %v", err)
	}
}

func TestCommandContextKills(t *testing.T) {
	pipeHost(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	cmd := CommandContext(ctx, "sleep", "30")
	cmd.Dir = uiPath(t.TempDir())
	start := time.Now()
	err := cmd.Run()
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("sleep not killed: %v after %v", err, time.Since(start))
	}
}

func TestStdoutPipeStreams(t *testing.T) {
	pipeHost(t)
	cmd := Command("sh", "-c", "cat")
	cmd.Dir = uiPath(t.TempDir())
	in, _ := cmd.StdinPipe()
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_, _ = in.Write([]byte("ping\n"))
	buf := make([]byte, 5)
	if _, err := io.ReadFull(out, buf); err != nil || string(buf) != "ping\n" {
		t.Fatalf("echo = %q, %v", buf, err)
	}
	_ = in.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestWatcherOnHost(t *testing.T) {
	pipeHost(t)
	dir := t.TempDir()
	w, err := NewWatcher(uiPath(dir), 64)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	if err := w.Add(uiPath(dir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "n.txt"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-w.Events:
		if ev.Name != uiPath(dir)+`\n.txt` || ev.Op&fsnotify.Create == 0 {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no event from host watcher")
	}
}

func TestHostGoneFailsCalls(t *testing.T) {
	pipeHost(t)
	cl, err := Connect("Test")
	if err != nil {
		t.Fatal(err)
	}
	_ = cl.Close()
	if cl.Alive() {
		t.Fatal("closed client still alive")
	}
}

func TestPTYShellOnHost(t *testing.T) {
	pipeHost(t)
	dir := t.TempDir()
	p, err := StartPTY(uiPath(dir), []string{"/bin/sh"}, nil, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Write([]byte("pwd; stty size; exit 4\n")); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = io.Copy(&got, p); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("pty never closed")
	}
	if !strings.Contains(got.String(), dir) || !strings.Contains(got.String(), "30 100") {
		t.Fatalf("pty output = %q", got.String())
	}
	if code, ok := ExitCode(p.Wait()); !ok || code != 4 {
		t.Fatalf("exit = %v", p.Wait())
	}
	_ = p.Close()
}

func TestHistoryFromHostProfile(t *testing.T) {
	pipeHost(t)
	cfg := t.TempDir()
	t.Setenv("XDG_DATA_HOME", cfg)
	proj := t.TempDir()
	if got, err := HistorySessions(uiPath(proj)); err != nil || len(got) != 0 {
		t.Fatalf("no store yet: %v %v", got, err)
	}
	path, _ := historyDBPath()
	st, err := agentstore.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(proj)
	if _, err := st.CreateSession(context.Background(), agentstore.Session{
		ID: "local-abc", WorkspaceRoot: real, Title: "old chat", Agent: "opencode",
		ProviderID: "p", ModelID: "m", Model: "p/m", Status: agentstore.SessionQueued,
	}); err != nil {
		t.Fatal(err)
	}
	_ = st.Close()
	got, err := HistorySessions(uiPath(proj))
	if err != nil || len(got) != 1 || got[0].Title != "old chat" {
		t.Fatalf("sessions = %+v, %v", got, err)
	}
	if _, found, err := HistoryLoad(uiPath(proj), "local-abc"); err != nil || !found {
		t.Fatalf("load: found=%v err=%v", found, err)
	}
	if _, found, _ := HistoryLoad(uiPath(proj), "nope"); found {
		t.Fatal("unknown session reported found")
	}
}

// The app's external-change guard compares a (size, mtime ns) stamp and a
// content hash taken through this layer. Over the host protocol the stamp must
// equal the host's own, hold still between calls (or an idle file would look
// edited), and move when the file changes.
func TestStatStampIsExactAndStableOverTheHost(t *testing.T) {
	pipeHost(t)
	dir := t.TempDir()
	ui := uiPath(dir) + `\f.txt`

	if err := WriteFile(ui, []byte("one"), 0o640); err != nil {
		t.Fatal(err)
	}

	host, err := os.Stat(filepath.Join(dir, "f.txt"))
	if err != nil {
		t.Fatal(err)
	}

	first, err := Stat(ui)
	if err != nil {
		t.Fatal(err)
	}

	if first.Size() != host.Size() || first.ModTime().UnixNano() != host.ModTime().UnixNano() {
		t.Fatalf("stamp over the host = (%d, %d), host file = (%d, %d)",
			first.Size(), first.ModTime().UnixNano(), host.Size(), host.ModTime().UnixNano())
	}

	for range 3 {
		again, err := Stat(ui)
		if err != nil {
			t.Fatal(err)
		}

		if again.Size() != first.Size() || again.ModTime().UnixNano() != first.ModTime().UnixNano() {
			t.Fatal("stamp moved between two stats of an untouched file")
		}
	}

	// A write by another program on the host side shows up in the stamp and
	// the bytes read back through the layer.
	hostPath := filepath.Join(dir, "f.txt")
	if err := os.WriteFile(hostPath, []byte("three"), 0o640); err != nil {
		t.Fatal(err)
	}

	later := first.ModTime().Add(time.Minute)
	if err := os.Chtimes(hostPath, later, later); err != nil {
		t.Fatal(err)
	}

	changed, err := Stat(ui)
	if err != nil {
		t.Fatal(err)
	}

	if changed.Size() != 5 || changed.ModTime().UnixNano() == first.ModTime().UnixNano() {
		t.Fatalf("a host-side write left the stamp unchanged: %d, %d", changed.Size(), changed.ModTime().UnixNano())
	}

	got, err := ReadFileCapped(ui, 513<<10)
	if err != nil || string(got) != "three" {
		t.Fatalf("read after a host-side write = %q, %v", got, err)
	}

	// A file removed behind the layer's back reports as not-exist.
	if err := os.Remove(hostPath); err != nil {
		t.Fatal(err)
	}

	if _, err := Stat(ui); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("removed file: %v, want ErrNotExist", err)
	}
}

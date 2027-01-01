package terminal

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestPromptSymbolsSurviveSplitReads(t *testing.T) {
	const prompt = "\ue0b0 tmp \ue0b1 \ue0a0main \u2261"
	s := NewScreen(40, 2)
	for _, b := range []byte(prompt) {
		s.Feed([]byte{b})
	}
	if got := strings.TrimSpace(s.Snapshot().Text()); got != prompt {
		t.Fatalf("text = %q, want %q", got, prompt)
	}
}

func TestPrivateCSIDoesNotStyleOrMoveCursor(t *testing.T) {
	s := NewScreen(20, 3)
	s.Feed([]byte("ab\x1b7\r\ncd\x1b[>4;2m\x1b[>1u\x1b[<u\x1b[=5u\x1b[2 qe"))
	got := s.Snapshot()
	if got.CursorLine != 1 || got.CursorCol != 3 {
		t.Fatalf("cursor = %d,%d, want 1,3", got.CursorLine, got.CursorCol)
	}
	if cell := got.Lines[1][2]; cell.Rune != 'e' || cell.Underline || cell.Dim {
		t.Fatalf("cell = %+v, want a plain e", cell)
	}
}

func TestDeviceQueriesAreAnswered(t *testing.T) {
	s := NewScreen(20, 3)
	s.Feed([]byte("\r\nab\x1b[6n\x1b[5n\x1b[c\x1b[>c"))
	if got, want := string(s.TakeReply()), "\x1b[2;3R\x1b[0n\x1b[?1;2c"; got != want {
		t.Fatalf("reply = %q, want %q", got, want)
	}
	if got := s.TakeReply(); len(got) != 0 {
		t.Fatalf("second reply = %q, want none", got)
	}
}

func TestSessionWritesQueryReplyToShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell")
	}
	m := NewManager()
	defer func() { _ = m.CloseAll() }()
	// The shell asks for the cursor position and prints the row and column it
	// reads back, as a prompt theme does.
	id, err := m.Open(Config{Shell: "/bin/sh", Args: []string{"-c",
		`stty raw -echo; printf '\033[6n'; r=$(dd bs=1 count=6 2>/dev/null); printf '\r\ngot=%s\r\n' "${r#??}"; sleep 5`}})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		snapshot, _ := m.Snapshot(id)
		if strings.Contains(snapshot.Text(), "got=1;1R") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no reply reached the shell: %q", snapshot.Text())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestResizeDuringAlternateScreenKeepsShellOutput(t *testing.T) {
	s := NewScreen(10, 5)
	s.Feed([]byte("one\r\ntwo\r\nthree\r\nfour\r\nfive\x1b[?1049h"))
	s.Resize(10, 2)
	s.Feed([]byte("\x1b[?1049l"))
	got := s.Snapshot()
	if want := "one\ntwo\nthree\nfour\nfive"; got.Text() != want {
		t.Fatalf("text = %q, want %q", got.Text(), want)
	}
	if got.CursorLine != 4 {
		t.Fatalf("cursor line = %d, want 4", got.CursorLine)
	}
}

func TestSymbolFontsPrefersRegularNerdMono(t *testing.T) {
	first, second := t.TempDir(), t.TempDir()
	write := func(dir, name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return resolveFont(path)
	}
	fallback := write(first, "JetBrainsMono[wght].ttf")
	write(first, "JetBrainsMono-Italic[wght].ttf")
	if got := symbolFontsIn([]string{first, second}); len(got) != 1 || got[0] != fallback {
		t.Fatalf("without a Nerd Font = %v, want %s", got, fallback)
	}
	write(second, "Meslo LG S Bold Nerd Font Complete Mono Windows Compatible.ttf")
	write(second, "Meslo LG S Regular Nerd Font Complete Windows Compatible.ttf")
	mono := write(second, "Meslo LG S Regular Nerd Font Complete Mono Windows Compatible.ttf")
	if got := symbolFontsIn([]string{first, second}); len(got) != 1 || got[0] != mono {
		t.Fatalf("with a Nerd Font = %v, want %s", got, mono)
	}
	if got := symbolFontsIn([]string{filepath.Join(first, "missing")}); got != nil {
		t.Fatalf("empty = %v, want nil", got)
	}
}

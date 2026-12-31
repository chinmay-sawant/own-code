package app

// Boundary fixtures for plans/v0.0.5/04-large-file-consistency.md (4.15, 4.16).
// Sizes are literals on purpose: the tests state the policy rather than echo the
// constants, and the same files compile against the pre-Phase-4 tree.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	lbKiB   = 1 << 10
	lbMiB   = 1 << 20
	lbToken = "zzqlasttokenzzq"
)

// lbContent builds exactly size bytes of width-byte lines; the last line holds
// the unique token and ends with a newline.
func lbContent(size, width int) string {
	tail := "// " + lbToken + "\n"
	body := size - len(tail)
	line := "//" + strings.Repeat("x", width-3) + "\n"
	var b strings.Builder
	b.Grow(size)
	for b.Len()+width <= body {
		b.WriteString(line)
	}
	if rest := body - b.Len(); rest >= 3 {
		b.WriteString("//" + strings.Repeat("y", rest-3) + "\n")
	} else {
		b.WriteString(strings.Repeat("\n", rest))
	}
	b.WriteString(tail)

	return b.String()
}

// lbLines builds exactly n lines of three bytes, the last one the token.
func lbLines(n int) string {
	return strings.Repeat("//\n", n-1) + "// " + lbToken + "\n"
}

// lbLongLine builds a small file whose longest line is exactly n bytes.
func lbLongLine(n int) string {
	return "//a\n//" + strings.Repeat("x", n-2) + "\n// " + lbToken + "\n"
}

func lbWrite(tb testing.TB, dir, name, text string) {
	tb.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		tb.Fatal(err)
	}
}

func lbApp(tb testing.TB, dir string) *App {
	tb.Helper()
	a, err := New(dir)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(a.Close)
	a.Page().SetSize(1280, 800)
	if err := a.Page().Redraw(context.Background()); err != nil {
		tb.Fatal(err)
	}

	return a
}

// lbSearch runs the app's workspace search and waits for its reply.
func lbSearch(tb testing.TB, a *App, query string) time.Duration {
	tb.Helper()
	ctx := context.Background()
	a.searchQuery = query
	start := time.Now()
	a.runWorkspaceSearch(ctx)
	for a.searchBusy {
		if !a.receiveSearch(ctx) && a.searchBusy {
			time.Sleep(time.Millisecond)
		}
		if time.Since(start) > 60*time.Second {
			tb.Fatal("search did not finish")
		}
	}

	return time.Since(start)
}

func lbState(doc *fileDoc) string {
	switch {
	case doc == nil || doc.Err != "" || doc.Binary:
		return "rejected"
	case doc.LargeReadOnly:
		return "read-only"
	default:
		return "editable"
	}
}

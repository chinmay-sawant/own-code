package app

import (
	"strings"
	"testing"
)

func TestOpenCodeToolDetailBoundsLargeResult(t *testing.T) {
	big := strings.Repeat(strings.Repeat("x", 500)+"\n", 2000)
	d := openCodeToolDetail(`{"path":"a.go"}`, big)
	if len(d) > 6000 {
		t.Fatalf("detail not bounded: %d bytes", len(d))
	}
	if !strings.Contains(d, "more lines") || !strings.Contains(d, `"path": "a.go"`) {
		t.Fatalf("missing note or input: %q", d[:200])
	}
	if got := openCodeClip("a\nb", 30, 3000); got != "a\nb" {
		t.Fatalf("small text altered: %q", got)
	}
}

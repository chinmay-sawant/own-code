package filelimit

import (
	"strings"
	"testing"
)

func TestLargeSearchPolicyEdges(t *testing.T) {
	t.Parallel()

	line := func(n int) string { return strings.Repeat("a", n) }
	lines := func(n int) string { return strings.Repeat("a\n", n) } // one final newline
	tabbed := func(n int) string { return "\t" + line(n-tabWidth) } // n bytes once expanded

	for _, tc := range []struct {
		name string
		disk int64
		text string
		want Class
	}{
		{"edit bytes -1", EditBytes - 1, "a", Editable},
		{"edit bytes", EditBytes, "a", Editable},
		{"edit bytes +1", EditBytes + 1, "a", ReadOnly},
		{"view bytes -1", ViewBytes - 1, "a", ReadOnly},
		{"view bytes", ViewBytes, "a", ReadOnly},
		{"view bytes +1", ViewBytes + 1, "a", Rejected},
		{"lines -1", 1, lines(EditLines - 1), Editable},
		{"lines", 1, lines(EditLines), Editable},
		{"lines +1", 1, lines(EditLines + 1), ReadOnly},
		{"no final newline counts the last line", 1, lines(EditLines) + "a", ReadOnly},
		{"second final newline is a line", 1, lines(EditLines) + "\n", ReadOnly},
		{"line -1", 1, line(LineBytes - 1), Editable},
		{"line", 1, line(LineBytes) + "\n", Editable},
		{"line +1", 1, line(LineBytes + 1), Rejected},
		{"tabbed line", 1, tabbed(LineBytes), Editable},
		{"tabbed line +1", 1, tabbed(LineBytes + 1), Rejected},
		{"multibyte counts bytes", 1, strings.Repeat("é", LineBytes/2+1), Rejected},
		{"empty", 0, "", Editable},
	} {
		if got := Classify(tc.disk, tc.text); got != tc.want {
			t.Errorf("%s: class = %d, want %d", tc.name, got, tc.want)
		}
	}
}

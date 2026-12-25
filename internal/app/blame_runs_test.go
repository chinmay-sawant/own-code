package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const blameRunsLines = 120

// newBlameRunsApp opens runs.go with a made-up blame: lines 0-2 commit a
// (line 0 blank), 3-59 commit b (a real one, so it can be opened), 60-61
// uncommitted, then commit b again.
func newBlameRunsApp(t *testing.T) (*App, context.Context, string) {
	t.Helper()

	a, ctx := newBlameApp(t)
	a.toggleBlame()
	waitForBlame(t, a)
	real := ""
	for _, row := range a.View().Rows {
		if row.BlameHash != "" {
			real = row.BlameHash

			break
		}
	}
	if real == "" {
		t.Fatal("no commit in the fixture repo")
	}

	src := make([]string, blameRunsLines)
	for i := range src {
		src[i] = "// line " + strconv.Itoa(i)
	}
	src[0] = ""
	if err := os.WriteFile(filepath.Join(a.ws.Root, "runs.go"), []byte(strings.Join(src, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.ReloadChanges(ctx, false)
	a.openFile("runs.go")

	first := blameLine{Hash: strings.Repeat("a", commitHashLen), Short: "aaaaaaa", Author: "Alice", Summary: "first"}
	second := blameLine{Hash: real, Short: real[:7], Author: "Bob", Summary: "second"}
	local := blameLine{Hash: strings.Repeat("0", commitHashLen), Uncommitted: true}
	lines := make([]blameLine, blameRunsLines)
	for i := range lines {
		switch {
		case i < 3:
			lines[i] = first
		case i == 60 || i == 61:
			lines[i] = local
		default:
			lines[i] = second
		}
	}
	key, ok := a.blameStatKey("runs.go")
	if !ok {
		t.Fatal("no stat key")
	}
	a.blameCache["runs.go"] = blameEntry{Key: key, Lines: lines}
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	return a, ctx, real
}

// shownBlame lists "line:text" for the gutter and the inline text in view.
func shownBlame(a *App) (gutter, inline []string) {
	v := a.View()
	for _, row := range v.Rows {
		if row.Blame != "" {
			gutter = append(gutter, strconv.Itoa(row.Line)+":"+row.Blame)
		}
	}
	for _, in := range v.BlameInlineRows {
		line := v.Rows[(in.Top-v.TrackTop)/a.zx(rowH)].Line
		inline = append(inline, strconv.Itoa(line)+":"+in.Text)
	}

	return gutter, inline
}

func TestBlameRunShowsOnce(t *testing.T) {
	a, _, real := newBlameRunsApp(t)

	gutter, inline := shownBlame(a)
	// A new commit starts a new block. The blank first line carries the hash
	// but the text moves to the next line of its run.
	wantGutter := "0:aaaaaaa 3:" + real[:7]
	wantInline := "1:Alice · first|3:Bob · second"
	if got := strings.Join(gutter, " "); got != wantGutter {
		t.Fatalf("gutter = %q, want %q", got, wantGutter)
	}
	if got := strings.Join(inline, "|"); got != wantInline {
		t.Fatalf("inline = %q, want %q", got, wantInline)
	}
}

func TestBlameRunNamedAtTopOfViewAfterScroll(t *testing.T) {
	a, ctx, real := newBlameRunsApp(t)

	// Into the middle of a run, then one more line through the patched path.
	a.scrollTo(20 * a.zx(rowH))
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, top := range []int{20, 21} {
		if err := a.scrollToPatched(ctx, top*a.zx(rowH)); err != nil {
			t.Fatal(err)
		}
		gutter, inline := shownBlame(a)
		want := strconv.Itoa(top) + ":" + real[:7]
		if len(gutter) != 1 || gutter[0] != want {
			t.Fatalf("gutter at %d = %v, want %s", top, gutter, want)
		}
		if len(inline) != 1 || inline[0] != strconv.Itoa(top)+":Bob · second" {
			t.Fatalf("inline at %d = %v", top, inline)
		}
	}
}

func TestBlameRunUncommittedAndRepeatedLine(t *testing.T) {
	a, ctx, real := newBlameRunsApp(t)
	a.scrollTo(58 * a.zx(rowH))
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	gutter, inline := shownBlame(a)
	wantGutter := "58:" + real[:7] + " 60:Not committed 62:" + real[:7]
	if got := strings.Join(gutter, " "); got != wantGutter {
		t.Fatalf("gutter = %q, want %q", got, wantGutter)
	}
	wantInline := "58:Bob · second|60:Not committed|62:Bob · second"
	if got := strings.Join(inline, "|"); got != wantInline {
		t.Fatalf("inline = %q, want %q", got, wantInline)
	}

	// Lines with no printed hash keep the hover title, also uncommitted ones.
	view := a.View()
	var page bytes.Buffer
	RenderAppBodyBuf(&page, &view)
	if !strings.Contains(page.String(), `<span class="blame" title="Not committed"></span>`) {
		t.Fatal("repeated uncommitted line lost its title")
	}
	if !strings.Contains(page.String(), `id="blame-59-0" data-action="blame-commit:`+real+`" type="button" title="`+real[:7]+` · Bob`) {
		t.Fatal("repeated line lost its button or title")
	}

	// The empty button still opens the commit.
	clickID(t, a, "blame-59-0")
	if a.mode != "changes" {
		t.Fatalf("click on a repeated line did not open the commit: mode=%q", a.mode)
	}
}

func TestBlameRunInlineWrappedAndClipped(t *testing.T) {
	a, _, _ := newBlameRunsApp(t)
	doc := a.activeDoc()
	text := func(s string) []segment { return []segment{{Text: s, Class: "plain"}} }
	row := func(title string, line, cells int) codeRow {
		return codeRow{Line: line, Segments: text(strings.Repeat("x", cells)), BlameTitle: title, BlameInline: "Alice · " + strings.Repeat("s", 400)}
	}

	// A wrapped first line has no text until its last visual row, and a row
	// that fills the pane passes the text on to the next line of the run.
	wrapped := row("one", 0, 40)
	wrapped.BlameInline = ""
	got := a.inlineBlameRows([]codeRow{wrapped, row("one", 0, 4), row("one", 1, 4), row("two", 2, 4000), row("two", 3, 4)}, 0, doc, 0)
	if len(got) != 2 || got[0].Top != a.zx(rowH) || got[1].Top != 4*a.zx(rowH) {
		t.Fatalf("inline rows = %+v", got)
	}
	if !strings.HasSuffix(got[0].Text, "…") || float64(got[0].Left)+float64(len([]rune(got[0].Text)))*6 > float64(a.groupEditorWidth(0)) {
		t.Fatalf("long text not clipped to the pane: left=%d %q", got[0].Left, got[0].Text)
	}
}

package app

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var splitSideRE = regexp.MustCompile(`class="(?:dnum|dcell) ([a-z]*)"`)

// splitSideClasses lists the state class of each dnum and dcell in order.
func splitSideClasses(markup string) []string {
	var out []string
	for _, m := range splitSideRE.FindAllStringSubmatch(markup, -1) {
		out = append(out, m[1])
	}

	return out
}

// TestSplitDiffFillerClasses checks that only a side with no line gets the
// neutral filler, and that the retained patch agrees with a full render.
func TestSplitDiffFillerClasses(t *testing.T) {
	cases := []struct {
		path        string
		left, right string
	}{
		{"web/theme.css", "filler", "add"},
		{"tools/legacy.py", "del", "filler"},
	}

	for _, tc := range cases {
		app := newTestApp(t)
		app.mode = "changes"
		app.selectDiff(tc.path)
		app.setSplit(true)

		v := app.buildView()
		patched := splitSideClasses(renderDiffRowsHTML(v))

		var full bytes.Buffer
		RenderAppBodyBuf(&full, &v)

		if got := splitSideClasses(full.String()); !slices.Equal(got, patched) {
			t.Fatalf("%s: full render %v, patch %v", tc.path, got, patched)
		}

		want := []string{tc.left, tc.left, tc.right, tc.right}
		if len(patched) == 0 || len(patched)%len(want) != 0 {
			t.Fatalf("%s: side classes = %v", tc.path, patched)
		}

		for i := 0; i < len(patched); i += len(want) {
			if !slices.Equal(patched[i:i+len(want)], want) {
				t.Fatalf("%s: row %d = %v, want %v", tc.path, i/len(want), patched[i:i+len(want)], want)
			}
		}
	}
}

// TestSplitDiffFillerWrap checks that a side which merely wrapped to fewer
// visual rows keeps its red or green fill, while a missing side stays filler.
func TestSplitDiffFillerWrap(t *testing.T) {
	long := "one two three four"
	rows := diffRowsSplit(changedFile{Path: "a.txt", Hunks: []hunk{{Lines: []diffLine{
		{Kind: '-', Text: "cat", OldNo: 1},
		{Kind: '-', Text: long, OldNo: 2},
		{Kind: '+', Text: long, NewNo: 1},
		{Kind: '+', Text: "", NewNo: 2},
		{Kind: '+', Text: long, NewNo: 3},
		{Kind: ' ', Text: long, OldNo: 3, NewNo: 4},
	}}}}, "")

	var got []string
	for _, row := range wrapDiffRows(rows, 10, 10, true) {
		if row.Kind != "split" {
			continue
		}

		got = append(got, splitSideClass(row.LeftKind, row.LeftNone)+"/"+splitSideClass(row.RightKind, row.RightNone))
	}

	want := strings.Fields("del/add del/add del/add del/add filler/add filler/add ctx/ctx ctx/ctx")
	if !slices.Equal(got, want) {
		t.Fatalf("side classes = %v, want %v", got, want)
	}
}

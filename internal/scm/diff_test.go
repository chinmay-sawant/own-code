package scm

import (
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/syntax"
)

func hasSegment(segs []syntax.Segment, text, class string) bool {
	for _, seg := range segs {
		if strings.TrimSpace(seg.Text) == text && strings.Contains(seg.Class, class) {
			return true
		}
	}

	return false
}

func TestHunkNumbersAndText(t *testing.T) {
	t.Parallel()

	raw := `diff --git a/x.go b/x.go
index 111..222 100644
--- a/x.go
+++ b/x.go
@@ -2,2 +2,3 @@ func run() {
-old
+new
+more
 keep
`
	files := ParseDiff(raw)
	if len(files) != 1 {
		t.Fatalf("files = %d", len(files))
	}

	h := files[0].Hunks[0]
	if h.OldStart != 2 || h.OldCount != 2 || h.NewStart != 2 || h.NewCount != 3 {
		t.Fatalf("hunk range = %+v", h)
	}

	if h.Header != "func run() {" {
		t.Fatalf("header = %q", h.Header)
	}

	var got []string
	for _, line := range h.Lines {
		got = append(got, string(line.Kind)+line.Text)
	}

	want := []string{"-old", "+new", "+more", " keep"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("lines = %v, want %v", got, want)
	}

	if h.Lines[0].OldNo != 2 || h.Lines[1].NewNo != 2 || h.Lines[3].OldNo != 3 || h.Lines[3].NewNo != 4 {
		t.Fatalf("numbers = %+v", h.Lines)
	}
}

func TestWordEmphasis(t *testing.T) {
	t.Parallel()

	raw := `diff --git a/x.go b/x.go
--- a/x.go
+++ b/x.go
@@ -1,1 +1,1 @@
-const total = 10
+const total = 20
`
	file := ParseDiff(raw)[0]
	if len(file.Hunks) != 1 || len(file.Hunks[0].Lines) != 2 {
		t.Fatalf("hunk shape = %+v", file.Hunks)
	}

	del := file.Hunks[0].Lines[0]
	add := file.Hunks[0].Lines[1]
	if !del.Emph || !add.Emph {
		t.Fatalf("emphasis = del %v add %v", del.Emph, add.Emph)
	}

	delSegs := DiffSegments(del, syntax.LangGo)
	addSegs := DiffSegments(add, syntax.LangGo)

	if !hasSegment(delSegs, "10", "em-d") {
		t.Fatalf("deleted range not marked: %+v", delSegs)
	}

	if !hasSegment(addSegs, "20", "em-a") {
		t.Fatalf("added range not marked: %+v", addSegs)
	}
}

func TestExpandTabs(t *testing.T) {
	t.Parallel()

	if got := ExpandTabs("\tfunc\tmain"); got != "    func    main" {
		t.Fatalf("ExpandTabs = %q", got)
	}

	if got := ExpandTabs("plain\r"); got != "plain" {
		t.Fatalf("carriage return = %q", got)
	}
}

func TestHunkLabel(t *testing.T) {
	t.Parallel()

	cases := []struct {
		h    Hunk
		want string
	}{
		{Hunk{OldStart: 1, OldCount: 1, NewStart: 1, NewCount: 1}, "@@ -1 +1 @@"},
		{Hunk{OldStart: 10, OldCount: 26, NewStart: 10, NewCount: 92, Header: "cd backend"}, "@@ -10,26 +10,92 @@ cd backend"},
		{Hunk{OldStart: 0, OldCount: 0, NewStart: 1, NewCount: 183}, "@@ -0,0 +1,183 @@"},
	}

	for _, tc := range cases {
		if got := HunkLabel(tc.h); got != tc.want {
			t.Errorf("HunkLabel = %q, want %q", got, tc.want)
		}
	}
}

func TestParseDiffStatusesAndRenames(t *testing.T) {
	t.Parallel()

	raw := `diff --git a/old.txt b/new.txt
similarity index 100%
rename from old.txt
rename to new.txt
diff --git a/bin.png b/bin.png
Binary files a/bin.png and b/bin.png differ
diff --git a/added.go b/added.go
new file mode 100644
--- /dev/null
+++ b/added.go
@@ -0,0 +1,2 @@
+package p
+var x = 1
diff --git a/gone.go b/gone.go
deleted file mode 100644
--- a/gone.go
+++ /dev/null
@@ -1 +0,0 @@
-package gone
`
	files := ParseDiff(raw)
	if len(files) != 4 {
		t.Fatalf("files = %d, want 4", len(files))
	}
	if files[0].Status != "R" || files[0].OldPath != "old.txt" || files[0].Path != "new.txt" {
		t.Fatalf("rename = %+v", files[0])
	}
	if !files[1].Binary {
		t.Fatalf("binary = %+v", files[1])
	}
	if files[2].Status != "A" || files[2].Add != 2 {
		t.Fatalf("added = %+v", files[2])
	}
	if files[3].Status != "D" || files[3].Del != 1 {
		t.Fatalf("deleted = %+v", files[3])
	}

	cs := ChangeSet{Files: files}
	add, del := cs.Totals()
	if add != 2 || del != 1 {
		t.Fatalf("totals = +%d -%d, want +2 -1", add, del)
	}
	if FindFile(files, "added.go") == nil || FindFile(files, "missing.go") != nil {
		t.Fatalf("FindFile mismatch")
	}
}

func TestParseDiffWithBudgetOversized(t *testing.T) {
	t.Parallel()

	raw := "diff --git a/big.js b/big.js\n--- a/big.js\n+++ b/big.js\n@@ -1 +1 @@\n-old\n+" + strings.Repeat("x", 128) + "\n"
	files := ParseDiffWithBudget(raw, DiffBudget{MaxBytes: 1000, MaxLines: 100, MaxLine: 64})
	if len(files) != 1 || !files[0].Oversized {
		t.Fatalf("expected oversized file, got %+v", files)
	}
	if files[0].Hunks[0].Lines[0].Emph {
		t.Fatalf("oversized file should skip word emphasis")
	}
}

func TestClipSegments(t *testing.T) {
	t.Parallel()

	segs := []syntax.Segment{
		{Text: "hello ", Class: syntax.ClassPlain},
		{Text: "world", Class: syntax.ClassKw},
	}
	got := ClipSegments(segs, 8)
	if len(got) != 2 || got[0].Text != "hello " || got[1].Text != "wo…" {
		t.Fatalf("ClipSegments = %+v", got)
	}
	if ClipSegments(segs, 0) != nil {
		t.Fatalf("ClipSegments(0) should be nil")
	}
}

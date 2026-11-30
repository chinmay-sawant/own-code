package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cmpText renders rows compactly for assertions: "L<no>:<text>|R<no>:<text>"
// for a split row, with "-" for an empty side, and the gap text for a gap.
func cmpText(rows []compareRow) []string {
	out := make([]string, 0, len(rows))

	for _, r := range rows {
		if r.Gap != "" {
			out = append(out, r.Gap)

			continue
		}

		side := func(no, text string, pad bool, kind string) string {
			if pad {
				return "-"
			}

			return kind + no + ":" + text
		}

		out = append(out, side(r.LeftNo, r.Left, r.LeftPad, r.LeftKind)+"|"+side(r.RightNo, r.Right, r.RightPad, r.RightKind))
	}

	return out
}

func nLines(n int, prefix string) string {
	var b strings.Builder

	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "%s%d\n", prefix, i)
	}

	return b.String()
}

func TestBuildCompareRows(t *testing.T) {
	cases := []struct {
		name      string
		disk      string
		mine      string
		want      []string
		differing int
	}{
		{"identical", "a\nb\nc\n", "a\nb\nc\n", nil, 0},
		{"both empty", "", "", nil, 0},
		{
			"one changed line",
			"a\nb\nc\n", "a\nB\nc\n",
			[]string{"ctx1:a|ctx1:a", "del2:b|add2:B", "ctx3:c|ctx3:c"}, 2,
		},
		{
			"line added in the middle",
			"a\nc\n", "a\nb\nc\n",
			[]string{"ctx1:a|ctx1:a", "-|add2:b", "ctx2:c|ctx3:c"}, 1,
		},
		{
			"line removed",
			"a\nb\nc\n", "a\nc\n",
			[]string{"ctx1:a|ctx1:a", "del2:b|-", "ctx3:c|ctx2:c"}, 1,
		},
		{
			"two lines replaced by three pad the short side",
			"x\nold1\nold2\ny\n", "x\nnew1\nnew2\nnew3\ny\n",
			[]string{
				"ctx1:x|ctx1:x",
				"del2:old1|add2:new1", "del3:old2|add3:new2", "-|add4:new3",
				"ctx4:y|ctx5:y",
			}, 5,
		},
		{
			"deleted file: every line is only yours",
			"", "a\nb\n",
			[]string{"-|add1:a", "-|add2:b"}, 2,
		},
		{
			"nothing of yours: every line is only on disk",
			"a\nb\n", "",
			[]string{"del1:a|-", "del2:b|-"}, 2,
		},
		{
			"CRLF on disk is not a difference",
			"a\r\nb\r\n", "a\nb\n", nil, 0,
		},
		{
			"final newline is not a difference",
			"a\nb", "a\nb\n", nil, 0,
		},
		{
			"tabs are shown expanded like the editor",
			"\tx\n", "\ty\n",
			[]string{"del1:    x|add1:    y"}, 2,
		},
	}

	for _, c := range cases {
		rows, differing := buildCompareRows(c.disk, c.mine)

		if got := cmpText(rows); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}

		if differing != c.differing {
			t.Errorf("%s: differing = %d, want %d", c.name, differing, c.differing)
		}
	}
}

func TestBuildCompareRowsCollapsesLongUnchangedRuns(t *testing.T) {
	disk := "first\n" + nLines(20, "same") + "last\n"
	mine := "FIRST\n" + nLines(20, "same") + "LAST\n"

	got := cmpText(func() []compareRow { r, _ := buildCompareRows(disk, mine); return r }())

	want := []string{
		"del1:first|add1:FIRST",
		"ctx2:same1|ctx2:same1", "ctx3:same2|ctx3:same2",
		"⋯ 16 unchanged lines",
		"ctx20:same19|ctx20:same19", "ctx21:same20|ctx21:same20",
		"del22:last|add22:LAST",
	}

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestBuildCompareRowsKeepsEdgeContextOnlyNextToChanges(t *testing.T) {
	// A change in the middle of a long file: context on both sides, and the
	// untouched head and tail collapse to a gap each.
	disk := nLines(10, "a") + "mid\n" + nLines(10, "b")
	mine := nLines(10, "a") + "MID\n" + nLines(10, "b")

	rows, _ := buildCompareRows(disk, mine)
	got := cmpText(rows)

	want := []string{
		"⋯ 8 unchanged lines",
		"ctx9:a9|ctx9:a9", "ctx10:a10|ctx10:a10",
		"del11:mid|add11:MID",
		"ctx12:b1|ctx12:b1", "ctx13:b2|ctx13:b2",
		"⋯ 8 unchanged lines",
	}

	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestBuildCompareRowsShortRunBetweenChangesIsNotCollapsed(t *testing.T) {
	// Three unchanged lines between two changes fit in two lines of context
	// either side, so nothing is hidden.
	rows, _ := buildCompareRows("a\nx\nb\nc\nd\ny\ne\n", "a\nX\nb\nc\nd\nY\ne\n")

	for _, r := range rows {
		if r.Gap != "" {
			t.Fatalf("a short run was collapsed: %q", cmpText(rows))
		}
	}
}

func TestDiffOpsAlignsInsertionsAndDeletions(t *testing.T) {
	left := strings.Split("a b c d e f", " ")
	right := strings.Split("a c d x e f", " ")

	var eq, del, add []string

	for _, op := range diffOps(left, right) {
		switch op.kind {
		case cmpEqual:
			eq = append(eq, op.text)
		case cmpDel:
			del = append(del, op.text)
		case cmpAdd:
			add = append(add, op.text)
		}
	}

	if strings.Join(eq, "") != "acdef" || strings.Join(del, "") != "b" || strings.Join(add, "") != "x" {
		t.Fatalf("equal %v deleted %v added %v", eq, del, add)
	}
}

// A middle too large for the table is shown as one replaced block: coarser
// but complete, and it must not take long or allocate the table.
func TestDiffOpsFallsBackPastTheCellBudget(t *testing.T) {
	left := make([]string, 3000)
	right := make([]string, 3000)

	for i := range left {
		left[i] = fmt.Sprintf("left %d", i)
		right[i] = fmt.Sprintf("right %d", i)
	}

	ops := diffOps(left, right)

	var del, add int

	for _, op := range ops {
		switch op.kind {
		case cmpDel:
			del++
		case cmpAdd:
			add++
		case cmpEqual:
			t.Fatal("unrelated lines were aligned")
		}
	}

	if del != 3000 || add != 3000 {
		t.Fatalf("deleted %d added %d, want 3000 each", del, add)
	}
}

func TestDiffOpsLineNumbersAreFileRelative(t *testing.T) {
	ops := diffOps([]string{"h", "a", "t"}, []string{"h", "b", "t"})

	if len(ops) != 4 {
		t.Fatalf("ops = %+v", ops)
	}

	// head, then del of left[1], add of right[1], then the tail.
	if ops[0].left != 0 || ops[1].kind != cmpDel || ops[1].left != 1 ||
		ops[2].kind != cmpAdd || ops[2].right != 1 || ops[3].left != 2 || ops[3].right != 2 {
		t.Fatalf("ops = %+v", ops)
	}
}

// cmpApp opens the changed-on-disk prompt for a file whose disk version and
// unsaved text differ in several places.
func cmpApp(t *testing.T, lines int) (*App, string) {
	t.Helper()

	var disk strings.Builder

	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&disk, "line %d\n", i)
	}

	dir := t.TempDir()
	writeFile(t, dir, "main.go", disk.String())

	app := dirtyTestFile(t, dir, "main.go") // types "x" at the start

	// Another program rewrites every fifth line.
	var outside strings.Builder

	for i := 1; i <= lines; i++ {
		if i%5 == 0 {
			fmt.Fprintf(&outside, "LINE %d changed outside\n", i)
		} else {
			fmt.Fprintf(&outside, "line %d\n", i)
		}
	}

	externalWrite(t, dir, "main.go", outside.String(), 1)
	app.saveEdit()

	if !app.confirmOpen || app.confirmKind != confirmKindExternal {
		t.Fatal("the prompt did not open")
	}

	return app, dir
}

func TestExternalCompareShowsBothVersionsSideBySide(t *testing.T) {
	app, dir := cmpApp(t, 10)

	if app.confirmViewState().Compare {
		t.Fatal("the prompt opened already in compare mode")
	}

	diskBefore := diskText(t, dir, "main.go")
	bufferBefore := app.edit.Text()

	app.openExternalCompare()

	view := app.confirmViewState()
	if !view.Compare || len(view.CompareRows) == 0 {
		t.Fatalf("compare view = %+v", view)
	}

	text := strings.Join(cmpText(view.CompareRows), "\n")

	// Line 1: the left (disk) side is plain "line 1" and the right side is the
	// buffer's "xline 1" (the typed x). Line 5 differs from disk the other way.
	for _, want := range []string{"del1:line 1|add1:xline 1", "del5:LINE 5 changed outside|add5:line 5"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}

	if !strings.Contains(view.CompareNote, "differing lines") {
		t.Fatalf("note = %q", view.CompareNote)
	}

	// Comparing reads; it never changes the buffer, disk, or prompt.
	if app.edit.Text() != bufferBefore || diskText(t, dir, "main.go") != diskBefore || !app.confirmOpen {
		t.Fatal("compare changed something")
	}
}

func TestExternalCompareButtonsRender(t *testing.T) {
	app, _ := cmpApp(t, 10)
	ctx := context.Background()

	redraw := func() {
		t.Helper()

		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}

	redraw()

	if _, ok := boxByID(app.Page().Boxes(), "external-compare"); !ok {
		t.Fatal("the prompt has no Compare button")
	}

	if _, ok := boxByID(app.Page().Boxes(), "compare-rows"); ok {
		t.Fatal("compare rows drawn before Compare was pressed")
	}

	clickID(t, app, "external-compare")
	redraw()

	if !app.extCompare.open {
		t.Fatal("clicking Compare did not open the comparison")
	}

	rows, ok := boxByID(app.Page().Boxes(), "compare-rows")
	if !ok || rows.H <= 0 {
		t.Fatalf("compare rows box = %+v (found %v)", rows, ok)
	}

	for _, id := range []string{"external-compare-back", "external-reload", "external-keep"} {
		if _, ok := boxByID(app.Page().Boxes(), id); !ok {
			t.Fatalf("compare mode lacks button %s", id)
		}
	}

	if _, ok := boxByID(app.Page().Boxes(), "external-compare"); ok {
		t.Fatal("the Compare button is still shown in compare mode")
	}

	// Back returns to the prompt, which stays open.
	clickID(t, app, "external-compare-back")
	redraw()

	if app.extCompare.open || !app.confirmOpen {
		t.Fatalf("after Back: compare %v confirm %v", app.extCompare.open, app.confirmOpen)
	}

	if _, ok := boxByID(app.Page().Boxes(), "compare-rows"); ok {
		t.Fatal("compare rows still drawn after Back")
	}
}

func TestExternalCompareScrolls(t *testing.T) {
	app, _ := cmpApp(t, 120)
	ctx := context.Background()
	app.openExternalCompare()

	s := &app.extCompare
	if len(s.rows) <= compareVisible {
		t.Fatalf("rows = %d: the test needs more than one window", len(s.rows))
	}

	view := app.confirmViewState()
	if len(view.CompareRows) != compareVisible || s.offset != 0 {
		t.Fatalf("first window: %d rows at offset %d", len(view.CompareRows), s.offset)
	}

	key := func(k string) {
		t.Helper()

		if err := app.onKeyDown(ctx, k); err != nil {
			t.Fatal(err)
		}
	}

	key("arrowdown")

	if s.offset != 1 {
		t.Fatalf("arrowdown: offset %d", s.offset)
	}

	key("pagedown")

	if s.offset != 1+compareVisible {
		t.Fatalf("pagedown: offset %d", s.offset)
	}

	key("end")

	if s.offset != s.maxOffset() {
		t.Fatalf("end: offset %d, want %d", s.offset, s.maxOffset())
	}

	key("arrowdown") // clamped at the end

	if s.offset != s.maxOffset() {
		t.Fatalf("scrolled past the end: %d", s.offset)
	}

	key("home")

	if s.offset != 0 {
		t.Fatalf("home: offset %d", s.offset)
	}

	key("arrowup") // clamped at the start

	if s.offset != 0 {
		t.Fatalf("scrolled before the start: %d", s.offset)
	}

	// The wheel scrolls the comparison and the page behind stays put.
	if handled, err := app.onWheel(ctx, 10, 10, 0, -2); err != nil || !handled {
		t.Fatalf("wheel handled %v err %v", handled, err)
	}

	if s.offset == 0 {
		t.Fatal("the wheel did not scroll the comparison")
	}

	if note := app.confirmViewState().CompareNote; !strings.Contains(note, "rows") || !strings.Contains(note, "of") {
		t.Fatalf("note = %q, want a rows a-b of n summary", note)
	}
}

func TestExternalCompareKeysKeepTheirPromptMeanings(t *testing.T) {
	ctx := context.Background()

	t.Run("escape goes back, then decides later", func(t *testing.T) {
		app, dir := cmpApp(t, 10)
		app.openExternalCompare()

		if err := app.onKeyDown(ctx, "escape"); err != nil {
			t.Fatal(err)
		}

		if app.extCompare.open || !app.confirmOpen {
			t.Fatalf("first Esc: compare %v confirm %v, want back at the prompt", app.extCompare.open, app.confirmOpen)
		}

		if err := app.onKeyDown(ctx, "escape"); err != nil {
			t.Fatal(err)
		}

		if app.confirmOpen || !app.isDirty("main.go") || strings.Contains(diskText(t, dir, "main.go"), "xline") {
			t.Fatal("the second Esc must close the prompt and change nothing")
		}
	})

	t.Run("enter keeps mine", func(t *testing.T) {
		app, dir := cmpApp(t, 10)
		app.openExternalCompare()

		if err := app.onKeyDown(ctx, "enter"); err != nil {
			t.Fatal(err)
		}

		if got := diskText(t, dir, "main.go"); !strings.HasPrefix(got, "xline 1") {
			t.Fatalf("Enter in compare did not keep mine: %q", got)
		}

		if app.extCompare.open || app.confirmOpen {
			t.Fatal("the comparison stayed open after Keep Mine")
		}
	})

	t.Run("r reloads", func(t *testing.T) {
		app, dir := cmpApp(t, 10)
		app.openExternalCompare()

		if err := app.onKeyDown(ctx, "r"); err != nil {
			t.Fatal(err)
		}

		if app.isDirty("main.go") || !strings.Contains(diskText(t, dir, "main.go"), "changed outside") {
			t.Fatal("R in compare did not reload the disk version")
		}

		if app.extCompare.open || app.extRaw != nil {
			t.Fatal("compare state survived the reload")
		}
	})
}

func TestExternalCompareOfADeletedFile(t *testing.T) {
	app, dir := externalApp(t)

	if err := os.Remove(filepath.Join(dir, "main.go")); err != nil {
		t.Fatal(err)
	}

	app.saveEdit()
	app.openExternalCompare()

	rows := app.extCompare.rows
	if len(rows) == 0 {
		t.Fatal("no rows for a deleted file")
	}

	for _, r := range rows {
		if r.Gap == "" && (!r.LeftPad || r.RightKind != "add") {
			t.Fatalf("a deleted file's row has disk text or no addition: %+v", r)
		}
	}
}

func TestExternalCompareIsOnlyForTheExternalPrompt(t *testing.T) {
	app := newTestApp(t)
	app.openExternalCompare() // no prompt open: must do nothing

	if app.extCompare.open {
		t.Fatal("compare opened without a prompt")
	}
}

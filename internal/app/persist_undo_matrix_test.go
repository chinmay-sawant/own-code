package app

// Phase 3 replay matrix (plans/v0.0.5/03-persistent-undo.md, section C): an
// uninterrupted App is the reference, and a second one restarted at each
// boundary must show the same editor state after every step.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/lsp"
)

type matrixState struct {
	Text             string
	Disk             string
	Dirty            bool
	Caret, Anchor    int
	Primary          int
	Cursors          []edit.TextSelection
	CanUndo, CanRedo bool
}

type matrixStep struct {
	name string
	run  func(t *testing.T, a *App)
}

func matrixClock(t *testing.T) func() {
	t.Helper()
	now := time.Unix(1_800_000_000, 0)
	prev := editClock
	editClock = func() time.Time { return now }
	t.Cleanup(func() { editClock = prev })
	// Each step is its own run; grouped typing happens inside one step.
	return func() { now = now.Add(2 * editCoalesceGap) }
}

func matrixOK(t *testing.T, a *App, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%v (toast %v)", err, a.toast)
	}
}

// matrixEnter puts path in the live buffer, as after a restart or a tab switch.
func matrixEnter(t *testing.T, a *App, path string) {
	t.Helper()
	if !a.editing || a.editPath() != path {
		a.finishEdit()
		a.openFileIn(0, path)
		a.toggleEdit()
	}
	if a.edit == nil || a.edit.Path != path {
		t.Fatal("could not start editing", path, a.toast)
	}
	matrixOK(t, a, a.page.Redraw(context.Background()))
}

func matrixObserve(t *testing.T, a *App, dir string) matrixState {
	t.Helper()
	if a.edit == nil {
		t.Fatal("editor closed", a.toast)
	}
	disk, err := os.ReadFile(filepath.Join(dir, a.edit.Path))
	if err != nil {
		t.Fatal(err)
	}
	cs := a.cursorSet()
	return matrixState{
		Text: a.edit.Text(), Disk: string(disk), Dirty: a.isDirty(a.edit.Path),
		Caret: a.editCaret, Anchor: a.editAnchor,
		Primary: cs.Primary, Cursors: slices.Clone(cs.Selections),
		CanUndo: len(a.editUndo) > 0, CanRedo: len(a.editRedo) > 0,
	}
}

func matrixDiff(want, got matrixState) string {
	var out []string
	add := func(field string, w, g any) {
		if fmt.Sprintf("%#v", w) != fmt.Sprintf("%#v", g) {
			out = append(out, fmt.Sprintf("%s: reference %#v, restarted %#v", field, w, g))
		}
	}
	add("text", want.Text, got.Text)
	add("disk", want.Disk, got.Disk)
	add("dirty", want.Dirty, got.Dirty)
	add("caret", want.Caret, got.Caret)
	add("anchor", want.Anchor, got.Anchor)
	add("primary", want.Primary, got.Primary)
	add("cursors", want.Cursors, got.Cursors)
	add("canUndo", want.CanUndo, got.CanUndo)
	add("canRedo", want.CanRedo, got.CanRedo)
	return strings.Join(out, "\n")
}

// Step constructors. Each drives a real handler.

func mType(text string) matrixStep {
	return matrixStep{"type " + text, func(t *testing.T, a *App) {
		for _, r := range text {
			matrixOK(t, a, a.onType(context.Background(), string(r)))
		}
	}}
}

func mPaste(text string) matrixStep {
	return matrixStep{"paste", func(t *testing.T, a *App) { matrixOK(t, a, a.onPaste(context.Background(), text)) }}
}

func mSelect(anchor, caret int) matrixStep {
	// A plain selection is not an edit; it moves the caret like a click or drag.
	return matrixStep{fmt.Sprintf("select %d-%d", anchor, caret), func(_ *testing.T, a *App) {
		a.setSingleCursor(anchor, caret)
	}}
}

func mKey(key string, shift bool) matrixStep {
	return matrixStep{fmt.Sprintf("key %s shift=%v", key, shift), func(t *testing.T, a *App) {
		a.shift = shift
		defer func() { a.shift = false }()
		matrixOK(t, a, a.editKey(context.Background(), key))
	}}
}

var (
	mUndo = matrixStep{"undo", func(t *testing.T, a *App) { matrixOK(t, a, a.onUndo(context.Background())) }}
	mRedo = matrixStep{"redo", func(t *testing.T, a *App) { matrixOK(t, a, a.onRedo(context.Background())) }}
	mSave = matrixStep{"save", func(t *testing.T, a *App) {
		if !a.savePath(a.editPath()) {
			t.Fatal("save failed", a.toast)
		}
	}}
	mBackspace = matrixStep{"backspace", func(t *testing.T, a *App) { matrixOK(t, a, a.onBackspace(context.Background())) }}
	mBelow     = matrixStep{"cursor below", func(t *testing.T, a *App) { matrixOK(t, a, a.addCursorBelow(context.Background())) }}
)

// mFormat applies server format edits that reindent one line.
func mFormat(line, oldIndent int, indent string) matrixStep {
	return matrixStep{"format", func(_ *testing.T, a *App) {
		a.applyFormatEdits(context.Background(), "Format", []lsp.TextEdit{{
			Range:   lsp.Range{Start: lsp.Position{Line: line}, End: lsp.Position{Line: line, Character: oldIndent}},
			NewText: indent,
		}})
	}}
}

func mReplaceAll(find, replace string) matrixStep {
	return matrixStep{"replace all", func(t *testing.T, a *App) {
		ctx := context.Background()
		openReplaceBar(t, ctx, a, a.editPath(), find, replace)
		matrixOK(t, a, a.replaceAllInFile(ctx))
		matrixOK(t, a, a.closeFind(ctx))
	}}
}

type matrixCase struct {
	name, path, content string
	steps               []matrixStep
}

// matrixStart makes a fresh workspace and home holding the case's file.
func matrixStart(t *testing.T, c matrixCase) (string, *App) {
	t.Helper()
	dir := recoveryRoot(t)
	writeFile(t, dir, c.path, c.content)
	a := recoveryApp(t, dir)
	matrixEnter(t, a, c.path)
	return dir, a
}

func runMatrixCase(t *testing.T, c matrixCase) {
	t.Helper()
	tick := matrixClock(t)

	// Walk the whole stack back and forth after the scripted steps.
	steps := slices.Clone(c.steps)
	for range c.steps {
		steps = append(steps, mUndo)
	}
	for range c.steps {
		steps = append(steps, mRedo)
	}

	dir, a := matrixStart(t, c)
	ref := []matrixState{matrixObserve(t, a, dir)}
	for i, s := range steps {
		tick()
		s.run(t, a)
		ref = append(ref, matrixObserve(t, a, dir))
		// A scripted step that changes nothing would compare nothing.
		if i < len(c.steps) && s.name != "redo" && matrixDiff(ref[i], ref[i+1]) == "" {
			t.Fatalf("step %d %s had no effect (toast %v)", i+1, s.name, a.toast)
		}
	}
	a.Close()

	for k := 1; k <= len(steps); k++ {
		ok := t.Run(fmt.Sprintf("restart after %d %s", k, steps[k-1].name), func(t *testing.T) {
			dir, a := matrixStart(t, c)
			for _, s := range steps[:k] {
				tick()
				s.run(t, a)
			}
			a.Close()
			a = recoveryApp(t, dir)
			if a.confirmOpen {
				t.Fatal("unexpected prompt after restart", a.toast)
			}
			matrixEnter(t, a, c.path)
			if d := matrixDiff(ref[k], matrixObserve(t, a, dir)); d != "" {
				t.Fatalf("right after restart (toast %v):\n%s", a.toast, d)
			}
			for i := k; i < len(steps); i++ {
				tick()
				steps[i].run(t, a)
				if d := matrixDiff(ref[i+1], matrixObserve(t, a, dir)); d != "" {
					t.Fatalf("after step %d %s:\n%s", i+1, steps[i].name, d)
				}
			}
		})
		if !ok {
			break // later boundaries repeat the same fault
		}
	}
}

func TestPersistentUndoMatrix(t *testing.T) {
	cases := []matrixCase{
		{"tabs and indentation", "m.go", "func f() {\n\treturn\n}\n", []matrixStep{
			mSelect(11, 11), mType("x := 1"), mSelect(0, 20), mKey("tab", false), mKey("tab", true), mSave, mType("y"),
		}},
		{"crlf", "m.txt", "one\r\ntwo\r\nthree\r\n", []matrixStep{
			mType("A"), mPaste("p\r\nq\r\n"), mSave, mBackspace, mUndo, mRedo, mSave,
		}},
		{"combining characters", "m.txt", "cafe\u0301 nai\u0308ve\n", []matrixStep{
			mSelect(5, 5), mBackspace, mType("e\u0301\u0302"), mSave, mSelect(0, 4), mType("Z"),
		}},
		{"emoji", "m.txt", "a \U0001F600 b \U0001F469\u200d\U0001F469\u200d\U0001F467 c\n", []matrixStep{
			mSelect(3, 3), mBackspace, mType("\U0001F680\U0001F389"), mSave, mSelect(2, 6), mPaste("\U0001F1EE\U0001F1F3"),
		}},
		{"empty file", "m.txt", "", []matrixStep{
			mType("hello"), mSave, mSelect(0, 5), mBackspace, mUndo, mType("!"),
		}},
		{"multi cursor", "m.txt", "aa\nbb\ncc\n", []matrixStep{
			mBelow, mBelow, mType("x"), mType("yz"), mBackspace, mSave, mPaste("1\n2\n3"),
		}},
		{"grouped typing", "m.txt", "base\n", []matrixStep{
			mType("alpha beta gamma"), mType(" delta"), mBackspace, mSave, mType("end"),
		}},
		{"format", "m.go", "package m\n   var a = 1\n", []matrixStep{
			mSelect(22, 22), mType("0"), mFormat(1, 3, ""), mSave, mType("2"),
		}},
		{"replace all", "m.txt", "foo bar foo\nbaz foo\n", []matrixStep{
			mType("foo "), mReplaceAll("foo", "quux"), mSave, mReplaceAll("quux", "q"),
		}},
		{"new branch drops redo", "m.txt", "A\n", []matrixStep{
			mType("B"), mSave, mType("C"), mUndo, mUndo, mType("D"), mRedo,
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) { runMatrixCase(t, c) })
	}
}

// TestPersistentUndoMatrixTable is the plan's table with explicit expectations.
func TestPersistentUndoMatrixTable(t *testing.T) {
	tick := matrixClock(t)
	const textA, textB, textC, textD = "A\n", "BA\n", "CBA\n", "DA\n"
	dir, a := matrixStart(t, matrixCase{path: "m.txt", content: textA})

	restart := func() {
		a.Close()
		a = recoveryApp(t, dir)
		if a.confirmOpen {
			t.Fatal("unexpected prompt after restart", a.toast)
		}
		matrixEnter(t, a, "m.txt")
	}
	do := func(s matrixStep) {
		tick()
		s.run(t, a)
	}
	typeAtTop := func(s string) {
		a.setSingleCursor(0, 0)
		do(mType(s))
	}
	expect := func(row, text string, dirty, undo, redo bool) {
		t.Helper()
		got := matrixObserve(t, a, dir)
		if got.Text != text || got.Dirty != dirty || got.CanUndo != undo || got.CanRedo != redo {
			t.Fatalf("%s: text=%q dirty=%v undo=%v redo=%v, want %q %v %v %v (toast %v)",
				row, got.Text, got.Dirty, got.CanUndo, got.CanRedo, text, dirty, undo, redo, a.toast)
		}
	}

	typeAtTop("B")
	do(mSave)
	expect("open A, type B, save", textB, false, true, false)

	typeAtTop("C")
	do(mUndo)
	restart()
	expect("type C, undo, restart", textB, false, true, true)

	do(mRedo)
	expect("redo reaches C", textC, true, true, false)
	restart()
	expect("redo, restart with draft", textC, true, true, false)
	do(mUndo)
	expect("undo reaches B", textB, false, true, true)

	do(mUndo)
	expect("undo twice", textA, true, false, true)
	restart()
	expect("undo twice, restart", textA, true, false, true)

	typeAtTop("D")
	expect("edit D from A", textD, true, true, false)
	restart()
	expect("old redo gone after restart", textD, true, true, false)
	do(mUndo)
	expect("undo D", textA, true, false, true)
	do(mRedo)
	expect("redo D, never C", textD, true, true, false)
}

// TestPersistentUndoMatrixManyFiles opens more files than the in-memory park
// limit holds and revisits the first, with and without a restart.
func TestPersistentUndoMatrixManyFiles(t *testing.T) {
	const files = undoParkLimit + 6
	name := func(i int) string { return fmt.Sprintf("f%02d.txt", i) }
	body := func(i int) string { return fmt.Sprintf("file %d\n", i) }

	for _, restart := range []bool{false, true} {
		for _, saved := range []bool{true, false} {
			t.Run(fmt.Sprintf("restart=%v saved=%v", restart, saved), func(t *testing.T) {
				tick := matrixClock(t)
				dir := recoveryRoot(t)
				for i := range files {
					writeFile(t, dir, name(i), body(i))
				}
				a := recoveryApp(t, dir)
				for i := range files {
					matrixEnter(t, a, name(i))
					tick()
					mType("x").run(t, a)
					if saved {
						mSave.run(t, a)
					}
				}
				if restart {
					a.finishEdit()
					a.Close()
					a = recoveryApp(t, dir)
				}
				for _, i := range []int{0, files / 2, files - 1, 0} {
					matrixEnter(t, a, name(i))
					got := matrixObserve(t, a, dir)
					if got.Text != "x"+body(i) || got.Dirty == saved || !got.CanUndo || got.CanRedo {
						t.Fatalf("revisit %s: %+v (toast %v)", name(i), got, a.toast)
					}
					mUndo.run(t, a)
					got = matrixObserve(t, a, dir)
					if got.Text != body(i) || got.Dirty != saved || got.CanUndo || !got.CanRedo {
						t.Fatalf("undo %s: %+v (toast %v)", name(i), got, a.toast)
					}
					mRedo.run(t, a)
					if got = matrixObserve(t, a, dir); got.Text != "x"+body(i) || got.Dirty == saved {
						t.Fatalf("redo %s: %+v (toast %v)", name(i), got, a.toast)
					}
				}
			})
		}
	}
}

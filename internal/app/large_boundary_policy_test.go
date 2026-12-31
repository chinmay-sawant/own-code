package app

import (
	"context"
	"os"
	"runtime/debug"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

// lbCheckEdge asserts what the app decides for one fixture. Files accepted for
// editing must be searchable (find bar and workspace search), comparable and
// eligible for a language server; beyond that only viewing is promised.
func lbCheckEdge(t *testing.T, name, content, want string) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		defer debug.FreeOSMemory()
		app, _, _ := lspTestApp(t, map[string]string{"f.go": content, "g.go": content})
		ctx := context.Background()

		app.openFile("f.go")
		doc := app.docs["f.go"]
		state := lbState(doc)
		if state != want {
			t.Errorf("state = %s (err %q), want %s", state, doc.Err, want)
		}
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		find := -1
		if state != "rejected" {
			if err := app.openFind(ctx); err != nil {
				t.Fatal(err)
			}
			app.findQuery = lbToken
			app.research()
			find = len(app.findHits)
			if find != 1 {
				t.Errorf("find bar hits = %d, want 1", find)
			}
			if err := app.closeFind(ctx); err != nil {
				t.Fatal(err)
			}
		}

		lbSearch(t, app, lbToken)
		ws := len(app.searchHits)
		_, lsp := app.lspManager().eligible("f.go")
		_, cmpErr := loadFileCompareChanges(app.ws, "f.go", "g.go")

		t.Logf("EDGE %-22s bytes=%d state=%s find=%d wsHits=%d lsp=%v compareErr=%v note=%q docErr=%q",
			name, len(content), state, find, ws, lsp, cmpErr, app.searchNote, doc.Err)

		if want == "editable" {
			if ws != 2 {
				t.Errorf("workspace search hits = %d, want 2 (note %q)", ws, app.searchNote)
			}
			if !lsp {
				t.Error("not eligible for language services")
			}
			if cmpErr != nil {
				t.Errorf("compare: %v", cmpErr)
			}

			return
		}
		if lsp {
			t.Errorf("%s file is eligible for language services", want)
		}
		// Skipping is allowed beyond the editable range, silence is not.
		if ws != 2 && app.searchNote == "" {
			t.Errorf("workspace search dropped files without a note (hits %d)", ws)
		}
	})
}

func TestLargeBoundaryBytesSmall(t *testing.T) {
	for _, e := range []struct {
		name string
		size int
	}{{"512K-1", 512*lbKiB - 1}, {"512K", 512 * lbKiB}, {"512K+1", 512*lbKiB + 1}} {
		lbCheckEdge(t, e.name, lbContent(e.size, 64), "editable")
	}
}

func TestLargeBoundaryBytesEditable(t *testing.T) {
	lbCheckEdge(t, "4M-1", lbContent(4*lbMiB-1, 64), "editable")
	lbCheckEdge(t, "4M", lbContent(4*lbMiB, 64), "editable")
	lbCheckEdge(t, "4M+1", lbContent(4*lbMiB+1, 64), "read-only")
}

// 1 KiB lines keep the 50 MiB files at about 51,000 lines.
func TestLargeBoundaryBytesViewable(t *testing.T) {
	lbCheckEdge(t, "50M-1", lbContent(50*lbMiB-1, 1024), "read-only")
	lbCheckEdge(t, "50M", lbContent(50*lbMiB, 1024), "read-only")
	lbCheckEdge(t, "50M+1", lbContent(50*lbMiB+1, 1024), "rejected")
}

func TestLargeBoundaryLines(t *testing.T) {
	for _, e := range []struct {
		name string
		n    int
		want string
	}{
		{"20000-1", 19999, "editable"}, {"20000", 20000, "editable"}, {"20000+1", 20001, "editable"},
		{"100000-1", 99999, "editable"}, {"100000", 100000, "editable"}, {"100000+1", 100001, "read-only"},
	} {
		lbCheckEdge(t, e.name, lbLines(e.n), e.want)
	}
}

func TestLargeBoundaryLongestLine(t *testing.T) {
	lbCheckEdge(t, "line32K-1", lbLongLine(32*lbKiB-1), "editable")
	lbCheckEdge(t, "line32K", lbLongLine(32*lbKiB), "editable")
	lbCheckEdge(t, "line32K+1", lbLongLine(32*lbKiB+1), "rejected")
}

// The limit applies to the displayed line, with tabs expanded, and to decoded
// text rather than the on-disk bytes of a UTF-16 file.
func TestLargeBoundaryEncodedSizes(t *testing.T) {
	dir := t.TempDir()
	lbWrite(t, dir, "crlf.txt", "a\r\n"+lbToken+"\r\n")
	lbWrite(t, dir, "nofinal.txt", lbLines(100000)[:len(lbLines(100000))-1])
	lbWrite(t, dir, "bom.txt", "\xef\xbb\xbf"+lbContent(4*lbMiB-3, 64))
	lbWrite(t, dir, "bom-over.txt", "\xef\xbb\xbf"+lbContent(4*lbMiB-2, 64))
	text := lbContent(3*lbMiB, 64)
	u16 := make([]byte, 0, 2+2*len(text))
	u16 = append(u16, 0xff, 0xfe)
	for i := 0; i < len(text); i++ {
		u16 = append(u16, text[i], 0)
	}
	lbWrite(t, dir, "utf16.txt", string(u16))
	app := lbApp(t, dir)

	for _, e := range []struct{ name, want string }{
		{"crlf.txt", "editable"},
		{"nofinal.txt", "editable"},
		{"bom.txt", "editable"},
		{"bom-over.txt", "read-only"},
		// 6 MiB on disk, 3 MiB decoded: the current policy counts disk bytes.
		{"utf16.txt", "read-only"},
	} {
		app.openFile(e.name)
		doc := app.docs[e.name]
		t.Logf("EDGE %-22s state=%s lines=%d err=%q", e.name, lbState(doc), len(doc.Lines), doc.Err)
		if got := lbState(doc); got != e.want {
			t.Errorf("%s: state = %s, want %s", e.name, got, e.want)
		}
	}
}

// lbCross checks the decisions after content crosses a limit and back, without
// closing the tab.
func lbCrossCheck(t *testing.T, app *App, step, want string, lsp bool) {
	t.Helper()
	doc := app.docs["f.go"]
	_, got := app.lspManager().eligible("f.go")
	t.Logf("CROSS %-28s state=%s lines=%d bytes=%d truncated=%v lsp=%v editing=%v",
		step, lbState(doc), len(doc.Lines), doc.ByteSize, doc.Truncated, got, app.editing)
	if lbState(doc) != want || got != lsp {
		t.Errorf("%s: state = %s lsp = %v, want %s lsp = %v", step, lbState(doc), got, want, lsp)
	}
}

// Another program rewrites a clean open file across the line and byte limits.
func TestLargeBoundaryCrossOnDisk(t *testing.T) {
	for _, e := range []struct{ name, under, over string }{
		{"lines", lbLines(100000), lbLines(100001)},
		{"bytes", lbContent(4*lbMiB, 64), lbContent(4*lbMiB+1, 64)},
	} {
		t.Run(e.name, func(t *testing.T) {
			defer debug.FreeOSMemory()
			app, _, dir := lspTestApp(t, map[string]string{"f.go": e.under})
			app.openFile("f.go")
			lbCrossCheck(t, app, "open under", "editable", true)
			lbWrite(t, dir, "f.go", e.over)
			app.applyWatchChanges(context.Background(), app.changes)
			lbCrossCheck(t, app, "grown on disk", "read-only", false)
			lbWrite(t, dir, "f.go", e.under)
			app.applyWatchChanges(context.Background(), app.changes)
			lbCrossCheck(t, app, "shrunk on disk", "editable", true)
		})
	}
}

// Typing takes an accepted file over a limit and back before saving, then
// saves it over the limit.
func TestLargeBoundaryCrossByEditing(t *testing.T) {
	for _, e := range []struct{ name, content, insert string }{
		{"20000 lines", lbLines(20000), "\n"},
		{"100000 lines", lbLines(100000), "\n"},
		{"4M bytes", lbContent(4*lbMiB, 64), "q"},
	} {
		t.Run(e.name, func(t *testing.T) {
			defer debug.FreeOSMemory()
			app, _, dir := lspTestApp(t, map[string]string{"f.go": e.content})
			ctx := context.Background()
			app.openFile("f.go")
			app.beginEditAtLine(0)
			if !app.editing {
				t.Fatal("not editing")
			}
			over := e.name != "20000 lines"
			if err := app.onType(ctx, e.insert); err != nil {
				t.Fatal(err)
			}
			app.commitEditBuffer()
			// The live buffer stays editable, over the limit or not.
			doc := app.docs["f.go"]
			t.Logf("CROSS typed over: state=%s lines=%d bytes=%d truncated=%v editing=%v",
				lbState(doc), len(doc.Lines), doc.ByteSize, doc.Truncated, app.editing)
			if err := app.onUndo(ctx); err != nil {
				t.Fatal(err)
			}
			app.commitEditBuffer()
			lbCrossCheck(t, app, "undone below", "editable", true)

			if err := app.onType(ctx, e.insert); err != nil {
				t.Fatal(err)
			}
			app.saveEdit()
			if info, err := os.Stat(dir + "/f.go"); err != nil || info.Size() <= int64(len(e.content)) {
				t.Fatalf("save did not grow the file: %v", err)
			}
			if over {
				lbCrossCheck(t, app, "saved over", "read-only", false)
				// Undo has to bring it back without reopening.
				if app.editing {
					if err := app.onUndo(ctx); err != nil {
						t.Fatal(err)
					}
					app.saveEdit()
					lbCrossCheck(t, app, "undo and save below", "editable", true)
				} else {
					t.Log("CROSS edit mode left after save over the limit; no in-app way back")
				}
			} else {
				lbCrossCheck(t, app, "saved 20001", "editable", true)
			}
		})
	}
}

// lbShot writes a screenshot when OWNFRAME_CODE_VIEW_SCREENSHOT=1.
func lbShot(t *testing.T, app *App, name string) {
	t.Helper()
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeShot(t, app, "large-boundary-"+name)
	t.Logf("SHOT %s/large-boundary-%s.png", shotDir, name)
}

func TestLargeBoundaryShots(t *testing.T) {
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") != "1" {
		t.Skip("set OWNFRAME_CODE_VIEW_SCREENSHOT=1 to capture the frames")
	}
	ctx := context.Background()
	dir := t.TempDir()
	lbWrite(t, dir, "editable.go", lbContent(4*lbMiB, 64))
	lbWrite(t, dir, "readonly.go", lbContent(4*lbMiB+1, 64))
	lbWrite(t, dir, "longline.go", lbLongLine(32*lbKiB+1))
	lbWrite(t, dir, "toobig.go", lbContent(50*lbMiB+1, 1024))
	app := lbApp(t, dir)

	for _, name := range []string{"editable", "readonly", "longline", "toobig"} {
		app.openFile(name + ".go")
		switch name {
		case "editable":
			app.beginEditAtLine(1)
		case "readonly":
			// Ask for an edit so the refusal shows.
			app.toggleEdit()
		}
		lbShot(t, app, name)
		debug.FreeOSMemory()
	}

	repo := lbRepo(t, map[string]string{"rewrite.go": lbContent(4*lbMiB, 64)})
	lbWrite(t, repo, "rewrite.go", lbRewrite(lbContent(4*lbMiB, 64)))
	diff := lbApp(t, repo)
	diff.ReloadChanges(ctx, false)
	if err := diff.onClick(ctx, ownframe.Box{Action: "mode-changes"}); err != nil {
		t.Fatal(err)
	}
	diff.selectDiff("rewrite.go")
	lbShot(t, diff, "reduced-diff")
}

// A read-only file has no tokens. Each painted row must still carry the text
// of its own line, wrapped or not.
func TestLargeBoundaryReadOnlyRows(t *testing.T) {
	for _, e := range []struct{ name, content string }{
		{"bytes", lbContent(4*lbMiB+1, 64)},
		{"lines", lbLines(100001)},
	} {
		t.Run(e.name, func(t *testing.T) {
			defer debug.FreeOSMemory()
			dir := t.TempDir()
			lbWrite(t, dir, "f.go", e.content)
			app := lbApp(t, dir)
			app.openFile("f.go")
			doc := app.docs["f.go"]
			if !doc.LargeReadOnly {
				t.Fatal("fixture is not read-only")
			}
			for _, step := range []string{"wrap", "nowrap"} {
				if step == "nowrap" {
					app.toggleWrap()
				}
				if err := app.Page().Redraw(context.Background()); err != nil {
					t.Fatal(err)
				}
				if len(app.view.Rows) == 0 {
					t.Fatalf("%s: no rows", step)
				}
				for _, row := range app.view.Rows {
					text := ""
					for _, seg := range row.Segments {
						text += seg.Text
					}
					if text != doc.Lines[row.Line] {
						t.Errorf("%s: row for line %d shows %.24q, want %.24q", step, row.Line+1, text, doc.Lines[row.Line])

						break
					}
				}
			}
		})
	}
}

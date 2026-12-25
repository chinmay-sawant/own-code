package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/merge"
)

// Saving a resolved conflict must keep the file's line endings and BOM, both
// straight from the merge editor and by way of Edit Result.
func TestMergeSaveKeepsBytes(t *testing.T) {
	ctx := context.Background()

	// The mark leads the file: a BOM, or a Latin-1 byte that is not UTF-8.
	for name, mark := range map[string]string{"crlf": "", "bom": "\ufeff", "latin1": "caf\xe9\n"} {
		for _, viaEditor := range []bool{false, true} {
			file := func(first string) string {
				text := mark + "top\n" + first + "\nbottom\n"
				if name == "crlf" {
					text = strings.ReplaceAll(text, "\n", "\r\n")
				}

				return text
			}
			dir := mergeConflictRepo(t, mergeTestPath, file("base"), file("ours"), file("theirs"))
			app := newMergeTestApp(t, dir)
			app.openMergeConflict(ctx, mergeTestPath)
			app.mergeAccept(merge.Theirs, 0)

			if viaEditor {
				app.editMergeResult()
				app.saveEdit()
			} else if !app.saveMergeEditor(ctx) {
				t.Fatalf("%s: save failed: %+v", name, app.toast)
			}

			got, err := os.ReadFile(filepath.Join(dir, mergeTestPath))
			if err != nil {
				t.Fatal(err)
			}

			if string(got) != file("theirs") {
				t.Errorf("%s, edited %v: wrote %q, want %q", name, viaEditor, got, file("theirs"))
			}
		}
	}
}

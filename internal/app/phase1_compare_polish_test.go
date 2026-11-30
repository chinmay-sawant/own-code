package app

import (
	"context"
	"strings"
	"testing"
)

func TestPhase1ExternalCompareHighlightsWordsAndSyntax(t *testing.T) {
	app := newTestApp(t)
	app.docs["sample.go"] = &fileDoc{
		Path:  "sample.go",
		Lines: []string{`func answer() string { return "<new>" }`},
	}
	app.confirmOpen = true
	app.confirmKind = confirmKindExternal
	app.confirmTitle = "File changed on disk"
	app.extPath = "sample.go"
	app.extRaw = []byte("func answer() string { return \"<old>\" }\n")

	app.openExternalCompare()
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	rows := app.confirmViewState().CompareRows
	var deletedWord, addedWord, keyword bool
	var escapedText bool
	for _, row := range rows {
		left, right := string(row.LeftHTML), string(row.RightHTML)
		deletedWord = deletedWord || strings.Contains(left, "em-d")
		addedWord = addedWord || strings.Contains(right, "em-a")
		keyword = keyword || strings.Contains(left, "t-kw") || strings.Contains(right, "t-kw")
		escapedText = escapedText || (strings.Contains(left, "&lt;") && !strings.Contains(left, "<old>"))
	}
	if !deletedWord || !addedWord || !keyword || !escapedText {
		t.Fatalf("compare markup lacks changed-word, syntax, or escaped text: %+v", rows)
	}

	writeShot(t, app, "phase1-external-compare")
}

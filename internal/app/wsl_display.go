package app

import (
	"os"
	"regexp"
	"strings"

	"github.com/chinmay-sawant/own-code/internal/wsl"
)

// wslNetworkPath finds a WSL network path inside free text. A quote, a colon
// or a line break ends it, so a following message stays outside.
var wslNetworkPath = regexp.MustCompile(`(?i)[\\/]{2}(?:wsl\$|wsl\.localhost)[\\/][^\\/:"'\r\n]+(?:[\\/][^\\/:"'\r\n]+)*`)

// shortPath rewrites every WSL network path in text as the Linux path seen
// inside the distro. It is for display only: file access keeps the full path.
func shortPath(text string) string {
	if !strings.Contains(strings.ToLower(text), "wsl") {
		return text
	}
	return wslNetworkPath.ReplaceAllStringFunc(text, func(p string) string {
		if _, sub, ok := wsl.ParseWSLRoot(p); ok {
			return sub
		}
		return p
	})
}

// shortViewPaths shortens the messages of a frame that can quote a path, such
// as errors. File content and values that actions read back are left alone.
func shortViewPaths(v *View) {
	for _, s := range []*string{
		&v.Alert, &v.WatchNote, &v.DirLoadNote, &v.DevNote, &v.FindError,
		&v.ExplorerInputError, &v.EmptyBody, &v.Second.EmptyBody, &v.CardNote,
		&v.SettingsFile, &v.SettingsNote, &v.OpenCodeStatus, &v.Review.Problem,
		&v.Diff.Note, &v.History.Note, &v.Merge.Note, &v.Merge.NoteShort,
		&v.Confirm.Title, &v.Confirm.Message, &v.Confirm.CompareNote,
		&v.CommitDialog.Note, &v.CommitDialog.Error,
		&v.Search.Note, &v.Search.Error, &v.Nav.Note, &v.Graph.Note, &v.LSP.Root.Note,
		&v.Debug.Path, &v.Debug.LastError, &v.Debug.EvalError,
	} {
		*s = shortPath(*s)
	}
	for i := range v.ExtraPanes {
		v.ExtraPanes[i].EmptyBody = shortPath(v.ExtraPanes[i].EmptyBody)
	}
}

// displayPath is the one place a project path is shortened for the screen:
// the Linux form of a WSL path, with the home folder as ~.
func displayPath(path string) string {
	short := shortPath(path)
	home, err := os.UserHomeDir()
	if err != nil || len(home) < 2 {
		return short
	}
	rest, ok := strings.CutPrefix(short, home)
	if ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
		return "~" + rest
	}
	return short
}

// titleRows fills the tooltip of each folder row. Path stays as it is: the
// row's action opens it.
func titleRows(rows []recentRootRow) []recentRootRow {
	out := append([]recentRootRow(nil), rows...)
	for i := range out {
		out[i].Title = shortPath(out[i].Path)
	}
	return out
}

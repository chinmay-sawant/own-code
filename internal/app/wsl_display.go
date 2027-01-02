package app

import (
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

// titleRows fills the tooltip of each folder row. Path stays as it is: the
// row's action opens it.
func titleRows(rows []recentRootRow) []recentRootRow {
	out := append([]recentRootRow(nil), rows...)
	for i := range out {
		out[i].Title = shortPath(out[i].Path)
	}
	return out
}

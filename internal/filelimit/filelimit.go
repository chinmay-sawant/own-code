// Package filelimit is the one size policy shared by the editor, search and
// SCM. It imports nothing from this module, so any package can use it.
//
// File eligibility (what may be edited) is separate from the per-request
// budgets (what one search, preview or undo journal may carry).
//
// Byte accounting: ViewBytes and EditBytes count bytes on disk, BOM and CR
// included. EditLines and LineBytes count the decoded text: UTF-8, LF line
// ends, one final newline not starting a new line, tabs expanded.
//
// Intentional exceptions, each bounded on its own:
//   - Task scan (app/palette_tasks.go): first 1 MiB of a Makefile, package.json
//     up to 512 KiB. Targets past that are not listed.
//   - AI proposals (app/opencode_proposal_snapshot.go): 64 files, 256 KiB per
//     file. The proposal is refused with an error naming the limit.
//   - Workspace symbols (app/symbols.go): 20,000 symbols, files over 512 KiB
//     skipped. The list carries a note; Ctrl+Shift+O outlines one file.
package filelimit

import "strings"

// File eligibility.
const (
	ViewBytes = 50 << 20 // largest file the viewer opens (read-only above EditBytes)
	EditBytes = 4 << 20  // largest editable and searchable file
	EditLines = 100000
	LineBytes = 32 << 10 // a longer line refuses the whole file

	tabWidth = 4
)

// Per-request budgets for search and replace.
const (
	SearchHits       = 200
	SearchHitsFile   = 8
	PreviewRunes     = 240
	ReplaceHits      = 2000
	ReplaceUndoBytes = 16 << 20 // before plus after bytes: two maximum-size files
)

// Class is what the policy allows for one file.
type Class int

// Classes, from most to least capable.
const (
	Editable Class = iota
	ReadOnly
	Rejected
)

// Classify decides for a file of diskBytes whose decoded LF text is text.
func Classify(diskBytes int64, text string) Class {
	if diskBytes > ViewBytes {
		return Rejected
	}

	text = strings.TrimSuffix(text, "\n")
	lines := 0

	for rest, more := text, text != ""; more; lines++ {
		var line string

		line, rest, more = strings.Cut(rest, "\n")
		if len(line)*tabWidth <= LineBytes {
			continue
		}

		if len(line)+(tabWidth-1)*strings.Count(line, "\t") > LineBytes {
			return Rejected
		}
	}

	if diskBytes > EditBytes || lines > EditLines {
		return ReadOnly
	}

	return Editable
}

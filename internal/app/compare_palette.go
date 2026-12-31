package app

import (
	"encoding/base64"
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	paletteCmdCompareFilePfx     = "compare-file:"
	paletteCmdCompareWorktree    = "compare-worktree"
	paletteCmdCompareWorktreePfx = "compare-worktree-file:"
	compareFileCommandSeparator  = "\x00"
)

// paletteCommandWords splits command input into whitespace-delimited words,
// preserving whitespace inside single- or double-quoted paths.
func paletteCommandWords(input string) ([]string, bool) {
	var (
		words    []string
		word     strings.Builder
		quote    rune
		started  bool
		escaping bool
	)

	flush := func() {
		if started {
			words = append(words, word.String())
			word.Reset()
			started = false
		}
	}

	for _, r := range input {
		if escaping {
			word.WriteRune(r)
			escaping = false
			started = true
			continue
		}

		if quote != 0 {
			switch r {
			case quote:
				quote = 0
			case '\\':
				escaping = true
			default:
				word.WriteRune(r)
			}
			started = true
			continue
		}

		switch {
		case r == '\'' || r == '"':
			quote = r
			started = true
		case r == '\\':
			escaping = true
			started = true
		case unicode.IsSpace(r):
			flush()
		default:
			word.WriteRune(r)
			started = true
		}
	}

	if quote != 0 || escaping {
		return nil, false
	}
	flush()

	return words, true
}

// validCompareFileArg permits only normalized relative workspace paths.
func validCompareFileArg(file string) bool {
	if file == "" || strings.ContainsAny(file, "\x00\r\n:") || path.IsAbs(file) {
		return false
	}

	clean := path.Clean(file)

	return clean == file && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../")
}

func parseCompareFileQuery(query string) (left, right string, ok bool) {
	words, valid := paletteCommandWords(query)
	if !valid || len(words) != 4 || !strings.EqualFold(words[0], "compare") || !strings.EqualFold(words[1], "file") {
		return "", "", false
	}
	if !validCompareFileArg(words[2]) || !validCompareFileArg(words[3]) {
		return "", "", false
	}

	return words[2], words[3], true
}

func parseCompareWorktreeQuery(query string) (file string, ok bool) {
	words, valid := paletteCommandWords(query)
	if !valid || (len(words) != 2 && len(words) != 3) || !strings.EqualFold(words[0], "compare") || !strings.EqualFold(words[1], "worktree") {
		return "", false
	}
	if len(words) == 3 && !validCompareFileArg(words[2]) {
		return "", false
	}
	if len(words) == 2 {
		return "", true
	}

	return words[2], true
}

func compareFileCommandID(left, right string) string {
	pair := left + compareFileCommandSeparator + right
	return paletteCmdCompareFilePfx + base64.RawURLEncoding.EncodeToString([]byte(pair))
}

func parseCompareFileCommandID(id string) (left, right string, ok bool) {
	encoded := strings.TrimPrefix(id, paletteCmdCompareFilePfx)
	pair, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", false
	}
	left, right, found := strings.Cut(string(pair), compareFileCommandSeparator)
	if !found || strings.Contains(right, compareFileCommandSeparator) || !validCompareFileArg(left) || !validCompareFileArg(right) {
		return "", "", false
	}

	return left, right, true
}

func compareWorktreeCommandID(file string) string {
	return paletteCmdCompareWorktreePfx + base64.RawURLEncoding.EncodeToString([]byte(file))
}

func parseCompareWorktreeCommandID(id string) (string, bool) {
	encoded := strings.TrimPrefix(id, paletteCmdCompareWorktreePfx)
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || !validCompareFileArg(string(data)) {
		return "", false
	}

	return string(data), true
}

// loadFileCompareChanges builds a single-file review from two workspace files.
// It reads through the workspace's remote-aware reader, keeping the operation
// read-only and independent of Git's path quoting rules.
func loadFileCompareChanges(ws *workspace, leftPath, rightPath string) (changeSet, error) {
	left, err := readCompareFile(ws, leftPath)
	if err != nil {
		return changeSet{}, err
	}
	right, err := readCompareFile(ws, rightPath)
	if err != nil {
		return changeSet{}, err
	}

	leftLines, rightLines := compareLines(string(left)), compareLines(string(right))
	if len(leftLines) > maxDiffLines || len(rightLines) > maxDiffLines {
		return changeSet{}, fmt.Errorf("files must be no longer than %d lines", maxDiffLines)
	}

	ops := diffOps(leftLines, rightLines)
	changed := false
	h := hunk{OldStart: 1, OldCount: len(leftLines), NewStart: 1, NewCount: len(rightLines), Header: "File comparison"}
	if len(leftLines) == 0 {
		h.OldStart = 0
	}
	if len(rightLines) == 0 {
		h.NewStart = 0
	}

	for _, op := range ops {
		line := diffLine{Text: op.text}
		switch op.kind {
		case cmpEqual:
			line.Kind, line.OldNo, line.NewNo = ' ', op.left+1, op.right+1
		case cmpDel:
			line.Kind, line.OldNo = '-', op.left+1
			changed = true
		case cmpAdd:
			line.Kind, line.NewNo = '+', op.right+1
			changed = true
		}
		h.Lines = append(h.Lines, line)
	}

	result := changeSet{
		Branch: "file comparison",
		Note:   fmt.Sprintf("Compare %s on the left with %s on the right.", leftPath, rightPath),
	}
	if !changed {
		result.EmptyTitle = "No differences"
		return result, nil
	}

	file := changedFile{Path: rightPath, OldPath: leftPath, Status: "M", Hunks: []hunk{h}}
	countHunkLines(&file)
	measureDiff(&file)
	file.Oversized = false // both inputs were checked against the editable limits
	applyEmphasis(&file)
	// diffOps gives up on aligning a middle larger than compareMaxCells.
	if file.Add > 0 && file.Del > 0 && file.Add*file.Del > compareMaxCells {
		result.Note += " Too many differences to align; the changed middle shows as one replaced block."
	}
	result.Files = []changedFile{file}

	return result, nil
}

func readCompareFile(ws *workspace, file string) ([]byte, error) {
	if ws == nil || !validCompareFileArg(file) {
		return nil, fmt.Errorf("choose a relative file path inside the workspace")
	}

	meta := ws.ByPath[file]
	if meta == nil {
		var err error
		meta, err = ws.ensureFile(file)
		if err != nil {
			return nil, fmt.Errorf("open %s: %w", file, err)
		}
	}
	if meta.Large && !isImagePath(file) {
		return nil, fmt.Errorf("%s is larger than %d MB, the limit for comparison", file, maxEditableBytesMB)
	}
	if isImagePath(file) {
		return nil, fmt.Errorf("%s is not a supported text file for comparison", file)
	}

	raw, err := ws.readFile(file)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", file, err)
	}
	if len(raw) > maxDiffBytes {
		return nil, fmt.Errorf("%s is larger than %d MB", file, maxEditableBytesMB)
	}
	if isBinary(raw) {
		return nil, fmt.Errorf("%s is a binary file", file)
	}
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("%s is not UTF-8 text", file)
	}
	for _, line := range compareLines(string(raw)) {
		if len(line) > maxLineBytes {
			return nil, fmt.Errorf("%s contains a line longer than %d KB", file, maxLineKB)
		}
	}

	return raw, nil
}

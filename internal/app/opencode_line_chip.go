package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"strings"
)

// The line card (Ctrl+I) attaches what it shows to the chat composer. With the
// chat open this happens by itself, and the next Ctrl+I replaces that chip.
// The card's "Add to chat" button keeps the chip, opening the chat if needed.

const openCodeChipLines openCodeChipKind = "lines"

// lineCardChip snapshots the card's line or selection, with the replaced text
// for an uncommitted change. It reads the open document, not the disk.
func (a *App) lineCardChip() (openCodeChip, error) {
	doc := a.groupDoc(0)
	card := a.inlineCard
	if doc == nil || !card.Show {
		return openCodeChip{}, errors.New("open the line card first")
	}
	start, end := card.Line, max(card.Line, card.EndLine)
	if start < 1 || end > len(doc.Lines) {
		return openCodeChip{}, errors.New("those lines are no longer in the file")
	}
	root, err := a.openCodeChipRoot()
	if err != nil {
		return openCodeChip{}, err
	}
	// The same path rules as a file attachment: no secrets, ignored files,
	// symlinks or binaries.
	rel, ok := a.agentRel(doc.Path)
	if !ok {
		return openCodeChip{}, errors.New("Not attached: the file is outside the agent's folder.") //nolint:staticcheck // shown to the user as a sentence
	}
	col, err := collectSelectedAgentFiles(root, []string{rel}, a.agentIgnored())
	if err != nil {
		return openCodeChip{}, err
	}
	if len(col.Files) == 0 {
		reason := "the file cannot be attached"
		if len(col.Excluded) > 0 {
			reason = col.Excluded[0].Reason
		}
		return openCodeChip{}, errors.New("Not attached: " + reason + ".")
	}

	lines := strings.Join(doc.Lines[start-1:end], "\n")
	text := lines
	if change, ok := inlineChangeAt(a.changedLinesFor(doc.Path), start); ok && card.EndLine == 0 {
		switch change.Kind {
		case inlineAdded:
			text = "+ " + lines
		case inlineDeleted:
			text = "- " + change.OldText
		case inlineNone:
		default:
			text = "- " + change.OldText + "\n+ " + lines
		}
	}
	truncated := len(text) > maxOpenCodeChipBytes
	if truncated {
		text = text[:utf8PrefixLength([]byte(text), maxOpenCodeChipBytes)]
	}
	sum := sha256.Sum256([]byte(lines))

	return openCodeChip{
		Kind: openCodeChipLines, Label: filepath.Base(doc.Path), Path: rel,
		Detail: "lines " + openCodeLineSpan(start, end),
		Root:   root, Version: hex.EncodeToString(sum[:]), Text: text,
		StartLine: start, EndLine: end, Truncated: truncated,
		Note: boolNote(truncated, "selection exceeds the per-source byte limit"),
	}, nil
}

// openCodeLinesStale compares the attached lines with the loaded document.
func (a *App) openCodeLinesStale(chip openCodeChip) string {
	doc := a.docs[a.agentKey(chip.Path)]
	if doc == nil || chip.StartLine < 1 || chip.EndLine > len(doc.Lines) {
		return "those lines are no longer loaded"
	}
	sum := sha256.Sum256([]byte(strings.Join(doc.Lines[chip.StartLine-1:chip.EndLine], "\n")))
	if hex.EncodeToString(sum[:]) != chip.Version {
		return "those lines changed since they were attached"
	}
	return ""
}

// attachLineCard puts the card's lines in the composer. An automatic chip is
// replaced by the next one; a chip the user asked for stays.
func (a *App) attachLineCard(auto bool) {
	chip, err := a.lineCardChip()
	if err == nil {
		c := &a.openCode.composer
		c.chips = slices.DeleteFunc(c.chips, func(e openCodeChip) bool {
			same := e.Kind == chip.Kind && e.Path == chip.Path && e.Detail == chip.Detail
			return same || (auto && e.Auto)
		})
		chip.Auto = auto
		err = a.addOpenCodeChip(chip)
	}
	if err != nil {
		a.openCode.panelStatus = err.Error()
	} else {
		a.openCode.panelStatus = "Added " + chip.Label + " " + chip.Detail + " to the context."
	}
	a.refresh()
}

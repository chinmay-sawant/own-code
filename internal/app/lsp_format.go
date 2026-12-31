package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/own-code/internal/lsp"
)

// LSP formatting. "LSP: Format Document" and "LSP: Format Selection" ask the
// language server (textDocument/formatting and rangeFormatting) and apply the
// answer to the open edit buffer as one minimal replacement, so it is one
// Ctrl+Z and the caret stays where it was in the text. Nothing is written to
// disk: the user reviews the result and saves as usual.
//
// This is separate from the format-on-save hook in format_save.go, which runs
// an external formatter on save. Formatting through a server needs an async
// round trip that a synchronous save cannot wait for, so it is not wired
// into save.

const (
	paletteCmdLSPFormat    = "lsp-format-document"
	paletteCmdLSPFormatSel = "lsp-format-selection"
)

// formatState tracks the one request in flight so a stale reply is dropped.
type formatState struct {
	nextID  int
	pending int
}

// formatResult is what the request goroutine hands back to the app loop.
type formatResult struct {
	edits       []lsp.TextEdit
	unsupported bool
}

// formatOptions are the indentation settings sent with the request: what the
// editor itself would use for this file.
func (a *App) formatOptions(path, text string) lsp.FormattingOptions {
	size, spaces, _ := a.resolveIndent(path, strings.Split(text, "\n"))

	return lsp.FormattingOptions{TabSize: size, InsertSpaces: spaces}
}

// formatWithLSP formats the whole document, or the selection (the caret line
// when nothing is selected).
func (a *App) formatWithLSP(ctx context.Context, selection bool) error {
	label := "Format document"
	if selection {
		label = "Format selection"
	}

	toast := func(msg string) error {
		a.showToast("info", label, msg)
		a.refresh()

		return a.page.Redraw(ctx)
	}

	if !a.editing || a.edit == nil || a.mode != "explorer" {
		return toast("Press Ctrl+E to edit, then run it from the command palette.")
	}

	m, ld := a.syncedDoc(a.edit.Path)
	if m == nil && !lspFits(a.edit.Text()) {
		return toast(fmt.Sprintf("Language services cover files up to %d MB and %d lines.", maxEditableBytesMB, maxEditableLines))
	}

	if m == nil {
		return toast("No language server is running for this file.")
	}

	text := a.edit.Text()
	opts := a.formatOptions(ld.path, text)

	var startLine, startCol, endLine, endCol int

	if selection {
		_, start, end := a.editSelection()

		if start == end {
			line, _ := offsetLineCol(text, start)
			lines := strings.Split(text, "\n")
			startLine, endLine, endCol = line, line, utf8.RuneCountInString(lines[line])
		} else {
			startLine, startCol = offsetLineCol(text, start)
			endLine, endCol = offsetLineCol(text, end)
		}
	}

	st := &m.ext.fmtq
	st.nextID++
	id := st.nextID
	st.pending = id

	path, version, srv, uri := ld.path, ld.version, ld.server, ld.uri

	m.callServer(srv, uri, func(ctx context.Context, c *lsp.Client, sent *lspSent) (any, error) {
		if sent == nil || sent.version != version {
			return nil, errLSPNotSynced
		}

		if !selection {
			if !c.SupportsFormatting() {
				return formatResult{unsupported: true}, nil
			}

			edits, err := c.Formatting(ctx, uri, opts)

			return formatResult{edits: edits}, err
		}

		if !c.SupportsRangeFormatting() {
			return formatResult{unsupported: true}, nil
		}

		r := lsp.Range{
			Start: sentPosition(sent, startLine, startCol),
			End:   sentPosition(sent, endLine, endCol),
		}

		edits, err := c.RangeFormatting(ctx, uri, r, opts)

		return formatResult{edits: edits}, err
	}, func(ctx context.Context, res any, err error) bool {
		cur := m.docs[path]
		if cur == nil || cur.server != srv {
			return false
		}

		fresh := cur.version == version && cur.pendingAt.IsZero()

		return a.finishLSPFormat(ctx, id, path, selection, res, err, fresh)
	})

	return nil
}

// sentPosition converts a (line, rune column) pair to an LSP position against
// the exact text the server holds.
func sentPosition(sent *lspSent, line, col int) lsp.Position {
	if line >= 0 && line < len(sent.lines) {
		return lsp.PositionFromRunes(sent.lines[line], line, col)
	}

	return lsp.Position{Line: line, Character: col}
}

// finishLSPFormat runs on the app loop with the server's answer.
func (a *App) finishLSPFormat(ctx context.Context, id int, path string, selection bool, res any, err error, fresh bool) bool {
	st := &a.lspm.ext.fmtq
	if id != st.pending {
		return false
	}

	st.pending = 0

	label := "Format document"
	if selection {
		label = "Format selection"
	}

	r, _ := res.(formatResult)

	switch {
	case errors.Is(err, errLSPNotSynced):
		a.showToast("info", label, "The file changed while formatting. Run it again.")
	case err != nil:
		a.showToast("error", label, err.Error())
	case r.unsupported && selection:
		a.showToast("info", label, "The language server cannot format a selection. Try Format Document.")
	case r.unsupported:
		a.showToast("info", label, "The language server does not support formatting.")
	case !fresh || !a.editing || a.edit == nil || a.edit.Path != path:
		a.showToast("info", label, "The file changed while formatting. Run it again.")
	default:
		a.applyFormatEdits(ctx, label, r.edits)
	}

	return true
}

// applyFormatEdits turns the server's edits into the formatted text and
// installs it in the edit buffer as a single change.
func (a *App) applyFormatEdits(ctx context.Context, label string, edits []lsp.TextEdit) {
	old := a.edit.Text()

	next, err := lsp.ApplyEdits(old, edits)
	if err != nil {
		a.showToast("error", label, "The server's edits could not be applied: "+err.Error())

		return
	}

	if len(next) > formatMaxBytes {
		a.showToast("error", label, fmt.Sprintf("The formatted text is over the %d MB editing limit.", maxEditableBytesMB))

		return
	}

	change, changed := edit.Diff(old, next)
	if !changed {
		a.showToast("info", label, "Already formatted.")

		return
	}

	caret, anchor := a.editCaret, a.editAnchor
	inserted := utf8.RuneCountInString(change.Text)

	if err := a.replaceEditRange(ctx, old, change.Start, change.End, change.Text); err != nil {
		a.showToast("error", label, err.Error())

		return
	}

	a.editCaret = mapThroughChange(caret, change, inserted)
	a.editAnchor = mapThroughChange(anchor, change, inserted)

	// Lines from the first changed one on may have moved: retokenize them.
	if doc := a.docs[a.edit.Path]; doc != nil && doc.Syntax != nil {
		first, _ := offsetLineCol(old, change.Start)
		total := strings.Count(next, "\n") + 1

		for line := first; line < total; line++ {
			doc.Syntax.markDirty(line)
		}
	}

	a.ensureEditCaretVisible()
	a.showToast("success", label, "Formatted. Ctrl+Z undoes it; Ctrl+S saves.")
}

// mapThroughChange moves a caret offset across one replaced range: offsets
// before it stay, offsets after it shift by the length change, and offsets
// inside it land at the same distance into the new text (clamped to its end).
func mapThroughChange(offset int, change edit.Edit, inserted int) int {
	switch {
	case offset <= change.Start:
		return offset
	case offset >= change.End:
		return offset + inserted - (change.End - change.Start)
	default:
		return change.Start + min(offset-change.Start, inserted)
	}
}

// lspSaveFormatTimeout is how long a save waits for the language server's
// formatting answer. It is a variable so tests can shorten it.
var lspSaveFormatTimeout = 2 * time.Second //nolint:gochecknoglobals // test hook

// saveFormatReply is the server's answer to a format-on-save request.
type saveFormatReply struct {
	edits       []lsp.TextEdit
	unsupported bool
	err         error
}

// formatBlocking asks the server to format the document and waits up to wait
// for the answer. ok is false when none came in time. The request goroutine
// writes into a buffered channel, so a late answer after the wait is dropped
// without blocking anything. Edits are only valid against the text the server
// holds, which is why the version is checked on the server side of the call.
func (m *lspManager) formatBlocking(ld *lspDoc, opts lsp.FormattingOptions, wait time.Duration) (saveFormatReply, bool) {
	srv, version, uri := ld.server, ld.version, ld.uri
	reply := make(chan saveFormatReply, 1)

	m.callServer(srv, uri, func(ctx context.Context, c *lsp.Client, sent *lspSent) (any, error) {
		var r saveFormatReply

		switch {
		case sent == nil || sent.version != version:
			r.err = errLSPNotSynced
		case !c.SupportsFormatting():
			r.unsupported = true
		default:
			r.edits, r.err = c.Formatting(ctx, uri, opts)
		}

		reply <- r

		return nil, nil
	}, func(context.Context, any, error) bool { return false })

	select {
	case r := <-reply:
		return r, true
	case <-time.After(wait):
		return saveFormatReply{}, false
	}
}

// formatEditViaLSP is the language-server step of format on save. It runs only
// when the user opted in ("format": {"lsp": true}). It reports true when the
// buffer was handled, whether the server changed it or found it already
// formatted; false means "not handled", and the caller falls back to the
// external formatter. A save therefore never waits longer than
// lspSaveFormatTimeout on the server and never fails because of it.
func (a *App) formatEditViaLSP(path string) bool {
	if a.edit == nil || a.settings.Format == nil || !a.settings.Format.LSP {
		return false
	}

	text := a.edit.Text()
	if trimSkippable(a.docs[path], len(text)) || len(text) > formatMaxBytes {
		return false
	}

	m, ld := a.syncedDoc(path)
	if m == nil {
		return false
	}

	reply, ok := m.formatBlocking(ld, a.formatOptions(path, text), lspSaveFormatTimeout)
	if !ok || reply.unsupported || reply.err != nil {
		return false
	}

	// Nothing can have edited the buffer while the save waited, but the
	// server's text is the contract: if its version moved, do not apply.
	if cur := m.docs[path]; cur == nil || cur.server != ld.server || cur.version != ld.version {
		return false
	}

	next, err := lsp.ApplyEdits(text, reply.edits)
	if err != nil || len(next) > formatMaxBytes {
		return false
	}

	a.installFormatted(text, next)

	return true
}

const paletteCmdLSPFormatSave = "lsp-format-on-save"

// toggleLSPFormatOnSave flips the opt-in and saves the setting.
func (a *App) toggleLSPFormatOnSave() {
	if a.settings.Format == nil {
		a.settings.Format = &formatSettings{}
	}

	a.settings.Format.LSP = !a.settings.Format.LSP

	a.persistSettings()

	if a.settings.Format.LSP {
		a.showToast("success", "Format on save", "Save now asks the language server first, then falls back to the external formatter.")
	} else {
		a.showToast("info", "Format on save", "Save uses the external formatter only.")
	}

	a.refresh()
}

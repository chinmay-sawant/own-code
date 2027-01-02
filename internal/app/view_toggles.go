package app

import (
	"time"
)

// toggleWrap flips soft wrap and keeps the top source line in view.
func (a *App) toggleWrap() {
	if a.mode == "changes" {
		a.wrap = !a.wrap
		if a.wrap {
			a.scrollX = 0
			a.scrollXGrp = [2]int{}
			for i := range a.groups {
				a.groups[i].ScrollX = 0
			}
		}
		a.resetScroll()
		a.refresh()

		return
	}

	// Z flips what the active file is using: its own override when it has
	// one, the global setting otherwise (wrap_file.go).
	if path := a.activeWrapPath(); path != "" && a.hasWrapOverride(path) {
		a.changeWrap(func() { a.wrapByFile[path] = !a.wrapByFile[path] })

		return
	}

	a.changeWrap(func() { a.wrap = !a.wrap })
}

// resetFind clears the find bar without touching focus.
func (a *App) resetFind() {
	a.findOpen = false
	a.findDiff = false
	a.replaceOpen = false
	a.findQuery = ""
	a.replaceQuery = ""
	a.findError = ""
	a.findHits = nil
	a.findIndex = 0
	a.findReturn = ""
}

// setSplit switches between unified and split diff rows.
func (a *App) setSplit(split bool) {
	prev := a.view
	a.diffSplit = split
	a.rebuildDiffRows()
	a.resetScroll()
	a.refreshDiffOrPatch(prev)
}

// showToast publishes one message card.
func (a *App) showToast(kind, title, message string) {
	title, message = shortPath(title), shortPath(message)
	a.recordNotification(kind, title, message)
	a.toast = toastView{Show: true, Kind: kind, Title: title, Message: message, until: time.Now().Add(toastLifetime)}

	// Wake the loop just after expiry so the card leaves without input. A
	// wake requested from inside the current frame is dropped when that
	// frame ends, so the timer fires it off-loop, as autosave does.
	if a.toastTimer != nil {
		a.toastTimer.Stop()
	}

	a.toastTimer = time.AfterFunc(toastLifetime+50*time.Millisecond, func() {
		if a.page != nil {
			a.page.WantFrameIn(0)
		}
	})
}

// toastLifetime is how long a message card stays before it dismisses itself.
const toastLifetime = 5 * time.Second

// pollToast hides the message card once its lifetime has elapsed.
func (a *App) pollToast() {
	if a.toast.Show && !a.toast.until.IsZero() && !time.Now().Before(a.toast.until) {
		a.clearToast()
	}
}

// clearToast hides the message card.
func (a *App) clearToast() {
	a.toast = toastView{}
	a.refresh()
}

// togglePreview switches a Markdown file between source and rendered rows.
func (a *App) togglePreview() {
	doc := a.activeDoc()
	if doc == nil || doc.Lang != langMarkdown || doc.Err != "" || doc.Binary {
		a.showToast("info", "Markdown preview", "Preview is available for Markdown files.")
		a.refresh()

		return
	}

	a.preview = !a.preview
	if a.preview {
		a.finishEdit()
		doc.ensurePreview(a.previewCols())
	}

	a.resetScroll()
	a.refresh()
}

// outlineLine jumps from the details outline to the source line. In changes
// mode the outline belongs to the selected diff file, so open it first.
func (a *App) outlineLine(line int) {
	if a.mode == "changes" && a.diffPath != "" {
		a.openFilePreview(a.diffPath)
	}

	a.scrollToSourceLine(line)
}

// scrollToSourceLine jumps to a source line, using the preview anchor when the
// rendered view is active.
func (a *App) scrollToSourceLine(line int) {
	target := line

	if doc := a.activeDoc(); a.preview && doc != nil && doc.Lang == langMarkdown && len(doc.PreviewLine) > 0 {
		if line >= 0 && line < len(doc.PreviewLine) && doc.PreviewLine[line] >= 0 {
			target = doc.PreviewLine[line]
		}
	} else if doc := a.activeDoc(); doc != nil {
		if line < 0 {
			line = 0
		}

		if line >= len(doc.Lines) {
			line = len(doc.Lines) - 1
		}

		doc.revealLine(line)
		target = a.rowOfLine(doc, a.activeGroup(), line)
	}

	a.scrollTo(target * a.zx(rowH))
}

// toggleDetails opens or closes the details drawer.
func (a *App) toggleDetails() {
	// A drawer hidden for room counts as closed: opening it brings it front.
	a.details = a.detailsPx() == 0
	a.detailsNewer = a.details
	a.refresh()
	if a.details && a.detailsPx() == 0 {
		a.showToast("info", "No room for details", "Widen the window or zoom out.")
		a.refresh()
	}
}

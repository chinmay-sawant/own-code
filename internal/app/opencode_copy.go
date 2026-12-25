package app

import (
	"strings"

	"github.com/chinmay-sawant/ownframe"
)

// openCodeChatText is the conversation as Markdown, for sharing. It holds what
// was said: no tool output, and no contents of attached files.
func openCodeChatText(messages []openCodeTranscriptMessage) string {
	var b strings.Builder
	last := ""
	for _, m := range messages {
		text, who := strings.TrimSpace(m.Text), ""
		switch m.Role {
		case "user":
			who = "You"
			if summary := openCodeAttachmentSummary(text); summary != "" {
				text = strings.TrimSpace(openCodeTypedPart(text)) + "\n\n_" + summary + "_"
			}
		case "assistant":
			who = "Assistant"
		}
		if who == "" || text == "" {
			continue
		}
		if who != last {
			b.WriteString("## " + who + "\n\n")
			last = who
		}
		b.WriteString(text + "\n\n")
	}
	return strings.TrimSpace(b.String())
}

// copyOpenCodeChat copies one reply, or the whole chat when id is empty.
func (a *App) copyOpenCodeChat(id string) {
	messages := openCodeVisibleMessages(a.openCode.messages, a.openCodeRunFor(a.openCode.selectedSessionID))
	text, title := openCodeChatText(messages), "Chat copied"
	if id != "" {
		text, title = "", "Reply copied"
		for _, m := range messages {
			if m.ID == id {
				text = strings.TrimSpace(m.Text)
			}
		}
	}
	switch {
	case text == "":
		a.showToast("info", "Nothing to copy", "This chat has no text yet.")
	default:
		if err := ownframe.Write(text); err != nil {
			a.showToast("error", "Cannot copy", err.Error())
		} else {
			a.showToast("success", title, "Markdown is on the clipboard.")
		}
	}
	a.refresh()
}

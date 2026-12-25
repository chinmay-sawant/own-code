package app

// The side columns give way to the editor in Go, because a column that does not
// fit is painted past the window's edge. The chosen widths stay in drawerExtra,
// details and openCode.dockWidth; only what is drawn shrinks.

// sideMinW is the narrowest the sidebar is drawn while the editor has room.
const sideMinW = 150

type columnsInput struct {
	Room          int // window width less the activity bar
	Editor        int // the editor's floor
	Side, SideMin int
	Details       int // 0 when closed
	Chat          int // wanted width, 0 when closed
	ChatFloor     int
	DetailsNewer  bool // details was opened after the chat, so it stays longer
}

// columns is the drawn width of each side column; 0 means hidden.
type columns struct{ Side, Details, Chat int }

// fitColumns shrinks the chat to its floor, hides the older of the two panels,
// then narrows the sidebar, and hides the last panel only when that is not
// enough. All widths share one unit.
func fitColumns(in columnsInput) columns {
	free := in.Room - in.Editor
	side, det, chat := in.Side, in.Details, in.Chat
	floor := min(in.ChatFloor, chat)

	most := free - min(side, in.SideMin)
	if det > most {
		det = 0
	}
	if floor > most {
		chat, floor = 0, 0
	}
	if det > 0 && chat > 0 && side+det+floor > free {
		if in.DetailsNewer {
			chat = 0
		} else {
			det = 0
		}
	}
	if chat > 0 {
		chat = max(floor, min(chat, free-side-det))
	}

	side = min(side, max(in.SideMin, free-det-chat))
	// A window under both floors: the editor gives way, down to half.
	side = min(side, max(in.Room-in.Editor, min(in.SideMin, in.Room/2)))

	return columns{Side: side, Details: det, Chat: chat}
}

// splitColumns is how many panes sit side by side.
func (a *App) splitColumns() int {
	n := a.groupCount()
	switch {
	case !a.split || a.mode != "explorer" || a.splitAxis == splitAxisVertical || n < 2:
		return 1
	case n <= 4:
		return 2
	default:
		return 3
	}
}

// columns fits the sidebar, details drawer and chat dock beside the editor.
func (a *App) columns() columns {
	in := columnsInput{
		Room:         a.pageWidth() - a.zx(activityW),
		Editor:       a.zx(paneMinWidth),
		Side:         a.zx(sideWidth + clampDrawerExtra(a.drawerExtra)),
		SideMin:      a.zx(sideMinW),
		ChatFloor:    a.zx(openCodeDockFloor),
		DetailsNewer: a.detailsNewer,
	}
	if a.details {
		in.Details = a.zx(detailsWidth)
	}
	if a.openCode.panelOpen {
		in.Chat = a.zx(max(a.agentDockBase(), openCodeDockMin))
	}

	// Side by side panes each want the floor. The panel opened last comes
	// first: when it only fits beside one floor, the panes share that.
	if n := a.splitColumns(); n > 1 {
		split := in
		split.Editor = n*in.Editor + n - 1
		c := fitColumns(split)
		newest := c.Chat
		if in.Details > 0 && (in.DetailsNewer || in.Chat == 0) {
			newest = c.Details
		}
		if newest > 0 || in.Details+in.Chat == 0 {
			return c
		}
	}

	return fitColumns(in)
}

// detailsPx is the drawn details width, 0 while closed or out of room.
func (a *App) detailsPx() int {
	if !a.details {
		return 0
	}

	return a.columns().Details
}

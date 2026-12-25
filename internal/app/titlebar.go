package app

// The title bar is fitted in Go like the toolbars, so that the window buttons
// stay on screen. Widths are pixels at 100 percent zoom.
const (
	titleGap      = 8
	titleFixed    = 14 + 40 + titleGap // left padding and the File button
	titleButtons  = 3 * 46             // the window controls, flush right
	titleMark     = 16 + 19 + titleGap // brand padding and mark
	titleName     = titleGap + 80      // "Code Review"
	titleSub      = titleGap + 2 + 70  // "WORKSPACE"
	titleNav      = titleGap + 2 + 54  // back and forward
	titleCmd      = titleGap + 6       // the command bar's gap and margin
	titleCmdMin   = 160                // .cmdbar min-width
	titleCmdLeast = 70                 // under this it shows no text
	titleSubAbove = 1300               // editor.css hides .brand-sub below this

	titleDirPx = 5.75 // 9.5px mono
)

// titleHidden lists what the title bar leaves out. Shrink lets the command bar
// go under its minimum width.
type titleHidden struct{ Sub, Dir, Name, Nav, Brand, Shrink, Cmd bool }

// titleBar fits the title bar into width. The workspace word goes first, then
// the folder, the app name, back and forward (Alt+Left, Alt+Right) and the
// mark; the command bar (Ctrl+P) then shrinks and goes last. File and the
// window buttons always stay.
func titleBar(width int, font float64, dir string, sub, buttons bool) titleHidden {
	var h titleHidden
	room := width - titleFixed
	if buttons {
		room -= titleButtons
	}

	used := titleMark + titleName + titleNav + titleCmd + titleCmdMin
	dirW := titleGap + 2 + textW(dir, titleDirPx*font)
	used += dirW
	if sub {
		used += titleSub
	}

	for _, it := range []struct {
		w    int
		hide *bool
	}{
		{titleSub, &h.Sub}, {dirW, &h.Dir}, {titleName, &h.Name},
		{titleNav, &h.Nav}, {titleMark, &h.Brand},
	} {
		if used <= room {
			return h
		}
		if it.hide == &h.Sub && !sub {
			continue
		}
		*it.hide = true
		used -= it.w
	}

	h.Shrink = used > room
	h.Cmd = room-titleCmd < titleCmdLeast

	return h
}

// fitTitleBar fits the title bar to the window.
func (a *App) fitTitleBar(v *View) {
	w, _ := a.page.Size()
	v.TitleFit = titleBar(int(float64(w)/a.uiZoom()), a.barFont(), v.WorkspaceLabel, w > titleSubAbove, v.TitleBar)
}

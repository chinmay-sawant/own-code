package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/chinmay-sawant/ownframe"
)

// The floating panel of nav_features.go: its rows, placement, clicks, keys and
// wheel. The engine cannot scroll an inner box, so the panel renders only the
// rows from nav.offset on, like the other lists here.

const (
	navRowH    = 22  // one list row (.nav-row)
	navCodeH   = 18  // one peeked line (.nav-code)
	navHeadH   = 34  // .nav-head
	navNoteH   = 34  // .nav-note
	navFootH   = 22  // .nav-foot
	navSideW   = 380 // call hierarchy and implementations
	navMargin  = 12
	navTopGap  = 72 // title bar, tabs and breadcrumbs stay visible
	navStatusH = 24
	navPeekH   = 360
	navIndent  = 14
)

type navRowView struct {
	Index    int
	Code     bool // a peeked source line
	Head     bool // a section title
	Note     bool // loading, empty or failure text inside the list
	Target   bool // the definition line
	Indent   int
	Toggle   string // "▸", "▾" or "" when there is nothing to expand
	Opens    bool   // clicking jumps there
	Label    string
	Loc      string
	Title    string
	Num      int
	Segments []segment
}

type navView struct {
	Show   bool
	Label  string
	Title  string
	Sub    string
	Note   string
	Busy   bool
	Peek   bool
	Pager  bool
	Open   bool // the peek can jump to its file
	Graph  bool // the call hierarchy can be drawn
	Count  string
	More   string
	Left   int
	Top    int
	Width  int
	Height int
	Rows   []navRowView
}

// navItem is one row and what its buttons do.
type navItem struct {
	view navRowView
	site *CallSite
	key  string // tree position, for the toggle
	id   string
	dir  CallDirection
}

// navVisibleNow reports whether the panel is on screen.
func (a *App) navVisibleNow() bool {
	return a.peek.kind != navNone && a.mode == "explorer" && a.ws != nil && a.ws.Root == a.peek.root
}

// navNoteText is the message above the rows. A stopped server never answers,
// so a waiting panel says that.
func (a *App) navNoteText() string {
	if a.peek.busy && a.peek.srv != nil {
		if m := a.lspm; m == nil || m.docs[a.peek.origin] == nil || m.docs[a.peek.origin].server != a.peek.srv {
			return "The language server stopped before it answered."
		}
	}

	return a.peek.note
}

func navLoc(s CallSite) string { return baseName(s.Path) + ":" + strconv.Itoa(s.Line) }

func navFull(s CallSite) string { return s.Path + ":" + strconv.Itoa(s.Line) }

// navItems lists every row of the panel, visible or not.
func (a *App) navItems() []navItem {
	n := &a.peek

	var out []navItem

	switch n.kind {
	case navPeek:
		if n.target >= len(n.targets) {
			return nil
		}

		line := n.targets[n.target].Line

		for i, segs := range n.lines {
			num := n.first + i + 1
			out = append(out, navItem{view: navRowView{Code: true, Num: num, Segments: navCodeSegments(segs), Target: num == line}})
		}
	case navImpls:
		for _, p := range n.places {
			site := p.CallSite
			out = append(out, navItem{site: &site, view: navRowView{Opens: true, Label: p.Text, Loc: navLoc(site), Title: navFull(site)}})
		}
	case navCalls:
		if n.graph == nil {
			return nil
		}

		for _, sec := range []struct {
			title string
			dir   CallDirection
		}{{"Called By", CallIncoming}, {"Calls", CallOutgoing}} {
			out = append(out, navItem{view: navRowView{Head: true, Label: sec.title}})
			a.navWalk(&out, n.graph.Root, sec.dir, strconv.Itoa(int(sec.dir)), 0, map[string]bool{n.graph.Root: true})
		}
	}

	return out
}

// navWalk appends the neighbours of id and of every expanded entry under it.
func (a *App) navWalk(out *[]navItem, id string, dir CallDirection, key string, depth int, above map[string]bool) {
	g := a.peek.graph
	note := func(text string) {
		*out = append(*out, navItem{view: navRowView{Note: true, Label: text, Indent: depth*navIndent + 18}})
	}

	state, msg := g.State(id, dir)

	switch state {
	case CallNotLoaded, CallLoading:
		note("Loading…")

		return
	case CallFailed:
		note(msg)

		return
	}

	edges := g.Neighbors(id, dir)
	if len(edges) == 0 {
		if dir == CallIncoming {
			note("No callers found.")
		} else {
			note("No calls found.")
		}

		return
	}

	for _, e := range edges {
		other := e.Callee
		if dir == CallIncoming {
			other = e.Caller
		}

		sym := g.Symbol(other)
		if sym == nil {
			continue
		}

		// Callers jump to the call itself, callees to their definition.
		site := sym.CallSite
		if dir == CallIncoming && len(e.Sites) > 0 {
			site = e.Sites[0]
		}

		item := navItem{site: &site, key: key + "/" + other, id: other, dir: dir}
		item.view = navRowView{Opens: true, Label: sym.Name, Loc: navLoc(site), Title: navFull(site), Indent: depth * navIndent}

		if len(e.Sites) > 1 {
			item.view.Label += " ×" + strconv.Itoa(len(e.Sites))
		}

		open := a.peek.expanded[item.key]

		switch {
		case above[other]:
			item.view.Label += " (recursive)"
			open = false
		case open:
			item.view.Toggle = "▾"
		default:
			item.view.Toggle = "▸"
		}

		if s, _ := g.State(other, dir); s == CallLoaded && len(g.Neighbors(other, dir)) == 0 {
			item.view.Toggle, open = "", false
		}

		*out = append(*out, item)

		if open {
			above[other] = true
			a.navWalk(out, other, dir, item.key, depth+1, above)
			delete(above, other)
		}
	}
}

// navCodeSegments keeps indentation, which inline layout would drop.
func navCodeSegments(segs []segment) []segment {
	out := make([]segment, len(segs))
	for i, s := range segs {
		s.Text = strings.ReplaceAll(s.Text, " ", "\u00a0")
		out[i] = s
	}

	return out
}

// navBox places the panel inside the editor pane: peek along its bottom, the
// lists down its right side.
func (a *App) navBox(paneLeft, paneWidth int) (left, top, width, height int) {
	_, winH := a.page.Size()

	bottom := winH - a.zx(navStatusH)
	if a.termOpen || a.problemsOpen {
		bottom -= a.termPanelHeight()
	}

	top = a.zx(navTopGap)
	margin := a.zx(navMargin)

	if a.peek.kind == navPeek {
		height = max(a.zx(navHeadH+navFootH+4*navCodeH), min(a.zx(navPeekH), bottom-top-margin))

		return paneLeft + margin, bottom - height - margin, max(a.zx(200), paneWidth-2*margin), height
	}

	width = min(a.zx(navSideW), paneWidth-2*margin)
	height = max(a.zx(navHeadH+navFootH+3*navRowH), bottom-top-margin)

	return paneLeft + paneWidth - width - margin, top, width, height
}

// navPage is how many rows fit a panel of height.
func (a *App) navPage(height int) int {
	row := navRowH
	if a.peek.kind == navPeek {
		row = navCodeH
	}

	used := a.zx(navHeadH + navFootH)
	if a.navNoteText() != "" {
		used += a.zx(navNoteH)
	}

	return max(1, (height-used)/a.zx(row))
}

func (a *App) navViewData(paneLeft, paneWidth int) navView {
	if !a.navVisibleNow() || a.page == nil {
		return navView{}
	}

	n := &a.peek
	v := navView{Show: true, Peek: n.kind == navPeek, Note: a.navNoteText()}
	v.Busy = n.busy && v.Note == navAsking
	v.Left, v.Top, v.Width, v.Height = a.navBox(paneLeft, paneWidth)

	switch n.kind {
	case navPeek:
		v.Label, v.Title = "Peek definition", "Definition of "+n.word

		if n.target < len(n.targets) {
			v.Sub, v.Open = navFull(n.targets[n.target]), true
		}

		if len(n.targets) > 1 {
			v.Pager, v.Count = true, fmt.Sprintf("%d of %d", n.target+1, len(n.targets))
		}
	case navImpls:
		v.Label, v.Title = "Implementations", "Implementations of "+n.word

		if len(n.places) > 0 {
			v.Sub = pluralWord(len(n.places), "result")
		}
	case navCalls:
		v.Label, v.Title = "Call hierarchy", "Calls of "+n.word

		if n.graph != nil {
			root := n.graph.Symbol(n.graph.Root)
			v.Title, v.Sub = "Calls of "+root.Name, navFull(root.CallSite)
			v.Graph = true
		}
	}

	items := a.navItems()
	page := a.navPage(v.Height)
	n.offset = max(0, min(n.offset, len(items)-page))
	end := min(len(items), n.offset+page)

	for i := n.offset; i < end; i++ {
		row := items[i].view
		row.Index = i
		v.Rows = append(v.Rows, row)
	}

	if len(items) > page {
		v.More = fmt.Sprintf("%d–%d of %d · scroll for more", n.offset+1, end, len(items))
	}

	return v
}

// navOpen jumps to site. The peek closes; the lists stay for the next hit.
func (a *App) navOpen(ctx context.Context, site CallSite) error {
	if a.peek.kind == navPeek {
		a.closeNav()
	}

	return a.jumpToDefinitionCol(ctx, site.Path, site.Line-1, site.Col)
}

// navClick handles a press inside the panel and reports whether it was one.
func (a *App) navClick(ctx context.Context, box ownframe.Box) (bool, error) {
	if !a.navVisibleNow() || a.dialogOpen() {
		return false, nil
	}

	verb, arg, _ := strings.Cut(box.Action, ":")
	if !strings.HasPrefix(verb, "nav-") {
		return box.ID == "nav-panel" || strings.HasPrefix(box.ID, "nav-"), nil
	}

	index, _ := strconv.Atoi(arg)

	switch verb {
	case "nav-close":
		a.closeNav()
	case "nav-graph":
		a.openCallGraph()
	case "nav-prev", "nav-next":
		step := 1
		if verb == "nav-prev" {
			step = len(a.peek.targets) - 1
		}

		if len(a.peek.targets) > 0 {
			a.peekLoad((a.peek.target + step) % len(a.peek.targets))
		}
	case "nav-jump":
		if a.peek.target < len(a.peek.targets) {
			return true, a.navOpen(ctx, a.peek.targets[a.peek.target])
		}
	case "nav-open", "nav-toggle":
		items := a.navItems()
		if index < 0 || index >= len(items) {
			break
		}

		item := items[index]
		if verb == "nav-open" {
			if item.site == nil {
				break
			}

			return true, a.navOpen(ctx, *item.site)
		}

		open := !a.peek.expanded[item.key]
		a.peek.expanded[item.key] = open

		if open {
			a.loadCalls(item.id, item.dir)
		}
	}

	return true, a.navRedraw(ctx)
}

// navKeyDown closes the panel on Escape unless something above it owns keys.
func (a *App) navKeyDown(key string) bool {
	if key != "escape" || !a.navVisibleNow() || a.dialogOpen() || a.menuOpen || a.termFocus {
		return false
	}

	return a.closeNav()
}

// navWheel scrolls the panel under the pointer (page coordinates).
func (a *App) navWheel(x, y, dy float64) bool {
	if !a.navVisibleNow() {
		return false
	}

	sx, sy := a.page.Scroll().ScrollOffset()
	x, y = x-float64(sx), y-float64(sy)

	box, ok := findBoxID(a.page.Boxes(), "nav-panel")
	if !ok || x < box.X || x > box.X+box.W || y < box.Y || y > box.Y+box.H {
		return false
	}

	if dy != 0 {
		rows := int(-dy * treeWheelRows)
		if rows == 0 {
			rows = 1
			if dy > 0 {
				rows = -1
			}
		}

		a.peek.offset = max(0, a.peek.offset+rows)
		a.refresh()
	}

	return true
}

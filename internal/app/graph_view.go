package app

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/chinmay-sawant/ownframe"
)

// The graph overlay: the call graph around one function (from call_graph.go)
// and the import graph of the open module (package_graph.go). Both are laid
// out here as layers of fixed-size boxes joined by straight-edged connectors,
// top to bottom, so an arrow always means "calls" or "imports". Only what fits
// the viewport is emitted, because the engine cannot scroll an inner box.

type graphKind int

const (
	graphNone graphKind = iota
	graphCalls
	graphPackages
)

const (
	graphMaxNodes = 60
	graphMargin   = 40
	graphHeadH    = 34
	graphNoteH    = 22
	graphNodeW    = 200
	graphNodeH    = 40
	graphMoreW    = 24
	graphGapX     = 26
	graphGapY     = 34
	graphArrowH   = 10
)

type graphState struct {
	kind     graphKind
	seq      int    // bumps on every open and close; older loads are stale
	root     string // workspace root the overlay belongs to
	navSeq   int    // call graph: the hierarchy panel it reads
	offset   int    // vertical scroll in page pixels
	placed   bool   // the initial scroll position has been chosen
	expanded map[string]bool
	selected string // package graph: highlighted node
	pkg      *pkgGraph
	loaded   chan pkgLoad
}

// graphBox is one box before it has a position.
type graphBox struct {
	key       string // stable id carried by the click actions
	id        string // call symbol id or import path
	label     string
	sub       string
	title     string
	more      string // label of the second button, "" for none
	moreTitle string
	layer     int
	main, on  bool
}

// graphLink joins two nodes by index; from is drawn above to.
type graphLink struct{ from, to int }

type graphRect struct {
	X, Y, W, H int
	On         bool
}

type graphNodeView struct {
	Index                  int
	Key, Label, Sub, Title string
	More, MoreTitle        string
	Main, On               bool
	X, Y, W, H             int
	OpenW, OpenH, MoreW    int
}

type graphView struct {
	Show                     bool
	Label, Title, Help, Note string
	Left, Top, Width, Height int
	HeadH, NoteH             int
	BodyW, BodyH             int
	Nodes                    []graphNodeView
	Lines, Arrows            []graphRect
}

// graphShowing reports whether the overlay is on screen.
func (a *App) graphShowing() bool {
	g := &a.graph
	if g.kind == graphNone || a.ws == nil || a.ws.Root != g.root || a.confirmOpen || a.commitDialogOpen {
		return false
	}

	return g.kind != graphCalls || a.peek.kind == navCalls && a.peek.seq == g.navSeq
}

func (a *App) openGraph(kind graphKind) {
	a.graph = graphState{kind: kind, seq: a.graph.seq + 1, root: a.ws.Root, expanded: map[string]bool{}, loaded: make(chan pkgLoad, 1)}
}

func (a *App) closeGraph() {
	a.graph = graphState{seq: a.graph.seq + 1}
	a.refresh()
}

// openCallGraph draws the graph of the open call hierarchy.
func (a *App) openCallGraph() {
	if a.peek.kind != navCalls || a.ws == nil {
		return
	}

	a.openGraph(graphCalls)
	a.graph.navSeq = a.peek.seq
}

// showCodeGraph is the palette command: ask for the call hierarchy at the
// caret, then draw it.
func (a *App) showCodeGraph(ctx context.Context) error {
	before := a.peek.seq
	if err := a.showCallHierarchy(ctx); err != nil {
		return err
	}

	if a.peek.seq == before {
		return nil // the caret was not usable; a toast said why
	}

	a.openCallGraph()

	return a.navRedraw(ctx)
}

// callNodes walks the call graph outwards from its root, one layer at a time:
// callers at negative layers, callees at positive ones. A function appears once
// per side; a call back towards the root is named on the box instead of drawn.
func (a *App) callNodes() (nodes []graphBox, edges []graphLink, truncated bool) {
	g := a.CallGraph()
	if g == nil {
		return nil, nil, false
	}

	root := g.Symbol(g.Root)
	nodes = []graphBox{{key: "0:" + root.ID, id: root.ID, label: root.Name, sub: navLoc(root.CallSite), title: navFull(root.CallSite), main: true}}

	for _, dir := range []CallDirection{CallIncoming, CallOutgoing} {
		side := fmt.Sprintf("%d:", dir)
		step := 1

		if dir == CallIncoming {
			step = -1
		}

		at := map[string]int{g.Root: 0}
		queue := []int{0}

		for len(queue) > 0 {
			i := queue[0]
			queue = queue[1:]
			id := nodes[i].id

			if i != 0 && !a.graph.expanded[side+id] {
				continue
			}

			state, msg := g.State(id, dir)
			switch state {
			case CallNotLoaded, CallLoading:
				nodes[i].sub = "Loading…"
			case CallFailed:
				nodes[i].sub = msg
			}

			for _, e := range g.Neighbors(id, dir) {
				other := e.Callee
				if dir == CallIncoming {
					other = e.Caller
				}

				sym := g.Symbol(other)
				if sym == nil {
					continue
				}

				j, seen := at[other]
				if !seen {
					if len(nodes) >= graphMaxNodes {
						truncated = true

						continue
					}

					n := graphBox{key: side + other, id: other, label: sym.Name, sub: navLoc(sym.CallSite), title: navFull(sym.CallSite), layer: nodes[i].layer + step}
					n.more, n.moreTitle = "+", "Show its callers"
					if dir == CallOutgoing {
						n.moreTitle = "Show what it calls"
					}

					if a.graph.expanded[n.key] {
						n.more, n.moreTitle = "−", "Collapse"
					}

					if s, _ := g.State(other, dir); s == CallLoaded && len(g.Neighbors(other, dir)) == 0 {
						n.more = ""
					}

					j = len(nodes)
					at[other] = j
					nodes = append(nodes, n)
					queue = append(queue, j)
				} else if (nodes[j].layer-nodes[i].layer)*step <= 0 {
					nodes[i].sub += " · ↻ " + sym.Name

					continue
				}

				if dir == CallIncoming {
					edges = append(edges, graphLink{j, i})
				} else {
					edges = append(edges, graphLink{i, j})
				}
			}
		}
	}

	return nodes, edges, truncated
}

// graphLayout places the nodes: one band of rows per layer, boxes on a shared
// column grid so the gutters between columns stay free for long connectors.
// It returns each box's top left corner and the height of the whole drawing.
func graphLayout(nodes []graphBox, edges []graphLink, width, nodeW, nodeH, gapX, gapY int) (pos [][2]int, row []int, height int) {
	cols := max(1, (width-gapX)/(nodeW+gapX))
	left := max(0, (width-cols*(nodeW+gapX)+gapX)/2)
	pos, row = make([][2]int, len(nodes)), make([]int, len(nodes))

	layers := map[int][]int{}
	for i, n := range nodes {
		layers[n.layer] = append(layers[n.layer], i)
	}

	order := make([]int, 0, len(layers))
	for l := range layers {
		order = append(order, l)
	}

	slices.Sort(order)

	above := make([][]int, len(nodes))
	for _, e := range edges {
		above[e.to] = append(above[e.to], e.from)
	}

	rows := 0
	placed := make([]bool, len(nodes))

	for _, l := range order {
		ids := layers[l]
		// Put a box near the boxes above it, which keeps crossings down.
		centre := func(i int) float64 {
			sum, n := 0, 0
			for _, j := range above[i] {
				if placed[j] {
					sum, n = sum+pos[j][0], n+1
				}
			}

			if n == 0 {
				return float64(width) / 2
			}

			return float64(sum) / float64(n)
		}
		slices.SortStableFunc(ids, func(x, y int) int { return int(centre(x) - centre(y)) })

		for start := 0; start < len(ids); start += cols {
			chunk := ids[start:min(len(ids), start+cols)]
			first := (cols - len(chunk)) / 2

			for k, i := range chunk {
				pos[i] = [2]int{left + (first+k)*(nodeW+gapX), gapY/2 + rows*(nodeH+gapY)}
				row[i], placed[i] = rows, true
			}

			rows++
		}
	}

	return pos, row, rows * (nodeH + gapY)
}

// graphRoute returns the connector of one edge as thin rectangles: down out of
// the upper box, across, and down into the lower one. Boxes more than a row
// apart are joined through a column gutter so the line hides behind no box.
func graphRoute(from, to [2]int, adjacent bool, nodeW, nodeH, gapX, gapY, t int) []graphRect {
	sx, sy := from[0]+nodeW/2, from[1]+nodeH
	tx, ty := to[0]+nodeW/2, to[1]
	v := func(x, y0, y1 int) graphRect {
		return graphRect{X: x, Y: min(y0, y1), W: t, H: max(y0, y1) - min(y0, y1) + t}
	}
	h := func(y, x0, x1 int) graphRect {
		return graphRect{X: min(x0, x1), Y: y, W: max(x0, x1) - min(x0, x1) + t, H: t}
	}

	// Lines leaving a row and lines entering one use different heights, so a
	// long connector is not mistaken for a child of the row it passes.
	upper := sy + gapY/4
	if adjacent {
		return []graphRect{v(sx, sy, upper), h(upper, sx, tx), v(tx, upper, ty-t)}
	}

	gutter, lower := max(0, to[0]-gapX/2), ty-gapY/2

	return []graphRect{v(sx, sy, upper), h(upper, sx, gutter), v(gutter, upper, lower), h(lower, gutter, tx), v(tx, lower, ty-t)}
}

// graphViewData lays out the overlay and keeps only what is inside it.
func (a *App) graphViewData() graphView {
	if !a.graphShowing() || a.page == nil {
		return graphView{}
	}

	st := &a.graph
	_, winH := a.page.Size()
	// Stay within the editor column: the side panels come later in the document
	// and would take clicks from an overlay drawn over them.
	margin, t := a.zx(graphMargin), a.zx(1)
	left := a.windowControlLeftPx()
	v := graphView{Show: true, Left: left + margin, Top: margin, Width: a.editorWidth() - 2*margin, Height: winH - 2*margin, HeadH: a.zx(graphHeadH), NoteH: a.zx(graphNoteH)}
	v.BodyW, v.BodyH = max(0, v.Width-2), max(0, v.Height-2-v.HeadH-v.NoteH)

	var (
		nodes     []graphBox
		edges     []graphLink
		truncated bool
		total     int
	)

	if st.kind == graphCalls {
		v.Label, v.Title = "Code graph", "Code graph of "+a.peek.word
		v.Help = "Callers above, callees below. Click a function to jump; + expands."
		nodes, edges, truncated = a.callNodes()

		switch {
		case nodes == nil:
			v.Note = a.navNoteText()
		case truncated:
			v.Note = fmt.Sprintf("Truncated: showing the first %d functions.", graphMaxNodes)
		case len(nodes) == 1 && nodes[0].sub != "Loading…":
			v.Note = "No callers or calls found."
		}
	} else {
		v.Label, v.Title = "Package graph", "Package graph"
		v.Help = "Each package is above the ones it imports. Click to open it; ◎ highlights its imports."

		switch {
		case st.pkg == nil:
			v.Note = "Reading the Go files…"
		default:
			v.Title += " of " + st.pkg.module
			nodes, edges, total = a.packageNodes()
			v.Note = st.pkg.note

			if st.pkg.note == "" {
				v.Note = fmt.Sprintf("%s, %s.", pluralWord(total, "package"), pluralWord(len(st.pkg.edges()), "import"))
			}

			if total > len(nodes) {
				v.Note = fmt.Sprintf("Truncated: showing the %d most connected of %d packages.", len(nodes), total)
			}
		}
	}

	nodeW, nodeH, gapX, gapY := a.zx(graphNodeW), a.zx(graphNodeH), a.zx(graphGapX), a.zx(graphGapY)
	pos, row, height := graphLayout(nodes, edges, v.BodyW, nodeW, nodeH, gapX, gapY)

	if !st.placed && len(nodes) > 0 {
		st.placed = true
		if st.kind == graphCalls {
			st.offset = pos[0][1] + nodeH/2 - v.BodyH/2
		}
	}

	st.offset = max(0, min(st.offset, height-v.BodyH))
	// A short drawing sits in the middle of the panel.
	shift := max(0, (v.BodyH-height)/2) - st.offset

	clip := func(r graphRect) (graphRect, bool) {
		r.Y += shift
		y0, y1 := max(0, r.Y), min(v.BodyH, r.Y+r.H)
		r.Y, r.H = y0, y1-y0

		return r, r.H > 0 && r.W > 0
	}

	// Highlighted connectors go last so they are painted on top.
	on := func(e graphLink) bool {
		return st.selected != "" && (nodes[e.from].id == st.selected || nodes[e.to].id == st.selected)
	}
	slices.SortStableFunc(edges, func(x, y graphLink) int {
		switch {
		case on(x) == on(y):
			return 0
		case on(x):
			return 1
		}

		return -1
	})

	for _, e := range edges {
		for _, r := range graphRoute(pos[e.from], pos[e.to], row[e.to] == row[e.from]+1, nodeW, nodeH, gapX, gapY, t) {
			if r, ok := clip(r); ok {
				r.On = on(e)
				v.Lines = append(v.Lines, r)
			}
		}

		arrow := graphRect{X: pos[e.to][0] + nodeW/2 - a.zx(graphArrowH)/2, Y: pos[e.to][1] - a.zx(graphArrowH), W: a.zx(graphArrowH) + t, H: a.zx(graphArrowH), On: on(e)}
		if r, ok := clip(arrow); ok && r.H == arrow.H {
			v.Arrows = append(v.Arrows, r)
		}
	}

	for i, n := range nodes {
		y := pos[i][1] + shift
		// A box is drawn whole or not at all.
		if y < 0 || y+nodeH > v.BodyH {
			continue
		}

		nv := graphNodeView{
			Index: i, Key: n.key, Label: n.label, Sub: n.sub, Title: n.title, More: n.more, MoreTitle: n.moreTitle,
			Main: n.main, On: n.on, X: pos[i][0], Y: y, W: nodeW, H: nodeH, OpenW: nodeW - 2, OpenH: nodeH - 2,
		}
		if n.more != "" {
			nv.MoreW = a.zx(graphMoreW)
			nv.OpenW -= nv.MoreW
		}

		v.Nodes = append(v.Nodes, nv)
	}

	if height > v.BodyH {
		v.Help += " Scroll for more."
	}

	return v
}

// graphClick handles every press while the overlay is up.
func (a *App) graphClick(ctx context.Context, box ownframe.Box) (bool, error) {
	if !a.graphShowing() {
		return false, nil
	}

	verb, key, _ := strings.Cut(box.Action, ":")

	switch verb {
	case "graph-close":
		a.closeGraph()
	case "graph-open":
		return true, a.graphOpen(ctx, key)
	case "graph-more":
		if a.graph.kind == graphPackages {
			if a.graph.selected == key {
				a.graph.selected = ""
			} else {
				a.graph.selected = key
			}

			break
		}

		open := !a.graph.expanded[key]
		a.graph.expanded[key] = open

		side, id, _ := strings.Cut(key, ":")
		if open {
			dir := CallOutgoing
			if side == fmt.Sprint(int(CallIncoming)) {
				dir = CallIncoming
			}

			a.loadCalls(id, dir)
		}
	}

	return true, a.navRedraw(ctx)
}

// graphOpen jumps to what a box stands for and closes the overlay.
func (a *App) graphOpen(ctx context.Context, key string) error {
	var site CallSite

	if a.graph.kind == graphCalls {
		g := a.CallGraph()
		_, id, _ := strings.Cut(key, ":")

		if g == nil || g.Symbol(id) == nil {
			return a.navRedraw(ctx)
		}

		site = g.Symbol(id).CallSite
	} else {
		p := a.graph.pkg.find(key)
		if p == nil {
			return a.navRedraw(ctx)
		}

		path, _ := a.lspPathFor(p.file)
		site = CallSite{Path: path, Line: p.line, Col: 1}
	}

	a.closeGraph()

	return a.jumpToDefinitionCol(ctx, site.Path, site.Line-1, site.Col)
}

// graphKeyDown makes the overlay modal: Escape closes it, the arrows and page
// keys scroll it, and nothing reaches the editor underneath.
func (a *App) graphKeyDown(key string) bool {
	if !a.graphShowing() {
		return false
	}

	switch key {
	case "escape":
		a.closeGraph()

		return true
	case "up", "arrowup":
		a.graph.offset -= a.zx(graphNodeH)
	case "down", "arrowdown":
		a.graph.offset += a.zx(graphNodeH)
	case "pageup":
		a.graph.offset -= a.zx(4 * (graphNodeH + graphGapY))
	case "pagedown":
		a.graph.offset += a.zx(4 * (graphNodeH + graphGapY))
	}

	a.refresh()

	return true
}

func (a *App) graphWheel(dy float64) bool {
	if !a.graphShowing() {
		return false
	}

	if dy != 0 {
		step := int(-dy * float64(a.zx(graphNodeH+graphGapY)))
		a.graph.offset = max(0, a.graph.offset+step)
		a.refresh()
	}

	return true
}

package app

import "strings"

// Symbol segments extend the path breadcrumb with the symbol the view is in,
// for example "internal › app › main.go › Server › Start". The chain comes
// from the document outline (server symbols when a language server answers,
// else the regex outline); clicking a segment jumps to the symbol.

// maxSymbolCrumbs bounds the chain so the bar never grows past the path.
const maxSymbolCrumbs = 3

// symbolChainAt returns the outline rows that enclose line, outermost first.
func symbolChainAt(outline []symbolRow, line int) []symbolRow {
	idx := -1

	for i, row := range outline {
		if row.Line > line {
			break
		}

		idx = i
	}

	if idx < 0 {
		return nil
	}

	chain := []symbolRow{outline[idx]}
	depth := outline[idx].Depth

	for i := idx - 1; i >= 0 && depth > 0; i-- {
		if outline[i].Depth < depth {
			chain = append([]symbolRow{outline[i]}, chain...)
			depth = outline[i].Depth
		}
	}

	if len(chain) > maxSymbolCrumbs {
		chain = chain[len(chain)-maxSymbolCrumbs:]
	}

	return chain
}

// crumbsWithSymbols is the path breadcrumb plus the symbol chain at the
// group's current line (the caret line while editing).
func (a *App) crumbsWithSymbols(doc *fileDoc, group int) []breadcrumbSegment {
	crumbs := a.breadcrumbSegments(doc.Path)
	if len(crumbs) == 0 || len(doc.Outline) == 0 {
		return crumbs
	}

	var line int

	if a.editing && a.edit != nil && a.edit.Path == doc.Path && group == a.activeGroup() {
		line, _ = a.editCaretLineCol()
	} else {
		line = a.lineOfRow(doc, group, a.hoverScrollY(group)/a.zx(rowH))
	}

	chain := symbolChainAt(doc.Outline, line)
	if len(chain) == 0 {
		return crumbs
	}

	crumbs[len(crumbs)-1].Last = false

	for i, row := range chain {
		crumbs = append(crumbs, breadcrumbSegment{
			Index:  len(crumbs),
			Name:   row.Name,
			Symbol: true,
			Line:   row.Line,
			Kind:   row.Kind,
			Last:   i == len(chain)-1,
		})
	}

	return crumbs
}

// fitCrumbNames shortens directory segments, left first, so the whole row
// fits in budget characters and the file name and symbols stay readable. The
// engine paints an over-long row past its box, which hid the file name.
func fitCrumbNames(crumbs []breadcrumbSegment, budget int, nameShort string) {
	const gap = 3 // separator plus the row gaps around it

	total := func() int {
		n := 0
		for _, c := range crumbs {
			n += len([]rune(c.Name)) + gap
		}

		return n
	}

	protectedFrom := len(crumbs)

	for i, c := range crumbs {
		if c.Symbol {
			protectedFrom = i

			break
		}
	}

	// The last path segment is the file name. It is only shortened when the
	// pane is too narrow for any directory, and then to the clipped name.
	nameAt := protectedFrom - 1
	if nameAt >= 0 && strings.HasSuffix(nameShort, "…") {
		crumbs[nameAt].Name = nameShort
	}

	for i := 0; i < nameAt && total() > budget; i++ {
		runes := []rune(crumbs[i].Name)
		if len(runes) <= 4 {
			continue
		}

		over := total() - budget
		keep := max(3, len(runes)-over-1)

		if keep >= len(runes) {
			continue
		}

		crumbs[i].Name = string(runes[:keep]) + "…"
	}
}

// crumbRowBudget is the characters one pane's breadcrumb row can hold at the
// current zoom, symbols and separators included.
func (a *App) crumbRowBudget(paneWidth, windowWidth, rightWide, rightNarrow int) int {
	unzoomed := int(float64(paneWidth) / a.uiZoom())

	return crumbBudget(unzoomed, windowWidth, rightWide, rightNarrow)
}
